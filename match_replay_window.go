package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math/bits"
	"sort"
	"sync"
)

// Errors reported by the replay window.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrMatchExists     = errors.New("match already open")
	ErrMatchMissing    = errors.New("match not open")
	ErrMatchBudget     = errors.New("match budget exhausted")
	ErrReplayNonce     = errors.New("nonce already seen")
	ErrStaleNonce      = errors.New("nonce outside window")
	ErrAdvanceTooFar   = errors.New("nonce advance too far")
	ErrByteBudget      = errors.New("byte budget exhausted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Reasons recorded on replay verdicts.
const (
	ReasonAccepted = "accepted"
	ReasonReplay   = "replay"
	ReasonStale    = "stale"
	ReasonTooFar   = "too-far"
)

const (
	replaySnapshotMagic   = "MRWW"
	replaySnapshotVersion = uint16(1)
	maxGoInt              = int(^uint(0) >> 1)
)

// Config bounds one replay window instance.
type Config struct {
	WindowBits  int
	MaxMatches  int
	MaxAdvance  uint64
	BatchLimit  int
	MaxRetained int
	ByteBudget  int
}

// Stats counts the activity of one replay window instance.
type Stats struct {
	Matches    int
	Accepted   int
	Replays    int
	Stale      int
	TooFar     int
	Batches    int
	Compacted  int
	Restored   int
	Trimmed    int
	Bytes      int
	MaxWords   int
	Generation uint64
}

// Verdict is the disposition of one nonce check.
type Verdict struct {
	MatchID  string
	Nonce    uint64
	Accepted bool
	Reason   string
	Words    int
	Low      uint64
	High     uint64
}

// BatchVerdict summarises one batch of nonce checks. Words is the largest
// number of 64-bit words examined by any single check in the batch.
type BatchVerdict struct {
	Accepted int
	Replays  int
	Stale    int
	TooFar   int
	Words    int
	Verdicts []Verdict
}

// WindowInfo is the externally visible state of one match window.
type WindowInfo struct {
	MatchID    string
	Low        uint64
	High       uint64
	Tracked    int
	Generation uint64
}

// MatchInfo is the externally visible state of one tracked match.
type MatchInfo struct {
	MatchID    string
	High       uint64
	Tracked    int
	Generation uint64
	Bytes      int
}

// CompactResult reports one window compaction. Before and After are tracked
// nonce counts; Freed is the number of bytes released.
type CompactResult struct {
	MatchID string
	Before  int
	After   int
	Freed   int
}

// Compaction reports a compaction across several matches.
type Compaction struct {
	Matches int
	Before  int
	After   int
	Freed   int
}

// Witness is the visible marker of one checkpoint.
type Witness struct {
	Generation uint64
	Matches    int
	Accepted   int
	Tracked    int
}

// MatchReplayWindow keeps one fixed-width replay window per live match and a
// shared byte budget.
type MatchReplayWindow struct {
	mu         sync.Mutex
	cfg        Config
	generation uint64
	matches    map[string]*replayMatch
	stats      Stats
	mark       Witness
	hasMark    bool
	lruClock   uint64
}

// replayMatch is the private state of one match window. Bits are indexed by
// distance from high water: bit d records nonce high-d.
type replayMatch struct {
	id       string
	high     uint64
	words    []uint64
	tracked  int
	lastUsed uint64
}

type replaySnapshot struct {
	cfg        Config
	generation uint64
	stats      Stats
	lruClock   uint64
	matches    map[string]*replayMatch
}

type snapshotReader struct {
	data []byte
	pos  int
	err  error
}

// NewMatchReplayWindow builds an empty replay window instance with the given
// bounds.
func NewMatchReplayWindow(cfg Config) *MatchReplayWindow {
	return &MatchReplayWindow{
		cfg:        cfg,
		generation: 1,
		matches:    make(map[string]*replayMatch),
		stats:      Stats{Generation: 1},
	}
}

// Config returns the bounds the instance was built with.
func (w *MatchReplayWindow) Config() Config {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// Configure replaces the bounds after validating them.
func (w *MatchReplayWindow) Configure(cfg Config) error {
	if !validReplayConfig(cfg) {
		return ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	wordCount := cfg.WindowBits / 64
	for _, match := range w.matches {
		if len(match.words) == wordCount {
			continue
		}
		words := make([]uint64, wordCount)
		copy(words, match.words)
		match.words = words
		match.tracked = popcountWords(words)
	}

	w.cfg = cfg
	w.stats.Bytes = w.residentBytesLocked()
	return nil
}

// OpenMatch starts tracking one match window.
func (w *MatchReplayWindow) OpenMatch(match string) error {
	if match == "" {
		return ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if !validReplayConfig(w.cfg) {
		return ErrInvalidArgument
	}
	if _, exists := w.matches[match]; exists {
		return ErrMatchExists
	}
	if len(w.matches) >= w.cfg.MaxMatches {
		return ErrMatchBudget
	}

	candidate := &replayMatch{
		id:    match,
		words: make([]uint64, w.cfg.WindowBits/64),
	}
	if w.residentBytesLocked()+matchByteSize(candidate) > w.cfg.ByteBudget {
		return ErrByteBudget
	}

	w.lruClock++
	candidate.lastUsed = w.lruClock
	w.matches[match] = candidate
	w.stats.Matches = len(w.matches)
	w.stats.Bytes = w.residentBytesLocked()
	return nil
}

// CloseMatch stops tracking one match window.
func (w *MatchReplayWindow) CloseMatch(match string) error {
	if match == "" {
		return ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if _, exists := w.matches[match]; !exists {
		return ErrMatchMissing
	}
	delete(w.matches, match)
	w.stats.Matches = len(w.matches)
	w.stats.Bytes = w.residentBytesLocked()
	return nil
}

// Matches reports the tracked match identifiers in lexical order.
func (w *MatchReplayWindow) Matches() []string {
	w.mu.Lock()
	defer w.mu.Unlock()

	matches := make([]string, 0, len(w.matches))
	for match := range w.matches {
		matches = append(matches, match)
	}
	sort.Strings(matches)
	return matches
}

// MatchInfo reports the visible state of one match.
func (w *MatchReplayWindow) MatchInfo(match string) (MatchInfo, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	current, exists := w.matches[match]
	if !exists {
		return MatchInfo{}, false
	}
	return MatchInfo{
		MatchID:    current.id,
		High:       current.high,
		Tracked:    current.tracked,
		Generation: w.generation,
		Bytes:      matchByteSize(current),
	}, true
}

// AcceptNonce checks one replay nonce against the window of its match.
func (w *MatchReplayWindow) AcceptNonce(match string, nonce uint64) (Verdict, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validReplayConfig(w.cfg) {
		return Verdict{}, ErrInvalidArgument
	}
	current, exists := w.matches[match]
	if !exists {
		return Verdict{MatchID: match}, ErrMatchMissing
	}

	verdict := w.acceptLocked(current, nonce)
	switch verdict.Reason {
	case ReasonReplay:
		return verdict, ErrReplayNonce
	case ReasonStale:
		return verdict, ErrStaleNonce
	case ReasonTooFar:
		return verdict, ErrAdvanceTooFar
	default:
		return verdict, nil
	}
}

// AcceptNonceBatch checks nonces in submission order.
func (w *MatchReplayWindow) AcceptNonceBatch(match string, nonces []uint64) (BatchVerdict, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validReplayConfig(w.cfg) {
		return BatchVerdict{}, ErrInvalidArgument
	}
	current, exists := w.matches[match]
	if !exists {
		return BatchVerdict{}, ErrMatchMissing
	}
	if len(nonces) > w.cfg.BatchLimit {
		return BatchVerdict{}, ErrInvalidArgument
	}

	result := BatchVerdict{Verdicts: make([]Verdict, 0, len(nonces))}
	for _, nonce := range nonces {
		verdict := w.acceptLocked(current, nonce)
		result.Verdicts = append(result.Verdicts, verdict)
		if verdict.Words > result.Words {
			result.Words = verdict.Words
		}
		switch verdict.Reason {
		case ReasonAccepted:
			result.Accepted++
		case ReasonReplay:
			result.Replays++
		case ReasonStale:
			result.Stale++
		case ReasonTooFar:
			result.TooFar++
		}
	}
	w.stats.Batches++
	return result, nil
}

// Seen reports whether one nonce is still recorded by its match window.
func (w *MatchReplayWindow) Seen(match string, nonce uint64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	current, exists := w.matches[match]
	if !exists || current.high == 0 || nonce == 0 || nonce > current.high {
		return false
	}
	low := windowLow(current.high, w.cfg.WindowBits)
	if nonce < low {
		return false
	}
	wordIndex, bit := bitmapPosition(current.high, nonce)
	return wordIndex < len(current.words) && current.words[wordIndex]&(uint64(1)<<bit) != 0
}

// Window reports the visible window boundary of one match.
func (w *MatchReplayWindow) Window(match string) (WindowInfo, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	current, exists := w.matches[match]
	if !exists {
		return WindowInfo{}, false
	}
	return WindowInfo{
		MatchID:    current.id,
		Low:        windowLow(current.high, w.cfg.WindowBits),
		High:       current.high,
		Tracked:    current.tracked,
		Generation: w.generation,
	}, true
}

// Oldest reports the lowest nonce the window still accepts.
func (w *MatchReplayWindow) Oldest(match string) uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()

	current, exists := w.matches[match]
	if !exists {
		return 0
	}
	return windowLow(current.high, w.cfg.WindowBits)
}

// Squeeze folds the sparse records of one window while preserving its answers.
func (w *MatchReplayWindow) Squeeze(match string) (CompactResult, error) {
	if match == "" {
		return CompactResult{}, ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	current, exists := w.matches[match]
	if !exists {
		return CompactResult{}, ErrMatchMissing
	}

	before := current.tracked
	compactWords := make([]uint64, len(current.words))
	copy(compactWords, current.words)
	current.words = compactWords
	current.tracked = popcountWords(current.words)

	w.stats.Compacted++
	w.stats.Bytes = w.residentBytesLocked()
	return CompactResult{
		MatchID: match,
		Before:  before,
		After:   current.tracked,
		Freed:   0,
	}, nil
}

// SqueezeAll folds every live window.
func (w *MatchReplayWindow) SqueezeAll() (Compaction, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	matches := make([]string, 0, len(w.matches))
	for match := range w.matches {
		matches = append(matches, match)
	}
	sort.Strings(matches)

	result := Compaction{Matches: len(matches)}
	for _, matchID := range matches {
		current := w.matches[matchID]
		result.Before += current.tracked
		compactWords := make([]uint64, len(current.words))
		copy(compactWords, current.words)
		current.words = compactWords
		current.tracked = popcountWords(current.words)
		result.After += current.tracked
	}

	w.stats.Compacted++
	w.stats.Bytes = w.residentBytesLocked()
	return result, nil
}

// Trim closes the least recently used matches beyond the requested count.
func (w *MatchReplayWindow) Trim(keep int) (int, error) {
	if keep < 0 {
		return 0, ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if keep >= len(w.matches) {
		return 0, nil
	}

	matches := make([]string, 0, len(w.matches))
	for match := range w.matches {
		matches = append(matches, match)
	}
	sort.Slice(matches, func(i, j int) bool {
		left := w.matches[matches[i]]
		right := w.matches[matches[j]]
		if left.lastUsed != right.lastUsed {
			return left.lastUsed < right.lastUsed
		}
		return matches[i] < matches[j]
	})

	removed := len(matches) - keep
	for _, match := range matches[:removed] {
		delete(w.matches, match)
	}
	w.stats.Trimmed += removed
	w.stats.Matches = len(w.matches)
	w.stats.Bytes = w.residentBytesLocked()
	return removed, nil
}

// ResidentBytes reports the retained window bytes of the instance.
func (w *MatchReplayWindow) ResidentBytes() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.residentBytesLocked()
}

// ByteLimit reports the current byte budget.
func (w *MatchReplayWindow) ByteLimit() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg.ByteBudget
}

// ResizeBudget replaces the byte budget after validating it.
func (w *MatchReplayWindow) ResizeBudget(bytes int) error {
	if bytes <= 0 {
		return ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg.ByteBudget = bytes
	return nil
}

// Live reports how many match windows are tracked.
func (w *MatchReplayWindow) Live() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.matches)
}

// Generation reports the current checkpoint generation.
func (w *MatchReplayWindow) Generation() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.generation
}

// MarkGeneration advances the instance generation and returns the new marker.
func (w *MatchReplayWindow) MarkGeneration() (Witness, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.generation == ^uint64(0) {
		return Witness{}, ErrInvalidArgument
	}
	w.generation++
	w.mark = w.witnessLocked()
	w.hasMark = true
	w.stats.Generation = w.generation
	return w.mark, nil
}

// CurrentMark reports the current checkpoint marker.
func (w *MatchReplayWindow) CurrentMark() (Witness, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.mark, w.hasMark
}

// Stats reports the counters of the instance.
func (w *MatchReplayWindow) Stats() Stats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := w.stats
	stats.Matches = len(w.matches)
	stats.Bytes = w.residentBytesLocked()
	stats.Generation = w.generation
	return stats
}

// Snapshot exports an opaque copy of the whole instance.
func (w *MatchReplayWindow) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	var payload bytes.Buffer
	writeSnapshotBytes(&payload, []byte(replaySnapshotMagic))
	writeSnapshotUint16(&payload, replaySnapshotVersion)
	writeSnapshotConfig(&payload, w.cfg)
	writeSnapshotUint64(&payload, w.generation)

	stats := w.stats
	stats.Matches = len(w.matches)
	stats.Bytes = w.residentBytesLocked()
	stats.Generation = w.generation
	writeSnapshotStats(&payload, stats)
	writeSnapshotUint64(&payload, w.lruClock)

	matches := make([]string, 0, len(w.matches))
	for match := range w.matches {
		matches = append(matches, match)
	}
	sort.Strings(matches)
	writeSnapshotUint64(&payload, uint64(len(matches)))

	for _, matchID := range matches {
		current := w.matches[matchID]
		writeSnapshotString(&payload, current.id)
		writeSnapshotUint64(&payload, current.high)
		writeSnapshotUint64(&payload, uint64(current.tracked))
		writeSnapshotUint64(&payload, uint64(len(current.words)))
		for _, word := range current.words {
			writeSnapshotUint64(&payload, word)
		}
		writeSnapshotUint64(&payload, current.lastUsed)
	}

	encoded := payload.Bytes()
	snapshot := make([]byte, len(encoded)+crc32.Size)
	copy(snapshot, encoded)
	binary.BigEndian.PutUint32(snapshot[len(encoded):], crc32.ChecksumIEEE(encoded))
	return snapshot, nil
}

// Restore replaces the instance state with a snapshot.
func (w *MatchReplayWindow) Restore(data []byte) error {
	snapshot, err := decodeReplaySnapshot(data)
	if err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	w.cfg = snapshot.cfg
	w.generation = nextReplayGeneration(w.generation, snapshot.generation)
	w.matches = snapshot.matches
	w.lruClock = snapshot.lruClock
	w.stats = snapshot.stats
	w.stats.Restored++
	w.stats.Matches = len(w.matches)
	w.stats.Bytes = w.residentBytesLocked()
	w.stats.Generation = w.generation
	w.mark = w.witnessLocked()
	w.hasMark = true
	return nil
}

func (w *MatchReplayWindow) acceptLocked(current *replayMatch, nonce uint64) Verdict {
	w.lruClock++
	current.lastUsed = w.lruClock

	windowBits := w.cfg.WindowBits
	verdict := Verdict{
		MatchID: current.id,
		Nonce:   nonce,
		High:    current.high,
		Low:     windowLow(current.high, windowBits),
	}

	if nonce > current.high {
		advance := nonce - current.high
		if advance > w.cfg.MaxAdvance {
			verdict.Reason = ReasonTooFar
			w.stats.TooFar++
			w.recordWordsLocked(0)
			return verdict
		}

		advanceBitmapLocked(current, nonce, windowBits)
		verdict.Accepted = true
		verdict.Reason = ReasonAccepted
		verdict.Words = 1
		verdict.High = nonce
		verdict.Low = windowLow(nonce, windowBits)
		w.stats.Accepted++
		w.recordWordsLocked(1)
		return verdict
	}

	low := windowLow(current.high, windowBits)
	if nonce < low {
		verdict.Reason = ReasonStale
		w.stats.Stale++
		w.recordWordsLocked(0)
		return verdict
	}

	wordIndex, bit := bitmapPosition(current.high, nonce)
	verdict.Words = 1
	mask := uint64(1) << bit
	if current.words[wordIndex]&mask != 0 {
		verdict.Reason = ReasonReplay
		w.stats.Replays++
		w.recordWordsLocked(1)
		return verdict
	}

	current.words[wordIndex] |= mask
	current.tracked++
	verdict.Accepted = true
	verdict.Reason = ReasonAccepted
	w.stats.Accepted++
	w.recordWordsLocked(1)
	return verdict
}

func (w *MatchReplayWindow) recordWordsLocked(words int) {
	if words > w.stats.MaxWords {
		w.stats.MaxWords = words
	}
}

func (w *MatchReplayWindow) residentBytesLocked() int {
	total := 0
	for _, current := range w.matches {
		total += matchByteSize(current)
	}
	return total
}

func (w *MatchReplayWindow) witnessLocked() Witness {
	tracked := 0
	for _, current := range w.matches {
		tracked += current.tracked
	}
	return Witness{
		Generation: w.generation,
		Matches:    len(w.matches),
		Accepted:   w.stats.Accepted,
		Tracked:    tracked,
	}
}

func validReplayConfig(cfg Config) bool {
	return cfg.WindowBits >= 64 &&
		cfg.WindowBits <= 8192 &&
		cfg.WindowBits%64 == 0 &&
		cfg.MaxMatches > 0 &&
		cfg.MaxAdvance != 0 &&
		cfg.BatchLimit > 0 &&
		cfg.MaxRetained > 0 &&
		cfg.ByteBudget > 0
}

func windowLow(high uint64, windowBits int) uint64 {
	if high == 0 {
		return 1
	}
	width := uint64(windowBits)
	if high < width {
		return 1
	}
	return high - width + 1
}

func bitmapPosition(high, nonce uint64) (int, uint) {
	distance := high - nonce
	return int(distance / 64), uint(distance % 64)
}

func matchByteSize(current *replayMatch) int {
	return len(current.id) + len(current.words)*8
}

func popcountWords(words []uint64) int {
	count := 0
	for _, word := range words {
		count += bits.OnesCount64(word)
	}
	return count
}

func advanceBitmapLocked(current *replayMatch, nextHigh uint64, windowBits int) {
	shift := nextHigh - current.high
	if shift >= uint64(windowBits) {
		for index := range current.words {
			current.words[index] = 0
		}
	} else {
		shiftBitmapDistance(current.words, shift)
	}

	current.high = nextHigh
	current.words[0] |= 1
	current.tracked = popcountWords(current.words)
}

// shiftBitmapDistance moves every recorded bit to a larger high-water distance
// by shift bit positions. Word zero contains distance zero, so this is a left
// shift of the little-endian bitmap integer.
func shiftBitmapDistance(bitmap []uint64, shift uint64) {
	if shift == 0 || len(bitmap) == 0 {
		return
	}

	wordShift := int(shift / 64)
	bitShift := uint(shift % 64)
	wordCount := len(bitmap)
	if wordShift >= wordCount {
		for index := range bitmap {
			bitmap[index] = 0
		}
		return
	}

	if bitShift == 0 {
		for word := wordCount - 1; word >= wordShift; word-- {
			bitmap[word] = bitmap[word-wordShift]
		}
		for word := 0; word < wordShift; word++ {
			bitmap[word] = 0
		}
		return
	}

	for word := wordCount - 1; word >= wordShift; word-- {
		source := word - wordShift
		value := bitmap[source] << bitShift
		if source > 0 {
			value |= bitmap[source-1] >> (64 - bitShift)
		}
		bitmap[word] = value
	}
	for word := 0; word < wordShift; word++ {
		bitmap[word] = 0
	}
}

func nextReplayGeneration(current, checkpoint uint64) uint64 {
	larger := current
	if checkpoint > larger {
		larger = checkpoint
	}
	if larger == ^uint64(0) {
		return larger
	}
	return larger + 1
}

func writeSnapshotBytes(buffer *bytes.Buffer, value []byte) {
	buffer.Write(value)
}

func writeSnapshotUint16(buffer *bytes.Buffer, value uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeSnapshotUint64(buffer *bytes.Buffer, value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeSnapshotString(buffer *bytes.Buffer, value string) {
	writeSnapshotUint64(buffer, uint64(len(value)))
	buffer.WriteString(value)
}

func writeSnapshotConfig(buffer *bytes.Buffer, cfg Config) {
	writeSnapshotUint64(buffer, uint64(cfg.WindowBits))
	writeSnapshotUint64(buffer, uint64(cfg.MaxMatches))
	writeSnapshotUint64(buffer, cfg.MaxAdvance)
	writeSnapshotUint64(buffer, uint64(cfg.BatchLimit))
	writeSnapshotUint64(buffer, uint64(cfg.MaxRetained))
	writeSnapshotUint64(buffer, uint64(cfg.ByteBudget))
}

func writeSnapshotStats(buffer *bytes.Buffer, stats Stats) {
	writeSnapshotUint64(buffer, uint64(stats.Matches))
	writeSnapshotUint64(buffer, uint64(stats.Accepted))
	writeSnapshotUint64(buffer, uint64(stats.Replays))
	writeSnapshotUint64(buffer, uint64(stats.Stale))
	writeSnapshotUint64(buffer, uint64(stats.TooFar))
	writeSnapshotUint64(buffer, uint64(stats.Batches))
	writeSnapshotUint64(buffer, uint64(stats.Compacted))
	writeSnapshotUint64(buffer, uint64(stats.Restored))
	writeSnapshotUint64(buffer, uint64(stats.Trimmed))
	writeSnapshotUint64(buffer, uint64(stats.Bytes))
	writeSnapshotUint64(buffer, uint64(stats.MaxWords))
	writeSnapshotUint64(buffer, stats.Generation)
}

func (r *snapshotReader) read(length int) []byte {
	if r.err != nil {
		return nil
	}
	if length < 0 || r.pos > len(r.data) || length > len(r.data)-r.pos {
		r.err = ErrBadSnapshot
		return nil
	}
	value := r.data[r.pos : r.pos+length]
	r.pos += length
	return value
}

func (r *snapshotReader) uint16() uint16 {
	value := r.read(2)
	if value == nil {
		return 0
	}
	return binary.BigEndian.Uint16(value)
}

func (r *snapshotReader) uint64() uint64 {
	value := r.read(8)
	if value == nil {
		return 0
	}
	return binary.BigEndian.Uint64(value)
}

func (r *snapshotReader) string() string {
	length := r.uint64()
	if r.err != nil {
		return ""
	}
	if length > uint64(maxGoInt) || length > uint64(len(r.data)-r.pos) {
		r.err = ErrBadSnapshot
		return ""
	}
	value := r.read(int(length))
	if value == nil {
		return ""
	}
	return string(value)
}

func readSnapshotConfig(reader *snapshotReader) Config {
	return Config{
		WindowBits:  int(reader.uint64()),
		MaxMatches:  int(reader.uint64()),
		MaxAdvance:  reader.uint64(),
		BatchLimit:  int(reader.uint64()),
		MaxRetained: int(reader.uint64()),
		ByteBudget:  int(reader.uint64()),
	}
}

func readSnapshotStats(reader *snapshotReader) Stats {
	return Stats{
		Matches:    int(reader.uint64()),
		Accepted:   int(reader.uint64()),
		Replays:    int(reader.uint64()),
		Stale:      int(reader.uint64()),
		TooFar:     int(reader.uint64()),
		Batches:    int(reader.uint64()),
		Compacted:  int(reader.uint64()),
		Restored:   int(reader.uint64()),
		Trimmed:    int(reader.uint64()),
		Bytes:      int(reader.uint64()),
		MaxWords:   int(reader.uint64()),
		Generation: reader.uint64(),
	}
}

func decodeReplaySnapshot(data []byte) (*replaySnapshot, error) {
	if len(data) < crc32.Size {
		return nil, ErrBadSnapshot
	}

	payload := data[:len(data)-crc32.Size]
	expectedCRC := binary.BigEndian.Uint32(data[len(data)-crc32.Size:])
	if crc32.ChecksumIEEE(payload) != expectedCRC {
		return nil, ErrBadSnapshot
	}

	reader := &snapshotReader{data: payload}
	magic := reader.read(len(replaySnapshotMagic))
	if reader.err != nil || string(magic) != replaySnapshotMagic {
		return nil, ErrBadSnapshot
	}
	if reader.uint16() != replaySnapshotVersion || reader.err != nil {
		return nil, ErrBadSnapshot
	}

	cfg := readSnapshotConfig(reader)
	if reader.err != nil || !validReplayConfig(cfg) {
		return nil, ErrBadSnapshot
	}
	generation := reader.uint64()
	stats := readSnapshotStats(reader)
	if reader.err != nil || !validSnapshotStats(stats) {
		return nil, ErrBadSnapshot
	}
	lruClock := reader.uint64()
	matchCount := reader.uint64()
	if reader.err != nil || matchCount > uint64(len(payload)) {
		return nil, ErrBadSnapshot
	}

	matches := make(map[string]*replayMatch, matchCount)
	totalBytes := 0
	for index := uint64(0); index < matchCount; index++ {
		matchID := reader.string()
		high := reader.uint64()
		trackedEncoded := reader.uint64()
		wordCountEncoded := reader.uint64()
		if reader.err != nil || matchID == "" {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := matches[matchID]; duplicate {
			return nil, ErrBadSnapshot
		}
		if wordCountEncoded != uint64(cfg.WindowBits/64) || wordCountEncoded > uint64(maxGoInt) {
			return nil, ErrBadSnapshot
		}
		wordCount := int(wordCountEncoded)
		words := make([]uint64, wordCount)
		for wordIndex := range words {
			words[wordIndex] = reader.uint64()
		}
		lastUsed := reader.uint64()
		if reader.err != nil {
			return nil, ErrBadSnapshot
		}

		tracked := popcountWords(words)
		if trackedEncoded > uint64(wordCount*64) || uint64(tracked) != trackedEncoded {
			return nil, ErrBadSnapshot
		}

		low := windowLow(high, cfg.WindowBits)
		for wordIndex, word := range words {
			for bit := uint(0); bit < 64; bit++ {
				if word&(uint64(1)<<bit) == 0 {
					continue
				}
				distance := uint64(wordIndex*64) + uint64(bit)
				if distance >= uint64(cfg.WindowBits) || distance > high || high-distance < low {
					return nil, ErrBadSnapshot
				}
			}
		}

		current := &replayMatch{
			id:       matchID,
			high:     high,
			words:    words,
			tracked:  tracked,
			lastUsed: lastUsed,
		}
		matches[matchID] = current
		totalBytes += matchByteSize(current)
	}

	if reader.err != nil || reader.pos != len(payload) || stats.Bytes != totalBytes || stats.Matches != len(matches) {
		return nil, ErrBadSnapshot
	}

	return &replaySnapshot{
		cfg:        cfg,
		generation: generation,
		stats:      stats,
		lruClock:   lruClock,
		matches:    matches,
	}, nil
}

func validSnapshotStats(stats Stats) bool {
	return stats.Matches >= 0 &&
		stats.Accepted >= 0 &&
		stats.Replays >= 0 &&
		stats.Stale >= 0 &&
		stats.TooFar >= 0 &&
		stats.Batches >= 0 &&
		stats.Compacted >= 0 &&
		stats.Restored >= 0 &&
		stats.Trimmed >= 0 &&
		stats.Bytes >= 0 &&
		stats.MaxWords >= 0 &&
		stats.MaxWords <= 2
}

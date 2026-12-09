package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering sessions, classifying sequence numbers,
// rotating keys and restoring replay state.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid replay window configuration")
	ErrSessionExists   = errors.New("session already registered")
	ErrSessionUnknown  = errors.New("session not registered")
	ErrSessionLimit    = errors.New("session limit exceeded")
	ErrInvalidSequence = errors.New("sequence number invalid")
	ErrKeyEpoch        = errors.New("key epoch must increase")
	ErrBadSnapshot     = errors.New("snapshot rejected")
)

const (
	// MaxReplayWindowBits is the largest accepted anti-replay bitmap width.
	MaxReplayWindowBits = 65536
	// MaxReplaySessions is the largest accepted number of tracked sessions.
	MaxReplaySessions = 1 << 20
)

// esnWireSpan is the modulus of the 32-bit wire sequence carried by a
// non-extended session. Extended sequence numbers grow above this span when
// the wire counter wraps.
const esnWireSpan uint64 = 1 << 32

// snapshotMagic prefixes every serialised window set.
const snapshotMagic = "ESNR"

// snapshotVersion is the only accepted snapshot layout version.
const snapshotVersion uint16 = 1

// ESNReplayConfig bounds one anti-replay window set. WindowSize is the number
// of distinct sequence numbers covered by each sliding window and must be
// between 1 and MaxReplayWindowBits. MaxSessions is the hard cap on registered
// receive sessions and must be between 1 and MaxReplaySessions.
type ESNReplayConfig struct {
	WindowSize  int
	MaxSessions int
}

// ReplayVerdict is the classification of one received sequence number.
type ReplayVerdict int

const (
	// VerdictAccept means the sequence number is fresh and the window may move.
	VerdictAccept ReplayVerdict = iota
	// VerdictDuplicate means the sequence number was already received and is
	// still inside the window.
	VerdictDuplicate
	// VerdictStale means the sequence number is older than the window or
	// belongs to a pre-wrap range that is no longer tracked.
	VerdictStale
)

// String renders a verdict for diagnostics.
func (v ReplayVerdict) String() string {
	switch v {
	case VerdictAccept:
		return "accept"
	case VerdictDuplicate:
		return "duplicate"
	case VerdictStale:
		return "stale"
	default:
		return "unknown"
	}
}

// ESNReplayState is a read-only view of one session. MaxSeq is the highest
// accepted sequence expressed in the extended 64-bit space, so a 32-bit
// session that wrapped the wire sequence continues above 2^32. SeenSeqs lists
// the accepted sequence numbers still covered by the current window in
// ascending order. Per-session counters are cumulative across key rotations.
type ESNReplayState struct {
	SessionID  string
	ESN        bool
	KeyEpoch   uint64
	MaxSeq     uint64
	WindowSize int
	SeenSeqs   []uint64
	Accepted   uint64
	Duplicates uint64
	Stale      uint64
	Rotations  uint64
}

// ESNReplayStats reports window-set counters. Sessions is the number of
// currently registered sessions; the remaining counters are cumulative.
type ESNReplayStats struct {
	Sessions   int
	Accepted   uint64
	Duplicates uint64
	Stale      uint64
	Rotations  uint64
}

// IPsecESNReplayWindow tracks anti-replay windows for IPsec receive sessions
// that use either 32-bit or 64-bit extended sequence numbers. It owns session
// registration, sequence classification, sliding-window advancement, key
// rotation resets, bounded storage and snapshot restore.
//
// A single mutex serialises every operation on the window set, so receive,
// probe, rotation, snapshot and restore are linearised in one critical section.
// Each session owns a fixed-width bitmap indexed by the distance from its
// highest accepted extended sequence.
type IPsecESNReplayWindow struct {
	mu       sync.Mutex
	cfg      ESNReplayConfig
	sessions map[string]*esnSession
}

// esnSession is the mutable per-session replay state. The bitmap bit at
// position p (0 <= p < windowSize) is set exactly when the extended sequence
// maxSeq-p has been accepted and is still covered by the window.
type esnSession struct {
	id         string
	esn        bool
	epoch      uint64
	maxSeq     uint64
	windowSize int
	bitmap     []uint64
	accepted   uint64
	duplicates uint64
	stale      uint64
	rotations  uint64
}

// NewIPsecESNReplayWindow returns an empty window set. The configuration is
// validated when a session is registered.
func NewIPsecESNReplayWindow(cfg ESNReplayConfig) *IPsecESNReplayWindow {
	return &IPsecESNReplayWindow{
		cfg:      cfg,
		sessions: make(map[string]*esnSession),
	}
}

// Config returns the window-set configuration.
func (w *IPsecESNReplayWindow) Config() ESNReplayConfig {
	return w.cfg
}

// validConfig reports whether cfg can back a window set.
func validConfig(cfg ESNReplayConfig) bool {
	return cfg.WindowSize >= 1 && cfg.WindowSize <= MaxReplayWindowBits &&
		cfg.MaxSessions >= 1 && cfg.MaxSessions <= MaxReplaySessions
}

// bitmapWords returns the number of uint64 words needed for width bits.
func bitmapWords(width int) int {
	return (width + 63) / 64
}

// bitmapGet reports whether bit pos is set.
func bitmapGet(bm []uint64, pos int) bool {
	return bm[pos>>6]&(uint64(1)<<(uint(pos)&63)) != 0
}

// bitmapSet sets bit pos.
func bitmapSet(bm []uint64, pos int) {
	bm[pos>>6] |= uint64(1) << (uint(pos) & 63)
}

// bitmapClear zeroes the whole bitmap.
func bitmapClear(bm []uint64) {
	for index := range bm {
		bm[index] = 0
	}
}

// shiftBitmapLeft moves every set bit from position p to p+delta, dropping
// positions at or beyond width. Positions grow with sequence age because the
// bitmap is indexed by maxSeq-seq; advancing maxSeq therefore shifts bits toward
// higher positions. The shift is performed in place from high words down so
// source words are never overwritten before they are read.
func shiftBitmapLeft(bm []uint64, delta, width int) {
	if delta <= 0 {
		return
	}
	if delta >= width {
		bitmapClear(bm)
		return
	}
	wordShift := delta / 64
	bitShift := uint(delta % 64)
	words := len(bm)
	if bitShift == 0 {
		for word := words - 1; word >= wordShift; word-- {
			bm[word] = bm[word-wordShift]
		}
		for word := 0; word < wordShift && word < words; word++ {
			bm[word] = 0
		}
	} else {
		for word := words - 1; word >= wordShift; word-- {
			source := word - wordShift
			value := bm[source] << bitShift
			if source-1 >= 0 {
				value |= bm[source-1] >> (64 - bitShift)
			}
			bm[word] = value
		}
		for word := 0; word < wordShift && word < words; word++ {
			bm[word] = 0
		}
	}
	if remainder := width % 64; remainder != 0 {
		bm[words-1] &= (uint64(1) << uint(remainder)) - 1
	}
}

// absUint64 returns |a-b| without signed arithmetic.
func absUint64(a, b uint64) uint64 {
	if a >= b {
		return a - b
	}
	return b - a
}

// validateWire checks the API-level wire range for this session. Sequence
// zero is never valid; a 32-bit session only carries values below 2^32.
func (s *esnSession) validateWire(seq uint64) error {
	if seq == 0 {
		return ErrInvalidSequence
	}
	if !s.esn && seq > math.MaxUint32 {
		return ErrInvalidSequence
	}
	return nil
}

// expandWire maps a wire sequence to the extended 64-bit space used by the
// shared window bitmap. A 64-bit ESN session already carries the full extended
// value. For a 32-bit session the low 32 bits are combined with the high half
// of the current maximum and the adjacent wrap epochs are considered; the
// candidate closest to the tracked maximum is the one inside (or just beyond)
// the current window span. The window width is at most 65536, far smaller than
// 2^32, so wrap-adjacent samples are resolved unambiguously and the same wire
// value keeps expanding to the same extended sequence across a wrap transition.
func (s *esnSession) expandWire(wire uint64) uint64 {
	if s.esn {
		return wire
	}
	low := uint32(wire)
	if s.maxSeq == 0 {
		return uint64(low)
	}
	maxHigh := s.maxSeq >> 32
	sameEpoch := (maxHigh << 32) | uint64(low)

	best := sameEpoch
	bestDistance := absUint64(sameEpoch, s.maxSeq)

	if sameEpoch >= esnWireSpan {
		previousEpoch := sameEpoch - esnWireSpan
		if distance := absUint64(previousEpoch, s.maxSeq); distance < bestDistance {
			best = previousEpoch
			bestDistance = distance
		}
	}
	if sameEpoch <= math.MaxUint64-esnWireSpan {
		nextEpoch := sameEpoch + esnWireSpan
		if distance := absUint64(nextEpoch, s.maxSeq); distance < bestDistance {
			best = nextEpoch
			bestDistance = distance
		}
	}
	return best
}

// classify applies the strict sliding-window rule to an already expanded
// sequence. It is pure: it never mutates the session.
func (s *esnSession) classify(extended uint64) ReplayVerdict {
	if s.maxSeq == 0 || extended > s.maxSeq {
		return VerdictAccept
	}
	offset := s.maxSeq - extended
	if offset >= uint64(s.windowSize) {
		return VerdictStale
	}
	if bitmapGet(s.bitmap, int(offset)) {
		return VerdictDuplicate
	}
	return VerdictAccept
}

// recordAccept commits a fresh sequence into the bitmap and advances the
// window maximum. Callers must hold the window mutex.
func (s *esnSession) recordAccept(extended uint64) {
	if s.maxSeq == 0 {
		s.maxSeq = extended
		bitmapClear(s.bitmap)
		bitmapSet(s.bitmap, 0)
		return
	}
	if extended > s.maxSeq {
		delta := extended - s.maxSeq
		if delta >= uint64(s.windowSize) {
			bitmapClear(s.bitmap)
		} else {
			shiftBitmapLeft(s.bitmap, int(delta), s.windowSize)
		}
		s.maxSeq = extended
		bitmapSet(s.bitmap, 0)
		return
	}
	offset := s.maxSeq - extended
	bitmapSet(s.bitmap, int(offset))
}

// seenSequences returns the tracked sequences in ascending order.
func (s *esnSession) seenSequences() []uint64 {
	if s.maxSeq == 0 {
		return []uint64{}
	}
	seen := make([]uint64, 0)
	for pos := s.windowSize - 1; pos >= 0; pos-- {
		if bitmapGet(s.bitmap, pos) {
			seen = append(seen, s.maxSeq-uint64(pos))
		}
	}
	return seen
}

// snapshotView builds a deep copy of the session state. Callers hold the lock.
func (s *esnSession) snapshotView() ESNReplayState {
	return ESNReplayState{
		SessionID:  s.id,
		ESN:        s.esn,
		KeyEpoch:   s.epoch,
		MaxSeq:     s.maxSeq,
		WindowSize: s.windowSize,
		SeenSeqs:   s.seenSequences(),
		Accepted:   s.accepted,
		Duplicates: s.duplicates,
		Stale:      s.stale,
		Rotations:  s.rotations,
	}
}

// RegisterSession adds one receive session. The identifier must be non-blank;
// a 32-bit session rejects wire sequence numbers above 2^32-1 while a 64-bit
// extended session accepts the full range. Registration fails when the
// configuration is invalid, the identifier is already tracked or the session
// cap is reached.
func (w *IPsecESNReplayWindow) RegisterSession(sessionID string, esn bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if strings.TrimSpace(sessionID) == "" {
		return ErrInvalidRequest
	}
	if !validConfig(w.cfg) {
		return ErrInvalidConfig
	}
	if _, exists := w.sessions[sessionID]; exists {
		return ErrSessionExists
	}
	if len(w.sessions) >= w.cfg.MaxSessions {
		return ErrSessionLimit
	}
	w.sessions[sessionID] = &esnSession{
		id:         sessionID,
		esn:        esn,
		epoch:      1,
		windowSize: w.cfg.WindowSize,
		bitmap:     make([]uint64, bitmapWords(w.cfg.WindowSize)),
	}
	return nil
}

// RemoveSession drops one registered session and its sliding window.
func (w *IPsecESNReplayWindow) RemoveSession(sessionID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if strings.TrimSpace(sessionID) == "" {
		return ErrInvalidRequest
	}
	if _, exists := w.sessions[sessionID]; !exists {
		return ErrSessionUnknown
	}
	delete(w.sessions, sessionID)
	return nil
}

// Receive classifies one wire sequence number and, when it is fresh, advances
// the sliding window and records the number as seen. Sequence number zero is
// always invalid. Duplicate and stale samples do not change the window.
func (w *IPsecESNReplayWindow) Receive(sessionID string, seq uint64) (ReplayVerdict, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	session, exists := w.sessions[sessionID]
	if !exists {
		return VerdictStale, ErrSessionUnknown
	}
	if err := session.validateWire(seq); err != nil {
		return VerdictStale, err
	}

	extended := session.expandWire(seq)
	verdict := session.classify(extended)
	switch verdict {
	case VerdictAccept:
		session.recordAccept(extended)
		session.accepted++
	case VerdictDuplicate:
		session.duplicates++
	case VerdictStale:
		session.stale++
	}
	return verdict, nil
}

// Check classifies one wire sequence number against the current window without
// changing any session state or counter.
func (w *IPsecESNReplayWindow) Check(sessionID string, seq uint64) (ReplayVerdict, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	session, exists := w.sessions[sessionID]
	if !exists {
		return VerdictStale, ErrSessionUnknown
	}
	if err := session.validateWire(seq); err != nil {
		return VerdictStale, err
	}
	return session.classify(session.expandWire(seq)), nil
}

// RotateKey starts a new key epoch for one session. The epoch must be strictly
// greater than the current epoch; rotation resets the sliding window and the
// per-window seen set while keeping cumulative session counters.
func (w *IPsecESNReplayWindow) RotateKey(sessionID string, epoch uint64) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	session, exists := w.sessions[sessionID]
	if !exists {
		return ErrSessionUnknown
	}
	if epoch <= session.epoch {
		return ErrKeyEpoch
	}
	session.epoch = epoch
	session.rotations++
	session.maxSeq = 0
	bitmapClear(session.bitmap)
	return nil
}

// State returns a copy of one session view, or false when the session is not
// registered. Mutating the returned slice must not affect the window.
func (w *IPsecESNReplayWindow) State(sessionID string) (ESNReplayState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	session, exists := w.sessions[sessionID]
	if !exists {
		return ESNReplayState{}, false
	}
	return session.snapshotView(), true
}

// Sessions returns the registered session identifiers in ascending order.
func (w *IPsecESNReplayWindow) Sessions() []string {
	w.mu.Lock()
	defer w.mu.Unlock()

	identifiers := make([]string, 0, len(w.sessions))
	for identifier := range w.sessions {
		identifiers = append(identifiers, identifier)
	}
	sort.Strings(identifiers)
	return identifiers
}

// Stats reports current session count and cumulative classification counters.
func (w *IPsecESNReplayWindow) Stats() ESNReplayStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := ESNReplayStats{Sessions: len(w.sessions)}
	for _, session := range w.sessions {
		stats.Accepted += session.accepted
		stats.Duplicates += session.duplicates
		stats.Stale += session.stale
		stats.Rotations += session.rotations
	}
	return stats
}

// snapWriter emits the big-endian snapshot layout.
type snapWriter struct {
	buffer bytes.Buffer
}

func (p *snapWriter) writeUint8(value uint8) {
	p.buffer.WriteByte(value)
}

func (p *snapWriter) writeUint16(value uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	p.buffer.Write(encoded[:])
}

func (p *snapWriter) writeUint32(value uint32) {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], value)
	p.buffer.Write(encoded[:])
}

func (p *snapWriter) writeUint64(value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	p.buffer.Write(encoded[:])
}

func (p *snapWriter) writeIdentifier(identifier string) {
	p.writeUint32(uint32(len(identifier)))
	p.buffer.WriteString(identifier)
}

// snapReader bounds every decode read so truncated or malformed payloads fail
// instead of panicking.
type snapReader struct {
	data []byte
	pos  int
}

func (r *snapReader) take(length int) ([]byte, error) {
	if length < 0 || r.pos+length > len(r.data) || r.pos+length < r.pos {
		return nil, ErrBadSnapshot
	}
	chunk := r.data[r.pos : r.pos+length]
	r.pos += length
	return chunk, nil
}

func (r *snapReader) readUint8() (uint8, error) {
	chunk, err := r.take(1)
	if err != nil {
		return 0, err
	}
	return chunk[0], nil
}

func (r *snapReader) readUint16() (uint16, error) {
	chunk, err := r.take(2)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(chunk), nil
}

func (r *snapReader) readUint32() (uint32, error) {
	chunk, err := r.take(4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(chunk), nil
}

func (r *snapReader) readUint64() (uint64, error) {
	chunk, err := r.take(8)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(chunk), nil
}

func (r *snapReader) readIdentifier() (string, error) {
	length, err := r.readUint32()
	if err != nil {
		return "", err
	}
	chunk, err := r.take(int(length))
	if err != nil {
		return "", err
	}
	return string(chunk), nil
}

// Snapshot serialises the registered sessions, their sliding windows, key
// epochs and cumulative counters. The configuration is embedded so a restore
// can reject an incompatible receiver.
func (w *IPsecESNReplayWindow) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	identifiers := make([]string, 0, len(w.sessions))
	for identifier := range w.sessions {
		identifiers = append(identifiers, identifier)
	}
	sort.Strings(identifiers)

	writer := snapWriter{}
	writer.buffer.WriteString(snapshotMagic)
	writer.writeUint16(snapshotVersion)
	writer.writeUint64(uint64(w.cfg.WindowSize))
	writer.writeUint64(uint64(w.cfg.MaxSessions))
	writer.writeUint32(uint32(len(identifiers)))

	for _, identifier := range identifiers {
		session := w.sessions[identifier]
		writer.writeIdentifier(session.id)
		if session.esn {
			writer.writeUint8(1)
		} else {
			writer.writeUint8(0)
		}
		writer.writeUint64(session.epoch)
		writer.writeUint64(session.maxSeq)
		writer.writeUint64(uint64(session.windowSize))
		writer.writeUint64(session.accepted)
		writer.writeUint64(session.duplicates)
		writer.writeUint64(session.stale)
		writer.writeUint64(session.rotations)
		writer.writeUint32(uint32(len(session.bitmap)))
		for _, word := range session.bitmap {
			writer.writeUint64(word)
		}
	}

	body := writer.buffer.Bytes()
	payload := make([]byte, 0, len(body)+4)
	payload = append(payload, body...)
	var checksum [4]byte
	binary.BigEndian.PutUint32(checksum[:], crc32.ChecksumIEEE(body))
	payload = append(payload, checksum[:]...)
	return payload, nil
}

// validateDecodedBitmap checks bitmap shape and internal consistency so a
// corrupted snapshot can never install a window whose offsets disagree with
// its maximum sequence.
func validateDecodedBitmap(bitmap []uint64, width int, maxSeq uint64) bool {
	if width < 1 || width > MaxReplayWindowBits || len(bitmap) != bitmapWords(width) {
		return false
	}
	if remainder := width % 64; remainder != 0 {
		reserved := (uint64(1) << uint(remainder)) - 1
		if bitmap[len(bitmap)-1]&^reserved != 0 {
			return false
		}
	}
	if maxSeq == 0 {
		for _, word := range bitmap {
			if word != 0 {
				return false
			}
		}
		return true
	}
	if !bitmapGet(bitmap, 0) {
		return false
	}
	for pos := 0; pos < width; pos++ {
		if bitmapGet(bitmap, pos) && uint64(pos) >= maxSeq {
			return false
		}
	}
	return true
}

// decodeSnapshot fully parses and validates a payload against the receiver
// configuration without touching live state.
func decodeSnapshot(data []byte, wantConfig ESNReplayConfig) (map[string]*esnSession, error) {
	if len(data) < 4 {
		return nil, ErrBadSnapshot
	}
	body := data[:len(data)-4]
	wantChecksum := binary.BigEndian.Uint32(data[len(data)-4:])
	if crc32.ChecksumIEEE(body) != wantChecksum {
		return nil, ErrBadSnapshot
	}

	reader := snapReader{data: body}
	magic, err := reader.take(len(snapshotMagic))
	if err != nil || string(magic) != snapshotMagic {
		return nil, ErrBadSnapshot
	}
	version, err := reader.readUint16()
	if err != nil || version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	windowSize64, err := reader.readUint64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	maxSessions64, err := reader.readUint64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	if windowSize64 != uint64(wantConfig.WindowSize) || maxSessions64 != uint64(wantConfig.MaxSessions) {
		return nil, ErrBadSnapshot
	}
	embeddedConfig := ESNReplayConfig{WindowSize: int(windowSize64), MaxSessions: int(maxSessions64)}
	if !validConfig(embeddedConfig) {
		return nil, ErrBadSnapshot
	}

	sessionCount, err := reader.readUint32()
	if err != nil || sessionCount > uint32(embeddedConfig.MaxSessions) {
		return nil, ErrBadSnapshot
	}

	restored := make(map[string]*esnSession, sessionCount)
	for index := uint32(0); index < sessionCount; index++ {
		identifier, err := reader.readIdentifier()
		if err != nil || strings.TrimSpace(identifier) == "" {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := restored[identifier]; duplicate {
			return nil, ErrBadSnapshot
		}
		esnFlag, err := reader.readUint8()
		if err != nil || esnFlag > 1 {
			return nil, ErrBadSnapshot
		}
		epoch, err := reader.readUint64()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		maxSeq, err := reader.readUint64()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		sessionWindow64, err := reader.readUint64()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		if sessionWindow64 != windowSize64 {
			return nil, ErrBadSnapshot
		}
		accepted, err := reader.readUint64()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		duplicates, err := reader.readUint64()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		stale, err := reader.readUint64()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		rotations, err := reader.readUint64()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		wordCount, err := reader.readUint32()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		width := int(sessionWindow64)
		if int(wordCount) != bitmapWords(width) {
			return nil, ErrBadSnapshot
		}
		bitmap := make([]uint64, wordCount)
		for wordIndex := range bitmap {
			word, err := reader.readUint64()
			if err != nil {
				return nil, ErrBadSnapshot
			}
			bitmap[wordIndex] = word
		}
		if !validateDecodedBitmap(bitmap, width, maxSeq) {
			return nil, ErrBadSnapshot
		}
		restored[identifier] = &esnSession{
			id:         identifier,
			esn:        esnFlag == 1,
			epoch:      epoch,
			maxSeq:     maxSeq,
			windowSize: width,
			bitmap:     bitmap,
			accepted:   accepted,
			duplicates: duplicates,
			stale:      stale,
			rotations:  rotations,
		}
	}
	if reader.pos != len(reader.data) {
		return nil, ErrBadSnapshot
	}
	return restored, nil
}

// Restore replaces the window-set state from a snapshot. Empty, malformed,
// truncated or configuration-incompatible payloads are rejected with
// ErrBadSnapshot and leave the current state unchanged. The payload is fully
// decoded and validated into a fresh map before the live state is swapped.
func (w *IPsecESNReplayWindow) Restore(data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	restored, err := decodeSnapshot(data, w.cfg)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	w.sessions = restored
	return nil
}

// CombineESN joins the high and low 32-bit halves of an extended sequence
// number.
func CombineESN(high, low uint32) uint64 {
	return (uint64(high) << 32) | uint64(low)
}

// SplitESN separates an extended sequence number into its high and low 32-bit
// halves.
func SplitESN(value uint64) (high, low uint32) {
	return uint32(value >> 32), uint32(value)
}

// MaxWireSequence reports the largest valid wire sequence number for a 32-bit
// session (2^32-1) or a 64-bit extended session (2^64-1). Sequence number zero
// is never valid.
func MaxWireSequence(esn bool) uint64 {
	if esn {
		return math.MaxUint64
	}
	return math.MaxUint32
}

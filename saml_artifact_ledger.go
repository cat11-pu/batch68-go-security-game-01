package task

import (
	"bytes"
	"container/heap"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
)

// Errors reported by the artifact ledger.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrArtifactExists   = errors.New("artifact already issued")
	ErrArtifactMissing  = errors.New("artifact not found")
	ErrArtifactExpired  = errors.New("artifact expired")
	ErrArtifactConsumed = errors.New("artifact already redeemed")
	ErrArtifactBudget   = errors.New("artifact budget exhausted")
	ErrSubjectBudget    = errors.New("subject budget exhausted")
	ErrByteBudget       = errors.New("byte budget exhausted")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

// Reasons recorded on redemption verdicts.
const (
	ReasonRedeemed = "redeemed"
	ReasonConsumed = "consumed"
	ReasonExpired  = "expired"
	ReasonMissing  = "missing"
)

const (
	snapshotMagic   = "SAMLARTL"
	snapshotVersion = uint16(1)
)

// Config bounds one artifact ledger instance.
type Config struct {
	MaxArtifacts  int
	ArtifactTTL   uint64
	BatchLimit    int
	MaxRetained   int
	ByteBudget    int
	MaxPerSubject int
}

// Stats counts the activity of one artifact ledger instance.
type Stats struct {
	Artifacts  int
	Issued     int
	Redeemed   int
	Replays    int
	Expired    int
	Revoked    int
	Compacted  int
	Trimmed    int
	Restored   int
	Bytes      int
	MaxScanned int
	Generation uint64
}

// ArtifactInfo is the externally visible state of one issued artifact.
type ArtifactInfo struct {
	ArtifactID string
	SubjectID  string
	Consumed   bool
	IssuedAt   uint64
	ExpiresAt  uint64
	Generation uint64
	Bytes      int
}

// RedeemVerdict is the disposition of one artifact redemption.
type RedeemVerdict struct {
	ArtifactID string
	Accepted   bool
	Reason     string
	SubjectID  string
	Consumed   int
	Scanned    int
}

// BatchVerdict summarises one batch of redemptions. Scanned is the largest
// number of artifact records examined by any single redemption in the batch.
type BatchVerdict struct {
	Redeemed int
	Missing  int
	Expired  int
	Replays  int
	Verdicts []RedeemVerdict
	Scanned  int
}

// ExpireResult reports one expiry pass. Freed is the number of bytes released.
type ExpireResult struct {
	Removed   int
	Remaining int
	Freed     int
	Scanned   int
}

// Compaction reports a compaction of the one-time ledger.
type Compaction struct {
	Artifacts int
	Before    int
	After     int
	Freed     int
}

// Witness is the visible marker of one checkpoint.
type Witness struct {
	Generation uint64
	Artifacts  int
	Redeemed   int
	Tracked    int
}

// ArtifactLedger keeps the issued artifacts of every subject and a one-time
// consumption ledger over the same artifacts.
type ArtifactLedger struct {
	mu         sync.Mutex
	cfg        Config
	generation uint64
	artifacts  map[string]*samlArtifact
	subjects   map[string][]string
	expiry     expiryHeap
	mark       Witness
	hasMark    bool
	stats      Stats
}

// samlArtifact is the shared credential and one-time redemption record.
type samlArtifact struct {
	id         string
	subject    string
	consumed   bool
	issuedAt   uint64
	expiresAt  uint64
	seenAt     uint64
	generation uint64
	bytes      int
	subjectPos int
	heapIndex  int
}

type expiryHeap []*samlArtifact

func (h expiryHeap) Len() int { return len(h) }

func (h expiryHeap) Less(i, j int) bool {
	if h[i].expiresAt != h[j].expiresAt {
		return h[i].expiresAt < h[j].expiresAt
	}
	return h[i].id < h[j].id
}

func (h expiryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}

func (h *expiryHeap) Push(value any) {
	artifact := value.(*samlArtifact)
	artifact.heapIndex = len(*h)
	*h = append(*h, artifact)
}

func (h *expiryHeap) Pop() any {
	old := *h
	last := len(old) - 1
	artifact := old[last]
	old[last] = nil
	artifact.heapIndex = -1
	*h = old[:last]
	return artifact
}

type snapshotReader struct {
	data []byte
	pos  int
	err  error
}

type decodedSnapshot struct {
	cfg        Config
	generation uint64
	stats      Stats
	artifacts  map[string]*samlArtifact
}

// NewArtifactLedger builds an empty artifact ledger with the given bounds.
func NewArtifactLedger(cfg Config) *ArtifactLedger {
	return &ArtifactLedger{
		cfg:        cfg,
		generation: 1,
		artifacts:  make(map[string]*samlArtifact),
		subjects:   make(map[string][]string),
		expiry:     make(expiryHeap, 0),
		stats:      Stats{Generation: 1},
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxArtifacts > 0 &&
		cfg.ArtifactTTL > 0 &&
		cfg.BatchLimit > 0 &&
		cfg.MaxRetained > 0 &&
		cfg.ByteBudget > 0 &&
		cfg.MaxPerSubject > 0
}

func addTick(base, delta uint64) uint64 {
	if delta > ^uint64(0)-base {
		return ^uint64(0)
	}
	return base + delta
}

func artifactByteCount(artifactID, subjectID string) int {
	return len(artifactID) + len(subjectID)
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

func (r *snapshotReader) uint16Value() uint16 {
	value := r.read(2)
	if value == nil {
		return 0
	}
	return binary.BigEndian.Uint16(value)
}

func (r *snapshotReader) uint64Value() uint64 {
	value := r.read(8)
	if value == nil {
		return 0
	}
	return binary.BigEndian.Uint64(value)
}

func (r *snapshotReader) stringValue() string {
	length := r.uint64Value()
	if r.err != nil {
		return ""
	}
	const maxInt = uint64(^uint(0) >> 1)
	if length > maxInt || length > uint64(len(r.data)-r.pos) {
		r.err = ErrBadSnapshot
		return ""
	}
	value := r.read(int(length))
	if value == nil {
		return ""
	}
	return string(value)
}

func writeUint16(buffer *bytes.Buffer, value uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeUint64(buffer *bytes.Buffer, value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeString(buffer *bytes.Buffer, value string) {
	writeUint64(buffer, uint64(len(value)))
	buffer.WriteString(value)
}

func writeConfig(buffer *bytes.Buffer, cfg Config) {
	writeUint64(buffer, uint64(cfg.MaxArtifacts))
	writeUint64(buffer, cfg.ArtifactTTL)
	writeUint64(buffer, uint64(cfg.BatchLimit))
	writeUint64(buffer, uint64(cfg.MaxRetained))
	writeUint64(buffer, uint64(cfg.ByteBudget))
	writeUint64(buffer, uint64(cfg.MaxPerSubject))
}

func readConfig(reader *snapshotReader) Config {
	return Config{
		MaxArtifacts:  int(reader.uint64Value()),
		ArtifactTTL:   reader.uint64Value(),
		BatchLimit:    int(reader.uint64Value()),
		MaxRetained:   int(reader.uint64Value()),
		ByteBudget:    int(reader.uint64Value()),
		MaxPerSubject: int(reader.uint64Value()),
	}
}

func writeStats(buffer *bytes.Buffer, stats Stats) {
	writeUint64(buffer, uint64(stats.Artifacts))
	writeUint64(buffer, uint64(stats.Issued))
	writeUint64(buffer, uint64(stats.Redeemed))
	writeUint64(buffer, uint64(stats.Replays))
	writeUint64(buffer, uint64(stats.Expired))
	writeUint64(buffer, uint64(stats.Revoked))
	writeUint64(buffer, uint64(stats.Compacted))
	writeUint64(buffer, uint64(stats.Trimmed))
	writeUint64(buffer, uint64(stats.Restored))
	writeUint64(buffer, uint64(stats.Bytes))
	writeUint64(buffer, uint64(stats.MaxScanned))
	writeUint64(buffer, stats.Generation)
}

func readStats(reader *snapshotReader) Stats {
	return Stats{
		Artifacts:  int(reader.uint64Value()),
		Issued:     int(reader.uint64Value()),
		Redeemed:   int(reader.uint64Value()),
		Replays:    int(reader.uint64Value()),
		Expired:    int(reader.uint64Value()),
		Revoked:    int(reader.uint64Value()),
		Compacted:  int(reader.uint64Value()),
		Trimmed:    int(reader.uint64Value()),
		Restored:   int(reader.uint64Value()),
		Bytes:      int(reader.uint64Value()),
		MaxScanned: int(reader.uint64Value()),
		Generation: reader.uint64Value(),
	}
}

// Config returns the bounds the instance was built with.
func (l *ArtifactLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// Configure replaces the bounds after validating them.
func (l *ArtifactLedger) Configure(cfg Config) error {
	if !validConfig(cfg) {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = cfg
	return nil
}

func (l *ArtifactLedger) noteScannedLocked(scanned int) {
	if scanned > l.stats.MaxScanned {
		l.stats.MaxScanned = scanned
	}
}

func (l *ArtifactLedger) witnessLocked() Witness {
	return Witness{
		Generation: l.generation,
		Artifacts:  len(l.artifacts),
		Redeemed:   l.stats.Redeemed,
		Tracked:    len(l.artifacts),
	}
}

func (l *ArtifactLedger) removeSubjectMemberLocked(artifact *samlArtifact) {
	group := l.subjects[artifact.subject]
	position := artifact.subjectPos
	if position < 0 || position >= len(group) || group[position] != artifact.id {
		position = -1
		for index, candidate := range group {
			if candidate == artifact.id {
				position = index
				break
			}
		}
	}
	if position < 0 {
		return
	}

	last := len(group) - 1
	if position != last {
		movedID := group[last]
		group[position] = movedID
		if moved := l.artifacts[movedID]; moved != nil && moved.subject == artifact.subject {
			moved.subjectPos = position
		}
	}
	group[last] = ""
	group = group[:last]
	if len(group) == 0 {
		delete(l.subjects, artifact.subject)
	} else {
		l.subjects[artifact.subject] = group
	}
	artifact.subjectPos = -1
}

// unlinkArtifactLocked removes one record from every index and accounting
// structure. The caller must hold l.mu.
func (l *ArtifactLedger) unlinkArtifactLocked(artifactID string) *samlArtifact {
	artifact := l.artifacts[artifactID]
	if artifact == nil {
		return nil
	}
	if artifact.heapIndex >= 0 {
		heap.Remove(&l.expiry, artifact.heapIndex)
	}
	delete(l.artifacts, artifactID)
	l.removeSubjectMemberLocked(artifact)
	l.stats.Bytes -= artifact.bytes
	l.stats.Artifacts = len(l.artifacts)
	return artifact
}

func (l *ArtifactLedger) issueLocked(artifactID, subjectID string, at uint64) error {
	if _, exists := l.artifacts[artifactID]; exists {
		return ErrArtifactExists
	}
	if len(l.artifacts) >= l.cfg.MaxArtifacts {
		return ErrArtifactBudget
	}
	subjectGroup := l.subjects[subjectID]
	if len(subjectGroup) >= l.cfg.MaxPerSubject {
		return ErrSubjectBudget
	}
	size := artifactByteCount(artifactID, subjectID)
	if l.stats.Bytes+size > l.cfg.ByteBudget {
		return ErrByteBudget
	}

	artifact := &samlArtifact{
		id:         artifactID,
		subject:    subjectID,
		issuedAt:   at,
		expiresAt:  addTick(at, l.cfg.ArtifactTTL),
		seenAt:     at,
		generation: l.generation,
		bytes:      size,
		subjectPos: len(subjectGroup),
		heapIndex:  -1,
	}
	l.artifacts[artifactID] = artifact
	l.subjects[subjectID] = append(subjectGroup, artifactID)
	heap.Push(&l.expiry, artifact)

	l.stats.Issued++
	l.stats.Artifacts = len(l.artifacts)
	l.stats.Bytes += size
	l.stats.Generation = l.generation
	return nil
}

// Issue registers one artifact for one subject at the given logical tick.
func (l *ArtifactLedger) Issue(artifactID, subjectID string, at uint64) error {
	if artifactID == "" || subjectID == "" {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validConfig(l.cfg) {
		return ErrInvalidArgument
	}
	return l.issueLocked(artifactID, subjectID, at)
}

// IssueBatch registers artifacts of one subject in submission order.
func (l *ArtifactLedger) IssueBatch(subject string, artifacts []string, at uint64) (int, error) {
	if subject == "" {
		return 0, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validConfig(l.cfg) {
		return 0, ErrInvalidArgument
	}
	if len(artifacts) > l.cfg.BatchLimit {
		return 0, ErrInvalidArgument
	}
	for _, artifactID := range artifacts {
		if artifactID == "" {
			return 0, ErrInvalidArgument
		}
	}

	issued := 0
	for _, artifactID := range artifacts {
		if err := l.issueLocked(artifactID, subject, at); err != nil {
			return issued, err
		}
		issued++
	}
	return issued, nil
}

// Revoke removes one issued artifact.
func (l *ArtifactLedger) Revoke(artifactID string) error {
	if artifactID == "" {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unlinkArtifactLocked(artifactID) == nil {
		return ErrArtifactMissing
	}
	l.stats.Revoked++
	return nil
}

// Artifacts reports the tracked artifact identifiers in lexical order.
func (l *ArtifactLedger) Artifacts() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	artifacts := make([]string, 0, len(l.artifacts))
	for artifactID := range l.artifacts {
		artifacts = append(artifacts, artifactID)
	}
	sort.Strings(artifacts)
	return artifacts
}

// ArtifactInfo reports the visible state of one artifact.
func (l *ArtifactLedger) ArtifactInfo(artifactID string) (ArtifactInfo, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	artifact, exists := l.artifacts[artifactID]
	if !exists {
		return ArtifactInfo{}, false
	}
	return ArtifactInfo{
		ArtifactID: artifact.id,
		SubjectID:  artifact.subject,
		Consumed:   artifact.consumed,
		IssuedAt:   artifact.issuedAt,
		ExpiresAt:  artifact.expiresAt,
		Generation: artifact.generation,
		Bytes:      artifact.bytes,
	}, true
}

// SubjectArtifacts reports the artifacts issued to one subject in lexical order.
func (l *ArtifactLedger) SubjectArtifacts(subject string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	group := l.subjects[subject]
	artifacts := make([]string, len(group))
	copy(artifacts, group)
	sort.Strings(artifacts)
	return artifacts
}

func (l *ArtifactLedger) redeemLocked(artifactID string, at uint64) (RedeemVerdict, error) {
	artifact, exists := l.artifacts[artifactID]
	if !exists {
		return RedeemVerdict{
			ArtifactID: artifactID,
			Reason:     ReasonMissing,
			Scanned:    1,
		}, ErrArtifactMissing
	}

	verdict := RedeemVerdict{
		ArtifactID: artifactID,
		SubjectID:  artifact.subject,
		Consumed:   0,
		Scanned:    1,
	}
	l.noteScannedLocked(1)
	if artifact.consumed {
		verdict.Consumed = 1
		verdict.Reason = ReasonConsumed
		l.stats.Replays++
		return verdict, ErrArtifactConsumed
	}
	if at >= artifact.expiresAt {
		verdict.Reason = ReasonExpired
		l.stats.Expired++
		return verdict, ErrArtifactExpired
	}

	artifact.consumed = true
	artifact.seenAt = at
	verdict.Accepted = true
	verdict.Reason = ReasonRedeemed
	verdict.Consumed = 1
	l.stats.Redeemed++
	return verdict, nil
}

// Redeem consumes one artifact at the given logical tick.
func (l *ArtifactLedger) Redeem(artifactID string, at uint64) (RedeemVerdict, error) {
	if artifactID == "" {
		return RedeemVerdict{ArtifactID: "", Reason: ReasonMissing, Scanned: 1}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validConfig(l.cfg) {
		return RedeemVerdict{ArtifactID: artifactID, Reason: ReasonMissing, Scanned: 1}, ErrInvalidArgument
	}
	return l.redeemLocked(artifactID, at)
}

// RedeemBatch consumes artifacts in submission order.
func (l *ArtifactLedger) RedeemBatch(artifacts []string, at uint64) (BatchVerdict, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validConfig(l.cfg) {
		return BatchVerdict{}, ErrInvalidArgument
	}
	if len(artifacts) > l.cfg.BatchLimit {
		return BatchVerdict{}, ErrInvalidArgument
	}
	for _, artifactID := range artifacts {
		if artifactID == "" {
			return BatchVerdict{}, ErrInvalidArgument
		}
	}

	result := BatchVerdict{Verdicts: make([]RedeemVerdict, 0, len(artifacts))}
	for _, artifactID := range artifacts {
		verdict, _ := l.redeemLocked(artifactID, at)
		result.Verdicts = append(result.Verdicts, verdict)
		switch verdict.Reason {
		case ReasonRedeemed:
			result.Redeemed++
		case ReasonConsumed:
			result.Replays++
		case ReasonExpired:
			result.Expired++
		case ReasonMissing:
			result.Missing++
		}
		if verdict.Scanned > result.Scanned {
			result.Scanned = verdict.Scanned
		}
	}
	l.noteScannedLocked(result.Scanned)
	return result, nil
}

// Consumed reports whether one artifact has already been redeemed.
func (l *ArtifactLedger) Consumed(artifact string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	artifactRecord, exists := l.artifacts[artifact]
	return exists && artifactRecord.consumed
}

// Expire removes every artifact whose expiry has been reached.
func (l *ArtifactLedger) Expire(at uint64) (ExpireResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validConfig(l.cfg) {
		return ExpireResult{}, ErrInvalidArgument
	}

	result := ExpireResult{}
	for l.expiry.Len() > 0 {
		artifact := l.expiry[0]
		result.Scanned++
		if at < artifact.expiresAt {
			break
		}
		heap.Pop(&l.expiry)
		removed := l.unlinkArtifactLocked(artifact.id)
		if removed != nil {
			result.Removed++
			result.Freed += removed.bytes
			l.stats.Expired++
		}
	}
	result.Remaining = len(l.artifacts)
	l.noteScannedLocked(result.Scanned)
	return result, nil
}

// Compact folds the one-time ledger while preserving redemption verdicts.
func (l *ArtifactLedger) Compact() (Compaction, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validConfig(l.cfg) {
		return Compaction{}, ErrInvalidArgument
	}

	before := len(l.artifacts)
	folded := 0
	for _, artifact := range l.artifacts {
		if artifact.consumed {
			folded++
		}
	}

	compactArtifacts := make(map[string]*samlArtifact, before)
	compactSubjects := make(map[string][]string)
	compactExpiry := make(expiryHeap, 0, before)
	for artifactID, artifact := range l.artifacts {
		compactArtifacts[artifactID] = artifact
		artifact.subjectPos = len(compactSubjects[artifact.subject])
		compactSubjects[artifact.subject] = append(compactSubjects[artifact.subject], artifactID)
		artifact.heapIndex = len(compactExpiry)
		compactExpiry = append(compactExpiry, artifact)
	}
	heap.Init(&compactExpiry)

	l.artifacts = compactArtifacts
	l.subjects = compactSubjects
	l.expiry = compactExpiry
	l.stats.Compacted++
	l.stats.Artifacts = len(l.artifacts)

	return Compaction{
		Artifacts: folded,
		Before:    before,
		After:     len(l.artifacts),
		Freed:     0,
	}, nil
}

// Trim removes the least recently active artifacts beyond the requested count.
func (l *ArtifactLedger) Trim(keep int) (int, error) {
	if keep < 0 {
		return 0, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	total := len(l.artifacts)
	if keep >= total {
		return 0, nil
	}

	identifiers := make([]string, 0, total)
	for artifactID := range l.artifacts {
		identifiers = append(identifiers, artifactID)
	}
	sort.Slice(identifiers, func(i, j int) bool {
		left := l.artifacts[identifiers[i]]
		right := l.artifacts[identifiers[j]]
		if left.seenAt != right.seenAt {
			return left.seenAt < right.seenAt
		}
		return identifiers[i] < identifiers[j]
	})

	removed := total - keep
	for _, artifactID := range identifiers[:removed] {
		l.unlinkArtifactLocked(artifactID)
	}
	l.stats.Trimmed += removed
	return removed, nil
}

// ResidentBytes reports the retained bytes of the instance.
func (l *ArtifactLedger) ResidentBytes() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats.Bytes
}

// ByteLimit reports the current byte budget.
func (l *ArtifactLedger) ByteLimit() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.ByteBudget
}

// ResizeBudget replaces the byte budget after validating it.
func (l *ArtifactLedger) ResizeBudget(bytes int) error {
	if bytes <= 0 {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg.ByteBudget = bytes
	return nil
}

// Live reports how many artifacts are tracked.
func (l *ArtifactLedger) Live() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.artifacts)
}

// Generation reports the current checkpoint generation.
func (l *ArtifactLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.generation
}

// MarkGeneration advances the instance generation and returns the new marker.
func (l *ArtifactLedger) MarkGeneration() (Witness, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.generation == ^uint64(0) {
		return Witness{}, ErrInvalidArgument
	}
	l.generation++
	l.stats.Generation = l.generation
	l.mark = l.witnessLocked()
	l.hasMark = true
	return l.mark, nil
}

// CurrentMark reports the current checkpoint marker.
func (l *ArtifactLedger) CurrentMark() (Witness, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.mark, l.hasMark
}

// Stats reports the counters of the instance.
func (l *ArtifactLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.Artifacts = len(l.artifacts)
	stats.Bytes = l.stats.Bytes
	stats.Generation = l.generation
	return stats
}

// Snapshot exports an opaque copy of the whole instance.
func (l *ArtifactLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	var payload bytes.Buffer
	payload.WriteString(snapshotMagic)
	writeUint16(&payload, snapshotVersion)
	writeConfig(&payload, l.cfg)
	writeUint64(&payload, l.generation)
	writeStats(&payload, l.stats)

	identifiers := make([]string, 0, len(l.artifacts))
	for artifactID := range l.artifacts {
		identifiers = append(identifiers, artifactID)
	}
	sort.Strings(identifiers)
	writeUint64(&payload, uint64(len(identifiers)))

	for _, artifactID := range identifiers {
		artifact := l.artifacts[artifactID]
		writeString(&payload, artifact.id)
		writeString(&payload, artifact.subject)
		consumedValue := uint64(0)
		if artifact.consumed {
			consumedValue = 1
		}
		writeUint64(&payload, consumedValue)
		writeUint64(&payload, consumedValue)
		writeUint64(&payload, artifact.issuedAt)
		writeUint64(&payload, artifact.expiresAt)
		writeUint64(&payload, artifact.seenAt)
		writeUint64(&payload, artifact.generation)
		writeUint64(&payload, uint64(artifact.bytes))
	}

	payloadBytes := payload.Bytes()
	snapshot := make([]byte, 0, len(payloadBytes)+crc32.Size)
	snapshot = append(snapshot, payloadBytes...)
	var checksum [4]byte
	binary.BigEndian.PutUint32(checksum[:], crc32.ChecksumIEEE(payloadBytes))
	snapshot = append(snapshot, checksum[:]...)
	return snapshot, nil
}

func decodeSnapshot(data []byte) (*decodedSnapshot, error) {
	if len(data) < crc32.Size {
		return nil, ErrBadSnapshot
	}
	payload := data[:len(data)-crc32.Size]
	expectedChecksum := binary.BigEndian.Uint32(data[len(data)-crc32.Size:])
	if crc32.ChecksumIEEE(payload) != expectedChecksum {
		return nil, ErrBadSnapshot
	}

	reader := &snapshotReader{data: payload}
	magic := reader.read(len(snapshotMagic))
	if reader.err != nil || string(magic) != snapshotMagic {
		return nil, ErrBadSnapshot
	}
	if reader.uint16Value() != snapshotVersion || reader.err != nil {
		return nil, ErrBadSnapshot
	}

	cfg := readConfig(reader)
	generation := reader.uint64Value()
	stats := readStats(reader)
	count := reader.uint64Value()
	if reader.err != nil || !validConfig(cfg) || generation == 0 || generation == ^uint64(0) {
		return nil, ErrBadSnapshot
	}
	if stats.Generation != generation || count > uint64(len(payload)) {
		return nil, ErrBadSnapshot
	}

	artifacts := make(map[string]*samlArtifact, int(count))
	var totalBytes int
	for index := uint64(0); index < count; index++ {
		artifactID := reader.stringValue()
		subjectID := reader.stringValue()
		consumedFlag := reader.uint64Value()
		redeemCount := reader.uint64Value()
		issuedAt := reader.uint64Value()
		expiresAt := reader.uint64Value()
		seenAt := reader.uint64Value()
		recordGeneration := reader.uint64Value()
		size := reader.uint64Value()
		if reader.err != nil {
			return nil, ErrBadSnapshot
		}
		if artifactID == "" || subjectID == "" || consumedFlag > 1 || redeemCount > 1 {
			return nil, ErrBadSnapshot
		}
		if (consumedFlag == 0 && redeemCount != 0) || (consumedFlag == 1 && redeemCount != 1) {
			return nil, ErrBadSnapshot
		}
		if recordGeneration == 0 || recordGeneration > generation {
			return nil, ErrBadSnapshot
		}
		expectedSize := artifactByteCount(artifactID, subjectID)
		if size != uint64(expectedSize) {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := artifacts[artifactID]; duplicate {
			return nil, ErrBadSnapshot
		}

		totalBytes += expectedSize
		artifacts[artifactID] = &samlArtifact{
			id:         artifactID,
			subject:    subjectID,
			consumed:   consumedFlag == 1,
			issuedAt:   issuedAt,
			expiresAt:  expiresAt,
			seenAt:     seenAt,
			generation: recordGeneration,
			bytes:      expectedSize,
			subjectPos: -1,
			heapIndex:  -1,
		}
	}

	if reader.err != nil || reader.pos != len(payload) {
		return nil, ErrBadSnapshot
	}
	if stats.Artifacts != len(artifacts) || stats.Bytes != totalBytes {
		return nil, ErrBadSnapshot
	}
	return &decodedSnapshot{cfg: cfg, generation: generation, stats: stats, artifacts: artifacts}, nil
}

// Restore replaces the instance state with a snapshot.
func (l *ArtifactLedger) Restore(data []byte) error {
	decoded, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	restoredGeneration := decoded.generation + 1
	subjects := make(map[string][]string)
	expiry := make(expiryHeap, 0, len(decoded.artifacts))
	for artifactID, artifact := range decoded.artifacts {
		artifact.id = artifactID
		artifact.generation = restoredGeneration
		artifact.subjectPos = len(subjects[artifact.subject])
		subjects[artifact.subject] = append(subjects[artifact.subject], artifactID)
		artifact.heapIndex = len(expiry)
		expiry = append(expiry, artifact)
	}
	heap.Init(&expiry)

	l.cfg = decoded.cfg
	l.generation = restoredGeneration
	l.artifacts = decoded.artifacts
	l.subjects = subjects
	l.expiry = expiry
	l.stats = decoded.stats
	l.stats.Restored++
	l.stats.Artifacts = len(l.artifacts)
	l.stats.Bytes = 0
	for _, artifact := range l.artifacts {
		l.stats.Bytes += artifact.bytes
	}
	l.stats.Generation = restoredGeneration
	l.mark = l.witnessLocked()
	l.hasMark = true
	return nil
}

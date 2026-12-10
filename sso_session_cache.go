package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
)

const (
	ssoSnapshotMagic   = "SSOC"
	ssoSnapshotVersion = uint16(1)
)

// Errors reported by the session cache.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrSessionExists   = errors.New("session already started")
	ErrSessionMissing  = errors.New("session not found")
	ErrSessionExpired  = errors.New("session expired")
	ErrRenewBudget     = errors.New("renewal budget exhausted")
	ErrRenewRepeat     = errors.New("renewal already applied at this tick")
	ErrSessionBudget   = errors.New("session budget exhausted")
	ErrStaleGeneration = errors.New("stale generation")
	ErrByteBudget      = errors.New("byte budget exhausted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Reasons recorded on renewal and validation verdicts.
const (
	ReasonActive      = "active"
	ReasonRenewed     = "renewed"
	ReasonRepeated    = "repeated"
	ReasonMissing     = "missing"
	ReasonExpired     = "expired"
	ReasonStale       = "stale"
	ReasonRenewBudget = "renew-budget"
)

// Config bounds one session cache instance.
type Config struct {
	MaxSessions int
	SessionTTL  uint64
	MaxRenew    int
	BatchLimit  int
	MaxRetained int
	ByteBudget  int
}

// Stats counts the activity of one session cache instance.
type Stats struct {
	Sessions    int
	Started     int
	Renewed     int
	Expired     int
	Invalidated int
	Rotated     int
	Trimmed     int
	Restored    int
	Bytes       int
	MaxScanned  int
	Generation  uint64
}

// SessionInfo is the externally visible state of one session.
type SessionInfo struct {
	SessionID  string
	SubjectID  string
	Generation uint64
	Renewals   int
	ExpiresAt  uint64
	Bytes      int
}

// RenewVerdict is the disposition of one session renewal.
type RenewVerdict struct {
	SessionID  string
	Accepted   bool
	Reason     string
	Generation uint64
	Renewals   int
	ExpiresAt  uint64
	Scanned    int
}

// BatchVerdict summarises one batch of renewals. Scanned is the largest number
// of session records examined by any single renewal in the batch.
type BatchVerdict struct {
	Renewed  int
	Missing  int
	Expired  int
	Verdicts []RenewVerdict
	Scanned  int
}

// ValidateVerdict is the disposition of one session validation.
type ValidateVerdict struct {
	SessionID  string
	Valid      bool
	Reason     string
	Generation uint64
	ExpiresAt  uint64
}

// ExpireResult reports one expiry pass. Freed is the number of bytes released.
type ExpireResult struct {
	Removed   int
	Remaining int
	Freed     int
	Scanned   int
}

// Witness is the visible marker of one checkpoint.
type Witness struct {
	Generation uint64
	Sessions   int
	Renewed    int
	Tracked    int
}

// SSOSessionCache keeps live sessions and a generation index over the same
// sessions. The session table and the generation index share one session
// budget, one byte budget and one current generation.
type SSOSessionCache struct {
	mu          sync.Mutex
	cfg         Config
	generation  uint64
	sessions    map[string]*ssoSession
	generations map[uint64]map[string]struct{}
	stats       Stats
	mark        Witness
	hasMark     bool
}

// ssoSession is the private state of one live session.
type ssoSession struct {
	subject      string
	generation   uint64
	renewals     int
	expiresAt    uint64
	seenAt       uint64
	lastRenewAt  uint64
	bytes        int
	renewTickSet bool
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
	sessions   map[string]*ssoSession
}

// NewSSOSessionCache builds an empty session cache with the given bounds.
func NewSSOSessionCache(cfg Config) *SSOSessionCache {
	return &SSOSessionCache{
		cfg:        cfg,
		generation: 1,
		sessions:   make(map[string]*ssoSession),
		generations: map[uint64]map[string]struct{}{
			1: make(map[string]struct{}),
		},
		stats: Stats{Generation: 1},
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxSessions > 0 &&
		cfg.SessionTTL > 0 &&
		cfg.MaxRenew > 0 &&
		cfg.BatchLimit > 0 &&
		cfg.MaxRetained > 0 &&
		cfg.ByteBudget > 0
}

func addTicks(base, delta uint64) uint64 {
	if delta > ^uint64(0)-base {
		return ^uint64(0)
	}
	return base + delta
}

func sessionByteCount(sessionID, subjectID string) int {
	return len(sessionID) + len(subjectID)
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

func (r *snapshotReader) stringValue() string {
	length := r.uint64()
	if r.err != nil {
		return ""
	}
	maxLength := uint64(int(^uint(0) >> 1))
	if length > maxLength || length > uint64(len(r.data)-r.pos) {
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
	writeUint64(buffer, uint64(cfg.MaxSessions))
	writeUint64(buffer, cfg.SessionTTL)
	writeUint64(buffer, uint64(cfg.MaxRenew))
	writeUint64(buffer, uint64(cfg.BatchLimit))
	writeUint64(buffer, uint64(cfg.MaxRetained))
	writeUint64(buffer, uint64(cfg.ByteBudget))
}

func readConfig(reader *snapshotReader) Config {
	return Config{
		MaxSessions: int(reader.uint64()),
		SessionTTL:  reader.uint64(),
		MaxRenew:    int(reader.uint64()),
		BatchLimit:  int(reader.uint64()),
		MaxRetained: int(reader.uint64()),
		ByteBudget:  int(reader.uint64()),
	}
}

func writeStats(buffer *bytes.Buffer, stats Stats) {
	writeUint64(buffer, uint64(stats.Sessions))
	writeUint64(buffer, uint64(stats.Started))
	writeUint64(buffer, uint64(stats.Renewed))
	writeUint64(buffer, uint64(stats.Expired))
	writeUint64(buffer, uint64(stats.Invalidated))
	writeUint64(buffer, uint64(stats.Rotated))
	writeUint64(buffer, uint64(stats.Trimmed))
	writeUint64(buffer, uint64(stats.Restored))
	writeUint64(buffer, uint64(stats.Bytes))
	writeUint64(buffer, uint64(stats.MaxScanned))
	writeUint64(buffer, stats.Generation)
}

func readStats(reader *snapshotReader) Stats {
	return Stats{
		Sessions:    int(reader.uint64()),
		Started:     int(reader.uint64()),
		Renewed:     int(reader.uint64()),
		Expired:     int(reader.uint64()),
		Invalidated: int(reader.uint64()),
		Rotated:     int(reader.uint64()),
		Trimmed:     int(reader.uint64()),
		Restored:    int(reader.uint64()),
		Bytes:       int(reader.uint64()),
		MaxScanned:  int(reader.uint64()),
		Generation:  reader.uint64(),
	}
}

// Config returns the bounds the instance was built with.
func (c *SSOSessionCache) Config() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Configure replaces the bounds after validating them.
func (c *SSOSessionCache) Configure(cfg Config) error {
	if !validConfig(cfg) {
		return ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = cfg
	return nil
}

func (c *SSOSessionCache) generationGroupLocked(generation uint64) map[string]struct{} {
	group := c.generations[generation]
	if group == nil {
		group = make(map[string]struct{})
		c.generations[generation] = group
	}
	return group
}

func (c *SSOSessionCache) recordScannedLocked(scanned int) {
	if scanned > c.stats.MaxScanned {
		c.stats.MaxScanned = scanned
	}
}

func (c *SSOSessionCache) witnessLocked() Witness {
	return Witness{
		Generation: c.generation,
		Sessions:   len(c.sessions),
		Renewed:    c.stats.Renewed,
		Tracked:    len(c.sessions),
	}
}

// removeSessionLocked removes one session from both indexes and updates budget
// accounting. The caller must hold c.mu.
func (c *SSOSessionCache) removeSessionLocked(sessionID string) *ssoSession {
	session := c.sessions[sessionID]
	if session == nil {
		return nil
	}
	delete(c.sessions, sessionID)
	if group := c.generations[session.generation]; group != nil {
		delete(group, sessionID)
		if len(group) == 0 && session.generation != c.generation {
			delete(c.generations, session.generation)
		}
	}
	c.stats.Sessions = len(c.sessions)
	c.stats.Bytes -= session.bytes
	return session
}

// Start creates one session for one subject at the given logical tick.
func (c *SSOSessionCache) Start(sessionID, subjectID string, at uint64) error {
	if sessionID == "" || subjectID == "" {
		return ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if !validConfig(c.cfg) {
		return ErrInvalidArgument
	}
	if _, exists := c.sessions[sessionID]; exists {
		return ErrSessionExists
	}
	if len(c.sessions) >= c.cfg.MaxSessions {
		return ErrSessionBudget
	}

	size := sessionByteCount(sessionID, subjectID)
	if c.stats.Bytes+size > c.cfg.ByteBudget {
		return ErrByteBudget
	}

	session := &ssoSession{
		subject:    subjectID,
		generation: c.generation,
		expiresAt:  addTicks(at, c.cfg.SessionTTL),
		seenAt:     at,
		bytes:      size,
	}
	c.sessions[sessionID] = session
	c.generationGroupLocked(c.generation)[sessionID] = struct{}{}

	c.stats.Started++
	c.stats.Sessions = len(c.sessions)
	c.stats.Bytes += size
	c.stats.Generation = c.generation
	return nil
}

// End removes one session.
func (c *SSOSessionCache) End(sessionID string) error {
	if sessionID == "" {
		return ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.removeSessionLocked(sessionID) == nil {
		return ErrSessionMissing
	}
	return nil
}

// Sessions reports the live session identifiers in lexical order.
func (c *SSOSessionCache) Sessions() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	sessions := make([]string, 0, len(c.sessions))
	for sessionID := range c.sessions {
		sessions = append(sessions, sessionID)
	}
	sort.Strings(sessions)
	return sessions
}

// SessionInfo reports the visible state of one session.
func (c *SSOSessionCache) SessionInfo(sessionID string) (SessionInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	session, exists := c.sessions[sessionID]
	if !exists {
		return SessionInfo{}, false
	}
	return SessionInfo{
		SessionID:  sessionID,
		SubjectID:  session.subject,
		Generation: session.generation,
		Renewals:   session.renewals,
		ExpiresAt:  session.expiresAt,
		Bytes:      session.bytes,
	}, true
}

// SubjectOf reports the subject owning one session.
func (c *SSOSessionCache) SubjectOf(sessionID string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	session, exists := c.sessions[sessionID]
	if !exists {
		return "", false
	}
	return session.subject, true
}

func (c *SSOSessionCache) renewLocked(sessionID string, at uint64) (RenewVerdict, error) {
	session, exists := c.sessions[sessionID]
	if !exists {
		return RenewVerdict{SessionID: sessionID, Reason: ReasonMissing}, ErrSessionMissing
	}

	verdict := RenewVerdict{
		SessionID:  sessionID,
		Generation: session.generation,
		Renewals:   session.renewals,
		ExpiresAt:  session.expiresAt,
		Scanned:    1,
	}
	c.recordScannedLocked(1)

	if session.renewTickSet && session.lastRenewAt == at {
		verdict.Reason = ReasonRepeated
		return verdict, ErrRenewRepeat
	}
	if at >= session.expiresAt {
		verdict.Reason = ReasonExpired
		c.stats.Expired++
		return verdict, ErrSessionExpired
	}
	if session.generation != c.generation {
		verdict.Reason = ReasonStale
		return verdict, ErrStaleGeneration
	}
	if session.renewals >= c.cfg.MaxRenew {
		verdict.Reason = ReasonRenewBudget
		return verdict, ErrRenewBudget
	}

	session.renewals++
	session.expiresAt = addTicks(at, c.cfg.SessionTTL)
	session.seenAt = at
	session.lastRenewAt = at
	session.renewTickSet = true

	verdict.Accepted = true
	verdict.Reason = ReasonRenewed
	verdict.Renewals = session.renewals
	verdict.ExpiresAt = session.expiresAt
	c.stats.Renewed++
	return verdict, nil
}

// Renew extends one session at the given logical tick.
func (c *SSOSessionCache) Renew(sessionID string, at uint64) (RenewVerdict, error) {
	if sessionID == "" {
		return RenewVerdict{}, ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.renewLocked(sessionID, at)
}

// RenewBatch renews sessions in submission order.
func (c *SSOSessionCache) RenewBatch(sessionIDs []string, at uint64) (BatchVerdict, error) {
	if len(sessionIDs) > c.cfg.BatchLimit {
		return BatchVerdict{}, ErrInvalidArgument
	}
	for _, sessionID := range sessionIDs {
		if sessionID == "" {
			return BatchVerdict{}, ErrInvalidArgument
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	result := BatchVerdict{Verdicts: make([]RenewVerdict, 0, len(sessionIDs))}
	for _, sessionID := range sessionIDs {
		verdict, _ := c.renewLocked(sessionID, at)
		result.Verdicts = append(result.Verdicts, verdict)
		if verdict.Accepted {
			result.Renewed++
		}
		switch verdict.Reason {
		case ReasonMissing:
			result.Missing++
		case ReasonExpired:
			result.Expired++
		}
		if verdict.Scanned > result.Scanned {
			result.Scanned = verdict.Scanned
		}
	}
	c.recordScannedLocked(result.Scanned)
	return result, nil
}

// Validate checks one session at the given logical tick.
func (c *SSOSessionCache) Validate(sessionID string, at uint64) (ValidateVerdict, error) {
	if sessionID == "" {
		return ValidateVerdict{SessionID: sessionID, Reason: ReasonMissing}, ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	session, exists := c.sessions[sessionID]
	if !exists {
		return ValidateVerdict{SessionID: sessionID, Reason: ReasonMissing}, nil
	}

	if at > session.seenAt {
		session.seenAt = at
	}
	verdict := ValidateVerdict{
		SessionID:  sessionID,
		Generation: session.generation,
		ExpiresAt:  session.expiresAt,
	}
	if at >= session.expiresAt {
		verdict.Reason = ReasonExpired
		return verdict, nil
	}
	if session.generation != c.generation {
		verdict.Reason = ReasonStale
		return verdict, nil
	}

	verdict.Valid = true
	verdict.Reason = ReasonActive
	return verdict, nil
}

// Expire removes every session whose expiry has been reached.
func (c *SSOSessionCache) Expire(at uint64) (ExpireResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	result := ExpireResult{Scanned: len(c.sessions)}
	for sessionID, session := range c.sessions {
		if at < session.expiresAt {
			continue
		}
		freed := session.bytes
		c.removeSessionLocked(sessionID)
		result.Removed++
		result.Freed += freed
		c.stats.Expired++
	}
	result.Remaining = len(c.sessions)
	c.recordScannedLocked(result.Scanned)
	return result, nil
}

// Rotate advances the current generation and returns the new marker. Sessions
// of earlier generations remain tracked but no longer validate.
func (c *SSOSessionCache) Rotate() (Witness, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.generation == ^uint64(0) {
		return Witness{}, ErrInvalidArgument
	}
	c.generation++
	c.generationGroupLocked(c.generation)
	c.stats.Rotated++
	c.stats.Generation = c.generation

	c.mark = c.witnessLocked()
	c.hasMark = true
	return c.mark, nil
}

// InvalidateGeneration removes every session belonging to one generation.
func (c *SSOSessionCache) InvalidateGeneration(generation uint64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	group := c.generations[generation]
	if group == nil {
		return 0, nil
	}

	removed := 0
	for sessionID := range group {
		if c.removeSessionLocked(sessionID) != nil {
			removed++
			c.stats.Invalidated++
		}
	}
	delete(c.generations, generation)
	return removed, nil
}

// GenerationOf reports the generation one session belongs to.
func (c *SSOSessionCache) GenerationOf(sessionID string) (uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	session, exists := c.sessions[sessionID]
	if !exists {
		return 0, false
	}
	return session.generation, true
}

// SessionsInGeneration reports the sessions of one generation in lexical
// order.
func (c *SSOSessionCache) SessionsInGeneration(generation uint64) []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	group := c.generations[generation]
	sessions := make([]string, 0, len(group))
	for sessionID := range group {
		sessions = append(sessions, sessionID)
	}
	sort.Strings(sessions)
	return sessions
}

// Renewals reports how many times one session has been renewed.
func (c *SSOSessionCache) Renewals(sessionID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	session, exists := c.sessions[sessionID]
	if !exists {
		return 0
	}
	return session.renewals
}

// Trim removes the least recently active sessions beyond the requested count.
func (c *SSOSessionCache) Trim(keep int) (int, error) {
	if keep < 0 {
		return 0, ErrInvalidArgument
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if keep >= len(c.sessions) {
		return 0, nil
	}

	sessionIDs := make([]string, 0, len(c.sessions))
	for sessionID := range c.sessions {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Slice(sessionIDs, func(i, j int) bool {
		left := c.sessions[sessionIDs[i]]
		right := c.sessions[sessionIDs[j]]
		if left.seenAt != right.seenAt {
			return left.seenAt < right.seenAt
		}
		return sessionIDs[i] < sessionIDs[j]
	})

	removed := len(sessionIDs) - keep
	for _, sessionID := range sessionIDs[:removed] {
		c.removeSessionLocked(sessionID)
	}
	c.stats.Trimmed += removed
	return removed, nil
}

// ResidentBytes reports the retained bytes of the instance.
func (c *SSOSessionCache) ResidentBytes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats.Bytes
}

// ByteLimit reports the current byte budget.
func (c *SSOSessionCache) ByteLimit() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.ByteBudget
}

// ResizeBudget replaces the byte budget after validating it.
func (c *SSOSessionCache) ResizeBudget(bytes int) error {
	if bytes <= 0 {
		return ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg.ByteBudget = bytes
	return nil
}

// Live reports how many sessions are live.
func (c *SSOSessionCache) Live() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sessions)
}

// Generation reports the current session generation.
func (c *SSOSessionCache) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// CurrentMark reports the current checkpoint marker.
func (c *SSOSessionCache) CurrentMark() (Witness, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasMark {
		return Witness{}, false
	}
	return c.mark, true
}

// Stats reports the counters of the instance.
func (c *SSOSessionCache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := c.stats
	stats.Sessions = len(c.sessions)
	stats.Generation = c.generation
	return stats
}

// Snapshot exports an opaque copy of the whole instance.
func (c *SSOSessionCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var payload bytes.Buffer
	payload.WriteString(ssoSnapshotMagic)
	writeUint16(&payload, ssoSnapshotVersion)
	writeConfig(&payload, c.cfg)
	writeUint64(&payload, c.generation)
	writeStats(&payload, c.stats)

	sessionIDs := make([]string, 0, len(c.sessions))
	for sessionID := range c.sessions {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Strings(sessionIDs)
	writeUint64(&payload, uint64(len(sessionIDs)))

	for _, sessionID := range sessionIDs {
		session := c.sessions[sessionID]
		writeString(&payload, sessionID)
		writeString(&payload, session.subject)
		writeUint64(&payload, session.generation)
		writeUint64(&payload, uint64(session.renewals))
		writeUint64(&payload, session.expiresAt)
		writeUint64(&payload, session.seenAt)
		writeUint64(&payload, session.lastRenewAt)
		tickSet := uint64(0)
		if session.renewTickSet {
			tickSet = 1
		}
		writeUint64(&payload, tickSet)
		writeUint64(&payload, uint64(session.bytes))
	}

	payloadBytes := payload.Bytes()
	snapshot := make([]byte, 0, len(payloadBytes)+crc32.Size)
	snapshot = append(snapshot, payloadBytes...)
	var checksum [4]byte
	binary.BigEndian.PutUint32(checksum[:], crc32.ChecksumIEEE(payloadBytes))
	snapshot = append(snapshot, checksum[:]...)
	return snapshot, nil
}

func decodeSSOSnapshot(data []byte) (*decodedSnapshot, error) {
	if len(data) < crc32.Size {
		return nil, ErrBadSnapshot
	}
	payload := data[:len(data)-crc32.Size]
	expectedChecksum := binary.BigEndian.Uint32(data[len(data)-crc32.Size:])
	if crc32.ChecksumIEEE(payload) != expectedChecksum {
		return nil, ErrBadSnapshot
	}

	reader := &snapshotReader{data: payload}
	magic := reader.read(len(ssoSnapshotMagic))
	if reader.err != nil || string(magic) != ssoSnapshotMagic {
		return nil, ErrBadSnapshot
	}
	if reader.uint16() != ssoSnapshotVersion || reader.err != nil {
		return nil, ErrBadSnapshot
	}

	cfg := readConfig(reader)
	generation := reader.uint64()
	stats := readStats(reader)
	count := reader.uint64()
	if reader.err != nil || !validConfig(cfg) || generation == 0 || stats.Generation != generation {
		return nil, ErrBadSnapshot
	}
	if count > uint64(int(^uint(0)>>1)) {
		return nil, ErrBadSnapshot
	}

	sessions := make(map[string]*ssoSession, int(count))
	var totalBytes int
	for index := uint64(0); index < count; index++ {
		sessionID := reader.stringValue()
		subjectID := reader.stringValue()
		sessionGeneration := reader.uint64()
		renewals := reader.uint64()
		expiresAt := reader.uint64()
		seenAt := reader.uint64()
		lastRenewAt := reader.uint64()
		renewTickSet := reader.uint64()
		size := reader.uint64()
		if reader.err != nil {
			return nil, ErrBadSnapshot
		}
		if sessionID == "" || subjectID == "" || sessionGeneration == 0 || sessionGeneration > generation {
			return nil, ErrBadSnapshot
		}
		if renewals > uint64(cfg.MaxRenew) || renewTickSet > 1 || size > uint64(int(^uint(0)>>1)) {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := sessions[sessionID]; duplicate {
			return nil, ErrBadSnapshot
		}

		byteCount := sessionByteCount(sessionID, subjectID)
		if size != uint64(byteCount) {
			return nil, ErrBadSnapshot
		}
		totalBytes += byteCount
		sessions[sessionID] = &ssoSession{
			subject:      subjectID,
			generation:   sessionGeneration,
			renewals:     int(renewals),
			expiresAt:    expiresAt,
			seenAt:       seenAt,
			lastRenewAt:  lastRenewAt,
			bytes:        byteCount,
			renewTickSet: renewTickSet == 1,
		}
	}

	if reader.err != nil || reader.pos != len(payload) {
		return nil, ErrBadSnapshot
	}
	if stats.Sessions != len(sessions) || stats.Bytes != totalBytes {
		return nil, ErrBadSnapshot
	}
	if generation == ^uint64(0) {
		return nil, ErrBadSnapshot
	}

	return &decodedSnapshot{
		cfg:        cfg,
		generation: generation,
		stats:      stats,
		sessions:   sessions,
	}, nil
}

// Restore replaces the instance state with a snapshot.
func (c *SSOSessionCache) Restore(data []byte) error {
	decoded, err := decodeSSOSnapshot(data)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	restoredGeneration := decoded.generation + 1
	generationIndex := make(map[uint64]map[string]struct{}, 1)
	currentGroup := make(map[string]struct{}, len(decoded.sessions))
	generationIndex[restoredGeneration] = currentGroup

	for sessionID, session := range decoded.sessions {
		session.generation = restoredGeneration
		currentGroup[sessionID] = struct{}{}
	}

	c.cfg = decoded.cfg
	c.generation = restoredGeneration
	c.sessions = decoded.sessions
	c.generations = generationIndex
	c.stats = decoded.stats
	c.stats.Restored++
	c.stats.Sessions = len(c.sessions)
	c.stats.Bytes = 0
	for _, session := range c.sessions {
		c.stats.Bytes += session.bytes
	}
	c.stats.Generation = restoredGeneration
	c.mark = c.witnessLocked()
	c.hasMark = true
	return nil
}

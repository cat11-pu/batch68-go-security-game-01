package task

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while negotiating a session, authenticating it and moving
// protected messages over it.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrFlagUnsupported   = errors.New("negotiation flag unsupported")
	ErrProofMissing      = errors.New("authentication proof string missing")
	ErrStateViolation    = errors.New("session state does not allow this operation")
	ErrSessionUnknown    = errors.New("session unknown")
	ErrSessionBudget     = errors.New("session budget exhausted")
	ErrSessionExpired    = errors.New("session lifetime exhausted")
	ErrSessionClosed     = errors.New("session closed")
	ErrMessageTooLarge   = errors.New("message exceeds the byte budget")
	ErrDirectionMismatch = errors.New("message direction mismatch")
	ErrIntegrity         = errors.New("integrity check failed")
	ErrChecksumMissing   = errors.New("integrity checksum missing")
	ErrSequenceReplay    = errors.New("sequence already consumed")
	ErrSequenceExhausted = errors.New("sequence space exhausted")
	ErrGenerationRetired = errors.New("key generation retired")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// NtlmConfig carries the negotiated version floor, the sequence space and the
// lifetime limits of every session.
type NtlmConfig struct {
	MinVersion      int
	MaxMessageBytes int
	MaxSequence     uint64
	KeyLifetime     time.Duration
	MaxClockSkew    time.Duration
	MaxSessions     int
}

// Negotiation flags. Only the bits below are accepted; any other bit makes the
// negotiation fail.
const (
	FlagIntegrity  uint32 = 0x00000010
	FlagSign       uint32 = 0x00000020
	FlagSeal       uint32 = 0x00000040
	FlagKeyExch    uint32 = 0x00000080
	FlagSessionKey uint32 = 0x00000100
)

const (
	defaultProtocolVersion = 2
	replayWindowBits       = 64
	authChecksumBytes      = sha256.Size
	messageSignatureBytes  = sha256.Size
	sessionSaltBytes       = 32
	headerBytes            = 17
	snapshotFormat         = "ntlm-session-security"
	snapshotVersion        = 1
	maxClosedTombstones    = 1024
)

var fallbackSaltSequence atomic.Uint64

// Directions of a protected message.
const (
	DirClient = "client"
	DirServer = "server"
)

// AuthExchange carries the three authentication messages and their integrity
// checksums in negotiation, challenge and authenticate order.
type AuthExchange struct {
	Negotiate    []byte
	Challenge    []byte
	Authenticate []byte
	Checksums    [3][]byte
}

// SessionState is the progress of one session.
type SessionState int

const (
	// SessionNegotiated means the flags were agreed but authentication has not
	// completed.
	SessionNegotiated SessionState = iota
	// SessionAuthenticated means the session keys were derived and messages may
	// be protected.
	SessionAuthenticated
	// SessionClosed means the session fails closed.
	SessionClosed
)

// SessionContext is the public view of one session. ClientSequence and
// ServerSequence count the messages protected in each direction.
type SessionContext struct {
	ConnID         string
	Version        int
	Flags          uint32
	State          SessionState
	ClientSequence uint64
	ServerSequence uint64
	Generation     uint64
	ExpiresAt      time.Time
	ClientKeyID    string
	ServerKeyID    string
}

// ProtectedMessage is one message protected under a session generation.
type ProtectedMessage struct {
	Direction  string
	Sequence   uint64
	Generation uint64
	Header     []byte
	Ciphertext []byte
	Signature  []byte
}

// NtlmStats reports session and message counters.
type NtlmStats struct {
	Sessions      int
	Authenticated int
	Protected     int
	Unprotected   int
	Rejected      int
	Replayed      int
	Rotated       int
	Closed        int
}

type replayState struct {
	high   uint64
	bitmap uint64
}

// sessionRecord keeps only the state needed to decide whether a message may
// be delivered. The replay bitmap is bounded and is anchored at the high-water
// mark; no set of every consumed sequence number is ever retained.
type sessionRecord struct {
	ctx        SessionContext
	closeErr   error
	baseKey    []byte
	clientKey  []byte
	serverKey  []byte
	salt       []byte
	clientSend uint64
	serverSend uint64
	clientRecv replayState
	serverRecv replayState
}

// NtlmSessionSecurity owns the negotiated sessions, the directional keys and
// the per direction sequence counters.
type NtlmSessionSecurity struct {
	cfg NtlmConfig
	now time.Time
	mu  sync.Mutex

	sessions map[string]*sessionRecord
	stats    NtlmStats
	closed   []string
}

type snapshotPayload struct {
	Config NtlmConfig `json:"config"`
	Stats  NtlmStats  `json:"stats"`
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// NewNtlmSessionSecurity builds an empty session table.
func NewNtlmSessionSecurity(cfg NtlmConfig) *NtlmSessionSecurity {
	return &NtlmSessionSecurity{
		cfg:      cfg,
		sessions: make(map[string]*sessionRecord),
	}
}

// Config returns the limits the table was built with.
func (s *NtlmSessionSecurity) Config() NtlmConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetNow moves the module clock used for lifetime checks.
func (s *NtlmSessionSecurity) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

func (s *NtlmSessionSecurity) currentTimeLocked() time.Time {
	if s.now.IsZero() {
		return time.Now()
	}
	return s.now
}

func (s *NtlmSessionSecurity) versionLocked() int {
	version := defaultProtocolVersion
	if s.cfg.MinVersion > version {
		version = s.cfg.MinVersion
	}
	return version
}

func (s *NtlmSessionSecurity) resetStatsLocked() {
	s.stats = NtlmStats{}
}

func (s *NtlmSessionSecurity) rejectLocked(replayed bool) {
	s.stats.Rejected++
	if replayed {
		s.stats.Replayed++
	}
}

func (s *NtlmSessionSecurity) activeSessionsLocked() int {
	active := 0
	for _, rec := range s.sessions {
		if rec.ctx.State != SessionClosed {
			active++
		}
	}
	return active
}

func (s *NtlmSessionSecurity) closeLocked(rec *sessionRecord, reason error) {
	if rec.ctx.State == SessionClosed {
		return
	}
	rec.ctx.State = SessionClosed
	rec.closeErr = reason
	zeroBytes(rec.baseKey)
	zeroBytes(rec.clientKey)
	zeroBytes(rec.serverKey)
	rec.baseKey = nil
	rec.clientKey = nil
	rec.serverKey = nil
	rec.ctx.ClientKeyID = ""
	rec.ctx.ServerKeyID = ""
	s.stats.Closed++
	s.closed = append(s.closed, rec.ctx.ConnID)
	s.pruneClosedTombstonesLocked()
}

func (s *NtlmSessionSecurity) dropTombstoneLocked(connID string) {
	for i, id := range s.closed {
		if id == connID {
			s.closed = append(s.closed[:i], s.closed[i+1:]...)
			return
		}
	}
}

func (s *NtlmSessionSecurity) pruneClosedTombstonesLocked() {
	for len(s.closed) > maxClosedTombstones {
		connID := s.closed[0]
		s.closed = s.closed[1:]
		if rec, ok := s.sessions[connID]; ok && rec.ctx.State == SessionClosed {
			delete(s.sessions, connID)
		}
	}
}

func (s *NtlmSessionSecurity) closedErrorLocked(rec *sessionRecord) error {
	if rec.closeErr != nil {
		return rec.closeErr
	}
	return ErrSessionClosed
}

// expireLocked moves an authenticated session to the closed state when its
// lifetime has elapsed. A negotiated session has no lifetime yet.
func (s *NtlmSessionSecurity) expireLocked(rec *sessionRecord) bool {
	if rec.ctx.State != SessionAuthenticated || rec.ctx.ExpiresAt.IsZero() {
		return false
	}
	if s.currentTimeLocked().Before(rec.ctx.ExpiresAt) {
		return false
	}
	s.closeLocked(rec, ErrSessionExpired)
	return true
}

func (s *NtlmSessionSecurity) pruneExpiredLocked() {
	for _, rec := range s.sessions {
		s.expireLocked(rec)
	}
}

func (s *NtlmSessionSecurity) sessionContextLocked(rec *sessionRecord) SessionContext {
	ctx := rec.ctx
	ctx.ClientSequence = rec.clientSend
	ctx.ServerSequence = rec.serverSend
	return ctx
}

func contextCopy(ctx SessionContext) SessionContext {
	ctx.ConnID = string([]byte(ctx.ConnID))
	return ctx
}

func zeroBytes(data []byte) {
	for i := range data {
		data[i] = 0
	}
}

// DeriveSessionBaseKey derives the session base key from the password hash, the
// authentication proof string and the negotiated version.
func (s *NtlmSessionSecurity) DeriveSessionBaseKey(passwordHash []byte, proofString []byte, version int) ([]byte, error) {
	if len(passwordHash) == 0 {
		return nil, ErrInvalidRequest
	}
	if len(proofString) == 0 {
		return nil, ErrProofMissing
	}
	s.mu.Lock()
	minVersion := s.cfg.MinVersion
	s.mu.Unlock()
	if version <= 0 || version < minVersion {
		return nil, ErrInvalidRequest
	}
	return deriveBaseKey(passwordHash, proofString, version), nil
}

// ComputeAuthChecksum returns the integrity checksum of one authentication
// message under the password hash.
func (s *NtlmSessionSecurity) ComputeAuthChecksum(passwordHash []byte, message []byte) []byte {
	mac := hmac.New(sha256.New, passwordHash)
	writeField(mac, []byte("ntlm-auth-checksum-v2"))
	writeField(mac, message)
	return mac.Sum(nil)
}

// Negotiate agrees the flags of a new session and returns it in the negotiated
// state.
func (s *NtlmSessionSecurity) Negotiate(connID string, flags uint32) (SessionContext, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if connID == "" || flags == 0 {
		s.stats.Rejected++
		return SessionContext{}, ErrInvalidRequest
	}
	const supported = FlagIntegrity | FlagSign | FlagSeal | FlagKeyExch | FlagSessionKey
	if flags&^supported != 0 {
		s.stats.Rejected++
		return SessionContext{}, ErrFlagUnsupported
	}

	s.pruneExpiredLocked()
	if existing, ok := s.sessions[connID]; ok {
		if existing.ctx.State != SessionClosed {
			s.stats.Rejected++
			return SessionContext{}, ErrStateViolation
		}
		// A closed connection may be negotiated again, but the old record must
		// not contribute a key, a sequence high-water mark or replay state to
		// the new incarnation.
		delete(s.sessions, connID)
		s.dropTombstoneLocked(connID)
	}

	if s.cfg.MaxSessions <= 0 || s.activeSessionsLocked() >= s.cfg.MaxSessions {
		s.stats.Rejected++
		return SessionContext{}, ErrSessionBudget
	}

	salt := randomSalt()
	ctx := SessionContext{
		ConnID:     connID,
		Version:    s.versionLocked(),
		Flags:      flags,
		State:      SessionNegotiated,
		Generation: 1,
	}
	rec := &sessionRecord{
		ctx:  ctx,
		salt: salt,
	}
	s.sessions[connID] = rec
	return contextCopy(ctx), nil
}

// Authenticate verifies the three authentication checksums, derives the
// directional keys and moves the session to the authenticated state.
func (s *NtlmSessionSecurity) Authenticate(connID string, exchange AuthExchange, passwordHash []byte) (SessionContext, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.sessions[connID]
	if !ok {
		s.stats.Rejected++
		return SessionContext{}, ErrSessionUnknown
	}
	if rec.ctx.State == SessionClosed {
		s.stats.Rejected++
		return SessionContext{}, s.closedErrorLocked(rec)
	}
	if rec.ctx.State != SessionNegotiated {
		s.stats.Rejected++
		return SessionContext{}, ErrStateViolation
	}
	if len(passwordHash) == 0 {
		s.closeLocked(rec, ErrSessionClosed)
		s.stats.Rejected++
		return SessionContext{}, ErrInvalidRequest
	}

	parts := [3][]byte{exchange.Negotiate, exchange.Challenge, exchange.Authenticate}
	for i := 0; i < len(parts); i++ {
		if len(exchange.Checksums[i]) == 0 {
			s.closeLocked(rec, ErrSessionClosed)
			s.stats.Rejected++
			return SessionContext{}, ErrChecksumMissing
		}
		expected := s.ComputeAuthChecksum(passwordHash, parts[i])
		if !hmac.Equal(expected, exchange.Checksums[i]) {
			s.closeLocked(rec, ErrSessionClosed)
			s.stats.Rejected++
			return SessionContext{}, ErrIntegrity
		}
	}

	proof := authProof(parts)
	baseKey := deriveBaseKey(passwordHash, proof, rec.ctx.Version)
	clientKey := deriveDirectionKey(baseKey, rec.salt, rec.ctx.Generation, DirClient)
	serverKey := deriveDirectionKey(baseKey, rec.salt, rec.ctx.Generation, DirServer)

	now := s.currentTimeLocked()
	rec.baseKey = baseKey
	rec.clientKey = clientKey
	rec.serverKey = serverKey
	rec.ctx.State = SessionAuthenticated
	rec.ctx.ExpiresAt = now.Add(s.cfg.KeyLifetime)
	rec.ctx.ClientKeyID = keyID("client", clientKey)
	rec.ctx.ServerKeyID = keyID("server", serverKey)
	rec.clientSend = 0
	rec.serverSend = 0
	rec.clientRecv = replayState{}
	rec.serverRecv = replayState{}
	s.stats.Authenticated++

	return contextCopy(s.sessionContextLocked(rec)), nil
}

// Protect consumes the next sequence number of one direction and returns the
// signed, optionally sealed message.
func (s *NtlmSessionSecurity) Protect(connID string, direction string, payload []byte) (ProtectedMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validDirection(direction) {
		s.stats.Rejected++
		return ProtectedMessage{}, ErrDirectionMismatch
	}
	rec, ok := s.sessions[connID]
	if !ok {
		s.stats.Rejected++
		return ProtectedMessage{}, ErrSessionUnknown
	}
	if rec.ctx.State == SessionClosed {
		s.stats.Rejected++
		return ProtectedMessage{}, s.closedErrorLocked(rec)
	}
	if rec.ctx.State != SessionAuthenticated {
		s.stats.Rejected++
		return ProtectedMessage{}, ErrStateViolation
	}
	if s.expireLocked(rec) {
		s.stats.Rejected++
		return ProtectedMessage{}, ErrSessionExpired
	}
	if s.cfg.MaxMessageBytes > 0 && len(payload) > s.cfg.MaxMessageBytes {
		s.stats.Rejected++
		return ProtectedMessage{}, ErrMessageTooLarge
	}

	var sendHigh *uint64
	if direction == DirClient {
		sendHigh = &rec.clientSend
	} else {
		sendHigh = &rec.serverSend
	}
	if *sendHigh >= s.cfg.MaxSequence {
		s.stats.Rejected++
		return ProtectedMessage{}, ErrSequenceExhausted
	}
	sequence := *sendHigh + 1

	header := messageHeader(direction, sequence, rec.ctx.Generation)
	ciphertext, err := sealPayload(sessionKey(rec, direction), rec.ctx.Generation, sequence, direction, header, payload, rec.ctx.Flags&FlagSeal != 0)
	if err != nil {
		s.stats.Rejected++
		return ProtectedMessage{}, ErrStateViolation
	}
	signature := signMessage(sessionKey(rec, direction), rec.ctx.Generation, sequence, direction, header, ciphertext)

	*sendHigh = sequence
	s.stats.Protected++
	return ProtectedMessage{
		Direction:  direction,
		Sequence:   sequence,
		Generation: rec.ctx.Generation,
		Header:     append([]byte(nil), header...),
		Ciphertext: ciphertext,
		Signature:  signature,
	}, nil
}

// Unprotect verifies and unwraps one protected message, advancing the receive
// sequence of its direction only on success.
func (s *NtlmSessionSecurity) Unprotect(connID string, msg ProtectedMessage) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validDirection(msg.Direction) {
		s.stats.Rejected++
		return nil, ErrDirectionMismatch
	}
	rec, ok := s.sessions[connID]
	if !ok {
		s.stats.Rejected++
		return nil, ErrSessionUnknown
	}
	if rec.ctx.State == SessionClosed {
		s.stats.Rejected++
		return nil, s.closedErrorLocked(rec)
	}
	if rec.ctx.State != SessionAuthenticated {
		s.stats.Rejected++
		return nil, ErrStateViolation
	}
	if s.expireLocked(rec) {
		s.stats.Rejected++
		return nil, ErrSessionExpired
	}
	if msg.Generation != rec.ctx.Generation {
		s.stats.Rejected++
		if msg.Generation < rec.ctx.Generation {
			return nil, ErrGenerationRetired
		}
		return nil, ErrStateViolation
	}
	if msg.Sequence == 0 {
		s.rejectLocked(true)
		return nil, ErrSequenceReplay
	}
	if msg.Sequence > s.cfg.MaxSequence {
		s.stats.Rejected++
		return nil, ErrSequenceExhausted
	}
	if len(msg.Signature) == 0 {
		s.stats.Rejected++
		return nil, ErrChecksumMissing
	}
	weather := signMessage(sessionKey(rec, msg.Direction), rec.ctx.Generation, msg.Sequence, msg.Direction, msg.Header, msg.Ciphertext)
	if !hmac.Equal(weather, msg.Signature) {
		s.stats.Rejected++
		return nil, ErrIntegrity
	}

	recv := &rec.serverRecv
	if msg.Direction == DirClient {
		recv = &rec.clientRecv
	}
	if !recv.canDeliver(msg.Sequence) {
		s.rejectLocked(true)
		return nil, ErrSequenceReplay
	}

	plaintext, err := openPayload(sessionKey(rec, msg.Direction), rec.ctx.Generation, msg.Sequence, msg.Direction, msg.Header, msg.Ciphertext, rec.ctx.Flags&FlagSeal != 0)
	if err != nil {
		s.stats.Rejected++
		return nil, ErrIntegrity
	}
	recv.commit(msg.Sequence)
	s.stats.Unprotected++
	return plaintext, nil
}

// RotateKeys replaces the message keys with a new generation and resets both
// direction sequences.
func (s *NtlmSessionSecurity) RotateKeys(connID string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.sessions[connID]
	if !ok {
		s.stats.Rejected++
		return 0, ErrSessionUnknown
	}
	if rec.ctx.State == SessionClosed {
		s.stats.Rejected++
		return 0, s.closedErrorLocked(rec)
	}
	if rec.ctx.State != SessionAuthenticated {
		s.stats.Rejected++
		return 0, ErrStateViolation
	}
	if s.expireLocked(rec) {
		s.stats.Rejected++
		return 0, ErrSessionExpired
	}
	if rec.ctx.Generation == ^uint64(0) {
		s.stats.Rejected++
		return 0, ErrSequenceExhausted
	}

	rec.ctx.Generation++
	rec.clientKey = deriveDirectionKey(rec.baseKey, rec.salt, rec.ctx.Generation, DirClient)
	rec.serverKey = deriveDirectionKey(rec.baseKey, rec.salt, rec.ctx.Generation, DirServer)
	rec.ctx.ClientKeyID = keyID("client", rec.clientKey)
	rec.ctx.ServerKeyID = keyID("server", rec.serverKey)
	rec.clientSend = 0
	rec.serverSend = 0
	rec.clientRecv = replayState{}
	rec.serverRecv = replayState{}
	s.stats.Rotated++
	return rec.ctx.Generation, nil
}

// Session returns a copy of one session record.
func (s *NtlmSessionSecurity) Session(connID string) (SessionContext, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.sessions[connID]
	if !ok {
		return SessionContext{}, false
	}
	s.expireLocked(rec)
	return contextCopy(s.sessionContextLocked(rec)), true
}

// CloseConn terminates one session. Repeated closes are accepted.
func (s *NtlmSessionSecurity) CloseConn(connID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.sessions[connID]
	if !ok {
		s.stats.Rejected++
		return ErrSessionUnknown
	}
	s.closeLocked(rec, ErrSessionClosed)
	return nil
}

// Stats reports session and message counters.
func (s *NtlmSessionSecurity) Stats() NtlmStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneExpiredLocked()
	stats := s.stats
	stats.Sessions = s.activeSessionsLocked()
	return stats
}

// Snapshot exports session counters and configuration. Session keys are never
// part of a snapshot.
func (s *NtlmSessionSecurity) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneExpiredLocked()

	stats := s.stats
	stats.Sessions = s.activeSessionsLocked()
	payload, err := json.Marshal(snapshotPayload{Config: s.cfg, Stats: stats})
	if err != nil {
		return nil, ErrBadSnapshot
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	}
	return json.Marshal(envelope)
}

// Restore replaces the table state from a snapshot. Sessions are never revived
// from a snapshot.
func (s *NtlmSessionSecurity) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if !hmac.Equal([]byte(envelope.Checksum), []byte(hex.EncodeToString(sum[:]))) {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Drop keys from any incumbent sessions before replacing the table.
	for _, rec := range s.sessions {
		zeroBytes(rec.baseKey)
		zeroBytes(rec.clientKey)
		zeroBytes(rec.serverKey)
	}
	s.cfg = payload.Config
	s.sessions = make(map[string]*sessionRecord)
	s.stats = payload.Stats
	s.closed = nil
	// A snapshot is deliberately incapable of reviving a session.
	s.stats.Sessions = 0
	return nil
}

func deriveBaseKey(passwordHash, proofString []byte, version int) []byte {
	mac := hmac.New(sha256.New, passwordHash)
	writeField(mac, []byte("ntlm-session-base-key-v2"))
	writeVersion(mac, version)
	writeField(mac, proofString)
	return mac.Sum(nil)
}

func deriveDirectionKey(baseKey, salt []byte, generation uint64, direction string) []byte {
	mac := hmac.New(sha256.New, baseKey)
	writeField(mac, []byte("ntlm-direction-key-v2"))
	writeField(mac, salt)
	writeUint64(mac, generation)
	writeField(mac, []byte(direction))
	return mac.Sum(nil)
}

func keyID(kind string, key []byte) string {
	sum := sha256.Sum256(append([]byte(kind+"-key-id\x00"), key...))
	return hex.EncodeToString(sum[:])
}

func authProof(parts [3][]byte) []byte {
	mac := sha256.New()
	writeField(mac, []byte("ntlm-auth-transcript-v2"))
	for _, part := range parts {
		writeField(mac, part)
	}
	return mac.Sum(nil)
}

func validDirection(direction string) bool {
	return direction == DirClient || direction == DirServer
}

func sessionKey(rec *sessionRecord, direction string) []byte {
	if direction == DirClient {
		return rec.clientKey
	}
	return rec.serverKey
}

func messageHeader(direction string, sequence, generation uint64) []byte {
	header := make([]byte, headerBytes)
	if direction == DirClient {
		header[0] = 0x43
	} else {
		header[0] = 0x53
	}
	binary.LittleEndian.PutUint64(header[1:9], sequence)
	binary.LittleEndian.PutUint64(header[9:17], generation)
	return header
}

func sealPayload(key []byte, generation, sequence uint64, direction string, header, payload []byte, sealed bool) ([]byte, error) {
	if !sealed {
		return append([]byte(nil), payload...), nil
	}
	plain := payload
	out := make([]byte, len(plain))
	for offset := 0; offset < len(plain); offset += sha256.Size {
		counter := uint64(offset / sha256.Size)
		stream := messageStream(key, generation, sequence, direction, header, counter)
		n := len(plain) - offset
		if n > len(stream) {
			n = len(stream)
		}
		for i := 0; i < n; i++ {
			out[offset+i] = plain[offset+i] ^ stream[i]
		}
	}
	return out, nil
}

func openPayload(key []byte, generation, sequence uint64, direction string, header, ciphertext []byte, sealed bool) ([]byte, error) {
	// Sealing is an involution in this implementation; exactly one call to
	// openPayload performs the one decryption operation for an accepted
	// message.
	return sealPayload(key, generation, sequence, direction, header, ciphertext, sealed)
}

func messageStream(key []byte, generation, sequence uint64, direction string, header []byte, counter uint64) []byte {
	mac := hmac.New(sha256.New, key)
	writeField(mac, []byte("ntlm-message-stream-v2"))
	writeUint64(mac, generation)
	writeUint64(mac, sequence)
	writeField(mac, []byte(direction))
	writeField(mac, header)
	writeUint64(mac, counter)
	return mac.Sum(nil)
}

func signMessage(key []byte, generation, sequence uint64, direction string, header, ciphertext []byte) []byte {
	mac := hmac.New(sha256.New, key)
	writeField(mac, []byte("ntlm-message-signature-v2"))
	writeUint64(mac, generation)
	writeUint64(mac, sequence)
	writeField(mac, []byte(direction))
	writeField(mac, header)
	writeField(mac, ciphertext)
	return mac.Sum(nil)
}

func (r *replayState) canDeliver(sequence uint64) bool {
	if sequence > r.high {
		return true
	}
	diff := r.high - sequence
	if diff >= replayWindowBits {
		return false
	}
	mask := uint64(1) << diff
	return r.bitmap&mask == 0
}

func (r *replayState) commit(sequence uint64) {
	if sequence > r.high {
		shift := sequence - r.high
		if shift >= replayWindowBits {
			r.bitmap = 0
		} else {
			r.bitmap <<= shift
		}
		r.bitmap |= 1
		r.high = sequence
		return
	}
	diff := r.high - sequence
	if diff < replayWindowBits {
		r.bitmap |= uint64(1) << diff
	}
}

func randomSalt() []byte {
	salt := make([]byte, sessionSaltBytes)
	if _, err := rand.Read(salt); err == nil {
		return salt
	}
	// crypto/rand is expected to be available; this fallback keeps the module
	// fail-closed rather than sharing a constant salt after an OS entropy
	// failure.
	seq := fallbackSaltSequence.Add(1)
	mac := hmac.New(sha256.New, []byte(fmt.Sprintf("ntlm-session-salt-%d-%d", time.Now().UnixNano(), seq)))
	writeField(mac, []byte("fallback-session-salt"))
	return mac.Sum(nil)[:sessionSaltBytes]
}

type fieldWriter interface {
	Write([]byte) (int, error)
}

func writeUint64(w fieldWriter, value uint64) {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], value)
	_, _ = w.Write(buf[:])
}

func writeVersion(w fieldWriter, version int) {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], uint64(version))
	_, _ = w.Write(buf[:])
}

func writeField(w fieldWriter, data []byte) {
	writeUint64(w, uint64(len(data)))
	_, _ = w.Write(data)
}

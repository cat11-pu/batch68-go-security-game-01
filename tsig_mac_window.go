package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering keys and judging signed messages.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrDuplicateKey    = errors.New("duplicate key name and algorithm")
	ErrInvalidKey      = errors.New("key policy cannot be satisfied")
	ErrUnknownKey      = errors.New("unknown key")
	ErrNoStream        = errors.New("no multi-message stream")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Result codes carried by a signature verdict and its reply.
const (
	CodeNoError  = "NOERROR"
	CodeKeyError = "KEYERR"
	CodeTimeErr  = "TIMEERR"
	CodeMacError = "MACERR"
	CodeTruncErr = "TRUNCERR"
	CodeChainErr = "CHAINERR"
	CodeReplay   = "REPLAY"
)

const (
	macSnapshotVersion = 1
	supportedAlgorithm = "hmac-sha256"

	replyBindingDomain = "gsb/batch68-go-safety-net-14/reply-binding/v1"
	chainDomain        = "gsb/batch68-go-safety-net-14/stream-chain/v1"

	defaultMacMinLength = 8
	defaultMacMaxLength = sha256.Size
	defaultChainLimit   = 1024
	defaultReplayLimit  = 1024
)

// MacConfig bounds one transaction signature verifier.
type MacConfig struct {
	FudgeSeconds    int64
	MaxFudgeSeconds int64
	MinMacLength    int
	MaxMacLength    int
	ReplayCacheSize int
	MaxChainLength  int
}

// KeyRecord is the registered policy of one transaction key.
type KeyRecord struct {
	Name         string
	Algorithm    string
	Secret       []byte
	MinMacLength int
	MaxMacLength int
}

// SignedMessage is one request or reply carrying a transaction signature.
type SignedMessage struct {
	Raw        []byte
	KeyName    string
	Algorithm  string
	SignTime   int64
	Fudge      int64
	OriginalID uint16
	Mac        []byte
}

// ReplyInfo is the signed error or success reply of one verdict.
type ReplyInfo struct {
	Code       string
	ServerTime int64
	Mac        []byte
	ChainedOn  []byte
	KeyName    string
}

// VerifyOutcome is the disposition of one signed message.
type VerifyOutcome struct {
	OK         bool
	Code       string
	ServerTime int64
	Reply      ReplyInfo
}

// MacStats counts the activity of one verifier.
type MacStats struct {
	Requests    int
	Verified    int
	TimeErrors  int
	MacErrors   int
	UnknownKeys int
	Truncated   int
	Chained     int
	Replays     int
	Executed    int
}

// TsigMacWindow verifies transaction signatures inside a fudge window and
// chains multi-message streams.
type TsigMacWindow struct {
	cfg        MacConfig
	mu         sync.Mutex
	keys       map[string]KeyRecord
	applied    int
	streams    map[string]*macStream
	stats      MacStats
	replaySeen map[string]struct{}
	replayRing []string
	replayHead int
	replayLen  int
}

// macStream is the in-memory state of one multi-message stream.
type macStream struct {
	digest   []byte
	nextID   uint16
	messages int
	broken   bool
}

// NewTsigMacWindow builds an empty verifier with the given bounds.
func NewTsigMacWindow(cfg MacConfig) *TsigMacWindow {
	return &TsigMacWindow{
		cfg:        cfg,
		keys:       make(map[string]KeyRecord),
		streams:    make(map[string]*macStream),
		replaySeen: make(map[string]struct{}),
	}
}

// Config returns the bounds the verifier was built with.
func (m *TsigMacWindow) Config() MacConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// RegisterKey registers one key policy.
func (m *TsigMacWindow) RegisterKey(rec KeyRecord) error {
	if strings.TrimSpace(rec.Name) == "" || rec.Algorithm != supportedAlgorithm {
		return ErrInvalidKey
	}
	if len(rec.Secret) == 0 || rec.MinMacLength <= 0 || rec.MaxMacLength <= 0 || rec.MinMacLength > rec.MaxMacLength {
		return ErrInvalidKey
	}

	minLength := m.cfg.MinMacLength
	if minLength <= 0 {
		minLength = defaultMacMinLength
	}
	maxLength := m.cfg.MaxMacLength
	if maxLength <= 0 {
		maxLength = defaultMacMaxLength
	}
	if rec.MinMacLength < minLength || rec.MaxMacLength > maxLength {
		return ErrInvalidKey
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.keys[rec.Name]; exists {
		return ErrDuplicateKey
	}
	m.keys[rec.Name] = cloneKeyRecord(rec)
	return nil
}

// KeyInfo returns the registered policy of one key name.
func (m *TsigMacWindow) KeyInfo(name string) (KeyRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.keys[name]
	if !ok {
		return KeyRecord{}, false
	}
	return cloneKeyRecord(rec), true
}

// DeriveMac derives a truncated digest for one message under one key.
func (m *TsigMacWindow) DeriveMac(keyName string, msg SignedMessage, length int) ([]byte, error) {
	m.mu.Lock()
	rec, ok := m.keys[keyName]
	secret := cloneBytes(rec.Secret)
	m.mu.Unlock()
	if !ok {
		return nil, ErrUnknownKey
	}
	return deriveMacBytes(secret, msg, length), nil
}

// Sign completes one signed message for a registered key.
func (m *TsigMacWindow) Sign(msg SignedMessage, tick int64) (SignedMessage, error) {
	m.mu.Lock()
	rec, ok := m.keys[msg.KeyName]
	m.mu.Unlock()
	if !ok {
		return SignedMessage{}, ErrUnknownKey
	}

	msg.KeyName = rec.Name
	msg.Algorithm = rec.Algorithm
	msg.SignTime = tick
	msg.Fudge = m.Config().FudgeSeconds
	mac, err := m.DeriveMac(rec.Name, msg, rec.MinMacLength)
	if err != nil {
		return SignedMessage{}, err
	}
	msg.Mac = mac
	return msg, nil
}

// Verify judges one signed message without applying any change.
func (m *TsigMacWindow) Verify(msg SignedMessage, tick int64) (VerifyOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.Requests++
	result := m.authenticateLocked(msg, tick)
	if result.Outcome.OK {
		m.stats.Verified++
		result.Outcome.Reply = m.signReplyLocked(result.Key, CodeNoError, tick, msg, nil)
	} else if result.Key.Name != "" && result.Outcome.Reply.Mac == nil {
		result.Outcome.Reply = m.signReplyLocked(result.Key, result.Outcome.Code, tick, msg, nil)
	}
	return result.Outcome, nil
}

// Execute verifies one signed message and applies it once.
func (m *TsigMacWindow) Execute(msg SignedMessage, tick int64) (VerifyOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.Requests++
	result := m.authenticateLocked(msg, tick)
	if !result.Outcome.OK {
		if result.Key.Name != "" && result.Outcome.Reply.Mac == nil {
			result.Outcome.Reply = m.signReplyLocked(result.Key, result.Outcome.Code, tick, msg, nil)
		}
		return result.Outcome, nil
	}

	token := replayToken(msg)
	if _, repeated := m.replaySeen[token]; repeated {
		m.stats.Replays++
		reply := m.signReplyLocked(result.Key, CodeReplay, tick, msg, nil)
		return VerifyOutcome{OK: false, Code: CodeReplay, ServerTime: tick, Reply: reply}, nil
	}
	m.rememberReplayLocked(token)

	m.applied++
	m.stats.Executed++
	m.stats.Verified++
	reply := m.signReplyLocked(result.Key, CodeNoError, tick, msg, nil)
	return VerifyOutcome{OK: true, Code: CodeNoError, ServerTime: tick, Reply: reply}, nil
}

// Applied reports how many messages were applied.
func (m *TsigMacWindow) Applied() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.applied
}

// StartStream opens one multi-message stream.
func (m *TsigMacWindow) StartStream(peer string) error {
	if strings.TrimSpace(peer) == "" {
		return fmt.Errorf("%w: empty stream peer", ErrInvalidArgument)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if stream, exists := m.streams[peer]; exists && !stream.broken {
		return fmt.Errorf("%w: stream %q is already open", ErrInvalidArgument, peer)
	}
	m.streams[peer] = &macStream{
		digest: genesisChainDigest(peer),
		nextID: 1,
	}
	return nil
}

// AdvanceStream verifies and chains one stream message.
func (m *TsigMacWindow) AdvanceStream(peer string, msg SignedMessage, tick int64) (VerifyOutcome, error) {
	if strings.TrimSpace(peer) == "" {
		return VerifyOutcome{}, fmt.Errorf("%w: empty stream peer", ErrInvalidArgument)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.Requests++
	stream, exists := m.streams[peer]
	if !exists || stream.broken {
		return VerifyOutcome{}, fmt.Errorf("%w: %q", ErrNoStream, peer)
	}

	result := m.authenticateLocked(msg, tick)
	if !result.Outcome.OK {
		stream.broken = true
		if result.Key.Name != "" {
			result.Outcome.Reply = m.signReplyLocked(result.Key, result.Outcome.Code, tick, msg, stream.digest)
		}
		return result.Outcome, nil
	}

	if stream.messages >= m.chainLimit() {
		stream.broken = true
		reply := m.signReplyLocked(result.Key, CodeChainErr, tick, msg, stream.digest)
		return VerifyOutcome{OK: false, Code: CodeChainErr, ServerTime: tick, Reply: reply}, nil
	}
	if msg.OriginalID != stream.nextID {
		stream.broken = true
		reply := m.signReplyLocked(result.Key, CodeChainErr, tick, msg, stream.digest)
		return VerifyOutcome{OK: false, Code: CodeChainErr, ServerTime: tick, Reply: reply}, nil
	}

	previousDigest := cloneBytes(stream.digest)
	stream.digest = computeChainDigest(peer, previousDigest, msg)
	stream.nextID = msg.OriginalID + 1
	stream.messages++
	m.stats.Chained++
	m.stats.Verified++

	reply := m.signReplyLocked(result.Key, CodeNoError, tick, msg, stream.digest)
	return VerifyOutcome{OK: true, Code: CodeNoError, ServerTime: tick, Reply: reply}, nil
}

// StreamDigest returns the current chain digest of one stream.
func (m *TsigMacWindow) StreamDigest(peer string) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	stream, exists := m.streams[peer]
	if !exists {
		return nil
	}
	return cloneBytes(stream.digest)
}

// CloseStream closes one multi-message stream.
func (m *TsigMacWindow) CloseStream(peer string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.streams[peer]; !exists {
		return fmt.Errorf("%w: %q", ErrNoStream, peer)
	}
	delete(m.streams, peer)
	return nil
}

// Stats reports the counters of the verifier.
func (m *TsigMacWindow) Stats() MacStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}

// VerifyReply checks the canonical signature carried by a verdict reply.
func (m *TsigMacWindow) VerifyReply(reply ReplyInfo, request SignedMessage) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	key, ok := m.keys[reply.KeyName]
	if !ok || reply.Code == "" || len(reply.Mac) == 0 {
		return false
	}
	expected := m.signReplyLocked(key, reply.Code, reply.ServerTime, request, reply.ChainedOn)
	return subtle.ConstantTimeCompare(expected.Mac, reply.Mac) == 1
}

// Snapshot exports the keys, streams, replay cache and counters.
func (m *TsigMacWindow) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	keys := make([]KeyRecord, 0, len(m.keys))
	for _, rec := range m.keys {
		keys = append(keys, cloneKeyRecord(rec))
	}
	keys = sortKeyRecords(keys)

	streams := make([]streamSnapshot, 0, len(m.streams))
	for peer, stream := range m.streams {
		streams = append(streams, streamSnapshot{
			Peer:     peer,
			Digest:   cloneBytes(stream.digest),
			NextID:   stream.nextID,
			Messages: stream.messages,
			Broken:   stream.broken,
		})
	}
	sort.Slice(streams, func(i, j int) bool { return streams[i].Peer < streams[j].Peer })

	replayOrder := make([]string, 0, m.replayLen)
	for i := 0; i < m.replayLen; i++ {
		index := (m.replayHead + i) % len(m.replayRing)
		replayOrder = append(replayOrder, m.replayRing[index])
	}

	snapshot := macSnapshot{
		Version:     macSnapshotVersion,
		Config:      m.cfg,
		Keys:        keys,
		Applied:     m.applied,
		Streams:     streams,
		Stats:       m.stats,
		ReplayCache: replayOrder,
	}
	return marshalMacSnapshot(snapshot)
}

// Restore replaces the whole verifier state with a snapshot.
func (m *TsigMacWindow) Restore(data []byte) error {
	var snapshot macSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != macSnapshotVersion || snapshot.Config != m.cfg {
		return fmt.Errorf("%w: unsupported version or configuration", ErrBadSnapshot)
	}
	if snapshot.Applied < 0 || snapshot.Stats.Requests < 0 || snapshot.Stats.Verified < 0 ||
		snapshot.Stats.TimeErrors < 0 || snapshot.Stats.MacErrors < 0 || snapshot.Stats.UnknownKeys < 0 ||
		snapshot.Stats.Truncated < 0 || snapshot.Stats.Chained < 0 || snapshot.Stats.Replays < 0 ||
		snapshot.Stats.Executed < 0 || len(snapshot.ReplayCache) > m.replayLimit() {
		return fmt.Errorf("%w: invalid counters or replay cache", ErrBadSnapshot)
	}

	keys := make(map[string]KeyRecord, len(snapshot.Keys))
	minLength := m.cfg.MinMacLength
	if minLength <= 0 {
		minLength = defaultMacMinLength
	}
	maxLength := m.cfg.MaxMacLength
	if maxLength <= 0 {
		maxLength = defaultMacMaxLength
	}
	for _, rec := range snapshot.Keys {
		if strings.TrimSpace(rec.Name) == "" || rec.Algorithm != supportedAlgorithm ||
			len(rec.Secret) == 0 || rec.MinMacLength <= 0 || rec.MaxMacLength <= 0 ||
			rec.MinMacLength > rec.MaxMacLength || rec.MinMacLength < minLength || rec.MaxMacLength > maxLength {
			return fmt.Errorf("%w: invalid key record", ErrBadSnapshot)
		}
		if _, exists := keys[rec.Name]; exists {
			return fmt.Errorf("%w: duplicate key record", ErrBadSnapshot)
		}
		keys[rec.Name] = cloneKeyRecord(rec)
	}

	streams := make(map[string]*macStream, len(snapshot.Streams))
	for _, item := range snapshot.Streams {
		if strings.TrimSpace(item.Peer) == "" {
			return fmt.Errorf("%w: empty stream peer", ErrBadSnapshot)
		}
		if _, exists := streams[item.Peer]; exists {
			return fmt.Errorf("%w: duplicate stream", ErrBadSnapshot)
		}
		if item.Messages < 0 || item.Messages > m.chainLimit() || len(item.Digest) != sha256.Size {
			return fmt.Errorf("%w: invalid stream state", ErrBadSnapshot)
		}
		streams[item.Peer] = &macStream{
			digest:   cloneBytes(item.Digest),
			nextID:   item.NextID,
			messages: item.Messages,
			broken:   item.Broken,
		}
	}

	replaySeen := make(map[string]struct{}, len(snapshot.ReplayCache))
	replayRing := make([]string, m.replayLimit())
	for i, token := range snapshot.ReplayCache {
		if token == "" {
			return fmt.Errorf("%w: empty replay token", ErrBadSnapshot)
		}
		if _, exists := replaySeen[token]; exists {
			return fmt.Errorf("%w: duplicate replay token", ErrBadSnapshot)
		}
		replaySeen[token] = struct{}{}
		replayRing[i] = token
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys = keys
	m.streams = streams
	m.applied = snapshot.Applied
	m.stats = snapshot.Stats
	m.replaySeen = replaySeen
	m.replayRing = replayRing
	m.replayHead = 0
	m.replayLen = len(snapshot.ReplayCache)
	return nil
}

type authenticatedMessage struct {
	Outcome VerifyOutcome
	Key     KeyRecord
}

// authenticateLocked performs the verdict checks. The caller holds m.mu and
// owns all state transitions after the verdict.
func (m *TsigMacWindow) authenticateLocked(msg SignedMessage, tick int64) authenticatedMessage {
	outcome := VerifyOutcome{ServerTime: tick}
	key, exists := m.keys[msg.KeyName]
	if !exists {
		m.stats.UnknownKeys++
		outcome.Code = CodeKeyError
		outcome.Reply = ReplyInfo{Code: CodeKeyError, ServerTime: tick, KeyName: msg.KeyName}
		return authenticatedMessage{Outcome: outcome}
	}

	if msg.Algorithm != key.Algorithm {
		m.stats.UnknownKeys++
		outcome.Code = CodeKeyError
		outcome.Reply = m.signReplyLocked(key, CodeKeyError, tick, msg, nil)
		return authenticatedMessage{Outcome: outcome, Key: key}
	}

	if !macLengthAllowed(key, len(msg.Mac)) {
		m.stats.Truncated++
		outcome.Code = CodeTruncErr
		outcome.Reply = m.signReplyLocked(key, CodeTruncErr, tick, msg, nil)
		return authenticatedMessage{Outcome: outcome, Key: key}
	}

	expectedMAC := deriveMacBytes(key.Secret, msg, len(msg.Mac))
	if subtle.ConstantTimeCompare(expectedMAC, msg.Mac) != 1 {
		m.stats.MacErrors++
		outcome.Code = CodeMacError
		outcome.Reply = m.signReplyLocked(key, CodeMacError, tick, msg, nil)
		return authenticatedMessage{Outcome: outcome, Key: key}
	}

	if !withinTimeWindow(msg.SignTime, tick, effectiveFudge(m.cfg)) {
		m.stats.TimeErrors++
		outcome.Code = CodeTimeErr
		outcome.Reply = m.signReplyLocked(key, CodeTimeErr, tick, msg, nil)
		return authenticatedMessage{Outcome: outcome, Key: key}
	}

	outcome.OK = true
	outcome.Code = CodeNoError
	return authenticatedMessage{Outcome: outcome, Key: key}
}

func (m *TsigMacWindow) signReplyLocked(key KeyRecord, code string, serverTime int64, request SignedMessage, chainedOn []byte) ReplyInfo {
	reply := ReplyInfo{
		Code:       code,
		ServerTime: serverTime,
		KeyName:    key.Name,
		ChainedOn:  cloneBytes(chainedOn),
	}
	replyMessage := SignedMessage{
		Raw:        encodeReplyBinding(code, serverTime, request, chainedOn),
		KeyName:    key.Name,
		Algorithm:  key.Algorithm,
		SignTime:   serverTime,
		Fudge:      m.cfg.FudgeSeconds,
		OriginalID: request.OriginalID,
	}
	reply.Mac = deriveMacBytes(key.Secret, replyMessage, key.MinMacLength)
	return reply
}

func (m *TsigMacWindow) chainLimit() int {
	if m.cfg.MaxChainLength > 0 {
		return m.cfg.MaxChainLength
	}
	return defaultChainLimit
}

func (m *TsigMacWindow) replayLimit() int {
	if m.cfg.ReplayCacheSize > 0 {
		return m.cfg.ReplayCacheSize
	}
	return defaultReplayLimit
}

func (m *TsigMacWindow) rememberReplayLocked(token string) {
	limit := m.replayLimit()
	if m.replayRing == nil || len(m.replayRing) != limit {
		m.replayRing = make([]string, limit)
		m.replayHead = 0
		m.replayLen = 0
	}
	if m.replayLen < limit {
		index := (m.replayHead + m.replayLen) % len(m.replayRing)
		m.replayRing[index] = token
		m.replaySeen[token] = struct{}{}
		m.replayLen++
		return
	}
	oldest := m.replayRing[m.replayHead]
	delete(m.replaySeen, oldest)
	m.replayRing[m.replayHead] = token
	m.replaySeen[token] = struct{}{}
	m.replayHead = (m.replayHead + 1) % len(m.replayRing)
}

func macLengthAllowed(key KeyRecord, length int) bool {
	return length >= key.MinMacLength && length <= key.MaxMacLength
}

func effectiveFudge(cfg MacConfig) int64 {
	window := cfg.FudgeSeconds
	if window < 0 {
		window = 0
	}
	maximum := cfg.MaxFudgeSeconds
	if maximum < 0 {
		return 0
	}
	if window > maximum {
		window = maximum
	}
	return window
}

func withinTimeWindow(signTime, serverTime, fudge int64) bool {
	if fudge < 0 {
		return false
	}
	if serverTime >= signTime {
		distance := uint64(serverTime) - uint64(signTime)
		return distance <= uint64(fudge)
	}
	distance := uint64(signTime) - uint64(serverTime)
	return distance <= uint64(fudge)
}

func replayToken(msg SignedMessage) string {
	var token []byte
	token = appendLengthPrefixed(token, []byte(msg.KeyName))
	token = appendLengthPrefixed(token, []byte(msg.Algorithm))
	token = appendInt64(token, msg.SignTime)
	token = appendInt64(token, msg.Fudge)
	token = appendUint16(token, msg.OriginalID)
	token = appendLengthPrefixed(token, msg.Mac)
	digest := sha256.Sum256(token)
	return hex.EncodeToString(digest[:])
}

func genesisChainDigest(peer string) []byte {
	sum := sha256.Sum256([]byte(chainDomain + "/genesis/" + peer))
	return sum[:]
}

func computeChainDigest(peer string, previous []byte, msg SignedMessage) []byte {
	hasher := sha256.New()
	writeLengthPrefixedHash(hasher, []byte(chainDomain))
	writeLengthPrefixedHash(hasher, []byte(peer))
	writeLengthPrefixedHash(hasher, previous)
	writeUint16Hash(hasher, msg.OriginalID)
	writeInt64Hash(hasher, msg.SignTime)
	writeInt64Hash(hasher, msg.Fudge)
	writeLengthPrefixedHash(hasher, []byte(msg.KeyName))
	writeLengthPrefixedHash(hasher, []byte(msg.Algorithm))
	writeLengthPrefixedHash(hasher, msg.Raw)
	writeLengthPrefixedHash(hasher, msg.Mac)
	return hasher.Sum(nil)
}

func encodeReplyBinding(code string, serverTime int64, request SignedMessage, chainedOn []byte) []byte {
	binding := []byte(replyBindingDomain)
	binding = append(binding, 0)
	binding = appendLengthPrefixed(binding, []byte(code))
	binding = appendInt64(binding, serverTime)
	binding = appendUint16(binding, request.OriginalID)
	binding = appendInt64(binding, request.SignTime)
	binding = appendInt64(binding, request.Fudge)
	binding = appendLengthPrefixed(binding, []byte(request.KeyName))
	binding = appendLengthPrefixed(binding, []byte(request.Algorithm))
	binding = appendLengthPrefixed(binding, request.Raw)
	binding = appendLengthPrefixed(binding, request.Mac)
	binding = appendLengthPrefixed(binding, chainedOn)
	return binding
}

func cloneBytes(input []byte) []byte {
	if len(input) == 0 {
		return nil
	}
	output := make([]byte, len(input))
	copy(output, input)
	return output
}

func cloneKeyRecord(rec KeyRecord) KeyRecord {
	rec.Secret = cloneBytes(rec.Secret)
	return rec
}

func appendLengthPrefixed(dst []byte, value []byte) []byte {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(value)))
	dst = append(dst, length[:]...)
	return append(dst, value...)
}

func appendInt64(dst []byte, value int64) []byte {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], uint64(value))
	return append(dst, encoded[:]...)
}

func appendUint16(dst []byte, value uint16) []byte {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	return append(dst, encoded[:]...)
}

func writeLengthPrefixedHash(hasher interface{ Write([]byte) (int, error) }, value []byte) {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(value)))
	_, _ = hasher.Write(length[:])
	_, _ = hasher.Write(value)
}

func writeInt64Hash(hasher interface{ Write([]byte) (int, error) }, value int64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], uint64(value))
	_, _ = hasher.Write(encoded[:])
}

func writeUint16Hash(hasher interface{ Write([]byte) (int, error) }, value uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	_, _ = hasher.Write(encoded[:])
}

// macSnapshot is the serialized form written by Snapshot.
type macSnapshot struct {
	Version     int              `json:"version"`
	Config      MacConfig        `json:"config"`
	Keys        []KeyRecord      `json:"keys"`
	Applied     int              `json:"applied"`
	Streams     []streamSnapshot `json:"streams"`
	Stats       MacStats         `json:"stats"`
	ReplayCache []string         `json:"replay_cache"`
}

// streamSnapshot is one stream inside a snapshot.
type streamSnapshot struct {
	Peer     string `json:"peer"`
	Digest   []byte `json:"digest"`
	NextID   uint16 `json:"next_id"`
	Messages int    `json:"messages"`
	Broken   bool   `json:"broken"`
}

// deriveMacBytes folds the covered fields into a truncated digest. It is the
// deterministic primitive the verifier uses for every signature.
func deriveMacBytes(secret []byte, msg SignedMessage, length int) []byte {
	sum := sha256.New()
	sum.Write(secret)
	sum.Write(msg.Raw)
	sum.Write([]byte(msg.KeyName))
	sum.Write([]byte(msg.Algorithm))
	var field [8]byte
	binary.BigEndian.PutUint64(field[:], uint64(msg.SignTime))
	sum.Write(field[:])
	binary.BigEndian.PutUint64(field[:], uint64(msg.Fudge))
	sum.Write(field[:])
	binary.BigEndian.PutUint16(field[:2], msg.OriginalID)
	sum.Write(field[:2])
	out := sum.Sum(nil)
	if length > 0 && length < len(out) {
		out = out[:length]
	}
	return out
}

// sortKeyRecords orders key records by name and algorithm.
func sortKeyRecords(keys []KeyRecord) []KeyRecord {
	out := make([]KeyRecord, len(keys))
	copy(out, keys)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Algorithm < out[j].Algorithm
	})
	return out
}

// marshalMacSnapshot encodes a snapshot.
func marshalMacSnapshot(snap macSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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
	cfg     MacConfig
	mu      sync.Mutex
	keys    map[string]KeyRecord
	applied int
	streams map[string]*macStream
	stats   MacStats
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
	return &TsigMacWindow{cfg: cfg}
}

// Config returns the bounds the verifier was built with.
func (m *TsigMacWindow) Config() MacConfig {
	return m.cfg
}

// RegisterKey registers one key policy.
func (m *TsigMacWindow) RegisterKey(rec KeyRecord) error {
	return errNotImplemented
}

// KeyInfo returns the registered policy of one key name.
func (m *TsigMacWindow) KeyInfo(name string) (KeyRecord, bool) {
	return KeyRecord{}, false
}

// DeriveMac derives a truncated digest for one message under one key.
func (m *TsigMacWindow) DeriveMac(keyName string, msg SignedMessage, length int) ([]byte, error) {
	return nil, errNotImplemented
}

// Sign completes one signed message for a registered key.
func (m *TsigMacWindow) Sign(msg SignedMessage, tick int64) (SignedMessage, error) {
	return SignedMessage{}, errNotImplemented
}

// Verify judges one signed message without applying any change.
func (m *TsigMacWindow) Verify(msg SignedMessage, tick int64) (VerifyOutcome, error) {
	return VerifyOutcome{}, errNotImplemented
}

// Execute verifies one signed message and applies it once.
func (m *TsigMacWindow) Execute(msg SignedMessage, tick int64) (VerifyOutcome, error) {
	return VerifyOutcome{}, errNotImplemented
}

// Applied reports how many messages were applied.
func (m *TsigMacWindow) Applied() int {
	return 0
}

// StartStream opens one multi-message stream.
func (m *TsigMacWindow) StartStream(peer string) error {
	return errNotImplemented
}

// AdvanceStream verifies and chains one stream message.
func (m *TsigMacWindow) AdvanceStream(peer string, msg SignedMessage, tick int64) (VerifyOutcome, error) {
	return VerifyOutcome{}, errNotImplemented
}

// StreamDigest returns the current chain digest of one stream.
func (m *TsigMacWindow) StreamDigest(peer string) []byte {
	return nil
}

// CloseStream closes one multi-message stream.
func (m *TsigMacWindow) CloseStream(peer string) error {
	return errNotImplemented
}

// Stats reports the counters of the verifier.
func (m *TsigMacWindow) Stats() MacStats {
	return MacStats{}
}

// Snapshot exports the keys, streams, replay cache and counters.
func (m *TsigMacWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole verifier state with a snapshot.
func (m *TsigMacWindow) Restore(data []byte) error {
	return errNotImplemented
}

// macSnapshot is the serialized form written by Snapshot.
type macSnapshot struct {
	Config  MacConfig
	Keys    []KeyRecord
	Applied int
	Streams []streamSnapshot
	Stats   MacStats
}

// streamSnapshot is one stream inside a snapshot.
type streamSnapshot struct {
	Peer     string
	Digest   []byte
	NextID   uint16
	Messages int
	Broken   bool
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

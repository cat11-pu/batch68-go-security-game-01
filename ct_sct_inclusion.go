package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the transparency verifier.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrLogUnknown      = errors.New("log not registered")
	ErrLogExists       = errors.New("log already registered")
	ErrLogRetired      = errors.New("log retired")
	ErrTreeRollback    = errors.New("tree head size rolled back")
	ErrTreeSize        = errors.New("tree head size out of range")
	ErrSCTUnknown      = errors.New("signed timestamp not found")
	ErrSCTExists       = errors.New("signed timestamp already submitted")
	ErrSCTRetired      = errors.New("signed timestamp retired")
	ErrStaleKey        = errors.New("stale log key generation")
	ErrProofTooLong    = errors.New("inclusion proof exceeds budget")
	ErrProofMissing    = errors.New("inclusion proof missing")
	ErrLogCap          = errors.New("log capacity exhausted")
	ErrSCTCap          = errors.New("signed timestamp capacity exhausted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Log and timestamp states kept by the verifier.
const (
	LogActive   = "active"
	LogRetired  = "retired"
	SCTVerified = "verified"
	SCTRetired  = "retired"
)

// CTConfig bounds one transparency verifier.
type CTConfig struct {
	MaxLogs        int
	MaxSCTs        int
	MaxProofHashes int
	MaxTreeSize    int
}

// LogView is the externally visible state of one transparency log.
type LogView struct {
	LogID        string
	Status       string
	TreeSize     int
	SCTs         int
	KeyRotations int
}

// TreeHeadView is one accepted tree head of a transparency log.
type TreeHeadView struct {
	LogID    string
	TreeSize int
	RootHash string
	Accepted bool
}

// SCT is the signed certificate timestamp presented for verification.
type SCT struct {
	SCTID         string
	LogID         string
	LeafHash      string
	TreeSize      int
	KeyGeneration int
	Proof         []string
}

// SCTView is the externally visible state of one signed timestamp.
type SCTView struct {
	SCTID     string
	LogID     string
	LeafIndex int
	TreeSize  int
	State     string
}

// CTStats counts the activity of one verifier.
type CTStats struct {
	Logs          int
	ActiveLogs    int
	SCTs          int
	Verified      int
	Retired       int
	Rejected      int
	Rollbacks     int
	StaleKeys     int
	ProofRejects  int
	Comparisons   int
	TotalProofLen int
}

// logEntry is one transparency log and the state that is not public.
type logEntry struct {
	view          LogView
	keyGeneration int
	head          TreeHeadView
	sctIDs        []string
}

// sctEntry is one signed timestamp and its leaf placement.
type sctEntry struct {
	view          SCTView
	leafHash      string
	keyGeneration int
	proofLen      int
}

// TransparencyVerifier validates signed timestamps and Merkle inclusion
// proofs against accepted tree heads.
type TransparencyVerifier struct {
	cfg   CTConfig
	mu    sync.Mutex
	seq   uint64
	logs  map[string]*logEntry
	scts  map[string]*sctEntry
	order []string
	stats CTStats
}

// NewTransparencyVerifier builds an empty verifier with the given bounds.
func NewTransparencyVerifier(cfg CTConfig) *TransparencyVerifier {
	return &TransparencyVerifier{
		cfg:  cfg,
		logs: make(map[string]*logEntry),
		scts: make(map[string]*sctEntry),
	}
}

// Configure replaces the bounds of the verifier.
func (v *TransparencyVerifier) Configure(cfg CTConfig) error {
	return errNotImplemented
}

// Config returns the bounds the verifier was built with.
func (v *TransparencyVerifier) Config() CTConfig {
	return v.cfg
}

// RegisterLog adds one transparency log that may accept timestamps.
func (v *TransparencyVerifier) RegisterLog(logID string) (LogView, error) {
	return LogView{}, errNotImplemented
}

// Log returns the public view of one transparency log.
func (v *TransparencyVerifier) Log(logID string) (LogView, bool) {
	return LogView{}, false
}

// Logs lists every registered log in ascending order.
func (v *TransparencyVerifier) Logs() []LogView {
	return nil
}

// RetireLog stops one log from accepting new timestamps.
func (v *TransparencyVerifier) RetireLog(logID string) (LogView, error) {
	return LogView{}, errNotImplemented
}

// RotateLogKey advances the signing key generation of one log.
func (v *TransparencyVerifier) RotateLogKey(logID string) (LogView, error) {
	return LogView{}, errNotImplemented
}

// AcceptTreeHead records one signed tree head after checking monotonicity.
func (v *TransparencyVerifier) AcceptTreeHead(logID string, size int, rootHash string) (TreeHeadView, error) {
	return TreeHeadView{}, errNotImplemented
}

// TreeHead returns the currently accepted tree head of one log.
func (v *TransparencyVerifier) TreeHead(logID string) (TreeHeadView, bool) {
	return TreeHeadView{}, false
}

// TreeHeads lists the accepted tree head of every log.
func (v *TransparencyVerifier) TreeHeads() []TreeHeadView {
	return nil
}

// SubmitSCT verifies one signed timestamp and assigns its leaf placement.
func (v *TransparencyVerifier) SubmitSCT(sct SCT) (SCTView, error) {
	return SCTView{}, errNotImplemented
}

// SCTView returns the public view of one signed timestamp.
func (v *TransparencyVerifier) SCTView(id string) (SCTView, bool) {
	return SCTView{}, false
}

// VerifyInclusion checks one inclusion proof for a submitted timestamp.
func (v *TransparencyVerifier) VerifyInclusion(sctID string, proof []string) (bool, error) {
	return false, errNotImplemented
}

// RetireSCT retires one signed timestamp.
func (v *TransparencyVerifier) RetireSCT(sctID string) (SCTView, error) {
	return SCTView{}, errNotImplemented
}

// SCTCount reports how many timestamps are held.
func (v *TransparencyVerifier) SCTCount() int {
	return 0
}

// SCTsOf reports how many timestamps one log holds.
func (v *TransparencyVerifier) SCTsOf(logID string) int {
	return 0
}

// LeafIndex reports the assigned leaf index of one timestamp.
func (v *TransparencyVerifier) LeafIndex(sctID string) (int, bool) {
	return 0, false
}

// LogCount reports how many logs are registered.
func (v *TransparencyVerifier) LogCount() int {
	return 0
}

// Sequence reports the next logical sequence number.
func (v *TransparencyVerifier) Sequence() uint64 {
	return 0
}

// Stats reports the counters of the verifier.
func (v *TransparencyVerifier) Stats() CTStats {
	return CTStats{}
}

// Snapshot exports logs, tree heads, timestamps and counters.
func (v *TransparencyVerifier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole verifier state with a snapshot.
func (v *TransparencyVerifier) Restore(data []byte) error {
	return errNotImplemented
}

// RemoveLog deletes one log that has no timestamps.
func (v *TransparencyVerifier) RemoveLog(logID string) error {
	return errNotImplemented
}

// ProofHashes reports how many proof hashes one timestamp carries.
func (v *TransparencyVerifier) ProofHashes(sctID string) (int, bool) {
	return 0, false
}

// treeSnapshot is the serialized form written by Snapshot.
type treeSnapshot struct {
	Config CTConfig
	Seq    uint64
	Logs   []logSnapshot
	SCTs   []sctSnapshot
	Stats  CTStats
}

// logSnapshot is one log inside a snapshot.
type logSnapshot struct {
	View          LogView
	KeyGeneration int
	Head          TreeHeadView
	SCTIDs        []string
}

// sctSnapshot is one timestamp inside a snapshot.
type sctSnapshot struct {
	View          SCTView
	LeafHash      string
	KeyGeneration int
	ProofLen      int
}

// marshalTreeSnapshot encodes a snapshot.
func marshalTreeSnapshot(snap treeSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validCTConfig reports whether the bounds are usable.
func validCTConfig(cfg CTConfig) bool {
	return cfg.MaxLogs > 0 && cfg.MaxSCTs > 0 && cfg.MaxProofHashes > 0 && cfg.MaxTreeSize > 0
}

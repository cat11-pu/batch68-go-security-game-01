package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported while negotiating protection and judging frames.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrInvalidCapability = errors.New("protection required without support")
	ErrUnknownPeer       = errors.New("unknown peer")
	ErrPeerBudget        = errors.New("peer budget exhausted")
	ErrStaleEpoch        = errors.New("key epoch does not advance")
	ErrKeyBudget         = errors.New("key budget exhausted")
	ErrUnknownKey        = errors.New("unknown key")
	ErrDuplicateQuery    = errors.New("duplicate query transaction")
	ErrQueryBudget       = errors.New("query budget exhausted")
	ErrUnknownQuery      = errors.New("unknown query transaction")
	ErrBadSnapshot       = errors.New("malformed snapshot")
	ErrEpochMismatch     = errors.New("key epoch mismatch")
)

// Reasons recorded on a frame decision.
const (
	ReasonProtected        = "protected"
	ReasonUnprotected      = "unprotected"
	ReasonReplay           = "replay"
	ReasonCounterWindow    = "counter-window"
	ReasonTerminated       = "terminated"
	ReasonQueryConfirmed   = "query-confirmed"
	ReasonOptionalDropped  = "optional-unprotected"
	ReasonProtectionAbsent = "protection-absent"
)

// PmfConfig bounds one management frame protection session.
type PmfConfig struct {
	MaxPeers       int
	QueryTimeout   int64
	ReplayWindow   int
	MaxQueries     int
	MaxKeysPerPeer int
	MaxDropEvents  int
}

// PeerCapability records the negotiated management frame protection
// capability of one peer.
type PeerCapability struct {
	Addr              string
	ProtectedCapable  bool
	ProtectedRequired bool
}

// KeyInstall is one pairwise or group key offered for installation.
type KeyInstall struct {
	Peer         string
	KeyID        string
	Pairwise     bool
	Epoch        uint64
	InstalledAt  int64
	OverlapUntil int64
}

// FrameResult is the disposition of one management frame.
type FrameResult struct {
	Accepted bool
	KeyID    string
	Epoch    uint64
	Counter  uint64
	Reason   string
}

// SaQuery is one pending security association query transaction.
type SaQuery struct {
	Peer          string
	TransactionID uint64
	StartedAt     int64
	Deadline      int64
	Confirmed     bool
}

// PmfStats counts the activity of one peer.
type PmfStats struct {
	Frames           int
	Accepted         int
	Dropped          int
	Replays          int
	CounterOutWindow int
	Queries          int
	Confirmed        int
	Terminated       int
}

// Dot11PmfSa keeps the protection capability, keys and replay counters of
// each peer.
type Dot11PmfSa struct {
	cfg     PmfConfig
	mu      sync.Mutex
	peers   map[string]*pmfPeer
	queries map[string]map[uint64]*SaQuery
}

// pmfPeer is the in-memory state of one peer.
type pmfPeer struct {
	caps       PeerCapability
	associated bool
	keys       map[string]KeyInstall
	counters   map[string]uint64
	stats      PmfStats
}

// NewDot11PmfSa builds an empty protection manager with the given bounds.
func NewDot11PmfSa(cfg PmfConfig) *Dot11PmfSa {
	return &Dot11PmfSa{cfg: cfg}
}

// Config returns the bounds the manager was built with.
func (d *Dot11PmfSa) Config() PmfConfig {
	return d.cfg
}

// Advertise records the protection capability negotiated with one peer.
func (d *Dot11PmfSa) Advertise(addr string, capable, required bool) error {
	return errNotImplemented
}

// Capability returns the recorded capability of one peer.
func (d *Dot11PmfSa) Capability(addr string) (PeerCapability, bool) {
	return PeerCapability{}, false
}

// InstallKey installs one pairwise or group key for a peer.
func (d *Dot11PmfSa) InstallKey(inst KeyInstall) error {
	return errNotImplemented
}

// KeyEpoch returns the installed epoch of one key identifier.
func (d *Dot11PmfSa) KeyEpoch(addr, keyID string) (uint64, bool) {
	return 0, false
}

// ReceiveRobustFrame judges one protected or unprotected robust management
// frame.
func (d *Dot11PmfSa) ReceiveRobustFrame(addr, keyID string, counter uint64, protected bool, tick int64) (FrameResult, error) {
	return FrameResult{}, errNotImplemented
}

// ReceiveDisassoc judges one disassociation frame.
func (d *Dot11PmfSa) ReceiveDisassoc(addr string, protected bool, tick int64) (FrameResult, error) {
	return FrameResult{}, errNotImplemented
}

// StartSaQuery opens one security association query transaction.
func (d *Dot11PmfSa) StartSaQuery(addr string, transactionID uint64, tick int64) (SaQuery, error) {
	return SaQuery{}, errNotImplemented
}

// AnswerSaQuery settles one security association query transaction.
func (d *Dot11PmfSa) AnswerSaQuery(addr string, transactionID uint64, tick int64) (bool, error) {
	return false, errNotImplemented
}

// ExpireQueries settles every query whose deadline has passed and returns the
// terminated peers in a deterministic order.
func (d *Dot11PmfSa) ExpireQueries(tick int64) []string {
	return nil
}

// Associated reports whether one peer is still associated.
func (d *Dot11PmfSa) Associated(addr string) bool {
	return false
}

// Queries returns the pending query transactions of one peer.
func (d *Dot11PmfSa) Queries(addr string) []SaQuery {
	return nil
}

// HighestCounter returns the highest accepted replay counter of one key.
func (d *Dot11PmfSa) HighestCounter(addr, keyID string) (uint64, bool) {
	return 0, false
}

// Stats reports the counters of one peer.
func (d *Dot11PmfSa) Stats(addr string) PmfStats {
	return PmfStats{}
}

// Snapshot exports the peers, keys, counters and queries.
func (d *Dot11PmfSa) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole manager state with a snapshot.
func (d *Dot11PmfSa) Restore(data []byte) error {
	return errNotImplemented
}

// pmfSnapshot is the serialized form written by Snapshot.
type pmfSnapshot struct {
	Config PmfConfig
	Peers  []pmfPeerSnapshot
}

// pmfPeerSnapshot is one peer inside a snapshot.
type pmfPeerSnapshot struct {
	Caps       PeerCapability
	Associated bool
	Keys       []KeyInstall
	Counters   map[string]uint64
	Stats      PmfStats
	Queries    []SaQuery
}

// sortQueries orders query transactions by identifier.
func sortQueries(queries []SaQuery) []SaQuery {
	out := make([]SaQuery, len(queries))
	copy(out, queries)
	sort.Slice(out, func(i, j int) bool {
		return out[i].TransactionID < out[j].TransactionID
	})
	return out
}

// sortKeys orders key installations by key identifier.
func sortKeys(keys []KeyInstall) []KeyInstall {
	out := make([]KeyInstall, len(keys))
	copy(out, keys)
	sort.Slice(out, func(i, j int) bool {
		return out[i].KeyID < out[j].KeyID
	})
	return out
}

// marshalPmfSnapshot encodes a snapshot.
func marshalPmfSnapshot(snap pmfSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

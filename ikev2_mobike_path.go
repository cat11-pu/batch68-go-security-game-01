package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while moving an IKE security association to a new path.
var (
	ErrBadConfig       = errors.New("invalid mobike configuration")
	ErrSAExists        = errors.New("security association already established")
	ErrUnknownSA       = errors.New("security association not tracked")
	ErrBadAddress      = errors.New("invalid address")
	ErrBadNonce        = errors.New("invalid return routability nonce")
	ErrUnprotected     = errors.New("address update not protected by the association")
	ErrStaleGeneration = errors.New("address update generation not newer")
	ErrUpdateBudget    = errors.New("address update budget for window exhausted")
	ErrNoCandidate     = errors.New("no candidate address recorded")
	ErrNonceMismatch   = errors.New("nonce does not match a recorded candidate")
	ErrVerifyExpired   = errors.New("return routability verification deadline passed")
	ErrSuperseded      = errors.New("candidate superseded by a newer generation")
	ErrBadChildSeq     = errors.New("child sa sequence regression")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// ChildSAState is the child security association state that a path switch must
// preserve unchanged.
type ChildSAState struct {
	OutboundSeq  uint64
	InboundSeq   uint64
	ReplayWindow uint64
	Key          string
}

// MobikeCandidate is one recorded candidate address awaiting return
// routability verification.
type MobikeCandidate struct {
	Address    string
	Nonce      string
	Generation uint64
	Deadline   int64
}

// MobikePath is the current path view of one IKE security association.
type MobikePath struct {
	SAID              string
	LocalAddress      string
	PeerAddress       string
	Generation        uint64
	State             string
	CandidateAddress  string
	CandidateNonce    string
	CandidateDeadline int64
}

// AddressUpdate is one protected UPDATE_SA_ADDRESSES notification.
type AddressUpdate struct {
	SAID       string
	NewAddress string
	Nonce      string
	Protected  bool
	Generation uint64
}

// UpdateResult reports whether a candidate address was recorded.
type UpdateResult struct {
	Accepted         bool
	State            string
	CandidateAddress string
	Generation       uint64
}

// MobikeStats reports path and verification counters.
type MobikeStats struct {
	Established     int
	UpdatesAccepted int
	UpdatesRejected int
	PathSwitches    int
	VerifyFailures  int
	Candidates      int
}

// Ikev2MobikePath models MOBIKE path migration for established IKE security
// associations.
type Ikev2MobikePath struct {
	cfg MobikeConfig
	now int64
	mu  sync.Mutex
}

// MobikeConfig carries the hard limits for candidates, update frequency,
// verification deadlines and nonce bytes.
type MobikeConfig struct {
	MaxCandidates       int
	MaxUpdatesPerWindow int
	UpdateWindow        int64
	VerifyDeadline      int64
	MaxNonceBytes       int
}

// NewIkev2MobikePath builds an empty path table with the supplied limits.
func NewIkev2MobikePath(cfg MobikeConfig) (*Ikev2MobikePath, error) {
	return nil, errNotImplemented
}

// SetNow moves the logical clock used for update windows and verification
// deadlines.
func (i *Ikev2MobikePath) SetNow(now int64) {
}

// Establish creates an active path and its child security association state.
func (i *Ikev2MobikePath) Establish(saID, localAddr, peerAddr, childKey string, outSeq, inSeq, replayWindow uint64) (MobikePath, error) {
	return MobikePath{}, errNotImplemented
}

// Path returns the current path of one security association.
func (i *Ikev2MobikePath) Path(saID string) (MobikePath, bool) {
	return MobikePath{}, false
}

// Child returns the child security association state of one security
// association.
func (i *Ikev2MobikePath) Child(saID string) (ChildSAState, bool) {
	return ChildSAState{}, false
}

// ReceiveUpdate accepts a protected address update and records its candidate
// address for return routability verification.
func (i *Ikev2MobikePath) ReceiveUpdate(update AddressUpdate) (UpdateResult, error) {
	return UpdateResult{}, errNotImplemented
}

// VerifyRoutability checks the echoed nonce and switches the active path to
// the candidate address.
func (i *Ikev2MobikePath) VerifyRoutability(saID, nonce string) (MobikePath, error) {
	return MobikePath{}, errNotImplemented
}

// RecordChildSeq advances the child security association sequence counters.
func (i *Ikev2MobikePath) RecordChildSeq(saID string, outbound, inbound uint64) error {
	return errNotImplemented
}

// Candidates returns the recorded candidates of one security association.
func (i *Ikev2MobikePath) Candidates(saID string) []MobikeCandidate {
	return nil
}

// ActivePathCount reports how many active paths one security association has.
func (i *Ikev2MobikePath) ActivePathCount(saID string) int {
	return 0
}

// Close removes one security association and its path state.
func (i *Ikev2MobikePath) Close(saID string) error {
	return errNotImplemented
}

// Snapshot serialises paths, child states, candidates and counters.
func (i *Ikev2MobikePath) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces paths, child states, candidates and counters from a
// snapshot.
func (i *Ikev2MobikePath) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns path and verification counters.
func (i *Ikev2MobikePath) Stats() MobikeStats {
	return MobikeStats{}
}

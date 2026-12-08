package task

import (
	"errors"
	"sync"
)

// errNotImplemented is reported by every entry point whose node registration,
// lease issuance, migration or snapshot handling is still missing.
var errNotImplemented = errors.New("not implemented")

// Errors reported while registering nodes, managing sessions or restoring a
// snapshot.
var (
	ErrInvalidConfig  = errors.New("invalid lease config")
	ErrInvalidRequest = errors.New("invalid lease request")
	ErrBadNode        = errors.New("invalid node spec")
	ErrDuplicateNode  = errors.New("duplicate node id")
	ErrNodeBudget     = errors.New("node budget exceeded")
	ErrNoCapacity     = errors.New("no free session capacity")
	ErrSessionUnknown = errors.New("unknown session")
	ErrLeaseExpired   = errors.New("session lease expired")
	ErrStaleInput     = errors.New("stale session generation input")
	ErrInputTooLarge  = errors.New("session input too large")
	ErrMigrationLimit = errors.New("migration limit reached")
	ErrBadSnapshot    = errors.New("malformed lease snapshot")
	ErrFrameOrder     = errors.New("frame order violated")
)

// Logical session states reported by Session.
const (
	SessionAssigned   = "assigned"
	SessionRunning    = "running"
	SessionGrace      = "grace"
	SessionFrozen     = "frozen"
	SessionTerminated = "terminated"
)

// LeaseConfig bounds one lease manager.
type LeaseConfig struct {
	SlotsPerNode  int
	LeaseFrames   int64
	GraceFrames   int64
	MaxMigrations int
	MaxNodes      int
	MaxSessions   int
	MaxPayload    int
}

// NodeSpec describes one node that can host sessions.
type NodeSpec struct {
	NodeID   string
	Region   string
	GPU      string
	Bitrates []int
}

// SessionRequest asks for one cloud session.
type SessionRequest struct {
	AccountID  string
	Region     string
	GPU        string
	Bitrate    int
	Priority   int
	SaveDigest string
}

// SessionInfo is the public snapshot of one cloud session.
type SessionInfo struct {
	SessionID   string
	NodeID      string
	Region      string
	GPU         string
	Bitrate     int
	Priority    int
	Generation  int
	ExpiryFrame int64
	State       string
	LastFrame   int
	SaveDigest  string
}

// NodeState reports the slot usage of one node.
type NodeState struct {
	NodeID string
	Slots  int
	Used   int
	Active int
}

// LeaseStats reports how many sessions were started, migrated and reclaimed.
type LeaseStats struct {
	Nodes      int
	Started    int
	Renewed    int
	Expired    int
	Preempted  int
	Migrated   int
	StaleInput int
	Terminated int
	Inputs     int
}

// CloudSessionLease owns the registered nodes, the per-slot leases, the
// session generations and the logical frame cursor.
type CloudSessionLease struct {
	cfg LeaseConfig
	mu  sync.Mutex
}

// NewCloudSessionLease builds a lease manager for the given limits.
func NewCloudSessionLease(cfg LeaseConfig) *CloudSessionLease {
	return &CloudSessionLease{cfg: cfg}
}

// Config returns the limits the manager was built with.
func (l *CloudSessionLease) Config() LeaseConfig {
	return l.cfg
}

// RegisterNode validates and registers one node.
func (l *CloudSessionLease) RegisterNode(spec NodeSpec) error {
	return errNotImplemented
}

// StartSession picks a node with a free slot and issues a session lease.
func (l *CloudSessionLease) StartSession(req SessionRequest) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// Renew extends the lease of one session.
func (l *CloudSessionLease) Renew(sessionID string) error {
	return errNotImplemented
}

// Release terminates one session and frees its slot.
func (l *CloudSessionLease) Release(sessionID string) error {
	return errNotImplemented
}

// Preempt freezes and migrates a low priority victim, then starts a high
// priority session on the freed slot.
func (l *CloudSessionLease) Preempt(victimID string, req SessionRequest) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// Migrate moves one session to a target node and advances its generation.
func (l *CloudSessionLease) Migrate(sessionID string, targetNode string) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// Input accepts one input payload for the current session generation.
func (l *CloudSessionLease) Input(sessionID string, generation int, payload []byte) error {
	return errNotImplemented
}

// Session returns one session by identifier.
func (l *CloudSessionLease) Session(sessionID string) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// NodeState returns the slot usage of one node.
func (l *CloudSessionLease) NodeState(nodeID string) (NodeState, error) {
	return NodeState{}, errNotImplemented
}

// AdvanceFrame moves the logical frame cursor forward.
func (l *CloudSessionLease) AdvanceFrame(frame int64) error {
	return errNotImplemented
}

// Stats returns session, migration and reclaim counters.
func (l *CloudSessionLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Snapshot exports the frame cursor, nodes, sessions, generations and
// counters.
func (l *CloudSessionLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease manager state from a snapshot.
func (l *CloudSessionLease) Restore(data []byte) error {
	return errNotImplemented
}

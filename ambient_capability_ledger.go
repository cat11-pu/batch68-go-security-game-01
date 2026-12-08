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

// Errors reported while raising ambient capabilities and executing files.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrThreadExists      = errors.New("thread already exists")
	ErrUnknownThread     = errors.New("unknown thread")
	ErrThreadBudget      = errors.New("thread budget exhausted")
	ErrCapabilityBudget  = errors.New("capability budget exhausted")
	ErrReject            = errors.New("capability operation rejected")
	ErrAmbientBudget     = errors.New("ambient budget exhausted")
	ErrNoNewPrivs        = errors.New("no new privileges is set")
	ErrBoundingViolation = errors.New("bounding set cannot grow")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// LedgerConfig bounds one capability ledger.
type LedgerConfig struct {
	MaxAmbient      int
	MaxCapabilities int
	SystemMax       int
	MaxThreads      int
}

// CapSet is the four capability sets of one thread.
type CapSet struct {
	Permitted   []string
	Inheritable []string
	Ambient     []string
	Bounding    []string
}

// ThreadState is the published capability state of one thread.
type ThreadState struct {
	ID          string
	Permitted   []string
	Inheritable []string
	Ambient     []string
	Bounding    []string
	NoNewPrivs  bool
	Generation  uint64
}

// ExecOutcome is the disposition of one exec.
type ExecOutcome struct {
	Thread         string
	Effective      []string
	AmbientCleared bool
	Generation     uint64
}

// LedgerStats counts the activity of one ledger.
type LedgerStats struct {
	Threads     int
	Raises      int
	RaiseDenied int
	Drops       int
	Execs       int
	Cleared     int
	Shrinks     int
	Rejects     int
	Rollbacks   int
}

// AmbientCapabilityLedger keeps one capability ledger per thread.
type AmbientCapabilityLedger struct {
	cfg     LedgerConfig
	mu      sync.Mutex
	threads map[string]*threadLedger
	order   []string
	stats   LedgerStats
}

// threadLedger is the in-memory state of one thread.
type threadLedger struct {
	state   ThreadState
	preExec *ThreadState
}

// NewAmbientCapabilityLedger builds an empty ledger with the given bounds.
func NewAmbientCapabilityLedger(cfg LedgerConfig) *AmbientCapabilityLedger {
	return &AmbientCapabilityLedger{cfg: cfg}
}

// Config returns the bounds the ledger was built with.
func (l *AmbientCapabilityLedger) Config() LedgerConfig {
	return l.cfg
}

// CreateThread registers one thread, optionally inheriting a parent snapshot.
func (l *AmbientCapabilityLedger) CreateThread(id, parent string, caps CapSet, noNewPrivs bool) error {
	return errNotImplemented
}

// Thread returns the capability state of one thread.
func (l *AmbientCapabilityLedger) Thread(id string) (ThreadState, bool) {
	return ThreadState{}, false
}

// Threads returns every thread in creation order.
func (l *AmbientCapabilityLedger) Threads() []ThreadState {
	return nil
}

// SetInheritable adds or removes inheritable capabilities of one thread.
func (l *AmbientCapabilityLedger) SetInheritable(thread string, caps []string, add bool) error {
	return errNotImplemented
}

// RaiseAmbient raises ambient capabilities of one thread.
func (l *AmbientCapabilityLedger) RaiseAmbient(thread string, caps []string) error {
	return errNotImplemented
}

// DropAmbient removes ambient capabilities of one thread.
func (l *AmbientCapabilityLedger) DropAmbient(thread string, caps []string) error {
	return errNotImplemented
}

// SetNoNewPrivs marks one thread as forbidden from gaining new privileges.
func (l *AmbientCapabilityLedger) SetNoNewPrivs(thread string) error {
	return errNotImplemented
}

// ShrinkBounding narrows the bounding set of one thread.
func (l *AmbientCapabilityLedger) ShrinkBounding(thread string, caps []string) error {
	return errNotImplemented
}

// Exec applies one exec of a file with the given file capabilities.
func (l *AmbientCapabilityLedger) Exec(thread string, fileCaps []string, privileged bool) (ExecOutcome, error) {
	return ExecOutcome{}, errNotImplemented
}

// RollbackExec restores the capability snapshot taken before the last exec.
func (l *AmbientCapabilityLedger) RollbackExec(thread string) error {
	return errNotImplemented
}

// Stats reports the counters of the ledger.
func (l *AmbientCapabilityLedger) Stats() LedgerStats {
	return LedgerStats{}
}

// Snapshot exports the threads, exec snapshots and counters.
func (l *AmbientCapabilityLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state with a snapshot.
func (l *AmbientCapabilityLedger) Restore(data []byte) error {
	return errNotImplemented
}

// ledgerSnapshot is the serialized form written by Snapshot.
type ledgerSnapshot struct {
	Config  LedgerConfig
	Threads []threadSnapshot
	Stats   LedgerStats
}

// threadSnapshot is one thread inside a snapshot.
type threadSnapshot struct {
	State   ThreadState
	PreExec *ThreadState
}

// normalizeCaps sorts and deduplicates a capability list.
func normalizeCaps(caps []string) []string {
	seen := make(map[string]bool, len(caps))
	out := make([]string, 0, len(caps))
	for _, cap := range caps {
		if cap == "" || seen[cap] {
			continue
		}
		seen[cap] = true
		out = append(out, cap)
	}
	sort.Strings(out)
	return out
}

// unionCaps merges two capability lists into a sorted, deduplicated list.
func unionCaps(left, right []string) []string {
	merged := make([]string, 0, len(left)+len(right))
	merged = append(merged, left...)
	merged = append(merged, right...)
	return normalizeCaps(merged)
}

// marshalLedgerSnapshot encodes a snapshot.
func marshalLedgerSnapshot(snap ledgerSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

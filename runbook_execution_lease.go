package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the runbook execution table.
var (
	ErrConfig            = errors.New("invalid runbook config")
	ErrArgument          = errors.New("invalid runbook argument")
	ErrUnknownRunbook    = errors.New("unknown runbook")
	ErrDuplicateRunbook  = errors.New("runbook already declared")
	ErrRunbookLimit      = errors.New("runbook table full")
	ErrUnknownStep       = errors.New("unknown runbook step")
	ErrDuplicateStep     = errors.New("runbook step already declared")
	ErrStepLimit         = errors.New("runbook step budget exhausted")
	ErrStepOrder         = errors.New("step is not the next pending step")
	ErrStepDone          = errors.New("step already executed")
	ErrLeaseHeld         = errors.New("runbook already has an active lease")
	ErrUnknownLease      = errors.New("unknown execution lease")
	ErrStaleEpoch        = errors.New("stale lease epoch")
	ErrLeaseClosed       = errors.New("lease is already closed")
	ErrLeaseNotCurrent   = errors.New("lease is not the current lease of the runbook")
	ErrRunbookIncomplete = errors.New("runbook still has pending steps")
	ErrLeaseLimit        = errors.New("lease table full")
	ErrSnapshot          = errors.New("malformed runbook snapshot")
	ErrInvariant         = errors.New("runbook table invariant violated")
)

// Lease states kept by the execution table.
const (
	LeaseActive    = "active"
	LeaseReleased  = "released"
	LeaseExpired   = "expired"
	LeaseCompleted = "completed"
)

// Config bounds one runbook execution table.
type Config struct {
	MaxRunbooks int // runbooks the table may hold
	MaxSteps    int // steps one runbook may hold
	MaxLeases   int // execution leases the table may hold
	MaxScan     int // entries one operation may inspect
}

// RunbookView reports one runbook and its execution progress.
type RunbookView struct {
	ID       string
	Steps    int
	Done     int
	Pending  int
	Executor string
	Epoch    uint64
	Revision uint64
}

// StepView reports one declared runbook step.
type StepView struct {
	Runbook  string
	Step     string
	Ordinal  int
	Done     bool
	Executor string
	Epoch    uint64
	Revision uint64
}

// LeaseView reports one execution lease.
type LeaseView struct {
	ID       uint64
	Runbook  string
	Executor string
	State    string
	Epoch    uint64
	Steps    int
	Revision uint64
}

// StepReceipt is the outcome of one accepted step submission.
type StepReceipt struct {
	Lease    uint64
	Runbook  string
	Step     string
	Executor string
	Epoch    uint64
	Done     int
	Pending  int
	Scanned  int
	Revision uint64
}

// ExpireReport describes one accepted lease expiry.
type ExpireReport struct {
	Runbook  string
	Lease    uint64
	Epoch    uint64
	Expired  bool
	Scanned  int
	Revision uint64
}

// CompleteReport describes one accepted runbook completion.
type CompleteReport struct {
	Lease    uint64
	Runbook  string
	Executor string
	Epoch    uint64
	Steps    int
	State    string
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the table.
type Summary struct {
	Runbooks     int
	Steps        int
	Done         int
	Pending      int
	ActiveLeases int
	Leases       int
	Revision     uint64
}

// Stats counts the activity of one table.
type Stats struct {
	Declared  int64
	Steps     int64
	Acquires  int64
	Renews    int64
	Releases  int64
	Expiries  int64
	Submits   int64
	Completes int64
	Rejected  int64
	Restores  int64
	Runbooks  int
	StepCount int
	DoneCount int
	Active    int
	Scanned   int
	Revision  uint64
}

// stepRow is one declared runbook step and its execution record.
type stepRow struct {
	name     string
	ordinal  int
	done     bool
	executor string
	epoch    uint64
	revision uint64
}

// runbookRow is one runbook, its ordered steps and its current lease.
type runbookRow struct {
	id       string
	steps    []*stepRow
	epoch    uint64
	current  uint64
	revision uint64
}

// leaseRow is one execution lease over one runbook.
type leaseRow struct {
	id       uint64
	runbook  string
	executor string
	state    string
	epoch    uint64
	steps    int
	revision uint64
}

// RunbookExecutionLease arbitrates the runbook table and the execution lease
// table. The runbook table keeps the ordered steps and the execution record of
// each step; the lease table keeps one epoch per acquisition and the current
// lease of every runbook. Both sides share one runbook budget, one step budget,
// one lease budget, one lease epoch line and one set of counters.
type RunbookExecutionLease struct {
	cfg Config

	mu         sync.Mutex
	generation uint64
	nextLease  uint64
	runbooks   map[string]*runbookRow
	leases     map[uint64]*leaseRow
	stats      Stats
	lastLease  LeaseView
	lastSubmit StepReceipt
	lastExpire ExpireReport
}

// NewRunbookExecutionLease builds a usable, empty table with the given bounds.
func NewRunbookExecutionLease(cfg Config) *RunbookExecutionLease {
	return &RunbookExecutionLease{
		cfg:      cfg,
		runbooks: make(map[string]*runbookRow),
		leases:   make(map[uint64]*leaseRow),
	}
}

// Config returns the bounds the table was built with.
func (t *RunbookExecutionLease) Config() Config {
	return t.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the runbooks, steps or leases already held.
// Configure does not advance the revision.
func (t *RunbookExecutionLease) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision.
func (t *RunbookExecutionLease) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

// DeclareRunbook registers one runbook with no steps yet.
func (t *RunbookExecutionLease) DeclareRunbook(id string) (RunbookView, error) {
	return RunbookView{}, errNotImplemented
}

// DeclareStep appends one step to a runbook. Steps are executed in declaration
// order and identifiers are unique inside the runbook.
func (t *RunbookExecutionLease) DeclareStep(runbook string, step string) (StepView, error) {
	return StepView{}, errNotImplemented
}

// Runbook reports one runbook and its progress.
func (t *RunbookExecutionLease) Runbook(id string) (RunbookView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return RunbookView{}, false
}

// Runbooks lists every runbook in ascending identifier order.
func (t *RunbookExecutionLease) Runbooks() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// RunbookCount reports how many runbooks are declared.
func (t *RunbookExecutionLease) RunbookCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// Steps lists the steps of one runbook in declaration order.
func (t *RunbookExecutionLease) Steps(runbook string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// Step reports one declared step of one runbook.
func (t *RunbookExecutionLease) Step(runbook string, step string) (StepView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return StepView{}, false
}

// PendingSteps lists, in declaration order, the steps that still have to run.
func (t *RunbookExecutionLease) PendingSteps(runbook string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// DoneSteps lists, in execution order, the steps that already ran.
func (t *RunbookExecutionLease) DoneSteps(runbook string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// ExecutionGeneration reports the lease epoch line of one runbook. It moves
// forward on every acquisition and is carried by every executed step.
func (t *RunbookExecutionLease) ExecutionGeneration(runbook string) (uint64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0, false
}

// Acquire takes the execution lease of one runbook for one executor. A runbook
// that already has an active lease must be released or expired first; every
// acquisition advances the lease epoch line.
func (t *RunbookExecutionLease) Acquire(runbook string, executor string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Renew keeps one active lease alive. The lease identifier and the epoch must
// both belong to the current lease.
func (t *RunbookExecutionLease) Renew(id uint64, epoch uint64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// ReleaseLease closes one active lease voluntarily.
func (t *RunbookExecutionLease) ReleaseLease(id uint64, epoch uint64) error {
	return errNotImplemented
}

// ExpireLease closes the active lease of one runbook because it ran out. The
// generation must match the runbook's current lease epoch.
func (t *RunbookExecutionLease) ExpireLease(runbook string, generation uint64) (ExpireReport, error) {
	return ExpireReport{}, errNotImplemented
}

// Lease reports the current active lease of one runbook.
func (t *RunbookExecutionLease) Lease(runbook string) (LeaseView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return LeaseView{}, false
}

// LeaseByID reports one lease, closed or not.
func (t *RunbookExecutionLease) LeaseByID(id uint64) (LeaseView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return LeaseView{}, false
}

// Leases lists every lease in ascending identifier order.
func (t *RunbookExecutionLease) Leases() []uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// ActiveLeases lists, in ascending identifier order, the leases that may still
// accept step submissions.
func (t *RunbookExecutionLease) ActiveLeases() []uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// SubmitStep executes one step under one lease. The lease must be the current
// active lease of the runbook, the epoch must match, and the step must be the
// next pending step; a step can execute at most once inside one lease epoch.
func (t *RunbookExecutionLease) SubmitStep(id uint64, epoch uint64, step string) (StepReceipt, error) {
	return StepReceipt{}, errNotImplemented
}

// CompleteRunbook closes one lease after every step has executed.
func (t *RunbookExecutionLease) CompleteRunbook(id uint64, epoch uint64) (CompleteReport, error) {
	return CompleteReport{}, errNotImplemented
}

// Snapshot exports the table as opaque bytes.
func (t *RunbookExecutionLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with one exported earlier. The bounds,
// runbooks, declared steps, execution records, lease epoch lines, lease rows
// and counters of the snapshot are restored together; a malformed payload is
// rejected atomically.
func (t *RunbookExecutionLease) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the table.
func (t *RunbookExecutionLease) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the table.
func (t *RunbookExecutionLease) Summary() Summary {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the table.
func (t *RunbookExecutionLease) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Stats{}
}

// LastLease reports the most recent acquisition.
func (t *RunbookExecutionLease) LastLease() LeaseView {
	t.mu.Lock()
	defer t.mu.Unlock()
	return LeaseView{}
}

// LastSubmit reports the most recent accepted step submission.
func (t *RunbookExecutionLease) LastSubmit() StepReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return StepReceipt{}
}

// LastExpire reports the most recent accepted lease expiry.
func (t *RunbookExecutionLease) LastExpire() ExpireReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return ExpireReport{}
}

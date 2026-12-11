package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
	"unsafe"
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

const (
	snapshotMagic   = "RBLXSNAP"
	snapshotVersion = uint16(3)
	indexedScanned  = 1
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
	id        string
	steps     []*stepRow
	doneCount int
	epoch     uint64
	current   uint64
	revision  uint64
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

// stepKey is the direct index key for one declared step.
type stepKey struct {
	runbook string
	step    string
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
	steps      map[stepKey]*stepRow
	stats      Stats
	lastLease  LeaseView
	lastSubmit StepReceipt
	lastExpire ExpireReport

	lazyRunbooks        bool
	lazyRunbookCount    uint64
	runbookIndex        map[string]uint32
	runbookDirectory    []byte
	runbookSectionStart int
	runbookSectionEnd   int

	lazyLeases          bool
	lazyLeaseCount      uint64
	snapshotBody        []byte
	leaseDirectory      []byte
	leaseDirectoryStart int
}

// NewRunbookExecutionLease builds a usable, empty table with the given bounds.
func NewRunbookExecutionLease(cfg Config) *RunbookExecutionLease {
	return &RunbookExecutionLease{
		cfg:      cfg,
		runbooks: make(map[string]*runbookRow),
		leases:   make(map[uint64]*leaseRow),
		steps:    make(map[stepKey]*stepRow),
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxRunbooks > 0 && cfg.MaxSteps > 0 && cfg.MaxLeases > 0 && cfg.MaxScan > 0
}

func (t *RunbookExecutionLease) noteRejectedLocked() {
	t.stats.Rejected++
}

func (t *RunbookExecutionLease) bumpRevisionLocked() uint64 {
	t.generation++
	return t.generation
}

func leaseViewLocked(row *leaseRow) LeaseView {
	return LeaseView{
		ID:       row.id,
		Runbook:  row.runbook,
		Executor: row.executor,
		State:    row.state,
		Epoch:    row.epoch,
		Steps:    row.steps,
		Revision: row.revision,
	}
}

func stepViewLocked(runbook string, row *stepRow) StepView {
	return StepView{
		Runbook:  runbook,
		Step:     row.name,
		Ordinal:  row.ordinal,
		Done:     row.done,
		Executor: row.executor,
		Epoch:    row.epoch,
		Revision: row.revision,
	}
}

func (t *RunbookExecutionLease) runbookViewLocked(row *runbookRow) RunbookView {
	executor := ""
	if row.current != 0 {
		if current, ok := t.leaseByIDLocked(row.current); ok && current.state == LeaseActive {
			executor = current.executor
		}
	}
	return RunbookView{
		ID:       row.id,
		Steps:    len(row.steps),
		Done:     row.doneCount,
		Pending:  len(row.steps) - row.doneCount,
		Executor: executor,
		Epoch:    row.epoch,
		Revision: row.revision,
	}
}

func sortedRunbookIDsLocked(t *RunbookExecutionLease) []string {
	ids := make([]string, 0, len(t.runbooks))
	for id := range t.runbooks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedLeaseIDsLocked(t *RunbookExecutionLease, activeOnly bool) []uint64 {
	ids := make([]uint64, 0, len(t.leases))
	for id, row := range t.leases {
		if row != nil && (!activeOnly || row.state == LeaseActive) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (t *RunbookExecutionLease) runbookByIDLocked(id string) (*runbookRow, bool) {
	if id == "" {
		return nil, false
	}
	if row, exists := t.runbooks[id]; exists {
		return row, true
	}
	if !t.lazyRunbooks {
		return nil, false
	}
	index, exists := t.runbookIndex[id]
	if !exists || index == 0 || uint64(index) > t.lazyRunbookCount {
		return nil, false
	}
	row, err := t.decodeLazyRunbookLocked(index)
	if err != nil {
		return nil, false
	}
	t.runbooks[row.id] = row
	for _, step := range row.steps {
		t.steps[stepKey{runbook: row.id, step: step.name}] = step
	}
	return row, true
}

func (t *RunbookExecutionLease) leaseByIDLocked(id uint64) (*leaseRow, bool) {
	if id == 0 {
		return nil, false
	}
	if lease, exists := t.leases[id]; exists {
		return lease, true
	}
	if t.lazyLeases && id <= t.lazyLeaseCount {
		decoded, err := t.decodeLazyLeaseLocked(id)
		if err != nil {
			return nil, false
		}
		lease := decoded
		t.leases[id] = &lease
		return &lease, true
	}
	return nil, false
}

func (t *RunbookExecutionLease) leaseCountLocked() int {
	return int(t.nextLease)
}

// Config returns the bounds the table was built with.
func (t *RunbookExecutionLease) Config() Config {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the runbooks, steps or leases already held.
// Configure does not advance the revision.
func (t *RunbookExecutionLease) Configure(cfg Config) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if err := t.loadAllLazyRunbooksLocked(); err != nil {
		return ErrSnapshot
	}
	if !validConfig(cfg) || cfg.MaxRunbooks < len(t.runbooks) || cfg.MaxLeases < t.leaseCountLocked() {
		t.noteRejectedLocked()
		return ErrConfig
	}
	maxSteps := 0
	for _, runbook := range t.runbooks {
		if len(runbook.steps) > maxSteps {
			maxSteps = len(runbook.steps)
		}
	}
	if cfg.MaxSteps < maxSteps {
		t.noteRejectedLocked()
		return ErrConfig
	}

	t.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (t *RunbookExecutionLease) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

// DeclareRunbook registers one runbook with no steps yet.
func (t *RunbookExecutionLease) DeclareRunbook(id string) (RunbookView, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if id == "" {
		t.noteRejectedLocked()
		return RunbookView{}, ErrArgument
	}
	if err := t.loadAllLazyRunbooksLocked(); err != nil {
		return RunbookView{}, ErrSnapshot
	}
	if _, exists := t.runbooks[id]; exists {
		t.noteRejectedLocked()
		return RunbookView{}, ErrDuplicateRunbook
	}
	if len(t.runbooks) >= t.cfg.MaxRunbooks {
		t.noteRejectedLocked()
		return RunbookView{}, ErrRunbookLimit
	}

	revision := t.bumpRevisionLocked()
	row := &runbookRow{id: id, revision: revision}
	t.runbooks[id] = row
	t.stats.Declared++
	return t.runbookViewLocked(row), nil
}

// DeclareStep appends one step to a runbook. Steps are executed in declaration
// order and identifiers are unique inside the runbook.
func (t *RunbookExecutionLease) DeclareStep(runbook string, step string) (StepView, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if runbook == "" || step == "" {
		t.noteRejectedLocked()
		return StepView{}, ErrArgument
	}
	row, exists := t.runbookByIDLocked(runbook)
	if !exists {
		t.noteRejectedLocked()
		return StepView{}, ErrUnknownRunbook
	}
	key := stepKey{runbook: runbook, step: step}
	if _, exists := t.steps[key]; exists {
		t.noteRejectedLocked()
		return StepView{}, ErrDuplicateStep
	}
	if len(row.steps) >= t.cfg.MaxSteps {
		t.noteRejectedLocked()
		return StepView{}, ErrStepLimit
	}

	revision := t.bumpRevisionLocked()
	stepRow := &stepRow{
		name:     step,
		ordinal:  len(row.steps) + 1,
		revision: revision,
	}
	row.steps = append(row.steps, stepRow)
	row.revision = revision
	t.steps[key] = stepRow
	t.stats.Steps++
	return stepViewLocked(runbook, stepRow), nil
}

// Runbook reports one runbook and its progress.
func (t *RunbookExecutionLease) Runbook(id string) (RunbookView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, exists := t.runbookByIDLocked(id)
	if !exists {
		return RunbookView{}, false
	}
	return t.runbookViewLocked(row), true
}

// Runbooks lists every runbook in ascending identifier order.
func (t *RunbookExecutionLease) Runbooks() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.loadAllLazyRunbooksLocked(); err != nil {
		return nil
	}
	return sortedRunbookIDsLocked(t)
}

// RunbookCount reports how many runbooks are declared.
func (t *RunbookExecutionLease) RunbookCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	_ = t.loadAllLazyRunbooksLocked()
	return len(t.runbooks)
}

// Steps lists the steps of one runbook in declaration order.
func (t *RunbookExecutionLease) Steps(runbook string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, exists := t.runbookByIDLocked(runbook)
	if !exists {
		return nil
	}
	names := make([]string, 0, len(row.steps))
	for _, step := range row.steps {
		names = append(names, step.name)
	}
	return names
}

// Step reports one declared step of one runbook.
func (t *RunbookExecutionLease) Step(runbook string, step string) (StepView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.runbookByIDLocked(runbook); !exists {
		return StepView{}, false
	}
	row, exists := t.steps[stepKey{runbook: runbook, step: step}]
	if !exists {
		return StepView{}, false
	}
	return stepViewLocked(runbook, row), true
}

// PendingSteps lists, in declaration order, the steps that still have to run.
func (t *RunbookExecutionLease) PendingSteps(runbook string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, exists := t.runbookByIDLocked(runbook)
	if !exists {
		return nil
	}
	names := make([]string, 0, len(row.steps)-row.doneCount)
	for _, step := range row.steps {
		if !step.done {
			names = append(names, step.name)
		}
	}
	return names
}

// DoneSteps lists, in execution order, the steps that already ran.
func (t *RunbookExecutionLease) DoneSteps(runbook string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, exists := t.runbookByIDLocked(runbook)
	if !exists {
		return nil
	}
	names := make([]string, 0, row.doneCount)
	for _, step := range row.steps {
		if step.done {
			names = append(names, step.name)
		}
	}
	return names
}

// ExecutionGeneration reports the lease epoch line of one runbook. It moves
// forward on every acquisition and is carried by every executed step.
func (t *RunbookExecutionLease) ExecutionGeneration(runbook string) (uint64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, exists := t.runbookByIDLocked(runbook)
	if !exists {
		return 0, false
	}
	return row.epoch, true
}

// Acquire takes the execution lease of one runbook for one executor. A runbook
// that already has an active lease must be released or expired first; every
// acquisition advances the lease epoch line.
func (t *RunbookExecutionLease) Acquire(runbook string, executor string) (LeaseView, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if runbook == "" || executor == "" {
		t.noteRejectedLocked()
		return LeaseView{}, ErrArgument
	}
	row, exists := t.runbookByIDLocked(runbook)
	if !exists {
		t.noteRejectedLocked()
		return LeaseView{}, ErrUnknownRunbook
	}
	if row.current != 0 {
		if current, ok := t.leaseByIDLocked(row.current); ok && current.state == LeaseActive {
			t.noteRejectedLocked()
			return LeaseView{}, ErrLeaseHeld
		}
	}
	if t.nextLease >= uint64(t.cfg.MaxLeases) {
		t.noteRejectedLocked()
		return LeaseView{}, ErrLeaseLimit
	}

	revision := t.bumpRevisionLocked()
	t.nextLease++
	row.epoch++
	lease := &leaseRow{
		id:       t.nextLease,
		runbook:  runbook,
		executor: executor,
		state:    LeaseActive,
		epoch:    row.epoch,
		revision: revision,
	}
	t.leases[lease.id] = lease
	row.current = lease.id
	row.revision = revision
	t.stats.Acquires++

	view := leaseViewLocked(lease)
	t.lastLease = view
	return view, nil
}

// Renew keeps one active lease alive. The lease identifier and the epoch must
// both belong to the current lease.
func (t *RunbookExecutionLease) Renew(id uint64, epoch uint64) (LeaseView, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	lease, exists := t.leaseByIDLocked(id)
	if !exists {
		t.noteRejectedLocked()
		return LeaseView{}, ErrUnknownLease
	}
	runbook, exists := t.runbookByIDLocked(lease.runbook)
	if !exists {
		t.noteRejectedLocked()
		return LeaseView{}, ErrInvariant
	}
	if epoch != lease.epoch || epoch != runbook.epoch {
		t.noteRejectedLocked()
		return LeaseView{}, ErrStaleEpoch
	}
	if lease.state != LeaseActive {
		t.noteRejectedLocked()
		return LeaseView{}, ErrLeaseClosed
	}
	if runbook.current != lease.id {
		t.noteRejectedLocked()
		return LeaseView{}, ErrLeaseNotCurrent
	}

	revision := t.bumpRevisionLocked()
	lease.revision = revision
	t.stats.Renews++
	t.stats.Scanned = indexedScanned
	return leaseViewLocked(lease), nil
}

// ReleaseLease closes one active lease voluntarily.
func (t *RunbookExecutionLease) ReleaseLease(id uint64, epoch uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	lease, exists := t.leaseByIDLocked(id)
	if !exists {
		t.noteRejectedLocked()
		return ErrUnknownLease
	}
	runbook, exists := t.runbookByIDLocked(lease.runbook)
	if !exists {
		t.noteRejectedLocked()
		return ErrInvariant
	}
	if epoch != lease.epoch || epoch != runbook.epoch {
		t.noteRejectedLocked()
		return ErrStaleEpoch
	}
	if lease.state != LeaseActive {
		t.noteRejectedLocked()
		return ErrLeaseClosed
	}
	if runbook.current != lease.id {
		t.noteRejectedLocked()
		return ErrLeaseNotCurrent
	}

	revision := t.bumpRevisionLocked()
	lease.state = LeaseReleased
	lease.revision = revision
	runbook.current = 0
	runbook.revision = revision
	t.stats.Releases++
	return nil
}

// ExpireLease closes the active lease of one runbook because it ran out. The
// generation must match the runbook's current lease epoch.
func (t *RunbookExecutionLease) ExpireLease(runbook string, generation uint64) (ExpireReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if runbook == "" {
		t.noteRejectedLocked()
		return ExpireReport{}, ErrArgument
	}
	row, exists := t.runbookByIDLocked(runbook)
	if !exists {
		t.noteRejectedLocked()
		return ExpireReport{}, ErrUnknownRunbook
	}
	if generation != row.epoch {
		t.noteRejectedLocked()
		return ExpireReport{}, ErrStaleEpoch
	}
	if row.current == 0 {
		t.noteRejectedLocked()
		return ExpireReport{}, ErrLeaseNotCurrent
	}
	lease, exists := t.leaseByIDLocked(row.current)
	if !exists || lease.runbook != runbook || lease.id != row.current {
		t.noteRejectedLocked()
		return ExpireReport{}, ErrInvariant
	}
	if generation != lease.epoch {
		t.noteRejectedLocked()
		return ExpireReport{}, ErrStaleEpoch
	}
	if lease.state != LeaseActive {
		t.noteRejectedLocked()
		return ExpireReport{}, ErrLeaseClosed
	}

	revision := t.bumpRevisionLocked()
	lease.state = LeaseExpired
	lease.revision = revision
	row.current = 0
	row.revision = revision
	t.stats.Expiries++

	report := ExpireReport{
		Runbook:  row.id,
		Lease:    lease.id,
		Epoch:    lease.epoch,
		Expired:  true,
		Scanned:  indexedScanned,
		Revision: revision,
	}
	t.lastExpire = report
	t.stats.Scanned = indexedScanned
	return report, nil
}

// Lease reports the current active lease of one runbook.
func (t *RunbookExecutionLease) Lease(runbook string) (LeaseView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, exists := t.runbookByIDLocked(runbook)
	if !exists || row.current == 0 {
		return LeaseView{}, false
	}
	lease, exists := t.leaseByIDLocked(row.current)
	if !exists || lease.state != LeaseActive {
		return LeaseView{}, false
	}
	return leaseViewLocked(lease), true
}

// LeaseByID reports one lease, closed or not.
func (t *RunbookExecutionLease) LeaseByID(id uint64) (LeaseView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	lease, exists := t.leaseByIDLocked(id)
	if !exists {
		return LeaseView{}, false
	}
	return leaseViewLocked(lease), true
}

// Leases lists every lease in ascending identifier order.
func (t *RunbookExecutionLease) Leases() []uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.loadAllLazyLeasesLocked(); err != nil {
		return nil
	}
	return sortedLeaseIDsLocked(t, false)
}

// ActiveLeases lists, in ascending identifier order, the leases that may still
// accept step submissions.
func (t *RunbookExecutionLease) ActiveLeases() []uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.loadAllLazyLeasesLocked(); err != nil {
		return nil
	}
	return sortedLeaseIDsLocked(t, true)
}

// SubmitStep executes one step under one lease. The lease must be the current
// active lease of the runbook, the epoch must match, and the step must be the
// next pending step; a step can execute at most once inside one lease epoch.
func (t *RunbookExecutionLease) SubmitStep(id uint64, epoch uint64, step string) (StepReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if step == "" {
		t.noteRejectedLocked()
		return StepReceipt{}, ErrArgument
	}
	lease, exists := t.leaseByIDLocked(id)
	if !exists {
		t.noteRejectedLocked()
		return StepReceipt{}, ErrUnknownLease
	}
	runbook, exists := t.runbookByIDLocked(lease.runbook)
	if !exists {
		t.noteRejectedLocked()
		return StepReceipt{}, ErrInvariant
	}
	if epoch != lease.epoch || epoch != runbook.epoch {
		t.noteRejectedLocked()
		return StepReceipt{}, ErrStaleEpoch
	}
	if lease.state != LeaseActive {
		t.noteRejectedLocked()
		return StepReceipt{}, ErrLeaseClosed
	}
	if runbook.current != lease.id {
		t.noteRejectedLocked()
		return StepReceipt{}, ErrLeaseNotCurrent
	}

	stepRow, exists := t.steps[stepKey{runbook: runbook.id, step: step}]
	if !exists {
		return StepReceipt{}, ErrUnknownStep
	}
	if stepRow.done {
		t.noteRejectedLocked()
		return StepReceipt{}, ErrStepDone
	}
	if runbook.doneCount >= len(runbook.steps) || stepRow != runbook.steps[runbook.doneCount] {
		t.noteRejectedLocked()
		return StepReceipt{}, ErrStepOrder
	}

	revision := t.bumpRevisionLocked()
	stepRow.done = true
	stepRow.executor = lease.executor
	stepRow.epoch = lease.epoch
	stepRow.revision = revision
	lease.steps++
	lease.revision = revision
	runbook.doneCount++
	runbook.revision = revision
	t.stats.Submits++

	receipt := StepReceipt{
		Lease:    lease.id,
		Runbook:  runbook.id,
		Step:     stepRow.name,
		Executor: lease.executor,
		Epoch:    lease.epoch,
		Done:     runbook.doneCount,
		Pending:  len(runbook.steps) - runbook.doneCount,
		Scanned:  indexedScanned,
		Revision: revision,
	}
	t.lastSubmit = receipt
	t.stats.Scanned = indexedScanned
	return receipt, nil
}

// CompleteRunbook closes one lease after every step has executed.
func (t *RunbookExecutionLease) CompleteRunbook(id uint64, epoch uint64) (CompleteReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	lease, exists := t.leaseByIDLocked(id)
	if !exists {
		t.noteRejectedLocked()
		return CompleteReport{}, ErrUnknownLease
	}
	runbook, exists := t.runbookByIDLocked(lease.runbook)
	if !exists {
		t.noteRejectedLocked()
		return CompleteReport{}, ErrInvariant
	}
	if epoch != lease.epoch || epoch != runbook.epoch {
		t.noteRejectedLocked()
		return CompleteReport{}, ErrStaleEpoch
	}
	if lease.state != LeaseActive {
		t.noteRejectedLocked()
		return CompleteReport{}, ErrLeaseClosed
	}
	if runbook.current != lease.id {
		t.noteRejectedLocked()
		return CompleteReport{}, ErrLeaseNotCurrent
	}
	if runbook.doneCount != len(runbook.steps) {
		t.noteRejectedLocked()
		return CompleteReport{}, ErrRunbookIncomplete
	}

	revision := t.bumpRevisionLocked()
	lease.state = LeaseCompleted
	lease.revision = revision
	runbook.current = 0
	runbook.revision = revision
	t.stats.Completes++

	report := CompleteReport{
		Lease:    lease.id,
		Runbook:  runbook.id,
		Executor: lease.executor,
		Epoch:    lease.epoch,
		Steps:    len(runbook.steps),
		State:    LeaseCompleted,
		Scanned:  indexedScanned,
		Revision: revision,
	}
	t.stats.Scanned = indexedScanned
	return report, nil
}

func writeSnapshotUint16(buffer *bytes.Buffer, value uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeSnapshotUint32(buffer *bytes.Buffer, value uint32) {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeSnapshotUint64(buffer *bytes.Buffer, value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeSnapshotString(buffer *bytes.Buffer, value string) {
	writeSnapshotUint32(buffer, uint32(len(value)))
	buffer.WriteString(value)
}

func writeSnapshotBool(buffer *bytes.Buffer, value bool) {
	if value {
		buffer.WriteByte(1)
	} else {
		buffer.WriteByte(0)
	}
}

func writeLeaseViewSnapshot(buffer *bytes.Buffer, view LeaseView) {
	writeSnapshotUint64(buffer, view.ID)
	writeSnapshotString(buffer, view.Runbook)
	writeSnapshotString(buffer, view.Executor)
	writeSnapshotString(buffer, view.State)
	writeSnapshotUint64(buffer, view.Epoch)
	writeSnapshotUint64(buffer, uint64(view.Steps))
	writeSnapshotUint64(buffer, view.Revision)
}

func writeStepReceiptSnapshot(buffer *bytes.Buffer, view StepReceipt) {
	writeSnapshotUint64(buffer, view.Lease)
	writeSnapshotString(buffer, view.Runbook)
	writeSnapshotString(buffer, view.Step)
	writeSnapshotString(buffer, view.Executor)
	writeSnapshotUint64(buffer, view.Epoch)
	writeSnapshotUint64(buffer, uint64(view.Done))
	writeSnapshotUint64(buffer, uint64(view.Pending))
	writeSnapshotUint64(buffer, uint64(view.Scanned))
	writeSnapshotUint64(buffer, view.Revision)
}

func writeExpireReportSnapshot(buffer *bytes.Buffer, view ExpireReport) {
	writeSnapshotString(buffer, view.Runbook)
	writeSnapshotUint64(buffer, view.Lease)
	writeSnapshotUint64(buffer, view.Epoch)
	writeSnapshotBool(buffer, view.Expired)
	writeSnapshotUint64(buffer, uint64(view.Scanned))
	writeSnapshotUint64(buffer, view.Revision)
}

// Snapshot exports the table as opaque bytes.
func (t *RunbookExecutionLease) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if err := t.loadAllLazyRunbooksLocked(); err != nil {
		return nil, ErrSnapshot
	}
	if err := t.loadAllLazyLeasesLocked(); err != nil {
		return nil, ErrSnapshot
	}

	var buffer bytes.Buffer
	buffer.WriteString(snapshotMagic)
	writeSnapshotUint16(&buffer, snapshotVersion)
	writeSnapshotUint64(&buffer, uint64(t.cfg.MaxRunbooks))
	writeSnapshotUint64(&buffer, uint64(t.cfg.MaxSteps))
	writeSnapshotUint64(&buffer, uint64(t.cfg.MaxLeases))
	writeSnapshotUint64(&buffer, uint64(t.cfg.MaxScan))
	writeSnapshotUint64(&buffer, t.generation)
	writeSnapshotUint64(&buffer, t.nextLease)

	totalSteps := 0
	for _, runbook := range t.runbooks {
		totalSteps += len(runbook.steps)
	}
	writeSnapshotUint32(&buffer, uint32(len(t.runbooks)))
	writeSnapshotUint32(&buffer, uint32(totalSteps))
	writeSnapshotUint32(&buffer, uint32(t.leaseCountLocked()))

	writeSnapshotUint64(&buffer, uint64(t.stats.Declared))
	writeSnapshotUint64(&buffer, uint64(t.stats.Steps))
	writeSnapshotUint64(&buffer, uint64(t.stats.Acquires))
	writeSnapshotUint64(&buffer, uint64(t.stats.Renews))
	writeSnapshotUint64(&buffer, uint64(t.stats.Releases))
	writeSnapshotUint64(&buffer, uint64(t.stats.Expiries))
	writeSnapshotUint64(&buffer, uint64(t.stats.Submits))
	writeSnapshotUint64(&buffer, uint64(t.stats.Completes))
	writeSnapshotUint64(&buffer, uint64(t.stats.Rejected))
	writeSnapshotUint64(&buffer, uint64(t.stats.Restores))
	writeSnapshotUint64(&buffer, uint64(t.stats.Scanned))

	writeLeaseViewSnapshot(&buffer, t.lastLease)
	writeStepReceiptSnapshot(&buffer, t.lastSubmit)
	writeExpireReportSnapshot(&buffer, t.lastExpire)

	runbookIDs := sortedRunbookIDsLocked(t)
	writeSnapshotUint32(&buffer, uint32(len(runbookIDs)))
	runbookOffsets := make([]uint32, 0, len(runbookIDs))
	for _, id := range runbookIDs {
		runbookOffsets = append(runbookOffsets, uint32(buffer.Len()))
		row := t.runbooks[id]
		writeSnapshotString(&buffer, row.id)
		writeSnapshotUint64(&buffer, row.epoch)
		writeSnapshotUint64(&buffer, row.current)
		writeSnapshotUint64(&buffer, row.revision)
		writeSnapshotUint32(&buffer, uint32(len(row.steps)))
		for _, step := range row.steps {
			writeSnapshotString(&buffer, step.name)
			writeSnapshotUint32(&buffer, uint32(step.ordinal))
			writeSnapshotBool(&buffer, step.done)
			writeSnapshotString(&buffer, step.executor)
			writeSnapshotUint64(&buffer, step.epoch)
			writeSnapshotUint64(&buffer, step.revision)
		}
	}
	runbookSectionEnd := buffer.Len()

	leaseIDs := sortedLeaseIDsLocked(t, false)
	writeSnapshotUint32(&buffer, uint32(len(leaseIDs)))
	leaseOffsets := make([]uint32, 0, len(leaseIDs))
	for _, id := range leaseIDs {
		row, _ := t.leaseByIDLocked(id)
		leaseOffsets = append(leaseOffsets, uint32(buffer.Len()))
		writeSnapshotUint64(&buffer, row.id)
		writeSnapshotString(&buffer, row.runbook)
		writeSnapshotString(&buffer, row.executor)
		writeSnapshotString(&buffer, row.state)
		writeSnapshotUint64(&buffer, row.epoch)
		writeSnapshotUint64(&buffer, uint64(row.steps))
		writeSnapshotUint64(&buffer, row.revision)
	}
	writeSnapshotUint32(&buffer, uint32(len(leaseOffsets)))
	for _, offset := range leaseOffsets {
		writeSnapshotUint32(&buffer, offset)
	}

	writeSnapshotUint32(&buffer, uint32(len(runbookOffsets)))
	writeSnapshotUint32(&buffer, uint32(runbookSectionEnd))
	for _, offset := range runbookOffsets {
		writeSnapshotUint32(&buffer, offset)
	}

	body := buffer.Bytes()
	writeSnapshotUint32(&buffer, crc32.ChecksumIEEE(body))
	return bytes.Clone(buffer.Bytes()), nil
}

type snapshotReader struct {
	data []byte
	pos  int
}

func (r *snapshotReader) readByte() (byte, error) {
	if r.pos >= len(r.data) {
		return 0, ErrSnapshot
	}
	value := r.data[r.pos]
	r.pos++
	return value, nil
}

func (r *snapshotReader) readUint16() (uint16, error) {
	if r.pos+2 > len(r.data) {
		return 0, ErrSnapshot
	}
	value := binary.BigEndian.Uint16(r.data[r.pos:])
	r.pos += 2
	return value, nil
}

func (r *snapshotReader) readUint32() (uint32, error) {
	if r.pos+4 > len(r.data) {
		return 0, ErrSnapshot
	}
	value := binary.BigEndian.Uint32(r.data[r.pos:])
	r.pos += 4
	return value, nil
}

func (r *snapshotReader) readUint64() (uint64, error) {
	if r.pos+8 > len(r.data) {
		return 0, ErrSnapshot
	}
	value := binary.BigEndian.Uint64(r.data[r.pos:])
	r.pos += 8
	return value, nil
}

func (r *snapshotReader) readString() (string, error) {
	length, err := r.readUint32()
	if err != nil {
		return "", err
	}
	if uint64(length) > uint64(len(r.data)-r.pos) {
		return "", ErrSnapshot
	}
	segment := r.data[r.pos : r.pos+int(length)]
	value := unsafe.String(unsafe.SliceData(segment), int(length))
	r.pos += int(length)
	return value, nil
}

func (r *snapshotReader) readBool() (bool, error) {
	value, err := r.readByte()
	if err != nil {
		return false, err
	}
	if value > 1 {
		return false, ErrSnapshot
	}
	return value == 1, nil
}

func readLeaseViewSnapshot(reader *snapshotReader) (LeaseView, error) {
	view := LeaseView{}
	var err error
	if view.ID, err = reader.readUint64(); err != nil {
		return view, err
	}
	if view.Runbook, err = reader.readString(); err != nil {
		return view, err
	}
	if view.Executor, err = reader.readString(); err != nil {
		return view, err
	}
	if view.State, err = reader.readString(); err != nil {
		return view, err
	}
	if view.Epoch, err = reader.readUint64(); err != nil {
		return view, err
	}
	steps, err := reader.readUint64()
	if err != nil {
		return view, err
	}
	view.Steps = int(steps)
	if view.Revision, err = reader.readUint64(); err != nil {
		return view, err
	}
	return view, nil
}

func readStepReceiptSnapshot(reader *snapshotReader) (StepReceipt, error) {
	view := StepReceipt{}
	var err error
	if view.Lease, err = reader.readUint64(); err != nil {
		return view, err
	}
	if view.Runbook, err = reader.readString(); err != nil {
		return view, err
	}
	if view.Step, err = reader.readString(); err != nil {
		return view, err
	}
	if view.Executor, err = reader.readString(); err != nil {
		return view, err
	}
	if view.Epoch, err = reader.readUint64(); err != nil {
		return view, err
	}
	done, err := reader.readUint64()
	if err != nil {
		return view, err
	}
	view.Done = int(done)
	pending, err := reader.readUint64()
	if err != nil {
		return view, err
	}
	view.Pending = int(pending)
	scanned, err := reader.readUint64()
	if err != nil {
		return view, err
	}
	view.Scanned = int(scanned)
	if view.Revision, err = reader.readUint64(); err != nil {
		return view, err
	}
	return view, nil
}

func readExpireReportSnapshot(reader *snapshotReader) (ExpireReport, error) {
	view := ExpireReport{}
	var err error
	if view.Runbook, err = reader.readString(); err != nil {
		return view, err
	}
	if view.Lease, err = reader.readUint64(); err != nil {
		return view, err
	}
	if view.Epoch, err = reader.readUint64(); err != nil {
		return view, err
	}
	if view.Expired, err = reader.readBool(); err != nil {
		return view, err
	}
	scanned, err := reader.readUint64()
	if err != nil {
		return view, err
	}
	view.Scanned = int(scanned)
	if view.Revision, err = reader.readUint64(); err != nil {
		return view, err
	}
	return view, nil
}

func verifySnapshotPayload(data []byte) ([]byte, error) {
	if len(data) < len(snapshotMagic)+2+4 {
		return nil, ErrSnapshot
	}
	if string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, ErrSnapshot
	}
	body := data[:len(data)-4]
	storedChecksum := binary.BigEndian.Uint32(data[len(data)-4:])
	if crc32.ChecksumIEEE(body) != storedChecksum {
		return nil, ErrSnapshot
	}
	return body, nil
}

type snapshotPreamble struct {
	cfg         Config
	generation  uint64
	nextLease   uint64
	runbookHint uint32
	stepHint    uint32
	leaseHint   uint32
	stats       Stats
	lastLease   LeaseView
	lastSubmit  StepReceipt
	lastExpire  ExpireReport
}

func readSnapshotPreamble(reader *snapshotReader) (snapshotPreamble, error) {
	var pre snapshotPreamble
	version, err := reader.readUint16()
	if err != nil || version != snapshotVersion {
		return pre, ErrSnapshot
	}

	maxRunbooks, err := reader.readUint64()
	if err != nil {
		return pre, ErrSnapshot
	}
	maxSteps, err := reader.readUint64()
	if err != nil {
		return pre, ErrSnapshot
	}
	maxLeases, err := reader.readUint64()
	if err != nil {
		return pre, ErrSnapshot
	}
	maxScan, err := reader.readUint64()
	if err != nil {
		return pre, ErrSnapshot
	}
	pre.cfg = Config{
		MaxRunbooks: int(maxRunbooks),
		MaxSteps:    int(maxSteps),
		MaxLeases:   int(maxLeases),
		MaxScan:     int(maxScan),
	}
	if !validConfig(pre.cfg) {
		return pre, ErrSnapshot
	}
	if pre.generation, err = reader.readUint64(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.nextLease, err = reader.readUint64(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.runbookHint, err = reader.readUint32(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.stepHint, err = reader.readUint32(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.leaseHint, err = reader.readUint32(); err != nil {
		return pre, ErrSnapshot
	}

	readCounter := func() (int64, error) {
		value, err := reader.readUint64()
		return int64(value), err
	}
	if pre.stats.Declared, err = readCounter(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.stats.Steps, err = readCounter(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.stats.Acquires, err = readCounter(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.stats.Renews, err = readCounter(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.stats.Releases, err = readCounter(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.stats.Expiries, err = readCounter(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.stats.Submits, err = readCounter(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.stats.Completes, err = readCounter(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.stats.Rejected, err = readCounter(); err != nil {
		return pre, ErrSnapshot
	}
	if pre.stats.Restores, err = readCounter(); err != nil {
		return pre, ErrSnapshot
	}
	scanned, err := reader.readUint64()
	if err != nil {
		return pre, ErrSnapshot
	}
	pre.stats.Scanned = int(scanned)

	if pre.lastLease, err = readLeaseViewSnapshot(reader); err != nil {
		return pre, ErrSnapshot
	}
	if pre.lastSubmit, err = readStepReceiptSnapshot(reader); err != nil {
		return pre, ErrSnapshot
	}
	if pre.lastExpire, err = readExpireReportSnapshot(reader); err != nil {
		return pre, ErrSnapshot
	}
	return pre, nil
}

func decodeRunbookRecordLocked(reader *snapshotReader) (*runbookRow, error) {
	id, err := reader.readString()
	if err != nil || id == "" {
		return nil, ErrSnapshot
	}
	row := &runbookRow{id: id}
	if row.epoch, err = reader.readUint64(); err != nil {
		return nil, ErrSnapshot
	}
	if row.current, err = reader.readUint64(); err != nil {
		return nil, ErrSnapshot
	}
	if row.revision, err = reader.readUint64(); err != nil {
		return nil, ErrSnapshot
	}
	stepCount, err := reader.readUint32()
	if err != nil {
		return nil, ErrSnapshot
	}
	for j := uint32(0); j < stepCount; j++ {
		step := &stepRow{}
		if step.name, err = reader.readString(); err != nil || step.name == "" {
			return nil, ErrSnapshot
		}
		ordinal, err := reader.readUint32()
		if err != nil {
			return nil, ErrSnapshot
		}
		step.ordinal = int(ordinal)
		if step.done, err = reader.readBool(); err != nil {
			return nil, ErrSnapshot
		}
		if step.executor, err = reader.readString(); err != nil {
			return nil, ErrSnapshot
		}
		if step.epoch, err = reader.readUint64(); err != nil {
			return nil, ErrSnapshot
		}
		if step.revision, err = reader.readUint64(); err != nil {
			return nil, ErrSnapshot
		}
		if step.done {
			row.doneCount++
		}
		row.steps = append(row.steps, step)
	}
	return row, nil
}

func decodeSnapshotLazy(data []byte) (*RunbookExecutionLease, error) {
	body, err := verifySnapshotPayload(data)
	if err != nil {
		return nil, err
	}
	reader := &snapshotReader{data: body, pos: len(snapshotMagic)}
	pre, err := readSnapshotPreamble(reader)
	if err != nil {
		return nil, err
	}

	runbookCountField, err := reader.readUint32()
	if err != nil || runbookCountField != pre.runbookHint {
		return nil, ErrSnapshot
	}
	runbookSectionStart := reader.pos

	runbookDirectorySize := 8 + 4*int(pre.runbookHint)
	leaseDirectorySize := 4 + 4*int(pre.leaseHint)
	if len(body) < runbookDirectorySize+leaseDirectorySize {
		return nil, ErrSnapshot
	}
	runbookDirectory := body[len(body)-runbookDirectorySize:]
	leaseDirectoryStart := len(body) - runbookDirectorySize - leaseDirectorySize
	leaseDirectory := body[leaseDirectoryStart : len(body)-runbookDirectorySize]

	if binary.BigEndian.Uint32(runbookDirectory[:4]) != pre.runbookHint {
		return nil, ErrSnapshot
	}
	runbookSectionEnd := int(binary.BigEndian.Uint32(runbookDirectory[4:8]))
	if runbookSectionEnd < runbookSectionStart || runbookSectionEnd+4 > leaseDirectoryStart {
		return nil, ErrSnapshot
	}
	leaseCountAtRunbookEnd := binary.BigEndian.Uint32(body[runbookSectionEnd : runbookSectionEnd+4])
	if leaseCountAtRunbookEnd != pre.leaseHint || pre.nextLease != uint64(pre.leaseHint) {
		return nil, ErrSnapshot
	}
	leaseSectionStart := runbookSectionEnd + 4
	if binary.BigEndian.Uint32(leaseDirectory[:4]) != pre.leaseHint {
		return nil, ErrSnapshot
	}

	for i := uint32(0); i < pre.runbookHint; i++ {
		offset := int(binary.BigEndian.Uint32(runbookDirectory[8+4*i:]))
		end := runbookSectionEnd
		if i+1 < pre.runbookHint {
			end = int(binary.BigEndian.Uint32(runbookDirectory[8+4*(i+1):]))
		}
		if offset < runbookSectionStart || end <= offset || end > runbookSectionEnd ||
			(i == 0 && offset != runbookSectionStart) {
			return nil, ErrSnapshot
		}
	}
	for i := uint32(1); i <= pre.leaseHint; i++ {
		offset := int(binary.BigEndian.Uint32(leaseDirectory[4+4*(i-1):]))
		end := leaseDirectoryStart
		if i < pre.leaseHint {
			end = int(binary.BigEndian.Uint32(leaseDirectory[4+4*i:]))
		}
		if offset < leaseSectionStart || end <= offset || end > leaseDirectoryStart ||
			(i == 1 && offset != leaseSectionStart) {
			return nil, ErrSnapshot
		}
	}

	runbookIndex := make(map[string]uint32, int(pre.runbookHint))
	for i := uint32(0); i < pre.runbookHint; i++ {
		offset := int(binary.BigEndian.Uint32(runbookDirectory[8+4*i:]))
		end := runbookSectionEnd
		if i+1 < pre.runbookHint {
			end = int(binary.BigEndian.Uint32(runbookDirectory[8+4*(i+1):]))
		}
		idReader := &snapshotReader{data: body[offset:end]}
		id, err := idReader.readString()
		if err != nil || id == "" {
			return nil, ErrSnapshot
		}
		if _, exists := runbookIndex[id]; exists {
			return nil, ErrSnapshot
		}
		runbookIndex[id] = i + 1
	}

	candidate := NewRunbookExecutionLease(pre.cfg)
	candidate.generation = pre.generation
	candidate.nextLease = pre.nextLease
	candidate.stats = pre.stats
	candidate.lastLease = pre.lastLease
	candidate.lastSubmit = pre.lastSubmit
	candidate.lastExpire = pre.lastExpire

	candidate.lazyRunbooks = true
	candidate.lazyRunbookCount = uint64(pre.runbookHint)
	candidate.runbookIndex = runbookIndex
	candidate.runbookDirectory = runbookDirectory
	candidate.runbookSectionStart = runbookSectionStart
	candidate.runbookSectionEnd = runbookSectionEnd

	candidate.lazyLeases = true
	candidate.lazyLeaseCount = uint64(pre.leaseHint)
	candidate.snapshotBody = body
	candidate.leaseDirectory = leaseDirectory
	candidate.leaseDirectoryStart = leaseDirectoryStart
	return candidate, nil
}

func (t *RunbookExecutionLease) decodeLazyLeaseLocked(id uint64) (leaseRow, error) {
	count := t.lazyLeaseCount
	if !t.lazyLeases || id == 0 || id > count {
		return leaseRow{}, ErrSnapshot
	}
	directory := t.leaseDirectory
	if len(directory) < 4+4*int(count) || binary.BigEndian.Uint32(directory[:4]) != uint32(count) {
		return leaseRow{}, ErrSnapshot
	}
	offset := int(binary.BigEndian.Uint32(directory[4+4*(id-1):]))
	end := t.leaseDirectoryStart
	if id < count {
		end = int(binary.BigEndian.Uint32(directory[4+4*id:]))
	}
	if offset < 0 || end <= offset || end > t.leaseDirectoryStart {
		return leaseRow{}, ErrSnapshot
	}
	record := t.snapshotBody[offset:end]
	reader := &snapshotReader{data: record}
	view, err := readLeaseViewSnapshot(reader)
	if err != nil || reader.pos != len(record) || view.ID != id {
		return leaseRow{}, ErrSnapshot
	}
	return leaseRow{
		id:       view.ID,
		runbook:  view.Runbook,
		executor: view.Executor,
		state:    view.State,
		epoch:    view.Epoch,
		steps:    view.Steps,
		revision: view.Revision,
	}, nil
}

func (t *RunbookExecutionLease) decodeLazyRunbookLocked(index uint32) (*runbookRow, error) {
	count := t.lazyRunbookCount
	directory := t.runbookDirectory
	if !t.lazyRunbooks || index == 0 || uint64(index) > count || len(directory) < 8+4*int(count) {
		return nil, ErrSnapshot
	}
	offset := int(binary.BigEndian.Uint32(directory[8+4*(index-1):]))
	end := t.runbookSectionEnd
	if uint64(index) < count {
		end = int(binary.BigEndian.Uint32(directory[8+4*index:]))
	}
	if offset < t.runbookSectionStart || end <= offset || end > t.runbookSectionEnd {
		return nil, ErrSnapshot
	}
	reader := &snapshotReader{data: t.snapshotBody[offset:end]}
	row, err := decodeRunbookRecordLocked(reader)
	if err != nil || reader.pos != len(reader.data) {
		return nil, ErrSnapshot
	}
	return row, nil
}

func (t *RunbookExecutionLease) loadAllLazyRunbooksLocked() error {
	if !t.lazyRunbooks {
		return nil
	}
	for index := uint32(1); index <= uint32(t.lazyRunbookCount); index++ {
		row, err := t.decodeLazyRunbookLocked(index)
		if err != nil {
			return err
		}
		if existing, exists := t.runbooks[row.id]; exists && existing != nil {
			continue
		}
		t.runbooks[row.id] = row
		for _, step := range row.steps {
			t.steps[stepKey{runbook: row.id, step: step.name}] = step
		}
	}
	t.lazyRunbooks = false
	return nil
}

func (t *RunbookExecutionLease) loadAllLazyLeasesLocked() error {
	if !t.lazyLeases {
		return nil
	}
	for id := uint64(1); id <= t.lazyLeaseCount; id++ {
		if _, exists := t.leases[id]; !exists {
			lease, err := t.decodeLazyLeaseLocked(id)
			if err != nil {
				return err
			}
			t.leases[id] = &lease
		}
	}
	return nil
}

// Restore replaces the whole table with one exported earlier. The bounds,
// runbooks, declared steps, execution records, lease epoch lines, lease rows
// and counters of the snapshot are restored together; a malformed payload is
// rejected atomically.
func (t *RunbookExecutionLease) Restore(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	candidate, err := decodeSnapshotLazy(data)
	if err != nil {
		t.noteRejectedLocked()
		return ErrSnapshot
	}

	t.cfg = candidate.cfg
	t.generation = candidate.generation
	t.nextLease = candidate.nextLease
	t.runbooks = candidate.runbooks
	t.leases = candidate.leases
	t.steps = candidate.steps
	t.stats = candidate.stats
	t.lastLease = candidate.lastLease
	t.lastSubmit = candidate.lastSubmit
	t.lastExpire = candidate.lastExpire
	t.lazyRunbooks = candidate.lazyRunbooks
	t.lazyRunbookCount = candidate.lazyRunbookCount
	t.runbookIndex = candidate.runbookIndex
	t.runbookDirectory = candidate.runbookDirectory
	t.runbookSectionStart = candidate.runbookSectionStart
	t.runbookSectionEnd = candidate.runbookSectionEnd
	t.lazyLeases = candidate.lazyLeases
	t.lazyLeaseCount = candidate.lazyLeaseCount
	t.snapshotBody = candidate.snapshotBody
	t.leaseDirectory = candidate.leaseDirectory
	t.leaseDirectoryStart = candidate.leaseDirectoryStart
	t.stats.Restores++
	t.stats.Revision = t.generation
	return nil
}

// Validate checks the internal consistency of the table.
func (t *RunbookExecutionLease) Validate() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.loadAllLazyRunbooksLocked(); err != nil {
		return ErrSnapshot
	}
	if err := t.loadAllLazyLeasesLocked(); err != nil {
		return ErrSnapshot
	}
	return t.validateLocked()
}

func validLeaseState(state string) bool {
	switch state {
	case LeaseActive, LeaseReleased, LeaseExpired, LeaseCompleted:
		return true
	default:
		return false
	}
}

func (t *RunbookExecutionLease) validateLocked() error {
	if !validConfig(t.cfg) {
		return ErrInvariant
	}
	if len(t.runbooks) > t.cfg.MaxRunbooks || t.leaseCountLocked() > t.cfg.MaxLeases {
		return ErrInvariant
	}
	if t.nextLease != uint64(len(t.leases)) {
		return ErrInvariant
	}

	totalSteps := 0
	for runbookID, runbook := range t.runbooks {
		if runbook == nil || runbook.id != runbookID || len(runbook.steps) > t.cfg.MaxSteps {
			return ErrInvariant
		}
		doneCount := 0
		sawPending := false
		for ordinal, step := range runbook.steps {
			if step == nil || step.name == "" || step.ordinal != ordinal+1 {
				return ErrInvariant
			}
			if t.steps[stepKey{runbook: runbookID, step: step.name}] != step {
				return ErrInvariant
			}
			if step.done {
				if sawPending || step.executor == "" || step.epoch == 0 || step.revision == 0 {
					return ErrInvariant
				}
				doneCount++
			} else {
				sawPending = true
				if step.executor != "" || step.epoch != 0 || step.revision == 0 {
					return ErrInvariant
				}
			}
		}
		totalSteps += len(runbook.steps)
		if runbook.doneCount != doneCount {
			return ErrInvariant
		}
		if runbook.current != 0 {
			lease, ok := t.leaseByIDLocked(runbook.current)
			if !ok || lease.id != runbook.current || lease.runbook != runbookID ||
				lease.state != LeaseActive || lease.epoch != runbook.epoch {
				return ErrInvariant
			}
			executed := 0
			for _, step := range runbook.steps {
				if step.done && step.epoch == lease.epoch {
					executed++
					if step.executor != lease.executor {
						return ErrInvariant
					}
				}
			}
			if executed != lease.steps {
				return ErrInvariant
			}
		}
	}
	if len(t.steps) != totalSteps {
		return ErrInvariant
	}

	for leaseID, lease := range t.leases {
		if lease == nil || lease.id != leaseID || lease.runbook == "" || lease.executor == "" ||
			lease.epoch == 0 || lease.revision == 0 || !validLeaseState(lease.state) {
			return ErrInvariant
		}
		runbook := t.runbooks[lease.runbook]
		if runbook == nil {
			return ErrInvariant
		}
		executed := 0
		for _, step := range runbook.steps {
			if step.done && step.epoch == lease.epoch {
				executed++
			}
		}
		if executed != lease.steps {
			return ErrInvariant
		}
		if lease.state == LeaseActive {
			if runbook.current != leaseID || runbook.epoch != lease.epoch {
				return ErrInvariant
			}
		} else if runbook.current == leaseID {
			return ErrInvariant
		}
	}
	return nil
}

// Summary reports the shape of the table.
func (t *RunbookExecutionLease) Summary() Summary {
	t.mu.Lock()
	defer t.mu.Unlock()

	_ = t.loadAllLazyRunbooksLocked()
	_ = t.loadAllLazyLeasesLocked()

	totalSteps := 0
	doneSteps := 0
	activeLeases := 0
	for _, runbook := range t.runbooks {
		totalSteps += len(runbook.steps)
		doneSteps += runbook.doneCount
	}
	for _, lease := range t.leases {
		if lease.id != 0 && lease.state == LeaseActive {
			activeLeases++
		}
	}
	return Summary{
		Runbooks:     len(t.runbooks),
		Steps:        totalSteps,
		Done:         doneSteps,
		Pending:      totalSteps - doneSteps,
		ActiveLeases: activeLeases,
		Leases:       t.leaseCountLocked(),
		Revision:     t.generation,
	}
}

// Stats reports the counters of the table.
func (t *RunbookExecutionLease) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()

	_ = t.loadAllLazyRunbooksLocked()
	_ = t.loadAllLazyLeasesLocked()

	stats := t.stats
	stats.Runbooks = len(t.runbooks)
	for _, runbook := range t.runbooks {
		stats.StepCount += len(runbook.steps)
		stats.DoneCount += runbook.doneCount
	}
	for _, lease := range t.leases {
		if lease.id != 0 && lease.state == LeaseActive {
			stats.Active++
		}
	}
	stats.Revision = t.generation
	return stats
}

// LastLease reports the most recent acquisition.
func (t *RunbookExecutionLease) LastLease() LeaseView {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastLease
}

// LastSubmit reports the most recent accepted step submission.
func (t *RunbookExecutionLease) LastSubmit() StepReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastSubmit
}

// LastExpire reports the most recent accepted lease expiry.
func (t *RunbookExecutionLease) LastExpire() ExpireReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastExpire
}

package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// States reported by the self-test module.
const (
	StateIdle     = "idle"
	StateUntested = "untested"
	StateReady    = "ready"
	StateError    = "error"
)

// Errors reported by the self-test module.
var (
	ErrConfig             = errors.New("invalid self-test config")
	ErrArgument           = errors.New("invalid self-test argument")
	ErrNoAlgorithmSet     = errors.New("no algorithm set installed")
	ErrUnknownAlgorithm   = errors.New("algorithm is not part of the current set")
	ErrDuplicateAlgorithm = errors.New("algorithm listed twice")
	ErrAlgorithmLimit     = errors.New("algorithm set exceeds the bound")
	ErrUnknownVector      = errors.New("unknown known-answer vector")
	ErrDuplicateVector    = errors.New("known-answer vector already registered")
	ErrVectorLimit        = errors.New("known-answer vector budget exhausted")
	ErrState              = errors.New("operation is not allowed in the current module state")
	ErrEvidenceLimit      = errors.New("self-test record budget exhausted")
	ErrSnapshot           = errors.New("malformed self-test snapshot")
	ErrInvariant          = errors.New("self-test module invariant violated")
)

// Config bounds one self-test module. Every bound must be positive.
type Config struct {
	KATVectors    int // known-answer vectors and sealed self-test records the module may retain
	MaxAlgorithms int // algorithms one set may list
	MaxScan       int // records one verification pass may inspect
}

// AlgorithmView reports the installed algorithm set.
type AlgorithmView struct {
	Name       string
	Version    uint64
	Algorithms int
	Revision   uint64
}

// VectorView reports one known-answer vector.
type VectorView struct {
	ID        string
	Algorithm string
	Observed  string
	Expected  string
	Revision  uint64
}

// SelfTestReport is the outcome of one self-test run.
type SelfTestReport struct {
	Version  uint64
	Vectors  int
	Passed   int
	Failed   int
	Scanned  int
	State    string
	Revision uint64
}

// KATResult is the outcome of one single-vector check.
type KATResult struct {
	ID        string
	Algorithm string
	Passed    bool
	Version   uint64
	Revision  uint64
}

// IntegrityReport is the outcome of one integrity verification pass.
type IntegrityReport struct {
	Evidence int
	Passed   int
	Failed   int
	Scanned  int
	State    string
	Version  uint64
	Revision uint64
}

// SealReceipt is the outcome of one sealed self-test record.
type SealReceipt struct {
	Label    string
	Digest   string
	Version  uint64
	Evidence int
	Revision uint64
}

// EvidenceView reports one sealed self-test record.
type EvidenceView struct {
	Label    string
	Digest   string
	Version  uint64
	Passed   bool
	Sequence uint64
}

// SweepReport describes one sweep over sealed records.
type SweepReport struct {
	Swept     int
	Remaining int
	Scanned   int
	Revision  uint64
}

// StateView reports the module state machine.
type StateView struct {
	State    string
	Reason   string
	Version  uint64
	Evidence int
	Revision uint64
}

// ServeReceipt is the outcome of one served cryptographic operation.
type ServeReceipt struct {
	Algorithm string
	Version   uint64
	Revision  uint64
}

// Summary reports the shape of the module.
type Summary struct {
	Algorithms int
	Vectors    int
	Evidence   int
	State      string
	Version    uint64
	Revision   uint64
}

// Stats counts the activity of one module.
type Stats struct {
	AlgorithmSets   int64
	VectorsAdded    int64
	VectorsRemoved  int64
	Runs            int64
	KATRuns         int64
	IntegrityChecks int64
	Seals           int64
	Sweeps          int64
	Serves          int64
	Rejected        int64
	Restores        int64
	Algorithms      int
	Vectors         int
	Evidence        int
	State           string
	Version         uint64
	Revision        uint64
}

// vectorRow keeps one known-answer vector.
type vectorRow struct {
	id        string
	algorithm string
	observed  string
	expected  string
	revision  uint64
}

// evidenceRow keeps one sealed self-test record.
type evidenceRow struct {
	label    string
	digest   string
	version  uint64
	passed   bool
	sequence uint64
}

// FIPSSelfTestModule arbitrates the algorithm set, the known-answer vector
// table and the sealed self-test record ledger. The algorithm set keeps the
// installed name, version and algorithm list; the vector table keeps the
// expected primitive outputs; the record ledger keeps one entry per checked
// vector. All three share one algorithm bound, one self-test budget that covers
// both vectors and records, and one scan bound.
//
// The state machine is idle before any algorithm set is installed, untested
// after a new set arrives, ready after a passing run for the current version
// and error after any failed run for the current version. The error state is
// latched: cleaning old records never clears it, only an explicit clear after a
// later passing run does.
//
// Every accepted state change advances the module generation by exactly one.
// Rejected calls and read-only queries leave it unchanged. A restore advances
// the generation once over the restored value.
type FIPSSelfTestModule struct {
	cfg Config

	mu             sync.Mutex
	generation     uint64
	nextSequence   uint64
	name           string
	version        uint64
	algorithms     []string
	vectors        map[string]*vectorRow
	evidence       []evidenceRow
	failed         bool
	reason         string
	lastRunOK      bool
	lastRunVersion uint64
	lastSelfTest   SelfTestReport
	lastSeal       SealReceipt
	lastSweep      SweepReport
	stats          Stats
}

// NewFIPSSelfTestModule builds an empty module with the given bounds.
func NewFIPSSelfTestModule(cfg Config) *FIPSSelfTestModule {
	return &FIPSSelfTestModule{
		cfg:          cfg,
		nextSequence: 1,
		vectors:      make(map[string]*vectorRow),
	}
}

// Config returns the bounds the module was built with.
func (m *FIPSSelfTestModule) Config() Config {
	return m.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. A shrink is accepted: vectors and sealed records that already exist
// are kept, and only later additions are judged against the new bounds.
func (m *FIPSSelfTestModule) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole module.
func (m *FIPSSelfTestModule) Generation() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.generation
}

// SetAlgorithmSet installs one algorithm set and advances its version. The name
// and the list must be non-empty, the list must not repeat an algorithm and
// must fit the bound. A new set resets the module to the untested state and
// clears the sealed record ledger of the previous version.
func (m *FIPSSelfTestModule) SetAlgorithmSet(name string, algorithms []string) (AlgorithmView, error) {
	return AlgorithmView{}, errNotImplemented
}

// AlgorithmSet reports the installed algorithm set.
func (m *FIPSSelfTestModule) AlgorithmSet() (AlgorithmView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return AlgorithmView{}, false
}

// Algorithms lists the algorithms of the current set in ascending name order.
func (m *FIPSSelfTestModule) Algorithms() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return nil
}

// AlgorithmCount reports how many algorithms the current set lists.
func (m *FIPSSelfTestModule) AlgorithmCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return 0
}

// AddKATVector registers one known-answer vector. The algorithm must belong to
// the current set, the identifier must be unused, the observed and expected
// outputs must be non-empty and the self-test budget must have a free slot.
func (m *FIPSSelfTestModule) AddKATVector(id, algorithm, observed, expected string) (VectorView, error) {
	return VectorView{}, errNotImplemented
}

// KATVector reports one registered vector.
func (m *FIPSSelfTestModule) KATVector(id string) (VectorView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return VectorView{}, false
}

// KATVectors lists the registered vector identifiers in ascending order.
func (m *FIPSSelfTestModule) KATVectors() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return nil
}

// KATVectorCount reports how many vectors are registered.
func (m *FIPSSelfTestModule) KATVectorCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return 0
}

// RemoveKATVector removes one registered vector.
func (m *FIPSSelfTestModule) RemoveKATVector(id string) error {
	return errNotImplemented
}

// RunSelfTest checks every registered vector against its expected output and
// seals one record per vector. A failed vector puts the module into the error
// state; a passing run on a module that is already in the error state leaves it
// there until the error is cleared. The record budget must cover the vectors of
// the run.
func (m *FIPSSelfTestModule) RunSelfTest() (SelfTestReport, error) {
	return SelfTestReport{}, errNotImplemented
}

// RunKAT checks one vector without sealing a record and without changing the
// module state.
func (m *FIPSSelfTestModule) RunKAT(id string) (KATResult, error) {
	return KATResult{}, errNotImplemented
}

// VerifyIntegrity walks the sealed records of the current version and reports
// how many of them verify. The walk is bounded by the scan bound.
func (m *FIPSSelfTestModule) VerifyIntegrity() (IntegrityReport, error) {
	return IntegrityReport{}, errNotImplemented
}

// SealEvidence seals one extra record over the current passing run. The module
// must be ready and the self-test budget must have a free slot.
func (m *FIPSSelfTestModule) SealEvidence(label string) (SealReceipt, error) {
	return SealReceipt{}, errNotImplemented
}

// Evidence lists the sealed records in seal order.
func (m *FIPSSelfTestModule) Evidence() []EvidenceView {
	m.mu.Lock()
	defer m.mu.Unlock()
	return nil
}

// EvidenceCount reports how many sealed records are retained.
func (m *FIPSSelfTestModule) EvidenceCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return 0
}

// SweepEvidence keeps at most the given number of the newest sealed records and
// drops the rest. The failure verdict of the current version is part of the
// module state, not of the record list: pruning a failed record never makes the
// module ready again. The keep bound must be non-negative and must not exceed
// the retained records.
func (m *FIPSSelfTestModule) SweepEvidence(keep int) (SweepReport, error) {
	return SweepReport{}, errNotImplemented
}

// ClearError leaves the error state after a later passing run of the current
// version. The module must be in the error state, the most recent run must have
// passed and the note must be non-empty.
func (m *FIPSSelfTestModule) ClearError(note string) (StateView, error) {
	return StateView{}, errNotImplemented
}

// State reports the current state of the module.
func (m *FIPSSelfTestModule) State() StateView {
	m.mu.Lock()
	defer m.mu.Unlock()
	return StateView{}
}

// Ready reports whether the module may serve cryptographic operations.
func (m *FIPSSelfTestModule) Ready() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return false
}

// Serve runs one cryptographic operation. The module must be ready and the
// algorithm must belong to the current set.
func (m *FIPSSelfTestModule) Serve(algorithm string) (ServeReceipt, error) {
	return ServeReceipt{}, errNotImplemented
}

// Snapshot exports the whole module as opaque bytes.
func (m *FIPSSelfTestModule) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole module with one exported earlier. Bounds, the
// algorithm set, versions, vectors, sealed records, the failure verdict and the
// counters are restored together. A payload produced by this module is always
// accepted, even when it holds more vectors or records than the current
// self-test budget allows; that budget only judges later additions. A malformed
// payload is rejected atomically.
func (m *FIPSSelfTestModule) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the module.
func (m *FIPSSelfTestModule) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the module.
func (m *FIPSSelfTestModule) Summary() Summary {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the module.
func (m *FIPSSelfTestModule) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Stats{}
}

// LastSelfTest reports the most recent self-test run.
func (m *FIPSSelfTestModule) LastSelfTest() SelfTestReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	return SelfTestReport{}
}

// LastSeal reports the most recent sealed record.
func (m *FIPSSelfTestModule) LastSeal() SealReceipt {
	m.mu.Lock()
	defer m.mu.Unlock()
	return SealReceipt{}
}

// LastSweep reports the most recent record sweep.
func (m *FIPSSelfTestModule) LastSweep() SweepReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	return SweepReport{}
}

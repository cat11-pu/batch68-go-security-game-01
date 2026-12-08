package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering blocks and edges, querying the solver and
// restoring a path snapshot.
var (
	ErrInvalidConfig  = errors.New("invalid symbolic budget config")
	ErrBadBlock       = errors.New("bad block")
	ErrDuplicateBlock = errors.New("duplicate block")
	ErrBlockBudget    = errors.New("block budget exceeded")
	ErrUnknownBlock   = errors.New("unknown block")
	ErrBadEdge        = errors.New("bad edge")
	ErrDuplicateEdge  = errors.New("duplicate edge")
	ErrBadPredicate   = errors.New("bad predicate")
	ErrNoEntry        = errors.New("entry not set")
	ErrEntrySet       = errors.New("entry already set")
	ErrBadSnapshot    = errors.New("malformed path snapshot")
)

// SatStatus is the solver answer for one path condition.
type SatStatus int

const (
	Sat SatStatus = iota
	Unsat
	Unknown
)

// Predicate is one comparison over one symbolic variable.
type Predicate struct {
	Var   string
	Op    string
	Value int
}

// BudgetConfig carries the hard limits of one exploration run.
type BudgetConfig struct {
	MaxDepth              int
	MaxPaths              int
	MaxLoopIterations     int
	MaxPredicatesPerQuery int
	MaxBlocks             int
}

// Block is one control flow block of the program under exploration.
type Block struct {
	ID   string
	Func string
	Line int
}

// Edge is one guarded control flow edge between two blocks.
type Edge struct {
	From string
	To   string
	Cond []Predicate
}

// PathState is one symbolic path held by the work list or by the path table.
type PathState struct {
	ID           string
	BlockID      string
	Func         string
	Line         int
	Alternatives [][]Predicate
	Depth        int
	History      []string
	Status       SatStatus
	Reason       string
}

// CoverageGap is one region that the run did not cover.
type CoverageGap struct {
	BlockID string
	Func    string
	Line    int
	Reason  string
}

// RunReport summarises one exploration run.
type RunReport struct {
	Explored  int
	Pruned    int
	Uncertain int
	Truncated int
	Covered   []string
	Gaps      []CoverageGap
	Complete  bool
}

// SolverStats reports the solver and work list counters.
type SolverStats struct {
	Queries      int
	Sat          int
	Unsat        int
	Unknown      int
	PrunedPaths  int
	Enqueued     int
	MergedStates int
}

// JoinRecord reports how many incoming path conditions reached one join block.
type JoinRecord struct {
	BlockID      string
	Alternatives int
	Satisfiable  bool
}

// SymbolicPathBudget owns the block table, the edge table, the work list and
// the accumulated coverage state.
type SymbolicPathBudget struct {
	mu     sync.Mutex
	cfg    BudgetConfig
	blocks map[string]Block
	edges  map[string][]Edge
	entry  string
	opaque map[string]bool
}

// NewSymbolicPathBudget validates the limits and builds an empty engine.
func NewSymbolicPathBudget(cfg BudgetConfig) (*SymbolicPathBudget, error) {
	return &SymbolicPathBudget{cfg: cfg}, nil
}

// Config returns the limits the engine was built with.
func (s *SymbolicPathBudget) Config() BudgetConfig {
	return s.cfg
}

// AddBlock registers one control flow block.
func (s *SymbolicPathBudget) AddBlock(b Block) error {
	return errNotImplemented
}

// AddEdge registers one guarded control flow edge.
func (s *SymbolicPathBudget) AddEdge(e Edge) error {
	return errNotImplemented
}

// SetEntry fixes the entry block of the program.
func (s *SymbolicPathBudget) SetEntry(id string) error {
	return errNotImplemented
}

// MarkOpaque marks one variable as unsolvable so queries over it return
// Unknown instead of Unsat.
func (s *SymbolicPathBudget) MarkOpaque(variable string) {
}

// Satisfiable answers one path condition.
func (s *SymbolicPathBudget) Satisfiable(cond []Predicate) (SatStatus, error) {
	return Sat, errNotImplemented
}

// Step pops and processes one path from the work list.
func (s *SymbolicPathBudget) Step() (bool, error) {
	return false, errNotImplemented
}

// Run explores until the work list is empty or the budgets stop expansion.
func (s *SymbolicPathBudget) Run() (RunReport, error) {
	return RunReport{}, errNotImplemented
}

// Paths returns every created path state in creation order.
func (s *SymbolicPathBudget) Paths() []PathState {
	return nil
}

// Pending returns the number of paths still waiting in the work list.
func (s *SymbolicPathBudget) Pending() int {
	return 0
}

// Gaps returns the uncovered regions sorted by function, line and block.
func (s *SymbolicPathBudget) Gaps() []CoverageGap {
	return nil
}

// Joins returns the merge records of the join blocks reached so far.
func (s *SymbolicPathBudget) Joins() []JoinRecord {
	return nil
}

// Stats reports the solver and work list counters.
func (s *SymbolicPathBudget) Stats() SolverStats {
	return SolverStats{}
}

// Snapshot exports the block table, the edge table, the work list and the
// counters.
func (s *SymbolicPathBudget) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole exploration state from a snapshot.
func (s *SymbolicPathBudget) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops the program, the work list and the counters.
func (s *SymbolicPathBudget) Reset() {
}

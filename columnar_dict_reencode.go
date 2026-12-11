package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the column compactor.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrColumnExists     = errors.New("column already open")
	ErrColumnNotFound   = errors.New("column not found")
	ErrColumnBusy       = errors.New("column is compacting")
	ErrColumnCap        = errors.New("column capacity exhausted")
	ErrPageExists       = errors.New("page already exists")
	ErrPageNotFound     = errors.New("page not found")
	ErrPageNotEncoded   = errors.New("page is not encoded yet")
	ErrPageStale        = errors.New("page belongs to an older base version")
	ErrPageBusy         = errors.New("page is not droppable")
	ErrEmptyPage        = errors.New("page has no values")
	ErrValueCap         = errors.New("page value capacity exhausted")
	ErrPageCap          = errors.New("page capacity exhausted")
	ErrPlanNotFound     = errors.New("compaction plan not found")
	ErrPlanBusy         = errors.New("column already owns a compaction plan")
	ErrPlanClosed       = errors.New("compaction plan already settled")
	ErrPlanCap          = errors.New("pending page capacity exhausted")
	ErrNothingToCompact = errors.New("column has no page to compact")
	ErrCodebookCap      = errors.New("codebook value capacity exhausted")
	ErrBadLedger        = errors.New("malformed ledger payload")
)

// Column states kept by the compactor.
const (
	ColumnOpen       = "open"
	ColumnCompacting = "compacting"
)

// Page states kept by the compactor.
const (
	PageRaw     = "raw"
	PagePlanned = "planned"
	PageEncoded = "encoded"
)

// Plan states kept by the compactor.
const (
	PlanBuilding = "building"
	PlanApplied  = "applied"
	PlanAborted  = "aborted"
)

// StoreLimits bounds one column compactor.
type StoreLimits struct {
	MaxColumns        int
	MaxPages          int
	MaxValuesPerPage  int
	MaxCodebookValues int
	MaxPendingPages   int
}

// ColumnView is the externally visible state of one column.
type ColumnView struct {
	ColumnID    string
	BaseVersion uint64
	State       string
	Pages       int
	Pending     int
	Codes       int
	Values      int64
}

// PageView is the externally visible state of one page. BaseVersion is the
// column base version whose codebook decodes an encoded page.
type PageView struct {
	PageID      string
	ColumnID    string
	Rows        int
	State       string
	BaseVersion uint64
	PlanID      string
}

// CodeEntry is one value and its code in the current codebook of a column.
type CodeEntry struct {
	ColumnID string
	Code     int32
	Value    string
	Version  uint64
}

// PlanView is the externally visible state of one compaction plan.
type PlanView struct {
	PlanID   string
	ColumnID string
	Version  uint64
	Pages    int
	Codes    int
	State    string
}

// StoreStats counts the activity of one compactor.
type StoreStats struct {
	Columns int
	Pages   int
	Raw     int
	Planned int
	Encoded int
	Values  int64

	Plans     int64
	Applies   int64
	Aborts    int64
	Reencoded int64
	Rejected  int64
}

// ColumnCompactor collects raw pages per column, builds one compaction plan for
// the whole column and rewrites every planned page against the plan codebook.
type ColumnCompactor struct {
	cfg     StoreLimits
	mu      sync.Mutex
	seq     uint64
	columns map[string]*columnEntry
	pages   map[string]*pageEntry
	plans   map[string]*planEntry
	stats   StoreStats
}

// columnEntry is one column and the bookkeeping that is not part of its public
// view.
type columnEntry struct {
	view    ColumnView
	planID  string
	entries map[string]*CodeEntry
}

// pageEntry is one page and the bookkeeping that is not part of its public
// view.
type pageEntry struct {
	view   PageView
	values []string
	prior  string
}

// planEntry is one compaction plan and the bookkeeping that is not part of its
// public view.
type planEntry struct {
	view    PlanView
	entries map[string]*CodeEntry
	pages   []string
}

// NewColumnCompactor builds an empty compactor with the given bounds.
func NewColumnCompactor(limits StoreLimits) *ColumnCompactor {
	return &ColumnCompactor{
		cfg:     limits,
		seq:     1,
		columns: make(map[string]*columnEntry),
		pages:   make(map[string]*pageEntry),
		plans:   make(map[string]*planEntry),
	}
}

// ApplyLimits replaces the bounds of the compactor. Invalid bounds leave the
// previous limits untouched.
func (c *ColumnCompactor) ApplyLimits(limits StoreLimits) error {
	return errNotImplemented
}

// Limits reports the bounds the compactor currently uses.
func (c *ColumnCompactor) Limits() StoreLimits {
	return StoreLimits{}
}

// ColumnIDs lists every column known to the compactor.
func (c *ColumnCompactor) ColumnIDs() []string {
	return nil
}

// PageCount reports how many pages exist across every column.
func (c *ColumnCompactor) PageCount() int {
	return 0
}

// PendingCount reports how many pages wait for a plan to be applied or
// aborted.
func (c *ColumnCompactor) PendingCount() int {
	return 0
}

// Stats reports the counters of the compactor.
func (c *ColumnCompactor) Stats() StoreStats {
	return StoreStats{}
}

// SealStore exports an opaque byte string that carries columns, raw page
// values, codebooks, plan membership, versions and counters. The encoding is
// not part of the API contract.
func (c *ColumnCompactor) SealStore() ([]byte, error) {
	return nil, errNotImplemented
}

// OpenStore replaces the compactor state with a sealed payload after validating
// the complete payload. A malformed payload leaves the compactor untouched.
func (c *ColumnCompactor) OpenStore(data []byte) error {
	return errNotImplemented
}

// Validate checks that columns, pages, plans, codebooks and counters agree.
func (c *ColumnCompactor) Validate() error {
	return errNotImplemented
}

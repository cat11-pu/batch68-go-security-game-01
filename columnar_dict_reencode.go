package task

import (
	"errors"
	"strconv"
	"sync"
)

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

type columnState uint8

const (
	columnStateOpen columnState = iota
	columnStateCompacting
)

func (state columnState) public() string {
	if state == columnStateCompacting {
		return ColumnCompacting
	}
	return ColumnOpen
}

func columnStateFromPublic(state string) columnState {
	if state == ColumnCompacting {
		return columnStateCompacting
	}
	return columnStateOpen
}

type pageState uint8

const (
	pageStateRaw pageState = iota
	pageStatePlanned
	pageStateEncoded
)

func (state pageState) public() string {
	switch state {
	case pageStatePlanned:
		return PagePlanned
	case pageStateEncoded:
		return PageEncoded
	default:
		return PageRaw
	}
}

func pageStateFromPublic(state string) pageState {
	switch state {
	case PagePlanned:
		return pageStatePlanned
	case PageEncoded:
		return pageStateEncoded
	default:
		return pageStateRaw
	}
}

type planState uint8

const (
	planStateBuilding planState = iota
	planStateApplied
	planStateAborted
)

func (state planState) public() string {
	switch state {
	case planStateApplied:
		return PlanApplied
	case planStateAborted:
		return PlanAborted
	default:
		return PlanBuilding
	}
}

func planStateFromPublic(state string) planState {
	switch state {
	case PlanApplied:
		return planStateApplied
	case PlanAborted:
		return planStateAborted
	default:
		return planStateBuilding
	}
}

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
	cfg        StoreLimits
	mu         sync.Mutex
	seq        uint64
	columns    map[string]*columnEntry
	pages      map[string]*pageEntry
	plans      map[string]*planEntry
	pageCodes  map[string][]int32
	codeOrders map[string][]*CodeEntry
	stats      StoreStats
}

type columnEntry struct {
	pageIDs       []string
	entries       map[string]*CodeEntry
	baseVersion   uint64
	values        int64
	pending       int
	activePlanSeq uint64
	state         columnState
}

type pageEntry struct {
	columnID    string
	values      []string
	baseVersion uint64
	planSeq     uint64
	state       pageState
	wasEncoded  bool
}

type planEntry struct {
	columnID string
	pages    []string
	values   []string
	seq      uint64
	version  uint64
	state    planState
}

// NewColumnCompactor builds an empty compactor with the given bounds.
func NewColumnCompactor(limits StoreLimits) *ColumnCompactor {
	return &ColumnCompactor{
		cfg:        limits,
		seq:        1,
		columns:    make(map[string]*columnEntry),
		pages:      make(map[string]*pageEntry),
		plans:      make(map[string]*planEntry),
		pageCodes:  make(map[string][]int32),
		codeOrders: make(map[string][]*CodeEntry),
	}
}

func validLimits(limits StoreLimits) bool {
	return limits.MaxColumns > 0 &&
		limits.MaxPages > 0 &&
		limits.MaxValuesPerPage > 0 &&
		limits.MaxCodebookValues > 0 &&
		limits.MaxPendingPages > 0
}

func planIDForSeq(seq uint64) string {
	return "plan-" + strconv.FormatUint(seq, 10)
}

func (column *columnEntry) viewFor(columnID string) ColumnView {
	return ColumnView{
		ColumnID:    columnID,
		BaseVersion: column.baseVersion,
		State:       column.state.public(),
		Pages:       len(column.pageIDs),
		Pending:     column.pending,
		Codes:       len(column.entries),
		Values:      column.values,
	}
}

func (page *pageEntry) viewFor(pageID string) PageView {
	planID := ""
	if page.planSeq != 0 {
		planID = planIDForSeq(page.planSeq)
	}
	return PageView{
		PageID:      pageID,
		ColumnID:    page.columnID,
		Rows:        len(page.values),
		State:       page.state.public(),
		BaseVersion: page.baseVersion,
		PlanID:      planID,
	}
}

func (plan *planEntry) viewFor(planID string) PlanView {
	return PlanView{
		PlanID:   planID,
		ColumnID: plan.columnID,
		Version:  plan.version,
		Pages:    len(plan.pages),
		Codes:    len(plan.values),
		State:    plan.state.public(),
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneInt32s(values []int32) []int32 {
	if values == nil {
		return nil
	}
	cloned := make([]int32, len(values))
	copy(cloned, values)
	return cloned
}

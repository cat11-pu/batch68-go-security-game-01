package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the privacy budget ledger.
var (
	ErrConfig             = errors.New("invalid privacy budget config")
	ErrArgument           = errors.New("invalid privacy budget argument")
	ErrUnknownDataset     = errors.New("unknown dataset")
	ErrDuplicateDataset   = errors.New("dataset already created")
	ErrDatasetLimit       = errors.New("dataset table full")
	ErrEpochOrder         = errors.New("budget epoch must move forward")
	ErrStaleEpoch         = errors.New("snapshot epoch is older than the budget fence")
	ErrUnknownReservation = errors.New("unknown query reservation")
	ErrStaleReservation   = errors.New("query reservation is stale")
	ErrDuplicateQuery     = errors.New("query already settled")
	ErrBudgetExhausted    = errors.New("privacy budget exhausted")
	ErrQueryLimit         = errors.New("query log full")
	ErrSnapshot           = errors.New("malformed privacy budget snapshot")
	ErrInvariant          = errors.New("privacy budget invariant violated")
)

// Config bounds one privacy budget ledger. Every bound must be positive. The
// dataset cap and the query cap gate new entries only; existing datasets and
// settled queries are never rejected for exceeding them.
type Config struct {
	MaxDatasets int   // datasets that may hold a budget at once
	MaxQueries  int   // settled and reserved queries the ledger may hold
	MaxEpsilon  int64 // epsilon of one dataset, in micro units
	MaxScan     int   // entries one operation may inspect
}

// DatasetView reports one dataset budget.
type DatasetView struct {
	Dataset   string
	Epoch     uint64
	Epsilon   int64
	Remaining int64
	Queries   int
	Reserved  int
}

// BudgetView reports the remaining budget of one dataset.
type BudgetView struct {
	Dataset   string
	Epoch     uint64
	Epsilon   int64
	Remaining int64
	Queries   int
}

// ReservationView reports one reserved query.
type ReservationView struct {
	ID       string
	Dataset  string
	Query    string
	Cost     int64
	Epoch    uint64
	Epsilon  int64
	Revision uint64
}

// QueryReceipt is the outcome of one settled query.
type QueryReceipt struct {
	Dataset   string
	Query     string
	Cost      int64
	Epoch     uint64
	Remaining int64
	Scanned   int
	Revision  uint64
}

// SweepReport describes one sweep pass over the query log.
type SweepReport struct {
	Epoch     uint64
	Dropped   int
	Queries   int
	Watermark uint64
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Datasets  int
	Epsilon   int64
	Remaining int64
	Queries   int
	Epoch     uint64
	Revision  uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Datasets     int64
	Resets       int64
	Reserved     int64
	Committed    int64
	Cancelled    int64
	Denied       int64
	Sweeps       int64
	Rejected     int64
	Restores     int64
	Scanned      int
	DatasetsHeld int
	QueriesHeld  int
	Revision     uint64
}

// queryRow keeps one settled query in the ledger.
type queryRow struct {
	query string
	cost  int64
	epoch uint64
}

// datasetRow keeps one dataset budget, its query log and its used-query marks.
type datasetRow struct {
	id        string
	epoch     uint64
	epsilon   int64
	remaining int64
	queries   map[string]*queryRow
	used      map[string]struct{}
}

// reservationRow keeps one reserved query.
type reservationRow struct {
	id      string
	dataset string
	query   string
	cost    int64
	epoch   uint64
	epsilon int64
}

// PrivacyBudgetLedger arbitrates the dataset budgets and the query log. The
// budget side keeps the epoch, the epsilon, the remaining budget and the
// used-query marks; the log side keeps the settled queries, the pending
// reservations and the sweep watermark. Both sides share one dataset cap, one
// query cap, one epsilon cap, the epoch fence, one revision and one set of
// counters.
type PrivacyBudgetLedger struct {
	cfg Config

	mu              sync.Mutex
	revision        uint64
	swept           uint64
	nextReservation uint64
	datasets        map[string]*datasetRow
	fence           map[string]uint64
	reservations    map[string]*reservationRow
	lastQuery       QueryReceipt
	lastSweep       SweepReport
	stats           Stats
}

// NewPrivacyBudgetLedger builds a usable, empty ledger with the given bounds.
func NewPrivacyBudgetLedger(cfg Config) *PrivacyBudgetLedger {
	return &PrivacyBudgetLedger{
		cfg:          cfg,
		datasets:     make(map[string]*datasetRow),
		fence:        make(map[string]uint64),
		reservations: make(map[string]*reservationRow),
	}
}

// Config returns the bounds the ledger was built with.
func (l *PrivacyBudgetLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. The dataset and query caps gate new entries only, so a configuration
// may shrink below the datasets or queries already held; existing budgets, marks
// and logs are kept. A rejected configuration leaves the previous bounds
// untouched.
func (l *PrivacyBudgetLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the ledger.
func (l *PrivacyBudgetLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// DatasetCount reports how many datasets hold a budget.
func (l *PrivacyBudgetLedger) DatasetCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.datasets)
}

// Datasets lists the dataset budgets in ascending identifier order.
func (l *PrivacyBudgetLedger) Datasets() []DatasetView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.datasets))
	for id := range l.datasets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]DatasetView, 0, len(ids))
	for _, id := range ids {
		views = append(views, l.datasetView(l.datasets[id]))
	}
	return views
}

// Dataset reports one dataset budget.
func (l *PrivacyBudgetLedger) Dataset(id string) (DatasetView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.datasets[id]
	if !ok {
		return DatasetView{}, false
	}
	return l.datasetView(row), true
}

// Epoch reports the current budget epoch of one dataset.
func (l *PrivacyBudgetLedger) Epoch(id string) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.datasets[id]
	if !ok {
		return 0
	}
	return row.epoch
}

// Budget reports the remaining budget of one dataset.
func (l *PrivacyBudgetLedger) Budget(id string) (BudgetView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.datasets[id]
	if !ok {
		return BudgetView{}, false
	}
	return BudgetView{
		Dataset:   row.id,
		Epoch:     row.epoch,
		Epsilon:   row.epsilon,
		Remaining: row.remaining,
		Queries:   len(row.queries),
	}, true
}

// QueryLog reports one settled query.
func (l *PrivacyBudgetLedger) QueryLog(dataset string, query string) (QueryReceipt, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.datasets[dataset]
	if !ok {
		return QueryReceipt{}, false
	}
	item, ok := row.queries[query]
	if !ok {
		return QueryReceipt{}, false
	}
	return QueryReceipt{
		Dataset:   row.id,
		Query:     item.query,
		Cost:      item.cost,
		Epoch:     item.epoch,
		Remaining: row.remaining,
	}, true
}

// Queries lists the settled queries of one dataset in ascending order.
func (l *PrivacyBudgetLedger) Queries(dataset string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.datasets[dataset]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(row.queries))
	for query := range row.queries {
		out = append(out, query)
	}
	sort.Strings(out)
	return out
}

// QueryCount reports how many queries one dataset has settled.
func (l *PrivacyBudgetLedger) QueryCount(dataset string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.datasets[dataset]
	if !ok {
		return 0
	}
	return len(row.queries)
}

// SweptEpoch reports the highest epoch handed to a sweep pass.
func (l *PrivacyBudgetLedger) SweptEpoch() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.swept
}

// Summary reports the shape of the ledger.
func (l *PrivacyBudgetLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := Summary{Datasets: len(l.datasets), Revision: l.revision, Queries: 0}
	for _, row := range l.datasets {
		summary.Epsilon += row.epsilon
		summary.Remaining += row.remaining
		summary.Queries += len(row.queries)
		if row.epoch > summary.Epoch {
			summary.Epoch = row.epoch
		}
	}
	return summary
}

// Stats reports the counters of the ledger.
func (l *PrivacyBudgetLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.DatasetsHeld = len(l.datasets)
	stats.QueriesHeld = 0
	for _, row := range l.datasets {
		stats.QueriesHeld += len(row.queries)
	}
	stats.Revision = l.revision
	return stats
}

// LastQuery reports the most recent settled query.
func (l *PrivacyBudgetLedger) LastQuery() QueryReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastQuery
}

// LastSweep reports the most recent sweep pass.
func (l *PrivacyBudgetLedger) LastSweep() SweepReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastSweep
}

// CreateBudget creates the budget of one dataset. The identifier must be
// non-empty and unique, the epsilon must be positive and inside the cap, the
// epoch must be positive and the dataset table must still have room.
func (l *PrivacyBudgetLedger) CreateBudget(dataset string, epsilon int64, epoch uint64) (DatasetView, error) {
	return DatasetView{}, errNotImplemented
}

// ResetBudget moves one dataset to a new epoch and refills its budget. The new
// epoch must be strictly greater than the current one and the epsilon must be
// positive and inside the cap. The query log of the old epoch is voided while the
// used-query marks survive, so a settled query is never replayed across epochs.
func (l *PrivacyBudgetLedger) ResetBudget(dataset string, epsilon int64, epoch uint64) (DatasetView, error) {
	return DatasetView{}, errNotImplemented
}

// ReserveQuery reserves one query against one dataset budget. The dataset must
// exist, the query identifier must be new for that dataset, the cost must be
// positive and covered by the remaining budget, and the query log must still have
// room. A reservation binds the epoch observed at reservation.
func (l *PrivacyBudgetLedger) ReserveQuery(dataset string, query string, cost int64) (ReservationView, error) {
	return ReservationView{}, errNotImplemented
}

// CommitQuery settles one reserved query. The reservation must still be pending
// and the epoch bound at reservation must still be the dataset's current epoch;
// otherwise the reservation is stale and nothing is deducted or logged.
func (l *PrivacyBudgetLedger) CommitQuery(reservationID string) (QueryReceipt, error) {
	return QueryReceipt{}, errNotImplemented
}

// CancelQuery cancels one pending reservation and returns its cost to the budget.
func (l *PrivacyBudgetLedger) CancelQuery(reservationID string) (ReservationView, error) {
	return ReservationView{}, errNotImplemented
}

// Query reserves and commits one query in a single step.
func (l *PrivacyBudgetLedger) Query(dataset string, query string, cost int64) (QueryReceipt, error) {
	return QueryReceipt{}, errNotImplemented
}

// Sweep drops the settled query rows whose epoch is older than the given one and
// moves the sweep watermark forward. A pass that drops nothing leaves the
// revision untouched; the used-query marks are never dropped by a sweep.
func (l *PrivacyBudgetLedger) Sweep(epoch uint64) (SweepReport, error) {
	return SweepReport{}, errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *PrivacyBudgetLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, the
// revision, the epoch fence, the dataset budgets with their epochs, the used
// query marks, the settled queries and the counters are restored together. A
// payload whose dataset epoch is older than the current epoch fence is rejected
// as a whole, so an old-generation query log can never come back and deduct from
// a newer budget. The dataset and query caps gate new entries only, so a payload
// is never rejected because its datasets or queries exceed its own caps. A
// malformed payload is rejected atomically.
func (l *PrivacyBudgetLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *PrivacyBudgetLedger) Validate() error {
	return errNotImplemented
}

func (l *PrivacyBudgetLedger) datasetView(row *datasetRow) DatasetView {
	reserved := 0
	for _, item := range l.reservations {
		if item.dataset == row.id {
			reserved++
		}
	}
	return DatasetView{
		Dataset:   row.id,
		Epoch:     row.epoch,
		Epsilon:   row.epsilon,
		Remaining: row.remaining,
		Queries:   len(row.queries),
		Reserved:  reserved,
	}
}

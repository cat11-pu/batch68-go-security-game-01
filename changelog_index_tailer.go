package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the tailer.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrKeyEmpty        = errors.New("change key is empty")
	ErrRecordCap       = errors.New("change record exceeds size budget")
	ErrLagCap          = errors.New("pending change log exceeds lag budget")
	ErrWindowCap       = errors.New("catch-up window exceeds budget")
	ErrIndexCap        = errors.New("secondary index capacity exhausted")
	ErrCheckpointStale = errors.New("checkpoint generation is stale")
	ErrParityDiverged  = errors.New("index diverges from the change log")
	ErrNotDiverged     = errors.New("key does not diverge from the change log")
	ErrBadExport       = errors.New("malformed tailer export")
)

// Change record states kept by the tailer.
const (
	ChangeLogged  = "logged"
	ChangeApplied = "applied"
)

// Index entry states kept by the tailer.
const (
	IndexCurrent = "current"
	IndexRetired = "retired"
)

// Tailer states kept by the tailer.
const (
	TailerIdle      = "idle"
	TailerCatching  = "catching"
	TailerCaught    = "caught"
	TailerRewinding = "rewinding"
)

// Change operations carried by the log.
const (
	OpPut    = "put"
	OpDelete = "delete"
)

// CatchUpBudget bounds one index tailer.
type CatchUpBudget struct {
	MaxLag          int
	MaxWindow       int
	MaxIndexEntries int
	MaxRecordBytes  int
}

// ChangeRecord is one entry of the change log, identified by its position.
type ChangeRecord struct {
	Seq   uint64
	Key   string
	Value string
	Op    string
	State string
}

// IndexRecord is one secondary index value materialised from the log.
type IndexRecord struct {
	Key      string
	Value    string
	Seq      uint64
	State    string
	Repaired bool
}

// TailerCheckpoint is one restorable point in the change log.
type TailerCheckpoint struct {
	Position   uint64
	RecordSeq  uint64
	Generation uint64
}

// TailerStats counts the activity of one tailer.
type TailerStats struct {
	Records      int
	Applied      int
	Pending      int
	IndexEntries int
	Diverged     int
	Rewinds      int
	Rejected     int
	Position     uint64
	Generation   uint64
}

// IndexTailer follows the change log from a saved position and materialises
// the secondary index from the same sequence of records.
type IndexTailer struct {
	budget  CatchUpBudget
	mu      sync.Mutex
	seq     uint64
	gen     uint64
	records map[uint64]*ChangeRecord
	index   map[string]*IndexRecord
	stats   TailerStats
}

// NewIndexTailer builds an empty tailer with the given budget.
func NewIndexTailer(budget CatchUpBudget) *IndexTailer {
	return &IndexTailer{
		budget:  budget,
		seq:     1,
		gen:     1,
		records: make(map[uint64]*ChangeRecord),
		index:   make(map[string]*IndexRecord),
	}
}

// SetCatchUpBudget replaces the budget of the tailer.
func (x *IndexTailer) SetCatchUpBudget(budget CatchUpBudget) error {
	return errNotImplemented
}

// Budget returns the budget the tailer was built with.
func (x *IndexTailer) Budget() CatchUpBudget {
	return CatchUpBudget{}
}

// Position reports the change log position the index has reached.
func (x *IndexTailer) Position() uint64 {
	return 0
}

// AppendPut appends one put change record to the log.
func (x *IndexTailer) AppendPut(key, value string) (ChangeRecord, error) {
	return ChangeRecord{}, errNotImplemented
}

// AppendDelete appends one delete change record to the log.
func (x *IndexTailer) AppendDelete(key string) (ChangeRecord, error) {
	return ChangeRecord{}, errNotImplemented
}

// Lag reports how many change records have not been applied yet.
func (x *IndexTailer) Lag() int {
	return 0
}

// IndexOf returns the current index record of one key.
func (x *IndexTailer) IndexOf(key string) (IndexRecord, bool) {
	return IndexRecord{}, false
}

// ValueOf reports the indexed value of one key.
func (x *IndexTailer) ValueOf(key string) (string, bool) {
	return "", false
}

// ChangeOf returns one change record by its sequence number.
func (x *IndexTailer) ChangeOf(seq uint64) (ChangeRecord, bool) {
	return ChangeRecord{}, false
}

// RecordCount reports how many change records the log holds.
func (x *IndexTailer) RecordCount() int {
	return 0
}

// IndexCount reports how many current index records exist.
func (x *IndexTailer) IndexCount() int {
	return 0
}

// DivergentCount reports how many keys differ between the index and a replay
// of the applied log.
func (x *IndexTailer) DivergentCount() int {
	return 0
}

// Stats reports the counters of the tailer.
func (x *IndexTailer) Stats() TailerStats {
	return TailerStats{}
}

// ExportTailer exports records, index entries, position and counters.
func (x *IndexTailer) ExportTailer() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadTailer replaces the whole tailer state with an export.
func (x *IndexTailer) LoadTailer(data []byte) error {
	return errNotImplemented
}

// validCatchUpBudget reports whether the budget is usable.
func validCatchUpBudget(budget CatchUpBudget) bool {
	return budget.MaxLag > 0 && budget.MaxWindow > 0 &&
		budget.MaxIndexEntries > 0 && budget.MaxRecordBytes > 0
}

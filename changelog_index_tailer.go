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

// verifyReadLimit bounds how many change records one verification pass is
// allowed to read, even when the caller asks for a wider window.
const verifyReadLimit = 48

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
//
// The log keeps both an ordered slice, so replay always walks records in
// sequence order, and a sequence map for O(1) lookups. The index only ever
// holds the single current entry of each key: a put upserts the entry and a
// delete removes it, which leaves no duplicate or retired entries behind.
type IndexTailer struct {
	budget   CatchUpBudget
	mu       sync.Mutex
	seq      uint64
	gen      uint64
	pos      uint64
	log      []*ChangeRecord
	records  map[uint64]*ChangeRecord
	index    map[string]*IndexRecord
	rewinds  int
	rejected int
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
	if !validCatchUpBudget(budget) {
		return ErrInvalidArgument
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.budget = budget
	return nil
}

// Budget returns the budget the tailer was built with.
func (x *IndexTailer) Budget() CatchUpBudget {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.budget
}

// Position reports the change log position the index has reached.
func (x *IndexTailer) Position() uint64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.pos
}

// recordSize is the on-log footprint counted against the record byte budget.
func recordSize(key, value string) int {
	return len(key) + len(value)
}

// checkAppend validates one append against the key, size and lag budgets.
// The caller must hold x.mu.
func (x *IndexTailer) checkAppend(key, value string) error {
	if key == "" {
		x.rejected++
		return ErrKeyEmpty
	}
	if recordSize(key, value) > x.budget.MaxRecordBytes {
		x.rejected++
		return ErrRecordCap
	}
	if len(x.log)-int(x.pos) >= x.budget.MaxLag {
		x.rejected++
		return ErrLagCap
	}
	return nil
}

// storeRecord appends one record to the ordered log and the sequence map.
// The caller must hold x.mu.
func (x *IndexTailer) storeRecord(key, value, op string) ChangeRecord {
	record := &ChangeRecord{
		Seq:   x.seq,
		Key:   key,
		Value: value,
		Op:    op,
		State: ChangeLogged,
	}
	x.seq++
	x.log = append(x.log, record)
	x.records[record.Seq] = record
	return *record
}

// AppendPut appends one put change record to the log.
func (x *IndexTailer) AppendPut(key, value string) (ChangeRecord, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.checkAppend(key, value); err != nil {
		return ChangeRecord{}, err
	}
	return x.storeRecord(key, value, OpPut), nil
}

// AppendDelete appends one delete change record to the log.
func (x *IndexTailer) AppendDelete(key string) (ChangeRecord, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.checkAppend(key, ""); err != nil {
		return ChangeRecord{}, err
	}
	return x.storeRecord(key, "", OpDelete), nil
}

// Lag reports how many change records have not been applied yet.
func (x *IndexTailer) Lag() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.log) - int(x.pos)
}

// IndexOf returns the current index record of one key.
func (x *IndexTailer) IndexOf(key string) (IndexRecord, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	entry, ok := x.index[key]
	if !ok {
		return IndexRecord{}, false
	}
	return *entry, true
}

// ValueOf reports the indexed value of one key.
func (x *IndexTailer) ValueOf(key string) (string, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	entry, ok := x.index[key]
	if !ok {
		return "", false
	}
	return entry.Value, true
}

// ChangeOf returns one change record by its sequence number.
func (x *IndexTailer) ChangeOf(seq uint64) (ChangeRecord, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	record, ok := x.records[seq]
	if !ok {
		return ChangeRecord{}, false
	}
	return *record, true
}

// RecordCount reports how many change records the log holds.
func (x *IndexTailer) RecordCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.log)
}

// IndexCount reports how many current index records exist.
func (x *IndexTailer) IndexCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.index)
}

// Stats reports the counters of the tailer.
func (x *IndexTailer) Stats() TailerStats {
	x.mu.Lock()
	defer x.mu.Unlock()
	return TailerStats{
		Records:      len(x.log),
		Applied:      int(x.pos),
		Pending:      len(x.log) - int(x.pos),
		IndexEntries: len(x.index),
		Diverged:     0,
		Rewinds:      x.rewinds,
		Rejected:     x.rejected,
		Position:     x.pos,
		Generation:   x.gen,
	}
}

// CatchUp applies the next bounded window of change records to the index.
// The whole window is validated before any mutation, so an over-budget or
// capacity-exhausted window is rejected atomically without moving the
// position or touching any index entry.
func (x *IndexTailer) CatchUp(records int) (CatchUpReport, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	if records <= 0 {
		x.rejected++
		return CatchUpReport{}, ErrInvalidArgument
	}

	pending := len(x.log) - int(x.pos)
	if pending == 0 {
		return CatchUpReport{Position: x.pos}, nil
	}

	window := records
	if window > pending {
		window = pending
	}
	if window > x.budget.MaxWindow {
		x.rejected++
		return CatchUpReport{}, ErrWindowCap
	}

	// Dry-run the window against a copy of the current entry set so the
	// capacity check never leaves a half-applied window behind.
	entries := len(x.index)
	indexed := 0
	for i := int(x.pos); i < int(x.pos)+window; i++ {
		record := x.log[i]
		if record.Op == OpPut {
			if _, exists := x.index[record.Key]; !exists {
				entries++
			}
			indexed++
		} else if _, exists := x.index[record.Key]; exists {
			entries--
		}
		if entries > x.budget.MaxIndexEntries {
			x.rejected++
			return CatchUpReport{}, ErrIndexCap
		}
	}

	// Apply the validated window in strict sequence order.
	end := int(x.pos) + window
	for i := int(x.pos); i < end; i++ {
		record := x.log[i]
		if record.Op == OpPut {
			x.index[record.Key] = &IndexRecord{
				Key:   record.Key,
				Value: record.Value,
				Seq:   record.Seq,
				State: IndexCurrent,
			}
		} else {
			delete(x.index, record.Key)
		}
		record.State = ChangeApplied
		x.pos++
	}

	return CatchUpReport{
		Applied:  window,
		Skipped:  0,
		Indexed:  indexed,
		Position: x.pos,
		Window:   window,
	}, nil
}

// validCatchUpBudget reports whether the budget is usable.
func validCatchUpBudget(budget CatchUpBudget) bool {
	return budget.MaxLag > 0 && budget.MaxWindow > 0 &&
		budget.MaxIndexEntries > 0 && budget.MaxRecordBytes > 0
}

package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the metadata journal.
var (
	ErrInvalidArgument      = errors.New("invalid argument")
	ErrTxnExists            = errors.New("metadata transaction already open")
	ErrTxnNotFound          = errors.New("metadata transaction not found")
	ErrTxnClosed            = errors.New("metadata transaction already closed")
	ErrTxnCap               = errors.New("metadata transaction capacity exhausted")
	ErrEntryCap             = errors.New("journal entry quota exhausted")
	ErrKeyBytes             = errors.New("metadata key too long")
	ErrValueRange           = errors.New("metadata value outside the journal range")
	ErrCheckpointBeyondHead = errors.New("checkpoint is past the journal head")
	ErrCheckpointRewind     = errors.New("checkpoint would move backwards")
	ErrStaleEpoch           = errors.New("metadata epoch is stale")
	ErrBatchTooLarge        = errors.New("replay batch exceeds the limit")
	ErrBadArchive           = errors.New("malformed journal archive")
)

// Transaction states kept by the journal.
const (
	TxnOpen       = "open"
	TxnCommitted  = "committed"
	TxnRolledBack = "rolled-back"
)

// Journal entry states kept by the journal.
const (
	EntryStaged       = "staged"
	EntryDurable      = "durable"
	EntryVoided       = "voided"
	EntryCheckpointed = "checkpointed"
)

// Journal operations kept by the journal.
const (
	OpPut    = "put"
	OpDelete = "delete"
)

// Replay batch states kept by the journal.
const (
	BatchPending  = "pending"
	BatchReplayed = "replayed"
)

// JournalLimits bounds one metadata journal. MaxTxns caps open transactions,
// MaxEntries caps live journal entries, MaxKeyBytes caps one metadata key,
// MaxValue caps the absolute value of one entry and MaxReplayBatch caps the
// entries one replay pass may read.
type JournalLimits struct {
	MaxTxns        int
	MaxEntries     int
	MaxKeyBytes    int
	MaxValue       int64
	MaxReplayBatch int
}

// TxnView is the externally visible state of one metadata transaction.
type TxnView struct {
	TxnID    string
	Owner    string
	State    string
	Entries  int
	Epoch    uint64
	OpenedAt int64
	ClosedAt int64
}

// EntryView is one journal entry.
type EntryView struct {
	EntryID string
	TxnID   string
	Key     string
	Op      string
	Value   int64
	State   string
	Seq     uint64
	Epoch   uint64
}

// ValueView is the durable value of one metadata key.
type ValueView struct {
	Key     string
	Value   int64
	Version uint64
	Epoch   uint64
}

// ReplayBatch is the result of one bounded recovery pass.
type ReplayBatch struct {
	BatchID  string
	FromSeq  uint64
	ToSeq    uint64
	Replayed int
	Skipped  int
	State    string
}

// JournalStats counts the activity of one journal.
type JournalStats struct {
	Txns         int
	Open         int
	Committed    int
	RolledBack   int
	Entries      int
	Staged       int
	Durable      int
	Checkpointed int
	Batches      int
	Replayed     int
	Rejected     int
	HeadSeq      uint64
}

// MetadataJournal stages metadata changes inside transactions, commits them to
// a durable log, archives everything up to a checkpoint and recovers the rest
// through bounded replay batches.
type MetadataJournal struct {
	cfg        JournalLimits
	mu         sync.Mutex
	epoch      uint64
	head       uint64
	checkpoint uint64
	txns       map[string]*txnEntry
	entries    map[string]*EntryView
	order      []string
	values     map[string]*ValueView
	batches    map[string]*ReplayBatch
	stats      JournalStats
}

// txnEntry keeps one transaction and the entry identifiers it staged.
type txnEntry struct {
	view   TxnView
	staged []string
}

// NewMetadataJournal builds an empty journal at epoch one.
func NewMetadataJournal(cfg JournalLimits) *MetadataJournal {
	return &MetadataJournal{
		cfg:     cfg,
		epoch:   1,
		txns:    make(map[string]*txnEntry),
		entries: make(map[string]*EntryView),
		values:  make(map[string]*ValueView),
		batches: make(map[string]*ReplayBatch),
	}
}

// ApplyLimits replaces the bounds of the journal.
func (m *MetadataJournal) ApplyLimits(cfg JournalLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the journal was built with.
func (m *MetadataJournal) Limits() JournalLimits {
	return m.cfg
}

// Epoch reports the metadata epoch new transactions belong to.
func (m *MetadataJournal) Epoch() uint64 {
	return 0
}

// HeadSeq reports the sequence of the newest journal entry.
func (m *MetadataJournal) HeadSeq() uint64 {
	return 0
}

// ValueOf returns the durable value of one metadata key.
func (m *MetadataJournal) ValueOf(key string) (ValueView, bool) {
	return ValueView{}, false
}

// Stats reports the counters of the journal.
func (m *MetadataJournal) Stats() JournalStats {
	return JournalStats{}
}

// ExportJournal exports transactions, entries, values, the checkpoint and the
// counters as an opaque archive.
func (m *MetadataJournal) ExportJournal() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadJournal replaces the whole journal state with an archive.
func (m *MetadataJournal) LoadJournal(data []byte) error {
	return errNotImplemented
}

// validJournalLimits reports whether the bounds are usable.
func validJournalLimits(cfg JournalLimits) bool {
	return cfg.MaxTxns > 0 &&
		cfg.MaxEntries > 0 &&
		cfg.MaxKeyBytes > 0 &&
		cfg.MaxValue > 0 &&
		cfg.MaxReplayBatch > 0
}

package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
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
	nextSeq    uint64
	batchSeq   uint64
	replaySeq  uint64
	txns       map[string]*txnEntry
	entries    map[string]*EntryView
	durable    []*EntryView
	commits    []uint64
	values     map[string]ValueView
	deleted    map[string]uint64
	applied    []bool
	batches    map[string]*ReplayBatch
	stats      JournalStats

	revision          uint64
	validatedRevision uint64
}

// txnEntry keeps one transaction and the entry identifiers it staged.
type txnEntry struct {
	owner    string
	state    string
	entries  int
	epoch    uint64
	openedAt int64
	closedAt int64
	staged   []string
}

func (t *txnEntry) view(txnID string) TxnView {
	return TxnView{
		TxnID:    txnID,
		Owner:    t.owner,
		State:    t.state,
		Entries:  t.entries,
		Epoch:    t.epoch,
		OpenedAt: t.openedAt,
		ClosedAt: t.closedAt,
	}
}

// NewMetadataJournal builds an empty journal at epoch one.
func NewMetadataJournal(cfg JournalLimits) *MetadataJournal {
	entryHint, txnHint := journalCapacityHints(cfg)
	return &MetadataJournal{
		cfg:      cfg,
		epoch:    1,
		txns:     make(map[string]*txnEntry, txnHint),
		entries:  make(map[string]*EntryView, entryHint),
		durable:  make([]*EntryView, 0, entryHint),
		commits:  make([]uint64, 0, entryHint),
		values:   make(map[string]ValueView, entryHint),
		deleted:  make(map[string]uint64),
		applied:  make([]bool, entryHint+1),
		batches:  make(map[string]*ReplayBatch),
		revision: 1,
	}
}

func journalCapacityHints(cfg JournalLimits) (entryHint, txnHint int) {
	const preallocCap = 200000
	entryHint = cfg.MaxEntries
	if entryHint <= 0 {
		entryHint = 0
	} else if entryHint > preallocCap {
		entryHint = preallocCap
	}
	txnHint = cfg.MaxTxns
	if txnHint <= 0 {
		txnHint = 0
	} else if txnHint > preallocCap {
		txnHint = preallocCap
	}
	return entryHint, txnHint
}

// ApplyLimits replaces the bounds of the journal.
func (m *MetadataJournal) ApplyLimits(cfg JournalLimits) error {
	if !validJournalLimits(cfg) {
		return ErrInvalidArgument
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = cfg
	if len(m.txns) == 0 && len(m.entries) == 0 && len(m.values) == 0 &&
		len(m.deleted) == 0 && len(m.batches) == 0 && m.nextSeq == 0 {
		entryHint, txnHint := journalCapacityHints(cfg)
		m.txns = make(map[string]*txnEntry, txnHint)
		m.entries = make(map[string]*EntryView, entryHint)
		m.durable = make([]*EntryView, 0, entryHint)
		m.commits = make([]uint64, 0, entryHint)
		m.values = make(map[string]ValueView, entryHint)
		m.applied = make([]bool, entryHint+1)
	}
	return nil
}

// Limits returns the bounds the journal was built with.
func (m *MetadataJournal) Limits() JournalLimits {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// Epoch reports the metadata epoch new transactions belong to.
func (m *MetadataJournal) Epoch() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.epoch
}

// HeadSeq reports the sequence of the newest journal entry.
func (m *MetadataJournal) HeadSeq() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.head
}

// ValueOf returns the durable value of one metadata key.
func (m *MetadataJournal) ValueOf(key string) (ValueView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	if !ok {
		return ValueView{}, false
	}
	return value, true
}

// Stats reports the counters of the journal.
func (m *MetadataJournal) Stats() JournalStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	stats := m.stats
	stats.Entries = len(m.entries)
	stats.HeadSeq = m.head
	return stats
}

const (
	journalArchiveMagic   = "metadata-journal"
	journalArchiveVersion = 1
	journalArchivePrefix  = "MDJ1:"
)

type archivedTxn struct {
	TxnID    string
	Owner    string
	State    string
	Entries  int
	Epoch    uint64
	OpenedAt int64
	ClosedAt int64
	EntryIDs []string
}

type journalArchive struct {
	Magic        string
	Version      int
	Epoch        uint64
	Head         uint64
	Checkpoint   uint64
	NextSeq      uint64
	BatchSeq     uint64
	ReplayCursor uint64
	Txns         []archivedTxn
	Entries      []EntryView
	Values       []ValueView
	Versions     map[string]uint64
	Batches      []ReplayBatch
	CommitOrder  []uint64
	Stats        JournalStats
}

// ExportJournal exports transactions, entries, values, the checkpoint and the
// counters as an opaque archive.
func (m *MetadataJournal) ExportJournal() ([]byte, error) {
	m.mu.Lock()
	archive := m.snapshotLocked()
	m.mu.Unlock()
	return encodeJournalArchive(archive)
}

// LoadJournal replaces the whole journal state with an archive.
func (m *MetadataJournal) LoadJournal(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, err := decodeJournalArchive(data, m.cfg)
	if err != nil {
		return ErrBadArchive
	}
	m.replaceLocked(state)
	return nil
}

// validJournalLimits reports whether the bounds are usable.
func validJournalLimits(cfg JournalLimits) bool {
	return cfg.MaxTxns > 0 &&
		cfg.MaxEntries > 0 &&
		cfg.MaxKeyBytes > 0 &&
		cfg.MaxValue > 0 &&
		cfg.MaxReplayBatch > 0
}

func (m *MetadataJournal) bumpLocked() {
	m.revision++
}

func (m *MetadataJournal) rejectLocked() {
	m.stats.Rejected++
	m.bumpLocked()
}

func (m *MetadataJournal) replaceLocked(state *MetadataJournal) {
	m.epoch = state.epoch
	m.head = state.head
	m.checkpoint = state.checkpoint
	m.nextSeq = state.nextSeq
	m.batchSeq = state.batchSeq
	m.replaySeq = state.replaySeq
	m.txns = state.txns
	m.entries = state.entries
	m.durable = state.durable
	m.commits = state.commits
	m.values = state.values
	m.deleted = state.deleted
	m.applied = state.applied
	m.batches = state.batches
	m.stats = state.stats
	m.stats.Entries = len(m.entries)
	m.stats.HeadSeq = m.head
	m.revision++
	m.validatedRevision = 0
}

func copyBatch(batch *ReplayBatch) ReplayBatch {
	if batch == nil {
		return ReplayBatch{}
	}
	return *batch
}

func (m *MetadataJournal) snapshotLocked() journalArchive {
	archive := journalArchive{
		Magic:        journalArchiveMagic,
		Version:      journalArchiveVersion,
		Epoch:        m.epoch,
		Head:         m.head,
		Checkpoint:   m.checkpoint,
		NextSeq:      m.nextSeq,
		BatchSeq:     m.batchSeq,
		ReplayCursor: m.replaySeq,
		Versions:     make(map[string]uint64, len(m.values)+len(m.deleted)),
		CommitOrder:  append([]uint64(nil), m.commits...),
		Stats:        m.stats,
	}
	archive.Stats.Entries = len(m.entries)
	archive.Stats.HeadSeq = m.head

	txnIDs := make([]string, 0, len(m.txns))
	for id := range m.txns {
		txnIDs = append(txnIDs, id)
	}
	sort.Strings(txnIDs)
	archive.Txns = make([]archivedTxn, 0, len(txnIDs))
	for _, id := range txnIDs {
		txn := m.txns[id]
		archive.Txns = append(archive.Txns, archivedTxn{
			TxnID:    id,
			Owner:    txn.owner,
			State:    txn.state,
			Entries:  txn.entries,
			Epoch:    txn.epoch,
			OpenedAt: txn.openedAt,
			ClosedAt: txn.closedAt,
			EntryIDs: append([]string(nil), txn.staged...),
		})
	}

	entryViews := make([]*EntryView, 0, len(m.entries))
	for _, entry := range m.entries {
		entryViews = append(entryViews, entry)
	}
	sort.Slice(entryViews, func(i, j int) bool { return entryViews[i].Seq < entryViews[j].Seq })
	archive.Entries = make([]EntryView, 0, len(entryViews))
	for _, entry := range entryViews {
		archive.Entries = append(archive.Entries, *entry)
	}
	for key, value := range m.values {
		archive.Versions[key] = value.Version
	}
	for key, version := range m.deleted {
		archive.Versions[key] = version
	}

	keys := make([]string, 0, len(m.values))
	for key := range m.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	archive.Values = make([]ValueView, 0, len(keys))
	for _, key := range keys {
		archive.Values = append(archive.Values, m.values[key])
	}

	batchIDs := make([]string, 0, len(m.batches))
	for id := range m.batches {
		batchIDs = append(batchIDs, id)
	}
	sort.Strings(batchIDs)
	archive.Batches = make([]ReplayBatch, 0, len(batchIDs))
	for _, id := range batchIDs {
		archive.Batches = append(archive.Batches, *m.batches[id])
	}
	return archive
}

func encodeJournalArchive(archive journalArchive) ([]byte, error) {
	payload, err := json.Marshal(archive)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(payload)
	out := make([]byte, 0, len(journalArchivePrefix)+hex.EncodedLen(len(digest))+1+len(payload))
	out = append(out, journalArchivePrefix...)
	out = append(out, hex.EncodeToString(digest[:])...)
	out = append(out, '\n')
	out = append(out, payload...)
	return out, nil
}

func decodeJournalArchive(data []byte, cfg JournalLimits) (*MetadataJournal, error) {
	if len(data) == 0 {
		return nil, ErrBadArchive
	}
	prefixLen := len(journalArchivePrefix)
	digestLen := hex.EncodedLen(sha256.Size)
	if len(data) <= prefixLen+digestLen+1 || string(data[:prefixLen]) != journalArchivePrefix {
		return nil, ErrBadArchive
	}
	if data[prefixLen+digestLen] != '\n' {
		return nil, ErrBadArchive
	}
	want, err := hex.DecodeString(string(data[prefixLen : prefixLen+digestLen]))
	if err != nil || len(want) != sha256.Size {
		return nil, ErrBadArchive
	}
	payload := data[prefixLen+digestLen+1:]
	got := sha256.Sum256(payload)
	if !bytes.Equal(want, got[:]) {
		return nil, ErrBadArchive
	}
	var archive journalArchive
	if err := json.Unmarshal(payload, &archive); err != nil {
		return nil, ErrBadArchive
	}
	return buildJournalFromArchive(archive, cfg)
}

func buildJournalFromArchive(archive journalArchive, cfg JournalLimits) (*MetadataJournal, error) {
	if archive.Magic != journalArchiveMagic || archive.Version != journalArchiveVersion {
		return nil, ErrBadArchive
	}
	if archive.Epoch == 0 || archive.Head < archive.Checkpoint || archive.ReplayCursor > archive.Head {
		return nil, ErrBadArchive
	}

	state := NewMetadataJournal(cfg)
	state.epoch = archive.Epoch
	state.head = archive.Head
	state.checkpoint = archive.Checkpoint
	state.nextSeq = archive.NextSeq
	state.batchSeq = archive.BatchSeq
	state.replaySeq = archive.ReplayCursor
	state.values = make(map[string]ValueView, len(archive.Values))
	for i := range archive.Values {
		value := archive.Values[i]
		if value.Key == "" || value.Version == 0 || value.Epoch == 0 {
			return nil, ErrBadArchive
		}
		if _, exists := state.values[value.Key]; exists {
			return nil, ErrBadArchive
		}
		state.values[value.Key] = value
	}

	for i := range archive.Txns {
		txn := archive.Txns[i]
		if txn.TxnID == "" || txn.Owner == "" || txn.Epoch == 0 || txn.Epoch > archive.Epoch {
			return nil, ErrBadArchive
		}
		if txn.State != TxnOpen && txn.State != TxnCommitted && txn.State != TxnRolledBack {
			return nil, ErrBadArchive
		}
		if txn.Entries != len(txn.EntryIDs) {
			return nil, ErrBadArchive
		}
		if _, exists := state.txns[txn.TxnID]; exists {
			return nil, ErrBadArchive
		}
		seen := make(map[string]bool, len(txn.EntryIDs))
		for _, entryID := range txn.EntryIDs {
			if entryID == "" || seen[entryID] {
				return nil, ErrBadArchive
			}
			seen[entryID] = true
		}
		state.txns[txn.TxnID] = &txnEntry{
			owner:    txn.Owner,
			state:    txn.State,
			entries:  txn.Entries,
			epoch:    txn.Epoch,
			openedAt: txn.OpenedAt,
			closedAt: txn.ClosedAt,
			staged:   append([]string(nil), txn.EntryIDs...),
		}
	}

	for i := range archive.Entries {
		entry := archive.Entries[i]
		if entry.EntryID == "" || entry.TxnID == "" || entry.Key == "" ||
			entry.Seq == 0 || entry.Epoch == 0 || entry.Epoch > archive.Epoch {
			return nil, ErrBadArchive
		}
		if entry.Op != OpPut && entry.Op != OpDelete {
			return nil, ErrBadArchive
		}
		if entry.State != EntryStaged && entry.State != EntryDurable &&
			entry.State != EntryVoided && entry.State != EntryCheckpointed {
			return nil, ErrBadArchive
		}
		if _, exists := state.entries[entry.EntryID]; exists {
			return nil, ErrBadArchive
		}
		if _, exists := state.txns[entry.TxnID]; !exists {
			return nil, ErrBadArchive
		}
		copyEntry := entry
		state.entries[entry.EntryID] = &copyEntry
	}
	if len(state.entries) > 0 {
		entries := make([]*EntryView, 0, len(state.entries))
		for _, entry := range state.entries {
			entries = append(entries, entry)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Seq < entries[j].Seq })
		for i := 1; i < len(entries); i++ {
			if entries[i-1].Seq == entries[i].Seq {
				return nil, ErrBadArchive
			}
		}
		if entries[len(entries)-1].Seq > state.nextSeq {
			return nil, ErrBadArchive
		}
		for _, entry := range entries {
			if entry.State == EntryDurable || entry.State == EntryCheckpointed {
				state.durable = append(state.durable, entry)
			}
		}
	}
	if state.nextSeq < state.head {
		return nil, ErrBadArchive
	}

	listMember := make(map[string]bool, len(state.entries))
	for txnID, txn := range state.txns {
		if txn.entries != len(txn.staged) {
			return nil, ErrBadArchive
		}
		if txn.state == TxnOpen && txn.epoch > state.epoch {
			return nil, ErrBadArchive
		}
		for _, entryID := range txn.staged {
			entry, ok := state.entries[entryID]
			if !ok || entry.TxnID != txnID || listMember[entryID] {
				return nil, ErrBadArchive
			}
			listMember[entryID] = true
			switch txn.state {
			case TxnOpen:
				if entry.State != EntryStaged {
					return nil, ErrBadArchive
				}
			case TxnCommitted:
				if entry.State != EntryDurable && entry.State != EntryCheckpointed {
					return nil, ErrBadArchive
				}
			case TxnRolledBack:
				if entry.State != EntryVoided {
					return nil, ErrBadArchive
				}
			}
		}
	}
	if len(listMember) != len(state.entries) {
		return nil, ErrBadArchive
	}

	var maxCommitted uint64
	committedCount := 0
	seenCommit := make(map[uint64]bool, len(archive.CommitOrder))
	for _, seq := range archive.CommitOrder {
		if seenCommit[seq] {
			return nil, ErrBadArchive
		}
		seenCommit[seq] = true
		committedCount++
	}
	for _, entry := range state.durable {
		if entry.Seq > maxCommitted {
			maxCommitted = entry.Seq
		}
		if entry.State == EntryCheckpointed {
			if entry.Seq > state.checkpoint {
				return nil, ErrBadArchive
			}
		} else if entry.Seq <= state.checkpoint {
			return nil, ErrBadArchive
		}
		if !seenCommit[entry.Seq] {
			return nil, ErrBadArchive
		}
	}
	if len(seenCommit) != len(state.durable) || committedCount != len(state.durable) {
		return nil, ErrBadArchive
	}
	if maxCommitted != state.head {
		return nil, ErrBadArchive
	}

	expectedVersions := make(map[string]uint64)
	expectedValues := make(map[string]ValueView)
	bySeq := make(map[uint64]*EntryView, len(state.durable))
	for _, entry := range state.durable {
		bySeq[entry.Seq] = entry
	}
	for _, seq := range archive.CommitOrder {
		entry := bySeq[seq]
		if entry == nil {
			return nil, ErrBadArchive
		}
		applyToMaps(entry, expectedValues, expectedVersions)
	}
	if len(expectedVersions) != len(archive.Versions) {
		return nil, ErrBadArchive
	}
	for key, version := range expectedVersions {
		if archivedVersion, ok := archive.Versions[key]; !ok || archivedVersion != version {
			return nil, ErrBadArchive
		}
		if value, ok := state.values[key]; ok {
			if value.Version != version {
				return nil, ErrBadArchive
			}
		}
	}
	if len(expectedValues) != len(state.values) {
		return nil, ErrBadArchive
	}
	for key, value := range expectedValues {
		got, ok := state.values[key]
		if !ok || got != value {
			return nil, ErrBadArchive
		}
	}
	for key, version := range expectedVersions {
		if _, ok := state.values[key]; !ok {
			state.deleted[key] = version
		}
	}

	for i := range archive.Batches {
		batch := archive.Batches[i]
		if batch.BatchID == "" || (batch.State != BatchPending && batch.State != BatchReplayed) ||
			batch.Replayed < 0 || batch.Skipped < 0 {
			return nil, ErrBadArchive
		}
		if _, exists := state.batches[batch.BatchID]; exists {
			return nil, ErrBadArchive
		}
		copyBatchValue := batch
		state.batches[batch.BatchID] = &copyBatchValue
	}

	state.commits = append([]uint64(nil), archive.CommitOrder...)
	state.applied = make([]bool, state.nextSeq+1)
	for seq := range seenCommit {
		if seq < uint64(len(state.applied)) {
			state.applied[seq] = true
		}
	}
	state.stats = archive.Stats
	state.stats.Txns = len(state.txns)
	state.stats.Open = 0
	state.stats.Committed = 0
	state.stats.RolledBack = 0
	state.stats.Staged = 0
	state.stats.Durable = 0
	state.stats.Checkpointed = 0
	for _, txn := range state.txns {
		switch txn.state {
		case TxnOpen:
			state.stats.Open++
		case TxnCommitted:
			state.stats.Committed++
		case TxnRolledBack:
			state.stats.RolledBack++
		}
	}
	for _, entry := range state.entries {
		switch entry.State {
		case EntryStaged:
			state.stats.Staged++
		case EntryDurable:
			state.stats.Durable++
		case EntryCheckpointed:
			state.stats.Checkpointed++
		}
	}
	state.stats.Entries = len(state.entries)
	state.stats.Batches = len(state.batches)
	state.stats.HeadSeq = state.head
	state.revision = 1
	state.validatedRevision = 0
	return state, nil
}

func applyToMaps(entry *EntryView, values map[string]ValueView, versions map[string]uint64) {
	version := versions[entry.Key] + 1
	versions[entry.Key] = version
	if entry.Op == OpPut {
		values[entry.Key] = ValueView{
			Key:     entry.Key,
			Value:   entry.Value,
			Version: version,
			Epoch:   entry.Epoch,
		}
		return
	}
	delete(values, entry.Key)
}

func (m *MetadataJournal) applyEntryLocked(entry *EntryView) {
	if entry.Op == OpPut {
		version := uint64(1)
		if previous, ok := m.deleted[entry.Key]; ok {
			version = previous + 1
			delete(m.deleted, entry.Key)
		} else if current, ok := m.values[entry.Key]; ok {
			version = current.Version + 1
		}
		m.values[entry.Key] = ValueView{
			Key:     entry.Key,
			Value:   entry.Value,
			Version: version,
			Epoch:   entry.Epoch,
		}
		return
	}
	version := uint64(1)
	if current, ok := m.values[entry.Key]; ok {
		version = current.Version + 1
	} else if previous, ok := m.deleted[entry.Key]; ok {
		version = previous + 1
	}
	delete(m.values, entry.Key)
	m.deleted[entry.Key] = version
}

func (m *MetadataJournal) insertDurableLocked(entry *EntryView) {
	if len(m.durable) == 0 || entry.Seq > m.durable[len(m.durable)-1].Seq {
		m.durable = append(m.durable, entry)
		return
	}
	index := sort.Search(len(m.durable), func(i int) bool {
		return m.durable[i].Seq >= entry.Seq
	})
	m.durable = append(m.durable, nil)
	copy(m.durable[index+1:], m.durable[index:])
	m.durable[index] = entry
}

func (m *MetadataJournal) entryID(seq uint64) string {
	return "e" + strconv.FormatUint(seq, 10)
}

func (m *MetadataJournal) batchID(seq uint64) string {
	return "b" + strconv.FormatUint(seq, 10)
}

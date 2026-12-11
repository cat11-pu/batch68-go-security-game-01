package task

// Open registers one metadata transaction in the open state.
func (m *MetadataJournal) Open(txnID, owner string, now int64) (TxnView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if txnID == "" || owner == "" {
		m.rejectLocked()
		return TxnView{}, ErrInvalidArgument
	}
	if _, exists := m.txns[txnID]; exists {
		m.rejectLocked()
		return TxnView{}, ErrTxnExists
	}
	if m.stats.Open >= m.cfg.MaxTxns {
		m.rejectLocked()
		return TxnView{}, ErrTxnCap
	}
	view := TxnView{
		TxnID:    txnID,
		Owner:    owner,
		State:    TxnOpen,
		Epoch:    m.epoch,
		OpenedAt: now,
	}
	m.txns[txnID] = &txnEntry{
		owner:    owner,
		state:    TxnOpen,
		epoch:    m.epoch,
		openedAt: now,
	}
	m.stats.Txns++
	m.stats.Open++
	m.bumpLocked()
	return view, nil
}

// Stage records one metadata change inside an open transaction.
func (m *MetadataJournal) Stage(txnID, key, op string, value int64) (EntryView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	txn, ok := m.txns[txnID]
	if !ok {
		m.rejectLocked()
		return EntryView{}, ErrTxnNotFound
	}
	if txn.state != TxnOpen {
		m.rejectLocked()
		return EntryView{}, ErrTxnClosed
	}
	if txn.epoch < m.epoch {
		m.rejectLocked()
		return EntryView{}, ErrStaleEpoch
	}
	if key == "" || (op != OpPut && op != OpDelete) {
		m.rejectLocked()
		return EntryView{}, ErrInvalidArgument
	}
	if len(key) > m.cfg.MaxKeyBytes {
		m.rejectLocked()
		return EntryView{}, ErrKeyBytes
	}
	if value < -m.cfg.MaxValue || value > m.cfg.MaxValue {
		m.rejectLocked()
		return EntryView{}, ErrValueRange
	}
	if len(m.entries) >= m.cfg.MaxEntries {
		m.rejectLocked()
		return EntryView{}, ErrEntryCap
	}

	m.nextSeq++
	if m.nextSeq >= uint64(len(m.applied)) {
		grown := make([]bool, m.nextSeq+1)
		copy(grown, m.applied)
		m.applied = grown
	}
	entry := &EntryView{
		EntryID: m.entryID(m.nextSeq),
		TxnID:   txnID,
		Key:     key,
		Op:      op,
		Value:   value,
		State:   EntryStaged,
		Seq:     m.nextSeq,
		Epoch:   txn.epoch,
	}
	m.entries[entry.EntryID] = entry
	txn.staged = append(txn.staged, entry.EntryID)
	txn.entries = len(txn.staged)
	m.stats.Entries = len(m.entries)
	m.stats.Staged++
	m.bumpLocked()
	return *entry, nil
}

// Commit turns every staged entry of one transaction into a durable entry.
func (m *MetadataJournal) Commit(txnID string, now int64) (TxnView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	txn, ok := m.txns[txnID]
	if !ok {
		m.rejectLocked()
		return TxnView{}, ErrTxnNotFound
	}
	if txn.state != TxnOpen {
		m.rejectLocked()
		return TxnView{}, ErrTxnClosed
	}
	if txn.epoch < m.epoch {
		m.rejectLocked()
		return TxnView{}, ErrStaleEpoch
	}

	for _, entryID := range txn.staged {
		entry := m.entries[entryID]
		if entry == nil || entry.State != EntryStaged {
			continue
		}
		entry.State = EntryDurable
		if entry.Seq <= m.checkpoint {
			entry.State = EntryCheckpointed
			m.stats.Checkpointed++
		} else {
			m.stats.Durable++
		}
		m.stats.Staged--
		if entry.Seq > m.head {
			m.head = entry.Seq
		}
		m.insertDurableLocked(entry)
		m.commits = append(m.commits, entry.Seq)
		m.applyEntryLocked(entry)
		m.applied[entry.Seq] = true
	}

	txn.state = TxnCommitted
	txn.closedAt = now
	m.stats.Open--
	m.stats.Committed++
	m.stats.Entries = len(m.entries)
	m.stats.HeadSeq = m.head
	m.bumpLocked()
	return txn.view(txnID), nil
}

// Rollback voids every staged entry of one transaction.
func (m *MetadataJournal) Rollback(txnID string) (TxnView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	txn, ok := m.txns[txnID]
	if !ok {
		m.rejectLocked()
		return TxnView{}, ErrTxnNotFound
	}
	if txn.state != TxnOpen {
		m.rejectLocked()
		return TxnView{}, ErrTxnClosed
	}
	for _, entryID := range txn.staged {
		entry := m.entries[entryID]
		if entry == nil || entry.State != EntryStaged {
			continue
		}
		entry.State = EntryVoided
		m.stats.Staged--
	}
	txn.state = TxnRolledBack
	m.stats.Open--
	m.stats.RolledBack++
	m.stats.Entries = len(m.entries)
	m.bumpLocked()
	return txn.view(txnID), nil
}

// TxnOf returns one transaction.
func (m *MetadataJournal) TxnOf(txnID string) (TxnView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	txn, ok := m.txns[txnID]
	if !ok {
		return TxnView{}, false
	}
	return txn.view(txnID), true
}

// EntriesOf lists the entries of one transaction in record order.
func (m *MetadataJournal) EntriesOf(txnID string) []EntryView {
	m.mu.Lock()
	defer m.mu.Unlock()
	txn, ok := m.txns[txnID]
	if !ok {
		return nil
	}
	entries := make([]EntryView, 0, len(txn.staged))
	for _, entryID := range txn.staged {
		if entry := m.entries[entryID]; entry != nil {
			entries = append(entries, *entry)
		}
	}
	return entries
}

// StagedOf lists the staged entries of one transaction in record order.
func (m *MetadataJournal) StagedOf(txnID string) []EntryView {
	m.mu.Lock()
	defer m.mu.Unlock()
	txn, ok := m.txns[txnID]
	if !ok {
		return nil
	}
	entries := make([]EntryView, 0, len(txn.staged))
	for _, entryID := range txn.staged {
		if entry := m.entries[entryID]; entry != nil && entry.State == EntryStaged {
			entries = append(entries, *entry)
		}
	}
	return entries
}

// PendingEntries reports how many staged entries still wait for a commit.
func (m *MetadataJournal) PendingEntries() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats.Staged
}

// CommittedTxns reports how many transactions reached the committed state.
func (m *MetadataJournal) CommittedTxns() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats.Committed
}

package task

// Open registers one metadata transaction in the open state.
func (m *MetadataJournal) Open(txnID, owner string, now int64) (TxnView, error) {
	return TxnView{}, errNotImplemented
}

// Stage records one metadata change inside an open transaction.
func (m *MetadataJournal) Stage(txnID, key, op string, value int64) (EntryView, error) {
	return EntryView{}, errNotImplemented
}

// Commit turns every staged entry of one transaction into a durable entry.
func (m *MetadataJournal) Commit(txnID string, now int64) (TxnView, error) {
	return TxnView{}, errNotImplemented
}

// Rollback voids every staged entry of one transaction.
func (m *MetadataJournal) Rollback(txnID string) (TxnView, error) {
	return TxnView{}, errNotImplemented
}

// TxnOf returns one transaction.
func (m *MetadataJournal) TxnOf(txnID string) (TxnView, bool) {
	return TxnView{}, false
}

// EntriesOf lists the entries of one transaction in record order.
func (m *MetadataJournal) EntriesOf(txnID string) []EntryView {
	return nil
}

// StagedOf lists the staged entries of one transaction in record order.
func (m *MetadataJournal) StagedOf(txnID string) []EntryView {
	return nil
}

// PendingEntries reports how many staged entries still wait for a commit.
func (m *MetadataJournal) PendingEntries() int {
	return 0
}

// CommittedTxns reports how many transactions reached the committed state.
func (m *MetadataJournal) CommittedTxns() int {
	return 0
}

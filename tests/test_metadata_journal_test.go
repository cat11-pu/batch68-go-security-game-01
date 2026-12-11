package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-infra-metadata-intent-replay"
)

func testJournalLimits() impl.JournalLimits {
	return impl.JournalLimits{
		MaxTxns:        8,
		MaxEntries:     24,
		MaxKeyBytes:    32,
		MaxValue:       1000,
		MaxReplayBatch: 6,
	}
}

func openTestTxn(t *testing.T, j *impl.MetadataJournal, txnID, owner string) impl.TxnView {
	t.Helper()
	view, err := j.Open(txnID, owner, 100)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", txnID, err)
	}
	return view
}

func stageTestEntry(t *testing.T, j *impl.MetadataJournal, txnID, key, op string, value int64) impl.EntryView {
	t.Helper()
	entry, err := j.Stage(txnID, key, op, value)
	if err != nil {
		t.Fatalf("Stage(%q,%q,%q,%d) failed: %v", txnID, key, op, value, err)
	}
	return entry
}

func commitTestTxn(t *testing.T, j *impl.MetadataJournal, txnID string) impl.TxnView {
	t.Helper()
	view, err := j.Commit(txnID, 200)
	if err != nil {
		t.Fatalf("Commit(%q) failed: %v", txnID, err)
	}
	return view
}

func TestApplyLimitsAdoptsJournalBounds(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	next := impl.JournalLimits{
		MaxTxns:        12,
		MaxEntries:     48,
		MaxKeyBytes:    64,
		MaxValue:       5000,
		MaxReplayBatch: 10,
	}
	if err := j.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := j.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	if stats := j.Stats(); stats.Txns != 0 || stats.Entries != 0 || stats.HeadSeq != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	base := testJournalLimits()
	cases := []impl.JournalLimits{
		{MaxTxns: 0, MaxEntries: 8, MaxKeyBytes: 16, MaxValue: 100, MaxReplayBatch: 2},
		{MaxTxns: 4, MaxEntries: 0, MaxKeyBytes: 16, MaxValue: 100, MaxReplayBatch: 2},
		{MaxTxns: 4, MaxEntries: 8, MaxKeyBytes: 0, MaxValue: 100, MaxReplayBatch: 2},
		{MaxTxns: 4, MaxEntries: 8, MaxKeyBytes: 16, MaxValue: 0, MaxReplayBatch: 2},
		{MaxTxns: 4, MaxEntries: 8, MaxKeyBytes: 16, MaxValue: 100, MaxReplayBatch: 0},
	}
	for i, cfg := range cases {
		if err := j.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := j.Limits(); got != base {
		t.Fatalf("Limits() after rejected bounds = %+v, want %+v", got, base)
	}
}

func TestFreshJournalStartsAtFirstEpoch(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	if epoch := j.Epoch(); epoch != 1 {
		t.Fatalf("Epoch() = %d, want 1 for a fresh journal", epoch)
	}
	if head := j.HeadSeq(); head != 0 {
		t.Fatalf("HeadSeq() = %d, want an empty journal", head)
	}
	if count := j.EntryCount(); count != 0 {
		t.Fatalf("EntryCount() = %d, want 0", count)
	}
	if pending := j.PendingEntries(); pending != 0 {
		t.Fatalf("PendingEntries() = %d, want 0", pending)
	}
	if stats := j.Stats(); stats.Txns != 0 || stats.Open != 0 || stats.Batches != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := j.TxnOf("txn-ghost"); ok {
		t.Fatal("TxnOf reports an unknown transaction")
	}
}

func TestOpenRegistersTransaction(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	view := openTestTxn(t, j, "txn-1", "catalog")
	if view.TxnID != "txn-1" || view.Owner != "catalog" || view.State != impl.TxnOpen {
		t.Fatalf("Open = %+v, want an open transaction owned by catalog", view)
	}
	if view.Epoch != 1 || view.OpenedAt != 100 || view.Entries != 0 {
		t.Fatalf("Open = %+v, want epoch 1, opened at 100 and no entries", view)
	}
	stored, ok := j.TxnOf("txn-1")
	if !ok || stored.State != impl.TxnOpen || stored.Owner != "catalog" {
		t.Fatalf("TxnOf = %+v/%v, want the stored open transaction", stored, ok)
	}
	if stats := j.Stats(); stats.Txns != 1 || stats.Open != 1 {
		t.Fatalf("Stats() = %+v, want one open transaction", stats)
	}
}

func TestStageRecordsStagedEntry(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	openTestTxn(t, j, "txn-1", "catalog")
	entry := stageTestEntry(t, j, "txn-1", "/catalog/orders", impl.OpPut, 42)
	if entry.EntryID == "" || entry.TxnID != "txn-1" || entry.Key != "/catalog/orders" {
		t.Fatalf("Stage = %+v, want a tagged entry for /catalog/orders", entry)
	}
	if entry.Op != impl.OpPut || entry.Value != 42 || entry.State != impl.EntryStaged {
		t.Fatalf("Stage = %+v, want a staged put of 42", entry)
	}
	if entry.Seq != 1 || entry.Epoch != 1 {
		t.Fatalf("Stage = %+v, want sequence 1 at epoch 1", entry)
	}
	if entries := j.EntriesOf("txn-1"); len(entries) != 1 {
		t.Fatalf("EntriesOf = %+v, want one entry", entries)
	}
	if staged := j.StagedOf("txn-1"); len(staged) != 1 || staged[0].State != impl.EntryStaged {
		t.Fatalf("StagedOf = %+v, want one staged entry", staged)
	}
	if pending := j.PendingEntries(); pending != 1 {
		t.Fatalf("PendingEntries() = %d, want 1", pending)
	}
	if stats := j.Stats(); stats.Entries != 1 || stats.Staged != 1 || stats.HeadSeq != 0 {
		t.Fatalf("Stats() = %+v, want one staged entry and an unwritten head", stats)
	}
}

func TestCommitMakesValuesDurable(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	openTestTxn(t, j, "txn-1", "catalog")
	stageTestEntry(t, j, "txn-1", "/catalog/orders", impl.OpPut, 40)
	stageTestEntry(t, j, "txn-1", "/catalog/users", impl.OpPut, 7)
	view := commitTestTxn(t, j, "txn-1")
	if view.State != impl.TxnCommitted || view.Entries != 2 || view.ClosedAt != 200 {
		t.Fatalf("Commit = %+v, want a committed transaction with two entries closed at 200", view)
	}
	for key, want := range map[string]int64{"/catalog/orders": 40, "/catalog/users": 7} {
		value, ok := j.ValueOf(key)
		if !ok || value.Value != want || value.Version != 1 || value.Epoch != 1 {
			t.Fatalf("ValueOf(%q) = %+v/%v, want %d at version 1", key, value, ok, want)
		}
	}
	for _, entry := range j.EntriesOf("txn-1") {
		if entry.State != impl.EntryDurable {
			t.Fatalf("entry = %+v, want the durable state", entry)
		}
	}
	if pending := j.PendingEntries(); pending != 0 {
		t.Fatalf("PendingEntries() = %d, want 0 after the commit", pending)
	}
	if committed := j.CommittedTxns(); committed != 1 {
		t.Fatalf("CommittedTxns() = %d, want 1", committed)
	}
	if head := j.HeadSeq(); head != 2 {
		t.Fatalf("HeadSeq() = %d, want 2", head)
	}
	if stats := j.Stats(); stats.Durable != 2 || stats.Committed != 1 || stats.HeadSeq != 2 {
		t.Fatalf("Stats() = %+v, want two durable entries at head 2", stats)
	}
}

func TestRollbackVoidsStagedEntries(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	openTestTxn(t, j, "txn-1", "catalog")
	stageTestEntry(t, j, "txn-1", "/catalog/orders", impl.OpPut, 11)
	stageTestEntry(t, j, "txn-1", "/catalog/orders", impl.OpDelete, 0)
	view, err := j.Rollback("txn-1")
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if view.State != impl.TxnRolledBack {
		t.Fatalf("Rollback = %+v, want the rolled-back state", view)
	}
	for _, entry := range j.EntriesOf("txn-1") {
		if entry.State != impl.EntryVoided {
			t.Fatalf("entry = %+v, want the voided state", entry)
		}
	}
	if staged := j.StagedOf("txn-1"); len(staged) != 0 {
		t.Fatalf("StagedOf = %+v, want no staged entry after the rollback", staged)
	}
	if pending := j.PendingEntries(); pending != 0 {
		t.Fatalf("PendingEntries() = %d, want 0", pending)
	}
	if rolled := j.RolledBackTxns(); rolled != 1 {
		t.Fatalf("RolledBackTxns() = %d, want 1", rolled)
	}
	if _, ok := j.ValueOf("/catalog/orders"); ok {
		t.Fatal("ValueOf reports a value for a rolled-back transaction")
	}
	if head := j.HeadSeq(); head != 0 {
		t.Fatalf("HeadSeq() = %d, want an unwritten head after the rollback", head)
	}
}

func TestStageRejectsStaleEpoch(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	openTestTxn(t, j, "txn-1", "catalog")
	next, err := j.AdvanceEpoch(2)
	if err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	if next != 2 || j.Epoch() != 2 {
		t.Fatalf("epoch = %d, want 2 after the advance", next)
	}
	if _, err := j.Stage("txn-1", "/catalog/orders", impl.OpPut, 1); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("stage from a stale transaction error = %v, want ErrStaleEpoch", err)
	}
	if _, err := j.Commit("txn-1", 300); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("commit from a stale transaction error = %v, want ErrStaleEpoch", err)
	}
	openTestTxn(t, j, "txn-2", "catalog")
	if _, err := j.Stage("txn-2", "/catalog/users", impl.OpPut, 3); err != nil {
		t.Fatalf("stage at the current epoch failed: %v", err)
	}
}

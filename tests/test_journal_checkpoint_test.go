package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-metadata-intent-replay"
)

func TestCommitRejectsClosedTransaction(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	openTestTxn(t, j, "txn-1", "catalog")
	stageTestEntry(t, j, "txn-1", "/catalog/orders", impl.OpPut, 10)
	commitTestTxn(t, j, "txn-1")
	if _, err := j.Commit("txn-1", 300); !errors.Is(err, impl.ErrTxnClosed) {
		t.Fatalf("second commit error = %v, want ErrTxnClosed", err)
	}
	if _, err := j.Rollback("txn-1"); !errors.Is(err, impl.ErrTxnClosed) {
		t.Fatalf("rollback of a committed transaction error = %v, want ErrTxnClosed", err)
	}
	value, ok := j.ValueOf("/catalog/orders")
	if !ok || value.Value != 10 || value.Version != 1 {
		t.Fatalf("ValueOf = %+v/%v, want the single application at version 1", value, ok)
	}
	if committed := j.CommittedTxns(); committed != 1 {
		t.Fatalf("CommittedTxns() = %d, want 1", committed)
	}
}

func TestCheckpointRejectsPastHead(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	openTestTxn(t, j, "txn-1", "catalog")
	stageTestEntry(t, j, "txn-1", "/catalog/orders", impl.OpPut, 10)
	commitTestTxn(t, j, "txn-1")
	if _, err := j.Checkpoint(2); !errors.Is(err, impl.ErrCheckpointBeyondHead) {
		t.Fatalf("checkpoint past the head error = %v, want ErrCheckpointBeyondHead", err)
	}
	position, err := j.Checkpoint(1)
	if err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}
	if position != 1 {
		t.Fatalf("Checkpoint = %d, want 1", position)
	}
	if _, err := j.Checkpoint(0); !errors.Is(err, impl.ErrCheckpointRewind) {
		t.Fatalf("checkpoint rewind error = %v, want ErrCheckpointRewind", err)
	}
	if count := j.EntryCount(); count != 1 {
		t.Fatalf("EntryCount() = %d, want the checkpointed entry still tracked", count)
	}
}

func TestReplayBatchRejectsOutOfRangeLimit(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	openTestTxn(t, j, "txn-1", "catalog")
	stageTestEntry(t, j, "txn-1", "/catalog/orders", impl.OpPut, 10)
	commitTestTxn(t, j, "txn-1")
	for _, limit := range []int{0, -1} {
		if _, err := j.ReplayFrom(0, limit); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ReplayFrom(0,%d) error = %v, want ErrInvalidArgument", limit, err)
		}
	}
	if _, err := j.ReplayFrom(0, 7); !errors.Is(err, impl.ErrBatchTooLarge) {
		t.Fatalf("ReplayFrom(0,7) error = %v, want ErrBatchTooLarge", err)
	}
	if stats := j.Stats(); stats.Batches != 0 || stats.Replayed != 0 {
		t.Fatalf("Stats() = %+v, want no replay batch after the rejected limits", stats)
	}
}

func TestEntryQuotaEnforced(t *testing.T) {
	cfg := testJournalLimits()
	cfg.MaxEntries = 2
	j := impl.NewMetadataJournal(cfg)
	openTestTxn(t, j, "txn-1", "catalog")
	stageTestEntry(t, j, "txn-1", "/catalog/a", impl.OpPut, 1)
	stageTestEntry(t, j, "txn-1", "/catalog/b", impl.OpPut, 2)
	if _, err := j.Stage("txn-1", "/catalog/c", impl.OpPut, 3); !errors.Is(err, impl.ErrEntryCap) {
		t.Fatalf("stage over the entry quota error = %v, want ErrEntryCap", err)
	}
	if count := j.EntryCount(); count != 2 {
		t.Fatalf("EntryCount() = %d, want 2 after the rejected entry", count)
	}
	if pending := j.PendingEntries(); pending != 2 {
		t.Fatalf("PendingEntries() = %d, want 2", pending)
	}
}

func TestValueRangeEnforced(t *testing.T) {
	cfg := testJournalLimits()
	cfg.MaxValue = 100
	j := impl.NewMetadataJournal(cfg)
	openTestTxn(t, j, "txn-1", "catalog")
	if _, err := j.Stage("txn-1", "/catalog/a", impl.OpPut, 5000); !errors.Is(err, impl.ErrValueRange) {
		t.Fatalf("stage over the value range error = %v, want ErrValueRange", err)
	}
	if _, err := j.Stage("txn-1", "/catalog/a", impl.OpPut, -5000); !errors.Is(err, impl.ErrValueRange) {
		t.Fatalf("stage under the value range error = %v, want ErrValueRange", err)
	}
	if count := j.EntryCount(); count != 0 {
		t.Fatalf("EntryCount() = %d, want 0 after the rejected values", count)
	}
	if pending := j.PendingEntries(); pending != 0 {
		t.Fatalf("PendingEntries() = %d, want 0", pending)
	}
}

func TestExportLoadKeepsCheckpointAndPending(t *testing.T) {
	j := impl.NewMetadataJournal(testJournalLimits())
	openTestTxn(t, j, "txn-1", "catalog")
	stageTestEntry(t, j, "txn-1", "/catalog/orders", impl.OpPut, 10)
	stageTestEntry(t, j, "txn-1", "/catalog/users", impl.OpPut, 20)
	commitTestTxn(t, j, "txn-1")
	if position, err := j.Checkpoint(1); err != nil || position != 1 {
		t.Fatalf("Checkpoint = %d/%v, want 1 after committing two entries", position, err)
	}
	openTestTxn(t, j, "txn-2", "catalog")
	stageTestEntry(t, j, "txn-2", "/catalog/orders", impl.OpPut, 30)
	data, err := j.ExportJournal()
	if err != nil {
		t.Fatalf("ExportJournal failed: %v", err)
	}
	loaded := impl.NewMetadataJournal(testJournalLimits())
	if err := loaded.LoadJournal(data); err != nil {
		t.Fatalf("LoadJournal failed: %v", err)
	}
	if epoch := loaded.Epoch(); epoch != 1 {
		t.Fatalf("restored Epoch() = %d, want 1", epoch)
	}
	if head := loaded.HeadSeq(); head != 2 {
		t.Fatalf("restored HeadSeq() = %d, want 2", head)
	}
	value, ok := loaded.ValueOf("/catalog/orders")
	if !ok || value.Value != 10 || value.Version != 1 {
		t.Fatalf("restored ValueOf = %+v/%v, want the checkpointed value at version 1", value, ok)
	}
	if pending := loaded.PendingEntries(); pending != 1 {
		t.Fatalf("restored PendingEntries() = %d, want the staged entry", pending)
	}
	if _, err := loaded.Checkpoint(0); !errors.Is(err, impl.ErrCheckpointRewind) {
		t.Fatalf("restored checkpoint error = %v, want ErrCheckpointRewind", err)
	}
	batch, err := loaded.ReplayFrom(0, 6)
	if err != nil {
		t.Fatalf("ReplayFrom failed: %v", err)
	}
	if batch.State != impl.BatchReplayed || batch.Replayed != 1 || batch.Skipped != 1 {
		t.Fatalf("batch = %+v, want one durable entry replayed and one checkpointed entry skipped", batch)
	}
	if _, err := loaded.Commit("txn-2", 400); err != nil {
		t.Fatalf("commit after load failed: %v", err)
	}
	final, ok := loaded.ValueOf("/catalog/orders")
	if !ok || final.Value != 30 || final.Version != 2 {
		t.Fatalf("value after the pending commit = %+v/%v, want 30 at version 2", final, ok)
	}
	if err := loaded.LoadJournal(nil); !errors.Is(err, impl.ErrBadArchive) {
		t.Fatalf("nil archive error = %v, want ErrBadArchive", err)
	}
	if err := loaded.LoadJournal([]byte("{not-a-journal")); !errors.Is(err, impl.ErrBadArchive) {
		t.Fatalf("malformed archive error = %v, want ErrBadArchive", err)
	}
	if count := loaded.EntryCount(); count != 3 {
		t.Fatalf("EntryCount() after malformed archives = %d, want 3", count)
	}
}

func TestConcurrentDifferentTxnsCommit(t *testing.T) {
	cfg := testJournalLimits()
	cfg.MaxTxns = 16
	j := impl.NewMetadataJournal(cfg)
	const workers = 8
	for i := 0; i < workers; i++ {
		openTestTxn(t, j, fmt.Sprintf("txn-%02d", i), "catalog")
		stageTestEntry(t, j, fmt.Sprintf("txn-%02d", i), fmt.Sprintf("/catalog/%02d", i), impl.OpPut, int64(10+i))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = j.Commit(fmt.Sprintf("txn-%02d", i), 500)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent commit %d failed: %v", i, err)
		}
	}
	if committed := j.CommittedTxns(); committed != workers {
		t.Fatalf("CommittedTxns() = %d, want %d", committed, workers)
	}
	for i := 0; i < workers; i++ {
		value, ok := j.ValueOf(fmt.Sprintf("/catalog/%02d", i))
		if !ok || value.Value != int64(10+i) || value.Version != 1 {
			t.Fatalf("value %d = %+v/%v, want the single commit at version 1", i, value, ok)
		}
	}
}

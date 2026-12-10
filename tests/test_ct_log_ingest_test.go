package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-ct-log-ingest"
)

func ctConfig(maxEntries, maxPerShard, compactBatch int) impl.Config {
	return impl.Config{
		MaxEntries:   maxEntries,
		MaxPerShard:  maxPerShard,
		CompactBatch: compactBatch,
	}
}

func ctLogID(i int) string {
	return fmt.Sprintf("log-%02d", i)
}

func ctEntryID(i int) string {
	return fmt.Sprintf("entry-%03d", i)
}

func mustIngestEntry(t *testing.T, store *impl.CTLogIngest, logID, entryID string, shard uint64, at int64) impl.EntryRecord {
	t.Helper()
	record, err := store.Ingest(logID, entryID, shard, at)
	if err != nil {
		t.Fatalf("Ingest(%q, %q, %d, %d) failed: %v", logID, entryID, shard, at, err)
	}
	return record
}

func mustConfirmShard(t *testing.T, store *impl.CTLogIngest, logID string, shard uint64, upto uint64, at int64) impl.ConfirmResult {
	t.Helper()
	result, err := store.ConfirmShard(logID, shard, upto, at)
	if err != nil {
		t.Fatalf("ConfirmShard(%q, %d, %d, %d) failed: %v", logID, shard, upto, at, err)
	}
	return result
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	store := impl.NewCTLogIngest(impl.Config{})
	want := impl.Config{MaxEntries: 500000, MaxPerShard: 256, CompactBatch: 4096}
	if got := store.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if store.EntryCount() != 0 || store.ShardCount() != 0 || store.LogCount() != 0 || store.Sequence() != 0 {
		t.Fatalf("fresh store reports entries %d, shards %d, logs %d, sequence %d; want all zero",
			store.EntryCount(), store.ShardCount(), store.LogCount(), store.Sequence())
	}
	if store.ConfirmedTotal() != 0 || store.PendingTotal() != 0 {
		t.Fatalf("fresh store reports confirmed %d and pending %d; want both zero", store.ConfirmedTotal(), store.PendingTotal())
	}
	if err := store.Configure(ctConfig(64, 4, 8)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(64, 4, 8))
	if err := store.Configure(ctConfig(0, 4, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero store ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := store.Configure(ctConfig(2000001, 4, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized store ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := store.Configure(ctConfig(64, 0, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero shard ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := store.Configure(ctConfig(64, 4097, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized shard ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := store.Configure(ctConfig(64, 65, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(shard ceiling above store ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := store.Configure(ctConfig(64, 4, 0)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero compact batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowEntries(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(16, 4, 4))
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 1, 1)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(2), 1, 2)
	mustIngestEntry(t, store, ctLogID(2), ctEntryID(3), 1, 3)
	if err := store.Configure(ctConfig(2, 4, 4)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below entries) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestIngestAssignsSequenceAndIndexesShard(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(64, 4, 8))

	record := mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 1, 100)
	wantRecord := impl.EntryRecord{
		Log:        ctLogID(1),
		ID:         ctEntryID(1),
		Shard:      1,
		Sequence:   1,
		Confirmed:  false,
		IngestedAt: 100,
	}
	if record != wantRecord {
		t.Fatalf("Ingest() = %+v, want %+v", record, wantRecord)
	}
	second := mustIngestEntry(t, store, ctLogID(1), ctEntryID(2), 2, 101)
	if second.Sequence != 2 || second.Shard != 2 {
		t.Fatalf("second ingest = %+v, want sequence 2 on shard 2", second)
	}
	if store.EntryCount() != 2 || store.ShardCount() != 2 || store.LogCount() != 1 || store.Sequence() != 2 {
		t.Fatalf("gauges = entries %d, shards %d, logs %d, sequence %d; want 2, 2, 1, 2",
			store.EntryCount(), store.ShardCount(), store.LogCount(), store.Sequence())
	}

	entry, ok := store.Entry(ctLogID(1), ctEntryID(1))
	if !ok || entry != record {
		t.Fatalf("Entry() = %+v/%v, want the accepted record", entry, ok)
	}
	shard, ok := store.ShardReport(ctLogID(1), 1)
	if !ok {
		t.Fatalf("ShardReport(shard 1) not found")
	}
	wantShard := impl.ShardRecord{
		Log:     ctLogID(1),
		Shard:   1,
		Entries: 1,
		Pending: 1,
	}
	if shard != wantShard {
		t.Fatalf("ShardReport() = %+v, want %+v", shard, wantShard)
	}
	summary, err := store.LogReport(ctLogID(1))
	if err != nil {
		t.Fatalf("LogReport() failed: %v", err)
	}
	wantSummary := impl.LogSummary{Log: ctLogID(1), Shards: 2, Entries: 2, Pending: 2}
	if summary != wantSummary {
		t.Fatalf("LogReport() = %+v, want %+v", summary, wantSummary)
	}
	recent, err := store.RecentEntries(1)
	if err != nil || len(recent) != 1 || recent[0].ID != ctEntryID(2) {
		t.Fatalf("RecentEntries(1) = %+v/%v, want only %q", recent, err, ctEntryID(2))
	}
	stats := store.Stats()
	if stats.Ingested != 2 || stats.Entries != 2 || stats.Pending != 2 || stats.Shards != 2 || stats.Logs != 1 || stats.Capacity != 64 {
		t.Fatalf("Stats() = %+v, want two ingested entries with capacity 64", stats)
	}
}

func TestConfirmShardAdvancesWatermarkOnce(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(64, 8, 8))
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 1, 10)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(2), 1, 11)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(3), 1, 12)

	result := mustConfirmShard(t, store, ctLogID(1), 1, 2, 20)
	want := impl.ConfirmResult{
		Log:         ctLogID(1),
		Shard:       1,
		Confirmed:   2,
		Watermark:   2,
		Remaining:   1,
		ConfirmedAt: 20,
	}
	if result != want {
		t.Fatalf("ConfirmShard() = %+v, want %+v", result, want)
	}
	shard, ok := store.ShardReport(ctLogID(1), 1)
	if !ok || shard.Watermark != 2 || shard.Pending != 1 || shard.Confirmed != 2 || shard.LastConfirmedAt != 20 {
		t.Fatalf("ShardReport() = %+v/%v, want watermark 2 with two confirmed and one pending", shard, ok)
	}
	first, _ := store.Entry(ctLogID(1), ctEntryID(1))
	third, _ := store.Entry(ctLogID(1), ctEntryID(3))
	if !first.Confirmed || first.ConfirmedAt != 20 || third.Confirmed || third.ConfirmedAt != 0 {
		t.Fatalf("entries = %+v and %+v, want the first confirmed at 20 and the third pending", first, third)
	}
	if store.ConfirmedTotal() != 2 || store.PendingTotal() != 1 {
		t.Fatalf("totals = confirmed %d, pending %d; want 2 and 1", store.ConfirmedTotal(), store.PendingTotal())
	}

	repeated := mustConfirmShard(t, store, ctLogID(1), 1, 2, 21)
	if repeated.Confirmed != 0 || repeated.Watermark != 2 || repeated.Remaining != 1 || repeated.ConfirmedAt != 20 {
		t.Fatalf("ConfirmShard(same bound) = %+v, want a no-op that keeps the watermark time", repeated)
	}
	last := mustConfirmShard(t, store, ctLogID(1), 1, 3, 22)
	if last.Confirmed != 1 || last.Watermark != 3 || last.Remaining != 0 {
		t.Fatalf("ConfirmShard(higher bound) = %+v, want one confirmed and no pending", last)
	}
	if store.ConfirmedTotal() != 3 || store.PendingTotal() != 0 {
		t.Fatalf("totals = confirmed %d, pending %d; want 3 and 0", store.ConfirmedTotal(), store.PendingTotal())
	}
	stats := store.Stats()
	if stats.Confirmed != 3 || stats.ConfirmedEntries != 3 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want three confirmations with three confirmed entries", stats)
	}
}

func TestSealShardBlocksFurtherIngest(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(64, 8, 8))
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 1, 1)

	sealed, err := store.SealShard(ctLogID(1), 1, 20)
	if err != nil {
		t.Fatalf("SealShard() failed: %v", err)
	}
	if !sealed.Sealed || sealed.SealedAt != 20 || sealed.Entries != 1 {
		t.Fatalf("SealShard() = %+v, want one sealed entry at 20", sealed)
	}
	again, err := store.SealShard(ctLogID(1), 1, 30)
	if err != nil || again != sealed {
		t.Fatalf("SealShard(already sealed) = %+v/%v, want the same record", again, err)
	}
	if _, err := store.Ingest(ctLogID(1), ctEntryID(2), 1, 31); !errors.Is(err, impl.ErrShardSealed) {
		t.Fatalf("Ingest(sealed shard) = %v, want %v", err, impl.ErrShardSealed)
	}
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(3), 2, 32)

	confirmed := mustConfirmShard(t, store, ctLogID(1), 1, 1, 33)
	if confirmed.Confirmed != 1 || confirmed.Watermark != 1 {
		t.Fatalf("ConfirmShard(sealed shard) = %+v, want the sealed shard still confirmable", confirmed)
	}
	stats := store.Stats()
	if stats.Sealed != 1 || stats.Ingested != 2 || stats.Confirmed != 1 {
		t.Fatalf("Stats() = %+v, want one seal, two ingests and one confirmation", stats)
	}
}

func TestDiscardPendingEntryFreesSlot(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(64, 8, 8))
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 1, 1)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(2), 1, 2)

	if err := store.DiscardEntry(ctLogID(1), ctEntryID(1)); err != nil {
		t.Fatalf("DiscardEntry(pending) failed: %v", err)
	}
	if _, ok := store.Entry(ctLogID(1), ctEntryID(1)); ok {
		t.Fatalf("Entry(discarded) still known")
	}
	shard, ok := store.ShardReport(ctLogID(1), 1)
	if !ok || shard.Entries != 1 || shard.Pending != 1 {
		t.Fatalf("ShardReport() = %+v/%v, want one pending entry left", shard, ok)
	}
	if err := store.DiscardEntry(ctLogID(1), ctEntryID(1)); !errors.Is(err, impl.ErrEntryUnknown) {
		t.Fatalf("DiscardEntry(already discarded) = %v, want %v", err, impl.ErrEntryUnknown)
	}

	reaccepted := mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 1, 3)
	if reaccepted.Sequence != 3 {
		t.Fatalf("re-accepted sequence = %d, want 3", reaccepted.Sequence)
	}
	mustConfirmShard(t, store, ctLogID(1), 1, 3, 4)
	if err := store.DiscardEntry(ctLogID(1), ctEntryID(1)); !errors.Is(err, impl.ErrEntryConfirmed) {
		t.Fatalf("DiscardEntry(confirmed) = %v, want %v", err, impl.ErrEntryConfirmed)
	}
	if stats := store.Stats(); stats.Discarded != 1 || stats.Ingested != 3 || stats.Entries != 2 {
		t.Fatalf("Stats() = %+v, want one discard among three ingests", stats)
	}
}

func TestShardAndLogReports(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(64, 8, 8))
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 2, 10)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(2), 1, 11)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(3), 1, 12)
	mustIngestEntry(t, store, ctLogID(2), ctEntryID(4), 7, 13)

	shards, err := store.ShardsOfLog(ctLogID(1))
	if err != nil {
		t.Fatalf("ShardsOfLog() failed: %v", err)
	}
	if len(shards) != 2 || shards[0].Shard != 1 || shards[1].Shard != 2 {
		t.Fatalf("ShardsOfLog() = %+v, want shards 1 and 2 ascending", shards)
	}
	if shards[0].Entries != 2 || shards[1].Entries != 1 {
		t.Fatalf("ShardsOfLog() = %+v, want two entries on shard 1 and one on shard 2", shards)
	}
	summary, err := store.LogReport(ctLogID(1))
	if err != nil {
		t.Fatalf("LogReport() failed: %v", err)
	}
	wantSummary := impl.LogSummary{Log: ctLogID(1), Shards: 2, Entries: 3, Pending: 3}
	if summary != wantSummary {
		t.Fatalf("LogReport() = %+v, want %+v", summary, wantSummary)
	}
	pending, err := store.PendingEntries(10)
	if err != nil || len(pending) != 4 {
		t.Fatalf("PendingEntries() = %+v/%v, want four pending entries", pending, err)
	}
	if pending[0].ID != ctEntryID(1) || pending[3].ID != ctEntryID(4) {
		t.Fatalf("PendingEntries() = %+v, want the oldest ingest first", pending)
	}
	recent, err := store.RecentEntries(10)
	if err != nil || len(recent) != 4 || recent[0].ID != ctEntryID(4) || recent[3].ID != ctEntryID(1) {
		t.Fatalf("RecentEntries() = %+v/%v, want the newest ingest first", recent, err)
	}
	if empty, err := store.RecentEntries(0); err != nil || len(empty) != 0 {
		t.Fatalf("RecentEntries(0) = %+v/%v, want an empty list", empty, err)
	}
}

func TestIngestRejectsInvalidInput(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(64, 8, 8))
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 1, 1)

	if _, err := store.Ingest("", ctEntryID(2), 1, 2); !errors.Is(err, impl.ErrInvalidLog) {
		t.Fatalf("Ingest(empty log) = %v, want %v", err, impl.ErrInvalidLog)
	}
	if _, err := store.Ingest(strings.Repeat("l", impl.MaxLogIDBytes+1), ctEntryID(2), 1, 2); !errors.Is(err, impl.ErrInvalidLog) {
		t.Fatalf("Ingest(oversized log) = %v, want %v", err, impl.ErrInvalidLog)
	}
	if _, err := store.Ingest("bad log", ctEntryID(2), 1, 2); !errors.Is(err, impl.ErrInvalidLog) {
		t.Fatalf("Ingest(whitespace log) = %v, want %v", err, impl.ErrInvalidLog)
	}
	if _, err := store.Ingest(ctLogID(1), "", 1, 2); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("Ingest(empty entry) = %v, want %v", err, impl.ErrInvalidEntry)
	}
	if _, err := store.Ingest(ctLogID(1), strings.Repeat("e", impl.MaxEntryIDBytes+1), 1, 2); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("Ingest(oversized entry) = %v, want %v", err, impl.ErrInvalidEntry)
	}
	if _, err := store.Ingest(ctLogID(1), "bad entry", 1, 2); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("Ingest(whitespace entry) = %v, want %v", err, impl.ErrInvalidEntry)
	}
	if _, err := store.Ingest(ctLogID(1), ctEntryID(2), 0, 2); !errors.Is(err, impl.ErrInvalidShard) {
		t.Fatalf("Ingest(zero shard) = %v, want %v", err, impl.ErrInvalidShard)
	}
	if _, err := store.Ingest(ctLogID(1), ctEntryID(2), uint64(impl.MaxShard)+1, 2); !errors.Is(err, impl.ErrInvalidShard) {
		t.Fatalf("Ingest(oversized shard) = %v, want %v", err, impl.ErrInvalidShard)
	}
	if _, err := store.Ingest(ctLogID(1), ctEntryID(1), 1, 2); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("Ingest(duplicate) = %v, want %v", err, impl.ErrEntryExists)
	}
	stats := store.Stats()
	if stats.Invalid != 8 || stats.Ingested != 1 || stats.Entries != 1 {
		t.Fatalf("Stats() = %+v, want eight structural rejections and one entry", stats)
	}
}

func TestConfirmShardRejectsInvalidBound(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(64, 8, 8))
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 1, 1)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(2), 1, 2)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(3), 1, 3)
	mustConfirmShard(t, store, ctLogID(1), 1, 2, 10)

	if _, err := store.ConfirmShard(ctLogID(1), 1, 1, 11); !errors.Is(err, impl.ErrWatermarkRegression) {
		t.Fatalf("ConfirmShard(below watermark) = %v, want %v", err, impl.ErrWatermarkRegression)
	}
	if _, err := store.ConfirmShard(ctLogID(1), 1, 0, 11); !errors.Is(err, impl.ErrInvalidUpto) {
		t.Fatalf("ConfirmShard(zero bound) = %v, want %v", err, impl.ErrInvalidUpto)
	}
	if _, err := store.ConfirmShard(ctLogID(1), 1, 4, 11); !errors.Is(err, impl.ErrUptoAhead) {
		t.Fatalf("ConfirmShard(ahead of sequence) = %v, want %v", err, impl.ErrUptoAhead)
	}
	if _, err := store.ConfirmShard(ctLogID(1), 2, 2, 11); !errors.Is(err, impl.ErrShardUnknown) {
		t.Fatalf("ConfirmShard(unknown shard) = %v, want %v", err, impl.ErrShardUnknown)
	}
	if _, err := store.ConfirmShard(ctLogID(1), 0, 2, 11); !errors.Is(err, impl.ErrInvalidShard) {
		t.Fatalf("ConfirmShard(zero shard) = %v, want %v", err, impl.ErrInvalidShard)
	}
	shard, ok := store.ShardReport(ctLogID(1), 1)
	if !ok || shard.Watermark != 2 || shard.Confirmed != 2 || shard.Pending != 1 {
		t.Fatalf("ShardReport() = %+v/%v, want the failed bounds to leave the watermark at 2", shard, ok)
	}
}

func TestUnknownLogAndShardOperationsRejected(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(64, 8, 8))
	if _, ok := store.Entry(ctLogID(9), ctEntryID(9)); ok {
		t.Fatalf("Entry(unknown) is known")
	}
	if _, ok := store.ShardReport(ctLogID(9), 1); ok {
		t.Fatalf("ShardReport(unknown) is known")
	}
	if err := store.DiscardEntry(ctLogID(9), ctEntryID(9)); !errors.Is(err, impl.ErrEntryUnknown) {
		t.Fatalf("DiscardEntry(unknown) = %v, want %v", err, impl.ErrEntryUnknown)
	}
	if _, err := store.ShardsOfLog(ctLogID(9)); !errors.Is(err, impl.ErrLogUnknown) {
		t.Fatalf("ShardsOfLog(unknown) = %v, want %v", err, impl.ErrLogUnknown)
	}
	if _, err := store.LogReport(ctLogID(9)); !errors.Is(err, impl.ErrLogUnknown) {
		t.Fatalf("LogReport(unknown) = %v, want %v", err, impl.ErrLogUnknown)
	}
	if _, err := store.SealShard(ctLogID(9), 1, 1); !errors.Is(err, impl.ErrShardUnknown) {
		t.Fatalf("SealShard(unknown) = %v, want %v", err, impl.ErrShardUnknown)
	}
	if _, err := store.ConfirmShard(ctLogID(9), 1, 1, 1); !errors.Is(err, impl.ErrShardUnknown) {
		t.Fatalf("ConfirmShard(unknown) = %v, want %v", err, impl.ErrShardUnknown)
	}
}

func TestGlobalEntryCeilingRequiresCompaction(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(4, 4, 2))
	for i := 1; i <= 4; i++ {
		mustIngestEntry(t, store, ctLogID(1), ctEntryID(i), 1, int64(i))
	}
	if _, err := store.Ingest(ctLogID(1), ctEntryID(5), 1, 5); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("Ingest(full store) = %v, want %v", err, impl.ErrEntryBudget)
	}
	if result, err := store.Compact(); err != nil || result.Freed != 0 || result.Entries != 4 {
		t.Fatalf("Compact(no confirmed) = %+v/%v, want nothing freed", result, err)
	}
	mustConfirmShard(t, store, ctLogID(1), 1, 2, 10)
	result, err := store.Compact()
	if err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	if result.Freed != 2 || result.Remaining != 0 || result.Entries != 2 {
		t.Fatalf("Compact() = %+v, want two freed and two retained", result)
	}
	if _, ok := store.Entry(ctLogID(1), ctEntryID(1)); ok {
		t.Fatalf("Entry(compacted) still known")
	}
	fifth := mustIngestEntry(t, store, ctLogID(1), ctEntryID(5), 1, 11)
	if fifth.Sequence != 5 {
		t.Fatalf("ingest after compact sequence = %d, want 5", fifth.Sequence)
	}
	if stats := store.Stats(); stats.Compacted != 2 || stats.Entries != 3 || stats.ConfirmedEntries != 0 {
		t.Fatalf("Stats() = %+v, want two compacted and three retained entries", stats)
	}
}

func TestPerShardCeilingRejectsIngest(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(8, 2, 2))
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 1, 1)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(2), 1, 2)
	if _, err := store.Ingest(ctLogID(1), ctEntryID(3), 1, 3); !errors.Is(err, impl.ErrShardFull) {
		t.Fatalf("Ingest(full shard) = %v, want %v", err, impl.ErrShardFull)
	}
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(4), 2, 4)
	shard, ok := store.ShardReport(ctLogID(1), 1)
	if !ok || shard.Entries != 2 || shard.Pending != 2 {
		t.Fatalf("ShardReport() = %+v/%v, want the rejected entry not counted", shard, ok)
	}
	mustConfirmShard(t, store, ctLogID(1), 1, 2, 5)
	if _, err := store.Compact(); err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	freed := mustIngestEntry(t, store, ctLogID(1), ctEntryID(3), 1, 6)
	if freed.Sequence != 5 {
		t.Fatalf("ingest after shard compaction sequence = %d, want 5", freed.Sequence)
	}
}

func TestSnapshotRestorePreservesEntriesAndShards(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(16, 4, 4))
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(1), 1, 1)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(2), 1, 2)
	mustIngestEntry(t, store, ctLogID(1), ctEntryID(3), 2, 3)
	mustIngestEntry(t, store, ctLogID(2), ctEntryID(4), 1, 4)
	mustConfirmShard(t, store, ctLogID(1), 1, 2, 20)
	if _, err := store.SealShard(ctLogID(1), 2, 21); err != nil {
		t.Fatalf("SealShard() failed: %v", err)
	}

	snapshot, err := store.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	if _, err := store.Ingest(ctLogID(2), ctEntryID(5), 1, 22); err != nil {
		t.Fatalf("Ingest() after snapshot failed: %v", err)
	}
	if err := store.DiscardEntry(ctLogID(1), ctEntryID(3)); err != nil {
		t.Fatalf("DiscardEntry() after snapshot failed: %v", err)
	}

	if err := store.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if store.EntryCount() != 4 || store.ShardCount() != 3 || store.LogCount() != 2 || store.Sequence() != 4 {
		t.Fatalf("gauges after restore = entries %d, shards %d, logs %d, sequence %d; want 4, 3, 2, 4",
			store.EntryCount(), store.ShardCount(), store.LogCount(), store.Sequence())
	}
	if store.ConfirmedTotal() != 2 || store.PendingTotal() != 2 {
		t.Fatalf("totals after restore = confirmed %d, pending %d; want 2 and 2", store.ConfirmedTotal(), store.PendingTotal())
	}
	first, ok := store.Entry(ctLogID(1), ctEntryID(1))
	if !ok || !first.Confirmed || first.ConfirmedAt != 20 {
		t.Fatalf("restored entry = %+v/%v, want confirmed at 20", first, ok)
	}
	second, ok := store.ShardReport(ctLogID(1), 2)
	if !ok || !second.Sealed || second.SealedAt != 21 || second.Pending != 1 {
		t.Fatalf("restored shard = %+v/%v, want the sealed pending shard", second, ok)
	}
	neverConfirmed := mustConfirmShard(t, store, ctLogID(1), 1, 2, 30)
	if neverConfirmed.Confirmed != 0 || neverConfirmed.Watermark != 2 {
		t.Fatalf("ConfirmShard(after restore) = %+v, want a no-op on the restored watermark", neverConfirmed)
	}
	if _, err := store.Ingest(ctLogID(1), ctEntryID(6), 2, 31); !errors.Is(err, impl.ErrShardSealed) {
		t.Fatalf("Ingest(restored sealed shard) = %v, want %v", err, impl.ErrShardSealed)
	}
	compacted, err := store.Compact()
	if err != nil {
		t.Fatalf("Compact(after restore) failed: %v", err)
	}
	if compacted.Freed != 2 || compacted.Entries != 2 {
		t.Fatalf("Compact(after restore) = %+v, want two freed and two retained", compacted)
	}
	stats := store.Stats()
	if stats.Ingested != 4 || stats.Confirmed != 2 || stats.Sealed != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() = %+v, want the restored counters continued by one restore", stats)
	}

	if err := store.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if store.EntryCount() != 2 || store.ShardCount() != 3 {
		t.Fatalf("gauges after broken restore = entries %d, shards %d; want 2 and 3", store.EntryCount(), store.ShardCount())
	}
}

func TestConcurrentDistinctShardsConfirmOnce(t *testing.T) {
	store := impl.NewCTLogIngest(ctConfig(64, 8, 8))

	const workers = 24
	for i := 0; i < workers; i++ {
		mustIngestEntry(t, store, ctLogID(1), ctEntryID(i+1), uint64(i+1), int64(i+1))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			result, err := store.ConfirmShard(ctLogID(1), uint64(i+1), uint64(i+1), 100)
			if err != nil {
				errs <- fmt.Errorf("ConfirmShard(%d): %w", i+1, err)
				return
			}
			if result.Confirmed != 1 || result.Watermark != uint64(i+1) {
				errs <- fmt.Errorf("ConfirmShard(%d) = %+v, want one confirmation", i+1, result)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent confirmations failed: %v", failed, <-errs)
	}

	if store.ConfirmedTotal() != workers || store.PendingTotal() != 0 {
		t.Fatalf("totals = confirmed %d, pending %d; want %d confirmed and none pending",
			store.ConfirmedTotal(), store.PendingTotal(), workers)
	}
	stats := store.Stats()
	if stats.Confirmed != workers || stats.ConfirmedEntries != workers || stats.Ingested != workers {
		t.Fatalf("Stats() = %+v, want %d ingests and confirmations", stats, workers)
	}
	for i := 0; i < workers; i++ {
		shard, ok := store.ShardReport(ctLogID(1), uint64(i+1))
		if !ok || shard.Confirmed != 1 || shard.Watermark != uint64(i+1) {
			t.Fatalf("ShardReport(%d) = %+v/%v, want one confirmed at the matching watermark", i+1, shard, ok)
		}
	}
}

package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-audit-retention-window"
)

func retentionConfig(maxShards, maxEvents, maxPerShard int) impl.Config {
	return impl.Config{
		MaxShards:            maxShards,
		MaxEvents:            maxEvents,
		MaxPerShard:          maxPerShard,
		RetentionGenerations: 2,
		SweepBudget:          16,
	}
}

func retentionShard(i int) string {
	return fmt.Sprintf("shard-%02d", i)
}

func retentionEvent(i int) string {
	return fmt.Sprintf("event-%02d", i)
}

func mustRegisterRetentionShard(t *testing.T, index *impl.AuditRetentionIndex, shardID string, at int64) impl.ShardRecord {
	t.Helper()
	record, err := index.RegisterShard(shardID, at)
	if err != nil {
		t.Fatalf("RegisterShard(%q, %d) failed: %v", shardID, at, err)
	}
	return record
}

func mustAppendRetentionEvent(t *testing.T, index *impl.AuditRetentionIndex, shardID, eventID string, at int64) impl.EventRecord {
	t.Helper()
	record, err := index.AppendEvent(shardID, eventID, at)
	if err != nil {
		t.Fatalf("AppendEvent(%q, %q, %d) failed: %v", shardID, eventID, at, err)
	}
	return record
}

func mustExpireRetentionShard(t *testing.T, index *impl.AuditRetentionIndex, shardID string, generation uint32, at int64) impl.ExpireResult {
	t.Helper()
	result, err := index.ExpireShard(shardID, generation, at)
	if err != nil {
		t.Fatalf("ExpireShard(%q, %d, %d) failed: %v", shardID, generation, at, err)
	}
	return result
}

func TestNewAuditRetentionIndexNormalizesConfig(t *testing.T) {
	index := impl.NewAuditRetentionIndex(impl.Config{})
	want := impl.Config{
		MaxShards:            4096,
		MaxEvents:            100000,
		MaxPerShard:          100000,
		RetentionGenerations: 2,
		SweepBudget:          256,
	}
	if got := index.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := index.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh index", got)
	}
	if got := index.ShardCount(); got != 0 {
		t.Fatalf("ShardCount() = %d, want 0", got)
	}
	if got := index.EventCount(); got != 0 {
		t.Fatalf("EventCount() = %d, want 0", got)
	}
	if got := index.Sequence(); got != 0 {
		t.Fatalf("Sequence() = %d, want 0", got)
	}
	wantSummary := impl.IndexSummary{Shards: 0, Open: 0, Sealed: 0, Expired: 0, Events: 0, Generation: 1}
	if got := index.IndexSummary(); got != wantSummary {
		t.Fatalf("IndexSummary() = %+v, want %+v", got, wantSummary)
	}
	if err := index.Configure(impl.Config{MaxShards: 32, MaxEvents: 64, MaxPerShard: 32, RetentionGenerations: 1, SweepBudget: 4}); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(32, 64, 32))
	base := index.Config()
	invalid := []impl.Config{
		{MaxShards: 0, MaxEvents: 64, MaxPerShard: 32, RetentionGenerations: 1, SweepBudget: 4},
		{MaxShards: 65537, MaxEvents: 64, MaxPerShard: 32, RetentionGenerations: 1, SweepBudget: 4},
		{MaxShards: 32, MaxEvents: 0, MaxPerShard: 32, RetentionGenerations: 1, SweepBudget: 4},
		{MaxShards: 32, MaxEvents: 1000001, MaxPerShard: 32, RetentionGenerations: 1, SweepBudget: 4},
		{MaxShards: 32, MaxEvents: 64, MaxPerShard: 0, RetentionGenerations: 1, SweepBudget: 4},
		{MaxShards: 32, MaxEvents: 64, MaxPerShard: 65, RetentionGenerations: 1, SweepBudget: 4},
		{MaxShards: 32, MaxEvents: 64, MaxPerShard: 32, RetentionGenerations: 0, SweepBudget: 4},
		{MaxShards: 32, MaxEvents: 64, MaxPerShard: 32, RetentionGenerations: 65, SweepBudget: 4},
		{MaxShards: 32, MaxEvents: 64, MaxPerShard: 32, RetentionGenerations: 1, SweepBudget: 0},
		{MaxShards: 32, MaxEvents: 64, MaxPerShard: 32, RetentionGenerations: 1, SweepBudget: 4097},
	}
	for i, cfg := range invalid {
		if err := index.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(invalid %d) = %v, want ErrBadConfig", i, err)
		}
		if got := index.Config(); got != base {
			t.Fatalf("Config() after invalid %d = %+v, want %+v", i, got, base)
		}
	}
	if got := index.Generation(); got != 1 {
		t.Fatalf("Generation() after rejected bounds = %d, want 1", got)
	}
	if got := index.RotateGeneration(); got != 2 {
		t.Fatalf("RotateGeneration() = %d, want 2", got)
	}
}

func TestConfigureRejectsLimitsBelowUsage(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(8, 16, 8))
	mustRegisterRetentionShard(t, index, "shard-1", 1)
	mustRegisterRetentionShard(t, index, "shard-2", 2)
	for i := 1; i <= 3; i++ {
		mustAppendRetentionEvent(t, index, "shard-1", retentionEvent(i), int64(10+i))
	}
	if err := index.Configure(impl.Config{MaxShards: 1, MaxEvents: 16, MaxPerShard: 8, RetentionGenerations: 1, SweepBudget: 4}); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(shard ceiling below usage) = %v, want ErrBudgetBelowUsage", err)
	}
	if err := index.Configure(impl.Config{MaxShards: 8, MaxEvents: 2, MaxPerShard: 1, RetentionGenerations: 1, SweepBudget: 4}); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(event ceiling below usage) = %v, want ErrBudgetBelowUsage", err)
	}
	if got := index.ShardCount(); got != 2 {
		t.Fatalf("ShardCount() after rejected bounds = %d, want 2", got)
	}
	if got := index.EventCount(); got != 3 {
		t.Fatalf("EventCount() after rejected bounds = %d, want 3", got)
	}
	if got := index.Config(); got != (impl.Config{MaxShards: 8, MaxEvents: 16, MaxPerShard: 8, RetentionGenerations: 2, SweepBudget: 16}) {
		t.Fatalf("Config() after rejected bounds = %+v, want the original bounds", got)
	}
}

func TestRegisterShardAssignsIdentity(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(16, 32, 16))
	first := mustRegisterRetentionShard(t, index, "shard-1", 10)
	wantFirst := impl.ShardRecord{
		ShardID:    "shard-1",
		State:      impl.ShardOpen,
		Generation: 1,
		Events:     0,
		Sequence:   1,
		CreatedAt:  10,
		SealedAt:   0,
		ExpiredAt:  0,
	}
	if first != wantFirst {
		t.Fatalf("first registration = %+v, want %+v", first, wantFirst)
	}
	second := mustRegisterRetentionShard(t, index, "shard-2", 11)
	if second.Sequence != 2 || second.CreatedAt != 11 || second.Generation != 1 {
		t.Fatalf("second registration = %+v, want sequence 2 at 11", second)
	}
	stored, ok := index.Shard("shard-1")
	if !ok || stored != wantFirst {
		t.Fatalf("Shard(shard-1) = %+v/%v, want %+v", stored, ok, wantFirst)
	}
	shards := index.Shards()
	if len(shards) != 2 || shards[0].ShardID != "shard-1" || shards[1].ShardID != "shard-2" {
		t.Fatalf("Shards() = %+v, want both shards in registration order", shards)
	}
	recent := index.RecentShards(1)
	if len(recent) != 1 || recent[0].ShardID != "shard-2" {
		t.Fatalf("RecentShards(1) = %+v, want shard-2", recent)
	}
	if got := index.ShardCount(); got != 2 {
		t.Fatalf("ShardCount() = %d, want 2", got)
	}
	if got := index.Sequence(); got != 2 {
		t.Fatalf("Sequence() = %d, want 2", got)
	}
	wantSummary := impl.IndexSummary{Shards: 2, Open: 2, Sealed: 0, Expired: 0, Events: 0, Generation: 1}
	if got := index.IndexSummary(); got != wantSummary {
		t.Fatalf("IndexSummary() = %+v, want %+v", got, wantSummary)
	}
	if stats := index.Stats(); stats.Registered != 2 || stats.Shards != 2 || stats.Sequence != 2 {
		t.Fatalf("Stats() = %+v, want two registrations", stats)
	}
}

func TestAppendEventAssignsSequenceAndWindow(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(16, 32, 16))
	mustRegisterRetentionShard(t, index, "shard-1", 5)
	first := mustAppendRetentionEvent(t, index, "shard-1", "event-1", 20)
	wantFirst := impl.EventRecord{EventID: "event-1", ShardID: "shard-1", Generation: 1, Sequence: 2, AppendedAt: 20}
	if first != wantFirst {
		t.Fatalf("first append = %+v, want %+v", first, wantFirst)
	}
	second := mustAppendRetentionEvent(t, index, "shard-1", "event-2", 21)
	if second.Sequence != 3 || second.Generation != 1 {
		t.Fatalf("second append = %+v, want sequence 3 in generation 1", second)
	}
	shard, ok := index.Shard("shard-1")
	if !ok || shard.Events != 2 || shard.State != impl.ShardOpen {
		t.Fatalf("Shard(shard-1) = %+v/%v, want an open shard with two events", shard, ok)
	}
	if got := index.EventCount(); got != 2 {
		t.Fatalf("EventCount() = %d, want 2", got)
	}
	stored, err := index.PeekEvent("event-1")
	if err != nil || stored != wantFirst {
		t.Fatalf("PeekEvent(event-1) = %+v/%v, want %+v", stored, err, wantFirst)
	}
	events := index.ShardEvents("shard-1", 10)
	if len(events) != 2 || events[0].EventID != "event-1" || events[1].EventID != "event-2" {
		t.Fatalf("ShardEvents(shard-1) = %+v, want two events in append order", events)
	}
	if got := index.IndexSummary(); got.Events != 2 || got.Open != 1 || got.Generation != 1 {
		t.Fatalf("IndexSummary() = %+v, want two events in one open shard", got)
	}

	sealed, err := index.SealShard("shard-1", 1, 30)
	if err != nil {
		t.Fatalf("SealShard(): %v", err)
	}
	if sealed.State != impl.ShardSealed || sealed.SealedAt != 30 || sealed.Generation != 1 {
		t.Fatalf("SealShard() = %+v, want a sealed generation 1 window", sealed)
	}
	rotated, err := index.RotateWindow("shard-1", 1, 40)
	if err != nil {
		t.Fatalf("RotateWindow(): %v", err)
	}
	if rotated.State != impl.ShardOpen || rotated.Generation != 2 || rotated.SealedAt != 0 {
		t.Fatalf("RotateWindow() = %+v, want an open generation 2 window", rotated)
	}
	third := mustAppendRetentionEvent(t, index, "shard-1", "event-3", 50)
	if third.Generation != 2 || third.Sequence != 4 {
		t.Fatalf("append after rotation = %+v, want generation 2 and sequence 4", third)
	}
	stats := index.Stats()
	if stats.Seals != 1 || stats.Rotations != 1 || stats.Appended != 3 || stats.Events != 3 {
		t.Fatalf("Stats() = %+v, want one seal, one rotation and three appends", stats)
	}
}

func TestAppendBatchPreservesOrder(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(16, 32, 16))
	mustRegisterRetentionShard(t, index, "shard-1", 1)
	records, err := index.AppendBatch("shard-1", []string{"event-a", "event-b", "event-c"}, 20)
	if err != nil {
		t.Fatalf("AppendBatch(): %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("len(records) = %d, want 3", len(records))
	}
	for i, record := range records {
		wantSequence := uint64(i + 2)
		if record.Sequence != wantSequence || record.Generation != 1 || record.AppendedAt != 20 {
			t.Fatalf("record %d = %+v, want sequence %d at 20 in generation 1", i, record, wantSequence)
		}
	}
	shard, ok := index.Shard("shard-1")
	if !ok || shard.Events != 3 {
		t.Fatalf("Shard(shard-1) = %+v/%v, want three events", shard, ok)
	}
	if got := index.Sequence(); got != 4 {
		t.Fatalf("Sequence() = %d, want 4", got)
	}
	if _, err := index.AppendBatch("shard-1", []string{"event-d", "event-d"}, 21); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("AppendBatch(duplicate inside batch) = %v, want ErrDuplicateEvent", err)
	}
	if got := index.EventCount(); got != 3 {
		t.Fatalf("EventCount() after rejected batch = %d, want 3", got)
	}
	if got := index.Sequence(); got != 4 {
		t.Fatalf("Sequence() after rejected batch = %d, want 4", got)
	}
	if _, err := index.AppendBatch("shard-1", nil, 22); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("AppendBatch(empty) = %v, want ErrInvalidCount", err)
	}
	stats := index.Stats()
	if stats.Appended != 3 || stats.Rejected != 2 || stats.Events != 3 {
		t.Fatalf("Stats() = %+v, want three appends and two rejections", stats)
	}
}

func TestSealRotateAndExpireWindow(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(16, 32, 16))
	mustRegisterRetentionShard(t, index, "shard-1", 1)
	sealed, err := index.SealShard("shard-1", 1, 10)
	if err != nil {
		t.Fatalf("SealShard(): %v", err)
	}
	if sealed.State != impl.ShardSealed || sealed.SealedAt != 10 {
		t.Fatalf("SealShard() = %+v, want a sealed shard at 10", sealed)
	}
	if _, err := index.SealShard("shard-1", 1, 11); !errors.Is(err, impl.ErrShardSealed) {
		t.Fatalf("repeated SealShard() = %v, want ErrShardSealed", err)
	}
	if _, err := index.AppendEvent("shard-1", "event-1", 12); !errors.Is(err, impl.ErrShardSealed) {
		t.Fatalf("AppendEvent(sealed) = %v, want ErrShardSealed", err)
	}
	rotated, err := index.RotateWindow("shard-1", 1, 20)
	if err != nil {
		t.Fatalf("RotateWindow(): %v", err)
	}
	if rotated.State != impl.ShardOpen || rotated.Generation != 2 || rotated.SealedAt != 0 {
		t.Fatalf("RotateWindow() = %+v, want an open generation 2 window", rotated)
	}
	event := mustAppendRetentionEvent(t, index, "shard-1", "event-1", 21)
	if event.Generation != 2 || event.Sequence != 2 {
		t.Fatalf("append after rotation = %+v, want generation 2 and sequence 2", event)
	}
	expired := mustExpireRetentionShard(t, index, "shard-1", 2, 30)
	wantExpired := impl.ExpireResult{ShardID: "shard-1", Generation: 2, Deleted: 1, State: impl.ShardExpired}
	if expired != wantExpired {
		t.Fatalf("ExpireShard() = %+v, want %+v", expired, wantExpired)
	}
	shard, ok := index.Shard("shard-1")
	if !ok || shard.State != impl.ShardExpired || shard.Events != 0 || shard.ExpiredAt != 30 {
		t.Fatalf("Shard(shard-1) after expiry = %+v/%v, want the expired empty shard", shard, ok)
	}
	if got := index.EventCount(); got != 0 {
		t.Fatalf("EventCount() after expiry = %d, want 0", got)
	}
	stats := index.Stats()
	if stats.Seals != 1 || stats.Rotations != 1 || stats.Expirations != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one seal, one rotation, one expiry and two rejections", stats)
	}
}

func TestExpireShardDeletesItsEvents(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(16, 32, 16))
	mustRegisterRetentionShard(t, index, "shard-1", 1)
	mustRegisterRetentionShard(t, index, "shard-2", 2)
	for i := 1; i <= 3; i++ {
		mustAppendRetentionEvent(t, index, "shard-1", retentionEvent(i), int64(10+i))
	}
	for i := 4; i <= 5; i++ {
		mustAppendRetentionEvent(t, index, "shard-2", retentionEvent(i), int64(10+i))
	}
	expired := mustExpireRetentionShard(t, index, "shard-1", 1, 50)
	if expired.Deleted != 3 || expired.State != impl.ShardExpired || expired.Generation != 1 {
		t.Fatalf("ExpireShard(shard-1) = %+v, want three deleted events", expired)
	}
	first, ok := index.Shard("shard-1")
	if !ok || first.State != impl.ShardExpired || first.Events != 0 {
		t.Fatalf("Shard(shard-1) = %+v/%v, want the expired empty shard", first, ok)
	}
	second, ok := index.Shard("shard-2")
	if !ok || second.State != impl.ShardOpen || second.Events != 2 {
		t.Fatalf("Shard(shard-2) = %+v/%v, want the untouched open shard", second, ok)
	}
	if got := index.EventCount(); got != 2 {
		t.Fatalf("EventCount() = %d, want 2", got)
	}
	if got := index.ShardEvents("shard-1", 10); len(got) != 0 {
		t.Fatalf("ShardEvents(shard-1) = %+v, want an empty list", got)
	}
	if _, err := index.PeekEvent("event-01"); !errors.Is(err, impl.ErrEventUnknown) {
		t.Fatalf("PeekEvent(expired) = %v, want ErrEventUnknown", err)
	}
	stats := index.Stats()
	if stats.Expirations != 1 || stats.ReclaimedEvents != 3 || stats.Events != 2 {
		t.Fatalf("Stats() = %+v, want one expiry releasing three events", stats)
	}
}

func TestWindowTransitionsRejectStaleGeneration(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(16, 32, 16))
	mustRegisterRetentionShard(t, index, "shard-1", 1)
	if _, err := index.SealShard("shard-1", 2, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("SealShard(stale) = %v, want ErrStaleGeneration", err)
	}
	if shard, ok := index.Shard("shard-1"); !ok || shard.State != impl.ShardOpen || shard.Generation != 1 {
		t.Fatalf("Shard(shard-1) = %+v/%v, want the untouched open window", shard, ok)
	}
	if _, err := index.SealShard("shard-1", 1, 11); err != nil {
		t.Fatalf("SealShard(): %v", err)
	}
	if _, err := index.RotateWindow("shard-1", 2, 20); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("RotateWindow(stale) = %v, want ErrStaleGeneration", err)
	}
	if _, err := index.RotateWindow("shard-1", 1, 21); err != nil {
		t.Fatalf("RotateWindow(): %v", err)
	}
	if _, err := index.ExpireShard("shard-1", 1, 30); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("ExpireShard(stale) = %v, want ErrStaleGeneration", err)
	}
	if _, err := index.ExpireShard("shard-1", 2, 31); err != nil {
		t.Fatalf("ExpireShard(): %v", err)
	}
	stats := index.Stats()
	if stats.Seals != 1 || stats.Rotations != 1 || stats.Expirations != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one of each transition and three rejections", stats)
	}
}

func TestAppendEventRejectsInvalidInput(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(16, 32, 16))
	mustRegisterRetentionShard(t, index, "shard-1", 1)
	if _, err := index.AppendEvent("", "event-1", 2); !errors.Is(err, impl.ErrInvalidShardID) {
		t.Fatalf("AppendEvent(empty shard) = %v, want ErrInvalidShardID", err)
	}
	if _, err := index.AppendEvent("shard-9", "event-1", 3); !errors.Is(err, impl.ErrShardUnknown) {
		t.Fatalf("AppendEvent(unknown shard) = %v, want ErrShardUnknown", err)
	}
	if _, err := index.AppendEvent("shard-1", "", 4); !errors.Is(err, impl.ErrInvalidEventID) {
		t.Fatalf("AppendEvent(empty event) = %v, want ErrInvalidEventID", err)
	}
	if _, err := index.AppendEvent("shard-1", "bad event", 5); !errors.Is(err, impl.ErrInvalidEventID) {
		t.Fatalf("AppendEvent(whitespace event) = %v, want ErrInvalidEventID", err)
	}
	mustAppendRetentionEvent(t, index, "shard-1", "event-1", 6)
	mustRegisterRetentionShard(t, index, "shard-2", 7)
	if _, err := index.AppendEvent("shard-2", "event-1", 8); !errors.Is(err, impl.ErrEventExists) {
		t.Fatalf("AppendEvent(duplicate identifier) = %v, want ErrEventExists", err)
	}
	if got := index.EventCount(); got != 1 {
		t.Fatalf("EventCount() = %d, want 1", got)
	}
	stats := index.Stats()
	if stats.Appended != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one append and five rejections", stats)
	}
}

func TestExpireShardRejectsRepeatAndUnknown(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(16, 32, 16))
	mustRegisterRetentionShard(t, index, "shard-1", 1)
	mustAppendRetentionEvent(t, index, "shard-1", "event-1", 2)
	mustAppendRetentionEvent(t, index, "shard-1", "event-2", 3)
	first := mustExpireRetentionShard(t, index, "shard-1", 1, 4)
	if first.Deleted != 2 {
		t.Fatalf("ExpireShard() = %+v, want two deleted events", first)
	}
	if _, err := index.ExpireShard("shard-1", 1, 5); !errors.Is(err, impl.ErrShardExpired) {
		t.Fatalf("repeated ExpireShard() = %v, want ErrShardExpired", err)
	}
	if _, err := index.ExpireShard("shard-9", 1, 6); !errors.Is(err, impl.ErrShardUnknown) {
		t.Fatalf("ExpireShard(unknown) = %v, want ErrShardUnknown", err)
	}
	if got := index.EventCount(); got != 0 {
		t.Fatalf("EventCount() = %d, want 0", got)
	}
	if got := index.ShardEvents("shard-1", 10); len(got) != 0 {
		t.Fatalf("ShardEvents(shard-1) = %+v, want an empty list", got)
	}
	stats := index.Stats()
	if stats.Expirations != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one expiry and two rejections", stats)
	}
}

func TestEventCapsRejectExtraAppends(t *testing.T) {
	index := impl.NewAuditRetentionIndex(impl.Config{
		MaxShards:            2,
		MaxEvents:            4,
		MaxPerShard:          3,
		RetentionGenerations: 2,
		SweepBudget:          4,
	})
	mustRegisterRetentionShard(t, index, "shard-1", 1)
	mustRegisterRetentionShard(t, index, "shard-2", 2)
	if _, err := index.RegisterShard("shard-3", 3); !errors.Is(err, impl.ErrShardLimit) {
		t.Fatalf("RegisterShard(over shard cap) = %v, want ErrShardLimit", err)
	}
	for i := 1; i <= 3; i++ {
		mustAppendRetentionEvent(t, index, "shard-1", retentionEvent(i), int64(10+i))
	}
	if _, err := index.AppendEvent("shard-1", retentionEvent(4), 14); !errors.Is(err, impl.ErrShardEventLimit) {
		t.Fatalf("AppendEvent(over shard cap) = %v, want ErrShardEventLimit", err)
	}
	mustAppendRetentionEvent(t, index, "shard-2", retentionEvent(4), 15)
	if _, err := index.AppendEvent("shard-2", retentionEvent(5), 16); !errors.Is(err, impl.ErrEventBudget) {
		t.Fatalf("AppendEvent(over index budget) = %v, want ErrEventBudget", err)
	}
	expired := mustExpireRetentionShard(t, index, "shard-1", 1, 20)
	if expired.Deleted != 3 {
		t.Fatalf("ExpireShard(shard-1) = %+v, want three deleted events", expired)
	}
	mustAppendRetentionEvent(t, index, "shard-2", retentionEvent(5), 21)
	mustAppendRetentionEvent(t, index, "shard-2", retentionEvent(6), 22)
	if got := index.EventCount(); got != 3 {
		t.Fatalf("EventCount() = %d, want 3", got)
	}
	stats := index.Stats()
	if stats.Appended != 6 || stats.Expirations != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want six appends, one expiry and three rejections", stats)
	}
}

func TestSweepReclaimsExpiredShardsWithinBudget(t *testing.T) {
	index := impl.NewAuditRetentionIndex(impl.Config{
		MaxShards:            100,
		MaxEvents:            200,
		MaxPerShard:          16,
		RetentionGenerations: 2,
		SweepBudget:          16,
	})
	const shards = 40
	for i := 0; i < shards; i++ {
		shardID := retentionShard(i)
		mustRegisterRetentionShard(t, index, shardID, int64(i+1))
		mustAppendRetentionEvent(t, index, shardID, retentionEvent(i), int64(100+i))
		mustExpireRetentionShard(t, index, shardID, 1, int64(200+i))
	}
	if got := index.RotateGeneration(); got != 2 {
		t.Fatalf("RotateGeneration() = %d, want 2", got)
	}
	if got := index.RotateGeneration(); got != 3 {
		t.Fatalf("RotateGeneration() = %d, want 3", got)
	}
	reclaimed := 0
	rounds := 0
	var last impl.SweepReport
	for reclaimed < shards && rounds < 10 {
		report, err := index.Sweep()
		if err != nil {
			t.Fatalf("Sweep round %d: %v", rounds, err)
		}
		if report.Examined < 0 || report.Examined > 16 {
			t.Fatalf("Sweep round %d examined %d shards, want at most 16", rounds, report.Examined)
		}
		if report.BudgetLeft != 16-report.Examined {
			t.Fatalf("Sweep round %d left %d of the budget, want %d", rounds, report.BudgetLeft, 16-report.Examined)
		}
		if report.Retained != index.ShardCount() {
			t.Fatalf("Sweep round %d retained %d shards, want %d", rounds, report.Retained, index.ShardCount())
		}
		if report.Generation != 3 {
			t.Fatalf("Sweep round %d generation = %d, want 3", rounds, report.Generation)
		}
		reclaimed += report.Reclaimed
		last = report
		rounds++
	}
	if reclaimed != shards {
		t.Fatalf("sweep reclaimed %d shards, want %d", reclaimed, shards)
	}
	if rounds < 3 {
		t.Fatalf("%d shards were reclaimed in %d passes, want at least 3 bounded passes", shards, rounds)
	}
	if got := index.ShardCount(); got != 0 {
		t.Fatalf("ShardCount() = %d, want every expired shard reclaimed", got)
	}
	if got := index.EventCount(); got != 0 {
		t.Fatalf("EventCount() = %d, want every event reclaimed", got)
	}
	if got := index.LastSweep(); got != last {
		t.Fatalf("LastSweep() = %+v, want %+v", got, last)
	}
	stats := index.Stats()
	if stats.ReclaimedShards != shards || stats.ReclaimedEvents != shards || stats.Swept != uint64(rounds) {
		t.Fatalf("Stats() = %+v, want %d reclaimed shards and %d reclaimed events over %d sweeps", stats, shards, shards, rounds)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(16, 32, 16))
	mustRegisterRetentionShard(t, index, "shard-1", 1)
	mustRegisterRetentionShard(t, index, "shard-2", 2)
	mustAppendRetentionEvent(t, index, "shard-1", "event-1", 3)
	mustAppendRetentionEvent(t, index, "shard-1", "event-2", 4)
	mustAppendRetentionEvent(t, index, "shard-2", "event-3", 5)
	if _, err := index.SealShard("shard-1", 1, 20); err != nil {
		t.Fatalf("SealShard(): %v", err)
	}
	data, err := index.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot(): %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	fresh := impl.NewAuditRetentionIndex(impl.Config{MaxShards: 2, MaxEvents: 1, MaxPerShard: 1, RetentionGenerations: 1, SweepBudget: 1})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(): %v", err)
	}
	if got := fresh.Config(); got != (impl.Config{MaxShards: 16, MaxEvents: 32, MaxPerShard: 16, RetentionGenerations: 2, SweepBudget: 16}) {
		t.Fatalf("Config() after restore = %+v, want the checkpointed bounds", got)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := fresh.ShardCount(); got != 2 {
		t.Fatalf("ShardCount() after restore = %d, want 2", got)
	}
	if got := fresh.EventCount(); got != 3 {
		t.Fatalf("EventCount() after restore = %d, want 3", got)
	}
	if got := fresh.Sequence(); got != 5 {
		t.Fatalf("Sequence() after restore = %d, want 5", got)
	}
	first, ok := fresh.Shard("shard-1")
	if !ok || first.State != impl.ShardSealed || first.Generation != 1 || first.Events != 2 || first.SealedAt != 20 {
		t.Fatalf("Shard(shard-1) after restore = %+v/%v, want the sealed two-event window", first, ok)
	}
	stored, err := fresh.PeekEvent("event-2")
	if err != nil || stored.Sequence != 4 {
		t.Fatalf("PeekEvent(event-2) after restore = %+v/%v, want sequence 4", stored, err)
	}
	rotated, err := fresh.RotateWindow("shard-1", 1, 30)
	if err != nil {
		t.Fatalf("RotateWindow() after restore: %v", err)
	}
	if rotated.Generation != 2 || rotated.State != impl.ShardOpen {
		t.Fatalf("RotateWindow() after restore = %+v, want an open generation 2 window", rotated)
	}
	appended := mustAppendRetentionEvent(t, fresh, "shard-1", "event-4", 40)
	if appended.Sequence != 6 || appended.Generation != 2 {
		t.Fatalf("append after restore = %+v, want sequence 6 in generation 2", appended)
	}
	stats := fresh.Stats()
	if stats.Appended != 4 || stats.Seals != 1 || stats.Rotations != 1 || stats.Shards != 2 {
		t.Fatalf("Stats() after restore = %+v, want the counters to continue", stats)
	}

	if err := fresh.Restore([]byte("broken payload")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want ErrBadSnapshot", err)
	}
	if err := fresh.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(truncated) = %v, want ErrBadSnapshot", err)
	}
	if got := fresh.ShardCount(); got != 2 {
		t.Fatalf("ShardCount() after rejected restores = %d, want 2", got)
	}
	if got := fresh.EventCount(); got != 4 {
		t.Fatalf("EventCount() after rejected restores = %d, want 4", got)
	}
}

func TestConcurrentExpiresForDistinctShards(t *testing.T) {
	index := impl.NewAuditRetentionIndex(retentionConfig(64, 128, 8))
	const shards = 24
	for i := 0; i < shards; i++ {
		shardID := fmt.Sprintf("shard-%02d", i)
		mustRegisterRetentionShard(t, index, shardID, int64(i+1))
		mustAppendRetentionEvent(t, index, shardID, fmt.Sprintf("event-%02d-a", i), int64(100+i))
		mustAppendRetentionEvent(t, index, shardID, fmt.Sprintf("event-%02d-b", i), int64(200+i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, shards)
	totalDeleted := make(chan int, shards)
	for i := 0; i < shards; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			shardID := fmt.Sprintf("shard-%02d", worker)
			result, err := index.ExpireShard(shardID, 1, int64(300+worker))
			if err != nil {
				failures <- fmt.Errorf("ExpireShard(%s): %w", shardID, err)
				return
			}
			totalDeleted <- result.Deleted
		}(i)
	}
	wg.Wait()
	close(failures)
	close(totalDeleted)
	for err := range failures {
		t.Fatalf("concurrent expire failed: %v", err)
	}
	deleted := 0
	for count := range totalDeleted {
		deleted += count
	}
	if deleted != shards*2 {
		t.Fatalf("expired %d events, want %d", deleted, shards*2)
	}
	if got := index.EventCount(); got != 0 {
		t.Fatalf("EventCount() = %d, want 0", got)
	}
	if got := index.ShardCount(); got != shards {
		t.Fatalf("ShardCount() = %d, want %d", got, shards)
	}
	summary := index.IndexSummary()
	if summary.Expired != shards || summary.Open != 0 || summary.Sealed != 0 || summary.Events != 0 {
		t.Fatalf("IndexSummary() = %+v, want %d expired shards", summary, shards)
	}
	stats := index.Stats()
	if stats.Expirations != shards || stats.ReclaimedEvents != shards*2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want %d expiries releasing %d events", stats, shards, shards*2)
	}
	for i := 0; i < shards; i++ {
		shard, ok := index.Shard(fmt.Sprintf("shard-%02d", i))
		if !ok || shard.State != impl.ShardExpired || shard.Events != 0 {
			t.Fatalf("Shard(shard-%02d) = %+v/%v, want the expired empty shard", i, shard, ok)
		}
	}
}

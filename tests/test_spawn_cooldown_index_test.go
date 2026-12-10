package task

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-spawn-cooldown-index"
)

func spawnTestConfig() impl.Config {
	return impl.Config{
		CooldownTicks: 5,
		MaxTracked:    64,
		BucketSpan:    1,
		MaxBuckets:    64,
		CompactBatch:  4,
	}
}

func mustRegisterSpawn(t *testing.T, index *impl.SpawnCooldownIndex, spawnID, zone string) impl.SpawnStamp {
	t.Helper()
	stamp, err := index.Register(spawnID, zone)
	if err != nil {
		t.Fatalf("Register(%q, %q) failed: %v", spawnID, zone, err)
	}
	return stamp
}

func mustClaimSpawn(t *testing.T, index *impl.SpawnCooldownIndex, spawnID string) impl.ClaimResult {
	t.Helper()
	claim, err := index.Claim(spawnID)
	if err != nil {
		t.Fatalf("Claim(%q) failed: %v", spawnID, err)
	}
	return claim
}

func TestSpawnConfigDefaultsAndInitialClock(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(impl.Config{})
	want := impl.Config{
		CooldownTicks: impl.DefaultCooldownTicks,
		MaxTracked:    impl.DefaultMaxTracked,
		BucketSpan:    impl.DefaultBucketSpan,
		MaxBuckets:    impl.DefaultMaxBuckets,
		CompactBatch:  impl.DefaultCompactBatch,
	}
	if got := index.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := index.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0 for a fresh index", got)
	}
	if got := index.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh index", got)
	}
	if err := index.Configure(spawnTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestSpawnConfigureRejectsInvalidBounds(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())
	bad := spawnTestConfig()
	bad.CooldownTicks = 0
	if err := index.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero cooldown) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = spawnTestConfig()
	bad.MaxBuckets = 1
	if err := index.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(one bucket) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestSpawnConstructorClipsOutsideBounds(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(impl.Config{
		CooldownTicks: impl.MaxCooldownTicks + 1,
		MaxTracked:    impl.MaxTrackedSpawns + 1,
		BucketSpan:    impl.MaxBucketSpan + 1,
		MaxBuckets:    impl.MaxBuckets + 1,
		CompactBatch:  impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		CooldownTicks: impl.MaxCooldownTicks,
		MaxTracked:    impl.MaxTrackedSpawns,
		BucketSpan:    impl.MaxBucketSpan,
		MaxBuckets:    impl.MaxBuckets,
		CompactBatch:  impl.MaxCompactBatch,
	}
	if got := index.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := index.Register("spawn-1", "north")
	if err != nil {
		t.Fatalf("Register() failed: %v", err)
	}
	if stamp.Sequence != 1 || !stamp.Ready {
		t.Fatalf("stamp = %+v, want the first ready spawn", stamp)
	}
}

func TestSpawnRegisterAssignsSequenceAndZone(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())
	stamp, err := index.Register("spawn-1", "north")
	if err != nil {
		t.Fatalf("Register() failed: %v", err)
	}
	if stamp.SpawnID != "spawn-1" || stamp.Zone != "north" || stamp.Sequence != 1 || !stamp.Ready || stamp.ReadyAt != 0 || stamp.Claims != 0 {
		t.Fatalf("stamp = %+v, want spawn-1 ready with sequence 1", stamp)
	}
	status, err := index.Status("spawn-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if status != stamp {
		t.Fatalf("Status() = %+v, want %+v", status, stamp)
	}
	stats := index.Stats()
	if stats.Registrations != 1 || stats.Tracked != 1 || stats.Ready != 1 || stats.Cooling != 0 || stats.Clock != 0 || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want one ready spawn in generation 1", stats)
	}
}

func TestSpawnRegisterBatchRegistersInOrder(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())
	batch, err := index.RegisterBatch([]impl.SpawnSeed{
		{SpawnID: "spawn-1", Zone: "north"},
		{SpawnID: "spawn-2", Zone: "south"},
		{SpawnID: "spawn-3", Zone: "north"},
	})
	if err != nil {
		t.Fatalf("RegisterBatch() failed: %v", err)
	}
	if batch.Registered != 3 {
		t.Fatalf("RegisterBatch() = %+v, want three registrations", batch)
	}
	north, err := index.ReadyInZone("north", 10)
	if err != nil {
		t.Fatalf("ReadyInZone(north) failed: %v", err)
	}
	if !reflect.DeepEqual(north, []string{"spawn-1", "spawn-3"}) {
		t.Fatalf("ReadyInZone(north) = %v, want [spawn-1 spawn-3]", north)
	}
	duplicate, err := index.RegisterBatch([]impl.SpawnSeed{
		{SpawnID: "spawn-4", Zone: "east"},
		{SpawnID: "spawn-4", Zone: "east"},
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("RegisterBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Registered != 0 {
		t.Fatalf("RegisterBatch(duplicate) = %+v, want nothing registered", duplicate)
	}
	if count := index.TrackedCount(); count != 3 {
		t.Fatalf("TrackedCount() = %d, want the rejected batch to leave three spawns", count)
	}
}

func TestSpawnClaimStartsCooldown(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())
	mustRegisterSpawn(t, index, "spawn-1", "north")

	claim := mustClaimSpawn(t, index, "spawn-1")
	if claim.SpawnID != "spawn-1" || claim.Zone != "north" || claim.Clock != 0 || claim.ReadyAt != 5 || claim.Claims != 1 || claim.Order != 1 || claim.Generation != 1 {
		t.Fatalf("claim = %+v, want spawn-1 cooling until tick 5", claim)
	}
	status, err := index.Status("spawn-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if status.Ready || status.ReadyAt != 5 || status.Claims != 1 {
		t.Fatalf("status = %+v, want one claim cooling until tick 5", status)
	}
	remaining, err := index.Remaining("spawn-1")
	if err != nil || remaining != 5 {
		t.Fatalf("Remaining() = %d/%v, want 5", remaining, err)
	}
	ready, err := index.ReadyInZone("north", 10)
	if err != nil {
		t.Fatalf("ReadyInZone() failed: %v", err)
	}
	if len(ready) != 0 {
		t.Fatalf("ReadyInZone() = %v, want no ready spawn while cooling", ready)
	}
	stats := index.Stats()
	if stats.Claims != 1 || stats.Ready != 0 || stats.Cooling != 1 || stats.ClaimRejects != 0 {
		t.Fatalf("stats = %+v, want one successful claim", stats)
	}
}

func TestSpawnAdvanceActivatesCoolingPoint(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())
	mustRegisterSpawn(t, index, "spawn-1", "north")
	mustClaimSpawn(t, index, "spawn-1")

	early, err := index.Advance(2)
	if err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if early.Clock != 2 || early.Activated != 0 || early.Buckets != 0 {
		t.Fatalf("Advance(2) = %+v, want the point still cooling", early)
	}
	remaining, err := index.Remaining("spawn-1")
	if err != nil || remaining != 3 {
		t.Fatalf("Remaining() = %d/%v, want 3", remaining, err)
	}

	due, err := index.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if due.Clock != 5 || due.Activated != 1 || due.Buckets != 1 {
		t.Fatalf("Advance(5) = %+v, want one activated spawn from one due bucket", due)
	}
	status, err := index.Status("spawn-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if !status.Ready || status.ReadyAt != 5 || status.Claims != 1 {
		t.Fatalf("status = %+v, want the spawn ready again at tick 5", status)
	}
	remaining, err = index.Remaining("spawn-1")
	if err != nil || remaining != 0 {
		t.Fatalf("Remaining() = %d/%v, want zero for a ready spawn", remaining, err)
	}

	again := mustClaimSpawn(t, index, "spawn-1")
	if again.Clock != 5 || again.ReadyAt != 10 || again.Claims != 2 || again.Order != 2 {
		t.Fatalf("second claim = %+v, want cooling until tick 10", again)
	}
}

func TestSpawnReadyInZoneFollowsReadyOrder(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())
	mustRegisterSpawn(t, index, "spawn-1", "north")
	mustRegisterSpawn(t, index, "spawn-2", "north")
	mustRegisterSpawn(t, index, "spawn-3", "north")
	mustClaimSpawn(t, index, "spawn-2")

	ready, err := index.ReadyInZone("north", 10)
	if err != nil {
		t.Fatalf("ReadyInZone() failed: %v", err)
	}
	if !reflect.DeepEqual(ready, []string{"spawn-1", "spawn-3"}) {
		t.Fatalf("ReadyInZone() = %v, want the two unclaimed spawns in registration order", ready)
	}
	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	ready, err = index.ReadyInZone("north", 10)
	if err != nil {
		t.Fatalf("ReadyInZone() after advance failed: %v", err)
	}
	if !reflect.DeepEqual(ready, []string{"spawn-1", "spawn-3", "spawn-2"}) {
		t.Fatalf("ReadyInZone() = %v, want the reactivated spawn appended", ready)
	}
	limited, err := index.ReadyInZone("north", 2)
	if err != nil {
		t.Fatalf("ReadyInZone(limit 2) failed: %v", err)
	}
	if !reflect.DeepEqual(limited, []string{"spawn-1", "spawn-3"}) {
		t.Fatalf("ReadyInZone(limit 2) = %v, want the first two ready spawns", limited)
	}
}

func TestSpawnRegisterRejectsDuplicateAndInvalid(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())
	mustRegisterSpawn(t, index, "spawn-1", "north")

	if _, err := index.Register("spawn-1", "north"); !errors.Is(err, impl.ErrSpawnExists) {
		t.Fatalf("Register(duplicate) = %v, want %v", err, impl.ErrSpawnExists)
	}
	if _, err := index.Register("", "north"); !errors.Is(err, impl.ErrInvalidSpawn) {
		t.Fatalf("Register(empty id) = %v, want %v", err, impl.ErrInvalidSpawn)
	}
	if _, err := index.Register("BAD ID", "north"); !errors.Is(err, impl.ErrInvalidSpawn) {
		t.Fatalf("Register(bad id) = %v, want %v", err, impl.ErrInvalidSpawn)
	}
	if _, err := index.Register("spawn-2", ""); !errors.Is(err, impl.ErrInvalidZone) {
		t.Fatalf("Register(empty zone) = %v, want %v", err, impl.ErrInvalidZone)
	}
	if _, err := index.Register("spawn-2", strings.Repeat("z", impl.MaxZoneLength+1)); !errors.Is(err, impl.ErrInvalidZone) {
		t.Fatalf("Register(long zone) = %v, want %v", err, impl.ErrInvalidZone)
	}
	stats := index.Stats()
	if stats.Registrations != 1 || stats.Duplicates != 1 || stats.Invalid != 4 || stats.Tracked != 1 {
		t.Fatalf("stats = %+v, want one registration, one duplicate and four invalid attempts", stats)
	}
}

func TestSpawnClaimRejectsCoolingAndUnknown(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())
	mustRegisterSpawn(t, index, "spawn-1", "north")
	mustRegisterSpawn(t, index, "spawn-2", "north")
	mustClaimSpawn(t, index, "spawn-1")

	if _, err := index.Claim("spawn-1"); !errors.Is(err, impl.ErrSpawnCooling) {
		t.Fatalf("Claim(cooling) = %v, want %v", err, impl.ErrSpawnCooling)
	}
	if _, err := index.Claim("spawn-9"); !errors.Is(err, impl.ErrSpawnUnknown) {
		t.Fatalf("Claim(unknown) = %v, want %v", err, impl.ErrSpawnUnknown)
	}
	mustClaimSpawn(t, index, "spawn-2")
	stats := index.Stats()
	if stats.Claims != 2 || stats.ClaimRejects != 2 || stats.Cooling != 2 || stats.Ready != 0 {
		t.Fatalf("stats = %+v, want two claims and two rejected attempts", stats)
	}
}

func TestSpawnAdvanceRejectsClockRegression(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())
	mustRegisterSpawn(t, index, "spawn-1", "north")
	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if _, err := index.Advance(3); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("Advance(3) = %v, want %v", err, impl.ErrClockRegression)
	}
	if got := index.Clock(); got != 5 {
		t.Fatalf("Clock() = %d, want the rejected advance to keep tick 5", got)
	}
	stats := index.Stats()
	if stats.Advanced != 1 || stats.Clock != 5 {
		t.Fatalf("stats = %+v, want one accepted advance", stats)
	}
}

func TestSpawnCapacityRejectsAndRetireFrees(t *testing.T) {
	cfg := spawnTestConfig()
	cfg.MaxTracked = 2
	index := impl.NewSpawnCooldownIndex(cfg)
	mustRegisterSpawn(t, index, "spawn-1", "north")
	mustRegisterSpawn(t, index, "spawn-2", "south")

	if _, err := index.Register("spawn-3", "east"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Register(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	stamp, err := index.Retire("spawn-1")
	if err != nil {
		t.Fatalf("Retire() failed: %v", err)
	}
	if stamp.SpawnID != "spawn-1" || stamp.Zone != "north" || stamp.Sequence != 1 {
		t.Fatalf("Retire() = %+v, want the retired spawn-1", stamp)
	}
	third := mustRegisterSpawn(t, index, "spawn-3", "east")
	if third.Sequence != 3 {
		t.Fatalf("third registration = %+v, want sequence 3", third)
	}
	compacted, err := index.Compact()
	if err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	if compacted.Freed != 1 || compacted.Remaining != 0 || compacted.Tracked != 2 {
		t.Fatalf("Compact() = %+v, want one retired shell freed", compacted)
	}
	if _, err := index.Status("spawn-1"); !errors.Is(err, impl.ErrSpawnUnknown) {
		t.Fatalf("Status(retired) = %v, want %v", err, impl.ErrSpawnUnknown)
	}
}

func TestSpawnRetireThenCompactFreesShells(t *testing.T) {
	cfg := spawnTestConfig()
	cfg.CompactBatch = 1
	index := impl.NewSpawnCooldownIndex(cfg)
	mustRegisterSpawn(t, index, "spawn-1", "north")
	mustRegisterSpawn(t, index, "spawn-2", "north")
	mustRegisterSpawn(t, index, "spawn-3", "south")
	if _, err := index.Retire("spawn-1"); err != nil {
		t.Fatalf("Retire(spawn-1) failed: %v", err)
	}
	if _, err := index.Retire("spawn-2"); err != nil {
		t.Fatalf("Retire(spawn-2) failed: %v", err)
	}

	first, err := index.Compact()
	if err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	if first.Freed != 1 || first.Remaining != 1 || first.Tracked != 1 {
		t.Fatalf("first Compact() = %+v, want one of two shells freed", first)
	}
	second, err := index.Compact()
	if err != nil {
		t.Fatalf("second Compact() failed: %v", err)
	}
	if second.Freed != 1 || second.Remaining != 0 || second.Tracked != 1 {
		t.Fatalf("second Compact() = %+v, want the last shell freed", second)
	}
	if _, err := index.Retire("spawn-1"); !errors.Is(err, impl.ErrSpawnUnknown) {
		t.Fatalf("Retire(retired) = %v, want %v", err, impl.ErrSpawnUnknown)
	}
	if _, err := index.ReadyInZone("north", 10); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("ReadyInZone(north) = %v, want %v after both spawns retired", err, impl.ErrZoneUnknown)
	}
	stats := index.Stats()
	if stats.Retired != 2 || stats.Compactions != 2 || stats.Tracked != 1 {
		t.Fatalf("stats = %+v, want two retirements and two compactions", stats)
	}
}

func TestSpawnSnapshotRestoreKeepsCooldowns(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())
	mustRegisterSpawn(t, index, "spawn-1", "north")
	mustRegisterSpawn(t, index, "spawn-2", "north")
	mustClaimSpawn(t, index, "spawn-1")
	if _, err := index.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}

	snapshot, err := index.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustClaimSpawn(t, index, "spawn-2")
	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	mustRegisterSpawn(t, index, "spawn-3", "south")

	if err := index.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := index.Clock(); got != 2 {
		t.Fatalf("Clock() after restore = %d, want 2", got)
	}
	if count := index.TrackedCount(); count != 2 {
		t.Fatalf("TrackedCount() after restore = %d, want 2", count)
	}
	if _, err := index.Status("spawn-3"); !errors.Is(err, impl.ErrSpawnUnknown) {
		t.Fatalf("Status(spawn-3) after restore = %v, want unknown", err)
	}
	status, err := index.Status("spawn-1")
	if err != nil {
		t.Fatalf("Status(spawn-1) after restore failed: %v", err)
	}
	if status.Ready || status.ReadyAt != 5 || status.Claims != 1 {
		t.Fatalf("status = %+v, want spawn-1 cooling until tick 5", status)
	}
	remaining, err := index.Remaining("spawn-1")
	if err != nil || remaining != 3 {
		t.Fatalf("Remaining() after restore = %d/%v, want 3", remaining, err)
	}
	second, err := index.Status("spawn-2")
	if err != nil || !second.Ready || second.Claims != 0 {
		t.Fatalf("spawn-2 after restore = %+v/%v, want ready and unclaimed", second, err)
	}

	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) after restore failed: %v", err)
	}
	claim := mustClaimSpawn(t, index, "spawn-1")
	if claim.Clock != 5 || claim.ReadyAt != 10 || claim.Claims != 2 {
		t.Fatalf("claim after restore = %+v, want the restored cooldown to continue", claim)
	}
	stats := index.Stats()
	if stats.Restores != 1 || stats.Claims != 2 || stats.Clock != 5 || stats.Tracked != 2 {
		t.Fatalf("stats = %+v, want one restore and the restored claims", stats)
	}
	if err := index.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := index.Clock(); got != 5 {
		t.Fatalf("Clock() after broken restore = %d, want the previous state kept", got)
	}
}

func TestSpawnConcurrentDistinctClaims(t *testing.T) {
	index := impl.NewSpawnCooldownIndex(spawnTestConfig())

	const workers = 32
	for i := 0; i < workers; i++ {
		mustRegisterSpawn(t, index, fmt.Sprintf("spawn-%02d", i), "arena")
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := index.Claim(fmt.Sprintf("spawn-%02d", i)); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct claim failed: %v", err)
	}

	stats := index.Stats()
	if stats.Claims != workers || stats.Cooling != workers || stats.Ready != 0 || stats.Tracked != workers || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want %d independent claims", stats, workers)
	}
	for i := 0; i < workers; i++ {
		status, err := index.Status(fmt.Sprintf("spawn-%02d", i))
		if err != nil {
			t.Fatalf("Status(spawn-%02d) failed: %v", i, err)
		}
		if status.Ready || status.ReadyAt != 5 || status.Claims != 1 {
			t.Fatalf("status = %+v, want one cooldown ending at tick 5", status)
		}
	}
	due, err := index.NextDue()
	if err != nil {
		t.Fatalf("NextDue() failed: %v", err)
	}
	if due.SpawnID != "spawn-00" || due.ReadyAt != 5 || due.Sequence != 1 {
		t.Fatalf("NextDue() = %+v, want the first registered spawn at tick 5", due)
	}
}

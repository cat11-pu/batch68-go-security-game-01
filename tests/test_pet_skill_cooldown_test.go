package task

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-pet-skill-cooldown"
)

func petTestConfig() impl.Config {
	return impl.Config{
		CooldownTicks: 5,
		MaxTracked:    64,
		BucketSpan:    1,
		MaxBuckets:    64,
		CompactBatch:  4,
	}
}

func mustRegisterPet(t *testing.T, board *impl.PetSkillCooldownBoard, petID, skillID, ownerID string) impl.PetStamp {
	t.Helper()
	stamp, err := board.Register(petID, skillID, ownerID)
	if err != nil {
		t.Fatalf("Register(%q, %q, %q) failed: %v", petID, skillID, ownerID, err)
	}
	return stamp
}

func mustCastPet(t *testing.T, board *impl.PetSkillCooldownBoard, petID, skillID string) impl.CastResult {
	t.Helper()
	cast, err := board.Cast(petID, skillID)
	if err != nil {
		t.Fatalf("Cast(%q, %q) failed: %v", petID, skillID, err)
	}
	return cast
}

func TestPetConfigDefaultsAndInitialClock(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(impl.Config{})
	want := impl.Config{
		CooldownTicks: impl.DefaultCooldownTicks,
		MaxTracked:    impl.DefaultMaxTracked,
		BucketSpan:    impl.DefaultBucketSpan,
		MaxBuckets:    impl.DefaultMaxBuckets,
		CompactBatch:  impl.DefaultCompactBatch,
	}
	if got := board.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := board.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0 for a fresh board", got)
	}
	if got := board.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh board", got)
	}
	if err := board.Configure(petTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestPetConfigureRejectsInvalidBounds(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())
	bad := petTestConfig()
	bad.CooldownTicks = 0
	if err := board.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero cooldown) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = petTestConfig()
	bad.MaxBuckets = 1
	if err := board.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(one bucket) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestPetConstructorClipsOutsideBounds(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(impl.Config{
		CooldownTicks: impl.MaxCooldownTicks + 1,
		MaxTracked:    impl.MaxTrackedSlots + 1,
		BucketSpan:    impl.MaxBucketSpan + 1,
		MaxBuckets:    impl.MaxBuckets + 1,
		CompactBatch:  impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		CooldownTicks: impl.MaxCooldownTicks,
		MaxTracked:    impl.MaxTrackedSlots,
		BucketSpan:    impl.MaxBucketSpan,
		MaxBuckets:    impl.MaxBuckets,
		CompactBatch:  impl.MaxCompactBatch,
	}
	if got := board.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := board.Register("pet-1", "skill-a", "aurora")
	if err != nil {
		t.Fatalf("Register() failed: %v", err)
	}
	if stamp.Sequence != 1 || !stamp.Ready {
		t.Fatalf("stamp = %+v, want the first ready slot", stamp)
	}
}

func TestPetRegisterAssignsSequenceAndOwner(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())
	stamp, err := board.Register("pet-1", "skill-a", "aurora")
	if err != nil {
		t.Fatalf("Register() failed: %v", err)
	}
	want := impl.PetStamp{
		PetID:    "pet-1",
		SkillID:  "skill-a",
		OwnerID:  "aurora",
		Sequence: 1,
		ReadyAt:  0,
		Ready:    true,
		Casts:    0,
	}
	if stamp != want {
		t.Fatalf("Register() = %+v, want %+v", stamp, want)
	}
	status, err := board.Status("pet-1", "skill-a")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if status != want {
		t.Fatalf("Status() = %+v, want %+v", status, want)
	}
	stats := board.Stats()
	if stats.Registrations != 1 || stats.Tracked != 1 || stats.Ready != 1 || stats.Cooling != 0 || stats.Clock != 0 || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want one ready slot in generation 1", stats)
	}
}

func TestPetRegisterBatchRegistersInOrder(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())
	batch, err := board.RegisterBatch([]impl.PetSeed{
		{PetID: "pet-1", SkillID: "skill-a", OwnerID: "aurora"},
		{PetID: "pet-2", SkillID: "skill-b", OwnerID: "aurora"},
		{PetID: "pet-3", SkillID: "skill-c", OwnerID: "dusk"},
	})
	if err != nil {
		t.Fatalf("RegisterBatch() failed: %v", err)
	}
	if batch.Registered != 3 {
		t.Fatalf("RegisterBatch() = %+v, want three registrations", batch)
	}
	ready, err := board.ReadyForOwner("aurora", 10)
	if err != nil {
		t.Fatalf("ReadyForOwner(aurora) failed: %v", err)
	}
	want := []impl.SkillSlot{
		{PetID: "pet-1", SkillID: "skill-a", ReadyAt: 0},
		{PetID: "pet-2", SkillID: "skill-b", ReadyAt: 0},
	}
	if !reflect.DeepEqual(ready, want) {
		t.Fatalf("ReadyForOwner(aurora) = %+v, want %+v", ready, want)
	}
	duplicate, err := board.RegisterBatch([]impl.PetSeed{
		{PetID: "pet-4", SkillID: "skill-d", OwnerID: "dusk"},
		{PetID: "pet-4", SkillID: "skill-d", OwnerID: "dusk"},
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("RegisterBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Registered != 0 {
		t.Fatalf("RegisterBatch(duplicate) = %+v, want nothing registered", duplicate)
	}
	if count := board.TrackedCount(); count != 3 {
		t.Fatalf("TrackedCount() = %d, want the rejected batch to leave three slots", count)
	}
}

func TestPetCastStartsCooldown(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())
	mustRegisterPet(t, board, "pet-1", "skill-a", "aurora")

	cast := mustCastPet(t, board, "pet-1", "skill-a")
	want := impl.CastResult{
		PetID:      "pet-1",
		SkillID:    "skill-a",
		OwnerID:    "aurora",
		Clock:      0,
		ReadyAt:    5,
		Casts:      1,
		Order:      1,
		Generation: 1,
	}
	if cast != want {
		t.Fatalf("Cast() = %+v, want %+v", cast, want)
	}
	status, err := board.Status("pet-1", "skill-a")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if status.Ready || status.ReadyAt != 5 || status.Casts != 1 {
		t.Fatalf("status = %+v, want one cast cooling until tick 5", status)
	}
	remaining, err := board.Remaining("pet-1", "skill-a")
	if err != nil || remaining != 5 {
		t.Fatalf("Remaining() = %d/%v, want 5", remaining, err)
	}
	ready, err := board.ReadyForOwner("aurora", 10)
	if err != nil {
		t.Fatalf("ReadyForOwner() failed: %v", err)
	}
	if len(ready) != 0 {
		t.Fatalf("ReadyForOwner() = %+v, want no ready slot while cooling", ready)
	}
	stats := board.Stats()
	if stats.Casts != 1 || stats.Ready != 0 || stats.Cooling != 1 || stats.CastRejects != 0 {
		t.Fatalf("stats = %+v, want one successful cast", stats)
	}
}

func TestPetAdvanceActivatesCoolingSkill(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())
	mustRegisterPet(t, board, "pet-1", "skill-a", "aurora")
	mustCastPet(t, board, "pet-1", "skill-a")

	early, err := board.Advance(2)
	if err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if early.Clock != 2 || early.Activated != 0 || early.Buckets != 0 {
		t.Fatalf("Advance(2) = %+v, want the skill still cooling", early)
	}
	remaining, err := board.Remaining("pet-1", "skill-a")
	if err != nil || remaining != 3 {
		t.Fatalf("Remaining() = %d/%v, want 3", remaining, err)
	}

	due, err := board.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if due.Clock != 5 || due.Activated != 1 || due.Buckets != 1 {
		t.Fatalf("Advance(5) = %+v, want one activated slot from one due bucket", due)
	}
	status, err := board.Status("pet-1", "skill-a")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if !status.Ready || status.ReadyAt != 5 || status.Casts != 1 {
		t.Fatalf("status = %+v, want the slot ready again at tick 5", status)
	}
	remaining, err = board.Remaining("pet-1", "skill-a")
	if err != nil || remaining != 0 {
		t.Fatalf("Remaining() = %d/%v, want zero for a ready slot", remaining, err)
	}

	again := mustCastPet(t, board, "pet-1", "skill-a")
	if again.Clock != 5 || again.ReadyAt != 10 || again.Casts != 2 || again.Order != 2 {
		t.Fatalf("second cast = %+v, want cooling until tick 10", again)
	}
}

func TestPetReadyForOwnerFollowsReadyOrder(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())
	mustRegisterPet(t, board, "pet-1", "skill-a", "aurora")
	mustRegisterPet(t, board, "pet-2", "skill-b", "aurora")
	mustRegisterPet(t, board, "pet-3", "skill-c", "aurora")
	mustCastPet(t, board, "pet-2", "skill-b")

	ready, err := board.ReadyForOwner("aurora", 10)
	if err != nil {
		t.Fatalf("ReadyForOwner() failed: %v", err)
	}
	want := []impl.SkillSlot{
		{PetID: "pet-1", SkillID: "skill-a", ReadyAt: 0},
		{PetID: "pet-3", SkillID: "skill-c", ReadyAt: 0},
	}
	if !reflect.DeepEqual(ready, want) {
		t.Fatalf("ReadyForOwner() = %+v, want %+v", ready, want)
	}
	if _, err := board.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	ready, err = board.ReadyForOwner("aurora", 10)
	if err != nil {
		t.Fatalf("ReadyForOwner() after advance failed: %v", err)
	}
	want = []impl.SkillSlot{
		{PetID: "pet-1", SkillID: "skill-a", ReadyAt: 0},
		{PetID: "pet-3", SkillID: "skill-c", ReadyAt: 0},
		{PetID: "pet-2", SkillID: "skill-b", ReadyAt: 5},
	}
	if !reflect.DeepEqual(ready, want) {
		t.Fatalf("ReadyForOwner() = %+v, want the reactivated slot appended", ready)
	}
	limited, err := board.ReadyForOwner("aurora", 2)
	if err != nil {
		t.Fatalf("ReadyForOwner(limit 2) failed: %v", err)
	}
	if !reflect.DeepEqual(limited, want[:2]) {
		t.Fatalf("ReadyForOwner(limit 2) = %+v, want the first two ready slots", limited)
	}
}

func TestPetRegisterRejectsDuplicateAndInvalid(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())
	mustRegisterPet(t, board, "pet-1", "skill-a", "aurora")

	if _, err := board.Register("pet-1", "skill-a", "aurora"); !errors.Is(err, impl.ErrSlotExists) {
		t.Fatalf("Register(duplicate) = %v, want %v", err, impl.ErrSlotExists)
	}
	if _, err := board.Register("", "skill-a", "aurora"); !errors.Is(err, impl.ErrInvalidPet) {
		t.Fatalf("Register(empty pet) = %v, want %v", err, impl.ErrInvalidPet)
	}
	if _, err := board.Register("PET ONE", "skill-a", "aurora"); !errors.Is(err, impl.ErrInvalidPet) {
		t.Fatalf("Register(bad pet) = %v, want %v", err, impl.ErrInvalidPet)
	}
	if _, err := board.Register("pet-2", "", "aurora"); !errors.Is(err, impl.ErrInvalidSkill) {
		t.Fatalf("Register(empty skill) = %v, want %v", err, impl.ErrInvalidSkill)
	}
	if _, err := board.Register("pet-2", "skill-b", strings.Repeat("o", impl.MaxOwnerIDLength+1)); !errors.Is(err, impl.ErrInvalidOwner) {
		t.Fatalf("Register(long owner) = %v, want %v", err, impl.ErrInvalidOwner)
	}
	stats := board.Stats()
	if stats.Registrations != 1 || stats.Duplicates != 1 || stats.Invalid != 4 || stats.Tracked != 1 {
		t.Fatalf("stats = %+v, want one registration, one duplicate and four invalid attempts", stats)
	}
}

func TestPetCastRejectsCoolingAndUnknown(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())
	mustRegisterPet(t, board, "pet-1", "skill-a", "aurora")
	mustRegisterPet(t, board, "pet-2", "skill-b", "aurora")
	mustCastPet(t, board, "pet-1", "skill-a")

	if _, err := board.Cast("pet-1", "skill-a"); !errors.Is(err, impl.ErrSlotCooling) {
		t.Fatalf("Cast(cooling) = %v, want %v", err, impl.ErrSlotCooling)
	}
	if _, err := board.Cast("pet-9", "skill-z"); !errors.Is(err, impl.ErrSlotUnknown) {
		t.Fatalf("Cast(unknown) = %v, want %v", err, impl.ErrSlotUnknown)
	}
	mustCastPet(t, board, "pet-2", "skill-b")
	stats := board.Stats()
	if stats.Casts != 2 || stats.CastRejects != 2 || stats.Cooling != 2 || stats.Ready != 0 {
		t.Fatalf("stats = %+v, want two casts and two rejected attempts", stats)
	}
}

func TestPetAdvanceRejectsClockRegression(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())
	mustRegisterPet(t, board, "pet-1", "skill-a", "aurora")
	if _, err := board.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if _, err := board.Advance(3); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("Advance(3) = %v, want %v", err, impl.ErrClockRegression)
	}
	if got := board.Clock(); got != 5 {
		t.Fatalf("Clock() = %d, want the rejected advance to keep tick 5", got)
	}
	stats := board.Stats()
	if stats.Advanced != 1 || stats.Clock != 5 {
		t.Fatalf("stats = %+v, want one accepted advance", stats)
	}
}

func TestPetCapacityRejectsAndRetireFrees(t *testing.T) {
	cfg := petTestConfig()
	cfg.MaxTracked = 2
	board := impl.NewPetSkillCooldownBoard(cfg)
	mustRegisterPet(t, board, "pet-1", "skill-a", "aurora")
	mustRegisterPet(t, board, "pet-2", "skill-b", "dusk")

	if _, err := board.Register("pet-3", "skill-c", "east"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Register(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	stamp, err := board.Retire("pet-1", "skill-a")
	if err != nil {
		t.Fatalf("Retire() failed: %v", err)
	}
	want := impl.PetStamp{
		PetID:    "pet-1",
		SkillID:  "skill-a",
		OwnerID:  "aurora",
		Sequence: 1,
		Ready:    true,
	}
	if stamp != want {
		t.Fatalf("Retire() = %+v, want %+v", stamp, want)
	}
	third := mustRegisterPet(t, board, "pet-3", "skill-c", "east")
	if third.Sequence != 3 {
		t.Fatalf("third registration = %+v, want sequence 3", third)
	}
	compacted, err := board.Compact()
	if err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	if compacted.Freed != 1 || compacted.Remaining != 0 || compacted.Tracked != 2 {
		t.Fatalf("Compact() = %+v, want one retired shell freed", compacted)
	}
	if _, err := board.Status("pet-1", "skill-a"); !errors.Is(err, impl.ErrSlotUnknown) {
		t.Fatalf("Status(retired) = %v, want %v", err, impl.ErrSlotUnknown)
	}
}

func TestPetRetireThenCompactFreesShells(t *testing.T) {
	cfg := petTestConfig()
	cfg.CompactBatch = 1
	board := impl.NewPetSkillCooldownBoard(cfg)
	mustRegisterPet(t, board, "pet-1", "skill-a", "aurora")
	mustRegisterPet(t, board, "pet-2", "skill-b", "aurora")
	mustRegisterPet(t, board, "pet-3", "skill-c", "dusk")
	if _, err := board.Retire("pet-1", "skill-a"); err != nil {
		t.Fatalf("Retire(pet-1) failed: %v", err)
	}
	if _, err := board.Retire("pet-2", "skill-b"); err != nil {
		t.Fatalf("Retire(pet-2) failed: %v", err)
	}

	first, err := board.Compact()
	if err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	if first.Freed != 1 || first.Remaining != 1 || first.Tracked != 1 {
		t.Fatalf("first Compact() = %+v, want one of two shells freed", first)
	}
	second, err := board.Compact()
	if err != nil {
		t.Fatalf("second Compact() failed: %v", err)
	}
	if second.Freed != 1 || second.Remaining != 0 || second.Tracked != 1 {
		t.Fatalf("second Compact() = %+v, want the last shell freed", second)
	}
	if _, err := board.Retire("pet-1", "skill-a"); !errors.Is(err, impl.ErrSlotUnknown) {
		t.Fatalf("Retire(retired) = %v, want %v", err, impl.ErrSlotUnknown)
	}
	if _, err := board.ReadyForOwner("aurora", 10); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("ReadyForOwner(aurora) = %v, want %v after both slots retired", err, impl.ErrOwnerUnknown)
	}
	stats := board.Stats()
	if stats.Retired != 2 || stats.Compactions != 2 || stats.Tracked != 1 {
		t.Fatalf("stats = %+v, want two retirements and two compactions", stats)
	}
}

func TestPetSnapshotRestoreKeepsCooldowns(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())
	mustRegisterPet(t, board, "pet-1", "skill-a", "aurora")
	mustRegisterPet(t, board, "pet-2", "skill-b", "aurora")
	mustCastPet(t, board, "pet-1", "skill-a")
	if _, err := board.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}

	snapshot, err := board.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustCastPet(t, board, "pet-2", "skill-b")
	if _, err := board.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	mustRegisterPet(t, board, "pet-3", "skill-c", "dusk")

	if err := board.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := board.Clock(); got != 2 {
		t.Fatalf("Clock() after restore = %d, want 2", got)
	}
	if count := board.TrackedCount(); count != 2 {
		t.Fatalf("TrackedCount() after restore = %d, want 2", count)
	}
	if _, err := board.Status("pet-3", "skill-c"); !errors.Is(err, impl.ErrSlotUnknown) {
		t.Fatalf("Status(pet-3) after restore = %v, want unknown", err)
	}
	status, err := board.Status("pet-1", "skill-a")
	if err != nil {
		t.Fatalf("Status(pet-1) after restore failed: %v", err)
	}
	want := impl.PetStamp{
		PetID:    "pet-1",
		SkillID:  "skill-a",
		OwnerID:  "aurora",
		Sequence: 1,
		ReadyAt:  5,
		Ready:    false,
		Casts:    1,
	}
	if status != want {
		t.Fatalf("status = %+v, want %+v", status, want)
	}
	remaining, err := board.Remaining("pet-1", "skill-a")
	if err != nil || remaining != 3 {
		t.Fatalf("Remaining() after restore = %d/%v, want 3", remaining, err)
	}
	second, err := board.Status("pet-2", "skill-b")
	if err != nil || !second.Ready || second.Casts != 0 {
		t.Fatalf("pet-2 after restore = %+v/%v, want ready and uncast", second, err)
	}

	if _, err := board.Advance(5); err != nil {
		t.Fatalf("Advance(5) after restore failed: %v", err)
	}
	cast := mustCastPet(t, board, "pet-1", "skill-a")
	if cast.Clock != 5 || cast.ReadyAt != 10 || cast.Casts != 2 {
		t.Fatalf("cast after restore = %+v, want the restored cooldown to continue", cast)
	}
	stats := board.Stats()
	if stats.Restores != 1 || stats.Casts != 2 || stats.Clock != 5 || stats.Tracked != 2 {
		t.Fatalf("stats = %+v, want one restore and the restored casts", stats)
	}
	if err := board.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := board.Clock(); got != 5 {
		t.Fatalf("Clock() after broken restore = %d, want the previous state kept", got)
	}
}

func TestPetConcurrentDistinctCasts(t *testing.T) {
	board := impl.NewPetSkillCooldownBoard(petTestConfig())

	const workers = 32
	for i := 0; i < workers; i++ {
		mustRegisterPet(t, board, fmt.Sprintf("pet-%02d", i), "skill-main", "arena")
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := board.Cast(fmt.Sprintf("pet-%02d", i), "skill-main"); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct cast failed: %v", err)
	}

	stats := board.Stats()
	if stats.Casts != workers || stats.Cooling != workers || stats.Ready != 0 || stats.Tracked != workers || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want %d independent casts", stats, workers)
	}
	for i := 0; i < workers; i++ {
		status, err := board.Status(fmt.Sprintf("pet-%02d", i), "skill-main")
		if err != nil {
			t.Fatalf("Status(pet-%02d) failed: %v", i, err)
		}
		if status.Ready || status.ReadyAt != 5 || status.Casts != 1 {
			t.Fatalf("status = %+v, want one cooldown ending at tick 5", status)
		}
	}
	due, err := board.NextDue()
	if err != nil {
		t.Fatalf("NextDue() failed: %v", err)
	}
	if due.PetID != "pet-00" || due.SkillID != "skill-main" || due.ReadyAt != 5 || due.Sequence != 1 {
		t.Fatalf("NextDue() = %+v, want the first registered slot at tick 5", due)
	}
}

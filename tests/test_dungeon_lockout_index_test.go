package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-dungeon-lockout-index"
)

func dungeonTestConfig() impl.Config {
	return impl.Config{
		LockoutTicks:    5,
		MaxTracked:      32,
		MaxPartyMembers: 4,
		BucketSpan:      1,
		MaxBuckets:      64,
		CompactBatch:    4,
	}
}

func dungeonSeed(partyID, dungeonID string, members ...string) impl.PartySeed {
	return impl.PartySeed{PartyID: partyID, DungeonID: dungeonID, Members: members}
}

func mustRegisterDungeonParty(t *testing.T, index *impl.DungeonLockoutIndex, seed impl.PartySeed) impl.PartyStamp {
	t.Helper()
	stamp, err := index.RegisterParty(seed)
	if err != nil {
		t.Fatalf("RegisterParty(%q) failed: %v", seed.PartyID, err)
	}
	return stamp
}

func mustLockDungeonParty(t *testing.T, index *impl.DungeonLockoutIndex, partyID string) impl.LockResult {
	t.Helper()
	result, err := index.Lock(partyID)
	if err != nil {
		t.Fatalf("Lock(%q) failed: %v", partyID, err)
	}
	return result
}

func TestDungeonConfigDefaultsAndInitialClock(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(impl.Config{})
	want := impl.Config{
		LockoutTicks:    impl.DefaultLockoutTicks,
		MaxTracked:      impl.DefaultMaxTracked,
		MaxPartyMembers: impl.DefaultMaxPartyMembers,
		BucketSpan:      impl.DefaultBucketSpan,
		MaxBuckets:      impl.DefaultMaxBuckets,
		CompactBatch:    impl.DefaultCompactBatch,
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
	if err := index.Configure(dungeonTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestDungeonConfigureRejectsInvalidBounds(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())
	bad := dungeonTestConfig()
	bad.LockoutTicks = 0
	if err := index.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero lockout) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = dungeonTestConfig()
	bad.MaxPartyMembers = impl.MaxPartyMembersLimit + 1
	if err := index.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(too many members) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestDungeonConstructorClipsOutsideBounds(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(impl.Config{
		LockoutTicks:    impl.MaxLockoutTicks + 1,
		MaxTracked:      impl.MaxTrackedParties + 1,
		MaxPartyMembers: impl.MaxPartyMembersLimit + 1,
		BucketSpan:      impl.MaxBucketSpan + 1,
		MaxBuckets:      impl.MaxBuckets + 1,
		CompactBatch:    impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		LockoutTicks:    impl.MaxLockoutTicks,
		MaxTracked:      impl.MaxTrackedParties,
		MaxPartyMembers: impl.MaxPartyMembersLimit,
		BucketSpan:      impl.MaxBucketSpan,
		MaxBuckets:      impl.MaxBuckets,
		CompactBatch:    impl.MaxCompactBatch,
	}
	if got := index.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := index.RegisterParty(dungeonSeed("party-1", "crypta", "ann", "bob"))
	if err != nil {
		t.Fatalf("RegisterParty() failed: %v", err)
	}
	if stamp.Sequence != 1 || !stamp.Ready {
		t.Fatalf("stamp = %+v, want the first ready party", stamp)
	}
}

func TestDungeonRegisterPartyAssignsSequence(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())
	stamp := mustRegisterDungeonParty(t, index, dungeonSeed("party-1", "crypta", "ann", "bob"))
	want := impl.PartyStamp{
		PartyID:   "party-1",
		DungeonID: "crypta",
		Members:   2,
		Sequence:  1,
		ReadyAt:   0,
		Ready:     true,
		Locks:     0,
	}
	if stamp != want {
		t.Fatalf("RegisterParty() = %+v, want %+v", stamp, want)
	}
	members, err := index.MembersOf("party-1")
	if err != nil {
		t.Fatalf("MembersOf() failed: %v", err)
	}
	if !reflect.DeepEqual(members, []string{"ann", "bob"}) {
		t.Fatalf("MembersOf() = %v, want [ann bob]", members)
	}
	member, err := index.MemberReport("ann")
	if err != nil {
		t.Fatalf("MemberReport(ann) failed: %v", err)
	}
	wantMember := impl.MemberStamp{MemberID: "ann", Parties: 1, Locked: false, LockedUntil: 0, LockedBy: ""}
	if member != wantMember {
		t.Fatalf("MemberReport(ann) = %+v, want %+v", member, wantMember)
	}
	stats := index.Stats()
	if stats.Registrations != 1 || stats.Tracked != 1 || stats.Ready != 1 || stats.Locked != 0 || stats.Clock != 0 || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want one ready party", stats)
	}
}

func TestDungeonRegisterPartyBatchRegistersInOrder(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())
	batch, err := index.RegisterPartyBatch([]impl.PartySeed{
		dungeonSeed("party-1", "crypta", "ann", "bob"),
		dungeonSeed("party-2", "crypta", "cid"),
		dungeonSeed("party-3", "vault", "dee"),
	})
	if err != nil {
		t.Fatalf("RegisterPartyBatch() failed: %v", err)
	}
	if batch.Registered != 3 {
		t.Fatalf("RegisterPartyBatch() = %+v, want three registrations", batch)
	}
	ready, err := index.ReadyInDungeon("crypta", 10)
	if err != nil {
		t.Fatalf("ReadyInDungeon(crypta) failed: %v", err)
	}
	want := []impl.ReadyParty{
		{PartyID: "party-1", DungeonID: "crypta", ReadyAt: 0},
		{PartyID: "party-2", DungeonID: "crypta", ReadyAt: 0},
	}
	if !reflect.DeepEqual(ready, want) {
		t.Fatalf("ReadyInDungeon(crypta) = %+v, want %+v", ready, want)
	}
	duplicate, err := index.RegisterPartyBatch([]impl.PartySeed{
		dungeonSeed("party-4", "crypta", "eve"),
		dungeonSeed("party-4", "crypta", "eve"),
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("RegisterPartyBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Registered != 0 {
		t.Fatalf("RegisterPartyBatch(duplicate) = %+v, want nothing registered", duplicate)
	}
	if count := index.TrackedCount(); count != 3 {
		t.Fatalf("TrackedCount() = %d, want the rejected batch to leave three parties", count)
	}
	extra, err := index.RegisterPartyBatch([]impl.PartySeed{
		dungeonSeed("party-4", "crypta", "ann", "dee"),
	})
	if err != nil {
		t.Fatalf("RegisterPartyBatch(shared member) failed: %v", err)
	}
	if extra.Registered != 1 {
		t.Fatalf("RegisterPartyBatch(shared member) = %+v, want one registration", extra)
	}
	member, err := index.MemberReport("ann")
	if err != nil {
		t.Fatalf("MemberReport(ann) failed: %v", err)
	}
	if member.Parties != 2 || member.Locked {
		t.Fatalf("MemberReport(ann) = %+v, want the member listed by two parties", member)
	}
}

func TestDungeonLockStartsLockout(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())
	mustRegisterDungeonParty(t, index, dungeonSeed("party-1", "crypta", "ann", "bob"))

	result := mustLockDungeonParty(t, index, "party-1")
	want := impl.LockResult{
		PartyID:    "party-1",
		DungeonID:  "crypta",
		Members:    2,
		Clock:      0,
		ReadyAt:    5,
		Locks:      1,
		Order:      1,
		Generation: 1,
	}
	if result != want {
		t.Fatalf("Lock() = %+v, want %+v", result, want)
	}
	status, err := index.Status("party-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if status.Ready || status.ReadyAt != 5 || status.Locks != 1 {
		t.Fatalf("status = %+v, want one lockout until tick 5", status)
	}
	member, err := index.MemberReport("ann")
	if err != nil {
		t.Fatalf("MemberReport(ann) failed: %v", err)
	}
	wantMember := impl.MemberStamp{MemberID: "ann", Parties: 1, Locked: true, LockedUntil: 5, LockedBy: "party-1"}
	if member != wantMember {
		t.Fatalf("MemberReport(ann) = %+v, want %+v", member, wantMember)
	}
	remaining, err := index.Remaining("party-1")
	if err != nil || remaining != 5 {
		t.Fatalf("Remaining() = %d/%v, want 5", remaining, err)
	}
	ready, err := index.ReadyInDungeon("crypta", 10)
	if err != nil {
		t.Fatalf("ReadyInDungeon() failed: %v", err)
	}
	if len(ready) != 0 {
		t.Fatalf("ReadyInDungeon() = %+v, want no ready party while locked", ready)
	}
	stats := index.Stats()
	if stats.Locks != 1 || stats.Ready != 0 || stats.Locked != 1 || stats.LockRejects != 0 {
		t.Fatalf("stats = %+v, want one successful lockout", stats)
	}
}

func TestDungeonAdvanceUnlocksDueParty(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())
	mustRegisterDungeonParty(t, index, dungeonSeed("party-1", "crypta", "ann", "bob"))
	mustLockDungeonParty(t, index, "party-1")

	early, err := index.Advance(2)
	if err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if early.Clock != 2 || early.Activated != 0 || early.Buckets != 0 {
		t.Fatalf("Advance(2) = %+v, want the party still locked", early)
	}
	remaining, err := index.Remaining("party-1")
	if err != nil || remaining != 3 {
		t.Fatalf("Remaining() = %d/%v, want 3", remaining, err)
	}

	due, err := index.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if due.Clock != 5 || due.Activated != 1 || due.Buckets != 1 {
		t.Fatalf("Advance(5) = %+v, want one activated party from one due bucket", due)
	}
	status, err := index.Status("party-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if !status.Ready || status.ReadyAt != 5 || status.Locks != 1 {
		t.Fatalf("status = %+v, want the party ready again at tick 5", status)
	}
	member, err := index.MemberReport("ann")
	if err != nil {
		t.Fatalf("MemberReport(ann) failed: %v", err)
	}
	if member.Locked || member.LockedUntil != 0 || member.LockedBy != "" {
		t.Fatalf("MemberReport(ann) = %+v, want the member unlocked", member)
	}
	ready, err := index.ReadyInDungeon("crypta", 10)
	if err != nil {
		t.Fatalf("ReadyInDungeon() failed: %v", err)
	}
	wantReady := []impl.ReadyParty{{PartyID: "party-1", DungeonID: "crypta", ReadyAt: 5}}
	if !reflect.DeepEqual(ready, wantReady) {
		t.Fatalf("ReadyInDungeon() = %+v, want %+v", ready, wantReady)
	}

	again := mustLockDungeonParty(t, index, "party-1")
	if again.Clock != 5 || again.ReadyAt != 10 || again.Locks != 2 || again.Order != 2 {
		t.Fatalf("second lock = %+v, want lockout until tick 10", again)
	}
}

func TestDungeonMemberIndexBlocksCrossPartyLock(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())
	mustRegisterDungeonParty(t, index, dungeonSeed("party-1", "crypta", "ann", "bob"))
	mustRegisterDungeonParty(t, index, dungeonSeed("party-2", "crypta", "bob", "cid"))

	mustLockDungeonParty(t, index, "party-1")
	if _, err := index.Lock("party-2"); !errors.Is(err, impl.ErrMemberBusy) {
		t.Fatalf("Lock(party-2) = %v, want %v while bob is held", err, impl.ErrMemberBusy)
	}
	status, err := index.Status("party-2")
	if err != nil {
		t.Fatalf("Status(party-2) failed: %v", err)
	}
	if !status.Ready || status.ReadyAt != 0 {
		t.Fatalf("status = %+v, want party-2 still ready after the rejected lock", status)
	}
	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	second := mustLockDungeonParty(t, index, "party-2")
	if second.ReadyAt != 10 || second.Locks != 1 {
		t.Fatalf("second lock = %+v, want party-2 locked until tick 10", second)
	}
	member, err := index.MemberReport("bob")
	if err != nil {
		t.Fatalf("MemberReport(bob) failed: %v", err)
	}
	wantMember := impl.MemberStamp{MemberID: "bob", Parties: 2, Locked: true, LockedUntil: 10, LockedBy: "party-2"}
	if member != wantMember {
		t.Fatalf("MemberReport(bob) = %+v, want %+v", member, wantMember)
	}
	stats := index.Stats()
	if stats.Locks != 2 || stats.LockRejects != 1 {
		t.Fatalf("stats = %+v, want two locks and one reject", stats)
	}
}

func TestDungeonRegisterRejectsDuplicatePartyAndInvalidMember(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())
	mustRegisterDungeonParty(t, index, dungeonSeed("party-1", "crypta", "ann", "bob"))

	if _, err := index.RegisterParty(dungeonSeed("party-1", "crypta", "ann")); !errors.Is(err, impl.ErrPartyExists) {
		t.Fatalf("RegisterParty(duplicate) = %v, want %v", err, impl.ErrPartyExists)
	}
	if _, err := index.RegisterParty(dungeonSeed("", "crypta", "ann")); !errors.Is(err, impl.ErrInvalidParty) {
		t.Fatalf("RegisterParty(empty party) = %v, want %v", err, impl.ErrInvalidParty)
	}
	if _, err := index.RegisterParty(dungeonSeed("party-2", "BAD DUNGEON", "ann")); !errors.Is(err, impl.ErrInvalidDungeon) {
		t.Fatalf("RegisterParty(bad dungeon) = %v, want %v", err, impl.ErrInvalidDungeon)
	}
	if _, err := index.RegisterParty(dungeonSeed("party-2", "crypta")); !errors.Is(err, impl.ErrInvalidMember) {
		t.Fatalf("RegisterParty(no members) = %v, want %v", err, impl.ErrInvalidMember)
	}
	if _, err := index.RegisterParty(dungeonSeed("party-2", "crypta", "eve", "eve")); !errors.Is(err, impl.ErrMemberDuplicate) {
		t.Fatalf("RegisterParty(duplicate member) = %v, want %v", err, impl.ErrMemberDuplicate)
	}
	if _, err := index.RegisterParty(dungeonSeed("party-2", "crypta", "eve", "fay", "gus", "hal", "ivy")); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("RegisterParty(oversized roster) = %v, want %v", err, impl.ErrMemberLimit)
	}
	stats := index.Stats()
	if stats.Registrations != 1 || stats.Duplicates != 1 || stats.Invalid != 5 || stats.Tracked != 1 {
		t.Fatalf("stats = %+v, want one registration, one duplicate and five invalid attempts", stats)
	}
}

func TestDungeonLockRejectsBusyMemberAndUnknown(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())
	if _, err := index.Lock("party-9"); !errors.Is(err, impl.ErrPartyUnknown) {
		t.Fatalf("Lock(unknown) = %v, want %v", err, impl.ErrPartyUnknown)
	}
	mustRegisterDungeonParty(t, index, dungeonSeed("party-1", "crypta", "ann", "bob"))
	mustRegisterDungeonParty(t, index, dungeonSeed("party-2", "crypta", "bob", "cid"))
	mustLockDungeonParty(t, index, "party-1")
	if _, err := index.Lock("party-1"); !errors.Is(err, impl.ErrPartyLocked) {
		t.Fatalf("Lock(locked) = %v, want %v", err, impl.ErrPartyLocked)
	}
	if _, err := index.Lock("party-2"); !errors.Is(err, impl.ErrMemberBusy) {
		t.Fatalf("Lock(busy member) = %v, want %v", err, impl.ErrMemberBusy)
	}
	stats := index.Stats()
	if stats.Locks != 1 || stats.LockRejects != 3 || stats.Locked != 1 {
		t.Fatalf("stats = %+v, want one lock and three rejected attempts", stats)
	}
}

func TestDungeonAdvanceRejectsClockRegression(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())
	mustRegisterDungeonParty(t, index, dungeonSeed("party-1", "crypta", "ann"))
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

func TestDungeonCapacityRejectsAndRetireFrees(t *testing.T) {
	cfg := dungeonTestConfig()
	cfg.MaxTracked = 3
	index := impl.NewDungeonLockoutIndex(cfg)
	mustRegisterDungeonParty(t, index, dungeonSeed("party-1", "crypta", "ann"))
	mustRegisterDungeonParty(t, index, dungeonSeed("party-2", "crypta", "bob"))
	mustRegisterDungeonParty(t, index, dungeonSeed("party-3", "vault", "cid"))

	if _, err := index.RegisterParty(dungeonSeed("party-4", "vault", "dee")); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("RegisterParty(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	stamp, err := index.Retire("party-1")
	if err != nil {
		t.Fatalf("Retire() failed: %v", err)
	}
	want := impl.PartyStamp{
		PartyID:   "party-1",
		DungeonID: "crypta",
		Members:   1,
		Sequence:  1,
		ReadyAt:   0,
		Ready:     true,
		Locks:     0,
	}
	if stamp != want {
		t.Fatalf("Retire() = %+v, want %+v", stamp, want)
	}
	fourth := mustRegisterDungeonParty(t, index, dungeonSeed("party-4", "vault", "dee"))
	if fourth.Sequence != 4 {
		t.Fatalf("fourth registration = %+v, want sequence 4", fourth)
	}
	compacted, err := index.Compact()
	if err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	if compacted.Freed != 1 || compacted.Remaining != 0 || compacted.Tracked != 3 {
		t.Fatalf("Compact() = %+v, want one retired shell freed", compacted)
	}
	if got := index.Capacity(); got != 3 {
		t.Fatalf("Capacity() = %d, want 3", got)
	}
	if got := index.Stats().Compactions; got != 1 {
		t.Fatalf("Stats().Compactions = %d, want 1", got)
	}
}

func TestDungeonRetireThenCompactFreesShells(t *testing.T) {
	cfg := dungeonTestConfig()
	cfg.CompactBatch = 1
	index := impl.NewDungeonLockoutIndex(cfg)
	mustRegisterDungeonParty(t, index, dungeonSeed("party-1", "crypta", "ann"))
	mustRegisterDungeonParty(t, index, dungeonSeed("party-2", "crypta", "bob"))
	mustRegisterDungeonParty(t, index, dungeonSeed("party-3", "vault", "cid"))
	if _, err := index.Retire("party-1"); err != nil {
		t.Fatalf("Retire(party-1) failed: %v", err)
	}
	if _, err := index.Retire("party-2"); err != nil {
		t.Fatalf("Retire(party-2) failed: %v", err)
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
	if _, err := index.Retire("party-1"); !errors.Is(err, impl.ErrPartyUnknown) {
		t.Fatalf("Retire(retired) = %v, want %v", err, impl.ErrPartyUnknown)
	}
	if _, err := index.ReadyInDungeon("crypta", 10); !errors.Is(err, impl.ErrDungeonUnknown) {
		t.Fatalf("ReadyInDungeon(crypta) = %v, want %v after both parties retired", err, impl.ErrDungeonUnknown)
	}
	if _, err := index.MemberReport("ann"); !errors.Is(err, impl.ErrMemberUnknown) {
		t.Fatalf("MemberReport(ann) = %v, want %v after the party retired", err, impl.ErrMemberUnknown)
	}
	stats := index.Stats()
	if stats.Retired != 2 || stats.Compactions != 2 || stats.Tracked != 1 {
		t.Fatalf("stats = %+v, want two retirements and two compactions", stats)
	}
}

func TestDungeonSnapshotRestoreKeepsLockouts(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())
	mustRegisterDungeonParty(t, index, dungeonSeed("party-1", "crypta", "ann", "bob"))
	mustRegisterDungeonParty(t, index, dungeonSeed("party-2", "crypta", "cid"))
	mustLockDungeonParty(t, index, "party-1")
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
	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	mustLockDungeonParty(t, index, "party-2")
	mustRegisterDungeonParty(t, index, dungeonSeed("party-3", "vault", "dee"))
	if _, err := index.Retire("party-1"); err != nil {
		t.Fatalf("Retire(party-1) failed: %v", err)
	}

	if err := index.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := index.Clock(); got != 2 {
		t.Fatalf("Clock() after restore = %d, want 2", got)
	}
	if count := index.TrackedCount(); count != 2 {
		t.Fatalf("TrackedCount() after restore = %d, want 2", count)
	}
	if _, err := index.Status("party-3"); !errors.Is(err, impl.ErrPartyUnknown) {
		t.Fatalf("Status(party-3) after restore = %v, want unknown", err)
	}
	status, err := index.Status("party-1")
	if err != nil {
		t.Fatalf("Status(party-1) after restore failed: %v", err)
	}
	want := impl.PartyStamp{
		PartyID:   "party-1",
		DungeonID: "crypta",
		Members:   2,
		Sequence:  1,
		ReadyAt:   5,
		Ready:     false,
		Locks:     1,
	}
	if status != want {
		t.Fatalf("status = %+v, want %+v", status, want)
	}
	member, err := index.MemberReport("ann")
	if err != nil {
		t.Fatalf("MemberReport(ann) failed: %v", err)
	}
	wantMember := impl.MemberStamp{MemberID: "ann", Parties: 1, Locked: true, LockedUntil: 5, LockedBy: "party-1"}
	if member != wantMember {
		t.Fatalf("MemberReport(ann) = %+v, want %+v", member, wantMember)
	}
	free, err := index.MemberReport("cid")
	if err != nil {
		t.Fatalf("MemberReport(cid) failed: %v", err)
	}
	wantFree := impl.MemberStamp{MemberID: "cid", Parties: 1, Locked: false, LockedUntil: 0, LockedBy: ""}
	if free != wantFree {
		t.Fatalf("MemberReport(cid) = %+v, want %+v", free, wantFree)
	}

	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) after restore failed: %v", err)
	}
	again := mustLockDungeonParty(t, index, "party-1")
	if again.Clock != 5 || again.ReadyAt != 10 || again.Locks != 2 || again.Order != 2 {
		t.Fatalf("lock after restore = %+v, want the restored lockout to continue", again)
	}
	stats := index.Stats()
	if stats.Restores != 1 || stats.Locks != 2 || stats.Clock != 5 || stats.Tracked != 2 {
		t.Fatalf("stats = %+v, want one restore and the restored lockouts", stats)
	}
	if err := index.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := index.Clock(); got != 5 {
		t.Fatalf("Clock() after broken restore = %d, want the previous state kept", got)
	}
}

func TestDungeonConcurrentDistinctLocks(t *testing.T) {
	index := impl.NewDungeonLockoutIndex(dungeonTestConfig())

	const workers = 32
	for i := 0; i < workers; i++ {
		mustRegisterDungeonParty(t, index, dungeonSeed(
			fmt.Sprintf("party-%02d", i),
			"arena",
			fmt.Sprintf("member-%02d", i),
		))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := index.Lock(fmt.Sprintf("party-%02d", i)); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct lock failed: %v", err)
	}

	stats := index.Stats()
	if stats.Locks != workers || stats.Locked != workers || stats.Ready != 0 || stats.Tracked != workers || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want %d independent lockouts", stats, workers)
	}
	for i := 0; i < workers; i++ {
		status, err := index.Status(fmt.Sprintf("party-%02d", i))
		if err != nil {
			t.Fatalf("Status(party-%02d) failed: %v", i, err)
		}
		if status.Ready || status.ReadyAt != 5 || status.Locks != 1 {
			t.Fatalf("status = %+v, want one lockout until tick 5", status)
		}
		member, err := index.MemberReport(fmt.Sprintf("member-%02d", i))
		if err != nil {
			t.Fatalf("MemberReport(member-%02d) failed: %v", i, err)
		}
		if !member.Locked || member.LockedUntil != 5 || member.LockedBy != fmt.Sprintf("party-%02d", i) {
			t.Fatalf("member = %+v, want the member held by its own party", member)
		}
	}
	due, err := index.NextDue()
	if err != nil {
		t.Fatalf("NextDue() failed: %v", err)
	}
	if due.PartyID != "party-00" || due.ReadyAt != 5 || due.Sequence != 1 {
		t.Fatalf("NextDue() = %+v, want the first registered party at tick 5", due)
	}
}

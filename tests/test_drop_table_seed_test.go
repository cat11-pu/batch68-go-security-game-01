package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-drop-table-seed"
)

func testDropConfig() impl.DropConfig {
	return impl.DropConfig{
		MaxTables:  4,
		MaxEntries: 8,
		MaxBatch:   16,
	}
}

func standardLoot() []impl.LootEntry {
	return []impl.LootEntry{
		{ItemID: "blade", Weight: 1},
		{ItemID: "shield", Weight: 3},
		{ItemID: "gem", Weight: 6},
	}
}

func defineTable(t *testing.T, s *impl.DropTableSet, id string, seed uint64, entries []impl.LootEntry) {
	t.Helper()
	if err := s.DefineTable(id, seed, entries); err != nil {
		t.Fatalf("DefineTable(%q, %d): %v", id, seed, err)
	}
}

func dropOne(t *testing.T, s *impl.DropTableSet, table string) impl.DropResult {
	t.Helper()
	result, err := s.Drop(table)
	if err != nil {
		t.Fatalf("Drop(%q): %v", table, err)
	}
	return result
}

func itemDeclared(entries []impl.LootEntry, itemID string) bool {
	for _, entry := range entries {
		if entry.ItemID == itemID {
			return true
		}
	}
	return false
}

func TestDropSetAdoptsConfiguredBounds(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())
	want := impl.DropConfig{
		MaxTables:  6,
		MaxEntries: 4,
		MaxBatch:   8,
	}
	if err := s.Configure(want); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := s.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if stats := s.Stats(); stats.Tables != 0 || stats.Entries != 0 || stats.Drops != 0 {
		t.Fatalf("Stats() = %+v, want an empty set", stats)
	}
}

func TestTableDefinitionFixesEntryWeights(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())
	defineTable(t, s, "raid", 42, standardLoot())

	if got := s.Entries("raid"); !reflect.DeepEqual(got, standardLoot()) {
		t.Fatalf("Entries = %+v, want the declared entries", got)
	}
	if seed, ok := s.Seed("raid"); !ok || seed != 42 {
		t.Fatalf("Seed = %d/%v, want 42", seed, ok)
	}
	if position, ok := s.Position("raid"); !ok || position != 0 {
		t.Fatalf("Position = %d/%v, want 0", position, ok)
	}
	stats := s.Stats()
	if stats.Tables != 1 || stats.Entries != 3 || stats.Drops != 0 {
		t.Fatalf("Stats() = %+v, want one table with three entries", stats)
	}
}

func TestTableListReportsDeclaredTables(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())
	defineTable(t, s, "raid", 1, standardLoot())
	defineTable(t, s, "arena", 2, standardLoot())

	if got := s.Tables(); !reflect.DeepEqual(got, []string{"arena", "raid"}) {
		t.Fatalf("Tables() = %v, want a sorted identifier list", got)
	}
	stats := s.Stats()
	if stats.Tables != 2 || stats.Entries != 6 {
		t.Fatalf("Stats() = %+v, want two tables with six entries", stats)
	}
}

func TestDropReturnsDeclaredItemAndAdvancesPosition(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())
	defineTable(t, s, "raid", 42, standardLoot())

	first := dropOne(t, s, "raid")
	if first.Table != "raid" || first.Position != 0 {
		t.Fatalf("first drop = %+v, want position 0 on raid", first)
	}
	if !itemDeclared(standardLoot(), first.ItemID) {
		t.Fatalf("first drop issued %q, which is not a declared item", first.ItemID)
	}
	second := dropOne(t, s, "raid")
	if second.Position != 1 {
		t.Fatalf("second drop position = %d, want 1", second.Position)
	}
	if !itemDeclared(standardLoot(), second.ItemID) {
		t.Fatalf("second drop issued %q, which is not a declared item", second.ItemID)
	}
	stats := s.Stats()
	if stats.Drops != 2 || stats.RngSteps != 2 {
		t.Fatalf("Stats() = %+v, want two drops and two random steps", stats)
	}
}

func TestSameSeedProducesSameSequence(t *testing.T) {
	left := impl.NewDropTableSet(testDropConfig())
	right := impl.NewDropTableSet(testDropConfig())
	defineTable(t, left, "raid", 99, standardLoot())
	defineTable(t, right, "raid", 99, standardLoot())

	for i := 0; i < 6; i++ {
		a := dropOne(t, left, "raid")
		b := dropOne(t, right, "raid")
		if a != b {
			t.Fatalf("draw %d: left = %+v, right = %+v, want identical draws", i, a, b)
		}
		if a.Position != uint64(i) {
			t.Fatalf("draw %d position = %d, want %d", i, a.Position, i)
		}
	}
}

func TestBatchDrawsMatchSingleDraws(t *testing.T) {
	batchSet := impl.NewDropTableSet(testDropConfig())
	singleSet := impl.NewDropTableSet(testDropConfig())
	defineTable(t, batchSet, "raid", 7, standardLoot())
	defineTable(t, singleSet, "raid", 7, standardLoot())

	batch, err := batchSet.DropBatch("raid", 6)
	if err != nil {
		t.Fatalf("DropBatch: %v", err)
	}
	if len(batch) != 6 {
		t.Fatalf("DropBatch returned %d drops, want 6", len(batch))
	}
	for i := 0; i < 6; i++ {
		single := dropOne(t, singleSet, "raid")
		if batch[i] != single {
			t.Fatalf("batch draw %d = %+v, single draw = %+v, want identical draws", i, batch[i], single)
		}
	}
	stats := batchSet.Stats()
	if stats.Drops != 6 || stats.RngSteps != 6 || stats.Batches != 1 {
		t.Fatalf("Stats() = %+v, want six drops in one batch", stats)
	}
}

func TestTablesMaintainIndependentStreams(t *testing.T) {
	shared := impl.NewDropTableSet(testDropConfig())
	defineTable(t, shared, "raid", 1, standardLoot())
	defineTable(t, shared, "arena", 2, standardLoot())

	raidOnly := impl.NewDropTableSet(testDropConfig())
	defineTable(t, raidOnly, "raid", 1, standardLoot())
	arenaOnly := impl.NewDropTableSet(testDropConfig())
	defineTable(t, arenaOnly, "arena", 2, standardLoot())

	for i := 0; i < 6; i++ {
		fromSharedRaid := dropOne(t, shared, "raid")
		fromSharedArena := dropOne(t, shared, "arena")
		fromSoloRaid := dropOne(t, raidOnly, "raid")
		fromSoloArena := dropOne(t, arenaOnly, "arena")
		if fromSharedRaid != fromSoloRaid {
			t.Fatalf("draw %d: interleaved raid = %+v, solo raid = %+v", i, fromSharedRaid, fromSoloRaid)
		}
		if fromSharedArena != fromSoloArena {
			t.Fatalf("draw %d: interleaved arena = %+v, solo arena = %+v", i, fromSharedArena, fromSoloArena)
		}
	}
}

func TestDropRejectsUnknownTable(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())

	if _, err := s.Drop("missing"); !errors.Is(err, impl.ErrTableMissing) {
		t.Fatalf("Drop for an unknown table = %v, want ErrTableMissing", err)
	}
	if err := s.RemoveTable("missing"); !errors.Is(err, impl.ErrTableMissing) {
		t.Fatalf("RemoveTable for an unknown table = %v, want ErrTableMissing", err)
	}
	stats := s.Stats()
	if stats.Drops != 0 || stats.RngSteps != 0 || stats.Tables != 0 {
		t.Fatalf("Stats() = %+v, want an unchanged empty set", stats)
	}
}

func TestTableDefinitionRejectsBadEntries(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())
	cases := []struct {
		id      string
		entries []impl.LootEntry
		want    error
	}{
		{"", standardLoot(), impl.ErrInvalidArgument},
		{"raid", nil, impl.ErrEmptyTable},
		{"raid", []impl.LootEntry{{ItemID: "blade", Weight: 0}}, impl.ErrInvalidArgument},
		{"raid", []impl.LootEntry{{ItemID: "", Weight: 1}}, impl.ErrInvalidArgument},
		{"raid", []impl.LootEntry{{ItemID: "blade", Weight: 1}, {ItemID: "blade", Weight: 2}}, impl.ErrInvalidArgument},
	}
	for i, tc := range cases {
		if err := s.DefineTable(tc.id, 1, tc.entries); !errors.Is(err, tc.want) {
			t.Fatalf("case %d DefineTable(%q) = %v, want %v", i, tc.id, err, tc.want)
		}
	}
	if got := s.Entries("raid"); len(got) != 0 {
		t.Fatalf("Entries = %+v, want no table after rejected definitions", got)
	}
	if stats := s.Stats(); stats.Tables != 0 || stats.Entries != 0 {
		t.Fatalf("Stats() = %+v, want no registered tables", stats)
	}
}

func TestBatchRejectsOutOfRangeCount(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())
	defineTable(t, s, "raid", 42, standardLoot())

	for _, count := range []int{-1, 0, 17} {
		if _, err := s.DropBatch("raid", count); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("DropBatch(count=%d) = %v, want ErrInvalidArgument", count, err)
		}
	}
	stats := s.Stats()
	if stats.Drops != 0 || stats.RngSteps != 0 || stats.Batches != 0 {
		t.Fatalf("Stats() = %+v, want no issued drops", stats)
	}
}

func TestTableRegistryHoldsConfiguredNumberOfTables(t *testing.T) {
	cfg := testDropConfig()
	cfg.MaxTables = 2
	s := impl.NewDropTableSet(cfg)
	defineTable(t, s, "raid", 1, standardLoot())
	defineTable(t, s, "arena", 2, standardLoot())

	if err := s.DefineTable("vault", 3, standardLoot()); !errors.Is(err, impl.ErrTableLimit) {
		t.Fatalf("DefineTable past the table limit = %v, want ErrTableLimit", err)
	}
	stats := s.Stats()
	if stats.Tables != 2 || stats.Entries != 6 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two tables and one rejection", stats)
	}
}

func TestDropConsumesOneRandomStep(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())
	defineTable(t, s, "raid", 42, standardLoot())

	first := dropOne(t, s, "raid")
	if first.Position != 0 {
		t.Fatalf("first drop position = %d, want 0", first.Position)
	}
	stats := s.Stats()
	if stats.Drops != 1 || stats.RngSteps != 1 {
		t.Fatalf("Stats() = %+v, want one drop and one random step", stats)
	}

	batch, err := s.DropBatch("raid", 4)
	if err != nil {
		t.Fatalf("DropBatch: %v", err)
	}
	if len(batch) != 4 {
		t.Fatalf("DropBatch returned %d drops, want 4", len(batch))
	}
	stats = s.Stats()
	if stats.Drops != 5 || stats.RngSteps != 5 || stats.Batches != 1 {
		t.Fatalf("Stats() = %+v, want five drops and five random steps", stats)
	}
	if position, ok := s.Position("raid"); !ok || position != 5 {
		t.Fatalf("Position = %d/%v, want 5", position, ok)
	}
}

func TestCheckpointKeepsDeclaredTables(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())
	defineTable(t, s, "raid", 42, standardLoot())
	defineTable(t, s, "arena", 77, standardLoot())
	for i := 0; i < 3; i++ {
		dropOne(t, s, "raid")
	}
	for i := 0; i < 2; i++ {
		dropOne(t, s, "arena")
	}

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewDropTableSet(testDropConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	if got := fresh.Tables(); !reflect.DeepEqual(got, []string{"arena", "raid"}) {
		t.Fatalf("Tables() after restore = %v, want the declared identifiers", got)
	}
	if got := fresh.Entries("raid"); !reflect.DeepEqual(got, standardLoot()) {
		t.Fatalf("Entries after restore = %+v, want the declared entries", got)
	}
	if seed, ok := fresh.Seed("arena"); !ok || seed != 77 {
		t.Fatalf("Seed after restore = %d/%v, want 77", seed, ok)
	}
	if position, ok := fresh.Position("raid"); !ok || position != 3 {
		t.Fatalf("Position after restore = %d/%v, want 3", position, ok)
	}
	stats := fresh.Stats()
	if stats.Tables != 2 || stats.Drops != 5 || stats.RngSteps != 5 {
		t.Fatalf("Stats() after restore = %+v, want two tables and five drops", stats)
	}

	result, err := fresh.Drop("raid")
	if err != nil {
		t.Fatalf("Drop after restore: %v", err)
	}
	if result.Table != "raid" || result.Position != 3 {
		t.Fatalf("Drop after restore = %+v, want position 3 on raid", result)
	}
	if !itemDeclared(standardLoot(), result.ItemID) {
		t.Fatalf("Drop after restore issued %q, which is not a declared item", result.ItemID)
	}
}

func TestCheckpointRejectsUnreadableDropPayload(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())
	defineTable(t, s, "raid", 42, standardLoot())
	dropOne(t, s, "raid")
	dropOne(t, s, "raid")

	good, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(good) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a non-empty payload", len(good))
	}
	truncated := append([]byte(nil), good[:len(good)-1]...)

	payloads := [][]byte{
		nil,
		{},
		[]byte("{"),
		[]byte("not a snapshot"),
		truncated,
	}
	for i, payload := range payloads {
		if err := s.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrBadSnapshot", i, len(payload), err)
		}
		if position, ok := s.Position("raid"); !ok || position != 2 {
			t.Fatalf("Position after rejected payload %d = %d/%v, want 2 unchanged", i, position, ok)
		}
	}
}

func TestConcurrentDropsAcrossTables(t *testing.T) {
	s := impl.NewDropTableSet(testDropConfig())
	ids := []string{"a", "b", "c", "d"}
	for i, id := range ids {
		defineTable(t, s, id, uint64(i+1), standardLoot())
	}

	results := make([][]impl.DropResult, len(ids))
	failures := make([]error, len(ids))
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			var issued []impl.DropResult
			for n := 0; n < 5; n++ {
				result, err := s.Drop(ids[index])
				if err != nil {
					failures[index] = err
					return
				}
				issued = append(issued, result)
			}
			results[index] = issued
		}(i)
	}
	wg.Wait()

	for i, id := range ids {
		if failures[i] != nil {
			t.Fatalf("Drop(%q): %v", id, failures[i])
		}
		if len(results[i]) != 5 {
			t.Fatalf("Drop(%q) issued %d drops, want 5", id, len(results[i]))
		}
		seen := make(map[uint64]bool)
		for _, result := range results[i] {
			if result.Table != id || !itemDeclared(standardLoot(), result.ItemID) {
				t.Fatalf("Drop(%q) = %+v, want a declared item", id, result)
			}
			seen[result.Position] = true
		}
		if len(seen) != 5 {
			t.Fatalf("Drop(%q) produced %d distinct positions, want 5", id, len(seen))
		}
	}
	stats := s.Stats()
	if stats.Drops != 20 || stats.RngSteps != 20 {
		t.Fatalf("Stats() = %+v, want twenty drops and twenty random steps", stats)
	}
}

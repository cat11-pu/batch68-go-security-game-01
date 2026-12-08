package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-dev-01"
)

var dungeonCfg = impl.DungeonConfig{
	Seed:          42,
	Version:       1,
	Width:         5,
	Height:        4,
	RoomCount:     8,
	BranchCount:   4,
	KeyCount:      1,
	AttemptBudget: 3,
}

func mustNewDungeon(t *testing.T, cfg impl.DungeonConfig) *impl.ProceduralDungeonGraph {
	t.Helper()
	graph, err := impl.NewProceduralDungeonGraph(cfg)
	if err != nil {
		t.Fatalf("NewProceduralDungeonGraph failed: %v", err)
	}
	return graph
}

func mustGenerateDungeon(t *testing.T, graph *impl.ProceduralDungeonGraph) impl.DungeonLayout {
	t.Helper()
	layout, err := graph.Generate()
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	return layout
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.DungeonConfig{
		{Seed: 1, Version: 0, Width: 5, Height: 4, RoomCount: 6},
		{Seed: 1, Version: 1, Width: 1, Height: 4, RoomCount: 6},
		{Seed: 1, Version: 1, Width: 5, Height: 1, RoomCount: 6},
		{Seed: 1, Version: 1, Width: 3, Height: 3, RoomCount: 3, KeyCount: 1},
		{Seed: 1, Version: 1, Width: 3, Height: 3, RoomCount: 9, BranchCount: 1, KeyCount: 4},
		{Seed: 1, Version: 1, Width: 3, Height: 3, RoomCount: 4, BranchCount: -1},
		{Seed: 1, Version: 1, Width: 3, Height: 3, RoomCount: 4, AttemptBudget: -2},
	}
	for _, cfg := range cases {
		if _, err := impl.NewProceduralDungeonGraph(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestGenerateCommitsEntryToBossLayout(t *testing.T) {
	graph := mustNewDungeon(t, dungeonCfg)
	if _, ok := graph.Layout(); ok {
		t.Fatal("Layout reported a committed layout before Generate")
	}
	layout := mustGenerateDungeon(t, graph)
	if len(layout.Rooms) != dungeonCfg.RoomCount+dungeonCfg.BranchCount {
		t.Fatalf("room count = %d, want %d", len(layout.Rooms), dungeonCfg.RoomCount+dungeonCfg.BranchCount)
	}
	if layout.Rooms[0].Kind != impl.RoomEntry {
		t.Fatalf("first room kind = %v, want entry", layout.Rooms[0].Kind)
	}
	boss, ok := findRoom(layout.Rooms, layout.Path[len(layout.Path)-1])
	if !ok || boss.Kind != impl.RoomBoss {
		t.Fatalf("path endpoint = %+v/%v, want the boss room", boss, ok)
	}
	if len(layout.Path) != dungeonCfg.RoomCount || layout.Path[0] != 0 {
		t.Fatalf("path = %v, want %d rooms starting at room 0", layout.Path, dungeonCfg.RoomCount)
	}
	committed, ok := graph.Layout()
	if !ok {
		t.Fatal("Layout did not report the committed layout after Generate")
	}
	if committed.Digest == "" || graph.Digest() != committed.Digest {
		t.Fatalf("digest = %q/%q, want a non-empty committed digest", committed.Digest, graph.Digest())
	}
}

func TestSameSeedAndVersionIsDeterministic(t *testing.T) {
	first := mustGenerateDungeon(t, mustNewDungeon(t, dungeonCfg))
	second := mustGenerateDungeon(t, mustNewDungeon(t, dungeonCfg))
	if first.Digest != second.Digest {
		t.Fatalf("digest = %q and %q, want identical layouts", first.Digest, second.Digest)
	}
	if !reflect.DeepEqual(first.Rooms, second.Rooms) {
		t.Fatal("room tables differ for the same seed and version")
	}
	if !reflect.DeepEqual(first.Edges, second.Edges) {
		t.Fatal("edge tables differ for the same seed and version")
	}
	if !reflect.DeepEqual(first.Path, second.Path) {
		t.Fatal("critical paths differ for the same seed and version")
	}
}

func TestSeedOrVersionChangesDigest(t *testing.T) {
	base := mustGenerateDungeon(t, mustNewDungeon(t, dungeonCfg))
	otherSeed := dungeonCfg
	otherSeed.Seed = 43
	otherVersion := dungeonCfg
	otherVersion.Version = 2
	seedLayout := mustGenerateDungeon(t, mustNewDungeon(t, otherSeed))
	versionLayout := mustGenerateDungeon(t, mustNewDungeon(t, otherVersion))
	if base.Digest == seedLayout.Digest {
		t.Fatalf("digest %q unchanged after changing the seed", base.Digest)
	}
	if base.Digest == versionLayout.Digest {
		t.Fatalf("digest %q unchanged after changing the generator version", base.Digest)
	}
}

func TestPathEdgesArePresent(t *testing.T) {
	graph := mustNewDungeon(t, dungeonCfg)
	layout := mustGenerateDungeon(t, graph)
	present := make(map[[2]int]bool, len(layout.Edges))
	for _, edge := range layout.Edges {
		present[[2]int{edge.From, edge.To}] = true
		present[[2]int{edge.To, edge.From}] = true
	}
	for index := 1; index < len(layout.Path); index++ {
		pair := [2]int{layout.Path[index-1], layout.Path[index]}
		if !present[pair] {
			t.Fatalf("path step %v has no matching edge", pair)
		}
	}
}

func TestKeyAndLockQuotaFilled(t *testing.T) {
	layout := mustGenerateDungeon(t, mustNewDungeon(t, dungeonCfg))
	keys := 0
	locks := 0
	for _, room := range layout.Rooms {
		switch room.Kind {
		case impl.RoomKey:
			keys++
			if room.KeyFor != -1 {
				t.Fatalf("key room %d has KeyFor %d, want -1", room.ID, room.KeyFor)
			}
		case impl.RoomLock:
			locks++
			key, ok := findRoom(layout.Rooms, room.KeyFor)
			if !ok || key.Kind != impl.RoomKey {
				t.Fatalf("lock room %d points at %d, want a key room", room.ID, room.KeyFor)
			}
		}
	}
	if keys != dungeonCfg.KeyCount || locks != dungeonCfg.KeyCount {
		t.Fatalf("keys/locks = %d/%d, want %d/%d", keys, locks, dungeonCfg.KeyCount, dungeonCfg.KeyCount)
	}
}

func TestBranchRoomsAttachOnceAndUseFreeCells(t *testing.T) {
	layout := mustGenerateDungeon(t, mustNewDungeon(t, dungeonCfg))
	cells := make(map[impl.Cell]bool, len(layout.Rooms))
	for _, room := range layout.Rooms {
		if cells[room.At] {
			t.Fatalf("cell %+v is used by more than one room", room.At)
		}
		cells[room.At] = true
	}
	branches := 0
	for _, room := range layout.Rooms {
		if room.Kind != impl.RoomBranch {
			continue
		}
		branches++
		if room.ID < dungeonCfg.RoomCount {
			t.Fatalf("branch room id %d overlaps the critical path ids", room.ID)
		}
		degree := 0
		for _, edge := range layout.Edges {
			if edge.From == room.ID || edge.To == room.ID {
				degree++
			}
		}
		if degree != 1 {
			t.Fatalf("branch room %d degree = %d, want 1", room.ID, degree)
		}
	}
	if branches != dungeonCfg.BranchCount {
		t.Fatalf("branch rooms = %d, want %d", branches, dungeonCfg.BranchCount)
	}
}

func TestQuotaRemainingIsZeroAfterFullGeneration(t *testing.T) {
	graph := mustNewDungeon(t, dungeonCfg)
	mustGenerateDungeon(t, graph)
	remaining := graph.QuotaRemaining()
	if len(remaining) != 6 {
		t.Fatalf("quota length = %d, want 6", len(remaining))
	}
	for kind, value := range remaining {
		if value != 0 {
			t.Fatalf("quota[%d] = %d, want 0", kind, value)
		}
	}
}

func TestVerifyAcceptsCommittedLayout(t *testing.T) {
	graph := mustNewDungeon(t, dungeonCfg)
	mustGenerateDungeon(t, graph)
	if err := graph.Verify(); err != nil {
		t.Fatalf("Verify failed on a committed layout: %v", err)
	}
	room, ok := graph.Room(0)
	if !ok || room.Kind != impl.RoomEntry {
		t.Fatalf("Room(0) = %+v/%v, want the entry room", room, ok)
	}
	if _, ok := graph.Room(999); ok {
		t.Fatal("Room(999) reported a room that was never generated")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	graph := mustNewDungeon(t, dungeonCfg)
	layout := mustGenerateDungeon(t, graph)
	data, err := graph.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := mustNewDungeon(t, dungeonCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredLayout, ok := restored.Layout()
	if !ok {
		t.Fatal("restored graph did not report a committed layout")
	}
	if !reflect.DeepEqual(restoredLayout, layout) {
		t.Fatal("restored layout differs from the generated layout")
	}
	if restored.AttemptsUsed() != graph.AttemptsUsed() {
		t.Fatalf("attempts = %d/%d, want the same value", restored.AttemptsUsed(), graph.AttemptsUsed())
	}
	replayed := mustGenerateDungeon(t, restored)
	if replayed.Digest != layout.Digest {
		t.Fatalf("digest after restore and regeneration = %q, want %q", replayed.Digest, layout.Digest)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	graph := mustNewDungeon(t, dungeonCfg)
	layout := mustGenerateDungeon(t, graph)
	for _, data := range [][]byte{nil, []byte("{"), []byte(`{"Config":{"Version":0}}`)} {
		if err := graph.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", string(data), err)
		}
	}
	committed, ok := graph.Layout()
	if !ok || committed.Digest != layout.Digest {
		t.Fatal("a rejected restore changed the committed layout")
	}
}

func TestBranchExhaustionDegradesToSingleChain(t *testing.T) {
	cfg := impl.DungeonConfig{
		Seed:          7,
		Version:       1,
		Width:         3,
		Height:        2,
		RoomCount:     4,
		BranchCount:   4,
		KeyCount:      0,
		AttemptBudget: 1,
	}
	graph := mustNewDungeon(t, cfg)
	layout := mustGenerateDungeon(t, graph)
	if !layout.Degraded {
		t.Fatal("layout was not marked degraded after the branch budget was exhausted")
	}
	if len(layout.Rooms) != cfg.RoomCount || len(layout.Edges) != cfg.RoomCount-1 {
		t.Fatalf("degraded rooms/edges = %d/%d, want %d/%d", len(layout.Rooms), len(layout.Edges), cfg.RoomCount, cfg.RoomCount-1)
	}
	if remaining := graph.QuotaRemaining(); remaining[impl.RoomBranch] != cfg.BranchCount {
		t.Fatalf("branch quota remaining = %d, want %d", remaining[impl.RoomBranch], cfg.BranchCount)
	}
	if err := graph.Verify(); err != nil {
		t.Fatalf("Verify rejected the degraded single chain: %v", err)
	}
	if graph.Stats().Degrades != 1 {
		t.Fatalf("degrades = %d, want 1", graph.Stats().Degrades)
	}
}

func TestZeroAttemptBudgetDegradesInsteadOfRejecting(t *testing.T) {
	cfg := impl.DungeonConfig{
		Seed:          9,
		Version:       1,
		Width:         3,
		Height:        2,
		RoomCount:     4,
		BranchCount:   4,
		KeyCount:      0,
		AttemptBudget: 0,
	}
	graph := mustNewDungeon(t, cfg)
	layout := mustGenerateDungeon(t, graph)
	if !layout.Degraded || len(layout.Rooms) != cfg.RoomCount {
		t.Fatalf("layout = %+v, want a degraded chain with %d rooms", layout, cfg.RoomCount)
	}
	if graph.Stats().Rejections != 0 {
		t.Fatalf("rejections = %d, want 0", graph.Stats().Rejections)
	}
}

func TestLayoutIsEmptyBeforeGeneration(t *testing.T) {
	graph := mustNewDungeon(t, dungeonCfg)
	if _, ok := graph.Layout(); ok {
		t.Fatal("Layout reported a layout before Generate")
	}
	if graph.Digest() != "" {
		t.Fatalf("digest = %q, want empty", graph.Digest())
	}
	if err := graph.Verify(); !errors.Is(err, impl.ErrNotGenerated) {
		t.Fatalf("Verify error = %v, want ErrNotGenerated", err)
	}
	if graph.Edges() != nil || graph.CriticalPath() != nil {
		t.Fatal("Edges or CriticalPath returned data before Generate")
	}
	if got := graph.QuotaRemaining(); len(got) != 6 {
		t.Fatalf("quota length = %d, want 6", len(got))
	}
	if _, ok := graph.Room(0); ok {
		t.Fatal("Room(0) reported a room before Generate")
	}
}

func TestConcurrentGenerationsAreConsistent(t *testing.T) {
	graph := mustNewDungeon(t, dungeonCfg)
	const workers = 6
	digests := make([]string, workers)
	errs := make([]error, workers)
	var wait sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			layout, err := graph.Generate()
			if err != nil {
				errs[index] = err
				return
			}
			digests[index] = layout.Digest
		}(worker)
	}
	wait.Add(1)
	go func() {
		defer wait.Done()
		for round := 0; round < 20; round++ {
			layout, ok := graph.Layout()
			if !ok {
				continue
			}
			if len(layout.Rooms) == 0 || layout.Digest == "" {
				errs[0] = errors.New("reader observed a partially committed layout")
				return
			}
		}
	}()
	wait.Wait()
	for index, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", index, err)
		}
	}
	for index := 1; index < workers; index++ {
		if digests[index] != digests[0] {
			t.Fatalf("worker %d digest = %q, want %q", index, digests[index], digests[0])
		}
	}
	if graph.Stats().Generations != workers {
		t.Fatalf("generations = %d, want %d", graph.Stats().Generations, workers)
	}
}

func findRoom(rooms []impl.Room, id int) (impl.Room, bool) {
	for _, room := range rooms {
		if room.ID == id {
			return room, true
		}
	}
	return impl.Room{}, false
}

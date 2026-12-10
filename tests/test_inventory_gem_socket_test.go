package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-inventory-gem-socket"
)

func testGemConfig() impl.Config {
	return impl.Config{
		MaxItems:   4,
		MaxSockets: 4,
		MaxGems:    8,
		MaxScan:    32,
	}
}

func newGemBoard(t *testing.T) *impl.GemBoard {
	t.Helper()
	return impl.NewGemBoard(testGemConfig())
}

func registerItem(t *testing.T, board *impl.GemBoard, itemID string, sockets int) impl.ItemView {
	t.Helper()
	view, err := board.RegisterItem(itemID, sockets)
	if err != nil {
		t.Fatalf("RegisterItem(%s, %d): %v", itemID, sockets, err)
	}
	return view
}

func registerGem(t *testing.T, board *impl.GemBoard, gemID, color string, grade int32) impl.GemView {
	t.Helper()
	view, err := board.RegisterGem(gemID, color, grade)
	if err != nil {
		t.Fatalf("RegisterGem(%s, %s, %d): %v", gemID, color, grade, err)
	}
	return view
}

func socketGem(t *testing.T, board *impl.GemBoard, itemID string, socket int, gemID string) impl.SocketReport {
	t.Helper()
	report, err := board.SocketGem(itemID, socket, gemID)
	if err != nil {
		t.Fatalf("SocketGem(%s, %d, %s): %v", itemID, socket, gemID, err)
	}
	return report
}

func TestNewGemBoardReportsEmptyBoard(t *testing.T) {
	board := newGemBoard(t)
	if got := board.Config(); got != testGemConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testGemConfig())
	}
	if got := board.Items(); len(got) != 0 {
		t.Fatalf("Items() = %v, want none", got)
	}
	if got := board.Gems(); len(got) != 0 {
		t.Fatalf("Gems() = %v, want none", got)
	}
	if view, ok := board.ItemInfo("blade"); ok || view.ID != "" {
		t.Fatalf("ItemInfo(blade) = %+v/%v, want an unknown item", view, ok)
	}
	if view, ok := board.GemInfo("ruby"); ok || view.ID != "" {
		t.Fatalf("GemInfo(ruby) = %+v/%v, want an unknown gem", view, ok)
	}
	if view, ok := board.GemAt("ruby"); ok || view.Gem != "" {
		t.Fatalf("GemAt(ruby) = %+v/%v, want no socket", view, ok)
	}
	if view, ok := board.SocketAt("blade", 0); ok || view.Item != "" {
		t.Fatalf("SocketAt(blade, 0) = %+v/%v, want an unknown item", view, ok)
	}
	if got := board.ItemSockets("blade"); len(got) != 0 {
		t.Fatalf("ItemSockets(blade) = %v, want none", got)
	}
	if got := board.GemsOfItem("blade"); len(got) != 0 {
		t.Fatalf("GemsOfItem(blade) = %v, want none", got)
	}
	if view, ok := board.ItemBonus("blade"); ok || view.Item != "" {
		t.Fatalf("ItemBonus(blade) = %+v/%v, want an unknown item", view, ok)
	}
	if got := board.SocketCount("blade"); got != 0 {
		t.Fatalf("SocketCount(blade) = %d, want 0", got)
	}
	if got := board.BoundCount(); got != 0 {
		t.Fatalf("BoundCount() = %d, want 0", got)
	}
	if got := board.ItemCount(); got != 0 {
		t.Fatalf("ItemCount() = %d, want 0", got)
	}
	if got := board.GemCount(); got != 0 {
		t.Fatalf("GemCount() = %d, want 0", got)
	}
	if got := board.LastSocket(); got != (impl.SocketReport{}) {
		t.Fatalf("LastSocket() = %+v, want zero", got)
	}
	if got := board.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := board.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := board.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	view := registerItem(t, board, "blade", 2)
	if view != (impl.ItemView{ID: "blade", Sockets: 2, Filled: 0, Sealed: false, Revision: 0}) {
		t.Fatalf("RegisterItem(blade, 2) = %+v, want two empty sockets", view)
	}
	if got := board.ItemCount(); got != 1 {
		t.Fatalf("ItemCount() = %d, want 1", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaring an item to leave the revision untouched", got)
	}
}

func TestConfigureAppliesNarrowBounds(t *testing.T) {
	cfg := testGemConfig()
	cfg.MaxItems = 1
	cfg.MaxGems = 1
	cfg.MaxSockets = 2
	board := impl.NewGemBoard(cfg)
	if err := board.Configure(impl.Config{MaxItems: 0, MaxSockets: 2, MaxGems: 1, MaxScan: 4}); !errors.Is(err, impl.ErrGemConfig) {
		t.Fatalf("Configure with a zero item bound = %v, want ErrGemConfig", err)
	}
	registerItem(t, board, "blade", 2)
	registerGem(t, board, "g1", "red", 1)
	if _, err := board.RegisterItem("helm", 1); !errors.Is(err, impl.ErrItemLimit) {
		t.Fatalf("RegisterItem past the item capacity = %v, want ErrItemLimit", err)
	}
	if _, err := board.RegisterGem("g2", "blue", 1); !errors.Is(err, impl.ErrGemLimit) {
		t.Fatalf("RegisterGem past the gem capacity = %v, want ErrGemLimit", err)
	}
	if err := board.Configure(testGemConfig()); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := board.Config(); got != testGemConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testGemConfig())
	}
	registerItem(t, board, "helm", 1)
	registerGem(t, board, "g2", "blue", 1)
	if got := board.ItemCount(); got != 2 {
		t.Fatalf("ItemCount() = %d, want 2 after widening", got)
	}
	if got := board.GemCount(); got != 2 {
		t.Fatalf("GemCount() = %d, want 2 after widening", got)
	}
	if got := board.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want registrations to leave the revision untouched", got)
	}
}

func TestRegisterItemValidatesSockets(t *testing.T) {
	cfg := testGemConfig()
	cfg.MaxItems = 2
	board := impl.NewGemBoard(cfg)
	if _, err := board.RegisterItem("", 1); !errors.Is(err, impl.ErrGemArgument) {
		t.Fatalf("RegisterItem with an empty id = %v, want ErrGemArgument", err)
	}
	if _, err := board.RegisterItem("zero", 0); !errors.Is(err, impl.ErrGemArgument) {
		t.Fatalf("RegisterItem with no sockets = %v, want ErrGemArgument", err)
	}
	if _, err := board.RegisterItem("wide", 5); !errors.Is(err, impl.ErrSocketRange) {
		t.Fatalf("RegisterItem past the socket bound = %v, want ErrSocketRange", err)
	}
	view := registerItem(t, board, "blade", 2)
	want := impl.ItemView{ID: "blade", Sockets: 2, Filled: 0, Sealed: false, Revision: 0}
	if view != want {
		t.Fatalf("RegisterItem(blade, 2) = %+v, want %+v", view, want)
	}
	if _, err := board.RegisterItem("blade", 1); !errors.Is(err, impl.ErrDuplicateItem) {
		t.Fatalf("repeated RegisterItem = %v, want ErrDuplicateItem", err)
	}
	registerItem(t, board, "helm", 1)
	if _, err := board.RegisterItem("boots", 1); !errors.Is(err, impl.ErrItemLimit) {
		t.Fatalf("RegisterItem past the item capacity = %v, want ErrItemLimit", err)
	}
	if got := board.ItemCount(); got != 2 {
		t.Fatalf("ItemCount() = %d, want 2", got)
	}
	if got := board.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestRegisterGemValidatesSpec(t *testing.T) {
	cfg := testGemConfig()
	cfg.MaxGems = 2
	board := impl.NewGemBoard(cfg)
	if _, err := board.RegisterGem("", "red", 1); !errors.Is(err, impl.ErrGemArgument) {
		t.Fatalf("RegisterGem with an empty id = %v, want ErrGemArgument", err)
	}
	if _, err := board.RegisterGem("ruby", "", 1); !errors.Is(err, impl.ErrGemArgument) {
		t.Fatalf("RegisterGem with an empty colour = %v, want ErrGemArgument", err)
	}
	if _, err := board.RegisterGem("ruby", "red", 0); !errors.Is(err, impl.ErrGemArgument) {
		t.Fatalf("RegisterGem with a zero grade = %v, want ErrGemArgument", err)
	}
	view := registerGem(t, board, "ruby", "red", 3)
	if view != (impl.GemView{ID: "ruby", Color: "red", Grade: 3, Bound: false, Item: "", Socket: -1, Revision: 0}) {
		t.Fatalf("RegisterGem(ruby, red, 3) = %+v, want an unbound gem", view)
	}
	if _, err := board.RegisterGem("ruby", "blue", 1); !errors.Is(err, impl.ErrDuplicateGem) {
		t.Fatalf("repeated RegisterGem = %v, want ErrDuplicateGem", err)
	}
	registerGem(t, board, "sapphire", "blue", 5)
	if _, err := board.RegisterGem("emerald", "green", 4); !errors.Is(err, impl.ErrGemLimit) {
		t.Fatalf("RegisterGem past the gem capacity = %v, want ErrGemLimit", err)
	}
	if got := board.GemCount(); got != 2 {
		t.Fatalf("GemCount() = %d, want 2", got)
	}
	if got := board.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestSocketGemBindsGem(t *testing.T) {
	board := newGemBoard(t)
	registerItem(t, board, "blade", 2)
	registerGem(t, board, "ruby", "red", 3)
	report := socketGem(t, board, "blade", 0, "ruby")
	want := impl.SocketReport{Item: "blade", Socket: 0, Gem: "ruby", Color: "red", Grade: 3, Filled: 1, Bound: 1, Scanned: 1, Revision: 1}
	if report != want {
		t.Fatalf("SocketGem(blade, 0, ruby) = %+v, want %+v", report, want)
	}
	if view, ok := board.ItemInfo("blade"); !ok || view != (impl.ItemView{ID: "blade", Sockets: 2, Filled: 1, Sealed: false, Revision: 1}) {
		t.Fatalf("ItemInfo(blade) = %+v/%v, want one filled socket", view, ok)
	}
	if view, ok := board.GemInfo("ruby"); !ok || view != (impl.GemView{ID: "ruby", Color: "red", Grade: 3, Bound: true, Item: "blade", Socket: 0, Revision: 1}) {
		t.Fatalf("GemInfo(ruby) = %+v/%v, want the gem bound to blade", view, ok)
	}
	if view, ok := board.GemAt("ruby"); !ok || view != (impl.SocketView{Item: "blade", Index: 0, Gem: "ruby", Color: "red", Grade: 3}) {
		t.Fatalf("GemAt(ruby) = %+v/%v, want blade socket 0", view, ok)
	}
	if view, ok := board.SocketAt("blade", 0); !ok || view != (impl.SocketView{Item: "blade", Index: 0, Gem: "ruby", Color: "red", Grade: 3}) {
		t.Fatalf("SocketAt(blade, 0) = %+v/%v, want ruby", view, ok)
	}
	bonus, ok := board.ItemBonus("blade")
	if !ok || bonus.Item != "blade" || bonus.Sockets != 2 || bonus.Filled != 1 || bonus.TotalGrade != 3 {
		t.Fatalf("ItemBonus(blade) = %+v/%v, want one red gem worth three", bonus, ok)
	}
	if len(bonus.Colors) != 1 || bonus.Colors[0] != (impl.ColorCount{Color: "red", Count: 1}) {
		t.Fatalf("ItemBonus(blade).Colors = %+v, want one red", bonus.Colors)
	}
	if got := board.SocketCount("blade"); got != 1 {
		t.Fatalf("SocketCount(blade) = %d, want 1", got)
	}
	if got := board.BoundCount(); got != 1 {
		t.Fatalf("BoundCount() = %d, want 1", got)
	}
	if got := board.Stats().Socketed; got != 1 {
		t.Fatalf("Stats().Socketed = %d, want 1", got)
	}
	if got := board.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if got := board.LastSocket(); got != report {
		t.Fatalf("LastSocket() = %+v, want the accepted report", got)
	}
}

func TestSocketGemRejectsOccupiedAndBound(t *testing.T) {
	board := newGemBoard(t)
	registerItem(t, board, "blade", 2)
	registerGem(t, board, "ruby", "red", 3)
	registerGem(t, board, "sapphire", "blue", 5)
	socketGem(t, board, "blade", 0, "ruby")
	if _, err := board.SocketGem("blade", 0, "sapphire"); !errors.Is(err, impl.ErrSocketOccupied) {
		t.Fatalf("SocketGem into an occupied socket = %v, want ErrSocketOccupied", err)
	}
	if _, err := board.SocketGem("blade", 1, "ruby"); !errors.Is(err, impl.ErrGemBound) {
		t.Fatalf("SocketGem with a bound gem = %v, want ErrGemBound", err)
	}
	if _, err := board.SocketGem("ghost", 0, "sapphire"); !errors.Is(err, impl.ErrUnknownItem) {
		t.Fatalf("SocketGem on an unknown item = %v, want ErrUnknownItem", err)
	}
	if _, err := board.SocketGem("blade", 1, "phantom"); !errors.Is(err, impl.ErrUnknownGem) {
		t.Fatalf("SocketGem with an unknown gem = %v, want ErrUnknownGem", err)
	}
	if _, err := board.SocketGem("blade", 2, "sapphire"); !errors.Is(err, impl.ErrSocketRange) {
		t.Fatalf("SocketGem past the socket bound = %v, want ErrSocketRange", err)
	}
	if _, err := board.SocketGem("blade", -1, "sapphire"); !errors.Is(err, impl.ErrSocketRange) {
		t.Fatalf("SocketGem with a negative socket = %v, want ErrSocketRange", err)
	}
	if got := board.BoundCount(); got != 1 {
		t.Fatalf("BoundCount() = %d, want the rejected calls to bind nothing", got)
	}
	if got := board.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := board.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected calls to leave the revision at 1", got)
	}
}

func TestUnsocketGemClearsSocket(t *testing.T) {
	board := newGemBoard(t)
	registerItem(t, board, "blade", 2)
	registerGem(t, board, "ruby", "red", 3)
	socketGem(t, board, "blade", 0, "ruby")
	report, err := board.UnsocketGem("blade", 0)
	if err != nil {
		t.Fatalf("UnsocketGem(blade, 0): %v", err)
	}
	want := impl.UnsocketReport{Item: "blade", Socket: 0, Gem: "ruby", Color: "red", Grade: 3, Filled: 0, Bound: 0, Revision: 2}
	if report != want {
		t.Fatalf("UnsocketGem(blade, 0) = %+v, want %+v", report, want)
	}
	if view, ok := board.GemInfo("ruby"); !ok || view.Bound || view.Item != "" || view.Socket != -1 || view.Revision != 2 {
		t.Fatalf("GemInfo(ruby) = %+v/%v, want the gem returned to the inventory", view, ok)
	}
	if view, ok := board.SocketAt("blade", 0); !ok || view.Gem != "" || view.Item != "blade" {
		t.Fatalf("SocketAt(blade, 0) = %+v/%v, want an empty socket", view, ok)
	}
	bonus, ok := board.ItemBonus("blade")
	if !ok || bonus.Filled != 0 || bonus.TotalGrade != 0 || len(bonus.Colors) != 0 {
		t.Fatalf("ItemBonus(blade) = %+v/%v, want the bonus cleared", bonus, ok)
	}
	if _, err := board.UnsocketGem("blade", 0); !errors.Is(err, impl.ErrSocketEmpty) {
		t.Fatalf("UnsocketGem on an empty socket = %v, want ErrSocketEmpty", err)
	}
	if got := board.Stats().Unsocketed; got != 1 {
		t.Fatalf("Stats().Unsocketed = %d, want 1", got)
	}
	if got := board.BoundCount(); got != 0 {
		t.Fatalf("BoundCount() = %d, want 0", got)
	}
	if got := board.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestMeltGemRequiresUnbound(t *testing.T) {
	board := newGemBoard(t)
	registerItem(t, board, "blade", 2)
	registerGem(t, board, "ruby", "red", 3)
	socketGem(t, board, "blade", 0, "ruby")
	if _, err := board.MeltGem("ruby"); !errors.Is(err, impl.ErrGemBound) {
		t.Fatalf("MeltGem on a bound gem = %v, want ErrGemBound", err)
	}
	if _, err := board.UnsocketGem("blade", 0); err != nil {
		t.Fatalf("UnsocketGem(blade, 0): %v", err)
	}
	melted, err := board.MeltGem("ruby")
	if err != nil {
		t.Fatalf("MeltGem(ruby): %v", err)
	}
	if melted != (impl.GemView{ID: "ruby", Color: "red", Grade: 3, Bound: false, Item: "", Socket: -1, Revision: 2}) {
		t.Fatalf("MeltGem(ruby) = %+v, want the unbound gem", melted)
	}
	if _, ok := board.GemInfo("ruby"); ok {
		t.Fatal("a melted gem is still registered")
	}
	if got := board.GemCount(); got != 0 {
		t.Fatalf("GemCount() = %d, want 0", got)
	}
	if got := board.Stats().Melted; got != 1 {
		t.Fatalf("Stats().Melted = %d, want 1", got)
	}
	again := registerGem(t, board, "ruby", "red", 2)
	if again.Revision != 0 || again.Bound {
		t.Fatalf("RegisterGem after melting = %+v, want a fresh gem", again)
	}
	if got := board.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestSealItemRequiresNoBoundGems(t *testing.T) {
	board := newGemBoard(t)
	registerItem(t, board, "blade", 1)
	registerGem(t, board, "ruby", "red", 3)
	socketGem(t, board, "blade", 0, "ruby")
	if _, err := board.SealItem("blade"); !errors.Is(err, impl.ErrItemSocketed) {
		t.Fatalf("SealItem with a bound gem = %v, want ErrItemSocketed", err)
	}
	if _, err := board.UnsocketGem("blade", 0); err != nil {
		t.Fatalf("UnsocketGem(blade, 0): %v", err)
	}
	view, err := board.SealItem("blade")
	if err != nil {
		t.Fatalf("SealItem(blade): %v", err)
	}
	if view != (impl.ItemView{ID: "blade", Sockets: 1, Filled: 0, Sealed: true, Revision: 3}) {
		t.Fatalf("SealItem(blade) = %+v, want a sealed empty item", view)
	}
	if _, err := board.SocketGem("blade", 0, "ruby"); !errors.Is(err, impl.ErrItemSealed) {
		t.Fatalf("SocketGem into a sealed item = %v, want ErrItemSealed", err)
	}
	if _, err := board.SealItem("blade"); !errors.Is(err, impl.ErrItemSealed) {
		t.Fatalf("repeated SealItem = %v, want ErrItemSealed", err)
	}
	if got := board.Stats().Sealed; got != 1 {
		t.Fatalf("Stats().Sealed = %d, want 1", got)
	}
	if got := board.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestSocketCountsAndBoundTotal(t *testing.T) {
	board := newGemBoard(t)
	registerItem(t, board, "blade", 2)
	registerItem(t, board, "helm", 1)
	registerGem(t, board, "ruby", "red", 2)
	registerGem(t, board, "sapphire", "blue", 3)
	registerGem(t, board, "emerald", "green", 4)
	socketGem(t, board, "blade", 0, "ruby")
	socketGem(t, board, "blade", 1, "sapphire")
	socketGem(t, board, "helm", 0, "emerald")
	if got := board.SocketCount("blade"); got != 2 {
		t.Fatalf("SocketCount(blade) = %d, want 2", got)
	}
	if got := board.SocketCount("helm"); got != 1 {
		t.Fatalf("SocketCount(helm) = %d, want 1", got)
	}
	if got := board.BoundCount(); got != 3 {
		t.Fatalf("BoundCount() = %d, want 3", got)
	}
	if got := board.Summary(); got != (impl.Summary{Items: 2, Gems: 3, Bound: 3, Filled: 3, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two items with three bound gems", got)
	}
	blade, ok := board.ItemBonus("blade")
	if !ok || blade.Filled != 2 || blade.TotalGrade != 5 || len(blade.Colors) != 2 {
		t.Fatalf("ItemBonus(blade) = %+v/%v, want two colours worth five", blade, ok)
	}
	if blade.Colors[0] != (impl.ColorCount{Color: "blue", Count: 1}) || blade.Colors[1] != (impl.ColorCount{Color: "red", Count: 1}) {
		t.Fatalf("ItemBonus(blade).Colors = %+v, want blue then red", blade.Colors)
	}
	helm, ok := board.ItemBonus("helm")
	if !ok || helm.TotalGrade != 4 || len(helm.Colors) != 1 || helm.Colors[0] != (impl.ColorCount{Color: "green", Count: 1}) {
		t.Fatalf("ItemBonus(helm) = %+v/%v, want one green gem", helm, ok)
	}
	if got := board.Stats().Socketed; got != 3 {
		t.Fatalf("Stats().Socketed = %d, want 3", got)
	}
}

func TestItemSocketsListsAllSockets(t *testing.T) {
	board := newGemBoard(t)
	registerItem(t, board, "blade", 3)
	registerGem(t, board, "g0", "red", 1)
	registerGem(t, board, "g1", "blue", 2)
	socketGem(t, board, "blade", 1, "g0")
	socketGem(t, board, "blade", 2, "g1")
	sockets := board.ItemSockets("blade")
	if len(sockets) != 3 {
		t.Fatalf("ItemSockets(blade) has %d sockets, want 3", len(sockets))
	}
	want := []impl.SocketView{
		{Item: "blade", Index: 0, Gem: "", Color: "", Grade: 0},
		{Item: "blade", Index: 1, Gem: "g0", Color: "red", Grade: 1},
		{Item: "blade", Index: 2, Gem: "g1", Color: "blue", Grade: 2},
	}
	for i, view := range want {
		if sockets[i] != view {
			t.Fatalf("ItemSockets(blade)[%d] = %+v, want %+v", i, sockets[i], view)
		}
	}
	gems := board.GemsOfItem("blade")
	if len(gems) != 2 || gems[0].ID != "g0" || gems[1].ID != "g1" {
		t.Fatalf("GemsOfItem(blade) = %+v, want g0 then g1", gems)
	}
	bonus, ok := board.ItemBonus("blade")
	if !ok || bonus.TotalGrade != 3 || len(bonus.Colors) != 2 {
		t.Fatalf("ItemBonus(blade) = %+v/%v, want blue and red", bonus, ok)
	}
	if bonus.Colors[0] != (impl.ColorCount{Color: "blue", Count: 1}) || bonus.Colors[1] != (impl.ColorCount{Color: "red", Count: 1}) {
		t.Fatalf("ItemBonus(blade).Colors = %+v, want blue then red", bonus.Colors)
	}
	if view, ok := board.SocketAt("blade", 0); !ok || view.Gem != "" {
		t.Fatalf("SocketAt(blade, 0) = %+v/%v, want an empty socket", view, ok)
	}
	if got := board.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestCompactDropsSealedItems(t *testing.T) {
	board := newGemBoard(t)
	registerItem(t, board, "a1", 1)
	registerItem(t, board, "b1", 1)
	registerItem(t, board, "c1", 1)
	if _, err := board.SealItem("a1"); err != nil {
		t.Fatalf("SealItem(a1): %v", err)
	}
	if _, err := board.SealItem("b1"); err != nil {
		t.Fatalf("SealItem(b1): %v", err)
	}
	report, err := board.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report != (impl.CompactionReport{Revision: 3, Before: 3, After: 1, ItemsDropped: 2, Scanned: 3}) {
		t.Fatalf("Compact() = %+v, want two sealed items dropped", report)
	}
	if _, ok := board.ItemInfo("a1"); ok {
		t.Fatal("a dropped sealed item is still visible")
	}
	if _, ok := board.ItemInfo("c1"); !ok {
		t.Fatal("compaction dropped an unsealed item")
	}
	report, err = board.Compact()
	if err != nil {
		t.Fatalf("second Compact: %v", err)
	}
	if report != (impl.CompactionReport{Revision: 3, Before: 1, After: 1, ItemsDropped: 0, Scanned: 1}) {
		t.Fatalf("second Compact() = %+v, want no change at revision 3", report)
	}
	if got := board.LastCompaction(); got != report {
		t.Fatalf("LastCompaction() = %+v, want the second pass", got)
	}
	if got := board.Stats().Compactions; got != 2 {
		t.Fatalf("Stats().Compactions = %d, want 2", got)
	}
	if got := board.ItemCount(); got != 1 {
		t.Fatalf("ItemCount() = %d, want 1", got)
	}
	if got := board.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestCompactHonoursScanBudget(t *testing.T) {
	cfg := testGemConfig()
	cfg.MaxItems = 6
	cfg.MaxSockets = 2
	cfg.MaxGems = 2
	cfg.MaxScan = 2
	board := impl.NewGemBoard(cfg)
	for _, id := range []string{"i0", "i1", "i2", "i3", "i4"} {
		registerItem(t, board, id, 1)
		if _, err := board.SealItem(id); err != nil {
			t.Fatalf("SealItem(%s): %v", id, err)
		}
	}
	first, err := board.Compact()
	if err != nil {
		t.Fatalf("first Compact: %v", err)
	}
	if first.Scanned != 2 || first.ItemsDropped != 2 || first.Before != 5 || first.After != 3 {
		t.Fatalf("first Compact() = %+v, want two of five scanned and dropped", first)
	}
	second, err := board.Compact()
	if err != nil {
		t.Fatalf("second Compact: %v", err)
	}
	if second.Scanned != 2 || second.ItemsDropped != 2 || second.Before != 3 || second.After != 1 {
		t.Fatalf("second Compact() = %+v, want two more dropped", second)
	}
	third, err := board.Compact()
	if err != nil {
		t.Fatalf("third Compact: %v", err)
	}
	if third.Scanned != 1 || third.ItemsDropped != 1 || third.Before != 1 || third.After != 0 {
		t.Fatalf("third Compact() = %+v, want the last sealed item dropped", third)
	}
	if got := board.ItemCount(); got != 0 {
		t.Fatalf("ItemCount() = %d, want 0", got)
	}
	if got := board.Stats().Compactions; got != 3 {
		t.Fatalf("Stats().Compactions = %d, want 3", got)
	}
	if got := board.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want five seals and three drops", got)
	}
}

func TestCheckpointRoundTripKeepsBindings(t *testing.T) {
	board := newGemBoard(t)
	registerItem(t, board, "blade", 2)
	registerItem(t, board, "helm", 1)
	registerGem(t, board, "ruby", "red", 3)
	registerGem(t, board, "sapphire", "blue", 5)
	socketGem(t, board, "blade", 0, "ruby")
	socketGem(t, board, "blade", 1, "sapphire")
	data, err := board.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewGemBoard(impl.Config{
		MaxItems:   5,
		MaxSockets: 3,
		MaxGems:    6,
		MaxScan:    40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxItems != 5 || got.MaxSockets != 3 || got.MaxGems != 6 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	if view, ok := fresh.ItemInfo("blade"); !ok || view.Filled != 2 || view.Revision != 2 || view.Sealed {
		t.Fatalf("ItemInfo(blade) after restore = %+v/%v, want two filled sockets", view, ok)
	}
	if view, ok := fresh.GemInfo("ruby"); !ok || !view.Bound || view.Item != "blade" || view.Socket != 0 {
		t.Fatalf("GemInfo(ruby) after restore = %+v/%v, want the preserved binding", view, ok)
	}
	bonus, ok := fresh.ItemBonus("blade")
	if !ok || bonus.Filled != 2 || bonus.TotalGrade != 8 || len(bonus.Colors) != 2 {
		t.Fatalf("ItemBonus(blade) after restore = %+v/%v, want blue and red worth eight", bonus, ok)
	}
	if got := fresh.BoundCount(); got != 2 {
		t.Fatalf("BoundCount() after restore = %d, want 2", got)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	registerGem(t, fresh, "emerald", "green", 4)
	report := socketGem(t, fresh, "helm", 0, "emerald")
	if report.Filled != 1 || report.Bound != 3 || report.Revision != 3 {
		t.Fatalf("SocketGem after restore = %+v, want helm filled at revision 3", report)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-gem-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrGemSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrGemSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.ItemInfo("blade"); !ok || view.Filled != 2 || view.Revision != 2 {
			t.Fatalf("ItemInfo(blade) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
}

func TestParallelSocketsOnDistinctItems(t *testing.T) {
	cfg := testGemConfig()
	cfg.MaxItems = 8
	cfg.MaxGems = 8
	board := impl.NewGemBoard(cfg)
	for i := 0; i < 6; i++ {
		itemID := "i" + string(rune('0'+i))
		gemID := "g" + string(rune('0'+i))
		registerItem(t, board, itemID, 1)
		registerGem(t, board, gemID, "red", 1)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		itemID := "i" + string(rune('0'+i))
		gemID := "g" + string(rune('0'+i))
		wg.Add(1)
		go func(item, gem string) {
			defer wg.Done()
			if _, err := board.SocketGem(item, 0, gem); err != nil {
				failures <- err
			}
		}(itemID, gemID)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("SocketGem: %v", err)
	}
	for i := 0; i < 6; i++ {
		itemID := "i" + string(rune('0'+i))
		if view, ok := board.ItemInfo(itemID); !ok || view.Filled != 1 {
			t.Fatalf("ItemInfo(%s) = %+v/%v, want one filled socket", itemID, view, ok)
		}
	}
	if got := board.BoundCount(); got != 6 {
		t.Fatalf("BoundCount() = %d, want 6", got)
	}
	if got := board.Stats().Socketed; got != 6 {
		t.Fatalf("Stats().Socketed = %d, want 6", got)
	}
	if got := board.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
}

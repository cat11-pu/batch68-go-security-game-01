package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-cold-tier-promotion"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxBlocks:     100,
		MaxHotBlocks:  3,
		HeatThreshold: 3,
		EvictBatch:    2,
		MaxScan:       32,
	}
}

func newStore(t *testing.T) *impl.ColdTierPromotion {
	t.Helper()
	return impl.NewColdTierPromotion(testConfig())
}

func mustWrite(t *testing.T, store *impl.ColdTierPromotion, id string, payload uint64) impl.WriteReceipt {
	t.Helper()
	receipt, err := store.Write(impl.BlockSpec{ID: id, Payload: payload}, store.TierGeneration())
	if err != nil {
		t.Fatalf("Write(%s): %v", id, err)
	}
	checkScanned(t, receipt.Scanned, store.Config().MaxScan)
	return receipt
}

func mustRead(t *testing.T, store *impl.ColdTierPromotion, id string) impl.ReadView {
	t.Helper()
	view, err := store.Read(id, store.TierGeneration())
	if err != nil {
		t.Fatalf("Read(%s): %v", id, err)
	}
	return view
}

func mustAccess(t *testing.T, store *impl.ColdTierPromotion, id string) impl.AccessReceipt {
	t.Helper()
	receipt, err := store.Access(id, store.TierGeneration())
	if err != nil {
		t.Fatalf("Access(%s): %v", id, err)
	}
	checkScanned(t, receipt.Scanned, store.Config().MaxScan)
	return receipt
}

func mustEvict(t *testing.T, store *impl.ColdTierPromotion) impl.EvictReport {
	t.Helper()
	report, err := store.Evict(store.TierGeneration())
	if err != nil {
		t.Fatalf("Evict: %v", err)
	}
	checkScanned(t, report.Scanned, store.Config().MaxScan)
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantIDs(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewStoreReportsEmptyState(t *testing.T) {
	store := impl.NewColdTierPromotion(testConfig())
	if got := store.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := store.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := store.TierGeneration(); got != 1 {
		t.Fatalf("TierGeneration() = %d, want 1", got)
	}
	if got := store.Blocks(); len(got) != 0 {
		t.Fatalf("Blocks() = %v, want none", got)
	}
	if got := store.HotBlocks(); len(got) != 0 {
		t.Fatalf("HotBlocks() = %v, want none", got)
	}
	if got := store.ColdBlocks(); len(got) != 0 {
		t.Fatalf("ColdBlocks() = %v, want none", got)
	}
	if got := store.HotCount(); got != 0 {
		t.Fatalf("HotCount() = %d, want 0", got)
	}
	if got := store.ColdCount(); got != 0 {
		t.Fatalf("ColdCount() = %d, want 0", got)
	}
	if got := store.Pending(); got != 0 {
		t.Fatalf("Pending() = %d, want 0", got)
	}
	if got, ok := store.Heat("b1"); ok || got != 0 {
		t.Fatalf("Heat(b1) = %d/%v, want an unknown block", got, ok)
	}
	if view, ok := store.Block("b1"); ok || view.ID != "" {
		t.Fatalf("Block(b1) = %+v/%v, want an unknown block", view, ok)
	}
	if got := store.Tier(); got != (impl.TierReport{TierGeneration: 1}) {
		t.Fatalf("Tier() = %+v, want an empty pair of tiers at generation one", got)
	}
	if got := store.Summary(); got != (impl.Summary{TierGeneration: 1}) {
		t.Fatalf("Summary() = %+v, want an empty store at generation one", got)
	}
	if got := store.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := store.LastRead(); got != (impl.ReadView{}) {
		t.Fatalf("LastRead() = %+v, want zero", got)
	}
	if got := store.LastAccess(); got != (impl.AccessReceipt{}) {
		t.Fatalf("LastAccess() = %+v, want zero", got)
	}
	if got := store.LastPromote(); got != (impl.PromoteReceipt{}) {
		t.Fatalf("LastPromote() = %+v, want zero", got)
	}
	if got := store.LastEvict(); got != (impl.EvictReport{}) {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate() on an empty store: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "b1", 11)
	mustWrite(t, store, "b2", 22)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxBlocks = 0 },
		func(c *impl.Config) { c.MaxHotBlocks = 0 },
		func(c *impl.Config) { c.HeatThreshold = 0 },
		func(c *impl.Config) { c.EvictBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := store.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := store.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := store.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 2", got)
	}
	if got := store.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	store := newStore(t)
	wide := impl.Config{
		MaxBlocks:     200,
		MaxHotBlocks:  60,
		HeatThreshold: 4,
		EvictBatch:    3,
		MaxScan:       48,
	}
	if err := store.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := store.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	for i := 1; i <= 60; i++ {
		mustWrite(t, store, fmt.Sprintf("b%02d", i), uint64(i))
	}
	if got := store.HotCount(); got != 60 {
		t.Fatalf("HotCount() = %d, want 60", got)
	}
	if got := store.Generation(); got != 60 {
		t.Fatalf("Generation() = %d, want 60", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWriteAndReadHotBlocks(t *testing.T) {
	store := newStore(t)
	first := mustWrite(t, store, "b1", 11)
	first.Scanned = 0
	if first != (impl.WriteReceipt{ID: "b1", Tier: impl.TierHot, Generation: 1, Blocks: 1, Revision: 1}) {
		t.Fatalf("Write(b1) = %+v, want the first hot block at revision 1", first)
	}
	second := mustWrite(t, store, "b2", 22)
	if second.Blocks != 2 || second.Revision != 2 {
		t.Fatalf("Write(b2) = %+v, want two blocks at revision 2", second)
	}
	view := mustRead(t, store, "b1")
	if view != (impl.ReadView{ID: "b1", Payload: 11, Tier: impl.TierHot, Generation: 1, Found: true}) {
		t.Fatalf("Read(b1) = %+v, want the stored payload in the hot tier", view)
	}
	if got := store.LastRead(); got != view {
		t.Fatalf("LastRead() = %+v, want %+v", got, view)
	}
	if got, ok := store.Block("b1"); !ok || got != (impl.BlockView{ID: "b1", Tier: impl.TierHot, Heat: 0, Generation: 1, Revision: 1}) {
		t.Fatalf("Block(b1) = %+v/%v, want a cold-free hot block", got, ok)
	}
	if got, ok := store.Heat("b1"); !ok || got != 0 {
		t.Fatalf("Heat(b1) = %d/%v, want zero", got, ok)
	}
	wantIDs(t, "Blocks()", store.Blocks(), []string{"b1", "b2"})
	wantIDs(t, "HotBlocks()", store.HotBlocks(), []string{"b1", "b2"})
	wantIDs(t, "ColdBlocks()", store.ColdBlocks(), nil)
	if got := store.HotCount(); got != 2 {
		t.Fatalf("HotCount() = %d, want 2", got)
	}
	if got := store.ColdCount(); got != 0 {
		t.Fatalf("ColdCount() = %d, want 0", got)
	}
	if got := store.Pending(); got != 0 {
		t.Fatalf("Pending() = %d, want 0", got)
	}
	if got := store.Summary(); got != (impl.Summary{Blocks: 2, Hot: 2, Cold: 0, Pending: 0, TierGeneration: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two hot blocks", got)
	}
	stats := store.Stats()
	if stats.Writes != 2 || stats.Reads != 1 || stats.Blocks != 2 || stats.Hot != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two writes and one read", stats)
	}
	checkScanned(t, stats.Scanned, store.Config().MaxScan)
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictMovesHotBlocksToCold(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "b1", 11)
	mustWrite(t, store, "b2", 22)
	mustWrite(t, store, "b3", 33)
	first := mustEvict(t, store)
	first.Scanned = 0
	if first != (impl.EvictReport{Evicted: 2, Remaining: 1, Revision: 4}) {
		t.Fatalf("Evict() = %+v, want two blocks demoted", first)
	}
	if got := store.TierGeneration(); got != 2 {
		t.Fatalf("TierGeneration() = %d, want 2", got)
	}
	wantIDs(t, "ColdBlocks()", store.ColdBlocks(), []string{"b1", "b2"})
	wantIDs(t, "HotBlocks()", store.HotBlocks(), []string{"b3"})
	second := mustEvict(t, store)
	second.Scanned = 0
	if second != (impl.EvictReport{Evicted: 1, Remaining: 0, Revision: 5}) {
		t.Fatalf("second Evict() = %+v, want the last block demoted", second)
	}
	if got := store.TierGeneration(); got != 3 {
		t.Fatalf("TierGeneration() = %d, want 3", got)
	}
	if got := store.HotCount(); got != 0 {
		t.Fatalf("HotCount() = %d, want 0", got)
	}
	if got := store.ColdCount(); got != 3 {
		t.Fatalf("ColdCount() = %d, want 3", got)
	}
	if got := store.Summary(); got != (impl.Summary{Blocks: 3, Hot: 0, Cold: 3, Pending: 0, TierGeneration: 3, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want every block in the cold tier", got)
	}
	if got := store.Stats().Evictions; got != 3 {
		t.Fatalf("Stats().Evictions = %d, want 3", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAccessAccumulatesHeatAndPromoteReturnsBlock(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "b1", 11)
	mustWrite(t, store, "b2", 22)
	mustWrite(t, store, "b3", 33)
	mustEvict(t, store)
	mustEvict(t, store)
	first := mustAccess(t, store, "b1")
	first.Scanned = 0
	if first != (impl.AccessReceipt{ID: "b1", Heat: 1, Tier: impl.TierCold, Hot: 0, Cold: 3, Revision: 6}) {
		t.Fatalf("Access(b1) = %+v, want the first unit of heat", first)
	}
	second := mustAccess(t, store, "b1")
	second.Scanned = 0
	if second != (impl.AccessReceipt{ID: "b1", Heat: 2, Tier: impl.TierCold, Hot: 0, Cold: 3, Revision: 7}) {
		t.Fatalf("second Access(b1) = %+v, want two units of heat", second)
	}
	if got := store.Pending(); got != 0 {
		t.Fatalf("Pending() = %d, want 0 below the threshold", got)
	}
	third := mustAccess(t, store, "b1")
	third.Scanned = 0
	if third != (impl.AccessReceipt{ID: "b1", Heat: 3, Tier: impl.TierCold, Hot: 0, Cold: 3, Revision: 8}) {
		t.Fatalf("third Access(b1) = %+v, want the threshold reached", third)
	}
	if got := store.Pending(); got != 1 {
		t.Fatalf("Pending() = %d, want the block waiting for promotion", got)
	}
	promoted, err := store.Promote("b1", store.TierGeneration())
	if err != nil {
		t.Fatalf("Promote(b1): %v", err)
	}
	checkScanned(t, promoted.Scanned, store.Config().MaxScan)
	promoted.Scanned = 0
	if promoted != (impl.PromoteReceipt{ID: "b1", From: impl.TierCold, To: impl.TierHot, Heat: 3, Hot: 1, Cold: 2, Revision: 9}) {
		t.Fatalf("Promote(b1) = %+v, want the block back in the hot tier", promoted)
	}
	if got := store.TierGeneration(); got != 4 {
		t.Fatalf("TierGeneration() = %d, want 4", got)
	}
	if view := mustRead(t, store, "b1"); view.Tier != impl.TierHot || view.Payload != 11 {
		t.Fatalf("Read(b1) = %+v, want the hot copy", view)
	}
	if got, ok := store.Heat("b1"); !ok || got != 0 {
		t.Fatalf("Heat(b1) = %d/%v, want the heat cleared by the promotion", got, ok)
	}
	if got := store.Pending(); got != 0 {
		t.Fatalf("Pending() = %d, want 0 after the promotion", got)
	}
	stats := store.Stats()
	if stats.Accesses != 3 || stats.Promotions != 1 || stats.Evictions != 3 {
		t.Fatalf("Stats() = %+v, want three accesses and one promotion", stats)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictRespectsBatchAndOrder(t *testing.T) {
	cfg := testConfig()
	cfg.MaxHotBlocks = 4
	store := impl.NewColdTierPromotion(cfg)
	for i := 1; i <= 4; i++ {
		mustWrite(t, store, fmt.Sprintf("b%d", i), uint64(i))
	}
	first := mustEvict(t, store)
	first.Scanned = 0
	if first != (impl.EvictReport{Evicted: 2, Remaining: 2, Revision: 5}) {
		t.Fatalf("Evict() = %+v, want exactly the configured batch", first)
	}
	wantIDs(t, "ColdBlocks()", store.ColdBlocks(), []string{"b1", "b2"})
	wantIDs(t, "HotBlocks()", store.HotBlocks(), []string{"b3", "b4"})
	second := mustEvict(t, store)
	second.Scanned = 0
	if second != (impl.EvictReport{Evicted: 2, Remaining: 0, Revision: 6}) {
		t.Fatalf("second Evict() = %+v, want the remaining batch", second)
	}
	wantIDs(t, "ColdBlocks()", store.ColdBlocks(), []string{"b1", "b2", "b3", "b4"})
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndUnknownIdentifiers(t *testing.T) {
	store := newStore(t)
	if _, err := store.Write(impl.BlockSpec{ID: "", Payload: 1}, store.TierGeneration()); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Write with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := store.Read("", store.TierGeneration()); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Read with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := store.Access("", store.TierGeneration()); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Access with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := store.Read("ghost", store.TierGeneration()); !errors.Is(err, impl.ErrBlockNotFound) {
		t.Fatalf("Read of an unknown block = %v, want ErrBlockNotFound", err)
	}
	if _, err := store.Access("ghost", store.TierGeneration()); !errors.Is(err, impl.ErrBlockNotFound) {
		t.Fatalf("Access of an unknown block = %v, want ErrBlockNotFound", err)
	}
	if err := store.Delete("ghost", store.TierGeneration()); !errors.Is(err, impl.ErrBlockNotFound) {
		t.Fatalf("Delete of an unknown block = %v, want ErrBlockNotFound", err)
	}
	if got, ok := store.Heat("ghost"); ok || got != 0 {
		t.Fatalf("Heat(ghost) = %d/%v, want an unknown block", got, ok)
	}
	if got := store.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := store.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejections to leave it at 0", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateBlocks(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "b1", 11)
	if _, err := store.Write(impl.BlockSpec{ID: "b1", Payload: 99}, store.TierGeneration()); !errors.Is(err, impl.ErrBlockExists) {
		t.Fatalf("Write of a stored block = %v, want ErrBlockExists", err)
	}
	if view, ok := store.Block("b1"); !ok || view.ID != "b1" {
		t.Fatalf("Block(b1) = %+v/%v, want the stored block", view, ok)
	}
	if view := mustRead(t, store, "b1"); view.Payload != 11 {
		t.Fatalf("Read(b1) = %+v, want the original payload", view)
	}
	if got := store.HotCount(); got != 1 {
		t.Fatalf("HotCount() = %d, want 1", got)
	}
	if got := store.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want the rejected write to leave it at 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectPromotionWithoutHeat(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "b1", 11)
	mustEvict(t, store)
	if _, err := store.Promote("b1", store.TierGeneration()); !errors.Is(err, impl.ErrHeatShort) {
		t.Fatalf("Promote without heat = %v, want ErrHeatShort", err)
	}
	mustAccess(t, store, "b1")
	mustAccess(t, store, "b1")
	if _, err := store.Promote("b1", store.TierGeneration()); !errors.Is(err, impl.ErrHeatShort) {
		t.Fatalf("Promote below the threshold = %v, want ErrHeatShort", err)
	}
	mustWrite(t, store, "b2", 22)
	if _, err := store.Promote("b2", store.TierGeneration()); !errors.Is(err, impl.ErrAlreadyHot) {
		t.Fatalf("Promote of a hot block = %v, want ErrAlreadyHot", err)
	}
	if got := store.ColdCount(); got != 1 {
		t.Fatalf("ColdCount() = %d, want the rejected promotion to leave it at 1", got)
	}
	if got, ok := store.Heat("b1"); !ok || got != 2 {
		t.Fatalf("Heat(b1) = %d/%v, want the accumulated heat kept", got, ok)
	}
	if got := store.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectPromotionWhenHotTierIsFull(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "b1", 11)
	mustWrite(t, store, "b2", 22)
	mustWrite(t, store, "b3", 33)
	mustEvict(t, store)
	for i := 0; i < 3; i++ {
		mustAccess(t, store, "b1")
	}
	if got := store.Pending(); got != 1 {
		t.Fatalf("Pending() = %d, want the heated block waiting", got)
	}
	mustWrite(t, store, "b4", 44)
	mustWrite(t, store, "b5", 55)
	if _, err := store.Promote("b1", store.TierGeneration()); !errors.Is(err, impl.ErrHotFull) {
		t.Fatalf("Promote into a full hot tier = %v, want ErrHotFull", err)
	}
	if view, ok := store.Block("b1"); !ok || view.Tier != impl.TierCold {
		t.Fatalf("Block(b1) = %+v/%v, want the rejected promotion to leave it cold", view, ok)
	}
	if got := store.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBlockBudgetRejectsExtraBlocks(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBlocks = 20
	cfg.MaxHotBlocks = 20
	store := impl.NewColdTierPromotion(cfg)
	for i := 1; i <= 20; i++ {
		mustWrite(t, store, fmt.Sprintf("b%02d", i), uint64(i))
	}
	if _, err := store.Write(impl.BlockSpec{ID: "b21", Payload: 21}, store.TierGeneration()); !errors.Is(err, impl.ErrFull) {
		t.Fatalf("Write past the block budget = %v, want ErrFull", err)
	}
	if got := len(store.Blocks()); got != 20 {
		t.Fatalf("Blocks() has %d entries, want 20", got)
	}
	if got := store.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestHotBudgetAndEvictionReopenRoom(t *testing.T) {
	cfg := testConfig()
	cfg.MaxHotBlocks = 2
	store := impl.NewColdTierPromotion(cfg)
	mustWrite(t, store, "b1", 11)
	mustWrite(t, store, "b2", 22)
	if _, err := store.Write(impl.BlockSpec{ID: "b3", Payload: 33}, store.TierGeneration()); !errors.Is(err, impl.ErrHotFull) {
		t.Fatalf("Write into a full hot tier = %v, want ErrHotFull", err)
	}
	report := mustEvict(t, store)
	if report.Evicted != 2 || report.Remaining != 0 {
		t.Fatalf("Evict() = %+v, want the batch demoted", report)
	}
	if _, err := store.Write(impl.BlockSpec{ID: "b3", Payload: 33}, store.TierGeneration()); err != nil {
		t.Fatalf("Write after the eviction: %v", err)
	}
	if got := store.HotCount(); got != 1 {
		t.Fatalf("HotCount() = %d, want 1", got)
	}
	if got := store.ColdCount(); got != 2 {
		t.Fatalf("ColdCount() = %d, want 2", got)
	}
	if got := store.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsTiers(t *testing.T) {
	source := newStore(t)
	mustWrite(t, source, "b1", 11)
	mustWrite(t, source, "b2", 22)
	mustWrite(t, source, "b3", 33)
	mustEvict(t, source)
	mustAccess(t, source, "b1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewColdTierPromotion(impl.Config{
		MaxBlocks:     200,
		MaxHotBlocks:  100,
		HeatThreshold: 4,
		EvictBatch:    3,
		MaxScan:       48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Blocks(); len(got) != 3 {
		t.Fatalf("Blocks() after restore has %d entries, want 3", len(got))
	}
	if got := fresh.HotCount(); got != 1 {
		t.Fatalf("HotCount() after restore = %d, want 1", got)
	}
	if got := fresh.ColdCount(); got != 2 {
		t.Fatalf("ColdCount() after restore = %d, want 2", got)
	}
	if got := fresh.TierGeneration(); got != source.TierGeneration() {
		t.Fatalf("TierGeneration() after restore = %d, want %d", got, source.TierGeneration())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view := mustRead(t, fresh, "b3"); view.Tier != impl.TierHot || view.Payload != 33 {
		t.Fatalf("Read(b3) after restore = %+v, want the hot copy", view)
	}
	if view := mustRead(t, fresh, "b1"); view.Tier != impl.TierCold || view.Payload != 11 {
		t.Fatalf("Read(b1) after restore = %+v, want the cold copy", view)
	}
	report := mustEvict(t, fresh)
	if report.Evicted != 1 || report.Remaining != 0 {
		t.Fatalf("Evict() after restore = %+v, want the hot block demoted", report)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	before := fresh.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-tier-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if got := fresh.Blocks(); len(got) != 3 {
			t.Fatalf("Blocks() after rejected payload %d has %d entries, want 3", i, len(got))
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWritesOnDistinctBlocks(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBlocks = 100
	cfg.MaxHotBlocks = 100
	store := impl.NewColdTierPromotion(cfg)
	const workers = 40
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := store.Write(impl.BlockSpec{ID: fmt.Sprintf("b%02d", id), Payload: uint64(id)}, store.TierGeneration()); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Write: %v", err)
	}
	if got := len(store.Blocks()); got != workers {
		t.Fatalf("Blocks() has %d entries, want %d", got, workers)
	}
	if got := store.Stats().Writes; got != workers {
		t.Fatalf("Stats().Writes = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		if view := mustRead(t, store, fmt.Sprintf("b%02d", i)); view.Payload != uint64(i) {
			t.Fatalf("Read(b%02d) = %+v, want payload %d", i, view, i)
		}
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

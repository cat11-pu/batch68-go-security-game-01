package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-patch-delta-manifest"
)

func testPatchConfig() impl.Config {
	return impl.Config{
		MaxManifests: 3,
		MaxBlocks:    8,
		MaxScan:      16,
	}
}

func newPatch(t *testing.T) *impl.PatchDeltaManifest {
	t.Helper()
	return impl.NewPatchDeltaManifest(testPatchConfig())
}

func blockSpecs(sizes map[string]int32, order []string) []impl.BlockSpec {
	specs := make([]impl.BlockSpec, 0, len(order))
	for _, id := range order {
		specs = append(specs, impl.BlockSpec{ID: id, Size: sizes[id]})
	}
	return specs
}

func registerManifest(t *testing.T, ledger *impl.PatchDeltaManifest, manifest string, blocks []impl.BlockSpec) impl.RegisterReceipt {
	t.Helper()
	receipt, err := ledger.RegisterManifest(manifest, blocks)
	if err != nil {
		t.Fatalf("RegisterManifest(%s): %v", manifest, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func planDelta(t *testing.T, ledger *impl.PatchDeltaManifest, from, to string) impl.DeltaPlanView {
	t.Helper()
	plan, err := ledger.Plan(from, to)
	if err != nil {
		t.Fatalf("Plan(%s, %s): %v", from, to, err)
	}
	return plan
}

func fetchBlock(t *testing.T, ledger *impl.PatchDeltaManifest, block string) impl.BlockView {
	t.Helper()
	view, err := ledger.Fetch(block)
	if err != nil {
		t.Fatalf("Fetch(%s): %v", block, err)
	}
	return view
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewPatchReportsEmptyLedger(t *testing.T) {
	ledger := impl.NewPatchDeltaManifest(testPatchConfig())
	if got := ledger.Config(); got != testPatchConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testPatchConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ManifestCount(); got != 0 {
		t.Fatalf("ManifestCount() = %d, want 0", got)
	}
	wantStrings(t, "Manifests()", ledger.Manifests(), nil)
	if view, ok := ledger.Manifest("v41"); ok || view.Manifest != "" {
		t.Fatalf("Manifest(v41) = %+v/%v, want no manifest", view, ok)
	}
	if view, ok := ledger.Current(); ok || view.Manifest != "" {
		t.Fatalf("Current() = %+v/%v, want no current manifest", view, ok)
	}
	wantStrings(t, "Blocks(v41)", ledger.Blocks("v41"), nil)
	if got := ledger.BlockCount("v41"); got != 0 {
		t.Fatalf("BlockCount(v41) = %d, want 0", got)
	}
	if view, ok := ledger.Block("blk-1"); ok || view.Block != "" {
		t.Fatalf("Block(blk-1) = %+v/%v, want no block", view, ok)
	}
	wantStrings(t, "Indexed()", ledger.Indexed(), nil)
	if got := ledger.IndexCount(); got != 0 {
		t.Fatalf("IndexCount() = %d, want 0", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastRegister(); got != (impl.RegisterReceipt{}) {
		t.Fatalf("LastRegister() = %+v, want zero", got)
	}
	if got := ledger.LastPlan(); got != (impl.DeltaPlanView{}) {
		t.Fatalf("LastPlan() = %+v, want zero", got)
	}
	if got := ledger.LastFetch(); got != (impl.BlockView{}) {
		t.Fatalf("LastFetch() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newPatch(t)
	registerManifest(t, ledger, "v40", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"}))
	registerManifest(t, ledger, "v41", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"}))
	tight := testPatchConfig()
	tight.MaxManifests = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the manifest count = %v, want ErrConfig", err)
	}
	tightBlocks := testPatchConfig()
	tightBlocks.MaxBlocks = 0
	if err := ledger.Configure(tightBlocks); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero block ceiling = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxManifests: 5,
		MaxBlocks:    12,
		MaxScan:      24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() after a rejected configure = %+v, want %+v", got, wide)
	}
	receipt := registerManifest(t, ledger, "v42", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"}))
	if receipt.Revision != 3 {
		t.Fatalf("RegisterManifest after the wider bounds = %+v, want revision 3", receipt)
	}
	stats := ledger.Stats()
	if stats.Registered != 3 || stats.Rejects != 3 || stats.Manifests != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three registrations and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterManifestTable(t *testing.T) {
	ledger := newPatch(t)
	first := registerManifest(t, ledger, "v40", blockSpecs(map[string]int32{"blk-1": 10, "blk-2": 20}, []string{"blk-1", "blk-2"}))
	if first != (impl.RegisterReceipt{
		Manifest: "v40", Blocks: 2, Added: 2, Retired: 0, Bytes: 30, Scanned: first.Scanned, Revision: 1,
	}) {
		t.Fatalf("RegisterManifest(v40) = %+v, want two blocks added at revision 1", first)
	}
	if _, err := ledger.RegisterManifest("v40", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"})); !errors.Is(err, impl.ErrDuplicateManifest) {
		t.Fatalf("repeated RegisterManifest = %v, want ErrDuplicateManifest", err)
	}
	if _, err := ledger.RegisterManifest("", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"})); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterManifest with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterManifest("v43", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterManifest without blocks = %v, want ErrArgument", err)
	}
	second := registerManifest(t, ledger, "v41", blockSpecs(map[string]int32{"blk-2": 20, "blk-3": 30}, []string{"blk-2", "blk-3"}))
	if second.Added != 1 || second.Retired != 1 || second.Bytes != 50 || second.Revision != 2 {
		t.Fatalf("RegisterManifest(v41) = %+v, want one added and one retired block", second)
	}
	third := registerManifest(t, ledger, "v42", blockSpecs(map[string]int32{"blk-2": 20}, []string{"blk-2"}))
	if third.Added != 0 || third.Retired != 1 || third.Bytes != 20 || third.Revision != 3 {
		t.Fatalf("RegisterManifest(v42) = %+v, want no new block and one retired", third)
	}
	if _, err := ledger.RegisterManifest("v43", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"})); !errors.Is(err, impl.ErrManifestLimit) {
		t.Fatalf("RegisterManifest past the manifest capacity = %v, want ErrManifestLimit", err)
	}
	if got := ledger.ManifestCount(); got != 3 {
		t.Fatalf("ManifestCount() = %d, want 3", got)
	}
	wantStrings(t, "Manifests()", ledger.Manifests(), []string{"v40", "v41", "v42"})
	wantStrings(t, "Blocks(v40)", ledger.Blocks("v40"), []string{"blk-1", "blk-2"})
	if got := ledger.BlockCount("v41"); got != 2 {
		t.Fatalf("BlockCount(v41) = %d, want 2", got)
	}
	if view, ok := ledger.Current(); !ok || view != (impl.ManifestView{
		Manifest: "v42", Blocks: 1, Bytes: 20, Current: true, Revision: 3,
	}) {
		t.Fatalf("Current() = %+v/%v, want the newest manifest", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Manifests: 3, Blocks: 5, Indexed: 3, Live: 1, Bytes: 20, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want three manifests over three indexed blocks", got)
	}
	if got := ledger.Stats().Rejects; got != 4 {
		t.Fatalf("Stats().Rejects = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterManifestIndexesBlocks(t *testing.T) {
	ledger := newPatch(t)
	registerManifest(t, ledger, "v40", blockSpecs(map[string]int32{"blk-1": 10, "blk-2": 20}, []string{"blk-1", "blk-2"}))
	wantStrings(t, "Indexed()", ledger.Indexed(), []string{"blk-1", "blk-2"})
	if got := ledger.IndexCount(); got != 2 {
		t.Fatalf("IndexCount() = %d, want 2", got)
	}
	if view, ok := ledger.Block("blk-1"); !ok || view != (impl.BlockView{
		Block: "blk-1", Size: 10, Refs: 1, Live: true,
	}) {
		t.Fatalf("Block(blk-1) = %+v/%v, want the indexed block", view, ok)
	}
	registerManifest(t, ledger, "v41", blockSpecs(map[string]int32{"blk-1": 10, "blk-3": 30}, []string{"blk-1", "blk-3"}))
	wantStrings(t, "Indexed()", ledger.Indexed(), []string{"blk-1", "blk-2", "blk-3"})
	if view, ok := ledger.Block("blk-1"); !ok || view.Refs != 2 {
		t.Fatalf("Block(blk-1) = %+v/%v, want it referenced by both manifests", view, ok)
	}
	if view, ok := ledger.Block("blk-2"); !ok || view.Block != "blk-2" || view.Size != 20 || view.Refs != 1 {
		t.Fatalf("Block(blk-2) = %+v/%v, want it still carried by the index", view, ok)
	}
	wantStrings(t, "Blocks(v41)", ledger.Blocks("v41"), []string{"blk-1", "blk-3"})
	if view, ok := ledger.Current(); !ok || view.Manifest != "v41" || view.Blocks != 2 {
		t.Fatalf("Current() = %+v/%v, want the second manifest", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Manifests: 2, Blocks: 4, Indexed: 3, Live: 2, Bytes: 40, Revision: 2,
	}) {
		t.Fatalf("Summary() = %+v, want two served blocks over three indexed ones", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlanDiffersTwoManifests(t *testing.T) {
	ledger := newPatch(t)
	registerManifest(t, ledger, "v40", blockSpecs(map[string]int32{
		"blk-1": 10, "blk-2": 20, "blk-3": 30,
	}, []string{"blk-1", "blk-2", "blk-3"}))
	registerManifest(t, ledger, "v41", blockSpecs(map[string]int32{
		"blk-1": 10, "blk-3": 30, "blk-4": 40,
	}, []string{"blk-1", "blk-3", "blk-4"}))
	forward := planDelta(t, ledger, "v40", "v41")
	if forward != (impl.DeltaPlanView{
		From: "v40", To: "v41", Added: 1, Kept: 2, Dropped: 1, Bytes: 40, Compared: 3, Revision: 2,
	}) {
		t.Fatalf("Plan(v40, v41) = %+v, want one added and one dropped block", forward)
	}
	if got := ledger.LastPlan(); got != forward {
		t.Fatalf("LastPlan() = %+v, want the forward plan", got)
	}
	backward := planDelta(t, ledger, "v41", "v40")
	if backward != (impl.DeltaPlanView{
		From: "v41", To: "v40", Added: 1, Kept: 2, Dropped: 1, Bytes: 20, Compared: 3, Revision: 2,
	}) {
		t.Fatalf("Plan(v41, v40) = %+v, want the reverse plan", backward)
	}
	stats := ledger.Stats()
	if stats.Plans != 2 || stats.Compared != 6 {
		t.Fatalf("Stats() = %+v, want two plans over six comparisons", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want planning to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFetchServesCurrentManifestBlocks(t *testing.T) {
	ledger := newPatch(t)
	registerManifest(t, ledger, "v40", blockSpecs(map[string]int32{"blk-1": 10, "blk-2": 20}, []string{"blk-1", "blk-2"}))
	registerManifest(t, ledger, "v41", blockSpecs(map[string]int32{"blk-1": 10, "blk-3": 30}, []string{"blk-1", "blk-3"}))
	if view := fetchBlock(t, ledger, "blk-1"); view != (impl.BlockView{
		Block: "blk-1", Size: 10, Refs: 2, Live: true,
	}) {
		t.Fatalf("Fetch(blk-1) = %+v, want the block shared by both manifests", view)
	}
	if view := fetchBlock(t, ledger, "blk-3"); view != (impl.BlockView{
		Block: "blk-3", Size: 30, Refs: 1, Live: true,
	}) {
		t.Fatalf("Fetch(blk-3) = %+v, want the block of the current manifest", view)
	}
	if _, err := ledger.Fetch("blk-9"); !errors.Is(err, impl.ErrUnknownBlock) {
		t.Fatalf("Fetch of an unknown block = %v, want ErrUnknownBlock", err)
	}
	if _, err := ledger.Fetch(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Fetch with an empty identifier = %v, want ErrArgument", err)
	}
	if got := ledger.LastFetch(); got.Block != "blk-3" {
		t.Fatalf("LastFetch() = %+v, want the last served block", got)
	}
	stats := ledger.Stats()
	if stats.Fetches != 2 || stats.Rejects != 2 {
		t.Fatalf("Stats() = %+v, want two fetches and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRetireManifestMovesCurrent(t *testing.T) {
	ledger := newPatch(t)
	registerManifest(t, ledger, "v40", blockSpecs(map[string]int32{"blk-1": 10, "blk-2": 20}, []string{"blk-1", "blk-2"}))
	registerManifest(t, ledger, "v41", blockSpecs(map[string]int32{"blk-1": 10, "blk-3": 30}, []string{"blk-1", "blk-3"}))
	if err := ledger.Retire("v40"); err != nil {
		t.Fatalf("Retire(v40): %v", err)
	}
	wantStrings(t, "Manifests()", ledger.Manifests(), []string{"v41"})
	if view, ok := ledger.Current(); !ok || view.Manifest != "v41" {
		t.Fatalf("Current() after the retirement = %+v/%v, want the remaining manifest", view, ok)
	}
	if view, ok := ledger.Block("blk-1"); !ok || view.Refs != 1 || !view.Live {
		t.Fatalf("Block(blk-1) = %+v/%v, want one remaining reference", view, ok)
	}
	if err := ledger.Retire("v40"); !errors.Is(err, impl.ErrUnknownManifest) {
		t.Fatalf("repeated Retire = %v, want ErrUnknownManifest", err)
	}
	if err := ledger.Retire(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Retire with an empty identifier = %v, want ErrArgument", err)
	}
	if got := ledger.Stats().Retired; got != 1 {
		t.Fatalf("Stats().Retired = %d, want 1", got)
	}
	if err := ledger.Retire("v41"); err != nil {
		t.Fatalf("Retire(v41): %v", err)
	}
	if view, ok := ledger.Current(); ok || view.Manifest != "" {
		t.Fatalf("Current() with no manifests left = %+v/%v, want none", view, ok)
	}
	if got := ledger.ManifestCount(); got != 0 {
		t.Fatalf("ManifestCount() = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownAndDuplicateArguments(t *testing.T) {
	ledger := newPatch(t)
	if _, err := ledger.RegisterManifest("", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"})); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterManifest with an empty identifier = %v, want ErrArgument", err)
	}
	registerManifest(t, ledger, "v40", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"}))
	if _, err := ledger.RegisterManifest("v40", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"})); !errors.Is(err, impl.ErrDuplicateManifest) {
		t.Fatalf("repeated RegisterManifest = %v, want ErrDuplicateManifest", err)
	}
	if _, err := ledger.RegisterManifest("v41", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterManifest without blocks = %v, want ErrArgument", err)
	}
	if _, err := ledger.Plan("v40", "v41"); !errors.Is(err, impl.ErrUnknownManifest) {
		t.Fatalf("Plan with an unknown target = %v, want ErrUnknownManifest", err)
	}
	if _, err := ledger.Plan("v39", "v40"); !errors.Is(err, impl.ErrUnknownManifest) {
		t.Fatalf("Plan with an unknown source = %v, want ErrUnknownManifest", err)
	}
	if _, err := ledger.Plan("v40", "v40"); !errors.Is(err, impl.ErrSameManifest) {
		t.Fatalf("Plan of a manifest against itself = %v, want ErrSameManifest", err)
	}
	if got := ledger.Stats().Rejects; got != 6 {
		t.Fatalf("Stats().Rejects = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectInvalidBlockSpecs(t *testing.T) {
	ledger := newPatch(t)
	if _, err := ledger.RegisterManifest("v40", []impl.BlockSpec{{ID: "", Size: 10}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("block with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterManifest("v40", []impl.BlockSpec{{ID: "blk-1", Size: 0}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("block of zero size = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterManifest("v40", []impl.BlockSpec{{ID: "blk-1", Size: -5}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("block of negative size = %v, want ErrArgument", err)
	}
	repeated := []impl.BlockSpec{{ID: "blk-1", Size: 10}, {ID: "blk-1", Size: 20}}
	if _, err := ledger.RegisterManifest("v40", repeated); !errors.Is(err, impl.ErrDuplicateBlock) {
		t.Fatalf("repeated block inside one manifest = %v, want ErrDuplicateBlock", err)
	}
	if got := ledger.ManifestCount(); got != 0 {
		t.Fatalf("ManifestCount() = %d, want the rejections to leave the table empty", got)
	}
	if got := ledger.IndexCount(); got != 0 {
		t.Fatalf("IndexCount() = %d, want the rejections to leave the index empty", got)
	}
	if got := ledger.Stats().Rejects; got != 4 {
		t.Fatalf("Stats().Rejects = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRetireAndFetchMisuse(t *testing.T) {
	ledger := newPatch(t)
	registerManifest(t, ledger, "v40", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"}))
	if _, err := ledger.Fetch(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Fetch with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.Fetch("blk-9"); !errors.Is(err, impl.ErrUnknownBlock) {
		t.Fatalf("Fetch of an unknown block = %v, want ErrUnknownBlock", err)
	}
	if err := ledger.Retire(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Retire with an empty identifier = %v, want ErrArgument", err)
	}
	if err := ledger.Retire("v39"); !errors.Is(err, impl.ErrUnknownManifest) {
		t.Fatalf("Retire of an unknown manifest = %v, want ErrUnknownManifest", err)
	}
	if err := ledger.Retire("v40"); err != nil {
		t.Fatalf("Retire(v40): %v", err)
	}
	if err := ledger.Retire("v40"); !errors.Is(err, impl.ErrUnknownManifest) {
		t.Fatalf("repeated Retire = %v, want ErrUnknownManifest", err)
	}
	if got := ledger.Stats().Rejects; got != 5 {
		t.Fatalf("Stats().Rejects = %d, want 5", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want two accepted changes", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestManifestAndBlockQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxManifests: 3,
		MaxBlocks:    3,
		MaxScan:      16,
	}
	ledger := impl.NewPatchDeltaManifest(cfg)
	registerManifest(t, ledger, "v40", blockSpecs(map[string]int32{"blk-1": 10, "blk-2": 20}, []string{"blk-1", "blk-2"}))
	registerManifest(t, ledger, "v41", blockSpecs(map[string]int32{"blk-1": 10, "blk-3": 30}, []string{"blk-1", "blk-3"}))
	if _, err := ledger.RegisterManifest("v42", blockSpecs(map[string]int32{"blk-1": 10, "blk-4": 40}, []string{"blk-1", "blk-4"})); !errors.Is(err, impl.ErrBlockLimit) {
		t.Fatalf("RegisterManifest past the block capacity = %v, want ErrBlockLimit", err)
	}
	registerManifest(t, ledger, "v42", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"}))
	if _, err := ledger.RegisterManifest("v43", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"})); !errors.Is(err, impl.ErrManifestLimit) {
		t.Fatalf("RegisterManifest past the manifest capacity = %v, want ErrManifestLimit", err)
	}
	stats := ledger.Stats()
	if stats.Registered != 3 || stats.Rejects != 2 || stats.Manifests != 3 || stats.Indexed != 3 {
		t.Fatalf("Stats() = %+v, want three manifests over three indexed blocks", stats)
	}
	if got := ledger.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetAndComparisonCount(t *testing.T) {
	ledger := newPatch(t)
	registerManifest(t, ledger, "v40", blockSpecs(map[string]int32{
		"blk-1": 10, "blk-2": 20, "blk-3": 30,
	}, []string{"blk-1", "blk-2", "blk-3"}))
	registerManifest(t, ledger, "v41", blockSpecs(map[string]int32{
		"blk-1": 10, "blk-2": 20, "blk-3": 30, "blk-4": 40,
	}, []string{"blk-1", "blk-2", "blk-3", "blk-4"}))
	plan := planDelta(t, ledger, "v40", "v41")
	if plan.Compared != 4 || plan.Added != 1 || plan.Bytes != 40 {
		t.Fatalf("Plan(v40, v41) = %+v, want four comparisons and forty added bytes", plan)
	}
	stats := ledger.Stats()
	if stats.Compared != 4 || stats.Plans != 1 {
		t.Fatalf("Stats() = %+v, want four comparisons in one plan", stats)
	}
	if stats.Scanned < 1 || stats.Scanned > ledger.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, ledger.Config().MaxScan)
	}
	if view := fetchBlock(t, ledger, "blk-4"); view.Size != 40 {
		t.Fatalf("Fetch(blk-4) = %+v, want the added block", view)
	}
	if got := ledger.Stats().Scanned; got != 1 {
		t.Fatalf("Stats().Scanned after one fetch = %d, want 1", got)
	}
	if got := ledger.IndexCount(); got != 4 {
		t.Fatalf("IndexCount() = %d, want 4", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Manifests: 2, Blocks: 7, Indexed: 4, Live: 4, Bytes: 100, Revision: 2,
	}) {
		t.Fatalf("Summary() = %+v, want four served blocks", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsIndex(t *testing.T) {
	source := newPatch(t)
	registerManifest(t, source, "v40", blockSpecs(map[string]int32{"blk-1": 10, "blk-2": 20}, []string{"blk-1", "blk-2"}))
	registerManifest(t, source, "v41", blockSpecs(map[string]int32{"blk-1": 10, "blk-3": 30}, []string{"blk-1", "blk-3"}))
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPatchDeltaManifest(impl.Config{
		MaxManifests: 20,
		MaxBlocks:    50,
		MaxScan:      64,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testPatchConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testPatchConfig())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	wantStrings(t, "Manifests()", fresh.Manifests(), []string{"v40", "v41"})
	wantStrings(t, "Indexed()", fresh.Indexed(), []string{"blk-1", "blk-2", "blk-3"})
	if view, ok := fresh.Current(); !ok || view != (impl.ManifestView{
		Manifest: "v41", Blocks: 2, Bytes: 40, Current: true, Revision: 2,
	}) {
		t.Fatalf("Current() after restore = %+v/%v, want the newest manifest", view, ok)
	}
	if view, ok := fresh.Block("blk-2"); !ok || view.Block != "blk-2" || view.Refs != 1 {
		t.Fatalf("Block(blk-2) after restore = %+v/%v, want it carried by the index", view, ok)
	}
	if view := fetchBlock(t, fresh, "blk-1"); view.Size != 10 || view.Refs != 2 {
		t.Fatalf("Fetch(blk-1) after restore = %+v, want the shared block", view)
	}
	plan := planDelta(t, fresh, "v40", "v41")
	if plan.Added != 1 || plan.Dropped != 1 || plan.Bytes != 30 {
		t.Fatalf("Plan after restore = %+v, want the same delta as before", plan)
	}
	registered := registerManifest(t, fresh, "v42", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"}))
	if registered.Revision != 3 || registered.Retired != 1 {
		t.Fatalf("RegisterManifest after restore = %+v, want the next revision", registered)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	source := newPatch(t)
	registerManifest(t, source, "v40", blockSpecs(map[string]int32{"blk-1": 10}, []string{"blk-1"}))
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newPatch(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	revision := fresh.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-patch-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Manifest("v40"); !ok || view.Blocks != 1 {
			t.Fatalf("Manifest(v40) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := fresh.Generation(); got != revision {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, revision)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelFetchesOnDistinctBlocks(t *testing.T) {
	ledger := newPatch(t)
	registerManifest(t, ledger, "v41", blockSpecs(map[string]int32{
		"blk-1": 10, "blk-2": 20, "blk-3": 30, "blk-4": 40,
	}, []string{"blk-1", "blk-2", "blk-3", "blk-4"}))
	blocks := map[string]int32{"blk-1": 10, "blk-2": 20, "blk-3": 30, "blk-4": 40}
	var wg sync.WaitGroup
	failures := make(chan error, len(blocks))
	for id := range blocks {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := ledger.Fetch(id); err != nil {
				failures <- err
			}
		}(id)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Fetch: %v", err)
	}
	for id, size := range blocks {
		view := fetchBlock(t, ledger, id)
		if view.Block != id || view.Size != size || !view.Live {
			t.Fatalf("Fetch(%s) = %+v, want the block served at its own size", id, view)
		}
	}
	stats := ledger.Stats()
	if stats.Fetches != int64(len(blocks)) || stats.Rejects != 0 {
		t.Fatalf("Stats() = %+v, want four parallel fetches", stats)
	}
	if got := ledger.IndexCount(); got != len(blocks) {
		t.Fatalf("IndexCount() = %d, want %d", got, len(blocks))
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

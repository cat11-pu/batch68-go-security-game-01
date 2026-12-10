package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-render-graph-alias"
)

func testAliasConfig() impl.Config {
	return impl.Config{
		MaxPasses:  4,
		MaxAliases: 4,
		MaxBytes:   256,
		MaxScan:    32,
	}
}

func newAliasGraph(t *testing.T) *impl.RenderGraphAlias {
	t.Helper()
	return impl.NewRenderGraphAlias(testAliasConfig())
}

func addPass(t *testing.T, graph *impl.RenderGraphAlias, pass string) impl.PassView {
	t.Helper()
	view, err := graph.AddPass(pass)
	if err != nil {
		t.Fatalf("AddPass(%s): %v", pass, err)
	}
	return view
}

func endPass(t *testing.T, graph *impl.RenderGraphAlias, pass string) impl.PassReport {
	t.Helper()
	report, err := graph.EndPass(pass)
	if err != nil {
		t.Fatalf("EndPass(%s): %v", pass, err)
	}
	checkScan(t, report.Scanned, graph.Config().MaxScan)
	return report
}

func acquireRange(t *testing.T, graph *impl.RenderGraphAlias, pass string, length int64) impl.AcquireReceipt {
	t.Helper()
	receipt, err := graph.Acquire(pass, length)
	if err != nil {
		t.Fatalf("Acquire(%s, %d): %v", pass, length, err)
	}
	checkScan(t, receipt.Scanned, graph.Config().MaxScan)
	return receipt
}

func acquireAtRange(t *testing.T, graph *impl.RenderGraphAlias, pass string, offset, length int64) impl.AcquireReceipt {
	t.Helper()
	receipt, err := graph.AcquireAt(pass, offset, length)
	if err != nil {
		t.Fatalf("AcquireAt(%s, %d, %d): %v", pass, offset, length, err)
	}
	checkScan(t, receipt.Scanned, graph.Config().MaxScan)
	return receipt
}

func releaseAlias(t *testing.T, graph *impl.RenderGraphAlias, handle uint64) impl.ReleaseReport {
	t.Helper()
	report, err := graph.Release(handle)
	if err != nil {
		t.Fatalf("Release(%d): %v", handle, err)
	}
	checkScan(t, report.Scanned, graph.Config().MaxScan)
	return report
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 0 and %d", scanned, max)
	}
}

func wantHandles(t *testing.T, what string, got, want []uint64) {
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

func wantPasses(t *testing.T, what string, got, want []string) {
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

func TestNewGraphReportsEmptyState(t *testing.T) {
	graph := impl.NewRenderGraphAlias(testAliasConfig())
	if got := graph.Config(); got != testAliasConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testAliasConfig())
	}
	if got := graph.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := graph.Passes(); len(got) != 0 {
		t.Fatalf("Passes() = %v, want none", got)
	}
	if got := graph.PassCount(); got != 0 {
		t.Fatalf("PassCount() = %d, want 0", got)
	}
	if view, ok := graph.Pass("shadow"); ok || view.Pass != "" {
		t.Fatalf("Pass(shadow) = %+v/%v, want an unknown pass", view, ok)
	}
	wantHandles(t, "Handles(shadow)", graph.Handles("shadow"), nil)
	if got := graph.AliasCount(); got != 0 {
		t.Fatalf("AliasCount() = %d, want 0", got)
	}
	if got := graph.Resident(); got != 0 {
		t.Fatalf("Resident() = %d, want 0", got)
	}
	if got := graph.Free(); got != 256 {
		t.Fatalf("Free() = %d, want the whole arena", got)
	}
	if got := graph.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := graph.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := graph.LastAcquire(); got != (impl.AcquireReceipt{}) {
		t.Fatalf("LastAcquire() = %+v, want zero", got)
	}
	if got := graph.LastRelease(); got != (impl.ReleaseReport{}) {
		t.Fatalf("LastRelease() = %+v, want zero", got)
	}
	if got := graph.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate() on an empty graph: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	graph := newAliasGraph(t)
	addPass(t, graph, "shadow")
	addPass(t, graph, "light")
	tight := testAliasConfig()
	tight.MaxPasses = 1
	if err := graph.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the declared passes = %v, want ErrConfig", err)
	}
	if got := graph.Config(); got != testAliasConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxPasses: 6, MaxAliases: 6, MaxBytes: 512, MaxScan: 40}
	if err := graph.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := graph.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := addPass(t, graph, "ui")
	if view != (impl.PassView{Pass: "ui", Order: 2, Revision: 3}) {
		t.Fatalf("AddPass(ui) = %+v, want the third declaration at revision 3", view)
	}
	if err := graph.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.MaxBytes = -1
	if err := graph.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative arena = %v, want ErrConfig", err)
	}
	stats := graph.Stats()
	if stats.Passes != 3 || stats.Rejected != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three passes and three rejections", stats)
	}
	if got := graph.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want declarations to leave it at 3", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddPassIndexesOrder(t *testing.T) {
	graph := newAliasGraph(t)
	first := addPass(t, graph, "shadow")
	if first != (impl.PassView{Pass: "shadow", Order: 0, Revision: 1}) {
		t.Fatalf("AddPass(shadow) = %+v, want order 0 at revision 1", first)
	}
	second := addPass(t, graph, "light")
	if second != (impl.PassView{Pass: "light", Order: 1, Revision: 2}) {
		t.Fatalf("AddPass(light) = %+v, want order 1 at revision 2", second)
	}
	if got := graph.PassCount(); got != 2 {
		t.Fatalf("PassCount() = %d, want 2", got)
	}
	wantPasses(t, "Passes()", graph.Passes(), []string{"shadow", "light"})
	if view, ok := graph.Pass("light"); !ok || view != (impl.PassView{Pass: "light", Order: 1, Revision: 2}) {
		t.Fatalf("Pass(light) = %+v/%v, want the declared pass", view, ok)
	}
	if _, err := graph.AddPass("shadow"); !errors.Is(err, impl.ErrDuplicatePass) {
		t.Fatalf("repeated AddPass(shadow) = %v, want ErrDuplicatePass", err)
	}
	if _, err := graph.AddPass(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddPass with an empty identifier = %v, want ErrArgument", err)
	}
	addPass(t, graph, "ui")
	addPass(t, graph, "post")
	if _, err := graph.AddPass("overlay"); !errors.Is(err, impl.ErrPassLimit) {
		t.Fatalf("AddPass past the pass cap = %v, want ErrPassLimit", err)
	}
	if got := graph.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := graph.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureArenaBudgetOnEmptyGraph(t *testing.T) {
	graph := newAliasGraph(t)
	narrow := testAliasConfig()
	narrow.MaxBytes = 128
	narrow.MaxAliases = 2
	if err := graph.Configure(narrow); err != nil {
		t.Fatalf("Configure(%+v): %v", narrow, err)
	}
	if got := graph.Config(); got != narrow {
		t.Fatalf("Config() = %+v, want %+v", got, narrow)
	}
	if got := graph.Free(); got != 128 {
		t.Fatalf("Free() = %d, want the narrowed arena", got)
	}
	if got := graph.Resident(); got != 0 {
		t.Fatalf("Resident() = %d, want 0", got)
	}
	broken := narrow
	broken.MaxScan = -1
	if err := graph.Configure(broken); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if got := graph.Config(); got != narrow {
		t.Fatalf("Config() after a rejected configure = %+v, want %+v", got, narrow)
	}
	stats := graph.Stats()
	if stats.Passes != 0 || stats.Aliases != 0 || stats.Rejected != 1 || stats.Revision != 0 {
		t.Fatalf("Stats() = %+v, want one rejection and no mutations", stats)
	}
	if got := graph.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want configure to leave it at 0", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAcquireKeepsLifetimesSeparate(t *testing.T) {
	graph := newAliasGraph(t)
	if got := addPass(t, graph, "shadow"); got.Revision != 1 {
		t.Fatalf("AddPass(shadow) = %+v, want revision 1", got)
	}
	addPass(t, graph, "light")
	first := acquireRange(t, graph, "shadow", 64)
	if first.Handle != 1 || first.Pass != "shadow" || first.Length != 64 || first.Offset != 0 {
		t.Fatalf("Acquire(shadow, 64) = %+v, want handle 1 at offset 0", first)
	}
	if first.Resident != 64 || first.Aliases != 1 {
		t.Fatalf("Acquire(shadow, 64) = %+v, want 64 resident bytes and one handle", first)
	}
	if first.Generation != 3 || first.Revision != 3 {
		t.Fatalf("Acquire(shadow, 64) = %+v, want generation 3", first)
	}
	second := acquireRange(t, graph, "light", 64)
	if second.Handle != 2 || second.Pass != "light" || second.Length != 64 || second.Offset != 64 {
		t.Fatalf("Acquire(light, 64) = %+v, want handle 2 at offset 64", second)
	}
	if second.Resident != 128 || second.Aliases != 2 {
		t.Fatalf("Acquire(light, 64) = %+v, want two separate live ranges", second)
	}
	if view, ok := graph.Handle(1); !ok || view != (impl.AliasView{
		Handle: 1, Pass: "shadow", Length: 64, Offset: 0, Generation: 3, Revision: 3,
	}) {
		t.Fatalf("Handle(1) = %+v/%v, want the shadow range", view, ok)
	}
	if view, ok := graph.Handle(2); !ok || view.Offset != 64 || view.Pass != "light" {
		t.Fatalf("Handle(2) = %+v/%v, want the light range", view, ok)
	}
	wantHandles(t, "Handles(shadow)", graph.Handles("shadow"), []uint64{1})
	wantHandles(t, "Handles(light)", graph.Handles("light"), []uint64{2})
	if got := graph.AliasCount(); got != 2 {
		t.Fatalf("AliasCount() = %d, want 2", got)
	}
	if got := graph.Resident(); got != 128 {
		t.Fatalf("Resident() = %d, want 128", got)
	}
	if got := graph.Free(); got != 128 {
		t.Fatalf("Free() = %d, want 128", got)
	}
	if got := graph.Summary(); got != (impl.Summary{Passes: 2, Open: 2, Aliases: 2, Resident: 128, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two open passes over two ranges", got)
	}
	if _, err := graph.AcquireAt("shadow", 32, 32); !errors.Is(err, impl.ErrLifetimeOverlap) {
		t.Fatalf("AcquireAt over a live range = %v, want ErrLifetimeOverlap", err)
	}
	if got := graph.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseDropsHandleAndBytes(t *testing.T) {
	graph := newAliasGraph(t)
	addPass(t, graph, "shadow")
	first := acquireRange(t, graph, "shadow", 64)
	report := releaseAlias(t, graph, first.Handle)
	report.Scanned = 0
	if report != (impl.ReleaseReport{
		Handle: 1, Pass: "shadow", Length: 64, Resident: 0, Aliases: 0, Revision: 3,
	}) {
		t.Fatalf("Release(1) = %+v, want the range returned at revision 3", report)
	}
	if view, ok := graph.Handle(1); ok || view.Handle != 0 {
		t.Fatalf("Handle(1) after release = %+v/%v, want no handle", view, ok)
	}
	wantHandles(t, "Handles(shadow)", graph.Handles("shadow"), nil)
	if got := graph.AliasCount(); got != 0 {
		t.Fatalf("AliasCount() = %d, want 0", got)
	}
	if got := graph.Resident(); got != 0 {
		t.Fatalf("Resident() = %d, want 0", got)
	}
	if got := graph.Free(); got != 256 {
		t.Fatalf("Free() = %d, want the whole arena", got)
	}
	if _, err := graph.Release(1); !errors.Is(err, impl.ErrUnknownHandle) {
		t.Fatalf("repeated Release(1) = %v, want ErrUnknownHandle", err)
	}
	stats := graph.Stats()
	if stats.Acquires != 1 || stats.Releases != 1 || stats.Rejected != 1 || stats.Aliases != 0 {
		t.Fatalf("Stats() = %+v, want one acquisition and one release", stats)
	}
	if got := graph.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEndPassClosesEmptyPass(t *testing.T) {
	graph := newAliasGraph(t)
	addPass(t, graph, "shadow")
	addPass(t, graph, "light")
	report := endPass(t, graph, "shadow")
	report.Scanned = 0
	if report != (impl.PassReport{Pass: "shadow", Order: 0, Revision: 3}) {
		t.Fatalf("EndPass(shadow) = %+v, want an empty close at revision 3", report)
	}
	if view, ok := graph.Pass("shadow"); !ok || !view.Closed || view.Handles != 0 {
		t.Fatalf("Pass(shadow) = %+v/%v, want a closed pass without handles", view, ok)
	}
	if got := graph.PassCount(); got != 2 {
		t.Fatalf("PassCount() = %d, want the closed pass kept in the order", got)
	}
	wantPasses(t, "Passes()", graph.Passes(), []string{"shadow", "light"})
	if _, err := graph.Acquire("shadow", 64); !errors.Is(err, impl.ErrPassClosed) {
		t.Fatalf("Acquire into a closed pass = %v, want ErrPassClosed", err)
	}
	if _, err := graph.EndPass("shadow"); !errors.Is(err, impl.ErrPassClosed) {
		t.Fatalf("repeated EndPass = %v, want ErrPassClosed", err)
	}
	receipt := acquireRange(t, graph, "light", 64)
	if receipt.Offset != 0 || receipt.Aliases != 1 {
		t.Fatalf("Acquire(light, 64) = %+v, want the first range", receipt)
	}
	stats := graph.Stats()
	if stats.Ends != 1 || stats.Rejected != 2 || stats.Open != 1 || stats.Aliases != 1 {
		t.Fatalf("Stats() = %+v, want one close and two rejections", stats)
	}
	if got := graph.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactReclaimsFreedBytes(t *testing.T) {
	graph := newAliasGraph(t)
	addPass(t, graph, "shadow")
	addPass(t, graph, "light")
	first := acquireRange(t, graph, "shadow", 64)
	second := acquireRange(t, graph, "light", 64)
	if second.Offset != 64 {
		t.Fatalf("Acquire(light, 64) = %+v, want offset 64 before compaction", second)
	}
	releaseAlias(t, graph, first.Handle)
	report, err := graph.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkScan(t, report.Scanned, testAliasConfig().MaxScan)
	if report.Before != 64 || report.After != 64 || report.Resident != 64 {
		t.Fatalf("Compact() = %+v, want the live range kept at 64 resident bytes", report)
	}
	if got := graph.Resident(); got != 64 {
		t.Fatalf("Resident() after compact = %d, want 64", got)
	}
	if got := graph.Free(); got != 192 {
		t.Fatalf("Free() after compact = %d, want 192", got)
	}
	if view, ok := graph.Handle(second.Handle); !ok || view.Length != 64 {
		t.Fatalf("Handle(%d) after compact = %+v/%v, want the live range", second.Handle, view, ok)
	}
	if got := graph.AliasCount(); got != 1 {
		t.Fatalf("AliasCount() = %d, want 1", got)
	}
	if got := graph.LastCompact(); got.Resident != 64 || got.Before != 64 {
		t.Fatalf("LastCompact() = %+v, want the recorded pass", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPasses(t *testing.T) {
	graph := newAliasGraph(t)
	if _, err := graph.AddPass(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddPass with an empty identifier = %v, want ErrArgument", err)
	}
	addPass(t, graph, "shadow")
	if _, err := graph.AddPass("shadow"); !errors.Is(err, impl.ErrDuplicatePass) {
		t.Fatalf("repeated AddPass = %v, want ErrDuplicatePass", err)
	}
	addPass(t, graph, "light")
	addPass(t, graph, "ui")
	addPass(t, graph, "post")
	if _, err := graph.AddPass("overlay"); !errors.Is(err, impl.ErrPassLimit) {
		t.Fatalf("AddPass past the cap = %v, want ErrPassLimit", err)
	}
	if _, err := graph.EndPass("ghost"); !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("EndPass for an unknown pass = %v, want ErrUnknownPass", err)
	}
	if _, err := graph.Acquire("ghost", 64); !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("Acquire for an unknown pass = %v, want ErrUnknownPass", err)
	}
	if view, ok := graph.Pass("ghost"); ok || view.Pass != "" {
		t.Fatalf("Pass(ghost) = %+v/%v, want no pass", view, ok)
	}
	if got := graph.PassCount(); got != 4 {
		t.Fatalf("PassCount() = %d, want 4", got)
	}
	stats := graph.Stats()
	if stats.Rejected != 5 || stats.Passes != 4 || stats.Acquires != 0 {
		t.Fatalf("Stats() = %+v, want four passes and five rejections", stats)
	}
	if got := graph.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 4", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedAcquires(t *testing.T) {
	graph := newAliasGraph(t)
	addPass(t, graph, "shadow")
	if _, err := graph.Acquire("shadow", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Acquire with a zero length = %v, want ErrArgument", err)
	}
	if _, err := graph.Acquire("shadow", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Acquire with a negative length = %v, want ErrArgument", err)
	}
	if _, err := graph.Acquire("shadow", 300); !errors.Is(err, impl.ErrOutOfSpace) {
		t.Fatalf("Acquire larger than the arena = %v, want ErrOutOfSpace", err)
	}
	if _, err := graph.AcquireAt("shadow", -8, 8); !errors.Is(err, impl.ErrOutOfSpace) {
		t.Fatalf("AcquireAt with a negative offset = %v, want ErrOutOfSpace", err)
	}
	first := acquireAtRange(t, graph, "shadow", 0, 64)
	if first.Offset != 0 || first.Handle != 1 {
		t.Fatalf("AcquireAt(shadow, 0, 64) = %+v, want handle 1 at offset 0", first)
	}
	if _, err := graph.AcquireAt("shadow", 32, 32); !errors.Is(err, impl.ErrLifetimeOverlap) {
		t.Fatalf("AcquireAt over a live range = %v, want ErrLifetimeOverlap", err)
	}
	if _, err := graph.AcquireAt("shadow", 0, 64); !errors.Is(err, impl.ErrLifetimeOverlap) {
		t.Fatalf("AcquireAt over the same range = %v, want ErrLifetimeOverlap", err)
	}
	if _, err := graph.AcquireAt("shadow", 300, 8); !errors.Is(err, impl.ErrOutOfSpace) {
		t.Fatalf("AcquireAt past the arena = %v, want ErrOutOfSpace", err)
	}
	second := acquireAtRange(t, graph, "shadow", 64, 64)
	if second.Offset != 64 || second.Resident != 128 {
		t.Fatalf("AcquireAt(shadow, 64, 64) = %+v, want the second range", second)
	}
	if view, ok := graph.Handle(second.Handle); !ok || view.Offset != 64 {
		t.Fatalf("Handle(%d) = %+v/%v, want offset 64", second.Handle, view, ok)
	}
	stats := graph.Stats()
	if stats.Rejected != 7 || stats.Acquires != 2 || stats.Resident != 128 {
		t.Fatalf("Stats() = %+v, want two acquisitions and seven rejections", stats)
	}
	if got := graph.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRelease(t *testing.T) {
	graph := newAliasGraph(t)
	addPass(t, graph, "shadow")
	first := acquireRange(t, graph, "shadow", 64)
	releaseAlias(t, graph, first.Handle)
	if _, err := graph.Release(first.Handle); !errors.Is(err, impl.ErrUnknownHandle) {
		t.Fatalf("repeated Release = %v, want ErrUnknownHandle", err)
	}
	if _, err := graph.Release(0); !errors.Is(err, impl.ErrUnknownHandle) {
		t.Fatalf("Release(0) = %v, want ErrUnknownHandle", err)
	}
	if _, err := graph.Release(99); !errors.Is(err, impl.ErrUnknownHandle) {
		t.Fatalf("Release(99) = %v, want ErrUnknownHandle", err)
	}
	stats := graph.Stats()
	if stats.Releases != 1 || stats.Rejected != 3 || stats.Aliases != 0 || stats.Resident != 0 {
		t.Fatalf("Stats() = %+v, want one release and three rejections", stats)
	}
	if got := graph.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected releases to leave it at 3", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPassAndAliasQuotas(t *testing.T) {
	cfg := impl.Config{MaxPasses: 3, MaxAliases: 2, MaxBytes: 1024, MaxScan: 32}
	graph := impl.NewRenderGraphAlias(cfg)
	addPass(t, graph, "p0")
	addPass(t, graph, "p1")
	addPass(t, graph, "p2")
	if _, err := graph.AddPass("p3"); !errors.Is(err, impl.ErrPassLimit) {
		t.Fatalf("AddPass past the pass cap = %v, want ErrPassLimit", err)
	}
	first := acquireRange(t, graph, "p0", 64)
	second := acquireRange(t, graph, "p1", 64)
	if first.Offset != 0 || second.Offset != 64 {
		t.Fatalf("acquisitions = %d and %d, want offsets 0 and 64", first.Offset, second.Offset)
	}
	if _, err := graph.Acquire("p2", 64); !errors.Is(err, impl.ErrAliasLimit) {
		t.Fatalf("Acquire past the alias cap = %v, want ErrAliasLimit", err)
	}
	releaseAlias(t, graph, first.Handle)
	third := acquireRange(t, graph, "p2", 64)
	if third.Offset != 0 || third.Aliases != 2 || third.Resident != 128 {
		t.Fatalf("Acquire(p2, 64) after one release = %+v, want the freed range reused", third)
	}
	if view, ok := graph.Handle(third.Handle); !ok || view.Pass != "p2" {
		t.Fatalf("Handle(%d) = %+v/%v, want the third range", third.Handle, view, ok)
	}
	stats := graph.Stats()
	if stats.Passes != 3 || stats.Acquires != 3 || stats.Releases != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want three acquisitions, one release and two rejections", stats)
	}
	if got := graph.Summary(); got != (impl.Summary{Passes: 3, Open: 3, Aliases: 2, Resident: 128, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want two live ranges", got)
	}
	if got := graph.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestByteAndScanBudgets(t *testing.T) {
	cfg := impl.Config{MaxPasses: 4, MaxAliases: 4, MaxBytes: 128, MaxScan: 32}
	graph := impl.NewRenderGraphAlias(cfg)
	addPass(t, graph, "a")
	addPass(t, graph, "b")
	addPass(t, graph, "c")
	first := acquireRange(t, graph, "a", 64)
	second := acquireRange(t, graph, "b", 64)
	if first.Offset != 0 || second.Offset != 64 {
		t.Fatalf("acquisitions = %d and %d, want offsets 0 and 64", first.Offset, second.Offset)
	}
	if _, err := graph.Acquire("c", 64); !errors.Is(err, impl.ErrOutOfSpace) {
		t.Fatalf("Acquire past the arena = %v, want ErrOutOfSpace", err)
	}
	report := releaseAlias(t, graph, first.Handle)
	if report.Resident != 64 || report.Aliases != 1 {
		t.Fatalf("Release(1) = %+v, want one range left", report)
	}
	third := acquireRange(t, graph, "c", 64)
	if third.Offset != 0 || third.Resident != 128 || third.Aliases != 2 {
		t.Fatalf("Acquire(c, 64) = %+v, want the freed gap reused", third)
	}
	if third.Scanned < 1 || third.Scanned > cfg.MaxScan {
		t.Fatalf("Acquire inspected %d ranges, want between 1 and %d", third.Scanned, cfg.MaxScan)
	}
	stats := graph.Stats()
	if stats.Acquires != 3 || stats.Releases != 1 || stats.Rejected != 1 || stats.Resident != 128 {
		t.Fatalf("Stats() = %+v, want three acquisitions over one rejection", stats)
	}
	if got := graph.Summary(); got != (impl.Summary{Passes: 3, Open: 3, Aliases: 2, Resident: 128, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want the arena full again", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newAliasGraph(t)
	addPass(t, source, "shadow")
	addPass(t, source, "light")
	first := acquireRange(t, source, "shadow", 64)
	second := acquireRange(t, source, "light", 32)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRenderGraphAlias(impl.Config{MaxPasses: 8, MaxAliases: 8, MaxBytes: 1024, MaxScan: 50})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testAliasConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testAliasConfig())
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.PassCount(); got != 2 {
		t.Fatalf("PassCount() after restore = %d, want 2", got)
	}
	if got := fresh.AliasCount(); got != 2 {
		t.Fatalf("AliasCount() after restore = %d, want 2", got)
	}
	if got := fresh.Resident(); got != 96 {
		t.Fatalf("Resident() after restore = %d, want 96", got)
	}
	if got := fresh.Free(); got != 160 {
		t.Fatalf("Free() after restore = %d, want 160", got)
	}
	if view, ok := fresh.Handle(first.Handle); !ok || view != (impl.AliasView{
		Handle: 1, Pass: "shadow", Length: 64, Offset: 0, Generation: 3, Revision: 3,
	}) {
		t.Fatalf("Handle(1) after restore = %+v/%v, want the shadow range", view, ok)
	}
	if view, ok := fresh.Handle(second.Handle); !ok || view.Offset != 64 || view.Length != 32 {
		t.Fatalf("Handle(2) after restore = %+v/%v, want the light range", view, ok)
	}
	third := acquireRange(t, fresh, "light", 64)
	if third.Offset != 96 || third.Resident != 160 || third.Revision != 5 {
		t.Fatalf("Acquire(light, 64) after restore = %+v, want the restored arena continued", third)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-alias-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.AliasCount(); got != 3 {
			t.Fatalf("AliasCount() after rejected payload %d = %d, want it unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 5", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAcquiresOnDistinctPasses(t *testing.T) {
	cfg := impl.Config{MaxPasses: 6, MaxAliases: 6, MaxBytes: 1024, MaxScan: 32}
	graph := impl.NewRenderGraphAlias(cfg)
	passes := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, pass := range passes {
		addPass(t, graph, pass)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(passes))
	for _, pass := range passes {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := graph.Acquire(name, 64); err != nil {
				failures <- err
			}
		}(pass)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Acquire: %v", err)
	}
	if got := graph.AliasCount(); got != 6 {
		t.Fatalf("AliasCount() = %d, want 6", got)
	}
	if got := graph.Resident(); got != 384 {
		t.Fatalf("Resident() = %d, want 384 distinct bytes", got)
	}
	for index, pass := range passes {
		handles := graph.Handles(pass)
		if len(handles) != 1 {
			t.Fatalf("Handles(%s) = %v, want exactly one", pass, handles)
		}
		view, ok := graph.Handle(handles[0])
		if !ok || view.Pass != pass || view.Offset != int64(index*64) {
			t.Fatalf("Handle(%d) = %+v/%v, want %s at offset %d", handles[0], view, ok, pass, index*64)
		}
	}
	stats := graph.Stats()
	if stats.Acquires != 6 || stats.Rejected != 0 || stats.Aliases != 6 || stats.Resident != 384 {
		t.Fatalf("Stats() = %+v, want six parallel acquisitions", stats)
	}
	if got := graph.Summary(); got != (impl.Summary{Passes: 6, Open: 6, Aliases: 6, Resident: 384, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want six live ranges", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

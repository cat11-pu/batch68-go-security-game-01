package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-span-retention-budget"
)

func testGraphLimits() impl.GraphLimits {
	return impl.GraphLimits{
		MaxTraces: 6,
		MaxSpans:  64,
		MaxDepth:  3,
		RingSlots: 8,
		PinBudget: 4,
	}
}

func registerTestTrace(t *testing.T, g *impl.TraceGraph, traceID, service string) impl.TraceView {
	t.Helper()
	view, err := g.RegisterTrace(traceID, service)
	if err != nil {
		t.Fatalf("RegisterTrace(%q,%q): %v", traceID, service, err)
	}
	return view
}

func attachTestSpan(t *testing.T, g *impl.TraceGraph, spanID, traceID, parentID, operation string, durationMicros int64) impl.SpanView {
	t.Helper()
	view, err := g.Attach(spanID, traceID, parentID, operation, durationMicros)
	if err != nil {
		t.Fatalf("Attach(%q,%q,%q): %v", spanID, traceID, parentID, err)
	}
	return view
}

func sameSpanIDs(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := make(map[string]int, len(got))
	for _, id := range got {
		seen[id]++
	}
	for _, id := range want {
		seen[id]--
		if seen[id] < 0 {
			return false
		}
	}
	for _, count := range seen {
		if count != 0 {
			return false
		}
	}
	return true
}

func TestApplyLimitsAdoptsGraphBounds(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	if got := g.Limits(); got != testGraphLimits() {
		t.Fatalf("Limits() = %+v, want the constructor bounds", got)
	}
	next := impl.GraphLimits{MaxTraces: 9, MaxSpans: 128, MaxDepth: 6, RingSlots: 12, PinBudget: 8}
	if err := g.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := g.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	if got := g.Watermark(); got != next.RingSlots {
		t.Fatalf("Watermark() = %d, want the new ring size %d", got, next.RingSlots)
	}
	bad := next
	bad.PinBudget = 0
	if err := g.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with a zero pin budget = %v, want ErrInvalidArgument", err)
	}
	if got := g.Limits(); got != next {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous bounds %+v", got, next)
	}
	if stats := g.Stats(); stats.Traces != 0 || stats.Spans != 0 || stats.Trims != 0 {
		t.Fatalf("Stats() = %+v, want an empty graph", stats)
	}
}

func TestApplyLimitsRejectsDegenerateBounds(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	cases := []impl.GraphLimits{
		{MaxTraces: 0, MaxSpans: 10, MaxDepth: 2, RingSlots: 4, PinBudget: 2},
		{MaxTraces: 2, MaxSpans: 0, MaxDepth: 2, RingSlots: 4, PinBudget: 2},
		{MaxTraces: 2, MaxSpans: 10, MaxDepth: 0, RingSlots: 4, PinBudget: 2},
		{MaxTraces: 2, MaxSpans: 10, MaxDepth: 2, RingSlots: 0, PinBudget: 2},
		{MaxTraces: 2, MaxSpans: 10, MaxDepth: 2, RingSlots: 4, PinBudget: 0},
	}
	for i, cfg := range cases {
		if err := g.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := g.Limits(); got != testGraphLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestFreshGraphSeedsRingWatermark(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	if got := g.Limits(); got != testGraphLimits() {
		t.Fatalf("Limits() = %+v, want %+v", got, testGraphLimits())
	}
	if got := g.Watermark(); got != testGraphLimits().RingSlots {
		t.Fatalf("Watermark() = %d, want the ring size %d", got, testGraphLimits().RingSlots)
	}
	if got := g.LiveCount(); got != 0 {
		t.Fatalf("LiveCount() = %d, want 0", got)
	}
	if got := g.EvictedCount(); got != 0 {
		t.Fatalf("EvictedCount() = %d, want 0", got)
	}
	if list := g.TraceIDs(); len(list) != 0 {
		t.Fatalf("TraceIDs() = %+v, want no traces", list)
	}
	if list := g.PinnedSpans(); len(list) != 0 {
		t.Fatalf("PinnedSpans() = %+v, want no pins", list)
	}
	if stats := g.Stats(); stats.Attached != 0 || stats.Evictions != 0 || stats.Compares != 0 {
		t.Fatalf("Stats() = %+v, want zero activity", stats)
	}
}

func TestRegisterTraceReportsCausalRoot(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	view := registerTestTrace(t, g, "trace-a", "checkout")
	want := impl.TraceView{TraceID: "trace-a", Service: "checkout", Sequence: 1}
	if view != want {
		t.Fatalf("RegisterTrace = %+v, want %+v", view, want)
	}
	stored, ok := g.TraceInfo("trace-a")
	if !ok || stored != want {
		t.Fatalf("TraceInfo = %+v/%v, want the registered trace", stored, ok)
	}
	if list := g.TraceIDs(); len(list) != 1 || list[0] != "trace-a" {
		t.Fatalf("TraceIDs() = %+v, want trace-a", list)
	}
	if stats := g.Stats(); stats.Traces != 1 || stats.Spans != 0 {
		t.Fatalf("Stats() = %+v, want one empty trace", stats)
	}
	if _, err := g.RegisterTrace("trace-a", "ledger"); !errors.Is(err, impl.ErrTraceExists) {
		t.Fatalf("duplicate trace = %v, want ErrTraceExists", err)
	}
}

func TestAttachBuildsDependencyChain(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	registerTestTrace(t, g, "trace-a", "checkout")
	root := attachTestSpan(t, g, "s0", "trace-a", "", "accept", 10)
	if root.Depth != 0 || root.State != impl.SpanAttached || root.ParentID != "" {
		t.Fatalf("root span = %+v, want an attached depth-zero span", root)
	}
	child := attachTestSpan(t, g, "s1", "trace-a", "s0", "charge", 20)
	grand := attachTestSpan(t, g, "s2", "trace-a", "s1", "capture", 30)
	if child.Depth != 1 || grand.Depth != 2 {
		t.Fatalf("depths = %d/%d, want 1/2", child.Depth, grand.Depth)
	}
	if got := g.ParentOf("s2"); got != "s1" {
		t.Fatalf("ParentOf(s2) = %q, want s1", got)
	}
	if got := g.ChildrenOf("s0"); !sameSpanIDs(got, "s1") {
		t.Fatalf("ChildrenOf(s0) = %+v, want s1", got)
	}
	if got := g.DepthOf("s2"); got != 2 {
		t.Fatalf("DepthOf(s2) = %d, want 2", got)
	}
	chain, err := g.CausalChain("s2")
	if err != nil {
		t.Fatalf("CausalChain(s2): %v", err)
	}
	if len(chain) != 3 || chain[0].SpanID != "s0" || chain[1].SpanID != "s1" || chain[2].SpanID != "s2" {
		t.Fatalf("CausalChain = %+v, want s0,s1,s2", chain)
	}
	spans := g.TraceSpans("trace-a")
	if len(spans) != 3 || spans[0].SpanID != "s0" || spans[2].SpanID != "s2" {
		t.Fatalf("TraceSpans = %+v, want three attachment-ordered spans", spans)
	}
	info, ok := g.TraceInfo("trace-a")
	if !ok || info.Spans != 3 || info.Roots != 1 || info.Pinned != 0 || info.Evicted != 0 {
		t.Fatalf("TraceInfo = %+v/%v, want three spans under one root", info, ok)
	}
	if stats := g.Stats(); stats.Spans != 3 || stats.Roots != 1 || stats.Attached != 3 {
		t.Fatalf("Stats() = %+v, want three attached spans", stats)
	}
}

func TestMarkRootCausePinsAncestorChain(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	registerTestTrace(t, g, "trace-a", "checkout")
	attachTestSpan(t, g, "s0", "trace-a", "", "accept", 10)
	attachTestSpan(t, g, "s1", "trace-a", "s0", "charge", 20)
	attachTestSpan(t, g, "s2", "trace-a", "s1", "capture", 30)

	pinned, err := g.MarkRootCause("s2", "deadline")
	if err != nil {
		t.Fatalf("MarkRootCause: %v", err)
	}
	if pinned.State != impl.SpanPinned || pinned.RootCause != "deadline" {
		t.Fatalf("marked span = %+v, want a pinned deadline span", pinned)
	}
	for _, id := range []string{"s0", "s1"} {
		view, ok := g.Span(id)
		if !ok || view.State != impl.SpanPinned {
			t.Fatalf("ancestor %s = %+v/%v, want pinned", id, view, ok)
		}
	}
	if list := g.PinnedSpans(); !sameSpanIDs(list, "s0", "s1", "s2") {
		t.Fatalf("PinnedSpans() = %+v, want the whole chain", list)
	}
	info, ok := g.TraceInfo("trace-a")
	if !ok || info.Pinned != 3 {
		t.Fatalf("TraceInfo = %+v/%v, want three pinned spans", info, ok)
	}
	if stats := g.Stats(); stats.Pinned != 3 || stats.PinMarks != 1 {
		t.Fatalf("Stats() = %+v, want one mark pinning three spans", stats)
	}

	if _, err := g.ClearRootCause("s2"); err != nil {
		t.Fatalf("ClearRootCause: %v", err)
	}
	if list := g.PinnedSpans(); len(list) != 0 {
		t.Fatalf("PinnedSpans() = %+v, want the chain released", list)
	}
	if view, ok := g.Span("s0"); !ok || view.State != impl.SpanAttached {
		t.Fatalf("ancestor after release = %+v/%v, want attached", view, ok)
	}
}

func TestTrimEvictsOldestUnpinned(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	registerTestTrace(t, g, "trace-a", "checkout")
	ids := []string{"span-0", "span-1", "span-2", "span-3", "span-4"}
	for i, id := range ids {
		attachTestSpan(t, g, id, "trace-a", "", "op", int64(10+i))
	}
	if err := g.SetWatermark(2); err != nil {
		t.Fatalf("SetWatermark: %v", err)
	}
	result, err := g.Trim()
	if err != nil {
		t.Fatalf("Trim: %v", err)
	}
	want := impl.TrimResult{Evicted: 3, Live: 2, Pinned: 0, Unpinned: 2, Watermark: 2}
	if result != want {
		t.Fatalf("Trim = %+v, want %+v", result, want)
	}
	for _, id := range ids[:3] {
		if _, ok := g.Span(id); ok {
			t.Fatalf("Span(%s) reports an evicted span", id)
		}
	}
	for _, id := range ids[3:] {
		if _, ok := g.Span(id); !ok {
			t.Fatalf("Span(%s) missing after trim", id)
		}
	}
	if list := g.EvictedSpans(); !sameSpanIDs(list, ids[:3]...) {
		t.Fatalf("EvictedSpans() = %+v, want the three oldest spans", list)
	}
	if got := g.LiveCount(); got != 2 {
		t.Fatalf("LiveCount() = %d, want 2", got)
	}
	if got := g.EvictedCount(); got != 3 {
		t.Fatalf("EvictedCount() = %d, want 3", got)
	}
	info, ok := g.TraceInfo("trace-a")
	if !ok || info.Spans != 2 || info.Evicted != 3 {
		t.Fatalf("TraceInfo = %+v/%v, want two live spans and three evictions", info, ok)
	}
	if stats := g.Stats(); stats.Evictions != 3 || stats.Trims != 1 {
		t.Fatalf("Stats() = %+v, want three evictions in one trim", stats)
	}
}

func TestTrimRetainsPinnedRootCauseChain(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	registerTestTrace(t, g, "trace-a", "checkout")
	attachTestSpan(t, g, "s0", "trace-a", "", "accept", 10)
	attachTestSpan(t, g, "s1", "trace-a", "s0", "charge", 20)
	attachTestSpan(t, g, "s2", "trace-a", "s1", "capture", 30)
	if _, err := g.MarkRootCause("s2", "timeout"); err != nil {
		t.Fatalf("MarkRootCause: %v", err)
	}
	for i := 0; i < 4; i++ {
		attachTestSpan(t, g, fmt.Sprintf("u%d", i), "trace-a", "", "noise", 5)
	}
	if err := g.SetWatermark(1); err != nil {
		t.Fatalf("SetWatermark: %v", err)
	}
	result, err := g.Trim()
	if err != nil {
		t.Fatalf("Trim: %v", err)
	}
	want := impl.TrimResult{Evicted: 3, Live: 4, Pinned: 3, Unpinned: 1, Watermark: 1}
	if result != want {
		t.Fatalf("Trim = %+v, want %+v", result, want)
	}
	chain, err := g.CausalChain("s2")
	if err != nil {
		t.Fatalf("CausalChain after trim: %v", err)
	}
	if len(chain) != 3 || chain[0].SpanID != "s0" || chain[2].SpanID != "s2" {
		t.Fatalf("CausalChain = %+v, want the retained root-cause chain", chain)
	}
	if list := g.PinnedSpans(); !sameSpanIDs(list, "s0", "s1", "s2") {
		t.Fatalf("PinnedSpans() = %+v, want the pinned chain", list)
	}
	if _, ok := g.Span("u0"); ok {
		t.Fatal("Span(u0) reports a trimmed span")
	}
	if _, ok := g.Span("u3"); !ok {
		t.Fatal("Span(u3) missing although it is inside the watermark")
	}
	if stats := g.Stats(); stats.Pinned != 3 || stats.Evictions != 3 {
		t.Fatalf("Stats() = %+v, want three pins and three evictions", stats)
	}
}

func TestAttachRejectsBrokenLineage(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	registerTestTrace(t, g, "trace-a", "checkout")
	attachTestSpan(t, g, "r", "trace-a", "", "accept", 10)

	if _, err := g.Attach("x", "trace-ghost", "", "op", 10); !errors.Is(err, impl.ErrTraceNotFound) {
		t.Fatalf("attach to an unknown trace = %v, want ErrTraceNotFound", err)
	}
	if _, err := g.Attach("c", "trace-a", "missing", "op", 10); !errors.Is(err, impl.ErrParentMissing) {
		t.Fatalf("attach below a missing parent = %v, want ErrParentMissing", err)
	}
	if _, err := g.Attach("r", "trace-a", "", "op", 10); !errors.Is(err, impl.ErrSpanExists) {
		t.Fatalf("duplicate span = %v, want ErrSpanExists", err)
	}
	registerTestTrace(t, g, "trace-b", "ledger")
	attachTestSpan(t, g, "b-root", "trace-b", "", "write", 10)
	if _, err := g.Attach("cross", "trace-a", "b-root", "op", 10); !errors.Is(err, impl.ErrCrossTraceEdge) {
		t.Fatalf("cross-trace edge = %v, want ErrCrossTraceEdge", err)
	}
	attachTestSpan(t, g, "c", "trace-a", "r", "charge", 20)
	attachTestSpan(t, g, "gc", "trace-a", "c", "capture", 30)
	if _, err := g.RemoveSpan("r"); !errors.Is(err, impl.ErrSpanHasChildren) {
		t.Fatalf("removing a span with dependants = %v, want ErrSpanHasChildren", err)
	}
	if _, err := g.RemoveSpan("gc"); err != nil {
		t.Fatalf("RemoveSpan(leaf): %v", err)
	}
	if _, err := g.RemoveSpan("c"); err != nil {
		t.Fatalf("RemoveSpan after its child left: %v", err)
	}
	if _, ok := g.Span("c"); ok {
		t.Fatal("Span(c) reports a removed span")
	}
}

func TestAttachRejectsCycleAndDepth(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	registerTestTrace(t, g, "trace-a", "checkout")
	attachTestSpan(t, g, "s0", "trace-a", "", "op", 10)
	attachTestSpan(t, g, "s1", "trace-a", "s0", "op", 10)
	attachTestSpan(t, g, "s2", "trace-a", "s1", "op", 10)
	attachTestSpan(t, g, "s3", "trace-a", "s2", "op", 10)

	if _, err := g.Attach("s4", "trace-a", "s3", "op", 10); !errors.Is(err, impl.ErrDepthCap) {
		t.Fatalf("attach past the depth cap = %v, want ErrDepthCap", err)
	}
	if _, err := g.Reparent("s0", "s2"); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("reparent below a descendant = %v, want ErrDependencyCycle", err)
	}
	if _, err := g.Reparent("s1", "s1"); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("reparent onto itself = %v, want ErrDependencyCycle", err)
	}
	if _, err := g.Reparent("s3", "missing"); !errors.Is(err, impl.ErrParentMissing) {
		t.Fatalf("reparent below a missing span = %v, want ErrParentMissing", err)
	}
	if _, err := g.Reparent("ghost", "s0"); !errors.Is(err, impl.ErrSpanNotFound) {
		t.Fatalf("reparent an unknown span = %v, want ErrSpanNotFound", err)
	}
	if _, err := g.Attach("", "trace-a", "", "op", 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty span id = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Attach("bad", "trace-a", "", "op", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative duration = %v, want ErrInvalidArgument", err)
	}
	if stats := g.Stats(); stats.Spans != 4 || stats.CyclesRejected != 2 {
		t.Fatalf("Stats() = %+v, want four spans and two cycle rejections", stats)
	}
}

func TestTraceAndSpanCaps(t *testing.T) {
	cfg := testGraphLimits()
	cfg.MaxTraces = 1
	cfg.MaxSpans = 4
	cfg.RingSlots = 4
	g := impl.NewTraceGraph(cfg)
	registerTestTrace(t, g, "trace-a", "checkout")
	if _, err := g.RegisterTrace("trace-a", "checkout"); !errors.Is(err, impl.ErrTraceExists) {
		t.Fatalf("duplicate trace = %v, want ErrTraceExists", err)
	}
	if _, err := g.RegisterTrace("trace-b", "ledger"); !errors.Is(err, impl.ErrTraceCap) {
		t.Fatalf("trace over the cap = %v, want ErrTraceCap", err)
	}
	for i := 0; i < 4; i++ {
		attachTestSpan(t, g, fmt.Sprintf("cap-%d", i), "trace-a", "", "op", 10)
	}
	if _, err := g.Attach("cap-4", "trace-a", "", "op", 10); !errors.Is(err, impl.ErrSpanCap) {
		t.Fatalf("span over the cap = %v, want ErrSpanCap", err)
	}
	if stats := g.Stats(); stats.Traces != 1 || stats.Spans != 4 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one trace, four spans and three rejections", stats)
	}
}

func TestWatermarkAndPinBudgetBounds(t *testing.T) {
	cfg := testGraphLimits()
	cfg.RingSlots = 4
	cfg.PinBudget = 2
	g := impl.NewTraceGraph(cfg)
	if err := g.SetWatermark(-1); !errors.Is(err, impl.ErrWatermarkRange) {
		t.Fatalf("negative watermark = %v, want ErrWatermarkRange", err)
	}
	if err := g.SetWatermark(5); !errors.Is(err, impl.ErrWatermarkRange) {
		t.Fatalf("watermark past the ring = %v, want ErrWatermarkRange", err)
	}
	if err := g.SetWatermark(2); err != nil {
		t.Fatalf("SetWatermark(2): %v", err)
	}
	if got := g.Watermark(); got != 2 {
		t.Fatalf("Watermark() = %d, want 2", got)
	}
	registerTestTrace(t, g, "trace-a", "checkout")
	attachTestSpan(t, g, "s0", "trace-a", "", "op", 10)
	attachTestSpan(t, g, "s1", "trace-a", "s0", "op", 10)
	if _, err := g.MarkRootCause("s1", "latency"); err != nil {
		t.Fatalf("MarkRootCause: %v", err)
	}
	attachTestSpan(t, g, "u0", "trace-a", "", "op", 10)
	if _, err := g.MarkRootCause("u0", "error"); !errors.Is(err, impl.ErrPinBudget) {
		t.Fatalf("pin over the budget = %v, want ErrPinBudget", err)
	}
	if list := g.PinnedSpans(); !sameSpanIDs(list, "s0", "s1") {
		t.Fatalf("PinnedSpans() = %+v, want the two-budget chain", list)
	}
	if stats := g.Stats(); stats.Pinned != 2 || stats.PinMarks != 1 {
		t.Fatalf("Stats() = %+v, want two pins from one mark", stats)
	}
}

func TestCausalChainRejectsBrokenLineage(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	registerTestTrace(t, g, "trace-a", "checkout")
	attachTestSpan(t, g, "s0", "trace-a", "", "accept", 10)
	attachTestSpan(t, g, "s1", "trace-a", "s0", "charge", 20)
	attachTestSpan(t, g, "s2", "trace-a", "s1", "capture", 30)

	chain, err := g.CausalChain("s2")
	if err != nil || len(chain) != 3 || chain[0].SpanID != "s0" || chain[2].SpanID != "s2" {
		t.Fatalf("CausalChain = %+v/%v, want s0,s1,s2", chain, err)
	}
	if _, err := g.CausalChain("ghost"); !errors.Is(err, impl.ErrSpanNotFound) {
		t.Fatalf("chain of an unknown span = %v, want ErrSpanNotFound", err)
	}
	if err := g.SetWatermark(0); err != nil {
		t.Fatalf("SetWatermark(0): %v", err)
	}
	if _, err := g.Trim(); err != nil {
		t.Fatalf("Trim: %v", err)
	}
	if _, err := g.CausalChain("s1"); !errors.Is(err, impl.ErrSpanEvicted) {
		t.Fatalf("chain of an evicted span = %v, want ErrSpanEvicted", err)
	}
	if _, ok := g.Span("s1"); ok {
		t.Fatal("Span(s1) reports an evicted span")
	}
	if list := g.EvictedSpans(); !sameSpanIDs(list, "s0", "s1", "s2") {
		t.Fatalf("EvictedSpans() = %+v, want the whole chain", list)
	}
	if got := g.LiveCount(); got != 0 {
		t.Fatalf("LiveCount() = %d, want 0", got)
	}
}

func TestExportImportKeepsPinsAndWatermark(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	registerTestTrace(t, g, "trace-a", "orders")
	attachTestSpan(t, g, "a0", "trace-a", "", "accept", 10)
	attachTestSpan(t, g, "a1", "trace-a", "a0", "settle", 20)
	if _, err := g.MarkRootCause("a1", "latency"); err != nil {
		t.Fatalf("MarkRootCause: %v", err)
	}
	for i := 0; i < 3; i++ {
		attachTestSpan(t, g, fmt.Sprintf("e%d", i), "trace-a", "", "noise", 5)
	}
	if err := g.SetWatermark(1); err != nil {
		t.Fatalf("SetWatermark: %v", err)
	}
	if _, err := g.Trim(); err != nil {
		t.Fatalf("Trim: %v", err)
	}
	data, err := g.ExportGraph()
	if err != nil {
		t.Fatalf("ExportGraph: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportGraph returned an empty payload")
	}
	before := g.Stats()

	target := impl.NewTraceGraph(impl.GraphLimits{MaxTraces: 1, MaxSpans: 2, MaxDepth: 1, RingSlots: 1, PinBudget: 1})
	if _, err := target.RegisterTrace("ghost", "ghost"); err != nil {
		t.Fatalf("RegisterTrace on the target: %v", err)
	}
	if err := target.ImportGraph(data); err != nil {
		t.Fatalf("ImportGraph: %v", err)
	}
	if got := target.Limits(); got != testGraphLimits() {
		t.Fatalf("Limits after import = %+v, want the exported bounds", got)
	}
	if got := target.Watermark(); got != 1 {
		t.Fatalf("Watermark after import = %d, want 1", got)
	}
	if _, ok := target.TraceInfo("ghost"); ok {
		t.Fatal("import kept a trace that was not in the export")
	}
	info, ok := target.TraceInfo("trace-a")
	if !ok || info.Spans != 3 || info.Pinned != 2 || info.Evicted != 2 || info.Roots != 2 {
		t.Fatalf("TraceInfo after import = %+v/%v, want three live spans, two pins and two evictions", info, ok)
	}
	if list := target.PinnedSpans(); !sameSpanIDs(list, "a0", "a1") {
		t.Fatalf("PinnedSpans after import = %+v, want the exported chain", list)
	}
	if list := target.EvictedSpans(); !sameSpanIDs(list, "e0", "e1") {
		t.Fatalf("EvictedSpans after import = %+v, want the exported evictions", list)
	}
	chain, err := target.CausalChain("a1")
	if err != nil || len(chain) != 2 || chain[0].SpanID != "a0" {
		t.Fatalf("CausalChain after import = %+v/%v, want a0,a1", chain, err)
	}
	if got := target.Stats(); got != before {
		t.Fatalf("Stats after import = %+v, want %+v", got, before)
	}
	attachTestSpan(t, target, "new", "trace-a", "", "op", 10)
	if _, err := target.ClearRootCause("a1"); err != nil {
		t.Fatalf("ClearRootCause after import: %v", err)
	}
	if list := target.PinnedSpans(); len(list) != 0 {
		t.Fatalf("PinnedSpans after release = %+v, want none", list)
	}
}

func TestImportGraphRejectsMalformedAtomically(t *testing.T) {
	g := impl.NewTraceGraph(testGraphLimits())
	registerTestTrace(t, g, "trace-a", "orders")
	attachTestSpan(t, g, "a0", "trace-a", "", "accept", 10)
	attachTestSpan(t, g, "a1", "trace-a", "a0", "settle", 20)
	if _, err := g.MarkRootCause("a1", "latency"); err != nil {
		t.Fatalf("MarkRootCause: %v", err)
	}
	data, err := g.ExportGraph()
	if err != nil {
		t.Fatalf("ExportGraph: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-trace-export"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := g.ImportGraph(payload); !errors.Is(err, impl.ErrBadGraphExport) {
			t.Fatalf("ImportGraph(payload %d) = %v, want ErrBadGraphExport", i, err)
		}
		info, ok := g.TraceInfo("trace-a")
		if !ok || info.Spans != 2 || info.Pinned != 2 {
			t.Fatalf("TraceInfo after rejected payload %d = %+v/%v, want the untouched trace", i, info, ok)
		}
		if list := g.PinnedSpans(); !sameSpanIDs(list, "a0", "a1") {
			t.Fatalf("PinnedSpans after rejected payload %d = %+v, want the untouched pins", i, list)
		}
	}
}

func TestConcurrentDistinctAttachesAllRecorded(t *testing.T) {
	cfg := testGraphLimits()
	cfg.MaxSpans = 32
	cfg.RingSlots = 32
	g := impl.NewTraceGraph(cfg)
	registerTestTrace(t, g, "trace-a", "gateway")
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	wg.Add(writers)
	for i := 0; i < writers; i++ {
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Attach(fmt.Sprintf("port-span-%02d", n), "trace-a", "", "op", int64(n+1))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("attach %d failed: %v", i, err)
		}
	}
	if got := g.LiveCount(); got != writers {
		t.Fatalf("LiveCount() = %d, want %d", got, writers)
	}
	spans := g.TraceSpans("trace-a")
	if len(spans) != writers {
		t.Fatalf("TraceSpans() = %+v, want %d spans", spans, writers)
	}
	seen := make(map[string]bool, len(spans))
	for _, span := range spans {
		if seen[span.SpanID] {
			t.Fatalf("duplicate span %q in %+v", span.SpanID, spans)
		}
		seen[span.SpanID] = true
	}
	if stats := g.Stats(); stats.Attached != writers || stats.Spans != writers || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want %d attached spans and no rejections", stats, writers)
	}
}

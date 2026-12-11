package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-occlusion-query-readback"
)

func testFenceLimits() impl.FenceLimits {
	return impl.FenceLimits{
		MaxObjects:        8,
		MaxProbesPerFrame: 8,
		MaxFrames:         8,
		MaxFenceLag:       2,
		MaxCommitScan:     16,
	}
}

func bindCullObject(t *testing.T, o *impl.OcclusionFenceLedger, object string) impl.ObjectView {
	t.Helper()
	view, err := o.BindObject(object)
	if err != nil {
		t.Fatalf("BindObject(%q): %v", object, err)
	}
	return view
}

func openTestFrame(t *testing.T, o *impl.OcclusionFenceLedger, frame uint64) impl.FrameView {
	t.Helper()
	view, err := o.OpenFrame(frame)
	if err != nil {
		t.Fatalf("OpenFrame(%d): %v", frame, err)
	}
	return view
}

func armTestProbe(t *testing.T, o *impl.OcclusionFenceLedger, probeID, object string, generation uint64) impl.ProbeView {
	t.Helper()
	view, err := o.ArmProbe(probeID, object, generation)
	if err != nil {
		t.Fatalf("ArmProbe(%q,%q,%d): %v", probeID, object, generation, err)
	}
	return view
}

func resolveTestProbe(t *testing.T, o *impl.OcclusionFenceLedger, probeID string, visible bool) impl.ProbeView {
	t.Helper()
	view, err := o.ResolveProbe(probeID, visible)
	if err != nil {
		t.Fatalf("ResolveProbe(%q,%v): %v", probeID, visible, err)
	}
	return view
}

func sealTestFrame(t *testing.T, o *impl.OcclusionFenceLedger, frame uint64) impl.FrameView {
	t.Helper()
	view, err := o.SealFrame(frame)
	if err != nil {
		t.Fatalf("SealFrame(%d): %v", frame, err)
	}
	return view
}

func commitTestFrame(t *testing.T, o *impl.OcclusionFenceLedger, frame uint64) impl.CommitResult {
	t.Helper()
	result, err := o.CommitBins(frame)
	if err != nil {
		t.Fatalf("CommitBins(%d): %v", frame, err)
	}
	return result
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	want := impl.FenceLimits{
		MaxObjects:        16,
		MaxProbesPerFrame: 12,
		MaxFrames:         10,
		MaxFenceLag:       4,
		MaxCommitScan:     32,
	}
	if err := o.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := o.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := o.VisibilityStats(); stats.Objects != 0 || stats.Opened != 0 || stats.Committed != 0 {
		t.Fatalf("VisibilityStats() = %+v, want an empty ledger", stats)
	}
	if _, ok := o.Object("ghost"); ok {
		t.Fatal("Object reports an unbound object")
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	base := testFenceLimits()
	o := impl.NewOcclusionFenceLedger(base)
	bad := []impl.FenceLimits{
		{MaxObjects: 0, MaxProbesPerFrame: 8, MaxFrames: 8, MaxFenceLag: 2, MaxCommitScan: 16},
		{MaxObjects: 8, MaxProbesPerFrame: 0, MaxFrames: 8, MaxFenceLag: 2, MaxCommitScan: 16},
		{MaxObjects: 8, MaxProbesPerFrame: 8, MaxFrames: 0, MaxFenceLag: 2, MaxCommitScan: 16},
		{MaxObjects: 8, MaxProbesPerFrame: 8, MaxFrames: 8, MaxFenceLag: 0, MaxCommitScan: 16},
		{MaxObjects: 8, MaxProbesPerFrame: 8, MaxFrames: 8, MaxFenceLag: 2, MaxCommitScan: 0},
	}
	for i, cfg := range bad {
		if err := o.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(case %d) = %v, want ErrInvalidArgument", i, err)
		}
	}
	if got := o.Limits(); got != base {
		t.Fatalf("Limits() after rejected limits = %+v, want %+v", got, base)
	}
	if stats := o.VisibilityStats(); stats.Objects != 0 || stats.Rejected != 0 {
		t.Fatalf("VisibilityStats() = %+v, want the rejected limits to leave no trace", stats)
	}
}

func TestBindObjectReportsGeneration(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	view := bindCullObject(t, o, "wall")
	if view.Object != "wall" || view.Generation != 1 {
		t.Fatalf("BindObject = %+v, want wall at generation 1", view)
	}
	if view.Visible || view.Probes != 0 || view.Applied != 0 {
		t.Fatalf("BindObject = %+v, want no visibility and no probes", view)
	}
	stored, ok := o.Object("wall")
	if !ok || stored != view {
		t.Fatalf("Object = %+v/%v, want the bound object", stored, ok)
	}
	if stats := o.VisibilityStats(); stats.Objects != 1 || stats.Bound != 1 {
		t.Fatalf("VisibilityStats() = %+v, want one bound object", stats)
	}
}

func TestOpenFrameStartsFence(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	view := openTestFrame(t, o, 5)
	if view.Frame != 5 || view.State != impl.FrameOpen || view.Probes != 0 || view.Resolved != 0 {
		t.Fatalf("OpenFrame = %+v, want an empty open frame 5", view)
	}
	if current, ok := o.CurrentFrame(); !ok || current != 5 {
		t.Fatalf("CurrentFrame = %d/%v, want 5/true", current, ok)
	}
	info, ok := o.FrameInfo(5)
	if !ok || info != view {
		t.Fatalf("FrameInfo = %+v/%v, want the open frame", info, ok)
	}
	if stats := o.VisibilityStats(); stats.Frames != 1 || stats.Opened != 1 {
		t.Fatalf("VisibilityStats() = %+v, want one opened frame", stats)
	}
	if _, err := o.OpenFrame(5); !errors.Is(err, impl.ErrFrameRegressed) {
		t.Fatalf("reopening frame 5 = %v, want ErrFrameRegressed", err)
	}
	if _, err := o.OpenFrame(6); !errors.Is(err, impl.ErrFrameOpen) {
		t.Fatalf("opening frame 6 over an open frame = %v, want ErrFrameOpen", err)
	}
	sealTestFrame(t, o, 5)
	next := openTestFrame(t, o, 6)
	if next.State != impl.FrameOpen || next.Frame != 6 {
		t.Fatalf("OpenFrame after seal = %+v, want frame 6 open", next)
	}
}

func TestArmProbeUnderCurrentFrame(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	bindCullObject(t, o, "wall")
	openTestFrame(t, o, 1)
	probe := armTestProbe(t, o, "p1", "wall", 1)
	if probe.ProbeID != "p1" || probe.Object != "wall" || probe.Frame != 1 || probe.Generation != 1 {
		t.Fatalf("ArmProbe = %+v, want probe p1 on wall in frame 1", probe)
	}
	if probe.State != impl.ProbeArmed || probe.Visible || probe.Applied {
		t.Fatalf("ArmProbe = %+v, want an armed probe without a result", probe)
	}
	if count := o.ProbeCount(); count != 1 {
		t.Fatalf("ProbeCount() = %d, want 1", count)
	}
	if pending := o.PendingProbes(); pending != 1 {
		t.Fatalf("PendingProbes() = %d, want 1", pending)
	}
	obj, ok := o.Object("wall")
	if !ok || obj.Probes != 1 {
		t.Fatalf("Object = %+v/%v, want one probe", obj, ok)
	}
	if stats := o.VisibilityStats(); stats.Armed != 1 || stats.Pending != 1 {
		t.Fatalf("VisibilityStats() = %+v, want one pending probe", stats)
	}
}

func TestResolveProbeRecordsResult(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	bindCullObject(t, o, "wall")
	openTestFrame(t, o, 1)
	armTestProbe(t, o, "p1", "wall", 1)
	probe := resolveTestProbe(t, o, "p1", true)
	if probe.State != impl.ProbeResolved || !probe.Visible || probe.Applied {
		t.Fatalf("ResolveProbe = %+v, want a resolved visible result awaiting commit", probe)
	}
	if pending := o.PendingProbes(); pending != 1 {
		t.Fatalf("PendingProbes() = %d, want 1", pending)
	}
	if _, ok := o.ObjectVisible("wall"); ok {
		t.Fatal("ObjectVisible reports a result before the frame bin is committed")
	}
	if _, err := o.ResolveProbe("p1", false); !errors.Is(err, impl.ErrProbeResolved) {
		t.Fatalf("resolving twice = %v, want ErrProbeResolved", err)
	}
	if stats := o.VisibilityStats(); stats.Resolved != 1 || stats.Visible != 0 {
		t.Fatalf("VisibilityStats() = %+v, want one resolved result and no committed visibility", stats)
	}
}

func TestSealFrameClosesBin(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	bindCullObject(t, o, "wall")
	bindCullObject(t, o, "tree")
	openTestFrame(t, o, 1)
	armTestProbe(t, o, "p1", "wall", 1)
	armTestProbe(t, o, "p2", "tree", 1)
	resolveTestProbe(t, o, "p1", true)
	sealed := sealTestFrame(t, o, 1)
	if sealed.State != impl.FrameSealed || sealed.Probes != 2 || sealed.Resolved != 1 {
		t.Fatalf("SealFrame = %+v, want a sealed bin with two probes and one result", sealed)
	}
	if _, err := o.SealFrame(1); !errors.Is(err, impl.ErrFrameSealed) {
		t.Fatalf("sealing twice = %v, want ErrFrameSealed", err)
	}
	if _, err := o.ResolveProbe("p2", false); !errors.Is(err, impl.ErrFrameSealed) {
		t.Fatalf("resolving inside a sealed bin = %v, want ErrFrameSealed", err)
	}
	if _, err := o.ArmProbe("p3", "wall", 1); !errors.Is(err, impl.ErrFrameUnknown) {
		t.Fatalf("arming without an open frame = %v, want ErrFrameUnknown", err)
	}
	if stats := o.VisibilityStats(); stats.Sealed != 1 {
		t.Fatalf("VisibilityStats() = %+v, want one seal", stats)
	}
}

func TestCommitBinsAppliesVisibility(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	bindCullObject(t, o, "rock")
	bindCullObject(t, o, "tree")
	openTestFrame(t, o, 1)
	armTestProbe(t, o, "p1", "rock", 1)
	armTestProbe(t, o, "p2", "tree", 1)
	resolveTestProbe(t, o, "p1", true)
	resolveTestProbe(t, o, "p2", false)
	sealTestFrame(t, o, 1)
	list, err := o.FrameProbes(1)
	if err != nil || len(list) != 2 || list[0].ProbeID != "p1" || list[1].ProbeID != "p2" {
		t.Fatalf("FrameProbes = %+v/%v, want p1 then p2", list, err)
	}
	result := commitTestFrame(t, o, 1)
	if result.Frame != 1 || result.Applied != 2 || result.Dropped != 0 {
		t.Fatalf("CommitBins = %+v, want two applied probes", result)
	}
	if result.Visible != 1 || result.Hidden != 1 || result.Scanned != 2 {
		t.Fatalf("CommitBins = %+v, want one visible, one hidden and two scanned", result)
	}
	if visible, ok := o.ObjectVisible("rock"); !ok || !visible {
		t.Fatalf("ObjectVisible(rock) = %v/%v, want a known visible object", visible, ok)
	}
	if visible, ok := o.ObjectVisible("tree"); !ok || visible {
		t.Fatalf("ObjectVisible(tree) = %v/%v, want a known hidden object", visible, ok)
	}
	probe, ok := o.Probe("p1")
	if !ok || probe.State != impl.ProbeCommitted || !probe.Applied {
		t.Fatalf("Probe(p1) = %+v/%v, want the committed probe", probe, ok)
	}
	if pending := o.PendingProbes(); pending != 0 {
		t.Fatalf("PendingProbes() = %d, want 0", pending)
	}
	if stats := o.VisibilityStats(); stats.Committed != 1 || stats.Visible != 1 || stats.Hidden != 1 {
		t.Fatalf("VisibilityStats() = %+v, want one commit with one visible and one hidden", stats)
	}
}

func TestArmProbeRejectsDuplicate(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	bindCullObject(t, o, "rock")
	bindCullObject(t, o, "tree")
	openTestFrame(t, o, 1)
	armTestProbe(t, o, "p1", "rock", 1)
	if _, err := o.ArmProbe("p1", "tree", 1); !errors.Is(err, impl.ErrProbeExists) {
		t.Fatalf("duplicate ArmProbe = %v, want ErrProbeExists", err)
	}
	probe, ok := o.Probe("p1")
	if !ok || probe.Object != "rock" {
		t.Fatalf("Probe(p1) = %+v/%v, want the original rock probe", probe, ok)
	}
	if count := o.ProbeCount(); count != 1 {
		t.Fatalf("ProbeCount() = %d, want 1", count)
	}
	if _, err := o.BindObject("rock"); !errors.Is(err, impl.ErrObjectBound) {
		t.Fatalf("duplicate BindObject = %v, want ErrObjectBound", err)
	}
	if stats := o.VisibilityStats(); stats.Rejected != 2 {
		t.Fatalf("VisibilityStats() = %+v, want two rejections", stats)
	}
}

func TestResolveProbeRejectsUnknown(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	if _, err := o.ResolveProbe("ghost", true); !errors.Is(err, impl.ErrProbeMissing) {
		t.Fatalf("ResolveProbe for an unknown probe = %v, want ErrProbeMissing", err)
	}
	if _, err := o.DropProbe("ghost"); !errors.Is(err, impl.ErrProbeMissing) {
		t.Fatalf("DropProbe for an unknown probe = %v, want ErrProbeMissing", err)
	}
	if count := o.ProbeCount(); count != 0 {
		t.Fatalf("ProbeCount() = %d, want 0", count)
	}
	if stats := o.VisibilityStats(); stats.Resolved != 0 || stats.Dropped != 0 {
		t.Fatalf("VisibilityStats() = %+v, want no resolved or dropped probes", stats)
	}
}

func TestCommitRejectsUnsealedFrame(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	bindCullObject(t, o, "rock")
	openTestFrame(t, o, 1)
	armTestProbe(t, o, "p1", "rock", 1)
	resolveTestProbe(t, o, "p1", true)
	if _, err := o.CommitBins(1); !errors.Is(err, impl.ErrFrameUnsealed) {
		t.Fatalf("CommitBins on an open frame = %v, want ErrFrameUnsealed", err)
	}
	if _, ok := o.ObjectVisible("rock"); ok {
		t.Fatal("ObjectVisible reports a result from an unsealed frame")
	}
	if pending := o.PendingProbes(); pending != 1 {
		t.Fatalf("PendingProbes() = %d, want the probe to stay in the open bin", pending)
	}
}

func TestArmProbeRejectsStaleGeneration(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	bindCullObject(t, o, "wall")
	openTestFrame(t, o, 1)
	rebound, err := o.RebindObject("wall", 2)
	if err != nil {
		t.Fatalf("RebindObject: %v", err)
	}
	if rebound.Generation != 2 {
		t.Fatalf("RebindObject = %+v, want generation 2", rebound)
	}
	if _, err := o.ArmProbe("p1", "wall", 1); !errors.Is(err, impl.ErrObjectStale) {
		t.Fatalf("ArmProbe under a stale generation = %v, want ErrObjectStale", err)
	}
	probe := armTestProbe(t, o, "p2", "wall", 2)
	if probe.Generation != 2 || probe.State != impl.ProbeArmed {
		t.Fatalf("ArmProbe = %+v, want an armed generation-two probe", probe)
	}
	if stats := o.VisibilityStats(); stats.Stale != 1 {
		t.Fatalf("VisibilityStats() = %+v, want one stale rejection", stats)
	}
}

func TestProbeCapEnforced(t *testing.T) {
	cfg := testFenceLimits()
	cfg.MaxProbesPerFrame = 2
	o := impl.NewOcclusionFenceLedger(cfg)
	bindCullObject(t, o, "rock")
	bindCullObject(t, o, "tree")
	bindCullObject(t, o, "wall")
	openTestFrame(t, o, 1)
	armTestProbe(t, o, "p1", "rock", 1)
	armTestProbe(t, o, "p2", "tree", 1)
	if _, err := o.ArmProbe("p3", "wall", 1); !errors.Is(err, impl.ErrProbeCap) {
		t.Fatalf("ArmProbe over the frame cap = %v, want ErrProbeCap", err)
	}
	if count := o.ProbeCount(); count != 2 {
		t.Fatalf("ProbeCount() = %d, want 2", count)
	}
	if pending := o.PendingProbes(); pending != 2 {
		t.Fatalf("PendingProbes() = %d, want 2", pending)
	}
}

func TestCommitRejectsFenceLag(t *testing.T) {
	cfg := testFenceLimits()
	cfg.MaxFenceLag = 1
	o := impl.NewOcclusionFenceLedger(cfg)
	bindCullObject(t, o, "rock")
	openTestFrame(t, o, 1)
	armTestProbe(t, o, "p1", "rock", 1)
	resolveTestProbe(t, o, "p1", true)
	sealTestFrame(t, o, 1)
	openTestFrame(t, o, 2)
	sealTestFrame(t, o, 2)
	openTestFrame(t, o, 3)
	if _, err := o.CommitBins(1); !errors.Is(err, impl.ErrFenceLag) {
		t.Fatalf("CommitBins outside the fence lag = %v, want ErrFenceLag", err)
	}
	if _, ok := o.ObjectVisible("rock"); ok {
		t.Fatal("ObjectVisible reports a result from a frame beyond the fence lag")
	}
	info, ok := o.FrameInfo(1)
	if !ok || info.State != impl.FrameExpired {
		t.Fatalf("FrameInfo(1) = %+v/%v, want the expired frame retained", info, ok)
	}
	if _, ok := o.Probe("p1"); ok {
		t.Fatal("the expired frame still reports its probe")
	}
}

func TestFreezeVisibilityRoundTrip(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	bindCullObject(t, o, "rock")
	bindCullObject(t, o, "tree")
	openTestFrame(t, o, 1)
	armTestProbe(t, o, "p1", "rock", 1)
	resolveTestProbe(t, o, "p1", true)
	sealTestFrame(t, o, 1)
	commitTestFrame(t, o, 1)
	openTestFrame(t, o, 2)
	armTestProbe(t, o, "p2", "tree", 1)
	resolveTestProbe(t, o, "p2", false)
	sealTestFrame(t, o, 2)
	data, err := o.FreezeVisibility()
	if err != nil {
		t.Fatalf("FreezeVisibility: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("FreezeVisibility returned an empty payload")
	}

	target := impl.NewOcclusionFenceLedger(impl.FenceLimits{MaxObjects: 1, MaxProbesPerFrame: 1, MaxFrames: 1, MaxFenceLag: 1, MaxCommitScan: 1})
	bindCullObject(t, target, "ghost")
	if err := target.ThawVisibility(data); err != nil {
		t.Fatalf("ThawVisibility: %v", err)
	}
	if got := target.Limits(); got != testFenceLimits() {
		t.Fatalf("Limits() after thaw = %+v, want %+v", got, testFenceLimits())
	}
	if _, ok := target.Object("ghost"); ok {
		t.Fatal("ThawVisibility kept an object that was not in the ledger")
	}
	if visible, ok := target.ObjectVisible("rock"); !ok || !visible {
		t.Fatalf("ObjectVisible(rock) after thaw = %v/%v, want visible", visible, ok)
	}
	first, ok := target.Probe("p1")
	if !ok || first.State != impl.ProbeCommitted || !first.Applied {
		t.Fatalf("Probe(p1) after thaw = %+v/%v, want the committed probe", first, ok)
	}
	second, ok := target.Probe("p2")
	if !ok || second.State != impl.ProbeResolved || second.Visible {
		t.Fatalf("Probe(p2) after thaw = %+v/%v, want the resolved hidden probe", second, ok)
	}
	if current, ok := target.CurrentFrame(); !ok || current != 2 {
		t.Fatalf("CurrentFrame() after thaw = %d/%v, want 2/true", current, ok)
	}
	if result := commitTestFrame(t, target, 2); result.Applied != 1 || result.Hidden != 1 {
		t.Fatalf("CommitBins(2) after thaw = %+v, want one applied hidden probe", result)
	}
	if visible, ok := target.ObjectVisible("tree"); !ok || visible {
		t.Fatalf("ObjectVisible(tree) after commit = %v/%v, want a known hidden object", visible, ok)
	}

	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{nil, {}, []byte("{"), data[:len(data)/2], corrupt}
	for i, payload := range bad {
		if err := target.ThawVisibility(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("ThawVisibility(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if visible, ok := target.ObjectVisible("rock"); !ok || !visible {
			t.Fatalf("ObjectVisible(rock) after rejected payload %d = %v/%v, want visible", i, visible, ok)
		}
		if count := target.ProbeCount(); count != 2 {
			t.Fatalf("ProbeCount() after rejected payload %d = %d, want 2", i, count)
		}
	}
}

func TestExpireFramesDropsStaleFrames(t *testing.T) {
	o := impl.NewOcclusionFenceLedger(testFenceLimits())
	bindCullObject(t, o, "rock")
	openTestFrame(t, o, 1)
	armTestProbe(t, o, "p1", "rock", 1)
	resolveTestProbe(t, o, "p1", true)
	sealTestFrame(t, o, 1)
	openTestFrame(t, o, 2)
	armTestProbe(t, o, "p2", "rock", 1)
	sealTestFrame(t, o, 2)
	expired, err := o.ExpireFrames(1)
	if err != nil {
		t.Fatalf("ExpireFrames: %v", err)
	}
	if expired != 1 {
		t.Fatalf("ExpireFrames = %d, want 1", expired)
	}
	if _, ok := o.FrameInfo(1); ok {
		t.Fatal("FrameInfo reports the expired frame")
	}
	if _, ok := o.Probe("p1"); ok {
		t.Fatal("the expired frame kept probe p1")
	}
	if count := o.FrameCount(); count != 1 {
		t.Fatalf("FrameCount() = %d, want 1", count)
	}
	if count := o.ProbeCount(); count != 1 {
		t.Fatalf("ProbeCount() = %d, want 1", count)
	}
}

func TestConcurrentProbesOnDistinctObjects(t *testing.T) {
	cfg := testFenceLimits()
	cfg.MaxProbesPerFrame = 8
	o := impl.NewOcclusionFenceLedger(cfg)
	objects := []string{"rock", "tree", "wall", "water"}
	for _, object := range objects {
		bindCullObject(t, o, object)
	}
	openTestFrame(t, o, 1)
	errs := make([]error, len(objects))
	var wg sync.WaitGroup
	for i, object := range objects {
		wg.Add(1)
		go func(index int, name string) {
			defer wg.Done()
			_, errs[index] = o.ArmProbe("probe-"+name, name, 1)
		}(i, object)
	}
	wg.Wait()
	for i, object := range objects {
		if errs[i] != nil {
			t.Fatalf("ArmProbe(%q) failed: %v", object, errs[i])
		}
	}
	if pending := o.PendingProbes(); pending != len(objects) {
		t.Fatalf("PendingProbes() = %d, want %d", pending, len(objects))
	}
	for i, object := range objects {
		wg.Add(1)
		go func(index int, name string) {
			defer wg.Done()
			_, errs[index] = o.ResolveProbe("probe-"+name, index%2 == 0)
		}(i, object)
	}
	wg.Wait()
	for i, object := range objects {
		if errs[i] != nil {
			t.Fatalf("ResolveProbe(%q) failed: %v", object, errs[i])
		}
	}
	sealTestFrame(t, o, 1)
	result := commitTestFrame(t, o, 1)
	if result.Applied != 4 || result.Visible != 2 || result.Hidden != 2 {
		t.Fatalf("CommitBins = %+v, want four applied probes with two visible and two hidden", result)
	}
	if stats := o.VisibilityStats(); stats.Objects != 4 || stats.Armed != 4 || stats.Committed != 1 || stats.Pending != 0 {
		t.Fatalf("VisibilityStats() = %+v, want four objects and no pending probes", stats)
	}
}

package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-game-clustered-light-assign"
)

func TestRegressionCutAndRejectionsKeepOneLedger(t *testing.T) {
	cfg := testRingConfig()
	cfg.RingDepth = 2
	cfg.MaxScanPerDrain = 2
	r := impl.NewLightCandidateRing(cfg)
	for _, id := range []string{"a", "b", "c"} {
		enrollTestLight(t, r, id, 10, 1)
	}

	if _, err := r.Publish(0, "a"); !errors.Is(err, impl.ErrNoCut) {
		t.Fatalf("Publish before cut = %v, want ErrNoCut", err)
	}
	openTestCut(t, r, 1)
	first := publishTestCandidate(t, r, 0, "a")
	if _, err := r.Publish(0, "a"); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate Publish = %v, want ErrTicketExists", err)
	}
	publishTestCandidate(t, r, 0, "b")
	if _, err := r.Publish(0, "c"); !errors.Is(err, impl.ErrRingFull) {
		t.Fatalf("Publish at depth = %v, want ErrRingFull", err)
	}
	if _, err := r.Drain(0, 1, 3); !errors.Is(err, impl.ErrScanBudget) {
		t.Fatalf("Drain over scan budget = %v, want ErrScanBudget", err)
	}
	if depth, _, ok := r.ClusterDepth(0); !ok || depth != 2 {
		t.Fatalf("ClusterDepth(0) = %d/%v after rejected operations, want 2", depth, ok)
	}
	queue := r.Candidates(0)
	if len(queue) != 2 || queue[0] != first || queue[0].Ticket == queue[1].Ticket {
		t.Fatalf("Candidates(0) = %+v after rejected operations", queue)
	}

	cut := openTestCut(t, r, 2)
	if cut.Dropped != 2 {
		t.Fatalf("OpenCut = %+v, want two dropped tickets", cut)
	}
	if depth, _, _ := r.ClusterDepth(0); depth != 0 {
		t.Fatalf("ClusterDepth(0) = %d after cut switch, want 0", depth)
	}
	if _, err := r.Drain(0, 1, 1); !errors.Is(err, impl.ErrStaleCut) {
		t.Fatalf("old-cut Drain = %v, want ErrStaleCut", err)
	}

	next := publishTestCandidate(t, r, 0, "a")
	if next.Cut != 2 || next.Ticket <= queue[1].Ticket {
		t.Fatalf("Publish after cut = %+v, want a fresh cut-two ticket", next)
	}
	drained, err := r.Drain(0, 2, 2)
	if err != nil {
		t.Fatalf("Drain current cut: %v", err)
	}
	if drained.Drained != 1 || drained.Cut != 2 {
		t.Fatalf("Drain current cut = %+v, want only the cut-two ticket", drained)
	}
}

func TestRegressionLimitShrinkEvictsExcessAndUnblocksPublish(t *testing.T) {
	cfg := testRingConfig()
	cfg.RingDepth = 4
	r := impl.NewLightCandidateRing(cfg)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		enrollTestLight(t, r, id, 10, 1)
	}
	openTestCut(t, r, 1)
	for _, id := range []string{"a", "b", "c", "d"} {
		publishTestCandidate(t, r, 0, id)
	}

	shrunk := cfg
	shrunk.RingDepth = 2
	if err := r.ApplyLimits(shrunk); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if depth, capacity, ok := r.ClusterDepth(0); !ok || depth != 2 || capacity != 2 {
		t.Fatalf("ClusterDepth(0) = %d/%d/%v after shrink, want 2/2/true", depth, capacity, ok)
	}
	queue := r.Candidates(0)
	if len(queue) != 2 || queue[0].LightID != "a" || queue[1].LightID != "b" {
		t.Fatalf("Candidates(0) = %+v after shrink, want the oldest two tickets", queue)
	}
	for _, id := range []string{"c", "d"} {
		if outstanding, ok := r.Outstanding(id); !ok || outstanding != 0 {
			t.Fatalf("Outstanding(%s) = %d/%v after shrink, want 0", id, outstanding, ok)
		}
	}
	if stats := r.Stats(); stats.Outstanding != 2 {
		t.Fatalf("Stats.Outstanding = %d after shrink, want 2", stats.Outstanding)
	}

	if _, err := r.Drain(0, 1, 1); err != nil {
		t.Fatalf("Drain after shrink: %v", err)
	}
	publishTestCandidate(t, r, 0, "c")
}

func TestRegressionExportLoadAfterRetire(t *testing.T) {
	src := impl.NewLightCandidateRing(testRingConfig())
	enrollTestLight(t, src, "a", 10, 1)
	enrollTestLight(t, src, "b", 10, 2)
	openTestCut(t, src, 1)
	publishTestCandidate(t, src, 0, "a")
	publishTestCandidate(t, src, 1, "b")
	if err := src.RetireLight("b"); err != nil {
		t.Fatalf("RetireLight: %v", err)
	}
	data, err := src.ExportRing()
	if err != nil {
		t.Fatalf("ExportRing after retire: %v", err)
	}

	dst := impl.NewLightCandidateRing(impl.RingConfig{MaxLights: 1, ClusterCount: 1, RingDepth: 1, MaxScanPerDrain: 1})
	if err := dst.LoadRing(data); err != nil {
		t.Fatalf("LoadRing after retire: %v", err)
	}
	if cut := dst.CurrentCut(); cut != 1 {
		t.Fatalf("CurrentCut = %d after load, want 1", cut)
	}
	if _, ok := dst.LightInfo("b"); ok {
		t.Fatal("retired light came back after load")
	}
	candidate := publishTestCandidate(t, dst, 1, "a")
	if candidate.Cut != 1 || candidate.Ticket != 3 {
		t.Fatalf("Publish after load = %+v, want cut 1 ticket 3", candidate)
	}
	if stats := dst.Stats(); stats.Outstanding != 2 || stats.Issued != 3 {
		t.Fatalf("Stats after load/publish = %+v, want two outstanding and three issued", stats)
	}
}

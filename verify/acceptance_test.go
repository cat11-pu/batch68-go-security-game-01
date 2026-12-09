package main

import (
	"fmt"
	"math/rand"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-sys-10"
)

func TestReportedSymptomStories(t *testing.T) {
	report := RunStories()
	t.Logf("\n%s", report.Table)
	for _, c := range report.Checks {
		if !c.Pass {
			t.Errorf("story %s failed: %s", c.ID, c.Detail)
		}
	}
	if !report.Pass {
		t.Fatalf("reported symptom stories not all fixed")
	}
}

func TestFace1SnapshotStepBudget(t *testing.T) {
	report := RunFace1()
	t.Logf("\n%s", report.StepTable)
	if !report.Pass {
		t.Fatalf("face1 budget failed: violations=%v", report.Violations)
	}
	if report.MaxSteps > 3 {
		t.Fatalf("max decision steps=%d want <=3", report.MaxSteps)
	}
}

func TestFace2SamplingInvariants(t *testing.T) {
	report := RunFace2(2000, 20261209)
	t.Logf("face2 samples=%d matched=%d mismatches=%d allowances=%d invariantViolations=%d elapsed=%dms",
		report.Samples, report.Matched, report.Mismatches, report.Allowances, report.InvariantViolations, report.ElapsedMS)
	for _, m := range report.FirstMismatches {
		t.Logf("  %s", m)
	}
	if !report.Pass {
		t.Fatalf("face2 sampling failed")
	}
}

func TestEdgeBoundaries(t *testing.T) {
	checks := RunEdges()
	for _, c := range checks {
		if !c.Pass {
			t.Errorf("edge %s failed: %s", c.ID, c.Detail)
		}
	}
	if !allPass(checks) {
		t.Fatal("edge boundary checks failed")
	}
}

func TestRaceScenarios(t *testing.T) {
	checks := RunRaceScenarios()
	for _, c := range checks {
		t.Logf("[%s] %s %s", map[bool]string{true: "PASS", false: "FAIL"}[c.Pass], c.ID, c.Detail)
		if !c.Pass {
			t.Errorf("race %s failed: %s", c.ID, c.Detail)
		}
	}
}

func TestMixedConcurrentStress(t *testing.T) {
	report := RunStress(StressConfig{Workers: 16, Requests: 2400, Seed: 42})
	t.Logf("stress calls=%d linkOK=%d linkReject=%d removeOK=%d renameOK=%d unexpected=%d shadowModel=%v invariant=%v external=%v staleFences=%d p99=%dns pass=%v",
		report.TotalCalls, report.LinkOK, report.LinkReject, report.RemoveOK, report.RenameOK,
		report.Unexpected, report.ReconcileOK, report.InvariantOK, report.ExternalOK, report.StaleFences, report.LatencyP99NS, report.Pass)
	for _, s := range report.UnexpectedSamples {
		t.Logf("  unexpected: %s", s)
	}
	if !report.InvariantOK {
		t.Errorf("gate invariant audit: %s", report.InvariantDetail)
	}
	if !report.ExternalOK {
		t.Errorf("exported-API consistency scan: %s", report.ExternalDetail)
	}
	if !report.Pass {
		t.Fatalf("mixed stress failed (shadowModel=%v detail=%s)", report.ReconcileOK, report.ReconcileDetail)
	}
}

func TestConcurrentSnapshotRestore(t *testing.T) {
	g := impl.NewProtectedHardlinkGate(impl.LinkConfig{MaxLinksPerFile: 100000, MaxEntriesPerDir: 100000})
	dir, err := g.CreateDirectory("d", 1000, 0o777, false, "fs-a")
	if err != nil {
		t.Fatal(err)
	}
	inode, err := g.CreateInode("f", 1000, 0o644, "fs-a")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Link(dir, inode, "seed", cred(1000)); err != nil {
		t.Fatal(err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	seedStats := g.Stats()

	const workers = 16
	const ops = 1200
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			wr := rand.New(rand.NewSource(int64(w) + 20261209))
			<-start
			for op := 0; op < ops/workers; op++ {
				switch wr.Intn(4) {
				case 0:
					_ = g.Link(dir, inode, fmt.Sprintf("w%d-%d", w, op), cred(1000))
				case 1:
					_, _ = g.Lookup(dir, "seed")
				case 2:
					_, _ = g.Stat(inode)
				case 3:
					_, _ = g.Snapshot()
				}
			}
		}(w)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 120; i++ {
			_ = g.Restore(data)
		}
	}()
	close(start)
	wg.Wait()

	if err := g.Restore(data); err != nil {
		t.Fatalf("final restore: %v", err)
	}
	if got := g.Stats(); got != seedStats {
		t.Fatalf("stats after restore = %+v want %+v", got, seedStats)
	}
	entry, err := g.Lookup(dir, "seed")
	if err != nil || entry.ID != inode || entry.Links != 2 {
		t.Fatalf("seed entry after restore = %+v/%v", entry, err)
	}
	// Gate remains usable after the restore storm.
	if err := g.Link(dir, inode, "after", cred(1000)); err != nil {
		t.Fatalf("link after restore storm: %v", err)
	}
}

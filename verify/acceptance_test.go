package main

import "testing"

// TestAcceptanceCampaignTwoFaces runs the single combined batch that exercises
// both acceptance faces against one ledger: concurrent lanes with per-worker
// oracles, the exact 5000-case attack matrix, linearization waves and snapshot
// atomicity/isolation recovery. The trace is reconciled independently.
func TestAcceptanceCampaignTwoFaces(t *testing.T) {
	result, err := RunCampaign(CampaignConfig{Seed: 74374, Workers: 16, Iterations: 120, Matrix: 5000})
	if err != nil {
		t.Fatalf("RunCampaign failed: %v", err)
	}
	report := result.Report
	if !report.OK {
		t.Fatalf("campaign reported violations: %v", report.Violations)
	}
	if report.MatrixSamples != 5000 || report.MatrixRejected != 5000 || report.MatrixAllowances != 0 {
		t.Fatalf("matrix = %d samples/%d rejected/%d allowances, want 5000/5000/0",
			report.MatrixSamples, report.MatrixRejected, report.MatrixAllowances)
	}
	if report.TotalAssertSync < 5000 {
		t.Fatalf("total assert/sync calls = %d, want at least 5000", report.TotalAssertSync)
	}
	if len(result.Samples) == 0 {
		t.Fatal("sampler recorded no periodic samples")
	}
	for _, sample := range result.Samples {
		if !sample.SnapshotJSONValid {
			t.Fatalf("sampled snapshot was not valid JSON at %+v", sample)
		}
	}
	for name, category := range report.Categories {
		if category.Allowances != 0 {
			t.Fatalf("category %s had %d allowances", name, category.Allowances)
		}
		if category.Samples == 0 {
			t.Fatalf("category %s recorded no samples", name)
		}
	}
	for _, wave := range report.Waves {
		if !wave.OK {
			t.Fatalf("wave %s failed: distribution=%v", wave.Name, wave.Distribution)
		}
	}
	if !report.SnapshotPhase.OK {
		t.Fatalf("snapshot phase failures: %v", report.SnapshotPhase.Failures)
	}
	summary, ok := ReconcileRecords(result.Trace, report)
	if !ok {
		t.Fatalf("trace reconciliation failed:\n%s", summary)
	}
	t.Logf("campaign OK: total_assert_sync=%d matrix=5000/5000 waves=%d trace_records=%d",
		report.TotalAssertSync, len(report.Waves), len(result.Trace))
}

func TestAcceptanceSoakShardDrift(t *testing.T) {
	report, trace := RunSoak(8, 200, 74374)
	if !report.OK {
		t.Fatalf("soak violations: %v", report.Violations)
	}
	if report.TotalOps != int64(8*200) {
		t.Fatalf("soak ops=%d want %d", report.TotalOps, 8*200)
	}
	if report.Rejected != 0 {
		t.Fatalf("soak rejected=%d want 0", report.Rejected)
	}
	if len(trace) == 0 {
		t.Fatal("soak trace empty")
	}
}

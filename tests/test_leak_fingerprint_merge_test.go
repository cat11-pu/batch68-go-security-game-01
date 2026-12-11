package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-document-watermark-trace"
)

func testMergerLimits() impl.MergerLimits {
	return impl.MergerLimits{
		MaxGenerations:     4,
		MaxSamples:         8,
		MaxClusters:        4,
		MaxClusterSize:     4,
		WindowSize:         3,
		MergeThreshold:     60,
		MaxComparePerMerge: 8,
	}
}

func newMerger(t *testing.T) *impl.LeakMerger {
	t.Helper()
	return newMergerWith(t, testMergerLimits())
}

func newMergerWith(t *testing.T, limits impl.MergerLimits) *impl.LeakMerger {
	t.Helper()
	m := impl.NewLeakMerger(limits)
	if err := m.ApplyLimits(limits); err != nil {
		t.Fatalf("ApplyLimits(%+v) failed: %v", limits, err)
	}
	return m
}

func declareGeneration(t *testing.T, m *impl.LeakMerger, generation int) impl.GenerationView {
	t.Helper()
	view, err := m.DeclareGeneration(generation, fmt.Sprintf("gen-%d", generation))
	if err != nil {
		t.Fatalf("DeclareGeneration(%d) failed: %v", generation, err)
	}
	return view
}

func activateGeneration(t *testing.T, m *impl.LeakMerger, generation int) impl.GenerationView {
	t.Helper()
	view, err := m.ActivateGeneration(generation)
	if err != nil {
		t.Fatalf("ActivateGeneration(%d) failed: %v", generation, err)
	}
	return view
}

func sealGeneration(t *testing.T, m *impl.LeakMerger, generation int) impl.GenerationView {
	t.Helper()
	view, err := m.SealGeneration(generation)
	if err != nil {
		t.Fatalf("SealGeneration(%d) failed: %v", generation, err)
	}
	return view
}

func submitSample(t *testing.T, m *impl.LeakMerger, generation int, sampleID, text string) impl.SampleView {
	t.Helper()
	view, err := m.SubmitSample(generation, sampleID, text)
	if err != nil {
		t.Fatalf("SubmitSample(%d, %q) failed: %v", generation, sampleID, err)
	}
	return view
}

func mergeSample(t *testing.T, m *impl.LeakMerger, sampleID string) impl.MergeOutcome {
	t.Helper()
	outcome, err := m.MergeSample(sampleID)
	if err != nil {
		t.Fatalf("MergeSample(%q) failed: %v", sampleID, err)
	}
	return outcome
}

func TestApplyLimitsReplacesBounds(t *testing.T) {
	m := impl.NewLeakMerger(testMergerLimits())
	next := impl.MergerLimits{
		MaxGenerations:     6,
		MaxSamples:         12,
		MaxClusters:        6,
		MaxClusterSize:     5,
		WindowSize:         4,
		MergeThreshold:     70,
		MaxComparePerMerge: 16,
	}
	if err := m.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := m.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	for generation := 1; generation <= 6; generation++ {
		declareGeneration(t, m, generation)
		activateGeneration(t, m, generation)
	}
	if got := len(m.Generations()); got != 6 {
		t.Fatalf("Generations() = %d, want 6", got)
	}
	if got := m.ActiveGeneration(); got != 6 {
		t.Fatalf("ActiveGeneration() = %d, want 6", got)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	base := testMergerLimits()
	m := impl.NewLeakMerger(base)
	cases := []impl.MergerLimits{
		{MaxGenerations: 0, MaxSamples: 8, MaxClusters: 4, MaxClusterSize: 4, WindowSize: 3, MergeThreshold: 60, MaxComparePerMerge: 8},
		{MaxGenerations: 4, MaxSamples: 0, MaxClusters: 4, MaxClusterSize: 4, WindowSize: 3, MergeThreshold: 60, MaxComparePerMerge: 8},
		{MaxGenerations: 4, MaxSamples: 8, MaxClusters: 0, MaxClusterSize: 4, WindowSize: 3, MergeThreshold: 60, MaxComparePerMerge: 8},
		{MaxGenerations: 4, MaxSamples: 8, MaxClusters: 4, MaxClusterSize: 0, WindowSize: 3, MergeThreshold: 60, MaxComparePerMerge: 8},
		{MaxGenerations: 4, MaxSamples: 8, MaxClusters: 4, MaxClusterSize: 4, WindowSize: 0, MergeThreshold: 60, MaxComparePerMerge: 8},
		{MaxGenerations: 4, MaxSamples: 8, MaxClusters: 4, MaxClusterSize: 4, WindowSize: 3, MergeThreshold: 101, MaxComparePerMerge: 8},
		{MaxGenerations: 4, MaxSamples: 8, MaxClusters: 4, MaxClusterSize: 4, WindowSize: 3, MergeThreshold: 60, MaxComparePerMerge: 0},
	}
	for n, limits := range cases {
		if err := m.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", n, limits, err)
		}
	}
	if got := m.Limits(); got != base {
		t.Fatalf("Limits() = %+v, want the original bounds %+v", got, base)
	}
}

func TestDeclareGenerationStartsDraft(t *testing.T) {
	m := newMerger(t)
	view := declareGeneration(t, m, 1)
	if view.Generation != 1 || view.Label != "gen-1" || view.State != impl.GenerationDraft || view.Samples != 0 {
		t.Fatalf("generation view = %+v, want a draft generation with no samples", view)
	}
	if _, err := m.DeclareGeneration(1, "again"); !errors.Is(err, impl.ErrGenerationExists) {
		t.Fatalf("duplicate generation error = %v, want ErrGenerationExists", err)
	}
	if _, err := m.DeclareGeneration(0, "zero"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero generation error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.DeclareGeneration(3, "skip"); !errors.Is(err, impl.ErrGenerationRegressed) {
		t.Fatalf("skipped generation error = %v, want ErrGenerationRegressed", err)
	}
	if _, ok := m.Generation(9); ok {
		t.Fatalf("Generation(9) reported a generation that was never declared")
	}
	if got := len(m.Generations()); got != 1 {
		t.Fatalf("Generations() = %d, want 1", got)
	}
	if got := m.ActiveGeneration(); got != 0 {
		t.Fatalf("ActiveGeneration() = %d, want 0 while the generation is a draft", got)
	}
}

func TestGenerationLifecycleActivatesAndSeals(t *testing.T) {
	m := newMerger(t)
	declareGeneration(t, m, 1)
	opened := activateGeneration(t, m, 1)
	if opened.State != impl.GenerationOpen {
		t.Fatalf("activated generation = %+v, want open", opened)
	}
	if _, err := m.ActivateGeneration(1); !errors.Is(err, impl.ErrGenerationState) {
		t.Fatalf("second activation error = %v, want ErrGenerationState", err)
	}
	sealed := sealGeneration(t, m, 1)
	if sealed.State != impl.GenerationSealed {
		t.Fatalf("sealed generation = %+v, want sealed", sealed)
	}
	if _, err := m.SealGeneration(1); !errors.Is(err, impl.ErrGenerationState) {
		t.Fatalf("second seal error = %v, want ErrGenerationState", err)
	}
	declareGeneration(t, m, 2)
	activateGeneration(t, m, 2)
	if got := m.ActiveGeneration(); got != 2 {
		t.Fatalf("ActiveGeneration() = %d, want 2", got)
	}
	if got := len(m.Generations()); got != 2 {
		t.Fatalf("Generations() = %d, want 2", got)
	}
}

func TestSubmitSampleRecordsSignature(t *testing.T) {
	m := newMerger(t)
	declareGeneration(t, m, 1)
	activateGeneration(t, m, 1)
	text := "leaked paragraph alpha beta gamma"
	view := submitSample(t, m, 1, "sample-1", text)
	if view.SampleID != "sample-1" || view.Generation != 1 || view.State != impl.SamplePending || view.ClusterID != "" {
		t.Fatalf("sample view = %+v, want a pending sample without a cluster", view)
	}
	if view.Runes != len([]rune(text)) {
		t.Fatalf("Runes = %d, want %d", view.Runes, len([]rune(text)))
	}
	wantSignature := len([]rune(text)) - testMergerLimits().WindowSize + 1
	if len(view.Signature) != wantSignature {
		t.Fatalf("signature length = %d, want %d", len(view.Signature), wantSignature)
	}
	if stored, ok := m.Sample("sample-1"); !ok || stored.State != impl.SamplePending {
		t.Fatalf("Sample = %+v/%v, want the pending sample", stored, ok)
	}
	if samples := m.Samples(1); len(samples) != 1 || samples[0].SampleID != "sample-1" {
		t.Fatalf("Samples(1) = %+v, want the submitted sample", samples)
	}
	if got := m.SampleCount(); got != 1 {
		t.Fatalf("SampleCount() = %d, want 1", got)
	}
	if stats := m.Stats(); stats.Samples != 1 || stats.PendingSamples != 1 {
		t.Fatalf("stats = %+v, want one pending sample", stats)
	}
}

func TestMergeJoinsOverlappingCluster(t *testing.T) {
	m := newMerger(t)
	declareGeneration(t, m, 1)
	activateGeneration(t, m, 1)
	text := "identical leaked paragraph alpha beta gamma delta"
	submitSample(t, m, 1, "sample-1", text)
	first := mergeSample(t, m, "sample-1")
	if !first.Merged || first.ClusterID == "" || first.Samples != 1 || first.Threshold != 60 {
		t.Fatalf("first merge = %+v, want a new cluster holding one sample", first)
	}
	cluster, ok := m.Cluster(first.ClusterID)
	if !ok || cluster.State != impl.ClusterOpen || cluster.Generation != 1 || cluster.Samples != 1 {
		t.Fatalf("cluster = %+v/%v, want an open single-member cluster", cluster, ok)
	}
	submitSample(t, m, 1, "sample-2", text)
	second := mergeSample(t, m, "sample-2")
	if !second.Merged || second.ClusterID != first.ClusterID {
		t.Fatalf("second merge = %+v, want the same cluster %q", second, first.ClusterID)
	}
	if second.Similarity < 60 {
		t.Fatalf("Similarity = %d, want at least the 60 percent threshold", second.Similarity)
	}
	if second.Compared < 1 {
		t.Fatalf("Compared = %d, want at least one inspected cluster", second.Compared)
	}
	if cluster, ok := m.Cluster(first.ClusterID); !ok || cluster.Samples != 2 {
		t.Fatalf("cluster = %+v/%v, want two members", cluster, ok)
	}
	if stats := m.Stats(); stats.Merges != 2 || stats.OpenClusters != 1 || stats.Clusters != 1 {
		t.Fatalf("stats = %+v, want two merges into one open cluster", stats)
	}
	if got := m.ClusterCount(); got != 1 {
		t.Fatalf("ClusterCount() = %d, want 1", got)
	}
}

func TestSubmitRejectsDuplicateBeforeSealed(t *testing.T) {
	m := newMerger(t)
	declareGeneration(t, m, 1)
	activateGeneration(t, m, 1)
	submitSample(t, m, 1, "sample-1", "alpha beta gamma delta")
	sealGeneration(t, m, 1)
	if _, err := m.SubmitSample(1, "sample-1", "another leaked paragraph"); !errors.Is(err, impl.ErrSampleExists) {
		t.Fatalf("duplicate sample in sealed generation error = %v, want ErrSampleExists", err)
	}
	if _, err := m.SubmitSample(1, "sample-2", "another leaked paragraph"); !errors.Is(err, impl.ErrGenerationState) {
		t.Fatalf("new sample in sealed generation error = %v, want ErrGenerationState", err)
	}
	if stats := m.Stats(); stats.DuplicateRejects != 1 || stats.Samples != 1 {
		t.Fatalf("stats = %+v, want one duplicate rejection and one sample", stats)
	}
}

func TestMergeRejectsBelowThreshold(t *testing.T) {
	m := newMerger(t)
	declareGeneration(t, m, 1)
	activateGeneration(t, m, 1)
	submitSample(t, m, 1, "sample-1", "alpha beta gamma delta epsilon zeta")
	first := mergeSample(t, m, "sample-1")
	submitSample(t, m, 1, "sample-2", "one two three four five six seven eight")
	outcome, err := m.MergeSample("sample-2")
	if !errors.Is(err, impl.ErrBelowThreshold) {
		t.Fatalf("below threshold error = %v, want ErrBelowThreshold", err)
	}
	if outcome.Merged || outcome.Similarity >= 60 {
		t.Fatalf("outcome = %+v, want no merge below the 60 percent threshold", outcome)
	}
	if sample, ok := m.Sample("sample-2"); !ok || sample.State != impl.SampleQuarantined || sample.ClusterID != "" {
		t.Fatalf("sample = %+v/%v, want a quarantined sample without a cluster", sample, ok)
	}
	if cluster, ok := m.Cluster(first.ClusterID); !ok || cluster.Samples != 1 {
		t.Fatalf("cluster = %+v/%v, want the original single member", cluster, ok)
	}
	if stats := m.Stats(); stats.ThresholdRejects != 1 || stats.QuarantinedSamples != 1 {
		t.Fatalf("stats = %+v, want one threshold rejection and one quarantined sample", stats)
	}
}

func TestMergeRejectsStaleSignatureAfterWindowChange(t *testing.T) {
	limits := testMergerLimits()
	m := newMergerWith(t, limits)
	declareGeneration(t, m, 1)
	activateGeneration(t, m, 1)
	text := "leaked paragraph alpha beta gamma delta"
	submitSample(t, m, 1, "sample-1", text)
	next := limits
	next.WindowSize = 5
	if err := m.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits after window change failed: %v", err)
	}
	if _, err := m.MergeSample("sample-1"); !errors.Is(err, impl.ErrStaleSignature) {
		t.Fatalf("stale signature error = %v, want ErrStaleSignature", err)
	}
	if sample, ok := m.Sample("sample-1"); !ok || sample.State != impl.SamplePending {
		t.Fatalf("sample = %+v/%v, want the untouched pending sample", sample, ok)
	}
	refreshed, err := m.RecomputeSignature("sample-1")
	if err != nil {
		t.Fatalf("RecomputeSignature failed: %v", err)
	}
	if len(refreshed.Signature) != len([]rune(text))-next.WindowSize+1 {
		t.Fatalf("signature length = %d, want the signature length of the new window", len(refreshed.Signature))
	}
	if outcome := mergeSample(t, m, "sample-1"); !outcome.Merged {
		t.Fatalf("merge after recompute = %+v, want a merged sample", outcome)
	}
	if stats := m.Stats(); stats.StaleRejects != 1 {
		t.Fatalf("stats = %+v, want one stale rejection", stats)
	}
}

func TestDiscardAndRecomputeRejectMergedSample(t *testing.T) {
	m := newMerger(t)
	declareGeneration(t, m, 1)
	activateGeneration(t, m, 1)
	submitSample(t, m, 1, "sample-1", "leaked paragraph alpha beta gamma")
	mergeSample(t, m, "sample-1")
	if err := m.DiscardSample("sample-1"); !errors.Is(err, impl.ErrSampleState) {
		t.Fatalf("discard merged sample error = %v, want ErrSampleState", err)
	}
	if _, err := m.RecomputeSignature("sample-1"); !errors.Is(err, impl.ErrSampleState) {
		t.Fatalf("recompute merged sample error = %v, want ErrSampleState", err)
	}
	if err := m.DiscardSample("missing"); !errors.Is(err, impl.ErrSampleUnknown) {
		t.Fatalf("discard unknown sample error = %v, want ErrSampleUnknown", err)
	}
	if sample, ok := m.Sample("sample-1"); !ok || sample.State != impl.SampleMerged {
		t.Fatalf("sample = %+v/%v, want the merged sample untouched", sample, ok)
	}
	if got := m.ClusterCount(); got != 1 {
		t.Fatalf("ClusterCount() = %d, want 1", got)
	}
}

func TestSampleCapAndRelease(t *testing.T) {
	limits := testMergerLimits()
	limits.MaxSamples = 2
	m := newMergerWith(t, limits)
	declareGeneration(t, m, 1)
	activateGeneration(t, m, 1)
	submitSample(t, m, 1, "sample-1", "alpha beta gamma delta")
	submitSample(t, m, 1, "sample-2", "epsilon zeta eta theta")
	if _, err := m.SubmitSample(1, "sample-3", "iota kappa lambda mu"); !errors.Is(err, impl.ErrSampleCap) {
		t.Fatalf("over sample cap error = %v, want ErrSampleCap", err)
	}
	if err := m.DiscardSample("sample-1"); err != nil {
		t.Fatalf("DiscardSample failed: %v", err)
	}
	if _, err := m.SubmitSample(1, "sample-3", "iota kappa lambda mu"); err != nil {
		t.Fatalf("SubmitSample after release failed: %v", err)
	}
	if got := m.SampleCount(); got != 2 {
		t.Fatalf("SampleCount() = %d, want 2", got)
	}
}

func TestClusterCapAndSizeEnforced(t *testing.T) {
	limits := testMergerLimits()
	limits.MaxGenerations = 2
	limits.MaxClusters = 1
	limits.MaxClusterSize = 1
	m := newMergerWith(t, limits)
	declareGeneration(t, m, 1)
	activateGeneration(t, m, 1)
	text := "alpha beta gamma delta epsilon zeta"
	submitSample(t, m, 1, "sample-1", text)
	first := mergeSample(t, m, "sample-1")
	submitSample(t, m, 1, "sample-2", text)
	if _, err := m.MergeSample("sample-2"); !errors.Is(err, impl.ErrClusterFull) {
		t.Fatalf("full cluster error = %v, want ErrClusterFull", err)
	}
	sealGeneration(t, m, 1)
	declareGeneration(t, m, 2)
	activateGeneration(t, m, 2)
	submitSample(t, m, 2, "sample-3", "one two three four five six")
	if _, err := m.MergeSample("sample-3"); !errors.Is(err, impl.ErrClusterCap) {
		t.Fatalf("over cluster cap error = %v, want ErrClusterCap", err)
	}
	if _, err := m.CloseCluster(first.ClusterID); err != nil {
		t.Fatalf("CloseCluster failed: %v", err)
	}
	if err := m.EvictCluster(first.ClusterID); err != nil {
		t.Fatalf("EvictCluster failed: %v", err)
	}
	third := mergeSample(t, m, "sample-3")
	if !third.Merged || third.ClusterID == "" {
		t.Fatalf("merge after eviction = %+v, want a fresh cluster", third)
	}
	if cluster, ok := m.Cluster(third.ClusterID); !ok || cluster.Generation != 2 {
		t.Fatalf("cluster = %+v/%v, want a generation two cluster", cluster, ok)
	}
	if got := m.ClusterCount(); got != 1 {
		t.Fatalf("ClusterCount() = %d, want 1", got)
	}
}

func TestExportLedgerRoundTrip(t *testing.T) {
	m := newMerger(t)
	declareGeneration(t, m, 1)
	activateGeneration(t, m, 1)
	textOne := "alpha beta gamma delta epsilon zeta"
	submitSample(t, m, 1, "sample-1", textOne)
	first := mergeSample(t, m, "sample-1")
	sealGeneration(t, m, 1)
	declareGeneration(t, m, 2)
	activateGeneration(t, m, 2)
	textTwo := "one two three four five six seven eight"
	submitSample(t, m, 2, "sample-2", textTwo)
	second := mergeSample(t, m, "sample-2")
	data, err := m.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	restored := impl.NewLeakMerger(testMergerLimits())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if got := restored.ActiveGeneration(); got != 2 {
		t.Fatalf("ActiveGeneration() = %d, want 2", got)
	}
	if generation, ok := restored.Generation(1); !ok || generation.State != impl.GenerationSealed {
		t.Fatalf("generation one = %+v/%v, want sealed", generation, ok)
	}
	if sample, ok := restored.Sample("sample-1"); !ok || sample.State != impl.SampleMerged || sample.ClusterID != first.ClusterID {
		t.Fatalf("restored sample = %+v/%v, want the merged sample in %q", sample, ok, first.ClusterID)
	}
	if cluster, ok := restored.Cluster(first.ClusterID); !ok || cluster.Generation != 1 || cluster.Samples != 1 {
		t.Fatalf("restored cluster = %+v/%v, want one member in generation one", cluster, ok)
	}
	if _, err := restored.SubmitSample(1, "sample-9", textOne); !errors.Is(err, impl.ErrGenerationState) {
		t.Fatalf("sealed generation after load error = %v, want ErrGenerationState", err)
	}
	submitSample(t, restored, 2, "sample-3", textTwo)
	if outcome := mergeSample(t, restored, "sample-3"); outcome.ClusterID != second.ClusterID {
		t.Fatalf("merge after load = %+v, want cluster %q", outcome, second.ClusterID)
	}
	if stats := restored.Stats(); stats.Clusters != 2 || stats.Samples != 3 {
		t.Fatalf("stats = %+v, want two clusters and three samples", stats)
	}
}

func TestLoadLedgerRejectsMalformed(t *testing.T) {
	m := newMerger(t)
	declareGeneration(t, m, 1)
	activateGeneration(t, m, 1)
	text := "alpha beta gamma delta epsilon zeta"
	submitSample(t, m, 1, "sample-1", text)
	first := mergeSample(t, m, "sample-1")
	data, err := m.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	payloads := [][]byte{nil, data[:len(data)/2], []byte("{not-a-ledger")}
	for n, payload := range payloads {
		if err := m.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("payload %d: LoadLedger error = %v, want ErrBadLedger", n, err)
		}
	}
	if got := m.ClusterCount(); got != 1 {
		t.Fatalf("ClusterCount() = %d, want the original cluster", got)
	}
	if got := m.SampleCount(); got != 1 {
		t.Fatalf("SampleCount() = %d, want the original sample", got)
	}
	submitSample(t, m, 1, "sample-2", text)
	if outcome := mergeSample(t, m, "sample-2"); outcome.ClusterID != first.ClusterID {
		t.Fatalf("merge after rejected loads = %+v, want cluster %q", outcome, first.ClusterID)
	}
}

func TestConcurrentDistinctSamplesMerge(t *testing.T) {
	limits := testMergerLimits()
	limits.MaxGenerations = 8
	limits.MaxSamples = 8
	limits.MaxClusters = 8
	m := newMergerWith(t, limits)
	for generation := 1; generation <= 8; generation++ {
		declareGeneration(t, m, generation)
		activateGeneration(t, m, generation)
	}
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for n := 0; n < workers; n++ {
		go func(n int) {
			defer wg.Done()
			id := fmt.Sprintf("sample-%02d", n)
			text := fmt.Sprintf("distinct corpus segment %02d alpha beta gamma", n)
			if _, err := m.SubmitSample(n+1, id, text); err != nil {
				errs[n] = err
				return
			}
			_, errs[n] = m.MergeSample(id)
		}(n)
	}
	wg.Wait()
	for n, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", n, err)
		}
	}
	if got := m.SampleCount(); got != workers {
		t.Fatalf("SampleCount() = %d, want %d", got, workers)
	}
	if got := m.ClusterCount(); got != workers {
		t.Fatalf("ClusterCount() = %d, want %d", got, workers)
	}
	for _, cluster := range m.Clusters() {
		if cluster.Samples != 1 {
			t.Fatalf("cluster = %+v, want exactly one member", cluster)
		}
	}
	if stats := m.Stats(); stats.MergedSamples != workers || stats.OpenClusters != workers {
		t.Fatalf("stats = %+v, want %d merged samples in %d open clusters", stats, workers, workers)
	}
}

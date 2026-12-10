package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-runtime-syscall-anomaly"
)

func testJudgeConfig() impl.Config {
	return impl.Config{
		MaxWorkloads:    4,
		MaxBaselineOps:  4,
		MaxSequence:     4,
		WindowDepth:     3,
		MaxMemory:       5,
		MaxSuppressions: 3,
		MaxScan:         2,
	}
}

func newJudge(t *testing.T) *impl.SyscallAnomalyJudge {
	t.Helper()
	return impl.NewSyscallAnomalyJudge(testJudgeConfig())
}

func updateProfile(t *testing.T, judge *impl.SyscallAnomalyJudge, workload string, version uint64, allowed []string) impl.ProfileView {
	t.Helper()
	view, err := judge.UpdateProfile(workload, impl.BaselineSpec{Version: version, Allowed: allowed})
	if err != nil {
		t.Fatalf("UpdateProfile(%s, %d): %v", workload, version, err)
	}
	return view
}

func observe(t *testing.T, judge *impl.SyscallAnomalyJudge, workload string, calls ...string) impl.Verdict {
	t.Helper()
	verdict, err := judge.Observe(workload, calls)
	if err != nil {
		t.Fatalf("Observe(%s, %v): %v", workload, calls, err)
	}
	return verdict
}

func suppress(t *testing.T, judge *impl.SyscallAnomalyJudge, workload, call, reason string) impl.SuppressionView {
	t.Helper()
	view, err := judge.Suppress(workload, call, reason)
	if err != nil {
		t.Fatalf("Suppress(%s, %s): %v", workload, call, err)
	}
	return view
}

func wantNames(t *testing.T, what string, got, want []string) {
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

func TestNewJudgeReportsEmptyState(t *testing.T) {
	judge := impl.NewSyscallAnomalyJudge(testJudgeConfig())
	if got := judge.Config(); got != testJudgeConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testJudgeConfig())
	}
	if got := judge.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	wantNames(t, "Profiles()", judge.Profiles(), nil)
	if view, ok := judge.Profile("w1"); ok || view.Workload != "" {
		t.Fatalf("Profile(w1) = %+v/%v, want an unknown workload", view, ok)
	}
	if got := judge.Baseline("w1"); len(got) != 0 {
		t.Fatalf("Baseline(w1) = %v, want none", got)
	}
	if got := judge.Window("w1"); len(got) != 0 {
		t.Fatalf("Window(w1) = %v, want none", got)
	}
	if got := judge.CachedVerdicts("w1"); len(got) != 0 {
		t.Fatalf("CachedVerdicts(w1) = %v, want none", got)
	}
	if got := judge.CacheSize("w1"); got != 0 {
		t.Fatalf("CacheSize(w1) = %d, want 0", got)
	}
	if got := judge.MemoryUsed("w1"); got != 0 {
		t.Fatalf("MemoryUsed(w1) = %d, want 0", got)
	}
	if got := judge.Suppressions("w1"); len(got) != 0 {
		t.Fatalf("Suppressions(w1) = %v, want none", got)
	}
	if got := judge.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := judge.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := judge.LastVerdict(); got != (impl.Verdict{}) {
		t.Fatalf("LastVerdict() = %+v, want zero", got)
	}
	if got := judge.LastDrift(); got != (impl.DriftView{}) {
		t.Fatalf("LastDrift() = %+v, want zero", got)
	}
	if got := judge.LastSuppression(); got != (impl.SuppressionView{}) {
		t.Fatalf("LastSuppression() = %+v, want zero", got)
	}
	if got := judge.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate() on an empty judge: %v", err)
	}
}

func TestConfigureAcceptsShrink(t *testing.T) {
	judge := newJudge(t)
	updateProfile(t, judge, "w1", 1, []string{"open", "read"})
	updateProfile(t, judge, "w2", 1, []string{"exec"})
	observe(t, judge, "w1", "open", "read")
	shrink := impl.Config{
		MaxWorkloads:    1,
		MaxBaselineOps:  2,
		MaxSequence:     2,
		WindowDepth:     2,
		MaxMemory:       2,
		MaxSuppressions: 1,
		MaxScan:         1,
	}
	if err := judge.Configure(shrink); err != nil {
		t.Fatalf("Configure(%+v) above the live state: %v", shrink, err)
	}
	if got := judge.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := judge.Profiles(); !slices.Equal(got, []string{"w1", "w2"}) {
		t.Fatalf("Profiles() after the shrink = %v, want both workloads kept", got)
	}
	if view, ok := judge.Profile("w1"); !ok || view.Allowed != 2 {
		t.Fatalf("Profile(w1) after the shrink = %+v/%v, want the baseline kept", view, ok)
	}
	cached := observe(t, judge, "w1", "open", "read")
	if !cached.Cached || !cached.Normal {
		t.Fatalf("Observe after the shrink = %+v, want the cached normal verdict", cached)
	}
	if _, err := judge.UpdateProfile("w3", impl.BaselineSpec{Version: 1, Allowed: []string{"open"}}); !errors.Is(err, impl.ErrWorkloadLimit) {
		t.Fatalf("UpdateProfile above the shrunk workload bound = %v, want ErrWorkloadLimit", err)
	}
	if _, err := judge.UpdateProfile("w1", impl.BaselineSpec{Version: 2, Allowed: []string{"open", "read", "close"}}); !errors.Is(err, impl.ErrBaselineOps) {
		t.Fatalf("UpdateProfile above the shrunk baseline bound = %v, want ErrBaselineOps", err)
	}
	if got := judge.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	stats := judge.Stats()
	if stats.Profiles != 2 || stats.Observations != 2 || stats.Rejected != 2 || stats.Workloads != 2 {
		t.Fatalf("Stats() = %+v, want two profiles, two observations and two rejections", stats)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	judge := newJudge(t)
	if err := judge.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	for index := 0; index < 7; index++ {
		cfg := testJudgeConfig()
		switch index {
		case 0:
			cfg.MaxWorkloads = -1
		case 1:
			cfg.MaxBaselineOps = 0
		case 2:
			cfg.MaxSequence = -1
		case 3:
			cfg.WindowDepth = 0
		case 4:
			cfg.MaxMemory = -1
		case 5:
			cfg.MaxSuppressions = 0
		case 6:
			cfg.MaxScan = -1
		}
		if err := judge.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(broken %d) = %v, want ErrConfig", index, err)
		}
	}
	if got := judge.Config(); got != testJudgeConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := judge.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := judge.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 0", got)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpdateProfileReplacesBaseline(t *testing.T) {
	judge := newJudge(t)
	first := updateProfile(t, judge, "w1", 1, []string{"open", "read", "close"})
	if first != (impl.ProfileView{Workload: "w1", Version: 1, Allowed: 3, Revision: 1}) {
		t.Fatalf("UpdateProfile(w1, 1) = %+v, want three operations at revision 1", first)
	}
	wantNames(t, "Baseline(w1)", judge.Baseline("w1"), []string{"close", "open", "read"})
	second := updateProfile(t, judge, "w1", 2, []string{"open", "read"})
	if second != (impl.ProfileView{Workload: "w1", Version: 2, Allowed: 2, Revision: 2}) {
		t.Fatalf("UpdateProfile(w1, 2) = %+v, want the second version", second)
	}
	wantNames(t, "Baseline(w1) after the update", judge.Baseline("w1"), []string{"open", "read"})
	if got := judge.Profiles(); !slices.Equal(got, []string{"w1"}) {
		t.Fatalf("Profiles() = %v, want one workload", got)
	}
	stats := judge.Stats()
	if stats.Profiles != 2 || stats.Workloads != 1 || stats.Allowed != 2 {
		t.Fatalf("Stats() = %+v, want two profile versions over two operations", stats)
	}
	if got := judge.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestObserveJudgesSequence(t *testing.T) {
	judge := newJudge(t)
	updateProfile(t, judge, "w1", 1, []string{"open", "read"})
	normal := observe(t, judge, "w1", "open", "read")
	if normal != (impl.Verdict{
		Workload: "w1", Version: 1, Calls: 2, Unknown: 0, Normal: true, Scanned: 2, Revision: 2,
	}) {
		t.Fatalf("Observe(open, read) = %+v, want a normal verdict", normal)
	}
	drifted := observe(t, judge, "w1", "open", "exec")
	if drifted != (impl.Verdict{
		Workload: "w1", Version: 1, Calls: 2, Unknown: 1, Normal: false, Scanned: 2, Revision: 3,
	}) {
		t.Fatalf("Observe(open, exec) = %+v, want one unknown call", drifted)
	}
	again := observe(t, judge, "w1", "open", "read")
	if !again.Cached || !again.Normal || again.Revision != 4 {
		t.Fatalf("repeated Observe = %+v, want the cached normal verdict", again)
	}
	if view, ok := judge.Profile("w1"); !ok || view != (impl.ProfileView{
		Workload: "w1", Version: 1, Allowed: 2, Samples: 3, Verdicts: 2, Suppressions: 0, Memory: 2, Revision: 4,
	}) {
		t.Fatalf("Profile(w1) = %+v/%v, want three samples and two cached verdicts", view, ok)
	}
	if got := judge.Summary(); got != (impl.Summary{Workloads: 1, Allowed: 2, Verdicts: 2, Suppressions: 0, Memory: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two cached verdicts", got)
	}
	stats := judge.Stats()
	if stats.Observations != 3 || stats.Normal != 2 || stats.Anomalous != 1 || stats.Verdicts != 2 || stats.Scanned != 2 {
		t.Fatalf("Stats() = %+v, want three observations over two cached verdicts", stats)
	}
	if got := judge.LastVerdict(); got != again {
		t.Fatalf("LastVerdict() = %+v, want %+v", got, again)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSuppressAndRelease(t *testing.T) {
	judge := newJudge(t)
	updateProfile(t, judge, "w1", 1, []string{"open"})
	first := observe(t, judge, "w1", "open", "exec")
	if first.Normal || first.Unknown != 1 {
		t.Fatalf("Observe before the suppression = %+v, want one unknown call", first)
	}
	view := suppress(t, judge, "w1", "exec", "vendor update")
	if view != (impl.SuppressionView{Workload: "w1", Call: "exec", Reason: "vendor update", Active: true, Revision: 3}) {
		t.Fatalf("Suppress(w1, exec) = %+v, want an active suppression", view)
	}
	if got := judge.Suppressions("w1"); len(got) != 1 || got[0] != view {
		t.Fatalf("Suppressions(w1) = %+v, want the active suppression", got)
	}
	tolerated := observe(t, judge, "w1", "open", "exec")
	if !tolerated.Normal || !tolerated.Suppressed || tolerated.Unknown != 1 {
		t.Fatalf("Observe with the suppression = %+v, want the suppressed call tolerated", tolerated)
	}
	released, err := judge.ReleaseSuppression("w1", "exec")
	if err != nil {
		t.Fatalf("ReleaseSuppression(w1, exec): %v", err)
	}
	if released != (impl.SuppressionView{Workload: "w1", Call: "exec", Reason: "vendor update", Active: false, Revision: 5}) {
		t.Fatalf("ReleaseSuppression = %+v, want the retired suppression", released)
	}
	if got := judge.Suppressions("w1"); len(got) != 0 {
		t.Fatalf("Suppressions(w1) after the release = %+v, want none", got)
	}
	last := observe(t, judge, "w1", "open", "exec")
	if last.Normal || last.Suppressed {
		t.Fatalf("Observe after the release = %+v, want the unknown call reported again", last)
	}
	stats := judge.Stats()
	if stats.Observations != 3 || stats.Normal != 1 || stats.Anomalous != 2 || stats.Suppressed != 1 || stats.Releases != 1 {
		t.Fatalf("Stats() = %+v, want one tolerated observation and one release", stats)
	}
	if got := judge.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDriftCountsWindow(t *testing.T) {
	judge := newJudge(t)
	updateProfile(t, judge, "w1", 1, []string{"open", "read"})
	observe(t, judge, "w1", "open", "read")
	observe(t, judge, "w1", "open", "exec")
	drift, err := judge.Drift("w1")
	if err != nil {
		t.Fatalf("Drift(w1): %v", err)
	}
	if drift != (impl.DriftView{
		Workload: "w1", Version: 1, Samples: 2, Calls: 4, Unknown: 1, Drift: true, Scanned: 4, Revision: 3,
	}) {
		t.Fatalf("Drift(w1) = %+v, want two samples with one unknown call", drift)
	}
	if got := judge.LastDrift(); got != drift {
		t.Fatalf("LastDrift() = %+v, want %+v", got, drift)
	}
	wantNames(t, "Window(w1)", judge.Window("w1"), []string{"open", "read", "open", "exec"})
	if err := judge.ResetWindow("w1"); err != nil {
		t.Fatalf("ResetWindow(w1): %v", err)
	}
	empty, err := judge.Drift("w1")
	if err != nil {
		t.Fatalf("Drift(w1) after the reset: %v", err)
	}
	if empty != (impl.DriftView{Workload: "w1", Version: 1, Samples: 0, Calls: 0, Unknown: 0, Drift: false, Scanned: 0, Revision: 4}) {
		t.Fatalf("Drift(w1) after the reset = %+v, want an empty window", empty)
	}
	if got := judge.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedProfiles(t *testing.T) {
	judge := newJudge(t)
	if _, err := judge.UpdateProfile("", impl.BaselineSpec{Version: 1, Allowed: []string{"open"}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdateProfile with an empty workload = %v, want ErrArgument", err)
	}
	if _, err := judge.UpdateProfile("w1", impl.BaselineSpec{Version: 1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdateProfile without operations = %v, want ErrArgument", err)
	}
	if _, err := judge.UpdateProfile("w1", impl.BaselineSpec{Version: 1, Allowed: []string{"open", ""}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdateProfile with an empty operation = %v, want ErrArgument", err)
	}
	if _, err := judge.UpdateProfile("w1", impl.BaselineSpec{Version: 1, Allowed: []string{"open", "open"}}); !errors.Is(err, impl.ErrDuplicateOperator) {
		t.Fatalf("UpdateProfile with a repeated operation = %v, want ErrDuplicateOperator", err)
	}
	if _, err := judge.UpdateProfile("w1", impl.BaselineSpec{Version: 1, Allowed: []string{"open", "read", "close", "stat", "exec"}}); !errors.Is(err, impl.ErrBaselineOps) {
		t.Fatalf("UpdateProfile past the baseline bound = %v, want ErrBaselineOps", err)
	}
	updateProfile(t, judge, "w1", 1, []string{"open"})
	if _, err := judge.UpdateProfile("w1", impl.BaselineSpec{Version: 1, Allowed: []string{"open"}}); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("UpdateProfile with the current version = %v, want ErrVersionOrder", err)
	}
	if _, err := judge.UpdateProfile("w1", impl.BaselineSpec{Version: 0, Allowed: []string{"open"}}); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("UpdateProfile with a zero version = %v, want ErrVersionOrder", err)
	}
	updateProfile(t, judge, "w2", 1, []string{"open"})
	updateProfile(t, judge, "w3", 1, []string{"open"})
	updateProfile(t, judge, "w4", 1, []string{"open"})
	if _, err := judge.UpdateProfile("w5", impl.BaselineSpec{Version: 1, Allowed: []string{"open"}}); !errors.Is(err, impl.ErrWorkloadLimit) {
		t.Fatalf("UpdateProfile past the workload table = %v, want ErrWorkloadLimit", err)
	}
	if got := judge.Baseline("ghost"); len(got) != 0 {
		t.Fatalf("Baseline(ghost) = %v, want none", got)
	}
	if got := judge.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := judge.Stats().Profiles; got != 4 {
		t.Fatalf("Stats().Profiles = %d, want 4", got)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedObservations(t *testing.T) {
	judge := newJudge(t)
	updateProfile(t, judge, "w1", 1, []string{"open", "read"})
	if _, err := judge.Observe("", []string{"open"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Observe with an empty workload = %v, want ErrArgument", err)
	}
	if _, err := judge.Observe("w1", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Observe with no calls = %v, want ErrArgument", err)
	}
	if _, err := judge.Observe("w1", []string{"open", ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Observe with an empty call = %v, want ErrArgument", err)
	}
	if _, err := judge.Observe("ghost", []string{"open"}); !errors.Is(err, impl.ErrUnknownWorkload) {
		t.Fatalf("Observe for an unknown workload = %v, want ErrUnknownWorkload", err)
	}
	if _, err := judge.Observe("w1", []string{"open", "read", "close", "stat", "exec"}); !errors.Is(err, impl.ErrSequence) {
		t.Fatalf("Observe past the sequence bound = %v, want ErrSequence", err)
	}
	observe(t, judge, "w1", "open")
	if got := judge.Window("w1"); !slices.Equal(got, []string{"open"}) {
		t.Fatalf("Window(w1) = %v, want only the accepted observation", got)
	}
	if got := judge.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := judge.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected observations to leave it at 2", got)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSuppressions(t *testing.T) {
	judge := newJudge(t)
	updateProfile(t, judge, "w1", 1, []string{"open"})
	if _, err := judge.Suppress("w1", "", "reason"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Suppress with an empty call = %v, want ErrArgument", err)
	}
	if _, err := judge.Suppress("w1", "exec", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Suppress with an empty reason = %v, want ErrArgument", err)
	}
	if _, err := judge.Suppress("ghost", "exec", "reason"); !errors.Is(err, impl.ErrUnknownWorkload) {
		t.Fatalf("Suppress for an unknown workload = %v, want ErrUnknownWorkload", err)
	}
	suppress(t, judge, "w1", "exec", "noise")
	if _, err := judge.Suppress("w1", "exec", "again"); !errors.Is(err, impl.ErrDuplicateSuppression) {
		t.Fatalf("repeated Suppress = %v, want ErrDuplicateSuppression", err)
	}
	suppress(t, judge, "w1", "read", "noise")
	suppress(t, judge, "w1", "close", "noise")
	if _, err := judge.Suppress("w1", "write", "noise"); !errors.Is(err, impl.ErrSuppressionLimit) {
		t.Fatalf("Suppress past the table = %v, want ErrSuppressionLimit", err)
	}
	if _, err := judge.ReleaseSuppression("w1", "ghost"); !errors.Is(err, impl.ErrUnknownSuppression) {
		t.Fatalf("ReleaseSuppression for an unknown call = %v, want ErrUnknownSuppression", err)
	}
	if _, err := judge.ReleaseSuppression("w1", "exec"); err != nil {
		t.Fatalf("ReleaseSuppression(w1, exec): %v", err)
	}
	if _, err := judge.ReleaseSuppression("w1", "exec"); !errors.Is(err, impl.ErrUnknownSuppression) {
		t.Fatalf("repeated ReleaseSuppression = %v, want ErrUnknownSuppression", err)
	}
	if got := judge.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := judge.Suppressions("w1"); len(got) != 2 || got[0].Call != "close" || got[1].Call != "read" {
		t.Fatalf("Suppressions(w1) = %+v, want the two remaining records", got)
	}
	if got := judge.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBaselineAndMemoryBudgets(t *testing.T) {
	cfg := testJudgeConfig()
	cfg.MaxBaselineOps = 4
	cfg.MaxMemory = 4
	cfg.MaxScan = 2
	judge := impl.NewSyscallAnomalyJudge(cfg)
	updateProfile(t, judge, "w1", 1, []string{"open", "read", "close", "stat"})
	if _, err := judge.UpdateProfile("w1", impl.BaselineSpec{Version: 2, Allowed: []string{"open", "read", "close", "stat", "exec"}}); !errors.Is(err, impl.ErrBaselineOps) {
		t.Fatalf("UpdateProfile past the baseline bound = %v, want ErrBaselineOps", err)
	}
	for _, calls := range [][]string{{"open"}, {"read"}, {"close"}, {"stat"}, {"open", "read"}} {
		if _, err := judge.Observe("w1", calls); err != nil {
			t.Fatalf("Observe(%v): %v", calls, err)
		}
	}
	if got := judge.CacheSize("w1"); got != 4 {
		t.Fatalf("CacheSize(w1) = %d, want the memory bound", got)
	}
	if got := judge.MemoryUsed("w1"); got != 4 {
		t.Fatalf("MemoryUsed(w1) = %d, want the memory bound", got)
	}
	cached := judge.CachedVerdicts("w1")
	if len(cached) != 4 || cached[0].Calls != 1 {
		t.Fatalf("CachedVerdicts(w1) = %+v, want four verdicts with the oldest evicted", cached)
	}
	updateProfile(t, judge, "w1", 3, []string{"open", "read"})
	if got := judge.CacheSize("w1"); got != 0 {
		t.Fatalf("CacheSize(w1) after the update = %d, want the cache reset", got)
	}
	if got := judge.MemoryUsed("w1"); got != 0 {
		t.Fatalf("MemoryUsed(w1) after the update = %d, want the memory released", got)
	}
	if got := judge.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSuppressionBudget(t *testing.T) {
	cfg := testJudgeConfig()
	cfg.MaxSuppressions = 2
	cfg.MaxMemory = 4
	judge := impl.NewSyscallAnomalyJudge(cfg)
	updateProfile(t, judge, "w1", 1, []string{"open"})
	suppress(t, judge, "w1", "alpha", "noise")
	suppress(t, judge, "w1", "beta", "noise")
	if _, err := judge.Suppress("w1", "gamma", "noise"); !errors.Is(err, impl.ErrSuppressionLimit) {
		t.Fatalf("Suppress past the table = %v, want ErrSuppressionLimit", err)
	}
	if got := judge.Suppressions("w1"); len(got) != 2 || got[0].Call != "alpha" || got[1].Call != "beta" {
		t.Fatalf("Suppressions(w1) = %+v, want the two records", got)
	}
	if got := judge.MemoryUsed("w1"); got != 2 {
		t.Fatalf("MemoryUsed(w1) = %d, want the two suppression records", got)
	}
	if _, err := judge.ReleaseSuppression("w1", "alpha"); err != nil {
		t.Fatalf("ReleaseSuppression(w1, alpha): %v", err)
	}
	if got := judge.MemoryUsed("w1"); got != 1 {
		t.Fatalf("MemoryUsed(w1) after the release = %d, want 1", got)
	}
	if got := judge.Stats().Suppressions; got != 1 {
		t.Fatalf("Stats().Suppressions = %d, want 1", got)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsProfiles(t *testing.T) {
	source := newJudge(t)
	updateProfile(t, source, "w1", 1, []string{"open", "read"})
	updateProfile(t, source, "w2", 3, []string{"exec", "stat"})
	observe(t, source, "w1", "open", "exec")
	suppress(t, source, "w1", "exec", "noise")
	observe(t, source, "w1", "open", "exec")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSyscallAnomalyJudge(impl.Config{
		MaxWorkloads:    16,
		MaxBaselineOps:  16,
		MaxSequence:     8,
		WindowDepth:     8,
		MaxMemory:       32,
		MaxSuppressions: 16,
		MaxScan:         8,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testJudgeConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.Profiles(); !slices.Equal(got, []string{"w1", "w2"}) {
		t.Fatalf("Profiles() after restore = %v, want both workloads", got)
	}
	if view, ok := fresh.Profile("w1"); !ok || view != (impl.ProfileView{
		Workload: "w1", Version: 1, Allowed: 2, Samples: 2, Verdicts: 1, Suppressions: 1, Memory: 2, Revision: 5,
	}) {
		t.Fatalf("Profile(w1) after restore = %+v/%v, want the suppression and the cached verdict", view, ok)
	}
	if view, ok := fresh.Profile("w2"); !ok || view.Version != 3 || view.Allowed != 2 || view.Revision != 2 {
		t.Fatalf("Profile(w2) after restore = %+v/%v, want the third version", view, ok)
	}
	replayed := observe(t, fresh, "w1", "open", "exec")
	if !replayed.Cached || !replayed.Suppressed || !replayed.Normal {
		t.Fatalf("Observe after restore = %+v, want the restored cached verdict", replayed)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	for index, payload := range [][]byte{nil, []byte("not-a-syscall-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrSnapshot", index, err)
		}
		if view, ok := fresh.Profile("w1"); !ok || view.Version != 1 || view.Suppressions != 1 {
			t.Fatalf("Profile(w1) after rejected payload %d = %+v/%v, want it unchanged", index, view, ok)
		}
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 7", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoredJudgeContinuesVerdicts(t *testing.T) {
	source := newJudge(t)
	updateProfile(t, source, "w1", 1, []string{"open"})
	observe(t, source, "w1", "open")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newJudge(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	updateProfile(t, fresh, "w1", 2, []string{"open", "read"})
	first := observe(t, fresh, "w1", "open", "read")
	if first.Version != 2 || !first.Normal {
		t.Fatalf("Observe after the update = %+v, want the second version judged normal", first)
	}
	second := observe(t, fresh, "w1", "open", "exec")
	if second.Version != 2 || second.Normal || second.Unknown != 1 {
		t.Fatalf("Observe after the update = %+v, want the unknown call reported", second)
	}
	suppress(t, fresh, "w1", "exec", "noise")
	third := observe(t, fresh, "w1", "open", "exec")
	if !third.Normal || !third.Suppressed {
		t.Fatalf("Observe with the suppression = %+v, want the call tolerated", third)
	}
	if got := fresh.Summary(); got != (impl.Summary{Workloads: 1, Allowed: 2, Verdicts: 1, Suppressions: 1, Memory: 2, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want one verdict and one suppression", got)
	}
	stats := fresh.Stats()
	if stats.Profiles != 2 || stats.Observations != 4 || stats.Normal != 3 || stats.Anomalous != 1 || stats.Suppressed != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() = %+v, want the restored counters plus the new work", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelObservationsOnDistinctWorkloads(t *testing.T) {
	judge := newJudge(t)
	workloads := []string{"w0", "w1", "w2", "w3"}
	var wg sync.WaitGroup
	failures := make(chan error, len(workloads))
	for _, workload := range workloads {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := judge.UpdateProfile(name, impl.BaselineSpec{Version: 1, Allowed: []string{"open", "read"}}); err != nil {
				failures <- err
				return
			}
			if _, err := judge.Observe(name, []string{"open", "read"}); err != nil {
				failures <- err
			}
		}(workload)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel observation: %v", err)
	}
	for _, workload := range workloads {
		view, ok := judge.Profile(workload)
		if !ok || view.Verdicts != 1 || view.Memory != 1 || view.Samples != 1 {
			t.Fatalf("Profile(%s) = %+v/%v, want one cached verdict", workload, view, ok)
		}
	}
	if got := judge.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	stats := judge.Stats()
	if stats.Observations != 4 || stats.Normal != 4 || stats.Rejected != 0 || stats.Workloads != 4 {
		t.Fatalf("Stats() = %+v, want four parallel observations", stats)
	}
	if err := judge.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

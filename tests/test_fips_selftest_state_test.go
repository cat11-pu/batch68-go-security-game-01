package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-fips-selftest-state"
)

func testFIPSConfig() impl.Config {
	return impl.Config{
		KATVectors:    4,
		MaxAlgorithms: 3,
		MaxScan:       4,
	}
}

func newFIPSModule(t *testing.T) *impl.FIPSSelfTestModule {
	t.Helper()
	return impl.NewFIPSSelfTestModule(testFIPSConfig())
}

func setAlgorithms(t *testing.T, module *impl.FIPSSelfTestModule, name string, algorithms []string) impl.AlgorithmView {
	t.Helper()
	view, err := module.SetAlgorithmSet(name, algorithms)
	if err != nil {
		t.Fatalf("SetAlgorithmSet(%s): %v", name, err)
	}
	return view
}

func addVector(t *testing.T, module *impl.FIPSSelfTestModule, id, algorithm, observed, expected string) impl.VectorView {
	t.Helper()
	view, err := module.AddKATVector(id, algorithm, observed, expected)
	if err != nil {
		t.Fatalf("AddKATVector(%s): %v", id, err)
	}
	return view
}

func runSelfTest(t *testing.T, module *impl.FIPSSelfTestModule) impl.SelfTestReport {
	t.Helper()
	report, err := module.RunSelfTest()
	if err != nil {
		t.Fatalf("RunSelfTest: %v", err)
	}
	return report
}

func wantFIPSNames(t *testing.T, what string, got, want []string) {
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

func TestNewModuleReportsEmptyState(t *testing.T) {
	module := impl.NewFIPSSelfTestModule(testFIPSConfig())
	if got := module.Config(); got != testFIPSConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testFIPSConfig())
	}
	if got := module.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if view, ok := module.AlgorithmSet(); ok || view.Name != "" {
		t.Fatalf("AlgorithmSet() = %+v/%v, want no set", view, ok)
	}
	if got := module.Algorithms(); len(got) != 0 {
		t.Fatalf("Algorithms() = %v, want none", got)
	}
	if got := module.AlgorithmCount(); got != 0 {
		t.Fatalf("AlgorithmCount() = %d, want 0", got)
	}
	if got := module.KATVectors(); len(got) != 0 {
		t.Fatalf("KATVectors() = %v, want none", got)
	}
	if got := module.KATVectorCount(); got != 0 {
		t.Fatalf("KATVectorCount() = %d, want 0", got)
	}
	if view, ok := module.KATVector("v1"); ok || view.ID != "" {
		t.Fatalf("KATVector(v1) = %+v/%v, want no vector", view, ok)
	}
	if got := module.Evidence(); len(got) != 0 {
		t.Fatalf("Evidence() = %+v, want none", got)
	}
	if got := module.EvidenceCount(); got != 0 {
		t.Fatalf("EvidenceCount() = %d, want 0", got)
	}
	if got := module.State(); got != (impl.StateView{State: impl.StateIdle, Revision: 0}) {
		t.Fatalf("State() = %+v, want the idle state", got)
	}
	if module.Ready() {
		t.Fatalf("Ready() = true, want false on an empty module")
	}
	if got := module.Summary(); got != (impl.Summary{State: impl.StateIdle}) {
		t.Fatalf("Summary() = %+v, want the idle shape", got)
	}
	if got := module.LastSelfTest(); got != (impl.SelfTestReport{}) {
		t.Fatalf("LastSelfTest() = %+v, want zero", got)
	}
	if got := module.LastSeal(); got != (impl.SealReceipt{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if got := module.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	stats := module.Stats()
	if stats.Runs != 0 || stats.Vectors != 0 || stats.Evidence != 0 || stats.Version != 0 || stats.State != impl.StateIdle {
		t.Fatalf("Stats() = %+v, want zero counters in the idle state", stats)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate() on an empty module: %v", err)
	}
}

func TestSetAlgorithmSetAdvancesVersion(t *testing.T) {
	module := newFIPSModule(t)
	if got := setAlgorithms(t, module, "set-a", []string{"sha256", "hmac"}); got != (impl.AlgorithmView{Name: "set-a", Version: 1, Algorithms: 2, Revision: 1}) {
		t.Fatalf("SetAlgorithmSet = %+v, want version 1 over two algorithms", got)
	}
	wantFIPSNames(t, "Algorithms()", module.Algorithms(), []string{"hmac", "sha256"})
	if got := module.AlgorithmCount(); got != 2 {
		t.Fatalf("AlgorithmCount() = %d, want 2", got)
	}
	if got := setAlgorithms(t, module, "set-b", []string{"sha256", "hmac", "aes"}); got != (impl.AlgorithmView{Name: "set-b", Version: 2, Algorithms: 3, Revision: 2}) {
		t.Fatalf("SetAlgorithmSet = %+v, want version 2 over three algorithms", got)
	}
	if view, ok := module.AlgorithmSet(); !ok || view.Name != "set-b" || view.Version != 2 {
		t.Fatalf("AlgorithmSet() = %+v/%v, want the second version", view, ok)
	}
	if got := module.State(); got.State != impl.StateUntested {
		t.Fatalf("State() = %+v, want a new set to be untested", got)
	}
	if _, err := module.SetAlgorithmSet("set-c", []string{"sha256", "sha256"}); !errors.Is(err, impl.ErrDuplicateAlgorithm) {
		t.Fatalf("SetAlgorithmSet with a repeated algorithm = %v, want ErrDuplicateAlgorithm", err)
	}
	if _, err := module.SetAlgorithmSet("set-c", []string{"sha256", "hmac", "aes", "rsa"}); !errors.Is(err, impl.ErrAlgorithmLimit) {
		t.Fatalf("SetAlgorithmSet above the algorithm bound = %v, want ErrAlgorithmLimit", err)
	}
	if _, err := module.SetAlgorithmSet("", []string{"sha256"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetAlgorithmSet with an empty name = %v, want ErrArgument", err)
	}
	if _, err := module.SetAlgorithmSet("set-c", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetAlgorithmSet with an empty list = %v, want ErrArgument", err)
	}
	if _, err := module.SetAlgorithmSet("set-c", []string{"sha256", ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetAlgorithmSet with an empty algorithm name = %v, want ErrArgument", err)
	}
	if module.Ready() {
		t.Fatalf("Ready() = true, want false for an untested set")
	}
	if _, err := module.Serve("sha256"); !errors.Is(err, impl.ErrState) {
		t.Fatalf("Serve on an untested module = %v, want ErrState", err)
	}
	if got := module.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if got := module.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsShrink(t *testing.T) {
	module := newFIPSModule(t)
	setAlgorithms(t, module, "set-a", []string{"sha256", "hmac", "aes"})
	for _, id := range []string{"v1", "v2", "v3", "v4"} {
		addVector(t, module, id, "sha256", "observed", "observed")
	}
	runSelfTest(t, module)
	shrink := impl.Config{
		KATVectors:    2,
		MaxAlgorithms: 2,
		MaxScan:       2,
	}
	if err := module.Configure(shrink); err != nil {
		t.Fatalf("Configure(%+v) with vectors and records beyond the bounds: %v", shrink, err)
	}
	if got := module.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := module.KATVectorCount(); got != 4 {
		t.Fatalf("KATVectorCount() after the shrink = %d, want the existing vectors kept", got)
	}
	if got := module.EvidenceCount(); got != 4 {
		t.Fatalf("EvidenceCount() after the shrink = %d, want the existing records kept", got)
	}
	if _, err := module.AddKATVector("v5", "sha256", "observed", "observed"); !errors.Is(err, impl.ErrVectorLimit) {
		t.Fatalf("AddKATVector above the shrunk budget = %v, want ErrVectorLimit", err)
	}
	if _, err := module.SetAlgorithmSet("set-b", []string{"sha256", "hmac", "aes"}); !errors.Is(err, impl.ErrAlgorithmLimit) {
		t.Fatalf("SetAlgorithmSet above the shrunk algorithm bound = %v, want ErrAlgorithmLimit", err)
	}
	if err := module.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := shrink
	negative.MaxScan = -1
	if err := module.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan bound = %v, want ErrConfig", err)
	}
	if got := module.Config(); got != shrink {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, shrink)
	}
	if got := module.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7 after a set, four vectors, a run and a configure", got)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddAndListVectors(t *testing.T) {
	module := newFIPSModule(t)
	setAlgorithms(t, module, "set-a", []string{"sha256", "hmac"})
	if got := addVector(t, module, "v1", "sha256", "abc", "abc"); got != (impl.VectorView{ID: "v1", Algorithm: "sha256", Observed: "abc", Expected: "abc", Revision: 2}) {
		t.Fatalf("AddKATVector(v1) = %+v, want the first vector at revision 2", got)
	}
	addVector(t, module, "v2", "hmac", "def", "def")
	addVector(t, module, "v3", "sha256", "ghi", "ghi")
	wantFIPSNames(t, "KATVectors()", module.KATVectors(), []string{"v1", "v2", "v3"})
	if got := module.KATVectorCount(); got != 3 {
		t.Fatalf("KATVectorCount() = %d, want 3", got)
	}
	if view, ok := module.KATVector("v2"); !ok || view != (impl.VectorView{ID: "v2", Algorithm: "hmac", Observed: "def", Expected: "def", Revision: 3}) {
		t.Fatalf("KATVector(v2) = %+v/%v, want the second vector", view, ok)
	}
	if _, err := module.AddKATVector("v1", "sha256", "abc", "abc"); !errors.Is(err, impl.ErrDuplicateVector) {
		t.Fatalf("repeated AddKATVector = %v, want ErrDuplicateVector", err)
	}
	if _, err := module.AddKATVector("v4", "ed25519", "abc", "abc"); !errors.Is(err, impl.ErrUnknownAlgorithm) {
		t.Fatalf("AddKATVector for an algorithm outside the set = %v, want ErrUnknownAlgorithm", err)
	}
	if _, err := module.AddKATVector("", "sha256", "abc", "abc"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddKATVector with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := module.AddKATVector("v4", "sha256", "", "abc"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddKATVector with an empty observed output = %v, want ErrArgument", err)
	}
	if _, err := module.AddKATVector("v4", "sha256", "abc", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddKATVector with an empty expected output = %v, want ErrArgument", err)
	}
	if err := module.RemoveKATVector("v2"); err != nil {
		t.Fatalf("RemoveKATVector(v2): %v", err)
	}
	wantFIPSNames(t, "KATVectors()", module.KATVectors(), []string{"v1", "v3"})
	if _, ok := module.KATVector("v2"); ok {
		t.Fatalf("KATVector(v2) is still known after the removal")
	}
	if err := module.RemoveKATVector("v2"); !errors.Is(err, impl.ErrUnknownVector) {
		t.Fatalf("repeated RemoveKATVector = %v, want ErrUnknownVector", err)
	}
	stats := module.Stats()
	if stats.VectorsAdded != 3 || stats.VectorsRemoved != 1 || stats.Rejected != 6 || stats.Vectors != 2 {
		t.Fatalf("Stats() = %+v, want three additions, one removal and five rejections", stats)
	}
	if got := module.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRunSelfTestPassesAndSeals(t *testing.T) {
	module := newFIPSModule(t)
	setAlgorithms(t, module, "set-a", []string{"sha256", "hmac"})
	addVector(t, module, "v1", "sha256", "abc", "abc")
	addVector(t, module, "v2", "hmac", "def", "def")
	addVector(t, module, "v3", "sha256", "ghi", "ghi")
	report := runSelfTest(t, module)
	if report != (impl.SelfTestReport{Version: 1, Vectors: 3, Passed: 3, Failed: 0, Scanned: 3, State: impl.StateReady, Revision: 5}) {
		t.Fatalf("RunSelfTest = %+v, want three passing vectors at revision 5", report)
	}
	if got := module.LastSelfTest(); got != report {
		t.Fatalf("LastSelfTest() = %+v, want %+v", got, report)
	}
	if got := module.EvidenceCount(); got != 3 {
		t.Fatalf("EvidenceCount() = %d, want 3", got)
	}
	evidence := module.Evidence()
	if len(evidence) != 3 || !evidence[0].Passed || evidence[0].Label != "v1" || evidence[2].Label != "v3" {
		t.Fatalf("Evidence() = %+v, want three passing records in vector order", evidence)
	}
	if got := module.State(); got != (impl.StateView{State: impl.StateReady, Version: 1, Evidence: 3, Revision: 5}) {
		t.Fatalf("State() = %+v, want the ready state", got)
	}
	if !module.Ready() {
		t.Fatalf("Ready() = false, want true after a passing run")
	}
	served, err := module.Serve("sha256")
	if err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if served != (impl.ServeReceipt{Algorithm: "sha256", Version: 1, Revision: 6}) {
		t.Fatalf("Serve = %+v, want the current version at revision 6", served)
	}
	integrity, err := module.VerifyIntegrity()
	if err != nil {
		t.Fatalf("VerifyIntegrity: %v", err)
	}
	if integrity.Evidence != 3 || integrity.Passed != 3 || integrity.Failed != 0 || integrity.State != impl.StateReady {
		t.Fatalf("VerifyIntegrity = %+v, want three verified records", integrity)
	}
	if integrity.Scanned < 1 || integrity.Scanned > testFIPSConfig().MaxScan {
		t.Fatalf("VerifyIntegrity scanned %d records, want between 1 and %d", integrity.Scanned, testFIPSConfig().MaxScan)
	}
	sealed, err := module.SealEvidence("audit-1")
	if err != nil {
		t.Fatalf("SealEvidence: %v", err)
	}
	if sealed.Label != "audit-1" || sealed.Digest == "" || sealed.Version != 1 || sealed.Evidence != 4 || sealed.Revision != 7 {
		t.Fatalf("SealEvidence = %+v, want the fourth record at revision 7", sealed)
	}
	if got := module.LastSeal(); got != sealed {
		t.Fatalf("LastSeal() = %+v, want %+v", got, sealed)
	}
	if _, err := module.SealEvidence("audit-2"); !errors.Is(err, impl.ErrEvidenceLimit) {
		t.Fatalf("SealEvidence past the record budget = %v, want ErrEvidenceLimit", err)
	}
	stats := module.Stats()
	if stats.Runs != 1 || stats.Serves != 1 || stats.Seals != 1 || stats.IntegrityChecks != 1 || stats.Evidence != 4 {
		t.Fatalf("Stats() = %+v, want one run, one serve, one seal and four records", stats)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRunSelfTestFailureEntersErrorState(t *testing.T) {
	module := newFIPSModule(t)
	setAlgorithms(t, module, "set-a", []string{"sha256", "hmac"})
	addVector(t, module, "v1", "sha256", "abc", "abc")
	addVector(t, module, "v2", "hmac", "abc", "abd")
	report := runSelfTest(t, module)
	if report.Passed != 1 || report.Failed != 1 || report.State != impl.StateError {
		t.Fatalf("RunSelfTest = %+v, want one passing and one failing vector in the error state", report)
	}
	state := module.State()
	if state.State != impl.StateError || state.Reason != "v2" {
		t.Fatalf("State() = %+v, want the error state naming the failing vector", state)
	}
	if module.Ready() {
		t.Fatalf("Ready() = true, want false in the error state")
	}
	if _, err := module.Serve("sha256"); !errors.Is(err, impl.ErrState) {
		t.Fatalf("Serve in the error state = %v, want ErrState", err)
	}
	if _, err := module.ClearError("retry"); !errors.Is(err, impl.ErrState) {
		t.Fatalf("ClearError after a failing run = %v, want ErrState", err)
	}
	if err := module.RemoveKATVector("v2"); err != nil {
		t.Fatalf("RemoveKATVector(v2): %v", err)
	}
	second := runSelfTest(t, module)
	if second.Failed != 0 || second.State != impl.StateError {
		t.Fatalf("RunSelfTest = %+v, want a passing run that keeps the latched error state", second)
	}
	if _, err := module.ClearError(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ClearError with an empty note = %v, want ErrArgument", err)
	}
	cleared, err := module.ClearError("failing vector removed")
	if err != nil {
		t.Fatalf("ClearError: %v", err)
	}
	if cleared.State != impl.StateReady || cleared.Reason != "" || cleared.Evidence != 3 {
		t.Fatalf("ClearError = %+v, want the ready state over three records", cleared)
	}
	if !module.Ready() {
		t.Fatalf("Ready() = false after the error was cleared")
	}
	if _, err := module.Serve("hmac"); err != nil {
		t.Fatalf("Serve after the clear: %v", err)
	}
	if got := module.Stats().Runs; got != 2 {
		t.Fatalf("Stats().Runs = %d, want 2", got)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepEvidenceKeepsNewest(t *testing.T) {
	module := newFIPSModule(t)
	setAlgorithms(t, module, "set-a", []string{"sha256"})
	for _, id := range []string{"v1", "v2", "v3", "v4"} {
		addVector(t, module, id, "sha256", "x", "x")
	}
	runSelfTest(t, module)
	report, err := module.SweepEvidence(2)
	if err != nil {
		t.Fatalf("SweepEvidence(2): %v", err)
	}
	if report.Swept != 2 || report.Remaining != 2 {
		t.Fatalf("SweepEvidence(2) = %+v, want the two oldest records dropped", report)
	}
	if report.Scanned < 1 || report.Scanned > testFIPSConfig().MaxScan {
		t.Fatalf("SweepEvidence scanned %d records, want between 1 and %d", report.Scanned, testFIPSConfig().MaxScan)
	}
	if got := module.LastSweep(); got != report {
		t.Fatalf("LastSweep() = %+v, want %+v", got, report)
	}
	if got := module.EvidenceCount(); got != 2 {
		t.Fatalf("EvidenceCount() = %d, want 2", got)
	}
	kept := module.Evidence()
	if len(kept) != 2 || kept[0].Label != "v3" || kept[1].Label != "v4" {
		t.Fatalf("Evidence() = %+v, want the two newest records", kept)
	}
	again, err := module.SweepEvidence(2)
	if err != nil {
		t.Fatalf("repeated SweepEvidence(2): %v", err)
	}
	if again.Swept != 0 || again.Remaining != 2 {
		t.Fatalf("repeated SweepEvidence(2) = %+v, want no change", again)
	}
	if _, err := module.SweepEvidence(3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SweepEvidence above the retained records = %v, want ErrArgument", err)
	}
	if got := module.Stats().Sweeps; got != 2 {
		t.Fatalf("Stats().Sweeps = %d, want 2", got)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedVectors(t *testing.T) {
	module := newFIPSModule(t)
	if _, err := module.AddKATVector("v1", "sha256", "abc", "abc"); !errors.Is(err, impl.ErrNoAlgorithmSet) {
		t.Fatalf("AddKATVector before any algorithm set = %v, want ErrNoAlgorithmSet", err)
	}
	setAlgorithms(t, module, "set-a", []string{"sha256", "hmac"})
	addVector(t, module, "v1", "sha256", "abc", "abc")
	if _, err := module.AddKATVector("", "sha256", "abc", "abc"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddKATVector with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := module.AddKATVector("v2", "sha256", "", "abc"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddKATVector with an empty observed output = %v, want ErrArgument", err)
	}
	if _, err := module.AddKATVector("v2", "sha256", "abc", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddKATVector with an empty expected output = %v, want ErrArgument", err)
	}
	if _, err := module.AddKATVector("v2", "ed25519", "abc", "abc"); !errors.Is(err, impl.ErrUnknownAlgorithm) {
		t.Fatalf("AddKATVector for an unknown algorithm = %v, want ErrUnknownAlgorithm", err)
	}
	if _, err := module.AddKATVector("v1", "sha256", "abc", "abc"); !errors.Is(err, impl.ErrDuplicateVector) {
		t.Fatalf("repeated AddKATVector = %v, want ErrDuplicateVector", err)
	}
	if err := module.RemoveKATVector("v9"); !errors.Is(err, impl.ErrUnknownVector) {
		t.Fatalf("RemoveKATVector with an unknown identifier = %v, want ErrUnknownVector", err)
	}
	if got := module.KATVectorCount(); got != 1 {
		t.Fatalf("KATVectorCount() = %d, want the rejected adds to leave one vector", got)
	}
	if got := module.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedAlgorithmSets(t *testing.T) {
	module := newFIPSModule(t)
	if _, err := module.SetAlgorithmSet("", []string{"sha256"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetAlgorithmSet with an empty name = %v, want ErrArgument", err)
	}
	if _, err := module.SetAlgorithmSet("set-a", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetAlgorithmSet with no algorithms = %v, want ErrArgument", err)
	}
	if _, err := module.SetAlgorithmSet("set-a", []string{}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetAlgorithmSet with an empty list = %v, want ErrArgument", err)
	}
	if _, err := module.SetAlgorithmSet("set-a", []string{"sha256", ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetAlgorithmSet with an empty algorithm name = %v, want ErrArgument", err)
	}
	if _, err := module.SetAlgorithmSet("set-a", []string{"sha256", "sha256"}); !errors.Is(err, impl.ErrDuplicateAlgorithm) {
		t.Fatalf("SetAlgorithmSet with a repeated algorithm = %v, want ErrDuplicateAlgorithm", err)
	}
	if _, err := module.SetAlgorithmSet("set-a", []string{"a", "b", "c", "d"}); !errors.Is(err, impl.ErrAlgorithmLimit) {
		t.Fatalf("SetAlgorithmSet above the algorithm bound = %v, want ErrAlgorithmLimit", err)
	}
	if view, ok := module.AlgorithmSet(); ok || view.Name != "" {
		t.Fatalf("AlgorithmSet() = %+v/%v, want the rejected sets to leave none", view, ok)
	}
	if got := module.State(); got.State != impl.StateIdle {
		t.Fatalf("State() = %+v, want the idle state", got)
	}
	if got := module.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := module.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRuns(t *testing.T) {
	module := newFIPSModule(t)
	if _, err := module.RunSelfTest(); !errors.Is(err, impl.ErrNoAlgorithmSet) {
		t.Fatalf("RunSelfTest without an algorithm set = %v, want ErrNoAlgorithmSet", err)
	}
	if _, err := module.VerifyIntegrity(); !errors.Is(err, impl.ErrNoAlgorithmSet) {
		t.Fatalf("VerifyIntegrity without an algorithm set = %v, want ErrNoAlgorithmSet", err)
	}
	if _, err := module.Serve("sha256"); !errors.Is(err, impl.ErrState) {
		t.Fatalf("Serve without an algorithm set = %v, want ErrState", err)
	}
	setAlgorithms(t, module, "set-a", []string{"sha256"})
	if _, err := module.RunSelfTest(); !errors.Is(err, impl.ErrState) {
		t.Fatalf("RunSelfTest without vectors = %v, want ErrState", err)
	}
	if _, err := module.RunKAT("v1"); !errors.Is(err, impl.ErrUnknownVector) {
		t.Fatalf("RunKAT with an unknown vector = %v, want ErrUnknownVector", err)
	}
	if _, err := module.SealEvidence("audit"); !errors.Is(err, impl.ErrState) {
		t.Fatalf("SealEvidence on an untested module = %v, want ErrState", err)
	}
	if _, err := module.ClearError("note"); !errors.Is(err, impl.ErrState) {
		t.Fatalf("ClearError outside the error state = %v, want ErrState", err)
	}
	addVector(t, module, "v1", "sha256", "abc", "abc")
	runSelfTest(t, module)
	if _, err := module.Serve("hmac"); !errors.Is(err, impl.ErrUnknownAlgorithm) {
		t.Fatalf("Serve for an algorithm outside the set = %v, want ErrUnknownAlgorithm", err)
	}
	if _, err := module.RunKAT("v9"); !errors.Is(err, impl.ErrUnknownVector) {
		t.Fatalf("RunKAT with an unknown vector = %v, want ErrUnknownVector", err)
	}
	if got := module.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVectorAndAlgorithmQuota(t *testing.T) {
	cfg := impl.Config{
		KATVectors:    2,
		MaxAlgorithms: 2,
		MaxScan:       2,
	}
	module := impl.NewFIPSSelfTestModule(cfg)
	setAlgorithms(t, module, "set-a", []string{"sha256", "hmac"})
	addVector(t, module, "v1", "sha256", "a", "a")
	addVector(t, module, "v2", "hmac", "b", "b")
	if _, err := module.AddKATVector("v3", "sha256", "c", "c"); !errors.Is(err, impl.ErrVectorLimit) {
		t.Fatalf("AddKATVector past the vector budget = %v, want ErrVectorLimit", err)
	}
	if _, err := module.SetAlgorithmSet("set-b", []string{"sha256", "hmac", "aes"}); !errors.Is(err, impl.ErrAlgorithmLimit) {
		t.Fatalf("SetAlgorithmSet past the algorithm bound = %v, want ErrAlgorithmLimit", err)
	}
	if err := module.RemoveKATVector("v1"); err != nil {
		t.Fatalf("RemoveKATVector: %v", err)
	}
	addVector(t, module, "v3", "sha256", "c", "c")
	if got := module.KATVectorCount(); got != 2 {
		t.Fatalf("KATVectorCount() = %d, want 2", got)
	}
	wantFIPSNames(t, "KATVectors()", module.KATVectors(), []string{"v2", "v3"})
	if got := module.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvidenceBudgetAndSweepScan(t *testing.T) {
	module := newFIPSModule(t)
	setAlgorithms(t, module, "set-a", []string{"sha256"})
	for _, id := range []string{"v1", "v2", "v3"} {
		addVector(t, module, id, "sha256", "x", "x")
	}
	runSelfTest(t, module)
	sealed, err := module.SealEvidence("audit-1")
	if err != nil {
		t.Fatalf("SealEvidence: %v", err)
	}
	if sealed.Evidence != 4 {
		t.Fatalf("SealEvidence = %+v, want the fourth record", sealed)
	}
	if _, err := module.SealEvidence("audit-2"); !errors.Is(err, impl.ErrEvidenceLimit) {
		t.Fatalf("SealEvidence past the record budget = %v, want ErrEvidenceLimit", err)
	}
	swept, err := module.SweepEvidence(3)
	if err != nil {
		t.Fatalf("SweepEvidence(3): %v", err)
	}
	if swept.Swept != 1 || swept.Remaining != 3 {
		t.Fatalf("SweepEvidence(3) = %+v, want one record dropped", swept)
	}
	if swept.Scanned < 1 || swept.Scanned > testFIPSConfig().MaxScan {
		t.Fatalf("SweepEvidence scanned %d records, want between 1 and %d", swept.Scanned, testFIPSConfig().MaxScan)
	}
	if got := module.EvidenceCount(); got != 3 {
		t.Fatalf("EvidenceCount() = %d, want 3", got)
	}
	if _, err := module.SealEvidence("audit-2"); err != nil {
		t.Fatalf("SealEvidence after the sweep: %v", err)
	}
	if got := module.EvidenceCount(); got != 4 {
		t.Fatalf("EvidenceCount() = %d, want the freed slot reused", got)
	}
	stats := module.Stats()
	if stats.Seals != 2 || stats.Sweeps != 1 || stats.Rejected != 1 || stats.Evidence != 4 {
		t.Fatalf("Stats() = %+v, want two seals, one sweep and one rejection", stats)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsState(t *testing.T) {
	source := newFIPSModule(t)
	setAlgorithms(t, source, "set-a", []string{"sha256", "hmac"})
	addVector(t, source, "v1", "sha256", "abc", "abc")
	addVector(t, source, "v2", "hmac", "def", "def")
	runSelfTest(t, source)
	if _, err := source.SealEvidence("audit-1"); err != nil {
		t.Fatalf("SealEvidence: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewFIPSSelfTestModule(impl.Config{
		KATVectors:    1,
		MaxAlgorithms: 1,
		MaxScan:       1,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testFIPSConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != source.Generation()+1 {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation()+1)
	}
	if view, ok := fresh.AlgorithmSet(); !ok || view.Name != "set-a" || view.Version != 1 || view.Algorithms != 2 {
		t.Fatalf("AlgorithmSet() after restore = %+v/%v, want the snapshot set", view, ok)
	}
	wantFIPSNames(t, "KATVectors()", fresh.KATVectors(), []string{"v1", "v2"})
	if got := fresh.EvidenceCount(); got != 3 {
		t.Fatalf("EvidenceCount() after restore = %d, want 3", got)
	}
	if got := fresh.State(); got.State != impl.StateReady || got.Version != 1 || got.Evidence != 3 {
		t.Fatalf("State() after restore = %+v, want the ready state", got)
	}
	if _, err := fresh.Serve("hmac"); err != nil {
		t.Fatalf("Serve after restore: %v", err)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-selftest-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.EvidenceCount(); got != 3 {
			t.Fatalf("EvidenceCount() after rejected payload %d = %d, want 3", i, got)
		}
		if got := fresh.State(); got.State != impl.StateReady {
			t.Fatalf("State() after rejected payload %d = %+v, want it unchanged", i, got)
		}
		if got := fresh.KATVectorCount(); got != 2 {
			t.Fatalf("KATVectorCount() after rejected payload %d = %d, want 2", i, got)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoredModuleContinuesLifecycle(t *testing.T) {
	source := newFIPSModule(t)
	setAlgorithms(t, source, "set-a", []string{"sha256", "hmac"})
	addVector(t, source, "v1", "sha256", "abc", "abc")
	addVector(t, source, "v2", "hmac", "def", "def")
	runSelfTest(t, source)
	if _, err := source.SealEvidence("audit-1"); err != nil {
		t.Fatalf("SealEvidence: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newFIPSModule(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	swept, err := fresh.SweepEvidence(1)
	if err != nil {
		t.Fatalf("SweepEvidence(1): %v", err)
	}
	if swept.Swept != 2 || swept.Remaining != 1 {
		t.Fatalf("SweepEvidence(1) = %+v, want two records dropped", swept)
	}
	if err := fresh.RemoveKATVector("v2"); err != nil {
		t.Fatalf("RemoveKATVector: %v", err)
	}
	addVector(t, fresh, "v3", "sha256", "ghi", "ghi")
	report := runSelfTest(t, fresh)
	if report.Vectors != 2 || report.Passed != 2 || report.State != impl.StateReady {
		t.Fatalf("RunSelfTest = %+v, want two passing vectors", report)
	}
	if got := fresh.EvidenceCount(); got != 3 {
		t.Fatalf("EvidenceCount() = %d, want three records after the run", got)
	}
	if _, err := fresh.Serve("sha256"); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelKATRunsOnDistinctVectors(t *testing.T) {
	module := newFIPSModule(t)
	setAlgorithms(t, module, "set-a", []string{"sha256", "hmac", "aes"})
	vectors := []struct {
		id        string
		algorithm string
	}{
		{"v1", "sha256"},
		{"v2", "hmac"},
		{"v3", "aes"},
		{"v4", "sha256"},
	}
	for _, vector := range vectors {
		addVector(t, module, vector.id, vector.algorithm, "value", "value")
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(vectors))
	for _, vector := range vectors {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := module.RunKAT(id); err != nil {
				failures <- err
			}
		}(vector.id)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("RunKAT: %v", err)
	}
	stats := module.Stats()
	if stats.KATRuns != 4 || stats.Rejected != 0 || stats.Runs != 0 || stats.Vectors != 4 {
		t.Fatalf("Stats() = %+v, want four parallel checks without a self-test run", stats)
	}
	if got := module.State(); got.State != impl.StateUntested {
		t.Fatalf("State() = %+v, want the diagnostic checks to leave the module untested", got)
	}
	for _, vector := range vectors {
		result, err := module.RunKAT(vector.id)
		if err != nil {
			t.Fatalf("RunKAT(%s): %v", vector.id, err)
		}
		if !result.Passed || result.Version != 1 {
			t.Fatalf("RunKAT(%s) = %+v, want a passing check on version 1", vector.id, result)
		}
	}
	if got := module.Stats().KATRuns; got != 8 {
		t.Fatalf("Stats().KATRuns = %d, want 8", got)
	}
	if err := module.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

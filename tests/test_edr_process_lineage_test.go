package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-edr-process-lineage"
)

func testLineageConfig() impl.Config {
	return impl.Config{
		MaxProcesses: 8,
		MaxLineage:   16,
		MaxRules:     4,
		MaxAlerts:    8,
		MaxScan:      32,
	}
}

func testPowerShellRule() impl.RuleSpec {
	return impl.RuleSpec{Name: "cmd-to-powershell", Image: "powershell.exe", ParentImage: "cmd.exe"}
}

func testRundllRule() impl.RuleSpec {
	return impl.RuleSpec{Name: "office-to-rundll32", Image: "rundll32.exe", ParentImage: "winword.exe"}
}

func newTracker(t *testing.T) *impl.EDRProcessLineage {
	t.Helper()
	return impl.NewEDRProcessLineage(testLineageConfig())
}

func addRule(t *testing.T, tracker *impl.EDRProcessLineage, spec impl.RuleSpec) impl.RuleView {
	t.Helper()
	view, err := tracker.AddRule(spec)
	if err != nil {
		t.Fatalf("AddRule(%s): %v", spec.Name, err)
	}
	return view
}

func startProcess(t *testing.T, tracker *impl.EDRProcessLineage, spec impl.ProcessSpec) impl.StartReceipt {
	t.Helper()
	receipt, err := tracker.StartProcess(spec)
	if err != nil {
		t.Fatalf("StartProcess(%d): %v", spec.PID, err)
	}
	checkLineageScanned(t, receipt.Scanned, tracker.Config().MaxScan)
	return receipt
}

func exitProcess(t *testing.T, tracker *impl.EDRProcessLineage, pid int32) impl.ExitReport {
	t.Helper()
	report, err := tracker.ProcessExit(pid)
	if err != nil {
		t.Fatalf("ProcessExit(%d): %v", pid, err)
	}
	return report
}

func lineageOf(t *testing.T, tracker *impl.EDRProcessLineage, pid int32) impl.LineageView {
	t.Helper()
	view, err := tracker.Lineage(pid)
	if err != nil {
		t.Fatalf("Lineage(%d): %v", pid, err)
	}
	return view
}

func acknowledgeProcess(t *testing.T, tracker *impl.EDRProcessLineage, pid int32) impl.AckReceipt {
	t.Helper()
	receipt, err := tracker.Acknowledge(pid)
	if err != nil {
		t.Fatalf("Acknowledge(%d): %v", pid, err)
	}
	return receipt
}

func reclaimLineage(t *testing.T, tracker *impl.EDRProcessLineage) impl.ReconcileReport {
	t.Helper()
	report, err := tracker.Reclaim()
	if err != nil {
		t.Fatalf("Reclaim: %v", err)
	}
	checkLineageScanned(t, report.Scanned, tracker.Config().MaxScan)
	return report
}

func checkLineageScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantPIDs(t *testing.T, what string, got, want []int32) {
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

func TestNewTrackerReportsEmptyState(t *testing.T) {
	tracker := impl.NewEDRProcessLineage(testLineageConfig())
	if got := tracker.Config(); got != testLineageConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testLineageConfig())
	}
	if got := tracker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := tracker.Processes(); len(got) != 0 {
		t.Fatalf("Processes() = %v, want none", got)
	}
	if view, ok := tracker.Process(100); ok || view.PID != 0 {
		t.Fatalf("Process(100) = %+v/%v, want an unknown process", view, ok)
	}
	if got := tracker.Children(100); len(got) != 0 {
		t.Fatalf("Children(100) = %v, want none", got)
	}
	if got := tracker.Rules(); len(got) != 0 {
		t.Fatalf("Rules() = %v, want none", got)
	}
	if view, ok := tracker.Rule("cmd-to-powershell"); ok || view.Name != "" {
		t.Fatalf("Rule(cmd-to-powershell) = %+v/%v, want no rule", view, ok)
	}
	if got := tracker.Alerts(); len(got) != 0 {
		t.Fatalf("Alerts() = %+v, want none", got)
	}
	if got := tracker.AlertsFor(100); len(got) != 0 {
		t.Fatalf("AlertsFor(100) = %+v, want none", got)
	}
	if _, err := tracker.Lineage(100); !errors.Is(err, impl.ErrUnknownProcess) {
		t.Fatalf("Lineage(100) = %v, want ErrUnknownProcess", err)
	}
	if got := tracker.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := tracker.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := tracker.LastStart(); got != (impl.StartReceipt{}) {
		t.Fatalf("LastStart() = %+v, want zero", got)
	}
	if got := tracker.LastExit(); got != (impl.ExitReport{}) {
		t.Fatalf("LastExit() = %+v, want zero", got)
	}
	if got := tracker.LastReconcile(); got != (impl.ReconcileReport{}) {
		t.Fatalf("LastReconcile() = %+v, want zero", got)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate() on an empty tracker: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	tracker := newTracker(t)
	addRule(t, tracker, testPowerShellRule())
	startProcess(t, tracker, impl.ProcessSpec{PID: 10, Image: "cmd.exe", Command: "cmd /c whoami"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 20, Parent: 10, Image: "powershell.exe", Command: "-enc x"})
	tight := testLineageConfig()
	tight.MaxProcesses = 1
	if err := tracker.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the process count = %v, want ErrConfig", err)
	}
	if got := tracker.Config(); got != testLineageConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxProcesses: 10,
		MaxLineage:   20,
		MaxRules:     6,
		MaxAlerts:    10,
		MaxScan:      40,
	}
	if err := tracker.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := tracker.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := addRule(t, tracker, testRundllRule())
	if view != (impl.RuleView{Name: "office-to-rundll32", Image: "rundll32.exe", ParentImage: "winword.exe", Revision: 4}) {
		t.Fatalf("AddRule(office-to-rundll32) = %+v, want the fourth revision", view)
	}
	if err := tracker.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := tracker.Configure(impl.Config{
		MaxProcesses: 10,
		MaxLineage:   20,
		MaxRules:     6,
		MaxAlerts:    -1,
		MaxScan:      40,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative alert bound = %v, want ErrConfig", err)
	}
	if got := tracker.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := tracker.Stats()
	if stats.RuleAdds != 2 || stats.Started != 2 || stats.Processes != 2 || stats.Rules != 2 ||
		stats.Rejected != 3 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two rules and two processes with three rejections", stats)
	}
	if got := tracker.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
}

func TestAddRuleIndexesRules(t *testing.T) {
	tracker := newTracker(t)
	if view := addRule(t, tracker, testPowerShellRule()); view != (impl.RuleView{
		Name: "cmd-to-powershell", Image: "powershell.exe", ParentImage: "cmd.exe", Revision: 1,
	}) {
		t.Fatalf("AddRule = %+v, want the first rule at revision 1", view)
	}
	addRule(t, tracker, testRundllRule())
	if got := tracker.Rules(); !slices.Equal(got, []string{"cmd-to-powershell", "office-to-rundll32"}) {
		t.Fatalf("Rules() = %v, want both rule names in order", got)
	}
	if view, ok := tracker.Rule("cmd-to-powershell"); !ok || view != (impl.RuleView{
		Name: "cmd-to-powershell", Image: "powershell.exe", ParentImage: "cmd.exe", Revision: 1,
	}) {
		t.Fatalf("Rule(cmd-to-powershell) = %+v/%v, want the first rule", view, ok)
	}
	if _, err := tracker.AddRule(testPowerShellRule()); !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("repeated AddRule = %v, want ErrDuplicateRule", err)
	}
	if _, err := tracker.AddRule(impl.RuleSpec{Name: "", Image: "powershell.exe"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddRule with an empty name = %v, want ErrArgument", err)
	}
	if _, err := tracker.AddRule(impl.RuleSpec{Name: "empty-image", Image: ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddRule with an empty image = %v, want ErrArgument", err)
	}
	small := impl.NewEDRProcessLineage(impl.Config{
		MaxProcesses: 4,
		MaxLineage:   8,
		MaxRules:     1,
		MaxAlerts:    4,
		MaxScan:      16,
	})
	addRule(t, small, testPowerShellRule())
	if _, err := small.AddRule(testRundllRule()); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("AddRule past the rule capacity = %v, want ErrRuleLimit", err)
	}
	stats := tracker.Stats()
	if stats.RuleAdds != 2 || stats.Rejected != 3 || stats.Rules != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two rules and three rejections", stats)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStartProcessBuildsAncestry(t *testing.T) {
	tracker := newTracker(t)
	addRule(t, tracker, testPowerShellRule())
	root := startProcess(t, tracker, impl.ProcessSpec{PID: 10, Image: "cmd.exe", Command: "cmd /c whoami"})
	root.Scanned = 0
	if root != (impl.StartReceipt{PID: 10, Image: "cmd.exe", Generation: 1, Depth: 1, Revision: 2}) {
		t.Fatalf("StartProcess(10) = %+v, want a root at revision 2", root)
	}
	child := startProcess(t, tracker, impl.ProcessSpec{PID: 20, Parent: 10, Image: "powershell.exe", Command: "-enc x"})
	child.Scanned = 0
	if child != (impl.StartReceipt{PID: 20, Parent: 10, Image: "powershell.exe", Generation: 1, Depth: 2, Alerts: 1, Revision: 3}) {
		t.Fatalf("StartProcess(20) = %+v, want one alert at depth 2", child)
	}
	if view, ok := tracker.Process(10); !ok || view != (impl.ProcessView{
		PID: 10, Image: "cmd.exe", Command: "cmd /c whoami", Generation: 1, Depth: 1, Alive: true, Revision: 2,
	}) {
		t.Fatalf("Process(10) = %+v/%v, want the root process", view, ok)
	}
	lineage := lineageOf(t, tracker, 20)
	if lineage.PID != 20 || lineage.Image != "powershell.exe" || lineage.Parent != 10 ||
		lineage.ParentImage != "cmd.exe" || lineage.Depth != 2 || lineage.Generation != 1 ||
		lineage.Alerts != 1 || lineage.Revision != 3 {
		t.Fatalf("Lineage(20) = %+v, want the captured parent", lineage)
	}
	if !slices.Equal(lineage.Chain, []int32{10, 20}) {
		t.Fatalf("Lineage(20).Chain = %v, want the root to child chain", lineage.Chain)
	}
	if got := tracker.Alerts(); !slices.Equal(got, []impl.AlertView{{
		PID: 20, Rule: "cmd-to-powershell", Image: "powershell.exe", ParentImage: "cmd.exe", Depth: 2, Generation: 1,
	}}) {
		t.Fatalf("Alerts() = %+v, want the parent-child alert", got)
	}
	if got := tracker.Summary(); got != (impl.Summary{Processes: 2, Alive: 2, Lineage: 2, Rules: 1, Alerts: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two alive processes", got)
	}
	stats := tracker.Stats()
	if stats.Started != 2 || stats.Alerted != 1 || stats.Processes != 2 || stats.Alive != 2 ||
		stats.Lineage != 2 || stats.Rules != 1 || stats.Alerts != 1 || stats.Scanned != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two starts and one alert", stats)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStartProcessTracksDepthAndChildren(t *testing.T) {
	tracker := newTracker(t)
	startProcess(t, tracker, impl.ProcessSpec{PID: 1, Image: "init", Command: "/sbin/init"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 2, Parent: 1, Image: "bash", Command: "-l"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 3, Parent: 2, Image: "curl", Command: "http://x"})
	deep := startProcess(t, tracker, impl.ProcessSpec{PID: 4, Parent: 3, Image: "sh", Command: "-c id"})
	deep.Scanned = 0
	if deep != (impl.StartReceipt{PID: 4, Parent: 3, Image: "sh", Generation: 1, Depth: 4, Revision: 4}) {
		t.Fatalf("StartProcess(4) = %+v, want depth 4 at revision 4", deep)
	}
	lineage := lineageOf(t, tracker, 4)
	if lineage.ParentImage != "curl" || lineage.Depth != 4 || !slices.Equal(lineage.Chain, []int32{1, 2, 3, 4}) {
		t.Fatalf("Lineage(4) = %+v, want a four level chain", lineage)
	}
	wantPIDs(t, "Children(1)", tracker.Children(1), []int32{2})
	wantPIDs(t, "Children(2)", tracker.Children(2), []int32{3})
	wantPIDs(t, "Children(4)", tracker.Children(4), nil)
	wantPIDs(t, "Processes()", tracker.Processes(), []int32{1, 2, 3, 4})
	if got := tracker.Summary(); got != (impl.Summary{Processes: 4, Alive: 4, Lineage: 4, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want four live processes", got)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestProcessExitClosesGeneration(t *testing.T) {
	tracker := newTracker(t)
	startProcess(t, tracker, impl.ProcessSpec{PID: 10, Image: "cmd.exe", Command: "cmd /c whoami"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 20, Parent: 10, Image: "certutil.exe", Command: "-urlcache"})
	report := exitProcess(t, tracker, 20)
	if report != (impl.ExitReport{PID: 20, Generation: 1, Lineage: 2, Revision: 3}) {
		t.Fatalf("ProcessExit(20) = %+v, want the second generation closed at revision 3", report)
	}
	if view, ok := tracker.Process(20); !ok || view != (impl.ProcessView{
		PID: 20, Parent: 10, Image: "certutil.exe", Command: "-urlcache",
		Generation: 1, Depth: 2, Alive: false, Revision: 3,
	}) {
		t.Fatalf("Process(20) = %+v/%v, want the exited process retained", view, ok)
	}
	wantPIDs(t, "Processes()", tracker.Processes(), []int32{10, 20})
	if _, err := tracker.Lineage(20); !errors.Is(err, impl.ErrProcessExited) {
		t.Fatalf("Lineage(20) = %v, want ErrProcessExited", err)
	}
	if got := tracker.Summary(); got != (impl.Summary{Processes: 2, Alive: 1, Lineage: 2, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one live process and two lineage nodes", got)
	}
	stats := tracker.Stats()
	if stats.Started != 2 || stats.Exited != 1 || stats.Alive != 1 || stats.Lineage != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one exit", stats)
	}
	if got := tracker.LastExit(); got.PID != 20 || got.Generation != 1 {
		t.Fatalf("LastExit() = %+v, want the closed generation", got)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAcknowledgeClearsAlerts(t *testing.T) {
	tracker := newTracker(t)
	addRule(t, tracker, testPowerShellRule())
	startProcess(t, tracker, impl.ProcessSpec{PID: 10, Image: "cmd.exe", Command: "cmd /c whoami"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 20, Parent: 10, Image: "powershell.exe", Command: "-enc a"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 30, Parent: 10, Image: "powershell.exe", Command: "-enc b"})
	if got := len(tracker.Alerts()); got != 2 {
		t.Fatalf("len(Alerts()) = %d, want two alerts", got)
	}
	receipt := acknowledgeProcess(t, tracker, 20)
	if receipt != (impl.AckReceipt{PID: 20, Alerts: 1, Revision: 5}) {
		t.Fatalf("Acknowledge(20) = %+v, want one cleared alert at revision 5", receipt)
	}
	if got := tracker.AlertsFor(20); len(got) != 0 {
		t.Fatalf("AlertsFor(20) = %+v, want none after the acknowledgement", got)
	}
	if got := tracker.Alerts(); !slices.Equal(got, []impl.AlertView{{
		PID: 30, Rule: "cmd-to-powershell", Image: "powershell.exe", ParentImage: "cmd.exe", Depth: 2, Generation: 1,
	}}) {
		t.Fatalf("Alerts() = %+v, want the other process retained", got)
	}
	again := acknowledgeProcess(t, tracker, 20)
	if again != (impl.AckReceipt{PID: 20, Revision: 6}) {
		t.Fatalf("repeated Acknowledge(20) = %+v, want an empty receipt", again)
	}
	if got := tracker.Summary(); got != (impl.Summary{Processes: 3, Alive: 3, Lineage: 3, Rules: 1, Alerts: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one alert left", got)
	}
	if got := tracker.Stats().Acks; got != 2 {
		t.Fatalf("Stats().Acks = %d, want two acknowledgements", got)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedStarts(t *testing.T) {
	tracker := newTracker(t)
	if _, err := tracker.StartProcess(impl.ProcessSpec{PID: 0, Image: "cmd.exe"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StartProcess with a zero process number = %v, want ErrArgument", err)
	}
	if _, err := tracker.StartProcess(impl.ProcessSpec{PID: -1, Image: "cmd.exe"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StartProcess with a negative process number = %v, want ErrArgument", err)
	}
	if _, err := tracker.StartProcess(impl.ProcessSpec{PID: 5, Image: ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("StartProcess with an empty image = %v, want ErrArgument", err)
	}
	if _, err := tracker.StartProcess(impl.ProcessSpec{PID: 5, Parent: 99, Image: "cmd.exe"}); !errors.Is(err, impl.ErrUnknownParent) {
		t.Fatalf("StartProcess under an unknown parent = %v, want ErrUnknownParent", err)
	}
	startProcess(t, tracker, impl.ProcessSpec{PID: 10, Image: "cmd.exe"})
	if _, err := tracker.StartProcess(impl.ProcessSpec{PID: 10, Image: "cmd.exe"}); !errors.Is(err, impl.ErrDuplicateProcess) {
		t.Fatalf("repeated StartProcess for a live process = %v, want ErrDuplicateProcess", err)
	}
	startProcess(t, tracker, impl.ProcessSpec{PID: 20, Parent: 10, Image: "cmd.exe"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 30, Parent: 20, Image: "cmd.exe"})
	if _, err := tracker.StartProcess(impl.ProcessSpec{PID: 40, Parent: 99, Image: "cmd.exe"}); !errors.Is(err, impl.ErrUnknownParent) {
		t.Fatalf("StartProcess under a missing parent = %v, want ErrUnknownParent", err)
	}
	stats := tracker.Stats()
	if stats.Rejected != 6 || stats.Started != 3 || stats.Processes != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three starts and six rejections", stats)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRulesAcksAndExits(t *testing.T) {
	tracker := newTracker(t)
	if _, err := tracker.AddRule(impl.RuleSpec{Name: "", Image: "powershell.exe"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddRule with an empty name = %v, want ErrArgument", err)
	}
	if _, err := tracker.AddRule(impl.RuleSpec{Name: "empty-image", Image: ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddRule with an empty image = %v, want ErrArgument", err)
	}
	addRule(t, tracker, testPowerShellRule())
	if _, err := tracker.AddRule(testPowerShellRule()); !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("repeated AddRule = %v, want ErrDuplicateRule", err)
	}
	if _, err := tracker.Acknowledge(99); !errors.Is(err, impl.ErrUnknownProcess) {
		t.Fatalf("Acknowledge for an unknown process = %v, want ErrUnknownProcess", err)
	}
	if _, err := tracker.ProcessExit(99); !errors.Is(err, impl.ErrUnknownProcess) {
		t.Fatalf("ProcessExit for an unknown process = %v, want ErrUnknownProcess", err)
	}
	startProcess(t, tracker, impl.ProcessSpec{PID: 10, Image: "cmd.exe"})
	exitProcess(t, tracker, 10)
	if _, err := tracker.ProcessExit(10); !errors.Is(err, impl.ErrProcessExited) {
		t.Fatalf("repeated ProcessExit = %v, want ErrProcessExited", err)
	}
	if _, err := tracker.Acknowledge(10); !errors.Is(err, impl.ErrProcessExited) {
		t.Fatalf("Acknowledge for an exited process = %v, want ErrProcessExited", err)
	}
	stats := tracker.Stats()
	if stats.Rejected != 7 || stats.RuleAdds != 1 || stats.Started != 1 || stats.Exited != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want seven rejections and one closed generation", stats)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectLineageAndReconcile(t *testing.T) {
	tracker := newTracker(t)
	if _, err := tracker.Lineage(99); !errors.Is(err, impl.ErrUnknownProcess) {
		t.Fatalf("Lineage for an unknown process = %v, want ErrUnknownProcess", err)
	}
	startProcess(t, tracker, impl.ProcessSpec{PID: 10, Image: "cmd.exe"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 20, Parent: 10, Image: "certutil.exe"})
	exitProcess(t, tracker, 20)
	if _, err := tracker.Lineage(20); !errors.Is(err, impl.ErrProcessExited) {
		t.Fatalf("Lineage for an exited process = %v, want ErrProcessExited", err)
	}
	report, err := tracker.Reconcile()
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	checkLineageScanned(t, report.Scanned, tracker.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.ReconcileReport{Revision: 3}) {
		t.Fatalf("Reconcile() = %+v, want a clean pass at revision 3", report)
	}
	if got := tracker.LastReconcile(); got.Revision != 3 || got.Orphans != 0 {
		t.Fatalf("LastReconcile() = %+v, want the clean pass", got)
	}
	if got := tracker.Stats().Reconciles; got != 1 {
		t.Fatalf("Stats().Reconciles = %d, want 1", got)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestProcessRuleAndAlertQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxProcesses: 3,
		MaxLineage:   8,
		MaxRules:     2,
		MaxAlerts:    1,
		MaxScan:      16,
	}
	tracker := impl.NewEDRProcessLineage(cfg)
	addRule(t, tracker, testPowerShellRule())
	addRule(t, tracker, testRundllRule())
	if _, err := tracker.AddRule(impl.RuleSpec{Name: "third", Image: "certutil.exe"}); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("AddRule past the rule capacity = %v, want ErrRuleLimit", err)
	}
	startProcess(t, tracker, impl.ProcessSpec{PID: 1, Image: "cmd.exe"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 2, Parent: 1, Image: "powershell.exe"})
	if _, err := tracker.StartProcess(impl.ProcessSpec{PID: 3, Parent: 1, Image: "powershell.exe"}); !errors.Is(err, impl.ErrAlertLimit) {
		t.Fatalf("StartProcess past the alert capacity = %v, want ErrAlertLimit", err)
	}
	startProcess(t, tracker, impl.ProcessSpec{PID: 4, Image: "cmd.exe"})
	if _, err := tracker.StartProcess(impl.ProcessSpec{PID: 5, Image: "cmd.exe"}); !errors.Is(err, impl.ErrProcessLimit) {
		t.Fatalf("StartProcess past the process capacity = %v, want ErrProcessLimit", err)
	}
	tight := cfg
	tight.MaxProcesses = 2
	if err := tracker.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the process count = %v, want ErrConfig", err)
	}
	wide := cfg
	wide.MaxProcesses = 4
	wide.MaxRules = 3
	if err := tracker.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	addRule(t, tracker, impl.RuleSpec{Name: "third", Image: "certutil.exe"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 5, Image: "cmd.exe"})
	stats := tracker.Stats()
	if stats.Rejected != 4 || stats.RuleAdds != 3 || stats.Started != 4 || stats.Processes != 4 ||
		stats.Alive != 4 || stats.Lineage != 4 || stats.Rules != 3 || stats.Alerts != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want four processes and four rejections", stats)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReclaimAndScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxProcesses: 6,
		MaxLineage:   12,
		MaxRules:     4,
		MaxAlerts:    4,
		MaxScan:      4,
	}
	tracker := impl.NewEDRProcessLineage(cfg)
	addRule(t, tracker, testPowerShellRule())
	startProcess(t, tracker, impl.ProcessSpec{PID: 1, Image: "cmd.exe"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 2, Parent: 1, Image: "powershell.exe"})
	startProcess(t, tracker, impl.ProcessSpec{PID: 3, Image: "cmd.exe"})
	report := reclaimLineage(t, tracker)
	report.Scanned = 0
	if report != (impl.ReconcileReport{Revision: 4}) {
		t.Fatalf("Reclaim() = %+v, want a clean pass with nothing dead", report)
	}
	reconcile, err := tracker.Reconcile()
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	checkLineageScanned(t, reconcile.Scanned, cfg.MaxScan)
	stats := tracker.Stats()
	if stats.Reclaimed != 0 || stats.Reconciles != 1 || stats.Scanned != 3 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one reconciliation over three live processes", stats)
	}
	if got := tracker.LastReconcile(); got.Scanned != 3 {
		t.Fatalf("LastReconcile() = %+v, want the reconciliation report", got)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLineage(t *testing.T) {
	source := newTracker(t)
	addRule(t, source, testPowerShellRule())
	startProcess(t, source, impl.ProcessSpec{PID: 10, Image: "cmd.exe", Command: "cmd /c whoami"})
	startProcess(t, source, impl.ProcessSpec{PID: 20, Parent: 10, Image: "powershell.exe", Command: "-enc x"})
	startProcess(t, source, impl.ProcessSpec{PID: 30, Image: "cmd.exe", Command: "/c ping"})
	exitProcess(t, source, 30)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewEDRProcessLineage(impl.Config{
		MaxProcesses: 12,
		MaxLineage:   24,
		MaxRules:     8,
		MaxAlerts:    12,
		MaxScan:      64,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testLineageConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testLineageConfig())
	}
	wantPIDs(t, "Processes() after restore", fresh.Processes(), []int32{10, 20, 30})
	if view, ok := fresh.Process(20); !ok || view != (impl.ProcessView{
		PID: 20, Parent: 10, Image: "powershell.exe", Command: "-enc x",
		Generation: 1, Depth: 2, Alerts: 1, Alive: true, Revision: 3,
	}) {
		t.Fatalf("Process(20) after restore = %+v/%v, want the alerted child", view, ok)
	}
	if view, ok := fresh.Process(30); !ok || view != (impl.ProcessView{
		PID: 30, Image: "cmd.exe", Command: "/c ping", Generation: 1, Depth: 1, Alive: false, Revision: 5,
	}) {
		t.Fatalf("Process(30) after restore = %+v/%v, want the exited process", view, ok)
	}
	lineage := lineageOf(t, fresh, 20)
	if lineage.PID != 20 || lineage.Image != "powershell.exe" || lineage.Parent != 10 ||
		lineage.ParentImage != "cmd.exe" || lineage.Depth != 2 || lineage.Generation != 1 ||
		lineage.Alerts != 1 || lineage.Revision != 3 || !slices.Equal(lineage.Chain, []int32{10, 20}) {
		t.Fatalf("Lineage(20) after restore = %+v, want the captured ancestry", lineage)
	}
	if got := fresh.Alerts(); !slices.Equal(got, []impl.AlertView{{
		PID: 20, Rule: "cmd-to-powershell", Image: "powershell.exe", ParentImage: "cmd.exe", Depth: 2, Generation: 1,
	}}) {
		t.Fatalf("Alerts() after restore = %+v, want the retained alert", got)
	}
	if got := fresh.Summary(); got != (impl.Summary{Processes: 3, Alive: 2, Lineage: 3, Rules: 1, Alerts: 1, Revision: 5}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	stats := fresh.Stats()
	if stats.Started != 3 || stats.Exited != 1 || stats.Alerted != 1 || stats.Restores != 1 ||
		stats.Processes != 3 || stats.Alive != 2 || stats.Lineage != 3 || stats.Rules != 1 ||
		stats.Alerts != 1 || stats.Scanned != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	next := startProcess(t, fresh, impl.ProcessSpec{PID: 40, Parent: 20, Image: "certutil.exe", Command: "-urlcache"})
	next.Scanned = 0
	if next != (impl.StartReceipt{PID: 40, Parent: 20, Image: "certutil.exe", Generation: 1, Depth: 3, Revision: 6}) {
		t.Fatalf("StartProcess(40) after restore = %+v, want depth 3", next)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointAfterExitKeepsLineage(t *testing.T) {
	source := newTracker(t)
	addRule(t, source, testPowerShellRule())
	startProcess(t, source, impl.ProcessSpec{PID: 10, Image: "cmd.exe", Command: "cmd /c whoami"})
	startProcess(t, source, impl.ProcessSpec{PID: 20, Parent: 10, Image: "powershell.exe", Command: "-enc x"})
	exitProcess(t, source, 20)
	first, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	middle := impl.NewEDRProcessLineage(testLineageConfig())
	if err := middle.Restore(first); err != nil {
		t.Fatalf("Restore into the middle tracker: %v", err)
	}
	startProcess(t, middle, impl.ProcessSpec{PID: 30, Image: "cmd.exe", Command: "/c hostname"})
	second, err := middle.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after the start: %v", err)
	}
	fresh := impl.NewEDRProcessLineage(testLineageConfig())
	if err := fresh.Restore(second); err != nil {
		t.Fatalf("Restore into the fresh tracker: %v", err)
	}
	wantPIDs(t, "Processes() after the second restore", fresh.Processes(), []int32{10, 20, 30})
	if view, ok := fresh.Process(20); !ok || view.Alive || view.Generation != 1 || view.Depth != 2 {
		t.Fatalf("Process(20) after the second restore = %+v/%v, want the closed generation", view, ok)
	}
	lineage := lineageOf(t, fresh, 10)
	if lineage.Depth != 1 || lineage.Parent != 0 || !slices.Equal(lineage.Chain, []int32{10}) {
		t.Fatalf("Lineage(10) after the second restore = %+v, want the root", lineage)
	}
	if got := fresh.Summary(); got != (impl.Summary{Processes: 3, Alive: 2, Lineage: 3, Rules: 1, Revision: 5}) {
		t.Fatalf("Summary() after the second restore = %+v, want three nodes", got)
	}
	if got := fresh.Stats().Restores; got != 2 {
		t.Fatalf("Stats().Restores = %d, want two restores", got)
	}
	next := startProcess(t, fresh, impl.ProcessSpec{PID: 40, Image: "cmd.exe", Command: "/c whoami"})
	next.Scanned = 0
	if next != (impl.StartReceipt{PID: 40, Image: "cmd.exe", Generation: 1, Depth: 1, Revision: 6}) {
		t.Fatalf("StartProcess(40) after the second restore = %+v, want a new root", next)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelStartsOnDistinctPIDs(t *testing.T) {
	tracker := newTracker(t)
	pids := []int32{1, 2, 3, 4, 5, 6}
	var wg sync.WaitGroup
	failures := make(chan error, len(pids))
	for _, pid := range pids {
		wg.Add(1)
		go func(pid int32) {
			defer wg.Done()
			if _, err := tracker.StartProcess(impl.ProcessSpec{PID: pid, Image: "worker.exe", Command: "--job"}); err != nil {
				failures <- err
			}
		}(pid)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("StartProcess: %v", err)
	}
	wantPIDs(t, "Processes()", tracker.Processes(), pids)
	for _, pid := range pids {
		view, ok := tracker.Process(pid)
		if !ok || !view.Alive || view.Depth != 1 || view.Parent != 0 || view.Generation != 1 {
			t.Fatalf("Process(%d) = %+v/%v, want an independent root", pid, view, ok)
		}
	}
	stats := tracker.Stats()
	if stats.Started != 6 || stats.Processes != 6 || stats.Alive != 6 || stats.Lineage != 6 ||
		stats.Rejected != 0 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want six parallel roots", stats)
	}
	if err := tracker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

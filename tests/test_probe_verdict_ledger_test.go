package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-probe-verdict-ledger"
)

func testProbeConfig() impl.Config {
	return impl.Config{
		MaxInstances:  6,
		WindowSize:    4,
		FailThreshold: 3,
		MaxSeals:      4,
		MaxScan:       16,
	}
}

func newProbeLedger(t *testing.T) *impl.ProbeVerdictLedger {
	t.Helper()
	return impl.NewProbeVerdictLedger(testProbeConfig())
}

func mustRegisterInstance(t *testing.T, ledger *impl.ProbeVerdictLedger, instance string) impl.InstanceView {
	t.Helper()
	view, err := ledger.RegisterInstance(instance)
	if err != nil {
		t.Fatalf("RegisterInstance(%s): %v", instance, err)
	}
	return view
}

func mustProbe(t *testing.T, ledger *impl.ProbeVerdictLedger, instance string, ok bool) impl.ProbeReceipt {
	t.Helper()
	receipt, err := ledger.RecordProbe(instance, ok)
	if err != nil {
		t.Fatalf("RecordProbe(%s, %v): %v", instance, ok, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewProbeVerdictLedger(testProbeConfig())
	if got := ledger.Config(); got != testProbeConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testProbeConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Instances(); len(got) != 0 {
		t.Fatalf("Instances() = %v, want none", got)
	}
	if view, ok := ledger.Instance("node-1"); ok || view.Instance != "" {
		t.Fatalf("Instance(node-1) = %+v/%v, want an unknown instance", view, ok)
	}
	if view, ok := ledger.Verdict("node-1"); ok || view.Instance != "" {
		t.Fatalf("Verdict(node-1) = %+v/%v, want an unknown instance", view, ok)
	}
	if got := ledger.Records("node-1"); len(got) != 0 {
		t.Fatalf("Records(node-1) = %+v, want none", got)
	}
	if got, ok := ledger.ConsecutiveFailures("node-1"); ok || got != 0 {
		t.Fatalf("ConsecutiveFailures(node-1) = %d/%v, want an unknown instance", got, ok)
	}
	if got, ok := ledger.Failures("node-1"); ok || got != 0 {
		t.Fatalf("Failures(node-1) = %d/%v, want an unknown instance", got, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero", got)
	}
	if got := ledger.LastProbe(); got != (impl.ProbeReceipt{}) {
		t.Fatalf("LastProbe() = %+v, want zero", got)
	}
	if got := ledger.LastVerdict(); got != (impl.VerdictReceipt{}) {
		t.Fatalf("LastVerdict() = %+v, want zero", got)
	}
	if got := ledger.LastTrim(); got != (impl.TrimReport{}) {
		t.Fatalf("LastTrim() = %+v, want zero", got)
	}
	if got := ledger.LastSeal(); got != (impl.WindowSeal{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if got := ledger.LastEject(); got != (impl.EjectReport{}) {
		t.Fatalf("LastEject() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newProbeLedger(t)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxInstances = 0 },
		func(c *impl.Config) { c.WindowSize = -1 },
		func(c *impl.Config) { c.FailThreshold = 0 },
		func(c *impl.Config) { c.MaxSeals = 0 },
		func(c *impl.Config) { c.MaxScan = 0 },
		func(c *impl.Config) { c.FailThreshold = c.WindowSize + 1 },
	} {
		bad := testProbeConfig()
		patch(&bad)
		if err := ledger.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := ledger.Config(); got != testProbeConfig() {
		t.Fatalf("Config() after rejected configure = %+v, want %+v", got, testProbeConfig())
	}
	if got := ledger.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderWindow(t *testing.T) {
	ledger := newProbeLedger(t)
	wide := impl.Config{
		MaxInstances:  8,
		WindowSize:    8,
		FailThreshold: 5,
		MaxSeals:      6,
		MaxScan:       32,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustRegisterInstance(t, ledger, "node-1")
	if view != (impl.InstanceView{Instance: "node-1", Verdict: "healthy", Revision: 1}) {
		t.Fatalf("RegisterInstance = %+v, want a healthy instance at revision 1", view)
	}
	for i := 0; i < 5; i++ {
		mustProbe(t, ledger, "node-1", true)
	}
	last := mustProbe(t, ledger, "node-1", false)
	last.Scanned = 0
	if last != (impl.ProbeReceipt{
		Instance: "node-1", Seq: 6, Consecutive: 1, Failures: 1, Verdict: "healthy", Revision: 7,
	}) {
		t.Fatalf("RecordProbe = %+v, want one failure at revision 7", last)
	}
	if got := ledger.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
}

func TestRecordProbesTrackWindow(t *testing.T) {
	ledger := newProbeLedger(t)
	mustRegisterInstance(t, ledger, "node-1")
	for i := 0; i < 3; i++ {
		mustProbe(t, ledger, "node-1", true)
	}
	mustProbe(t, ledger, "node-1", false)
	last := mustProbe(t, ledger, "node-1", false)
	last.Scanned = 0
	want := impl.ProbeReceipt{
		Instance: "node-1", Seq: 5, Consecutive: 2, Failures: 2, Verdict: "healthy", Revision: 6,
	}
	if last != want {
		t.Fatalf("RecordProbe = %+v, want %+v", last, want)
	}
	records := ledger.Records("node-1")
	if len(records) != 5 {
		t.Fatalf("Records() = %+v, want five retained records", records)
	}
	if !records[0].OK || !records[1].OK || !records[2].OK || records[3].OK || records[4].OK {
		t.Fatalf("Records() = %+v, want the recorded ok/fail sequence", records)
	}
	if records[4].Seq != 5 || records[4].Revision != 6 {
		t.Fatalf("newest record = %+v, want sequence 5 at revision 6", records[4])
	}
	if got, ok := ledger.ConsecutiveFailures("node-1"); !ok || got != 2 {
		t.Fatalf("ConsecutiveFailures() = %d/%v, want 2", got, ok)
	}
	if got, ok := ledger.Failures("node-1"); !ok || got != 2 {
		t.Fatalf("Failures() = %d/%v, want 2", got, ok)
	}
	if got, ok := ledger.Instance("node-1"); !ok || got != (impl.InstanceView{
		Instance: "node-1", Retained: 5, Failures: 2, Consecutive: 2, Verdict: "healthy", Revision: 6,
	}) {
		t.Fatalf("Instance() = %+v/%v, want five retained records", got, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Instances: 1, Healthy: 1, Retained: 5, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one healthy instance over five records", got)
	}
	if got := ledger.Stats().Probes; got != 5 {
		t.Fatalf("Stats().Probes = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvaluateFlipsAtThreshold(t *testing.T) {
	ledger := newProbeLedger(t)
	mustRegisterInstance(t, ledger, "node-1")
	for i := 0; i < 3; i++ {
		mustProbe(t, ledger, "node-1", false)
	}
	receipt, err := ledger.Evaluate("node-1")
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	checkScanned(t, receipt.Scanned, testProbeConfig().MaxScan)
	receipt.Scanned = 0
	want := impl.VerdictReceipt{
		Instance: "node-1", Verdict: "unhealthy", Consecutive: 3, Failures: 3, Retained: 3, Revision: 4,
	}
	if receipt != want {
		t.Fatalf("Evaluate = %+v, want %+v", receipt, want)
	}
	last := ledger.LastVerdict()
	last.Scanned = 0
	if last != want {
		t.Fatalf("LastVerdict() = %+v, want %+v", last, want)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want evaluation to leave it at 4", got)
	}
	if got := ledger.Stats().Verdicts; got != 1 {
		t.Fatalf("Stats().Verdicts = %d, want 1", got)
	}
	if got, ok := ledger.Instance("node-1"); !ok || got.Ejected || got.Verdict != "unhealthy" {
		t.Fatalf("Instance() = %+v/%v, want an unhealthy instance still in service", got, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTrimDropsOldestRecords(t *testing.T) {
	ledger := newProbeLedger(t)
	mustRegisterInstance(t, ledger, "node-1")
	pattern := []bool{true, false, true, false, true}
	for _, ok := range pattern {
		mustProbe(t, ledger, "node-1", ok)
	}
	report, err := ledger.Trim("node-1")
	if err != nil {
		t.Fatalf("Trim: %v", err)
	}
	checkScanned(t, report.Scanned, testProbeConfig().MaxScan)
	report.Scanned = 0
	want := impl.TrimReport{
		Instance: "node-1", Before: 5, After: 4, Dropped: 1, Consecutive: 0, Failures: 2, Revision: 7,
	}
	if report != want {
		t.Fatalf("Trim = %+v, want %+v", report, want)
	}
	if got := ledger.Records("node-1"); len(got) != 4 || got[0].Seq != 2 || got[3].Seq != 5 {
		t.Fatalf("Records() = %+v, want the oldest record dropped", got)
	}
	again, err := ledger.Trim("node-1")
	if err != nil {
		t.Fatalf("repeated Trim: %v", err)
	}
	checkScanned(t, again.Scanned, testProbeConfig().MaxScan)
	again.Scanned = 0
	if again != (impl.TrimReport{
		Instance: "node-1", Before: 4, After: 4, Dropped: 0, Consecutive: 0, Failures: 2, Revision: 7,
	}) {
		t.Fatalf("repeated Trim = %+v, want no change at revision 7", again)
	}
	if got := ledger.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if got := ledger.Stats().Trims; got != 2 {
		t.Fatalf("Stats().Trims = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealEjectAndResume(t *testing.T) {
	ledger := newProbeLedger(t)
	mustRegisterInstance(t, ledger, "node-1")
	for i := 0; i < 3; i++ {
		mustProbe(t, ledger, "node-1", false)
	}
	seal, err := ledger.Seal("node-1")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if seal != (impl.WindowSeal{
		Instance: "node-1", Token: 1, Consecutive: 3, Failures: 3, Retained: 3, Revision: 5,
	}) {
		t.Fatalf("Seal = %+v, want the three failures frozen at revision 5", seal)
	}
	report, err := ledger.Eject("node-1", seal.Token)
	if err != nil {
		t.Fatalf("Eject: %v", err)
	}
	if report != (impl.EjectReport{Instance: "node-1", Token: 1, Consecutive: 3, Retained: 3, Revision: 6}) {
		t.Fatalf("Eject = %+v, want the instance removed at revision 6", report)
	}
	if got, ok := ledger.Instance("node-1"); !ok || !got.Ejected || got.Verdict != "unhealthy" {
		t.Fatalf("Instance() = %+v/%v, want an ejected unhealthy instance", got, ok)
	}
	if _, err := ledger.RecordProbe("node-1", true); !errors.Is(err, impl.ErrAlreadyEjected) {
		t.Fatalf("RecordProbe on an ejected instance = %v, want ErrAlreadyEjected", err)
	}
	resumed, err := ledger.Resume("node-1")
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if resumed != (impl.ResumeReport{Instance: "node-1", Retained: 3, Revision: 7}) {
		t.Fatalf("Resume = %+v, want the instance back at revision 7", resumed)
	}
	after := mustProbe(t, ledger, "node-1", true)
	if after.Consecutive != 0 || after.Revision != 8 {
		t.Fatalf("RecordProbe after resume = %+v, want a fresh run at revision 8", after)
	}
	if got := ledger.Stats(); got.Ejects != 1 || got.Resumes != 1 || got.Probes != 4 {
		t.Fatalf("Stats() = %+v, want one ejection, one resume and four probes", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedProbes(t *testing.T) {
	ledger := newProbeLedger(t)
	if _, err := ledger.RegisterInstance(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterInstance with an empty identifier = %v, want ErrArgument", err)
	}
	mustRegisterInstance(t, ledger, "node-1")
	if _, err := ledger.RegisterInstance("node-1"); !errors.Is(err, impl.ErrDuplicateInstance) {
		t.Fatalf("repeated RegisterInstance = %v, want ErrDuplicateInstance", err)
	}
	if _, err := ledger.RecordProbe("ghost", true); !errors.Is(err, impl.ErrUnknownInstance) {
		t.Fatalf("RecordProbe for an unknown instance = %v, want ErrUnknownInstance", err)
	}
	if _, err := ledger.RecordProbe("", true); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RecordProbe with an empty identifier = %v, want ErrArgument", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want accepted writes only", got)
	}
	if got := ledger.Records("node-1"); len(got) != 0 {
		t.Fatalf("Records() = %+v, want no probe recorded", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownOperations(t *testing.T) {
	ledger := newProbeLedger(t)
	mustRegisterInstance(t, ledger, "node-1")
	if _, err := ledger.Trim("ghost"); !errors.Is(err, impl.ErrUnknownInstance) {
		t.Fatalf("Trim for an unknown instance = %v, want ErrUnknownInstance", err)
	}
	if _, err := ledger.Evaluate("ghost"); !errors.Is(err, impl.ErrUnknownInstance) {
		t.Fatalf("Evaluate for an unknown instance = %v, want ErrUnknownInstance", err)
	}
	if _, err := ledger.Seal("ghost"); !errors.Is(err, impl.ErrUnknownInstance) {
		t.Fatalf("Seal for an unknown instance = %v, want ErrUnknownInstance", err)
	}
	if _, err := ledger.Eject("node-1", 99); !errors.Is(err, impl.ErrUnknownSeal) {
		t.Fatalf("Eject with an unknown seal = %v, want ErrUnknownSeal", err)
	}
	if _, err := ledger.Resume("node-1"); !errors.Is(err, impl.ErrNotEjected) {
		t.Fatalf("Resume of an instance in service = %v, want ErrNotEjected", err)
	}
	if err := ledger.RetireInstance("ghost"); !errors.Is(err, impl.ErrUnknownInstance) {
		t.Fatalf("RetireInstance for an unknown instance = %v, want ErrUnknownInstance", err)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it alone", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectPrematureEject(t *testing.T) {
	ledger := newProbeLedger(t)
	mustRegisterInstance(t, ledger, "node-1")
	mustRegisterInstance(t, ledger, "node-2")
	mustProbe(t, ledger, "node-1", false)
	mustProbe(t, ledger, "node-1", false)
	firstSeal, err := ledger.Seal("node-1")
	if err != nil {
		t.Fatalf("Seal(node-1): %v", err)
	}
	secondSeal, err := ledger.Seal("node-2")
	if err != nil {
		t.Fatalf("Seal(node-2): %v", err)
	}
	if _, err := ledger.Eject("node-1", secondSeal.Token); !errors.Is(err, impl.ErrUnknownSeal) {
		t.Fatalf("Eject with another instance's seal = %v, want ErrUnknownSeal", err)
	}
	if _, err := ledger.Eject("node-1", firstSeal.Token); !errors.Is(err, impl.ErrNotUnhealthy) {
		t.Fatalf("Eject before the failure threshold = %v, want ErrNotUnhealthy", err)
	}
	if got, ok := ledger.Instance("node-1"); !ok || got.Ejected {
		t.Fatalf("Instance(node-1) = %+v/%v, want it still in service", got, ok)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInstanceQuota(t *testing.T) {
	ledger := newProbeLedger(t)
	for i := 0; i < 6; i++ {
		mustRegisterInstance(t, ledger, "node-"+string(rune('0'+i)))
	}
	if _, err := ledger.RegisterInstance("node-x"); !errors.Is(err, impl.ErrInstanceLimit) {
		t.Fatalf("RegisterInstance past the quota = %v, want ErrInstanceLimit", err)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Instances: 6, Healthy: 6, Retained: 0, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want six healthy instances", got)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealQuotaAndWindowTrim(t *testing.T) {
	ledger := newProbeLedger(t)
	mustRegisterInstance(t, ledger, "node-1")
	for i := 0; i < 3; i++ {
		mustProbe(t, ledger, "node-1", false)
	}
	for i := 0; i < 4; i++ {
		if _, err := ledger.Seal("node-1"); err != nil {
			t.Fatalf("Seal %d: %v", i, err)
		}
	}
	if _, err := ledger.Seal("node-1"); !errors.Is(err, impl.ErrSealLimit) {
		t.Fatalf("Seal past the quota = %v, want ErrSealLimit", err)
	}
	for i := 0; i < 3; i++ {
		mustProbe(t, ledger, "node-1", false)
	}
	report, err := ledger.Trim("node-1")
	if err != nil {
		t.Fatalf("Trim: %v", err)
	}
	checkScanned(t, report.Scanned, testProbeConfig().MaxScan)
	report.Scanned = 0
	if report.Instance != "node-1" || report.Before != 6 || report.After != 4 ||
		report.Dropped != 2 || report.Revision != 12 {
		t.Fatalf("Trim = %+v, want the oldest two records dropped at revision 12", report)
	}
	if got := ledger.Records("node-1"); len(got) != 4 || got[0].Seq != 3 || got[3].Seq != 6 {
		t.Fatalf("Records() = %+v, want the newest four records retained", got)
	}
	stats := ledger.Stats()
	if stats.Seals != 4 || stats.Trims != 1 || stats.Probes != 6 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want four seals, one trim and one rejection", stats)
	}
	if got := ledger.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsVerdict(t *testing.T) {
	source := newProbeLedger(t)
	mustRegisterInstance(t, source, "node-1")
	mustRegisterInstance(t, source, "node-2")
	mustProbe(t, source, "node-1", true)
	mustProbe(t, source, "node-1", false)
	mustProbe(t, source, "node-1", false)
	mustProbe(t, source, "node-1", false)
	if _, err := source.Seal("node-1"); err != nil {
		t.Fatalf("Seal: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewProbeVerdictLedger(impl.Config{
		MaxInstances:  10,
		WindowSize:    8,
		FailThreshold: 4,
		MaxSeals:      8,
		MaxScan:       40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testProbeConfig() {
		t.Fatalf("Config() after restore = %+v, want %+v", got, testProbeConfig())
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	wantNames(t, "Instances() after restore", fresh.Instances(), []string{"node-1", "node-2"})
	if got, ok := fresh.Instance("node-1"); !ok || got != (impl.InstanceView{
		Instance: "node-1", Retained: 4, Failures: 3, Consecutive: 3, Verdict: "unhealthy", Revision: 6,
	}) {
		t.Fatalf("Instance(node-1) after restore = %+v/%v, want the unhealthy window", got, ok)
	}
	if got, ok := fresh.Verdict("node-1"); !ok || got != (impl.VerdictView{
		Instance: "node-1", Verdict: "unhealthy", Consecutive: 3, Failures: 3, Retained: 4,
	}) {
		t.Fatalf("Verdict(node-1) after restore = %+v/%v, want the unhealthy verdict", got, ok)
	}
	records := fresh.Records("node-1")
	if len(records) != 4 || !records[0].OK || records[1].OK || records[2].OK || records[3].OK {
		t.Fatalf("Records(node-1) after restore = %+v, want the ok/fail window", records)
	}
	stats := fresh.Stats()
	if stats.Registers != 2 || stats.Probes != 4 || stats.Seals != 1 ||
		stats.Restores != 1 || stats.Instances != 2 || stats.Records != 4 || stats.Revision != 7 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	next := mustProbe(t, fresh, "node-2", true)
	if next != (impl.ProbeReceipt{
		Instance: "node-2", Seq: 1, Consecutive: 0, Failures: 0, Verdict: "healthy", Revision: 8,
	}) {
		t.Fatalf("RecordProbe(node-2) after restore = %+v, want a first healthy probe", next)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newProbeLedger(t)
	mustRegisterInstance(t, source, "node-1")
	mustProbe(t, source, "node-1", true)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewProbeVerdictLedger(testProbeConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(valid): %v", err)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	payloads := [][]byte{nil, []byte("not-a-probe-snapshot"), data[:len(data)/2]}
	for i, payload := range payloads {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		wantNames(t, "Instances() after rejected payload", fresh.Instances(), []string{"node-1"})
		if got := fresh.Records("node-1"); len(got) != 1 {
			t.Fatalf("Records() after rejected payload %d = %+v, want one record", i, got)
		}
		if got := fresh.Stats().Restores; got != 1 {
			t.Fatalf("Stats().Restores after rejected payload %d = %d, want 1", i, got)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelProbesOnDistinctInstances(t *testing.T) {
	ledger := newProbeLedger(t)
	instances := []string{"n-0", "n-1", "n-2", "n-3", "n-4", "n-5"}
	for _, instance := range instances {
		mustRegisterInstance(t, ledger, instance)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(instances))
	for _, instance := range instances {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := ledger.RecordProbe(name, false); err != nil {
				failures <- err
			}
		}(instance)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("RecordProbe: %v", err)
	}
	for _, instance := range instances {
		if got, ok := ledger.Instance(instance); !ok || got.Retained != 1 || got.Failures != 1 || got.Consecutive != 1 {
			t.Fatalf("Instance(%s) = %+v/%v, want one failure", instance, got, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Probes != 6 || stats.Rejected != 0 || stats.Instances != 6 || stats.Records != 6 {
		t.Fatalf("Stats() = %+v, want six probes over six instances", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Instances: 6, Healthy: 6, Unhealthy: 0, Ejected: 0, Retained: 6, Revision: 12,
	}) {
		t.Fatalf("Summary() = %+v, want six healthy instances at revision 12", got)
	}
	if got := ledger.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

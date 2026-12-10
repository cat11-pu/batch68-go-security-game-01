package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-ransom-canary"
)

func testCanaryConfig() impl.Config {
	return impl.Config{
		MaxCanaries:      6,
		MaxIncidents:     6,
		MaxQuarantine:    3,
		MaxRestorePoints: 3,
		MaxScan:          32,
	}
}

func newCanaryMonitor(t *testing.T) *impl.RansomCanaryMonitor {
	t.Helper()
	return impl.NewRansomCanaryMonitor(testCanaryConfig())
}

func registerCanary(t *testing.T, monitor *impl.RansomCanaryMonitor, canary string, spec impl.BaselineSpec) impl.BaselineView {
	t.Helper()
	view, err := monitor.RegisterCanary(canary, spec)
	if err != nil {
		t.Fatalf("RegisterCanary(%s): %v", canary, err)
	}
	return view
}

func observeWrite(t *testing.T, monitor *impl.RansomCanaryMonitor, canary string, sample impl.WriteSample) impl.WriteReceipt {
	t.Helper()
	receipt, err := monitor.MonitorWrite(canary, sample)
	if err != nil {
		t.Fatalf("MonitorWrite(%s): %v", canary, err)
	}
	checkCanaryScanned(t, receipt.Scanned, monitor.Config().MaxScan)
	return receipt
}

func quarantineCanary(t *testing.T, monitor *impl.RansomCanaryMonitor, canary string) impl.QuarantineReceipt {
	t.Helper()
	receipt, err := monitor.Quarantine(canary)
	if err != nil {
		t.Fatalf("Quarantine(%s): %v", canary, err)
	}
	checkCanaryScanned(t, receipt.Scanned, monitor.Config().MaxScan)
	return receipt
}

func releaseCanary(t *testing.T, monitor *impl.RansomCanaryMonitor, canary string) impl.ReleaseReceipt {
	t.Helper()
	receipt, err := monitor.Release(canary)
	if err != nil {
		t.Fatalf("Release(%s): %v", canary, err)
	}
	return receipt
}

func sweepCanaries(t *testing.T, monitor *impl.RansomCanaryMonitor) impl.SweepReport {
	t.Helper()
	report, err := monitor.SweepIncidents()
	if err != nil {
		t.Fatalf("SweepIncidents: %v", err)
	}
	checkCanaryScanned(t, report.Scanned, monitor.Config().MaxScan)
	return report
}

func checkCanaryScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantCanaryStrings(t *testing.T, what string, got, want []string) {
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

func TestNewMonitorReportsEmptyState(t *testing.T) {
	monitor := impl.NewRansomCanaryMonitor(testCanaryConfig())
	if got := monitor.Config(); got != testCanaryConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testCanaryConfig())
	}
	if got := monitor.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := monitor.Canaries(); len(got) != 0 {
		t.Fatalf("Canaries() = %v, want none", got)
	}
	if view, ok := monitor.Baseline("c1"); ok || view.Canary != "" {
		t.Fatalf("Baseline(c1) = %+v/%v, want an unknown canary", view, ok)
	}
	if view, ok := monitor.Canary("c1"); ok || view.Canary != "" {
		t.Fatalf("Canary(c1) = %+v/%v, want an unknown canary", view, ok)
	}
	if view, ok := monitor.Incident("c1"); ok || view.Canary != "" {
		t.Fatalf("Incident(c1) = %+v/%v, want no incident", view, ok)
	}
	if got := monitor.Pending(); len(got) != 0 {
		t.Fatalf("Pending() = %v, want none", got)
	}
	if got := monitor.Quarantined(); len(got) != 0 {
		t.Fatalf("Quarantined() = %v, want none", got)
	}
	if view, ok := monitor.RestorePoint("c1"); ok || view.Canary != "" {
		t.Fatalf("RestorePoint(c1) = %+v/%v, want no restore point", view, ok)
	}
	if got := monitor.RestorePoints(); len(got) != 0 {
		t.Fatalf("RestorePoints() = %v, want none", got)
	}
	if got := monitor.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := monitor.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := monitor.LastWrite(); got != (impl.WriteReceipt{}) {
		t.Fatalf("LastWrite() = %+v, want zero", got)
	}
	if got := monitor.LastQuarantine(); got != (impl.QuarantineReceipt{}) {
		t.Fatalf("LastQuarantine() = %+v, want zero", got)
	}
	if got := monitor.LastRelease(); got != (impl.ReleaseReceipt{}) {
		t.Fatalf("LastRelease() = %+v, want zero", got)
	}
	if got := monitor.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate() on an empty monitor: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	monitor := newCanaryMonitor(t)
	registerCanary(t, monitor, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	registerCanary(t, monitor, "c2", impl.BaselineSpec{Entropy: 500, Bytes: 8192, Writes: 3})
	tight := testCanaryConfig()
	tight.MaxCanaries = 1
	if err := monitor.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the canary count = %v, want ErrConfig", err)
	}
	if got := monitor.Config(); got != testCanaryConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxCanaries:      5,
		MaxIncidents:     5,
		MaxQuarantine:    3,
		MaxRestorePoints: 3,
		MaxScan:          40,
	}
	if err := monitor.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := monitor.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := registerCanary(t, monitor, "c3", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	if view != (impl.BaselineView{Canary: "c3", Entropy: 400, Bytes: 4096, Writes: 2, Revision: 3}) {
		t.Fatalf("RegisterCanary(c3) = %+v, want the third revision", view)
	}
	if err := monitor.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := monitor.Configure(impl.Config{
		MaxCanaries:      5,
		MaxIncidents:     5,
		MaxQuarantine:    3,
		MaxRestorePoints: 3,
		MaxScan:          -1,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan bound = %v, want ErrConfig", err)
	}
	if got := monitor.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := monitor.Stats()
	if stats.Registered != 3 || stats.Rejected != 3 || stats.Canaries != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three registrations and three rejections", stats)
	}
	if got := monitor.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestRegisterCanaryIndexesBaselines(t *testing.T) {
	monitor := newCanaryMonitor(t)
	if view := registerCanary(t, monitor, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2}); view != (impl.BaselineView{Canary: "c1", Entropy: 400, Bytes: 4096, Writes: 2, Revision: 1}) {
		t.Fatalf("RegisterCanary(c1) = %+v, want the first revision", view)
	}
	registerCanary(t, monitor, "c2", impl.BaselineSpec{Entropy: 500, Bytes: 8192, Writes: 3})
	registerCanary(t, monitor, "c3", impl.BaselineSpec{Entropy: 300, Bytes: 2048, Writes: 1})
	if view, ok := monitor.Baseline("c1"); !ok || view != (impl.BaselineView{Canary: "c1", Entropy: 400, Bytes: 4096, Writes: 2, Revision: 1}) {
		t.Fatalf("Baseline(c1) = %+v/%v, want the registered profile", view, ok)
	}
	if view, ok := monitor.Baseline("c4"); ok || view.Canary != "" {
		t.Fatalf("Baseline(c4) = %+v/%v, want no profile", view, ok)
	}
	wantCanaryStrings(t, "Canaries()", monitor.Canaries(), []string{"c1", "c2", "c3"})
	if view, ok := monitor.Canary("c3"); !ok || view != (impl.CanaryView{
		Canary: "c3", Verdict: impl.VerdictClean, Writes: 0, Pending: false, Quarantined: false, Generation: 0, Revision: 3,
	}) {
		t.Fatalf("Canary(c3) = %+v/%v, want a clean canary at revision 3", view, ok)
	}
	if _, err := monitor.RegisterCanary("c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrDuplicateCanary) {
		t.Fatalf("repeated RegisterCanary = %v, want ErrDuplicateCanary", err)
	}
	if _, err := monitor.RegisterCanary("", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCanary with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := monitor.RegisterCanary("c4", impl.BaselineSpec{Entropy: 0, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCanary with a zero entropy bound = %v, want ErrArgument", err)
	}
	if _, err := monitor.RegisterCanary("c4", impl.BaselineSpec{Entropy: 1001, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCanary with an entropy above the band = %v, want ErrArgument", err)
	}
	if _, err := monitor.RegisterCanary("c4", impl.BaselineSpec{Entropy: 400, Bytes: 0, Writes: 2}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCanary with a zero byte profile = %v, want ErrArgument", err)
	}
	if _, err := monitor.RegisterCanary("c4", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCanary with a zero write budget = %v, want ErrArgument", err)
	}
	stats := monitor.Stats()
	if stats.Registered != 3 || stats.Rejected != 6 || stats.Canaries != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three registrations and six rejections", stats)
	}
	small := impl.NewRansomCanaryMonitor(impl.Config{
		MaxCanaries:      2,
		MaxIncidents:     2,
		MaxQuarantine:    1,
		MaxRestorePoints: 1,
		MaxScan:          16,
	})
	registerCanary(t, small, "a", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	registerCanary(t, small, "b", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	if _, err := small.RegisterCanary("c", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrCanaryLimit) {
		t.Fatalf("RegisterCanary past the canary capacity = %v, want ErrCanaryLimit", err)
	}
	if got := small.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMonitorWriteEscalatesVerdict(t *testing.T) {
	monitor := newCanaryMonitor(t)
	registerCanary(t, monitor, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	first := observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 380, Bytes: 4096})
	first.Scanned = 0
	if first != (impl.WriteReceipt{Canary: "c1", Verdict: impl.VerdictClean, Writes: 1, Revision: 2}) {
		t.Fatalf("MonitorWrite(c1, benign) = %+v, want a clean first write", first)
	}
	second := observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 900, Bytes: 8192})
	second.Scanned = 0
	if second != (impl.WriteReceipt{Canary: "c1", Verdict: impl.VerdictSuspicious, Writes: 2, Pending: true, Revision: 3}) {
		t.Fatalf("MonitorWrite(c1, high entropy) = %+v, want a suspicious verdict", second)
	}
	if view, ok := monitor.Incident("c1"); !ok || view != (impl.IncidentView{
		Canary: "c1", Verdict: impl.VerdictSuspicious, Writes: 2, Generation: 1, Revision: 3,
	}) {
		t.Fatalf("Incident(c1) = %+v/%v, want the suspicious incident", view, ok)
	}
	third := observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 950, Bytes: 8192})
	third.Scanned = 0
	if third != (impl.WriteReceipt{Canary: "c1", Verdict: impl.VerdictMalicious, Writes: 3, Pending: true, Revision: 4}) {
		t.Fatalf("MonitorWrite(c1, second high entropy write) = %+v, want a malicious verdict", third)
	}
	if view, ok := monitor.Incident("c1"); !ok || view != (impl.IncidentView{
		Canary: "c1", Verdict: impl.VerdictMalicious, Writes: 3, Generation: 2, Revision: 4,
	}) {
		t.Fatalf("Incident(c1) = %+v/%v, want the malicious incident", view, ok)
	}
	wantCanaryStrings(t, "Pending()", monitor.Pending(), []string{"c1"})
	fourth := observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 390, Bytes: 4096})
	fourth.Scanned = 0
	if fourth != (impl.WriteReceipt{Canary: "c1", Verdict: impl.VerdictClean, Writes: 4, Revision: 5}) {
		t.Fatalf("MonitorWrite(c1, benign again) = %+v, want the run reset", fourth)
	}
	if view, ok := monitor.Incident("c1"); ok || view.Canary != "" {
		t.Fatalf("Incident(c1) after a benign write = %+v/%v, want no incident", view, ok)
	}
	if view, ok := monitor.Canary("c1"); !ok || view != (impl.CanaryView{
		Canary: "c1", Verdict: impl.VerdictClean, Writes: 4, Generation: 3, Revision: 5,
	}) {
		t.Fatalf("Canary(c1) = %+v/%v, want four writes and three verdict changes", view, ok)
	}
	wantCanaryStrings(t, "Pending() after the benign write", monitor.Pending(), nil)
	stats := monitor.Stats()
	if stats.Registered != 1 || stats.Writes != 4 || stats.Malicious != 1 || stats.Rejected != 0 ||
		stats.Canaries != 1 || stats.Pending != 0 || stats.Incidents != 0 || stats.Scanned != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four writes and one malicious verdict", stats)
	}
	if got := monitor.Summary(); got != (impl.Summary{Canaries: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one clean canary", got)
	}
	if got := monitor.LastWrite(); got.Scanned != 1 || got.Verdict != impl.VerdictClean || got.Writes != 4 {
		t.Fatalf("LastWrite() = %+v, want the last benign write", got)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQuarantineSealsCanaryWithRestorePoint(t *testing.T) {
	monitor := newCanaryMonitor(t)
	registerCanary(t, monitor, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	registerCanary(t, monitor, "c2", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 900, Bytes: 8192})
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 950, Bytes: 8192})
	receipt := quarantineCanary(t, monitor, "c1")
	receipt.Scanned = 0
	if receipt != (impl.QuarantineReceipt{
		Canary: "c1", Quarantined: true, Incidents: 1, RestorePoint: "c1", Revision: 5,
	}) {
		t.Fatalf("Quarantine(c1) = %+v, want one sealed canary at revision 5", receipt)
	}
	wantCanaryStrings(t, "Quarantined()", monitor.Quarantined(), []string{"c1"})
	wantCanaryStrings(t, "Pending()", monitor.Pending(), []string{"c1"})
	wantCanaryStrings(t, "RestorePoints()", monitor.RestorePoints(), []string{"c1"})
	if view, ok := monitor.RestorePoint("c1"); !ok || view != (impl.RestorePointView{
		Canary: "c1", Label: "c1", Writes: 2, Verdict: impl.VerdictMalicious, Generation: 2, Revision: 5,
	}) {
		t.Fatalf("RestorePoint(c1) = %+v/%v, want the pre-quarantine point", view, ok)
	}
	if view, ok := monitor.Canary("c1"); !ok || view != (impl.CanaryView{
		Canary: "c1", Verdict: impl.VerdictMalicious, Writes: 2, Pending: true, Quarantined: true, Generation: 2, Revision: 5,
	}) {
		t.Fatalf("Canary(c1) = %+v/%v, want the quarantined canary", view, ok)
	}
	if got := monitor.Summary(); got != (impl.Summary{Canaries: 2, Pending: 1, Quarantined: 1, Incidents: 1, RestorePoints: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one quarantined canary", got)
	}
	stats := monitor.Stats()
	if stats.Registered != 2 || stats.Writes != 2 || stats.Malicious != 2 || stats.Quarantines != 1 ||
		stats.Canaries != 2 || stats.Pending != 1 || stats.Quarantined != 1 || stats.Incidents != 1 ||
		stats.RestorePoints != 1 || stats.Scanned != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want two malicious writes and one quarantine", stats)
	}
	if got := monitor.LastQuarantine(); got.Canary != "c1" || got.Scanned != 1 {
		t.Fatalf("LastQuarantine() = %+v, want the sealed canary", got)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseRestoresBaselineVerdict(t *testing.T) {
	monitor := newCanaryMonitor(t)
	registerCanary(t, monitor, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 900, Bytes: 8192})
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 950, Bytes: 8192})
	quarantineCanary(t, monitor, "c1")
	receipt := releaseCanary(t, monitor, "c1")
	if receipt != (impl.ReleaseReceipt{Canary: "c1", Quarantined: false, RestorePoints: 0, Revision: 5}) {
		t.Fatalf("Release(c1) = %+v, want the marker lifted at revision 5", receipt)
	}
	if view, ok := monitor.Canary("c1"); !ok || view != (impl.CanaryView{
		Canary: "c1", Verdict: impl.VerdictClean, Writes: 2, Generation: 3, Revision: 5,
	}) {
		t.Fatalf("Canary(c1) after release = %+v/%v, want the clean baseline verdict", view, ok)
	}
	wantCanaryStrings(t, "Quarantined()", monitor.Quarantined(), nil)
	wantCanaryStrings(t, "RestorePoints()", monitor.RestorePoints(), nil)
	wantCanaryStrings(t, "Pending()", monitor.Pending(), nil)
	if got := monitor.Summary(); got != (impl.Summary{Canaries: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one released canary", got)
	}
	stats := monitor.Stats()
	if stats.Writes != 2 || stats.Malicious != 2 || stats.Quarantines != 1 || stats.Releases != 1 ||
		stats.Canaries != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one release", stats)
	}
	if got := monitor.LastRelease(); got.Canary != "c1" || got.Quarantined {
		t.Fatalf("LastRelease() = %+v, want the released canary", got)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepIncidentsKeepsCleanCanaries(t *testing.T) {
	monitor := newCanaryMonitor(t)
	registerCanary(t, monitor, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	registerCanary(t, monitor, "c2", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 380, Bytes: 4096})
	observeWrite(t, monitor, "c2", impl.WriteSample{Entropy: 390, Bytes: 4096})
	report := sweepCanaries(t, monitor)
	report.Scanned = 0
	if report != (impl.SweepReport{Cleaned: 0, Kept: 0, Revision: 4}) {
		t.Fatalf("SweepIncidents() = %+v, want an unchanged pass at revision 4", report)
	}
	if got := monitor.Summary(); got != (impl.Summary{Canaries: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two clean canaries", got)
	}
	stats := monitor.Stats()
	if stats.Sweeps != 1 || stats.Writes != 2 || stats.Scanned != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one sweep over two canaries", stats)
	}
	if got := monitor.LastSweep(); got.Cleaned != 0 || got.Kept != 0 || got.Revision != 4 {
		t.Fatalf("LastSweep() = %+v, want an empty pass", got)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedWritesAndRegistrations(t *testing.T) {
	monitor := newCanaryMonitor(t)
	registerCanary(t, monitor, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	if _, err := monitor.MonitorWrite("", impl.WriteSample{Entropy: 400, Bytes: 4096}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("MonitorWrite with an empty canary = %v, want ErrArgument", err)
	}
	if _, err := monitor.MonitorWrite("ghost", impl.WriteSample{Entropy: 400, Bytes: 4096}); !errors.Is(err, impl.ErrUnknownCanary) {
		t.Fatalf("MonitorWrite for an unknown canary = %v, want ErrUnknownCanary", err)
	}
	if _, err := monitor.MonitorWrite("c1", impl.WriteSample{Entropy: 1001, Bytes: 4096}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("MonitorWrite with an entropy above the band = %v, want ErrArgument", err)
	}
	if _, err := monitor.MonitorWrite("c1", impl.WriteSample{Entropy: -1, Bytes: 4096}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("MonitorWrite with a negative entropy = %v, want ErrArgument", err)
	}
	if _, err := monitor.MonitorWrite("c1", impl.WriteSample{Entropy: 400, Bytes: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("MonitorWrite with a zero byte count = %v, want ErrArgument", err)
	}
	if _, err := monitor.RegisterCanary("c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrDuplicateCanary) {
		t.Fatalf("repeated RegisterCanary = %v, want ErrDuplicateCanary", err)
	}
	if _, err := monitor.RegisterCanary("", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCanary with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := monitor.RegisterCanary("c2", impl.BaselineSpec{Entropy: 0, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCanary with a zero entropy bound = %v, want ErrArgument", err)
	}
	if _, err := monitor.RegisterCanary("c2", impl.BaselineSpec{Entropy: 400, Bytes: 0, Writes: 2}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCanary with a zero byte profile = %v, want ErrArgument", err)
	}
	if _, err := monitor.RegisterCanary("c2", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterCanary with a zero write budget = %v, want ErrArgument", err)
	}
	if view, ok := monitor.Canary("c1"); !ok || view.Writes != 0 || view.Verdict != impl.VerdictClean {
		t.Fatalf("Canary(c1) = %+v/%v, want rejected writes to leave it untouched", view, ok)
	}
	stats := monitor.Stats()
	if stats.Registered != 1 || stats.Rejected != 9 || stats.Writes != 0 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one registration and nine rejections", stats)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedQuarantineAndRelease(t *testing.T) {
	monitor := newCanaryMonitor(t)
	registerCanary(t, monitor, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	registerCanary(t, monitor, "c2", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	registerCanary(t, monitor, "c3", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	if _, err := monitor.Quarantine("ghost"); !errors.Is(err, impl.ErrUnknownCanary) {
		t.Fatalf("Quarantine for an unknown canary = %v, want ErrUnknownCanary", err)
	}
	if _, err := monitor.Quarantine("c1"); !errors.Is(err, impl.ErrNotMalicious) {
		t.Fatalf("Quarantine of a clean canary = %v, want ErrNotMalicious", err)
	}
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 900, Bytes: 8192})
	if _, err := monitor.Quarantine("c1"); !errors.Is(err, impl.ErrNotMalicious) {
		t.Fatalf("Quarantine of a suspicious canary = %v, want ErrNotMalicious", err)
	}
	if _, err := monitor.Release("c1"); !errors.Is(err, impl.ErrNotQuarantined) {
		t.Fatalf("Release of a canary outside quarantine = %v, want ErrNotQuarantined", err)
	}
	if _, err := monitor.Release("ghost"); !errors.Is(err, impl.ErrUnknownCanary) {
		t.Fatalf("Release for an unknown canary = %v, want ErrUnknownCanary", err)
	}
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 950, Bytes: 8192})
	quarantineCanary(t, monitor, "c1")
	if _, err := monitor.Quarantine("c1"); !errors.Is(err, impl.ErrAlreadyQuarantined) {
		t.Fatalf("repeated Quarantine = %v, want ErrAlreadyQuarantined", err)
	}
	stats := monitor.Stats()
	if stats.Rejected != 6 || stats.Canaries != 3 || stats.Pending != 1 || stats.Quarantined != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want six rejections and one quarantined canary", stats)
	}
	if view, ok := monitor.Canary("c1"); !ok || view.Verdict != impl.VerdictMalicious || !view.Quarantined || view.Writes != 2 {
		t.Fatalf("Canary(c1) = %+v/%v, want the quarantined canary unchanged by the rejections", view, ok)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRebaseline(t *testing.T) {
	monitor := newCanaryMonitor(t)
	registerCanary(t, monitor, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	if _, err := monitor.Rebaseline("ghost", impl.BaselineSpec{Entropy: 500, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrUnknownCanary) {
		t.Fatalf("Rebaseline for an unknown canary = %v, want ErrUnknownCanary", err)
	}
	if _, err := monitor.Rebaseline("c1", impl.BaselineSpec{Entropy: 0, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Rebaseline with a zero entropy bound = %v, want ErrArgument", err)
	}
	if _, err := monitor.Rebaseline("c1", impl.BaselineSpec{Entropy: 500, Bytes: 0, Writes: 2}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Rebaseline with a zero byte profile = %v, want ErrArgument", err)
	}
	if _, err := monitor.Rebaseline("c1", impl.BaselineSpec{Entropy: 500, Bytes: 4096, Writes: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Rebaseline with a zero write budget = %v, want ErrArgument", err)
	}
	view, err := monitor.Rebaseline("c1", impl.BaselineSpec{Entropy: 600, Bytes: 2048, Writes: 3})
	if err != nil {
		t.Fatalf("Rebaseline(c1): %v", err)
	}
	if view != (impl.BaselineView{Canary: "c1", Entropy: 600, Bytes: 2048, Writes: 3, Updates: 1, Revision: 2}) {
		t.Fatalf("Rebaseline(c1) = %+v, want the new profile at revision 2", view)
	}
	if got, ok := monitor.Baseline("c1"); !ok || got != view {
		t.Fatalf("Baseline(c1) = %+v/%v, want the new profile", got, ok)
	}
	stats := monitor.Stats()
	if stats.Baselines != 2 || stats.Rejected != 4 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two baseline writes and four rejections", stats)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCanaryAndQuarantineQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxCanaries:      2,
		MaxIncidents:     2,
		MaxQuarantine:    1,
		MaxRestorePoints: 1,
		MaxScan:          16,
	}
	monitor := impl.NewRansomCanaryMonitor(cfg)
	registerCanary(t, monitor, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	registerCanary(t, monitor, "c2", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	if _, err := monitor.RegisterCanary("c3", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrCanaryLimit) {
		t.Fatalf("RegisterCanary past the canary capacity = %v, want ErrCanaryLimit", err)
	}
	tight := cfg
	tight.MaxCanaries = 1
	if err := monitor.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the canary count = %v, want ErrConfig", err)
	}
	wide := cfg
	wide.MaxCanaries = 3
	if err := monitor.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if view := registerCanary(t, monitor, "c3", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2}); view.Revision != 3 {
		t.Fatalf("RegisterCanary(c3) = %+v, want revision 3", view)
	}
	if _, err := monitor.RegisterCanary("c4", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2}); !errors.Is(err, impl.ErrCanaryLimit) {
		t.Fatalf("RegisterCanary past the widened capacity = %v, want ErrCanaryLimit", err)
	}
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 900, Bytes: 8192})
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 950, Bytes: 8192})
	quarantineCanary(t, monitor, "c1")
	observeWrite(t, monitor, "c2", impl.WriteSample{Entropy: 900, Bytes: 8192})
	observeWrite(t, monitor, "c2", impl.WriteSample{Entropy: 950, Bytes: 8192})
	if _, err := monitor.Quarantine("c2"); !errors.Is(err, impl.ErrQuarantineLimit) {
		t.Fatalf("Quarantine past the quarantine capacity = %v, want ErrQuarantineLimit", err)
	}
	stats := monitor.Stats()
	if stats.Registered != 3 || stats.Rejected != 4 || stats.Canaries != 3 || stats.Quarantined != 1 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want three canaries, one quarantined and four rejections", stats)
	}
	if got := monitor.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIncidentCapacityAndScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxCanaries:      4,
		MaxIncidents:     2,
		MaxQuarantine:    2,
		MaxRestorePoints: 2,
		MaxScan:          8,
	}
	monitor := impl.NewRansomCanaryMonitor(cfg)
	for _, canary := range []string{"c1", "c2", "c3", "c4"} {
		registerCanary(t, monitor, canary, impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	}
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 900, Bytes: 8192})
	observeWrite(t, monitor, "c1", impl.WriteSample{Entropy: 950, Bytes: 8192})
	observeWrite(t, monitor, "c2", impl.WriteSample{Entropy: 900, Bytes: 8192})
	observeWrite(t, monitor, "c2", impl.WriteSample{Entropy: 950, Bytes: 8192})
	if _, err := monitor.MonitorWrite("c3", impl.WriteSample{Entropy: 900, Bytes: 8192}); !errors.Is(err, impl.ErrIncidentLimit) {
		t.Fatalf("MonitorWrite past the incident capacity = %v, want ErrIncidentLimit", err)
	}
	if view, ok := monitor.Canary("c3"); !ok || view.Writes != 0 || view.Verdict != impl.VerdictClean {
		t.Fatalf("Canary(c3) = %+v/%v, want the rejected write to leave it untouched", view, ok)
	}
	quarantineCanary(t, monitor, "c1")
	report := sweepCanaries(t, monitor)
	report.Scanned = 0
	if report != (impl.SweepReport{Cleaned: 0, Kept: 2, Revision: 9}) {
		t.Fatalf("SweepIncidents() = %+v, want two retained incidents at revision 9", report)
	}
	stats := monitor.Stats()
	if stats.Writes != 4 || stats.Malicious != 4 || stats.Quarantines != 1 || stats.Sweeps != 1 ||
		stats.Rejected != 1 || stats.Incidents != 2 || stats.Scanned != 2 || stats.Revision != 9 {
		t.Fatalf("Stats() = %+v, want four writes, one quarantine and one rejection", stats)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsMonitor(t *testing.T) {
	source := newCanaryMonitor(t)
	registerCanary(t, source, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	registerCanary(t, source, "c2", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	observeWrite(t, source, "c1", impl.WriteSample{Entropy: 380, Bytes: 4096})
	observeWrite(t, source, "c1", impl.WriteSample{Entropy: 900, Bytes: 8192})
	observeWrite(t, source, "c1", impl.WriteSample{Entropy: 950, Bytes: 8192})
	observeWrite(t, source, "c2", impl.WriteSample{Entropy: 900, Bytes: 8192})
	quarantineCanary(t, source, "c1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRansomCanaryMonitor(impl.Config{
		MaxCanaries:      10,
		MaxIncidents:     10,
		MaxQuarantine:    5,
		MaxRestorePoints: 5,
		MaxScan:          64,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testCanaryConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testCanaryConfig())
	}
	wantCanaryStrings(t, "Canaries() after restore", fresh.Canaries(), []string{"c1", "c2"})
	if view, ok := fresh.Baseline("c1"); !ok || view != (impl.BaselineView{Canary: "c1", Entropy: 400, Bytes: 4096, Writes: 2, Revision: 1}) {
		t.Fatalf("Baseline(c1) after restore = %+v/%v, want the snapshot profile", view, ok)
	}
	if view, ok := fresh.Canary("c1"); !ok || view != (impl.CanaryView{
		Canary: "c1", Verdict: impl.VerdictMalicious, Writes: 3, Pending: true, Quarantined: true, Generation: 2, Revision: 7,
	}) {
		t.Fatalf("Canary(c1) after restore = %+v/%v, want the quarantine state", view, ok)
	}
	if view, ok := fresh.Canary("c2"); !ok || view != (impl.CanaryView{
		Canary: "c2", Verdict: impl.VerdictSuspicious, Writes: 1, Pending: true, Generation: 1, Revision: 6,
	}) {
		t.Fatalf("Canary(c2) after restore = %+v/%v, want the suspicious verdict", view, ok)
	}
	wantCanaryStrings(t, "Pending() after restore", fresh.Pending(), []string{"c2"})
	wantCanaryStrings(t, "Quarantined() after restore", fresh.Quarantined(), []string{"c1"})
	wantCanaryStrings(t, "RestorePoints() after restore", fresh.RestorePoints(), []string{"c1"})
	if view, ok := fresh.Incident("c1"); !ok || view != (impl.IncidentView{
		Canary: "c1", Verdict: impl.VerdictMalicious, Writes: 3, Generation: 2, Revision: 7,
	}) {
		t.Fatalf("Incident(c1) after restore = %+v/%v, want the snapshot incident", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{Canaries: 2, Pending: 1, Quarantined: 1, Incidents: 2, RestorePoints: 1, Revision: 7}) {
		t.Fatalf("Summary() after restore = %+v, want two canaries over one quarantine", got)
	}
	stats := fresh.Stats()
	if stats.Registered != 2 || stats.Writes != 4 || stats.Malicious != 2 || stats.Quarantines != 1 ||
		stats.Restores != 1 || stats.Canaries != 2 || stats.Pending != 1 || stats.Quarantined != 1 ||
		stats.Incidents != 2 || stats.RestorePoints != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	next := observeWrite(t, fresh, "c2", impl.WriteSample{Entropy: 950, Bytes: 8192})
	next.Scanned = 0
	if next != (impl.WriteReceipt{Canary: "c2", Verdict: impl.VerdictMalicious, Writes: 2, Pending: true, Revision: 8}) {
		t.Fatalf("MonitorWrite(c2) after restore = %+v, want the run to escalate", next)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointAfterReleaseKeepsMonitor(t *testing.T) {
	source := newCanaryMonitor(t)
	registerCanary(t, source, "c1", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	registerCanary(t, source, "c2", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	registerCanary(t, source, "c3", impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	observeWrite(t, source, "c1", impl.WriteSample{Entropy: 900, Bytes: 8192})
	observeWrite(t, source, "c1", impl.WriteSample{Entropy: 950, Bytes: 8192})
	observeWrite(t, source, "c2", impl.WriteSample{Entropy: 900, Bytes: 8192})
	quarantineCanary(t, source, "c1")
	first, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	middle := impl.NewRansomCanaryMonitor(testCanaryConfig())
	if err := middle.Restore(first); err != nil {
		t.Fatalf("Restore into the middle monitor: %v", err)
	}
	releaseCanary(t, middle, "c1")
	second, err := middle.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after release: %v", err)
	}
	fresh := impl.NewRansomCanaryMonitor(testCanaryConfig())
	if err := fresh.Restore(second); err != nil {
		t.Fatalf("Restore into the fresh monitor: %v", err)
	}
	wantCanaryStrings(t, "Quarantined() after the second restore", fresh.Quarantined(), nil)
	wantCanaryStrings(t, "RestorePoints() after the second restore", fresh.RestorePoints(), nil)
	wantCanaryStrings(t, "Pending() after the second restore", fresh.Pending(), []string{"c2"})
	if view, ok := fresh.Canary("c1"); !ok || view != (impl.CanaryView{
		Canary: "c1", Verdict: impl.VerdictClean, Writes: 2, Generation: 3, Revision: 8,
	}) {
		t.Fatalf("Canary(c1) after the second restore = %+v/%v, want the released canary", view, ok)
	}
	if view, ok := fresh.Canary("c2"); !ok || view != (impl.CanaryView{
		Canary: "c2", Verdict: impl.VerdictSuspicious, Writes: 1, Pending: true, Generation: 1, Revision: 6,
	}) {
		t.Fatalf("Canary(c2) after the second restore = %+v/%v, want the suspicious verdict", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{Canaries: 3, Pending: 1, Incidents: 1, Revision: 8}) {
		t.Fatalf("Summary() after the second restore = %+v, want one pending canary", got)
	}
	if got := fresh.Stats().Restores; got != 2 {
		t.Fatalf("Stats().Restores = %d, want two restores", got)
	}
	if got := fresh.Stats().Releases; got != 1 {
		t.Fatalf("Stats().Releases = %d, want one release", got)
	}
	next := observeWrite(t, fresh, "c1", impl.WriteSample{Entropy: 950, Bytes: 8192})
	next.Scanned = 0
	if next != (impl.WriteReceipt{Canary: "c1", Verdict: impl.VerdictSuspicious, Writes: 3, Pending: true, Revision: 9}) {
		t.Fatalf("MonitorWrite(c1) after the second restore = %+v, want the released canary re-judged", next)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWritesOnDistinctCanaries(t *testing.T) {
	monitor := newCanaryMonitor(t)
	canaries := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, canary := range canaries {
		registerCanary(t, monitor, canary, impl.BaselineSpec{Entropy: 400, Bytes: 4096, Writes: 2})
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(canaries))
	for _, canary := range canaries {
		wg.Add(1)
		go func(canary string) {
			defer wg.Done()
			if _, err := monitor.MonitorWrite(canary, impl.WriteSample{Entropy: 900, Bytes: 8192}); err != nil {
				failures <- err
			}
		}(canary)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("MonitorWrite: %v", err)
	}
	wantCanaryStrings(t, "Pending()", monitor.Pending(), canaries)
	for _, canary := range canaries {
		view, ok := monitor.Canary(canary)
		if !ok || view.Writes != 1 || !view.Pending || view.Verdict != impl.VerdictSuspicious || view.Generation != 1 {
			t.Fatalf("Canary(%s) = %+v/%v, want one suspicious write", canary, view, ok)
		}
	}
	stats := monitor.Stats()
	if stats.Registered != 6 || stats.Writes != 6 || stats.Incidents != 6 || stats.Pending != 6 ||
		stats.Canaries != 6 || stats.Rejected != 0 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want six parallel writes over distinct canaries", stats)
	}
	if err := monitor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

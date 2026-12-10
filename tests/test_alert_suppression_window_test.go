package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-alert-suppression-window"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxFingerprints: 50,
		WindowTicks:     5,
		MaxSilenceTicks: 10,
		MaxSilences:     4,
		MaxSweep:        8,
		MaxScan:         32,
	}
}

func newIndex(t *testing.T) *impl.AlertSuppressionIndex {
	t.Helper()
	return impl.NewAlertSuppressionIndex(testConfig())
}

func mustClock(t *testing.T, index *impl.AlertSuppressionIndex, ticks uint64) impl.ClockView {
	t.Helper()
	view, err := index.AdvanceClock(ticks)
	if err != nil {
		t.Fatalf("AdvanceClock(%d): %v", ticks, err)
	}
	return view
}

func mustFire(t *testing.T, index *impl.AlertSuppressionIndex, fingerprint string) impl.AlertReceipt {
	t.Helper()
	receipt, err := index.Fire(fingerprint)
	if err != nil {
		t.Fatalf("Fire(%s): %v", fingerprint, err)
	}
	checkScanned(t, receipt.Scanned, index.Config().MaxScan)
	return receipt
}

func mustAck(t *testing.T, index *impl.AlertSuppressionIndex, fingerprint string) impl.AckReport {
	t.Helper()
	report, err := index.Ack(fingerprint)
	if err != nil {
		t.Fatalf("Ack(%s): %v", fingerprint, err)
	}
	checkScanned(t, report.Scanned, index.Config().MaxScan)
	return report
}

func mustExpire(t *testing.T, index *impl.AlertSuppressionIndex) impl.ExpireReport {
	t.Helper()
	report, err := index.Expire()
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	checkScanned(t, report.Scanned, index.Config().MaxScan)
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func sortedIDs(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func wantIDs(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(sortedIDs(got), sortedIDs(want)) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewIndexReportsEmptyState(t *testing.T) {
	index := impl.NewAlertSuppressionIndex(testConfig())
	if got := index.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := index.Revision(); got != 0 {
		t.Fatalf("Revision() = %d, want 0", got)
	}
	if got := index.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0", got)
	}
	if got := index.FingerprintCount(); got != 0 {
		t.Fatalf("FingerprintCount() = %d, want 0", got)
	}
	if got := index.Fingerprints(); len(got) != 0 {
		t.Fatalf("Fingerprints() = %v, want none", got)
	}
	if got := index.Active(); len(got) != 0 {
		t.Fatalf("Active() = %v, want none", got)
	}
	if got := index.Suppressed(); len(got) != 0 {
		t.Fatalf("Suppressed() = %v, want none", got)
	}
	if got := index.Silenced(); len(got) != 0 {
		t.Fatalf("Silenced() = %v, want none", got)
	}
	if got := index.PendingExpiry(); got != 0 {
		t.Fatalf("PendingExpiry() = %d, want 0", got)
	}
	if view, ok := index.Alert("f1"); ok || view.Fingerprint != "" {
		t.Fatalf("Alert(f1) = %+v/%v, want an unknown fingerprint", view, ok)
	}
	if got, ok := index.Reports("f1"); ok || got != 0 {
		t.Fatalf("Reports(f1) = %d/%v, want a miss", got, ok)
	}
	if view, ok := index.Suppression("f1"); ok || view.Fingerprint != "" {
		t.Fatalf("Suppression(f1) = %+v/%v, want no window", view, ok)
	}
	if got, ok := index.Remaining("f1"); ok || got != 0 {
		t.Fatalf("Remaining(f1) = %d/%v, want no window", got, ok)
	}
	if plan, ok := index.Silence(1); ok || plan.Fingerprint != "" {
		t.Fatalf("Silence(1) = %+v/%v, want no plan", plan, ok)
	}
	if got := index.SilenceCount(); got != 0 {
		t.Fatalf("SilenceCount() = %d, want 0", got)
	}
	if got := index.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := index.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := index.LastAlert(); got != (impl.AlertReceipt{}) {
		t.Fatalf("LastAlert() = %+v, want zero", got)
	}
	if got := index.LastAck(); got != (impl.AckReport{}) {
		t.Fatalf("LastAck() = %+v, want zero", got)
	}
	if got := index.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if got := index.LastSilence(); got != (impl.SilenceReport{}) {
		t.Fatalf("LastSilence() = %+v, want zero", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate() on an empty index: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	index := newIndex(t)
	mustFire(t, index, "f1")
	if got := index.Revision(); got != 1 {
		t.Fatalf("Revision() = %d, want 1", got)
	}
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxFingerprints = 0 },
		func(c *impl.Config) { c.WindowTicks = 0 },
		func(c *impl.Config) { c.MaxSilenceTicks = 0 },
		func(c *impl.Config) { c.MaxSilences = 0 },
		func(c *impl.Config) { c.MaxSweep = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := index.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := index.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := index.Revision(); got != 1 {
		t.Fatalf("Revision() after rejected bounds = %d, want 1", got)
	}
	if got := index.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsTighterAndWiderBounds(t *testing.T) {
	index := newIndex(t)
	tight := impl.Config{
		MaxFingerprints: 20,
		WindowTicks:     3,
		MaxSilenceTicks: 5,
		MaxSilences:     2,
		MaxSweep:        4,
		MaxScan:         16,
	}
	if err := index.Configure(tight); err != nil {
		t.Fatalf("Configure(%+v): %v", tight, err)
	}
	if got := index.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	wide := impl.Config{
		MaxFingerprints: 80,
		WindowTicks:     10,
		MaxSilenceTicks: 20,
		MaxSilences:     8,
		MaxSweep:        16,
		MaxScan:         48,
	}
	if err := index.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	clock := mustClock(t, index, 2)
	if clock != (impl.ClockView{Clock: 2, Revision: 1}) {
		t.Fatalf("AdvanceClock(2) = %+v, want clock 2 at revision 1", clock)
	}
	receipt := mustFire(t, index, "f1")
	receipt.Scanned = 0
	if receipt != (impl.AlertReceipt{Fingerprint: "f1", Reported: true, Converged: false, Silenced: false, Reports: 1, Remaining: 3, Revision: 2}) {
		t.Fatalf("Fire(f1) = %+v, want a report with three ticks left", receipt)
	}
	if got := index.Clock(); got != 2 {
		t.Fatalf("Clock() = %d, want 2", got)
	}
	stats := index.Stats()
	if stats.Fired != 1 || stats.Reported != 1 || stats.Clock != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one report at clock 2", stats)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFireConvergesInsideWindow(t *testing.T) {
	index := newIndex(t)
	mustClock(t, index, 2)
	first := mustFire(t, index, "f1")
	first.Scanned = 0
	if first != (impl.AlertReceipt{Fingerprint: "f1", Reported: true, Converged: false, Silenced: false, Reports: 1, Remaining: 5, Revision: 2}) {
		t.Fatalf("Fire(f1) = %+v, want the first report at revision 2", first)
	}
	second := mustFire(t, index, "f1")
	second.Scanned = 0
	if second != (impl.AlertReceipt{Fingerprint: "f1", Reported: false, Converged: true, Silenced: false, Reports: 1, Remaining: 5, Revision: 3}) {
		t.Fatalf("Fire(f1) again = %+v, want one convergence at revision 3", second)
	}
	mustFire(t, index, "f2")
	wantIDs(t, "Active()", index.Active(), []string{"f1", "f2"})
	wantIDs(t, "Suppressed()", index.Suppressed(), []string{"f1", "f2"})
	wantIDs(t, "Fingerprints()", index.Fingerprints(), []string{"f1", "f2"})
	if got, ok := index.Reports("f1"); !ok || got != 1 {
		t.Fatalf("Reports(f1) = %d/%v, want 1", got, ok)
	}
	wantView := impl.AlertView{
		Fingerprint:   "f1",
		Active:        true,
		Reports:       1,
		Converges:     1,
		Since:         2,
		Until:         7,
		SilencedUntil: 0,
		Revision:      3,
	}
	if got, ok := index.Alert("f1"); !ok || got != wantView {
		t.Fatalf("Alert(f1) = %+v/%v, want %+v", got, ok, wantView)
	}
	if got, ok := index.Suppression("f1"); !ok || got != (impl.SuppressionView{Fingerprint: "f1", Until: 7, Remaining: 5}) {
		t.Fatalf("Suppression(f1) = %+v/%v, want the five-tick window", got, ok)
	}
	if got, ok := index.Remaining("f1"); !ok || got != 5 {
		t.Fatalf("Remaining(f1) = %d/%v, want 5", got, ok)
	}
	lastAlert := index.LastAlert()
	lastAlert.Scanned = 0
	if lastAlert != second {
		t.Fatalf("LastAlert() = %+v, want %+v", lastAlert, second)
	}
	stats := index.Stats()
	if stats.Fired != 3 || stats.Reported != 2 || stats.Converged != 1 || stats.Active != 2 || stats.Suppressed != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three alerts and one convergence", stats)
	}
	if got := index.Summary(); got != (impl.Summary{Fingerprints: 2, Active: 2, Suppressed: 2, Silenced: 0, PendingExpiry: 0, Clock: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two suppressed fingerprints", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWindowExpiryReportsAgain(t *testing.T) {
	index := newIndex(t)
	mustClock(t, index, 2)
	mustFire(t, index, "f1")
	mustFire(t, index, "f1")
	mustClock(t, index, 6)
	third := mustFire(t, index, "f1")
	third.Scanned = 0
	if third != (impl.AlertReceipt{Fingerprint: "f1", Reported: true, Converged: false, Silenced: false, Reports: 2, Remaining: 5, Revision: 5}) {
		t.Fatalf("Fire(f1) after the window = %+v, want a second report at revision 5", third)
	}
	if got, ok := index.Alert("f1"); !ok || got.Reports != 2 || got.Converges != 1 || got.Since != 8 || got.Until != 13 || got.Revision != 5 {
		t.Fatalf("Alert(f1) = %+v/%v, want the window restarted at clock 8", got, ok)
	}
	stats := index.Stats()
	if stats.Fired != 3 || stats.Reported != 2 || stats.Converged != 1 || stats.Clock != 8 {
		t.Fatalf("Stats() = %+v, want two reports and one convergence", stats)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAckClearsActiveAlert(t *testing.T) {
	index := newIndex(t)
	mustClock(t, index, 2)
	mustFire(t, index, "f1")
	report := mustAck(t, index, "f1")
	report.Scanned = 0
	if report != (impl.AckReport{Fingerprint: "f1", Reports: 1, Converges: 0, Revision: 3}) {
		t.Fatalf("Ack(f1) = %+v, want the resolved alert at revision 3", report)
	}
	if got, ok := index.Alert("f1"); !ok || got.Active {
		t.Fatalf("Alert(f1) after Ack = %+v/%v, want it resolved", got, ok)
	}
	if got := index.Active(); len(got) != 0 {
		t.Fatalf("Active() after Ack = %v, want none", got)
	}
	if _, err := index.Ack("f1"); !errors.Is(err, impl.ErrNoActiveAlert) {
		t.Fatalf("repeated Ack = %v, want ErrNoActiveAlert", err)
	}
	stats := index.Stats()
	if stats.Acked != 1 || stats.Rejected != 1 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v, want one ack and one rejection", stats)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireSweepsEndedWindows(t *testing.T) {
	index := newIndex(t)
	mustClock(t, index, 2)
	mustFire(t, index, "f1")
	mustFire(t, index, "f2")
	mustClock(t, index, 6)
	if got := index.PendingExpiry(); got != 2 {
		t.Fatalf("PendingExpiry() = %d, want 2", got)
	}
	report := mustExpire(t, index)
	report.Scanned = 0
	if report != (impl.ExpireReport{Expired: 2, Remaining: 0, Clock: 8, Revision: 5}) {
		t.Fatalf("Expire() = %+v, want two windows dropped at revision 5", report)
	}
	if got := index.Suppressed(); len(got) != 0 {
		t.Fatalf("Suppressed() after Expire = %v, want none", got)
	}
	wantIDs(t, "Active() after Expire", index.Active(), []string{"f1", "f2"})
	if got := index.PendingExpiry(); got != 0 {
		t.Fatalf("PendingExpiry() after Expire = %d, want 0", got)
	}
	again := mustExpire(t, index)
	again.Scanned = 0
	if again != (impl.ExpireReport{Expired: 0, Remaining: 0, Clock: 8, Revision: 5}) {
		t.Fatalf("second Expire = %+v, want no change at revision 5", again)
	}
	if got := index.Stats().Expired; got != 2 {
		t.Fatalf("Stats().Expired = %d, want 2", got)
	}
	if got := index.Summary(); got != (impl.Summary{Fingerprints: 2, Active: 2, Suppressed: 0, Silenced: 0, PendingExpiry: 0, Clock: 8, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want two active alerts without windows", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndUnknownFingerprints(t *testing.T) {
	index := newIndex(t)
	if _, err := index.Fire(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Fire with an empty fingerprint = %v, want ErrArgument", err)
	}
	if _, err := index.AdvanceClock(0); !errors.Is(err, impl.ErrClock) {
		t.Fatalf("AdvanceClock(0) = %v, want ErrClock", err)
	}
	if _, err := index.Ack("ghost"); !errors.Is(err, impl.ErrUnknownFingerprint) {
		t.Fatalf("Ack of an unknown fingerprint = %v, want ErrUnknownFingerprint", err)
	}
	if _, err := index.CommitSilence(77); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("CommitSilence(77) = %v, want ErrPlanNotFound", err)
	}
	if err := index.AbortSilence(77); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("AbortSilence(77) = %v, want ErrPlanNotFound", err)
	}
	if got := index.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := index.Revision(); got != 0 {
		t.Fatalf("Revision() = %d, want 0", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSilencePlanAndRepeatedAck(t *testing.T) {
	index := newIndex(t)
	mustClock(t, index, 2)
	mustFire(t, index, "f1")
	plan, err := index.BeginSilence("f1", 3)
	if err != nil {
		t.Fatalf("BeginSilence(f1, 3): %v", err)
	}
	if plan != (impl.SilencePlan{ID: 1, Fingerprint: "f1", Until: 5, Revision: 2}) {
		t.Fatalf("BeginSilence(f1, 3) = %+v, want until clock 5 at revision 2", plan)
	}
	if got := index.Revision(); got != 2 {
		t.Fatalf("Revision() after Begin = %d, want 2", got)
	}
	if got := index.SilenceCount(); got != 1 {
		t.Fatalf("SilenceCount() = %d, want 1", got)
	}
	if got, ok := index.Silence(plan.ID); !ok || got != plan {
		t.Fatalf("Silence(1) = %+v/%v, want the open plan", got, ok)
	}
	report, err := index.CommitSilence(plan.ID)
	if err != nil {
		t.Fatalf("CommitSilence(%d): %v", plan.ID, err)
	}
	if report != (impl.SilenceReport{ID: 1, Fingerprint: "f1", Until: 5, Committed: true, Revision: 3}) {
		t.Fatalf("CommitSilence(1) = %+v, want the silence at revision 3", report)
	}
	wantIDs(t, "Silenced()", index.Silenced(), []string{"f1"})
	if _, err := index.CommitSilence(plan.ID); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("repeated CommitSilence = %v, want ErrPlanNotFound", err)
	}
	mustAck(t, index, "f1")
	if _, err := index.Ack("f1"); !errors.Is(err, impl.ErrNoActiveAlert) {
		t.Fatalf("repeated Ack = %v, want ErrNoActiveAlert", err)
	}
	stats := index.Stats()
	if stats.Silences != 1 || stats.Acked != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one silence and one ack", stats)
	}
	lastSilence := index.LastSilence()
	if lastSilence != report {
		t.Fatalf("LastSilence() = %+v, want %+v", lastSilence, report)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSilenceConvergesNewAlerts(t *testing.T) {
	index := newIndex(t)
	mustClock(t, index, 2)
	mustFire(t, index, "f1")
	plan, err := index.BeginSilence("f1", 4)
	if err != nil {
		t.Fatalf("BeginSilence(f1, 4): %v", err)
	}
	if _, err := index.CommitSilence(plan.ID); err != nil {
		t.Fatalf("CommitSilence(%d): %v", plan.ID, err)
	}
	if _, err := index.BeginSilence("f1", 2); !errors.Is(err, impl.ErrSilenceActive) {
		t.Fatalf("BeginSilence on a silenced fingerprint = %v, want ErrSilenceActive", err)
	}
	receipt := mustFire(t, index, "f1")
	receipt.Scanned = 0
	if receipt != (impl.AlertReceipt{Fingerprint: "f1", Reported: false, Converged: true, Silenced: true, Reports: 1, Remaining: 4, Revision: 4}) {
		t.Fatalf("Fire(f1) while silenced = %+v, want a silent convergence at revision 4", receipt)
	}
	stats := index.Stats()
	if stats.Rejected != 1 || stats.Converged != 1 || stats.Silences != 1 {
		t.Fatalf("Stats() = %+v, want one rejection and one convergence", stats)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFingerprintQuotaRejectsExtra(t *testing.T) {
	cfg := testConfig()
	cfg.MaxFingerprints = 3
	index := impl.NewAlertSuppressionIndex(cfg)
	for _, fingerprint := range []string{"f1", "f2", "f3"} {
		mustFire(t, index, fingerprint)
	}
	if _, err := index.Fire("f4"); !errors.Is(err, impl.ErrFingerprintLimit) {
		t.Fatalf("Fire past the fingerprint budget = %v, want ErrFingerprintLimit", err)
	}
	if got := index.FingerprintCount(); got != 3 {
		t.Fatalf("FingerprintCount() = %d, want 3", got)
	}
	if got := index.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSilenceQuotaAndLength(t *testing.T) {
	cfg := testConfig()
	cfg.MaxSilences = 2
	cfg.MaxSilenceTicks = 2
	index := impl.NewAlertSuppressionIndex(cfg)
	mustClock(t, index, 2)
	mustFire(t, index, "f1")
	mustFire(t, index, "f2")
	first, err := index.BeginSilence("f1", 2)
	if err != nil {
		t.Fatalf("BeginSilence(f1, 2): %v", err)
	}
	if _, err := index.BeginSilence("f2", 2); err != nil {
		t.Fatalf("BeginSilence(f2, 2): %v", err)
	}
	if _, err := index.BeginSilence("f1", 1); !errors.Is(err, impl.ErrSilenceLimit) {
		t.Fatalf("BeginSilence past the silence budget = %v, want ErrSilenceLimit", err)
	}
	if _, err := index.BeginSilence("f1", 3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginSilence past the length budget = %v, want ErrArgument", err)
	}
	if err := index.AbortSilence(first.ID); err != nil {
		t.Fatalf("AbortSilence(%d): %v", first.ID, err)
	}
	if _, err := index.BeginSilence("f1", 2); err != nil {
		t.Fatalf("BeginSilence after Abort: %v", err)
	}
	if got := index.SilenceCount(); got != 2 {
		t.Fatalf("SilenceCount() = %d, want 2", got)
	}
	if got := index.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsIndex(t *testing.T) {
	source := newIndex(t)
	mustClock(t, source, 2)
	mustFire(t, source, "f1")
	mustFire(t, source, "f1")
	mustFire(t, source, "f2")
	mustFire(t, source, "f3")
	plan, err := source.BeginSilence("f3", 4)
	if err != nil {
		t.Fatalf("BeginSilence(f3, 4): %v", err)
	}
	if _, err := source.CommitSilence(plan.ID); err != nil {
		t.Fatalf("CommitSilence(%d): %v", plan.ID, err)
	}
	mustClock(t, source, 3)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewAlertSuppressionIndex(impl.Config{
		MaxFingerprints: 80,
		WindowTicks:     10,
		MaxSilenceTicks: 20,
		MaxSilences:     8,
		MaxSweep:        16,
		MaxScan:         48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Revision(); got != 7 {
		t.Fatalf("Revision() after restore = %d, want 7", got)
	}
	if got := fresh.Clock(); got != 5 {
		t.Fatalf("Clock() after restore = %d, want 5", got)
	}
	if got := fresh.FingerprintCount(); got != 3 {
		t.Fatalf("FingerprintCount() after restore = %d, want 3", got)
	}
	if got, ok := fresh.Reports("f1"); !ok || got != 1 {
		t.Fatalf("Reports(f1) after restore = %d/%v, want 1", got, ok)
	}
	wantView := impl.AlertView{
		Fingerprint:   "f1",
		Active:        true,
		Reports:       1,
		Converges:     1,
		Since:         2,
		Until:         7,
		SilencedUntil: 0,
		Revision:      3,
	}
	if got, ok := fresh.Alert("f1"); !ok || got != wantView {
		t.Fatalf("Alert(f1) after restore = %+v/%v, want %+v", got, ok, wantView)
	}
	if got, ok := fresh.Alert("f3"); !ok || got.SilencedUntil != 6 {
		t.Fatalf("Alert(f3) after restore = %+v/%v, want the silence until clock 6", got, ok)
	}
	wantIDs(t, "Silenced() after restore", fresh.Silenced(), []string{"f3"})
	if got := fresh.SilenceCount(); got != 0 {
		t.Fatalf("SilenceCount() after restore = %d, want 0", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Reported != 3 || stats.Converged != 1 || stats.Silences != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	mustClock(t, fresh, 4)
	receipt := mustFire(t, fresh, "f1")
	receipt.Scanned = 0
	if receipt != (impl.AlertReceipt{Fingerprint: "f1", Reported: true, Converged: false, Silenced: false, Reports: 2, Remaining: 5, Revision: 9}) {
		t.Fatalf("Fire(f1) after restore = %+v, want a new report at clock 9", receipt)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	index := newIndex(t)
	mustClock(t, index, 2)
	mustFire(t, index, "f1")
	data, err := index.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-suppression-snapshot"), data[:len(data)/2]} {
		if err := index.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := index.Revision(); got != 2 {
			t.Fatalf("Revision() after rejected payload %d = %d, want 2", i, got)
		}
		if got := index.Clock(); got != 2 {
			t.Fatalf("Clock() after rejected payload %d = %d, want 2", i, got)
		}
		if got, ok := index.Reports("f1"); !ok || got != 1 {
			t.Fatalf("Reports(f1) after rejected payload %d = %d/%v, want 1", i, got, ok)
		}
	}
	if got := index.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAlertsOnDistinctFingerprints(t *testing.T) {
	index := newIndex(t)
	mustClock(t, index, 2)
	const fingerprints = 20
	var wg sync.WaitGroup
	failures := make(chan error, fingerprints)
	for i := 0; i < fingerprints; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := index.Fire(fmt.Sprintf("f%02d", id)); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Fire: %v", err)
	}
	if got := index.FingerprintCount(); got != fingerprints {
		t.Fatalf("FingerprintCount() = %d, want %d", got, fingerprints)
	}
	if got := index.Stats().Reported; got != fingerprints {
		t.Fatalf("Stats().Reported = %d, want %d", got, fingerprints)
	}
	if got := index.Revision(); got != 21 {
		t.Fatalf("Revision() = %d, want 21", got)
	}
	for i := 0; i < fingerprints; i++ {
		fingerprint := fmt.Sprintf("f%02d", i)
		if got, ok := index.Reports(fingerprint); !ok || got != 1 {
			t.Fatalf("Reports(%s) = %d/%v, want 1", fingerprint, got, ok)
		}
	}
	if err := index.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

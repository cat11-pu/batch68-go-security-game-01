package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-clock-drift-calibration"
)

func testDriftConfig() impl.Config {
	return impl.Config{
		MaxClients: 4,
		MaxWindow:  3,
		MaxScan:    16,
	}
}

func newDrift(t *testing.T) *impl.ClockDriftCalibrator {
	t.Helper()
	return impl.NewClockDriftCalibrator(testDriftConfig())
}

func registerClient(t *testing.T, calibrator *impl.ClockDriftCalibrator, client string) impl.ClientView {
	t.Helper()
	view, err := calibrator.RegisterClient(client)
	if err != nil {
		t.Fatalf("RegisterClient(%s): %v", client, err)
	}
	return view
}

func sampleRound(t *testing.T, calibrator *impl.ClockDriftCalibrator, client string, sent, recv uint64) impl.SampleReceipt {
	t.Helper()
	receipt, err := calibrator.Sample(client, sent, recv)
	if err != nil {
		t.Fatalf("Sample(%s, %d, %d): %v", client, sent, recv, err)
	}
	checkDriftScan(t, receipt.Scanned, calibrator.Config().MaxScan)
	return receipt
}

func estimateOffset(t *testing.T, calibrator *impl.ClockDriftCalibrator, client string) impl.EstimateReceipt {
	t.Helper()
	receipt, err := calibrator.Estimate(client)
	if err != nil {
		t.Fatalf("Estimate(%s): %v", client, err)
	}
	checkDriftScan(t, receipt.Scanned, calibrator.Config().MaxScan)
	return receipt
}

func checkDriftScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d samples, want between 1 and %d", scanned, max)
	}
}

func wantDriftStrings(t *testing.T, what string, got, want []string) {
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

func wantDriftSamples(t *testing.T, what string, got, want []impl.SampleView) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func TestNewCalibratorReportsEmptyState(t *testing.T) {
	calibrator := impl.NewClockDriftCalibrator(testDriftConfig())
	if got := calibrator.Config(); got != testDriftConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDriftConfig())
	}
	if got := calibrator.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := calibrator.ReplaceEpoch(); got != 0 {
		t.Fatalf("ReplaceEpoch() = %d, want 0", got)
	}
	if got := calibrator.ClientCount(); got != 0 {
		t.Fatalf("ClientCount() = %d, want 0", got)
	}
	wantDriftStrings(t, "Clients()", calibrator.Clients(), nil)
	if view, ok := calibrator.Client("c-1"); ok || view.Client != "" {
		t.Fatalf("Client(c-1) = %+v/%v, want no client", view, ok)
	}
	wantDriftSamples(t, "Samples(c-1)", calibrator.Samples("c-1"), nil)
	if got := calibrator.SampleCount("c-1"); got != 0 {
		t.Fatalf("SampleCount(c-1) = %d, want 0", got)
	}
	if got := calibrator.WindowSerial("c-1"); got != 0 {
		t.Fatalf("WindowSerial(c-1) = %d, want 0", got)
	}
	if view, ok := calibrator.Offset("c-1"); ok || view.Valid {
		t.Fatalf("Offset(c-1) = %+v/%v, want no offset", view, ok)
	}
	if view, ok := calibrator.OpenEstimate(); ok || view.Client != "" {
		t.Fatalf("OpenEstimate() = %+v/%v, want no estimate", view, ok)
	}
	if got := calibrator.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := calibrator.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := calibrator.LastSample(); got != (impl.SampleReceipt{}) {
		t.Fatalf("LastSample() = %+v, want zero", got)
	}
	if got := calibrator.LastEstimate(); got != (impl.EstimateReceipt{}) {
		t.Fatalf("LastEstimate() = %+v, want zero", got)
	}
	if got := calibrator.LastReplace(); got != (impl.ReplaceReceipt{}) {
		t.Fatalf("LastReplace() = %+v, want zero", got)
	}
	if got := calibrator.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if _, err := calibrator.Estimate("c-1"); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("Estimate for an unknown client = %v, want ErrUnknownClient", err)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate() on an empty calibrator: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	calibrator := newDrift(t)
	registerClient(t, calibrator, "c-1")
	registerClient(t, calibrator, "c-2")
	tight := testDriftConfig()
	tight.MaxClients = 1
	if err := calibrator.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the client count = %v, want ErrConfig", err)
	}
	if err := calibrator.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := calibrator.Configure(impl.Config{MaxClients: 4, MaxWindow: 3, MaxScan: -1}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if got := calibrator.Config(); got != testDriftConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxClients: 5, MaxWindow: 4, MaxScan: 40}
	if err := calibrator.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := calibrator.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	registerClient(t, calibrator, "c-3")
	sampleRound(t, calibrator, "c-3", 100, 110)
	sampleRound(t, calibrator, "c-3", 100, 120)
	sampleRound(t, calibrator, "c-3", 100, 130)
	shrunk := wide
	shrunk.MaxWindow = 2
	if err := calibrator.Configure(shrunk); err != nil {
		t.Fatalf("Configure with a smaller window ceiling = %v, want it accepted", err)
	}
	if got := calibrator.Config(); got != shrunk {
		t.Fatalf("Config() = %+v, want %+v", got, shrunk)
	}
	if got := calibrator.SampleCount("c-3"); got != 3 {
		t.Fatalf("SampleCount(c-3) after the shrink = %d, want the three samples kept", got)
	}
	sampleRound(t, calibrator, "c-3", 100, 140)
	if got := calibrator.SampleCount("c-3"); got != 2 {
		t.Fatalf("SampleCount(c-3) after the next sample = %d, want the window trimmed to 2", got)
	}
	stats := calibrator.Stats()
	if stats.Registered != 3 || stats.Samples != 4 || stats.Rejected != 3 || stats.ClientsHeld != 3 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want three clients, four samples and three rejections", stats)
	}
	if got := calibrator.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterClientBuildsBoundedWindow(t *testing.T) {
	calibrator := newDrift(t)
	first := registerClient(t, calibrator, "c-1")
	if first != (impl.ClientView{Client: "c-1", Revision: 1}) {
		t.Fatalf("RegisterClient(c-1) = %+v, want an empty window at revision 1", first)
	}
	registerClient(t, calibrator, "c-2")
	if _, err := calibrator.RegisterClient("c-1"); !errors.Is(err, impl.ErrDuplicateClient) {
		t.Fatalf("repeated RegisterClient = %v, want ErrDuplicateClient", err)
	}
	if _, err := calibrator.RegisterClient(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClient with an empty client = %v, want ErrArgument", err)
	}
	if got := calibrator.ClientCount(); got != 2 {
		t.Fatalf("ClientCount() = %d, want 2", got)
	}
	wantDriftStrings(t, "Clients()", calibrator.Clients(), []string{"c-1", "c-2"})
	receipt := sampleRound(t, calibrator, "c-1", 100, 150)
	receipt.Scanned = 0
	if receipt != (impl.SampleReceipt{Client: "c-1", Seq: 1, Sent: 100, Recv: 150, Samples: 1, WindowSerial: 1, Revision: 3}) {
		t.Fatalf("Sample(c-1, 100, 150) = %+v, want the first sample at revision 3", receipt)
	}
	sampleRound(t, calibrator, "c-1", 200, 240)
	sampleRound(t, calibrator, "c-1", 300, 330)
	fourth := sampleRound(t, calibrator, "c-1", 400, 450)
	fourth.Scanned = 0
	if fourth != (impl.SampleReceipt{Client: "c-1", Seq: 4, Sent: 400, Recv: 450, Samples: 3, WindowSerial: 4, Revision: 6}) {
		t.Fatalf("fourth Sample = %+v, want the window capped at three", fourth)
	}
	wantDriftSamples(t, "Samples(c-1)", calibrator.Samples("c-1"), []impl.SampleView{
		{Client: "c-1", Seq: 2, Sent: 200, Recv: 240},
		{Client: "c-1", Seq: 3, Sent: 300, Recv: 330},
		{Client: "c-1", Seq: 4, Sent: 400, Recv: 450},
	})
	if got := calibrator.SampleCount("c-1"); got != 3 {
		t.Fatalf("SampleCount(c-1) = %d, want 3", got)
	}
	if got := calibrator.WindowSerial("c-1"); got != 4 {
		t.Fatalf("WindowSerial(c-1) = %d, want 4", got)
	}
	view, ok := calibrator.Client("c-1")
	if !ok {
		t.Fatalf("Client(c-1) reported no client")
	}
	view.Revision = 0
	if view != (impl.ClientView{Client: "c-1", Samples: 3, WindowSerial: 4}) {
		t.Fatalf("Client(c-1) = %+v, want the three-sample window", view)
	}
	stats := calibrator.Stats()
	if stats.Registered != 2 || stats.Samples != 4 || stats.Rejected != 2 || stats.ClientsHeld != 2 || stats.SamplesHeld != 3 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two clients and three retained samples", stats)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEstimatePicksLowestLatencySample(t *testing.T) {
	calibrator := newDrift(t)
	registerClient(t, calibrator, "c-1")
	sampleRound(t, calibrator, "c-1", 100, 150)
	sampleRound(t, calibrator, "c-1", 200, 190)
	sampleRound(t, calibrator, "c-1", 300, 340)
	receipt := estimateOffset(t, calibrator, "c-1")
	receipt.Scanned = 0
	if receipt != (impl.EstimateReceipt{Client: "c-1", Offset: -10, Latency: 10, Sample: 2, Samples: 3, WindowSerial: 3, Revision: 5}) {
		t.Fatalf("Estimate(c-1) = %+v, want the tightest round trip at revision 5", receipt)
	}
	if got := calibrator.LastEstimate(); got != (impl.EstimateReceipt{Client: "c-1", Offset: -10, Latency: 10, Sample: 2, Samples: 3, WindowSerial: 3, Scanned: 3, Revision: 5}) {
		t.Fatalf("LastEstimate() = %+v, want the accepted estimate", got)
	}
	if view, ok := calibrator.Offset("c-1"); !ok || view != (impl.OffsetView{Client: "c-1", Offset: -10, Latency: 10, WindowSerial: 3, Valid: true}) {
		t.Fatalf("Offset(c-1) = %+v/%v, want the calibrated offset", view, ok)
	}
	again := estimateOffset(t, calibrator, "c-1")
	again.Scanned = 0
	if again != (impl.EstimateReceipt{Client: "c-1", Offset: -10, Latency: 10, Sample: 2, Samples: 3, WindowSerial: 3, Revision: 6}) {
		t.Fatalf("second Estimate(c-1) = %+v, want the same offset at revision 6", again)
	}
	stats := calibrator.Stats()
	if stats.Estimates != 2 || stats.Rejected != 0 || stats.Scanned != 3 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two estimates over the three-sample window", stats)
	}
	if got := calibrator.Summary(); got != (impl.Summary{Clients: 1, Samples: 3, Estimated: 1, Epoch: 0, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one estimated client", got)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseEstimateCommitsAndAborts(t *testing.T) {
	calibrator := newDrift(t)
	registerClient(t, calibrator, "c-1")
	sampleRound(t, calibrator, "c-1", 100, 120)
	sampleRound(t, calibrator, "c-1", 100, 140)
	view, err := calibrator.BeginEstimate("c-1")
	if err != nil {
		t.Fatalf("BeginEstimate(c-1): %v", err)
	}
	checkDriftScan(t, view.Scanned, calibrator.Config().MaxScan)
	view.Scanned = 0
	if view != (impl.EstimateView{Client: "c-1", Offset: 20, Latency: 20, Sample: 1, Samples: 2, WindowSerial: 2, Revision: 4}) {
		t.Fatalf("BeginEstimate(c-1) = %+v, want the captured projection at revision 4", view)
	}
	if got, ok := calibrator.OpenEstimate(); !ok || got != view {
		t.Fatalf("OpenEstimate() = %+v/%v, want the open estimate", got, ok)
	}
	report, err := calibrator.CommitEstimate("c-1")
	if err != nil {
		t.Fatalf("CommitEstimate(c-1): %v", err)
	}
	checkDriftScan(t, report.Scanned, calibrator.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.EstimateReport{Client: "c-1", Offset: 20, Latency: 20, Sample: 1, Samples: 2, WindowSerial: 2, Committed: true, Revision: 5}) {
		t.Fatalf("CommitEstimate(c-1) = %+v, want the offset committed at revision 5", report)
	}
	if got, ok := calibrator.OpenEstimate(); ok || got.Client != "" {
		t.Fatalf("OpenEstimate() after commit = %+v/%v, want no estimate", got, ok)
	}
	if got, ok := calibrator.Offset("c-1"); !ok || !got.Valid || got.Offset != 20 {
		t.Fatalf("Offset(c-1) = %+v/%v, want the committed offset", got, ok)
	}
	second, err := calibrator.BeginEstimate("c-1")
	if err != nil {
		t.Fatalf("BeginEstimate(c-1) again: %v", err)
	}
	if second.Revision != 6 || second.WindowSerial != 2 {
		t.Fatalf("second BeginEstimate = %+v, want revision 6 on the same window", second)
	}
	aborted, err := calibrator.AbortEstimate("c-1")
	if err != nil {
		t.Fatalf("AbortEstimate(c-1): %v", err)
	}
	checkDriftScan(t, aborted.Scanned, calibrator.Config().MaxScan)
	aborted.Scanned = 0
	if aborted != (impl.EstimateReport{Client: "c-1", Offset: 20, Latency: 20, Sample: 1, Samples: 2, WindowSerial: 2, Aborted: true, Revision: 7}) {
		t.Fatalf("AbortEstimate(c-1) = %+v, want the estimate aborted at revision 7", aborted)
	}
	if got, ok := calibrator.Offset("c-1"); !ok || !got.Valid || got.Offset != 20 || got.WindowSerial != 2 {
		t.Fatalf("Offset(c-1) after the abort = %+v/%v, want the committed offset kept", got, ok)
	}
	stats := calibrator.Stats()
	if stats.Begins != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Estimates != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one committed and one aborted estimate", stats)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReplaceSamplesResetsWindow(t *testing.T) {
	calibrator := newDrift(t)
	registerClient(t, calibrator, "c-1")
	sampleRound(t, calibrator, "c-1", 100, 120)
	sampleRound(t, calibrator, "c-1", 110, 150)
	report, err := calibrator.ReplaceSamples("c-1", impl.SamplePair{Sent: 100, Recv: 140}, impl.SamplePair{Sent: 200, Recv: 230})
	if err != nil {
		t.Fatalf("ReplaceSamples(c-1): %v", err)
	}
	checkDriftScan(t, report.Scanned, calibrator.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.ReplaceReceipt{Client: "c-1", Samples: 2, WindowSerial: 3, Revision: 4}) {
		t.Fatalf("ReplaceSamples(c-1) = %+v, want two fresh samples at revision 4", report)
	}
	if got := calibrator.LastReplace(); got != (impl.ReplaceReceipt{Client: "c-1", Samples: 2, WindowSerial: 3, Scanned: 2, Revision: 4}) {
		t.Fatalf("LastReplace() = %+v, want the accepted replacement", got)
	}
	wantDriftSamples(t, "Samples(c-1)", calibrator.Samples("c-1"), []impl.SampleView{
		{Client: "c-1", Seq: 1, Sent: 100, Recv: 140},
		{Client: "c-1", Seq: 2, Sent: 200, Recv: 230},
	})
	if got := calibrator.SampleCount("c-1"); got != 2 {
		t.Fatalf("SampleCount(c-1) = %d, want 2", got)
	}
	if got := calibrator.WindowSerial("c-1"); got != 3 {
		t.Fatalf("WindowSerial(c-1) = %d, want 3", got)
	}
	if got := calibrator.ReplaceEpoch(); got != 1 {
		t.Fatalf("ReplaceEpoch() = %d, want 1", got)
	}
	receipt := estimateOffset(t, calibrator, "c-1")
	receipt.Scanned = 0
	if receipt != (impl.EstimateReceipt{Client: "c-1", Offset: 30, Latency: 30, Sample: 2, Samples: 2, WindowSerial: 3, Revision: 5}) {
		t.Fatalf("Estimate(c-1) after the replacement = %+v, want the replaced window at revision 5", receipt)
	}
	stats := calibrator.Stats()
	if stats.Samples != 2 || stats.Replaces != 1 || stats.Estimates != 1 || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one replacement and one estimate", stats)
	}
	if got := calibrator.Summary(); got != (impl.Summary{Clients: 1, Samples: 2, Estimated: 1, Epoch: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one replacement epoch", got)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireBeforeDropsOldSamples(t *testing.T) {
	calibrator := newDrift(t)
	registerClient(t, calibrator, "c-1")
	sampleRound(t, calibrator, "c-1", 100, 110)
	sampleRound(t, calibrator, "c-1", 200, 230)
	sampleRound(t, calibrator, "c-1", 300, 320)
	report, err := calibrator.ExpireBefore("c-1", 3)
	if err != nil {
		t.Fatalf("ExpireBefore(c-1, 3): %v", err)
	}
	checkDriftScan(t, report.Scanned, calibrator.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.ExpireReport{Client: "c-1", Frontier: 3, Dropped: 2, Kept: 1, Revision: 5}) {
		t.Fatalf("ExpireBefore(c-1, 3) = %+v, want two old samples dropped at revision 5", report)
	}
	if got := calibrator.LastExpire(); got != (impl.ExpireReport{Client: "c-1", Frontier: 3, Dropped: 2, Kept: 1, Scanned: 3, Revision: 5}) {
		t.Fatalf("LastExpire() = %+v, want the accepted expiry pass", got)
	}
	wantDriftSamples(t, "Samples(c-1)", calibrator.Samples("c-1"), []impl.SampleView{
		{Client: "c-1", Seq: 3, Sent: 300, Recv: 320},
	})
	if got := calibrator.WindowSerial("c-1"); got != 4 {
		t.Fatalf("WindowSerial(c-1) = %d, want 4", got)
	}
	receipt := estimateOffset(t, calibrator, "c-1")
	receipt.Scanned = 0
	if receipt != (impl.EstimateReceipt{Client: "c-1", Offset: 20, Latency: 20, Sample: 3, Samples: 1, WindowSerial: 4, Revision: 6}) {
		t.Fatalf("Estimate(c-1) after the expiry = %+v, want the surviving sample at revision 6", receipt)
	}
	last, err := calibrator.ExpireBefore("c-1", 4)
	if err != nil {
		t.Fatalf("ExpireBefore(c-1, 4): %v", err)
	}
	checkDriftScan(t, last.Scanned, calibrator.Config().MaxScan)
	last.Scanned = 0
	if last != (impl.ExpireReport{Client: "c-1", Frontier: 4, Dropped: 1, Kept: 0, Revision: 7}) {
		t.Fatalf("ExpireBefore(c-1, 4) = %+v, want the last sample dropped at revision 7", last)
	}
	if _, err := calibrator.Estimate("c-1"); !errors.Is(err, impl.ErrNoSamples) {
		t.Fatalf("Estimate after every sample expired = %v, want ErrNoSamples", err)
	}
	stats := calibrator.Stats()
	if stats.Expired != 3 || stats.Samples != 3 || stats.Estimates != 1 || stats.Rejected != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want three expired samples and one rejection", stats)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSamples(t *testing.T) {
	calibrator := newDrift(t)
	registerClient(t, calibrator, "c-1")
	if _, err := calibrator.Sample("", 1, 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Sample with an empty client = %v, want ErrArgument", err)
	}
	if _, err := calibrator.Sample("ghost", 1, 2); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("Sample for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := calibrator.Sample("c-1", 0, 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Sample with a zero send time = %v, want ErrArgument", err)
	}
	if _, err := calibrator.Sample("c-1", 1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Sample with a zero receive time = %v, want ErrArgument", err)
	}
	if _, err := calibrator.ReplaceSamples("c-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ReplaceSamples without pairs = %v, want ErrArgument", err)
	}
	if _, err := calibrator.ReplaceSamples("ghost", impl.SamplePair{Sent: 1, Recv: 2}); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("ReplaceSamples for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := calibrator.ReplaceSamples("c-1", impl.SamplePair{Sent: 0, Recv: 2}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ReplaceSamples with a zero send time = %v, want ErrArgument", err)
	}
	if got := calibrator.SampleCount("c-1"); got != 0 {
		t.Fatalf("SampleCount(c-1) = %d, want the rejected writes to leave it empty", got)
	}
	if got := calibrator.WindowSerial("c-1"); got != 0 {
		t.Fatalf("WindowSerial(c-1) = %d, want rejected writes to leave it at 0", got)
	}
	if got := calibrator.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := calibrator.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected writes to leave it at 1", got)
	}
	receipt := sampleRound(t, calibrator, "c-1", 100, 120)
	receipt.Scanned = 0
	if receipt != (impl.SampleReceipt{Client: "c-1", Seq: 1, Sent: 100, Recv: 120, Samples: 1, WindowSerial: 1, Revision: 2}) {
		t.Fatalf("Sample(c-1, 100, 120) = %+v, want the first accepted sample at revision 2", receipt)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedEstimates(t *testing.T) {
	calibrator := newDrift(t)
	registerClient(t, calibrator, "c-1")
	if _, err := calibrator.Estimate("c-1"); !errors.Is(err, impl.ErrNoSamples) {
		t.Fatalf("Estimate on an empty window = %v, want ErrNoSamples", err)
	}
	if _, err := calibrator.BeginEstimate("c-1"); !errors.Is(err, impl.ErrNoSamples) {
		t.Fatalf("BeginEstimate on an empty window = %v, want ErrNoSamples", err)
	}
	if _, err := calibrator.CommitEstimate("c-1"); !errors.Is(err, impl.ErrNoEstimate) {
		t.Fatalf("CommitEstimate without an open estimate = %v, want ErrNoEstimate", err)
	}
	if _, err := calibrator.AbortEstimate("c-1"); !errors.Is(err, impl.ErrNoEstimate) {
		t.Fatalf("AbortEstimate without an open estimate = %v, want ErrNoEstimate", err)
	}
	if _, err := calibrator.Estimate("ghost"); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("Estimate for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := calibrator.BeginEstimate("ghost"); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("BeginEstimate for an unknown client = %v, want ErrUnknownClient", err)
	}
	sampleRound(t, calibrator, "c-1", 100, 120)
	if _, err := calibrator.BeginEstimate("c-1"); err != nil {
		t.Fatalf("BeginEstimate(c-1): %v", err)
	}
	if _, err := calibrator.BeginEstimate("c-1"); !errors.Is(err, impl.ErrEstimateBusy) {
		t.Fatalf("second BeginEstimate while one is open = %v, want ErrEstimateBusy", err)
	}
	if _, err := calibrator.AbortEstimate("c-1"); err != nil {
		t.Fatalf("AbortEstimate(c-1): %v", err)
	}
	if _, err := calibrator.CommitEstimate("c-1"); !errors.Is(err, impl.ErrNoEstimate) {
		t.Fatalf("CommitEstimate after the abort = %v, want ErrNoEstimate", err)
	}
	if got, ok := calibrator.Offset("c-1"); ok || got.Valid {
		t.Fatalf("Offset(c-1) = %+v/%v, want no offset after the aborted estimate", got, ok)
	}
	stats := calibrator.Stats()
	if stats.Begins != 1 || stats.Aborts != 1 || stats.Commits != 0 || stats.Rejected != 7 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one aborted estimate and seven rejections", stats)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedWritesKeepCalibration(t *testing.T) {
	calibrator := newDrift(t)
	registerClient(t, calibrator, "c-1")
	sampleRound(t, calibrator, "c-1", 100, 120)
	sampleRound(t, calibrator, "c-1", 200, 230)
	estimateOffset(t, calibrator, "c-1")
	if _, err := calibrator.Sample("c-1", 0, 5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Sample with a zero timestamp = %v, want ErrArgument", err)
	}
	if _, err := calibrator.ReplaceSamples("c-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ReplaceSamples without pairs = %v, want ErrArgument", err)
	}
	if _, err := calibrator.ExpireBefore("c-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ExpireBefore with frontier zero = %v, want ErrArgument", err)
	}
	if view, ok := calibrator.Offset("c-1"); !ok || view != (impl.OffsetView{Client: "c-1", Offset: 20, Latency: 20, WindowSerial: 2, Valid: true}) {
		t.Fatalf("Offset(c-1) after rejected writes = %+v/%v, want the calibration kept", view, ok)
	}
	if got := calibrator.SampleCount("c-1"); got != 2 {
		t.Fatalf("SampleCount(c-1) = %d, want the two samples kept", got)
	}
	if got := calibrator.WindowSerial("c-1"); got != 2 {
		t.Fatalf("WindowSerial(c-1) = %d, want rejected writes to leave it at 2", got)
	}
	stats := calibrator.Stats()
	if stats.Rejected != 3 || stats.Samples != 2 || stats.Estimates != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three rejections over an intact window", stats)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestClientQuotaAndWindowCap(t *testing.T) {
	cfg := impl.Config{MaxClients: 2, MaxWindow: 2, MaxScan: 8}
	calibrator := impl.NewClockDriftCalibrator(cfg)
	registerClient(t, calibrator, "c-1")
	registerClient(t, calibrator, "c-2")
	if _, err := calibrator.RegisterClient("c-3"); !errors.Is(err, impl.ErrClientLimit) {
		t.Fatalf("RegisterClient past the client cap = %v, want ErrClientLimit", err)
	}
	sampleRound(t, calibrator, "c-1", 100, 110)
	sampleRound(t, calibrator, "c-1", 100, 120)
	sampleRound(t, calibrator, "c-1", 100, 130)
	sampleRound(t, calibrator, "c-2", 100, 140)
	wantDriftSamples(t, "Samples(c-1)", calibrator.Samples("c-1"), []impl.SampleView{
		{Client: "c-1", Seq: 2, Sent: 100, Recv: 120},
		{Client: "c-1", Seq: 3, Sent: 100, Recv: 130},
	})
	stats := calibrator.Stats()
	if stats.Registered != 2 || stats.Samples != 4 || stats.Rejected != 1 || stats.ClientsHeld != 2 || stats.SamplesHeld != 3 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two clients and three retained samples", stats)
	}
	if got := calibrator.Summary(); got != (impl.Summary{Clients: 2, Samples: 3, Estimated: 0, Epoch: 0, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want two clients", got)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnEstimateAndExpire(t *testing.T) {
	cfg := impl.Config{MaxClients: 4, MaxWindow: 4, MaxScan: 4}
	calibrator := impl.NewClockDriftCalibrator(cfg)
	registerClient(t, calibrator, "c-1")
	for i := 0; i < 4; i++ {
		sampleRound(t, calibrator, "c-1", 100, uint64(110+i*10))
	}
	receipt := estimateOffset(t, calibrator, "c-1")
	if receipt.Scanned != 4 {
		t.Fatalf("Estimate inspected %d samples, want the four-sample window", receipt.Scanned)
	}
	if got := calibrator.Stats().Scanned; got != 4 {
		t.Fatalf("Stats().Scanned = %d, want the estimate's 4", got)
	}
	report, err := calibrator.ExpireBefore("c-1", 2)
	if err != nil {
		t.Fatalf("ExpireBefore(c-1, 2): %v", err)
	}
	if report.Scanned != 4 || report.Dropped != 1 || report.Kept != 3 {
		t.Fatalf("ExpireBefore(c-1, 2) = %+v, want four samples inspected and one dropped", report)
	}
	view, err := calibrator.BeginEstimate("c-1")
	if err != nil {
		t.Fatalf("BeginEstimate(c-1): %v", err)
	}
	if view.Scanned != 3 {
		t.Fatalf("BeginEstimate inspected %d samples, want 3", view.Scanned)
	}
	report2, err := calibrator.CommitEstimate("c-1")
	if err != nil {
		t.Fatalf("CommitEstimate(c-1): %v", err)
	}
	if report2.Scanned != 3 {
		t.Fatalf("CommitEstimate inspected %d samples, want 3", report2.Scanned)
	}
	if got := calibrator.Stats().Scanned; got != 3 {
		t.Fatalf("Stats().Scanned = %d, want the commit's 3", got)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newDrift(t)
	registerClient(t, source, "c-1")
	sampleRound(t, source, "c-1", 100, 120)
	sampleRound(t, source, "c-1", 200, 210)
	estimateOffset(t, source, "c-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewClockDriftCalibrator(impl.Config{MaxClients: 8, MaxWindow: 6, MaxScan: 64})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDriftConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.ReplaceEpoch(); got != 0 {
		t.Fatalf("ReplaceEpoch() after restore = %d, want 0", got)
	}
	if got := fresh.ClientCount(); got != 1 {
		t.Fatalf("ClientCount() after restore = %d, want 1", got)
	}
	if got := fresh.SampleCount("c-1"); got != 2 {
		t.Fatalf("SampleCount(c-1) after restore = %d, want 2", got)
	}
	if got := fresh.WindowSerial("c-1"); got != 2 {
		t.Fatalf("WindowSerial(c-1) after restore = %d, want 2", got)
	}
	if view, ok := fresh.Offset("c-1"); !ok || view != (impl.OffsetView{Client: "c-1", Offset: 10, Latency: 10, WindowSerial: 2, Valid: true}) {
		t.Fatalf("Offset(c-1) after restore = %+v/%v, want the recomputed offset", view, ok)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Registered != 1 || stats.Samples != 2 || stats.Estimates != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	sampleRound(t, fresh, "c-1", 300, 340)
	if view, ok := fresh.Offset("c-1"); ok || view.Valid {
		t.Fatalf("Offset(c-1) after one more sample = %+v/%v, want the cached offset retired", view, ok)
	}
	receipt := estimateOffset(t, fresh, "c-1")
	receipt.Scanned = 0
	if receipt != (impl.EstimateReceipt{Client: "c-1", Offset: 10, Latency: 10, Sample: 2, Samples: 3, WindowSerial: 3, Revision: 6}) {
		t.Fatalf("Estimate(c-1) after restore and one more sample = %+v, want the tightest sample", receipt)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newDrift(t)
	registerClient(t, source, "c-1")
	sampleRound(t, source, "c-1", 100, 120)
	sampleRound(t, source, "c-1", 200, 190)
	estimateOffset(t, source, "c-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newDrift(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-calibrator-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Offset("c-1"); !ok || view.Offset != -10 || view.WindowSerial != 2 {
			t.Fatalf("Offset(c-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := fresh.SampleCount("c-1"); got != 2 {
			t.Fatalf("SampleCount(c-1) after rejected payload %d = %d, want 2", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 4", got)
	}
	sampleRound(t, fresh, "c-1", 400, 450)
	receipt := estimateOffset(t, fresh, "c-1")
	receipt.Scanned = 0
	if receipt != (impl.EstimateReceipt{Client: "c-1", Offset: -10, Latency: 10, Sample: 2, Samples: 3, WindowSerial: 3, Revision: 6}) {
		t.Fatalf("Estimate(c-1) after the rejected payloads = %+v, want the kept window", receipt)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSamplesOnDistinctClients(t *testing.T) {
	cfg := impl.Config{MaxClients: 6, MaxWindow: 4, MaxScan: 8}
	calibrator := impl.NewClockDriftCalibrator(cfg)
	const workers = 4
	for i := 0; i < workers; i++ {
		registerClient(t, calibrator, fmt.Sprintf("c-%d", i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, workers*2)
	for i := 0; i < workers; i++ {
		for round := 0; round < 2; round++ {
			wg.Add(1)
			go func(index, round int) {
				defer wg.Done()
				client := fmt.Sprintf("c-%d", index)
				if _, err := calibrator.Sample(client, 100, uint64(110+index*10+round)); err != nil {
					failures <- err
				}
			}(i, round)
		}
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel Sample: %v", err)
	}
	for i := 0; i < workers; i++ {
		if got := calibrator.SampleCount(fmt.Sprintf("c-%d", i)); got != 2 {
			t.Fatalf("SampleCount(c-%d) = %d, want 2", i, got)
		}
		if got := calibrator.WindowSerial(fmt.Sprintf("c-%d", i)); got != 2 {
			t.Fatalf("WindowSerial(c-%d) = %d, want 2", i, got)
		}
	}
	wantDriftStrings(t, "Clients()", calibrator.Clients(), []string{"c-0", "c-1", "c-2", "c-3"})
	stats := calibrator.Stats()
	if stats.Samples != 8 || stats.ClientsHeld != 4 || stats.SamplesHeld != 8 || stats.Rejected != 0 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want eight parallel samples over four clients", stats)
	}
	if err := calibrator.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

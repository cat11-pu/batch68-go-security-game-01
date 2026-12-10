package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-battlefield-capture"
)

func testCaptureConfig() impl.Config {
	return impl.Config{
		MaxPoints:   6,
		MaxProgress: 100,
		CaptureLine: 25,
		MaxScan:     16,
	}
}

func newCapture(t *testing.T) *impl.BattlefieldCapture {
	t.Helper()
	return impl.NewBattlefieldCapture(testCaptureConfig())
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func registerPoint(t *testing.T, capture *impl.BattlefieldCapture, point string) impl.PointView {
	t.Helper()
	view, err := capture.Register(point)
	if err != nil {
		t.Fatalf("Register(%s): %v", point, err)
	}
	return view
}

func advancePoint(t *testing.T, capture *impl.BattlefieldCapture, point, faction string, delta int32) impl.AdvanceReceipt {
	t.Helper()
	receipt, err := capture.Advance(point, faction, delta)
	if err != nil {
		t.Fatalf("Advance(%s, %s, %d): %v", point, faction, delta, err)
	}
	checkScanned(t, receipt.Scanned, capture.Config().MaxScan)
	return receipt
}

func contestPoint(t *testing.T, capture *impl.BattlefieldCapture, point, faction string) impl.ContestReport {
	t.Helper()
	report, err := capture.Contest(point, faction)
	if err != nil {
		t.Fatalf("Contest(%s, %s): %v", point, faction, err)
	}
	checkScanned(t, report.Scanned, capture.Config().MaxScan)
	return report
}

func flipPoint(t *testing.T, capture *impl.BattlefieldCapture, point, faction string) impl.FlipReport {
	t.Helper()
	report, err := capture.Flip(point, faction)
	if err != nil {
		t.Fatalf("Flip(%s, %s): %v", point, faction, err)
	}
	checkScanned(t, report.Scanned, capture.Config().MaxScan)
	return report
}

func tickCapture(t *testing.T, capture *impl.BattlefieldCapture) impl.TickReport {
	t.Helper()
	report, err := capture.Tick()
	if err != nil {
		t.Fatalf("Tick(): %v", err)
	}
	if report.Comparisons < 1 || report.Comparisons > capture.Config().MaxScan {
		t.Fatalf("Tick compared %d points, want between 1 and %d", report.Comparisons, capture.Config().MaxScan)
	}
	return report
}

func commitAdvance(t *testing.T, capture *impl.BattlefieldCapture, ticket impl.Ticket) impl.AdvanceReceipt {
	t.Helper()
	receipt, err := capture.CommitAdvance(ticket)
	if err != nil {
		t.Fatalf("CommitAdvance(%+v): %v", ticket, err)
	}
	checkScanned(t, receipt.Scanned, capture.Config().MaxScan)
	return receipt
}

func wantStrings(t *testing.T, what string, got, want []string) {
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

func TestNewCaptureReportsEmptyField(t *testing.T) {
	capture := impl.NewBattlefieldCapture(testCaptureConfig())
	if got := capture.Config(); got != testCaptureConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testCaptureConfig())
	}
	if got := capture.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := capture.Epoch(); got != 0 {
		t.Fatalf("Epoch() = %d, want 0", got)
	}
	if got := capture.PointCount(); got != 0 {
		t.Fatalf("PointCount() = %d, want 0", got)
	}
	wantStrings(t, "Points()", capture.Points(), nil)
	if view, ok := capture.Point("keep-a"); ok || view.Point != "" {
		t.Fatalf("Point(keep-a) = %+v/%v, want no point", view, ok)
	}
	if owner, ok := capture.Owner("keep-a"); ok || owner != "" {
		t.Fatalf("Owner(keep-a) = %q/%v, want no point", owner, ok)
	}
	wantStrings(t, "ContestedPoints()", capture.ContestedPoints(), nil)
	if got := capture.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := capture.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := capture.LastAdvance(); got != (impl.AdvanceReceipt{}) {
		t.Fatalf("LastAdvance() = %+v, want zero", got)
	}
	if got := capture.LastContest(); got != (impl.ContestReport{}) {
		t.Fatalf("LastContest() = %+v, want zero", got)
	}
	if got := capture.LastFlip(); got != (impl.FlipReport{}) {
		t.Fatalf("LastFlip() = %+v, want zero", got)
	}
	if got := capture.LastTick(); got != (impl.TickReport{}) {
		t.Fatalf("LastTick() = %+v, want zero", got)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate() on an empty field: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	capture := newCapture(t)
	registerPoint(t, capture, "keep-a")
	if err := capture.Configure(impl.Config{MaxPoints: 0, MaxProgress: 100, CaptureLine: 25, MaxScan: 16}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero point cap = %v, want ErrConfig", err)
	}
	if got := capture.Config(); got != testCaptureConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxPoints:   8,
		MaxProgress: 120,
		CaptureLine: 30,
		MaxScan:     32,
	}
	if err := capture.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := capture.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := registerPoint(t, capture, "keep-b"); got.Revision != 2 {
		t.Fatalf("Register(keep-b) = %+v, want revision 2", got)
	}
	if err := capture.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := capture.Configure(impl.Config{
		MaxPoints:   8,
		MaxProgress: 120,
		CaptureLine: 0,
		MaxScan:     32,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero capture line = %v, want ErrConfig", err)
	}
	if got := capture.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := capture.Stats()
	if stats.Registers != 2 || stats.Rejects != 3 || stats.Points != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two points and three rejections", stats)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterPointTable(t *testing.T) {
	cfg := testCaptureConfig()
	cfg.MaxPoints = 3
	capture := impl.NewBattlefieldCapture(cfg)
	if got := registerPoint(t, capture, "keep-a"); got != (impl.PointView{Point: "keep-a", Owner: "", Contested: "", Red: 0, Blue: 0, Revision: 1}) {
		t.Fatalf("Register(keep-a) = %+v, want a neutral point at revision 1", got)
	}
	if _, err := capture.Register("keep-a"); !errors.Is(err, impl.ErrDuplicatePoint) {
		t.Fatalf("repeated Register = %v, want ErrDuplicatePoint", err)
	}
	if _, err := capture.Register(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with an empty name = %v, want ErrArgument", err)
	}
	registerPoint(t, capture, "keep-b")
	registerPoint(t, capture, "keep-c")
	if _, err := capture.Register("keep-d"); !errors.Is(err, impl.ErrPointLimit) {
		t.Fatalf("Register past the point capacity = %v, want ErrPointLimit", err)
	}
	if got := capture.PointCount(); got != 3 {
		t.Fatalf("PointCount() = %d, want 3", got)
	}
	wantStrings(t, "Points()", capture.Points(), []string{"keep-a", "keep-b", "keep-c"})
	if got := capture.Stats().Rejects; got != 3 {
		t.Fatalf("Stats().Rejects = %d, want 3", got)
	}
	if got := capture.Summary(); got != (impl.Summary{Points: 3, Red: 0, Blue: 0, Neutral: 3, Contested: 0, Epoch: 0, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want three neutral points", got)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceContestAndFlip(t *testing.T) {
	capture := newCapture(t)
	registerPoint(t, capture, "keep-a")
	first := advancePoint(t, capture, "keep-a", impl.FactionRed, 60)
	if first != (impl.AdvanceReceipt{Point: "keep-a", Faction: impl.FactionRed, Delta: 60, Progress: 60, Red: 60, Blue: 0, Scanned: first.Scanned, Revision: 2}) {
		t.Fatalf("Advance(red, 60) = %+v, want sixty red progress", first)
	}
	second := advancePoint(t, capture, "keep-a", impl.FactionRed, 20)
	if second.Progress != 80 || second.Red != 80 || second.Revision != 3 {
		t.Fatalf("Advance(red, 20) = %+v, want eighty red progress", second)
	}
	third := advancePoint(t, capture, "keep-a", impl.FactionBlue, 30)
	if third.Progress != 30 || third.Blue != 30 || third.Revision != 4 {
		t.Fatalf("Advance(blue, 30) = %+v, want thirty blue progress", third)
	}
	contest := contestPoint(t, capture, "keep-a", impl.FactionBlue)
	if contest != (impl.ContestReport{Point: "keep-a", Faction: impl.FactionBlue, Owner: "", Red: 80, Blue: 30, Scanned: contest.Scanned, Revision: 5}) {
		t.Fatalf("Contest(blue) = %+v, want the point contested at revision 5", contest)
	}
	flip := flipPoint(t, capture, "keep-a", impl.FactionBlue)
	if flip != (impl.FlipReport{Point: "keep-a", From: "", To: impl.FactionBlue, Epoch: 1, Red: 0, Blue: 0, Scanned: flip.Scanned, Revision: 6}) {
		t.Fatalf("Flip(blue) = %+v, want the first ownership flip", flip)
	}
	if owner, ok := capture.Owner("keep-a"); !ok || owner != impl.FactionBlue {
		t.Fatalf("Owner(keep-a) = %q/%v, want the blue faction", owner, ok)
	}
	if view, ok := capture.Point("keep-a"); !ok || view != (impl.PointView{Point: "keep-a", Owner: impl.FactionBlue, Contested: "", Red: 0, Blue: 0, Revision: 6}) {
		t.Fatalf("Point(keep-a) = %+v/%v, want the flipped point", view, ok)
	}
	stats := capture.Stats()
	if stats.Advances != 3 || stats.Contests != 1 || stats.Flips != 1 || stats.ProgressAdded != 110 || stats.Epoch != 1 {
		t.Fatalf("Stats() = %+v, want the advance and flip counters", stats)
	}
	if got := capture.LastFlip(); got.To != impl.FactionBlue || got.Epoch != 1 {
		t.Fatalf("LastFlip() = %+v, want the newest flip", got)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTickSettlesCaptureLine(t *testing.T) {
	capture := newCapture(t)
	registerPoint(t, capture, "keep-a")
	advancePoint(t, capture, "keep-a", impl.FactionRed, 60)
	contestPoint(t, capture, "keep-a", impl.FactionBlue)
	first := tickCapture(t, capture)
	if first != (impl.TickReport{Points: 1, Flips: 0, Contested: 1, Comparisons: first.Comparisons, Revision: 3}) {
		t.Fatalf("Tick() = %+v, want the contest kept without a flip", first)
	}
	if owner, ok := capture.Owner("keep-a"); !ok || owner != "" {
		t.Fatalf("Owner(keep-a) after the first tick = %q/%v, want it still neutral", owner, ok)
	}
	advancePoint(t, capture, "keep-a", impl.FactionBlue, 90)
	second := tickCapture(t, capture)
	if second != (impl.TickReport{Points: 1, Flips: 1, Contested: 0, Comparisons: second.Comparisons, Revision: 5}) {
		t.Fatalf("Tick() = %+v, want the blue lead to capture the point", second)
	}
	if owner, ok := capture.Owner("keep-a"); !ok || owner != impl.FactionBlue {
		t.Fatalf("Owner(keep-a) after the second tick = %q/%v, want blue", owner, ok)
	}
	if got := capture.Epoch(); got != 1 {
		t.Fatalf("Epoch() = %d, want 1", got)
	}
	stats := capture.Stats()
	if stats.Ticks != 2 || stats.Flips != 1 || stats.Advances != 2 || stats.Contests != 1 {
		t.Fatalf("Stats() = %+v, want two tick passes and one flip", stats)
	}
	if got := capture.LastTick(); got.Flips != 1 || got.Contested != 0 {
		t.Fatalf("LastTick() = %+v, want the capturing tick", got)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseAdvanceCommitAndAbort(t *testing.T) {
	capture := newCapture(t)
	registerPoint(t, capture, "keep-a")
	ticket, err := capture.BeginAdvance("keep-a", impl.FactionRed, 40)
	if err != nil {
		t.Fatalf("BeginAdvance: %v", err)
	}
	checkScanned(t, ticket.Scanned, testCaptureConfig().MaxScan)
	if ticket.Generation != 1 || ticket.Point != "keep-a" || ticket.Faction != impl.FactionRed || ticket.Delta != 40 {
		t.Fatalf("BeginAdvance = %+v, want a reservation at revision 1", ticket)
	}
	if got := capture.Generation(); got != 1 {
		t.Fatalf("Generation() after the reservation = %d, want 1", got)
	}
	first := commitAdvance(t, capture, ticket)
	if first.Red != 40 || first.Progress != 40 || first.Revision != 2 {
		t.Fatalf("CommitAdvance = %+v, want forty red progress at revision 2", first)
	}
	second, err := capture.BeginAdvance("keep-a", impl.FactionRed, 10)
	if err != nil {
		t.Fatalf("BeginAdvance(second): %v", err)
	}
	if second.Generation != 2 {
		t.Fatalf("BeginAdvance(second).Generation = %d, want 2", second.Generation)
	}
	if err := capture.AbortAdvance(second); err != nil {
		t.Fatalf("AbortAdvance: %v", err)
	}
	if _, err := capture.CommitAdvance(second); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("CommitAdvance after the abort = %v, want ErrTicket", err)
	}
	third, err := capture.BeginAdvance("keep-a", impl.FactionBlue, 5)
	if err != nil {
		t.Fatalf("BeginAdvance(third): %v", err)
	}
	if got := commitAdvance(t, capture, third); got.Blue != 5 || got.Red != 40 || got.Revision != 3 {
		t.Fatalf("CommitAdvance(third) = %+v, want the blue progress at revision 3", got)
	}
	stats := capture.Stats()
	if stats.Advances != 2 || stats.Rejects != 1 || stats.ProgressAdded != 45 {
		t.Fatalf("Stats() = %+v, want two advances and one rejection", stats)
	}
	if got := capture.LastAdvance(); got.Blue != 5 || got.Revision != 3 {
		t.Fatalf("LastAdvance() = %+v, want the newest advance", got)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestContestAndFlipOrdering(t *testing.T) {
	capture := newCapture(t)
	registerPoint(t, capture, "keep-a")
	if _, err := capture.Flip("keep-a", impl.FactionRed); !errors.Is(err, impl.ErrNotContested) {
		t.Fatalf("Flip of an uncontested point = %v, want ErrNotContested", err)
	}
	advancePoint(t, capture, "keep-a", impl.FactionRed, 30)
	contestPoint(t, capture, "keep-a", impl.FactionRed)
	if _, err := capture.Contest("keep-a", impl.FactionBlue); !errors.Is(err, impl.ErrContested) {
		t.Fatalf("second Contest = %v, want ErrContested", err)
	}
	if _, err := capture.Flip("keep-a", impl.FactionBlue); !errors.Is(err, impl.ErrWrongContester) {
		t.Fatalf("Flip by the non-contesting faction = %v, want ErrWrongContester", err)
	}
	first := flipPoint(t, capture, "keep-a", impl.FactionRed)
	if first.From != "" || first.To != impl.FactionRed || first.Epoch != 1 {
		t.Fatalf("Flip(red) = %+v, want red taking the neutral point", first)
	}
	if _, err := capture.Contest("keep-a", impl.FactionRed); !errors.Is(err, impl.ErrWrongContester) {
		t.Fatalf("Contest by the owner = %v, want ErrWrongContester", err)
	}
	contestPoint(t, capture, "keep-a", impl.FactionBlue)
	advancePoint(t, capture, "keep-a", impl.FactionBlue, 10)
	second := flipPoint(t, capture, "keep-a", impl.FactionBlue)
	if second.From != impl.FactionRed || second.To != impl.FactionBlue || second.Epoch != 2 {
		t.Fatalf("Flip(blue) = %+v, want blue taking the point from red", second)
	}
	stats := capture.Stats()
	if stats.Contests != 2 || stats.Flips != 2 || stats.Advances != 2 || stats.Rejects != 4 || stats.Epoch != 2 {
		t.Fatalf("Stats() = %+v, want two contests and two flips", stats)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectCaptureArguments(t *testing.T) {
	capture := newCapture(t)
	if _, err := capture.Register(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with an empty name = %v, want ErrArgument", err)
	}
	if _, err := capture.Advance("ghost", impl.FactionRed, 10); !errors.Is(err, impl.ErrUnknownPoint) {
		t.Fatalf("Advance on an unknown point = %v, want ErrUnknownPoint", err)
	}
	registerPoint(t, capture, "keep-a")
	if _, err := capture.Advance("keep-a", "green", 10); !errors.Is(err, impl.ErrUnknownFaction) {
		t.Fatalf("Advance by an unknown faction = %v, want ErrUnknownFaction", err)
	}
	if _, err := capture.Advance("keep-a", impl.FactionRed, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance of zero = %v, want ErrArgument", err)
	}
	if _, err := capture.Advance("keep-a", impl.FactionRed, -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance of a negative amount = %v, want ErrArgument", err)
	}
	if _, err := capture.Advance("keep-a", impl.FactionRed, 101); !errors.Is(err, impl.ErrProgressCap) {
		t.Fatalf("Advance past the progress cap = %v, want ErrProgressCap", err)
	}
	if _, err := capture.Contest("keep-a", "green"); !errors.Is(err, impl.ErrUnknownFaction) {
		t.Fatalf("Contest by an unknown faction = %v, want ErrUnknownFaction", err)
	}
	if _, err := capture.Flip("keep-a", impl.FactionRed); !errors.Is(err, impl.ErrNotContested) {
		t.Fatalf("Flip of an uncontested point = %v, want ErrNotContested", err)
	}
	registerPoint(t, capture, "keep-b")
	if _, err := capture.Advance("keep-b", impl.FactionRed, 101); !errors.Is(err, impl.ErrProgressCap) {
		t.Fatalf("Advance past the cap on another point = %v, want ErrProgressCap", err)
	}
	stats := capture.Stats()
	if stats.Registers != 2 || stats.Rejects != 9 || stats.ProgressAdded != 0 {
		t.Fatalf("Stats() = %+v, want nine rejections and no progress", stats)
	}
	if got := capture.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPointAndProgressQuota(t *testing.T) {
	cfg := impl.Config{MaxPoints: 2, MaxProgress: 50, CaptureLine: 20, MaxScan: 16}
	capture := impl.NewBattlefieldCapture(cfg)
	registerPoint(t, capture, "a")
	registerPoint(t, capture, "b")
	if _, err := capture.Register("c"); !errors.Is(err, impl.ErrPointLimit) {
		t.Fatalf("Register past the point cap = %v, want ErrPointLimit", err)
	}
	advancePoint(t, capture, "a", impl.FactionRed, 50)
	if _, err := capture.Advance("a", impl.FactionRed, 1); !errors.Is(err, impl.ErrProgressCap) {
		t.Fatalf("Advance past the progress cap = %v, want ErrProgressCap", err)
	}
	advancePoint(t, capture, "a", impl.FactionBlue, 50)
	contestPoint(t, capture, "a", impl.FactionBlue)
	settled := tickCapture(t, capture)
	if settled.Flips != 0 || settled.Contested != 1 {
		t.Fatalf("Tick() = %+v, want the even contest kept", settled)
	}
	advancePoint(t, capture, "b", impl.FactionRed, 20)
	contestPoint(t, capture, "b", impl.FactionRed)
	if got := flipPoint(t, capture, "b", impl.FactionRed); got.Epoch != 1 {
		t.Fatalf("Flip(b) = %+v, want the first flip", got)
	}
	stats := capture.Stats()
	if stats.Rejects != 2 || stats.Ticks != 1 || stats.Flips != 1 || stats.Epoch != 1 {
		t.Fatalf("Stats() = %+v, want two rejections and one flip", stats)
	}
	if got := capture.Summary(); got != (impl.Summary{Points: 2, Red: 1, Blue: 0, Neutral: 1, Contested: 1, Epoch: 1, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want one held, one contested and one neutral point", got)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectAdvanceTicketMisuse(t *testing.T) {
	capture := newCapture(t)
	registerPoint(t, capture, "keep-a")
	ticket, err := capture.BeginAdvance("keep-a", impl.FactionRed, 20)
	if err != nil {
		t.Fatalf("BeginAdvance: %v", err)
	}
	if _, err := capture.BeginAdvance("keep-a", impl.FactionBlue, 5); !errors.Is(err, impl.ErrPending) {
		t.Fatalf("second BeginAdvance = %v, want ErrPending", err)
	}
	if _, err := capture.CommitAdvance(impl.Ticket{}); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("CommitAdvance of a zero ticket = %v, want ErrTicket", err)
	}
	if err := capture.AbortAdvance(ticket); err != nil {
		t.Fatalf("AbortAdvance: %v", err)
	}
	if _, err := capture.CommitAdvance(ticket); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("CommitAdvance after the abort = %v, want ErrTicket", err)
	}
	opened, err := capture.BeginAdvance("keep-a", impl.FactionRed, 20)
	if err != nil {
		t.Fatalf("BeginAdvance(opened): %v", err)
	}
	if got := commitAdvance(t, capture, opened); got.Red != 20 || got.Revision != 2 {
		t.Fatalf("CommitAdvance = %+v, want twenty red progress at revision 2", got)
	}
	if _, err := capture.CommitAdvance(opened); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("repeated CommitAdvance = %v, want ErrTicket", err)
	}
	if err := capture.AbortAdvance(opened); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("AbortAdvance after the commit = %v, want ErrTicket", err)
	}
	stats := capture.Stats()
	if stats.Advances != 1 || stats.Rejects != 5 || stats.ProgressAdded != 20 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one advance and five rejections", stats)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTickAndCaptureScanBudget(t *testing.T) {
	capture := newCapture(t)
	for _, point := range []string{"a", "b", "c"} {
		registerPoint(t, capture, point)
		advancePoint(t, capture, point, impl.FactionRed, 30)
		contestPoint(t, capture, point, impl.FactionBlue)
	}
	for i := 0; i < 2; i++ {
		report := tickCapture(t, capture)
		if report.Flips != 0 || report.Contested != 3 || report.Points != 3 {
			t.Fatalf("Tick() = %+v, want three contests kept", report)
		}
	}
	wantStrings(t, "ContestedPoints()", capture.ContestedPoints(), []string{"a", "b", "c"})
	stats := capture.Stats()
	if stats.Ticks != 2 || stats.Flips != 0 || capture.Summary().Contested != 3 {
		t.Fatalf("Stats() = %+v, want two tick passes without flips", stats)
	}
	if stats.Comparisons < 1 || stats.Comparisons > int64(10*testCaptureConfig().MaxScan) {
		t.Fatalf("Stats().Comparisons = %d, want the operations inside the scan budget", stats.Comparisons)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCaptureLedgerReconciles(t *testing.T) {
	capture := newCapture(t)
	registerPoint(t, capture, "a")
	registerPoint(t, capture, "b")
	advancePoint(t, capture, "a", impl.FactionRed, 40)
	contestPoint(t, capture, "a", impl.FactionBlue)
	advancePoint(t, capture, "a", impl.FactionBlue, 70)
	settled := tickCapture(t, capture)
	if settled.Flips != 1 {
		t.Fatalf("Tick() = %+v, want the blue lead to capture the point", settled)
	}
	advancePoint(t, capture, "b", impl.FactionRed, 20)
	contestPoint(t, capture, "b", impl.FactionRed)
	flipPoint(t, capture, "b", impl.FactionRed)
	summary := capture.Summary()
	if summary.Red+summary.Blue+summary.Neutral != summary.Points {
		t.Fatalf("Summary() = %+v, want the owner counts to add up", summary)
	}
	if summary != (impl.Summary{Points: 2, Red: 1, Blue: 1, Neutral: 0, Contested: 0, Epoch: 2, Revision: 9}) {
		t.Fatalf("Summary() = %+v, want one point per faction", summary)
	}
	stats := capture.Stats()
	if stats.Registers != 2 || stats.Advances != 3 || stats.Contests != 2 || stats.Flips != 2 || stats.Ticks != 1 {
		t.Fatalf("Stats() = %+v, want the capture counters", stats)
	}
	if stats.ProgressAdded != 130 || stats.Epoch != 2 || stats.Red != 1 || stats.Blue != 1 {
		t.Fatalf("Stats() = %+v, want 130 progress over two flips", stats)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsField(t *testing.T) {
	source := newCapture(t)
	registerPoint(t, source, "keep-a")
	advancePoint(t, source, "keep-a", impl.FactionRed, 60)
	contestPoint(t, source, "keep-a", impl.FactionBlue)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBattlefieldCapture(impl.Config{
		MaxPoints:   8,
		MaxProgress: 120,
		CaptureLine: 30,
		MaxScan:     32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testCaptureConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.Epoch(); got != 0 {
		t.Fatalf("Epoch() after restore = %d, want 0", got)
	}
	if got := fresh.PointCount(); got != 1 {
		t.Fatalf("PointCount() after restore = %d, want 1", got)
	}
	if view, ok := fresh.Point("keep-a"); !ok || view != (impl.PointView{
		Point: "keep-a", Owner: "", Contested: impl.FactionBlue, Red: 60, Blue: 0, Revision: 3,
	}) {
		t.Fatalf("Point(keep-a) after restore = %+v/%v, want the contested point", view, ok)
	}
	if owner, ok := fresh.Owner("keep-a"); ok || owner != "" {
		t.Fatalf("Owner(keep-a) after restore = %q/%v, want the neutral owner", owner, ok)
	}
	wantStrings(t, "ContestedPoints() after restore", fresh.ContestedPoints(), []string{"keep-a"})
	stats := fresh.Stats()
	if stats.Registers != 1 || stats.Advances != 1 || stats.Contests != 1 || stats.Restores != 1 || stats.Points != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := flipPoint(t, fresh, "keep-a", impl.FactionBlue); got.Epoch != 1 || got.Revision != 4 {
		t.Fatalf("Flip after restore = %+v, want the point handed over at revision 4", got)
	}
	if report := tickCapture(t, fresh); report.Flips != 0 || report.Revision != 4 {
		t.Fatalf("Tick after the flip = %+v, want no further flip", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	source := newCapture(t)
	registerPoint(t, source, "a")
	advancePoint(t, source, "a", impl.FactionRed, 10)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newCapture(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-capture-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Point("a"); !ok || view.Red != 10 {
			t.Fatalf("Point(a) after rejected payload %d = %+v/%v, want the progress kept", i, view, ok)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if got := fresh.Epoch(); got != 0 {
			t.Fatalf("Epoch() after rejected payload %d = %d, want 0", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := advancePoint(t, fresh, "a", impl.FactionBlue, 5); got.Blue != 5 || got.Revision != 3 {
		t.Fatalf("Advance after rejected payloads = %+v, want five blue progress", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAdvancesOnDistinctPoints(t *testing.T) {
	cfg := impl.Config{MaxPoints: 8, MaxProgress: 100, CaptureLine: 25, MaxScan: 64}
	capture := impl.NewBattlefieldCapture(cfg)
	names := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, name := range names {
		registerPoint(t, capture, name)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(names))
	for index, name := range names {
		wg.Add(1)
		go func(index int, name string) {
			defer wg.Done()
			if _, err := capture.Advance(name, impl.FactionRed, int32(index+10)); err != nil {
				failures <- err
			}
		}(index, name)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Advance: %v", err)
	}
	if got := capture.PointCount(); got != len(names) {
		t.Fatalf("PointCount() = %d, want %d", got, len(names))
	}
	stats := capture.Stats()
	if stats.Advances != int64(len(names)) || stats.Rejects != 0 || stats.ProgressAdded != 75 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want one advance per point", stats)
	}
	if got := capture.Summary(); got != (impl.Summary{Points: 6, Red: 0, Blue: 0, Neutral: 6, Contested: 0, Epoch: 0, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want six neutral points", got)
	}
	if err := capture.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

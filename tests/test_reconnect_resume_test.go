package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-reconnect-resume"
)

func testResumeConfig() impl.Config {
	return impl.Config{
		MaxSessions: 6,
		GraceTicks:  30,
		MaxRenewals: 2,
		MaxScan:     16,
	}
}

func newResumeLedger(t *testing.T) *impl.SessionResumeLedger {
	t.Helper()
	return impl.NewSessionResumeLedger(testResumeConfig())
}

func attachSession(t *testing.T, ledger *impl.SessionResumeLedger, session string) impl.AttachReceipt {
	t.Helper()
	receipt, err := ledger.Attach(session)
	if err != nil {
		t.Fatalf("Attach(%s): %v", session, err)
	}
	checkResumeScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func detachSession(t *testing.T, ledger *impl.SessionResumeLedger, session string) impl.DetachReceipt {
	t.Helper()
	receipt, err := ledger.Detach(session)
	if err != nil {
		t.Fatalf("Detach(%s): %v", session, err)
	}
	checkResumeScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func resumeSession(t *testing.T, ledger *impl.SessionResumeLedger, token impl.ResumeToken) impl.ResumeReceipt {
	t.Helper()
	receipt, err := ledger.Resume(token)
	if err != nil {
		t.Fatalf("Resume(%s, generation %d): %v", token.Session, token.Generation, err)
	}
	checkResumeScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func renewSession(t *testing.T, ledger *impl.SessionResumeLedger, session string) impl.RenewReceipt {
	t.Helper()
	receipt, err := ledger.Renew(session)
	if err != nil {
		t.Fatalf("Renew(%s): %v", session, err)
	}
	checkResumeScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func closeSession(t *testing.T, ledger *impl.SessionResumeLedger, session string) impl.CloseReceipt {
	t.Helper()
	receipt, err := ledger.Close(session)
	if err != nil {
		t.Fatalf("Close(%s): %v", session, err)
	}
	checkResumeScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func advanceResumeClock(t *testing.T, ledger *impl.SessionResumeLedger, tick uint64) impl.AdvanceReport {
	t.Helper()
	report, err := ledger.Advance(tick)
	if err != nil {
		t.Fatalf("Advance(%d): %v", tick, err)
	}
	checkResumeScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func sweepResumeSettled(t *testing.T, ledger *impl.SessionResumeLedger) impl.SweepReport {
	t.Helper()
	report, err := ledger.Sweep()
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if report.Scanned < 0 || report.Scanned > ledger.Config().MaxScan {
		t.Fatalf("sweep inspected %d entries, want at most %d", report.Scanned, ledger.Config().MaxScan)
	}
	return report
}

func checkResumeScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantResumeStrings(t *testing.T, what string, got, want []string) {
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

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewSessionResumeLedger(testResumeConfig())
	if got := ledger.Config(); got != testResumeConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testResumeConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Now(); got != 1 {
		t.Fatalf("Now() = %d, want 1", got)
	}
	if got := ledger.Sessions(); len(got) != 0 {
		t.Fatalf("Sessions() = %v, want none", got)
	}
	if got := ledger.Live(); len(got) != 0 {
		t.Fatalf("Live() = %v, want none", got)
	}
	if got := ledger.Suspended(); len(got) != 0 {
		t.Fatalf("Suspended() = %v, want none", got)
	}
	if view, ok := ledger.Session("sess-1"); ok || view.Session != "" {
		t.Fatalf("Session(sess-1) = %+v/%v, want no row", view, ok)
	}
	if got := ledger.Deadline("sess-1"); got != 0 {
		t.Fatalf("Deadline(sess-1) = %d, want 0", got)
	}
	if got := ledger.SessionGeneration("sess-1"); got != 0 {
		t.Fatalf("SessionGeneration(sess-1) = %d, want 0", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastAttach(); got != (impl.AttachReceipt{}) {
		t.Fatalf("LastAttach() = %+v, want zero", got)
	}
	if got := ledger.LastDetach(); got != (impl.DetachReceipt{}) {
		t.Fatalf("LastDetach() = %+v, want zero", got)
	}
	if got := ledger.LastResume(); got != (impl.ResumeReceipt{}) {
		t.Fatalf("LastResume() = %+v, want zero", got)
	}
	if got := ledger.LastSweep(); got.Settled != 0 || len(got.Dropped) != 0 || got.Sessions != 0 {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newResumeLedger(t)
	attachSession(t, ledger, "sess-1")
	attachSession(t, ledger, "sess-2")
	detachSession(t, ledger, "sess-1")
	before := ledger.Generation()
	tight := testResumeConfig()
	tight.MaxSessions = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the session count = %v, want ErrConfig", err)
	}
	tight = testResumeConfig()
	tight.GraceTicks = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no grace window = %v, want ErrConfig", err)
	}
	tight = testResumeConfig()
	tight.MaxRenewals = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no renewal budget = %v, want ErrConfig", err)
	}
	tight = testResumeConfig()
	tight.MaxScan = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testResumeConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after rejected configures = %d, want %d", got, before)
	}
	wide := impl.Config{
		MaxSessions: 8,
		GraceTicks:  40,
		MaxRenewals: 3,
		MaxScan:     24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after an accepted configure = %d, want %d", got, before)
	}
	attachSession(t, ledger, "sess-3")
	if got := ledger.Deadline("sess-1"); got != 31 {
		t.Fatalf("Deadline(sess-1) = %d, want the existing window kept", got)
	}
	stats := ledger.Stats()
	if stats.Attached != 3 || stats.Detached != 1 || stats.Rejected != 4 || stats.Revision != before+1 {
		t.Fatalf("Stats() = %+v, want three attaches, one detach and four rejections", stats)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAttachOpensLiveSessions(t *testing.T) {
	ledger := newResumeLedger(t)
	first := attachSession(t, ledger, "sess-1")
	if first.Session != "sess-1" || first.Tick != 1 {
		t.Fatalf("Attach(sess-1) = %+v, want a first-tick session", first)
	}
	if got := ledger.LastAttach(); got != first {
		t.Fatalf("LastAttach() = %+v, want %+v", got, first)
	}
	if view, ok := ledger.Session("sess-1"); !ok || view != (impl.SessionView{
		Session: "sess-1", State: impl.SessionLive, Deadline: 0, Renewals: 0, Resumes: 0, ResumeGeneration: 0, Tick: 1,
	}) {
		t.Fatalf("Session(sess-1) = %+v/%v, want a live session", view, ok)
	}
	attachSession(t, ledger, "sess-2")
	wantResumeStrings(t, "Sessions()", ledger.Sessions(), []string{"sess-1", "sess-2"})
	wantResumeStrings(t, "Live()", ledger.Live(), []string{"sess-1", "sess-2"})
	wantResumeStrings(t, "Suspended()", ledger.Suspended(), nil)
	if got := ledger.Deadline("sess-1"); got != 0 {
		t.Fatalf("Deadline(sess-1) = %d, want no grace window while live", got)
	}
	if _, err := ledger.Attach(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Attach with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.Attach("sess-1"); !errors.Is(err, impl.ErrDuplicateSession) {
		t.Fatalf("repeated Attach = %v, want ErrDuplicateSession", err)
	}
	stats := ledger.Stats()
	if stats.Attached != 2 || stats.Rejected != 2 || stats.Sessions != 2 {
		t.Fatalf("Stats() = %+v, want two attached sessions and two rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDetachSuspendsWithGraceDeadline(t *testing.T) {
	ledger := newResumeLedger(t)
	attachSession(t, ledger, "sess-1")
	detached := detachSession(t, ledger, "sess-1")
	if detached.Token != (impl.ResumeToken{Session: "sess-1", Generation: 1, Deadline: 31}) {
		t.Fatalf("Detach(sess-1) = %+v, want a first suspension until tick 31", detached.Token)
	}
	if got := ledger.LastDetach(); got.Token != detached.Token {
		t.Fatalf("LastDetach() = %+v, want the accepted token", got)
	}
	if view, ok := ledger.Session("sess-1"); !ok || view.State != impl.SessionSuspended || view.Deadline != 31 || view.Renewals != 0 || view.Resumes != 0 || view.Tick != 1 {
		t.Fatalf("Session(sess-1) = %+v/%v, want a suspended session until tick 31", view, ok)
	}
	if got := ledger.Deadline("sess-1"); got != 31 {
		t.Fatalf("Deadline(sess-1) = %d, want 31", got)
	}
	wantResumeStrings(t, "Live()", ledger.Live(), nil)
	wantResumeStrings(t, "Suspended()", ledger.Suspended(), []string{"sess-1"})
	if _, err := ledger.Detach("sess-1"); !errors.Is(err, impl.ErrNotLive) {
		t.Fatalf("repeated Detach = %v, want ErrNotLive", err)
	}
	if _, err := ledger.Detach("sess-9"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Detach of an unknown session = %v, want ErrUnknownSession", err)
	}
	advance := advanceResumeClock(t, ledger, 20)
	if advance.Tick != 20 || advance.Previous != 1 || advance.Suspended != 1 || advance.Expired != 0 {
		t.Fatalf("Advance(20) = %+v, want the suspension kept inside its window", advance)
	}
	if view, ok := ledger.Session("sess-1"); !ok || view.State != impl.SessionSuspended || view.Deadline != 31 {
		t.Fatalf("Session(sess-1) after the advance = %+v/%v, want the grace window kept", view, ok)
	}
	stats := ledger.Stats()
	if stats.Detached != 1 || stats.Rejected != 2 || stats.Suspended != 1 {
		t.Fatalf("Stats() = %+v, want one detach and two rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRenewExtendsGraceWindow(t *testing.T) {
	ledger := newResumeLedger(t)
	attachSession(t, ledger, "sess-1")
	detached := detachSession(t, ledger, "sess-1")
	advanceResumeClock(t, ledger, 5)
	first := renewSession(t, ledger, "sess-1")
	if first.Session != "sess-1" || first.Deadline != 36 || first.Renewals != 1 {
		t.Fatalf("Renew(sess-1) = %+v, want the window extended to tick 36", first)
	}
	if got := ledger.Deadline("sess-1"); got != 36 {
		t.Fatalf("Deadline(sess-1) = %d, want 36", got)
	}
	second := renewSession(t, ledger, "sess-1")
	if second.Deadline != 36 || second.Renewals != 2 {
		t.Fatalf("Renew(sess-1) = %+v, want the second renewal recorded", second)
	}
	if view, ok := ledger.Session("sess-1"); !ok || view.Renewals != 2 || view.Deadline != 36 || view.State != impl.SessionSuspended {
		t.Fatalf("Session(sess-1) = %+v/%v, want two renewals over the suspended session", view, ok)
	}
	if _, err := ledger.Renew("sess-1"); !errors.Is(err, impl.ErrRenewLimit) {
		t.Fatalf("Renew past the budget = %v, want ErrRenewLimit", err)
	}
	resumed := resumeSession(t, ledger, detached.Token)
	if resumed.Session != "sess-1" || resumed.ResumeGeneration != 1 || resumed.Resumes != 1 {
		t.Fatalf("Resume(sess-1) = %+v, want the first resume generation", resumed)
	}
	stats := ledger.Stats()
	if stats.Renewed != 2 || stats.Resumed != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two renewals, one resume and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResumeReopensSuspendedSession(t *testing.T) {
	ledger := newResumeLedger(t)
	attachSession(t, ledger, "sess-1")
	detached := detachSession(t, ledger, "sess-1")
	advanceResumeClock(t, ledger, 5)
	resumed := resumeSession(t, ledger, detached.Token)
	if resumed.Session != "sess-1" || resumed.ResumeGeneration != 1 || resumed.Resumes != 1 {
		t.Fatalf("Resume(sess-1) = %+v, want the first resume", resumed)
	}
	if got := ledger.LastResume(); got != resumed {
		t.Fatalf("LastResume() = %+v, want %+v", got, resumed)
	}
	if view, ok := ledger.Session("sess-1"); !ok || view.State != impl.SessionLive || view.ResumeGeneration != 1 || view.Resumes != 1 || view.Deadline != 0 {
		t.Fatalf("Session(sess-1) = %+v/%v, want a live resumed session", view, ok)
	}
	if got := ledger.SessionGeneration("sess-1"); got != 1 {
		t.Fatalf("SessionGeneration(sess-1) = %d, want 1", got)
	}
	wantResumeStrings(t, "Live()", ledger.Live(), []string{"sess-1"})
	wantResumeStrings(t, "Suspended()", ledger.Suspended(), nil)
	if _, err := ledger.Resume(detached.Token); !errors.Is(err, impl.ErrNotSuspended) {
		t.Fatalf("repeated Resume = %v, want ErrNotSuspended", err)
	}
	if _, err := ledger.Resume(impl.ResumeToken{Session: "sess-9", Generation: 1, Deadline: 31}); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Resume of an unknown session = %v, want ErrUnknownSession", err)
	}
	stats := ledger.Stats()
	if stats.Resumed != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one resume and two rejections", stats)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCloseSettlesSessions(t *testing.T) {
	ledger := newResumeLedger(t)
	attachSession(t, ledger, "sess-1")
	attachSession(t, ledger, "sess-2")
	attachSession(t, ledger, "sess-3")
	closed := closeSession(t, ledger, "sess-1")
	if closed.Session != "sess-1" || closed.State != impl.SessionClosed {
		t.Fatalf("Close(sess-1) = %+v, want a closed session", closed)
	}
	if view, ok := ledger.Session("sess-1"); !ok || view.State != impl.SessionClosed {
		t.Fatalf("Session(sess-1) = %+v/%v, want it closed", view, ok)
	}
	wantResumeStrings(t, "Live()", ledger.Live(), []string{"sess-2", "sess-3"})
	detachSession(t, ledger, "sess-2")
	if _, err := ledger.Close("sess-2"); err != nil {
		t.Fatalf("Close(sess-2) from the suspended state: %v", err)
	}
	if _, err := ledger.Close("sess-1"); !errors.Is(err, impl.ErrSettledSession) {
		t.Fatalf("repeated Close = %v, want ErrSettledSession", err)
	}
	if _, err := ledger.Close("sess-9"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Close of an unknown session = %v, want ErrUnknownSession", err)
	}
	closeSession(t, ledger, "sess-3")
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 3, Live: 0, Suspended: 0, Settled: 3, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want three settled sessions", got)
	}
	report := sweepResumeSettled(t, ledger)
	if report.Settled != 3 || report.Sessions != 0 {
		t.Fatalf("Sweep() = %+v, want three settled rows dropped", report)
	}
	wantResumeStrings(t, "Sweep().Dropped", report.Dropped, []string{"sess-1", "sess-2", "sess-3"})
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() after the sweep = %+v, want an empty table", got)
	}
	stats := ledger.Stats()
	if stats.Closed != 3 || stats.Rejected != 2 || stats.Sweeps != 1 {
		t.Fatalf("Stats() = %+v, want three closes, one sweep and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedAttachAndTokens(t *testing.T) {
	ledger := newResumeLedger(t)
	if _, err := ledger.Attach(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Attach with an empty identifier = %v, want ErrArgument", err)
	}
	attachSession(t, ledger, "sess-1")
	if _, err := ledger.Attach("sess-1"); !errors.Is(err, impl.ErrDuplicateSession) {
		t.Fatalf("repeated Attach = %v, want ErrDuplicateSession", err)
	}
	if _, err := ledger.Detach("sess-9"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Detach of an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := ledger.Resume(impl.ResumeToken{Session: "sess-9", Generation: 1, Deadline: 31}); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Resume of an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := ledger.Resume(impl.ResumeToken{}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Resume with an empty session = %v, want ErrArgument", err)
	}
	if view, ok := ledger.Session("sess-1"); !ok || view.State != impl.SessionLive {
		t.Fatalf("Session(sess-1) = %+v/%v, want the live session unchanged", view, ok)
	}
	stats := ledger.Stats()
	if stats.Attached != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one attach and five rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDetachAndResumeInWrongState(t *testing.T) {
	ledger := newResumeLedger(t)
	attachSession(t, ledger, "sess-1")
	attachSession(t, ledger, "sess-2")
	if _, err := ledger.Resume(impl.ResumeToken{Session: "sess-1", Generation: 1, Deadline: 31}); !errors.Is(err, impl.ErrNotSuspended) {
		t.Fatalf("Resume of a live session = %v, want ErrNotSuspended", err)
	}
	detached := detachSession(t, ledger, "sess-1")
	if _, err := ledger.Detach("sess-1"); !errors.Is(err, impl.ErrNotLive) {
		t.Fatalf("repeated Detach = %v, want ErrNotLive", err)
	}
	resumeSession(t, ledger, detached.Token)
	if _, err := ledger.Resume(detached.Token); !errors.Is(err, impl.ErrNotSuspended) {
		t.Fatalf("repeated Resume = %v, want ErrNotSuspended", err)
	}
	if _, err := ledger.Close("sess-1"); err != nil {
		t.Fatalf("Close(sess-1): %v", err)
	}
	if _, err := ledger.Resume(detached.Token); !errors.Is(err, impl.ErrNotSuspended) {
		t.Fatalf("Resume of a closed session = %v, want ErrNotSuspended", err)
	}
	if _, err := ledger.Detach("sess-2"); err != nil {
		t.Fatalf("Detach(sess-2): %v", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 4 || stats.Resumed != 1 {
		t.Fatalf("Stats() = %+v, want one resume and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectGraceRenewAndExpiryMisuse(t *testing.T) {
	ledger := newResumeLedger(t)
	attachSession(t, ledger, "sess-1")
	if _, err := ledger.Renew("sess-1"); !errors.Is(err, impl.ErrNotSuspended) {
		t.Fatalf("Renew of a live session = %v, want ErrNotSuspended", err)
	}
	if _, err := ledger.Renew("sess-9"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Renew of an unknown session = %v, want ErrUnknownSession", err)
	}
	detached := detachSession(t, ledger, "sess-1")
	renewSession(t, ledger, "sess-1")
	renewSession(t, ledger, "sess-1")
	if _, err := ledger.Renew("sess-1"); !errors.Is(err, impl.ErrRenewLimit) {
		t.Fatalf("Renew past the budget = %v, want ErrRenewLimit", err)
	}
	advance := advanceResumeClock(t, ledger, 100)
	if advance.Tick != 100 || advance.Previous != 1 || advance.Suspended != 0 || advance.Expired != 1 {
		t.Fatalf("Advance(100) = %+v, want the suspension settled as expired", advance)
	}
	if view, ok := ledger.Session("sess-1"); !ok || view.State != impl.SessionExpired || view.Deadline != 31 {
		t.Fatalf("Session(sess-1) = %+v/%v, want the expired state", view, ok)
	}
	wantResumeStrings(t, "Suspended()", ledger.Suspended(), nil)
	if _, err := ledger.Resume(detached.Token); !errors.Is(err, impl.ErrGraceExpired) {
		t.Fatalf("Resume past the deadline = %v, want ErrGraceExpired", err)
	}
	if _, err := ledger.Close("sess-1"); !errors.Is(err, impl.ErrSettledSession) {
		t.Fatalf("Close of an expired session = %v, want ErrSettledSession", err)
	}
	if got := ledger.Stats().Expired; got != 1 {
		t.Fatalf("Stats().Expired = %d, want 1", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 5 || stats.Renewed != 2 {
		t.Fatalf("Stats() = %+v, want two renewals and five rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSessionAndRenewalCaps(t *testing.T) {
	cfg := impl.Config{
		MaxSessions: 2,
		GraceTicks:  30,
		MaxRenewals: 1,
		MaxScan:     8,
	}
	ledger := impl.NewSessionResumeLedger(cfg)
	attachSession(t, ledger, "sess-1")
	attachSession(t, ledger, "sess-2")
	if _, err := ledger.Attach("sess-3"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("Attach past the session cap = %v, want ErrSessionLimit", err)
	}
	detachSession(t, ledger, "sess-1")
	renewSession(t, ledger, "sess-1")
	if _, err := ledger.Renew("sess-1"); !errors.Is(err, impl.ErrRenewLimit) {
		t.Fatalf("Renew past the renewal cap = %v, want ErrRenewLimit", err)
	}
	tight := cfg
	tight.MaxSessions = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the session count = %v, want ErrConfig", err)
	}
	tight = cfg
	tight.GraceTicks = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no grace window = %v, want ErrConfig", err)
	}
	tight = cfg
	tight.MaxRenewals = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no renewal budget = %v, want ErrConfig", err)
	}
	if got := ledger.Deadline("sess-1"); got != 31 {
		t.Fatalf("Deadline(sess-1) = %d, want the accepted renewal kept", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 2, Live: 1, Suspended: 1, Settled: 0, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one live and one suspended session", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 5 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want five rejections at revision 4", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnResumeOperations(t *testing.T) {
	ledger := impl.NewSessionResumeLedger(impl.Config{
		MaxSessions: 6,
		GraceTicks:  30,
		MaxRenewals: 2,
		MaxScan:     16,
	})
	sessions := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, session := range sessions {
		attachSession(t, ledger, session)
	}
	tokens := make([]impl.ResumeToken, 0, 3)
	for _, session := range []string{"p0", "p1", "p2"} {
		tokens = append(tokens, detachSession(t, ledger, session).Token)
	}
	advanceResumeClock(t, ledger, 5)
	renewSession(t, ledger, "p0")
	resumeSession(t, ledger, tokens[1])
	closeSession(t, ledger, "p3")
	report := sweepResumeSettled(t, ledger)
	if report.Settled != 1 || report.Sessions != 5 {
		t.Fatalf("Sweep() = %+v, want the closed row dropped", report)
	}
	if got := ledger.Stats().Scanned; got < 1 || got > 16 {
		t.Fatalf("Stats().Scanned = %d, want between 1 and 16", got)
	}
	wantResumeStrings(t, "Sessions() after the sweep", ledger.Sessions(), []string{"p0", "p1", "p2", "p4", "p5"})
	if got := ledger.Summary(); got.Sessions != 5 || got.Suspended != 2 || got.Live != 3 {
		t.Fatalf("Summary() = %+v, want two suspended and three live sessions", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newResumeLedger(t)
	attachSession(t, source, "sess-1")
	attachSession(t, source, "sess-2")
	attachSession(t, source, "sess-3")
	detachSession(t, source, "sess-1")
	second := detachSession(t, source, "sess-2")
	advanceResumeClock(t, source, 5)
	resumeSession(t, source, second.Token)
	closeSession(t, source, "sess-3")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSessionResumeLedger(impl.Config{
		MaxSessions: 10,
		GraceTicks:  40,
		MaxRenewals: 3,
		MaxScan:     24,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testResumeConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Now(); got != 6 {
		t.Fatalf("Now() after restore = %d, want 6", got)
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view, ok := fresh.Session("sess-1"); !ok || view.State != impl.SessionSuspended || view.Deadline != 31 || view.Tick != 1 {
		t.Fatalf("Session(sess-1) after restore = %+v/%v, want the suspension kept", view, ok)
	}
	if view, ok := fresh.Session("sess-2"); !ok || view.State != impl.SessionLive || view.ResumeGeneration != 1 || view.Resumes != 1 {
		t.Fatalf("Session(sess-2) after restore = %+v/%v, want the resumed session", view, ok)
	}
	if view, ok := fresh.Session("sess-3"); !ok || view.State != impl.SessionClosed {
		t.Fatalf("Session(sess-3) after restore = %+v/%v, want the closed session", view, ok)
	}
	if got := fresh.SessionGeneration("sess-2"); got != 1 {
		t.Fatalf("SessionGeneration(sess-2) after restore = %d, want 1", got)
	}
	wantResumeStrings(t, "Live() after restore", fresh.Live(), []string{"sess-2"})
	wantResumeStrings(t, "Suspended() after restore", fresh.Suspended(), []string{"sess-1"})
	detached := detachSession(t, fresh, "sess-2")
	if detached.Token.Generation != 1 || detached.Token.Deadline != 36 {
		t.Fatalf("Detach(sess-2) after restore = %+v, want the restored clock and suspension generation", detached.Token)
	}
	resumed := resumeSession(t, fresh, detached.Token)
	if resumed.ResumeGeneration != 2 || resumed.Resumes != 2 {
		t.Fatalf("Resume(sess-2) after restore = %+v, want the second resume generation", resumed)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newResumeLedger(t)
	attachSession(t, ledger, "sess-1")
	detached := detachSession(t, ledger, "sess-1")
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := ledger.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-resume-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if view, ok := ledger.Session("sess-1"); !ok || view.State != impl.SessionSuspended || view.Deadline != 31 {
			t.Fatalf("Session(sess-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := ledger.Stats().Restores; got != 0 {
			t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
		}
	}
	if err := ledger.Restore(data); err != nil {
		t.Fatalf("Restore of the self-produced payload: %v", err)
	}
	if got := ledger.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	resumed := resumeSession(t, ledger, detached.Token)
	if resumed.ResumeGeneration != 1 {
		t.Fatalf("Resume after restore = %+v, want the first resume generation", resumed)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelResumesOnDistinctSessions(t *testing.T) {
	ledger := impl.NewSessionResumeLedger(impl.Config{
		MaxSessions: 6,
		GraceTicks:  30,
		MaxRenewals: 2,
		MaxScan:     16,
	})
	sessions := []string{"sess-0", "sess-1", "sess-2", "sess-3", "sess-4", "sess-5"}
	tokens := make([]impl.ResumeToken, 0, len(sessions))
	for _, session := range sessions {
		attachSession(t, ledger, session)
		tokens = append(tokens, detachSession(t, ledger, session).Token)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(tokens))
	for _, token := range tokens {
		wg.Add(1)
		go func(token impl.ResumeToken) {
			defer wg.Done()
			if _, err := ledger.Resume(token); err != nil {
				failures <- err
			}
		}(token)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Resume: %v", err)
	}
	for _, session := range sessions {
		if view, ok := ledger.Session(session); !ok || view.State != impl.SessionLive || view.ResumeGeneration != 1 || view.Resumes != 1 {
			t.Fatalf("Session(%s) = %+v/%v, want one resume", session, view, ok)
		}
	}
	wantResumeStrings(t, "Live()", ledger.Live(), sessions)
	wantResumeStrings(t, "Suspended()", ledger.Suspended(), nil)
	stats := ledger.Stats()
	if stats.Resumed != 6 || stats.Rejected != 0 || stats.Suspended != 0 {
		t.Fatalf("Stats() = %+v, want six resumes over distinct sessions", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 6, Live: 6, Suspended: 0, Settled: 0, Revision: 18}) {
		t.Fatalf("Summary() = %+v, want six live sessions", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

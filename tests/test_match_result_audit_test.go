package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-match-result-audit"
)

func testAuditConfig() impl.Config {
	return impl.Config{
		MaxMatches:        4,
		MaxEventsPerMatch: 8,
		MaxScan:           16,
	}
}

func newAuditor(t *testing.T) *impl.MatchResultAuditor {
	t.Helper()
	return impl.NewMatchResultAuditor(testAuditConfig())
}

func openMatch(t *testing.T, auditor *impl.MatchResultAuditor, match string) impl.MatchView {
	t.Helper()
	view, err := auditor.OpenMatch(match)
	if err != nil {
		t.Fatalf("OpenMatch(%s): %v", match, err)
	}
	return view
}

func recordEvent(t *testing.T, auditor *impl.MatchResultAuditor, match, kind string, value int32) impl.RecordReceipt {
	t.Helper()
	receipt, err := auditor.Record(match, kind, value)
	if err != nil {
		t.Fatalf("Record(%s, %s, %d): %v", match, kind, value, err)
	}
	if receipt.Scanned < 1 || receipt.Scanned > auditor.Config().MaxScan {
		t.Fatalf("Record inspected %d events, want within the scan budget", receipt.Scanned)
	}
	return receipt
}

func settleMatch(t *testing.T, auditor *impl.MatchResultAuditor, match string) impl.SettleReport {
	t.Helper()
	report, err := auditor.Settle(match)
	if err != nil {
		t.Fatalf("Settle(%s): %v", match, err)
	}
	return report
}

func checkAuditScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation inspected %d events, want between 0 and %d", scanned, max)
	}
}

func wantAuditStrings(t *testing.T, what string, got, want []string) {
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

func wantEvents(t *testing.T, what string, got, want []impl.EventView) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func TestNewAuditorReportsEmptyState(t *testing.T) {
	auditor := impl.NewMatchResultAuditor(testAuditConfig())
	if got := auditor.Config(); got != testAuditConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testAuditConfig())
	}
	if got := auditor.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := auditor.Batch(); got != 1 {
		t.Fatalf("Batch() = %d, want 1", got)
	}
	if got := auditor.MatchCount(); got != 0 {
		t.Fatalf("MatchCount() = %d, want 0", got)
	}
	wantAuditStrings(t, "Matches()", auditor.Matches(), nil)
	if view, ok := auditor.Match("match-1"); ok || view.Match != "" {
		t.Fatalf("Match(match-1) = %+v/%v, want no match", view, ok)
	}
	wantEvents(t, "Events(match-1)", auditor.Events("match-1"), nil)
	if view, ok := auditor.Event("match-1", 1); ok || view.Match != "" {
		t.Fatalf("Event(match-1, 1) = %+v/%v, want no event", view, ok)
	}
	if got := auditor.RecordCount("match-1"); got != 0 {
		t.Fatalf("RecordCount(match-1) = %d, want 0", got)
	}
	if view, ok := auditor.Score("match-1"); ok || view.Match != "" {
		t.Fatalf("Score(match-1) = %+v/%v, want no result", view, ok)
	}
	if view, ok := auditor.OpenSettle(); ok || view.Match != "" {
		t.Fatalf("OpenSettle() = %+v/%v, want no settlement", view, ok)
	}
	if got := auditor.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := auditor.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := auditor.LastRecord(); got != (impl.RecordReceipt{}) {
		t.Fatalf("LastRecord() = %+v, want zero", got)
	}
	if got := auditor.LastSettle(); got != (impl.SettleReport{}) {
		t.Fatalf("LastSettle() = %+v, want zero", got)
	}
	if got := auditor.LastAudit(); got != (impl.AuditReport{}) {
		t.Fatalf("LastAudit() = %+v, want zero", got)
	}
	if got := auditor.LastSeal(); got != (impl.SealReport{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if _, err := auditor.Record("match-1", "kill", 1); !errors.Is(err, impl.ErrUnknownMatch) {
		t.Fatalf("Record for an unknown match = %v, want ErrUnknownMatch", err)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate() on an empty auditor: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	auditor := newAuditor(t)
	openMatch(t, auditor, "match-1")
	openMatch(t, auditor, "match-2")
	tight := testAuditConfig()
	tight.MaxMatches = 1
	if err := auditor.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the match count = %v, want ErrConfig", err)
	}
	if err := auditor.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := auditor.Configure(impl.Config{MaxMatches: 4, MaxEventsPerMatch: 8, MaxScan: -1}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if got := auditor.Config(); got != testAuditConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxMatches: 6, MaxEventsPerMatch: 10, MaxScan: 24}
	if err := auditor.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := auditor.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	openMatch(t, auditor, "match-3")
	stats := auditor.Stats()
	if stats.Opened != 3 || stats.Rejected != 3 || stats.Matches != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three matches and three rejections", stats)
	}
	if got := auditor.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenMatchAndRecordEvents(t *testing.T) {
	auditor := newAuditor(t)
	first := openMatch(t, auditor, "match-1")
	if first != (impl.MatchView{Match: "match-1", Revision: 1}) {
		t.Fatalf("OpenMatch(match-1) = %+v, want an empty log at revision 1", first)
	}
	if _, err := auditor.OpenMatch("match-1"); !errors.Is(err, impl.ErrDuplicateMatch) {
		t.Fatalf("repeated OpenMatch = %v, want ErrDuplicateMatch", err)
	}
	if _, err := auditor.OpenMatch(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenMatch with an empty match = %v, want ErrArgument", err)
	}
	openMatch(t, auditor, "match-2")
	wantAuditStrings(t, "Matches()", auditor.Matches(), []string{"match-1", "match-2"})
	wantEvents(t, "Events(match-1)", auditor.Events("match-1"), nil)
	if view, ok := auditor.Score("match-1"); ok || view.Match != "" {
		t.Fatalf("Score before settling = %+v/%v, want no result", view, ok)
	}
	receipt := recordEvent(t, auditor, "match-1", "kill", 2)
	receipt.Scanned = 0
	if receipt != (impl.RecordReceipt{Match: "match-1", Seq: 1, Kind: "kill", Value: 2, Events: 1, LogLength: 1, Revision: 3}) {
		t.Fatalf("Record(match-1, kill, 2) = %+v, want the first event at revision 3", receipt)
	}
	second := recordEvent(t, auditor, "match-1", "flag", 1)
	second.Scanned = 0
	if second != (impl.RecordReceipt{Match: "match-1", Seq: 2, Kind: "flag", Value: 1, Events: 2, LogLength: 2, Revision: 4}) {
		t.Fatalf("Record(match-1, flag, 1) = %+v, want the second event at revision 4", second)
	}
	wantEvents(t, "Events(match-1)", auditor.Events("match-1"), []impl.EventView{
		{Match: "match-1", Seq: 1, Kind: "kill", Value: 2},
		{Match: "match-1", Seq: 2, Kind: "flag", Value: 1},
	})
	if view, ok := auditor.Event("match-1", 2); !ok || view != (impl.EventView{Match: "match-1", Seq: 2, Kind: "flag", Value: 1}) {
		t.Fatalf("Event(match-1, 2) = %+v/%v, want the second event", view, ok)
	}
	if view, ok := auditor.Event("match-1", 3); ok || view.Seq != 0 {
		t.Fatalf("Event(match-1, 3) = %+v/%v, want no event", view, ok)
	}
	if got := auditor.RecordCount("match-1"); got != 2 {
		t.Fatalf("RecordCount(match-1) = %d, want 2", got)
	}
	view, ok := auditor.Match("match-1")
	if !ok {
		t.Fatalf("Match(match-1) reported no match")
	}
	view.Revision = 0
	if view != (impl.MatchView{Match: "match-1", Events: 2, LogLength: 2}) {
		t.Fatalf("Match(match-1) = %+v, want the two-event log", view)
	}
	stats := auditor.Stats()
	if stats.Opened != 2 || stats.Recorded != 2 || stats.Rejected != 2 || stats.Matches != 2 || stats.Events != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two matches over two events", stats)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSettleComputesResult(t *testing.T) {
	auditor := newAuditor(t)
	openMatch(t, auditor, "match-1")
	recordEvent(t, auditor, "match-1", "kill", 2)
	recordEvent(t, auditor, "match-1", "flag", 1)
	report := settleMatch(t, auditor, "match-1")
	if report != (impl.SettleReport{Match: "match-1", Score: 3, Events: 2, Kills: 1, Flags: 1, Batch: 1, LogLength: 2, Committed: true, Scanned: 2, Revision: 4}) {
		t.Fatalf("Settle(match-1) = %+v, want the two-event result at revision 4", report)
	}
	if got := auditor.LastSettle(); got != report {
		t.Fatalf("LastSettle() = %+v, want %+v", got, report)
	}
	if view, ok := auditor.Score("match-1"); !ok || view != (impl.ScoreView{
		Match: "match-1", Score: 3, Events: 2, Kills: 1, Flags: 1, LogLength: 2, Batch: 1, AuditCursor: 2, Revision: 4,
	}) {
		t.Fatalf("Score(match-1) = %+v/%v, want the settled result", view, ok)
	}
	recordEvent(t, auditor, "match-1", "kill", 3)
	if view, ok := auditor.Score("match-1"); !ok || view.Score != 3 || view.Events != 2 || view.LogLength != 2 || view.AuditCursor != 2 || view.Revision != 4 {
		t.Fatalf("Score(match-1) after one more event = %+v/%v, want the result kept until an appeal", view, ok)
	}
	if _, err := auditor.Settle("match-1"); !errors.Is(err, impl.ErrAlreadySettled) {
		t.Fatalf("repeated Settle = %v, want ErrAlreadySettled", err)
	}
	stats := auditor.Stats()
	if stats.Settles != 1 || stats.Recorded != 3 || stats.Rejected != 1 || stats.Events != 3 || stats.Results != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one result over three events", stats)
	}
	if got := auditor.Summary(); got != (impl.Summary{Matches: 1, Events: 3, Results: 1, Sealed: 0, Batch: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one result", got)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAuditReconcilesGrownLog(t *testing.T) {
	auditor := newAuditor(t)
	openMatch(t, auditor, "match-1")
	recordEvent(t, auditor, "match-1", "kill", 2)
	recordEvent(t, auditor, "match-1", "flag", 1)
	settleMatch(t, auditor, "match-1")
	recordEvent(t, auditor, "match-1", "assist", 4)
	report, err := auditor.Audit("match-1")
	if err != nil {
		t.Fatalf("Audit(match-1): %v", err)
	}
	checkAuditScan(t, report.Scanned, auditor.Config().MaxScan)
	if report != (impl.AuditReport{Match: "match-1", Score: 7, Result: 3, Scanned: 1, Cursor: 3, CaughtUp: true, Revision: 6}) {
		t.Fatalf("Audit(match-1) = %+v, want the appended event folded into the reconciled score", report)
	}
	if got := auditor.LastAudit(); got != report {
		t.Fatalf("LastAudit() = %+v, want %+v", got, report)
	}
	if view, ok := auditor.Score("match-1"); !ok || view.Score != 3 || view.LogLength != 2 || view.AuditCursor != 3 {
		t.Fatalf("Score(match-1) after the audit = %+v/%v, want the recorded result kept", view, ok)
	}
	appeal, err := auditor.Appeal("match-1")
	if err != nil {
		t.Fatalf("Appeal(match-1): %v", err)
	}
	if appeal != (impl.AppealReport{Match: "match-1", Score: 7, Events: 3, Kills: 1, Flags: 1, Assists: 1, Batch: 1, LogLength: 3, Scanned: 3, Revision: 7}) {
		t.Fatalf("Appeal(match-1) = %+v, want the recomputed result at revision 7", appeal)
	}
	if view, ok := auditor.Score("match-1"); !ok || view.Score != 7 || view.Events != 3 || view.Assists != 1 || view.LogLength != 3 || view.AuditCursor != 3 || view.Revision != 7 {
		t.Fatalf("Score(match-1) after the appeal = %+v/%v, want the recomputed result", view, ok)
	}
	stats := auditor.Stats()
	if stats.Settles != 1 || stats.Audits != 1 || stats.Appeals != 1 || stats.Recorded != 3 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one audit and one appeal", stats)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseSettleCommitsAndAborts(t *testing.T) {
	auditor := newAuditor(t)
	openMatch(t, auditor, "match-1")
	recordEvent(t, auditor, "match-1", "kill", 2)
	view, err := auditor.BeginSettle("match-1")
	if err != nil {
		t.Fatalf("BeginSettle(match-1): %v", err)
	}
	if view != (impl.SettleView{Match: "match-1", Batch: 1, Score: 2, Events: 1, LogLength: 1, Scanned: 1, Revision: 3}) {
		t.Fatalf("BeginSettle(match-1) = %+v, want the captured settlement at revision 3", view)
	}
	if got, ok := auditor.OpenSettle(); !ok || got != view {
		t.Fatalf("OpenSettle() = %+v/%v, want the open settlement", got, ok)
	}
	report, err := auditor.CommitSettle("match-1")
	if err != nil {
		t.Fatalf("CommitSettle(match-1): %v", err)
	}
	if report != (impl.SettleReport{Match: "match-1", Score: 2, Events: 1, Kills: 1, Batch: 1, LogLength: 1, Committed: true, Scanned: 1, Revision: 4}) {
		t.Fatalf("CommitSettle(match-1) = %+v, want the result written at revision 4", report)
	}
	if got, ok := auditor.OpenSettle(); ok || got.Match != "" {
		t.Fatalf("OpenSettle() after commit = %+v/%v, want no settlement", got, ok)
	}
	openMatch(t, auditor, "match-2")
	recordEvent(t, auditor, "match-2", "flag", 1)
	second, err := auditor.BeginSettle("match-2")
	if err != nil {
		t.Fatalf("BeginSettle(match-2): %v", err)
	}
	if second.Revision != 7 || second.Score != 1 {
		t.Fatalf("BeginSettle(match-2) = %+v, want the captured flag at revision 7", second)
	}
	aborted, err := auditor.AbortSettle("match-2")
	if err != nil {
		t.Fatalf("AbortSettle(match-2): %v", err)
	}
	if aborted != (impl.SettleReport{Match: "match-2", Score: 1, Events: 1, Batch: 1, LogLength: 1, Aborted: true, Scanned: 1, Revision: 8}) {
		t.Fatalf("AbortSettle(match-2) = %+v, want the settlement aborted at revision 8", aborted)
	}
	if _, ok := auditor.Score("match-2"); ok {
		t.Fatalf("Score(match-2) after the abort reported a result, want none")
	}
	if _, err := auditor.BeginSettle("match-2"); err != nil {
		t.Fatalf("BeginSettle(match-2) again: %v", err)
	}
	if _, err := auditor.CommitSettle("match-2"); err != nil {
		t.Fatalf("CommitSettle(match-2): %v", err)
	}
	stats := auditor.Stats()
	if stats.Begins != 3 || stats.Commits != 2 || stats.Aborts != 1 || stats.Rejected != 0 || stats.Revision != 10 {
		t.Fatalf("Stats() = %+v, want two committed and one aborted settlement", stats)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAppealRecomputesAndSeal(t *testing.T) {
	auditor := newAuditor(t)
	openMatch(t, auditor, "match-1")
	recordEvent(t, auditor, "match-1", "kill", 2)
	recordEvent(t, auditor, "match-1", "flag", 1)
	settleMatch(t, auditor, "match-1")
	recordEvent(t, auditor, "match-1", "kill", 5)
	appeal, err := auditor.Appeal("match-1")
	if err != nil {
		t.Fatalf("Appeal(match-1): %v", err)
	}
	if appeal != (impl.AppealReport{Match: "match-1", Score: 8, Events: 3, Kills: 2, Flags: 1, Batch: 1, LogLength: 3, Scanned: 3, Revision: 6}) {
		t.Fatalf("Appeal(match-1) = %+v, want the recomputed result at revision 6", appeal)
	}
	if view, ok := auditor.Score("match-1"); !ok || view.Score != 8 || view.Kills != 2 || view.LogLength != 3 || view.AuditCursor != 3 || view.Revision != 6 {
		t.Fatalf("Score(match-1) = %+v/%v, want the appealed result", view, ok)
	}
	seal, err := auditor.SealBatch()
	if err != nil {
		t.Fatalf("SealBatch: %v", err)
	}
	if seal != (impl.SealReport{Batch: 1, Sealed: 1, Next: 2, Scanned: 1, Revision: 7}) {
		t.Fatalf("SealBatch() = %+v, want the batch sealed at revision 7", seal)
	}
	if got := auditor.Batch(); got != 2 {
		t.Fatalf("Batch() = %d, want 2", got)
	}
	if view, ok := auditor.Score("match-1"); !ok || !view.Sealed || view.Batch != 1 {
		t.Fatalf("Score(match-1) after the seal = %+v/%v, want it sealed in batch 1", view, ok)
	}
	if _, err := auditor.Record("match-1", "kill", 1); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("Record on a sealed match = %v, want ErrSealed", err)
	}
	if _, err := auditor.Appeal("match-1"); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("Appeal on a sealed match = %v, want ErrSealed", err)
	}
	if _, err := auditor.Audit("match-1"); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("Audit on a sealed match = %v, want ErrSealed", err)
	}
	if _, err := auditor.SealBatch(); !errors.Is(err, impl.ErrNothingToSeal) {
		t.Fatalf("SealBatch without results = %v, want ErrNothingToSeal", err)
	}
	stats := auditor.Stats()
	if stats.Seals != 1 || stats.Appeals != 1 || stats.Settles != 1 || stats.Rejected != 4 || stats.Sealed != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one sealed result and four rejections", stats)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRecords(t *testing.T) {
	auditor := newAuditor(t)
	openMatch(t, auditor, "match-1")
	if _, err := auditor.Record("", "kill", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Record with an empty match = %v, want ErrArgument", err)
	}
	if _, err := auditor.Record("ghost", "kill", 1); !errors.Is(err, impl.ErrUnknownMatch) {
		t.Fatalf("Record for an unknown match = %v, want ErrUnknownMatch", err)
	}
	if _, err := auditor.Record("match-1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Record with an empty kind = %v, want ErrArgument", err)
	}
	if _, err := auditor.Record("match-1", "boss", 1); !errors.Is(err, impl.ErrUnknownKind) {
		t.Fatalf("Record with an unknown kind = %v, want ErrUnknownKind", err)
	}
	if _, err := auditor.Record("match-1", "kill", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Record with a zero value = %v, want ErrArgument", err)
	}
	if _, err := auditor.Record("match-1", "kill", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Record with a negative value = %v, want ErrArgument", err)
	}
	if got := auditor.RecordCount("match-1"); got != 0 {
		t.Fatalf("RecordCount(match-1) = %d, want the rejected writes to leave the log empty", got)
	}
	recordEvent(t, auditor, "match-1", "kill", 1)
	if _, err := auditor.SealBatch(); err != nil {
		t.Fatalf("SealBatch: %v", err)
	}
	if _, err := auditor.Record("match-1", "kill", 2); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("Record on a sealed match = %v, want ErrSealed", err)
	}
	stats := auditor.Stats()
	if stats.Recorded != 1 || stats.Rejected != 7 || stats.Events != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one event and seven rejections", stats)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSettlements(t *testing.T) {
	auditor := newAuditor(t)
	openMatch(t, auditor, "match-1")
	if _, err := auditor.Settle("match-1"); !errors.Is(err, impl.ErrNoEvents) {
		t.Fatalf("Settle on an empty log = %v, want ErrNoEvents", err)
	}
	if _, err := auditor.BeginSettle("match-1"); !errors.Is(err, impl.ErrNoEvents) {
		t.Fatalf("BeginSettle on an empty log = %v, want ErrNoEvents", err)
	}
	if _, err := auditor.CommitSettle("match-1"); !errors.Is(err, impl.ErrNoSettle) {
		t.Fatalf("CommitSettle without an open settlement = %v, want ErrNoSettle", err)
	}
	if _, err := auditor.AbortSettle("match-1"); !errors.Is(err, impl.ErrNoSettle) {
		t.Fatalf("AbortSettle without an open settlement = %v, want ErrNoSettle", err)
	}
	if _, err := auditor.Appeal("match-1"); !errors.Is(err, impl.ErrNotSettled) {
		t.Fatalf("Appeal before settling = %v, want ErrNotSettled", err)
	}
	if _, err := auditor.Audit("match-1"); !errors.Is(err, impl.ErrNotSettled) {
		t.Fatalf("Audit before settling = %v, want ErrNotSettled", err)
	}
	recordEvent(t, auditor, "match-1", "kill", 2)
	settleMatch(t, auditor, "match-1")
	if _, err := auditor.Settle("match-1"); !errors.Is(err, impl.ErrAlreadySettled) {
		t.Fatalf("repeated Settle = %v, want ErrAlreadySettled", err)
	}
	if _, err := auditor.BeginSettle("match-1"); !errors.Is(err, impl.ErrAlreadySettled) {
		t.Fatalf("BeginSettle for a settled match = %v, want ErrAlreadySettled", err)
	}
	if _, err := auditor.Appeal("ghost"); !errors.Is(err, impl.ErrUnknownMatch) {
		t.Fatalf("Appeal for an unknown match = %v, want ErrUnknownMatch", err)
	}
	if _, err := auditor.SealBatch(); err != nil {
		t.Fatalf("SealBatch: %v", err)
	}
	if _, err := auditor.Appeal("match-1"); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("Appeal on a sealed match = %v, want ErrSealed", err)
	}
	if _, err := auditor.Audit("match-1"); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("Audit on a sealed match = %v, want ErrSealed", err)
	}
	stats := auditor.Stats()
	if stats.Settles != 1 || stats.Seals != 1 || stats.Rejected != 11 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one settlement and eleven rejections", stats)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedWritesKeepResult(t *testing.T) {
	auditor := newAuditor(t)
	openMatch(t, auditor, "match-1")
	recordEvent(t, auditor, "match-1", "kill", 2)
	settleMatch(t, auditor, "match-1")
	if _, err := auditor.Record("match-1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Record with an empty kind = %v, want ErrArgument", err)
	}
	if _, err := auditor.Record("match-1", "boss", 1); !errors.Is(err, impl.ErrUnknownKind) {
		t.Fatalf("Record with an unknown kind = %v, want ErrUnknownKind", err)
	}
	if _, err := auditor.Appeal("ghost"); !errors.Is(err, impl.ErrUnknownMatch) {
		t.Fatalf("Appeal for an unknown match = %v, want ErrUnknownMatch", err)
	}
	if _, err := auditor.Settle("match-1"); !errors.Is(err, impl.ErrAlreadySettled) {
		t.Fatalf("repeated Settle = %v, want ErrAlreadySettled", err)
	}
	if view, ok := auditor.Score("match-1"); !ok || view.Score != 2 || view.Events != 1 || view.LogLength != 1 || view.AuditCursor != 1 || view.Revision != 3 {
		t.Fatalf("Score(match-1) after rejected writes = %+v/%v, want the result kept", view, ok)
	}
	if got := auditor.RecordCount("match-1"); got != 1 {
		t.Fatalf("RecordCount(match-1) = %d, want the single event kept", got)
	}
	stats := auditor.Stats()
	if stats.Rejected != 4 || stats.Recorded != 1 || stats.Settles != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want four rejections over an intact result", stats)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMatchAndEventQuotas(t *testing.T) {
	cfg := impl.Config{MaxMatches: 2, MaxEventsPerMatch: 2, MaxScan: 8}
	auditor := impl.NewMatchResultAuditor(cfg)
	openMatch(t, auditor, "match-1")
	openMatch(t, auditor, "match-2")
	if _, err := auditor.OpenMatch("match-3"); !errors.Is(err, impl.ErrMatchLimit) {
		t.Fatalf("OpenMatch past the match cap = %v, want ErrMatchLimit", err)
	}
	recordEvent(t, auditor, "match-1", "kill", 1)
	recordEvent(t, auditor, "match-1", "flag", 1)
	if _, err := auditor.Record("match-1", "assist", 1); !errors.Is(err, impl.ErrEventLimit) {
		t.Fatalf("Record past the event cap = %v, want ErrEventLimit", err)
	}
	stats := auditor.Stats()
	if stats.Opened != 2 || stats.Recorded != 2 || stats.Rejected != 2 || stats.Matches != 2 || stats.Events != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two matches and two events", stats)
	}
	if got := auditor.Summary(); got != (impl.Summary{Matches: 2, Events: 2, Results: 0, Sealed: 0, Batch: 1, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two matches", got)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAuditScanBudget(t *testing.T) {
	cfg := impl.Config{MaxMatches: 2, MaxEventsPerMatch: 10, MaxScan: 2}
	auditor := impl.NewMatchResultAuditor(cfg)
	openMatch(t, auditor, "match-1")
	recordEvent(t, auditor, "match-1", "kill", 2)
	recordEvent(t, auditor, "match-1", "flag", 1)
	settleMatch(t, auditor, "match-1")
	recordEvent(t, auditor, "match-1", "assist", 1)
	recordEvent(t, auditor, "match-1", "assist", 1)
	recordEvent(t, auditor, "match-1", "assist", 1)
	recordEvent(t, auditor, "match-1", "assist", 1)
	first, err := auditor.Audit("match-1")
	if err != nil {
		t.Fatalf("Audit(match-1): %v", err)
	}
	if first.Scanned != 2 || first.Cursor != 4 || first.CaughtUp || first.Score != 5 || first.Result != 3 {
		t.Fatalf("first Audit = %+v, want two events rechecked and the result still lagging", first)
	}
	second, err := auditor.Audit("match-1")
	if err != nil {
		t.Fatalf("second Audit(match-1): %v", err)
	}
	if second.Scanned != 2 || second.Cursor != 6 || !second.CaughtUp || second.Score != 7 || second.Result != 3 {
		t.Fatalf("second Audit = %+v, want the remaining two events rechecked", second)
	}
	if got := auditor.Stats().Scanned; got != second.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the last audit's %d", got, second.Scanned)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newAuditor(t)
	openMatch(t, source, "match-1")
	recordEvent(t, source, "match-1", "kill", 2)
	recordEvent(t, source, "match-1", "flag", 1)
	settleMatch(t, source, "match-1")
	recordEvent(t, source, "match-1", "assist", 4)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewMatchResultAuditor(impl.Config{MaxMatches: 8, MaxEventsPerMatch: 12, MaxScan: 32})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testAuditConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.Batch(); got != 1 {
		t.Fatalf("Batch() after restore = %d, want 1", got)
	}
	if got := fresh.MatchCount(); got != 1 {
		t.Fatalf("MatchCount() after restore = %d, want 1", got)
	}
	if got := fresh.RecordCount("match-1"); got != 3 {
		t.Fatalf("RecordCount(match-1) after restore = %d, want 3", got)
	}
	if view, ok := fresh.Score("match-1"); !ok || view != (impl.ScoreView{
		Match: "match-1", Score: 3, Events: 2, Kills: 1, Flags: 1, LogLength: 2, Batch: 1, AuditCursor: 2, Revision: 4,
	}) {
		t.Fatalf("Score(match-1) after restore = %+v/%v, want the settled result", view, ok)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	report, err := fresh.Audit("match-1")
	if err != nil {
		t.Fatalf("Audit(match-1) after restore: %v", err)
	}
	if report.Score != 7 || report.Result != 3 || report.Scanned != 1 || report.Cursor != 3 || !report.CaughtUp || report.Revision != 6 {
		t.Fatalf("Audit(match-1) after restore = %+v, want the appended event folded in", report)
	}
	appeal, err := fresh.Appeal("match-1")
	if err != nil {
		t.Fatalf("Appeal(match-1) after restore: %v", err)
	}
	if appeal.Score != 7 || appeal.Events != 3 || appeal.Assists != 1 || appeal.LogLength != 3 || appeal.Revision != 7 {
		t.Fatalf("Appeal(match-1) after restore = %+v, want the recomputed result", appeal)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newAuditor(t)
	openMatch(t, source, "match-1")
	recordEvent(t, source, "match-1", "kill", 2)
	recordEvent(t, source, "match-1", "flag", 1)
	settleMatch(t, source, "match-1")
	recordEvent(t, source, "match-1", "assist", 4)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newAuditor(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-auditor-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Score("match-1"); !ok || view.Score != 3 || view.LogLength != 2 {
			t.Fatalf("Score(match-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := fresh.RecordCount("match-1"); got != 3 {
			t.Fatalf("RecordCount(match-1) after rejected payload %d = %d, want 3", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 5", got)
	}
	report, err := fresh.Audit("match-1")
	if err != nil {
		t.Fatalf("Audit(match-1): %v", err)
	}
	if report.Score != 7 || report.Scanned != 1 || report.Cursor != 3 {
		t.Fatalf("Audit(match-1) after the rejected payloads = %+v, want the kept log rechecked", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelMatchesOnDistinctKeys(t *testing.T) {
	cfg := impl.Config{MaxMatches: 6, MaxEventsPerMatch: 4, MaxScan: 8}
	auditor := impl.NewMatchResultAuditor(cfg)
	const workers = 4
	for i := 0; i < workers; i++ {
		openMatch(t, auditor, fmt.Sprintf("match-%d", i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, workers*2)
	for i := 0; i < workers; i++ {
		for round := 0; round < 2; round++ {
			wg.Add(1)
			go func(index, round int) {
				defer wg.Done()
				kind := "kill"
				if round == 1 {
					kind = "flag"
				}
				if _, err := auditor.Record(fmt.Sprintf("match-%d", index), kind, 2); err != nil {
					failures <- err
				}
			}(i, round)
		}
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel Record: %v", err)
	}
	for i := 0; i < workers; i++ {
		if got := auditor.RecordCount(fmt.Sprintf("match-%d", i)); got != 2 {
			t.Fatalf("RecordCount(match-%d) = %d, want 2", i, got)
		}
	}
	settleFailures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := auditor.Settle(fmt.Sprintf("match-%d", index)); err != nil {
				settleFailures <- err
			}
		}(i)
	}
	wg.Wait()
	close(settleFailures)
	for err := range settleFailures {
		t.Fatalf("parallel Settle: %v", err)
	}
	for i := 0; i < workers; i++ {
		view, ok := auditor.Score(fmt.Sprintf("match-%d", i))
		if !ok || view.Score != 4 || view.Events != 2 || view.LogLength != 2 {
			t.Fatalf("Score(match-%d) = %+v/%v, want the two-event result", i, view, ok)
		}
	}
	wantAuditStrings(t, "Matches()", auditor.Matches(), []string{"match-0", "match-1", "match-2", "match-3"})
	stats := auditor.Stats()
	if stats.Opened != 4 || stats.Recorded != 8 || stats.Settles != 4 || stats.Rejected != 0 || stats.Results != 4 || stats.Revision != 16 {
		t.Fatalf("Stats() = %+v, want eight records and four settlements over four matches", stats)
	}
	if err := auditor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

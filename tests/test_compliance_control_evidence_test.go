package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-compliance-control-evidence"
)

func testComplianceConfig() impl.Config {
	return impl.Config{
		MaxControls:    4,
		MaxScopeItems:  4,
		MaxEvidence:    8,
		MaxExceptions:  3,
		EvidenceRounds: 3,
		MaxScan:        32,
	}
}

func newComplianceLedger(t *testing.T) *impl.ControlEvidenceLedger {
	t.Helper()
	return impl.NewControlEvidenceLedger(testComplianceConfig())
}

func mustControl(t *testing.T, ledger *impl.ControlEvidenceLedger, id, framework string, scope []string) impl.ControlView {
	t.Helper()
	view, err := ledger.RegisterControl(impl.ControlSpec{ID: id, Framework: framework, Scope: scope})
	if err != nil {
		t.Fatalf("RegisterControl(%s): %v", id, err)
	}
	return view
}

func mustCollect(t *testing.T, ledger *impl.ControlEvidenceLedger, control string, round uint64, covered []string) impl.EvidenceView {
	t.Helper()
	view, err := ledger.CollectEvidence(control, round, covered)
	if err != nil {
		t.Fatalf("CollectEvidence(%s, %d): %v", control, round, err)
	}
	return view
}

func mustEvaluate(t *testing.T, ledger *impl.ControlEvidenceLedger, control string, round uint64) impl.EvaluationReport {
	t.Helper()
	report, err := ledger.EvaluateControl(control, round)
	if err != nil {
		t.Fatalf("EvaluateControl(%s, %d): %v", control, round, err)
	}
	checkComplianceScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkComplianceScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewLedgerReportsEmptyShape(t *testing.T) {
	ledger := impl.NewControlEvidenceLedger(testComplianceConfig())
	if got := ledger.Config(); got != testComplianceConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testComplianceConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ControlCount(); got != 0 {
		t.Fatalf("ControlCount() = %d, want 0", got)
	}
	if got := ledger.Controls(); len(got) != 0 {
		t.Fatalf("Controls() = %v, want none", got)
	}
	if view, ok := ledger.Control("CC6.1"); ok || view.ID != "" {
		t.Fatalf("Control(CC6.1) = %+v/%v, want no control", view, ok)
	}
	if got := ledger.ControlVersion("CC6.1"); got != 0 {
		t.Fatalf("ControlVersion(CC6.1) = %d, want 0", got)
	}
	if got := ledger.ScopeMembers("CC6.1"); len(got) != 0 {
		t.Fatalf("ScopeMembers(CC6.1) = %v, want none", got)
	}
	if view, ok := ledger.Evidence("CC6.1"); ok || view.ID != "" {
		t.Fatalf("Evidence(CC6.1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.EvidenceCount("CC6.1"); got != 0 {
		t.Fatalf("EvidenceCount(CC6.1) = %d, want 0", got)
	}
	if got := ledger.Exceptions(); len(got) != 0 {
		t.Fatalf("Exceptions() = %v, want none", got)
	}
	if view, ok := ledger.Exception("ex-1"); ok || view.ID != "" {
		t.Fatalf("Exception(ex-1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Coverage(); got != (impl.CoverageReport{}) {
		t.Fatalf("Coverage() = %+v, want zero coverage", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastCollection(); got != (impl.EvidenceView{}) {
		t.Fatalf("LastCollection() = %+v, want zero", got)
	}
	if got := ledger.LastEvaluation(); got != (impl.EvaluationReport{}) {
		t.Fatalf("LastEvaluation() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureAcceptsShrinkAndRejectsBadBounds(t *testing.T) {
	ledger := newComplianceLedger(t)
	mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger", "access"})
	mustControl(t, ledger, "CC7.2", "SOC2", []string{"monitor"})
	shrink := testComplianceConfig()
	shrink.MaxControls = 1
	if err := ledger.Configure(shrink); err != nil {
		t.Fatalf("Configure with a smaller control cap: %v", err)
	}
	if got := ledger.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := ledger.ControlCount(); got != 2 {
		t.Fatalf("ControlCount() = %d, want the registered controls kept", got)
	}
	if _, err := ledger.RegisterControl(impl.ControlSpec{ID: "CC8.1", Framework: "SOC2", Scope: []string{"change"}}); !errors.Is(err, impl.ErrControlLimit) {
		t.Fatalf("RegisterControl past the shrunken cap = %v, want ErrControlLimit", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testComplianceConfig()
	negative.EvidenceRounds = 0
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero evidence lifetime = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != shrink {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, shrink)
	}
	wide := testComplianceConfig()
	wide.MaxControls = 6
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustControl(t, ledger, "CC8.1", "SOC2", []string{"change"})
	stats := ledger.Stats()
	if stats.Controls != 3 || stats.Rejected != 3 || stats.ControlsHeld != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three controls and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterControlsIndexesScope(t *testing.T) {
	ledger := newComplianceLedger(t)
	first := mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger", "access"})
	if first != (impl.ControlView{ID: "CC6.1", Framework: "SOC2", Version: 1, Scope: 2}) {
		t.Fatalf("RegisterControl(CC6.1) = %+v, want version one with two scope items", first)
	}
	mustControl(t, ledger, "CC7.2", "SOC2", []string{"monitor"})
	if got := ledger.ControlCount(); got != 2 {
		t.Fatalf("ControlCount() = %d, want 2", got)
	}
	views := ledger.Controls()
	if len(views) != 2 || views[0].ID != "CC6.1" || views[1].ID != "CC7.2" {
		t.Fatalf("Controls() = %+v, want ascending identifiers", views)
	}
	if got := ledger.ScopeMembers("CC6.1"); !slices.Equal(got, []string{"access", "ledger"}) {
		t.Fatalf("ScopeMembers(CC6.1) = %v, want ascending scope items", got)
	}
	if got := ledger.ControlVersion("CC7.2"); got != 1 {
		t.Fatalf("ControlVersion(CC7.2) = %d, want 1", got)
	}
	if _, err := ledger.RegisterControl(impl.ControlSpec{ID: "", Framework: "SOC2", Scope: []string{"a"}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterControl with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterControl(impl.ControlSpec{ID: "CC9.1", Framework: "", Scope: []string{"a"}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterControl with an empty framework = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterControl(impl.ControlSpec{ID: "CC9.2", Framework: "SOC2"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterControl with an empty scope = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterControl(impl.ControlSpec{ID: "CC6.1", Framework: "SOC2", Scope: []string{"a"}}); !errors.Is(err, impl.ErrDuplicateControl) {
		t.Fatalf("repeated RegisterControl = %v, want ErrDuplicateControl", err)
	}
	if _, err := ledger.RegisterControl(impl.ControlSpec{ID: "CC9.3", Framework: "SOC2", Scope: []string{"a", "a"}}); !errors.Is(err, impl.ErrDuplicateScope) {
		t.Fatalf("RegisterControl with a repeated scope item = %v, want ErrDuplicateScope", err)
	}
	if _, err := ledger.RegisterControl(impl.ControlSpec{ID: "CC9.4", Framework: "SOC2", Scope: []string{"a", "b", "c", "d", "e"}}); !errors.Is(err, impl.ErrScopeLimit) {
		t.Fatalf("RegisterControl past the scope capacity = %v, want ErrScopeLimit", err)
	}
	stats := ledger.Stats()
	if stats.Controls != 2 || stats.Rejected != 6 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two controls and six rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCollectAndEvaluateControl(t *testing.T) {
	ledger := newComplianceLedger(t)
	mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger", "access"})
	evidence := mustCollect(t, ledger, "CC6.1", 1, []string{"ledger", "access"})
	if evidence != (impl.EvidenceView{
		ID: evidence.ID, Control: "CC6.1", ControlVersion: 1, Round: 1, Expires: 4, Covered: 2, Complete: true,
	}) {
		t.Fatalf("CollectEvidence = %+v, want complete evidence valid through round four", evidence)
	}
	if got := ledger.EvidenceCount("CC6.1"); got != 1 {
		t.Fatalf("EvidenceCount(CC6.1) = %d, want 1", got)
	}
	if view, ok := ledger.Evidence("CC6.1"); !ok || view.ID != evidence.ID || !view.Complete {
		t.Fatalf("Evidence(CC6.1) = %+v/%v, want the collected record", view, ok)
	}
	report := mustEvaluate(t, ledger, "CC6.1", 1)
	report.Scanned = 0
	if report != (impl.EvaluationReport{
		Control: "CC6.1", Version: 1, Round: 1, Compliant: true, Covered: 2, Missing: 0, Revision: 3,
	}) {
		t.Fatalf("EvaluateControl = %+v, want a compliant verdict at revision 3", report)
	}
	if got := ledger.Coverage(); got != (impl.CoverageReport{Controls: 1, Complete: 1, Missing: 0, Evidence: 1}) {
		t.Fatalf("Coverage() = %+v, want one complete control", got)
	}
	if got := ledger.LastEvaluation(); got != (impl.EvaluationReport{
		Control: "CC6.1", Version: 1, Round: 1, Compliant: true, Covered: 2, Missing: 0, Revision: 3,
	}) {
		t.Fatalf("LastEvaluation() = %+v, want the accepted evaluation", got)
	}
	stats := ledger.Stats()
	if stats.Collections != 1 || stats.Evaluations != 1 || stats.EvidenceHeld != 1 {
		t.Fatalf("Stats() = %+v, want one collection and one evaluation", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPartialEvidenceStaysNonCompliant(t *testing.T) {
	ledger := newComplianceLedger(t)
	mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger", "access", "change"})
	partial := mustCollect(t, ledger, "CC6.1", 1, []string{"ledger", "access"})
	if partial.Complete || partial.Covered != 2 {
		t.Fatalf("CollectEvidence = %+v, want an incomplete record over two items", partial)
	}
	report := mustEvaluate(t, ledger, "CC6.1", 1)
	if report.Compliant || report.Covered != 2 || report.Missing != 1 || report.Version != 1 {
		t.Fatalf("EvaluateControl = %+v, want a non-compliant verdict with one missing item", report)
	}
	full := mustCollect(t, ledger, "CC6.1", 2, []string{"access", "change", "ledger"})
	if !full.Complete || full.Expires != 5 {
		t.Fatalf("CollectEvidence = %+v, want the full scope valid through round five", full)
	}
	second := mustEvaluate(t, ledger, "CC6.1", 2)
	second.Scanned = 0
	if second != (impl.EvaluationReport{
		Control: "CC6.1", Version: 1, Round: 2, Compliant: true, Covered: 3, Missing: 0, Revision: 5,
	}) {
		t.Fatalf("EvaluateControl = %+v, want a compliant verdict at revision 5", second)
	}
	if got := ledger.Coverage(); got != (impl.CoverageReport{Controls: 1, Complete: 1, Missing: 0, Evidence: 2}) {
		t.Fatalf("Coverage() = %+v, want two records over one complete control", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpdateControlBindsEvidenceToVersion(t *testing.T) {
	ledger := newComplianceLedger(t)
	mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger", "access"})
	mustCollect(t, ledger, "CC6.1", 1, []string{"ledger", "access"})
	updated, err := ledger.UpdateControl("CC6.1", 2, []string{"ledger", "access", "change"})
	if err != nil {
		t.Fatalf("UpdateControl: %v", err)
	}
	if updated != (impl.ControlView{ID: "CC6.1", Framework: "SOC2", Version: 2, Scope: 3, Evidence: 1}) {
		t.Fatalf("UpdateControl = %+v, want version two over three scope items", updated)
	}
	if got := ledger.ControlVersion("CC6.1"); got != 2 {
		t.Fatalf("ControlVersion(CC6.1) = %d, want 2", got)
	}
	if got := ledger.ScopeMembers("CC6.1"); !slices.Equal(got, []string{"access", "change", "ledger"}) {
		t.Fatalf("ScopeMembers(CC6.1) = %v, want the widened scope", got)
	}
	if _, err := ledger.UpdateControl("CC6.1", 2, []string{"ledger"}); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("UpdateControl to the same version = %v, want ErrVersionOrder", err)
	}
	if _, err := ledger.UpdateControl("CC6.1", 1, []string{"ledger"}); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("UpdateControl to an older version = %v, want ErrVersionOrder", err)
	}
	evidence := mustCollect(t, ledger, "CC6.1", 2, []string{"ledger", "access", "change"})
	if evidence.ControlVersion != 2 || !evidence.Complete {
		t.Fatalf("CollectEvidence after the update = %+v, want complete evidence at version two", evidence)
	}
	report := mustEvaluate(t, ledger, "CC6.1", 2)
	if !report.Compliant || report.Version != 2 || report.Missing != 0 {
		t.Fatalf("EvaluateControl = %+v, want the new version covered", report)
	}
	if got := ledger.EvidenceCount("CC6.1"); got != 2 {
		t.Fatalf("EvidenceCount(CC6.1) = %d, want both records retained", got)
	}
	stats := ledger.Stats()
	if stats.Updates != 1 || stats.Collections != 2 || stats.Evaluations != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one update and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireEvidenceDropsStale(t *testing.T) {
	ledger := newComplianceLedger(t)
	mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger"})
	first := mustCollect(t, ledger, "CC6.1", 1, []string{"ledger"})
	if first.Expires != 4 {
		t.Fatalf("first evidence expires at %d, want 4", first.Expires)
	}
	second := mustCollect(t, ledger, "CC6.1", 5, []string{"ledger"})
	if second.Expires != 8 {
		t.Fatalf("second evidence expires at %d, want 8", second.Expires)
	}
	report, err := ledger.ExpireEvidence(5)
	if err != nil {
		t.Fatalf("ExpireEvidence(5): %v", err)
	}
	checkComplianceScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.ExpireReport{Round: 5, Dropped: 1, Evidence: 1, Revision: 4}) {
		t.Fatalf("ExpireEvidence(5) = %+v, want the first record dropped at revision 4", report)
	}
	if got := ledger.EvidenceCount("CC6.1"); got != 1 {
		t.Fatalf("EvidenceCount(CC6.1) = %d, want 1", got)
	}
	again, err := ledger.ExpireEvidence(5)
	if err != nil {
		t.Fatalf("repeated ExpireEvidence(5): %v", err)
	}
	again.Scanned = 0
	if again != (impl.ExpireReport{Round: 5, Dropped: 0, Evidence: 1, Revision: 4}) {
		t.Fatalf("repeated ExpireEvidence(5) = %+v, want no change at revision 4", again)
	}
	if view, ok := ledger.Evidence("CC6.1"); !ok || view.Round != 5 {
		t.Fatalf("Evidence(CC6.1) = %+v/%v, want the surviving record", view, ok)
	}
	if got := ledger.Stats().Expired; got != 1 {
		t.Fatalf("Stats().Expired = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedCollections(t *testing.T) {
	ledger := newComplianceLedger(t)
	mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger", "access"})
	if _, err := ledger.CollectEvidence("ghost", 1, []string{"ledger"}); !errors.Is(err, impl.ErrUnknownControl) {
		t.Fatalf("CollectEvidence on an unknown control = %v, want ErrUnknownControl", err)
	}
	if _, err := ledger.CollectEvidence("CC6.1", 0, []string{"ledger"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CollectEvidence on round zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.CollectEvidence("CC6.1", 1, []string{""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CollectEvidence with an empty scope item = %v, want ErrArgument", err)
	}
	if _, err := ledger.CollectEvidence("CC6.1", 1, []string{"outside"}); !errors.Is(err, impl.ErrEvidenceScope) {
		t.Fatalf("CollectEvidence outside the scope = %v, want ErrEvidenceScope", err)
	}
	if _, err := ledger.CollectEvidence("CC6.1", 1, []string{"ledger", "ledger"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CollectEvidence with a repeated item = %v, want ErrArgument", err)
	}
	ticket, err := ledger.BeginCollection("CC6.1", 1)
	if err != nil {
		t.Fatalf("BeginCollection: %v", err)
	}
	if ticket.ControlVersion != 1 || ticket.Round != 1 || ticket.Revision != 2 {
		t.Fatalf("BeginCollection = %+v, want a version-one ticket at revision 2", ticket)
	}
	if _, err := ledger.UpdateControl("CC6.1", 2, []string{"ledger", "access"}); err != nil {
		t.Fatalf("UpdateControl: %v", err)
	}
	if _, err := ledger.CommitCollection(ticket.ID, []string{"ledger"}); !errors.Is(err, impl.ErrStaleTicket) {
		t.Fatalf("CommitCollection after an update = %v, want ErrStaleTicket", err)
	}
	if _, err := ledger.CommitCollection("ghost", []string{"ledger"}); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitCollection on an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	stats := ledger.Stats()
	if stats.Collections != 0 || stats.Rejected != 7 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want no collection and seven rejections", stats)
	}
	if got := ledger.EvidenceCount("CC6.1"); got != 0 {
		t.Fatalf("EvidenceCount(CC6.1) = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedControls(t *testing.T) {
	ledger := newComplianceLedger(t)
	if _, err := ledger.RegisterControl(impl.ControlSpec{ID: "", Framework: "SOC2", Scope: []string{"a"}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterControl with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterControl(impl.ControlSpec{ID: "CC6.1", Framework: "SOC2", Scope: []string{"a"}}); err != nil {
		t.Fatalf("RegisterControl: %v", err)
	}
	if _, err := ledger.UpdateControl("ghost", 2, []string{"a"}); !errors.Is(err, impl.ErrUnknownControl) {
		t.Fatalf("UpdateControl on an unknown control = %v, want ErrUnknownControl", err)
	}
	if _, err := ledger.UpdateControl("CC6.1", 0, []string{"a"}); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("UpdateControl to version zero = %v, want ErrVersionOrder", err)
	}
	if _, err := ledger.UpdateControl("CC6.1", 2, nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdateControl with an empty scope = %v, want ErrArgument", err)
	}
	if _, err := ledger.UpdateControl("CC6.1", 2, []string{"a", "a"}); !errors.Is(err, impl.ErrDuplicateScope) {
		t.Fatalf("UpdateControl with a repeated scope item = %v, want ErrDuplicateScope", err)
	}
	if _, err := ledger.UpdateControl("CC6.1", 2, []string{"a", "b", "c", "d", "e"}); !errors.Is(err, impl.ErrScopeLimit) {
		t.Fatalf("UpdateControl past the scope capacity = %v, want ErrScopeLimit", err)
	}
	if got := ledger.ControlVersion("CC6.1"); got != 1 {
		t.Fatalf("ControlVersion(CC6.1) = %d, want rejected updates to leave it at 1", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedEvaluationsAndExceptions(t *testing.T) {
	ledger := newComplianceLedger(t)
	mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger"})
	if _, err := ledger.EvaluateControl("ghost", 1); !errors.Is(err, impl.ErrUnknownControl) {
		t.Fatalf("EvaluateControl on an unknown control = %v, want ErrUnknownControl", err)
	}
	if _, err := ledger.EvaluateControl("CC6.1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("EvaluateControl on round zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.OpenException("ghost", 1, "compensating control", 2); !errors.Is(err, impl.ErrUnknownControl) {
		t.Fatalf("OpenException on an unknown control = %v, want ErrUnknownControl", err)
	}
	if _, err := ledger.OpenException("CC6.1", 1, "", 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenException without a reason = %v, want ErrArgument", err)
	}
	if _, err := ledger.OpenException("CC6.1", 1, "compensating control", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenException with a zero window = %v, want ErrArgument", err)
	}
	exception, err := ledger.OpenException("CC6.1", 1, "compensating control", 2)
	if err != nil {
		t.Fatalf("OpenException: %v", err)
	}
	if exception != (impl.ExceptionView{ID: exception.ID, Control: "CC6.1", Reason: "compensating control", Round: 1, Expires: 3, Open: true}) {
		t.Fatalf("OpenException = %+v, want an open exception through round three", exception)
	}
	if _, err := ledger.CloseException("ghost"); !errors.Is(err, impl.ErrUnknownException) {
		t.Fatalf("CloseException on an unknown exception = %v, want ErrUnknownException", err)
	}
	closed, err := ledger.CloseException(exception.ID)
	if err != nil {
		t.Fatalf("CloseException: %v", err)
	}
	if closed.Open {
		t.Fatalf("CloseException = %+v, want the exception closed", closed)
	}
	if _, err := ledger.CloseException(exception.ID); !errors.Is(err, impl.ErrExceptionClosed) {
		t.Fatalf("repeated CloseException = %v, want ErrExceptionClosed", err)
	}
	if got := ledger.Exceptions(); len(got) != 1 || got[0].Open {
		t.Fatalf("Exceptions() = %+v, want one closed exception", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Controls: 1, Evidence: 0, Open: 0, Scope: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one control without open exceptions", got)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestControlEvidenceAndExceptionQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxControls:    2,
		MaxScopeItems:  4,
		MaxEvidence:    2,
		MaxExceptions:  1,
		EvidenceRounds: 3,
		MaxScan:        32,
	}
	ledger := impl.NewControlEvidenceLedger(cfg)
	mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger"})
	mustControl(t, ledger, "CC7.2", "SOC2", []string{"monitor"})
	if _, err := ledger.RegisterControl(impl.ControlSpec{ID: "CC8.1", Framework: "SOC2", Scope: []string{"change"}}); !errors.Is(err, impl.ErrControlLimit) {
		t.Fatalf("RegisterControl past the control capacity = %v, want ErrControlLimit", err)
	}
	mustCollect(t, ledger, "CC6.1", 1, []string{"ledger"})
	mustCollect(t, ledger, "CC7.2", 1, []string{"monitor"})
	if _, err := ledger.CollectEvidence("CC6.1", 2, []string{"ledger"}); !errors.Is(err, impl.ErrEvidenceLimit) {
		t.Fatalf("CollectEvidence past the evidence capacity = %v, want ErrEvidenceLimit", err)
	}
	if _, err := ledger.OpenException("CC6.1", 1, "first", 2); err != nil {
		t.Fatalf("OpenException: %v", err)
	}
	if _, err := ledger.OpenException("CC7.2", 1, "second", 2); !errors.Is(err, impl.ErrExceptionLimit) {
		t.Fatalf("OpenException past the exception capacity = %v, want ErrExceptionLimit", err)
	}
	stats := ledger.Stats()
	if stats.Controls != 2 || stats.Collections != 2 || stats.Exceptions != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two controls, two collections and three rejections", stats)
	}
	if got := ledger.Coverage(); got != (impl.CoverageReport{Controls: 2, Complete: 2, Missing: 0, Evidence: 2, Open: 1}) {
		t.Fatalf("Coverage() = %+v, want both controls complete with one open exception", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnEvaluateAndExpire(t *testing.T) {
	ledger := newComplianceLedger(t)
	max := ledger.Config().MaxScan
	mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger"})
	mustCollect(t, ledger, "CC6.1", 1, []string{"ledger"})
	report := mustEvaluate(t, ledger, "CC6.1", 1)
	checkComplianceScan(t, report.Scanned, max)
	mustCollect(t, ledger, "CC6.1", 6, []string{"ledger"})
	expired, err := ledger.ExpireEvidence(5)
	if err != nil {
		t.Fatalf("ExpireEvidence(5): %v", err)
	}
	checkComplianceScan(t, expired.Scanned, max)
	if got := ledger.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newComplianceLedger(t)
	mustControl(t, source, "CC6.1", "SOC2", []string{"ledger", "access"})
	mustControl(t, source, "CC7.2", "SOC2", []string{"monitor"})
	mustCollect(t, source, "CC6.1", 1, []string{"ledger", "access"})
	mustCollect(t, source, "CC7.2", 1, []string{"monitor"})
	exception, err := source.OpenException("CC6.1", 1, "compensating control", 2)
	if err != nil {
		t.Fatalf("OpenException: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewControlEvidenceLedger(impl.Config{
		MaxControls:    8,
		MaxScopeItems:  8,
		MaxEvidence:    16,
		MaxExceptions:  8,
		EvidenceRounds: 6,
		MaxScan:        48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testComplianceConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.ControlCount(); got != 2 {
		t.Fatalf("ControlCount() after restore = %d, want 2", got)
	}
	if got := fresh.ControlVersion("CC6.1"); got != 1 {
		t.Fatalf("ControlVersion(CC6.1) after restore = %d, want 1", got)
	}
	if got := fresh.ScopeMembers("CC6.1"); !slices.Equal(got, []string{"access", "ledger"}) {
		t.Fatalf("ScopeMembers(CC6.1) after restore = %v, want the snapshot scope", got)
	}
	if view, ok := fresh.Evidence("CC6.1"); !ok || view.ControlVersion != 1 || !view.Complete {
		t.Fatalf("Evidence(CC6.1) after restore = %+v/%v, want the complete record", view, ok)
	}
	if view, ok := fresh.Exception(exception.ID); !ok || !view.Open || view.Expires != 3 {
		t.Fatalf("Exception after restore = %+v/%v, want the open exception", view, ok)
	}
	report := mustEvaluate(t, fresh, "CC6.1", 1)
	if !report.Compliant || report.Missing != 0 || report.Version != 1 || report.Revision != 6 {
		t.Fatalf("EvaluateControl after restore = %+v, want a compliant verdict at revision 6", report)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	ledger := newComplianceLedger(t)
	mustControl(t, ledger, "CC6.1", "SOC2", []string{"ledger"})
	mustCollect(t, ledger, "CC6.1", 1, []string{"ledger"})
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-control-evidence-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := ledger.Control("CC6.1"); !ok || view.Version != 1 || view.Scope != 1 {
			t.Fatalf("Control(CC6.1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := ledger.EvidenceCount("CC6.1"); got != 1 {
			t.Fatalf("EvidenceCount(CC6.1) after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelCollectionsOnDistinctControls(t *testing.T) {
	cfg := testComplianceConfig()
	cfg.MaxControls = 6
	ledger := impl.NewControlEvidenceLedger(cfg)
	controls := []string{"CC6.1", "CC6.2", "CC6.3", "CC7.1", "CC7.2", "CC7.3"}
	scopes := [][]string{{"ledger"}, {"access"}, {"change"}, {"monitor"}, {"backup"}, {"restore"}}
	for i, id := range controls {
		mustControl(t, ledger, id, "SOC2", scopes[i])
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(controls))
	for i, id := range controls {
		wg.Add(1)
		go func(control string, scope []string) {
			defer wg.Done()
			if _, err := ledger.CollectEvidence(control, 1, scope); err != nil {
				failures <- err
			}
		}(id, scopes[i])
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("CollectEvidence: %v", err)
	}
	for _, id := range controls {
		if got := ledger.EvidenceCount(id); got != 1 {
			t.Fatalf("EvidenceCount(%s) = %d, want 1", id, got)
		}
	}
	if got := ledger.Coverage(); got != (impl.CoverageReport{Controls: 6, Complete: 6, Missing: 0, Evidence: 6}) {
		t.Fatalf("Coverage() = %+v, want six complete controls", got)
	}
	stats := ledger.Stats()
	if stats.Collections != 6 || stats.Rejected != 0 || stats.ControlsHeld != 6 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want six parallel collections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-oncall-escalation-rotation"
)

func testOncallConfig() impl.Config {
	return impl.Config{
		MaxIncidents: 6,
		MaxRungs:     4,
		MaxRoster:    5,
		MaxStaged:    4,
		MaxScan:      24,
	}
}

func newOncall(t *testing.T) *impl.OncallEscalationRotation {
	t.Helper()
	return impl.NewOncallEscalationRotation(testOncallConfig())
}

func mustAddResponder(t *testing.T, ledger *impl.OncallEscalationRotation, responder string) impl.ResponderView {
	t.Helper()
	view, err := ledger.AddResponder(responder)
	if err != nil {
		t.Fatalf("AddResponder(%s): %v", responder, err)
	}
	return view
}

func mustOpenIncident(t *testing.T, ledger *impl.OncallEscalationRotation, incident, severity string) impl.IncidentView {
	t.Helper()
	view, err := ledger.OpenIncident(incident, severity)
	if err != nil {
		t.Fatalf("OpenIncident(%s, %s): %v", incident, severity, err)
	}
	return view
}

func mustStage(t *testing.T, ledger *impl.OncallEscalationRotation, incident string) impl.StageView {
	t.Helper()
	view, err := ledger.StageEscalation(incident)
	if err != nil {
		t.Fatalf("StageEscalation(%s): %v", incident, err)
	}
	return view
}

func mustCommit(t *testing.T, ledger *impl.OncallEscalationRotation, incident string, token uint64) impl.EscalationReceipt {
	t.Helper()
	receipt, err := ledger.CommitEscalation(incident, token)
	if err != nil {
		t.Fatalf("CommitEscalation(%s, %d): %v", incident, token, err)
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

func TestNewOncallReportsEmptyState(t *testing.T) {
	ledger := impl.NewOncallEscalationRotation(testOncallConfig())
	if got := ledger.Config(); got != testOncallConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testOncallConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.RotationPosition(); got != 0 {
		t.Fatalf("RotationPosition() = %d, want 0", got)
	}
	if got := ledger.RosterGeneration(); got != 0 {
		t.Fatalf("RosterGeneration() = %d, want 0", got)
	}
	if got := ledger.ResponderCount(); got != 0 {
		t.Fatalf("ResponderCount() = %d, want 0", got)
	}
	if got := ledger.Responders(); len(got) != 0 {
		t.Fatalf("Responders() = %+v, want none", got)
	}
	if got := ledger.Incidents(); len(got) != 0 {
		t.Fatalf("Incidents() = %v, want none", got)
	}
	if got := ledger.StagedIncidents(); len(got) != 0 {
		t.Fatalf("StagedIncidents() = %v, want none", got)
	}
	if got := ledger.PendingEscalations(); len(got) != 0 {
		t.Fatalf("PendingEscalations() = %v, want none", got)
	}
	if got := ledger.IncidentsAtLevel(1); len(got) != 0 {
		t.Fatalf("IncidentsAtLevel(1) = %v, want none", got)
	}
	if view, ok := ledger.Incident("inc-1"); ok || view.Incident != "" {
		t.Fatalf("Incident(inc-1) = %+v/%v, want an unknown incident", view, ok)
	}
	if view, ok := ledger.Stage("inc-1"); ok || view.Token != 0 {
		t.Fatalf("Stage(inc-1) = %+v/%v, want no staged escalation", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero", got)
	}
	if got := ledger.LastStage(); got != (impl.StageView{}) {
		t.Fatalf("LastStage() = %+v, want zero", got)
	}
	if got := ledger.LastEscalation(); got != (impl.EscalationReceipt{}) {
		t.Fatalf("LastEscalation() = %+v, want zero", got)
	}
	if got := ledger.LastClose(); got != (impl.CloseReport{}) {
		t.Fatalf("LastClose() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newOncall(t)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxIncidents = 0 },
		func(c *impl.Config) { c.MaxRungs = -1 },
		func(c *impl.Config) { c.MaxRoster = 0 },
		func(c *impl.Config) { c.MaxStaged = 0 },
		func(c *impl.Config) { c.MaxScan = 0 },
	} {
		bad := testOncallConfig()
		patch(&bad)
		if err := ledger.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := ledger.Config(); got != testOncallConfig() {
		t.Fatalf("Config() after rejected configure = %+v, want %+v", got, testOncallConfig())
	}
	mustAddResponder(t, ledger, "alice")
	mustAddResponder(t, ledger, "bob")
	mustOpenIncident(t, ledger, "inc-1", "sev-2")
	mustOpenIncident(t, ledger, "inc-2", "sev-1")
	mustStage(t, ledger, "inc-1")
	tightRoster := testOncallConfig()
	tightRoster.MaxRoster = 1
	if err := ledger.Configure(tightRoster); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the roster size = %v, want ErrConfig", err)
	}
	tightIncidents := testOncallConfig()
	tightIncidents.MaxIncidents = 1
	if err := ledger.Configure(tightIncidents); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the incident count = %v, want ErrConfig", err)
	}
	tightStaged := testOncallConfig()
	tightStaged.MaxStaged = 0
	if err := ledger.Configure(tightStaged); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no staged capacity = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testOncallConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
	if got := ledger.Stats().Rejected; got != int64(rejections)+3 {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections+3)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	ledger := newOncall(t)
	wide := impl.Config{
		MaxIncidents: 8,
		MaxRungs:     5,
		MaxRoster:    6,
		MaxStaged:    6,
		MaxScan:      32,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	responder := mustAddResponder(t, ledger, "alice")
	if responder != (impl.ResponderView{Responder: "alice", Order: 1, Revision: 1}) {
		t.Fatalf("AddResponder = %+v, want the first rotation slot", responder)
	}
	incident := mustOpenIncident(t, ledger, "inc-1", "sev-2")
	if incident != (impl.IncidentView{Incident: "inc-1", Severity: "sev-2", Level: 1, Revision: 2}) {
		t.Fatalf("OpenIncident = %+v, want a first level incident at revision 2", incident)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestRosterRotationOrder(t *testing.T) {
	ledger := newOncall(t)
	first := mustAddResponder(t, ledger, "alice")
	second := mustAddResponder(t, ledger, "bob")
	third := mustAddResponder(t, ledger, "carol")
	if first.Order != 1 || second.Order != 2 || third.Order != 3 {
		t.Fatalf("rotation slots = %d/%d/%d, want 1/2/3", first.Order, second.Order, third.Order)
	}
	if got := ledger.RosterGeneration(); got != 3 {
		t.Fatalf("RosterGeneration() = %d, want 3", got)
	}
	responders := ledger.Responders()
	if len(responders) != 3 || responders[0].Responder != "alice" || responders[2].Responder != "carol" {
		t.Fatalf("Responders() = %+v, want the rotation order", responders)
	}
	if err := ledger.RemoveResponder("bob"); err != nil {
		t.Fatalf("RemoveResponder(bob): %v", err)
	}
	if got := ledger.RosterGeneration(); got != 4 {
		t.Fatalf("RosterGeneration() = %d, want 4 after a removal", got)
	}
	if got := ledger.ResponderCount(); got != 2 {
		t.Fatalf("ResponderCount() = %d, want 2", got)
	}
	responders = ledger.Responders()
	if len(responders) != 2 || responders[0].Responder != "alice" || responders[1].Responder != "carol" {
		t.Fatalf("Responders() = %+v, want alice and carol", responders)
	}
	if got := ledger.RotationPosition(); got != 0 {
		t.Fatalf("RotationPosition() = %d, want 0 before any escalation", got)
	}
	stats := ledger.Stats()
	if stats.RosterAdds != 3 || stats.RosterRemoves != 1 || stats.Responders != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three adds and one removal", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenStageAndEscalate(t *testing.T) {
	ledger := newOncall(t)
	mustAddResponder(t, ledger, "alice")
	mustAddResponder(t, ledger, "bob")
	incident := mustOpenIncident(t, ledger, "inc-1", "sev-2")
	if incident != (impl.IncidentView{Incident: "inc-1", Severity: "sev-2", Level: 1, Revision: 3}) {
		t.Fatalf("OpenIncident = %+v, want a first level incident at revision 3", incident)
	}
	stage := mustStage(t, ledger, "inc-1")
	if stage != (impl.StageView{
		Incident: "inc-1", Token: 1, Level: 1, Responder: "alice", Roster: 2, Revision: 4,
	}) {
		t.Fatalf("StageEscalation = %+v, want the first responder on deck", stage)
	}
	receipt := mustCommit(t, ledger, "inc-1", stage.Token)
	receipt.Scanned = 0
	if receipt != (impl.EscalationReceipt{
		Incident: "inc-1", Token: 1, Level: 2, Responder: "alice", Rotation: 1, Revision: 5,
	}) {
		t.Fatalf("CommitEscalation = %+v, want level 2 at revision 5", receipt)
	}
	if got := ledger.RotationPosition(); got != 1 {
		t.Fatalf("RotationPosition() = %d, want 1", got)
	}
	next := mustStage(t, ledger, "inc-1")
	if next.Token != 2 || next.Level != 2 || next.Responder != "bob" {
		t.Fatalf("StageEscalation again = %+v, want the second responder at level 2", next)
	}
	second := mustCommit(t, ledger, "inc-1", next.Token)
	second.Scanned = 0
	if second != (impl.EscalationReceipt{
		Incident: "inc-1", Token: 2, Level: 3, Responder: "bob", Rotation: 2, Revision: 7,
	}) {
		t.Fatalf("CommitEscalation again = %+v, want level 3 at revision 7", second)
	}
	if got, ok := ledger.Incident("inc-1"); !ok || got != (impl.IncidentView{
		Incident: "inc-1", Severity: "sev-2", Level: 3, Responder: "bob", Revision: 7,
	}) {
		t.Fatalf("Incident() = %+v/%v, want level 3 held by bob", got, ok)
	}
	if got, ok := ledger.Stage("inc-1"); ok || got.Token != 0 {
		t.Fatalf("Stage() = %+v/%v, want the token released after commit", got, ok)
	}
	stats := ledger.Stats()
	if stats.Opens != 1 || stats.Stages != 2 || stats.Escalations != 2 ||
		stats.Incidents != 1 || stats.Open != 1 || stats.Rotation != 2 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want two escalations at rotation 2", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAcknowledgeAndCloseIncident(t *testing.T) {
	ledger := newOncall(t)
	mustAddResponder(t, ledger, "alice")
	mustAddResponder(t, ledger, "bob")
	mustOpenIncident(t, ledger, "inc-1", "sev-2")
	ack, err := ledger.Acknowledge("inc-1", "bob")
	if err != nil {
		t.Fatalf("Acknowledge: %v", err)
	}
	if ack != (impl.AckReceipt{Incident: "inc-1", Responder: "bob", Level: 1, Revision: 4}) {
		t.Fatalf("Acknowledge = %+v, want bob owning the first level", ack)
	}
	report, err := ledger.CloseIncident("inc-1", "rolled-back")
	if err != nil {
		t.Fatalf("CloseIncident: %v", err)
	}
	checkScanned(t, report.Scanned, testOncallConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.CloseReport{
		Incident: "inc-1", Outcome: "rolled-back", Level: 1, Released: 0, Revision: 5,
	}) {
		t.Fatalf("CloseIncident = %+v, want the incident closed at revision 5", report)
	}
	last := ledger.LastClose()
	last.Scanned = 0
	if last != report {
		t.Fatalf("LastClose() = %+v, want %+v", last, report)
	}
	if got, ok := ledger.Incident("inc-1"); !ok || !got.Closed || got.Responder != "bob" {
		t.Fatalf("Incident() = %+v/%v, want a closed incident owned by bob", got, ok)
	}
	if _, err := ledger.CloseIncident("inc-1", "again"); !errors.Is(err, impl.ErrAlreadyClosed) {
		t.Fatalf("repeated CloseIncident = %v, want ErrAlreadyClosed", err)
	}
	if _, err := ledger.Acknowledge("inc-1", "alice"); !errors.Is(err, impl.ErrIncidentClosed) {
		t.Fatalf("Acknowledge on a closed incident = %v, want ErrIncidentClosed", err)
	}
	if _, err := ledger.StageEscalation("inc-1"); !errors.Is(err, impl.ErrIncidentClosed) {
		t.Fatalf("StageEscalation on a closed incident = %v, want ErrIncidentClosed", err)
	}
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPendingAndLevelIndexes(t *testing.T) {
	ledger := newOncall(t)
	mustAddResponder(t, ledger, "alice")
	mustOpenIncident(t, ledger, "inc-1", "sev-1")
	mustOpenIncident(t, ledger, "inc-2", "sev-2")
	mustOpenIncident(t, ledger, "inc-3", "sev-3")
	wantNames(t, "PendingEscalations()", ledger.PendingEscalations(), []string{"inc-1", "inc-2", "inc-3"})
	stage := mustStage(t, ledger, "inc-1")
	wantNames(t, "PendingEscalations() after stage", ledger.PendingEscalations(), []string{"inc-2", "inc-3"})
	wantNames(t, "StagedIncidents()", ledger.StagedIncidents(), []string{"inc-1"})
	mustCommit(t, ledger, "inc-1", stage.Token)
	wantNames(t, "PendingEscalations() after commit", ledger.PendingEscalations(), []string{"inc-1", "inc-2", "inc-3"})
	wantNames(t, "StagedIncidents() after commit", ledger.StagedIncidents(), nil)
	wantNames(t, "IncidentsAtLevel(1)", ledger.IncidentsAtLevel(1), []string{"inc-2", "inc-3"})
	wantNames(t, "IncidentsAtLevel(2)", ledger.IncidentsAtLevel(2), []string{"inc-1"})
	wantNames(t, "IncidentsAtLevel(3)", ledger.IncidentsAtLevel(3), nil)
	if got := ledger.Summary(); got != (impl.Summary{
		Incidents: 3, Open: 3, Closed: 0, Staged: 0, Responders: 1, Rotation: 1, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want three open incidents at rotation 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedIncidents(t *testing.T) {
	ledger := newOncall(t)
	if _, err := ledger.OpenIncident("", "sev-2"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenIncident with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.OpenIncident("inc-1", "sev-9"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenIncident with an unknown severity = %v, want ErrArgument", err)
	}
	if _, err := ledger.OpenIncident("inc-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenIncident with an empty severity = %v, want ErrArgument", err)
	}
	mustOpenIncident(t, ledger, "inc-1", "sev-2")
	if _, err := ledger.OpenIncident("inc-1", "sev-1"); !errors.Is(err, impl.ErrDuplicateIncident) {
		t.Fatalf("repeated OpenIncident = %v, want ErrDuplicateIncident", err)
	}
	if view, ok := ledger.Incident("inc-9"); ok || view.Incident != "" {
		t.Fatalf("Incident(inc-9) = %+v/%v, want an unknown incident", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want accepted writes only", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedStages(t *testing.T) {
	ledger := newOncall(t)
	mustAddResponder(t, ledger, "alice")
	mustOpenIncident(t, ledger, "inc-1", "sev-1")
	mustOpenIncident(t, ledger, "inc-2", "sev-2")
	if _, err := ledger.StageEscalation("ghost"); !errors.Is(err, impl.ErrUnknownIncident) {
		t.Fatalf("StageEscalation for an unknown incident = %v, want ErrUnknownIncident", err)
	}
	stage := mustStage(t, ledger, "inc-1")
	if _, err := ledger.CommitEscalation("inc-1", 99); !errors.Is(err, impl.ErrUnknownStage) {
		t.Fatalf("CommitEscalation with an unknown token = %v, want ErrUnknownStage", err)
	}
	if _, err := ledger.CommitEscalation("inc-2", stage.Token); !errors.Is(err, impl.ErrUnknownStage) {
		t.Fatalf("CommitEscalation with another incident's token = %v, want ErrUnknownStage", err)
	}
	mustCommit(t, ledger, "inc-1", stage.Token)
	if _, err := ledger.CommitEscalation("inc-1", stage.Token); !errors.Is(err, impl.ErrUnknownStage) {
		t.Fatalf("CommitEscalation with a spent token = %v, want ErrUnknownStage", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRoster(t *testing.T) {
	ledger := newOncall(t)
	if _, err := ledger.AddResponder(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddResponder with an empty identifier = %v, want ErrArgument", err)
	}
	mustAddResponder(t, ledger, "alice")
	if _, err := ledger.AddResponder("alice"); !errors.Is(err, impl.ErrDuplicateResponder) {
		t.Fatalf("repeated AddResponder = %v, want ErrDuplicateResponder", err)
	}
	if err := ledger.RemoveResponder("ghost"); !errors.Is(err, impl.ErrUnknownResponder) {
		t.Fatalf("RemoveResponder for an unknown responder = %v, want ErrUnknownResponder", err)
	}
	if err := ledger.RemoveResponder("alice"); err != nil {
		t.Fatalf("RemoveResponder(alice): %v", err)
	}
	mustOpenIncident(t, ledger, "inc-1", "sev-1")
	if _, err := ledger.StageEscalation("inc-1"); !errors.Is(err, impl.ErrNoResponder) {
		t.Fatalf("StageEscalation with an empty roster = %v, want ErrNoResponder", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIncidentQuota(t *testing.T) {
	ledger := newOncall(t)
	for i := 0; i < 6; i++ {
		mustOpenIncident(t, ledger, "inc-"+string(rune('0'+i)), "sev-2")
	}
	if _, err := ledger.OpenIncident("inc-x", "sev-2"); !errors.Is(err, impl.ErrIncidentLimit) {
		t.Fatalf("OpenIncident past the quota = %v, want ErrIncidentLimit", err)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Incidents: 6, Open: 6, Closed: 0, Staged: 0, Responders: 0, Rotation: 0, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want six open incidents", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStageQuotaAndRungLimit(t *testing.T) {
	cfg := impl.Config{
		MaxIncidents: 6,
		MaxRungs:     3,
		MaxRoster:    5,
		MaxStaged:    2,
		MaxScan:      24,
	}
	ledger := impl.NewOncallEscalationRotation(cfg)
	for i := 0; i < 6; i++ {
		mustOpenIncident(t, ledger, "inc-"+string(rune('0'+i)), "sev-2")
	}
	mustStage(t, ledger, "inc-0")
	mustStage(t, ledger, "inc-1")
	if _, err := ledger.StageEscalation("inc-2"); !errors.Is(err, impl.ErrStageLimit) {
		t.Fatalf("StageEscalation past the quota = %v, want ErrStageLimit", err)
	}
	first := mustStage(t, ledger, "inc-0")
	mustCommit(t, ledger, "inc-0", first.Token)
	second := mustStage(t, ledger, "inc-0")
	mustCommit(t, ledger, "inc-0", second.Token)
	if got, ok := ledger.Incident("inc-0"); !ok || got.Level != 3 {
		t.Fatalf("Incident(inc-0) = %+v/%v, want the top rung", got, ok)
	}
	if _, err := ledger.StageEscalation("inc-0"); !errors.Is(err, impl.ErrRungLimit) {
		t.Fatalf("StageEscalation at the top rung = %v, want ErrRungLimit", err)
	}
	if got := ledger.RotationPosition(); got != 2 {
		t.Fatalf("RotationPosition() = %d, want 2", got)
	}
	stats := ledger.Stats()
	if stats.Stages != 4 || stats.Escalations != 2 || stats.Rejected != 2 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want three stages and two escalations", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsRotation(t *testing.T) {
	source := newOncall(t)
	mustAddResponder(t, source, "alice")
	mustAddResponder(t, source, "bob")
	mustOpenIncident(t, source, "inc-1", "sev-2")
	mustOpenIncident(t, source, "inc-2", "sev-1")
	first := mustStage(t, source, "inc-1")
	mustCommit(t, source, "inc-1", first.Token)
	if _, err := source.Acknowledge("inc-2", "bob"); err != nil {
		t.Fatalf("Acknowledge: %v", err)
	}
	second := mustStage(t, source, "inc-2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewOncallEscalationRotation(impl.Config{
		MaxIncidents: 10,
		MaxRungs:     5,
		MaxRoster:    8,
		MaxStaged:    8,
		MaxScan:      40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testOncallConfig() {
		t.Fatalf("Config() after restore = %+v, want %+v", got, testOncallConfig())
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after restore = %d, want 8", got)
	}
	if got := fresh.RotationPosition(); got != 1 {
		t.Fatalf("RotationPosition() after restore = %d, want 1", got)
	}
	if got := fresh.RosterGeneration(); got != 2 {
		t.Fatalf("RosterGeneration() after restore = %d, want 2", got)
	}
	if got := fresh.Responders(); len(got) != 2 || got[0].Responder != "alice" || got[1].Responder != "bob" {
		t.Fatalf("Responders() after restore = %+v, want the roster order", got)
	}
	if got, ok := fresh.Incident("inc-1"); !ok || got != (impl.IncidentView{
		Incident: "inc-1", Severity: "sev-2", Level: 2, Responder: "alice", Revision: 6,
	}) {
		t.Fatalf("Incident(inc-1) after restore = %+v/%v, want level 2 held by alice", got, ok)
	}
	if got, ok := fresh.Incident("inc-2"); !ok || got != (impl.IncidentView{
		Incident: "inc-2", Severity: "sev-1", Level: 1, Responder: "bob", Staged: true, Revision: 8,
	}) {
		t.Fatalf("Incident(inc-2) after restore = %+v/%v, want the staged incident", got, ok)
	}
	wantNames(t, "StagedIncidents() after restore", fresh.StagedIncidents(), []string{"inc-2"})
	if got, ok := fresh.Stage("inc-2"); !ok || got != second {
		t.Fatalf("Stage(inc-2) after restore = %+v/%v, want the snapshot token", got, ok)
	}
	stats := fresh.Stats()
	if stats.Opens != 2 || stats.Stages != 2 || stats.Escalations != 1 || stats.Acks != 1 ||
		stats.Responders != 2 || stats.Restores != 1 || stats.Rotation != 1 || stats.Revision != 8 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	receipt := mustCommit(t, fresh, "inc-2", second.Token)
	receipt.Scanned = 0
	if receipt != (impl.EscalationReceipt{
		Incident: "inc-2", Token: 2, Level: 2, Responder: "bob", Rotation: 2, Revision: 9,
	}) {
		t.Fatalf("CommitEscalation after restore = %+v, want level 2 at rotation 2", receipt)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newOncall(t)
	mustAddResponder(t, source, "alice")
	mustOpenIncident(t, source, "inc-1", "sev-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewOncallEscalationRotation(testOncallConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(valid): %v", err)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	payloads := [][]byte{nil, []byte("not-an-oncall-snapshot"), data[:len(data)/2]}
	for i, payload := range payloads {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		wantNames(t, "Incidents() after rejected payload", fresh.Incidents(), []string{"inc-1"})
		wantNames(t, "Responders() after rejected payload", []string{fresh.Responders()[0].Responder}, []string{"alice"})
		if got := fresh.Stats().Restores; got != 1 {
			t.Fatalf("Stats().Restores after rejected payload %d = %d, want 1", i, got)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelEscalationsOnDistinctIncidents(t *testing.T) {
	cfg := impl.Config{
		MaxIncidents: 6,
		MaxRungs:     4,
		MaxRoster:    5,
		MaxStaged:    6,
		MaxScan:      24,
	}
	ledger := impl.NewOncallEscalationRotation(cfg)
	for i := 0; i < 5; i++ {
		mustAddResponder(t, ledger, "r-"+string(rune('0'+i)))
	}
	incidents := []string{"inc-0", "inc-1", "inc-2", "inc-3", "inc-4", "inc-5"}
	for _, incident := range incidents {
		mustOpenIncident(t, ledger, incident, "sev-2")
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(incidents))
	for _, incident := range incidents {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			stage, err := ledger.StageEscalation(name)
			if err != nil {
				failures <- err
				return
			}
			if _, err := ledger.CommitEscalation(name, stage.Token); err != nil {
				failures <- err
			}
		}(incident)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("escalation: %v", err)
	}
	for _, incident := range incidents {
		view, ok := ledger.Incident(incident)
		if !ok || view.Level != 2 || view.Responder == "" || view.Staged {
			t.Fatalf("Incident(%s) = %+v/%v, want level 2 with a responder", incident, view, ok)
		}
	}
	if got := ledger.RotationPosition(); got != 6 {
		t.Fatalf("RotationPosition() = %d, want 6", got)
	}
	stats := ledger.Stats()
	if stats.Escalations != 6 || stats.Stages != 6 || stats.Rejected != 0 || stats.Rotation != 6 {
		t.Fatalf("Stats() = %+v, want six escalations", stats)
	}
	if got := ledger.Generation(); got != 23 {
		t.Fatalf("Generation() = %d, want 23", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

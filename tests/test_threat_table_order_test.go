package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-threat-table-order"
)

func testThreatConfig() impl.Config {
	return impl.Config{
		MaxEncounters: 4,
		MaxSources:    5,
		MaxThreat:     1000,
		MaxScan:       16,
	}
}

func newThreatTable(t *testing.T) *impl.ThreatTable {
	t.Helper()
	return impl.NewThreatTable(testThreatConfig())
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func engageEncounter(t *testing.T, table *impl.ThreatTable, name string) impl.EncounterView {
	t.Helper()
	view, err := table.Engage(name)
	if err != nil {
		t.Fatalf("Engage(%s): %v", name, err)
	}
	return view
}

func addThreat(t *testing.T, table *impl.ThreatTable, encounter, source string, amount int64) impl.AddReceipt {
	t.Helper()
	receipt, err := table.AddThreat(encounter, source, amount)
	if err != nil {
		t.Fatalf("AddThreat(%s, %s, %d): %v", encounter, source, amount, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func transferThreat(t *testing.T, table *impl.ThreatTable, encounter, from, to string, amount int64) impl.TransferReceipt {
	t.Helper()
	receipt, err := table.Transfer(encounter, from, to, amount)
	if err != nil {
		t.Fatalf("Transfer(%s, %s, %s, %d): %v", encounter, from, to, amount, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func commitTransfer(t *testing.T, table *impl.ThreatTable, ticket impl.Ticket) impl.TransferReceipt {
	t.Helper()
	receipt, err := table.CommitTransfer(ticket)
	if err != nil {
		t.Fatalf("CommitTransfer(%+v): %v", ticket, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func wipeEncounter(t *testing.T, table *impl.ThreatTable, encounter string) impl.WipeReport {
	t.Helper()
	report, err := table.Wipe(encounter)
	if err != nil {
		t.Fatalf("Wipe(%s): %v", encounter, err)
	}
	checkScanned(t, report.Scanned, table.Config().MaxScan)
	return report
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

func wantThreats(t *testing.T, what string, got, want []impl.ThreatView) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func TestNewThreatTableReportsEmptyState(t *testing.T) {
	table := impl.NewThreatTable(testThreatConfig())
	if got := table.Config(); got != testThreatConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testThreatConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.EncounterCount(); got != 0 {
		t.Fatalf("EncounterCount() = %d, want 0", got)
	}
	wantStrings(t, "Encounters()", table.Encounters(), nil)
	if view, ok := table.Encounter("boss"); ok || view.Encounter != "" {
		t.Fatalf("Encounter(boss) = %+v/%v, want no encounter", view, ok)
	}
	wantThreats(t, "Threats(boss)", table.Threats("boss"), nil)
	if view, ok := table.Threat("boss", "tank"); ok || view.Source != "" {
		t.Fatalf("Threat(boss, tank) = %+v/%v, want no source", view, ok)
	}
	if total, ok := table.Total("boss"); ok || total != 0 {
		t.Fatalf("Total(boss) = %d/%v, want no encounter", total, ok)
	}
	if got := table.SourceCount("boss"); got != 0 {
		t.Fatalf("SourceCount(boss) = %d, want 0", got)
	}
	if view, ok := table.TopTarget("boss"); ok || view.Source != "" {
		t.Fatalf("TopTarget(boss) = %+v/%v, want no target", view, ok)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastAdd(); got != (impl.AddReceipt{}) {
		t.Fatalf("LastAdd() = %+v, want zero", got)
	}
	if got := table.LastTransfer(); got != (impl.TransferReceipt{}) {
		t.Fatalf("LastTransfer() = %+v, want zero", got)
	}
	if got := table.LastWipe(); got != (impl.WipeReport{}) {
		t.Fatalf("LastWipe() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	table := newThreatTable(t)
	engageEncounter(t, table, "boss")
	if err := table.Configure(impl.Config{MaxEncounters: 0, MaxSources: 5, MaxThreat: 1000, MaxScan: 16}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero encounter cap = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testThreatConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxEncounters: 8,
		MaxSources:    10,
		MaxThreat:     5000,
		MaxScan:       32,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := engageEncounter(t, table, "raid"); got.Revision != 2 {
		t.Fatalf("Engage(raid) = %+v, want revision 2", got)
	}
	if err := table.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := table.Configure(impl.Config{
		MaxEncounters: 8,
		MaxSources:    10,
		MaxThreat:     -1,
		MaxScan:       32,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative threat cap = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := table.Stats()
	if stats.Engages != 2 || stats.Rejects != 3 || stats.Encounters != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two encounters and three rejections", stats)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEngageEncounterTable(t *testing.T) {
	cfg := testThreatConfig()
	cfg.MaxEncounters = 4
	table := impl.NewThreatTable(cfg)
	if got := engageEncounter(t, table, "boss-1"); got != (impl.EncounterView{Encounter: "boss-1", Sources: 0, Total: 0, Wiped: false, Revision: 1}) {
		t.Fatalf("Engage(boss-1) = %+v, want an empty encounter at revision 1", got)
	}
	if _, err := table.Engage("boss-1"); !errors.Is(err, impl.ErrDuplicateEncounter) {
		t.Fatalf("repeated Engage = %v, want ErrDuplicateEncounter", err)
	}
	if _, err := table.Engage(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Engage with an empty name = %v, want ErrArgument", err)
	}
	engageEncounter(t, table, "boss-2")
	engageEncounter(t, table, "boss-3")
	engageEncounter(t, table, "boss-4")
	if _, err := table.Engage("boss-5"); !errors.Is(err, impl.ErrEncounterLimit) {
		t.Fatalf("Engage past the encounter capacity = %v, want ErrEncounterLimit", err)
	}
	if got := table.EncounterCount(); got != 4 {
		t.Fatalf("EncounterCount() = %d, want 4", got)
	}
	wantStrings(t, "Encounters()", table.Encounters(), []string{"boss-1", "boss-2", "boss-3", "boss-4"})
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if got := table.Stats().Rejects; got != 3 {
		t.Fatalf("Stats().Rejects = %d, want 3", got)
	}
	if got := table.Summary(); got != (impl.Summary{Encounters: 4, Sources: 0, Total: 0, Wiped: 0, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want four empty encounters", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddThreatAndTopTarget(t *testing.T) {
	table := newThreatTable(t)
	engageEncounter(t, table, "boss-1")
	first := addThreat(t, table, "boss-1", "tank", 400)
	if first != (impl.AddReceipt{Encounter: "boss-1", Source: "tank", Threat: 400, Total: 400, Scanned: first.Scanned, Revision: 2}) {
		t.Fatalf("AddThreat(tank, 400) = %+v, want four hundred threat", first)
	}
	second := addThreat(t, table, "boss-1", "dps", 200)
	if second.Threat != 200 || second.Total != 600 || second.Revision != 3 {
		t.Fatalf("AddThreat(dps, 200) = %+v, want six hundred total", second)
	}
	moved := transferThreat(t, table, "boss-1", "tank", "dps", 150)
	if moved != (impl.TransferReceipt{
		Encounter: "boss-1", From: "tank", To: "dps", Moved: 150,
		FromThreat: 250, ToThreat: 350, Total: 600, Scanned: moved.Scanned, Revision: 4,
	}) {
		t.Fatalf("Transfer(tank -> dps, 150) = %+v, want the threat moved", moved)
	}
	wantThreats(t, "Threats(boss-1)", table.Threats("boss-1"), []impl.ThreatView{
		{Encounter: "boss-1", Source: "dps", Threat: 350},
		{Encounter: "boss-1", Source: "tank", Threat: 250},
	})
	target, ok := table.TopTarget("boss-1")
	if !ok || target.Source != "dps" || target.Threat != 350 {
		t.Fatalf("TopTarget(boss-1) = %+v/%v, want the highest threat source", target, ok)
	}
	checkScanned(t, target.Comparisons, testThreatConfig().MaxScan)
	if view, ok := table.Threat("boss-1", "tank"); !ok || view.Threat != 250 {
		t.Fatalf("Threat(boss-1, tank) = %+v/%v, want two hundred fifty", view, ok)
	}
	if total, ok := table.Total("boss-1"); !ok || total != 600 {
		t.Fatalf("Total(boss-1) = %d/%v, want six hundred", total, ok)
	}
	if got := table.SourceCount("boss-1"); got != 2 {
		t.Fatalf("SourceCount(boss-1) = %d, want 2", got)
	}
	stats := table.Stats()
	if stats.Adds != 2 || stats.Transfers != 1 || stats.ThreatAdded != 600 || stats.ThreatMoved != 150 || stats.Sources != 2 || stats.Total != 600 {
		t.Fatalf("Stats() = %+v, want the addition and transfer counters", stats)
	}
	if got := table.LastTransfer(); got.Moved != 150 || got.Revision != 4 {
		t.Fatalf("LastTransfer() = %+v, want the last move", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWipeClearsEncounter(t *testing.T) {
	table := newThreatTable(t)
	engageEncounter(t, table, "boss-1")
	addThreat(t, table, "boss-1", "tank", 400)
	addThreat(t, table, "boss-1", "dps", 100)
	report := wipeEncounter(t, table, "boss-1")
	if report != (impl.WipeReport{Encounter: "boss-1", Sources: 2, Total: 500, Scanned: report.Scanned, Revision: 4}) {
		t.Fatalf("Wipe(boss-1) = %+v, want two sources cleared at revision 4", report)
	}
	if view, ok := table.Encounter("boss-1"); !ok || view != (impl.EncounterView{Encounter: "boss-1", Sources: 0, Total: 0, Wiped: true, Revision: 4}) {
		t.Fatalf("Encounter(boss-1) = %+v/%v, want it wiped", view, ok)
	}
	wantThreats(t, "Threats(boss-1)", table.Threats("boss-1"), nil)
	if view, ok := table.TopTarget("boss-1"); ok || view.Source != "" {
		t.Fatalf("TopTarget(boss-1) = %+v/%v, want no target", view, ok)
	}
	if _, err := table.AddThreat("boss-1", "tank", 10); !errors.Is(err, impl.ErrEncounterWiped) {
		t.Fatalf("AddThreat on a wiped encounter = %v, want ErrEncounterWiped", err)
	}
	if _, err := table.Transfer("boss-1", "tank", "dps", 10); !errors.Is(err, impl.ErrEncounterWiped) {
		t.Fatalf("Transfer on a wiped encounter = %v, want ErrEncounterWiped", err)
	}
	if _, err := table.Wipe("boss-1"); !errors.Is(err, impl.ErrEncounterWiped) {
		t.Fatalf("repeated Wipe = %v, want ErrEncounterWiped", err)
	}
	stats := table.Stats()
	if stats.Wipes != 1 || stats.Rejects != 3 || stats.Sources != 0 || stats.Total != 0 {
		t.Fatalf("Stats() = %+v, want one wipe and three rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseTransferCommitAndAbort(t *testing.T) {
	table := newThreatTable(t)
	engageEncounter(t, table, "boss-1")
	addThreat(t, table, "boss-1", "tank", 400)
	ticket, err := table.BeginTransfer("boss-1", "tank", "dps", 150)
	if err != nil {
		t.Fatalf("BeginTransfer: %v", err)
	}
	checkScanned(t, ticket.Scanned, testThreatConfig().MaxScan)
	if ticket.Generation != 2 || ticket.From != "tank" || ticket.To != "dps" || ticket.Amount != 150 {
		t.Fatalf("BeginTransfer = %+v, want a reservation at revision 2", ticket)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() after the reservation = %d, want 2", got)
	}
	first := commitTransfer(t, table, ticket)
	if first.FromThreat != 250 || first.ToThreat != 150 || first.Total != 400 || first.Revision != 3 {
		t.Fatalf("CommitTransfer = %+v, want the move committed at revision 3", first)
	}
	second, err := table.BeginTransfer("boss-1", "tank", "dps", 50)
	if err != nil {
		t.Fatalf("BeginTransfer(second): %v", err)
	}
	if second.Generation != 3 {
		t.Fatalf("BeginTransfer(second).Generation = %d, want 3", second.Generation)
	}
	if err := table.AbortTransfer(second); err != nil {
		t.Fatalf("AbortTransfer: %v", err)
	}
	if total, ok := table.Total("boss-1"); !ok || total != 400 {
		t.Fatalf("Total(boss-1) after the abort = %d/%v, want 400", total, ok)
	}
	third, err := table.BeginTransfer("boss-1", "tank", "dps", 50)
	if err != nil {
		t.Fatalf("BeginTransfer(third): %v", err)
	}
	last := commitTransfer(t, table, third)
	if last.FromThreat != 200 || last.ToThreat != 200 || last.Revision != 4 {
		t.Fatalf("CommitTransfer(third) = %+v, want the second move at revision 4", last)
	}
	stats := table.Stats()
	if stats.Adds != 1 || stats.Transfers != 2 || stats.Rejects != 0 || stats.Sources != 2 {
		t.Fatalf("Stats() = %+v, want two transfers", stats)
	}
	if got := table.LastTransfer(); got.ToThreat != 200 || got.Revision != 4 {
		t.Fatalf("LastTransfer() = %+v, want the newest move", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTransferDropsEmptySource(t *testing.T) {
	table := newThreatTable(t)
	engageEncounter(t, table, "e")
	addThreat(t, table, "e", "a", 100)
	addThreat(t, table, "e", "b", 50)
	moved := transferThreat(t, table, "e", "a", "b", 100)
	if moved.FromThreat != 0 || moved.ToThreat != 150 || moved.Total != 150 || moved.Revision != 4 {
		t.Fatalf("Transfer(a -> b, 100) = %+v, want the emptied source removed", moved)
	}
	if _, ok := table.Threat("e", "a"); ok {
		t.Fatalf("Threat(e, a) is still present, want it removed")
	}
	if got := table.SourceCount("e"); got != 1 {
		t.Fatalf("SourceCount(e) = %d, want 1", got)
	}
	target, ok := table.TopTarget("e")
	if !ok || target.Source != "b" || target.Threat != 150 {
		t.Fatalf("TopTarget(e) = %+v/%v, want b", target, ok)
	}
	addThreat(t, table, "e", "a", 20)
	if got := table.SourceCount("e"); got != 2 {
		t.Fatalf("SourceCount(e) after the re-add = %d, want 2", got)
	}
	if total, ok := table.Total("e"); !ok || total != 170 {
		t.Fatalf("Total(e) = %d/%v, want 170", total, ok)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectThreatArguments(t *testing.T) {
	table := newThreatTable(t)
	if _, err := table.Engage(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Engage with an empty name = %v, want ErrArgument", err)
	}
	if _, err := table.AddThreat("ghost", "tank", 10); !errors.Is(err, impl.ErrUnknownEncounter) {
		t.Fatalf("AddThreat for an unknown encounter = %v, want ErrUnknownEncounter", err)
	}
	engageEncounter(t, table, "boss")
	if _, err := table.AddThreat("boss", "", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddThreat with an empty source = %v, want ErrArgument", err)
	}
	if _, err := table.AddThreat("boss", "tank", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddThreat of zero = %v, want ErrArgument", err)
	}
	if _, err := table.AddThreat("boss", "tank", -5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddThreat of a negative amount = %v, want ErrArgument", err)
	}
	if _, err := table.Transfer("boss", "ghost", "dps", 10); !errors.Is(err, impl.ErrUnknownSource) {
		t.Fatalf("Transfer from an unknown source = %v, want ErrUnknownSource", err)
	}
	addThreat(t, table, "boss", "tank", 100)
	if _, err := table.Transfer("boss", "tank", "", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Transfer to an empty source = %v, want ErrArgument", err)
	}
	if _, err := table.Transfer("boss", "tank", "tank", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Transfer from a source to itself = %v, want ErrArgument", err)
	}
	if _, err := table.Wipe("ghost"); !errors.Is(err, impl.ErrUnknownEncounter) {
		t.Fatalf("Wipe of an unknown encounter = %v, want ErrUnknownEncounter", err)
	}
	stats := table.Stats()
	if stats.Adds != 1 || stats.Rejects != 9 || stats.Total != 100 {
		t.Fatalf("Stats() = %+v, want one addition and nine rejections", stats)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestThreatAndSourceQuota(t *testing.T) {
	cfg := impl.Config{MaxEncounters: 2, MaxSources: 2, MaxThreat: 300, MaxScan: 16}
	table := impl.NewThreatTable(cfg)
	engageEncounter(t, table, "a")
	engageEncounter(t, table, "b")
	addThreat(t, table, "a", "s1", 100)
	addThreat(t, table, "a", "s2", 100)
	if _, err := table.AddThreat("a", "s3", 10); !errors.Is(err, impl.ErrSourceLimit) {
		t.Fatalf("AddThreat past the source cap = %v, want ErrSourceLimit", err)
	}
	if _, err := table.AddThreat("a", "s1", 200); !errors.Is(err, impl.ErrThreatCap) {
		t.Fatalf("AddThreat past the encounter cap = %v, want ErrThreatCap", err)
	}
	if _, err := table.Transfer("a", "s1", "s3", 10); !errors.Is(err, impl.ErrSourceLimit) {
		t.Fatalf("Transfer to a new source past the cap = %v, want ErrSourceLimit", err)
	}
	if _, err := table.Transfer("a", "s1", "s2", 150); !errors.Is(err, impl.ErrInsufficientThreat) {
		t.Fatalf("Transfer above the source threat = %v, want ErrInsufficientThreat", err)
	}
	if _, err := table.Engage("c"); !errors.Is(err, impl.ErrEncounterLimit) {
		t.Fatalf("Engage past the encounter cap = %v, want ErrEncounterLimit", err)
	}
	if total, ok := table.Total("a"); !ok || total != 200 {
		t.Fatalf("Total(a) = %d/%v, want the rejected writes to leave 200", total, ok)
	}
	if got := table.Stats().Rejects; got != 5 {
		t.Fatalf("Stats().Rejects = %d, want 5", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectTransferTicketMisuse(t *testing.T) {
	table := newThreatTable(t)
	engageEncounter(t, table, "boss")
	addThreat(t, table, "boss", "tank", 100)
	ticket, err := table.BeginTransfer("boss", "tank", "dps", 50)
	if err != nil {
		t.Fatalf("BeginTransfer: %v", err)
	}
	if _, err := table.BeginTransfer("boss", "tank", "dps", 10); !errors.Is(err, impl.ErrPending) {
		t.Fatalf("second BeginTransfer = %v, want ErrPending", err)
	}
	if _, err := table.CommitTransfer(impl.Ticket{}); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("CommitTransfer of a zero ticket = %v, want ErrTicket", err)
	}
	if err := table.AbortTransfer(ticket); err != nil {
		t.Fatalf("AbortTransfer: %v", err)
	}
	if _, err := table.CommitTransfer(ticket); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("CommitTransfer after the abort = %v, want ErrTicket", err)
	}
	opened, err := table.BeginTransfer("boss", "tank", "dps", 50)
	if err != nil {
		t.Fatalf("BeginTransfer(opened): %v", err)
	}
	if got := commitTransfer(t, table, opened); got.Revision != 3 {
		t.Fatalf("CommitTransfer = %+v, want revision 3", got)
	}
	if _, err := table.CommitTransfer(opened); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("repeated CommitTransfer = %v, want ErrTicket", err)
	}
	if err := table.AbortTransfer(opened); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("AbortTransfer after the commit = %v, want ErrTicket", err)
	}
	stats := table.Stats()
	if stats.Transfers != 1 || stats.Rejects != 5 || stats.Total != 100 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one transfer and five rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTargetAndTransferScanBudget(t *testing.T) {
	table := newThreatTable(t)
	engageEncounter(t, table, "a")
	engageEncounter(t, table, "b")
	addThreat(t, table, "a", "s1", 100)
	addThreat(t, table, "a", "s2", 100)
	addThreat(t, table, "b", "s1", 100)
	addThreat(t, table, "b", "s2", 100)
	transferThreat(t, table, "a", "s1", "s2", 10)
	transferThreat(t, table, "b", "s1", "s2", 10)
	for _, encounter := range []string{"a", "b"} {
		target, ok := table.TopTarget(encounter)
		if !ok {
			t.Fatalf("TopTarget(%s) found no source", encounter)
		}
		checkScanned(t, target.Comparisons, testThreatConfig().MaxScan)
		if target.Source != "s2" || target.Threat != 110 {
			t.Fatalf("TopTarget(%s) = %+v, want the transferred source", encounter, target)
		}
	}
	stats := table.Stats()
	if stats.Comparisons < 1 || stats.Comparisons > int64(10*testThreatConfig().MaxScan) {
		t.Fatalf("Stats().Comparisons = %d, want the operations inside the scan budget", stats.Comparisons)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestThreatLedgerReconciles(t *testing.T) {
	table := newThreatTable(t)
	engageEncounter(t, table, "a")
	addThreat(t, table, "a", "s1", 300)
	addThreat(t, table, "a", "s2", 200)
	addThreat(t, table, "a", "s3", 100)
	transferThreat(t, table, "a", "s1", "s2", 120)
	transferThreat(t, table, "a", "s3", "s1", 100)
	if _, err := table.Transfer("a", "s1", "s2", 1000); !errors.Is(err, impl.ErrInsufficientThreat) {
		t.Fatalf("Transfer above the source threat = %v, want ErrInsufficientThreat", err)
	}
	var sum int64
	for _, entry := range table.Threats("a") {
		sum += entry.Threat
	}
	total, ok := table.Total("a")
	if !ok || sum != total {
		t.Fatalf("sum of sources = %d and Total = %d/%v, want them equal", sum, total, ok)
	}
	if total != 600 {
		t.Fatalf("Total(a) = %d, want 600", total)
	}
	if got := table.SourceCount("a"); got != 2 {
		t.Fatalf("SourceCount(a) = %d, want 2", got)
	}
	stats := table.Stats()
	if stats.Adds != 3 || stats.Transfers != 2 || stats.ThreatAdded != 600 || stats.ThreatMoved != 220 || stats.Rejects != 1 {
		t.Fatalf("Stats() = %+v, want the ledger counters", stats)
	}
	if got := table.Summary(); got != (impl.Summary{Encounters: 1, Sources: 2, Total: 600, Wiped: 0, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one encounter over two sources", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsThreat(t *testing.T) {
	source := newThreatTable(t)
	engageEncounter(t, source, "boss-1")
	addThreat(t, source, "boss-1", "tank", 400)
	transferThreat(t, source, "boss-1", "tank", "dps", 150)
	engageEncounter(t, source, "boss-2")
	addThreat(t, source, "boss-2", "healer", 300)
	wipeEncounter(t, source, "boss-2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewThreatTable(impl.Config{
		MaxEncounters: 8,
		MaxSources:    8,
		MaxThreat:     5000,
		MaxScan:       32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testThreatConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.EncounterCount(); got != 2 {
		t.Fatalf("EncounterCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Encounter("boss-1"); !ok || view.Sources != 2 || view.Total != 400 || view.Wiped {
		t.Fatalf("Encounter(boss-1) after restore = %+v/%v, want two live sources", view, ok)
	}
	if view, ok := fresh.Encounter("boss-2"); !ok || !view.Wiped || view.Sources != 0 || view.Total != 0 {
		t.Fatalf("Encounter(boss-2) after restore = %+v/%v, want it wiped", view, ok)
	}
	wantThreats(t, "Threats(boss-1) after restore", fresh.Threats("boss-1"), []impl.ThreatView{
		{Encounter: "boss-1", Source: "tank", Threat: 250},
		{Encounter: "boss-1", Source: "dps", Threat: 150},
	})
	if total, ok := fresh.Total("boss-1"); !ok || total != 400 {
		t.Fatalf("Total(boss-1) after restore = %d/%v, want 400", total, ok)
	}
	stats := fresh.Stats()
	if stats.Engages != 2 || stats.Adds != 2 || stats.Transfers != 1 || stats.Wipes != 1 || stats.Restores != 1 || stats.Sources != 2 || stats.Total != 400 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := addThreat(t, fresh, "boss-1", "dps", 50); got.Total != 450 || got.Revision != 7 {
		t.Fatalf("AddThreat after restore = %+v, want the ledger to keep working", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	source := newThreatTable(t)
	engageEncounter(t, source, "e")
	addThreat(t, source, "e", "s", 100)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newThreatTable(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-threat-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if total, ok := fresh.Total("e"); !ok || total != 100 {
			t.Fatalf("Total(e) after rejected payload %d = %d/%v, want 100", i, total, ok)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := addThreat(t, fresh, "e", "s2", 50); got.Total != 150 || got.Revision != 3 {
		t.Fatalf("AddThreat after rejected payloads = %+v, want 150 at revision 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAddsOnDistinctEncounters(t *testing.T) {
	cfg := impl.Config{MaxEncounters: 8, MaxSources: 8, MaxThreat: 100000, MaxScan: 64}
	table := impl.NewThreatTable(cfg)
	names := []string{"e0", "e1", "e2", "e3", "e4", "e5"}
	for _, name := range names {
		engageEncounter(t, table, name)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(names))
	for index, name := range names {
		wg.Add(1)
		go func(index int, name string) {
			defer wg.Done()
			source := "s" + name[1:]
			if _, err := table.AddThreat(name, source, int64(index+1)*100); err != nil {
				failures <- err
			}
		}(index, name)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("AddThreat: %v", err)
	}
	if got := table.SourceCount("e0"); got != 1 {
		t.Fatalf("SourceCount(e0) = %d, want 1", got)
	}
	stats := table.Stats()
	if stats.Adds != int64(len(names)) || stats.Rejects != 0 || stats.Sources != len(names) || stats.Total != 2100 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want one addition per encounter", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

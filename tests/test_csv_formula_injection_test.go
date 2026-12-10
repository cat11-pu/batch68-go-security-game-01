package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-csv-formula-injection"
)

func testExporterConfig() impl.Config {
	return impl.Config{
		MaxReports:     3,
		MaxExportCells: 8,
		MaxColumns:     3,
		MaxCellBytes:   16,
		MaxPlans:       2,
	}
}

func newExporter(t *testing.T) *impl.FormulaSafeExporter {
	t.Helper()
	return impl.NewFormulaSafeExporter(testExporterConfig())
}

func openReport(t *testing.T, exporter *impl.FormulaSafeExporter, report string, columns []string) impl.ReportView {
	t.Helper()
	view, err := exporter.OpenReport(report, columns)
	if err != nil {
		t.Fatalf("OpenReport(%s): %v", report, err)
	}
	return view
}

func prepare(t *testing.T, exporter *impl.FormulaSafeExporter, report string, rows [][]string) impl.PlanView {
	t.Helper()
	view, err := exporter.PrepareExport(report, rows)
	if err != nil {
		t.Fatalf("PrepareExport(%s): %v", report, err)
	}
	return view
}

func commit(t *testing.T, exporter *impl.FormulaSafeExporter, ticket string) impl.ExportView {
	t.Helper()
	view, err := exporter.CommitExport(ticket)
	if err != nil {
		t.Fatalf("CommitExport(%s): %v", ticket, err)
	}
	return view
}

func wantReports(t *testing.T, what string, got, want []string) {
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

func TestNewExporterReportsEmptyState(t *testing.T) {
	exporter := impl.NewFormulaSafeExporter(testExporterConfig())
	if got := exporter.Config(); got != testExporterConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testExporterConfig())
	}
	if got := exporter.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	wantReports(t, "Reports()", exporter.Reports(), nil)
	if got := exporter.ReportCount(); got != 0 {
		t.Fatalf("ReportCount() = %d, want 0", got)
	}
	if view, ok := exporter.Report("r1"); ok || view.Report != "" {
		t.Fatalf("Report(r1) = %+v/%v, want an unknown report", view, ok)
	}
	if got := exporter.Columns("r1"); len(got) != 0 {
		t.Fatalf("Columns(r1) = %v, want none", got)
	}
	if view, ok := exporter.Policy("r1"); ok || view.Report != "" {
		t.Fatalf("Policy(r1) = %+v/%v, want no policy", view, ok)
	}
	if got := exporter.PolicyVersion("r1"); got != 0 {
		t.Fatalf("PolicyVersion(r1) = %d, want 0", got)
	}
	if got := exporter.Cells("r1"); len(got) != 0 {
		t.Fatalf("Cells(r1) = %v, want none", got)
	}
	if view, ok := exporter.Cell("r1", 0, 0); ok || view.Report != "" {
		t.Fatalf("Cell(r1, 0, 0) = %+v/%v, want no cell", view, ok)
	}
	if got := exporter.CellCount("r1"); got != 0 {
		t.Fatalf("CellCount(r1) = %d, want 0", got)
	}
	if got := exporter.Plans(); len(got) != 0 {
		t.Fatalf("Plans() = %v, want none", got)
	}
	if got := exporter.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if view, ok := exporter.Plan("t1"); ok || view.Ticket != "" {
		t.Fatalf("Plan(t1) = %+v/%v, want no plan", view, ok)
	}
	if got := exporter.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := exporter.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := exporter.LastPrepare(); got != (impl.PlanView{}) {
		t.Fatalf("LastPrepare() = %+v, want zero", got)
	}
	if got := exporter.LastCommit(); got != (impl.ExportView{}) {
		t.Fatalf("LastCommit() = %+v, want zero", got)
	}
	if got := exporter.LastAbort(); got != "" {
		t.Fatalf("LastAbort() = %q, want empty", got)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate() on an empty exporter: %v", err)
	}
}

func TestConfigureAcceptsShrink(t *testing.T) {
	exporter := newExporter(t)
	openReport(t, exporter, "r1", []string{"a", "b"})
	plan := prepare(t, exporter, "r1", [][]string{{"x", "=1"}})
	commit(t, exporter, plan.Ticket)
	shrink := impl.Config{
		MaxReports:     1,
		MaxExportCells: 2,
		MaxColumns:     1,
		MaxCellBytes:   4,
		MaxPlans:       1,
	}
	if err := exporter.Configure(shrink); err != nil {
		t.Fatalf("Configure(%+v) above the live state: %v", shrink, err)
	}
	if got := exporter.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := exporter.ReportCount(); got != 1 {
		t.Fatalf("ReportCount() after the shrink = %d, want the report kept", got)
	}
	if got := exporter.CellCount("r1"); got != 2 {
		t.Fatalf("CellCount(r1) after the shrink = %d, want the cells kept", got)
	}
	if _, err := exporter.PrepareExport("r1", [][]string{{"a", "b", "c"}}); !errors.Is(err, impl.ErrCellLimit) {
		t.Fatalf("PrepareExport above the shrunk cell bound = %v, want ErrCellLimit", err)
	}
	if _, err := exporter.OpenReport("r2", []string{"a"}); !errors.Is(err, impl.ErrReportLimit) {
		t.Fatalf("OpenReport above the shrunk report bound = %v, want ErrReportLimit", err)
	}
	if got := exporter.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	stats := exporter.Stats()
	if stats.Opened != 1 || stats.Prepared != 1 || stats.Committed != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one export and two rejections", stats)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	exporter := newExporter(t)
	if err := exporter.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	for index := 0; index < 5; index++ {
		cfg := testExporterConfig()
		switch index {
		case 0:
			cfg.MaxReports = -1
		case 1:
			cfg.MaxExportCells = 0
		case 2:
			cfg.MaxColumns = -1
		case 3:
			cfg.MaxCellBytes = 0
		case 4:
			cfg.MaxPlans = -1
		}
		if err := exporter.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(broken %d) = %v, want ErrConfig", index, err)
		}
	}
	if got := exporter.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := exporter.Config(); got != testExporterConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenReportAndColumns(t *testing.T) {
	exporter := newExporter(t)
	opened := openReport(t, exporter, "r1", []string{"name", "city"})
	if opened != (impl.ReportView{
		Report: "r1", Columns: 2, PolicyVersion: 1, Mode: impl.EscapePrefix, Revision: 1,
	}) {
		t.Fatalf("OpenReport(r1) = %+v, want the default prefix policy", opened)
	}
	if got := exporter.Columns("r1"); !slices.Equal(got, []string{"name", "city"}) {
		t.Fatalf("Columns(r1) = %v, want the declared columns", got)
	}
	if _, err := exporter.OpenReport("r1", []string{"a"}); !errors.Is(err, impl.ErrDuplicateReport) {
		t.Fatalf("repeated OpenReport = %v, want ErrDuplicateReport", err)
	}
	openReport(t, exporter, "r2", []string{"a"})
	policy, err := exporter.UpdateExportPolicy("r1", impl.EscapeQuote)
	if err != nil {
		t.Fatalf("UpdateExportPolicy(r1, quote): %v", err)
	}
	if policy != (impl.PolicyView{Report: "r1", Version: 2, Mode: impl.EscapeQuote, Revision: 3}) {
		t.Fatalf("UpdateExportPolicy(r1, quote) = %+v, want the second version", policy)
	}
	if got := exporter.PolicyVersion("r1"); got != 2 {
		t.Fatalf("PolicyVersion(r1) = %d, want 2", got)
	}
	columns, err := exporter.SetColumns("r1", []string{"name"})
	if err != nil {
		t.Fatalf("SetColumns(r1): %v", err)
	}
	if columns != (impl.ReportView{
		Report: "r1", Columns: 1, PolicyVersion: 2, Mode: impl.EscapeQuote, Revision: 4,
	}) {
		t.Fatalf("SetColumns(r1) = %+v, want one column at the second policy", columns)
	}
	if got := exporter.Columns("r1"); !slices.Equal(got, []string{"name"}) {
		t.Fatalf("Columns(r1) after the change = %v, want one column", got)
	}
	if got, ok := exporter.Policy("r1"); !ok || got != policy {
		t.Fatalf("Policy(r1) = %+v/%v, want %+v", got, ok, policy)
	}
	if got := exporter.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPrepareAndCommitSanitize(t *testing.T) {
	exporter := newExporter(t)
	openReport(t, exporter, "r1", []string{"name", "note"})
	plan := prepare(t, exporter, "r1", [][]string{
		{"alice", "=SUM(A1)"},
		{"bob", "hello"},
	})
	if plan != (impl.PlanView{
		Ticket: plan.Ticket, Report: "r1", Rows: 2, Columns: 2, Cells: 4, Escaped: 1,
		PolicyVersion: 1, Revision: 2,
	}) {
		t.Fatalf("PrepareExport(r1) = %+v, want four cells with one formula", plan)
	}
	if got, ok := exporter.Plan(plan.Ticket); !ok || got != plan {
		t.Fatalf("Plan(ticket) = %+v/%v, want %+v", got, ok, plan)
	}
	if got := exporter.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	exported := commit(t, exporter, plan.Ticket)
	if exported != (impl.ExportView{
		Report: "r1", Rows: 2, Columns: 2, Cells: 4, Escaped: 1, PolicyVersion: 1, Revision: 3,
	}) {
		t.Fatalf("CommitExport = %+v, want the four sanitized cells", exported)
	}
	cells := exporter.Cells("r1")
	want := []impl.CellView{
		{Report: "r1", Row: 0, Column: 0, Value: "alice", Revision: 3},
		{Report: "r1", Row: 0, Column: 1, Value: "'=SUM(A1)", Escaped: true, Formula: true, Revision: 3},
		{Report: "r1", Row: 1, Column: 0, Value: "bob", Revision: 3},
		{Report: "r1", Row: 1, Column: 1, Value: "hello", Revision: 3},
	}
	if !slices.Equal(cells, want) {
		t.Fatalf("Cells(r1) = %+v, want %+v", cells, want)
	}
	if got, ok := exporter.Cell("r1", 0, 1); !ok || got != want[1] {
		t.Fatalf("Cell(r1, 0, 1) = %+v/%v, want the escaped formula", got, ok)
	}
	if view, ok := exporter.Cell("r1", 5, 0); ok || view.Report != "" {
		t.Fatalf("Cell(r1, 5, 0) = %+v/%v, want no cell", view, ok)
	}
	if got := exporter.CellCount("r1"); got != 4 {
		t.Fatalf("CellCount(r1) = %d, want 4", got)
	}
	if view, ok := exporter.Report("r1"); !ok || view != (impl.ReportView{
		Report: "r1", Columns: 2, PolicyVersion: 1, Mode: impl.EscapePrefix, Cells: 4, Revision: 3,
	}) {
		t.Fatalf("Report(r1) = %+v/%v, want four committed cells", view, ok)
	}
	if got := exporter.Summary(); got != (impl.Summary{Reports: 1, Cells: 4, Plans: 0, Escaped: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want four cells with one escaped", got)
	}
	stats := exporter.Stats()
	if stats.Prepared != 1 || stats.Committed != 1 || stats.Reports != 1 || stats.Cells != 4 || stats.Escaped != 1 {
		t.Fatalf("Stats() = %+v, want one committed export", stats)
	}
	if got := exporter.LastPrepare(); got != plan {
		t.Fatalf("LastPrepare() = %+v, want %+v", got, plan)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpdatePolicyAppliesToLaterExports(t *testing.T) {
	exporter := newExporter(t)
	openReport(t, exporter, "r1", []string{"note"})
	if _, err := exporter.UpdateExportPolicy("r1", impl.EscapeQuote); err != nil {
		t.Fatalf("UpdateExportPolicy(r1, quote): %v", err)
	}
	quoted := prepare(t, exporter, "r1", [][]string{{"=1+1"}})
	if quoted.Escaped != 1 || quoted.PolicyVersion != 2 {
		t.Fatalf("PrepareExport under the quote policy = %+v, want one escaped cell", quoted)
	}
	commit(t, exporter, quoted.Ticket)
	if view, ok := exporter.Cell("r1", 0, 0); !ok || view.Value != "\"=1+1\"" {
		t.Fatalf("Cell(r1, 0, 0) = %+v/%v, want the quoted formula", view, ok)
	}
	if _, err := exporter.UpdateExportPolicy("r1", impl.EscapeReject); err != nil {
		t.Fatalf("UpdateExportPolicy(r1, reject): %v", err)
	}
	plain := prepare(t, exporter, "r1", [][]string{{"plain"}})
	commit(t, exporter, plain.Ticket)
	if view, ok := exporter.Cell("r1", 0, 0); !ok || view.Value != "plain" {
		t.Fatalf("Cell(r1, 0, 0) = %+v/%v, want the plain value", view, ok)
	}
	if _, err := exporter.PrepareExport("r1", [][]string{{"=x"}}); !errors.Is(err, impl.ErrFormulaCell) {
		t.Fatalf("PrepareExport with a formula under the reject policy = %v, want ErrFormulaCell", err)
	}
	if got := exporter.CellCount("r1"); got != 1 {
		t.Fatalf("CellCount(r1) = %d, want the last export only", got)
	}
	if got := exporter.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortExportDiscardsPlan(t *testing.T) {
	exporter := newExporter(t)
	openReport(t, exporter, "r1", []string{"a"})
	plan := prepare(t, exporter, "r1", [][]string{{"x"}})
	if err := exporter.AbortExport(plan.Ticket); err != nil {
		t.Fatalf("AbortExport: %v", err)
	}
	if got := exporter.LastAbort(); got != plan.Ticket {
		t.Fatalf("LastAbort() = %q, want %q", got, plan.Ticket)
	}
	if _, err := exporter.CommitExport(plan.Ticket); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitExport after the abort = %v, want ErrUnknownPlan", err)
	}
	if got := exporter.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := exporter.CellCount("r1"); got != 0 {
		t.Fatalf("CellCount(r1) = %d, want the aborted plan to leave no cells", got)
	}
	second := prepare(t, exporter, "r1", [][]string{{"y"}})
	commit(t, exporter, second.Ticket)
	if view, ok := exporter.Cell("r1", 0, 0); !ok || view.Value != "y" {
		t.Fatalf("Cell(r1, 0, 0) = %+v/%v, want the committed value", view, ok)
	}
	if got := exporter.Stats().Aborted; got != 1 {
		t.Fatalf("Stats().Aborted = %d, want 1", got)
	}
	if got := exporter.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedReports(t *testing.T) {
	exporter := newExporter(t)
	if _, err := exporter.OpenReport("", []string{"a"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenReport with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := exporter.OpenReport("r1", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenReport without columns = %v, want ErrArgument", err)
	}
	if _, err := exporter.OpenReport("r1", []string{"a", "a"}); !errors.Is(err, impl.ErrDuplicateColumn) {
		t.Fatalf("OpenReport with a repeated column = %v, want ErrDuplicateColumn", err)
	}
	if _, err := exporter.OpenReport("r1", []string{"a", "b", "c", "d"}); !errors.Is(err, impl.ErrColumnLimit) {
		t.Fatalf("OpenReport past the column bound = %v, want ErrColumnLimit", err)
	}
	if _, err := exporter.OpenReport("r1", []string{"a", ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenReport with an empty column = %v, want ErrArgument", err)
	}
	openReport(t, exporter, "r1", []string{"a"})
	openReport(t, exporter, "r2", []string{"a"})
	openReport(t, exporter, "r3", []string{"a"})
	if _, err := exporter.OpenReport("r4", []string{"a"}); !errors.Is(err, impl.ErrReportLimit) {
		t.Fatalf("OpenReport past the report table = %v, want ErrReportLimit", err)
	}
	if got := exporter.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := exporter.ReportCount(); got != 3 {
		t.Fatalf("ReportCount() = %d, want 3", got)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPolicies(t *testing.T) {
	exporter := newExporter(t)
	if _, err := exporter.UpdateExportPolicy("ghost", impl.EscapeQuote); !errors.Is(err, impl.ErrUnknownReport) {
		t.Fatalf("UpdateExportPolicy for an unknown report = %v, want ErrUnknownReport", err)
	}
	openReport(t, exporter, "r1", []string{"a"})
	if _, err := exporter.UpdateExportPolicy("r1", "bogus"); !errors.Is(err, impl.ErrUnknownMode) {
		t.Fatalf("UpdateExportPolicy with an unknown mode = %v, want ErrUnknownMode", err)
	}
	if _, err := exporter.UpdateExportPolicy("r1", impl.EscapePrefix); err != nil {
		t.Fatalf("UpdateExportPolicy(r1, prefix): %v", err)
	}
	openReport(t, exporter, "r2", []string{"b"})
	if _, err := exporter.UpdateExportPolicy("r2", impl.EscapeQuote); err != nil {
		t.Fatalf("UpdateExportPolicy(r2, quote): %v", err)
	}
	if got := exporter.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := exporter.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPlans(t *testing.T) {
	exporter := newExporter(t)
	if _, err := exporter.PrepareExport("ghost", [][]string{{"a"}}); !errors.Is(err, impl.ErrUnknownReport) {
		t.Fatalf("PrepareExport for an unknown report = %v, want ErrUnknownReport", err)
	}
	openReport(t, exporter, "r1", []string{"a", "b"})
	if _, err := exporter.PrepareExport("r1", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PrepareExport without rows = %v, want ErrArgument", err)
	}
	if _, err := exporter.PrepareExport("r1", [][]string{{"x"}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PrepareExport with a short row = %v, want ErrArgument", err)
	}
	if _, err := exporter.PrepareExport("r1", [][]string{{"a", "b"}, {"a", "b"}, {"a", "b"}, {"a", "b"}, {"a", "b"}}); !errors.Is(err, impl.ErrCellLimit) {
		t.Fatalf("PrepareExport past the cell bound = %v, want ErrCellLimit", err)
	}
	if _, err := exporter.PrepareExport("r1", [][]string{{"0123456789abcdefg", "b"}}); !errors.Is(err, impl.ErrCellBytes) {
		t.Fatalf("PrepareExport with a long cell = %v, want ErrCellBytes", err)
	}
	first := prepare(t, exporter, "r1", [][]string{{"a", "b"}})
	prepare(t, exporter, "r1", [][]string{{"c", "d"}})
	if _, err := exporter.PrepareExport("r1", [][]string{{"e", "f"}}); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("PrepareExport past the plan table = %v, want ErrPlanLimit", err)
	}
	if _, err := exporter.CommitExport("ghost"); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitExport for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	commit(t, exporter, first.Ticket)
	if _, err := exporter.CommitExport(first.Ticket); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("repeated CommitExport = %v, want ErrUnknownPlan", err)
	}
	if got := exporter.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCellAndColumnBudgets(t *testing.T) {
	cfg := testExporterConfig()
	cfg.MaxColumns = 2
	cfg.MaxExportCells = 4
	exporter := impl.NewFormulaSafeExporter(cfg)
	openReport(t, exporter, "r1", []string{"a", "b"})
	plan := prepare(t, exporter, "r1", [][]string{{"x", "y"}, {"z", "w"}})
	if plan.Cells != 4 {
		t.Fatalf("PrepareExport = %+v, want four cells", plan)
	}
	commit(t, exporter, plan.Ticket)
	if _, err := exporter.PrepareExport("r1", [][]string{{"a", "b"}, {"c", "d"}, {"e", "f"}}); !errors.Is(err, impl.ErrCellLimit) {
		t.Fatalf("PrepareExport past the cell bound = %v, want ErrCellLimit", err)
	}
	if _, err := exporter.SetColumns("r1", []string{"a", "b", "c"}); !errors.Is(err, impl.ErrColumnLimit) {
		t.Fatalf("SetColumns past the column bound = %v, want ErrColumnLimit", err)
	}
	if _, err := exporter.SetColumns("r1", []string{"a", "b"}); !errors.Is(err, impl.ErrReportBusy) {
		t.Fatalf("SetColumns on a report with cells = %v, want ErrReportBusy", err)
	}
	if got := exporter.CellCount("r1"); got != 4 {
		t.Fatalf("CellCount(r1) = %d, want 4", got)
	}
	if got := exporter.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlanBudget(t *testing.T) {
	cfg := testExporterConfig()
	cfg.MaxPlans = 2
	exporter := impl.NewFormulaSafeExporter(cfg)
	openReport(t, exporter, "r1", []string{"a"})
	first := prepare(t, exporter, "r1", [][]string{{"x"}})
	prepare(t, exporter, "r1", [][]string{{"y"}})
	if _, err := exporter.PrepareExport("r1", [][]string{{"z"}}); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("PrepareExport past the plan table = %v, want ErrPlanLimit", err)
	}
	if err := exporter.AbortExport(first.Ticket); err != nil {
		t.Fatalf("AbortExport: %v", err)
	}
	if got := exporter.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() after the abort = %d, want 1", got)
	}
	prepare(t, exporter, "r1", [][]string{{"w"}})
	if got := exporter.Plans(); len(got) != 2 {
		t.Fatalf("Plans() = %v, want two tickets", got)
	}
	if got := exporter.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsCells(t *testing.T) {
	source := newExporter(t)
	openReport(t, source, "r1", []string{"a", "b"})
	plan := prepare(t, source, "r1", [][]string{{"x", "=1"}})
	commit(t, source, plan.Ticket)
	if _, err := source.UpdateExportPolicy("r1", impl.EscapeQuote); err != nil {
		t.Fatalf("UpdateExportPolicy(r1, quote): %v", err)
	}
	pending := prepare(t, source, "r1", [][]string{{"y", "z"}})
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewFormulaSafeExporter(impl.Config{
		MaxReports:     16,
		MaxExportCells: 64,
		MaxColumns:     8,
		MaxCellBytes:   128,
		MaxPlans:       8,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testExporterConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	wantReports(t, "Reports() after restore", fresh.Reports(), []string{"r1"})
	if view, ok := fresh.Report("r1"); !ok || view != (impl.ReportView{
		Report: "r1", Columns: 2, PolicyVersion: 2, Mode: impl.EscapeQuote, Cells: 2, Plans: 1, Revision: 4,
	}) {
		t.Fatalf("Report(r1) after restore = %+v/%v, want the committed cells and the pending plan", view, ok)
	}
	if view, ok := fresh.Cell("r1", 0, 1); !ok || view.Value != "'=1" || !view.Formula || !view.Escaped {
		t.Fatalf("Cell(r1, 0, 1) after restore = %+v/%v, want the prefix-escaped formula", view, ok)
	}
	if view, ok := fresh.Policy("r1"); !ok || view.Version != 2 || view.Mode != impl.EscapeQuote {
		t.Fatalf("Policy(r1) after restore = %+v/%v, want the second policy", view, ok)
	}
	if view, ok := fresh.Plan(pending.Ticket); !ok || view.PolicyVersion != 2 || view.Cells != 2 {
		t.Fatalf("Plan(%s) after restore = %+v/%v, want the prepared plan", pending.Ticket, view, ok)
	}
	exported := commit(t, fresh, pending.Ticket)
	if exported.Cells != 2 || exported.PolicyVersion != 2 || exported.Revision != 7 {
		t.Fatalf("CommitExport after restore = %+v, want the restored plan written", exported)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	for index, payload := range [][]byte{nil, []byte("not-an-exporter-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrSnapshot", index, err)
		}
		if view, ok := fresh.Report("r1"); !ok || view.Cells != 2 {
			t.Fatalf("Report(r1) after rejected payload %d = %+v/%v, want it unchanged", index, view, ok)
		}
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 7", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoredExporterContinuesExport(t *testing.T) {
	source := newExporter(t)
	openReport(t, source, "r1", []string{"a"})
	plan := prepare(t, source, "r1", [][]string{{"=x"}})
	commit(t, source, plan.Ticket)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newExporter(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, err := fresh.UpdateExportPolicy("r1", impl.EscapeQuote); err != nil {
		t.Fatalf("UpdateExportPolicy(r1, quote): %v", err)
	}
	next := prepare(t, fresh, "r1", [][]string{{"=y"}})
	commit(t, fresh, next.Ticket)
	if view, ok := fresh.Cell("r1", 0, 0); !ok || view.Value != "\"=y\"" {
		t.Fatalf("Cell(r1, 0, 0) = %+v/%v, want the quoted formula", view, ok)
	}
	if got := fresh.CellCount("r1"); got != 1 {
		t.Fatalf("CellCount(r1) = %d, want the last export only", got)
	}
	dropped, err := fresh.DropCells("r1")
	if err != nil {
		t.Fatalf("DropCells(r1): %v", err)
	}
	if dropped != (impl.DropReport{Report: "r1", Cells: 1, Revision: 8}) {
		t.Fatalf("DropCells(r1) = %+v, want one cell dropped", dropped)
	}
	if got := fresh.CellCount("r1"); got != 0 {
		t.Fatalf("CellCount(r1) after the drop = %d, want 0", got)
	}
	stats := fresh.Stats()
	if stats.Opened != 1 || stats.Prepared != 2 || stats.Committed != 2 || stats.Updated != 1 || stats.Dropped != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() = %+v, want the restored counters plus the new export", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelExportsOnDistinctReports(t *testing.T) {
	exporter := newExporter(t)
	names := []string{"r0", "r1", "r2"}
	var wg sync.WaitGroup
	failures := make(chan error, len(names))
	for _, name := range names {
		wg.Add(1)
		go func(report string) {
			defer wg.Done()
			if _, err := exporter.OpenReport(report, []string{"value"}); err != nil {
				failures <- err
				return
			}
			plan, err := exporter.PrepareExport(report, [][]string{{"=1"}})
			if err != nil {
				failures <- err
				return
			}
			if _, err := exporter.CommitExport(plan.Ticket); err != nil {
				failures <- err
			}
		}(name)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel export: %v", err)
	}
	for _, name := range names {
		if got := exporter.CellCount(name); got != 1 {
			t.Fatalf("CellCount(%s) = %d, want 1", name, got)
		}
		if view, ok := exporter.Cell(name, 0, 0); !ok || !view.Escaped || view.Value != "'=1" {
			t.Fatalf("Cell(%s, 0, 0) = %+v/%v, want the escaped formula", name, view, ok)
		}
	}
	if got := exporter.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	stats := exporter.Stats()
	if stats.Opened != 3 || stats.Prepared != 3 || stats.Committed != 3 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three parallel exports", stats)
	}
	if err := exporter.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

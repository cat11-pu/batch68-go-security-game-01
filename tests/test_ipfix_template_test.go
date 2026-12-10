package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-ipfix-template-integrity"
)

func testTemplateConfig() impl.Config {
	return impl.Config{
		MaxExporters: 4,
		MaxTemplates: 4,
		MaxFields:    4,
		MaxScan:      32,
	}
}

func newTemplateRegistry(t *testing.T) *impl.IPFIXTemplateRegistry {
	t.Helper()
	return impl.NewIPFIXTemplateRegistry(testTemplateConfig())
}

func mustAdmit(t *testing.T, registry *impl.IPFIXTemplateRegistry, exporter string) impl.ExporterView {
	t.Helper()
	view, err := registry.AdmitExporter(exporter)
	if err != nil {
		t.Fatalf("AdmitExporter(%s): %v", exporter, err)
	}
	return view
}

func mustTemplate(t *testing.T, registry *impl.IPFIXTemplateRegistry, exporter string, template uint32, fields []string, expected uint64) impl.TemplateView {
	t.Helper()
	view, err := registry.RegisterTemplate(exporter, template, fields, expected)
	if err != nil {
		t.Fatalf("RegisterTemplate(%s, %d, %v, %d): %v", exporter, template, fields, expected, err)
	}
	return view
}

func mustReceive(t *testing.T, registry *impl.IPFIXTemplateRegistry, exporter string, template uint32, sequence uint32, values []string) impl.DataReceipt {
	t.Helper()
	receipt, err := registry.ReceiveData(exporter, template, sequence, values)
	if err != nil {
		t.Fatalf("ReceiveData(%s, %d, %d, %v): %v", exporter, template, sequence, values, err)
	}
	checkScan(t, receipt.Scanned, registry.Config().MaxScan)
	return receipt
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewRegistryReportsEmptyShape(t *testing.T) {
	registry := impl.NewIPFIXTemplateRegistry(testTemplateConfig())
	if got := registry.Config(); got != testTemplateConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTemplateConfig())
	}
	if got := registry.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := registry.ExporterCount(); got != 0 {
		t.Fatalf("ExporterCount() = %d, want 0", got)
	}
	if got := registry.Exporters(); len(got) != 0 {
		t.Fatalf("Exporters() = %v, want none", got)
	}
	if view, ok := registry.Exporter("e1"); ok || view.Exporter != "" {
		t.Fatalf("Exporter(e1) = %+v/%v, want none", view, ok)
	}
	if view, ok := registry.Template("e1", 256); ok || view.Exporter != "" {
		t.Fatalf("Template(e1, 256) = %+v/%v, want none", view, ok)
	}
	if got := registry.Templates("e1"); len(got) != 0 {
		t.Fatalf("Templates(e1) = %v, want none", got)
	}
	if got := registry.TemplateCount("e1"); got != 0 {
		t.Fatalf("TemplateCount(e1) = %d, want 0", got)
	}
	if got := registry.FieldNames("e1", 256); len(got) != 0 {
		t.Fatalf("FieldNames(e1, 256) = %v, want none", got)
	}
	if _, ok := registry.LastSequence("e1"); ok {
		t.Fatalf("LastSequence(e1) = true, want none")
	}
	if got := registry.TemplateCacheCount(); got != 0 {
		t.Fatalf("TemplateCacheCount() = %d, want 0", got)
	}
	if got := registry.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := registry.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := registry.LastData(); got.Exporter != "" || len(got.Fields) != 0 || len(got.Values) != 0 {
		t.Fatalf("LastData() = %+v, want zero", got)
	}
	if got := registry.LastWithdraw(); got != (impl.WithdrawReport{}) {
		t.Fatalf("LastWithdraw() = %+v, want zero", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate() on an empty registry: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	registry := newTemplateRegistry(t)
	mustAdmit(t, registry, "e1")
	mustAdmit(t, registry, "e2")
	tight := testTemplateConfig()
	tight.MaxExporters = 1
	if err := registry.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the current exporter count = %v, want ErrConfig", err)
	}
	if err := registry.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testTemplateConfig()
	negative.MaxFields = -1
	if err := registry.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative field bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxExporters: 6,
		MaxTemplates: 10,
		MaxFields:    8,
		MaxScan:      40,
	}
	if err := registry.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := registry.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustAdmit(t, registry, "e3")
	if view != (impl.ExporterView{Exporter: "e3"}) {
		t.Fatalf("AdmitExporter(e3) = %+v, want a fresh exporter", view)
	}
	stats := registry.Stats()
	if stats.Admitted != 3 || stats.Rejected != 3 || stats.Exporters != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three exporters and three rejections", stats)
	}
	if got := registry.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdmitExporterAndRegisterTemplate(t *testing.T) {
	registry := newTemplateRegistry(t)
	view := mustAdmit(t, registry, "e1")
	if view != (impl.ExporterView{Exporter: "e1"}) {
		t.Fatalf("AdmitExporter(e1) = %+v, want session zero without templates", view)
	}
	first := mustTemplate(t, registry, "e1", 256, []string{"srcIP", "dstIP"}, 0)
	if first.Exporter != "e1" || first.Template != 256 || first.Revision != 0 ||
		first.Session != 0 || first.Records != 0 || !slices.Equal(first.Fields, []string{"srcIP", "dstIP"}) {
		t.Fatalf("RegisterTemplate(256) = %+v, want revision zero", first)
	}
	second := mustTemplate(t, registry, "e1", 257, []string{"srcPort", "dstPort", "proto"}, 0)
	if second.Template != 257 || !slices.Equal(second.Fields, []string{"srcPort", "dstPort", "proto"}) {
		t.Fatalf("RegisterTemplate(257) = %+v, want the second template", second)
	}
	if got, ok := registry.Template("e1", 256); !ok || !slices.Equal(got.Fields, first.Fields) {
		t.Fatalf("Template(e1, 256) = %+v/%v, want the stored template", got, ok)
	}
	if got := registry.Templates("e1"); len(got) != 2 || got[0].Template != 256 || got[1].Template != 257 {
		t.Fatalf("Templates(e1) = %+v, want 256 then 257", got)
	}
	if got := registry.TemplateCount("e1"); got != 2 {
		t.Fatalf("TemplateCount(e1) = %d, want 2", got)
	}
	if got, ok := registry.Exporter("e1"); !ok || got != (impl.ExporterView{Exporter: "e1", Templates: 2}) {
		t.Fatalf("Exporter(e1) = %+v/%v, want two templates", got, ok)
	}
	if got := registry.Summary(); got != (impl.Summary{Exporters: 1, Templates: 2, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one exporter over two templates", got)
	}
	stats := registry.Stats()
	if stats.Admitted != 1 || stats.Registered != 2 || stats.Exporters != 1 || stats.Templates != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two registrations", stats)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReceiveDataDecodesThroughTemplate(t *testing.T) {
	registry := newTemplateRegistry(t)
	mustAdmit(t, registry, "e1")
	mustTemplate(t, registry, "e1", 256, []string{"srcIP", "dstIP"}, 0)
	first := mustReceive(t, registry, "e1", 256, 10, []string{"10.0.0.1", "10.0.0.2"})
	if first.Exporter != "e1" || first.Template != 256 || first.Sequence != 10 ||
		!slices.Equal(first.Fields, []string{"srcIP", "dstIP"}) ||
		!slices.Equal(first.Values, []string{"10.0.0.1", "10.0.0.2"}) ||
		first.Records != 1 || first.Cached || first.Ledger != 2 {
		t.Fatalf("ReceiveData(e1, 256, 10) = %+v, want a fresh decode", first)
	}
	second := mustReceive(t, registry, "e1", 256, 11, []string{"10.0.0.3", "10.0.0.4"})
	if !second.Cached || second.Records != 2 || !slices.Equal(second.Fields, []string{"srcIP", "dstIP"}) {
		t.Fatalf("ReceiveData(e1, 256, 11) = %+v, want the cached field spec", second)
	}
	if got := registry.FieldNames("e1", 256); !slices.Equal(got, []string{"srcIP", "dstIP"}) {
		t.Fatalf("FieldNames(e1, 256) = %v, want the registered fields", got)
	}
	if seq, ok := registry.LastSequence("e1"); !ok || seq != 11 {
		t.Fatalf("LastSequence(e1) = %d/%v, want 11", seq, ok)
	}
	if view, ok := registry.Template("e1", 256); !ok || view.Records != 2 {
		t.Fatalf("Template(e1, 256) = %+v/%v, want two records", view, ok)
	}
	if view, ok := registry.Exporter("e1"); !ok || view.Records != 2 || view.LastSequence != 11 {
		t.Fatalf("Exporter(e1) = %+v/%v, want two records at sequence 11", view, ok)
	}
	if got := registry.TemplateCacheCount(); got != 1 {
		t.Fatalf("TemplateCacheCount() = %d, want 1", got)
	}
	if got := registry.Summary(); got != (impl.Summary{Exporters: 1, Templates: 1, Records: 2, Cached: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two records over one cached spec", got)
	}
	if got := registry.LastData(); got.Sequence != second.Sequence || got.Records != second.Records ||
		!slices.Equal(got.Fields, second.Fields) || !slices.Equal(got.Values, second.Values) {
		t.Fatalf("LastData() = %+v, want %+v", got, second)
	}
	if got := registry.Stats().DataRecords; got != 2 {
		t.Fatalf("Stats().DataRecords = %d, want 2", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRedefineTemplateReplacesFields(t *testing.T) {
	registry := newTemplateRegistry(t)
	mustAdmit(t, registry, "e1")
	mustTemplate(t, registry, "e1", 256, []string{"srcIP", "dstIP"}, 0)
	view := mustTemplate(t, registry, "e1", 256, []string{"srcPort", "dstPort", "proto"}, 0)
	if view.Template != 256 || view.Revision != 1 || view.Session != 0 || view.Records != 0 ||
		!slices.Equal(view.Fields, []string{"srcPort", "dstPort", "proto"}) {
		t.Fatalf("redefined template = %+v, want revision one with the new fields", view)
	}
	if got := registry.TemplateCount("e1"); got != 1 {
		t.Fatalf("TemplateCount(e1) = %d, want the template replaced in place", got)
	}
	if got := registry.Templates("e1"); len(got) != 1 || got[0].Revision != view.Revision ||
		!slices.Equal(got[0].Fields, view.Fields) {
		t.Fatalf("Templates(e1) = %+v, want the redefined template", got)
	}
	if got := registry.FieldNames("e1", 256); !slices.Equal(got, []string{"srcPort", "dstPort", "proto"}) {
		t.Fatalf("FieldNames(e1, 256) = %v, want the new fields", got)
	}
	stats := registry.Stats()
	if stats.Registered != 1 || stats.Redefined != 1 {
		t.Fatalf("Stats() = %+v, want one registration and one redefinition", stats)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWithdrawTemplateRemovesEntry(t *testing.T) {
	registry := newTemplateRegistry(t)
	mustAdmit(t, registry, "e1")
	mustTemplate(t, registry, "e1", 256, []string{"srcIP"}, 0)
	mustTemplate(t, registry, "e1", 257, []string{"srcPort"}, 0)
	report, err := registry.WithdrawTemplate("e1", 256, 0)
	if err != nil {
		t.Fatalf("WithdrawTemplate(e1, 256, 0): %v", err)
	}
	checkScan(t, report.Scanned, registry.Config().MaxScan)
	if report.Exporter != "e1" || report.Template != 256 || !report.Removed ||
		report.Templates != 1 || report.Ledger != 4 {
		t.Fatalf("WithdrawTemplate(e1, 256, 0) = %+v, want one template left", report)
	}
	if view, ok := registry.Template("e1", 256); ok || view.Exporter != "" {
		t.Fatalf("Template(e1, 256) = %+v/%v, want it withdrawn", view, ok)
	}
	if got := registry.TemplateCount("e1"); got != 1 {
		t.Fatalf("TemplateCount(e1) = %d, want 1", got)
	}
	if got := registry.Templates("e1"); len(got) != 1 || got[0].Template != 257 {
		t.Fatalf("Templates(e1) = %+v, want only 257", got)
	}
	if got := registry.LastWithdraw(); got != report {
		t.Fatalf("LastWithdraw() = %+v, want %+v", got, report)
	}
	if _, err := registry.WithdrawTemplate("e1", 256, 0); !errors.Is(err, impl.ErrUnknownTemplate) {
		t.Fatalf("repeated WithdrawTemplate = %v, want ErrUnknownTemplate", err)
	}
	stats := registry.Stats()
	if stats.Withdrawn != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one withdrawal and one rejection", stats)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestartExporterWithdrawsTemplates(t *testing.T) {
	registry := newTemplateRegistry(t)
	mustAdmit(t, registry, "e1")
	mustTemplate(t, registry, "e1", 256, []string{"srcIP"}, 0)
	mustTemplate(t, registry, "e1", 257, []string{"srcPort"}, 0)
	first, err := registry.BeginRestart("e1", 0)
	if err != nil {
		t.Fatalf("BeginRestart(e1, 0): %v", err)
	}
	if first != (impl.RestartTicket{Ticket: "rs-1", Exporter: "e1", Session: 0, Templates: 2}) {
		t.Fatalf("BeginRestart(e1, 0) = %+v, want the first ticket over two templates", first)
	}
	if pending, ok := registry.PendingRestart("e1"); !ok || pending != first {
		t.Fatalf("PendingRestart(e1) = %+v/%v, want the open ticket", pending, ok)
	}
	if err := registry.AbortRestart(first.Ticket); err != nil {
		t.Fatalf("AbortRestart(%s): %v", first.Ticket, err)
	}
	if _, ok := registry.PendingRestart("e1"); ok {
		t.Fatalf("PendingRestart(e1) = true, want the ticket closed")
	}
	if _, err := registry.ConfirmRestart(first.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("ConfirmRestart after the abort = %v, want ErrTicketClosed", err)
	}
	second, err := registry.BeginRestart("e1", 0)
	if err != nil {
		t.Fatalf("second BeginRestart(e1, 0): %v", err)
	}
	if _, err := registry.BeginRestart("e1", 0); !errors.Is(err, impl.ErrDuplicateTicket) {
		t.Fatalf("BeginRestart with an open ticket = %v, want ErrDuplicateTicket", err)
	}
	report, err := registry.ConfirmRestart(second.Ticket)
	if err != nil {
		t.Fatalf("ConfirmRestart(%s): %v", second.Ticket, err)
	}
	checkScan(t, report.Scanned, registry.Config().MaxScan)
	if report.Exporter != "e1" || report.Ticket != "rs-2" || report.Session != 1 ||
		report.Withdrawn != 2 || report.Templates != 0 || report.Ledger != 7 {
		t.Fatalf("ConfirmRestart = %+v, want a fresh session with two withdrawn templates", report)
	}
	if view, ok := registry.Exporter("e1"); !ok || view.Session != 1 || view.Templates != 0 || view.HasSequence {
		t.Fatalf("Exporter(e1) = %+v/%v, want an empty session one", view, ok)
	}
	if _, err := registry.ConfirmRestart(second.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated ConfirmRestart = %v, want ErrTicketClosed", err)
	}
	if _, err := registry.RegisterTemplate("e1", 300, []string{"srcIP"}, 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("RegisterTemplate with the previous session = %v, want ErrStaleGeneration", err)
	}
	fresh := mustTemplate(t, registry, "e1", 300, []string{"srcIP"}, 1)
	if fresh.Session != 1 || fresh.Revision != 0 {
		t.Fatalf("RegisterTemplate after the restart = %+v, want session one at revision zero", fresh)
	}
	receipt := mustReceive(t, registry, "e1", 300, 1, []string{"10.0.0.1"})
	if receipt.Cached || !slices.Equal(receipt.Fields, []string{"srcIP"}) {
		t.Fatalf("ReceiveData after the restart = %+v, want a fresh decode", receipt)
	}
	stats := registry.Stats()
	if stats.Tickets != 2 || stats.Aborts != 1 || stats.Restarts != 1 ||
		stats.Rejected != 4 || stats.Withdrawn != 2 {
		t.Fatalf("Stats() = %+v, want two tickets, one abort and one restart", stats)
	}
	if got := registry.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExportersListingAcrossSessions(t *testing.T) {
	registry := newTemplateRegistry(t)
	mustAdmit(t, registry, "e2")
	mustAdmit(t, registry, "e1")
	mustTemplate(t, registry, "e1", 256, []string{"srcIP"}, 0)
	mustTemplate(t, registry, "e2", 256, []string{"dstIP"}, 0)
	if got := registry.Exporters(); len(got) != 2 || got[0].Exporter != "e1" || got[1].Exporter != "e2" {
		t.Fatalf("Exporters() = %+v, want e1 then e2", got)
	}
	if got := registry.ExporterCount(); got != 2 {
		t.Fatalf("ExporterCount() = %d, want 2", got)
	}
	receipt := mustReceive(t, registry, "e1", 256, 7, []string{"10.0.0.1"})
	if receipt.Ledger != 4 {
		t.Fatalf("ReceiveData(e1, 256, 7) = %+v, want the current ledger revision", receipt)
	}
	if view, ok := registry.Exporter("e1"); !ok || view.LastSequence != 7 || !view.HasSequence {
		t.Fatalf("Exporter(e1) = %+v/%v, want the sequence watermark", view, ok)
	}
	if got := registry.Summary(); got != (impl.Summary{Exporters: 2, Templates: 2, Records: 1, Cached: 1, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two exporters over two templates", got)
	}
	stats := registry.Stats()
	if stats.Admitted != 2 || stats.Registered != 2 || stats.DataRecords != 1 || stats.Exporters != 2 || stats.Templates != 2 {
		t.Fatalf("Stats() = %+v, want two exporters and two templates", stats)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedTemplateArguments(t *testing.T) {
	registry := newTemplateRegistry(t)
	if _, err := registry.AdmitExporter(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AdmitExporter with an empty identifier = %v, want ErrArgument", err)
	}
	mustAdmit(t, registry, "e1")
	if _, err := registry.AdmitExporter("e1"); !errors.Is(err, impl.ErrDuplicateExporter) {
		t.Fatalf("repeated AdmitExporter = %v, want ErrDuplicateExporter", err)
	}
	if _, err := registry.RegisterTemplate("ghost", 256, []string{"srcIP"}, 0); !errors.Is(err, impl.ErrUnknownExporter) {
		t.Fatalf("RegisterTemplate for an unknown exporter = %v, want ErrUnknownExporter", err)
	}
	if _, err := registry.RegisterTemplate("e1", 256, nil, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterTemplate without fields = %v, want ErrArgument", err)
	}
	if _, err := registry.RegisterTemplate("e1", 256, []string{""}, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterTemplate with an empty field = %v, want ErrArgument", err)
	}
	if _, err := registry.RegisterTemplate("e1", 256, []string{"srcIP", "srcIP"}, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterTemplate with a repeated field = %v, want ErrArgument", err)
	}
	if _, err := registry.RegisterTemplate("e1", 0, []string{"srcIP"}, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterTemplate with template zero = %v, want ErrArgument", err)
	}
	if _, err := registry.RegisterTemplate("e1", 256, []string{"srcIP"}, 9); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("RegisterTemplate with a stale session = %v, want ErrStaleGeneration", err)
	}
	if _, err := registry.ReceiveData("ghost", 256, 1, []string{"10.0.0.1"}); !errors.Is(err, impl.ErrUnknownExporter) {
		t.Fatalf("ReceiveData for an unknown exporter = %v, want ErrUnknownExporter", err)
	}
	if _, err := registry.ReceiveData("e1", 256, 1, []string{"10.0.0.1"}); !errors.Is(err, impl.ErrUnknownTemplate) {
		t.Fatalf("ReceiveData for an unknown template = %v, want ErrUnknownTemplate", err)
	}
	if got := registry.TemplateCount("e1"); got != 0 {
		t.Fatalf("TemplateCount(e1) = %d, want rejected writes to leave it empty", got)
	}
	stats := registry.Stats()
	if stats.Admitted != 1 || stats.Rejected != 10 || stats.Templates != 0 {
		t.Fatalf("Stats() = %+v, want one exporter and ten rejections", stats)
	}
	if got := registry.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 1", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectFieldCountAndFieldLimit(t *testing.T) {
	registry := newTemplateRegistry(t)
	mustAdmit(t, registry, "e1")
	mustTemplate(t, registry, "e1", 256, []string{"srcIP", "dstIP"}, 0)
	if _, err := registry.ReceiveData("e1", 256, 5, []string{"10.0.0.1"}); !errors.Is(err, impl.ErrFieldCount) {
		t.Fatalf("ReceiveData with too few values = %v, want ErrFieldCount", err)
	}
	if _, err := registry.ReceiveData("e1", 256, 5, []string{"a", "b", "c"}); !errors.Is(err, impl.ErrFieldCount) {
		t.Fatalf("ReceiveData with too many values = %v, want ErrFieldCount", err)
	}
	if _, err := registry.RegisterTemplate("e1", 257, []string{"a", "b", "c", "d", "e"}, 0); !errors.Is(err, impl.ErrFieldLimit) {
		t.Fatalf("RegisterTemplate past the field capacity = %v, want ErrFieldLimit", err)
	}
	if _, err := registry.WithdrawTemplate("e1", 999, 0); !errors.Is(err, impl.ErrUnknownTemplate) {
		t.Fatalf("WithdrawTemplate for an unknown template = %v, want ErrUnknownTemplate", err)
	}
	receipt := mustReceive(t, registry, "e1", 256, 5, []string{"10.0.0.1", "10.0.0.2"})
	if receipt.Sequence != 5 || receipt.Records != 1 {
		t.Fatalf("ReceiveData(e1, 256, 5) = %+v, want the first accepted record", receipt)
	}
	if got := registry.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExporterTemplateAndFieldLimits(t *testing.T) {
	cfg := impl.Config{
		MaxExporters: 2,
		MaxTemplates: 2,
		MaxFields:    2,
		MaxScan:      32,
	}
	registry := impl.NewIPFIXTemplateRegistry(cfg)
	mustAdmit(t, registry, "e1")
	mustAdmit(t, registry, "e2")
	if _, err := registry.AdmitExporter("e3"); !errors.Is(err, impl.ErrExporterLimit) {
		t.Fatalf("AdmitExporter past the exporter capacity = %v, want ErrExporterLimit", err)
	}
	mustTemplate(t, registry, "e1", 256, []string{"a"}, 0)
	mustTemplate(t, registry, "e1", 257, []string{"b"}, 0)
	if _, err := registry.RegisterTemplate("e1", 258, []string{"c"}, 0); !errors.Is(err, impl.ErrTemplateLimit) {
		t.Fatalf("RegisterTemplate past the template capacity = %v, want ErrTemplateLimit", err)
	}
	if _, err := registry.RegisterTemplate("e2", 256, []string{"a", "b", "c"}, 0); !errors.Is(err, impl.ErrFieldLimit) {
		t.Fatalf("RegisterTemplate past the field capacity = %v, want ErrFieldLimit", err)
	}
	stats := registry.Stats()
	if stats.Exporters != 2 || stats.Templates != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two templates and three rejections", stats)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnReceiveAndWithdraw(t *testing.T) {
	registry := newTemplateRegistry(t)
	max := registry.Config().MaxScan
	mustAdmit(t, registry, "e1")
	mustTemplate(t, registry, "e1", 256, []string{"srcIP", "dstIP"}, 0)
	first := mustReceive(t, registry, "e1", 256, 1, []string{"10.0.0.1", "10.0.0.2"})
	if first.Sequence != 1 {
		t.Fatalf("ReceiveData(e1, 256, 1) = %+v, want the first record", first)
	}
	second := mustReceive(t, registry, "e1", 256, 2, []string{"10.0.0.3", "10.0.0.4"})
	if second.Records != 2 {
		t.Fatalf("ReceiveData(e1, 256, 2) = %+v, want the second record", second)
	}
	report, err := registry.WithdrawTemplate("e1", 256, 0)
	if err != nil {
		t.Fatalf("WithdrawTemplate(e1, 256, 0): %v", err)
	}
	checkScan(t, report.Scanned, max)
	if got := registry.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := registry.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsRegistry(t *testing.T) {
	source := newTemplateRegistry(t)
	mustAdmit(t, source, "e1")
	mustTemplate(t, source, "e1", 256, []string{"srcIP", "dstIP"}, 0)
	mustReceive(t, source, "e1", 256, 10, []string{"10.0.0.1", "10.0.0.2"})
	mustTemplate(t, source, "e1", 257, []string{"srcPort"}, 0)
	mustAdmit(t, source, "e2")
	mustTemplate(t, source, "e2", 256, []string{"proto"}, 0)
	mustReceive(t, source, "e2", 256, 3, []string{"tcp"})
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewIPFIXTemplateRegistry(impl.Config{
		MaxExporters: 9,
		MaxTemplates: 9,
		MaxFields:    9,
		MaxScan:      48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testTemplateConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.ExporterCount(); got != 2 {
		t.Fatalf("ExporterCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Template("e1", 256); !ok || view.Records != 1 ||
		!slices.Equal(view.Fields, []string{"srcIP", "dstIP"}) {
		t.Fatalf("Template(e1, 256) after restore = %+v/%v, want the decoded template", view, ok)
	}
	if seq, ok := fresh.LastSequence("e1"); !ok || seq != 10 {
		t.Fatalf("LastSequence(e1) after restore = %d/%v, want 10", seq, ok)
	}
	if seq, ok := fresh.LastSequence("e2"); !ok || seq != 3 {
		t.Fatalf("LastSequence(e2) after restore = %d/%v, want 3", seq, ok)
	}
	next := mustReceive(t, fresh, "e1", 256, 11, []string{"10.0.0.5", "10.0.0.6"})
	if next.Records != 2 || next.Ledger != 5 {
		t.Fatalf("ReceiveData after restore = %+v, want the second record", next)
	}
	mustTemplate(t, fresh, "e1", 300, []string{"srcPort"}, 0)
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after the new template = %d, want 6", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-template-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.ExporterCount(); got != 2 {
			t.Fatalf("ExporterCount() after rejected payload %d = %d, want 2", i, got)
		}
		if view, ok := fresh.Template("e1", 300); !ok || !slices.Equal(view.Fields, []string{"srcPort"}) {
			t.Fatalf("Template(e1, 300) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelReceivesOnDistinctExporters(t *testing.T) {
	registry := newTemplateRegistry(t)
	exporters := []string{"e1", "e2", "e3", "e4"}
	for _, exporter := range exporters {
		mustAdmit(t, registry, exporter)
		mustTemplate(t, registry, exporter, 256, []string{"srcIP"}, 0)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(exporters))
	for _, exporter := range exporters {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := registry.ReceiveData(id, 256, 1, []string{"10.0.0.1"}); err != nil {
				failures <- err
			}
		}(exporter)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("ReceiveData: %v", err)
	}
	if got := registry.Stats().DataRecords; got != 4 {
		t.Fatalf("Stats().DataRecords = %d, want 4", got)
	}
	if got := registry.Summary(); got != (impl.Summary{Exporters: 4, Templates: 4, Records: 4, Cached: 4, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want four exporters over four records", got)
	}
	for _, exporter := range exporters {
		if seq, ok := registry.LastSequence(exporter); !ok || seq != 1 {
			t.Fatalf("LastSequence(%s) = %d/%v, want 1", exporter, seq, ok)
		}
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecordCountersFollowDataRecords(t *testing.T) {
	registry := newTemplateRegistry(t)
	mustAdmit(t, registry, "e1")
	mustTemplate(t, registry, "e1", 256, []string{"srcIP"}, 0)
	mustTemplate(t, registry, "e1", 257, []string{"dstIP"}, 0)
	first := mustReceive(t, registry, "e1", 256, 4, []string{"10.0.0.1"})
	if first.Records != 1 || first.Ledger != 3 {
		t.Fatalf("ReceiveData(e1, 256, 4) = %+v, want the first record", first)
	}
	second := mustReceive(t, registry, "e1", 257, 5, []string{"10.0.0.2"})
	if second.Records != 1 || second.Template != 257 || second.Cached {
		t.Fatalf("ReceiveData(e1, 257, 5) = %+v, want the second template", second)
	}
	if view, ok := registry.Template("e1", 256); !ok || view.Records != 1 {
		t.Fatalf("Template(e1, 256) = %+v/%v, want one record", view, ok)
	}
	if view, ok := registry.Template("e1", 257); !ok || view.Records != 1 {
		t.Fatalf("Template(e1, 257) = %+v/%v, want one record", view, ok)
	}
	if view, ok := registry.Exporter("e1"); !ok || view.Records != 2 || view.LastSequence != 5 {
		t.Fatalf("Exporter(e1) = %+v/%v, want two records at sequence 5", view, ok)
	}
	if got := registry.TemplateCacheCount(); got != 2 {
		t.Fatalf("TemplateCacheCount() = %d, want 2", got)
	}
	if got := registry.Summary(); got != (impl.Summary{Exporters: 1, Templates: 2, Records: 2, Cached: 2, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two records over two templates", got)
	}
	if got := registry.Stats().DataRecords; got != 2 {
		t.Fatalf("Stats().DataRecords = %d, want 2", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

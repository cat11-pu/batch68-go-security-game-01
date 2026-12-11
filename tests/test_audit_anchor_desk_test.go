package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-audit-hash-chain"
)

func testDeskLimits() impl.DeskLimits {
	return impl.DeskLimits{
		MaxSegments:         4,
		MaxEntries:          32,
		MaxSegmentEntries:   8,
		MaxPayloadBytes:     64,
		MaxAlerts:           8,
		MaxComparePerAppend: 32,
	}
}

func openTestSegment(t *testing.T, d *impl.AuditAnchorDesk, id uint64) impl.SegmentView {
	t.Helper()
	view, err := d.OpenSegment(id)
	if err != nil {
		t.Fatalf("OpenSegment(%d): %v", id, err)
	}
	return view
}

func appendTestEntry(t *testing.T, d *impl.AuditAnchorDesk, operator, verb, payload string) impl.EntryView {
	t.Helper()
	view, err := d.AppendEntry(operator, verb, []byte(payload))
	if err != nil {
		t.Fatalf("AppendEntry(%q,%q,%q): %v", operator, verb, payload, err)
	}
	return view
}

func closeTestSegment(t *testing.T, d *impl.AuditAnchorDesk, generation uint64) impl.SegmentView {
	t.Helper()
	view, err := d.CloseSegment(generation)
	if err != nil {
		t.Fatalf("CloseSegment(%d): %v", generation, err)
	}
	return view
}

func anchorTestSegment(t *testing.T, d *impl.AuditAnchorDesk, generation uint64) impl.AnchorView {
	t.Helper()
	view, err := d.AnchorSegment(generation)
	if err != nil {
		t.Fatalf("AnchorSegment(%d): %v", generation, err)
	}
	return view
}

func raiseTestAlert(t *testing.T, d *impl.AuditAnchorDesk, kind string, segment uint64, evidence string) impl.AlertView {
	t.Helper()
	view, err := d.RaiseAlert(kind, segment, []byte(evidence))
	if err != nil {
		t.Fatalf("RaiseAlert(%q,%d,%q): %v", kind, segment, evidence, err)
	}
	return view
}

func TestApplyRulesAdoptsDeskBounds(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	want := impl.DeskLimits{
		MaxSegments:         6,
		MaxEntries:          48,
		MaxSegmentEntries:   12,
		MaxPayloadBytes:     128,
		MaxAlerts:           12,
		MaxComparePerAppend: 64,
	}
	if err := d.ApplyRules(want); err != nil {
		t.Fatalf("ApplyRules: %v", err)
	}
	if got := d.Rules(); got != want {
		t.Fatalf("Rules() = %+v, want %+v", got, want)
	}
	if used, total := d.PayloadUsage(); used != 0 || total != want.MaxPayloadBytes {
		t.Fatalf("PayloadUsage = %d/%d, want an empty desk at the new payload cap", used, total)
	}
	if got := d.NextSeq(); got != 1 {
		t.Fatalf("NextSeq() = %d, want 1", got)
	}
	if count := d.EntryCount(); count != 0 {
		t.Fatalf("EntryCount = %d, want 0", count)
	}
}

func TestApplyRulesRejectsInvalidBounds(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	cases := []struct {
		name string
		cfg  impl.DeskLimits
	}{
		{"zero-segments", impl.DeskLimits{MaxSegments: 0, MaxEntries: 8, MaxSegmentEntries: 4, MaxPayloadBytes: 16, MaxAlerts: 4, MaxComparePerAppend: 8}},
		{"zero-entries", impl.DeskLimits{MaxSegments: 2, MaxEntries: 0, MaxSegmentEntries: 4, MaxPayloadBytes: 16, MaxAlerts: 4, MaxComparePerAppend: 8}},
		{"zero-payload", impl.DeskLimits{MaxSegments: 2, MaxEntries: 8, MaxSegmentEntries: 4, MaxPayloadBytes: 0, MaxAlerts: 4, MaxComparePerAppend: 8}},
		{"zero-alerts", impl.DeskLimits{MaxSegments: 2, MaxEntries: 8, MaxSegmentEntries: 4, MaxPayloadBytes: 16, MaxAlerts: 0, MaxComparePerAppend: 8}},
	}
	for _, tc := range cases {
		if err := d.ApplyRules(tc.cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("%s: ApplyRules = %v, want ErrInvalidArgument", tc.name, err)
		}
	}
	if got := d.Rules(); got != testDeskLimits() {
		t.Fatalf("Rules() = %+v, want the original bounds", got)
	}
}

func TestOpenSegmentReportsFirstGeneration(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	view := openTestSegment(t, d, 1)
	if view.SegmentID != 1 || view.Generation != 1 || view.State != impl.SegmentOpen {
		t.Fatalf("OpenSegment = %+v, want segment 1 at generation 1", view)
	}
	if view.Entries != 0 || view.FirstSeq != 0 || view.LastSeq != 0 {
		t.Fatalf("OpenSegment = %+v, want an empty segment", view)
	}
	stored, ok := d.SegmentInfo(1)
	if !ok || stored != view {
		t.Fatalf("SegmentInfo = %+v/%v, want the open segment", stored, ok)
	}
	if segments := d.ListSegments(); len(segments) != 1 || segments[0].SegmentID != 1 {
		t.Fatalf("ListSegments = %+v, want one segment", segments)
	}
	if stats := d.Stats(); stats.Segments != 1 || stats.Appends != 0 {
		t.Fatalf("Stats() = %+v, want one empty segment", stats)
	}
}

func TestOpenSegmentRejectsOutOfOrderAndDuplicate(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	if _, err := d.OpenSegment(2); !errors.Is(err, impl.ErrSegmentOpen) {
		t.Fatalf("OpenSegment while another is open = %v, want ErrSegmentOpen", err)
	}
	appendTestEntry(t, d, "ops", "restart", "a")
	closeTestSegment(t, d, 1)
	anchorTestSegment(t, d, 1)
	if _, err := d.OpenSegment(1); !errors.Is(err, impl.ErrSegmentExists) {
		t.Fatalf("OpenSegment on an existing segment = %v, want ErrSegmentExists", err)
	}
	if _, err := d.OpenSegment(3); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("OpenSegment skipping segment 2 = %v, want ErrSegmentOrder", err)
	}
	if view := openTestSegment(t, d, 2); view.Generation != 2 {
		t.Fatalf("OpenSegment(2) = %+v, want generation 2", view)
	}
}

func TestAppendEntryChainsSequence(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	first := appendTestEntry(t, d, "ops", "restart", "abc")
	if first.Seq != 1 || first.Segment != 1 || first.Generation != 1 || first.PayloadBytes != 3 {
		t.Fatalf("AppendEntry = %+v, want sequence 1 of three payload bytes", first)
	}
	if first.Digest == "" {
		t.Fatalf("AppendEntry = %+v, want a chained digest", first)
	}
	second := appendTestEntry(t, d, "ops", "deploy", "def")
	if second.Seq != 2 || second.Digest == "" || second.Digest == first.Digest {
		t.Fatalf("AppendEntry = %+v, want sequence 2 with its own digest", second)
	}
	if got := d.NextSeq(); got != 3 {
		t.Fatalf("NextSeq() = %d, want 3", got)
	}
	if count := d.EntryCount(); count != 2 {
		t.Fatalf("EntryCount = %d, want 2", count)
	}
	stored, ok := d.EntryOf(1)
	if !ok || stored != first {
		t.Fatalf("EntryOf(1) = %+v/%v, want the first entry", stored, ok)
	}
	segment, ok := d.SegmentInfo(1)
	if !ok || segment.Entries != 2 || segment.FirstSeq != 1 || segment.LastSeq != 2 {
		t.Fatalf("SegmentInfo = %+v/%v, want two entries spanning 1..2", segment, ok)
	}
	if stats := d.Stats(); stats.Appends != 2 || stats.HeadSeq != 2 {
		t.Fatalf("Stats() = %+v, want two appends with head 2", stats)
	}
}

func TestAppendEntryRejectsEmptyOperatorAndOversizePayload(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	if _, err := d.AppendEntry("", "restart", []byte("a")); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("AppendEntry with an empty operator = %v, want ErrInvalidArgument", err)
	}
	if _, err := d.AppendEntry("ops", "", []byte("a")); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("AppendEntry with an empty verb = %v, want ErrInvalidArgument", err)
	}
	oversize := make([]byte, testDeskLimits().MaxPayloadBytes+1)
	if _, err := d.AppendEntry("ops", "restart", oversize); !errors.Is(err, impl.ErrPayloadCap) {
		t.Fatalf("AppendEntry with an oversized payload = %v, want ErrPayloadCap", err)
	}
	if count := d.EntryCount(); count != 0 {
		t.Fatalf("EntryCount = %d, want no accepted entry", count)
	}
	if got := d.NextSeq(); got != 1 {
		t.Fatalf("NextSeq() = %d, want the rejected entries to leave it untouched", got)
	}
}

func TestCloseSegmentSealsOpenSegment(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	closed := closeTestSegment(t, d, 1)
	if closed.State != impl.SegmentSealed || closed.Generation != 1 || closed.Entries != 1 {
		t.Fatalf("CloseSegment = %+v, want the segment sealed at generation 1", closed)
	}
	if _, err := d.AppendEntry("ops", "deploy", []byte("d")); !errors.Is(err, impl.ErrSegmentSealed) {
		t.Fatalf("AppendEntry into a closed segment = %v, want ErrSegmentSealed", err)
	}
	if count := d.EntryCount(); count != 1 {
		t.Fatalf("EntryCount = %d, want 1", count)
	}
	if stats := d.Stats(); stats.Appends != 1 {
		t.Fatalf("Stats() = %+v, want one append", stats)
	}
}

func TestCloseSegmentRejectsEmptyAndStaleGeneration(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	if _, err := d.CloseSegment(1); !errors.Is(err, impl.ErrSegmentEmpty) {
		t.Fatalf("CloseSegment on an empty segment = %v, want ErrSegmentEmpty", err)
	}
	appendTestEntry(t, d, "ops", "restart", "abc")
	if _, err := d.CloseSegment(2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CloseSegment with a future generation = %v, want ErrStaleGeneration", err)
	}
	closed := closeTestSegment(t, d, 1)
	if closed.State != impl.SegmentSealed {
		t.Fatalf("CloseSegment = %+v, want the segment sealed", closed)
	}
}

func TestAnchorSegmentLinksPreviousAnchor(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	appendTestEntry(t, d, "ops", "deploy", "def")
	closeTestSegment(t, d, 1)
	anchor := anchorTestSegment(t, d, 1)
	if anchor.Generation != 1 || anchor.SegmentID != 1 || anchor.Entries != 2 || anchor.LastSeq != 2 {
		t.Fatalf("AnchorSegment = %+v, want anchor 1 covering two entries", anchor)
	}
	if anchor.RootDigest == "" || anchor.PreviousDigest != "" {
		t.Fatalf("AnchorSegment = %+v, want a root digest and no previous digest", anchor)
	}
	head, ok := d.HeadAnchor()
	if !ok || head != anchor {
		t.Fatalf("HeadAnchor = %+v/%v, want the new anchor", head, ok)
	}
	stored, ok := d.SegmentInfo(1)
	if !ok || stored.State != impl.SegmentAnchored {
		t.Fatalf("SegmentInfo = %+v/%v, want the anchored segment", stored, ok)
	}
	if count := d.AnchorCount(); count != 1 {
		t.Fatalf("AnchorCount = %d, want 1", count)
	}
}

func TestAnchorSegmentRejectsUnclosedSegment(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	if _, err := d.AnchorSegment(1); !errors.Is(err, impl.ErrSegmentNotClosed) {
		t.Fatalf("AnchorSegment on an open segment = %v, want ErrSegmentNotClosed", err)
	}
	closeTestSegment(t, d, 1)
	if _, err := d.AnchorSegment(2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("AnchorSegment with a future generation = %v, want ErrStaleGeneration", err)
	}
	anchorTestSegment(t, d, 1)
	if count := d.AnchorCount(); count != 1 {
		t.Fatalf("AnchorCount = %d, want 1", count)
	}
}

func TestAppendAfterAnchorRaisesDriftAlert(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	closeTestSegment(t, d, 1)
	anchorTestSegment(t, d, 1)
	if _, err := d.AppendEntry("ops", "late", []byte("x")); !errors.Is(err, impl.ErrSegmentSealed) {
		t.Fatalf("AppendEntry after anchoring = %v, want ErrSegmentSealed", err)
	}
	if count := d.OpenAlertCount(); count != 1 {
		t.Fatalf("OpenAlertCount = %d, want one drift alert", count)
	}
	alerts := d.ListAlerts()
	if len(alerts) != 1 || alerts[0].Kind != impl.AlertDrift || alerts[0].SegmentID != 1 || alerts[0].AnchorGen != 1 {
		t.Fatalf("ListAlerts = %+v, want the drift alert of segment 1", alerts)
	}
	if _, err := d.AppendEntry("ops", "late", []byte("y")); !errors.Is(err, impl.ErrSegmentSealed) {
		t.Fatalf("second AppendEntry after anchoring = %v, want ErrSegmentSealed", err)
	}
	if count := d.OpenAlertCount(); count != 1 {
		t.Fatalf("OpenAlertCount after a repeated drift = %d, want the same ticket", count)
	}
	if stats := d.Stats(); stats.Drifts != 2 || stats.Rejected < 2 {
		t.Fatalf("Stats() = %+v, want two drift records and rejected writes", stats)
	}
}

func TestRaiseAlertRejectsUnknownKindAndDuplicate(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	closeTestSegment(t, d, 1)
	anchorTestSegment(t, d, 1)
	raised := raiseTestAlert(t, d, impl.AlertRetention, 1, "retention-check")
	if raised.AlertID != 1 || raised.Kind != impl.AlertRetention || raised.SegmentID != 1 || raised.AnchorGen != 1 {
		t.Fatalf("RaiseAlert = %+v, want an open retention alert for segment 1", raised)
	}
	if raised.State != impl.AlertOpen || raised.EvidenceDigest == "" {
		t.Fatalf("RaiseAlert = %+v, want an open ticket with evidence", raised)
	}
	if _, err := d.RaiseAlert(impl.AlertRetention, 1, []byte("again")); !errors.Is(err, impl.ErrAlertExists) {
		t.Fatalf("duplicate RaiseAlert = %v, want ErrAlertExists", err)
	}
	if _, err := d.RaiseAlert("noise", 1, []byte("x")); !errors.Is(err, impl.ErrAlertKind) {
		t.Fatalf("RaiseAlert with an unknown kind = %v, want ErrAlertKind", err)
	}
	if _, err := d.RaiseAlert(impl.AlertGap, 9, []byte("x")); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("RaiseAlert on an unknown segment = %v, want ErrSegmentMissing", err)
	}
	if _, err := d.RaiseAlert(impl.AlertGap, 1, nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RaiseAlert without evidence = %v, want ErrInvalidArgument", err)
	}
}

func TestAcknowledgeAlertTransitionsOpenToAcknowledged(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	closeTestSegment(t, d, 1)
	anchorTestSegment(t, d, 1)
	raiseTestAlert(t, d, impl.AlertDrift, 1, "late-write")
	acked, err := d.AcknowledgeAlert(1, "ops-oncall")
	if err != nil {
		t.Fatalf("AcknowledgeAlert: %v", err)
	}
	if acked.State != impl.AlertAcknowledged || acked.Operator != "ops-oncall" {
		t.Fatalf("AcknowledgeAlert = %+v, want the ticket acknowledged by ops-oncall", acked)
	}
	if count := d.OpenAlertCount(); count != 0 {
		t.Fatalf("OpenAlertCount = %d, want no open ticket", count)
	}
	if _, err := d.AcknowledgeAlert(1, "ops-oncall"); !errors.Is(err, impl.ErrAlertState) {
		t.Fatalf("second AcknowledgeAlert = %v, want ErrAlertState", err)
	}
	if _, err := d.AcknowledgeAlert(9, "ops-oncall"); !errors.Is(err, impl.ErrAlertMissing) {
		t.Fatalf("AcknowledgeAlert on an unknown ticket = %v, want ErrAlertMissing", err)
	}
	if stats := d.Stats(); stats.Acknowledged != 1 {
		t.Fatalf("Stats() = %+v, want one acknowledgement", stats)
	}
}

func TestCloseAlertRequiresAcknowledgedAndEvidence(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	closeTestSegment(t, d, 1)
	anchorTestSegment(t, d, 1)
	raiseTestAlert(t, d, impl.AlertDrift, 1, "late-write")
	if _, err := d.CloseAlert(1, "sha256:abc"); !errors.Is(err, impl.ErrAlertState) {
		t.Fatalf("CloseAlert before acknowledgement = %v, want ErrAlertState", err)
	}
	if _, err := d.AcknowledgeAlert(1, "ops-oncall"); err != nil {
		t.Fatalf("AcknowledgeAlert: %v", err)
	}
	if _, err := d.CloseAlert(1, ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("CloseAlert without evidence = %v, want ErrInvalidArgument", err)
	}
	closed, err := d.CloseAlert(1, "sha256:abc")
	if err != nil {
		t.Fatalf("CloseAlert: %v", err)
	}
	if closed.State != impl.AlertClosed || closed.EvidenceDigest != "sha256:abc" {
		t.Fatalf("CloseAlert = %+v, want the closed ticket with evidence", closed)
	}
	if _, err := d.CloseAlert(1, "sha256:abc"); !errors.Is(err, impl.ErrAlertState) {
		t.Fatalf("second CloseAlert = %v, want ErrAlertState", err)
	}
	if stats := d.Stats(); stats.Closed != 1 {
		t.Fatalf("Stats() = %+v, want one closed ticket", stats)
	}
}

func TestSegmentCapacityAndPayloadBudgetReject(t *testing.T) {
	cfg := testDeskLimits()
	cfg.MaxSegmentEntries = 2
	cfg.MaxEntries = 4
	cfg.MaxPayloadBytes = 8
	d := impl.NewAuditAnchorDesk(cfg)
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "a")
	appendTestEntry(t, d, "ops", "restart", "b")
	if _, err := d.AppendEntry("ops", "restart", []byte("c")); !errors.Is(err, impl.ErrSegmentFull) {
		t.Fatalf("AppendEntry beyond the segment cap = %v, want ErrSegmentFull", err)
	}
	if err := d.SetPayloadBudget(3); err != nil {
		t.Fatalf("SetPayloadBudget: %v", err)
	}
	closeTestSegment(t, d, 1)
	openTestSegment(t, d, 2)
	if _, err := d.AppendEntry("ops", "deploy", []byte("de")); !errors.Is(err, impl.ErrPayloadBudget) {
		t.Fatalf("AppendEntry beyond the payload budget = %v, want ErrPayloadBudget", err)
	}
	if err := d.SetPayloadBudget(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetPayloadBudget(0) = %v, want ErrInvalidArgument", err)
	}
	if count := d.EntryCount(); count != 2 {
		t.Fatalf("EntryCount = %d, want the rejected entry absent", count)
	}
}

func TestExportDeskRestoresSegmentsAnchorsAndAlerts(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	appendTestEntry(t, d, "ops", "deploy", "def")
	closeTestSegment(t, d, 1)
	head := anchorTestSegment(t, d, 1)
	openTestSegment(t, d, 2)
	appendTestEntry(t, d, "ops", "rotate", "ghi")
	raiseTestAlert(t, d, impl.AlertDrift, 2, "late-write")
	data, err := d.ExportDesk()
	if err != nil {
		t.Fatalf("ExportDesk: %v", err)
	}
	restored := impl.NewAuditAnchorDesk(testDeskLimits())
	if err := restored.LoadDesk(data); err != nil {
		t.Fatalf("LoadDesk: %v", err)
	}
	if count := restored.EntryCount(); count != 3 {
		t.Fatalf("EntryCount after load = %d, want 3", count)
	}
	if got := restored.NextSeq(); got != 4 {
		t.Fatalf("NextSeq after load = %d, want 4", got)
	}
	loadedHead, ok := restored.HeadAnchor()
	if !ok || loadedHead != head {
		t.Fatalf("HeadAnchor after load = %+v/%v, want %+v", loadedHead, ok, head)
	}
	first, ok := restored.SegmentInfo(1)
	if !ok || first.State != impl.SegmentAnchored || first.Entries != 2 {
		t.Fatalf("SegmentInfo(1) = %+v/%v, want the anchored segment", first, ok)
	}
	second, ok := restored.SegmentInfo(2)
	if !ok || second.State != impl.SegmentOpen || second.Generation != 2 {
		t.Fatalf("SegmentInfo(2) = %+v/%v, want the open segment at generation 2", second, ok)
	}
	alert, ok := restored.AlertInfo(1)
	if !ok || alert.State != impl.AlertOpen || alert.SegmentID != 2 || alert.AnchorGen != 2 {
		t.Fatalf("AlertInfo(1) = %+v/%v, want the open alert of segment 2", alert, ok)
	}
	if alerts := restored.ListAlerts(); len(alerts) != 1 {
		t.Fatalf("ListAlerts = %+v, want one ticket", alerts)
	}
	continued := appendTestEntry(t, restored, "ops", "verify", "jkl")
	if continued.Seq != 4 || continued.Segment != 2 || continued.Operator != "ops" {
		t.Fatalf("AppendEntry after load = %+v, want sequence 4 on segment 2", continued)
	}
}

func TestLoadDeskRejectsMalformedPayload(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	payloads := [][]byte{nil, {}, []byte("{"), []byte("{}"), []byte("null")}
	for i, payload := range payloads {
		if err := d.LoadDesk(payload); !errors.Is(err, impl.ErrBadDesk) {
			t.Fatalf("LoadDesk(payload %d) = %v, want ErrBadDesk", i, err)
		}
		if count := d.EntryCount(); count != 1 {
			t.Fatalf("EntryCount after payload %d = %d, want the original entry", i, count)
		}
	}
}

func TestConcurrentDistinctAlertsConfirmOnceEach(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	closeTestSegment(t, d, 1)
	anchorTestSegment(t, d, 1)
	raiseTestAlert(t, d, impl.AlertDrift, 1, "late-write")
	raiseTestAlert(t, d, impl.AlertGap, 1, "sequence-gap")
	if view := openTestSegment(t, d, 2); view.Generation != 2 {
		t.Fatalf("OpenSegment(2) = %+v, want generation 2", view)
	}
	appendTestEntry(t, d, "ops", "rotate", "def")
	raiseTestAlert(t, d, impl.AlertDrift, 2, "late-write")
	raiseTestAlert(t, d, impl.AlertRetention, 2, "retention-check")
	ids := []uint64{1, 2, 3, 4}
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(index int, alertID uint64) {
			defer wg.Done()
			if _, err := d.AcknowledgeAlert(alertID, "ops-oncall"); err != nil {
				errs[index] = err
			}
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("alert %d: %v", id, errs[i])
		}
		view, ok := d.AlertInfo(id)
		if !ok || view.State != impl.AlertAcknowledged || view.Operator != "ops-oncall" {
			t.Fatalf("AlertInfo(%d) = %+v/%v, want the acknowledged ticket", id, view, ok)
		}
	}
	if count := d.OpenAlertCount(); count != 0 {
		t.Fatalf("OpenAlertCount = %d, want 0", count)
	}
	if stats := d.Stats(); stats.Acknowledged != 4 {
		t.Fatalf("Stats() = %+v, want four acknowledgements", stats)
	}
}

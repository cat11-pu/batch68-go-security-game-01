package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-dlp-watermark-ledger"
)

func watermarkConfig(capacity int64, maxDocuments, maxWatermarks, sweepBatch int) impl.Config {
	return impl.Config{
		DocumentCapacity: capacity,
		MaxDocuments:     maxDocuments,
		MaxWatermarks:    maxWatermarks,
		SweepBatch:       sweepBatch,
	}
}

func watermarkDocID(i int) string {
	return fmt.Sprintf("doc-%02d", i)
}

func watermarkMarkID(i int) string {
	return fmt.Sprintf("mark-%02d", i)
}

func mustRegisterWatermarkDocument(t *testing.T, ledger *impl.DLPWatermarkLedger, id, owner string, capacity, at int64) impl.DocumentRecord {
	t.Helper()
	record, err := ledger.RegisterDocument(id, owner, capacity, at)
	if err != nil {
		t.Fatalf("RegisterDocument(%q, %q, %d, %d) failed: %v", id, owner, capacity, at, err)
	}
	return record
}

func mustRegisterWatermark(t *testing.T, ledger *impl.DLPWatermarkLedger, id, documentID, label string, at int64) impl.WatermarkRecord {
	t.Helper()
	record, err := ledger.RegisterWatermark(id, documentID, label, at)
	if err != nil {
		t.Fatalf("RegisterWatermark(%q, %q, %q, %d) failed: %v", id, documentID, label, at, err)
	}
	return record
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(impl.Config{})
	want := impl.Config{DocumentCapacity: 64, MaxDocuments: 100000, MaxWatermarks: 1000000, SweepBatch: 4096}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if ledger.DocumentCount() != 0 || ledger.WatermarkCount() != 0 || ledger.Sequence() != 0 || ledger.WatermarkSequence() != 0 {
		t.Fatalf("fresh ledger reports documents %d, watermarks %d, sequences %d/%d; want all zero",
			ledger.DocumentCount(), ledger.WatermarkCount(), ledger.Sequence(), ledger.WatermarkSequence())
	}
	if err := ledger.Configure(watermarkConfig(8, 16, 32, 2)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(8, 16, 32, 2))
	if err := ledger.Configure(watermarkConfig(0, 16, 32, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero capacity) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(watermarkConfig(10001, 16, 32, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized capacity) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(watermarkConfig(8, 0, 32, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero document ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(watermarkConfig(8, 1000001, 32, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized document ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(watermarkConfig(8, 16, 0, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero watermark ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(watermarkConfig(8, 16, 5000001, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized watermark ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(watermarkConfig(8, 16, 32, 0)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero sweep batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowUsage(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(4, 8, 8, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 4, 0)
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(2), "team-a", 4, 1)
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(3), "team-b", 4, 2)
	if err := ledger.Configure(watermarkConfig(4, 2, 8, 2)); !errors.Is(err, impl.ErrDocumentsBelowUsage) {
		t.Fatalf("Configure(document ceiling below documents) = %v, want %v", err, impl.ErrDocumentsBelowUsage)
	}
	mustRegisterWatermark(t, ledger, watermarkMarkID(1), watermarkDocID(1), "copy-a", 3)
	mustRegisterWatermark(t, ledger, watermarkMarkID(2), watermarkDocID(2), "copy-b", 4)
	mustRegisterWatermark(t, ledger, watermarkMarkID(3), watermarkDocID(3), "copy-c", 5)
	if err := ledger.Configure(watermarkConfig(4, 8, 2, 2)); !errors.Is(err, impl.ErrWatermarksBelowUsage) {
		t.Fatalf("Configure(watermark ceiling below watermarks) = %v, want %v", err, impl.ErrWatermarksBelowUsage)
	}
}

func TestRegisterDocumentAssignsSequenceAndIndexes(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(4, 16, 32, 2))

	first := mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 0, 10)
	wantFirst := impl.DocumentRecord{
		ID:        watermarkDocID(1),
		Owner:     "team-a",
		Capacity:  4,
		Revision:  1,
		Sequence:  1,
		CreatedAt: 10,
	}
	if first != wantFirst {
		t.Fatalf("RegisterDocument() = %+v, want %+v", first, wantFirst)
	}
	second := mustRegisterWatermarkDocument(t, ledger, watermarkDocID(2), "team-b", 6, 11)
	if second.Capacity != 6 || second.Sequence != 2 {
		t.Fatalf("second registration = %+v, want sequence 2 with capacity 6", second)
	}
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(3), "team-a", 2, 12)

	byOwner, err := ledger.DocumentsByOwner("team-a", 10)
	if err != nil {
		t.Fatalf("DocumentsByOwner() failed: %v", err)
	}
	if len(byOwner) != 2 || byOwner[0].ID != watermarkDocID(3) || byOwner[1].ID != watermarkDocID(1) {
		t.Fatalf("DocumentsByOwner(team-a) = %+v, want the newest document first", byOwner)
	}
	recent, err := ledger.RecentDocuments(2)
	if err != nil {
		t.Fatalf("RecentDocuments() failed: %v", err)
	}
	if len(recent) != 2 || recent[0].ID != watermarkDocID(3) || recent[1].ID != watermarkDocID(2) {
		t.Fatalf("RecentDocuments(2) = %+v, want the two newest documents", recent)
	}
	report, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || report != first {
		t.Fatalf("DocumentReport() = %+v/%v, want %+v", report, err, first)
	}
	stats := ledger.Stats()
	if stats.Documents != 3 || stats.Capacity != 32 || stats.DocumentCapacity != 4 || stats.Sequence != 3 {
		t.Fatalf("Stats() = %+v, want three documents with capacity 32 and default capacity 4", stats)
	}
}

func TestRegisterWatermarkConsumesDocumentCapacity(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(2, 16, 32, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 2, 10)

	first := mustRegisterWatermark(t, ledger, watermarkMarkID(1), watermarkDocID(1), "copy-a", 11)
	wantFirst := impl.WatermarkRecord{
		ID:               watermarkMarkID(1),
		Document:         watermarkDocID(1),
		Label:            "copy-a",
		Sequence:         1,
		DocumentRevision: 1,
		RegisteredAt:     11,
	}
	if first != wantFirst {
		t.Fatalf("RegisterWatermark() = %+v, want %+v", first, wantFirst)
	}
	second := mustRegisterWatermark(t, ledger, watermarkMarkID(2), watermarkDocID(1), "copy-b", 12)
	if second.Sequence != 2 || second.DocumentRevision != 2 {
		t.Fatalf("second watermark = %+v, want sequence 2 under document revision 2", second)
	}
	document, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || document.Active != 2 || document.Watermarks != 2 || document.Revision != 3 || document.Registered != 2 {
		t.Fatalf("DocumentReport() = %+v/%v, want two active watermarks under revision 3", document, err)
	}
	attached, err := ledger.WatermarksByDocument(watermarkDocID(1), 10)
	if err != nil {
		t.Fatalf("WatermarksByDocument() failed: %v", err)
	}
	if len(attached) != 2 || attached[0].ID != watermarkMarkID(2) || attached[1].ID != watermarkMarkID(1) {
		t.Fatalf("WatermarksByDocument() = %+v, want the newest watermark first", attached)
	}
	if active, ok := ledger.ActiveWatermarks(watermarkDocID(1)); !ok || active != 2 {
		t.Fatalf("ActiveWatermarks() = %d/%v, want 2", active, ok)
	}
	report, err := ledger.WatermarkReport(watermarkMarkID(1))
	if err != nil || report != first {
		t.Fatalf("WatermarkReport() = %+v/%v, want %+v", report, err, first)
	}
	stats := ledger.Stats()
	if stats.Registered != 2 || stats.Watermarks != 2 || stats.Active != 2 || stats.Sequence != 1 || stats.WatermarkSequence != 2 {
		t.Fatalf("Stats() = %+v, want two registered watermarks over one document", stats)
	}
}

func TestRevokeWatermarkReturnsCapacity(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(2, 16, 32, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 2, 0)
	mustRegisterWatermark(t, ledger, watermarkMarkID(1), watermarkDocID(1), "copy-a", 1)
	mustRegisterWatermark(t, ledger, watermarkMarkID(2), watermarkDocID(1), "copy-b", 2)

	revoked, err := ledger.RevokeWatermark(watermarkMarkID(1), 3)
	if err != nil {
		t.Fatalf("RevokeWatermark() failed: %v", err)
	}
	if !revoked.Revoked || revoked.RevokedAt != 3 || revoked.Moves != 0 {
		t.Fatalf("RevokeWatermark() = %+v, want revoked at 3", revoked)
	}
	document, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || document.Active != 1 || document.Watermarks != 2 || document.Revision != 4 || document.Revoked != 1 {
		t.Fatalf("DocumentReport() = %+v/%v, want one active of two attached under revision 4", document, err)
	}
	if active, ok := ledger.ActiveWatermarks(watermarkDocID(1)); !ok || active != 1 {
		t.Fatalf("ActiveWatermarks() = %d/%v, want 1", active, ok)
	}
	if _, err := ledger.RevokeWatermark(watermarkMarkID(1), 4); !errors.Is(err, impl.ErrWatermarkRevoked) {
		t.Fatalf("RevokeWatermark(again) = %v, want %v", err, impl.ErrWatermarkRevoked)
	}
	if _, err := ledger.RevokeWatermark(watermarkMarkID(9), 4); !errors.Is(err, impl.ErrWatermarkUnknown) {
		t.Fatalf("RevokeWatermark(unknown) = %v, want %v", err, impl.ErrWatermarkUnknown)
	}
	if _, err := ledger.RevokeWatermark(watermarkMarkID(2), 0); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("RevokeWatermark(before registration) = %v, want %v", err, impl.ErrClockBackwards)
	}
	stats := ledger.Stats()
	if stats.Revoked != 1 || stats.Active != 1 || stats.Watermarks != 2 {
		t.Fatalf("Stats() = %+v, want one revoked watermark and one active", stats)
	}
}

func TestMoveWatermarkBetweenDocuments(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(4, 16, 32, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 1, 0)
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(2), "team-b", 2, 1)
	mustRegisterWatermark(t, ledger, watermarkMarkID(1), watermarkDocID(1), "copy-a", 2)

	moved, err := ledger.MoveWatermark(watermarkMarkID(1), watermarkDocID(2), 3)
	if err != nil {
		t.Fatalf("MoveWatermark() failed: %v", err)
	}
	wantMoved := impl.WatermarkRecord{
		ID:               watermarkMarkID(1),
		Document:         watermarkDocID(2),
		Label:            "copy-a",
		Sequence:         1,
		DocumentRevision: 1,
		RegisteredAt:     2,
		Moves:            1,
	}
	if moved != wantMoved {
		t.Fatalf("MoveWatermark() = %+v, want %+v", moved, wantMoved)
	}
	source, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || source.Active != 0 || source.Watermarks != 0 || source.Revision != 3 || source.Moves != 1 {
		t.Fatalf("source document = %+v/%v, want the watermark moved out under revision 3", source, err)
	}
	target, err := ledger.DocumentReport(watermarkDocID(2))
	if err != nil || target.Active != 1 || target.Watermarks != 1 || target.Revision != 2 || target.Moves != 1 {
		t.Fatalf("target document = %+v/%v, want one watermark under revision 2", target, err)
	}
	if list, err := ledger.WatermarksByDocument(watermarkDocID(1), 10); err != nil || len(list) != 0 {
		t.Fatalf("WatermarksByDocument(source) = %+v/%v, want an empty list", list, err)
	}
	if list, err := ledger.WatermarksByDocument(watermarkDocID(2), 10); err != nil || len(list) != 1 || list[0].ID != watermarkMarkID(1) {
		t.Fatalf("WatermarksByDocument(target) = %+v/%v, want the moved watermark", list, err)
	}
	same, err := ledger.MoveWatermark(watermarkMarkID(1), watermarkDocID(2), 4)
	if err != nil || same != wantMoved {
		t.Fatalf("MoveWatermark(same document) = %+v/%v, want the unchanged record %+v", same, err, wantMoved)
	}
	if target, err := ledger.DocumentReport(watermarkDocID(2)); err != nil || target.Revision != 2 || target.Moves != 1 {
		t.Fatalf("target document after same-document move = %+v/%v, want revision and moves unchanged", target, err)
	}
	back, err := ledger.MoveWatermark(watermarkMarkID(1), watermarkDocID(1), 5)
	if err != nil {
		t.Fatalf("MoveWatermark(back) failed: %v", err)
	}
	if back.Document != watermarkDocID(1) || back.Moves != 2 || back.DocumentRevision != 3 {
		t.Fatalf("MoveWatermark(back) = %+v, want the watermark back under revision 3 with two moves", back)
	}
	if _, err := ledger.MoveWatermark(watermarkMarkID(1), watermarkDocID(9), 6); !errors.Is(err, impl.ErrDocumentUnknown) {
		t.Fatalf("MoveWatermark(unknown target) = %v, want %v", err, impl.ErrDocumentUnknown)
	}
	stats := ledger.Stats()
	if stats.Moved != 2 || stats.Active != 1 || stats.Watermarks != 1 {
		t.Fatalf("Stats() = %+v, want two moves over one active watermark", stats)
	}
}

func TestRegisterWatermarkRejectsInvalidInput(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(2, 16, 32, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 2, 0)

	if _, err := ledger.RegisterWatermark("", watermarkDocID(1), "copy-a", 1); !errors.Is(err, impl.ErrInvalidWatermarkID) {
		t.Fatalf("RegisterWatermark(empty) = %v, want %v", err, impl.ErrInvalidWatermarkID)
	}
	if _, err := ledger.RegisterWatermark(strings.Repeat("w", impl.MaxWatermarkIDBytes+1), watermarkDocID(1), "copy-a", 1); !errors.Is(err, impl.ErrInvalidWatermarkID) {
		t.Fatalf("RegisterWatermark(oversized) = %v, want %v", err, impl.ErrInvalidWatermarkID)
	}
	if _, err := ledger.RegisterWatermark("bad mark", watermarkDocID(1), "copy-a", 1); !errors.Is(err, impl.ErrInvalidWatermarkID) {
		t.Fatalf("RegisterWatermark(whitespace) = %v, want %v", err, impl.ErrInvalidWatermarkID)
	}
	if _, err := ledger.RegisterWatermark(watermarkMarkID(1), watermarkDocID(1), "", 1); !errors.Is(err, impl.ErrInvalidLabel) {
		t.Fatalf("RegisterWatermark(empty label) = %v, want %v", err, impl.ErrInvalidLabel)
	}
	if _, err := ledger.RegisterWatermark(watermarkMarkID(1), watermarkDocID(1), strings.Repeat("l", impl.MaxLabelBytes+1), 1); !errors.Is(err, impl.ErrInvalidLabel) {
		t.Fatalf("RegisterWatermark(oversized label) = %v, want %v", err, impl.ErrInvalidLabel)
	}
	if _, err := ledger.RegisterWatermark(watermarkMarkID(1), watermarkDocID(1), "bad\nlabel", 1); !errors.Is(err, impl.ErrInvalidLabel) {
		t.Fatalf("RegisterWatermark(control label) = %v, want %v", err, impl.ErrInvalidLabel)
	}
	if _, err := ledger.RegisterWatermark(watermarkMarkID(1), "", "copy-a", 1); !errors.Is(err, impl.ErrInvalidDocumentID) {
		t.Fatalf("RegisterWatermark(empty document) = %v, want %v", err, impl.ErrInvalidDocumentID)
	}
	if _, err := ledger.RegisterWatermark(watermarkMarkID(1), watermarkDocID(9), "copy-a", 1); !errors.Is(err, impl.ErrDocumentUnknown) {
		t.Fatalf("RegisterWatermark(unknown document) = %v, want %v", err, impl.ErrDocumentUnknown)
	}
	if _, err := ledger.RegisterWatermark(watermarkMarkID(1), watermarkDocID(1), "copy-a", -1); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("RegisterWatermark(before creation) = %v, want %v", err, impl.ErrClockBackwards)
	}
	stats := ledger.Stats()
	if stats.Invalid != 7 || stats.Registered != 0 || stats.Watermarks != 0 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v, want seven structural rejections and nothing registered", stats)
	}
	document, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || document.Active != 0 || document.Revision != 1 {
		t.Fatalf("DocumentReport() = %+v/%v, want an untouched document", document, err)
	}
}

func TestRegisterWatermarkRejectsDuplicateAndFull(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(1, 16, 32, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 1, 0)
	mustRegisterWatermark(t, ledger, watermarkMarkID(1), watermarkDocID(1), "copy-a", 1)

	if _, err := ledger.RegisterWatermark(watermarkMarkID(1), watermarkDocID(1), "copy-a", 2); !errors.Is(err, impl.ErrWatermarkExists) {
		t.Fatalf("RegisterWatermark(duplicate) = %v, want %v", err, impl.ErrWatermarkExists)
	}
	if _, err := ledger.RegisterWatermark(watermarkMarkID(2), watermarkDocID(1), "copy-b", 3); !errors.Is(err, impl.ErrDocumentFull) {
		t.Fatalf("RegisterWatermark(full document) = %v, want %v", err, impl.ErrDocumentFull)
	}
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(2), "team-b", 1, 4)
	if _, err := ledger.RegisterWatermark(watermarkMarkID(1), watermarkDocID(2), "copy-c", 5); !errors.Is(err, impl.ErrWatermarkExists) {
		t.Fatalf("RegisterWatermark(duplicate across documents) = %v, want %v", err, impl.ErrWatermarkExists)
	}
	document, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || document.Active != 1 || document.Watermarks != 1 || document.Revision != 2 || document.Registered != 1 {
		t.Fatalf("DocumentReport() = %+v/%v, want the rejected attempts not to consume capacity", document, err)
	}
	second, err := ledger.DocumentReport(watermarkDocID(2))
	if err != nil || second.Active != 0 || second.Revision != 1 {
		t.Fatalf("second document = %+v/%v, want it untouched", second, err)
	}
	if stats := ledger.Stats(); stats.Registered != 1 || stats.Watermarks != 1 || stats.WatermarkSequence != 1 {
		t.Fatalf("Stats() = %+v, want a single accepted registration", stats)
	}
}

func TestDocumentCapacityRejectsOverflowWithoutConsuming(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(2, 16, 32, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 2, 10)
	mustRegisterWatermark(t, ledger, watermarkMarkID(1), watermarkDocID(1), "copy-a", 11)
	mustRegisterWatermark(t, ledger, watermarkMarkID(2), watermarkDocID(1), "copy-b", 12)

	if _, err := ledger.RegisterWatermark(watermarkMarkID(3), watermarkDocID(1), "copy-c", 13); !errors.Is(err, impl.ErrDocumentFull) {
		t.Fatalf("RegisterWatermark(overflow) = %v, want %v", err, impl.ErrDocumentFull)
	}
	document, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || document.Active != 2 || document.Watermarks != 2 || document.Revision != 3 || document.Registered != 2 {
		t.Fatalf("DocumentReport() = %+v/%v, want the overflow attempt to leave revision and counters alone", document, err)
	}
	if _, err := ledger.RevokeWatermark(watermarkMarkID(1), 14); err != nil {
		t.Fatalf("RevokeWatermark() failed: %v", err)
	}
	third := mustRegisterWatermark(t, ledger, watermarkMarkID(3), watermarkDocID(1), "copy-c", 15)
	if third.Sequence != 3 || third.DocumentRevision != 4 {
		t.Fatalf("RegisterWatermark(after revocation) = %+v, want sequence 3 under document revision 4", third)
	}
	document, err = ledger.DocumentReport(watermarkDocID(1))
	if err != nil || document.Active != 2 || document.Watermarks != 3 || document.Revision != 5 {
		t.Fatalf("DocumentReport() = %+v/%v, want the returned capacity reused under revision 5", document, err)
	}
	if stats := ledger.Stats(); stats.Registered != 3 || stats.Revoked != 1 || stats.WatermarkSequence != 3 {
		t.Fatalf("Stats() = %+v, want three registrations and one revocation", stats)
	}
}

func TestDocumentAndWatermarkBudgets(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(4, 2, 3, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 4, 0)
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(2), "team-b", 4, 1)
	if _, err := ledger.RegisterDocument(watermarkDocID(3), "team-c", 4, 2); !errors.Is(err, impl.ErrDocumentBudget) {
		t.Fatalf("RegisterDocument(full table) = %v, want %v", err, impl.ErrDocumentBudget)
	}
	mustRegisterWatermark(t, ledger, watermarkMarkID(1), watermarkDocID(1), "copy-a", 3)
	mustRegisterWatermark(t, ledger, watermarkMarkID(2), watermarkDocID(1), "copy-b", 4)
	mustRegisterWatermark(t, ledger, watermarkMarkID(3), watermarkDocID(2), "copy-c", 5)
	if _, err := ledger.RegisterWatermark(watermarkMarkID(4), watermarkDocID(2), "copy-d", 6); !errors.Is(err, impl.ErrWatermarkBudget) {
		t.Fatalf("RegisterWatermark(full budget) = %v, want %v", err, impl.ErrWatermarkBudget)
	}
	stats := ledger.Stats()
	if stats.Documents != 2 || stats.Watermarks != 3 || stats.Registered != 3 || stats.Capacity != 3 || stats.DocumentCapacity != 4 {
		t.Fatalf("Stats() = %+v, want two documents and three watermarks at the budget", stats)
	}
	if _, err := ledger.RevokeWatermark(watermarkMarkID(3), 7); err != nil {
		t.Fatalf("RevokeWatermark() failed: %v", err)
	}
	swept, err := ledger.Sweep(7)
	if err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	if swept.Removed != 1 || swept.Remaining != 0 || swept.Watermarks != 2 || swept.Documents != 2 {
		t.Fatalf("Sweep() = %+v, want one revoked watermark released", swept)
	}
	fourth := mustRegisterWatermark(t, ledger, watermarkMarkID(4), watermarkDocID(2), "copy-d", 8)
	if fourth.Sequence != 4 || fourth.DocumentRevision != 2 {
		t.Fatalf("RegisterWatermark(after sweep) = %+v, want sequence 4 under document revision 2", fourth)
	}
	if stats := ledger.Stats(); stats.Registered != 4 || stats.Swept != 1 || stats.Watermarks != 3 {
		t.Fatalf("Stats() = %+v, want the budget released by the sweep", stats)
	}
}

func TestRemoveDocumentRejectsNonEmpty(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(4, 8, 16, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 4, 0)
	mustRegisterWatermark(t, ledger, watermarkMarkID(1), watermarkDocID(1), "copy-a", 1)

	if err := ledger.RemoveDocument(watermarkDocID(1)); !errors.Is(err, impl.ErrDocumentNotEmpty) {
		t.Fatalf("RemoveDocument(active watermark) = %v, want %v", err, impl.ErrDocumentNotEmpty)
	}
	if _, err := ledger.RevokeWatermark(watermarkMarkID(1), 2); err != nil {
		t.Fatalf("RevokeWatermark() failed: %v", err)
	}
	if err := ledger.RemoveDocument(watermarkDocID(1)); !errors.Is(err, impl.ErrDocumentNotEmpty) {
		t.Fatalf("RemoveDocument(revoked watermark attached) = %v, want %v", err, impl.ErrDocumentNotEmpty)
	}
	if _, err := ledger.Sweep(2); err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	document, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || document.Active != 0 || document.Watermarks != 0 || document.Revision != 4 {
		t.Fatalf("DocumentReport() = %+v/%v, want the document emptied under revision 4", document, err)
	}
	if err := ledger.RemoveDocument(watermarkDocID(1)); err != nil {
		t.Fatalf("RemoveDocument(empty) = %v, want nil", err)
	}
	if ledger.DocumentCount() != 0 {
		t.Fatalf("DocumentCount() = %d, want 0", ledger.DocumentCount())
	}
	if err := ledger.RemoveDocument(watermarkDocID(1)); !errors.Is(err, impl.ErrDocumentUnknown) {
		t.Fatalf("RemoveDocument(already removed) = %v, want %v", err, impl.ErrDocumentUnknown)
	}
	if stats := ledger.Stats(); stats.RemovedDocuments != 1 || stats.Documents != 0 {
		t.Fatalf("Stats() = %+v, want one removed document", stats)
	}
}

func TestSweepRevokedWatermarksUpToBatch(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(8, 16, 32, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 8, 0)
	for i := 1; i <= 4; i++ {
		mustRegisterWatermark(t, ledger, watermarkMarkID(i), watermarkDocID(1), "copy", int64(i))
	}
	for i := 1; i <= 3; i++ {
		if _, err := ledger.RevokeWatermark(watermarkMarkID(i), int64(4+i)); err != nil {
			t.Fatalf("RevokeWatermark(%d) failed: %v", i, err)
		}
	}

	early, err := ledger.Sweep(4)
	if err != nil {
		t.Fatalf("Sweep(early) failed: %v", err)
	}
	if early.Removed != 0 || early.Remaining != 3 || early.Watermarks != 4 {
		t.Fatalf("Sweep(early) = %+v, want nothing released", early)
	}
	first, err := ledger.Sweep(6)
	if err != nil {
		t.Fatalf("Sweep(first) failed: %v", err)
	}
	if first.Removed != 2 || first.Remaining != 1 || first.Watermarks != 2 {
		t.Fatalf("Sweep(first) = %+v, want two released with one left", first)
	}
	document, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || document.Watermarks != 2 || document.Active != 1 || document.Revision != 10 || document.Swept != 2 {
		t.Fatalf("DocumentReport() = %+v/%v, want two sweeps recorded under revision 10", document, err)
	}
	second, err := ledger.Sweep(7)
	if err != nil {
		t.Fatalf("Sweep(second) failed: %v", err)
	}
	if second.Removed != 1 || second.Remaining != 0 || second.Watermarks != 1 {
		t.Fatalf("Sweep(second) = %+v, want the last revoked watermark released", second)
	}
	third, err := ledger.Sweep(7)
	if err != nil {
		t.Fatalf("Sweep(third) failed: %v", err)
	}
	if third.Removed != 0 || third.Remaining != 0 {
		t.Fatalf("Sweep(third) = %+v, want an empty sweep", third)
	}
	if stats := ledger.Stats(); stats.Swept != 3 || stats.Watermarks != 1 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want three swept watermarks and one active left", stats)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(4, 8, 16, 2))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 4, 0)
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(2), "team-b", 4, 1)
	mustRegisterWatermark(t, ledger, watermarkMarkID(1), watermarkDocID(1), "copy-a", 2)
	mustRegisterWatermark(t, ledger, watermarkMarkID(2), watermarkDocID(1), "copy-b", 3)
	mustRegisterWatermark(t, ledger, watermarkMarkID(3), watermarkDocID(2), "copy-c", 4)
	if _, err := ledger.RevokeWatermark(watermarkMarkID(2), 5); err != nil {
		t.Fatalf("RevokeWatermark() failed: %v", err)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustRegisterWatermark(t, ledger, watermarkMarkID(4), watermarkDocID(2), "copy-d", 6)
	if _, err := ledger.Sweep(6); err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(3), "team-c", 4, 7)
	if _, err := ledger.RevokeWatermark(watermarkMarkID(1), 8); err != nil {
		t.Fatalf("RevokeWatermark(after snapshot) failed: %v", err)
	}

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if ledger.DocumentCount() != 2 || ledger.WatermarkCount() != 3 || ledger.Sequence() != 2 || ledger.WatermarkSequence() != 3 {
		t.Fatalf("gauges after restore = documents %d, watermarks %d, sequences %d/%d; want 2, 3, 2, 3",
			ledger.DocumentCount(), ledger.WatermarkCount(), ledger.Sequence(), ledger.WatermarkSequence())
	}
	first, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || first.Active != 1 || first.Watermarks != 2 || first.Revision != 4 || first.Revoked != 1 {
		t.Fatalf("restored first document = %+v/%v, want one active of two attached under revision 4", first, err)
	}
	second, err := ledger.DocumentReport(watermarkDocID(2))
	if err != nil || second.Active != 1 || second.Watermarks != 1 || second.Revision != 2 {
		t.Fatalf("restored second document = %+v/%v, want one active watermark under revision 2", second, err)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if ledger.DocumentCount() != 2 || ledger.WatermarkCount() != 3 {
		t.Fatalf("gauges after broken restore = documents %d, watermarks %d; want 2 and 3",
			ledger.DocumentCount(), ledger.WatermarkCount())
	}
	if _, err := ledger.RevokeWatermark(watermarkMarkID(1), 9); err != nil {
		t.Fatalf("RevokeWatermark(after restore) failed: %v", err)
	}
	fourth := mustRegisterWatermark(t, ledger, watermarkMarkID(4), watermarkDocID(2), "copy-d", 10)
	if fourth.Sequence != 4 || fourth.DocumentRevision != 2 {
		t.Fatalf("RegisterWatermark(after restore) = %+v, want sequence 4 under document revision 2", fourth)
	}
	stats := ledger.Stats()
	if stats.Registered != 4 || stats.Revoked != 2 || stats.Swept != 0 || stats.Restores != 1 {
		t.Fatalf("Stats() = %+v, want the restored counters continued by the follow-up operations", stats)
	}
}

func TestConcurrentDistinctWatermarksRegisterOnce(t *testing.T) {
	ledger := impl.NewDLPWatermarkLedger(watermarkConfig(32, 16, 64, 4))
	mustRegisterWatermarkDocument(t, ledger, watermarkDocID(1), "team-a", 32, 0)

	const workers = 16
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			record, err := ledger.RegisterWatermark(watermarkMarkID(i+1), watermarkDocID(1), "batch", 1)
			if err != nil {
				errs <- fmt.Errorf("RegisterWatermark(%q): %w", watermarkMarkID(i+1), err)
				return
			}
			if record.Document != watermarkDocID(1) || record.Moves != 0 || record.Revoked {
				errs <- fmt.Errorf("RegisterWatermark(%q) = %+v, want a fresh attachment", watermarkMarkID(i+1), record)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent registrations failed: %v", failed, <-errs)
	}

	document, err := ledger.DocumentReport(watermarkDocID(1))
	if err != nil || document.Active != workers || document.Watermarks != workers || document.Revision != workers+1 || document.Registered != workers {
		t.Fatalf("DocumentReport() = %+v/%v, want %d active watermarks under revision %d", document, err, workers, workers+1)
	}
	stats := ledger.Stats()
	if stats.Registered != workers || stats.Watermarks != workers || stats.Active != workers || stats.WatermarkSequence != workers {
		t.Fatalf("Stats() = %+v, want %d registrations", stats, workers)
	}
	for i := 0; i < workers; i++ {
		report, err := ledger.WatermarkReport(watermarkMarkID(i + 1))
		if err != nil || report.Document != watermarkDocID(1) || report.Sequence != uint64(i+1) {
			t.Fatalf("WatermarkReport(%q) = %+v/%v, want sequence %d", watermarkMarkID(i+1), report, err, i+1)
		}
	}
}

package task

import (
	"errors"
	"fmt"
	"testing"

	impl "gsb/batch69-go-infra-object-legal-hold"
)

func TestExportLoadContinuesNextSequenceAndTimeline(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-reload-seq", "v1", "sha-reload-seq", 32)
	armTestRetention(t, r, "obj-reload-seq", "v1", 1000)

	if _, err := r.Tick(10); err != nil {
		t.Fatalf("Tick(10) failed: %v", err)
	}
	first := fileTestIntent(t, r, "obj-reload-seq", "v1", "alice")
	if first.Sequence != 1 || first.FiledAt != 10 || first.NotBefore != 40 {
		t.Fatalf("first intent = %+v, want sequence 1 with grace ending at 40", first)
	}
	if _, err := r.Tick(40); err != nil {
		t.Fatalf("Tick(40) failed: %v", err)
	}
	if _, err := r.Arbitrate(first.IntentID); err != nil {
		t.Fatalf("Arbitrate first intent failed: %v", err)
	}

	data, err := r.ExportTimeline()
	if err != nil {
		t.Fatalf("ExportTimeline failed: %v", err)
	}
	restored := impl.NewRetentionArbiter(testRetentionBounds())
	if err := restored.LoadTimeline(data); err != nil {
		t.Fatalf("LoadTimeline failed: %v", err)
	}

	loadedFirst, ok := restored.IntentOf(first.IntentID)
	if !ok || loadedFirst.State != impl.IntentGranted || loadedFirst.Sequence != 1 ||
		loadedFirst.FiledAt != 10 || loadedFirst.NotBefore != 40 {
		t.Fatalf("loaded first intent = %+v/%v, want original sequence and grace window", loadedFirst, ok)
	}

	if _, err := restored.DismissIntent(first.IntentID, "second cycle"); err != nil {
		t.Fatalf("DismissIntent after load failed: %v", err)
	}
	second, err := restored.FileIntent("obj-reload-seq", "v1", "bob")
	if err != nil {
		t.Fatalf("FileIntent after load failed: %v", err)
	}
	wantID := fmt.Sprintf("intent-%012d", 2)
	if second.Sequence != 2 || second.IntentID != wantID || second.FiledAt != 40 || second.NotBefore != 70 {
		t.Fatalf("second intent = %+v, want sequence %d/%s filed at 40 and mature at 70", second, 2, wantID)
	}

	if _, err := restored.Tick(70); err != nil {
		t.Fatalf("Tick(70) failed: %v", err)
	}
	if _, err := restored.Arbitrate(second.IntentID); err != nil {
		t.Fatalf("Arbitrate second intent failed: %v", err)
	}
	if _, err := restored.Tick(1000); err != nil {
		t.Fatalf("Tick(1000) failed: %v", err)
	}
	committed, err := restored.CommitIntent(second.IntentID)
	if err != nil {
		t.Fatalf("CommitIntent after reload failed: %v", err)
	}
	if committed.Sequence != 2 || committed.State != impl.IntentCommitted {
		t.Fatalf("committed intent = %+v, want sequence 2 committed", committed)
	}
	version, ok := restored.VersionOf("obj-reload-seq", "v1")
	if !ok || !version.Deleted || version.Marker != 2 {
		t.Fatalf("restored version = %+v/%v, want marker 2", version, ok)
	}
	stats := restored.Stats()
	if stats.Committed != 1 || stats.Dismissed != 1 || stats.Pending != 0 || stats.Granted != 0 || stats.Armed != 0 {
		t.Fatalf("restored stats = %+v, want aligned terminal counters", stats)
	}
}

func TestGrantWithoutGuardIsFencedByLaterArm(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-no-guard-rearm", "v1", "sha-no-guard", 11)
	intent := fileTestIntent(t, r, "obj-no-guard-rearm", "v1", "alice")
	if _, err := r.Tick(30); err != nil {
		t.Fatalf("Tick(30) failed: %v", err)
	}
	granted, err := r.Arbitrate(intent.IntentID)
	if err != nil {
		t.Fatalf("Arbitrate without a guard failed: %v", err)
	}
	if granted.State != impl.IntentGranted || granted.Sequence != 1 {
		t.Fatalf("grant = %+v, want the first granted intent", granted)
	}

	guard, err := r.ArmRetention("obj-no-guard-rearm", "v1", 1000)
	if err != nil {
		t.Fatalf("ArmRetention after an unguarded grant failed: %v", err)
	}
	if guard.Generation != 1 || !guard.Armed {
		t.Fatalf("new guard = %+v, want armed generation 1", guard)
	}
	if _, err := r.CommitIntent(intent.IntentID); !errors.Is(err, impl.ErrIntentState) {
		t.Fatalf("commit after guard arm error = %v, want ErrIntentState", err)
	}
	version, ok := r.VersionOf("obj-no-guard-rearm", "v1")
	if !ok || version.Deleted || version.Marker != 0 {
		t.Fatalf("version = %+v/%v, want no delete marker after stale grant", version, ok)
	}
}

func TestDeletedVersionCannotStartAnotherLifecycle(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-deleted-terminal", "v1", "sha-deleted", 19)
	intent := fileTestIntent(t, r, "obj-deleted-terminal", "v1", "alice")
	if _, err := r.Tick(30); err != nil {
		t.Fatalf("Tick(30) failed: %v", err)
	}
	if _, err := r.Arbitrate(intent.IntentID); err != nil {
		t.Fatalf("Arbitrate before terminal commit failed: %v", err)
	}
	if _, err := r.CommitIntent(intent.IntentID); err != nil {
		t.Fatalf("CommitIntent failed: %v", err)
	}

	if _, err := r.FileIntent("obj-deleted-terminal", "v1", "bob"); !errors.Is(err, impl.ErrVersionDeleted) {
		t.Fatalf("FileIntent after commit error = %v, want ErrVersionDeleted", err)
	}
	if _, err := r.ArmRetention("obj-deleted-terminal", "v1", 1000); !errors.Is(err, impl.ErrVersionDeleted) {
		t.Fatalf("ArmRetention after commit error = %v, want ErrVersionDeleted", err)
	}

	data, err := r.ExportTimeline()
	if err != nil {
		t.Fatalf("ExportTimeline after commit failed: %v", err)
	}
	restored := impl.NewRetentionArbiter(testRetentionBounds())
	if err := restored.LoadTimeline(data); err != nil {
		t.Fatalf("LoadTimeline after commit failed: %v", err)
	}
	if _, err := restored.FileIntent("obj-deleted-terminal", "v1", "carol"); !errors.Is(err, impl.ErrVersionDeleted) {
		t.Fatalf("FileIntent after reload error = %v, want ErrVersionDeleted", err)
	}
	version, ok := restored.VersionOf("obj-deleted-terminal", "v1")
	if !ok || !version.Deleted || version.Marker != intent.Sequence {
		t.Fatalf("restored version = %+v/%v, want marker %d", version, ok, intent.Sequence)
	}
	if stats := restored.Stats(); stats.Committed != 1 || stats.Pending != 0 || stats.Granted != 0 || stats.Armed != 0 {
		t.Fatalf("restored stats = %+v, want one committed terminal lifecycle", stats)
	}
}

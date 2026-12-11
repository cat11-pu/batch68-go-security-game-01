package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-infra-object-legal-hold"
)

func testRetentionBounds() impl.RetentionBounds {
	return impl.RetentionBounds{
		MaxVersions:         8,
		MaxPending:          4,
		MaxRetentionSeconds: 3600,
		MaxGraceSeconds:     30,
	}
}

func registerTestVersion(t *testing.T, r *impl.RetentionArbiter, objectID, versionID, digest string, size int64) impl.Version {
	t.Helper()
	version, err := r.RegisterVersion(objectID, versionID, digest, size)
	if err != nil {
		t.Fatalf("RegisterVersion(%q, %q) failed: %v", objectID, versionID, err)
	}
	return version
}

func armTestRetention(t *testing.T, r *impl.RetentionArbiter, objectID, versionID string, until int64) impl.Guard {
	t.Helper()
	guard, err := r.ArmRetention(objectID, versionID, until)
	if err != nil {
		t.Fatalf("ArmRetention(%q, %q, %d) failed: %v", objectID, versionID, until, err)
	}
	return guard
}

func fileTestIntent(t *testing.T, r *impl.RetentionArbiter, objectID, versionID, requester string) impl.Intent {
	t.Helper()
	intent, err := r.FileIntent(objectID, versionID, requester)
	if err != nil {
		t.Fatalf("FileIntent(%q, %q) failed: %v", objectID, versionID, err)
	}
	return intent
}

func TestApplyPolicyReplacesBounds(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	next := impl.RetentionBounds{
		MaxVersions:         12,
		MaxPending:          6,
		MaxRetentionSeconds: 7200,
		MaxGraceSeconds:     60,
	}
	if err := r.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy failed: %v", err)
	}
	if got := r.Bounds(); got != next {
		t.Fatalf("Bounds() = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	cases := []impl.RetentionBounds{
		{MaxVersions: 0, MaxPending: 4, MaxRetentionSeconds: 3600, MaxGraceSeconds: 30},
		{MaxVersions: 4, MaxPending: 0, MaxRetentionSeconds: 3600, MaxGraceSeconds: 30},
		{MaxVersions: 4, MaxPending: 4, MaxRetentionSeconds: 0, MaxGraceSeconds: 30},
		{MaxVersions: 4, MaxPending: 4, MaxRetentionSeconds: 3600, MaxGraceSeconds: 0},
	}
	for i, bounds := range cases {
		if err := r.ApplyPolicy(bounds); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyPolicy(%+v) error = %v, want ErrInvalidArgument", i, bounds, err)
		}
	}
	if got := r.Bounds(); got != testRetentionBounds() {
		t.Fatalf("Bounds() = %+v, want the original bounds after rejected updates", got)
	}
}

func TestRegisterVersionStartsAtFirstGeneration(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	version := registerTestVersion(t, r, "obj-1", "v1", "sha-aaa", 120)
	if version.ObjectID != "obj-1" || version.VersionID != "v1" || version.Digest != "sha-aaa" || version.Size != 120 {
		t.Fatalf("version = %+v, want the registered version", version)
	}
	if version.Generation != 1 || version.Deleted || version.Marker != 0 {
		t.Fatalf("version = %+v, want generation 1 without a delete marker", version)
	}
	stored, ok := r.VersionOf("obj-1", "v1")
	if !ok || stored != version {
		t.Fatalf("VersionOf = %+v/%v, want the registered version", stored, ok)
	}
	if count := r.ObjectCount(); count != 1 {
		t.Fatalf("ObjectCount() = %d, want 1", count)
	}
	if !r.CanDelete("obj-1", "v1") {
		t.Fatal("CanDelete = false, want true for a version without retention")
	}
	if stats := r.Stats(); stats.Versions != 1 || stats.Objects != 1 || stats.TotalBytes != 120 {
		t.Fatalf("Stats() = %+v, want one version of 120 bytes", stats)
	}
}

func TestArmRetentionRaisesGuardGeneration(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-2", "v1", "sha-bbb", 80)
	guard := armTestRetention(t, r, "obj-2", "v1", 1000)
	if guard.Until != 1000 || guard.Generation != 1 || !guard.Armed || guard.Expired {
		t.Fatalf("guard = %+v, want the first retention generation until 1000", guard)
	}
	if r.CanDelete("obj-2", "v1") {
		t.Fatal("CanDelete = true, want false while retention is armed")
	}
	advanced, err := r.AdvanceRetention("obj-2", "v1", 2000)
	if err != nil {
		t.Fatalf("AdvanceRetention failed: %v", err)
	}
	if advanced.Until != 2000 || advanced.Generation != 2 {
		t.Fatalf("guard = %+v, want the second generation until 2000", advanced)
	}
	if _, err := r.AdvanceRetention("obj-2", "v1", 1500); !errors.Is(err, impl.ErrRetentionRewind) {
		t.Fatalf("backward deadline error = %v, want ErrRetentionRewind", err)
	}
	if gen := r.RetentionGeneration("obj-2", "v1"); gen != 2 {
		t.Fatalf("RetentionGeneration() = %d, want 2", gen)
	}
	expired, err := r.Tick(2000)
	if err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if expired != 1 {
		t.Fatalf("Tick expired %d guards, want 1 at the exact deadline", expired)
	}
	stored, ok := r.GuardOf("obj-2", "v1")
	if !ok || stored.Armed || !stored.Expired {
		t.Fatalf("guard = %+v/%v, want the expired guard", stored, ok)
	}
	if !r.CanDelete("obj-2", "v1") {
		t.Fatal("CanDelete = false, want true after the deadline")
	}
	if count := r.ArmedCount(); count != 0 {
		t.Fatalf("ArmedCount() = %d, want 0 after expiry", count)
	}
	dropped, err := r.DropRetention("obj-2", "v1")
	if err != nil {
		t.Fatalf("DropRetention failed: %v", err)
	}
	if dropped.Armed {
		t.Fatalf("guard = %+v, want an unarmed guard after the drop", dropped)
	}
	if _, ok := r.GuardOf("obj-2", "v1"); ok {
		t.Fatal("GuardOf still reports a guard after the drop")
	}
	if guards := r.GuardsOf("obj-2"); len(guards) != 0 {
		t.Fatalf("GuardsOf = %+v, want no guards after the drop", guards)
	}
}

func TestFileIntentAssignsSequenceAndGrace(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-3", "v1", "sha-ccc", 60)
	if _, err := r.Tick(10); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	intent := fileTestIntent(t, r, "obj-3", "v1", "alice")
	if intent.Sequence != 1 || intent.State != impl.IntentFiled {
		t.Fatalf("intent = %+v, want the first filed intent", intent)
	}
	if intent.FiledAt != 10 || intent.NotBefore != 40 {
		t.Fatalf("intent = %+v, want a grace window ending at 40", intent)
	}
	head, ok := r.HeadIntent("obj-3")
	if !ok || head.IntentID != intent.IntentID {
		t.Fatalf("HeadIntent = %+v/%v, want the filed intent", head, ok)
	}
	if intents := r.IntentsOf("obj-3"); len(intents) != 1 || intents[0].Requester != "alice" {
		t.Fatalf("IntentsOf = %+v, want the single pending intent", intents)
	}
	if pending := r.PendingIntents(); pending != 1 {
		t.Fatalf("PendingIntents() = %d, want 1", pending)
	}
	if stats := r.Stats(); stats.Pending != 1 || stats.Granted != 0 {
		t.Fatalf("Stats() = %+v, want one pending intent", stats)
	}
}

func TestArbitrateAfterGraceThenCommit(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-4", "v1", "sha-ddd", 140)
	armTestRetention(t, r, "obj-4", "v1", 100)
	intent := fileTestIntent(t, r, "obj-4", "v1", "alice")
	if _, err := r.Arbitrate(intent.IntentID); !errors.Is(err, impl.ErrGraceOpen) {
		t.Fatalf("arbitration inside the grace window error = %v, want ErrGraceOpen", err)
	}
	if _, err := r.Tick(30); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	granted, err := r.Arbitrate(intent.IntentID)
	if err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}
	if granted.State != impl.IntentGranted {
		t.Fatalf("intent = %+v, want the granted state", granted)
	}
	if _, err := r.CommitIntent(intent.IntentID); !errors.Is(err, impl.ErrRetentionActive) {
		t.Fatalf("commit under an armed guard error = %v, want ErrRetentionActive", err)
	}
	if _, err := r.Tick(100); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	committed, err := r.CommitIntent(intent.IntentID)
	if err != nil {
		t.Fatalf("CommitIntent failed: %v", err)
	}
	if committed.State != impl.IntentCommitted {
		t.Fatalf("intent = %+v, want the committed state", committed)
	}
	version, ok := r.VersionOf("obj-4", "v1")
	if !ok || !version.Deleted || version.Marker != intent.Sequence {
		t.Fatalf("version = %+v/%v, want the delete marker of the committed intent", version, ok)
	}
	if _, ok := r.GuardOf("obj-4", "v1"); ok {
		t.Fatal("GuardOf still reports the guard after the commit")
	}
	if stats := r.Stats(); stats.Committed != 1 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want one committed intent and no pending intents", stats)
	}
}

func TestDismissIntentReleasesPendingSlot(t *testing.T) {
	bounds := testRetentionBounds()
	bounds.MaxPending = 1
	r := impl.NewRetentionArbiter(bounds)
	registerTestVersion(t, r, "obj-5", "v1", "sha-eee", 70)
	first := fileTestIntent(t, r, "obj-5", "v1", "alice")
	dismissed, err := r.DismissIntent(first.IntentID, "duplicate")
	if err != nil {
		t.Fatalf("DismissIntent failed: %v", err)
	}
	if dismissed.State != impl.IntentDismissed || dismissed.Reason != "duplicate" {
		t.Fatalf("intent = %+v, want the dismissed intent with its reason", dismissed)
	}
	if pending := r.PendingIntents(); pending != 0 {
		t.Fatalf("PendingIntents() = %d, want 0 after the dismissal", pending)
	}
	second := fileTestIntent(t, r, "obj-5", "v1", "bob")
	if second.Sequence != 2 || second.State != impl.IntentFiled {
		t.Fatalf("intent = %+v, want a new filed intent with sequence 2", second)
	}
	if stats := r.Stats(); stats.Dismissed != 1 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one dismissal and one pending intent", stats)
	}
}

func TestExportTimelineKeepsQueue(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-6", "v1", "sha-fff", 100)
	armTestRetention(t, r, "obj-6", "v1", 1500)
	if _, err := r.Tick(10); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	intent := fileTestIntent(t, r, "obj-6", "v1", "alice")
	if _, err := r.Tick(40); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if _, err := r.Arbitrate(intent.IntentID); err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}
	data, err := r.ExportTimeline()
	if err != nil {
		t.Fatalf("ExportTimeline failed: %v", err)
	}
	restored := impl.NewRetentionArbiter(testRetentionBounds())
	if err := restored.LoadTimeline(data); err != nil {
		t.Fatalf("LoadTimeline failed: %v", err)
	}
	version, ok := restored.VersionOf("obj-6", "v1")
	if !ok || version.Size != 100 || version.Generation != 1 || version.Deleted {
		t.Fatalf("restored version = %+v/%v, want the live version", version, ok)
	}
	guard, ok := restored.GuardOf("obj-6", "v1")
	if !ok || guard.Until != 1500 || guard.Generation != 1 || !guard.Armed {
		t.Fatalf("restored guard = %+v/%v, want the armed first generation", guard, ok)
	}
	storedIntent, ok := restored.IntentOf(intent.IntentID)
	if !ok || storedIntent.State != impl.IntentGranted || storedIntent.Sequence != 1 {
		t.Fatalf("restored intent = %+v/%v, want the granted first intent", storedIntent, ok)
	}
	if storedIntent.FiledAt != 10 || storedIntent.NotBefore != 40 {
		t.Fatalf("restored intent = %+v, want the original grace window", storedIntent)
	}
	if pending := restored.PendingIntents(); pending != 1 {
		t.Fatalf("PendingIntents() = %d, want 1 after the load", pending)
	}
	if stats := restored.Stats(); stats.Versions != 1 || stats.Pending != 1 || stats.Granted != 1 || stats.TotalBytes != 100 {
		t.Fatalf("restored Stats() = %+v, want one version, one granted intent and 100 bytes", stats)
	}
	if _, err := restored.CommitIntent(intent.IntentID); !errors.Is(err, impl.ErrRetentionActive) {
		t.Fatalf("commit after load error = %v, want ErrRetentionActive", err)
	}
	if err := restored.LoadTimeline(nil); !errors.Is(err, impl.ErrBadTimeline) {
		t.Fatalf("nil timeline error = %v, want ErrBadTimeline", err)
	}
	if err := restored.LoadTimeline(data[:len(data)/2]); !errors.Is(err, impl.ErrBadTimeline) {
		t.Fatalf("truncated timeline error = %v, want ErrBadTimeline", err)
	}
	if err := restored.LoadTimeline([]byte("{not-a-timeline")); !errors.Is(err, impl.ErrBadTimeline) {
		t.Fatalf("bad timeline error = %v, want ErrBadTimeline", err)
	}
	if pending := restored.PendingIntents(); pending != 1 {
		t.Fatalf("PendingIntents() = %d, want the state untouched by malformed loads", pending)
	}
}

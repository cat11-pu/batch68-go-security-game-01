package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-object-legal-hold"
)

func TestCommitWaitsForRetentionDeadline(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-7", "v1", "sha-ggg", 110)
	armTestRetention(t, r, "obj-7", "v1", 1000)
	intent := fileTestIntent(t, r, "obj-7", "v1", "alice")
	if _, err := r.Tick(30); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if _, err := r.Arbitrate(intent.IntentID); err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}
	if _, err := r.CommitIntent(intent.IntentID); !errors.Is(err, impl.ErrRetentionActive) {
		t.Fatalf("commit under retention error = %v, want ErrRetentionActive", err)
	}
	if _, err := r.Tick(999); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if _, err := r.CommitIntent(intent.IntentID); !errors.Is(err, impl.ErrRetentionActive) {
		t.Fatalf("commit one tick before the deadline error = %v, want ErrRetentionActive", err)
	}
	expired, err := r.Tick(1000)
	if err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if expired != 1 {
		t.Fatalf("Tick expired %d guards, want 1 at the exact deadline", expired)
	}
	committed, err := r.CommitIntent(intent.IntentID)
	if err != nil {
		t.Fatalf("CommitIntent at the deadline failed: %v", err)
	}
	if committed.State != impl.IntentCommitted {
		t.Fatalf("intent = %+v, want the committed state", committed)
	}
	version, ok := r.VersionOf("obj-7", "v1")
	if !ok || !version.Deleted || version.Marker != 1 {
		t.Fatalf("version = %+v/%v, want the first delete marker", version, ok)
	}
	if stats := r.Stats(); stats.Committed != 1 || stats.Armed != 0 {
		t.Fatalf("Stats() = %+v, want one commit and no armed guards", stats)
	}
}

func TestDropRetentionRejectsPendingIntent(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-8", "v1", "sha-hhh", 60)
	armTestRetention(t, r, "obj-8", "v1", 1000)
	fileTestIntent(t, r, "obj-8", "v1", "alice")
	if _, err := r.DropRetention("obj-8", "v1"); !errors.Is(err, impl.ErrIntentPending) {
		t.Fatalf("drop with a pending intent error = %v, want ErrIntentPending", err)
	}
	guard, ok := r.GuardOf("obj-8", "v1")
	if !ok || !guard.Armed {
		t.Fatalf("guard = %+v/%v, want the guard still armed", guard, ok)
	}
	version, ok := r.VersionOf("obj-8", "v1")
	if !ok || version.Deleted {
		t.Fatalf("version = %+v/%v, want the version untouched", version, ok)
	}
}

func TestFileIntentRejectsDuplicateForVersion(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-9", "v1", "sha-iii", 50)
	first := fileTestIntent(t, r, "obj-9", "v1", "alice")
	if _, err := r.FileIntent("obj-9", "v1", "bob"); !errors.Is(err, impl.ErrIntentExists) {
		t.Fatalf("duplicate intent error = %v, want ErrIntentExists", err)
	}
	if pending := r.PendingIntents(); pending != 1 {
		t.Fatalf("PendingIntents() = %d, want 1 after the rejected duplicate", pending)
	}
	intents := r.IntentsOf("obj-9")
	if len(intents) != 1 || intents[0].IntentID != first.IntentID || intents[0].Requester != "alice" {
		t.Fatalf("IntentsOf = %+v, want only the first requester", intents)
	}
	head, ok := r.HeadIntent("obj-9")
	if !ok || head.Sequence != 1 {
		t.Fatalf("HeadIntent = %+v/%v, want the first intent", head, ok)
	}
}

func TestArbitrateRejectsOutOfOrderIntent(t *testing.T) {
	r := impl.NewRetentionArbiter(testRetentionBounds())
	registerTestVersion(t, r, "obj-10", "v1", "sha-jjj", 40)
	registerTestVersion(t, r, "obj-10", "v2", "sha-kkk", 50)
	armTestRetention(t, r, "obj-10", "v1", 1000)
	armTestRetention(t, r, "obj-10", "v2", 1000)
	if _, err := r.Tick(30); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	first := fileTestIntent(t, r, "obj-10", "v1", "alice")
	second := fileTestIntent(t, r, "obj-10", "v2", "bob")
	if _, err := r.Tick(60); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if _, err := r.Arbitrate(second.IntentID); !errors.Is(err, impl.ErrIntentOrder) {
		t.Fatalf("out-of-order arbitration error = %v, want ErrIntentOrder", err)
	}
	granted, err := r.Arbitrate(first.IntentID)
	if err != nil {
		t.Fatalf("Arbitrate of the oldest intent failed: %v", err)
	}
	if granted.State != impl.IntentGranted || granted.Sequence != 1 {
		t.Fatalf("intent = %+v, want the first intent granted", granted)
	}
	stored, ok := r.IntentOf(second.IntentID)
	if !ok || stored.State != impl.IntentFiled {
		t.Fatalf("second intent = %+v/%v, want it still filed", stored, ok)
	}
}

func TestVersionCapEnforced(t *testing.T) {
	bounds := testRetentionBounds()
	bounds.MaxVersions = 2
	r := impl.NewRetentionArbiter(bounds)
	registerTestVersion(t, r, "obj-11", "v1", "sha-1", 10)
	registerTestVersion(t, r, "obj-11", "v2", "sha-2", 20)
	if _, err := r.RegisterVersion("obj-11", "v3", "sha-3", 30); !errors.Is(err, impl.ErrVersionCap) {
		t.Fatalf("registration over version capacity error = %v, want ErrVersionCap", err)
	}
	if count := r.VersionCount(); count != 2 {
		t.Fatalf("VersionCount() = %d, want 2 after the rejected registration", count)
	}
	if stats := r.Stats(); stats.Versions != 2 || stats.TotalBytes != 30 {
		t.Fatalf("Stats() = %+v, want two versions of 30 bytes", stats)
	}
}

func TestIntentCapEnforced(t *testing.T) {
	bounds := testRetentionBounds()
	bounds.MaxPending = 2
	r := impl.NewRetentionArbiter(bounds)
	registerTestVersion(t, r, "obj-12", "v1", "sha-1", 10)
	registerTestVersion(t, r, "obj-12", "v2", "sha-2", 20)
	registerTestVersion(t, r, "obj-12", "v3", "sha-3", 30)
	fileTestIntent(t, r, "obj-12", "v1", "alice")
	fileTestIntent(t, r, "obj-12", "v2", "bob")
	if _, err := r.FileIntent("obj-12", "v3", "carol"); !errors.Is(err, impl.ErrIntentCap) {
		t.Fatalf("filing over intent capacity error = %v, want ErrIntentCap", err)
	}
	if _, err := r.FileIntent("obj-12", "v1", "dave"); !errors.Is(err, impl.ErrIntentExists) {
		t.Fatalf("duplicate on a full queue error = %v, want ErrIntentExists", err)
	}
	if pending := r.PendingIntents(); pending != 2 {
		t.Fatalf("PendingIntents() = %d, want 2", pending)
	}
}

func TestConcurrentDistinctObjectsCommitAll(t *testing.T) {
	bounds := testRetentionBounds()
	bounds.MaxVersions = 8
	bounds.MaxPending = 8
	r := impl.NewRetentionArbiter(bounds)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			objectID := fmt.Sprintf("obj-%02d", i)
			if _, err := r.RegisterVersion(objectID, "v1", fmt.Sprintf("sha-%02d", i), int64(10+i)); err != nil {
				errs[i] = err
				return
			}
			_, errs[i] = r.FileIntent(objectID, "v1", fmt.Sprintf("worker-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}
	if count := r.VersionCount(); count != workers {
		t.Fatalf("VersionCount() = %d, want %d", count, workers)
	}
	if pending := r.PendingIntents(); pending != workers {
		t.Fatalf("PendingIntents() = %d, want %d", pending, workers)
	}
	for i := 0; i < workers; i++ {
		head, ok := r.HeadIntent(fmt.Sprintf("obj-%02d", i))
		if !ok || head.Requester != fmt.Sprintf("worker-%02d", i) {
			t.Fatalf("HeadIntent(obj-%02d) = %+v/%v, want the filed intent", i, head, ok)
		}
	}
}

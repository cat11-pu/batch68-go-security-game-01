package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-auth-17"
)

func defaultVersionConfig() impl.VersionConfig {
	return impl.VersionConfig{
		MaxPatchOperations: 4,
		MaxBodyBytes:       1024,
		MaxDigestBytes:     256,
		MaxBatchEntries:    3,
		RequireIfMatch:     true,
	}
}

func newVersionStore(t *testing.T) *impl.ScimConditionalVersion {
	t.Helper()
	return impl.NewScimConditionalVersion(defaultVersionConfig())
}

func seedResource(t *testing.T, s *impl.ScimConditionalVersion, resourceID string) impl.ResourceRecord {
	t.Helper()
	rec, err := s.CreateResource(resourceID, "seed", map[string]string{
		"userName": "alice",
		"active":   "true",
	})
	if err != nil {
		t.Fatalf("CreateResource failed: %v", err)
	}
	return rec
}

func replaceOperation(path string, value string) impl.PatchOperation {
	return impl.PatchOperation{Op: "replace", Path: path, Value: value}
}

func conditionalRequest(rec impl.ResourceRecord, writer string, ops ...impl.PatchOperation) impl.ConditionRequest {
	return impl.ConditionRequest{
		ResourceID: rec.ResourceID,
		Writer:     writer,
		IfMatch:    []string{rec.Version},
		HeaderType: "strong",
		Operations: ops,
	}
}

func TestCreateResourceRequiresIdentifierAndAttributes(t *testing.T) {
	s := newVersionStore(t)
	if _, err := s.CreateResource("", "seed", map[string]string{"userName": "alice"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank identifier error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.CreateResource("res-1", "seed", map[string]string{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty attribute set error = %v, want ErrInvalidRequest", err)
	}
	rec, err := s.CreateResource("res-1", "seed", map[string]string{"userName": "alice"})
	if err != nil {
		t.Fatalf("CreateResource failed: %v", err)
	}
	if rec.Generation != 1 || rec.LastWriter != "seed" {
		t.Fatalf("created record = %+v, want generation 1 written by seed", rec)
	}
	if !s.IsStrongTag(rec.Version) {
		t.Fatalf("created version %q is not a strong tag", rec.Version)
	}
	if stats := s.Stats(); stats.Created != 1 {
		t.Fatalf("created counter = %d, want 1", stats.Created)
	}
	large := map[string]string{"blob": strings.Repeat("x", 512)}
	if _, err := s.CreateResource("res-2", "seed", large); !errors.Is(err, impl.ErrDigestBudget) {
		t.Fatalf("oversized attribute digest error = %v, want ErrDigestBudget", err)
	}
}

func TestCreateResourceRejectsDuplicate(t *testing.T) {
	s := newVersionStore(t)
	seedResource(t, s, "res-1")
	if _, err := s.CreateResource("res-1", "other", map[string]string{"userName": "bob"}); !errors.Is(err, impl.ErrResourceExists) {
		t.Fatalf("duplicate resource error = %v, want ErrResourceExists", err)
	}
	rec, ok := s.Resource("res-1")
	if !ok || rec.Generation != 1 {
		t.Fatalf("resource after rejected create = %+v/%v, want the original record", rec, ok)
	}
}

func TestComputeVersionIgnoresAttributeOrder(t *testing.T) {
	s := newVersionStore(t)
	first, err := s.ComputeVersion(map[string]string{"userName": "alice", "active": "true"})
	if err != nil {
		t.Fatalf("ComputeVersion failed: %v", err)
	}
	second, err := s.ComputeVersion(map[string]string{"active": "true", "userName": "alice"})
	if err != nil {
		t.Fatalf("ComputeVersion failed: %v", err)
	}
	if first != second {
		t.Fatalf("version depends on attribute order: %q vs %q", first, second)
	}
	third, err := s.ComputeVersion(map[string]string{"active": "false", "userName": "alice"})
	if err != nil {
		t.Fatalf("ComputeVersion failed: %v", err)
	}
	if third == first {
		t.Fatal("version did not change after an attribute value changed")
	}
	if !s.IsStrongTag(first) {
		t.Fatalf("computed version %q is not a strong tag", first)
	}
	if s.IsStrongTag("W/" + first) {
		t.Fatal("weak prefixed tag was accepted as strong")
	}
}

func TestConditionalUpdateRequiresIfMatch(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	req := conditionalRequest(rec, "writer-a", replaceOperation("/userName", "bob"))
	req.IfMatch = nil
	if _, err := s.ConditionalUpdate(req); !errors.Is(err, impl.ErrPreconditionRequired) {
		t.Fatalf("missing If-Match error = %v, want ErrPreconditionRequired", err)
	}
	if stats := s.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected requests = %d, want 1", stats.Rejected)
	}
}

func TestConditionalUpdateAppliesPatchAndAdvancesGeneration(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	req := conditionalRequest(rec, "writer-a",
		replaceOperation("/userName", "bob"),
		impl.PatchOperation{Op: "add", Path: "/emails", Value: "bob@example.test"},
	)
	result, err := s.ConditionalUpdate(req)
	if err != nil {
		t.Fatalf("ConditionalUpdate failed: %v", err)
	}
	if result.Generation != 2 || result.Applied != 2 || result.NoOp {
		t.Fatalf("result = %+v, want generation 2 with two applied operations", result)
	}
	if result.Version == rec.Version {
		t.Fatal("version tag was not recomputed after the patch")
	}
	updated, ok := s.Resource("res-1")
	if !ok {
		t.Fatal("Resource lost the updated record")
	}
	if updated.Attributes["userName"] != "bob" || updated.Attributes["emails"] != "bob@example.test" {
		t.Fatalf("attributes after patch = %+v", updated.Attributes)
	}
	if updated.LastWriter != "writer-a" || updated.Version != result.Version {
		t.Fatalf("updated record = %+v, want writer-a at %q", updated, result.Version)
	}
	if stats := s.Stats(); stats.Updated != 1 {
		t.Fatalf("updated counter = %d, want 1", stats.Updated)
	}
}

func TestConditionalUpdateRejectsStaleVersion(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	if _, err := s.ConditionalUpdate(conditionalRequest(rec, "writer-a", replaceOperation("/userName", "bob"))); err != nil {
		t.Fatalf("first update failed: %v", err)
	}
	stale := conditionalRequest(rec, "writer-b", replaceOperation("/userName", "carol"))
	if _, err := s.ConditionalUpdate(stale); !errors.Is(err, impl.ErrPreconditionFailed) {
		t.Fatalf("stale version error = %v, want ErrPreconditionFailed", err)
	}
	if stats := s.Stats(); stats.Conflicts != 1 || stats.Updated != 1 {
		t.Fatalf("stats = %+v, want one conflict and one update", stats)
	}
}

func TestPatchPathRejectsWholeRequest(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	req := conditionalRequest(rec, "writer-a",
		replaceOperation("/userName", "bob"),
		replaceOperation("userName", "carol"),
	)
	if _, err := s.ConditionalUpdate(req); !errors.Is(err, impl.ErrPatchPath) {
		t.Fatalf("invalid patch path error = %v, want ErrPatchPath", err)
	}
	missing := conditionalRequest(rec, "writer-a", replaceOperation("/absent", "value"))
	if _, err := s.ConditionalUpdate(missing); !errors.Is(err, impl.ErrPatchPath) {
		t.Fatalf("replace of an absent attribute error = %v, want ErrPatchPath", err)
	}
}

func TestPatchOperationAndBodyBudgets(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	ops := make([]impl.PatchOperation, 0, 5)
	for i := 0; i < 5; i++ {
		ops = append(ops, replaceOperation("/userName", "name"))
	}
	if _, err := s.ConditionalUpdate(conditionalRequest(rec, "writer-a", ops...)); !errors.Is(err, impl.ErrOpBudget) {
		t.Fatalf("operation budget error = %v, want ErrOpBudget", err)
	}
	oversized := conditionalRequest(rec, "writer-a", replaceOperation("/userName", "bob"))
	oversized.Body = []byte(strings.Repeat("y", 2048))
	if _, err := s.ConditionalUpdate(oversized); !errors.Is(err, impl.ErrBodyTooLarge) {
		t.Fatalf("body budget error = %v, want ErrBodyTooLarge", err)
	}
	if stats := s.Stats(); stats.Rejected != 2 {
		t.Fatalf("rejected requests = %d, want 2", stats.Rejected)
	}
}

func TestBatchEntriesUseIndependentSnapshots(t *testing.T) {
	s := newVersionStore(t)
	alpha := seedResource(t, s, "res-a")
	beta := seedResource(t, s, "res-b")
	outcome, err := s.BatchUpdate([]impl.ConditionRequest{
		conditionalRequest(alpha, "writer-a", replaceOperation("/userName", "alpha-new")),
		conditionalRequest(beta, "writer-b", replaceOperation("/userName", "beta-new")),
	})
	if err != nil {
		t.Fatalf("BatchUpdate failed: %v", err)
	}
	if outcome.Failed != 0 || len(outcome.Results) != 2 {
		t.Fatalf("outcome = %+v, want two successful entries", outcome)
	}
	if outcome.Results[0].Generation != 2 || outcome.Results[1].Generation != 2 {
		t.Fatalf("generations = %d/%d, want 2/2", outcome.Results[0].Generation, outcome.Results[1].Generation)
	}
	stale := conditionalRequest(alpha, "writer-c", replaceOperation("/userName", "stale"))
	fresh := conditionalRequest(beta, "writer-d", replaceOperation("/userName", "beta-next"))
	mixed, err := s.BatchUpdate([]impl.ConditionRequest{stale, fresh})
	if err != nil {
		t.Fatalf("BatchUpdate failed: %v", err)
	}
	if mixed.Failed != 1 || mixed.Results[1].Generation != 3 {
		t.Fatalf("mixed outcome = %+v, want one failure and the second entry applied", mixed)
	}
}

func TestBatchEntryBudget(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	reqs := make([]impl.ConditionRequest, 0, 4)
	for i := 0; i < 4; i++ {
		reqs = append(reqs, conditionalRequest(rec, "writer-a", replaceOperation("/userName", "bob")))
	}
	if _, err := s.BatchUpdate(reqs); !errors.Is(err, impl.ErrBatchBudget) {
		t.Fatalf("batch budget error = %v, want ErrBatchBudget", err)
	}
}

func TestRollbackCreatesNewVersion(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	if _, err := s.ConditionalUpdate(conditionalRequest(rec, "writer-a", replaceOperation("/userName", "bob"))); err != nil {
		t.Fatalf("update failed: %v", err)
	}
	rolled, err := s.Rollback("res-1", rec.Version, "writer-b")
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if rolled.Generation != 3 {
		t.Fatalf("generation after rollback = %d, want 3", rolled.Generation)
	}
	if rolled.Attributes["userName"] != "alice" {
		t.Fatalf("attributes after rollback = %+v, want the seeded value", rolled.Attributes)
	}
	if rolled.LastWriter != "writer-b" {
		t.Fatalf("writer after rollback = %q, want writer-b", rolled.LastWriter)
	}
	current, ok := s.Resource("res-1")
	if !ok || current.Generation != 3 || current.Version != rolled.Version {
		t.Fatalf("stored record after rollback = %+v/%v", current, ok)
	}
	if _, err := s.Rollback("res-1", `"missing"`, "writer-c"); !errors.Is(err, impl.ErrPreconditionFailed) {
		t.Fatalf("unknown rollback target error = %v, want ErrPreconditionFailed", err)
	}
}

func TestDeleteResourceRejectsLaterUpdate(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	if err := s.DeleteResource("res-1"); err != nil {
		t.Fatalf("DeleteResource failed: %v", err)
	}
	if _, ok := s.Resource("res-1"); ok {
		t.Fatal("deleted resource is still readable")
	}
	if _, err := s.ConditionalUpdate(conditionalRequest(rec, "writer-a", replaceOperation("/userName", "bob"))); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("update after delete error = %v, want ErrUnknownResource", err)
	}
	if err := s.DeleteResource("res-1"); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("repeated delete error = %v, want ErrUnknownResource", err)
	}
}

func TestSnapshotRestoreKeepsVersions(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	updated, err := s.ConditionalUpdate(conditionalRequest(rec, "writer-a", replaceOperation("/userName", "bob")))
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewScimConditionalVersion(impl.VersionConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	record, ok := restored.Resource("res-1")
	if !ok || record.Version != updated.Version || record.Generation != 2 {
		t.Fatalf("restored record = %+v/%v, want version %q at generation 2", record, ok, updated.Version)
	}
	next, err := restored.ConditionalUpdate(conditionalRequest(record, "writer-b", replaceOperation("/active", "false")))
	if err != nil {
		t.Fatalf("update after restore failed: %v", err)
	}
	if next.Generation != 3 {
		t.Fatalf("generation after restore = %d, want 3", next.Generation)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Resource("res-1"); !ok {
		t.Fatal("rejected restore discarded the existing records")
	}
}

func TestConcurrentUpdatesWithSameVersionOnlyOneWins(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.ConditionalUpdate(conditionalRequest(rec, "writer-a", replaceOperation("/userName", "bob")))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	conflicts := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrPreconditionFailed):
			conflicts++
		default:
			t.Fatalf("unexpected concurrent error = %v", err)
		}
	}
	if success != 1 || conflicts != workers-1 {
		t.Fatalf("success/conflict = %d/%d, want 1/%d", success, conflicts, workers-1)
	}
	final, ok := s.Resource("res-1")
	if !ok || final.Generation != 2 {
		t.Fatalf("final record = %+v/%v, want generation 2", final, ok)
	}
	if stats := s.Stats(); stats.Updated != 1 || stats.Conflicts != workers-1 {
		t.Fatalf("stats = %+v, want one update and %d conflicts", stats, workers-1)
	}
}

func TestStatsCountsConflictsAndRejections(t *testing.T) {
	s := newVersionStore(t)
	rec := seedResource(t, s, "res-1")
	tooMany := make([]impl.PatchOperation, 0, 5)
	for i := 0; i < 5; i++ {
		tooMany = append(tooMany, replaceOperation("/userName", "bob"))
	}
	if _, err := s.ConditionalUpdate(conditionalRequest(rec, "writer-a", tooMany...)); !errors.Is(err, impl.ErrOpBudget) {
		t.Fatalf("operation budget error = %v, want ErrOpBudget", err)
	}
	stale := conditionalRequest(rec, "writer-b", replaceOperation("/userName", "carol"))
	stale.IfMatch = []string{`"not-the-current-tag"`}
	if _, err := s.ConditionalUpdate(stale); !errors.Is(err, impl.ErrPreconditionFailed) {
		t.Fatalf("stale version error = %v, want ErrPreconditionFailed", err)
	}
	if _, err := s.ConditionalUpdate(conditionalRequest(rec, "writer-c", replaceOperation("/userName", "dave"))); err != nil {
		t.Fatalf("valid update failed: %v", err)
	}
	stats := s.Stats()
	if stats.Conflicts != 1 || stats.Rejected != 1 || stats.Updated != 1 {
		t.Fatalf("stats = %+v, want one conflict, one rejection and one update", stats)
	}
}

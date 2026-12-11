package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-scim-filter-evaluator"
)

func testMergeLimits() impl.MergeLimits {
	return impl.MergeLimits{
		MaxSources:   8,
		MaxMappings:  8,
		MaxGroups:    8,
		MaxConflicts: 8,
	}
}

func attachTestSource(t *testing.T, m *impl.DirectoryMerger, source string) impl.SourceView {
	t.Helper()
	view, err := m.AttachSource(source)
	if err != nil {
		t.Fatalf("AttachSource(%q) failed: %v", source, err)
	}
	return view
}

func addTestMapping(t *testing.T, m *impl.DirectoryMerger, rule impl.MappingRule) impl.MappingView {
	t.Helper()
	view, err := m.AddMapping(rule)
	if err != nil {
		t.Fatalf("AddMapping(%q) failed: %v", rule.RuleID, err)
	}
	return view
}

func applyTestBatch(t *testing.T, m *impl.DirectoryMerger, batch impl.GroupBatch) impl.GroupView {
	t.Helper()
	view, err := m.ApplyGroupBatch(batch)
	if err != nil {
		t.Fatalf("ApplyGroupBatch(%q) failed: %v", batch.GroupID, err)
	}
	return view
}

func addMember(member string) impl.MemberOp {
	return impl.MemberOp{Member: member}
}

func removeMember(member string) impl.MemberOp {
	return impl.MemberOp{Member: member, Remove: true}
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	next := impl.MergeLimits{MaxSources: 12, MaxMappings: 20, MaxGroups: 12, MaxConflicts: 20}
	if err := m.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := m.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	if seq := m.Sequence(); seq != 0 {
		t.Fatalf("Sequence() = %d, want the initial sequence 0", seq)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	cases := []impl.MergeLimits{
		{MaxSources: 0, MaxMappings: 4, MaxGroups: 4, MaxConflicts: 4},
		{MaxSources: 4, MaxMappings: 0, MaxGroups: 4, MaxConflicts: 4},
		{MaxSources: 4, MaxMappings: 4, MaxGroups: 0, MaxConflicts: 4},
		{MaxSources: 4, MaxMappings: 4, MaxGroups: 4, MaxConflicts: 0},
	}
	for i, limits := range cases {
		if err := m.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := m.Limits(); got != testMergeLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestAttachSourceReportsWatermark(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	view := attachTestSource(t, m, "okta")
	if view.Source != "okta" || view.Watermark != 0 || view.Batches != 0 || view.State != impl.SourceActive {
		t.Fatalf("source view = %+v, want an active source at watermark zero", view)
	}
	stored, ok := m.SourceAt("okta")
	if !ok || stored != view {
		t.Fatalf("SourceAt = %+v/%v, want the attached source", stored, ok)
	}
	if _, err := m.AttachSource(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty source error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.AttachSource("okta"); !errors.Is(err, impl.ErrSourceExists) {
		t.Fatalf("duplicate source error = %v, want ErrSourceExists", err)
	}
	if _, ok := m.SourceAt("missing"); ok {
		t.Fatal("SourceAt reports an unknown source")
	}
	if _, err := m.ProjectRecord("missing", map[string]string{"email": "a@b"}); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("projection on unknown source error = %v, want ErrSourceUnknown", err)
	}
}

func TestAddMappingAndProjectRecord(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	addTestMapping(t, m, impl.MappingRule{RuleID: "r1", Source: "okta", From: "email", To: "mail", Priority: 1})
	addTestMapping(t, m, impl.MappingRule{RuleID: "r2", Source: "okta", From: "login", To: "mail", Priority: 2})
	stored, ok := m.MappingAt("r1")
	if !ok || stored.From != "email" || stored.To != "mail" || stored.Priority != 1 {
		t.Fatalf("MappingAt = %+v/%v, want the email to mail rule", stored, ok)
	}
	projection, err := m.ProjectRecord("okta", map[string]string{
		"email":   "alice@example",
		"login":   "alice",
		"ignored": "x",
	})
	if err != nil {
		t.Fatalf("ProjectRecord failed: %v", err)
	}
	if projection.Source != "okta" || projection.Values["mail"] != "alice@example" {
		t.Fatalf("projection = %+v, want mail from the higher priority email rule", projection)
	}
	if projection.Applied != 1 || projection.Compared < 1 {
		t.Fatalf("projection counts = %+v, want one applied value and at least one comparison", projection)
	}
	if _, ok := projection.Values["ignored"]; ok {
		t.Fatalf("projection = %+v, want unmapped attributes dropped", projection)
	}
}

func TestApplyGroupBatchMergesMembers(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	view := applyTestBatch(t, m, impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 5,
		Vector:    map[string]uint64{"okta": 1},
		Ops:       []impl.MemberOp{addMember("alice"), addMember("bob")},
	})
	if view.GroupID != "eng" || view.Members != 2 || view.Conflicts != 0 || view.Revision != 1 || view.State != impl.GroupMerged {
		t.Fatalf("group view = %+v, want a merged group with two members", view)
	}
	stored, ok := m.GroupAt("eng")
	if !ok || stored != view {
		t.Fatalf("GroupAt = %+v/%v, want the merged group", stored, ok)
	}
	members, err := m.MembersOf("eng")
	if err != nil {
		t.Fatalf("MembersOf failed: %v", err)
	}
	if len(members) != 2 || members[0] != "alice" || members[1] != "bob" {
		t.Fatalf("MembersOf = %+v, want alice and bob in order", members)
	}
	if watermark, ok := m.Watermark("okta"); !ok || watermark != 5 {
		t.Fatalf("Watermark = %d/%v, want 5", watermark, ok)
	}
	if source, ok := m.SourceAt("okta"); !ok || source.Batches != 1 {
		t.Fatalf("SourceAt = %+v/%v, want one accepted batch", source, ok)
	}
	if _, err := m.ApplyGroupBatch(impl.GroupBatch{
		Source:    "okta",
		GroupID:   "",
		Watermark: 6,
		Vector:    map[string]uint64{"okta": 2},
		Ops:       []impl.MemberOp{addMember("carol")},
	}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.ApplyGroupBatch(impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 6,
		Vector:    map[string]uint64{"okta": 2},
		Ops:       []impl.MemberOp{addMember("carol"), removeMember("carol")},
	}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("duplicate member op error = %v, want ErrInvalidArgument", err)
	}
}

func TestOutOfOrderBatchRejected(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 5,
		Vector:    map[string]uint64{"okta": 1},
		Ops:       []impl.MemberOp{addMember("alice")},
	})
	if _, err := m.ApplyGroupBatch(impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 5,
		Vector:    map[string]uint64{"okta": 2},
		Ops:       []impl.MemberOp{addMember("bob")},
	}); !errors.Is(err, impl.ErrBatchRollback) {
		t.Fatalf("equal watermark error = %v, want ErrBatchRollback", err)
	}
	if _, err := m.ApplyGroupBatch(impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 4,
		Vector:    map[string]uint64{"okta": 2},
		Ops:       []impl.MemberOp{addMember("bob")},
	}); !errors.Is(err, impl.ErrBatchRollback) {
		t.Fatalf("older watermark error = %v, want ErrBatchRollback", err)
	}
	if watermark, ok := m.Watermark("okta"); !ok || watermark != 5 {
		t.Fatalf("Watermark after rejections = %d/%v, want 5", watermark, ok)
	}
	if group, ok := m.GroupAt("eng"); !ok || group.Members != 1 {
		t.Fatalf("group after rejections = %+v/%v, want one member", group, ok)
	}
	next := applyTestBatch(t, m, impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 6,
		Vector:    map[string]uint64{"okta": 2},
		Ops:       []impl.MemberOp{addMember("bob")},
	})
	if next.Members != 2 {
		t.Fatalf("group after a newer batch = %+v, want two members", next)
	}
}

func TestConcurrentVectorsRecordConflict(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	attachTestSource(t, m, "azure")
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"okta": 1},
		Ops:       []impl.MemberOp{addMember("alice")},
	})
	view := applyTestBatch(t, m, impl.GroupBatch{
		Source:    "azure",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"azure": 1},
		Ops:       []impl.MemberOp{removeMember("alice")},
	})
	if view.Members != 1 || view.Conflicts != 1 || view.State != impl.GroupConflicted {
		t.Fatalf("group after concurrent vector = %+v, want one member and one pending conflict", view)
	}
	conflicts := m.ConflictsOf("eng")
	if len(conflicts) != 1 {
		t.Fatalf("ConflictsOf = %+v, want one conflict", conflicts)
	}
	stored, ok := m.ConflictAt(conflicts[0].ConflictID)
	if !ok {
		t.Fatalf("ConflictAt(%q) missing", conflicts[0].ConflictID)
	}
	if stored.GroupID != "eng" || stored.Member != "alice" || stored.Source != "azure" ||
		stored.Action != "remove" || stored.State != impl.ConflictPending {
		t.Fatalf("conflict = %+v, want a pending azure removal of alice", stored)
	}
	if count := m.ConflictCount(); count != 1 {
		t.Fatalf("ConflictCount = %d, want 1", count)
	}
}

func TestResolveConflictAppliesChoice(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	attachTestSource(t, m, "azure")
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"okta": 1},
		Ops:       []impl.MemberOp{addMember("alice")},
	})
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "azure",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"azure": 1},
		Ops:       []impl.MemberOp{removeMember("alice")},
	})
	conflicts := m.ConflictsOf("eng")
	if len(conflicts) != 1 {
		t.Fatalf("ConflictsOf = %+v, want one conflict", conflicts)
	}
	resolved, err := m.ResolveConflict(conflicts[0].ConflictID, impl.ResolutionDrop)
	if err != nil {
		t.Fatalf("ResolveConflict failed: %v", err)
	}
	if resolved.State != impl.ConflictResolved || resolved.Resolution != impl.ResolutionDrop {
		t.Fatalf("conflict after drop = %+v, want a resolved drop", resolved)
	}
	group, ok := m.GroupAt("eng")
	if !ok || group.Members != 0 || group.Conflicts != 0 || group.State != impl.GroupMerged {
		t.Fatalf("group after drop = %+v/%v, want an empty merged group", group, ok)
	}
	if members, err := m.MembersOf("eng"); err != nil || len(members) != 0 {
		t.Fatalf("MembersOf after drop = %+v/%v, want no members", members, err)
	}
	if count := m.ConflictCount(); count != 0 {
		t.Fatalf("ConflictCount after drop = %d, want 0", count)
	}
}

func TestResolveConflictRejectsUnknownOrResolved(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	attachTestSource(t, m, "azure")
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"okta": 1},
		Ops:       []impl.MemberOp{addMember("alice")},
	})
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "azure",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"azure": 1},
		Ops:       []impl.MemberOp{removeMember("alice")},
	})
	conflicts := m.ConflictsOf("eng")
	if len(conflicts) != 1 {
		t.Fatalf("ConflictsOf = %+v, want one conflict", conflicts)
	}
	if _, err := m.ResolveConflict("missing", impl.ResolutionKeep); !errors.Is(err, impl.ErrConflictUnknown) {
		t.Fatalf("unknown conflict error = %v, want ErrConflictUnknown", err)
	}
	if _, err := m.ResolveConflict(conflicts[0].ConflictID, "maybe"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("invalid resolution error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.ResolveConflict(conflicts[0].ConflictID, impl.ResolutionKeep); err != nil {
		t.Fatalf("ResolveConflict keep failed: %v", err)
	}
	if _, err := m.ResolveConflict(conflicts[0].ConflictID, impl.ResolutionDrop); !errors.Is(err, impl.ErrConflictResolved) {
		t.Fatalf("resolved conflict error = %v, want ErrConflictResolved", err)
	}
}

func TestDetachedSourceRejectsBatch(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	if err := m.DetachSource("okta"); err != nil {
		t.Fatalf("DetachSource failed: %v", err)
	}
	if _, err := m.ApplyGroupBatch(impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"okta": 1},
		Ops:       []impl.MemberOp{addMember("alice")},
	}); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("batch from detached source error = %v, want ErrSourceUnknown", err)
	}
	if _, ok := m.Watermark("okta"); ok {
		t.Fatal("Watermark reports a detached source")
	}
	if _, err := m.AddMapping(impl.MappingRule{RuleID: "r1", Source: "okta", From: "email", To: "mail", Priority: 1}); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("mapping on detached source error = %v, want ErrSourceUnknown", err)
	}
	if err := m.DetachSource("okta"); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("detach unknown source error = %v, want ErrSourceUnknown", err)
	}
}

func TestMappingRejectsDuplicateConflictAndCap(t *testing.T) {
	limits := testMergeLimits()
	limits.MaxMappings = 2
	m := impl.NewDirectoryMerger(limits)
	attachTestSource(t, m, "okta")
	if _, err := m.AddMapping(impl.MappingRule{RuleID: "", Source: "okta", From: "email", To: "mail", Priority: 1}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty rule identifier error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.AddMapping(impl.MappingRule{RuleID: "r0", Source: "okta", From: "email", To: "mail", Priority: 0}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero priority error = %v, want ErrInvalidArgument", err)
	}
	attachTestSource(t, m, "azure")
	if _, err := m.AddMapping(impl.MappingRule{RuleID: "rx", Source: "missing", From: "email", To: "mail", Priority: 1}); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("mapping on unknown source error = %v, want ErrSourceUnknown", err)
	}
	addTestMapping(t, m, impl.MappingRule{RuleID: "r1", Source: "okta", From: "email", To: "mail", Priority: 1})
	if _, err := m.AddMapping(impl.MappingRule{RuleID: "r1", Source: "okta", From: "login", To: "login", Priority: 2}); !errors.Is(err, impl.ErrMappingExists) {
		t.Fatalf("duplicate rule identifier error = %v, want ErrMappingExists", err)
	}
	if _, err := m.AddMapping(impl.MappingRule{RuleID: "r2", Source: "okta", From: "email", To: "email", Priority: 1}); !errors.Is(err, impl.ErrMappingConflict) {
		t.Fatalf("conflicting rule error = %v, want ErrMappingConflict", err)
	}
	addTestMapping(t, m, impl.MappingRule{RuleID: "r3", Source: "okta", From: "login", To: "login", Priority: 2})
	if _, err := m.AddMapping(impl.MappingRule{RuleID: "r4", Source: "okta", From: "phone", To: "phone", Priority: 3}); !errors.Is(err, impl.ErrMappingCap) {
		t.Fatalf("over mapping cap error = %v, want ErrMappingCap", err)
	}

	conflictLimits := testMergeLimits()
	conflictLimits.MaxConflicts = 1
	c := impl.NewDirectoryMerger(conflictLimits)
	attachTestSource(t, c, "one")
	attachTestSource(t, c, "two")
	applyTestBatch(t, c, impl.GroupBatch{
		Source:    "one",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"one": 1},
		Ops:       []impl.MemberOp{addMember("alice"), addMember("bob")},
	})
	if _, err := c.ApplyGroupBatch(impl.GroupBatch{
		Source:    "two",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"two": 1},
		Ops:       []impl.MemberOp{removeMember("alice"), removeMember("bob")},
	}); !errors.Is(err, impl.ErrConflictCap) {
		t.Fatalf("over conflict cap error = %v, want ErrConflictCap", err)
	}
	if group, ok := c.GroupAt("eng"); !ok || group.Members != 2 || group.Conflicts != 0 {
		t.Fatalf("group after rejected conflicts = %+v/%v, want the untouched two members", group, ok)
	}
	if watermark, ok := c.Watermark("two"); !ok || watermark != 0 {
		t.Fatalf("Watermark after rejected conflict batch = %d/%v, want 0", watermark, ok)
	}
	applyTestBatch(t, c, impl.GroupBatch{
		Source:    "two",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"two": 1},
		Ops:       []impl.MemberOp{removeMember("alice")},
	})
	if count := c.ConflictCount(); count != 1 {
		t.Fatalf("ConflictCount = %d, want 1", count)
	}
}

func TestSourceAndGroupCapsEnforced(t *testing.T) {
	sourceLimits := testMergeLimits()
	sourceLimits.MaxSources = 2
	m := impl.NewDirectoryMerger(sourceLimits)
	attachTestSource(t, m, "one")
	attachTestSource(t, m, "two")
	if _, err := m.AttachSource("three"); !errors.Is(err, impl.ErrSourceCap) {
		t.Fatalf("over source cap error = %v, want ErrSourceCap", err)
	}
	if err := m.DetachSource("one"); err != nil {
		t.Fatalf("DetachSource failed: %v", err)
	}
	attachTestSource(t, m, "three")

	groupLimits := testMergeLimits()
	groupLimits.MaxGroups = 2
	g := impl.NewDirectoryMerger(groupLimits)
	attachTestSource(t, g, "bulk")
	applyTestBatch(t, g, impl.GroupBatch{
		Source:    "bulk",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"bulk": 1},
		Ops:       []impl.MemberOp{addMember("alice")},
	})
	applyTestBatch(t, g, impl.GroupBatch{
		Source:    "bulk",
		GroupID:   "ops",
		Watermark: 2,
		Vector:    map[string]uint64{"bulk": 2},
		Ops:       []impl.MemberOp{addMember("bob")},
	})
	if _, err := g.ApplyGroupBatch(impl.GroupBatch{
		Source:    "bulk",
		GroupID:   "sales",
		Watermark: 3,
		Vector:    map[string]uint64{"bulk": 3},
		Ops:       []impl.MemberOp{addMember("carol")},
	}); !errors.Is(err, impl.ErrGroupCap) {
		t.Fatalf("over group cap error = %v, want ErrGroupCap", err)
	}
	updated := applyTestBatch(t, g, impl.GroupBatch{
		Source:    "bulk",
		GroupID:   "eng",
		Watermark: 4,
		Vector:    map[string]uint64{"bulk": 3},
		Ops:       []impl.MemberOp{addMember("carol")},
	})
	if updated.Members != 2 {
		t.Fatalf("existing group update = %+v, want two members", updated)
	}
}

func TestMappingRemovalStopsProjecting(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	addTestMapping(t, m, impl.MappingRule{RuleID: "r1", Source: "okta", From: "email", To: "mail", Priority: 1})
	addTestMapping(t, m, impl.MappingRule{RuleID: "r2", Source: "okta", From: "login", To: "mail", Priority: 2})
	projection, err := m.ProjectRecord("okta", map[string]string{"email": "alice@example", "login": "alice"})
	if err != nil || projection.Values["mail"] != "alice@example" {
		t.Fatalf("projection before removal = %+v/%v, want mail from email", projection, err)
	}
	if err := m.RemoveMapping("r1"); err != nil {
		t.Fatalf("RemoveMapping failed: %v", err)
	}
	if _, ok := m.MappingAt("r1"); ok {
		t.Fatal("MappingAt still reports the removed rule")
	}
	projection, err = m.ProjectRecord("okta", map[string]string{"email": "alice@example", "login": "alice"})
	if err != nil {
		t.Fatalf("projection after removal failed: %v", err)
	}
	if projection.Values["mail"] != "alice" {
		t.Fatalf("projection after removal = %+v, want mail from login", projection)
	}
	if err := m.RemoveMapping("r1"); !errors.Is(err, impl.ErrMappingUnknown) {
		t.Fatalf("remove missing rule error = %v, want ErrMappingUnknown", err)
	}
}

func TestStaleGroupVectorRejected(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"okta": 2},
		Ops:       []impl.MemberOp{addMember("alice")},
	})
	if _, err := m.ApplyGroupBatch(impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 2,
		Vector:    map[string]uint64{"okta": 1},
		Ops:       []impl.MemberOp{addMember("bob")},
	}); !errors.Is(err, impl.ErrGroupStale) {
		t.Fatalf("dominated vector error = %v, want ErrGroupStale", err)
	}
	if _, err := m.ApplyGroupBatch(impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 2,
		Vector:    map[string]uint64{"okta": 2},
		Ops:       []impl.MemberOp{addMember("bob")},
	}); !errors.Is(err, impl.ErrGroupStale) {
		t.Fatalf("equal vector error = %v, want ErrGroupStale", err)
	}
	if watermark, ok := m.Watermark("okta"); !ok || watermark != 1 {
		t.Fatalf("Watermark after stale batches = %d/%v, want 1", watermark, ok)
	}
	if group, ok := m.GroupAt("eng"); !ok || group.Members != 1 {
		t.Fatalf("group after stale batches = %+v/%v, want one member", group, ok)
	}
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 2,
		Vector:    map[string]uint64{"okta": 3},
		Ops:       []impl.MemberOp{addMember("bob")},
	})
	if watermark, ok := m.Watermark("okta"); !ok || watermark != 2 {
		t.Fatalf("Watermark after a newer vector = %d/%v, want 2", watermark, ok)
	}
}

func TestExportJournalRestoresWatermarksAndConflicts(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	attachTestSource(t, m, "azure")
	addTestMapping(t, m, impl.MappingRule{RuleID: "r1", Source: "okta", From: "email", To: "mail", Priority: 1})
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"okta": 1},
		Ops:       []impl.MemberOp{addMember("alice")},
	})
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "azure",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"azure": 1},
		Ops:       []impl.MemberOp{removeMember("alice")},
	})
	data, err := m.ExportJournal()
	if err != nil {
		t.Fatalf("ExportJournal failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportJournal returned an empty journal")
	}
	restored := impl.NewDirectoryMerger(testMergeLimits())
	if err := restored.LoadJournal(data); err != nil {
		t.Fatalf("LoadJournal failed: %v", err)
	}
	if watermark, ok := restored.Watermark("okta"); !ok || watermark != 1 {
		t.Fatalf("restored Watermark = %d/%v, want 1", watermark, ok)
	}
	if mapping, ok := restored.MappingAt("r1"); !ok || mapping.To != "mail" {
		t.Fatalf("restored mapping = %+v/%v, want the mail rule", mapping, ok)
	}
	group, ok := restored.GroupAt("eng")
	if !ok || group.Members != 1 || group.Conflicts != 1 || group.State != impl.GroupConflicted {
		t.Fatalf("restored group = %+v/%v, want one member and one pending conflict", group, ok)
	}
	conflicts := restored.ConflictsOf("eng")
	if len(conflicts) != 1 || conflicts[0].State != impl.ConflictPending {
		t.Fatalf("restored conflicts = %+v, want one pending conflict", conflicts)
	}
	resolved, err := restored.ResolveConflict(conflicts[0].ConflictID, impl.ResolutionDrop)
	if err != nil {
		t.Fatalf("ResolveConflict after restore failed: %v", err)
	}
	if resolved.State != impl.ConflictResolved {
		t.Fatalf("conflict after restore resolution = %+v, want resolved", resolved)
	}
	if members, err := restored.MembersOf("eng"); err != nil || len(members) != 0 {
		t.Fatalf("MembersOf after restore resolution = %+v/%v, want no members", members, err)
	}
}

func TestLoadJournalRejectsMalformed(t *testing.T) {
	m := impl.NewDirectoryMerger(testMergeLimits())
	attachTestSource(t, m, "okta")
	applyTestBatch(t, m, impl.GroupBatch{
		Source:    "okta",
		GroupID:   "eng",
		Watermark: 1,
		Vector:    map[string]uint64{"okta": 1},
		Ops:       []impl.MemberOp{addMember("alice")},
	})
	data, err := m.ExportJournal()
	if err != nil {
		t.Fatalf("ExportJournal failed: %v", err)
	}
	if err := m.LoadJournal(nil); !errors.Is(err, impl.ErrBadJournal) {
		t.Fatalf("nil journal error = %v, want ErrBadJournal", err)
	}
	if err := m.LoadJournal(data[:len(data)/2]); !errors.Is(err, impl.ErrBadJournal) {
		t.Fatalf("truncated journal error = %v, want ErrBadJournal", err)
	}
	if err := m.LoadJournal([]byte("{not-a-journal")); !errors.Is(err, impl.ErrBadJournal) {
		t.Fatalf("garbage journal error = %v, want ErrBadJournal", err)
	}
	if err := m.LoadJournal([]byte("{}")); !errors.Is(err, impl.ErrBadJournal) {
		t.Fatalf("empty object journal error = %v, want ErrBadJournal", err)
	}
	if watermark, ok := m.Watermark("okta"); !ok || watermark != 1 {
		t.Fatalf("Watermark after rejected journals = %d/%v, want 1", watermark, ok)
	}
	if group, ok := m.GroupAt("eng"); !ok || group.Members != 1 {
		t.Fatalf("group after rejected journals = %+v/%v, want one member", group, ok)
	}
}

func TestConcurrentDistinctGroupsMerged(t *testing.T) {
	limits := testMergeLimits()
	limits.MaxSources = 16
	limits.MaxGroups = 16
	limits.MaxConflicts = 16
	m := impl.NewDirectoryMerger(limits)
	const workers = 8
	for i := 0; i < workers; i++ {
		attachTestSource(t, m, fmt.Sprintf("src-%02d", i))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			source := fmt.Sprintf("src-%02d", i)
			_, errs[i] = m.ApplyGroupBatch(impl.GroupBatch{
				Source:    source,
				GroupID:   fmt.Sprintf("grp-%02d", i),
				Watermark: 1,
				Vector:    map[string]uint64{source: 1},
				Ops:       []impl.MemberOp{addMember(fmt.Sprintf("member-%02d", i))},
			})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("batch %d failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		group, ok := m.GroupAt(fmt.Sprintf("grp-%02d", i))
		if !ok || group.Members != 1 || group.State != impl.GroupMerged {
			t.Fatalf("group %d = %+v/%v, want one merged member", i, group, ok)
		}
		if watermark, ok := m.Watermark(fmt.Sprintf("src-%02d", i)); !ok || watermark != 1 {
			t.Fatalf("watermark %d = %d/%v, want 1", i, watermark, ok)
		}
	}
}

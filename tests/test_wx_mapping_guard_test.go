package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-sys-07"
)

func newGuard(maxExec, maxAliases, maxSafepoints int) *impl.WxMappingGuard {
	return impl.NewWxMappingGuard(impl.GuardConfig{
		MaxExecPages:   maxExec,
		MaxAliasGroups: maxAliases,
		MaxSafepoints:  maxSafepoints,
	})
}

func mustMap(t *testing.T, g *impl.WxMappingGuard, start uint64, pages int, perm impl.Perm, file string) impl.MappingID {
	t.Helper()
	id, err := g.Map(start, pages, perm, file)
	if err != nil {
		t.Fatalf("Map(%d, %d, %+v, %q) failed: %v", start, pages, perm, file, err)
	}
	return id
}

func mustLookup(t *testing.T, g *impl.WxMappingGuard, id impl.MappingID) impl.MappingInfo {
	t.Helper()
	info, err := g.Lookup(id)
	if err != nil {
		t.Fatalf("Lookup(%d) failed: %v", id, err)
	}
	return info
}

func TestMapRejectsWriteExecCombination(t *testing.T) {
	g := newGuard(8, 4, 8)
	if _, err := g.Map(0, 4, impl.Perm{Write: true, Exec: true}, ""); !errors.Is(err, impl.ErrWxConflict) {
		t.Fatalf("write+exec map error = %v, want ErrWxConflict", err)
	}
	if _, err := g.Map(4, 0, impl.Perm{Write: true}, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero page map error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Map(0, -1, impl.Perm{Exec: true}, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative page map error = %v, want ErrInvalidRequest", err)
	}
}

func TestMapAssignsIncreasingIDsAndRecordsAttributes(t *testing.T) {
	g := newGuard(8, 4, 8)
	first := mustMap(t, g, 10, 4, impl.Perm{Write: true}, "jit-code")
	second := mustMap(t, g, 20, 2, impl.Perm{Exec: true}, "")
	if second <= first {
		t.Fatalf("mapping identifiers did not increase: %d then %d", first, second)
	}
	info := mustLookup(t, g, first)
	if info.Start != 10 || info.Pages != 4 || info.Generation != 1 {
		t.Fatalf("first mapping = %+v, want start 10 pages 4 generation 1", info)
	}
	if !info.Perm.Write || info.Perm.Exec || info.File != "jit-code" {
		t.Fatalf("first mapping permissions = %+v file %q, want write-only file backed", info.Perm, info.File)
	}
	stats := g.Stats()
	if stats.Segments != 2 || stats.ExecPages != 2 {
		t.Fatalf("stats after two mappings = %+v, want two segments and two exec pages", stats)
	}
}

func TestMapRejectsOverlappingRanges(t *testing.T) {
	g := newGuard(8, 4, 8)
	first := mustMap(t, g, 0, 4, impl.Perm{Write: true}, "")
	if _, err := g.Map(3, 2, impl.Perm{Exec: true}, ""); !errors.Is(err, impl.ErrMappingOverlap) {
		t.Fatalf("overlapping map error = %v, want ErrMappingOverlap", err)
	}
	adjacent := mustMap(t, g, 4, 2, impl.Perm{}, "")
	if adjacent <= first {
		t.Fatalf("adjacent mapping id %d did not follow %d", adjacent, first)
	}
}

func TestResolveFindsCoveringSegment(t *testing.T) {
	g := newGuard(8, 4, 8)
	id := mustMap(t, g, 10, 4, impl.Perm{Write: true}, "")
	for _, page := range []uint64{10, 12, 13} {
		info, err := g.Resolve(page)
		if err != nil {
			t.Fatalf("Resolve(%d) failed: %v", page, err)
		}
		if info.ID != id || info.Start != 10 {
			t.Fatalf("Resolve(%d) = %+v, want segment %d starting at 10", page, info, id)
		}
	}
	if _, err := g.Resolve(9); !errors.Is(err, impl.ErrMappingNotFound) {
		t.Fatalf("Resolve(9) error = %v, want ErrMappingNotFound", err)
	}
	if _, err := g.Resolve(14); !errors.Is(err, impl.ErrMappingNotFound) {
		t.Fatalf("Resolve(14) error = %v, want ErrMappingNotFound", err)
	}
}

func TestProtectWholeRangeUpdatesPermissions(t *testing.T) {
	g := newGuard(8, 4, 8)
	id := mustMap(t, g, 10, 4, impl.Perm{Write: true}, "code.bin")
	if err := g.Protect(id, 0, 4, impl.Perm{Exec: true}); err != nil {
		t.Fatalf("Protect whole range failed: %v", err)
	}
	info := mustLookup(t, g, id)
	if info.Perm.Write || !info.Perm.Exec || info.Pages != 4 || info.Start != 10 {
		t.Fatalf("mapping after protect = %+v, want exec-only range 10..14", info)
	}
	if info.Generation != 2 {
		t.Fatalf("generation after protect = %d, want 2", info.Generation)
	}
	if stats := g.Stats(); stats.ExecPages != 4 || stats.Segments != 1 {
		t.Fatalf("stats after protect = %+v, want four exec pages in one segment", stats)
	}
}

func TestProtectRejectsOutOfRangeChanges(t *testing.T) {
	g := newGuard(8, 4, 8)
	id := mustMap(t, g, 10, 4, impl.Perm{Write: true}, "")
	if err := g.Protect(id, 0, 5, impl.Perm{Exec: true}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("oversized protect error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Protect(id, -1, 1, impl.Perm{Exec: true}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative offset protect error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Protect(id, 2, 0, impl.Perm{Exec: true}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero page protect error = %v, want ErrInvalidRequest", err)
	}
	info := mustLookup(t, g, id)
	if info.Generation != 1 || !info.Perm.Write || info.Perm.Exec {
		t.Fatalf("mapping changed by rejected protect: %+v", info)
	}
	if stats := g.Stats(); stats.ExecPages != 0 {
		t.Fatalf("exec pages changed by rejected protect: %+v", stats)
	}
}

func TestProtectEnforcesExecBudget(t *testing.T) {
	g := newGuard(4, 4, 8)
	first := mustMap(t, g, 0, 4, impl.Perm{Write: true}, "")
	if err := g.Protect(first, 0, 3, impl.Perm{Exec: true}); err != nil {
		t.Fatalf("protect within budget failed: %v", err)
	}
	second := mustMap(t, g, 10, 2, impl.Perm{Write: true}, "")
	if err := g.Protect(second, 0, 2, impl.Perm{Exec: true}); !errors.Is(err, impl.ErrExecBudget) {
		t.Fatalf("protect over exec budget error = %v, want ErrExecBudget", err)
	}
	info := mustLookup(t, g, second)
	if !info.Perm.Write || info.Perm.Exec {
		t.Fatalf("mapping changed by over-budget protect: %+v", info)
	}
	if stats := g.Stats(); stats.ExecPages != 3 {
		t.Fatalf("exec pages after rejected protect = %d, want 3", stats.ExecPages)
	}
}

func TestMapEnforcesExecBudget(t *testing.T) {
	g := newGuard(2, 4, 8)
	if _, err := g.Map(0, 3, impl.Perm{Exec: true}, ""); !errors.Is(err, impl.ErrExecBudget) {
		t.Fatalf("over-budget exec map error = %v, want ErrExecBudget", err)
	}
	id := mustMap(t, g, 0, 2, impl.Perm{Exec: true}, "")
	if info := mustLookup(t, g, id); !info.Perm.Exec {
		t.Fatalf("exec-only mapping lost its exec bit: %+v", info)
	}
	if stats := g.Stats(); stats.ExecPages != 2 {
		t.Fatalf("exec pages = %d, want 2", stats.ExecPages)
	}
}

func TestUnmapReleasesExecBudget(t *testing.T) {
	g := newGuard(4, 4, 8)
	id := mustMap(t, g, 0, 2, impl.Perm{Exec: true}, "")
	if err := g.Unmap(id); err != nil {
		t.Fatalf("Unmap failed: %v", err)
	}
	if _, err := g.Lookup(id); !errors.Is(err, impl.ErrMappingNotFound) {
		t.Fatalf("Lookup after unmap error = %v, want ErrMappingNotFound", err)
	}
	if _, err := g.Resolve(0); !errors.Is(err, impl.ErrMappingNotFound) {
		t.Fatalf("Resolve after unmap error = %v, want ErrMappingNotFound", err)
	}
	if err := g.Unmap(id); !errors.Is(err, impl.ErrMappingNotFound) {
		t.Fatalf("second unmap error = %v, want ErrMappingNotFound", err)
	}
	if stats := g.Stats(); stats.ExecPages != 0 || stats.Segments != 0 {
		t.Fatalf("stats after unmap = %+v, want no segments and no exec pages", stats)
	}
}

func TestBeginAliasRequiresWriteOnlyMapping(t *testing.T) {
	g := newGuard(8, 4, 8)
	code := mustMap(t, g, 0, 4, impl.Perm{Write: true}, "")
	alias, err := g.BeginAlias(code)
	if err != nil {
		t.Fatalf("BeginAlias failed: %v", err)
	}
	group, err := g.DescribeAlias(alias)
	if err != nil {
		t.Fatalf("DescribeAlias failed: %v", err)
	}
	if group.State != impl.AliasWriting || group.Code != code || group.ExecAlias == 0 {
		t.Fatalf("new alias group = %+v, want writing state with exec alias", group)
	}
	execAlias := mustLookup(t, g, group.ExecAlias)
	if execAlias.Perm.Exec || execAlias.Perm.Write {
		t.Fatalf("unpublished exec alias permissions = %+v, want inactive", execAlias.Perm)
	}
	execMapping := mustMap(t, g, 10, 2, impl.Perm{Exec: true}, "")
	if _, err := g.BeginAlias(execMapping); !errors.Is(err, impl.ErrAliasState) {
		t.Fatalf("BeginAlias on exec mapping error = %v, want ErrAliasState", err)
	}
}

func TestWriteAndPublishFollowSafepoint(t *testing.T) {
	g := newGuard(8, 4, 8)
	code := mustMap(t, g, 0, 4, impl.Perm{Write: true}, "")
	alias, err := g.BeginAlias(code)
	if err != nil {
		t.Fatalf("BeginAlias failed: %v", err)
	}
	if err := g.WriteCode(alias, 2); err != nil {
		t.Fatalf("WriteCode failed: %v", err)
	}
	if err := g.Publish(alias); !errors.Is(err, impl.ErrSafepointRequired) {
		t.Fatalf("publish before safepoint error = %v, want ErrSafepointRequired", err)
	}
	generation, err := g.AdvanceSafepoint()
	if err != nil || generation != 1 {
		t.Fatalf("AdvanceSafepoint = %d/%v, want generation 1", generation, err)
	}
	if err := g.Publish(alias); err != nil {
		t.Fatalf("Publish after safepoint failed: %v", err)
	}
	group, err := g.DescribeAlias(alias)
	if err != nil {
		t.Fatalf("DescribeAlias after publish failed: %v", err)
	}
	if group.State != impl.AliasPublished || group.PublishedGen != 1 {
		t.Fatalf("published group = %+v, want published at generation 1", group)
	}
	execAlias := mustLookup(t, g, group.ExecAlias)
	if !execAlias.Perm.Exec || execAlias.Perm.Write {
		t.Fatalf("published exec alias permissions = %+v, want exec-only", execAlias.Perm)
	}
	if codeInfo := mustLookup(t, g, code); codeInfo.Perm.Write {
		t.Fatalf("write alias still writable after publish: %+v", codeInfo.Perm)
	}
	if stats := g.Stats(); stats.Published != 1 || stats.ExecPages != 4 {
		t.Fatalf("stats after publish = %+v, want one published group and four exec pages", stats)
	}
}

func TestPublishRequiresWrittenCode(t *testing.T) {
	g := newGuard(8, 4, 8)
	code := mustMap(t, g, 0, 4, impl.Perm{Write: true}, "")
	alias, err := g.BeginAlias(code)
	if err != nil {
		t.Fatalf("BeginAlias failed: %v", err)
	}
	if _, err := g.AdvanceSafepoint(); err != nil {
		t.Fatalf("AdvanceSafepoint failed: %v", err)
	}
	if err := g.Publish(alias); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("publish without written code error = %v, want ErrNotReady", err)
	}
	group, err := g.DescribeAlias(alias)
	if err != nil {
		t.Fatalf("DescribeAlias failed: %v", err)
	}
	if group.State != impl.AliasWriting {
		t.Fatalf("group state after rejected publish = %v, want writing", group.State)
	}
	if execAlias := mustLookup(t, g, group.ExecAlias); execAlias.Perm.Exec {
		t.Fatalf("exec alias became executable after rejected publish")
	}
	if err := g.WriteCode(alias, 1); err != nil {
		t.Fatalf("WriteCode after rejected publish failed: %v", err)
	}
	if _, err := g.AdvanceSafepoint(); err != nil {
		t.Fatalf("second AdvanceSafepoint failed: %v", err)
	}
	if err := g.Publish(alias); err != nil {
		t.Fatalf("Publish after writing failed: %v", err)
	}
}

func TestReclaimReleasesPublishedGroup(t *testing.T) {
	g := newGuard(8, 4, 8)
	code := mustMap(t, g, 0, 4, impl.Perm{Write: true}, "")
	alias, err := g.BeginAlias(code)
	if err != nil {
		t.Fatalf("BeginAlias failed: %v", err)
	}
	if err := g.WriteCode(alias, 4); err != nil {
		t.Fatalf("WriteCode failed: %v", err)
	}
	if _, err := g.AdvanceSafepoint(); err != nil {
		t.Fatalf("AdvanceSafepoint failed: %v", err)
	}
	if err := g.Publish(alias); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if _, err := g.AdvanceSafepoint(); err != nil {
		t.Fatalf("post-publish AdvanceSafepoint failed: %v", err)
	}
	group, err := g.DescribeAlias(alias)
	if err != nil {
		t.Fatalf("DescribeAlias failed: %v", err)
	}
	execAlias := group.ExecAlias
	if err := g.Reclaim(alias); err != nil {
		t.Fatalf("Reclaim failed: %v", err)
	}
	if _, err := g.Lookup(execAlias); !errors.Is(err, impl.ErrMappingNotFound) {
		t.Fatalf("Lookup of reclaimed exec alias error = %v, want ErrMappingNotFound", err)
	}
	if err := g.Reclaim(alias); !errors.Is(err, impl.ErrAlreadyReclaimed) {
		t.Fatalf("second reclaim error = %v, want ErrAlreadyReclaimed", err)
	}
	stats := g.Stats()
	if stats.ExecPages != 0 || stats.Reclaimed != 1 {
		t.Fatalf("stats after reclaim = %+v, want zero exec pages and one reclaimed group", stats)
	}
}

func TestAliasGroupBudget(t *testing.T) {
	g := newGuard(8, 1, 8)
	first := mustMap(t, g, 0, 2, impl.Perm{Write: true}, "")
	second := mustMap(t, g, 10, 2, impl.Perm{Write: true}, "")
	alias, err := g.BeginAlias(first)
	if err != nil {
		t.Fatalf("BeginAlias failed: %v", err)
	}
	if _, err := g.BeginAlias(first); !errors.Is(err, impl.ErrAliasExists) {
		t.Fatalf("second alias on same mapping error = %v, want ErrAliasExists", err)
	}
	if _, err := g.BeginAlias(second); !errors.Is(err, impl.ErrAliasBudget) {
		t.Fatalf("alias over budget error = %v, want ErrAliasBudget", err)
	}
	if stats := g.Stats(); stats.AliasGroups != 1 || stats.WritingGroups != 1 {
		t.Fatalf("stats with one alias = %+v, want one writing group", stats)
	}
	if _, err := g.DescribeAlias(alias); err != nil {
		t.Fatalf("DescribeAlias after rejected groups failed: %v", err)
	}
}

func TestSnapshotRestoreResumesAliasState(t *testing.T) {
	g := newGuard(8, 4, 8)
	code := mustMap(t, g, 0, 4, impl.Perm{Write: true}, "code.bin")
	alias, err := g.BeginAlias(code)
	if err != nil {
		t.Fatalf("BeginAlias failed: %v", err)
	}
	if err := g.WriteCode(alias, 2); err != nil {
		t.Fatalf("WriteCode failed: %v", err)
	}
	if _, err := g.AdvanceSafepoint(); err != nil {
		t.Fatalf("AdvanceSafepoint failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard(8, 4, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if info := mustLookup(t, restored, code); info.Pages != 4 || !info.Perm.Write {
		t.Fatalf("restored mapping = %+v, want write-only four pages", info)
	}
	group, err := restored.DescribeAlias(alias)
	if err != nil {
		t.Fatalf("DescribeAlias after restore failed: %v", err)
	}
	if group.State != impl.AliasStaged {
		t.Fatalf("restored alias state = %v, want staged", group.State)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("stats changed after rejected restore: %+v", restored.Stats())
	}
	if err := restored.Publish(alias); err != nil {
		t.Fatalf("Publish after restore failed: %v", err)
	}
}

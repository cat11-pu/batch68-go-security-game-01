package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-userns-idmap-guard"
)

func testGuardConfig() impl.GuardConfig {
	return impl.GuardConfig{
		MaxNamespaces:           8,
		MaxMappings:             16,
		MaxMappingsPerNamespace: 4,
		MaxComparisons:          8,
	}
}

func newTestGuard(t *testing.T) *impl.IDMapGuard {
	t.Helper()
	return impl.NewIDMapGuard(testGuardConfig())
}

func createTestNamespace(t *testing.T, g *impl.IDMapGuard, id, parent string) impl.Namespace {
	t.Helper()
	ns, err := g.CreateNamespace(id, parent)
	if err != nil {
		t.Fatalf("CreateNamespace(%q, %q) failed: %v", id, parent, err)
	}
	return ns
}

func addTestMapping(t *testing.T, g *impl.IDMapGuard, namespace string, innerStart, outerStart, count uint32) impl.Mapping {
	t.Helper()
	mapping, err := g.AddMapping(namespace, innerStart, outerStart, count)
	if err != nil {
		t.Fatalf("AddMapping(%q) failed: %v", namespace, err)
	}
	return mapping
}

func TestConfigureReplacesGuardBounds(t *testing.T) {
	g := newTestGuard(t)
	next := impl.GuardConfig{
		MaxNamespaces:           16,
		MaxMappings:             32,
		MaxMappingsPerNamespace: 8,
		MaxComparisons:          4,
	}
	if err := g.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := g.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	g := newTestGuard(t)
	cases := []impl.GuardConfig{
		{MaxNamespaces: 0, MaxMappings: 4, MaxMappingsPerNamespace: 2, MaxComparisons: 4},
		{MaxNamespaces: 4, MaxMappings: 0, MaxMappingsPerNamespace: 2, MaxComparisons: 4},
		{MaxNamespaces: 4, MaxMappings: 4, MaxMappingsPerNamespace: 0, MaxComparisons: 4},
		{MaxNamespaces: 4, MaxMappings: 4, MaxMappingsPerNamespace: 2, MaxComparisons: 0},
	}
	for i, cfg := range cases {
		if err := g.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := g.Config(); got != testGuardConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestFreshGuardStartsEmpty(t *testing.T) {
	g := newTestGuard(t)
	if seq := g.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1", seq)
	}
	if n := g.Namespaces(); n != 0 {
		t.Fatalf("Namespaces() = %d, want 0", n)
	}
	if n := g.ActiveMappings(); n != 0 {
		t.Fatalf("ActiveMappings() = %d, want 0", n)
	}
	stats := g.Stats()
	if stats.Namespaces != 0 || stats.Mappings != 0 || stats.Frozen != 0 || stats.Translates != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := g.Namespace("ns-missing"); ok {
		t.Fatalf("Namespace of a missing id reported ok")
	}
	if _, ok := g.Generation("ns-missing"); ok {
		t.Fatalf("Generation of a missing id reported ok")
	}
	if roots := g.Roots(); len(roots) != 0 {
		t.Fatalf("Roots() = %v, want none", roots)
	}
}

func TestCreateNamespaceRecordsParent(t *testing.T) {
	g := newTestGuard(t)
	root := createTestNamespace(t, g, "root", "")
	if root.ID != "root" || root.Parent != "" || root.Generation != 1 || root.State != impl.NamespaceActive || root.Mappings != 0 || root.Extent != 0 {
		t.Fatalf("root namespace = %+v, want an active generation 1 root", root)
	}
	child := createTestNamespace(t, g, "child", "root")
	if child.ID != "child" || child.Parent != "root" || child.Generation != 1 {
		t.Fatalf("child namespace = %+v, want child under root", child)
	}
	stored, ok := g.Namespace("child")
	if !ok || stored.Parent != "root" || stored.State != impl.NamespaceActive {
		t.Fatalf("Namespace(child) = %+v/%v, want the registered child", stored, ok)
	}
	if n := g.Namespaces(); n != 2 {
		t.Fatalf("Namespaces() = %d, want 2", n)
	}
	if children := g.ChildrenOf("root"); len(children) != 1 || children[0] != "child" {
		t.Fatalf("ChildrenOf(root) = %v, want [child]", children)
	}
	if roots := g.Roots(); len(roots) != 1 || roots[0] != "root" {
		t.Fatalf("Roots() = %v, want [root]", roots)
	}
	if stats := g.Stats(); stats.Namespaces != 2 {
		t.Fatalf("Stats() = %+v, want two namespaces", stats)
	}
	if _, err := g.CreateNamespace("child", "root"); !errors.Is(err, impl.ErrNamespaceExists) {
		t.Fatalf("duplicate namespace error = %v, want ErrNamespaceExists", err)
	}
	if _, err := g.CreateNamespace("orphan", "missing"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrNamespaceNotFound", err)
	}
}

func TestAddMappingTranslatesRange(t *testing.T) {
	g := newTestGuard(t)
	createTestNamespace(t, g, "root", "")
	mapping := addTestMapping(t, g, "root", 0, 100000, 65536)
	if mapping.Namespace != "root" || mapping.InnerStart != 0 || mapping.OuterStart != 100000 || mapping.Count != 65536 {
		t.Fatalf("mapping = %+v, want 0..65536 to 100000..165536", mapping)
	}
	if outer, err := g.Translate("root", 0); err != nil || outer != 100000 {
		t.Fatalf("Translate(0) = %d/%v, want 100000/nil", outer, err)
	}
	if outer, err := g.Translate("root", 65535); err != nil || outer != 165535 {
		t.Fatalf("Translate(65535) = %d/%v, want 165535/nil", outer, err)
	}
	if outer, err := g.TranslateAt("root", 5, 1); err != nil || outer != 100005 {
		t.Fatalf("TranslateAt(5, 1) = %d/%v, want 100005/nil", outer, err)
	}
	if inner, err := g.Reverse("root", 100005); err != nil || inner != 5 {
		t.Fatalf("Reverse(100005) = %d/%v, want 5/nil", inner, err)
	}
	stored, ok := g.Mapping("root", 0)
	if !ok || stored.OuterStart != 100000 || stored.Count != 65536 {
		t.Fatalf("Mapping(root, 0) = %+v/%v, want the registered range", stored, ok)
	}
	if mappings := g.MappingsOf("root"); len(mappings) != 1 || mappings[0].InnerStart != 0 {
		t.Fatalf("MappingsOf(root) = %+v, want one mapping", mappings)
	}
	if extent := g.Extent("root"); extent != 65536 {
		t.Fatalf("Extent(root) = %d, want 65536", extent)
	}
	if stats := g.Stats(); stats.Mappings != 1 || stats.Translates != 3 || stats.Reverses != 1 {
		t.Fatalf("Stats() = %+v, want one mapping with translations", stats)
	}
}

func TestChildMappingMustStayInsideParent(t *testing.T) {
	g := newTestGuard(t)
	createTestNamespace(t, g, "root", "")
	createTestNamespace(t, g, "child", "root")
	addTestMapping(t, g, "root", 0, 100000, 1000)
	addTestMapping(t, g, "child", 0, 100000, 500)
	if outer, err := g.Translate("child", 10); err != nil || outer != 100010 {
		t.Fatalf("Translate(child, 10) = %d/%v, want 100010/nil", outer, err)
	}
	if _, err := g.AddMapping("child", 500, 200000, 10); !errors.Is(err, impl.ErrOutOfParentRange) {
		t.Fatalf("outside parent range error = %v, want ErrOutOfParentRange", err)
	}
	if _, err := g.AddMapping("child", 400, 100600, 200); !errors.Is(err, impl.ErrMappingOverlap) {
		t.Fatalf("overlapping inner range error = %v, want ErrMappingOverlap", err)
	}
	addTestMapping(t, g, "child", 500, 100500, 400)
	if extent := g.Extent("child"); extent != 900 {
		t.Fatalf("Extent(child) = %d, want 900", extent)
	}
	if stats := g.Stats(); stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
}

func TestReparentAdvancesGeneration(t *testing.T) {
	g := newTestGuard(t)
	createTestNamespace(t, g, "root", "")
	createTestNamespace(t, g, "child", "root")
	addTestMapping(t, g, "child", 0, 100000, 10)
	if _, err := g.Translate("child", 5); err != nil {
		t.Fatalf("Translate before reparent failed: %v", err)
	}
	ns, err := g.Reparent("child", "")
	if err != nil {
		t.Fatalf("Reparent failed: %v", err)
	}
	if ns.Parent != "" || ns.Generation != 2 || ns.Mappings != 0 {
		t.Fatalf("namespace after reparent = %+v, want generation 2 with no mappings", ns)
	}
	if _, err := g.Translate("child", 0); !errors.Is(err, impl.ErrIDUnmapped) {
		t.Fatalf("translation after reparent error = %v, want ErrIDUnmapped", err)
	}
	if _, err := g.TranslateAt("child", 0, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation error = %v, want ErrStaleGeneration", err)
	}
	if _, err := g.TranslateAt("child", 0, 2); !errors.Is(err, impl.ErrIDUnmapped) {
		t.Fatalf("current generation translation error = %v, want ErrIDUnmapped", err)
	}
	addTestMapping(t, g, "child", 0, 200000, 10)
	if outer, err := g.Translate("child", 0); err != nil || outer != 200000 {
		t.Fatalf("Translate after remap = %d/%v, want 200000/nil", outer, err)
	}
	if _, err := g.Reparent("root", "child"); !errors.Is(err, impl.ErrParentCycle) {
		t.Fatalf("cycle error = %v, want ErrParentCycle", err)
	}
	if stats := g.Stats(); stats.Reparents != 1 {
		t.Fatalf("Stats() = %+v, want one reparent", stats)
	}
}

func TestAddMappingRejectsOverlap(t *testing.T) {
	g := newTestGuard(t)
	createTestNamespace(t, g, "root", "")
	addTestMapping(t, g, "root", 100, 1000, 100)
	if _, err := g.AddMapping("root", 150, 2000, 10); !errors.Is(err, impl.ErrMappingOverlap) {
		t.Fatalf("inner overlap error = %v, want ErrMappingOverlap", err)
	}
	if _, err := g.AddMapping("root", 300, 1050, 10); !errors.Is(err, impl.ErrMappingOverlap) {
		t.Fatalf("outer overlap error = %v, want ErrMappingOverlap", err)
	}
	if _, err := g.AddMapping("root", 100, 3000, 5); !errors.Is(err, impl.ErrMappingExists) {
		t.Fatalf("duplicate inner start error = %v, want ErrMappingExists", err)
	}
	if _, err := g.AddMapping("root", 200, 1100, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero count error = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.AddMapping("root", 0xFFFFFFFF, 4000, 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("overflowing range error = %v, want ErrInvalidArgument", err)
	}
	addTestMapping(t, g, "root", 200, 1100, 100)
	if mappings := g.MappingsOf("root"); len(mappings) != 2 || mappings[0].InnerStart != 100 || mappings[1].InnerStart != 200 {
		t.Fatalf("MappingsOf(root) = %+v, want the two adjacent ranges", mappings)
	}
	if stats := g.Stats(); stats.Rejected != 5 || stats.Mappings != 2 {
		t.Fatalf("Stats() = %+v, want five rejections and two mappings", stats)
	}
}

func TestTranslateRejectsUnknownAndStale(t *testing.T) {
	g := newTestGuard(t)
	createTestNamespace(t, g, "root", "")
	addTestMapping(t, g, "root", 0, 1000, 100)
	if _, err := g.Translate("root", 500); !errors.Is(err, impl.ErrIDUnmapped) {
		t.Fatalf("unmapped inner id error = %v, want ErrIDUnmapped", err)
	}
	if _, err := g.Reverse("root", 5000); !errors.Is(err, impl.ErrIDUnmapped) {
		t.Fatalf("unmapped outer id error = %v, want ErrIDUnmapped", err)
	}
	if _, err := g.TranslateAt("root", 5, 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation error = %v, want ErrStaleGeneration", err)
	}
	if _, err := g.Translate("missing", 0); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown namespace error = %v, want ErrNamespaceNotFound", err)
	}
	if stats := g.Stats(); stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want four rejections", stats)
	}
}

func TestFreezeRejectsMappingChanges(t *testing.T) {
	g := newTestGuard(t)
	createTestNamespace(t, g, "root", "")
	createTestNamespace(t, g, "child", "root")
	addTestMapping(t, g, "root", 0, 100000, 1000)
	addTestMapping(t, g, "child", 0, 100000, 10)
	frozen, err := g.Freeze("child")
	if err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	if frozen.State != impl.NamespaceFrozen {
		t.Fatalf("namespace = %+v, want frozen", frozen)
	}
	if _, err := g.AddMapping("child", 100, 200000, 10); !errors.Is(err, impl.ErrNamespaceFrozen) {
		t.Fatalf("mapping on frozen namespace error = %v, want ErrNamespaceFrozen", err)
	}
	if err := g.RemoveMapping("child", 0); !errors.Is(err, impl.ErrNamespaceFrozen) {
		t.Fatalf("removal on frozen namespace error = %v, want ErrNamespaceFrozen", err)
	}
	if _, err := g.Reparent("child", ""); !errors.Is(err, impl.ErrNamespaceFrozen) {
		t.Fatalf("reparent on frozen namespace error = %v, want ErrNamespaceFrozen", err)
	}
	if _, err := g.Freeze("child"); !errors.Is(err, impl.ErrNamespaceFrozen) {
		t.Fatalf("second freeze error = %v, want ErrNamespaceFrozen", err)
	}
	if outer, err := g.Translate("child", 5); err != nil || outer != 100005 {
		t.Fatalf("translation on frozen namespace = %d/%v, want 100005/nil", outer, err)
	}
	if err := g.DeleteNamespace("child"); !errors.Is(err, impl.ErrNamespaceInUse) {
		t.Fatalf("delete of a mapped namespace error = %v, want ErrNamespaceInUse", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want one frozen namespace and four rejections", stats)
	}
}

func TestMappingCountCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testGuardConfig()
	cfg.MaxMappingsPerNamespace = 2
	g := impl.NewIDMapGuard(cfg)
	createTestNamespace(t, g, "root", "")
	addTestMapping(t, g, "root", 0, 1000, 100)
	addTestMapping(t, g, "root", 200, 2000, 100)
	if _, err := g.AddMapping("root", 400, 3000, 100); !errors.Is(err, impl.ErrMappingCap) {
		t.Fatalf("over mapping capacity error = %v, want ErrMappingCap", err)
	}
	if mappings := g.MappingsOf("root"); len(mappings) != 2 {
		t.Fatalf("MappingsOf(root) = %+v, want two mappings", mappings)
	}
	if err := g.RemoveMapping("root", 200); err != nil {
		t.Fatalf("RemoveMapping failed: %v", err)
	}
	addTestMapping(t, g, "root", 400, 3000, 100)
	if mappings := g.MappingsOf("root"); len(mappings) != 2 || mappings[0].InnerStart != 0 || mappings[1].InnerStart != 400 {
		t.Fatalf("MappingsOf(root) = %+v, want the 0 and 400 ranges", mappings)
	}
	if stats := g.Stats(); stats.Mappings != 2 {
		t.Fatalf("Stats() = %+v, want two mappings", stats)
	}
}

func TestGlobalMappingCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testGuardConfig()
	cfg.MaxMappings = 2
	g := impl.NewIDMapGuard(cfg)
	createTestNamespace(t, g, "root", "")
	addTestMapping(t, g, "root", 0, 1000, 100)
	addTestMapping(t, g, "root", 200, 2000, 100)
	if _, err := g.AddMapping("root", 400, 3000, 100); !errors.Is(err, impl.ErrMappingCap) {
		t.Fatalf("over global capacity error = %v, want ErrMappingCap", err)
	}
	if n := g.ActiveMappings(); n != 2 {
		t.Fatalf("ActiveMappings() = %d, want 2", n)
	}
	if err := g.RemoveMapping("root", 0); err != nil {
		t.Fatalf("RemoveMapping failed: %v", err)
	}
	addTestMapping(t, g, "root", 400, 3000, 100)
	if n := g.ActiveMappings(); n != 2 {
		t.Fatalf("ActiveMappings() = %d, want 2 after release", n)
	}
	if stats := g.Stats(); stats.Mappings != 2 {
		t.Fatalf("Stats() = %+v, want two mappings", stats)
	}
}

func TestSnapshotCarriesMappingsAndGenerations(t *testing.T) {
	g := newTestGuard(t)
	createTestNamespace(t, g, "root", "")
	createTestNamespace(t, g, "child", "root")
	addTestMapping(t, g, "root", 0, 100000, 65536)
	addTestMapping(t, g, "child", 0, 100000, 500)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewIDMapGuard(impl.GuardConfig{
		MaxNamespaces:           32,
		MaxMappings:             64,
		MaxMappingsPerNamespace: 8,
		MaxComparisons:          8,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != testGuardConfig() {
		t.Fatalf("restored config = %+v, want the saved bounds", got)
	}
	root, ok := restored.Namespace("root")
	if !ok || root.Generation != 1 || root.Mappings != 1 || root.Extent != 65536 {
		t.Fatalf("restored root = %+v/%v, want one mapping of extent 65536", root, ok)
	}
	child, ok := restored.Namespace("child")
	if !ok || child.Parent != "root" || child.Generation != 1 || child.Mappings != 1 || child.Extent != 500 {
		t.Fatalf("restored child = %+v/%v, want one mapping of extent 500", child, ok)
	}
	if outer, err := restored.Translate("child", 10); err != nil || outer != 100010 {
		t.Fatalf("Translate after restore = %d/%v, want 100010/nil", outer, err)
	}
	if generation, ok := restored.Generation("child"); !ok || generation != 1 {
		t.Fatalf("Generation(child) = %d/%v, want 1/true", generation, ok)
	}
	ns, err := restored.Reparent("child", "")
	if err != nil {
		t.Fatalf("Reparent after restore failed: %v", err)
	}
	if ns.Generation != 2 || ns.Mappings != 0 {
		t.Fatalf("reparented namespace = %+v, want generation 2 with no mappings", ns)
	}
	if _, err := restored.TranslateAt("child", 0, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation after restore error = %v, want ErrStaleGeneration", err)
	}
	addTestMapping(t, restored, "child", 0, 200000, 10)
	if outer, err := restored.Translate("child", 5); err != nil || outer != 200005 {
		t.Fatalf("Translate after remap = %d/%v, want 200005/nil", outer, err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newTestGuard(t)
	createTestNamespace(t, g, "root", "")
	createTestNamespace(t, g, "child", "root")
	addTestMapping(t, g, "root", 0, 100000, 1000)
	addTestMapping(t, g, "child", 0, 100000, 10)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	if outer, err := g.Translate("child", 5); err != nil || outer != 100005 {
		t.Fatalf("translation after rejected restores = %d/%v, want 100005/nil", outer, err)
	}
	if n := g.Namespaces(); n != 2 {
		t.Fatalf("Namespaces() = %d, want 2", n)
	}
	if n := g.ActiveMappings(); n != 2 {
		t.Fatalf("ActiveMappings() = %d, want 2", n)
	}
	if stats := g.Stats(); stats.Mappings != 2 || stats.Reparents != 0 {
		t.Fatalf("Stats() = %+v, want the untouched counters", stats)
	}
}

func TestConcurrentMappingsForDistinctNamespaces(t *testing.T) {
	cfg := testGuardConfig()
	cfg.MaxNamespaces = 16
	cfg.MaxMappings = 32
	g := impl.NewIDMapGuard(cfg)
	createTestNamespace(t, g, "root", "")
	addTestMapping(t, g, "root", 0, 100000, 65536)
	const workers = 8
	for i := 0; i < workers; i++ {
		createTestNamespace(t, g, fmt.Sprintf("child-%02d", i), "root")
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = g.AddMapping(fmt.Sprintf("child-%02d", i), 0, uint32(100000+i*2000), 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("mapping %d failed: %v", i, err)
		}
	}
	if n := g.ActiveMappings(); n != workers+1 {
		t.Fatalf("ActiveMappings() = %d, want %d", n, workers+1)
	}
	for i := 0; i < workers; i++ {
		child := fmt.Sprintf("child-%02d", i)
		want := uint32(100000 + i*2000 + 999)
		outer, err := g.Translate(child, 999)
		if err != nil || outer != want {
			t.Fatalf("%s Translate(999) = %d/%v, want %d/nil", child, outer, err, want)
		}
	}
	if stats := g.Stats(); stats.Mappings != workers+1 {
		t.Fatalf("Stats() = %+v, want %d mappings", stats, workers+1)
	}
}

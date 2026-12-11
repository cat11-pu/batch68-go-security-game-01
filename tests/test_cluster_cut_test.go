package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-meshlet-cluster-cull"
)

func testCutLimits() impl.CutLimits {
	return impl.CutLimits{
		MaxMeshes:          4,
		MaxClustersPerMesh: 8,
		MaxCutClusters:     8,
		MaxErrorMilli:      128,
		CutBudget:          128,
		MaxProbePerCut:     192,
	}
}

func registerTestMesh(t *testing.T, p *impl.ClusterCutPlanner, id string) impl.MeshView {
	t.Helper()
	view, err := p.RegisterMesh(id)
	if err != nil {
		t.Fatalf("RegisterMesh(%q): %v", id, err)
	}
	return view
}

func splitTestCluster(t *testing.T, p *impl.ClusterCutPlanner, meshID string, parent uint64, errorLeft, errorRight int) impl.SplitView {
	t.Helper()
	view, err := p.SplitCluster(meshID, parent, errorLeft, errorRight)
	if err != nil {
		t.Fatalf("SplitCluster(%q,%d,%d,%d): %v", meshID, parent, errorLeft, errorRight, err)
	}
	return view
}

func setTestErrorBudget(t *testing.T, p *impl.ClusterCutPlanner, meshID string, budget int) impl.MeshView {
	t.Helper()
	view, err := p.SetErrorBudget(meshID, budget)
	if err != nil {
		t.Fatalf("SetErrorBudget(%q,%d): %v", meshID, budget, err)
	}
	return view
}

func selectTestCut(t *testing.T, p *impl.ClusterCutPlanner, meshID string) impl.CutView {
	t.Helper()
	view, err := p.SelectCut(meshID)
	if err != nil {
		t.Fatalf("SelectCut(%q): %v", meshID, err)
	}
	return view
}

func TestApplyLimitsAdoptsCutBounds(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	want := impl.CutLimits{
		MaxMeshes:          6,
		MaxClustersPerMesh: 10,
		MaxCutClusters:     12,
		MaxErrorMilli:      256,
		CutBudget:          512,
		MaxProbePerCut:     256,
	}
	if err := p.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := p.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := p.Stats(); stats.Meshes != 0 || stats.Selections != 0 || stats.Splits != 0 {
		t.Fatalf("Stats() = %+v, want an empty planner", stats)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	cases := []impl.CutLimits{
		{MaxMeshes: 0, MaxClustersPerMesh: 4, MaxCutClusters: 4, MaxErrorMilli: 64, CutBudget: 16, MaxProbePerCut: 8},
		{MaxMeshes: 4, MaxClustersPerMesh: 0, MaxCutClusters: 4, MaxErrorMilli: 64, CutBudget: 16, MaxProbePerCut: 8},
		{MaxMeshes: 4, MaxClustersPerMesh: 4, MaxCutClusters: 0, MaxErrorMilli: 64, CutBudget: 16, MaxProbePerCut: 8},
		{MaxMeshes: 4, MaxClustersPerMesh: 4, MaxCutClusters: 4, MaxErrorMilli: 0, CutBudget: 16, MaxProbePerCut: 8},
		{MaxMeshes: 4, MaxClustersPerMesh: 4, MaxCutClusters: 4, MaxErrorMilli: 64, CutBudget: 0, MaxProbePerCut: 8},
		{MaxMeshes: 4, MaxClustersPerMesh: 4, MaxCutClusters: 4, MaxErrorMilli: 64, CutBudget: 16, MaxProbePerCut: 0},
	}
	for i, cfg := range cases {
		if err := p.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := p.Limits(); got != testCutLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestRegisterMeshReportsRootCluster(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	view := registerTestMesh(t, p, "rock")
	if view.MeshID != "rock" || view.Generation != 1 || view.Clusters != 1 || view.Cut != 0 {
		t.Fatalf("RegisterMesh = %+v, want one cluster at generation 1", view)
	}
	if view.Culled != 0 || view.ErrorBudget != 0 || view.CullRadius != 0 {
		t.Fatalf("RegisterMesh = %+v, want an uncut mesh with zero thresholds", view)
	}
	if stored, ok := p.MeshInfo("rock"); !ok || stored != view {
		t.Fatalf("MeshInfo = %+v/%v, want the registered mesh", stored, ok)
	}
	root, ok := p.ClusterInfo("rock", 1)
	if !ok || !root.Leaf || root.Parent != 0 || root.Children != 0 || root.Error != 0 || root.Visible {
		t.Fatalf("ClusterInfo = %+v/%v, want the invisible root leaf", root, ok)
	}
	if list := p.ListClusters("rock"); len(list) != 1 || list[0].Cluster != 1 {
		t.Fatalf("ListClusters() = %+v, want the root cluster", list)
	}
	if stats := p.Stats(); stats.Meshes != 1 || stats.Registers != 1 {
		t.Fatalf("Stats() = %+v, want one registered mesh", stats)
	}
}

func TestRegisterMeshRejectsEmptyDuplicateAndCap(t *testing.T) {
	cfg := testCutLimits()
	cfg.MaxMeshes = 1
	p := impl.NewClusterCutPlanner(cfg)
	if _, err := p.RegisterMesh(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterMesh with an empty id error = %v, want ErrInvalidArgument", err)
	}
	registerTestMesh(t, p, "rock")
	if _, err := p.RegisterMesh("rock"); !errors.Is(err, impl.ErrMeshExists) {
		t.Fatalf("duplicate RegisterMesh error = %v, want ErrMeshExists", err)
	}
	if _, err := p.RegisterMesh("tree"); !errors.Is(err, impl.ErrMeshCap) {
		t.Fatalf("RegisterMesh at the cap error = %v, want ErrMeshCap", err)
	}
	if err := p.RetireMesh("rock"); err != nil {
		t.Fatalf("RetireMesh: %v", err)
	}
	if _, ok := p.MeshInfo("rock"); ok {
		t.Fatal("MeshInfo reports a retired mesh")
	}
	if err := p.RetireMesh("rock"); !errors.Is(err, impl.ErrMeshMissing) {
		t.Fatalf("RetireMesh on a missing mesh error = %v, want ErrMeshMissing", err)
	}
	if stats := p.Stats(); stats.Rejected != 4 || stats.Retires != 1 {
		t.Fatalf("Stats() = %+v, want four rejections and one retirement", stats)
	}
}

func TestSplitClusterCreatesTwoLeaves(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	registerTestMesh(t, p, "rock")
	split := splitTestCluster(t, p, "rock", 1, 16, 24)
	if split.Parent != 1 || split.Left != 2 || split.Right != 3 || split.Generation != 2 {
		t.Fatalf("SplitCluster = %+v, want children 2 and 3 at generation 2", split)
	}
	parent, ok := p.ClusterInfo("rock", 1)
	if !ok || parent.Leaf || parent.Children != 2 {
		t.Fatalf("ClusterInfo(1) = %+v/%v, want the internal root", parent, ok)
	}
	left, ok := p.ClusterInfo("rock", 2)
	if !ok || !left.Leaf || left.Parent != 1 || left.Error != 16 {
		t.Fatalf("ClusterInfo(2) = %+v/%v, want the first leaf", left, ok)
	}
	if clusters := p.ListClusters("rock"); len(clusters) != 3 {
		t.Fatalf("ListClusters() = %+v, want three nodes", clusters)
	}
	view, ok := p.MeshInfo("rock")
	if !ok || view.Clusters != 3 || view.Generation != 2 {
		t.Fatalf("MeshInfo = %+v/%v, want three clusters at generation 2", view, ok)
	}
	if stats := p.Stats(); stats.Splits != 1 {
		t.Fatalf("Stats() = %+v, want one split", stats)
	}
}

func TestCollapseClusterFoldsLeaves(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	registerTestMesh(t, p, "rock")
	splitTestCluster(t, p, "rock", 1, 16, 24)
	collapsed, err := p.CollapseCluster("rock", 1)
	if err != nil {
		t.Fatalf("CollapseCluster: %v", err)
	}
	if !collapsed.Leaf || collapsed.Children != 0 || collapsed.Cluster != 1 {
		t.Fatalf("CollapseCluster = %+v, want the root leaf again", collapsed)
	}
	if _, ok := p.ClusterInfo("rock", 2); ok {
		t.Fatal("ClusterInfo reports a folded child")
	}
	view, ok := p.MeshInfo("rock")
	if !ok || view.Clusters != 1 || view.Generation != 3 {
		t.Fatalf("MeshInfo = %+v/%v, want one cluster at generation 3", view, ok)
	}
	if stats := p.Stats(); stats.Collapses != 1 {
		t.Fatalf("Stats() = %+v, want one collapse", stats)
	}
}

func TestSelectCutPublishesVisibleLeaves(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	registerTestMesh(t, p, "rock")
	splitTestCluster(t, p, "rock", 1, 16, 24)
	budget := setTestErrorBudget(t, p, "rock", 32)
	if budget.ErrorBudget != 32 || budget.Generation != 3 {
		t.Fatalf("SetErrorBudget = %+v, want budget 32 at generation 3", budget)
	}
	cut := selectTestCut(t, p, "rock")
	if cut.MeshID != "rock" || cut.Generation != 3 || cut.Revision != 1 {
		t.Fatalf("SelectCut = %+v, want revision 1 at generation 3", cut)
	}
	if len(cut.Clusters) != 2 || cut.Tested != 3 || cut.Visible != 2 || cut.Culled != 0 {
		t.Fatalf("SelectCut = %+v, want two visible leaves from three tested nodes", cut)
	}
	if stored, ok := p.CutInfo("rock"); !ok || stored.Revision != cut.Revision || len(stored.Clusters) != 2 {
		t.Fatalf("CutInfo = %+v/%v, want the published cut", stored, ok)
	}
	visible, err := p.VisibleClusters("rock")
	if err != nil || len(visible) != 2 || visible[0].Cluster != 2 || visible[1].Cluster != 3 {
		t.Fatalf("VisibleClusters = %+v/%v, want leaves 2 and 3", visible, err)
	}
	view, ok := p.MeshInfo("rock")
	if !ok || view.Cut != 2 || view.Culled != 0 {
		t.Fatalf("MeshInfo = %+v/%v, want two cut clusters", view, ok)
	}
	if stats := p.Stats(); stats.Selections != 1 || stats.Probes != 3 || stats.BudgetSpent != 3 {
		t.Fatalf("Stats() = %+v, want one selection probing three nodes", stats)
	}
}

func TestCullClusterHidesBeyondRadius(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	registerTestMesh(t, p, "rock")
	radius := setMeshRadius(t, p, "rock", 100)
	if radius.CullRadius != 100 {
		t.Fatalf("SetCullRadius = %+v, want radius 100", radius)
	}
	splitTestCluster(t, p, "rock", 1, 16, 24)
	setTestErrorBudget(t, p, "rock", 32)
	selectTestCut(t, p, "rock")
	near, err := p.CullCluster("rock", 2, 50)
	if err != nil {
		t.Fatalf("CullCluster near: %v", err)
	}
	if near.Culled || !near.Visible {
		t.Fatalf("CullCluster near = %+v, want the cluster kept", near)
	}
	far, err := p.CullCluster("rock", 2, 150)
	if err != nil {
		t.Fatalf("CullCluster far: %v", err)
	}
	if !far.Culled || far.Visible {
		t.Fatalf("CullCluster far = %+v, want the cluster culled", far)
	}
	if _, err := p.CullCluster("rock", 3, 40); err != nil {
		t.Fatalf("CullCluster sibling: %v", err)
	}
	visible, err := p.VisibleClusters("rock")
	if err != nil || len(visible) != 1 || visible[0].Cluster != 3 {
		t.Fatalf("VisibleClusters = %+v/%v, want only leaf 3", visible, err)
	}
	view, ok := p.MeshInfo("rock")
	if !ok || view.Culled != 1 || view.Cut != 2 {
		t.Fatalf("MeshInfo = %+v/%v, want one culled cluster", view, ok)
	}
	if stats := p.Stats(); stats.Culls != 3 {
		t.Fatalf("Stats() = %+v, want three cull decisions", stats)
	}
}

func TestResetVisibilityRestoresCut(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	registerTestMesh(t, p, "rock")
	splitTestCluster(t, p, "rock", 1, 16, 24)
	setTestErrorBudget(t, p, "rock", 32)
	selectTestCut(t, p, "rock")
	if _, err := p.CullCluster("rock", 2, 150); err != nil {
		t.Fatalf("CullCluster: %v", err)
	}
	view, err := p.ResetVisibility("rock")
	if err != nil {
		t.Fatalf("ResetVisibility: %v", err)
	}
	if view.Culled != 0 {
		t.Fatalf("ResetVisibility = %+v, want no culled clusters", view)
	}
	cut, ok := p.CutInfo("rock")
	if !ok || cut.Revision != 2 || cut.Visible != 2 || cut.Culled != 0 {
		t.Fatalf("CutInfo = %+v/%v, want revision 2 with two visible clusters", cut, ok)
	}
	left, ok := p.ClusterInfo("rock", 2)
	if !ok || !left.Visible || left.Culled {
		t.Fatalf("ClusterInfo(2) = %+v/%v, want the cluster visible again", left, ok)
	}
	visible, err := p.VisibleClusters("rock")
	if err != nil || len(visible) != 2 {
		t.Fatalf("VisibleClusters = %+v/%v, want both leaves", visible, err)
	}
	if stats := p.Stats(); stats.Resets != 1 {
		t.Fatalf("Stats() = %+v, want one reset", stats)
	}
}

func TestSetErrorBudgetRejectsOutOfBand(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	registerTestMesh(t, p, "rock")
	if _, err := p.SetErrorBudget("rock", 129); !errors.Is(err, impl.ErrErrorOutOfBand) {
		t.Fatalf("SetErrorBudget above the band error = %v, want ErrErrorOutOfBand", err)
	}
	if _, err := p.SetErrorBudget("rock", -1); !errors.Is(err, impl.ErrErrorOutOfBand) {
		t.Fatalf("SetErrorBudget below the band error = %v, want ErrErrorOutOfBand", err)
	}
	if budget, ok := p.ErrorBudgetOf("rock"); !ok || budget != 0 {
		t.Fatalf("ErrorBudgetOf = %d/%v, want the untouched 0", budget, ok)
	}
	if view, ok := p.MeshInfo("rock"); !ok || view.Generation != 1 {
		t.Fatalf("MeshInfo = %+v/%v, want generation 1", view, ok)
	}
	if _, err := p.SetCullRadius("rock", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetCullRadius with a negative radius error = %v, want ErrInvalidArgument", err)
	}
	if stats := p.Stats(); stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three rejections", stats)
	}
}

func TestSplitRejectsInternalUnknownAndStale(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	if _, err := p.SplitCluster("ghost", 1, 1, 1); !errors.Is(err, impl.ErrMeshMissing) {
		t.Fatalf("SplitCluster on an unknown mesh error = %v, want ErrMeshMissing", err)
	}
	registerTestMesh(t, p, "rock")
	if _, err := p.SplitCluster("rock", 9, 1, 1); !errors.Is(err, impl.ErrClusterMissing) {
		t.Fatalf("SplitCluster on an unknown cluster error = %v, want ErrClusterMissing", err)
	}
	splitTestCluster(t, p, "rock", 1, 16, 24)
	if _, err := p.SplitCluster("rock", 1, 4, 4); !errors.Is(err, impl.ErrClusterNotLeaf) {
		t.Fatalf("SplitCluster on an internal cluster error = %v, want ErrClusterNotLeaf", err)
	}
	view, ok := p.MeshInfo("rock")
	if !ok || view.Clusters != 3 || view.Generation != 2 {
		t.Fatalf("MeshInfo = %+v/%v, want the untouched three cluster tree", view, ok)
	}
	if stats := p.Stats(); stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three rejections", stats)
	}
}

func TestClusterCapKeepsHierarchy(t *testing.T) {
	cfg := testCutLimits()
	cfg.MaxClustersPerMesh = 3
	p := impl.NewClusterCutPlanner(cfg)
	registerTestMesh(t, p, "rock")
	splitTestCluster(t, p, "rock", 1, 16, 24)
	if _, err := p.SplitCluster("rock", 2, 8, 8); !errors.Is(err, impl.ErrClusterCap) {
		t.Fatalf("SplitCluster at the cluster cap error = %v, want ErrClusterCap", err)
	}
	if clusters := p.ListClusters("rock"); len(clusters) != 3 {
		t.Fatalf("ListClusters() = %+v, want the three untouched nodes", clusters)
	}
	if view, ok := p.MeshInfo("rock"); !ok || view.Generation != 2 {
		t.Fatalf("MeshInfo = %+v/%v, want generation 2", view, ok)
	}
	if stats := p.Stats(); stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one rejection", stats)
	}
}

func TestCollapseRequiresLeafChildren(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	registerTestMesh(t, p, "rock")
	splitTestCluster(t, p, "rock", 1, 16, 24)
	splitTestCluster(t, p, "rock", 2, 8, 8)
	if _, err := p.CollapseCluster("rock", 1); !errors.Is(err, impl.ErrChildrenNotLeaves) {
		t.Fatalf("CollapseCluster over internal children error = %v, want ErrChildrenNotLeaves", err)
	}
	if clusters := p.ListClusters("rock"); len(clusters) != 5 {
		t.Fatalf("ListClusters() = %+v, want five untouched nodes", clusters)
	}
	if _, err := p.CollapseCluster("rock", 2); err != nil {
		t.Fatalf("CollapseCluster(2): %v", err)
	}
	collapsed, err := p.CollapseCluster("rock", 1)
	if err != nil {
		t.Fatalf("CollapseCluster(1): %v", err)
	}
	if !collapsed.Leaf || collapsed.Children != 0 {
		t.Fatalf("CollapseCluster = %+v, want the root leaf", collapsed)
	}
	if stats := p.Stats(); stats.Collapses != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two collapses and one rejection", stats)
	}
}

func TestCutCapAndBudgetRejectSelect(t *testing.T) {
	capped := testCutLimits()
	capped.MaxCutClusters = 1
	p := impl.NewClusterCutPlanner(capped)
	registerTestMesh(t, p, "rock")
	splitTestCluster(t, p, "rock", 1, 16, 24)
	if _, err := p.SelectCut("rock"); !errors.Is(err, impl.ErrCutCap) {
		t.Fatalf("SelectCut at the cut cap error = %v, want ErrCutCap", err)
	}
	if _, ok := p.CutInfo("rock"); ok {
		t.Fatal("CutInfo reports a cut rejected by the cut cap")
	}
	limited := testCutLimits()
	limited.CutBudget = 2
	q := impl.NewClusterCutPlanner(limited)
	registerTestMesh(t, q, "tree")
	splitTestCluster(t, q, "tree", 1, 16, 24)
	setTestErrorBudget(t, q, "tree", 32)
	if _, err := q.SelectCut("tree"); !errors.Is(err, impl.ErrCutBudget) {
		t.Fatalf("SelectCut beyond the cut budget error = %v, want ErrCutBudget", err)
	}
	if _, ok := q.CutInfo("tree"); ok {
		t.Fatal("CutInfo reports a cut rejected by the budget")
	}
	if stats := q.Stats(); stats.BudgetSpent != 0 || stats.Probes != 0 {
		t.Fatalf("Stats() = %+v, want no budget spent by the rejected cut", stats)
	}
}

func TestExportCutAndLoadCutResumeHierarchy(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	registerTestMesh(t, p, "rock")
	setTestErrorBudget(t, p, "rock", 32)
	setMeshRadius(t, p, "rock", 100)
	splitTestCluster(t, p, "rock", 1, 16, 24)
	selectTestCut(t, p, "rock")
	if _, err := p.CullCluster("rock", 2, 150); err != nil {
		t.Fatalf("CullCluster: %v", err)
	}
	data, err := p.ExportCut()
	if err != nil {
		t.Fatalf("ExportCut: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportCut returned an empty ledger")
	}
	restored := impl.NewClusterCutPlanner(testCutLimits())
	if err := restored.LoadCut(data); err != nil {
		t.Fatalf("LoadCut: %v", err)
	}
	view, ok := restored.MeshInfo("rock")
	if !ok || view.Clusters != 3 || view.Cut != 2 || view.Culled != 1 || view.ErrorBudget != 32 || view.CullRadius != 100 {
		t.Fatalf("MeshInfo after load = %+v/%v, want the culled three cluster mesh", view, ok)
	}
	if budget, ok := restored.ErrorBudgetOf("rock"); !ok || budget != 32 {
		t.Fatalf("ErrorBudgetOf after load = %d/%v, want 32", budget, ok)
	}
	cut, ok := restored.CutInfo("rock")
	if !ok || cut.Revision != 1 || cut.Visible != 1 || len(cut.Clusters) != 2 {
		t.Fatalf("CutInfo after load = %+v/%v, want the resumed cut", cut, ok)
	}
	visible, err := restored.VisibleClusters("rock")
	if err != nil || len(visible) != 1 || visible[0].Cluster != 3 {
		t.Fatalf("VisibleClusters after load = %+v/%v, want only leaf 3", visible, err)
	}
	continued := splitTestCluster(t, restored, "rock", 3, 4, 5)
	if continued.Left != 4 || continued.Right != 5 {
		t.Fatalf("SplitCluster after load = %+v, want children 4 and 5", continued)
	}
}

func TestLoadCutRejectsBadPayloadAtomically(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	registerTestMesh(t, p, "rock")
	splitTestCluster(t, p, "rock", 1, 16, 24)
	if err := p.LoadCut([]byte("{")); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("LoadCut on a bad payload error = %v, want ErrBadLedger", err)
	}
	if clusters := p.ListClusters("rock"); len(clusters) != 3 {
		t.Fatalf("ListClusters() after a bad load = %+v, want three nodes", clusters)
	}
	if view, ok := p.MeshInfo("rock"); !ok || view.Generation != 2 {
		t.Fatalf("MeshInfo after a bad load = %+v/%v, want the original mesh", view, ok)
	}
}

func TestConcurrentDifferentMeshesKeepIndependentCuts(t *testing.T) {
	p := impl.NewClusterCutPlanner(testCutLimits())
	ids := []string{"rock", "tree", "wall", "rope"}
	var wg sync.WaitGroup
	errs := make(chan error, len(ids))
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := p.RegisterMesh(id); err != nil {
				errs <- err
				return
			}
			if _, err := p.SplitCluster(id, 1, 16, 24); err != nil {
				errs <- err
				return
			}
			if _, err := p.SetErrorBudget(id, 32); err != nil {
				errs <- err
				return
			}
			if _, err := p.SelectCut(id); err != nil {
				errs <- err
				return
			}
			if _, err := p.CullCluster(id, 2, 150); err != nil {
				errs <- err
				return
			}
		}(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent cut selection: %v", err)
	}
	list := p.ListMeshes()
	if len(list) != len(ids) {
		t.Fatalf("ListMeshes() = %+v, want %d meshes", list, len(ids))
	}
	for _, view := range list {
		if view.Cut != 2 || view.Culled != 1 {
			t.Fatalf("mesh %q = %+v, want two cut clusters with one culled", view.MeshID, view)
		}
		cut, ok := p.CutInfo(view.MeshID)
		if !ok || cut.Visible != 1 {
			t.Fatalf("CutInfo(%q) = %+v/%v, want one visible cluster", view.MeshID, cut, ok)
		}
	}
	if stats := p.Stats(); stats.Selections != int64(len(ids)) || stats.Culls != int64(len(ids)) {
		t.Fatalf("Stats() = %+v, want %d selections and culls", stats, len(ids))
	}
}

func setMeshRadius(t *testing.T, p *impl.ClusterCutPlanner, meshID string, radius int) impl.MeshView {
	t.Helper()
	view, err := p.SetCullRadius(meshID, radius)
	if err != nil {
		t.Fatalf("SetCullRadius(%q,%d): %v", meshID, radius, err)
	}
	return view
}

package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented is retained for compatibility with the initial scaffold.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the cluster cut planner.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrMeshExists        = errors.New("mesh already registered")
	ErrMeshMissing       = errors.New("mesh not registered")
	ErrMeshCap           = errors.New("mesh capacity exhausted")
	ErrClusterMissing    = errors.New("cluster not found")
	ErrClusterNotLeaf    = errors.New("cluster is not a leaf")
	ErrChildrenNotLeaves = errors.New("cluster children are not leaves")
	ErrClusterCap        = errors.New("cluster capacity exhausted")
	ErrErrorOutOfBand    = errors.New("error threshold outside the allowed band")
	ErrCutCap            = errors.New("cut cluster capacity exhausted")
	ErrCutBudget         = errors.New("cut budget exhausted")
	ErrCutMissing        = errors.New("no cut has been selected")
	ErrStaleCut          = errors.New("cut revision is stale")
	ErrBadLedger         = errors.New("malformed cut ledger")
)

// CutLimits bounds one cluster cut planner.
type CutLimits struct {
	MaxMeshes          int
	MaxClustersPerMesh int
	MaxCutClusters     int
	MaxErrorMilli      int
	CutBudget          int64
	MaxProbePerCut     int
}

// MeshView is the externally visible state of one registered mesh.
type MeshView struct {
	MeshID      string
	Generation  uint64
	Clusters    int
	Cut         int
	Culled      int
	ErrorBudget int
	CullRadius  int
}

// ClusterView is one node of the meshlet cluster hierarchy.
type ClusterView struct {
	MeshID   string
	Cluster  uint64
	Parent   uint64
	Children int
	Error    int
	Leaf     bool
	Visible  bool
	Culled   bool
}

// SplitView reports the two leaves produced by one split.
type SplitView struct {
	MeshID     string
	Parent     uint64
	Left       uint64
	Right      uint64
	Generation uint64
}

// CutView is the visible cluster cut published for one mesh.
type CutView struct {
	MeshID     string
	Generation uint64
	Revision   uint64
	Clusters   []ClusterView
	Tested     int
	Visible    int
	Culled     int
}

// CutStats counts the activity of one cluster cut planner.
type CutStats struct {
	Meshes      int
	Registers   int
	Retires     int
	Splits      int64
	Collapses   int64
	Selections  int64
	Culls       int64
	Resets      int64
	Rejected    int64
	Probes      int64
	BudgetSpent int64
}

// clusterEntry keeps one hierarchy node and its direct child edges.
type clusterEntry struct {
	view     ClusterView
	children []uint64
}

// meshEntry keeps the hierarchy and the published cut of one mesh.
type meshEntry struct {
	view        MeshView
	clusters    map[uint64]*clusterEntry
	cut         *CutView
	revision    uint64
	nextCluster uint64
}

// ClusterCutPlanner keeps a meshlet cluster hierarchy per mesh and publishes a
// visible cut under an error threshold and a cull radius.
type ClusterCutPlanner struct {
	limits CutLimits

	mu      sync.Mutex
	meshes  map[string]*meshEntry
	spent   int64
	lastCut int64
	stats   CutStats
	seq     uint64
}

// NewClusterCutPlanner builds an empty planner with the given bounds.
func NewClusterCutPlanner(cfg CutLimits) *ClusterCutPlanner {
	return &ClusterCutPlanner{
		limits: cfg,
		meshes: make(map[string]*meshEntry),
	}
}

func validCutLimits(cfg CutLimits) bool {
	return cfg.MaxMeshes > 0 &&
		cfg.MaxClustersPerMesh > 0 &&
		cfg.MaxCutClusters > 0 &&
		cfg.MaxErrorMilli > 0 &&
		cfg.CutBudget > 0 &&
		cfg.MaxProbePerCut > 0
}

func (p *ClusterCutPlanner) rejectLocked(err error) error {
	p.stats.Rejected++
	return err
}

func cloneCutView(cut *CutView) CutView {
	result := *cut
	result.Clusters = append([]ClusterView(nil), cut.Clusters...)
	return result
}

// invalidateCutLocked drops the published cut. The per-mesh revision high-water
// mark is retained so a later publication never reuses a revision number.
func (p *ClusterCutPlanner) invalidateCutLocked(mesh *meshEntry) {
	if mesh.cut != nil {
		for _, cluster := range mesh.cut.Clusters {
			if entry := mesh.clusters[cluster.Cluster]; entry != nil {
				entry.view.Visible = false
				entry.view.Culled = false
			}
		}
	}
	mesh.cut = nil
	mesh.view.Cut = 0
	mesh.view.Culled = 0
}

// ApplyLimits replaces the bounds and resets the cut budget.
func (p *ClusterCutPlanner) ApplyLimits(cfg CutLimits) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !validCutLimits(cfg) {
		return p.rejectLocked(ErrInvalidArgument)
	}
	p.limits = cfg
	p.spent = 0
	p.stats.BudgetSpent = 0
	return nil
}

// Limits returns the bounds the planner was built with.
func (p *ClusterCutPlanner) Limits() CutLimits {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.limits
}

// RegisterMesh records one mesh with a single root cluster.
func (p *ClusterCutPlanner) RegisterMesh(id string) (MeshView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if id == "" {
		return MeshView{}, p.rejectLocked(ErrInvalidArgument)
	}
	if _, exists := p.meshes[id]; exists {
		return MeshView{}, p.rejectLocked(ErrMeshExists)
	}
	if len(p.meshes) >= p.limits.MaxMeshes {
		return MeshView{}, p.rejectLocked(ErrMeshCap)
	}

	mesh := &meshEntry{
		view: MeshView{
			MeshID:     id,
			Generation: 1,
			Clusters:   1,
		},
		clusters: map[uint64]*clusterEntry{
			1: {
				view: ClusterView{
					MeshID:  id,
					Cluster: 1,
					Leaf:    true,
				},
			},
		},
		nextCluster: 2,
	}
	p.meshes[id] = mesh
	p.stats.Registers++
	p.stats.Meshes = len(p.meshes)
	return mesh.view, nil
}

// RetireMesh removes one mesh and its hierarchy and cut.
func (p *ClusterCutPlanner) RetireMesh(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.meshes[id]; !exists {
		return p.rejectLocked(ErrMeshMissing)
	}
	delete(p.meshes, id)
	p.stats.Retires++
	p.stats.Meshes = len(p.meshes)
	return nil
}

// MeshInfo reports the public view of one mesh.
func (p *ClusterCutPlanner) MeshInfo(id string) (MeshView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	mesh, ok := p.meshes[id]
	if !ok {
		return MeshView{}, false
	}
	return mesh.view, true
}

// ListMeshes reports every registered mesh ordered by identifier.
func (p *ClusterCutPlanner) ListMeshes() []MeshView {
	p.mu.Lock()
	defer p.mu.Unlock()

	ids := make([]string, 0, len(p.meshes))
	for id := range p.meshes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]MeshView, 0, len(ids))
	for _, id := range ids {
		views = append(views, p.meshes[id].view)
	}
	return views
}

// SplitCluster replaces one leaf cluster with two leaf children.
func (p *ClusterCutPlanner) SplitCluster(meshID string, parent uint64, errorLeft, errorRight int) (SplitView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	mesh, ok := p.meshes[meshID]
	if !ok {
		return SplitView{}, p.rejectLocked(ErrMeshMissing)
	}
	parentEntry, ok := mesh.clusters[parent]
	if !ok {
		return SplitView{}, p.rejectLocked(ErrClusterMissing)
	}
	if !parentEntry.view.Leaf {
		return SplitView{}, p.rejectLocked(ErrClusterNotLeaf)
	}
	if len(mesh.clusters)+2 > p.limits.MaxClustersPerMesh {
		return SplitView{}, p.rejectLocked(ErrClusterCap)
	}

	p.invalidateCutLocked(mesh)

	leftID := mesh.nextCluster
	rightID := mesh.nextCluster + 1
	mesh.nextCluster += 2

	left := &clusterEntry{view: ClusterView{
		MeshID:   meshID,
		Cluster:  leftID,
		Parent:   parent,
		Children: 0,
		Error:    errorLeft,
		Leaf:     true,
	}}
	right := &clusterEntry{view: ClusterView{
		MeshID:   meshID,
		Cluster:  rightID,
		Parent:   parent,
		Children: 0,
		Error:    errorRight,
		Leaf:     true,
	}}
	mesh.clusters[leftID] = left
	mesh.clusters[rightID] = right

	parentEntry.view.Leaf = false
	parentEntry.view.Children = 2
	parentEntry.view.Visible = false
	parentEntry.view.Culled = false
	parentEntry.children = []uint64{leftID, rightID}

	mesh.view.Clusters = len(mesh.clusters)
	mesh.view.Generation++
	p.stats.Splits++

	return SplitView{
		MeshID:     meshID,
		Parent:     parent,
		Left:       leftID,
		Right:      rightID,
		Generation: mesh.view.Generation,
	}, nil
}

// CollapseCluster folds the two leaf children of one cluster back into it.
func (p *ClusterCutPlanner) CollapseCluster(meshID string, parent uint64) (ClusterView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	mesh, ok := p.meshes[meshID]
	if !ok {
		return ClusterView{}, p.rejectLocked(ErrMeshMissing)
	}
	parentEntry, ok := mesh.clusters[parent]
	if !ok {
		return ClusterView{}, p.rejectLocked(ErrClusterMissing)
	}
	if parentEntry.view.Leaf || len(parentEntry.children) != 2 {
		return ClusterView{}, p.rejectLocked(ErrChildrenNotLeaves)
	}
	for _, childID := range parentEntry.children {
		child, exists := mesh.clusters[childID]
		if !exists || !child.view.Leaf {
			return ClusterView{}, p.rejectLocked(ErrChildrenNotLeaves)
		}
	}

	p.invalidateCutLocked(mesh)
	for _, childID := range parentEntry.children {
		delete(mesh.clusters, childID)
	}
	parentEntry.children = nil
	parentEntry.view.Leaf = true
	parentEntry.view.Children = 0
	parentEntry.view.Visible = false
	parentEntry.view.Culled = false

	mesh.view.Clusters = len(mesh.clusters)
	mesh.view.Generation++
	p.stats.Collapses++
	return parentEntry.view, nil
}

// SetErrorBudget sets the screen-space error threshold of one mesh.
func (p *ClusterCutPlanner) SetErrorBudget(meshID string, budget int) (MeshView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	mesh, ok := p.meshes[meshID]
	if !ok {
		return MeshView{}, p.rejectLocked(ErrMeshMissing)
	}
	if budget < 0 || budget > p.limits.MaxErrorMilli {
		return MeshView{}, p.rejectLocked(ErrErrorOutOfBand)
	}

	mesh.view.ErrorBudget = budget
	mesh.view.Generation++
	p.invalidateCutLocked(mesh)
	return mesh.view, nil
}

// ErrorBudgetOf reports the error threshold of one mesh.
func (p *ClusterCutPlanner) ErrorBudgetOf(meshID string) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	mesh, ok := p.meshes[meshID]
	if !ok {
		return 0, false
	}
	return mesh.view.ErrorBudget, true
}

// SetCullRadius sets the cull radius of one mesh.
func (p *ClusterCutPlanner) SetCullRadius(meshID string, radius int) (MeshView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	mesh, ok := p.meshes[meshID]
	if !ok {
		return MeshView{}, p.rejectLocked(ErrMeshMissing)
	}
	if radius < 0 {
		return MeshView{}, p.rejectLocked(ErrInvalidArgument)
	}

	mesh.view.CullRadius = radius
	mesh.view.Generation++
	p.invalidateCutLocked(mesh)
	return mesh.view, nil
}

// CullRadiusOf reports the cull radius of one mesh.
func (p *ClusterCutPlanner) CullRadiusOf(meshID string) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	mesh, ok := p.meshes[meshID]
	if !ok {
		return 0, false
	}
	return mesh.view.CullRadius, true
}

// collectCutFrontierLocked walks only the bounded cut frontier. The mesh root
// is the container created at registration; after its first split its direct
// children form the first renderable frontier. Deeper internal nodes follow
// the error-threshold rule from the ledger specification.
func (p *ClusterCutPlanner) collectCutFrontierLocked(mesh *meshEntry, budget int) ([]*clusterEntry, int, error) {
	stack := make([]uint64, 0, 16)
	stack = append(stack, 1)
	selected := make([]*clusterEntry, 0, 8)
	tested := 0

	for len(stack) > 0 {
		if tested >= p.limits.MaxProbePerCut {
			return nil, tested, ErrCutBudget
		}
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		tested++

		entry := mesh.clusters[id]
		if entry == nil {
			return nil, tested, ErrBadLedger
		}

		expand := !entry.view.Leaf
		if expand && id != 1 && entry.view.Error <= budget {
			expand = false
		}
		if !expand || len(entry.children) == 0 {
			selected = append(selected, entry)
			continue
		}
		for i := len(entry.children) - 1; i >= 0; i-- {
			stack = append(stack, entry.children[i])
		}
	}

	sort.Slice(selected, func(i, j int) bool {
		return selected[i].view.Cluster < selected[j].view.Cluster
	})
	return selected, tested, nil
}

// SelectCut publishes the visible cluster cut of one mesh.
func (p *ClusterCutPlanner) SelectCut(meshID string) (CutView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	mesh, ok := p.meshes[meshID]
	if !ok {
		return CutView{}, p.rejectLocked(ErrMeshMissing)
	}
	if p.spent >= p.limits.CutBudget {
		return CutView{}, p.rejectLocked(ErrCutBudget)
	}

	selected, tested, err := p.collectCutFrontierLocked(mesh, mesh.view.ErrorBudget)
	if err != nil {
		return CutView{}, p.rejectLocked(err)
	}
	if len(selected) > p.limits.MaxCutClusters {
		return CutView{}, p.rejectLocked(ErrCutCap)
	}
	if p.spent+int64(tested) > p.limits.CutBudget {
		return CutView{}, p.rejectLocked(ErrCutBudget)
	}

	if mesh.cut != nil {
		for _, cluster := range mesh.cut.Clusters {
			if entry := mesh.clusters[cluster.Cluster]; entry != nil {
				entry.view.Visible = false
				entry.view.Culled = false
			}
		}
	}

	clusters := make([]ClusterView, 0, len(selected))
	for _, entry := range selected {
		view := entry.view
		view.MeshID = meshID
		view.Visible = true
		view.Culled = false
		clusters = append(clusters, view)
		entry.view.Visible = true
		entry.view.Culled = false
	}

	mesh.revision++
	cut := CutView{
		MeshID:     meshID,
		Generation: mesh.view.Generation,
		Revision:   mesh.revision,
		Clusters:   clusters,
		Tested:     tested,
		Visible:    len(clusters),
	}
	mesh.cut = &cut
	mesh.view.Cut = len(clusters)
	mesh.view.Culled = 0

	p.stats.Selections++
	p.stats.Probes += int64(tested)
	p.spent += int64(tested)
	p.stats.BudgetSpent = p.spent
	return cloneCutView(&cut), nil
}

// CullCluster marks one cut cluster culled when it lies beyond the cull radius.
func (p *ClusterCutPlanner) CullCluster(meshID string, cluster uint64, distance int) (ClusterView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	mesh, ok := p.meshes[meshID]
	if !ok {
		return ClusterView{}, p.rejectLocked(ErrMeshMissing)
	}
	if mesh.cut == nil {
		return ClusterView{}, p.rejectLocked(ErrCutMissing)
	}

	cutIndex := -1
	for i := range mesh.cut.Clusters {
		if mesh.cut.Clusters[i].Cluster == cluster {
			cutIndex = i
			break
		}
	}
	if cutIndex < 0 {
		return ClusterView{}, p.rejectLocked(ErrClusterMissing)
	}

	cutCluster := &mesh.cut.Clusters[cutIndex]
	entry := mesh.clusters[cluster]
	culled := distance > mesh.view.CullRadius

	if cutCluster.Culled != culled {
		if culled {
			mesh.view.Culled++
			mesh.cut.Culled++
		} else {
			mesh.view.Culled--
			mesh.cut.Culled--
		}
	}
	cutCluster.Culled = culled
	cutCluster.Visible = !culled
	if entry != nil {
		entry.view.Culled = culled
		entry.view.Visible = !culled
	}
	mesh.cut.Visible = len(mesh.cut.Clusters) - mesh.cut.Culled

	p.stats.Culls++
	if entry != nil {
		return entry.view, nil
	}
	return *cutCluster, nil
}

// ClusterInfo reports one hierarchy node.
func (p *ClusterCutPlanner) ClusterInfo(meshID string, cluster uint64) (ClusterView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	mesh, ok := p.meshes[meshID]
	if !ok {
		return ClusterView{}, false
	}
	entry, ok := mesh.clusters[cluster]
	if !ok {
		return ClusterView{}, false
	}
	return entry.view, true
}

// ListClusters reports every hierarchy node of one mesh ordered by cluster id.
func (p *ClusterCutPlanner) ListClusters(meshID string) []ClusterView {
	p.mu.Lock()
	defer p.mu.Unlock()

	mesh, ok := p.meshes[meshID]
	if !ok {
		return nil
	}
	ids := make([]uint64, 0, len(mesh.clusters))
	for id := range mesh.clusters {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	views := make([]ClusterView, 0, len(ids))
	for _, id := range ids {
		views = append(views, mesh.clusters[id].view)
	}
	return views
}

// VisibleClusters reports the visible clusters of the published cut.
func (p *ClusterCutPlanner) VisibleClusters(meshID string) ([]ClusterView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	mesh, ok := p.meshes[meshID]
	if !ok {
		return nil, p.rejectLocked(ErrMeshMissing)
	}
	if mesh.cut == nil {
		return nil, p.rejectLocked(ErrCutMissing)
	}

	visible := make([]ClusterView, 0, len(mesh.cut.Clusters))
	for _, cluster := range mesh.cut.Clusters {
		if cluster.Visible && !cluster.Culled {
			visible = append(visible, cluster)
		}
	}
	return visible, nil
}

// ResetVisibility restores the published cut to all visible and not culled.
func (p *ClusterCutPlanner) ResetVisibility(meshID string) (MeshView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	mesh, ok := p.meshes[meshID]
	if !ok {
		return MeshView{}, p.rejectLocked(ErrMeshMissing)
	}
	if mesh.cut == nil {
		return MeshView{}, p.rejectLocked(ErrCutMissing)
	}

	for i := range mesh.cut.Clusters {
		cluster := &mesh.cut.Clusters[i]
		cluster.Visible = true
		cluster.Culled = false
		if entry := mesh.clusters[cluster.Cluster]; entry != nil {
			entry.view.Visible = true
			entry.view.Culled = false
		}
	}
	mesh.cut.Culled = 0
	mesh.cut.Visible = len(mesh.cut.Clusters)
	mesh.view.Culled = 0
	mesh.revision++
	mesh.cut.Revision = mesh.revision

	p.stats.Resets++
	return mesh.view, nil
}

// CutInfo reports the published cut of one mesh.
func (p *ClusterCutPlanner) CutInfo(meshID string) (CutView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	mesh, ok := p.meshes[meshID]
	if !ok || mesh.cut == nil {
		return CutView{}, false
	}
	return cloneCutView(mesh.cut), true
}

// Stats reports the counters of the planner.
func (p *ClusterCutPlanner) Stats() CutStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

// RecordLoadRejection is internal accounting for a ledger that failed whole
// validation before replacing the live planner.
func (p *ClusterCutPlanner) recordLoadRejection() {
	p.mu.Lock()
	p.stats.Rejected++
	p.mu.Unlock()
}

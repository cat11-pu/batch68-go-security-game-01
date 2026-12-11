package task

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
)

const (
	cutLedgerFormat  = "gsb/batch69-go-game-meshlet-cluster-cull/ledger"
	cutLedgerVersion = 1
)

type cutLedgerDocument struct {
	Format  string          `json:"format"`
	Version int             `json:"version"`
	Limits  CutLimits       `json:"limits"`
	Seq     uint64          `json:"seq"`
	Spent   int64           `json:"spent"`
	Stats   CutStats        `json:"stats"`
	Meshes  []cutMeshLedger `json:"meshes"`
}

type cutMeshLedger struct {
	View        MeshView      `json:"view"`
	NextCluster uint64        `json:"next_cluster"`
	Revision    uint64        `json:"revision"`
	Clusters    []ClusterView `json:"clusters"`
	Cut         *CutView      `json:"cut,omitempty"`
}

func badCutLedger(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadLedger, fmt.Sprintf(format, args...))
}

// ExportCut exports the hierarchies, cuts, thresholds and counters.
func (p *ClusterCutPlanner) ExportCut() ([]byte, error) {
	p.mu.Lock()

	document := cutLedgerDocument{
		Format:  cutLedgerFormat,
		Version: cutLedgerVersion,
		Limits:  p.limits,
		Seq:     p.seq,
		Spent:   p.spent,
		Stats:   p.stats,
		Meshes:  make([]cutMeshLedger, 0, len(p.meshes)),
	}

	ids := make([]string, 0, len(p.meshes))
	for id := range p.meshes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		mesh := p.meshes[id]
		ledgerMesh := cutMeshLedger{
			View:        mesh.view,
			NextCluster: mesh.nextCluster,
			Revision:    mesh.revision,
			Clusters:    make([]ClusterView, 0, len(mesh.clusters)),
		}

		clusterIDs := make([]uint64, 0, len(mesh.clusters))
		for clusterID := range mesh.clusters {
			clusterIDs = append(clusterIDs, clusterID)
		}
		sort.Slice(clusterIDs, func(i, j int) bool { return clusterIDs[i] < clusterIDs[j] })
		for _, clusterID := range clusterIDs {
			ledgerMesh.Clusters = append(ledgerMesh.Clusters, mesh.clusters[clusterID].view)
		}
		if mesh.cut != nil {
			cutCopy := cloneCutView(mesh.cut)
			ledgerMesh.Cut = &cutCopy
		}
		document.Meshes = append(document.Meshes, ledgerMesh)
	}
	p.mu.Unlock()

	data, err := json.Marshal(document)
	if err != nil {
		return nil, badCutLedger("marshal ledger: %v", err)
	}
	return data, nil
}

// LoadCut replaces the whole planner state with a ledger. The complete ledger
// is decoded and validated before the live planner is touched.
func (p *ClusterCutPlanner) LoadCut(data []byte) error {
	loaded, err := decodeCutLedger(data)
	if err != nil {
		p.recordLoadRejection()
		return err
	}

	p.mu.Lock()
	p.limits = loaded.limits
	p.meshes = loaded.meshes
	p.spent = loaded.spent
	p.lastCut = loaded.lastCut
	p.stats = loaded.stats
	p.seq = loaded.seq
	p.mu.Unlock()
	return nil
}

func decodeCutLedger(data []byte) (*ClusterCutPlanner, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, badCutLedger("empty ledger")
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var document cutLedgerDocument
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadLedger, err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, badCutLedger("trailing data after ledger")
	}

	if document.Format != cutLedgerFormat || document.Version != cutLedgerVersion {
		return nil, badCutLedger("unsupported ledger format or version")
	}
	if !validCutLimits(document.Limits) {
		return nil, badCutLedger("invalid limits")
	}
	if document.Spent < 0 || document.Stats.BudgetSpent < 0 || document.Stats.BudgetSpent != document.Spent {
		return nil, badCutLedger("inconsistent cut budget accounting")
	}
	stats := document.Stats
	if stats.Meshes < 0 || stats.Registers < 0 || stats.Retires < 0 || stats.Splits < 0 ||
		stats.Collapses < 0 || stats.Selections < 0 || stats.Culls < 0 || stats.Resets < 0 ||
		stats.Rejected < 0 || stats.Probes < 0 || stats.BudgetSpent < 0 ||
		stats.Meshes != len(document.Meshes) {
		return nil, badCutLedger("invalid counters")
	}
	if len(document.Meshes) > document.Limits.MaxMeshes {
		return nil, badCutLedger("mesh count exceeds limits")
	}

	loaded := NewClusterCutPlanner(document.Limits)
	loaded.spent = document.Spent
	loaded.seq = document.Seq
	loaded.stats = document.Stats
	seenMeshes := make(map[string]struct{}, len(document.Meshes))

	for meshIndex := range document.Meshes {
		ledgerMesh := &document.Meshes[meshIndex]
		view := ledgerMesh.View
		if view.MeshID == "" {
			return nil, badCutLedger("empty mesh id")
		}
		if _, exists := seenMeshes[view.MeshID]; exists {
			return nil, badCutLedger("duplicate mesh %q", view.MeshID)
		}
		seenMeshes[view.MeshID] = struct{}{}
		if view.Generation == 0 || view.Clusters != len(ledgerMesh.Clusters) {
			return nil, badCutLedger("mesh %q has inconsistent cluster count", view.MeshID)
		}
		if view.ErrorBudget < 0 || view.ErrorBudget > document.Limits.MaxErrorMilli {
			return nil, badCutLedger("mesh %q has an invalid error budget", view.MeshID)
		}
		if view.CullRadius < 0 {
			return nil, badCutLedger("mesh %q has a negative cull radius", view.MeshID)
		}
		if len(ledgerMesh.Clusters) > document.Limits.MaxClustersPerMesh {
			return nil, badCutLedger("mesh %q exceeds cluster capacity", view.MeshID)
		}

		mesh := &meshEntry{
			view:        view,
			clusters:    make(map[uint64]*clusterEntry, len(ledgerMesh.Clusters)),
			revision:    ledgerMesh.Revision,
			nextCluster: ledgerMesh.NextCluster,
		}
		loaded.meshes[view.MeshID] = mesh

		clusterIDs := make(map[uint64]struct{}, len(ledgerMesh.Clusters))
		var maxClusterID uint64
		for _, clusterView := range ledgerMesh.Clusters {
			if clusterView.MeshID != view.MeshID || clusterView.Cluster == 0 {
				return nil, badCutLedger("mesh %q has an invalid cluster view", view.MeshID)
			}
			if _, duplicate := clusterIDs[clusterView.Cluster]; duplicate {
				return nil, badCutLedger("mesh %q has duplicate cluster %d", view.MeshID, clusterView.Cluster)
			}
			clusterIDs[clusterView.Cluster] = struct{}{}
			if clusterView.Cluster > maxClusterID {
				maxClusterID = clusterView.Cluster
			}
			if clusterView.Parent == clusterView.Cluster {
				return nil, badCutLedger("cluster %d references itself", clusterView.Cluster)
			}
			mesh.clusters[clusterView.Cluster] = &clusterEntry{view: clusterView}
		}

		root, rootExists := mesh.clusters[1]
		if !rootExists || root.view.Parent != 0 {
			return nil, badCutLedger("mesh %q is missing its root cluster", view.MeshID)
		}
		if ledgerMesh.NextCluster < 2 || ledgerMesh.NextCluster <= maxClusterID {
			return nil, badCutLedger("mesh %q has an invalid next cluster id", view.MeshID)
		}

		for _, clusterView := range ledgerMesh.Clusters {
			if clusterView.Cluster == 1 {
				continue
			}
			parent, exists := mesh.clusters[clusterView.Parent]
			if !exists {
				return nil, badCutLedger("cluster %d references missing parent", clusterView.Cluster)
			}
			parent.children = append(parent.children, clusterView.Cluster)
		}

		for clusterID, entry := range mesh.clusters {
			sort.Slice(entry.children, func(i, j int) bool {
				return entry.children[i] < entry.children[j]
			})
			if entry.view.Children != len(entry.children) {
				return nil, badCutLedger("cluster %d has inconsistent child count", clusterID)
			}
			if entry.view.Leaf != (len(entry.children) == 0) {
				return nil, badCutLedger("cluster %d has inconsistent leaf state", clusterID)
			}
			if len(entry.children) != 0 && len(entry.children) != 2 {
				return nil, badCutLedger("cluster %d does not have two children", clusterID)
			}
			for _, childID := range entry.children {
				child := mesh.clusters[childID]
				if child == nil || child.view.Parent != clusterID {
					return nil, badCutLedger("cluster %d has a broken child edge", clusterID)
				}
			}
		}

		reachable := make(map[uint64]struct{}, len(mesh.clusters))
		walkStack := []uint64{1}
		for len(walkStack) > 0 {
			clusterID := walkStack[len(walkStack)-1]
			walkStack = walkStack[:len(walkStack)-1]
			if _, seen := reachable[clusterID]; seen {
				return nil, badCutLedger("mesh %q has a cycle in its cluster tree", view.MeshID)
			}
			reachable[clusterID] = struct{}{}
			walkStack = append(walkStack, mesh.clusters[clusterID].children...)
		}
		for clusterID := range mesh.clusters {
			if _, reachableFromRoot := reachable[clusterID]; !reachableFromRoot {
				return nil, badCutLedger("mesh %q has a cluster disconnected from root %d", view.MeshID, clusterID)
			}
		}

		if ledgerMesh.Cut != nil {
			cut := ledgerMesh.Cut
			for _, entry := range mesh.clusters {
				entry.view.Visible = false
				entry.view.Culled = false
			}
			if cut.MeshID != view.MeshID || cut.Generation != view.Generation ||
				cut.Revision != ledgerMesh.Revision || cut.Revision == 0 {
				return nil, badCutLedger("mesh %q has an inconsistent cut revision", view.MeshID)
			}
			if len(cut.Clusters) == 0 || len(cut.Clusters) > document.Limits.MaxCutClusters {
				return nil, badCutLedger("mesh %q has an invalid cut size", view.MeshID)
			}
			if cut.Tested < len(cut.Clusters) || cut.Tested > document.Limits.MaxProbePerCut {
				return nil, badCutLedger("mesh %q has an invalid probe count", view.MeshID)
			}

			var previousID uint64
			visibleCount := 0
			culledCount := 0
			for _, clusterView := range cut.Clusters {
				if clusterView.Cluster <= previousID {
					return nil, badCutLedger("mesh %q cut clusters are not unique and ordered", view.MeshID)
				}
				previousID = clusterView.Cluster
				entry, exists := mesh.clusters[clusterView.Cluster]
				if !exists || clusterView.MeshID != view.MeshID {
					return nil, badCutLedger("cut references unknown cluster %d", clusterView.Cluster)
				}
				hierarchyView := entry.view
				if clusterView.Parent != hierarchyView.Parent ||
					clusterView.Children != hierarchyView.Children ||
					clusterView.Error != hierarchyView.Error ||
					clusterView.Leaf != hierarchyView.Leaf {
					return nil, badCutLedger("cut cluster %d does not match hierarchy", clusterView.Cluster)
				}
				if clusterView.Culled {
					culledCount++
					if clusterView.Visible {
						return nil, badCutLedger("culled cluster %d is also visible", clusterView.Cluster)
					}
				} else {
					visibleCount++
					if !clusterView.Visible {
						return nil, badCutLedger("unculled cluster %d is not visible", clusterView.Cluster)
					}
				}
				entry.view.Visible = clusterView.Visible
				entry.view.Culled = clusterView.Culled
			}
			if cut.Visible != visibleCount || cut.Culled != culledCount ||
				view.Cut != len(cut.Clusters) || view.Culled != culledCount {
				return nil, badCutLedger("mesh %q cut counts do not reconcile", view.MeshID)
			}

			frontier, tested, err := loaded.collectCutFrontierLocked(mesh, view.ErrorBudget)
			if err != nil || tested != cut.Tested || len(frontier) != len(cut.Clusters) {
				return nil, badCutLedger("mesh %q cut does not match its hierarchy and threshold", view.MeshID)
			}
			for i, entry := range frontier {
				if entry.view.Cluster != cut.Clusters[i].Cluster {
					return nil, badCutLedger("mesh %q cut cluster order does not match selection", view.MeshID)
				}
			}
			mesh.cut = cut
		} else if view.Cut != 0 || view.Culled != 0 {
			return nil, badCutLedger("mesh %q has cut counters without a cut", view.MeshID)
		}
	}

	return loaded, nil
}

package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"sort"
)

const duckSealMagic = "GSB-DUCK-GRAPH-SEAL-V1\n"

type duckSealDocument struct {
	Version      int            `json:"version"`
	Limits       DuckLimits     `json:"limits"`
	Epoch        uint64         `json:"epoch"`
	Block        int            `json:"block"`
	Stats        DuckStats      `json:"stats"`
	SourceBlocks map[string]int `json:"source_blocks,omitempty"`
	Targets      []TargetView   `json:"targets"`
	Lanes        []LaneView     `json:"lanes"`
	Active       []string       `json:"active"`
}

// SealGraph serializes the targets, lanes, phases, hold remainders, graph
// epoch, trigger ledger and counters as an opaque byte string.
func (g *DuckGraph) SealGraph() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	targetIDs := make([]string, 0, len(g.targets))
	for bus := range g.targets {
		targetIDs = append(targetIDs, bus)
	}
	sort.Strings(targetIDs)

	targets := make([]TargetView, 0, len(targetIDs))
	for _, bus := range targetIDs {
		row := g.targets[bus]
		syncTargetViewLocked(g, row, -1)
		targets = append(targets, row.view)
	}

	laneIDs := make([]string, 0, len(g.lanes))
	for laneID := range g.lanes {
		laneIDs = append(laneIDs, laneID)
	}
	sort.Strings(laneIDs)

	lanes := make([]LaneView, 0, len(laneIDs))
	for _, laneID := range laneIDs {
		lanes = append(lanes, g.lanes[laneID].view)
	}

	active := make([]string, 0, len(g.active))
	for laneID := range g.active {
		active = append(active, laneID)
	}
	sort.Strings(active)

	sourceBlocks := make(map[string]int, len(g.sourceBlocks))
	for source, block := range g.sourceBlocks {
		sourceBlocks[source] = block
	}

	document := duckSealDocument{
		Version:      1,
		Limits:       g.limits,
		Epoch:        g.epoch,
		Block:        g.block,
		Stats:        g.statsSnapshotLocked(),
		SourceBlocks: sourceBlocks,
		Targets:      targets,
		Lanes:        lanes,
		Active:       active,
	}

	raw, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)

	payload := make([]byte, 0, len(duckSealMagic)+len(raw)+1+hex.EncodedLen(len(sum)))
	payload = append(payload, duckSealMagic...)
	payload = append(payload, raw...)
	payload = append(payload, '\n')
	payload = append(payload, hex.EncodeToString(sum[:])...)
	return payload, nil
}

// OpenGraph replaces the whole graph with a sealed payload after validating it.
// A malformed payload leaves the graph untouched.
func (g *DuckGraph) OpenGraph(data []byte) error {
	if len(data) <= len(duckSealMagic) || !bytes.HasPrefix(data, []byte(duckSealMagic)) {
		return ErrBadGraph
	}

	rest := data[len(duckSealMagic):]
	separator := bytes.LastIndexByte(rest, '\n')
	if separator <= 0 || separator+1 != len(rest)-hex.EncodedLen(sha256.Size) {
		return ErrBadGraph
	}
	raw := rest[:separator]
	checksumText := rest[separator+1:]
	checksum := make([]byte, sha256.Size)
	if _, err := hex.Decode(checksum, checksumText); err != nil {
		return ErrBadGraph
	}
	digest := sha256.Sum256(raw)
	if subtle.ConstantTimeCompare(checksum, digest[:]) != 1 {
		return ErrBadGraph
	}

	var document duckSealDocument
	if err := json.Unmarshal(raw, &document); err != nil {
		return ErrBadGraph
	}
	restored, err := decodeDuckSealDocument(&document)
	if err != nil {
		return ErrBadGraph
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.limits = restored.limits
	g.epoch = restored.epoch
	g.block = restored.block
	g.targets = restored.targets
	g.lanes = restored.lanes
	g.active = restored.active
	g.sourceBlocks = restored.sourceBlocks
	g.stats = restored.stats
	return nil
}

func decodeDuckSealDocument(document *duckSealDocument) (*DuckGraph, error) {
	if document.Version != 1 || !validDuckLimits(document.Limits) ||
		document.Epoch == 0 || document.Block < 0 {
		return nil, ErrBadGraph
	}
	if len(document.Targets) > document.Limits.MaxTargets || len(document.Lanes) > document.Limits.MaxLanes {
		return nil, ErrBadGraph
	}
	if !nonNegativeStats(document.Stats) {
		return nil, ErrBadGraph
	}

	targets := make(map[string]*targetRow, len(document.Targets))
	for _, view := range document.Targets {
		if blankIdentifier(view.BusID) || view.GraphEpoch != document.Epoch || view.UpdatedBlock < 0 {
			return nil, ErrBadGraph
		}
		if _, exists := targets[view.BusID]; exists {
			return nil, ErrBadGraph
		}
		targets[view.BusID] = &targetRow{view: view}
	}

	lanes := make(map[string]*laneState, len(document.Lanes))
	for _, view := range document.Lanes {
		if blankIdentifier(view.LaneID) || blankIdentifier(view.Source) || blankIdentifier(view.Target) {
			return nil, ErrBadGraph
		}
		if _, exists := lanes[view.LaneID]; exists {
			return nil, ErrBadGraph
		}
		if view.DepthDB <= 0 || view.DepthDB > document.Limits.MaxDepthDB ||
			view.HoldBlocks < 0 || view.HoldBlocks > document.Limits.MaxHoldBlocks ||
			view.ReleaseBlocks < 0 || view.ReleaseBlocks > document.Limits.MaxReleaseBlocks {
			return nil, ErrBadGraph
		}
		if _, ok := targets[view.Source]; !ok {
			return nil, ErrBadGraph
		}
		if _, ok := targets[view.Target]; !ok {
			return nil, ErrBadGraph
		}
		if err := validateSealedLanePhase(view); err != nil {
			return nil, err
		}
		lanes[view.LaneID] = &laneState{view: view, duck: laneDuckAt(view)}
	}

	active := make(map[string]struct{})
	for _, view := range document.Lanes {
		lane := lanes[view.LaneID]
		targetRow := targets[view.Target]
		sourceRow := targets[view.Source]
		targetRow.incoming = append(targetRow.incoming, view.LaneID)
		sourceRow.outgoing = append(sourceRow.outgoing, view.LaneID)
		if view.Armed {
			targetRow.armed++
		}
		if view.Phase == PhaseHeld || view.Phase == PhaseReleasing {
			active[view.LaneID] = struct{}{}
			targetRow.addContribution(lane.duck)
		}
	}

	if len(document.Active) != len(active) {
		return nil, ErrBadGraph
	}
	for _, laneID := range document.Active {
		if _, ok := active[laneID]; !ok {
			return nil, ErrBadGraph
		}
	}

	sourceBlocks := make(map[string]int, len(document.SourceBlocks))
	for source, block := range document.SourceBlocks {
		if _, ok := targets[source]; !ok || block < 0 {
			return nil, ErrBadGraph
		}
		sourceBlocks[source] = block
	}

	restored := &DuckGraph{
		limits:       document.Limits,
		epoch:        document.Epoch,
		block:        document.Block,
		targets:      targets,
		lanes:        lanes,
		active:       active,
		sourceBlocks: sourceBlocks,
		stats:        document.Stats,
	}
	for _, lane := range restored.lanes {
		if lane.view.Source == lane.view.Target ||
			restored.reachesBusLocked(lane.view.Target, lane.view.Source) {
			return nil, ErrBadGraph
		}
	}
	for _, row := range targets {
		syncTargetViewLocked(restored, row, -1)
	}
	return restored, nil
}

func validateSealedLanePhase(view LaneView) error {
	switch view.Phase {
	case PhaseIdle:
		if view.Remaining != 0 {
			return ErrBadGraph
		}
	case PhaseArmed:
		if !view.Armed || view.Remaining != 0 {
			return ErrBadGraph
		}
	case PhaseHeld:
		if !view.Armed || view.Remaining < 0 || view.Remaining > view.HoldBlocks {
			return ErrBadGraph
		}
	case PhaseReleasing:
		if !view.Armed || view.ReleaseBlocks <= 0 ||
			view.Remaining < 1 || view.Remaining > view.ReleaseBlocks {
			return ErrBadGraph
		}
	default:
		return ErrBadGraph
	}
	return nil
}

func nonNegativeStats(stats DuckStats) bool {
	return stats.Added >= 0 && stats.Removed >= 0 && stats.Arms >= 0 &&
		stats.Disarms >= 0 && stats.Triggers >= 0 && stats.Ticks >= 0 &&
		stats.Epochs >= 0 && stats.Rejected >= 0 && stats.Cleared >= 0 &&
		stats.Compares >= 0 && stats.Targets >= 0 && stats.Lanes >= 0 &&
		stats.Active >= 0 && stats.Ducking >= 0
}

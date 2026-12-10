package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

const (
	farmSnapshotMagic   = "FARM-HARVEST-WINDOW-V1"
	farmSnapshotVersion = 1
)

type farmSnapshotEnvelope struct {
	Magic   string          `json:"magic"`
	Version int             `json:"version"`
	SHA256  string          `json:"sha256"`
	Payload json.RawMessage `json:"payload"`
}

type farmSnapshotPlot struct {
	Plot      string    `json:"plot"`
	Region    string    `json:"region"`
	Crop      string    `json:"crop"`
	Stage     PlotStage `json:"stage"`
	PlantedAt int64     `json:"planted_at"`
	ReadyAt   int64     `json:"ready_at"`
	ExpiresAt int64     `json:"expires_at"`
	Yield     int32     `json:"yield"`
	Harvested int32     `json:"harvested"`
	Revision  uint64    `json:"revision"`
	TimerSeq  uint64    `json:"timer_seq"`
}

type farmSnapshotRegion struct {
	Spec     RegionSpec `json:"spec"`
	Order    []string   `json:"order"`
	Growing  int        `json:"growing"`
	Ready    int        `json:"ready"`
	Withered int        `json:"withered"`
	Revision uint64     `json:"revision"`
}

type farmSnapshotPayload struct {
	Version        int                  `json:"version"`
	Generation     uint64               `json:"generation"`
	Now            int64                `json:"now"`
	RegionOrder    []string             `json:"region_order"`
	CropOrder      []string             `json:"crop_order"`
	Regions        []farmSnapshotRegion `json:"regions"`
	Crops          []CropSpec           `json:"crops"`
	Plots          []farmSnapshotPlot   `json:"plots"`
	Stats          FarmStats            `json:"stats"`
	LastCompaction CompactionReport     `json:"last_compaction"`
	Segments       int                  `json:"segments"`
}

type restoredFarmState struct {
	generation  uint64
	now         int64
	regionOrder []string
	cropOrder   []string
	regions     map[string]*regionIndex
	crops       map[string]CropSpec
	plots       map[string]*plotRow
	stats       FarmStats
	lastFold    CompactionReport
	segments    int
	events      []farmEvent
}

func farmSnapshotError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrFarmSnapshot, fmt.Sprintf(format, args...))
}

// Snapshot exports the board as opaque bytes.
func (h *HarvestBoard) Snapshot() ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	payload := farmSnapshotPayload{
		Version:        farmSnapshotVersion,
		Generation:     h.generation,
		Now:            h.now,
		RegionOrder:    cloneStringList(h.regionOrder),
		CropOrder:      cloneStringList(h.cropOrder),
		Stats:          h.stats,
		LastCompaction: h.lastFold,
		Segments:       h.segments,
		Regions:        make([]farmSnapshotRegion, 0, len(h.regionOrder)),
		Crops:          make([]CropSpec, 0, len(h.cropOrder)),
		Plots:          make([]farmSnapshotPlot, 0, len(h.plots)),
	}

	for _, regionID := range h.regionOrder {
		index := h.regions[regionID]
		payload.Regions = append(payload.Regions, farmSnapshotRegion{
			Spec:     index.spec,
			Order:    cloneStringList(index.order),
			Growing:  index.growing,
			Ready:    index.ready,
			Withered: index.withered,
			Revision: index.revision,
		})
	}
	for _, cropID := range h.cropOrder {
		payload.Crops = append(payload.Crops, h.crops[cropID])
	}

	plotIDs := make([]string, 0, len(h.plots))
	for plotID := range h.plots {
		plotIDs = append(plotIDs, plotID)
	}
	sort.Strings(plotIDs)
	for _, plotID := range plotIDs {
		row := h.plots[plotID]
		payload.Plots = append(payload.Plots, farmSnapshotPlot{
			Plot:      row.plot,
			Region:    row.region,
			Crop:      row.crop,
			Stage:     row.stage,
			PlantedAt: row.plantedAt,
			ReadyAt:   row.readyAt,
			ExpiresAt: row.expiresAt,
			Yield:     row.yield,
			Harvested: row.harvested,
			Revision:  row.revision,
			TimerSeq:  row.timerSeq,
		})
	}

	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, farmSnapshotError("encode payload: %v", err)
	}
	checksum := sha256.Sum256(rawPayload)
	envelope := farmSnapshotEnvelope{
		Magic:   farmSnapshotMagic,
		Version: farmSnapshotVersion,
		SHA256:  hex.EncodeToString(checksum[:]),
		Payload: rawPayload,
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, farmSnapshotError("encode envelope: %v", err)
	}
	return data, nil
}

// Restore replaces the whole board with one exported earlier.
// The receiver's configured bounds are retained, matching the checkpoint contract.
func (h *HarvestBoard) Restore(data []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	state, err := decodeFarmSnapshot(data, h.cfg)
	if err != nil {
		h.stats.Rejected++
		return err
	}

	h.generation = state.generation
	h.now = state.now
	h.regionOrder = state.regionOrder
	h.cropOrder = state.cropOrder
	h.regions = state.regions
	h.crops = state.crops
	h.plots = state.plots
	h.events = state.events
	h.segments = state.segments
	h.lastFold = state.lastFold
	h.stats = state.stats
	h.stats.Restores++
	h.stats.Scanned = 0
	h.openHeap = nil
	h.expireHeap = nil
	h.rebuildTimersLocked()
	return nil
}

func decodeFarmSnapshot(data []byte, currentCfg FarmConfig) (*restoredFarmState, error) {
	if len(data) == 0 {
		return nil, farmSnapshotError("empty snapshot")
	}

	var envelope farmSnapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, farmSnapshotError("envelope: %v", err)
	}
	if envelope.Magic != farmSnapshotMagic || envelope.Version != farmSnapshotVersion {
		return nil, farmSnapshotError("unknown magic or version")
	}
	if len(envelope.Payload) == 0 {
		return nil, farmSnapshotError("missing payload")
	}
	checksum := sha256.Sum256(envelope.Payload)
	if envelope.SHA256 != hex.EncodeToString(checksum[:]) {
		return nil, farmSnapshotError("checksum mismatch")
	}

	var payload farmSnapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return nil, farmSnapshotError("payload: %v", err)
	}
	if payload.Version != farmSnapshotVersion {
		return nil, farmSnapshotError("unsupported payload version")
	}
	if currentCfg.MaxRegions <= 0 || currentCfg.MaxCrops <= 0 || currentCfg.MaxPlots <= 0 {
		return nil, farmSnapshotError("target configuration is invalid")
	}
	if len(payload.RegionOrder) > currentCfg.MaxRegions ||
		len(payload.CropOrder) > currentCfg.MaxCrops ||
		len(payload.Plots) > currentCfg.MaxPlots {
		return nil, farmSnapshotError("snapshot exceeds target bounds")
	}

	regionDTOs := make(map[string]farmSnapshotRegion, len(payload.Regions))
	for _, region := range payload.Regions {
		if region.Spec.ID == "" || region.Spec.Capacity <= 0 {
			return nil, farmSnapshotError("invalid region specification")
		}
		if _, exists := regionDTOs[region.Spec.ID]; exists {
			return nil, farmSnapshotError("duplicate region %q", region.Spec.ID)
		}
		regionDTOs[region.Spec.ID] = region
	}
	for _, regionID := range payload.RegionOrder {
		if _, exists := regionDTOs[regionID]; !exists {
			return nil, farmSnapshotError("region order references unknown region %q", regionID)
		}
	}
	if len(payload.RegionOrder) != len(regionDTOs) {
		return nil, farmSnapshotError("region order contains duplicates")
	}

	crops := make(map[string]CropSpec, len(payload.Crops))
	for _, crop := range payload.Crops {
		if !validCropSpec(crop) {
			return nil, farmSnapshotError("invalid crop specification")
		}
		if _, exists := crops[crop.ID]; exists {
			return nil, farmSnapshotError("duplicate crop %q", crop.ID)
		}
		crops[crop.ID] = crop
	}
	for _, cropID := range payload.CropOrder {
		if _, exists := crops[cropID]; !exists {
			return nil, farmSnapshotError("crop order references unknown crop %q", cropID)
		}
	}
	if len(payload.CropOrder) != len(crops) {
		return nil, farmSnapshotError("crop order contains duplicates")
	}

	plots := make(map[string]*plotRow, len(payload.Plots))
	for _, item := range payload.Plots {
		if item.Plot == "" || item.Region == "" {
			return nil, farmSnapshotError("invalid plot identity")
		}
		if _, exists := plots[item.Plot]; exists {
			return nil, farmSnapshotError("duplicate plot %q", item.Plot)
		}
		if _, exists := regionDTOs[item.Region]; !exists {
			return nil, farmSnapshotError("plot %q references unknown region", item.Plot)
		}
		if item.Revision > payload.Generation {
			return nil, farmSnapshotError("plot %q revision ahead of generation", item.Plot)
		}

		row := &plotRow{
			plot:      item.Plot,
			region:    item.Region,
			crop:      item.Crop,
			stage:     item.Stage,
			plantedAt: item.PlantedAt,
			readyAt:   item.ReadyAt,
			expiresAt: item.ExpiresAt,
			yield:     item.Yield,
			harvested: item.Harvested,
			revision:  item.Revision,
			timerSeq:  item.TimerSeq,
		}

		switch item.Stage {
		case StageEmpty:
			if item.Crop != "" || item.ReadyAt != 0 || item.ExpiresAt != 0 || item.Yield != 0 {
				return nil, farmSnapshotError("empty plot %q carries crop data", item.Plot)
			}
		case StageGrowing, StageReady, StageWithered:
			crop, exists := crops[item.Crop]
			if !exists {
				return nil, farmSnapshotError("plot %q references unknown crop", item.Plot)
			}
			if item.Yield != crop.Yield {
				return nil, farmSnapshotError("plot %q yield mismatch", item.Plot)
			}
			if item.ExpiresAt <= item.ReadyAt || item.ExpiresAt-item.ReadyAt != crop.Window {
				return nil, farmSnapshotError("plot %q window mismatch", item.Plot)
			}
			if item.Revision == 0 {
				return nil, farmSnapshotError("plot %q has zero revision", item.Plot)
			}
		default:
			return nil, farmSnapshotError("plot %q has unknown stage", item.Plot)
		}
		plots[item.Plot] = row
	}

	regions := make(map[string]*regionIndex, len(regionDTOs))
	totalGrowing := 0
	totalReady := 0
	totalWithered := 0
	events := make([]farmEvent, 0, len(plots))
	listedPlots := make(map[string]struct{}, len(plots))

	for _, regionID := range payload.RegionOrder {
		dto := regionDTOs[regionID]
		index := &regionIndex{
			spec:     dto.Spec,
			order:    cloneStringList(dto.Order),
			growing:  dto.Growing,
			ready:    dto.Ready,
			withered: dto.Withered,
			revision: dto.Revision,
		}
		if index.revision > payload.Generation {
			return nil, farmSnapshotError("region %q revision ahead of generation", regionID)
		}
		if len(index.order) > index.spec.Capacity {
			return nil, farmSnapshotError("region %q exceeds capacity", regionID)
		}

		growing := 0
		ready := 0
		withered := 0
		for _, plotID := range index.order {
			row, exists := plots[plotID]
			if !exists {
				return nil, farmSnapshotError("region %q lists missing plot", regionID)
			}
			if row.region != regionID {
				return nil, farmSnapshotError("plot %q belongs to another region", plotID)
			}
			if _, duplicate := listedPlots[plotID]; duplicate {
				return nil, farmSnapshotError("plot %q duplicated in region", plotID)
			}
			listedPlots[plotID] = struct{}{}

			switch row.stage {
			case StageGrowing:
				growing++
				totalGrowing++
			case StageReady:
				ready++
				totalReady++
			case StageWithered:
				withered++
				totalWithered++
			}
			events = append(events, farmEvent{
				revision: payload.Generation,
				kind:     farmEventBaseline,
				plot:     row.plot,
				region:   row.region,
				live:     row.stage != StageEmpty,
			})
		}

		if growing != index.growing || ready != index.ready || withered != index.withered {
			return nil, farmSnapshotError("region %q counts mismatch", regionID)
		}
		regions[regionID] = index
	}
	for plotID := range plots {
		if _, listed := listedPlots[plotID]; !listed {
			return nil, farmSnapshotError("plot %q missing from region index", plotID)
		}
	}

	if payload.Stats.Growing != totalGrowing ||
		payload.Stats.Ready != totalReady ||
		payload.Stats.Withered != totalWithered {
		return nil, farmSnapshotError("global stage counts mismatch")
	}

	return &restoredFarmState{
		generation:  payload.Generation,
		now:         payload.Now,
		regionOrder: cloneStringList(payload.RegionOrder),
		cropOrder:   cloneStringList(payload.CropOrder),
		regions:     regions,
		crops:       crops,
		plots:       plots,
		stats:       payload.Stats,
		lastFold:    payload.LastCompaction,
		segments:    payload.Segments,
		events:      events,
	}, nil
}

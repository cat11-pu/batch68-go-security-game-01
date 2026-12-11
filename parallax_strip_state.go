package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
)

// AnchorSeam sets the wrap seam of one layer inside its strip.
func (c *ParallaxComposer) AnchorSeam(layerID string, seam int) (LayerView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.layers[layerID]
	if !ok {
		return LayerView{}, c.rejectLocked(ErrLayerMissing)
	}
	if seam < 0 || seam >= row.view.StripTiles {
		return LayerView{}, c.rejectLocked(ErrSeamRange)
	}
	row.view.Seam = seam
	if row.view.Composed {
		c.layoutRowLocked(row)
	}
	return row.view, nil
}

// Seam reports the wrap seam of one layer.
func (c *ParallaxComposer) Seam(layerID string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.layers[layerID]
	if !ok {
		return 0, false
	}
	return row.view.Seam, true
}

// Phase reports the current phase of one layer.
func (c *ParallaxComposer) Phase(layerID string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.layers[layerID]
	if !ok {
		return 0, false
	}
	return row.view.Phase, true
}

// RebindLayer advances one layer to a new strip generation. Older seams and
// visible segments become invalid and the phase is re-anchored at the current
// camera position.
func (c *ParallaxComposer) RebindLayer(layerID string, generation uint64) (LayerView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.layers[layerID]
	if !ok {
		return LayerView{}, c.rejectLocked(ErrLayerMissing)
	}
	if generation <= row.view.Generation {
		return LayerView{}, c.rejectLocked(ErrGenerationRegressed)
	}
	row.view.Generation = generation
	row.view.Phase = 0
	row.view.VisibleSegments = 0
	row.view.Seam = 0
	row.view.Composed = false
	row.rateOriginX = int64(c.cameraX)
	row.rateOriginPhase = 0
	row.segStart = 0
	row.segCount = 0
	row.segments = nil
	c.stats.Rebinds++
	return row.view, nil
}

// LayerGeneration reports the current strip generation of one layer.
func (c *ParallaxComposer) LayerGeneration(layerID string) (uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.layers[layerID]
	if !ok {
		return 0, false
	}
	return row.view.Generation, true
}

// MoveLayer changes the depth of one layer without dropping its phase or
// segments.
func (c *ParallaxComposer) MoveLayer(layerID string, depth int) (LayerView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if depth < 0 {
		return LayerView{}, c.rejectLocked(ErrDepthRange)
	}
	row, ok := c.layers[layerID]
	if !ok {
		return LayerView{}, c.rejectLocked(ErrLayerMissing)
	}
	row.view.Depth = depth
	c.rowsDirty = true
	return row.view, nil
}

// ComposerStats reports the counters of the composer.
func (c *ParallaxComposer) ComposerStats() ComposerStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats.Layers = len(c.rows)
	return c.stats
}

// CompareCount reports how many strip records the last compose sampled.
func (c *ParallaxComposer) CompareCount() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastScan
}

// FreezeScene exports layers, phases, seams, the camera position, the camera
// span and counters as opaque bytes.
func (c *ParallaxComposer) FreezeScene() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validComposerLimits(c.cfg) || c.span <= 0 || c.span > c.cfg.MaxCameraSpan {
		return nil, ErrBadScene
	}

	rows := c.sortedRowsLocked()
	snap := sceneFreeze{
		Limits:   c.cfg,
		CameraX:  c.cameraX,
		Span:     c.span,
		LastScan: c.lastScan,
		Layers:   make([]layerFreeze, 0, len(rows)),
		Stats:    c.stats,
	}
	snap.Stats.Layers = len(rows)
	for _, row := range rows {
		frozen := layerFreeze{
			View:            row.view,
			RateOriginX:     row.rateOriginX,
			RateOriginPhase: row.rateOriginPhase,
		}
		if row.view.Composed {
			frozen.Segments = make([]SegmentView, row.segCount)
			for i := range frozen.Segments {
				frozen.Segments[i] = segmentAt(row, c.cfg.TileWidth, row.segStart, i)
			}
		}
		snap.Layers = append(snap.Layers, frozen)
	}
	payload, err := marshalSceneFreeze(snap)
	if err != nil {
		return nil, err
	}
	return sealSceneEnvelope(payload), nil
}

// ThawScene replaces the whole composer state with an exported payload after
// validating it completely. A malformed payload leaves the scene untouched.
func (c *ParallaxComposer) ThawScene(data []byte) error {
	payload, ok := openSceneEnvelope(data)
	if !ok {
		return ErrBadScene
	}
	var snap sceneFreeze
	if err := json.Unmarshal(payload, &snap); err != nil {
		return ErrBadScene
	}
	rows, ok := validateSceneFreeze(snap)
	if !ok {
		return ErrBadScene
	}

	layers := make(map[string]*layerRow, len(rows))
	for _, row := range rows {
		layers[row.view.LayerID] = row
	}
	c.mu.Lock()
	c.cfg = snap.Limits
	c.cameraX = snap.CameraX
	c.span = snap.Span
	c.lastScan = snap.LastScan
	c.rows = rows
	c.rowsDirty = false
	c.layers = layers
	c.stats = snap.Stats
	c.stats.Layers = len(rows)
	c.mu.Unlock()
	return nil
}

// sceneFreeze is the internal form sealed inside the opaque scene envelope. It
// carries the camera position, span, layer anchors and counters so a thawed
// composer resumes at the same accounting point.
type sceneFreeze struct {
	Limits   ComposerLimits
	CameraX  int
	Span     int
	LastScan int64
	Layers   []layerFreeze
	Stats    ComposerStats
}

// layerFreeze is the serialized state of one parallax layer.
type layerFreeze struct {
	View            LayerView
	Segments        []SegmentView
	RateOriginX     int64
	RateOriginPhase int
}

// marshalSceneFreeze encodes the payload that FreezeScene seals into its opaque
// envelope.
func marshalSceneFreeze(snap sceneFreeze) ([]byte, error) {
	return json.Marshal(snap)
}

const sceneMagic = "PSCN1"

func sealSceneEnvelope(payload []byte) []byte {
	sum := sha256.Sum256(payload)
	out := make([]byte, len(sceneMagic)+8+len(sum)+len(payload))
	copy(out, sceneMagic)
	offset := len(sceneMagic)
	binary.BigEndian.PutUint64(out[offset:], uint64(len(payload)))
	offset += 8
	copy(out[offset:], sum[:])
	offset += len(sum)
	copy(out[offset:], payload)
	return out
}

func openSceneEnvelope(data []byte) ([]byte, bool) {
	header := len(sceneMagic) + 8 + sha256.Size
	if len(data) < header || string(data[:len(sceneMagic)]) != sceneMagic {
		return nil, false
	}
	offset := len(sceneMagic)
	size := binary.BigEndian.Uint64(data[offset:])
	offset += 8
	if size != uint64(len(data)-header) {
		return nil, false
	}
	payload := data[offset+sha256.Size:]
	sum := sha256.Sum256(payload)
	if !bytes.Equal(data[offset:offset+sha256.Size], sum[:]) {
		return nil, false
	}
	return payload, true
}

func validateSceneFreeze(snap sceneFreeze) ([]*layerRow, bool) {
	if !validComposerLimits(snap.Limits) || snap.Span <= 0 || snap.Span > snap.Limits.MaxCameraSpan ||
		snap.LastScan < 0 || snap.LastScan > int64(snap.Limits.MaxScansPerFrame) ||
		len(snap.Layers) > snap.Limits.MaxLayers || snap.Stats.Layers != len(snap.Layers) ||
		negativeStats(snap.Stats) {
		return nil, false
	}

	seen := make(map[string]struct{}, len(snap.Layers))
	rows := make([]*layerRow, 0, len(snap.Layers))
	for _, frozen := range snap.Layers {
		view := frozen.View
		strip := view.StripTiles * snap.Limits.TileWidth
		if view.LayerID == "" || view.Depth < 0 || view.Generation == 0 ||
			view.RatePPM < 0 || view.RatePPM > rateScale || view.StripTiles <= 0 ||
			view.StripTiles > snap.Limits.MaxStripTiles || strip <= 0 ||
			view.Phase < 0 || view.Phase >= strip || view.VisibleSegments < 0 ||
			view.Seam < 0 || view.Seam >= view.StripTiles ||
			frozen.RateOriginPhase < 0 || frozen.RateOriginPhase >= strip {
			return nil, false
		}
		if _, exists := seen[view.LayerID]; exists {
			return nil, false
		}
		seen[view.LayerID] = struct{}{}

		expectedPhase := phaseFrom(frozen.RateOriginX, frozen.RateOriginPhase, view.RatePPM, snap.CameraX, strip)
		if expectedPhase != view.Phase {
			return nil, false
		}
		row := &layerRow{
			view:            view,
			rateOriginX:     frozen.RateOriginX,
			rateOriginPhase: frozen.RateOriginPhase,
		}
		if view.Composed {
			start, count := visibleLayout(snap.Limits.TileWidth, view.StripTiles, view.Seam, view.Phase, snap.Span)
			if count != view.VisibleSegments || len(frozen.Segments) != count {
				return nil, false
			}
			row.segStart = start
			row.segCount = count
			for i, segment := range frozen.Segments {
				want := segmentAt(row, snap.Limits.TileWidth, start, i)
				if segment != want {
					return nil, false
				}
			}
		} else if view.VisibleSegments != 0 || len(frozen.Segments) != 0 {
			return nil, false
		}
		rows = append(rows, row)
	}
	return rows, true
}

func negativeStats(stats ComposerStats) bool {
	return stats.Layers < 0 || stats.Bound < 0 || stats.Unbound < 0 || stats.CameraMoves < 0 ||
		stats.Composes < 0 || stats.Reanchors < 0 || stats.Rebinds < 0 || stats.Rejected < 0 ||
		stats.Scans < 0
}

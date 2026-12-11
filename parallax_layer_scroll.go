package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the parallax composer.
var (
	ErrInvalidArgument     = errors.New("invalid argument")
	ErrLayerExists         = errors.New("layer already bound")
	ErrLayerMissing        = errors.New("layer not bound")
	ErrLayerCap            = errors.New("layer capacity exhausted")
	ErrDepthRange          = errors.New("layer depth outside the allowed range")
	ErrRateRange           = errors.New("parallax rate outside zero to one")
	ErrStripRange          = errors.New("strip length outside the allowed range")
	ErrCameraSpan          = errors.New("camera span outside the allowed range")
	ErrPhaseRange          = errors.New("phase outside the strip")
	ErrSeamRange           = errors.New("seam outside the strip")
	ErrLayerNotComposed    = errors.New("layer has not been composed")
	ErrSegmentMissing      = errors.New("visible segment not present")
	ErrGenerationRegressed = errors.New("layer generation must advance")
	ErrBadScene            = errors.New("malformed scene")
)

// ComposerLimits bounds one parallax composer. TileWidth is the width in pixels
// of one strip tile and MaxScansPerFrame the number of strip records one
// compose may sample.
type ComposerLimits struct {
	MaxLayers        int
	MaxStripTiles    int
	TileWidth        int
	MaxCameraSpan    int
	MaxScansPerFrame int
}

// LayerView is the externally visible state of one parallax layer.
type LayerView struct {
	LayerID         string
	Depth           int
	Generation      uint64
	RatePPM         int
	StripTiles      int
	Phase           int
	VisibleSegments int
	Seam            int
	Composed        bool
}

// SegmentView is one visible strip segment of a layer.
type SegmentView struct {
	LayerID    string
	Ordinal    int
	SourceX    int
	Wrapped    bool
	Generation uint64
}

// CompositeFrame is the outcome of one composed camera frame.
type CompositeFrame struct {
	CameraX  int
	Span     int
	Layers   int
	Segments int
	Scanned  int
}

// ComposerStats counts the activity of one composer.
type ComposerStats struct {
	Layers      int
	Bound       int64
	Unbound     int64
	CameraMoves int64
	Composes    int64
	Reanchors   int64
	Rebinds     int64
	Rejected    int64
	Scans       int64
}

// layerRow keeps one parallax layer, its visible segments and its rate anchor.
type layerRow struct {
	view            LayerView
	segments        []SegmentView
	rateOriginX     int64
	rateOriginPhase int
	segStart        int
	segCount        int
}

// ParallaxComposer composes parallax layers from a camera position through a
// camera span, per-layer rates and wrapped strip segments.
type ParallaxComposer struct {
	cfg ComposerLimits

	mu        sync.Mutex
	cameraX   int
	span      int
	lastScan  int64
	layers    map[string]*layerRow
	rows      []*layerRow
	rowsDirty bool
	stats     ComposerStats
}

// NewParallaxComposer builds an empty composer with the given bounds. The
// initial camera span is the configured maximum.
func NewParallaxComposer(cfg ComposerLimits) *ParallaxComposer {
	return &ParallaxComposer{
		cfg:    cfg,
		span:   cfg.MaxCameraSpan,
		layers: make(map[string]*layerRow),
	}
}

// ApplyLimits replaces the composer bounds.
func (c *ParallaxComposer) ApplyLimits(cfg ComposerLimits) error {
	if !validComposerLimits(cfg) {
		return ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	c.cfg = cfg
	if c.layers == nil {
		c.layers = make(map[string]*layerRow)
	}
	if c.span <= 0 {
		c.span = cfg.MaxCameraSpan
	}
	if c.span > cfg.MaxCameraSpan {
		c.span = cfg.MaxCameraSpan
	}
	for _, row := range c.rows {
		strip := row.view.StripTiles * cfg.TileWidth
		if strip <= 0 {
			continue
		}
		row.rateOriginPhase = positiveMod(row.rateOriginPhase, strip)
		row.view.Phase = phaseFrom(row.rateOriginX, row.rateOriginPhase, row.view.RatePPM, c.cameraX, strip)
		if row.view.Composed {
			c.layoutRowLocked(row)
		}
	}
	return nil
}

// Limits returns the bounds the composer was built with.
func (c *ParallaxComposer) Limits() ComposerLimits {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// BindLayer records one parallax layer at generation one with the given depth,
// rate and strip length.
func (c *ParallaxComposer) BindLayer(id string, depth, ratePPM, stripTiles int) (LayerView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if id == "" || c.cfg.MaxLayers <= 0 {
		return LayerView{}, c.rejectLocked(ErrInvalidArgument)
	}
	if depth < 0 {
		return LayerView{}, c.rejectLocked(ErrDepthRange)
	}
	if ratePPM < 0 || ratePPM > rateScale {
		return LayerView{}, c.rejectLocked(ErrRateRange)
	}
	if stripTiles <= 0 || stripTiles > c.cfg.MaxStripTiles {
		return LayerView{}, c.rejectLocked(ErrStripRange)
	}
	if _, ok := c.layers[id]; ok {
		return LayerView{}, c.rejectLocked(ErrLayerExists)
	}
	if len(c.rows) >= c.cfg.MaxLayers {
		return LayerView{}, c.rejectLocked(ErrLayerCap)
	}

	row := &layerRow{
		view: LayerView{
			LayerID:    id,
			Depth:      depth,
			Generation: 1,
			RatePPM:    ratePPM,
			StripTiles: stripTiles,
		},
		rateOriginX: int64(c.cameraX),
	}
	if c.layers == nil {
		c.layers = make(map[string]*layerRow)
	}
	c.layers[id] = row
	c.rows = append(c.rows, row)
	c.rowsDirty = true
	c.stats.Bound++
	c.stats.Layers = len(c.rows)
	return row.view, nil
}

// UnbindLayer drops one layer and its visible segments.
func (c *ParallaxComposer) UnbindLayer(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	row, ok := c.layers[id]
	if !ok {
		return c.rejectLocked(ErrLayerMissing)
	}
	delete(c.layers, id)
	for i, candidate := range c.rows {
		if candidate == row {
			copy(c.rows[i:], c.rows[i+1:])
			c.rows[len(c.rows)-1] = nil
			c.rows = c.rows[:len(c.rows)-1]
			break
		}
	}
	c.stats.Unbound++
	c.stats.Layers = len(c.rows)
	return nil
}

// Layer returns the public view of one layer.
func (c *ParallaxComposer) Layer(id string) (LayerView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.layers[id]
	if !ok {
		return LayerView{}, false
	}
	return row.view, true
}

// Layers returns every layer ordered by depth and then identifier.
func (c *ParallaxComposer) Layers() []LayerView {
	c.mu.Lock()
	defer c.mu.Unlock()

	rows := c.sortedRowsLocked()
	out := make([]LayerView, len(rows))
	for i, row := range rows {
		out[i] = row.view
	}
	return out
}

const rateScale = 1_000_000

func validComposerLimits(cfg ComposerLimits) bool {
	if cfg.MaxLayers <= 0 || cfg.MaxStripTiles <= 0 || cfg.TileWidth <= 0 ||
		cfg.MaxCameraSpan <= 0 || cfg.MaxScansPerFrame <= 0 {
		return false
	}
	maxInt := int(^uint(0) >> 1)
	return cfg.MaxStripTiles <= maxInt/cfg.TileWidth
}

func (c *ParallaxComposer) rejectLocked(err error) error {
	c.stats.Rejected++
	return err
}

func (c *ParallaxComposer) layoutRowLocked(row *layerRow) {
	strip := row.view.StripTiles * c.cfg.TileWidth
	if strip > 0 {
		row.view.Phase = positiveMod(row.view.Phase, strip)
	}
	start, count := visibleLayout(c.cfg.TileWidth, row.view.StripTiles, row.view.Seam, row.view.Phase, c.span)
	row.segStart = start
	row.segCount = count
	row.view.VisibleSegments = count
}

func (c *ParallaxComposer) sortedRowsLocked() []*layerRow {
	if c.rowsDirty {
		sort.Slice(c.rows, func(i, j int) bool {
			if c.rows[i].view.Depth != c.rows[j].view.Depth {
				return c.rows[i].view.Depth < c.rows[j].view.Depth
			}
			return c.rows[i].view.LayerID < c.rows[j].view.LayerID
		})
		c.rowsDirty = false
	}
	return c.rows
}

func positiveMod(value, modulus int) int {
	if modulus <= 0 {
		return 0
	}
	r := value % modulus
	if r < 0 {
		r += modulus
	}
	return r
}

func phaseFrom(originX int64, originPhase, ratePPM, cameraX, strip int) int {
	delta := int64(cameraX) - originX
	scaled := floorMulDiv(delta, int64(ratePPM), rateScale)
	return positiveMod(originPhase+int(scaled), strip)
}

func floorMulDiv(value, multiplier, divisor int64) int64 {
	product := value * multiplier
	quotient := product / divisor
	if product%divisor != 0 && product < 0 {
		quotient--
	}
	return quotient
}

func visibleLayout(tileWidth, stripTiles, seam, phase, span int) (start, count int) {
	if tileWidth <= 0 || stripTiles <= 0 {
		return 0, 0
	}
	offset := positiveMod(phase, tileWidth)
	count = (offset + span + tileWidth - 1) / tileWidth
	endTile := (phase + span) / tileWidth
	start = positiveMod(endTile+seam, stripTiles)
	return start, count
}

func segmentAt(row *layerRow, tileWidth, start, ordinal int) SegmentView {
	index := positiveMod(start+ordinal, row.view.StripTiles)
	return SegmentView{
		LayerID:    row.view.LayerID,
		Ordinal:    ordinal,
		SourceX:    index * tileWidth,
		Wrapped:    index == row.view.StripTiles-1,
		Generation: row.view.Generation,
	}
}

package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the chroma tile ledger.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrPlaneExists     = errors.New("chroma plane already bound")
	ErrPlaneMissing    = errors.New("chroma plane not bound")
	ErrPlaneCap        = errors.New("chroma plane capacity exhausted")
	ErrPassOpen        = errors.New("a chroma pass is already open")
	ErrPassClosed      = errors.New("no chroma pass is open")
	ErrPassEmpty       = errors.New("chroma pass has no claimed tiles")
	ErrTileOutside     = errors.New("tile outside the plane grid")
	ErrTileClaimed     = errors.New("tile already claimed in this pass")
	ErrClaimLimit      = errors.New("pass claim capacity exhausted")
	ErrSpanLimit       = errors.New("span capacity exhausted")
	ErrScanBudget      = errors.New("seal scan budget exceeded")
	ErrSpanMissing     = errors.New("span not found")
	ErrWatermarkStale  = errors.New("watermark must advance")
	ErrWatermarkAhead  = errors.New("watermark is ahead of the last sealed pass")
	ErrBadLedger       = errors.New("malformed ledger")
)

// LedgerConfig bounds one chroma tile ledger. MaxPlanes is the number of bound
// planes, MaxClaimsPerPass the tile claims one pass may collect, MaxSpansPerPlane
// the row spans one plane may retain, and MaxScanPerSeal the claim records one
// seal may inspect.
type LedgerConfig struct {
	MaxPlanes        int
	MaxClaimsPerPass int
	MaxSpansPerPlane int
	MaxScanPerSeal   int
}

// PlaneView is the externally visible state of one bound chroma plane. Pass is
// the currently open pass number (zero when closed), Sealed the newest pass
// number handed out, Claims the tiles claimed by the open pass, Spans the
// retained spans, Tiles the covered tile count and Watermark the highest
// evicted pass.
type PlaneView struct {
	PlaneID   string
	Cols      int
	Rows      int
	Pass      uint64
	Sealed    uint64
	Claims    int
	Spans     int
	Tiles     int64
	Watermark uint64
}

// ClaimView is one tile claimed by an open pass. Seq is the zero-based claim
// position inside the pass.
type ClaimView struct {
	PlaneID string
	Pass    uint64
	Col     int
	Row     int
	Seq     int
}

// SpanView is one sealed horizontal run of tiles. Tiles is EndCol-StartCol+1.
type SpanView struct {
	PlaneID  string
	Pass     uint64
	Row      int
	StartCol int
	EndCol   int
	Tiles    int
}

// SealView is the outcome of one seal. Scanned is the number of claim records
// inspected by that seal and never exceeds MaxScanPerSeal.
type SealView struct {
	PlaneID string
	Pass    uint64
	Claims  int
	Spans   int
	Tiles   int64
	Scanned int
}

// EvictView is the outcome of one watermark advance. Through is the new
// watermark, Spans the removed span count and Tiles the removed tile count.
type EvictView struct {
	PlaneID string
	Through uint64
	Spans   int
	Tiles   int64
}

// LedgerStats counts the activity of one ledger. Spans and Tiles describe the
// live ledger, Scanned the record count inspected by the last seal.
type LedgerStats struct {
	Planes    int
	Opens     int64
	Seals     int64
	Claims    int64
	Abandons  int64
	Evictions int64
	Rejected  int64
	Stale     int64
	Spans     int
	Tiles     int64
	Scanned   int64
}

// planeRow keeps the claim buffer and span table of one plane. openPass is zero
// while no pass is open. nextPass is the next pass number to hand out and never
// reuses a number. sealed is the last pass that actually sealed. watermark is
// the highest evicted pass.
type planeRow struct {
	id   string
	cols int
	rows int

	openPass  uint64
	nextPass  uint64
	sealed    uint64
	watermark uint64

	claims  []ClaimView
	spans   []SpanView
	claimed map[int]struct{}
	tiles   int64
}

func (p *planeRow) snapshot() PlaneView {
	return PlaneView{
		PlaneID:   p.id,
		Cols:      p.cols,
		Rows:      p.rows,
		Pass:      p.openPass,
		Sealed:    p.nextPass,
		Claims:    len(p.claims),
		Spans:     len(p.spans),
		Tiles:     p.tiles,
		Watermark: p.watermark,
	}
}

func (p *planeRow) tileKey(col, row int) int {
	return row*p.cols + col
}

// ChromaTileLedger records chroma plane tiles per render pass. Tiles are
// claimed while a pass is open, sealed into horizontal row spans, and retained
// until the watermark advances past their pass.
type ChromaTileLedger struct {
	limits LedgerConfig

	mu     sync.Mutex
	planes map[string]*planeRow
	stats  LedgerStats
}

// NewChromaTileLedger builds an empty ledger with the given bounds.
func NewChromaTileLedger(cfg LedgerConfig) *ChromaTileLedger {
	return &ChromaTileLedger{
		limits: cfg,
		planes: make(map[string]*planeRow),
	}
}

// ApplyLimits replaces the bounds of the ledger. Invalid bounds are rejected
// with ErrInvalidArgument and the previous bounds are kept.
func (l *ChromaTileLedger) ApplyLimits(cfg LedgerConfig) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cfg.MaxPlanes <= 0 || cfg.MaxClaimsPerPass <= 0 ||
		cfg.MaxSpansPerPlane <= 0 || cfg.MaxScanPerSeal <= 0 {
		l.stats.Rejected++
		return ErrInvalidArgument
	}
	l.limits = cfg
	return nil
}

// Limits returns the bounds the ledger was built with.
func (l *ChromaTileLedger) Limits() LedgerConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

// BindPlane records one chroma plane with a Cols by Rows tile grid. The
// identifier must be non-empty, both dimensions must be positive, the
// identifier must be unused and the plane capacity must not be exhausted.
func (l *ChromaTileLedger) BindPlane(id string, cols, rows int) (PlaneView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if id == "" || cols <= 0 || rows <= 0 {
		l.stats.Rejected++
		return PlaneView{}, ErrInvalidArgument
	}
	if _, ok := l.planes[id]; ok {
		l.stats.Rejected++
		return PlaneView{}, ErrPlaneExists
	}
	if len(l.planes) >= l.limits.MaxPlanes {
		l.stats.Rejected++
		return PlaneView{}, ErrPlaneCap
	}
	plane := &planeRow{
		id:      id,
		cols:    cols,
		rows:    rows,
		claimed: make(map[int]struct{}),
	}
	l.planes[id] = plane
	l.stats.Planes++
	return plane.snapshot(), nil
}

// UnbindPlane drops one bound plane with its claims and spans.
func (l *ChromaTileLedger) UnbindPlane(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		l.stats.Rejected++
		return ErrPlaneMissing
	}
	delete(l.planes, id)
	l.stats.Planes--
	l.stats.Spans -= len(plane.spans)
	l.stats.Tiles -= plane.tiles
	return nil
}

// ResizeGrid replaces the tile grid of one plane. The pending pass and the
// retained spans are dropped while the watermark and the last sealed pass are
// kept.
func (l *ChromaTileLedger) ResizeGrid(id string, cols, rows int) (PlaneView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		l.stats.Rejected++
		return PlaneView{}, ErrPlaneMissing
	}
	if cols <= 0 || rows <= 0 {
		l.stats.Rejected++
		return PlaneView{}, ErrInvalidArgument
	}
	l.stats.Spans -= len(plane.spans)
	l.stats.Tiles -= plane.tiles
	plane.cols = cols
	plane.rows = rows
	plane.openPass = 0
	plane.claims = nil
	plane.spans = nil
	plane.claimed = make(map[int]struct{})
	plane.tiles = 0
	return plane.snapshot(), nil
}

// PlaneInfo reports the public view of one plane.
func (l *ChromaTileLedger) PlaneInfo(id string) (PlaneView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		return PlaneView{}, false
	}
	return plane.snapshot(), true
}

// ListPlanes reports every bound plane ordered by identifier.
func (l *ChromaTileLedger) ListPlanes() []PlaneView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.planes))
	for id := range l.planes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]PlaneView, 0, len(ids))
	for _, id := range ids {
		views = append(views, l.planes[id].snapshot())
	}
	return views
}

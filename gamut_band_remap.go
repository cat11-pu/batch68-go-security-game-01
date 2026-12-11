package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the gamut band remap.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrSpaceExists     = errors.New("color space already registered")
	ErrSpaceMissing    = errors.New("color space not registered")
	ErrSpaceCap        = errors.New("color space capacity exhausted")
	ErrBandCap         = errors.New("band capacity exhausted")
	ErrBandMissing     = errors.New("band not found")
	ErrBandEmpty       = errors.New("color space has no bands")
	ErrBandOverlap     = errors.New("band overlaps a registered band")
	ErrNotSealed       = errors.New("color space revision is not sealed")
	ErrAlreadySealed   = errors.New("color space revision is already sealed")
	ErrStaleRevision   = errors.New("revision is not the current sealed revision")
	ErrPixelBudget     = errors.New("revision pixel budget exhausted")
	ErrScanBudget      = errors.New("remap scan budget exceeded")
	ErrBadLedger       = errors.New("malformed ledger")
)

const (
	minCodeValue = 0
	maxCodeValue = 1023
	minGainPPM   = 0
	maxGainPPM   = 2_000_000
)

// BandConfig bounds one band remap. MaxSpaces is the number of registered
// spaces, MaxBands the bands of one space, MaxPixelsPerRev the pixel budget of
// one sealed revision, and MaxScanPerRemap the band records one remap may
// inspect.
type BandConfig struct {
	MaxSpaces       int
	MaxBands        int
	MaxPixelsPerRev int64
	MaxScanPerRemap int
}

// SpaceView is the externally visible state of one color space. Revision is the
// last sealed revision, Pixels the pixels already remapped under it, and Sealed
// reports whether the current band table may be used for remapping.
type SpaceView struct {
	SpaceID  string
	Revision uint64
	Sealed   bool
	Bands    int
	Output   string
	Pixels   int64
}

// BandView is one luma band of a color space. StartCode and EndCode are
// inclusive code values and GainPPM is the output gain in parts per million.
type BandView struct {
	SpaceID   string
	StartCode int
	EndCode   int
	GainPPM   int
	Revision  uint64
}

// RemapView is the outcome of one frame remap. Scanned is the number of band
// records inspected by that remap and never exceeds MaxScanPerRemap.
type RemapView struct {
	SpaceID  string
	Output   string
	Revision uint64
	Pixels   int
	Bands    int
	Scanned  int
}

// RemapStats counts the activity of one ledger. Bands and Pixels describe the
// live spaces, Scanned the record count inspected by the last remap.
type RemapStats struct {
	Spaces    int
	Registers int
	Removes   int
	Seals     int64
	Bands     int
	Remaps    int64
	Rejected  int64
	Stale     int64
	Pixels    int64
	Scanned   int64
}

// spaceEntry keeps the ordered band table of one color space. All mutable
// state lives in view so that export/load can round-trip it verbatim.
type spaceEntry struct {
	view  SpaceView
	bands []BandView
}

func (e *spaceEntry) publicView() SpaceView {
	view := e.view
	view.Bands = len(e.bands)
	return view
}

// projectBand stamps the owning space and the current revision onto a stored
// band so callers always observe the same revision as the space ledger.
func (e *spaceEntry) projectBand(band BandView) BandView {
	band.SpaceID = e.view.SpaceID
	band.Revision = e.view.Revision
	return band
}

// bandIndex returns the index of the band whose StartCode is at or after
// startCode. Bands stay sorted by StartCode, so the lookup is logarithmic.
func (e *spaceEntry) bandIndex(startCode int) int {
	return sort.Search(len(e.bands), func(i int) bool {
		return e.bands[i].StartCode >= startCode
	})
}

// markDraft unseals the space after any band-table edit and reopens the
// revision pixel budget; the revision number itself only moves on reseal.
func (e *spaceEntry) markDraft() {
	e.view.Sealed = false
	e.view.Pixels = 0
}

// GamutBandRemap maps luma code ranges onto output gains for every registered
// color space. A revision must be sealed before frames can be remapped against
// it, and every remap consumes the revision pixel budget.
type GamutBandRemap struct {
	cfg BandConfig

	mu     sync.Mutex
	spaces map[string]*spaceEntry
	stats  RemapStats
}

// NewGamutBandRemap builds an empty ledger with the given bounds.
func NewGamutBandRemap(cfg BandConfig) *GamutBandRemap {
	return &GamutBandRemap{
		cfg:    cfg,
		spaces: make(map[string]*spaceEntry),
	}
}

func validConfig(cfg BandConfig) bool {
	return cfg.MaxSpaces > 0 &&
		cfg.MaxBands > 0 &&
		cfg.MaxPixelsPerRev > 0 &&
		cfg.MaxScanPerRemap > 0
}

// reject records a refused call in the ledger counters. The band table and the
// pixel budgets are left untouched by the caller.
func (g *GamutBandRemap) reject(err error) error {
	g.stats.Rejected++
	return err
}

// ApplyLimits replaces the bounds of the ledger. Invalid bounds are rejected
// with ErrInvalidArgument and the previous bounds are kept.
func (g *GamutBandRemap) ApplyLimits(cfg BandConfig) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(cfg) {
		return ErrInvalidArgument
	}
	g.cfg = cfg
	return nil
}

// Limits returns the bounds the ledger was built with.
func (g *GamutBandRemap) Limits() BandConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RegisterSpace records a color space with a non-empty output space and no
// bands. The identifier must be non-empty, unused and within the space
// capacity.
func (g *GamutBandRemap) RegisterSpace(id, output string) (SpaceView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if id == "" || output == "" {
		return SpaceView{}, g.reject(ErrInvalidArgument)
	}
	if _, exists := g.spaces[id]; exists {
		return SpaceView{}, g.reject(ErrSpaceExists)
	}
	if len(g.spaces) >= g.cfg.MaxSpaces {
		return SpaceView{}, g.reject(ErrSpaceCap)
	}
	entry := &spaceEntry{view: SpaceView{SpaceID: id, Output: output}}
	g.spaces[id] = entry
	g.stats.Spaces++
	g.stats.Registers++
	return entry.publicView(), nil
}

// RemoveSpace drops one color space with its bands and pixel budget.
func (g *GamutBandRemap) RemoveSpace(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return g.reject(ErrSpaceMissing)
	}
	delete(g.spaces, id)
	g.stats.Spaces--
	g.stats.Bands -= len(entry.bands)
	g.stats.Removes++
	return nil
}

// SetOutputSpace replaces the output space of one color space. A new output
// starts a fresh revision: the space becomes unsealed and its pixel budget is
// reset.
func (g *GamutBandRemap) SetOutputSpace(id, output string) (SpaceView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if id == "" || output == "" {
		return SpaceView{}, g.reject(ErrInvalidArgument)
	}
	entry, ok := g.spaces[id]
	if !ok {
		return SpaceView{}, g.reject(ErrSpaceMissing)
	}
	entry.view.Output = output
	entry.markDraft()
	return entry.publicView(), nil
}

// OutputSpace reports the output space of one color space.
func (g *GamutBandRemap) OutputSpace(id string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return "", false
	}
	return entry.view.Output, true
}

// SpaceInfo reports the public view of one color space.
func (g *GamutBandRemap) SpaceInfo(id string) (SpaceView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return SpaceView{}, false
	}
	return entry.publicView(), true
}

// ListSpaces reports every color space ordered by identifier.
func (g *GamutBandRemap) ListSpaces() []SpaceView {
	g.mu.Lock()
	defer g.mu.Unlock()
	views := make([]SpaceView, 0, len(g.spaces))
	for _, entry := range g.spaces {
		views = append(views, entry.publicView())
	}
	sort.Slice(views, func(i, j int) bool { return views[i].SpaceID < views[j].SpaceID })
	return views
}

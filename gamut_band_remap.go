package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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

// spaceEntry keeps the ordered band table of one color space.
type spaceEntry struct {
	view   SpaceView
	bands  []BandView
	sealed bool
}

// GamutBandRemap maps luma code ranges onto output gains for every registered
// color space. A revision must be sealed before frames can be remapped against
// it, and every remap consumes the revision pixel budget.
type GamutBandRemap struct {
	cfg BandConfig

	mu     sync.Mutex
	seq    uint64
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

// ApplyLimits replaces the bounds of the ledger. Invalid bounds are rejected
// with ErrInvalidArgument and the previous bounds are kept.
func (g *GamutBandRemap) ApplyLimits(cfg BandConfig) error {
	return errNotImplemented
}

// Limits returns the bounds the ledger was built with.
func (g *GamutBandRemap) Limits() BandConfig {
	return g.cfg
}

// RegisterSpace records a color space with a non-empty output space and no
// bands. The identifier must be non-empty, unused and within the space
// capacity.
func (g *GamutBandRemap) RegisterSpace(id, output string) (SpaceView, error) {
	return SpaceView{}, errNotImplemented
}

// RemoveSpace drops one color space with its bands and pixel budget.
func (g *GamutBandRemap) RemoveSpace(id string) error {
	return errNotImplemented
}

// SetOutputSpace replaces the output space of one color space. A new output
// starts a fresh revision: the space becomes unsealed and its pixel budget is
// reset.
func (g *GamutBandRemap) SetOutputSpace(id, output string) (SpaceView, error) {
	return SpaceView{}, errNotImplemented
}

// OutputSpace reports the output space of one color space.
func (g *GamutBandRemap) OutputSpace(id string) (string, bool) {
	return "", false
}

// SpaceInfo reports the public view of one color space.
func (g *GamutBandRemap) SpaceInfo(id string) (SpaceView, bool) {
	return SpaceView{}, false
}

// ListSpaces reports every color space ordered by identifier.
func (g *GamutBandRemap) ListSpaces() []SpaceView {
	return nil
}

package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the mip residency ledger.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrTextureBound    = errors.New("texture already bound")
	ErrTextureUnbound  = errors.New("texture not bound")
	ErrBandRange       = errors.New("band level outside the mip chain")
	ErrBandStaged      = errors.New("band already staged")
	ErrBandUnstaged    = errors.New("band not staged")
	ErrLeaseStale      = errors.New("view lease is stale")
	ErrGenerationStale = errors.New("texture generation must advance")
	ErrStageWindowFull = errors.New("staging window is full")
	ErrResidencyBudget = errors.New("resident byte budget exceeded")
	ErrBadLedger       = errors.New("malformed residency ledger")
)

// StreamLimits bounds one mip residency ledger. MaxScanPerFrame is the number
// of texture records one frame sweep may inspect.
type StreamLimits struct {
	MaxTextures      int
	MaxResidentBytes int64
	MaxStageWindow   int
	MaxMipLevels     int
	MaxScanPerFrame  int
}

// TextureView is the externally visible state of one streamed texture.
type TextureView struct {
	TextureID     string
	Generation    uint64
	Width         int
	Height        int
	MipLevels     int
	StreamClass   int
	TargetLevel   int
	ResidentBands int
	ResidentBytes int64
	StagedBands   int
}

// ViewTicket is a camera-view lease that permits staging bands of one texture
// for one view epoch.
type ViewTicket struct {
	TextureID   string
	Epoch       uint64
	TargetLevel int
	Generation  uint64
}

// BandView is one mip band, either staged or resident.
type BandView struct {
	TextureID  string
	Level      int
	Bytes      int64
	Epoch      uint64
	Generation uint64
	Resident   bool
}

// LedgerStats counts the activity of one residency ledger.
type LedgerStats struct {
	Textures      int
	Bound         int64
	Unbound       int64
	Declares      int64
	Staged        int64
	Promoted      int64
	Evicted       int64
	Sweeps        int64
	Rejected      int64
	ResidentBytes int64
	StagedBands   int
	Scanned       int64
}

// textureRow keeps one texture, its view lease and its band tables.
type textureRow struct {
	view     TextureView
	lease    uint64
	staged   map[int]*BandView
	resident map[int]*BandView
}

// MipResidencyLedger tracks texture mip residency through camera-view leases,
// a staging window and a resident byte budget.
type MipResidencyLedger struct {
	cfg StreamLimits

	mu       sync.Mutex
	epoch    uint64
	textures map[string]*textureRow
	stats    LedgerStats
}

// NewMipResidencyLedger builds an empty ledger with the given bounds.
func NewMipResidencyLedger(cfg StreamLimits) *MipResidencyLedger {
	return &MipResidencyLedger{
		cfg:      cfg,
		textures: make(map[string]*textureRow),
	}
}

// ApplyLimits replaces the residency bounds. Resident bands are kept until the
// next frame sweep.
func (m *MipResidencyLedger) ApplyLimits(cfg StreamLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the ledger was built with.
func (m *MipResidencyLedger) Limits() StreamLimits {
	return StreamLimits{}
}

// BindTexture records one texture, its mip chain length and its stream class at
// generation one.
func (m *MipResidencyLedger) BindTexture(id string, width, height, levels, class int) (TextureView, error) {
	return TextureView{}, errNotImplemented
}

// UnbindTexture removes one texture together with its staged and resident
// bands.
func (m *MipResidencyLedger) UnbindTexture(id string) error {
	return errNotImplemented
}

// Texture returns the public view of one bound texture.
func (m *MipResidencyLedger) Texture(id string) (TextureView, bool) {
	return TextureView{}, false
}

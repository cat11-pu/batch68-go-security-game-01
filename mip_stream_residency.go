package task

import (
	"errors"
	"sync"
)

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
	view        TextureView
	lease       uint64
	hasLease    bool
	staged      map[int]*BandView
	stagedEpoch uint64
	stagedCount int
	resident    map[int]*BandView
	index       int
}

// MipResidencyLedger tracks texture mip residency through camera-view leases,
// a staging window and a resident byte budget.
type MipResidencyLedger struct {
	cfg StreamLimits

	mu       sync.Mutex
	epoch    uint64
	textures map[string]*textureRow
	rows     []*textureRow
	cursor   int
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
	if !validLimits(cfg) {
		return ErrInvalidArgument
	}
	m.mu.Lock()
	m.cfg = cfg
	m.mu.Unlock()
	return nil
}

// Limits returns the bounds the ledger was built with.
func (m *MipResidencyLedger) Limits() StreamLimits {
	m.mu.Lock()
	cfg := m.cfg
	m.mu.Unlock()
	return cfg
}

// BindTexture records one texture, its mip chain length and its stream class at
// generation one.
func (m *MipResidencyLedger) BindTexture(id string, width, height, levels, class int) (TextureView, error) {
	if id == "" || width <= 0 || height <= 0 || levels <= 0 || class < 0 {
		m.reject()
		return TextureView{}, ErrInvalidArgument
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.textures[id]; exists {
		m.stats.Rejected++
		return TextureView{}, ErrTextureBound
	}
	if levels > m.cfg.MaxMipLevels || len(m.rows) >= m.cfg.MaxTextures {
		m.stats.Rejected++
		return TextureView{}, ErrInvalidArgument
	}

	row := &textureRow{
		view: TextureView{
			TextureID:   id,
			Generation:  1,
			Width:       width,
			Height:      height,
			MipLevels:   levels,
			StreamClass: class,
			TargetLevel: -1,
		},
		stagedEpoch: m.epoch,
		index:       len(m.rows),
	}
	m.textures[id] = row
	m.rows = append(m.rows, row)
	m.stats.Textures = len(m.rows)
	m.stats.Bound++
	return m.snapshotView(row), nil
}

// UnbindTexture removes one texture together with its staged and resident
// bands.
func (m *MipResidencyLedger) UnbindTexture(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[id]
	if !ok {
		m.stats.Rejected++
		return ErrTextureUnbound
	}

	for _, band := range row.resident {
		m.stats.ResidentBytes -= band.Bytes
		m.stats.Evicted++
	}
	row.resident = nil
	if row.stagedEpoch == m.epoch {
		m.stats.StagedBands -= row.stagedCount
	}
	row.staged = nil
	row.stagedCount = 0

	m.removeRow(row)
	m.stats.Unbound++
	return nil
}

// Texture returns the public view of one bound texture.
func (m *MipResidencyLedger) Texture(id string) (TextureView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[id]
	if !ok {
		return TextureView{}, false
	}
	return m.snapshotView(row), true
}

func validLimits(cfg StreamLimits) bool {
	return cfg.MaxTextures > 0 &&
		cfg.MaxResidentBytes > 0 &&
		cfg.MaxStageWindow > 0 &&
		cfg.MaxMipLevels > 0 &&
		cfg.MaxScanPerFrame > 0
}

func (m *MipResidencyLedger) reject() {
	m.mu.Lock()
	m.stats.Rejected++
	m.mu.Unlock()
}

func (m *MipResidencyLedger) snapshotView(row *textureRow) TextureView {
	view := row.view
	view.ResidentBands = len(row.resident)
	view.ResidentBytes = 0
	for _, band := range row.resident {
		view.ResidentBytes += band.Bytes
	}
	view.StagedBands = 0
	if row.stagedEpoch == m.epoch {
		view.StagedBands = row.stagedCount
	}
	return view
}

func (m *MipResidencyLedger) validTicket(row *textureRow, ticket ViewTicket) bool {
	return row.hasLease &&
		row.lease == m.epoch &&
		ticket.Epoch == m.epoch &&
		ticket.TextureID == row.view.TextureID &&
		ticket.Generation == row.view.Generation &&
		ticket.TargetLevel == row.view.TargetLevel
}

func (m *MipResidencyLedger) currentBand(row *textureRow, level int, band *BandView) bool {
	return row.hasLease &&
		row.lease == m.epoch &&
		band.Generation == row.view.Generation &&
		row.view.TargetLevel >= 0 &&
		level >= 0 &&
		level <= row.view.TargetLevel &&
		level < row.view.MipLevels
}

func (m *MipResidencyLedger) clearStaged(row *textureRow) {
	if row.stagedEpoch == m.epoch {
		m.stats.StagedBands -= row.stagedCount
		if m.stats.StagedBands < 0 {
			m.stats.StagedBands = 0
		}
	}
	row.staged = nil
	row.stagedCount = 0
	row.stagedEpoch = m.epoch
}

func (m *MipResidencyLedger) activateStaged(row *textureRow) {
	if row.stagedEpoch == m.epoch {
		for level, band := range row.staged {
			if band.Generation != row.view.Generation || level < 0 ||
				level >= row.view.MipLevels || level > row.view.TargetLevel {
				delete(row.staged, level)
				row.stagedCount--
				m.stats.StagedBands--
			}
		}
		return
	}

	row.stagedCount = 0
	for level, band := range row.staged {
		if band.Generation != row.view.Generation || level < 0 ||
			level >= row.view.MipLevels || level > row.view.TargetLevel {
			delete(row.staged, level)
			continue
		}
		row.stagedCount++
	}
	row.stagedEpoch = m.epoch
	m.stats.StagedBands += row.stagedCount

	for level := row.view.MipLevels - 1; level >= 0 && m.stats.StagedBands > m.cfg.MaxStageWindow; level-- {
		if _, ok := row.staged[level]; ok {
			delete(row.staged, level)
			row.stagedCount--
			m.stats.StagedBands--
		}
	}
}

func (m *MipResidencyLedger) prepareStaged(row *textureRow) {
	if row.stagedEpoch != m.epoch {
		row.staged = nil
		row.stagedCount = 0
		row.stagedEpoch = m.epoch
	}
	if row.staged == nil {
		row.staged = make(map[int]*BandView)
	}
}

func (m *MipResidencyLedger) removeRow(row *textureRow) {
	delete(m.textures, row.view.TextureID)

	last := len(m.rows) - 1
	if row.index != last {
		moved := m.rows[last]
		m.rows[row.index] = moved
		moved.index = row.index
	}
	m.rows = m.rows[:last]
	m.stats.Textures = len(m.rows)

	if len(m.rows) == 0 {
		m.cursor = 0
	} else if m.cursor >= len(m.rows) {
		m.cursor = 0
	}
}

func (m *MipResidencyLedger) takeResident(row *textureRow, level int) (BandView, bool) {
	band, ok := row.resident[level]
	if !ok {
		return BandView{}, false
	}
	delete(row.resident, level)
	m.stats.ResidentBytes -= band.Bytes
	if m.stats.ResidentBytes < 0 {
		m.stats.ResidentBytes = 0
	}
	m.stats.Evicted++
	return *band, true
}

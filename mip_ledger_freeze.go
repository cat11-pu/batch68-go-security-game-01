package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"sort"
)

// VacateTexture drops every staged and resident band of one texture while
// keeping its binding and generation. It reports how many bands were released.
func (m *MipResidencyLedger) VacateTexture(id string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[id]
	if !ok {
		m.stats.Rejected++
		return 0, ErrTextureUnbound
	}

	released := 0
	if row.stagedEpoch == m.epoch {
		released += row.stagedCount
		m.stats.StagedBands -= row.stagedCount
	}
	row.staged = nil
	row.stagedCount = 0
	row.stagedEpoch = m.epoch

	for level := range row.resident {
		m.takeResident(row, level)
		released++
	}
	row.resident = nil
	return released, nil
}

// LedgerStats reports the counters of the residency ledger.
func (m *MipResidencyLedger) LedgerStats() LedgerStats {
	m.mu.Lock()
	stats := m.stats
	m.mu.Unlock()
	return stats
}

// FreezeLedger exports textures, view leases, staged and resident bands,
// generation counters and byte accounting as opaque bytes.
func (m *MipResidencyLedger) FreezeLedger() ([]byte, error) {
	m.mu.Lock()
	snap := residencyFreeze{
		Limits: m.cfg,
		Epoch:  m.epoch,
		Stats:  m.stats,
	}
	snap.Rows = make([]textureFreeze, 0, len(m.rows))
	for _, row := range m.rows {
		view := m.snapshotView(row)
		frozen := textureFreeze{
			View:     view,
			Lease:    row.lease,
			HasLease: row.hasLease,
		}
		if row.stagedEpoch == m.epoch {
			frozen.Staged = make([]BandView, 0, row.stagedCount)
			for _, band := range row.staged {
				frozen.Staged = append(frozen.Staged, *band)
			}
			sort.Slice(frozen.Staged, func(i, j int) bool {
				return frozen.Staged[i].Level < frozen.Staged[j].Level
			})
		}
		if len(row.resident) != 0 {
			frozen.Resident = make([]BandView, 0, len(row.resident))
			for _, band := range row.resident {
				frozen.Resident = append(frozen.Resident, *band)
			}
			sort.Slice(frozen.Resident, func(i, j int) bool {
				return frozen.Resident[i].Level < frozen.Resident[j].Level
			})
		}
		snap.Rows = append(snap.Rows, frozen)
	}
	m.mu.Unlock()

	sort.Slice(snap.Rows, func(i, j int) bool {
		return snap.Rows[i].View.TextureID < snap.Rows[j].View.TextureID
	})
	payload, err := marshalResidencyFreeze(snap)
	if err != nil {
		return nil, err
	}
	return sealResidencyFreeze(payload), nil
}

// ThawLedger replaces the whole ledger state with an exported payload after
// validating it completely. A malformed payload leaves the ledger untouched.
func (m *MipResidencyLedger) ThawLedger(data []byte) error {
	payload, err := openResidencyFreeze(data)
	if err != nil {
		return ErrBadLedger
	}
	var snap residencyFreeze
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ErrBadLedger
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrBadLedger
	}

	thawed, err := buildThawedLedger(snap)
	if err != nil {
		return ErrBadLedger
	}
	m.mu.Lock()
	m.cfg = thawed.cfg
	m.epoch = thawed.epoch
	m.textures = thawed.textures
	m.rows = thawed.rows
	m.cursor = 0
	m.stats = thawed.stats
	m.mu.Unlock()
	return nil
}

// residencyFreeze is the internal form sealed inside the opaque ledger
// envelope. It carries the view epoch, every texture row and the counters so a
// thawed ledger resumes at the same accounting point.
type residencyFreeze struct {
	Limits StreamLimits
	Epoch  uint64
	Rows   []textureFreeze
	Stats  LedgerStats
}

// textureFreeze is the serialized state of one texture row.
type textureFreeze struct {
	View     TextureView
	Lease    uint64
	HasLease bool
	Staged   []BandView
	Resident []BandView
}

// marshalResidencyFreeze encodes the payload that FreezeLedger seals into its
// opaque envelope.
func marshalResidencyFreeze(snap residencyFreeze) ([]byte, error) {
	return json.Marshal(snap)
}

var residencyFreezeMagic = [8]byte{'G', 'M', 'I', 'P', 'L', 'D', 'G', 'R'}

const (
	residencyFreezeVersion   = uint32(1)
	residencyFreezeHeaderLen = 8 + 4 + 8 + sha256.Size
)

func sealResidencyFreeze(payload []byte) []byte {
	sealed := make([]byte, residencyFreezeHeaderLen+len(payload))
	copy(sealed[:8], residencyFreezeMagic[:])
	binary.LittleEndian.PutUint32(sealed[8:12], residencyFreezeVersion)
	binary.LittleEndian.PutUint64(sealed[12:20], uint64(len(payload)))
	sum := sha256.Sum256(payload)
	copy(sealed[20:residencyFreezeHeaderLen], sum[:])
	copy(sealed[residencyFreezeHeaderLen:], payload)
	return sealed
}

func openResidencyFreeze(data []byte) ([]byte, error) {
	if len(data) < residencyFreezeHeaderLen {
		return nil, ErrBadLedger
	}
	if !bytes.Equal(data[:8], residencyFreezeMagic[:]) {
		return nil, ErrBadLedger
	}
	if binary.LittleEndian.Uint32(data[8:12]) != residencyFreezeVersion {
		return nil, ErrBadLedger
	}
	payloadLen := binary.LittleEndian.Uint64(data[12:20])
	if payloadLen != uint64(len(data)-residencyFreezeHeaderLen) {
		return nil, ErrBadLedger
	}
	payload := data[residencyFreezeHeaderLen:]
	sum := sha256.Sum256(payload)
	if !bytes.Equal(data[20:residencyFreezeHeaderLen], sum[:]) {
		return nil, ErrBadLedger
	}
	return payload, nil
}

func buildThawedLedger(snap residencyFreeze) (*MipResidencyLedger, error) {
	if !validLimits(snap.Limits) || snap.Stats.Textures != len(snap.Rows) {
		return nil, ErrBadLedger
	}
	if snap.Stats.Bound < 0 || snap.Stats.Unbound < 0 || snap.Stats.Declares < 0 ||
		snap.Stats.Staged < 0 || snap.Stats.Promoted < 0 || snap.Stats.Evicted < 0 ||
		snap.Stats.Sweeps < 0 || snap.Stats.Rejected < 0 ||
		snap.Stats.ResidentBytes < 0 || snap.Stats.StagedBands < 0 || snap.Stats.Scanned < 0 {
		return nil, ErrBadLedger
	}
	if snap.Stats.Bound < int64(len(snap.Rows)) || snap.Stats.Bound-snap.Stats.Unbound != int64(len(snap.Rows)) {
		return nil, ErrBadLedger
	}

	ledger := &MipResidencyLedger{
		cfg:      snap.Limits,
		epoch:    snap.Epoch,
		textures: make(map[string]*textureRow, len(snap.Rows)),
		rows:     make([]*textureRow, 0, len(snap.Rows)),
		stats:    snap.Stats,
	}

	var stagedTotal int
	var residentTotal int64
	for i := range snap.Rows {
		frozen := &snap.Rows[i]
		view := frozen.View
		if view.TextureID == "" || view.Generation == 0 || view.Width <= 0 || view.Height <= 0 ||
			view.MipLevels <= 0 || view.StreamClass < 0 || view.TargetLevel < -1 ||
			view.TargetLevel >= view.MipLevels || view.ResidentBands < 0 || view.ResidentBytes < 0 ||
			view.StagedBands < 0 {
			return nil, ErrBadLedger
		}
		if _, exists := ledger.textures[view.TextureID]; exists {
			return nil, ErrBadLedger
		}
		if frozen.HasLease && frozen.Lease > snap.Epoch {
			return nil, ErrBadLedger
		}
		if !frozen.HasLease && frozen.Lease != 0 {
			return nil, ErrBadLedger
		}
		if view.ResidentBands != len(frozen.Resident) || view.StagedBands != len(frozen.Staged) {
			return nil, ErrBadLedger
		}

		row := &textureRow{
			view:        view,
			lease:       frozen.Lease,
			hasLease:    frozen.HasLease,
			stagedEpoch: snap.Epoch,
			index:       len(ledger.rows),
		}
		if len(frozen.Staged) != 0 {
			row.staged = make(map[int]*BandView, len(frozen.Staged))
		}
		if len(frozen.Resident) != 0 {
			row.resident = make(map[int]*BandView, len(frozen.Resident))
		}

		for j := range frozen.Staged {
			band := frozen.Staged[j]
			if band.TextureID != view.TextureID || band.Resident || band.Level < 0 ||
				band.Level >= view.MipLevels || band.Level > view.TargetLevel || band.Bytes < 0 ||
				band.Epoch > snap.Epoch || band.Generation != view.Generation ||
				!frozen.HasLease || frozen.Lease != snap.Epoch {
				return nil, ErrBadLedger
			}
			if _, exists := row.staged[band.Level]; exists {
				return nil, ErrBadLedger
			}
			copy := band
			row.staged[band.Level] = &copy
			row.stagedCount++
			stagedTotal++
		}

		var rowBytes int64
		for j := range frozen.Resident {
			band := frozen.Resident[j]
			if band.TextureID != view.TextureID || !band.Resident || band.Level < 0 ||
				band.Level >= view.MipLevels || band.Bytes <= 0 || band.Epoch > snap.Epoch ||
				band.Generation > view.Generation {
				return nil, ErrBadLedger
			}
			if _, exists := row.resident[band.Level]; exists {
				return nil, ErrBadLedger
			}
			if _, staged := row.staged[band.Level]; staged {
				return nil, ErrBadLedger
			}
			if band.Bytes > math.MaxInt64-rowBytes {
				return nil, ErrBadLedger
			}
			copy := band
			row.resident[band.Level] = &copy
			rowBytes += band.Bytes
		}
		if rowBytes != view.ResidentBytes || residentTotal > math.MaxInt64-rowBytes {
			return nil, ErrBadLedger
		}
		residentTotal += rowBytes

		ledger.textures[view.TextureID] = row
		ledger.rows = append(ledger.rows, row)
	}
	if stagedTotal != snap.Stats.StagedBands || residentTotal != snap.Stats.ResidentBytes {
		return nil, ErrBadLedger
	}
	return ledger, nil
}

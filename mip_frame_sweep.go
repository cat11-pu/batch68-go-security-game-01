package task

import "sort"

// SweepFrame advances the camera frame and evicts bands outside the current
// view or over the resident budget. It reports how many bands were released.
func (m *MipResidencyLedger) SweepFrame(epoch uint64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if epoch != m.epoch {
		m.stats.Rejected++
		return 0, ErrLeaseStale
	}

	m.stats.Sweeps++
	n := len(m.rows)
	if n == 0 {
		return 0, nil
	}

	limit := m.cfg.MaxScanPerFrame
	if limit > n {
		limit = n
	}

	type candidate struct {
		row   *textureRow
		level int
		class int
		bytes int64
		id    string
	}
	var candidates []candidate
	evicted := 0
	start := m.cursor

	for i := 0; i < limit; i++ {
		row := m.rows[(start+i)%n]

		if row.stagedEpoch != m.epoch {
			row.staged = nil
			row.stagedCount = 0
		} else if row.stagedCount > 0 {
			if !row.hasLease || row.lease != m.epoch || row.view.TargetLevel < 0 {
				m.stats.StagedBands -= row.stagedCount
				row.staged = nil
				row.stagedCount = 0
			} else {
				for level, band := range row.staged {
					if band.Generation != row.view.Generation {
						delete(row.staged, level)
						row.stagedCount--
						m.stats.StagedBands--
					}
				}
			}
		}

		for level, band := range row.resident {
			if !m.currentBand(row, level, band) {
				m.takeResident(row, level)
				evicted++
			}
		}

		if m.stats.ResidentBytes > m.cfg.MaxResidentBytes {
			for level, band := range row.resident {
				candidates = append(candidates, candidate{
					row:   row,
					level: level,
					class: row.view.StreamClass,
					bytes: band.Bytes,
					id:    row.view.TextureID,
				})
			}
		}

		if m.stats.StagedBands > m.cfg.MaxStageWindow && row.stagedCount > 0 {
			for level := row.view.MipLevels - 1; level >= 0 && m.stats.StagedBands > m.cfg.MaxStageWindow; level-- {
				if _, ok := row.staged[level]; ok {
					delete(row.staged, level)
					row.stagedCount--
					m.stats.StagedBands--
				}
			}
		}
	}

	m.cursor = (start + limit) % n

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].class != candidates[j].class {
			return candidates[i].class > candidates[j].class
		}
		if candidates[i].level != candidates[j].level {
			return candidates[i].level > candidates[j].level
		}
		if candidates[i].bytes != candidates[j].bytes {
			return candidates[i].bytes > candidates[j].bytes
		}
		return candidates[i].id > candidates[j].id
	})
	for _, c := range candidates {
		if m.stats.ResidentBytes <= m.cfg.MaxResidentBytes {
			break
		}
		band, ok := c.row.resident[c.level]
		if !ok || band.Bytes != c.bytes {
			continue
		}
		m.takeResident(c.row, c.level)
		evicted++
	}

	if m.stats.StagedBands < 0 {
		m.stats.StagedBands = 0
	}
	m.stats.Scanned += int64(limit)
	return evicted, nil
}

// EvictBand releases one resident band and credits its bytes back.
func (m *MipResidencyLedger) EvictBand(id string, level int) (BandView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[id]
	if !ok {
		m.stats.Rejected++
		return BandView{}, ErrTextureUnbound
	}
	if level < 0 || level >= row.view.MipLevels {
		m.stats.Rejected++
		return BandView{}, ErrBandRange
	}
	band, ok := m.takeResident(row, level)
	if !ok {
		m.stats.Rejected++
		return BandView{}, ErrBandUnstaged
	}
	return band, nil
}

// SetClass changes the stream class that orders one texture during eviction.
func (m *MipResidencyLedger) SetClass(id string, class int) (TextureView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[id]
	if !ok {
		m.stats.Rejected++
		return TextureView{}, ErrTextureUnbound
	}
	if class < 0 {
		m.stats.Rejected++
		return TextureView{}, ErrInvalidArgument
	}
	row.view.StreamClass = class
	return m.snapshotView(row), nil
}

// RebindGeneration advances one texture to a new streaming generation. Older
// view leases become stale and old-generation bands await the next sweep.
func (m *MipResidencyLedger) RebindGeneration(id string, generation uint64) (TextureView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[id]
	if !ok {
		m.stats.Rejected++
		return TextureView{}, ErrTextureUnbound
	}
	if generation <= row.view.Generation {
		m.stats.Rejected++
		return TextureView{}, ErrGenerationStale
	}

	m.clearStaged(row)
	row.view.Generation = generation
	return m.snapshotView(row), nil
}

// ResidentBand returns one resident band.
func (m *MipResidencyLedger) ResidentBand(id string, level int) (BandView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[id]
	if !ok || row.resident == nil {
		return BandView{}, false
	}
	band, ok := row.resident[level]
	if !ok {
		return BandView{}, false
	}
	return *band, true
}

// ResidentBytes reports the bytes held by resident bands.
func (m *MipResidencyLedger) ResidentBytes() int64 {
	m.mu.Lock()
	bytes := m.stats.ResidentBytes
	m.mu.Unlock()
	return bytes
}

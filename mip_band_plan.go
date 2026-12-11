package task

// DeclareView advances the camera-view epoch and issues a lease for one
// texture. An older epoch is rejected; multiple textures may share one epoch.
func (m *MipResidencyLedger) DeclareView(epoch uint64, id string, targetLevel int) (ViewTicket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[id]
	if !ok {
		m.stats.Rejected++
		return ViewTicket{}, ErrTextureUnbound
	}
	if epoch < m.epoch {
		m.stats.Rejected++
		return ViewTicket{}, ErrLeaseStale
	}
	if targetLevel < 0 || targetLevel >= row.view.MipLevels {
		m.stats.Rejected++
		return ViewTicket{}, ErrBandRange
	}

	if epoch > m.epoch {
		m.epoch = epoch
		m.stats.StagedBands = 0
	}

	row.hasLease = true
	row.lease = epoch
	row.view.TargetLevel = targetLevel
	m.activateStaged(row)

	ticket := ViewTicket{
		TextureID:   id,
		Epoch:       epoch,
		TargetLevel: targetLevel,
		Generation:  row.view.Generation,
	}
	m.stats.Declares++
	return ticket, nil
}

// StageBand queues one mip band inside the staging window under a current view
// lease.
func (m *MipResidencyLedger) StageBand(ticket ViewTicket, level int) (BandView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[ticket.TextureID]
	if !ok {
		m.stats.Rejected++
		return BandView{}, ErrTextureUnbound
	}
	if !m.validTicket(row, ticket) {
		m.stats.Rejected++
		return BandView{}, ErrLeaseStale
	}
	if level < 0 || level >= row.view.MipLevels || level > row.view.TargetLevel {
		m.stats.Rejected++
		return BandView{}, ErrBandRange
	}

	if band, ok := row.resident[level]; ok && m.currentBand(row, level, band) {
		m.stats.Rejected++
		return BandView{}, ErrBandStaged
	}

	m.prepareStaged(row)
	if band, ok := row.staged[level]; ok {
		if band.Generation == row.view.Generation {
			m.stats.Rejected++
			return BandView{}, ErrBandStaged
		}
		delete(row.staged, level)
		m.stats.StagedBands--
		row.stagedCount--
	}
	if m.stats.StagedBands >= m.cfg.MaxStageWindow {
		m.stats.Rejected++
		return BandView{}, ErrStageWindowFull
	}

	band := &BandView{
		TextureID:  row.view.TextureID,
		Level:      level,
		Epoch:      ticket.Epoch,
		Generation: ticket.Generation,
	}
	row.staged[level] = band
	row.stagedCount++
	m.stats.StagedBands++
	m.stats.Staged++
	return *band, nil
}

// StageChain stages every level up to the lease target level and reports how
// many new bands entered the staging window.
func (m *MipResidencyLedger) StageChain(ticket ViewTicket) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[ticket.TextureID]
	if !ok {
		m.stats.Rejected++
		return 0, ErrTextureUnbound
	}
	if !m.validTicket(row, ticket) {
		m.stats.Rejected++
		return 0, ErrLeaseStale
	}

	required := 0
	for level := 0; level <= row.view.TargetLevel; level++ {
		if band, ok := row.resident[level]; ok && m.currentBand(row, level, band) {
			continue
		}
		if band, ok := row.staged[level]; ok &&
			row.stagedEpoch == m.epoch &&
			band.Generation == row.view.Generation {
			continue
		}
		required++
	}
	if required == 0 {
		return 0, nil
	}
	if required > m.cfg.MaxStageWindow-m.stats.StagedBands {
		m.stats.Rejected++
		return 0, ErrStageWindowFull
	}

	m.prepareStaged(row)
	for level := 0; level <= row.view.TargetLevel; level++ {
		if band, ok := row.resident[level]; ok && m.currentBand(row, level, band) {
			continue
		}
		if band, ok := row.staged[level]; ok &&
			band.Generation == row.view.Generation {
			continue
		}
		if _, ok := row.staged[level]; ok {
			delete(row.staged, level)
			m.stats.StagedBands--
			row.stagedCount--
		}

		band := &BandView{
			TextureID:  row.view.TextureID,
			Level:      level,
			Epoch:      ticket.Epoch,
			Generation: ticket.Generation,
		}
		row.staged[level] = band
		row.stagedCount++
		m.stats.StagedBands++
		m.stats.Staged++
	}
	return required, nil
}

// PromoteStaged promotes one staged band into the resident table, charging its
// bytes against the resident budget.
func (m *MipResidencyLedger) PromoteStaged(ticket ViewTicket, level int, bytes int64) (BandView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[ticket.TextureID]
	if !ok {
		m.stats.Rejected++
		return BandView{}, ErrTextureUnbound
	}
	if !m.validTicket(row, ticket) {
		m.stats.Rejected++
		return BandView{}, ErrLeaseStale
	}
	if level < 0 || level >= row.view.MipLevels || level > row.view.TargetLevel {
		m.stats.Rejected++
		return BandView{}, ErrBandRange
	}

	band, ok := row.staged[level]
	if !ok || row.stagedEpoch != m.epoch ||
		band.Generation != row.view.Generation {
		m.stats.Rejected++
		return BandView{}, ErrBandUnstaged
	}
	if bytes <= 0 {
		m.stats.Rejected++
		return BandView{}, ErrInvalidArgument
	}

	var staleBytes int64
	if old, exists := row.resident[level]; exists {
		if m.currentBand(row, level, old) {
			m.stats.Rejected++
			return BandView{}, ErrBandStaged
		}
		staleBytes = old.Bytes
	}
	baseBytes := m.stats.ResidentBytes - staleBytes
	if baseBytes < 0 || bytes > m.cfg.MaxResidentBytes-baseBytes {
		m.stats.Rejected++
		return BandView{}, ErrResidencyBudget
	}

	if staleBytes != 0 {
		m.takeResident(row, level)
	}

	delete(row.staged, level)
	row.stagedCount--
	m.stats.StagedBands--

	if row.resident == nil {
		row.resident = make(map[int]*BandView)
	}
	resident := &BandView{
		TextureID:  row.view.TextureID,
		Level:      level,
		Bytes:      bytes,
		Epoch:      ticket.Epoch,
		Generation: ticket.Generation,
		Resident:   true,
	}
	row.resident[level] = resident
	m.stats.ResidentBytes += bytes
	m.stats.Promoted++
	return *resident, nil
}

// DropStaged releases one staged band without making it resident.
func (m *MipResidencyLedger) DropStaged(ticket ViewTicket, level int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, ok := m.textures[ticket.TextureID]
	if !ok {
		m.stats.Rejected++
		return ErrTextureUnbound
	}
	if !m.validTicket(row, ticket) {
		m.stats.Rejected++
		return ErrLeaseStale
	}
	if level < 0 || level >= row.view.MipLevels || level > row.view.TargetLevel {
		m.stats.Rejected++
		return ErrBandRange
	}

	band, ok := row.staged[level]
	if !ok || row.stagedEpoch != m.epoch ||
		band.Generation != row.view.Generation {
		m.stats.Rejected++
		return ErrBandUnstaged
	}
	delete(row.staged, level)
	row.stagedCount--
	m.stats.StagedBands--
	return nil
}

// StagedCount reports how many bands wait in the staging window.
func (m *MipResidencyLedger) StagedCount() int {
	m.mu.Lock()
	count := m.stats.StagedBands
	m.mu.Unlock()
	return count
}

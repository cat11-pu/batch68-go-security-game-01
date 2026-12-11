package task

// AddBand inserts one luma band into the draft band table of a color space.
// StartCode and EndCode are inclusive, must lie inside 0..1023 and must not
// overlap a registered band; adjacent bands are allowed. The gain must lie
// inside 0..2000000 parts per million. A band insertion unseals the space.
func (g *GamutBandRemap) AddBand(id string, startCode, endCode, gainPPM int) (BandView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return BandView{}, g.reject(ErrSpaceMissing)
	}
	if startCode < minCodeValue || endCode > maxCodeValue || startCode > endCode ||
		gainPPM < minGainPPM || gainPPM > maxGainPPM {
		return BandView{}, g.reject(ErrInvalidArgument)
	}
	if len(entry.bands) >= g.cfg.MaxBands {
		return BandView{}, g.reject(ErrBandCap)
	}
	idx := entry.bandIndex(startCode)
	if idx < len(entry.bands) && entry.bands[idx].StartCode <= endCode {
		return BandView{}, g.reject(ErrBandOverlap)
	}
	if idx > 0 && entry.bands[idx-1].EndCode >= startCode {
		return BandView{}, g.reject(ErrBandOverlap)
	}
	band := BandView{StartCode: startCode, EndCode: endCode, GainPPM: gainPPM}
	entry.bands = append(entry.bands, BandView{})
	copy(entry.bands[idx+1:], entry.bands[idx:])
	entry.bands[idx] = band
	entry.markDraft()
	g.stats.Bands++
	return entry.projectBand(band), nil
}

// RemoveBand drops the band that starts at startCode and unseals the space.
func (g *GamutBandRemap) RemoveBand(id string, startCode int) (SpaceView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return SpaceView{}, g.reject(ErrSpaceMissing)
	}
	idx := entry.bandIndex(startCode)
	if idx >= len(entry.bands) || entry.bands[idx].StartCode != startCode {
		return SpaceView{}, g.reject(ErrBandMissing)
	}
	entry.bands = append(entry.bands[:idx], entry.bands[idx+1:]...)
	entry.markDraft()
	g.stats.Bands--
	return entry.publicView(), nil
}

// SetGain replaces the gain of the band that starts at startCode and unseals
// the space. The gain must lie inside 0..2000000 parts per million.
func (g *GamutBandRemap) SetGain(id string, startCode, gainPPM int) (BandView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return BandView{}, g.reject(ErrSpaceMissing)
	}
	if gainPPM < minGainPPM || gainPPM > maxGainPPM {
		return BandView{}, g.reject(ErrInvalidArgument)
	}
	idx := entry.bandIndex(startCode)
	if idx >= len(entry.bands) || entry.bands[idx].StartCode != startCode {
		return BandView{}, g.reject(ErrBandMissing)
	}
	entry.bands[idx].GainPPM = gainPPM
	entry.markDraft()
	return entry.projectBand(entry.bands[idx]), nil
}

// BandAt reports the band that starts at startCode.
func (g *GamutBandRemap) BandAt(id string, startCode int) (BandView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return BandView{}, false
	}
	idx := entry.bandIndex(startCode)
	if idx >= len(entry.bands) || entry.bands[idx].StartCode != startCode {
		return BandView{}, false
	}
	return entry.projectBand(entry.bands[idx]), true
}

// Bands reports every band of one color space ordered by start code.
func (g *GamutBandRemap) Bands(id string) []BandView {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return nil
	}
	out := make([]BandView, len(entry.bands))
	for i, band := range entry.bands {
		out[i] = entry.projectBand(band)
	}
	return out
}

// SealRevision freezes the current band table under the next revision. A space
// without bands cannot be sealed and an already sealed space is rejected. The
// revision pixel budget starts at zero.
func (g *GamutBandRemap) SealRevision(id string) (SpaceView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return SpaceView{}, g.reject(ErrSpaceMissing)
	}
	if entry.view.Sealed {
		return SpaceView{}, g.reject(ErrAlreadySealed)
	}
	if len(entry.bands) == 0 {
		return SpaceView{}, g.reject(ErrBandEmpty)
	}
	entry.view.Revision++
	entry.view.Sealed = true
	entry.view.Pixels = 0
	g.stats.Seals++
	return entry.publicView(), nil
}

// Revision reports the last sealed revision of one color space.
func (g *GamutBandRemap) Revision(id string) (uint64, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return 0, false
	}
	return entry.view.Revision, true
}

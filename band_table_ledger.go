package task

// AddBand inserts one luma band into the draft band table of a color space.
// StartCode and EndCode are inclusive, must lie inside 0..1023 and must not
// overlap a registered band; adjacent bands are allowed. The gain must lie
// inside 0..2000000 parts per million. A band insertion unseals the space.
func (g *GamutBandRemap) AddBand(id string, startCode, endCode, gainPPM int) (BandView, error) {
	return BandView{}, errNotImplemented
}

// RemoveBand drops the band that starts at startCode and unseals the space.
func (g *GamutBandRemap) RemoveBand(id string, startCode int) (SpaceView, error) {
	return SpaceView{}, errNotImplemented
}

// SetGain replaces the gain of the band that starts at startCode and unseals
// the space. The gain must lie inside 0..2000000 parts per million.
func (g *GamutBandRemap) SetGain(id string, startCode, gainPPM int) (BandView, error) {
	return BandView{}, errNotImplemented
}

// BandAt reports the band that starts at startCode.
func (g *GamutBandRemap) BandAt(id string, startCode int) (BandView, bool) {
	return BandView{}, false
}

// Bands reports every band of one color space ordered by start code.
func (g *GamutBandRemap) Bands(id string) []BandView {
	return nil
}

// SealRevision freezes the current band table under the next revision. A space
// without bands cannot be sealed and an already sealed space is rejected. The
// revision pixel budget starts at zero.
func (g *GamutBandRemap) SealRevision(id string) (SpaceView, error) {
	return SpaceView{}, errNotImplemented
}

// Revision reports the last sealed revision of one color space.
func (g *GamutBandRemap) Revision(id string) (uint64, bool) {
	return 0, false
}

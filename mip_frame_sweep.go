package task

// SweepFrame advances the camera frame and evicts bands outside the current
// view or over the resident budget. It reports how many bands were released.
func (m *MipResidencyLedger) SweepFrame(epoch uint64) (int, error) {
	return 0, errNotImplemented
}

// EvictBand releases one resident band and credits its bytes back.
func (m *MipResidencyLedger) EvictBand(id string, level int) (BandView, error) {
	return BandView{}, errNotImplemented
}

// SetClass changes the stream class that orders one texture during eviction.
func (m *MipResidencyLedger) SetClass(id string, class int) (TextureView, error) {
	return TextureView{}, errNotImplemented
}

// RebindGeneration advances one texture to a new streaming generation. Older
// view leases become stale and old-generation bands await the next sweep.
func (m *MipResidencyLedger) RebindGeneration(id string, generation uint64) (TextureView, error) {
	return TextureView{}, errNotImplemented
}

// ResidentBand returns one resident band.
func (m *MipResidencyLedger) ResidentBand(id string, level int) (BandView, bool) {
	return BandView{}, false
}

// ResidentBytes reports the bytes held by resident bands.
func (m *MipResidencyLedger) ResidentBytes() int64 {
	return 0
}

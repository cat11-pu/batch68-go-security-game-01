package task

// StageTap stages one source-to-target gain on a draft preset.
func (b *FoldBoard) StageTap(id string, source, target, gainPPM int) (TapView, error) {
	return TapView{}, errNotImplemented
}

// ClearTap removes one staged tap from a draft preset.
func (b *FoldBoard) ClearTap(id string, source, target int) (PresetView, error) {
	return PresetView{}, errNotImplemented
}

// TapInfo returns one staged tap.
func (b *FoldBoard) TapInfo(id string, source, target int) (TapView, bool) {
	return TapView{}, false
}

// TapCount reports how many taps one preset stages.
func (b *FoldBoard) TapCount(id string) (int, bool) {
	return 0, false
}

// SealPreset locks the draft generation and computes the per-target trims.
func (b *FoldBoard) SealPreset(id string) (PresetView, error) {
	return PresetView{}, errNotImplemented
}

// ReopenPreset starts a new draft generation that inherits the sealed taps.
func (b *FoldBoard) ReopenPreset(id string) (PresetView, error) {
	return PresetView{}, errNotImplemented
}

// RenderBlock renders frames through the sealed matrix of one generation.
func (b *FoldBoard) RenderBlock(id string, generation uint64, frames int) (RenderView, error) {
	return RenderView{}, errNotImplemented
}

// Trim reports the sealed trim of one target channel.
func (b *FoldBoard) Trim(id string, target int) (int, bool) {
	return 0, false
}

// SetMasterGain sets the master gain of a draft preset.
func (b *FoldBoard) SetMasterGain(id string, gainPPM int) (PresetView, error) {
	return PresetView{}, errNotImplemented
}

// MasterGain reports the master gain of one preset.
func (b *FoldBoard) MasterGain(id string) (int, bool) {
	return 0, false
}

// SetClamp caps the trim computed for one target channel during the next seal.
func (b *FoldBoard) SetClamp(id string, target, clampPPM int) (PresetView, error) {
	return PresetView{}, errNotImplemented
}

// Clamp reports the trim cap of one target channel.
func (b *FoldBoard) Clamp(id string, target int) (int, bool) {
	return 0, false
}

// Generation reports the current generation of one preset.
func (b *FoldBoard) Generation(id string) (uint64, bool) {
	return 0, false
}

// ChannelSpan reports the source and target channel counts of one preset.
func (b *FoldBoard) ChannelSpan(id string) (int, int, bool) {
	return 0, 0, false
}

// InheritedCount reports how many taps of one preset came from older
// generations.
func (b *FoldBoard) InheritedCount(id string) (int, bool) {
	return 0, false
}

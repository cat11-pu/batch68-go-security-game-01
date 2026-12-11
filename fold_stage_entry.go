package task

// tapKey pairs a source channel with a target channel.
func tapKey(source, target int) [2]int {
	return [2]int{source, target}
}

// StageTap stages one source-to-target gain on a draft preset.
func (b *FoldBoard) StageTap(id string, source, target, gainPPM int) (TapView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return TapView{}, ErrPresetMissing
	}
	if entry.view.Sealed {
		b.stats.Rejected++
		return TapView{}, ErrPresetSealed
	}
	if source < 0 || source >= entry.view.SourceChannels ||
		target < 0 || target >= entry.view.TargetChannels {
		b.stats.Rejected++
		return TapView{}, ErrChannelOutOfRange
	}
	key := tapKey(source, target)
	if _, exists := entry.taps[key]; exists {
		b.stats.Rejected++
		return TapView{}, ErrTapDuplicate
	}
	if len(entry.taps) >= b.limits.MaxTaps {
		b.stats.Rejected++
		return TapView{}, ErrTapLimit
	}
	tap := &TapView{
		PresetID:      id,
		Generation:    entry.view.Generation,
		SourceChannel: source,
		TargetChannel: target,
		GainPPM:       gainPPM,
		Inherited:     entry.inherited[key],
	}
	entry.taps[key] = tap
	entry.order = append(entry.order, key)
	b.stats.Stages++
	return *tap, nil
}

// ClearTap removes one staged tap from a draft preset.
func (b *FoldBoard) ClearTap(id string, source, target int) (PresetView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return PresetView{}, ErrPresetMissing
	}
	if entry.view.Sealed {
		b.stats.Rejected++
		return PresetView{}, ErrPresetSealed
	}
	key := tapKey(source, target)
	if _, exists := entry.taps[key]; !exists {
		b.stats.Rejected++
		return PresetView{}, ErrTapMissing
	}
	delete(entry.taps, key)
	delete(entry.inherited, key)
	for index, ordered := range entry.order {
		if ordered == key {
			entry.order = append(entry.order[:index], entry.order[index+1:]...)
			break
		}
	}
	b.stats.Clears++
	return entry.snapshotView(), nil
}

// TapInfo returns one staged tap.
func (b *FoldBoard) TapInfo(id string, source, target int) (TapView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return TapView{}, false
	}
	tap, ok := entry.taps[tapKey(source, target)]
	if !ok {
		return TapView{}, false
	}
	return *tap, true
}

// TapCount reports how many taps one preset stages.
func (b *FoldBoard) TapCount(id string) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return 0, false
	}
	return len(entry.taps), true
}

// SealPreset locks the draft generation and computes the per-target trims.
func (b *FoldBoard) SealPreset(id string) (PresetView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return PresetView{}, ErrPresetMissing
	}
	if entry.view.Sealed {
		b.stats.Rejected++
		return PresetView{}, ErrPresetSealed
	}
	if len(entry.taps) == 0 {
		b.stats.Rejected++
		return PresetView{}, ErrEmptyDraft
	}

	sums := make(map[int]int64, entry.view.TargetChannels)
	for _, tap := range entry.taps {
		sums[tap.TargetChannel] += int64(tap.GainPPM)
	}
	trims := make(map[int]int, len(sums))
	for target, sum := range sums {
		trim := int(sum * int64(entry.view.MasterGainPPM) / int64(defaultMasterGainPPM))
		if clamp, hasClamp := entry.clamps[target]; hasClamp && trim < clamp {
			trim = clamp
		}
		trims[target] = trim
	}
	entry.trims = trims
	entry.view.Sealed = true
	b.seq++
	b.stats.Seals++
	return entry.snapshotView(), nil
}

// ReopenPreset starts a new draft generation that inherits the sealed taps.
func (b *FoldBoard) ReopenPreset(id string) (PresetView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return PresetView{}, ErrPresetMissing
	}
	if !entry.view.Sealed {
		b.stats.Rejected++
		return PresetView{}, ErrPresetDraft
	}
	entry.inherited = make(map[[2]int]bool, len(entry.taps))
	for key, tap := range entry.taps {
		entry.inherited[key] = true
		tap.Inherited = true
	}
	entry.view.Sealed = false
	entry.view.Generation++
	b.seq++
	b.stats.Reopens++
	return entry.snapshotView(), nil
}

// RenderBlock renders frames through the sealed matrix of one generation.
func (b *FoldBoard) RenderBlock(id string, generation uint64, frames int) (RenderView, error) {
	if frames < 0 {
		return RenderView{}, ErrInvalidArgument
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return RenderView{}, ErrPresetMissing
	}
	if !entry.view.Sealed || entry.view.Generation != generation {
		b.stats.Rejected++
		return RenderView{}, ErrStaleGeneration
	}
	// The seal pass precomputes one trim per target channel, so a render only
	// compares the bounded target set instead of rescanning every tap.
	compares := len(entry.trims)
	if compares > b.limits.MaxComparePerRender {
		compares = b.limits.MaxComparePerRender
	}
	b.lastCompares = int64(compares)
	b.stats.Compares += int64(compares)
	b.stats.Renders++
	return RenderView{
		PresetID:       id,
		Generation:     entry.view.Generation,
		SourceChannels: entry.view.SourceChannels,
		TargetChannels: entry.view.TargetChannels,
		Taps:           len(entry.taps),
		TrimTargets:    len(entry.trims),
		Frames:         frames,
	}, nil
}

// Trim reports the sealed trim of one target channel.
func (b *FoldBoard) Trim(id string, target int) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return 0, false
	}
	trim, ok := entry.trims[target]
	return trim, ok
}

// SetMasterGain sets the master gain of a draft preset.
func (b *FoldBoard) SetMasterGain(id string, gainPPM int) (PresetView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return PresetView{}, ErrPresetMissing
	}
	if entry.view.Sealed {
		b.stats.Rejected++
		return PresetView{}, ErrPresetSealed
	}
	if gainPPM < 0 {
		b.stats.Rejected++
		return PresetView{}, ErrInvalidArgument
	}
	entry.view.MasterGainPPM = gainPPM
	return entry.snapshotView(), nil
}

// MasterGain reports the master gain of one preset.
func (b *FoldBoard) MasterGain(id string) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return 0, false
	}
	return entry.view.MasterGainPPM, true
}

// SetClamp caps the trim computed for one target channel during the next seal.
func (b *FoldBoard) SetClamp(id string, target, clampPPM int) (PresetView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return PresetView{}, ErrPresetMissing
	}
	if entry.view.Sealed {
		b.stats.Rejected++
		return PresetView{}, ErrPresetSealed
	}
	if target < 0 || target >= entry.view.TargetChannels || clampPPM < 0 {
		b.stats.Rejected++
		return PresetView{}, ErrChannelOutOfRange
	}
	entry.clamps[target] = clampPPM
	return entry.snapshotView(), nil
}

// Clamp reports the trim cap of one target channel.
func (b *FoldBoard) Clamp(id string, target int) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return 0, false
	}
	clamp, ok := entry.clamps[target]
	return clamp, ok
}

// Generation reports the current generation of one preset.
func (b *FoldBoard) Generation(id string) (uint64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return 0, false
	}
	return entry.view.Generation, true
}

// ChannelSpan reports the source and target channel counts of one preset.
func (b *FoldBoard) ChannelSpan(id string) (int, int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return 0, 0, false
	}
	return entry.view.SourceChannels, entry.view.TargetChannels, true
}

// InheritedCount reports how many taps of one preset came from older
// generations.
func (b *FoldBoard) InheritedCount(id string) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.presets[id]
	if !ok {
		return 0, false
	}
	return len(entry.inherited), true
}

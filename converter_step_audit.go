package task

import "sort"

const ppmScale int64 = 1_000_000

func converterViewLocked(row *converterRow) ConverterView {
	view := row.view
	view.Pending = row.pending != nil
	return view
}

// calculateStepFrames applies the base PPM ratio and the signed source drift
// with deterministic integer fixed-point arithmetic. The returned slip is the
// signed difference from the drift-free base output.
func calculateStepFrames(inputFrames, baseRatioPPM, driftPPM int) (outputFrames, slip int) {
	baseOutput := int64(inputFrames) * int64(baseRatioPPM) / ppmScale
	effectiveRatio := int64(baseRatioPPM) + int64(driftPPM)
	effectiveOutput := int64(inputFrames) * effectiveRatio / ppmScale
	outputFrames = int(effectiveOutput)
	slip = outputFrames - int(baseOutput)
	return outputFrames, slip
}

func removeDomainEdge(edges []domainEdge, converterID string) []domainEdge {
	for index, edge := range edges {
		if edge.converterID == converterID {
			return append(edges[:index], edges[index+1:]...)
		}
	}
	return edges
}

// BindConverter binds one converter from a source domain to a sink domain at a
// base ratio. The converter graph must stay acyclic and the ratio must fall
// inside the accepted range.
func (b *RateBridge) BindConverter(converterID, sourceDomain, sinkDomain string, baseRatioPPM int) (ConverterView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if converterID == "" {
		return ConverterView{}, ErrInvalidArgument
	}
	if _, exists := b.converters[converterID]; exists {
		b.stats.Rejected++
		return ConverterView{}, ErrConverterExists
	}
	if baseRatioPPM < minRatioPPM || baseRatioPPM > maxRatioPPM {
		b.stats.Rejected++
		return ConverterView{}, ErrRatioOutOfRange
	}

	source, sourceExists := b.domains[sourceDomain]
	if !sourceExists {
		b.stats.Rejected++
		return ConverterView{}, ErrDomainMissing
	}
	sink, sinkExists := b.domains[sinkDomain]
	if !sinkExists {
		b.stats.Rejected++
		return ConverterView{}, ErrDomainMissing
	}
	if sourceDomain == sinkDomain {
		b.stats.Rejected++
		return ConverterView{}, ErrConverterCycle
	}
	if len(b.converters) >= b.limits.MaxConverters {
		b.stats.Rejected++
		return ConverterView{}, ErrConverterCapacity
	}
	if b.hasPathLocked(sinkDomain, sourceDomain) {
		b.stats.Rejected++
		return ConverterView{}, ErrConverterCycle
	}

	row := &converterRow{view: ConverterView{
		ConverterID:  converterID,
		SourceDomain: sourceDomain,
		SinkDomain:   sinkDomain,
		BaseRatioPPM: baseRatioPPM,
		Epoch:        source.view.Epoch,
	}}
	b.converters[converterID] = row

	source.view.Converters++
	sink.view.Converters++
	source.edges = append(source.edges, domainEdge{
		converterID: converterID,
		sinkDomain:  sinkDomain,
	})

	b.stats.Binds++
	return converterViewLocked(row), nil
}

// UnbindConverter drops one converter and any pending step it holds.
func (b *RateBridge) UnbindConverter(converterID string) (ConverterView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.converters[converterID]
	if !exists {
		b.stats.Rejected++
		return ConverterView{}, ErrConverterMissing
	}

	view := converterViewLocked(row)
	if source, ok := b.domains[row.view.SourceDomain]; ok {
		source.edges = removeDomainEdge(source.edges, converterID)
		if source.view.Converters > 0 {
			source.view.Converters--
		}
	}
	if sink, ok := b.domains[row.view.SinkDomain]; ok {
		if sink.view.Converters > 0 {
			sink.view.Converters--
		}
	}

	row.pending = nil
	row.view.Pending = false
	delete(b.converters, converterID)
	b.stats.Unbinds++
	return view, nil
}

// ConverterInfo reports the public view of one converter.
func (b *RateBridge) ConverterInfo(converterID string) (ConverterView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.converters[converterID]
	if !exists {
		return ConverterView{}, false
	}
	return converterViewLocked(row), true
}

// ListConverters reports every converter ordered by identifier.
func (b *RateBridge) ListConverters() []ConverterView {
	b.mu.Lock()
	defer b.mu.Unlock()

	ids := make([]string, 0, len(b.converters))
	for id := range b.converters {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	views := make([]ConverterView, 0, len(ids))
	for _, id := range ids {
		views = append(views, converterViewLocked(b.converters[id]))
	}
	return views
}

// SetRatio changes the base ratio of one converter while no step is pending.
func (b *RateBridge) SetRatio(converterID string, ratioPPM int) (ConverterView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.converters[converterID]
	if !exists {
		b.stats.Rejected++
		return ConverterView{}, ErrConverterMissing
	}
	if row.pending != nil {
		b.stats.Rejected++
		return ConverterView{}, ErrStepPending
	}
	if ratioPPM < minRatioPPM || ratioPPM > maxRatioPPM {
		b.stats.Rejected++
		return ConverterView{}, ErrRatioOutOfRange
	}

	row.view.BaseRatioPPM = ratioPPM
	return converterViewLocked(row), nil
}

// StepConverter produces one pending output frame count at the converter ratio
// and the current drift of the source domain. The result is not committed
// until it settles. The direct identifier lookup inspects one converter record.
func (b *RateBridge) StepConverter(converterID string, block, inputFrames int) (StepView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.converters[converterID]
	if !exists {
		b.stats.Rejected++
		return StepView{}, ErrConverterMissing
	}
	if row.pending != nil {
		b.stats.Rejected++
		return StepView{}, ErrStepPending
	}
	if block <= row.lastBlock {
		b.stats.Rejected++
		return StepView{}, ErrBlockRewind
	}
	if inputFrames <= 0 {
		b.stats.Rejected++
		return StepView{}, ErrFramesInvalid
	}

	source, exists := b.domains[row.view.SourceDomain]
	if !exists {
		b.stats.Rejected++
		return StepView{}, ErrDomainMissing
	}

	outputFrames, slip := calculateStepFrames(
		inputFrames,
		row.view.BaseRatioPPM,
		source.view.DriftPPM,
	)
	step := StepView{
		ConverterID:  converterID,
		Block:        block,
		InputFrames:  inputFrames,
		OutputFrames: outputFrames,
		RatioPPM:     row.view.BaseRatioPPM,
		DriftPPM:     source.view.DriftPPM,
		Slip:         slip,
		Epoch:        source.view.Epoch,
	}

	row.pending = &step
	row.lastBlock = block
	row.view.Pending = true
	row.view.Epoch = source.view.Epoch

	b.stats.Steps++
	b.stats.Compares++
	return step, nil
}

// SettleConverter commits one pending step into the slip ledger. A step whose
// source domain has moved to another epoch is rejected and discarded.
func (b *RateBridge) SettleConverter(converterID string, block int) (StepView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.converters[converterID]
	if !exists {
		b.stats.Rejected++
		return StepView{}, ErrConverterMissing
	}
	if row.pending == nil {
		b.stats.Rejected++
		return StepView{}, ErrStepMissing
	}

	source, exists := b.domains[row.view.SourceDomain]
	if !exists {
		b.stats.Rejected++
		return StepView{}, ErrDomainMissing
	}
	if row.pending.Epoch != source.view.Epoch {
		row.pending = nil
		row.view.Pending = false
		b.stats.Rejected++
		return StepView{}, ErrEpochStale
	}

	settled := *row.pending
	settled.Block = block
	row.pending = nil
	row.view.Pending = false
	row.lastBlock = block

	slipMagnitude := absoluteInt64(settled.Slip)
	row.view.Slipped += slipMagnitude
	b.stats.Settles++
	b.stats.Slips += slipMagnitude
	return settled, nil
}

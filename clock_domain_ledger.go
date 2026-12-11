package task

// AnchorDomain resets the measured drift of one clock domain at a block and
// discards pending converter steps sourced from that domain.
func (b *RateBridge) AnchorDomain(id string, block int) (DomainView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	domain, exists := b.domains[id]
	if !exists {
		return DomainView{}, ErrDomainMissing
	}

	for _, converter := range b.converters {
		if converter.view.SourceDomain == id && converter.pending != nil {
			converter.pending = nil
		}
	}

	domain.view.DriftPPM = 0
	domain.view.AnchoredBlock = block
	b.stats.Anchors++
	return domain.view, nil
}

// MeasureDrift records the measured drift of one clock domain in parts per
// million. Both signs are bounded by the configured absolute limit.
func (b *RateBridge) MeasureDrift(id string, driftPPM int) (DomainView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	domain, exists := b.domains[id]
	if !exists {
		return DomainView{}, ErrDomainMissing
	}
	if absoluteInt64(driftPPM) > int64(b.limits.MaxDriftPPM) {
		b.stats.Rejected++
		return DomainView{}, ErrDriftOutOfRange
	}

	domain.view.DriftPPM = driftPPM
	b.stats.Drifts++
	return domain.view, nil
}

// AdvanceEpoch moves one clock domain to a newer epoch. Pending steps that
// were produced under the old epoch remain recorded until settlement and are
// then rejected and discarded.
func (b *RateBridge) AdvanceEpoch(id string, epoch uint64) (DomainView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	domain, exists := b.domains[id]
	if !exists {
		return DomainView{}, ErrDomainMissing
	}
	if epoch <= domain.view.Epoch {
		b.stats.Rejected++
		return DomainView{}, ErrEpochStale
	}

	domain.view.Epoch = epoch
	b.stats.Epochs++
	return domain.view, nil
}

// Stats reports the counters and live gauges of the bridge.
func (b *RateBridge) Stats() BridgeStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.statsSnapshotLocked()
}

func (b *RateBridge) statsSnapshotLocked() BridgeStats {
	stats := b.stats
	stats.Domains = len(b.domains)
	stats.Converters = len(b.converters)
	stats.Active = len(b.converters)
	stats.Pending = 0
	for _, converter := range b.converters {
		if converter.pending != nil {
			stats.Pending++
		}
	}
	return stats
}

// PendingSteps reports how many converters hold a step that has not settled.
func (b *RateBridge) PendingSteps() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	pending := 0
	for _, converter := range b.converters {
		if converter.pending != nil {
			pending++
		}
	}
	return pending
}

// Reset returns the bridge to an empty state with the current bounds.
func (b *RateBridge) Reset() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.domains = make(map[string]*domainRow)
	b.converters = make(map[string]*converterRow)
	b.stats = BridgeStats{}
	return nil
}

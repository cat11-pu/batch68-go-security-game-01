package task

// BindConverter binds one converter from a source domain to a sink domain at a
// base ratio. The converter graph must stay acyclic and the ratio must fall
// inside the accepted range.
func (b *RateBridge) BindConverter(converterID, sourceDomain, sinkDomain string, baseRatioPPM int) (ConverterView, error) {
	return ConverterView{}, errNotImplemented
}

// UnbindConverter drops one converter and any pending step it holds.
func (b *RateBridge) UnbindConverter(converterID string) (ConverterView, error) {
	return ConverterView{}, errNotImplemented
}

// ConverterInfo reports the public view of one converter.
func (b *RateBridge) ConverterInfo(converterID string) (ConverterView, bool) {
	return ConverterView{}, false
}

// ListConverters reports every converter ordered by identifier.
func (b *RateBridge) ListConverters() []ConverterView {
	return nil
}

// SetRatio changes the base ratio of one converter while no step is pending.
func (b *RateBridge) SetRatio(converterID string, ratioPPM int) (ConverterView, error) {
	return ConverterView{}, errNotImplemented
}

// StepConverter produces one pending output frame count at the converter ratio
// and the current drift of the source domain. The result is not committed
// until it settles.
func (b *RateBridge) StepConverter(converterID string, block, inputFrames int) (StepView, error) {
	return StepView{}, errNotImplemented
}

// SettleConverter commits one pending step into the slip ledger. A step whose
// source domain has moved to another epoch is rejected.
func (b *RateBridge) SettleConverter(converterID string, block int) (StepView, error) {
	return StepView{}, errNotImplemented
}

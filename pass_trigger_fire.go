package task

// AddTrigger schedules one trigger point at a sample offset inside the current
// loop pass. The trigger must carry the track's current pass and stay inside
// the loop length.
func (c *TriggerChain) AddTrigger(id string, trigger string, atSample int64, patch, gainPPM int, pass uint64) (TriggerView, error) {
	return TriggerView{}, errNotImplemented
}

// RemoveTrigger drops one pending trigger from a track.
func (c *TriggerChain) RemoveTrigger(id string, trigger string) (TriggerView, error) {
	return TriggerView{}, errNotImplemented
}

// TriggerInfo reports one trigger of one track.
func (c *TriggerChain) TriggerInfo(id string, trigger string) (TriggerView, bool) {
	return TriggerView{}, false
}

// Triggers reports every trigger of one track ordered by sample offset and
// identifier.
func (c *TriggerChain) Triggers(id string) ([]TriggerView, error) {
	return nil, errNotImplemented
}

// AdvanceSamples fires due triggers up to the per-pass budget. Triggers beyond
// the budget stay pending for a later advance.
func (c *TriggerChain) AdvanceSamples(id string, sample int64) (AdvanceView, error) {
	return AdvanceView{}, errNotImplemented
}

// WrapLoop retires every trigger of the current pass and moves the track to
// the next pass. Retired triggers no longer sound or hold voices.
func (c *TriggerChain) WrapLoop(id string, pass uint64) (TrackView, error) {
	return TrackView{}, errNotImplemented
}

// SetVoiceCount changes the voice pool of one track.
func (c *TriggerChain) SetVoiceCount(id string, voices int) (TrackView, error) {
	return TrackView{}, errNotImplemented
}

// StealVoice takes one busy voice away from its trigger and marks the trigger
// stolen.
func (c *TriggerChain) StealVoice(id string, voice int) (TriggerView, error) {
	return TriggerView{}, errNotImplemented
}

// ClearPass releases every trigger of one pass and frees the voices they hold.
func (c *TriggerChain) ClearPass(id string, pass uint64) (int, error) {
	return 0, errNotImplemented
}

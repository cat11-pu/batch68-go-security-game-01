package task

import "sort"

// AddTrigger schedules one trigger point at a sample offset inside the current
// loop pass. The trigger must carry the track's current pass and stay inside
// the loop length.
func (c *TriggerChain) AddTrigger(id string, trigger string, atSample int64, patch, gainPPM int, pass uint64) (TriggerView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	track, ok := c.tracks[id]
	if !ok {
		c.stats.Rejected++
		return TriggerView{}, ErrTrackMissing
	}
	if pass != track.view.Pass {
		c.stats.Rejected++
		return TriggerView{}, ErrPassStale
	}
	if atSample < 0 || atSample >= track.view.LoopSamples {
		c.stats.Rejected++
		return TriggerView{}, ErrAtSampleOutOfRange
	}
	if _, exists := track.triggers[trigger]; exists {
		c.stats.Rejected++
		return TriggerView{}, ErrTriggerExists
	}
	if len(track.triggers) >= c.cfg.MaxTriggers {
		c.stats.Rejected++
		return TriggerView{}, ErrTriggerCap
	}

	created := &TriggerView{
		TrackID:   id,
		TriggerID: trigger,
		AtSample:  atSample,
		Pass:      pass,
		Patch:     patch,
		GainPPM:   gainPPM,
		Voice:     -1,
		State:     TriggerPending,
		FiredAt:   0,
	}
	track.triggers[trigger] = created
	track.view.Triggers = len(track.triggers)
	track.view.Pending++
	track.orderDirty = true
	c.stats.Adds++
	return *created, nil
}

// RemoveTrigger drops one pending trigger from a track.
func (c *TriggerChain) RemoveTrigger(id string, trigger string) (TriggerView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	track, ok := c.tracks[id]
	if !ok {
		c.stats.Rejected++
		return TriggerView{}, ErrTrackMissing
	}
	removed, ok := track.triggers[trigger]
	if !ok || removed.State != TriggerPending {
		c.stats.Rejected++
		return TriggerView{}, ErrTriggerMissing
	}

	copy := *removed
	delete(track.triggers, trigger)
	track.view.Triggers = len(track.triggers)
	track.view.Pending--
	track.orderDirty = true
	for index, queued := range track.dueQueue {
		if queued == removed {
			track.dueQueue = append(track.dueQueue[:index], track.dueQueue[index+1:]...)
			break
		}
	}
	c.stats.Removes++
	return copy, nil
}

// TriggerInfo reports one trigger of one track.
func (c *TriggerChain) TriggerInfo(id string, trigger string) (TriggerView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	track, ok := c.tracks[id]
	if !ok {
		return TriggerView{}, false
	}
	info, ok := track.triggers[trigger]
	if !ok {
		return TriggerView{}, false
	}
	return *info, true
}

// Triggers reports every trigger of one track ordered by sample offset and
// identifier.
func (c *TriggerChain) Triggers(id string) ([]TriggerView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	track, ok := c.tracks[id]
	if !ok {
		return nil, ErrTrackMissing
	}
	listed := make([]TriggerView, 0, len(track.triggers))
	for _, info := range track.triggers {
		listed = append(listed, *info)
	}
	sort.Slice(listed, func(i, j int) bool {
		if listed[i].AtSample != listed[j].AtSample {
			return listed[i].AtSample < listed[j].AtSample
		}
		return listed[i].TriggerID < listed[j].TriggerID
	})
	return listed, nil
}

// fireOneLocked marks one queued trigger as fired at the advance sample and
// binds it to a voice, preempting the earliest sounding voice if needed.
func (t *trackEntry) fireOneLocked(c *TriggerChain, trigger *TriggerView, atSample int64) int {
	trigger.State = TriggerFired
	trigger.FiredAt = atSample
	t.view.Pending--
	stolen := t.acquireVoiceLocked(c, trigger)
	c.stats.Fires++
	return stolen
}

// AdvanceSamples fires due triggers up to the per-advance budget. Triggers
// beyond the budget stay pending in the deferred queue for a later advance.
func (c *TriggerChain) AdvanceSamples(id string, sample int64) (AdvanceView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	track, ok := c.tracks[id]
	if !ok {
		c.stats.Rejected++
		return AdvanceView{}, ErrTrackMissing
	}
	fromSample := track.sample
	if sample <= fromSample {
		c.stats.Rejected++
		return AdvanceView{}, ErrSampleBehind
	}

	if track.orderDirty {
		track.rebuildOrderLocked()
	}

	// Cross every trigger whose deterministic sample landing point is at or
	// before the advance target. Equality is due: a trigger exactly at the
	// requested sample fires in this advance.
	for track.cursor < len(track.order) && track.order[track.cursor].AtSample <= sample {
		trigger := track.order[track.cursor]
		track.cursor++
		if trigger.State == TriggerPending {
			track.dueQueue = append(track.dueQueue, trigger)
		}
	}

	budget := c.cfg.MaxFiresPerPass
	fired := 0
	stolen := 0
	for len(track.dueQueue) > 0 && fired < budget {
		trigger := track.dueQueue[0]
		track.dueQueue = track.dueQueue[1:]
		if trigger.State != TriggerPending {
			continue
		}
		stolen += track.fireOneLocked(c, trigger, sample)
		fired++
	}
	deferred := len(track.dueQueue)

	track.sample = sample
	track.view.FiresThisPass += fired
	c.stats.Advances++

	return AdvanceView{
		TrackID:    id,
		FromSample: fromSample,
		ToSample:   sample,
		Pass:       track.view.Pass,
		Fired:      fired,
		Deferred:   deferred,
		Stolen:     stolen,
		Budget:     budget,
	}, nil
}

// WrapLoop retires every trigger of the current pass and moves the track to
// the next pass. Retired triggers no longer sound or hold voices. The pass
// argument is the new pass number and must be exactly the current pass plus
// one.
func (c *TriggerChain) WrapLoop(id string, pass uint64) (TrackView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	track, ok := c.tracks[id]
	if !ok {
		c.stats.Rejected++
		return TrackView{}, ErrTrackMissing
	}
	if pass != track.view.Pass+1 {
		c.stats.Rejected++
		return TrackView{}, ErrPassStale
	}

	c.stats.Releases += int64(len(track.triggers))
	c.stats.Wraps++
	track.resetPassLocked()
	track.view.Pass = pass
	return track.view, nil
}

// compactVoicesLocked moves surviving occupants into the first slots of a
// shrunk pool, ordered by their fire priority, and rebinds their voice index.
func (t *trackEntry) compactVoicesLocked(voiceCount int) {
	type occupant struct {
		id      string
		trigger *TriggerView
	}
	occupants := make([]occupant, 0)
	for _, owner := range t.voices {
		if owner == "" {
			continue
		}
		occupants = append(occupants, occupant{id: owner, trigger: t.triggers[owner]})
	}
	sort.SliceStable(occupants, func(i, j int) bool {
		return fireLessTrigger(occupants[i].trigger, occupants[j].trigger)
	})
	compacted := make([]string, voiceCount)
	for index, item := range occupants {
		compacted[index] = item.id
		if item.trigger != nil {
			item.trigger.Voice = index
		}
	}
	t.voices = compacted
}

// SetVoiceCount changes the voice pool of one track. A shrinking pool
// preempts the earliest sounding voices until the pool fits; surviving
// assignments are compacted into the new slots.
func (c *TriggerChain) SetVoiceCount(id string, voices int) (TrackView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	track, ok := c.tracks[id]
	if !ok {
		c.stats.Rejected++
		return TrackView{}, ErrTrackMissing
	}
	if voices < 1 || voices > c.cfg.MaxVoices {
		c.stats.Rejected++
		return TrackView{}, ErrVoiceOutOfRange
	}
	if voices == track.view.Voices {
		return track.view, nil
	}

	if voices < track.view.Voices {
		for track.view.Active > voices {
			record, ok := track.popEarliestBusyLocked(c)
			if !ok {
				break
			}
			victim := track.triggers[record.id]
			track.voices[record.slot] = ""
			track.view.Active--
			if victim != nil {
				victim.State = TriggerStolen
			}
			c.stats.Steals++
			track.view.Stolen++
		}
		outOfRange := false
		for slot := voices; slot < len(track.voices); slot++ {
			if track.voices[slot] != "" {
				outOfRange = true
				break
			}
		}
		if outOfRange {
			track.compactVoicesLocked(voices)
		} else {
			track.voices = track.voices[:voices]
		}
	} else {
		track.voices = append(track.voices, make([]string, voices-track.view.Voices)...)
	}

	track.view.Voices = voices
	track.rebuildVoiceIndexesLocked()
	return track.view, nil
}

// StealVoice takes one busy voice away from its trigger and marks the trigger
// stolen.
func (c *TriggerChain) StealVoice(id string, voice int) (TriggerView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	track, ok := c.tracks[id]
	if !ok {
		c.stats.Rejected++
		return TriggerView{}, ErrTrackMissing
	}
	if voice < 0 || voice >= len(track.voices) {
		c.stats.Rejected++
		return TriggerView{}, ErrVoiceOutOfRange
	}
	owner := track.voices[voice]
	if owner == "" {
		c.stats.Rejected++
		return TriggerView{}, ErrTriggerMissing
	}
	trigger := track.triggers[owner]
	track.releaseVoiceSlotLocked(voice)
	if trigger != nil {
		trigger.State = TriggerStolen
	}
	c.stats.Steals++
	track.view.Stolen++

	result := TriggerView{}
	if trigger != nil {
		result = *trigger
	}
	return result, nil
}

// ClearPass releases every trigger of one pass and frees the voices they
// hold. Only the track's current pass can be cleared.
func (c *TriggerChain) ClearPass(id string, pass uint64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	track, ok := c.tracks[id]
	if !ok {
		c.stats.Rejected++
		return 0, ErrTrackMissing
	}
	if pass != track.view.Pass {
		c.stats.Rejected++
		return 0, ErrPassStale
	}

	released := len(track.triggers)
	c.stats.Releases += int64(released)
	track.resetPassLocked()
	return released, nil
}

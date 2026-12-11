package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

// exportMagic seals the opaque export envelope. The envelope encoding is not
// part of the API contract; only ExportChain/LoadChain behaviour is.
const exportMagic = "gsb/batch69-go-game-sample-event-scheduler/v1"

// exportEnvelope wraps the serialized chain state with an integrity checksum
// so any single corrupted byte is rejected before the state is decoded.
type exportEnvelope struct {
	Magic  string          `json:"magic"`
	SHA256 string          `json:"sha256"`
	State  json.RawMessage `json:"state"`
}

// chainState is the serialized form sealed inside an export payload.
type chainState struct {
	Config ChainConfig
	Tracks []trackState
	Stats  ChainStats
}

// trackState is the serialized state of one armed track.
type trackState struct {
	View     TrackView
	Sample   int64
	Triggers []TriggerView
}

// marshalChainState encodes the payload that ExportChain seals.
func marshalChainState(state chainState) ([]byte, error) {
	return json.Marshal(state)
}

// snapshotStateLocked builds the deterministic serializable state. The caller
// must hold c.mu.
func (c *TriggerChain) snapshotStateLocked() chainState {
	state := chainState{Config: c.cfg, Stats: c.stats}
	ids := make([]string, 0, len(c.tracks))
	for id := range c.tracks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		track := c.tracks[id]
		serialized := trackState{
			View:     track.view,
			Sample:   track.sample,
			Triggers: make([]TriggerView, 0, len(track.triggers)),
		}
		for _, info := range track.triggers {
			serialized.Triggers = append(serialized.Triggers, *info)
		}
		sort.Slice(serialized.Triggers, func(i, j int) bool {
			if serialized.Triggers[i].AtSample != serialized.Triggers[j].AtSample {
				return serialized.Triggers[i].AtSample < serialized.Triggers[j].AtSample
			}
			return serialized.Triggers[i].TriggerID < serialized.Triggers[j].TriggerID
		})
		state.Tracks = append(state.Tracks, serialized)
	}
	return state
}

// ExportChain serializes the armed tracks, loop passes, voice assignments and
// counters as an opaque byte string. The encoding is not part of the API
// contract.
func (c *TriggerChain) ExportChain() ([]byte, error) {
	c.mu.Lock()
	state := c.snapshotStateLocked()
	c.mu.Unlock()

	raw, err := marshalChainState(state)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	envelope := exportEnvelope{
		Magic:  exportMagic,
		SHA256: hex.EncodeToString(digest[:]),
		State:  json.RawMessage(raw),
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// validateChainState checks every invariant needed to rebuild a consistent
// chain: bounds, passes, sample landing points, unique keys, voice ownership
// and counter reconciliation.
func validateChainState(state *chainState) error {
	if state == nil || !validConfig(state.Config) {
		return ErrBadChain
	}
	if state.Stats.Tracks != len(state.Tracks) {
		return ErrBadChain
	}

	trackIDs := make(map[string]struct{}, len(state.Tracks))
	for _, serialized := range state.Tracks {
		view := serialized.View
		if view.TrackID == "" {
			return ErrBadChain
		}
		if _, duplicate := trackIDs[view.TrackID]; duplicate {
			return ErrBadChain
		}
		trackIDs[view.TrackID] = struct{}{}

		if view.Pass < 1 {
			return ErrBadChain
		}
		if view.LoopSamples <= 0 || view.LoopSamples > state.Config.MaxLoopSamples {
			return ErrBadChain
		}
		if view.Voices < 1 || view.Voices > state.Config.MaxVoices {
			return ErrBadChain
		}
		if serialized.Sample < 0 {
			return ErrBadChain
		}
		if view.Triggers != len(serialized.Triggers) {
			return ErrBadChain
		}
		if view.Pending < 0 || view.Active < 0 || view.FiresThisPass < 0 || view.Stolen < 0 {
			return ErrBadChain
		}

		seenTriggers := make(map[string]struct{}, len(serialized.Triggers))
		voiceOwners := make(map[int]string, view.Voices)
		pending := 0
		active := 0
		for _, info := range serialized.Triggers {
			if info.TrackID != view.TrackID || info.TriggerID == "" {
				return ErrBadChain
			}
			if _, duplicate := seenTriggers[info.TriggerID]; duplicate {
				return ErrBadChain
			}
			seenTriggers[info.TriggerID] = struct{}{}

			if info.Pass != view.Pass {
				return ErrBadChain
			}
			if info.AtSample < 0 || info.AtSample >= view.LoopSamples {
				return ErrBadChain
			}
			if info.Voice < -1 || info.Voice >= view.Voices {
				return ErrBadChain
			}

			switch info.State {
			case TriggerPending:
				pending++
				if info.Voice != -1 {
					return ErrBadChain
				}
			case TriggerFired:
				active++
				if info.Voice < 0 || info.FiredAt < 0 {
					return ErrBadChain
				}
				if owner, occupied := voiceOwners[info.Voice]; occupied && owner != info.TriggerID {
					return ErrBadChain
				}
				voiceOwners[info.Voice] = info.TriggerID
			case TriggerStolen:
				if info.Voice < 0 {
					return ErrBadChain
				}
			case TriggerReleased:
				// Terminal retired state; it holds no voice.
			default:
				return ErrBadChain
			}
		}
		if view.Pending != pending || view.Active != active {
			return ErrBadChain
		}
	}
	return nil
}

// buildEntriesFromState reconstructs armed tracks and their indexes from a
// validated state without touching the live chain.
func buildEntriesFromState(state *chainState) (map[string]*trackEntry, error) {
	entries := make(map[string]*trackEntry, len(state.Tracks))
	for _, serialized := range state.Tracks {
		view := serialized.View
		track := &trackEntry{
			view:     view,
			sample:   serialized.Sample,
			triggers: make(map[string]*TriggerView, len(serialized.Triggers)),
			voices:   make([]string, view.Voices),
		}

		for index := range serialized.Triggers {
			info := serialized.Triggers[index]
			pointer := info
			track.triggers[info.TriggerID] = &pointer
			if info.State == TriggerFired {
				track.voices[info.Voice] = info.TriggerID
			}
		}

		track.order = make([]*TriggerView, 0, len(track.triggers))
		for _, trigger := range track.triggers {
			track.order = append(track.order, trigger)
		}
		sort.Slice(track.order, func(i, j int) bool {
			if track.order[i].AtSample != track.order[j].AtSample {
				return track.order[i].AtSample < track.order[j].AtSample
			}
			return track.order[i].TriggerID < track.order[j].TriggerID
		})
		track.orderDirty = false
		track.cursor = sort.Search(len(track.order), func(i int) bool {
			return track.order[i].AtSample > track.sample
		})
		for _, trigger := range track.order[:track.cursor] {
			if trigger.State == TriggerPending {
				track.dueQueue = append(track.dueQueue, trigger)
			}
		}
		track.rebuildVoiceIndexesLocked()
		entries[view.TrackID] = track
	}
	return entries, nil
}

// LoadChain replaces the whole chain with an exported payload after validating
// all of it. A malformed payload leaves the chain untouched.
func (c *TriggerChain) LoadChain(data []byte) (loadErr error) {
	defer func() {
		if loadErr != nil {
			c.mu.Lock()
			c.stats.Rejected++
			c.mu.Unlock()
		}
	}()

	var envelope exportEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: %v", ErrBadChain, err)
	}
	if envelope.Magic != exportMagic || len(envelope.State) == 0 || envelope.SHA256 == "" {
		return ErrBadChain
	}
	expected, err := hex.DecodeString(envelope.SHA256)
	if err != nil || len(expected) != sha256.Size {
		return ErrBadChain
	}
	digest := sha256.Sum256(envelope.State)
	if !equalBytes(expected, digest[:]) {
		return ErrBadChain
	}

	var state chainState
	if err := json.Unmarshal(envelope.State, &state); err != nil {
		return fmt.Errorf("%w: %v", ErrBadChain, err)
	}
	if err := validateChainState(&state); err != nil {
		return err
	}
	entries, err := buildEntriesFromState(&state)
	if err != nil {
		return err
	}

	c.mu.Lock()
	c.cfg = state.Config
	c.tracks = entries
	c.stats = state.Stats
	c.mu.Unlock()
	return nil
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

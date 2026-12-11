package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
)

const timelineMagic = "gsb-object-legal-hold-timeline/v1"

type timelineEnvelope struct {
	Magic    string          `json:"magic"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type timelineSnapshot struct {
	Schema       int               `json:"schema"`
	Clock        int64             `json:"clock"`
	NextSequence uint64            `json:"next_sequence"`
	Bounds       RetentionBounds   `json:"bounds"`
	Stats        RetentionStats    `json:"stats"`
	Objects      []timelineObject  `json:"objects"`
	Versions     []timelineVersion `json:"versions"`
	Intents      []timelineIntent  `json:"intents"`
}

type timelineKey struct {
	ObjectID  string `json:"object_id"`
	VersionID string `json:"version_id"`
}

type timelineObject struct {
	ObjectID string        `json:"object_id"`
	Versions []timelineKey `json:"versions"`
	Queue    []string      `json:"queue"`
}

type timelineVersion struct {
	Version Version `json:"version"`
	Guard   *Guard  `json:"guard"`
}

type timelineIntent struct {
	Intent   Intent `json:"intent"`
	GuardGen uint64 `json:"guard_gen"`
}

type decodedTimeline struct {
	bounds       RetentionBounds
	clock        int64
	nextSequence uint64
	stats        RetentionStats
	versions     map[versionKey]*versionState
	intents      map[string]*Intent
	objects      map[string]*objectIndex
	pendingTotal int
	grantedTotal int
	armedTotal   int
}

// ExportTimeline exports versions, retention generations, intents and counters
// as an opaque checksummed byte string.
func (r *RetentionArbiter) ExportTimeline() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := timelineSnapshot{
		Schema:       1,
		Clock:        r.clock,
		NextSequence: r.seq,
		Bounds:       r.bounds,
		Stats:        r.statsSnapshotLocked(),
		Objects:      make([]timelineObject, 0, len(r.objects)),
		Versions:     make([]timelineVersion, 0, len(r.versions)),
		Intents:      make([]timelineIntent, 0, len(r.intents)),
	}

	for objectID, object := range r.objects {
		objectDTO := timelineObject{
			ObjectID: objectID,
			Versions: make([]timelineKey, 0, len(object.versions)),
			Queue:    append([]string(nil), object.queue...),
		}
		for _, versionID := range object.versions {
			key := versionKey{ObjectID: objectID, VersionID: versionID}
			objectDTO.Versions = append(objectDTO.Versions, timelineKey{
				ObjectID:  objectID,
				VersionID: versionID,
			})
			state := r.versions[key]
			versionDTO := timelineVersion{Version: state.version}
			if state.guard != nil {
				guard := *state.guard
				versionDTO.Guard = &guard
			}
			snapshot.Versions = append(snapshot.Versions, versionDTO)
		}
		snapshot.Objects = append(snapshot.Objects, objectDTO)
	}

	for _, intent := range r.intents {
		snapshot.Intents = append(snapshot.Intents, timelineIntent{
			Intent:   *intent,
			GuardGen: intent.guardGen,
		})
	}

	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(payload)
	envelope := timelineEnvelope{
		Magic:    timelineMagic,
		Checksum: hex.EncodeToString(digest[:]),
		Payload:  payload,
	}
	return json.Marshal(envelope)
}

// LoadTimeline replaces the whole arbiter state with an exported timeline
// after validating it completely. A malformed payload leaves the state
// untouched.
func (r *RetentionArbiter) LoadTimeline(data []byte) error {
	if len(data) == 0 {
		return ErrBadTimeline
	}

	var envelope timelineEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadTimeline
	}
	if envelope.Magic != timelineMagic || len(envelope.Payload) == 0 || len(envelope.Checksum) != sha256.Size*2 {
		return ErrBadTimeline
	}
	checksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil {
		return ErrBadTimeline
	}
	digest := sha256.Sum256(envelope.Payload)
	if subtle.ConstantTimeCompare(checksum, digest[:]) != 1 {
		return ErrBadTimeline
	}

	var snapshot timelineSnapshot
	if err := json.Unmarshal(envelope.Payload, &snapshot); err != nil {
		return ErrBadTimeline
	}
	decoded, err := decodeTimeline(&snapshot)
	if err != nil {
		return ErrBadTimeline
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.bounds = decoded.bounds
	r.clock = decoded.clock
	r.seq = decoded.nextSequence
	r.stats = decoded.stats
	r.versions = decoded.versions
	r.intents = decoded.intents
	r.objects = decoded.objects
	r.pendingTotal = decoded.pendingTotal
	r.grantedTotal = decoded.grantedTotal
	r.armedTotal = decoded.armedTotal
	return nil
}

func decodeTimeline(snapshot *timelineSnapshot) (*decodedTimeline, error) {
	if snapshot.Schema != 1 || snapshot.Clock < 0 || snapshot.NextSequence == 0 ||
		!validRetentionBounds(snapshot.Bounds) || snapshot.Stats.TotalBytes < 0 {
		return nil, ErrBadTimeline
	}

	decoded := &decodedTimeline{
		bounds:       snapshot.Bounds,
		clock:        snapshot.Clock,
		nextSequence: snapshot.NextSequence,
		stats:        snapshot.Stats,
		versions:     make(map[versionKey]*versionState, len(snapshot.Versions)),
		intents:      make(map[string]*Intent, len(snapshot.Intents)),
		objects:      make(map[string]*objectIndex, len(snapshot.Objects)),
	}

	var totalBytes int64
	for _, versionDTO := range snapshot.Versions {
		version := versionDTO.Version
		key := versionKey{ObjectID: version.ObjectID, VersionID: version.VersionID}
		if version.ObjectID == "" || version.VersionID == "" || version.Size < 0 ||
			version.Generation == 0 || version.Marker < 0 {
			return nil, ErrBadTimeline
		}
		if _, exists := decoded.versions[key]; exists {
			return nil, ErrBadTimeline
		}
		totalBytes += version.Size

		state := &versionState{version: version}
		if guard := versionDTO.Guard; guard != nil {
			if guard.ObjectID != version.ObjectID || guard.VersionID != version.VersionID ||
				guard.Generation == 0 || guard.Until < 0 || guard.Armed == guard.Expired {
				return nil, ErrBadTimeline
			}
			if guard.Armed && guard.Until <= snapshot.Clock {
				return nil, ErrBadTimeline
			}
			if guard.Expired && guard.Until > snapshot.Clock {
				return nil, ErrBadTimeline
			}
			state.guard = guard
			if guard.Armed {
				decoded.armedTotal++
			}
		}
		decoded.versions[key] = state
	}
	if totalBytes != snapshot.Stats.TotalBytes {
		return nil, ErrBadTimeline
	}

	seenSequences := make(map[uint64]string, len(snapshot.Intents))
	for _, intentDTO := range snapshot.Intents {
		intent := intentDTO.Intent
		if intent.IntentID == "" || intent.ObjectID == "" || intent.VersionID == "" ||
			intent.Sequence == 0 || intent.Sequence >= snapshot.NextSequence ||
			intent.FiledAt < 0 || intent.NotBefore < intent.FiledAt ||
			!validIntentState(intent.State) {
			return nil, ErrBadTimeline
		}
		if _, exists := decoded.intents[intent.IntentID]; exists {
			return nil, ErrBadTimeline
		}
		if previousID, exists := seenSequences[intent.Sequence]; exists && previousID != intent.IntentID {
			return nil, ErrBadTimeline
		}
		seenSequences[intent.Sequence] = intent.IntentID
		key := versionKey{ObjectID: intent.ObjectID, VersionID: intent.VersionID}
		if _, exists := decoded.versions[key]; !exists {
			return nil, ErrBadTimeline
		}
		intent.guardGen = intentDTO.GuardGen
		decoded.intents[intent.IntentID] = &intent
	}
	if uint64(len(snapshot.Intents)) != snapshot.NextSequence-1 {
		return nil, ErrBadTimeline
	}

	for _, objectDTO := range snapshot.Objects {
		if objectDTO.ObjectID == "" {
			return nil, ErrBadTimeline
		}
		if _, exists := decoded.objects[objectDTO.ObjectID]; exists {
			return nil, ErrBadTimeline
		}
		object := &objectIndex{
			versions: make([]string, 0, len(objectDTO.Versions)),
			queue:    append([]string(nil), objectDTO.Queue...),
		}
		seenVersions := make(map[versionKey]bool, len(objectDTO.Versions))
		for _, keyDTO := range objectDTO.Versions {
			key := versionKey{ObjectID: keyDTO.ObjectID, VersionID: keyDTO.VersionID}
			if key.ObjectID != objectDTO.ObjectID || key.VersionID == "" || seenVersions[key] {
				return nil, ErrBadTimeline
			}
			_, exists := decoded.versions[key]
			if !exists {
				return nil, ErrBadTimeline
			}
			seenVersions[key] = true
			object.versions = append(object.versions, key.VersionID)
		}

		previousSequence := uint64(0)
		queued := make(map[string]bool, len(object.queue))
		for _, intentID := range object.queue {
			intent, exists := decoded.intents[intentID]
			if !exists || intent.ObjectID != objectDTO.ObjectID || queued[intentID] {
				return nil, ErrBadTimeline
			}
			if intent.State != IntentFiled && intent.State != IntentGranted {
				return nil, ErrBadTimeline
			}
			if intent.Sequence <= previousSequence {
				return nil, ErrBadTimeline
			}
			previousSequence = intent.Sequence
			queued[intentID] = true

			key := versionKey{ObjectID: intent.ObjectID, VersionID: intent.VersionID}
			state := decoded.versions[key]
			if state.pendingID != "" {
				return nil, ErrBadTimeline
			}
			state.pendingID = intentID
			decoded.pendingTotal++
			if intent.State == IntentGranted {
				decoded.grantedTotal++
			}

			if intent.State == IntentFiled && intent.guardGen != 0 {
				return nil, ErrBadTimeline
			}
			if intent.State == IntentGranted {
				if state.guard == nil {
					if intent.guardGen != 0 {
						return nil, ErrBadTimeline
					}
				} else if intent.guardGen > state.guard.Generation {
					return nil, ErrBadTimeline
				}
			}
		}
		decoded.objects[objectDTO.ObjectID] = object
	}

	for key, state := range decoded.versions {
		object := decoded.objects[key.ObjectID]
		if object == nil {
			return nil, ErrBadTimeline
		}
		listed := false
		for _, listedVersionID := range object.versions {
			if listedVersionID == key.VersionID {
				listed = true
				break
			}
		}
		if !listed {
			return nil, ErrBadTimeline
		}

		if state.pendingID != "" {
			intent := decoded.intents[state.pendingID]
			if intent == nil || intent.VersionID != key.VersionID || intent.ObjectID != key.ObjectID {
				return nil, ErrBadTimeline
			}
		}
		if state.version.Deleted {
			if state.version.Marker == 0 || state.guard != nil {
				return nil, ErrBadTimeline
			}
			markerID := seenSequences[state.version.Marker]
			markerIntent := decoded.intents[markerID]
			if markerIntent == nil || markerIntent.State != IntentCommitted ||
				markerIntent.ObjectID != key.ObjectID || markerIntent.VersionID != key.VersionID {
				return nil, ErrBadTimeline
			}
		}
	}

	for _, intent := range decoded.intents {
		key := versionKey{ObjectID: intent.ObjectID, VersionID: intent.VersionID}
		state := decoded.versions[key]
		switch intent.State {
		case IntentFiled, IntentGranted:
			if state.pendingID != intent.IntentID {
				return nil, ErrBadTimeline
			}
		case IntentCommitted:
			if state.pendingID != "" || !state.version.Deleted || state.version.Marker != intent.Sequence {
				return nil, ErrBadTimeline
			}
		case IntentDismissed:
			if state.pendingID == intent.IntentID {
				return nil, ErrBadTimeline
			}
		}
	}

	if snapshot.Stats.Versions != len(decoded.versions) ||
		snapshot.Stats.Objects != len(decoded.objects) ||
		snapshot.Stats.Armed != decoded.armedTotal ||
		snapshot.Stats.Pending != decoded.pendingTotal ||
		snapshot.Stats.Granted != decoded.grantedTotal {
		return nil, ErrBadTimeline
	}
	return decoded, nil
}

func validIntentState(state string) bool {
	switch state {
	case IntentFiled, IntentGranted, IntentCommitted, IntentDismissed:
		return true
	default:
		return false
	}
}

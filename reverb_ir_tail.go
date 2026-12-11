package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the reverb rack.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrSpaceExists     = errors.New("space already registered")
	ErrSpaceMissing    = errors.New("space not registered")
	ErrIRInvalid       = errors.New("impulse response unusable")
	ErrStaleIR         = errors.New("impulse response generation is stale")
	ErrTailLimit       = errors.New("tail length exceeds the configured limit")
	ErrSpaceCap        = errors.New("space capacity exhausted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

const defaultMixPPM = 1_000_000
const maxMixPPM = 1_000_000

// ReverbConfig bounds one reverb rack.
type ReverbConfig struct {
	MaxSpaces          int
	MaxTailFrames      int
	MaxBands           int
	MaxBlockFrames     int
	MaxComparePerBlock int
}

// SpaceView is the externally visible state of one reverb space.
type SpaceView struct {
	SpaceID      string
	Generation   uint64
	IRID         string
	IRGeneration uint64
	Bands        int
	BlockFrames  int
	TailFrames   int
	MixPPM       int
	Crossfading  bool
	PendingIR    string
}

// TailView is the outcome of one tail block or crossfade step.
type TailView struct {
	SpaceID   string
	IRID      string
	Frames    int
	Dropped   int
	Segments  int
	Energy    int64
	Crossfade bool
}

// ReverbStats counts the activity of one reverb rack.
type ReverbStats struct {
	Spaces     int
	Registers  int
	Removes    int
	Loads      int64
	Crossfades int64
	Cancels    int64
	Commits    int64
	Blocks     int64
	Segments   int64
	Tails      int64
	Dropped    int64
	Flushes    int64
	Rejected   int64
	Compares   int64
}

// ReverbRack keeps the impulse response and the decaying tail of every space.
type ReverbRack struct {
	cfg    ReverbConfig
	mu     sync.Mutex
	spaces map[string]*spaceEntry
	stats  ReverbStats
	last   int64
}

// spaceEntry keeps the state of one space that is not part of its public view.
type spaceEntry struct {
	view       SpaceView
	pendingIR  string
	pendingGen uint64
	tailLevel  int
	energy     []int64
}

// NewReverbRack builds an empty rack with the given bounds.
func NewReverbRack(cfg ReverbConfig) *ReverbRack {
	return &ReverbRack{
		cfg:    cfg,
		spaces: make(map[string]*spaceEntry),
	}
}

// Configure replaces the bounds of the rack. Invalid bounds are rejected and
// the previous configuration is kept.
func (r *ReverbRack) Configure(cfg ReverbConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validReverbConfig(cfg) {
		r.stats.Rejected++
		return ErrInvalidArgument
	}
	r.cfg = cfg
	return nil
}

// Config returns the bounds the rack was built with.
func (r *ReverbRack) Config() ReverbConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// RegisterSpace records a new space with no impulse response loaded. The
// identifier must be non-empty, the generation must be non-zero, the
// identifier must be unused and the rack must still have room for a space.
func (r *ReverbRack) RegisterSpace(id string, generation uint64) (SpaceView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if id == "" || generation == 0 {
		r.stats.Rejected++
		return SpaceView{}, ErrInvalidArgument
	}
	if _, exists := r.spaces[id]; exists {
		r.stats.Rejected++
		return SpaceView{}, ErrSpaceExists
	}
	if r.cfg.MaxSpaces <= 0 || len(r.spaces) >= r.cfg.MaxSpaces {
		r.stats.Rejected++
		return SpaceView{}, ErrSpaceCap
	}

	view := SpaceView{
		SpaceID:    id,
		Generation: generation,
		MixPPM:     defaultMixPPM,
	}
	r.spaces[id] = &spaceEntry{view: view}
	r.stats.Spaces = len(r.spaces)
	r.stats.Registers++
	return view, nil
}

// RemoveSpace drops one space and its tail.
func (r *ReverbRack) RemoveSpace(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.spaces[id]; !ok {
		r.stats.Rejected++
		return ErrSpaceMissing
	}
	delete(r.spaces, id)
	r.stats.Spaces = len(r.spaces)
	r.stats.Removes++
	return nil
}

// LoadIR assigns the initial impulse response of one space. It only succeeds
// while the space has no response loaded. The response identifier must be
// non-empty, bands must be within the configured band limit and blockFrames
// must be within the configured block size limit.
func (r *ReverbRack) LoadIR(id, irID string, bands, blockFrames int) (SpaceView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if irID == "" || bands <= 0 || blockFrames <= 0 ||
		bands > r.cfg.MaxBands || blockFrames > r.cfg.MaxBlockFrames {
		r.stats.Rejected++
		return SpaceView{}, ErrIRInvalid
	}

	entry, ok := r.spaces[id]
	if !ok {
		r.stats.Rejected++
		return SpaceView{}, ErrSpaceMissing
	}
	if entry.view.IRGeneration != 0 || entry.view.IRID != "" {
		r.stats.Rejected++
		return SpaceView{}, ErrIRInvalid
	}

	entry.view.IRID = irID
	entry.view.IRGeneration = 1
	entry.view.Bands = bands
	entry.view.BlockFrames = blockFrames
	entry.energy = make([]int64, bands)
	entry.tailLevel = 0
	r.stats.Loads++
	return entry.view, nil
}

// IRInfo reports the current impulse response of one space.
func (r *ReverbRack) IRInfo(id string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.spaces[id]
	if !ok {
		return "", false
	}
	return entry.view.IRID, true
}

// SetMix sets the dry and wet mix of one space in parts per million.
func (r *ReverbRack) SetMix(id string, mixPPM int) (SpaceView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if mixPPM < 0 || mixPPM > maxMixPPM {
		r.stats.Rejected++
		return SpaceView{}, ErrInvalidArgument
	}
	entry, ok := r.spaces[id]
	if !ok {
		r.stats.Rejected++
		return SpaceView{}, ErrSpaceMissing
	}
	entry.view.MixPPM = mixPPM
	return entry.view, nil
}

// Mix reports the mix of one space.
func (r *ReverbRack) Mix(id string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.spaces[id]
	if !ok {
		return 0, false
	}
	return entry.view.MixPPM, true
}

// SpaceInfo returns the public view of one space.
func (r *ReverbRack) SpaceInfo(id string) (SpaceView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.spaces[id]
	if !ok {
		return SpaceView{}, false
	}
	return entry.view, true
}

// ListSpaces returns the public view of every space ordered by space
// identifier.
func (r *ReverbRack) ListSpaces() []SpaceView {
	r.mu.Lock()
	defer r.mu.Unlock()

	ids := make([]string, 0, len(r.spaces))
	for id := range r.spaces {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	views := make([]SpaceView, 0, len(ids))
	for _, id := range ids {
		views = append(views, r.spaces[id].view)
	}
	return views
}

// Stats reports the counters of the rack.
func (r *ReverbRack) Stats() ReverbStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// Snapshot exports the configuration, spaces, pending responses, tails, band
// energy and counters.
func (r *ReverbRack) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := reverbSnapshot{
		Config: r.cfg,
		Stats:  r.stats,
		Last:   r.last,
	}
	ids := make([]string, 0, len(r.spaces))
	for id := range r.spaces {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		entry := r.spaces[id]
		snapshot.Spaces = append(snapshot.Spaces, spaceSnapshot{
			SpaceID:      entry.view.SpaceID,
			Generation:   entry.view.Generation,
			IRID:         entry.view.IRID,
			IRGeneration: entry.view.IRGeneration,
			Bands:        entry.view.Bands,
			BlockFrames:  entry.view.BlockFrames,
			TailFrames:   entry.view.TailFrames,
			MixPPM:       entry.view.MixPPM,
			Crossfading:  entry.view.Crossfading,
			PendingIR:    entry.view.PendingIR,
			PendingGen:   entry.pendingGen,
			TailLevel:    entry.tailLevel,
			Energy:       append([]int64(nil), entry.energy...),
		})
	}
	return marshalReverbSnapshot(snapshot)
}

// Restore replaces the whole rack state with a snapshot. A payload that does
// not validate completely is rejected without changing the rack.
func (r *ReverbRack) Restore(data []byte) error {
	var snapshot reverbSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if !validReverbSnapshot(snapshot) {
		return ErrBadSnapshot
	}

	spaces := make(map[string]*spaceEntry, len(snapshot.Spaces))
	for _, stored := range snapshot.Spaces {
		if _, exists := spaces[stored.SpaceID]; exists {
			return ErrBadSnapshot
		}
		spaces[stored.SpaceID] = &spaceEntry{
			view: SpaceView{
				SpaceID:      stored.SpaceID,
				Generation:   stored.Generation,
				IRID:         stored.IRID,
				IRGeneration: stored.IRGeneration,
				Bands:        stored.Bands,
				BlockFrames:  stored.BlockFrames,
				TailFrames:   stored.TailFrames,
				MixPPM:       stored.MixPPM,
				Crossfading:  stored.Crossfading,
				PendingIR:    stored.PendingIR,
			},
			pendingIR:  stored.PendingIR,
			pendingGen: stored.PendingGen,
			tailLevel:  stored.TailLevel,
			energy:     append([]int64(nil), stored.Energy...),
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = snapshot.Config
	r.stats = snapshot.Stats
	r.last = snapshot.Last
	r.spaces = spaces
	return nil
}

// reverbSnapshot is the serialized form written by Snapshot.
type reverbSnapshot struct {
	Config ReverbConfig
	Spaces []spaceSnapshot
	Stats  ReverbStats
	Last   int64
}

// spaceSnapshot is the serialized form of one space, including the state that
// is not part of SpaceView.
type spaceSnapshot struct {
	SpaceID      string
	Generation   uint64
	IRID         string
	IRGeneration uint64
	Bands        int
	BlockFrames  int
	TailFrames   int
	MixPPM       int
	Crossfading  bool
	PendingIR    string
	PendingGen   uint64
	TailLevel    int
	Energy       []int64
}

// marshalReverbSnapshot encodes a snapshot.
func marshalReverbSnapshot(snapshot reverbSnapshot) ([]byte, error) {
	return json.Marshal(snapshot)
}

// validReverbConfig reports whether the bounds are usable.
func validReverbConfig(cfg ReverbConfig) bool {
	return cfg.MaxSpaces > 0 &&
		cfg.MaxTailFrames > 0 &&
		cfg.MaxBands > 0 &&
		cfg.MaxBlockFrames > 0 &&
		cfg.MaxComparePerBlock > 0
}

// validReverbSnapshot checks the complete ledger before Restore touches the
// live rack.
func validReverbSnapshot(snapshot reverbSnapshot) bool {
	if !validReverbConfig(snapshot.Config) || snapshot.Last < 0 {
		return false
	}
	if snapshot.Stats.Spaces != len(snapshot.Spaces) {
		return false
	}
	if snapshot.Stats.Registers < 0 || snapshot.Stats.Removes < 0 ||
		snapshot.Stats.Loads < 0 || snapshot.Stats.Crossfades < 0 ||
		snapshot.Stats.Cancels < 0 || snapshot.Stats.Commits < 0 ||
		snapshot.Stats.Blocks < 0 || snapshot.Stats.Segments < 0 ||
		snapshot.Stats.Tails < 0 || snapshot.Stats.Dropped < 0 ||
		snapshot.Stats.Flushes < 0 || snapshot.Stats.Rejected < 0 ||
		snapshot.Stats.Compares < 0 {
		return false
	}

	seen := make(map[string]struct{}, len(snapshot.Spaces))
	for _, space := range snapshot.Spaces {
		if space.SpaceID == "" || space.Generation == 0 {
			return false
		}
		if _, duplicate := seen[space.SpaceID]; duplicate {
			return false
		}
		seen[space.SpaceID] = struct{}{}

		if space.MixPPM < 0 || space.MixPPM > maxMixPPM ||
			space.TailFrames < 0 || space.TailFrames > snapshot.Config.MaxTailFrames ||
			space.TailLevel < 0 || space.TailLevel > space.TailFrames {
			return false
		}

		if space.IRGeneration == 0 {
			if space.IRID != "" || space.Bands != 0 || space.BlockFrames != 0 ||
				space.TailLevel != 0 || len(space.Energy) != 0 {
				return false
			}
		} else {
			if space.IRID == "" || space.Bands <= 0 || space.Bands > snapshot.Config.MaxBands ||
				space.BlockFrames <= 0 || space.BlockFrames > snapshot.Config.MaxBlockFrames ||
				len(space.Energy) != space.Bands {
				return false
			}
			for band, energy := range space.Energy {
				if energy < 0 || energy != int64(space.TailLevel)*int64(band+1) {
					return false
				}
			}
		}

		hasPending := space.PendingIR != "" || space.PendingGen != 0
		if space.Crossfading != hasPending {
			return false
		}
		if hasPending && (space.IRGeneration == 0 || space.PendingIR == "" ||
			space.PendingGen != space.IRGeneration+1) {
			return false
		}
	}
	return true
}

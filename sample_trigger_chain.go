package task

import (
	"container/heap"
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the sample trigger chain.
var (
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrTrackExists        = errors.New("track already armed")
	ErrTrackMissing       = errors.New("track not armed")
	ErrTrackCap           = errors.New("track capacity exhausted")
	ErrTriggerExists      = errors.New("trigger already scheduled in this pass")
	ErrTriggerMissing     = errors.New("trigger not scheduled")
	ErrAtSampleOutOfRange = errors.New("trigger sample outside the loop")
	ErrSampleBehind       = errors.New("sample does not advance the track")
	ErrPassStale          = errors.New("stale loop pass")
	ErrVoiceOutOfRange    = errors.New("voice index out of range")
	ErrTriggerCap         = errors.New("trigger capacity exhausted")
	ErrBadChain           = errors.New("malformed trigger chain")
)

// Trigger states.
const (
	TriggerPending  = "pending"
	TriggerFired    = "fired"
	TriggerReleased = "released"
	TriggerStolen   = "stolen"
)

// ChainConfig bounds one sample trigger chain. MaxTracks is the number of armed
// tracks, MaxTriggers the per-track trigger count, MaxLoopSamples the longest
// loop, MaxVoices the per-track voice pool, MaxFiresPerPass the per-pass fire
// budget and MaxComparePerFire the voice records one advance may inspect.
type ChainConfig struct {
	MaxTracks         int
	MaxTriggers       int
	MaxLoopSamples    int64
	MaxVoices         int
	MaxFiresPerPass   int
	MaxComparePerFire int
}

// TrackView is the externally visible state of one armed track.
type TrackView struct {
	TrackID       string
	Pass          uint64
	LoopSamples   int64
	Voices        int
	Triggers      int
	Pending       int
	Active        int
	FiresThisPass int
	Stolen        int64
}

// TriggerView is one sample-accurate trigger point on a track.
type TriggerView struct {
	TrackID   string
	TriggerID string
	AtSample  int64
	Pass      uint64
	Patch     int
	GainPPM   int
	Voice     int
	State     string
	FiredAt   int64
}

// AdvanceView is the outcome of one sample advance on one track.
type AdvanceView struct {
	TrackID    string
	FromSample int64
	ToSample   int64
	Pass       uint64
	Fired      int
	Deferred   int
	Stolen     int
	Budget     int
}

// ChainStats counts the activity of one sample trigger chain.
type ChainStats struct {
	Tracks   int
	Arms     int64
	Disarms  int64
	Adds     int64
	Removes  int64
	Advances int64
	Fires    int64
	Wraps    int64
	Steals   int64
	Releases int64
	Rejected int64
	Compares int64
}

// voiceRecord is one occupied voice slot in the FIFO busy queue. Its
// monotonic sequence follows the processing order of fires on the track; the
// queue head is therefore the earliest sounding voice.
type voiceRecord struct {
	slot int
	id   string
	seq  int64
}

// freeSlotHeap hands out the lowest free voice slot first, matching the
// ascending voice assignment of triggers fired in offset order.
type freeSlotHeap []int

func (h freeSlotHeap) Len() int { return len(h) }

func (h freeSlotHeap) Less(i, j int) bool { return h[i] < h[j] }

func (h freeSlotHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *freeSlotHeap) Push(value any) { *h = append(*h, value.(int)) }

func (h *freeSlotHeap) Pop() any {
	n := len(*h)
	slot := (*h)[n-1]
	*h = (*h)[:n-1]
	return slot
}

// trackEntry keeps one armed track, its triggers and its voice pool.
type trackEntry struct {
	view     TrackView
	sample   int64
	triggers map[string]*TriggerView
	voices   []string

	// order is the sorted (AtSample, TriggerID) snapshot of triggers. It is
	// rebuilt from triggers whenever orderDirty is set by an add or remove.
	order      []*TriggerView
	orderDirty bool
	// cursor is the first order index not yet crossed by the sample clock.
	cursor int
	// dueQueue holds crossed pending triggers waiting for the per-advance
	// fire budget, in sample/identifier order.
	dueQueue []*TriggerView

	// freeSlots is a min-heap of slot indices known to be empty.
	freeSlots freeSlotHeap
	// busyQueue is the FIFO of occupied voice records in fire-priority order;
	// the head is the earliest sounding voice and stale records are skipped.
	busyQueue []voiceRecord
	// nextSeq assigns monotonic fire sequences.
	nextSeq int64
}

// TriggerChain fires sample-accurate trigger points on a shared loop clock and
// steals voices when a track runs out of free slots.
type TriggerChain struct {
	cfg    ChainConfig
	mu     sync.Mutex
	tracks map[string]*trackEntry
	stats  ChainStats
}

// NewTriggerChain builds an empty chain with the given bounds.
func NewTriggerChain(cfg ChainConfig) *TriggerChain {
	return &TriggerChain{
		cfg:    cfg,
		tracks: make(map[string]*trackEntry),
	}
}

func validConfig(cfg ChainConfig) bool {
	return cfg.MaxTracks > 0 &&
		cfg.MaxTriggers > 0 &&
		cfg.MaxLoopSamples > 0 &&
		cfg.MaxVoices > 0 &&
		cfg.MaxFiresPerPass > 0 &&
		cfg.MaxComparePerFire > 0
}

func fireLessTrigger(a, b *TriggerView) bool {
	if a == nil {
		return b != nil
	}
	if b == nil {
		return false
	}
	if a.FiredAt != b.FiredAt {
		return a.FiredAt < b.FiredAt
	}
	if a.AtSample != b.AtSample {
		return a.AtSample < b.AtSample
	}
	return a.TriggerID < b.TriggerID
}

// rebuildOrderLocked sorts the trigger table into the ordered index and
// restores the crossing cursor and deferred queue against the last accepted
// sample position.
func (t *trackEntry) rebuildOrderLocked() {
	order := make([]*TriggerView, 0, len(t.triggers))
	for _, trigger := range t.triggers {
		order = append(order, trigger)
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].AtSample != order[j].AtSample {
			return order[i].AtSample < order[j].AtSample
		}
		return order[i].TriggerID < order[j].TriggerID
	})
	t.order = order
	t.orderDirty = false

	cursor := sort.Search(len(order), func(i int) bool {
		return order[i].AtSample > t.sample
	})
	t.cursor = cursor

	queue := make([]*TriggerView, 0)
	for _, trigger := range order[:cursor] {
		if trigger.State == TriggerPending {
			queue = append(queue, trigger)
		}
	}
	t.dueQueue = queue
}

// rebuildVoiceIndexesLocked rescans the voice slots and reconstructs the free
// slot heap and the FIFO busy queue in fire-priority order. It is used after
// pool resizing and load.
func (t *trackEntry) rebuildVoiceIndexesLocked() {
	t.freeSlots = make(freeSlotHeap, 0, len(t.voices))
	t.busyQueue = t.busyQueue[:0]

	occupied := make([]int, 0)
	for slot, owner := range t.voices {
		if owner == "" {
			t.freeSlots = append(t.freeSlots, slot)
		} else {
			occupied = append(occupied, slot)
		}
	}
	sort.Slice(occupied, func(i, j int) bool {
		return fireLessTrigger(t.triggers[t.voices[occupied[i]]], t.triggers[t.voices[occupied[j]]])
	})

	t.nextSeq = 0
	for _, slot := range occupied {
		t.nextSeq++
		t.busyQueue = append(t.busyQueue, voiceRecord{
			slot: slot,
			id:   t.voices[slot],
			seq:  t.nextSeq,
		})
	}
	t.view.Active = len(occupied)
}

// placeVoiceLocked records the trigger on an already selected slot and appends
// its FIFO busy record. It does not touch the active gauge; callers that take
// a previously free slot own the Active increment.
func (t *trackEntry) placeVoiceLocked(trigger *TriggerView, slot int) {
	t.voices[slot] = trigger.TriggerID
	trigger.Voice = slot
	t.nextSeq++
	t.busyQueue = append(t.busyQueue, voiceRecord{slot: slot, id: trigger.TriggerID, seq: t.nextSeq})
}

// bindFreeVoiceLocked places a trigger into a slot known to be empty and
// raises the active voice gauge.
func (t *trackEntry) bindFreeVoiceLocked(trigger *TriggerView, slot int) {
	t.placeVoiceLocked(trigger, slot)
	t.view.Active++
}

// popEarliestBusyLocked drops stale FIFO head records and returns the
// earliest currently occupied voice record. Every voice record inspected is
// charged as one voice-record comparison.
func (t *trackEntry) popEarliestBusyLocked(c *TriggerChain) (voiceRecord, bool) {
	for len(t.busyQueue) > 0 {
		record := t.busyQueue[0]
		t.busyQueue = t.busyQueue[1:]
		c.stats.Compares++
		if record.slot < 0 || record.slot >= len(t.voices) {
			continue
		}
		if current := t.voices[record.slot]; current == "" || current != record.id {
			continue
		}
		return record, true
	}
	return voiceRecord{}, false
}

// acquireVoiceLocked binds the trigger to a free voice or preempts the
// earliest sounding one. It returns one when a preemption happened.
func (t *trackEntry) acquireVoiceLocked(c *TriggerChain, trigger *TriggerView) int {
	if len(t.freeSlots) > 0 {
		slot := heap.Pop(&t.freeSlots).(int)
		t.bindFreeVoiceLocked(trigger, slot)
		return 0
	}
	if record, ok := t.popEarliestBusyLocked(c); ok {
		victim := t.triggers[record.id]
		t.voices[record.slot] = trigger.TriggerID
		if victim != nil {
			victim.State = TriggerStolen
		}
		c.stats.Steals++
		t.view.Stolen++
		t.placeVoiceLocked(trigger, record.slot)
		return 1
	}
	for slot := range t.voices {
		c.stats.Compares++
		if t.voices[slot] == "" {
			t.bindFreeVoiceLocked(trigger, slot)
			return 0
		}
	}
	return 0
}

// releaseVoiceSlotLocked clears a slot after an explicit steal and returns it
// to the free stack.
func (t *trackEntry) releaseVoiceSlotLocked(slot int) {
	t.voices[slot] = ""
	heap.Push(&t.freeSlots, slot)
	t.view.Active--
}

// resetPassLocked drops every trigger of the current pass, frees all voices
// and returns the per-pass clock and counters to their initial values. The
// pass number and voice pool size are preserved.
func (t *trackEntry) resetPassLocked() {
	voiceCount := t.view.Voices
	t.triggers = make(map[string]*TriggerView)
	t.order = nil
	t.orderDirty = false
	t.cursor = 0
	t.dueQueue = nil
	t.voices = make([]string, voiceCount)
	t.freeSlots = make(freeSlotHeap, voiceCount)
	for slot := range t.freeSlots {
		t.freeSlots[slot] = slot
	}
	t.busyQueue = nil
	t.nextSeq = 0
	t.sample = 0
	t.view.Triggers = 0
	t.view.Pending = 0
	t.view.Active = 0
	t.view.FiresThisPass = 0
	t.view.Stolen = 0
}

// ApplyLimits replaces the bounds without discarding armed tracks.
func (c *TriggerChain) ApplyLimits(cfg ChainConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validConfig(cfg) {
		c.stats.Rejected++
		return ErrInvalidArgument
	}
	c.cfg = cfg
	return nil
}

// Limits returns the bounds the chain was built with.
func (c *TriggerChain) Limits() ChainConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// ArmTrack arms one track at loop pass one with the given loop length.
func (c *TriggerChain) ArmTrack(id string, loopSamples int64) (TrackView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == "" || loopSamples <= 0 || loopSamples > c.cfg.MaxLoopSamples {
		c.stats.Rejected++
		return TrackView{}, ErrInvalidArgument
	}
	if _, exists := c.tracks[id]; exists {
		c.stats.Rejected++
		return TrackView{}, ErrTrackExists
	}
	if len(c.tracks) >= c.cfg.MaxTracks {
		c.stats.Rejected++
		return TrackView{}, ErrTrackCap
	}

	voiceCount := c.cfg.MaxVoices
	freeSlots := make(freeSlotHeap, voiceCount)
	for slot := range freeSlots {
		freeSlots[slot] = slot
	}
	track := &trackEntry{
		view: TrackView{
			TrackID:     id,
			Pass:        1,
			LoopSamples: loopSamples,
			Voices:      voiceCount,
		},
		triggers:  make(map[string]*TriggerView),
		voices:    make([]string, voiceCount),
		freeSlots: freeSlots,
	}
	c.tracks[id] = track

	c.stats.Arms++
	c.stats.Tracks = len(c.tracks)
	return track.view, nil
}

// DisarmTrack drops one track, its triggers and its voices.
func (c *TriggerChain) DisarmTrack(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	track, ok := c.tracks[id]
	if !ok {
		c.stats.Rejected++
		return ErrTrackMissing
	}
	c.stats.Releases += int64(len(track.triggers))
	delete(c.tracks, id)
	c.stats.Disarms++
	c.stats.Tracks = len(c.tracks)
	return nil
}

// TrackInfo reports the public view of one track.
func (c *TriggerChain) TrackInfo(id string) (TrackView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	track, ok := c.tracks[id]
	if !ok {
		return TrackView{}, false
	}
	return track.view, true
}

// ListTracks reports every armed track ordered by identifier.
func (c *TriggerChain) ListTracks() []TrackView {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]string, 0, len(c.tracks))
	for id := range c.tracks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]TrackView, 0, len(ids))
	for _, id := range ids {
		views = append(views, c.tracks[id].view)
	}
	return views
}

// VoiceAt reports the fired trigger occupying one voice.
func (c *TriggerChain) VoiceAt(id string, voice int) (TriggerView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	track, ok := c.tracks[id]
	if !ok || voice < 0 || voice >= len(track.voices) {
		return TriggerView{}, false
	}
	owner := track.voices[voice]
	if owner == "" {
		return TriggerView{}, false
	}
	trigger := track.triggers[owner]
	if trigger == nil {
		return TriggerView{}, false
	}
	return *trigger, true
}

// ActiveVoices reports how many voices of one track are sounding.
func (c *TriggerChain) ActiveVoices(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	track, ok := c.tracks[id]
	if !ok {
		return 0
	}
	return track.view.Active
}

// PendingTriggers reports how many triggers of one track wait for their sample.
func (c *TriggerChain) PendingTriggers(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	track, ok := c.tracks[id]
	if !ok {
		return 0
	}
	return track.view.Pending
}

// Stats reports the counters of the chain.
func (c *TriggerChain) Stats() ChainStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

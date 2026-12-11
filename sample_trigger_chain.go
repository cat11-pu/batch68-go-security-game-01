package task

import (
	"errors"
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

// trackEntry keeps one armed track, its triggers and its voice pool.
type trackEntry struct {
	view     TrackView
	sample   int64
	triggers map[string]*TriggerView
	voices   []string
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

// ApplyLimits replaces the bounds without discarding armed tracks.
func (c *TriggerChain) ApplyLimits(cfg ChainConfig) error {
	return errNotImplemented
}

// Limits returns the bounds the chain was built with.
func (c *TriggerChain) Limits() ChainConfig {
	return c.cfg
}

// ArmTrack arms one track at loop pass one with the given loop length.
func (c *TriggerChain) ArmTrack(id string, loopSamples int64) (TrackView, error) {
	return TrackView{}, errNotImplemented
}

// DisarmTrack drops one track, its triggers and its voices.
func (c *TriggerChain) DisarmTrack(id string) error {
	return errNotImplemented
}

// TrackInfo reports the public view of one track.
func (c *TriggerChain) TrackInfo(id string) (TrackView, bool) {
	return TrackView{}, false
}

// ListTracks reports every armed track ordered by identifier.
func (c *TriggerChain) ListTracks() []TrackView {
	return nil
}

// VoiceAt reports the fired trigger occupying one voice.
func (c *TriggerChain) VoiceAt(id string, voice int) (TriggerView, bool) {
	return TriggerView{}, false
}

// ActiveVoices reports how many voices of one track are sounding.
func (c *TriggerChain) ActiveVoices(id string) int {
	return 0
}

// PendingTriggers reports how many triggers of one track wait for their
// sample.
func (c *TriggerChain) PendingTriggers(id string) int {
	return 0
}

// Stats reports the counters of the chain.
func (c *TriggerChain) Stats() ChainStats {
	return ChainStats{}
}

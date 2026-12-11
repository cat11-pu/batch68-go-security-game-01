package task

import (
	"encoding/json"
	"errors"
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
	return errNotImplemented
}

// Config returns the bounds the rack was built with.
func (r *ReverbRack) Config() ReverbConfig {
	return r.cfg
}

// RegisterSpace records a new space with no impulse response loaded. The
// identifier must be non-empty, the generation must be non-zero, the
// identifier must be unused and the rack must still have room for a space.
func (r *ReverbRack) RegisterSpace(id string, generation uint64) (SpaceView, error) {
	return SpaceView{}, errNotImplemented
}

// RemoveSpace drops one space and its tail.
func (r *ReverbRack) RemoveSpace(id string) error {
	return errNotImplemented
}

// LoadIR assigns the initial impulse response of one space. It only succeeds
// while the space has no response loaded. The response identifier must be
// non-empty, bands must be within the configured band limit and blockFrames
// must be within the configured block size limit.
func (r *ReverbRack) LoadIR(id, irID string, bands, blockFrames int) (SpaceView, error) {
	return SpaceView{}, errNotImplemented
}

// IRInfo reports the current impulse response of one space.
func (r *ReverbRack) IRInfo(id string) (string, bool) {
	return "", false
}

// SetMix sets the dry and wet mix of one space in parts per million.
func (r *ReverbRack) SetMix(id string, mixPPM int) (SpaceView, error) {
	return SpaceView{}, errNotImplemented
}

// Mix reports the mix of one space.
func (r *ReverbRack) Mix(id string) (int, bool) {
	return 0, false
}

// SpaceInfo returns the public view of one space.
func (r *ReverbRack) SpaceInfo(id string) (SpaceView, bool) {
	return SpaceView{}, false
}

// ListSpaces returns the public view of every space ordered by space
// identifier.
func (r *ReverbRack) ListSpaces() []SpaceView {
	return nil
}

// Stats reports the counters of the rack.
func (r *ReverbRack) Stats() ReverbStats {
	return r.stats
}

// Snapshot exports the configuration, spaces, pending responses, tails, band
// energy and counters.
func (r *ReverbRack) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole rack state with a snapshot. A payload that does
// not validate completely is rejected without changing the rack.
func (r *ReverbRack) Restore(data []byte) error {
	return errNotImplemented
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
func marshalReverbSnapshot(snap reverbSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validReverbConfig reports whether the bounds are usable.
func validReverbConfig(cfg ReverbConfig) bool {
	return cfg.MaxSpaces > 0 &&
		cfg.MaxTailFrames > 0 &&
		cfg.MaxBands > 0 &&
		cfg.MaxBlockFrames > 0 &&
		cfg.MaxComparePerBlock > 0
}

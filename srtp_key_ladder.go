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

// Errors reported while establishing streams and judging packet indexes.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrDuplicateStream = errors.New("stream already established")
	ErrStreamBudget    = errors.New("stream budget exhausted")
	ErrUnknownStream   = errors.New("unknown stream")
	ErrKeyNotReady     = errors.New("session key not derived")
	ErrEpochStale      = errors.New("key epoch does not advance")
	ErrEpochBudget     = errors.New("key epoch budget exhausted")
	ErrTagLength       = errors.New("authentication tag too short")
	ErrStreamStopped   = errors.New("stream stopped")
	ErrBadSnapshot     = errors.New("malformed snapshot")
	ErrEpochMismatch   = errors.New("key epoch mismatch")
)

// Reasons recorded on a receive decision.
const (
	ReasonAccepted = "accepted"
	ReasonReplay   = "replay"
	ReasonLate     = "late"
	ReasonBadTag   = "bad-tag"
	ReasonRetired  = "retired"
)

// LadderConfig bounds one key ladder manager.
type LadderConfig struct {
	WindowSize       int
	TagLength        int
	MinTagLength     int
	MaxPacketsPerKey uint64
	KeyLifetimeTicks int64
	MaxAuthFailures  int
	MaxStreams       int
	MaxEpochs        int
}

// SessionSpec identifies one secure realtime stream.
type SessionSpec struct {
	ID            string
	MasterKeyID   string
	EstablishedAt int64
}

// SendOutcome is the disposition of one outbound packet.
type SendOutcome struct {
	Stream   string
	Epoch    uint64
	Index    uint64
	Seq      uint16
	Rollover uint32
}

// ReceiveResult is the disposition of one inbound packet.
type ReceiveResult struct {
	Accepted bool
	Epoch    uint64
	Index    uint64
	Highest  uint64
	Reason   string
}

// EpochView is the published state of one key epoch.
type EpochView struct {
	Epoch     uint64
	Highest   uint64
	Sent      uint64
	Received  uint64
	ExpiresAt int64
	Retired   bool
}

// LadderStats counts the activity of one stream.
type LadderStats struct {
	Sent            int
	Received        int
	Accepted        int
	Replayed        int
	Late            int
	AuthFailures    int
	Rollovers       int
	Rekeyed         int
	Retired         int
	Stopped         int
	ControlSent     int
	ControlAccepted int
}

// SrtpKeyLadder keeps one replay window per key epoch per stream.
type SrtpKeyLadder struct {
	cfg     LadderConfig
	mu      sync.Mutex
	streams map[string]*ladderStream
}

// ladderStream is the in-memory state of one stream.
type ladderStream struct {
	spec      SessionSpec
	epoch     uint64
	hasEpoch  bool
	stopped   bool
	epochs    []EpochView
	stats     LadderStats
	ctrlIndex uint64
	ctrlHigh  uint64
}

// NewSrtpKeyLadder builds an empty ladder manager with the given bounds.
func NewSrtpKeyLadder(cfg LadderConfig) *SrtpKeyLadder {
	return &SrtpKeyLadder{cfg: cfg}
}

// Config returns the bounds the manager was built with.
func (l *SrtpKeyLadder) Config() LadderConfig {
	return l.cfg
}

// EstablishSession registers one stream with its master key identity.
func (l *SrtpKeyLadder) EstablishSession(spec SessionSpec) error {
	return errNotImplemented
}

// DeriveSessionKey derives the session key of one epoch for a stream.
func (l *SrtpKeyLadder) DeriveSessionKey(stream string, epoch uint64, tick int64) error {
	return errNotImplemented
}

// SendPacket emits one data packet under the current epoch.
func (l *SrtpKeyLadder) SendPacket(stream string, tick int64) (SendOutcome, error) {
	return SendOutcome{}, errNotImplemented
}

// ReceivePacket authenticates one data packet and judges its index against
// the replay window.
func (l *SrtpKeyLadder) ReceivePacket(stream string, seq uint16, tag []byte, epoch uint64, tick int64) (ReceiveResult, error) {
	return ReceiveResult{}, errNotImplemented
}

// SendControlPacket emits one control packet under the control index.
func (l *SrtpKeyLadder) SendControlPacket(stream string, tick int64) (SendOutcome, error) {
	return SendOutcome{}, errNotImplemented
}

// ReceiveControlPacket authenticates and judges one control packet.
func (l *SrtpKeyLadder) ReceiveControlPacket(stream string, seq uint16, tag []byte, epoch uint64, tick int64) (ReceiveResult, error) {
	return ReceiveResult{}, errNotImplemented
}

// ExpectedTag returns the authentication tag a data packet must carry.
func (l *SrtpKeyLadder) ExpectedTag(stream string, epoch uint64, seq uint16) ([]byte, error) {
	return nil, errNotImplemented
}

// MaybeRekey starts a new key epoch when the packet or time budget is
// reached.
func (l *SrtpKeyLadder) MaybeRekey(stream string, tick int64) (bool, error) {
	return false, errNotImplemented
}

// RetireEpoch retires one key epoch of a stream.
func (l *SrtpKeyLadder) RetireEpoch(stream string, epoch uint64, tick int64) error {
	return errNotImplemented
}

// Epochs returns the key epochs of one stream in a deterministic order.
func (l *SrtpKeyLadder) Epochs(stream string) []EpochView {
	return nil
}

// HighestIndex returns the highest accepted data index of one stream.
func (l *SrtpKeyLadder) HighestIndex(stream string) (uint64, bool) {
	return 0, false
}

// Stopped reports whether one stream has been stopped.
func (l *SrtpKeyLadder) Stopped(stream string) bool {
	return false
}

// Stats reports the counters of one stream.
func (l *SrtpKeyLadder) Stats(stream string) LadderStats {
	return LadderStats{}
}

// Snapshot exports the streams, epochs, windows and counters.
func (l *SrtpKeyLadder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole manager state with a snapshot.
func (l *SrtpKeyLadder) Restore(data []byte) error {
	return errNotImplemented
}

// ladderSnapshot is the serialized form written by Snapshot.
type ladderSnapshot struct {
	Config  LadderConfig
	Streams []streamSnapshot
}

// streamSnapshot is one stream inside a snapshot.
type streamSnapshot struct {
	Spec      SessionSpec
	Epoch     uint64
	HasEpoch  bool
	Stopped   bool
	Epochs    []EpochView
	Stats     LadderStats
	CtrlIndex uint64
	CtrlHigh  uint64
}

// sortEpochs orders epochs by ascending generation.
func sortEpochs(epochs []EpochView) []EpochView {
	out := make([]EpochView, len(epochs))
	copy(out, epochs)
	sort.Slice(out, func(i, j int) bool {
		return out[i].Epoch < out[j].Epoch
	})
	return out
}

// marshalLadderSnapshot encodes a snapshot.
func marshalLadderSnapshot(snap ladderSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the ready dispatch plane.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrSocketExists     = errors.New("socket already attached")
	ErrSocketNotFound   = errors.New("socket not attached")
	ErrSocketDetached   = errors.New("socket is detached")
	ErrSocketGone       = errors.New("socket disappeared before dispatch")
	ErrSocketCap        = errors.New("socket capacity exhausted")
	ErrShardCap         = errors.New("shard capacity exhausted")
	ErrShardInvalid     = errors.New("shard index out of range")
	ErrEmptyInterest    = errors.New("interest mask is empty")
	ErrInvalidInterest  = errors.New("interest mask has unknown bits")
	ErrNotArmed         = errors.New("socket has no armed interest")
	ErrAlreadyArmed     = errors.New("socket is already armed in this epoch")
	ErrNoReady          = errors.New("shard has no ready sockets")
	ErrBallotCap        = errors.New("ballot capacity exhausted")
	ErrBallotNotFound   = errors.New("ballot not found")
	ErrBallotClaimed    = errors.New("ballot already claimed")
	ErrStaleEpoch       = errors.New("readiness epoch is stale")
	ErrBadDispatchState = errors.New("malformed dispatch state")
)

// Interest bits accepted by the plane.
const (
	InterestRead  uint32 = 1
	InterestWrite uint32 = 2
	InterestError uint32 = 4
	interestAll          = InterestRead | InterestWrite | InterestError
)

// Socket states kept by the plane.
const (
	SocketDetached = "detached"
	SocketAttached = "attached"
	SocketArmed    = "armed"
	SocketSignaled = "signaled"
)

// Ballot states kept by the plane.
const (
	BallotIssued    = "issued"
	BallotClaimed   = "claimed"
	BallotDiscarded = "discarded"
)

// DispatchConfig bounds one ready dispatch plane.
type DispatchConfig struct {
	MaxSockets       int
	MaxShards        int
	MaxBallots       int
	MaxWordsPerRound int
}

// Socket is the externally visible state of one attached connection.
type Socket struct {
	SocketID   string
	ShardID    int
	State      string
	Interest   uint32
	Epoch      uint64
	Generation uint64
}

// ReadyBit is one merged readiness signal for a socket.
type ReadyBit struct {
	SocketID string
	ShardID  int
	Mask     uint32
	Epoch    uint64
	Sequence uint64
}

// Ballot is one shard's harvest of ready sockets handed to the event loop.
type Ballot struct {
	BallotID string
	ShardID  int
	State    string
	Epoch    uint64
	Sequence uint64
	Items    []ReadyBit
	Scanned  int
	Budget   int
}

// Dispatch is one readiness result claimed from a ballot.
type Dispatch struct {
	BallotID string
	SocketID string
	ShardID  int
	Mask     uint32
	Epoch    uint64
	Sequence uint64
}

// DispatchStats counts the activity of one dispatch plane.
type DispatchStats struct {
	Sockets    int
	Armed      int
	Signaled   int
	Detached   int
	Shards     int
	Pending    int
	Ballots    int
	Dispatches int
	Merges     int
	Rounds     int
	Discarded  int
	Rejected   int
	Fenced     int
}

// ReadyDispatchPlane keeps socket interests, per-shard readiness bits and
// dispatch ballots. A socket may appear in at most one outstanding ballot
// per epoch, and disarming advances the epoch so late readiness is dropped.
type ReadyDispatchPlane struct {
	cfg     DispatchConfig
	mu      sync.Mutex
	epoch   uint64
	seq     uint64
	sockets map[string]*socketRecord
	shards  map[int]*shardRecord
	ballots map[string]*Ballot
	stats   DispatchStats
}

// socketRecord is one socket and its pending readiness bit.
type socketRecord struct {
	socket     Socket
	pending    ReadyBit
	hasPending bool
}

// shardRecord is one shard's ready bitmap and harvest order.
type shardRecord struct {
	pending []string
	harvest int
}

// NewReadyDispatchPlane builds an empty plane with the given bounds.
func NewReadyDispatchPlane(cfg DispatchConfig) *ReadyDispatchPlane {
	return &ReadyDispatchPlane{
		cfg:     cfg,
		epoch:   1,
		seq:     1,
		sockets: make(map[string]*socketRecord),
		shards:  make(map[int]*shardRecord),
		ballots: make(map[string]*Ballot),
	}
}

// ApplyLimits replaces the bounds of the plane.
func (p *ReadyDispatchPlane) ApplyLimits(cfg DispatchConfig) error {
	return errNotImplemented
}

// Limits returns the bounds the plane was built with.
func (p *ReadyDispatchPlane) Limits() DispatchConfig {
	return p.cfg
}

// Epoch reports the current readiness epoch.
func (p *ReadyDispatchPlane) Epoch() uint64 {
	return 0
}

// Stats reports the counters of the plane.
func (p *ReadyDispatchPlane) Stats() DispatchStats {
	return DispatchStats{}
}

// validDispatchConfig reports whether the bounds are usable.
func validDispatchConfig(cfg DispatchConfig) bool {
	return cfg.MaxSockets > 0 && cfg.MaxShards > 0 &&
		cfg.MaxBallots > 0 && cfg.MaxWordsPerRound > 0
}

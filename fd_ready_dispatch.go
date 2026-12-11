package task

import (
	"errors"
	"sync"
)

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

// Compact per-socket state codes.
const (
	stateAttached uint8 = 1
	stateArmed    uint8 = 2
	stateSignaled uint8 = 3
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
	mu sync.Mutex

	cfg DispatchConfig

	// Monotonic facts of the plane. Epoch is the readiness fence, seq backs
	// readiness and ballot ordering and generation backs socket identity.
	epoch      uint64
	seq        uint64
	generation uint64

	// Socket interest table stored structure-of-arrays so one hundred
	// thousand connections stay inside the resident memory budget.
	ids      map[string]int32
	names    []string
	free     []int32
	shardOf  []int32
	code     []uint8
	interest []uint32
	epochs   []uint64
	gens     []uint64
	ready    []uint32
	readySeq []uint64
	pos      []int32

	// Shard readiness bits plus the bounded harvest order.
	shards map[int]*shardData

	// Ballot ledger and the fence of detached socket identities.
	ballots     map[string]*ballotRecord
	outstanding int
	detached    map[string]uint64

	stats DispatchStats
}

// shardData is one shard's readiness bitmap and ring of pending slots.
type shardData struct {
	order   []int32
	head    int
	bitmap  []uint64
	pending int
	sockets int
}

// ballotRecord is one ledger entry. Items are retained only while the ballot
// is issued; claimed or discarded ballots collapse to a compact tombstone.
type ballotRecord struct {
	id      string
	shardID int
	state   string
	epoch   uint64
	seq     uint64
	scanned int
	budget  int
	items   []ReadyBit
}

// NewReadyDispatchPlane builds an empty plane with the given bounds.
func NewReadyDispatchPlane(cfg DispatchConfig) *ReadyDispatchPlane {
	return &ReadyDispatchPlane{
		cfg:        cfg,
		epoch:      1,
		seq:        1,
		generation: 0,
		ids:        make(map[string]int32),
		shards:     make(map[int]*shardData),
		ballots:    make(map[string]*ballotRecord),
		detached:   make(map[string]uint64),
	}
}

// ApplyLimits replaces the bounds of the plane.
func (p *ReadyDispatchPlane) ApplyLimits(cfg DispatchConfig) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validDispatchConfig(cfg) {
		p.stats.Rejected++
		return ErrInvalidArgument
	}
	p.cfg = cfg
	return nil
}

// Limits returns the bounds the plane was built with.
func (p *ReadyDispatchPlane) Limits() DispatchConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// Epoch reports the current readiness epoch.
func (p *ReadyDispatchPlane) Epoch() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.epoch
}

// Stats reports the counters of the plane.
func (p *ReadyDispatchPlane) Stats() DispatchStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	stats := p.stats
	stats.Sockets = len(p.ids)
	stats.Shards = len(p.shards)
	stats.Pending = p.pendingTotalLocked()
	return stats
}

// validDispatchConfig reports whether the bounds are usable.
func validDispatchConfig(cfg DispatchConfig) bool {
	return cfg.MaxSockets > 0 && cfg.MaxShards > 0 &&
		cfg.MaxBallots > 0 && cfg.MaxWordsPerRound > 0
}

// rejectLocked records one refused operation.
func (p *ReadyDispatchPlane) rejectLocked() {
	p.stats.Rejected++
}

// advanceEpochLocked moves one socket past its current readiness fence and
// keeps the plane epoch at least as new as every socket epoch.
func (p *ReadyDispatchPlane) advanceEpochLocked(slot int32) {
	p.epochs[slot]++
	if p.epochs[slot] > p.epoch {
		p.epoch = p.epochs[slot]
	}
}

// lookupLocked resolves a socket identity to a live slot.
func (p *ReadyDispatchPlane) lookupLocked(socketID string) (int32, error) {
	encoded, ok := p.ids[socketID]
	if !ok {
		if _, detached := p.detached[socketID]; detached {
			return 0, ErrSocketDetached
		}
		return 0, ErrSocketNotFound
	}
	return encoded - 1, nil
}

// allocSlotLocked hands out a recycled or fresh socket slot.
func (p *ReadyDispatchPlane) allocSlotLocked() int32 {
	if n := len(p.free); n > 0 {
		slot := p.free[n-1]
		p.free = p.free[:n-1]
		return slot
	}
	slot := int32(len(p.shardOf))
	p.names = append(p.names, "")
	p.shardOf = append(p.shardOf, 0)
	p.code = append(p.code, 0)
	p.interest = append(p.interest, 0)
	p.epochs = append(p.epochs, 0)
	p.gens = append(p.gens, 0)
	p.ready = append(p.ready, 0)
	p.readySeq = append(p.readySeq, 0)
	p.pos = append(p.pos, -1)
	return slot
}

// releaseSlotLocked retires a slot so its storage can be reattached.
func (p *ReadyDispatchPlane) releaseSlotLocked(slot int32) {
	p.pos[slot] = -1
	p.free = append(p.free, slot)
}

// shardLocked returns the shard record, creating it on first attachment.
func (p *ReadyDispatchPlane) shardLocked(shardID int) *shardData {
	shard := p.shards[shardID]
	if shard == nil {
		shard = &shardData{}
		p.shards[shardID] = shard
	}
	return shard
}

// ensureBitmapLocked grows a shard bitmap until slot maps to a word.
func (shard *shardData) ensureBitmapLocked(slot int32) {
	want := int(slot/64) + 1
	if len(shard.bitmap) >= want {
		return
	}
	grown := make([]uint64, want)
	copy(grown, shard.bitmap)
	shard.bitmap = grown
}

// setBitLocked marks one slot ready in the shard bitmap.
func (shard *shardData) setBitLocked(slot int32) {
	shard.ensureBitmapLocked(slot)
	shard.bitmap[slot/64] |= 1 << uint(slot%64)
}

// clearBitLocked removes one slot from the shard bitmap.
func (shard *shardData) clearBitLocked(slot int32) {
	word := slot / 64
	if int(word) < len(shard.bitmap) {
		shard.bitmap[word] &^= 1 << uint(slot%64)
	}
}

// removePendingLocked pulls one socket out of its shard readiness facts.
func (p *ReadyDispatchPlane) removePendingLocked(slot int32) {
	if p.pos[slot] < 0 {
		return
	}
	shard := p.shards[int(p.shardOf[slot])]
	shard.clearBitLocked(slot)
	if p.pos[slot] < int32(len(shard.order)) {
		shard.order[p.pos[slot]] = -1
	}
	p.pos[slot] = -1
	p.ready[slot] = 0
	p.readySeq[slot] = 0
	shard.pending--
}

// pendingTotalLocked sums pending bits across every shard.
func (p *ReadyDispatchPlane) pendingTotalLocked() int {
	total := 0
	for _, shard := range p.shards {
		total += shard.pending
	}
	return total
}

// socketViewLocked builds the public view of one socket.
func (p *ReadyDispatchPlane) socketViewLocked(slot int32) Socket {
	state := SocketAttached
	switch p.code[slot] {
	case stateArmed:
		state = SocketArmed
	case stateSignaled:
		state = SocketSignaled
	}
	return Socket{
		SocketID:   p.slotIDLocked(slot),
		ShardID:    int(p.shardOf[slot]),
		State:      state,
		Interest:   p.interest[slot],
		Epoch:      p.epochs[slot],
		Generation: p.gens[slot],
	}
}

// slotIDLocked reverse maps a slot to its socket identity.
func (p *ReadyDispatchPlane) slotIDLocked(slot int32) string {
	return p.names[slot]
}

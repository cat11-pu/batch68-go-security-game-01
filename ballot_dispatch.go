package task

import (
	"bytes"
	"encoding/gob"
)

// Harvest scans one shard's readiness bitmap up to the per-round word budget
// and issues one ballot for the ready sockets.
func (p *ReadyDispatchPlane) Harvest(shardID int) (Ballot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	shard := p.shards[shardID]
	if shard == nil || shard.pending == 0 {
		p.rejectLocked()
		return Ballot{}, ErrNoReady
	}
	if p.outstanding >= p.cfg.MaxBallots {
		p.rejectLocked()
		return Ballot{}, ErrBallotCap
	}

	budget := p.cfg.MaxWordsPerRound
	items := make([]ReadyBit, 0, budget)
	scanned := 0

	// The ring only carries live pending slots; harvesting never walks more
	// than the per-round word budget, leftover readiness stays for next round.
	for scanned < budget && shard.head < len(shard.order) {
		slot := shard.order[shard.head]
		shard.head++
		if slot < 0 {
			continue
		}

		shard.clearBitLocked(slot)
		p.pos[slot] = -1
		shard.pending--
		scanned++

		// The snapshot epoch is the claim-time fence: if the socket is later
		// disarmed or detached, the whole ballot is rejected as stale.
		items = append(items, ReadyBit{
			SocketID: p.names[slot],
			ShardID:  shardID,
			Mask:     p.ready[slot],
			Epoch:    p.epochs[slot],
			Sequence: p.readySeq[slot],
		})
		p.ready[slot] = 0
		p.readySeq[slot] = 0
		if p.code[slot] == stateSignaled {
			p.code[slot] = stateArmed
		}
	}

	if len(items) == 0 {
		p.rejectLocked()
		return Ballot{}, ErrNoReady
	}

	p.seq++
	ballotID := p.ballotIDLocked()
	record := &ballotRecord{
		id:      ballotID,
		shardID: shardID,
		state:   BallotIssued,
		epoch:   p.epoch,
		seq:     p.seq,
		scanned: scanned,
		budget:  budget,
		items:   items,
	}
	p.ballots[ballotID] = record
	p.outstanding++
	p.stats.Ballots++
	p.stats.Rounds++

	return p.ballotViewLocked(record), nil
}

// Claim converts one issued ballot into dispatches and marks it claimed. A
// ballot can be claimed at most once.
func (p *ReadyDispatchPlane) Claim(ballotID string) ([]Dispatch, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record := p.ballots[ballotID]
	if record == nil {
		p.rejectLocked()
		return nil, ErrBallotNotFound
	}
	switch record.state {
	case BallotClaimed:
		p.rejectLocked()
		return nil, ErrBallotClaimed
	case BallotDiscarded:
		p.rejectLocked()
		return nil, ErrBallotNotFound
	}

	// Reconcile every item against the current fence: a socket disarmed or
	// detached after harvesting invalidates the whole ballot, so no late
	// readiness from an old epoch reaches the upper layer.
	for _, item := range record.items {
		slot, err := p.lookupLocked(item.SocketID)
		if err != nil || p.epochs[slot] != item.Epoch {
			p.rejectLocked()
			p.stats.Fenced++
			return nil, ErrStaleEpoch
		}
	}

	dispatches := make([]Dispatch, 0, len(record.items))
	for _, item := range record.items {
		dispatches = append(dispatches, Dispatch{
			BallotID: record.id,
			SocketID: item.SocketID,
			ShardID:  item.ShardID,
			Mask:     item.Mask,
			Epoch:    item.Epoch,
			Sequence: item.Sequence,
		})
	}

	record.state = BallotClaimed
	record.items = nil
	p.outstanding--
	p.stats.Dispatches += len(dispatches)

	return dispatches, nil
}

// Discard retires one issued ballot without dispatching it.
func (p *ReadyDispatchPlane) Discard(ballotID string) (Ballot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record := p.ballots[ballotID]
	if record == nil {
		p.rejectLocked()
		return Ballot{}, ErrBallotNotFound
	}
	if record.state != BallotIssued {
		p.rejectLocked()
		if record.state == BallotClaimed {
			return Ballot{}, ErrBallotClaimed
		}
		return Ballot{}, ErrBallotNotFound
	}

	record.state = BallotDiscarded
	record.items = nil
	p.outstanding--
	p.stats.Discarded++

	return p.ballotViewLocked(record), nil
}

// BallotState returns the public view of one ballot.
func (p *ReadyDispatchPlane) BallotState(ballotID string) (Ballot, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	record := p.ballots[ballotID]
	if record == nil {
		return Ballot{}, false
	}
	return p.ballotViewLocked(record), true
}

// ballotViewLocked copies one ledger entry into its public shape.
func (p *ReadyDispatchPlane) ballotViewLocked(record *ballotRecord) Ballot {
	items := record.items
	if items == nil && record.state == BallotIssued {
		items = []ReadyBit{}
	}
	return Ballot{
		BallotID: record.id,
		ShardID:  record.shardID,
		State:    record.state,
		Epoch:    record.epoch,
		Sequence: record.seq,
		Items:    items,
		Scanned:  record.scanned,
		Budget:   record.budget,
	}
}

// DispatchCount reports how many ready items were dispatched.
func (p *ReadyDispatchPlane) DispatchCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Dispatches
}

// MergeCount reports how many repeated readiness signals were merged.
func (p *ReadyDispatchPlane) MergeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Merges
}

// RejectCount reports how many operations were refused.
func (p *ReadyDispatchPlane) RejectCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Rejected
}

// dispatchEnvelope is the opaque, whole-state snapshot of one plane.
type dispatchEnvelope struct {
	Magic      string
	Epoch      uint64
	Seq        uint64
	Generation uint64
	Config     DispatchConfig
	Stats      DispatchStats
	Sockets    []frozenSocket
	Shards     map[int]frozenShard
	Ballots    []frozenBallot
	Detached   map[string]uint64
	Free       []int32
}

type frozenSocket struct {
	ID       string
	Slot     int32
	ShardID  int32
	Code     uint8
	Interest uint32
	Epoch    uint64
	Gen      uint64
	Ready    uint32
	ReadySeq uint64
	Pos      int32
}

type frozenShard struct {
	Order   []int32
	Head    int
	Bitmap  []uint64
	Pending int
	Sockets int
}

type frozenBallot struct {
	ID      string
	ShardID int
	State   string
	Epoch   uint64
	Seq     uint64
	Scanned int
	Budget  int
	Items   []ReadyBit
}

const dispatchEnvelopeMagic = "gsb-ready-dispatch-v1"

// FreezeDispatch exports sockets, pending bits, ballots and counters as
// opaque bytes.
func (p *ReadyDispatchPlane) FreezeDispatch() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	envelope := dispatchEnvelope{
		Magic:      dispatchEnvelopeMagic,
		Epoch:      p.epoch,
		Seq:        p.seq,
		Generation: p.generation,
		Config:     p.cfg,
		Stats:      p.stats,
		Detached:   p.detached,
		Free:       p.free,
	}

	for slot := range p.shardOf {
		encoded, ok := p.ids[p.names[slot]]
		if !ok || encoded != int32(slot)+1 {
			continue
		}
		envelope.Sockets = append(envelope.Sockets, frozenSocket{
			ID:       p.names[slot],
			Slot:     int32(slot),
			ShardID:  p.shardOf[slot],
			Code:     p.code[slot],
			Interest: p.interest[slot],
			Epoch:    p.epochs[slot],
			Gen:      p.gens[slot],
			Ready:    p.ready[slot],
			ReadySeq: p.readySeq[slot],
			Pos:      p.pos[slot],
		})
	}

	envelope.Shards = make(map[int]frozenShard, len(p.shards))
	for shardID, shard := range p.shards {
		envelope.Shards[shardID] = frozenShard{
			Order:   shard.order,
			Head:    shard.head,
			Bitmap:  shard.bitmap,
			Pending: shard.pending,
			Sockets: shard.sockets,
		}
	}

	for _, record := range p.ballots {
		envelope.Ballots = append(envelope.Ballots, frozenBallot{
			ID:      record.id,
			ShardID: record.shardID,
			State:   record.state,
			Epoch:   record.epoch,
			Seq:     record.seq,
			Scanned: record.scanned,
			Budget:  record.budget,
			Items:   record.items,
		})
	}

	var buffer bytes.Buffer
	if err := gob.NewEncoder(&buffer).Encode(&envelope); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// LoadDispatch replaces the whole plane state with frozen bytes. A rejected
// load never mutates the live interest table or ballot ledger.
func (p *ReadyDispatchPlane) LoadDispatch(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(data) == 0 {
		p.rejectLocked()
		return ErrBadDispatchState
	}

	var envelope dispatchEnvelope
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&envelope); err != nil {
		p.rejectLocked()
		return ErrBadDispatchState
	}
	if envelope.Magic != dispatchEnvelopeMagic {
		p.rejectLocked()
		return ErrBadDispatchState
	}
	if !validDispatchConfig(envelope.Config) {
		p.rejectLocked()
		return ErrBadDispatchState
	}

	restored := NewReadyDispatchPlane(envelope.Config)
	restored.epoch = envelope.Epoch
	restored.seq = envelope.Seq
	restored.generation = envelope.Generation
	restored.stats = envelope.Stats
	restored.free = append(restored.free, envelope.Free...)
	restored.detached = envelope.Detached
	if restored.detached == nil {
		restored.detached = make(map[string]uint64)
	}

	maxSlot := int32(-1)
	for _, frozen := range envelope.Sockets {
		if frozen.Slot > maxSlot {
			maxSlot = frozen.Slot
		}
	}
	if maxSlot >= 0 {
		restored.names = make([]string, maxSlot+1)
		restored.shardOf = make([]int32, maxSlot+1)
		restored.code = make([]uint8, maxSlot+1)
		restored.interest = make([]uint32, maxSlot+1)
		restored.epochs = make([]uint64, maxSlot+1)
		restored.gens = make([]uint64, maxSlot+1)
		restored.ready = make([]uint32, maxSlot+1)
		restored.readySeq = make([]uint64, maxSlot+1)
		restored.pos = make([]int32, maxSlot+1)
		for slot := range restored.pos {
			restored.pos[slot] = -1
		}
	}

	for _, frozen := range envelope.Sockets {
		slot := frozen.Slot
		if slot < 0 || int(slot) >= len(restored.names) || frozen.ID == "" {
			p.rejectLocked()
			return ErrBadDispatchState
		}
		if _, dup := restored.ids[frozen.ID]; dup {
			p.rejectLocked()
			return ErrBadDispatchState
		}
		restored.names[slot] = frozen.ID
		restored.ids[frozen.ID] = slot + 1
		restored.shardOf[slot] = frozen.ShardID
		restored.code[slot] = frozen.Code
		restored.interest[slot] = frozen.Interest
		restored.epochs[slot] = frozen.Epoch
		restored.gens[slot] = frozen.Gen
		restored.ready[slot] = frozen.Ready
		restored.readySeq[slot] = frozen.ReadySeq
		restored.pos[slot] = frozen.Pos
	}

	for shardID, frozen := range envelope.Shards {
		if shardID < 0 || shardID >= envelope.Config.MaxShards {
			p.rejectLocked()
			return ErrBadDispatchState
		}
		restored.shards[shardID] = &shardData{
			order:   append([]int32(nil), frozen.Order...),
			head:    frozen.Head,
			bitmap:  append([]uint64(nil), frozen.Bitmap...),
			pending: frozen.Pending,
			sockets: frozen.Sockets,
		}
	}

	for _, frozen := range envelope.Ballots {
		if frozen.ID == "" {
			p.rejectLocked()
			return ErrBadDispatchState
		}
		if _, dup := restored.ballots[frozen.ID]; dup {
			p.rejectLocked()
			return ErrBadDispatchState
		}
		restored.ballots[frozen.ID] = &ballotRecord{
			id:      frozen.ID,
			shardID: frozen.ShardID,
			state:   frozen.State,
			epoch:   frozen.Epoch,
			seq:     frozen.Seq,
			scanned: frozen.Scanned,
			budget:  frozen.Budget,
			items:   append([]ReadyBit(nil), frozen.Items...),
		}
		if frozen.State == BallotIssued {
			restored.outstanding++
		}
	}

	// Swap only after the whole frozen state has been validated and rebuilt.
	p.cfg = restored.cfg
	p.epoch = restored.epoch
	p.seq = restored.seq
	p.generation = restored.generation
	p.ids = restored.ids
	p.names = restored.names
	p.free = restored.free
	p.shardOf = restored.shardOf
	p.code = restored.code
	p.interest = restored.interest
	p.epochs = restored.epochs
	p.gens = restored.gens
	p.ready = restored.ready
	p.readySeq = restored.readySeq
	p.pos = restored.pos
	p.shards = restored.shards
	p.ballots = restored.ballots
	p.outstanding = restored.outstanding
	p.detached = restored.detached
	p.stats = restored.stats
	return nil
}

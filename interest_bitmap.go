package task

import "fmt"

// Attach registers one connection on a shard and gives it the attached
// state.
func (p *ReadyDispatchPlane) Attach(socketID string, shardID int) (Socket, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if socketID == "" || shardID < 0 {
		p.rejectLocked()
		return Socket{}, ErrInvalidArgument
	}
	if _, exists := p.ids[socketID]; exists {
		p.rejectLocked()
		return Socket{}, ErrSocketExists
	}
	if _, detached := p.detached[socketID]; detached {
		p.rejectLocked()
		return Socket{}, ErrSocketDetached
	}
	if shardID >= p.cfg.MaxShards {
		p.rejectLocked()
		return Socket{}, ErrShardCap
	}
	if len(p.ids) >= p.cfg.MaxSockets {
		p.rejectLocked()
		return Socket{}, ErrSocketCap
	}

	slot := p.allocSlotLocked()
	shard := p.shardLocked(shardID)
	shard.sockets++

	p.names[slot] = socketID
	p.ids[socketID] = slot + 1
	p.shardOf[slot] = int32(shardID)
	p.code[slot] = stateAttached
	p.interest[slot] = 0
	p.epochs[slot] = 1
	p.generation++
	p.gens[slot] = p.generation
	p.ready[slot] = 0
	p.readySeq[slot] = 0
	p.pos[slot] = -1

	return p.socketViewLocked(slot), nil
}

// ArmInterest replaces the interest mask of one socket and advances its
// epoch.
func (p *ReadyDispatchPlane) ArmInterest(socketID string, mask uint32) (Socket, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	slot, err := p.lookupLocked(socketID)
	if err != nil {
		p.rejectLocked()
		return Socket{}, err
	}
	if mask == 0 {
		p.rejectLocked()
		return Socket{}, ErrEmptyInterest
	}
	if mask&^interestAll != 0 {
		p.rejectLocked()
		return Socket{}, ErrInvalidInterest
	}
	if p.code[slot] == stateArmed || p.code[slot] == stateSignaled {
		p.rejectLocked()
		return Socket{}, ErrAlreadyArmed
	}

	p.advanceEpochLocked(slot)
	p.interest[slot] = mask
	p.code[slot] = stateArmed
	p.stats.Armed++

	return p.socketViewLocked(slot), nil
}

// Signal merges one readiness mask into the pending bit of a socket. Repeated
// signals on the same socket stay one pending item.
func (p *ReadyDispatchPlane) Signal(socketID string, mask uint32) (ReadyBit, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	slot, err := p.lookupLocked(socketID)
	if err != nil {
		p.rejectLocked()
		return ReadyBit{}, err
	}
	if mask == 0 {
		p.rejectLocked()
		return ReadyBit{}, ErrEmptyInterest
	}
	if mask&^interestAll != 0 {
		p.rejectLocked()
		return ReadyBit{}, ErrInvalidInterest
	}
	if p.code[slot] == stateAttached {
		p.rejectLocked()
		return ReadyBit{}, ErrNotArmed
	}

	shard := p.shards[int(p.shardOf[slot])]
	if p.pos[slot] < 0 {
		// One claimable item per socket: the slot occupies exactly one
		// bitmap bit and one ring position per epoch.
		shard.setBitLocked(slot)
		p.pos[slot] = int32(len(shard.order))
		shard.order = append(shard.order, slot)
		shard.pending++
		p.seq++
		p.readySeq[slot] = p.seq
		p.stats.Signaled++
	} else {
		p.stats.Merges++
	}

	p.ready[slot] |= mask
	p.code[slot] = stateSignaled

	return ReadyBit{
		SocketID: socketID,
		ShardID:  int(p.shardOf[slot]),
		Mask:     p.ready[slot],
		Epoch:    p.epochs[slot],
		Sequence: p.readySeq[slot],
	}, nil
}

// Disarm clears the interest and pending readiness of one socket and fences
// every readiness bit from the previous epoch.
func (p *ReadyDispatchPlane) Disarm(socketID string) (Socket, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	slot, err := p.lookupLocked(socketID)
	if err != nil {
		p.rejectLocked()
		return Socket{}, err
	}

	p.removePendingLocked(slot)
	p.advanceEpochLocked(slot)
	p.interest[slot] = 0
	p.code[slot] = stateAttached

	return p.socketViewLocked(slot), nil
}

// Detach removes one socket and discards its pending readiness.
func (p *ReadyDispatchPlane) Detach(socketID string) (Socket, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	slot, err := p.lookupLocked(socketID)
	if err != nil {
		p.rejectLocked()
		return Socket{}, err
	}

	shardID := int(p.shardOf[slot])
	view := p.socketViewLocked(slot)

	p.removePendingLocked(slot)
	p.advanceEpochLocked(slot)
	p.generation++

	shard := p.shards[shardID]
	shard.sockets--
	if shard.sockets == 0 {
		delete(p.shards, shardID)
	}

	delete(p.ids, socketID)
	p.releaseSlotLocked(slot)
	p.detached[socketID] = p.generation
	p.stats.Detached++

	view.State = SocketDetached
	view.Interest = 0
	view.Epoch = p.epochs[slot]
	view.Generation = p.generation
	return view, nil
}

// SocketState returns the public view of one socket.
func (p *ReadyDispatchPlane) SocketState(socketID string) (Socket, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	slot, err := p.lookupLocked(socketID)
	if err != nil {
		return Socket{}, false
	}
	return p.socketViewLocked(slot), true
}

// InterestOf reports the armed interest mask of one socket.
func (p *ReadyDispatchPlane) InterestOf(socketID string) uint32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	slot, err := p.lookupLocked(socketID)
	if err != nil {
		return 0
	}
	return p.interest[slot]
}

// PendingCount reports how many sockets on one shard have a pending ready
// bit.
func (p *ReadyDispatchPlane) PendingCount(shardID int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	shard := p.shards[shardID]
	if shard == nil {
		return 0
	}
	return shard.pending
}

// ShardCount reports how many shards currently hold attached sockets.
func (p *ReadyDispatchPlane) ShardCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.shards)
}

// ballotIDLocked renders the next ledger key.
func (p *ReadyDispatchPlane) ballotIDLocked() string {
	return fmt.Sprintf("ballot-%d", p.seq)
}

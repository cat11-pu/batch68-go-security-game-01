package task

import "fmt"

// IssueTicket records one open admission ticket for an owner.
func (l *AdmissionLedger) IssueTicket(owner string) (Ticket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if owner == "" {
		return Ticket{}, l.rejectLocked(ErrInvalidArgument)
	}
	if _, ok := l.ownerActive[owner]; ok {
		return Ticket{}, l.rejectLocked(ErrTicketExists)
	}
	if len(l.tickets) >= l.cfg.MaxTickets {
		return Ticket{}, l.rejectLocked(ErrTicketCap)
	}

	seq := l.ticketSeq
	l.ticketSeq++
	id := fmt.Sprintf("tkt-%d", seq)
	t := &ticketRecord{
		ticket: Ticket{
			TicketID: id,
			Owner:    owner,
			State:    TicketOpen,
			Epoch:    l.epoch,
			Sequence: seq,
		},
		held: make(map[string]struct{}),
		node: l.index.addNode(),
	}
	l.tickets[id] = t
	l.ownerActive[owner] = id
	l.stats.Tickets++
	l.stats.Open++
	return t.ticket, nil
}

// CloseTicket removes one terminal ticket from the ledger.
func (l *AdmissionLedger) CloseTicket(ticketID string) (Ticket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if ticketID == "" {
		return Ticket{}, l.rejectLocked(ErrInvalidArgument)
	}
	t := l.tickets[ticketID]
	if t == nil {
		return Ticket{}, l.rejectLocked(ErrTicketNotFound)
	}
	switch t.ticket.State {
	case TicketReleased:
		l.stats.Released--
	case TicketExpired:
		l.stats.Expired--
	default:
		return Ticket{}, l.rejectLocked(ErrTicketNotTerminal)
	}
	if len(t.held) != 0 || t.queue != nil {
		return Ticket{}, l.rejectLocked(ErrStillHeld)
	}

	delete(l.tickets, ticketID)
	delete(l.edges, ticketID)
	l.index.releaseNode(t.node)
	if l.ownerActive[t.ticket.Owner] == ticketID {
		delete(l.ownerActive, t.ticket.Owner)
	}
	l.stats.Tickets--
	l.stats.Closed++
	t.ticket.State = TicketClosed
	t.ticket.HeldLock = ""
	return t.ticket, nil
}

// ArmWait admits one wait edge from a ticket to a lock. An edge that would
// close a wait cycle is refused without changing the graph.
func (l *AdmissionLedger) ArmWait(ticketID, lockID string) (WaitEdge, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if ticketID == "" || lockID == "" {
		return WaitEdge{}, l.rejectLocked(ErrInvalidArgument)
	}
	t := l.tickets[ticketID]
	if t == nil {
		return WaitEdge{}, l.rejectLocked(ErrTicketNotFound)
	}

	if e := l.edges[ticketID]; e != nil {
		if e.edge.State == EdgeAdmitted {
			return WaitEdge{}, l.rejectLocked(ErrAlreadyQueued)
		}
		// A fresh attempt supersedes the old cleared record, including when
		// the new edge is refused below.
		delete(l.edges, ticketID)
	}
	if t.queue != nil {
		return WaitEdge{}, l.rejectLocked(ErrAlreadyQueued)
	}
	if t.ticket.State != TicketOpen && t.ticket.State != TicketGranted {
		return WaitEdge{}, l.rejectLocked(ErrTicketNotOpen)
	}

	lock := l.locks[lockID]
	if lock != nil && lock.view.State == LockHeld {
		holder := l.tickets[lock.view.Holder]
		if lock.view.Holder == ticketID || (holder != nil && holder.ticket.Owner == t.ticket.Owner) {
			return WaitEdge{}, l.rejectLocked(ErrSelfHold)
		}
	}
	if _, held := t.held[lockID]; held {
		return WaitEdge{}, l.rejectLocked(ErrSelfHold)
	}

	if lock == nil {
		if len(l.locks) >= l.cfg.MaxLocks {
			return WaitEdge{}, l.rejectLocked(ErrLockCap)
		}
	} else if lock.view.QueueDepth >= l.cfg.MaxQueueDepth {
		l.stats.QueueOverflows++
		return WaitEdge{}, l.rejectLocked(ErrQueueDepth)
	}

	if lock != nil && l.index.connected(t.node, lock.node) {
		l.stats.CycleRefusals++
		// A refused edge is not registered and the ticket keeps its state,
		// but the attempt is still accounted for in the admission counters.
		l.stats.Waiting++
		l.stats.WaitEdges++
		return WaitEdge{}, l.rejectLocked(ErrCycleRefused)
	}

	if lock == nil {
		lock = &lockRecord{
			view: LockView{LockID: lockID, State: LockIdle, Epoch: l.epoch},
			node: l.index.addNode(),
		}
		l.locks[lockID] = lock
		l.stats.Locks++
	}

	seq := l.edgeSeq
	l.edgeSeq++
	edge := WaitEdge{
		TicketID: ticketID,
		LockID:   lockID,
		Owner:    t.ticket.Owner,
		Epoch:    lock.view.Epoch,
		State:    EdgeAdmitted,
		Sequence: seq,
	}
	l.edges[ticketID] = &edgeRecord{edge: edge}
	l.enqueueLocked(t, lock)
	l.index.link(t.node, lock.node)
	l.stats.WaitEdges++

	switch t.ticket.State {
	case TicketOpen:
		l.stats.Open--
	case TicketGranted:
		l.stats.Granted--
	}
	t.ticket.State = TicketWaiting
	l.stats.Waiting++
	l.syncHeldLockLocked(t)
	return edge, nil
}

// CancelWait withdraws the wait edge of one ticket.
func (l *AdmissionLedger) CancelWait(ticketID string) (Ticket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if ticketID == "" {
		return Ticket{}, l.rejectLocked(ErrInvalidArgument)
	}
	t := l.tickets[ticketID]
	if t == nil {
		return Ticket{}, l.rejectLocked(ErrTicketNotFound)
	}
	if t.queue == nil || !l.hasAdmittedEdgeLocked(ticketID) {
		return Ticket{}, l.rejectLocked(ErrNotQueued)
	}

	l.clearWaitEdgeLocked(t, true)
	l.stats.Waiting--
	t.ticket.Epoch = l.epoch
	if len(t.held) > 0 {
		t.ticket.State = TicketGranted
		l.stats.Granted++
	} else {
		t.ticket.State = TicketOpen
		l.stats.Open++
	}
	l.syncHeldLockLocked(t)
	return t.ticket, nil
}

// ExpireTicket retires one ticket, clears its wait edge and advances the
// epoch of every lock it was queued on.
func (l *AdmissionLedger) ExpireTicket(ticketID string) (Ticket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if ticketID == "" {
		return Ticket{}, l.rejectLocked(ErrInvalidArgument)
	}
	t := l.tickets[ticketID]
	if t == nil {
		return Ticket{}, l.rejectLocked(ErrTicketNotFound)
	}
	switch t.ticket.State {
	case TicketOpen, TicketWaiting:
	default:
		return Ticket{}, l.rejectLocked(ErrTicketNotOpen)
	}

	if t.queue != nil && l.hasAdmittedEdgeLocked(ticketID) {
		l.clearWaitEdgeLocked(t, true)
	}
	for _, heldLock := range append([]string(nil), t.heldOrder...) {
		lock := l.locks[heldLock]
		if lock == nil || lock.view.Holder != ticketID {
			continue
		}
		l.index.cut(lock.node, t.node)
		delete(t.held, heldLock)
		lock.view.State = LockIdle
		lock.view.Holder = ""
		l.stats.HeldLocks--
	}
	t.heldOrder = t.heldOrder[:0]

	switch t.ticket.State {
	case TicketOpen:
		l.stats.Open--
	case TicketWaiting:
		l.stats.Waiting--
	}
	t.ticket.State = TicketExpired
	t.ticket.HeldLock = ""
	t.ticket.Epoch = l.epoch
	delete(l.ownerActive, t.ticket.Owner)
	l.stats.Expired++
	l.stats.Expirations++
	return t.ticket, nil
}

// TicketState returns the public view of one ticket.
func (l *AdmissionLedger) TicketState(ticketID string) (Ticket, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.tickets[ticketID]
	if t == nil {
		return Ticket{}, false
	}
	return t.ticket, true
}

// EdgeOf returns the wait edge of one ticket.
func (l *AdmissionLedger) EdgeOf(ticketID string) (WaitEdge, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.edges[ticketID]
	if e == nil {
		return WaitEdge{}, false
	}
	return e.edge, true
}

// WaitDepth reports the number of tickets on the wait chain starting at one
// ticket.
func (l *AdmissionLedger) WaitDepth(ticketID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	t := l.tickets[ticketID]
	if t == nil || isTerminalTicket(t.ticket.State) {
		return 0
	}
	depth := 0
	current := ticketID
	for hops := 0; hops <= len(l.tickets); hops++ {
		t = l.tickets[current]
		if t == nil || isTerminalTicket(t.ticket.State) {
			break
		}
		depth++
		e := l.edges[current]
		if e == nil || e.edge.State != EdgeAdmitted {
			break
		}
		lock := l.locks[e.edge.LockID]
		if lock == nil || lock.view.State != LockHeld || lock.view.Holder == "" || lock.view.Holder == current {
			break
		}
		current = lock.view.Holder
	}
	return depth
}

func (l *AdmissionLedger) rejectLocked(err error) error {
	l.stats.Rejections++
	return err
}

func (l *AdmissionLedger) hasAdmittedEdgeLocked(ticketID string) bool {
	e := l.edges[ticketID]
	return e != nil && e.edge.State == EdgeAdmitted
}

func (l *AdmissionLedger) enqueueLocked(t *ticketRecord, lock *lockRecord) {
	node := &queueNode{ticketID: t.ticket.TicketID, lock: lock, prev: lock.tail}
	if lock.tail == nil {
		lock.head = node
	} else {
		lock.tail.next = node
	}
	lock.tail = node
	lock.view.QueueDepth++
	t.queue = node
}

func (l *AdmissionLedger) dequeueLocked(t *ticketRecord) {
	node := t.queue
	if node == nil {
		return
	}
	lock := node.lock
	if node.prev == nil {
		lock.head = node.next
	} else {
		node.prev.next = node.next
	}
	if node.next == nil {
		lock.tail = node.prev
	} else {
		node.next.prev = node.prev
	}
	node.prev, node.next, node.lock = nil, nil, nil
	if lock.view.QueueDepth > 0 {
		lock.view.QueueDepth--
	}
	t.queue = nil
}

// clearWaitEdgeLocked clears one admitted edge. When advanceEpoch is true the
// target lock generation moves forward so grants that observed the old
// generation can no longer revive the withdrawn edge.
func (l *AdmissionLedger) clearWaitEdgeLocked(t *ticketRecord, advanceEpoch bool) bool {
	e := l.edges[t.ticket.TicketID]
	if e == nil || e.edge.State != EdgeAdmitted {
		return false
	}
	lock := l.locks[e.edge.LockID]
	l.dequeueLocked(t)
	if lock != nil {
		l.index.cut(t.node, lock.node)
	}
	e.edge.State = EdgeCleared
	if l.stats.WaitEdges > 0 {
		l.stats.WaitEdges--
	}
	if advanceEpoch {
		l.epoch++
		if lock != nil {
			lock.view.Epoch = l.epoch
		}
	}
	return true
}

func (l *AdmissionLedger) addHeldLockLocked(t *ticketRecord, lockID string) {
	if _, ok := t.held[lockID]; ok {
		return
	}
	t.held[lockID] = struct{}{}
	t.heldOrder = append(t.heldOrder, lockID)
}

func (l *AdmissionLedger) removeHeldLockLocked(t *ticketRecord, lockID string) {
	if _, ok := t.held[lockID]; !ok {
		return
	}
	delete(t.held, lockID)
	for i, id := range t.heldOrder {
		if id == lockID {
			copy(t.heldOrder[i:], t.heldOrder[i+1:])
			t.heldOrder = t.heldOrder[:len(t.heldOrder)-1]
			break
		}
	}
}

func (l *AdmissionLedger) syncHeldLockLocked(t *ticketRecord) {
	if len(t.heldOrder) == 0 {
		t.ticket.HeldLock = ""
		return
	}
	t.ticket.HeldLock = t.heldOrder[len(t.heldOrder)-1]
}

func isTerminalTicket(state string) bool {
	return state == TicketReleased || state == TicketExpired || state == TicketClosed
}

package task

// GrantNext hands one lock to the oldest waiting ticket. The caller must
// present the lock epoch it observed when the ticket was queued.
func (l *AdmissionLedger) GrantNext(lockID string, epoch uint64) (Grant, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if lockID == "" {
		return Grant{}, l.rejectLocked(ErrInvalidArgument)
	}
	lock := l.locks[lockID]
	if lock == nil {
		return Grant{}, l.rejectLocked(ErrLockNotFound)
	}
	if epoch != lock.view.Epoch {
		return Grant{}, l.rejectLocked(ErrStaleEpoch)
	}
	if lock.view.State == LockHeld {
		return Grant{}, l.rejectLocked(ErrLockBusy)
	}
	node := lock.head
	if node == nil {
		return Grant{}, l.rejectLocked(ErrNoWaiter)
	}
	t := l.tickets[node.ticketID]
	if t == nil || t.queue != node || t.ticket.State != TicketWaiting ||
		!l.hasAdmittedEdgeLocked(t.ticket.TicketID) ||
		l.edges[t.ticket.TicketID].edge.LockID != lockID {
		return Grant{}, l.rejectLocked(ErrBadLedger)
	}

	if !l.clearWaitEdgeLocked(t, false) {
		return Grant{}, l.rejectLocked(ErrBadLedger)
	}
	lock.view.State = LockHeld
	lock.view.Holder = t.ticket.TicketID
	l.index.link(lock.node, t.node)
	l.addHeldLockLocked(t, lockID)
	l.stats.HeldLocks++
	l.stats.Waiting--
	l.stats.Granted++
	l.stats.Grants++
	t.ticket.State = TicketGranted
	t.ticket.Epoch = lock.view.Epoch
	l.syncHeldLockLocked(t)

	seq := l.grantSeq
	l.grantSeq++
	return Grant{
		TicketID: t.ticket.TicketID,
		LockID:   lockID,
		Owner:    t.ticket.Owner,
		Epoch:    lock.view.Epoch,
		Sequence: seq,
	}, nil
}

// ReleaseLock releases one held lock and retires the holding ticket.
func (l *AdmissionLedger) ReleaseLock(lockID string) (LockView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if lockID == "" {
		return LockView{}, l.rejectLocked(ErrInvalidArgument)
	}
	lock := l.locks[lockID]
	if lock == nil {
		return LockView{}, l.rejectLocked(ErrLockNotFound)
	}
	if lock.view.State != LockHeld {
		return LockView{}, l.rejectLocked(ErrLockFree)
	}
	t := l.tickets[lock.view.Holder]
	if t == nil {
		return LockView{}, l.rejectLocked(ErrBadLedger)
	}
	if _, ok := t.held[lockID]; !ok {
		return LockView{}, l.rejectLocked(ErrBadLedger)
	}

	l.index.cut(lock.node, t.node)
	l.removeHeldLockLocked(t, lockID)
	lock.view.State = LockIdle
	lock.view.Holder = ""
	l.stats.HeldLocks--

	switch t.ticket.State {
	case TicketGranted:
		if len(t.held) == 0 {
			t.ticket.State = TicketReleased
			l.stats.Granted--
			l.stats.Released++
			delete(l.ownerActive, t.ticket.Owner)
		}
	case TicketWaiting:
		// The ticket still waits for another lock, so it remains active.
	default:
		return LockView{}, l.rejectLocked(ErrBadLedger)
	}
	l.syncHeldLockLocked(t)
	return lock.view, nil
}

// LockState returns the public view of one lock.
func (l *AdmissionLedger) LockState(lockID string) (LockView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lock := l.locks[lockID]
	if lock == nil {
		return LockView{}, false
	}
	return lock.view, true
}

// QueueOf lists the tickets waiting on one lock in admission order.
func (l *AdmissionLedger) QueueOf(lockID string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	lock := l.locks[lockID]
	if lock == nil || lock.head == nil {
		return nil
	}
	queue := make([]string, 0, lock.view.QueueDepth)
	for node := lock.head; node != nil; node = node.next {
		queue = append(queue, node.ticketID)
	}
	return queue
}

// HeldBy lists the locks currently held by one owner.
func (l *AdmissionLedger) HeldBy(owner string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ticketID, ok := l.ownerActive[owner]
	if !ok {
		return nil
	}
	t := l.tickets[ticketID]
	if t == nil || len(t.heldOrder) == 0 {
		return nil
	}
	return append([]string(nil), t.heldOrder...)
}

// RejectionCount reports how many admissions were refused.
func (l *AdmissionLedger) RejectionCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats.Rejections
}

// GrantCount reports how many lock handovers succeeded.
func (l *AdmissionLedger) GrantCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats.Grants
}

// ExpiredCount reports how many tickets expired.
func (l *AdmissionLedger) ExpiredCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats.Expirations
}

// Stats reports the counters of the ledger.
func (l *AdmissionLedger) Stats() LedgerStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

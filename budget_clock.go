package task

// AdvanceTick moves the logical clock forward and lets principals refill their
// attempt budget and leave throttle holds or lockouts whose deadline passed.
// Ticket leases are reconciled when a ticket is opened or settled, so the hot
// path never scans the whole ticket table.
func (g *AttemptGateLedger) AdvanceTick(ticks int) error {
	if ticks < 0 {
		return ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	g.now += ticks
	for _, principal := range g.principals {
		g.refreshPrincipalLocked(principal)
	}
	return nil
}

// Now reports the current logical tick.
func (g *AttemptGateLedger) Now() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.now
}

// refreshPrincipalLocked applies time-based ladder transitions and budget
// refills to one authoritative principal account. The caller must hold g.mu.
func (g *AttemptGateLedger) refreshPrincipalLocked(principal *principalEntry) {
	now := g.now
	view := &principal.view

	if view.Rung == RungLocked && view.LockedUntil != 0 && now >= view.LockedUntil {
		view.Rung = RungNormal
		view.Strikes = 0
		view.HoldUntil = 0
		view.LockedUntil = 0
	} else if view.Rung == RungThrottle && view.HoldUntil != 0 && now >= view.HoldUntil {
		// A throttle wait only opens the next attempt. The strike count remains
		// because the following failure is what advances the ladder to locked.
		view.HoldUntil = 0
	}

	g.refillBudgetLocked(principal)
}

// refillBudgetLocked restores one full epoch budget at the fixed logical
// refill boundary. The anchor is part of the principal account and survives a
// ledger freeze/thaw round trip.
func (g *AttemptGateLedger) refillBudgetLocked(principal *principalEntry) {
	if g.policy.RefillTicks <= 0 {
		return
	}
	if principal.lastRefill > g.now {
		principal.lastRefill = g.now
	}
	if g.now-principal.lastRefill >= g.policy.RefillTicks {
		principal.view.Budget = g.policy.BudgetPerEpoch
		principal.lastRefill = g.now
	}
}

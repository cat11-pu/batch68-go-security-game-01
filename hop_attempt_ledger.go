package task

import "strings"

// OpenAttempt starts one request attempt at its origin url. The method must be
// one the ledger carries and the origin must be a secure absolute http or
// https url when the ledger requires secure transport.
func (l *HopAttemptLedger) OpenAttempt(attemptID, method, originURL string) (AttemptView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if attemptID == "" || !validMethod(method) || !validEdgeLimits(l.limits) {
		return AttemptView{}, ErrInvalidArgument
	}
	if len(originURL) > l.limits.MaxURLLength {
		return AttemptView{}, ErrURLLength
	}
	origin, ok := parseHopURL(originURL)
	if !ok {
		return AttemptView{}, ErrInvalidArgument
	}
	if l.limits.RequireSecure && !isHTTPS(origin) {
		return AttemptView{}, ErrSchemeDowgrade
	}
	if _, exists := l.attempts[attemptID]; exists {
		return AttemptView{}, ErrAttemptExists
	}
	if len(l.attempts) >= l.limits.MaxAttempts {
		return AttemptView{}, ErrAttemptCap
	}
	if l.epoch == 0 {
		l.epoch = 1
	}
	epoch := l.epoch
	l.epoch++
	key := canonicalHopURL(origin)
	entry := &attemptEntry{
		view: AttemptView{
			AttemptID: attemptID,
			Method:    method,
			Origin:    hostKey(origin),
			Epoch:     epoch,
			State:     AttemptPending,
		},
		originURL: originURL,
		originKey: key,
	}
	l.attempts[attemptID] = entry
	l.stats.Opened++
	l.stats.Active++
	return entry.view, nil
}

// OfferHop stages one redirect hop between the last settled target and the
// given target url. A staged hop is still uncommitted: it consumes neither the
// hop budget nor the origin quota and can be rolled back.
func (l *HopAttemptLedger) OfferHop(attemptID string, status int, targetURL string) (HopVerdict, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.attempts[attemptID]
	if !ok {
		return HopVerdict{}, l.rejectOffer(ErrAttemptUnknown)
	}
	if isTerminalState(entry.view.State) {
		return HopVerdict{}, l.rejectOffer(ErrAttemptTerminal)
	}
	if entry.pending != nil {
		return HopVerdict{}, l.rejectOffer(ErrHopPending)
	}
	if !isRedirectStatus(status) {
		return HopVerdict{}, l.rejectOffer(ErrStatusNotRedirect)
	}
	if len(targetURL) > l.limits.MaxURLLength {
		return HopVerdict{}, l.rejectOffer(ErrURLLength)
	}
	target, ok := parseHopURL(targetURL)
	if !ok {
		return HopVerdict{}, l.rejectOffer(ErrInvalidArgument)
	}
	if secureDowngrade(l.limits, entry.currentURL(), target) {
		return HopVerdict{}, l.rejectOffer(ErrSchemeDowgrade)
	}
	if entry.view.Hops >= l.limits.MaxHops {
		return HopVerdict{}, l.rejectOffer(ErrHopBudget)
	}

	targetKey := canonicalHopURL(target)
	visited, compared := entry.loopCheck(targetKey)
	if visited {
		return HopVerdict{}, l.rejectOffer(ErrHopLoop)
	}
	host := hostKey(target)
	if l.originHops[host] >= l.limits.MaxOriginHops {
		return HopVerdict{}, l.rejectOffer(ErrOriginQuota)
	}
	verdict := HopVerdict{
		AttemptID: attemptID,
		Ordinal:   entry.view.Hops + 1,
		FromURL:   entry.currentURL(),
		TargetURL: targetURL,
		Status:    status,
		Method:    rewriteMethod(entry.view.Method, status),
		Epoch:     entry.view.Epoch,
		Compared:  compared,
	}
	entry.pending = &pendingHop{
		verdict:    verdict,
		targetHost: host,
		targetKey:  targetKey,
	}
	entry.view.Pending = 1
	l.stats.Offers++
	return verdict, nil
}

// SettleHop commits the pending offer of one attempt and returns the settled
// leg. Settling consumes one hop from the attempt budget and one unit of the
// target host quota.
func (l *HopAttemptLedger) SettleHop(attemptID string, ordinal int) (Leg, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.attempts[attemptID]
	if !ok {
		return Leg{}, ErrAttemptUnknown
	}
	if isTerminalState(entry.view.State) {
		return Leg{}, ErrAttemptTerminal
	}
	if entry.pending == nil || ordinal <= 0 || entry.pending.verdict.Ordinal != ordinal ||
		entry.pending.verdict.Epoch != entry.view.Epoch {
		return Leg{}, ErrHopOrdinal
	}
	if entry.view.Hops >= l.limits.MaxHops {
		return Leg{}, l.rejectOffer(ErrHopBudget)
	}
	pending := entry.pending
	if l.originHops[pending.targetHost] >= l.limits.MaxOriginHops {
		return Leg{}, l.rejectOffer(ErrOriginQuota)
	}

	verdict := pending.verdict
	leg := Leg{
		AttemptID: attemptID,
		Ordinal:   verdict.Ordinal,
		FromURL:   verdict.FromURL,
		ToURL:     verdict.TargetURL,
		Status:    verdict.Status,
		Method:    verdict.Method,
		State:     LegSettled,
		Epoch:     verdict.Epoch,
	}
	entry.legs = append(entry.legs, leg)
	entry.view.Hops++
	entry.view.Pending = 0
	entry.view.Method = verdict.Method
	entry.view.State = AttemptAdvanced
	entry.pending = nil
	l.originHops[pending.targetHost]++
	entry.noteVisited(pending.targetKey)
	l.stats.Settles++
	l.stats.Advanced++
	return leg, nil
}

// RollbackHop cancels the pending offer of one attempt. A rolled back hop
// consumes neither the hop budget nor the origin quota and does not mark the
// target as visited.
func (l *HopAttemptLedger) RollbackHop(attemptID string, ordinal int) (Leg, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.attempts[attemptID]
	if !ok {
		return Leg{}, ErrAttemptUnknown
	}
	if isTerminalState(entry.view.State) {
		return Leg{}, ErrAttemptTerminal
	}
	if entry.pending == nil || ordinal <= 0 || entry.pending.verdict.Ordinal != ordinal ||
		entry.pending.verdict.Epoch != entry.view.Epoch {
		return Leg{}, ErrHopOrdinal
	}
	verdict := entry.pending.verdict
	leg := Leg{
		AttemptID: attemptID,
		Ordinal:   verdict.Ordinal,
		FromURL:   verdict.FromURL,
		ToURL:     verdict.TargetURL,
		Status:    verdict.Status,
		Method:    verdict.Method,
		State:     LegRolledBack,
		Epoch:     verdict.Epoch,
	}
	entry.pending = nil
	entry.view.Pending = 0
	if entry.view.Hops == 0 {
		entry.view.State = AttemptPending
	}
	l.stats.Rollbacks++
	return leg, nil
}

// CompleteAttempt fixes the final target of one attempt at the target of its
// last settled leg. A completed attempt accepts no further offers.
func (l *HopAttemptLedger) CompleteAttempt(attemptID string) (AttemptView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.attempts[attemptID]
	if !ok {
		return AttemptView{}, ErrAttemptUnknown
	}
	if isTerminalState(entry.view.State) {
		return AttemptView{}, ErrAttemptTerminal
	}
	if entry.pending != nil {
		return AttemptView{}, ErrHopPending
	}
	entry.view.State = AttemptCompleted
	entry.view.Pending = 0
	entry.view.FinalURL = entry.currentURL()
	entry.visitedIndex = nil
	l.stats.Completed++
	l.stats.Active--
	return entry.view, nil
}

// FailAttempt closes one attempt without a final target and records the
// reason.
func (l *HopAttemptLedger) FailAttempt(attemptID, reason string) (AttemptView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.attempts[attemptID]
	if !ok {
		return AttemptView{}, ErrAttemptUnknown
	}
	if isTerminalState(entry.view.State) {
		return AttemptView{}, ErrAttemptTerminal
	}
	entry.pending = nil
	entry.view.Pending = 0
	entry.view.State = AttemptFailed
	entry.view.FinalURL = ""
	entry.view.Reason = reason
	entry.visitedIndex = nil
	l.stats.Failed++
	l.stats.Active--
	return entry.view, nil
}

// RetireAttempt forgets one terminal attempt. The next attempt that reuses the
// identifier receives a later epoch and an empty leg table.
func (l *HopAttemptLedger) RetireAttempt(attemptID string) (AttemptView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.attempts[attemptID]
	if !ok {
		return AttemptView{}, ErrAttemptUnknown
	}
	wasActive := isActiveState(entry.view.State)
	view := entry.view
	view.State = AttemptRetired
	view.Pending = 0
	entry.pending = nil
	delete(l.attempts, attemptID)
	if wasActive {
		l.stats.Active--
	}
	l.stats.Retired++
	return view, nil
}

// AttemptOf returns the public view of one attempt.
func (l *HopAttemptLedger) AttemptOf(attemptID string) (AttemptView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.attempts[attemptID]
	if !ok {
		return AttemptView{}, false
	}
	return entry.view, true
}

// LegsOf lists the settled legs of one attempt in ordinal order.
func (l *HopAttemptLedger) LegsOf(attemptID string) []Leg {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.attempts[attemptID]
	if !ok || len(entry.legs) == 0 {
		return nil
	}
	return append([]Leg(nil), entry.legs...)
}

// LegAt returns the settled leg with one ordinal.
func (l *HopAttemptLedger) LegAt(attemptID string, ordinal int) (Leg, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ordinal <= 0 {
		return Leg{}, false
	}
	entry, ok := l.attempts[attemptID]
	if !ok || ordinal > len(entry.legs) {
		return Leg{}, false
	}
	leg := entry.legs[ordinal-1]
	if leg.Ordinal != ordinal || leg.State != LegSettled {
		return Leg{}, false
	}
	return leg, true
}

// FinalURLOf returns the target fixed by completion.
func (l *HopAttemptLedger) FinalURLOf(attemptID string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.attempts[attemptID]
	if !ok {
		return ""
	}
	return entry.view.FinalURL
}

// OriginHops reports how many hops have been settled against one target host.
func (l *HopAttemptLedger) OriginHops(origin string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.originHops[strings.ToLower(origin)]
}

// PendingOffer returns the staged hop offer of one attempt.
func (l *HopAttemptLedger) PendingOffer(attemptID string) (HopVerdict, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.attempts[attemptID]
	if !ok || entry.pending == nil {
		return HopVerdict{}, false
	}
	return entry.pending.verdict, true
}

// HopCount reports how many hops one attempt has settled.
func (l *HopAttemptLedger) HopCount(attemptID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.attempts[attemptID]
	if !ok {
		return 0
	}
	return entry.view.Hops
}

// StateOf reports the state of one attempt.
func (l *HopAttemptLedger) StateOf(attemptID string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.attempts[attemptID]
	if !ok {
		return ""
	}
	return entry.view.State
}

// ActiveCount reports how many attempts are neither completed, failed nor
// retired.
func (l *HopAttemptLedger) ActiveCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats.Active
}

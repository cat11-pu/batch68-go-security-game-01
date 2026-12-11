package task

// OpenAttempt starts one request attempt at its origin url. The method must be
// one the ledger carries and the origin must be a secure absolute http or
// https url when the ledger requires secure transport.
func (l *HopAttemptLedger) OpenAttempt(attemptID, method, originURL string) (AttemptView, error) {
	return AttemptView{}, errNotImplemented
}

// OfferHop stages one redirect hop between the last settled target and the
// given target url. A staged hop is still uncommitted: it consumes neither the
// hop budget nor the origin quota and can be rolled back.
func (l *HopAttemptLedger) OfferHop(attemptID string, status int, targetURL string) (HopVerdict, error) {
	return HopVerdict{}, errNotImplemented
}

// SettleHop commits the pending offer of one attempt and returns the settled
// leg. Settling consumes one hop from the attempt budget and one unit of the
// target host quota.
func (l *HopAttemptLedger) SettleHop(attemptID string, ordinal int) (Leg, error) {
	return Leg{}, errNotImplemented
}

// RollbackHop cancels the pending offer of one attempt. A rolled back hop
// consumes neither the hop budget nor the origin quota and does not mark the
// target as visited.
func (l *HopAttemptLedger) RollbackHop(attemptID string, ordinal int) (Leg, error) {
	return Leg{}, errNotImplemented
}

// CompleteAttempt fixes the final target of one attempt at the target of its
// last settled leg. A completed attempt accepts no further offers.
func (l *HopAttemptLedger) CompleteAttempt(attemptID string) (AttemptView, error) {
	return AttemptView{}, errNotImplemented
}

// FailAttempt closes one attempt without a final target and records the
// reason.
func (l *HopAttemptLedger) FailAttempt(attemptID, reason string) (AttemptView, error) {
	return AttemptView{}, errNotImplemented
}

// RetireAttempt forgets one terminal attempt. The next attempt that reuses the
// identifier receives a later epoch and an empty leg table.
func (l *HopAttemptLedger) RetireAttempt(attemptID string) (AttemptView, error) {
	return AttemptView{}, errNotImplemented
}

// AttemptOf returns the public view of one attempt.
func (l *HopAttemptLedger) AttemptOf(attemptID string) (AttemptView, bool) {
	return AttemptView{}, false
}

// LegsOf lists the settled legs of one attempt in ordinal order.
func (l *HopAttemptLedger) LegsOf(attemptID string) []Leg {
	return nil
}

// LegAt returns the settled leg with one ordinal.
func (l *HopAttemptLedger) LegAt(attemptID string, ordinal int) (Leg, bool) {
	return Leg{}, false
}

// FinalURLOf returns the target fixed by completion.
func (l *HopAttemptLedger) FinalURLOf(attemptID string) string {
	return ""
}

// OriginHops reports how many hops have been settled against one target host.
func (l *HopAttemptLedger) OriginHops(origin string) int {
	return 0
}

// PendingOffer returns the staged hop offer of one attempt.
func (l *HopAttemptLedger) PendingOffer(attemptID string) (HopVerdict, bool) {
	return HopVerdict{}, false
}

// HopCount reports how many hops one attempt has settled.
func (l *HopAttemptLedger) HopCount(attemptID string) int {
	return 0
}

// StateOf reports the state of one attempt.
func (l *HopAttemptLedger) StateOf(attemptID string) string {
	return ""
}

// ActiveCount reports how many attempts are neither completed, failed nor
// retired.
func (l *HopAttemptLedger) ActiveCount() int {
	return 0
}

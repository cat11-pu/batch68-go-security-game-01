package task

// AdvanceTick moves the logical clock forward and lets principals refill their
// attempt budget and leave throttle holds or lockouts whose deadline passed.
func (g *AttemptGateLedger) AdvanceTick(ticks int) error {
	return errNotImplemented
}

// Now reports the current logical tick.
func (g *AttemptGateLedger) Now() int {
	return 0
}

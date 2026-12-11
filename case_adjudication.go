package task

// Screen compares one enrolled account against the current watchlist
// publications and opens a screening case.
func (l *ScreeningLedger) Screen(account string) (Case, error) {
	return Case{}, errNotImplemented
}

// Case returns one screening case by its identifier.
func (l *ScreeningLedger) Case(id string) (Case, bool) {
	return Case{}, false
}

// CasesOf lists the screening cases of one account in ascending order.
func (l *ScreeningLedger) CasesOf(account string) ([]Case, error) {
	return nil, errNotImplemented
}

// Adjudicate closes one pending case as cleared or blocked.
func (l *ScreeningLedger) Adjudicate(caseID, verdict, note string) (Case, error) {
	return Case{}, errNotImplemented
}

// ReopenCase returns one cleared case to pending.
func (l *ScreeningLedger) ReopenCase(caseID, note string) (Case, error) {
	return Case{}, errNotImplemented
}

// OpenCases reports how many cases are still pending.
func (l *ScreeningLedger) OpenCases() int {
	return 0
}

// BlockedAccounts reports how many accounts are currently blocked.
func (l *ScreeningLedger) BlockedAccounts() int {
	return 0
}

// CaseCount reports how many screening cases the ledger holds.
func (l *ScreeningLedger) CaseCount() int {
	return 0
}

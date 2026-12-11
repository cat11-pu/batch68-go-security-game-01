package task

import "encoding/json"

// Stats reports the counters of the ledger.
func (l *RotationLedger) Stats() LedgerStats {
	return l.stats
}

// ExportLedger exports accounts, chains, leases and counters as one opaque
// byte string.
func (l *RotationLedger) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger validates an exported ledger as a whole and atomically replaces
// the current state.
func (l *RotationLedger) LoadLedger(data []byte) error {
	return errNotImplemented
}

// ledgerState is the serialized form written by ExportLedger.
type ledgerState struct {
	Limits   Limits
	Seq      uint64
	Accounts []AccountView
	Chains   []ChainView
	Leases   []LeaseView
	Stats    LedgerStats
}

// encodeLedgerState encodes a ledger state record.
func encodeLedgerState(state ledgerState) ([]byte, error) {
	return json.Marshal(state)
}

// validLimits reports whether the limits are usable.
func validLimits(limits Limits) bool {
	return limits.MaxAccounts > 0 && limits.MaxChainsPerAccount > 0 &&
		limits.MaxRotationsPerChain > 0 && limits.MaxFenceChecks > 0
}

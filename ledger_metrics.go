package task

// Stats reports the counters of the arena.
func (a *BlobArena) Stats() ArenaStats {
	return ArenaStats{}
}

// SealLedger exports an opaque byte string that carries tickets, blocks,
// leases, generations, retiring ages and counters. The encoding is not part of
// the API contract.
func (a *BlobArena) SealLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// OpenLedger replaces the arena state with a sealed ledger after validating the
// complete payload. A malformed payload leaves the arena untouched.
func (a *BlobArena) OpenLedger(data []byte) error {
	return errNotImplemented
}

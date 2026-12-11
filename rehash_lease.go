package task

// Enroll records one credential under the active parameter generation.
func (q *RehashQueue) Enroll(account, password string) (CredentialView, error) {
	return CredentialView{}, errNotImplemented
}

// SeedStale records one credential that still carries an older parameter
// generation.
func (q *RehashQueue) SeedStale(account, password string, gen uint64) (CredentialView, error) {
	return CredentialView{}, errNotImplemented
}

// Account returns the public view of one credential.
func (q *RehashQueue) Account(account string) (CredentialView, bool) {
	return CredentialView{}, false
}

// AccountCount reports how many credentials are stored.
func (q *RehashQueue) AccountCount() int {
	return 0
}

// Login checks one password and promotes a stale credential to the active
// generation, removing it from the re-encryption queue.
func (q *RehashQueue) Login(account, password string) (LoginOutcome, error) {
	return LoginOutcome{}, errNotImplemented
}

// ClaimBatch leases up to BatchSize queued credentials, inspecting at most
// ScanBudget queue entries.
func (q *RehashQueue) ClaimBatch() (RehashBatch, error) {
	return RehashBatch{}, errNotImplemented
}

// CompleteBatch applies one leased batch and promotes its targets to the batch
// generation.
func (q *RehashQueue) CompleteBatch(id uint64) (BatchResult, error) {
	return BatchResult{}, errNotImplemented
}

// AbortBatch releases one leased batch back to the queue.
func (q *RehashQueue) AbortBatch(id uint64) (int, error) {
	return 0, errNotImplemented
}

// AdvanceTick moves the logical clock forward, refilling expired leases.
func (q *RehashQueue) AdvanceTick(ticks int) error {
	return errNotImplemented
}

// BatchCount reports how many batches have been claimed.
func (q *RehashQueue) BatchCount() int {
	return 0
}

// ExportQueue writes the queue, its leases and its counters as one payload.
func (q *RehashQueue) ExportQueue() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadQueue replaces the whole queue state with one payload after validating
// it.
func (q *RehashQueue) LoadQueue(data []byte) error {
	return errNotImplemented
}

package task

import (
	"crypto/subtle"
	"sort"
)

// Enroll records one credential under the active parameter generation.
func (q *RehashQueue) Enroll(account, password string) (CredentialView, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if account == "" || password == "" {
		q.stats.Rejected++
		return CredentialView{}, ErrInvalidArgument
	}
	if _, exists := q.accounts[account]; exists {
		q.stats.Rejected++
		return CredentialView{}, ErrAccountExists
	}
	if len(q.accounts) >= q.limits.MaxAccounts {
		q.stats.Rejected++
		return CredentialView{}, ErrAccountCap
	}
	active, err := q.activeGeneration()
	if err != nil {
		q.stats.Rejected++
		return CredentialView{}, err
	}

	q.seq++
	credential := &credentialEntry{
		view: CredentialView{
			Account:    account,
			Generation: q.activeGen,
			Cost:       active.view.Cost,
			State:      CredentialCurrent,
		},
		secret:   hashSecret(password),
		sequence: q.seq,
	}
	q.accounts[account] = credential
	q.order = append(q.order, credential)
	active.view.Accounts++
	return credential.view, nil
}

// SeedStale records one credential that still carries an older parameter
// generation.
func (q *RehashQueue) SeedStale(account, password string, gen uint64) (CredentialView, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if account == "" || password == "" {
		q.stats.Rejected++
		return CredentialView{}, ErrInvalidArgument
	}
	if _, exists := q.accounts[account]; exists {
		q.stats.Rejected++
		return CredentialView{}, ErrAccountExists
	}
	generation, ok := q.generations[gen]
	if !ok {
		q.stats.Rejected++
		return CredentialView{}, ErrGenerationUnknown
	}
	if generation.state == GenerationRetired {
		q.stats.Rejected++
		return CredentialView{}, ErrGenerationRetired
	}
	if len(q.accounts) >= q.limits.MaxAccounts {
		q.stats.Rejected++
		return CredentialView{}, ErrAccountCap
	}

	q.seq++
	credential := &credentialEntry{
		view: CredentialView{
			Account:    account,
			Generation: gen,
			Cost:       generation.view.Cost,
			State:      CredentialStale,
		},
		secret:   hashSecret(password),
		sequence: q.seq,
	}
	q.accounts[account] = credential
	q.order = append(q.order, credential)
	generation.view.Accounts++
	return credential.view, nil
}

// Account returns the public view of one credential.
func (q *RehashQueue) Account(account string) (CredentialView, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	credential, ok := q.accounts[account]
	if !ok {
		return CredentialView{}, false
	}
	return credential.view, true
}

// AccountCount reports how many credentials are stored.
func (q *RehashQueue) AccountCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.accounts)
}

// Login checks one password and promotes a stale credential to the active
// generation, removing it from the re-encryption queue. The account map lookup,
// active generation lookup and queue-node removal are all constant-time.
func (q *RehashQueue) Login(account, password string) (LoginOutcome, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if account == "" || password == "" {
		q.stats.Rejected++
		return LoginOutcome{}, ErrInvalidArgument
	}
	credential, ok := q.accounts[account]
	if !ok {
		q.stats.Rejected++
		return LoginOutcome{}, ErrAccountUnknown
	}
	if credential.frozen {
		q.stats.Rejected++
		return LoginOutcome{}, ErrAccountFrozen
	}
	secret := hashSecret(password)
	if subtle.ConstantTimeCompare(credential.secret[:], secret[:]) != 1 {
		q.stats.Rejected++
		return LoginOutcome{}, ErrCredentialMismatch
	}
	_, err := q.activeGeneration()
	if err != nil {
		q.stats.Rejected++
		return LoginOutcome{}, err
	}
	currentGeneration := q.generations[credential.view.Generation]
	if currentGeneration == nil {
		q.stats.Rejected++
		return LoginOutcome{}, ErrGenerationUnknown
	}
	if currentGeneration.state == GenerationRetired {
		q.stats.Rejected++
		return LoginOutcome{}, ErrGenerationRetired
	}

	rehashed := false
	if credential.view.Generation < q.activeGen {
		if credential.queued != nil {
			q.removeFromQueueLocked(credential)
		}
		rehashed = q.setCredentialGenerationLocked(credential, q.activeGen, CredentialCurrent)
	} else {
		if credential.queued != nil {
			q.removeFromQueueLocked(credential)
		}
		q.normalizeStateLocked(credential)
	}

	q.stats.Logins++
	if rehashed {
		q.stats.Rehashed++
	}
	return LoginOutcome{
		Account:    account,
		Generation: credential.view.Generation,
		Rehashed:   rehashed,
	}, nil
}

// ClaimBatch leases up to BatchSize queued credentials, inspecting at most
// ScanBudget queue entries.
func (q *RehashQueue) ClaimBatch() (RehashBatch, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.queueDepth == 0 {
		q.stats.Rejected++
		return RehashBatch{}, ErrQueueEmpty
	}
	active, err := q.activeGeneration()
	if err != nil {
		q.stats.Rejected++
		return RehashBatch{}, err
	}

	limit := q.limits.BatchSize
	if limit > q.limits.ScanBudget {
		limit = q.limits.ScanBudget
	}
	batchID := q.nextBatch
	targets := make([]string, 0, limit)
	scanned := 0
	for scanned < q.limits.ScanBudget && len(targets) < limit && q.queueHead != nil {
		node := q.queueHead
		credential := q.accounts[node.account]
		if credential != nil && credential.queued == node {
			q.removeFromQueueLocked(credential)
		} else {
			q.removeQueueNodeLocked(node)
		}
		scanned++

		if credential == nil || credential.frozen || credential.leasedBy != 0 {
			continue
		}
		generation := q.generations[credential.view.Generation]
		if generation == nil || generation.state == GenerationRetired || credential.view.Generation == q.activeGen {
			continue
		}
		credential.leasedBy = batchID
		targets = append(targets, credential.view.Account)
	}
	if len(targets) == 0 {
		q.stats.Rejected++
		if q.queueDepth > 0 || scanned >= q.limits.ScanBudget {
			return RehashBatch{}, ErrBatchBudget
		}
		return RehashBatch{}, ErrQueueEmpty
	}

	batch := &RehashBatch{
		ID:         batchID,
		Generation: active.view.Generation,
		Targets:    targets,
		State:      BatchLeased,
		LeaseUntil: q.now + q.limits.LeaseTicks,
		Scanned:    scanned,
	}
	q.nextBatch++
	q.batches[batch.ID] = batch
	q.stats.Batches++
	q.stats.Scans += int64(scanned)
	q.seq++

	return cloneBatch(batch), nil
}

// CompleteBatch applies one leased batch and promotes its targets to the batch
// generation. A credential can only move forward; a login promotion that
// happened after the claim wins over the older batch write.
func (q *RehashQueue) CompleteBatch(id uint64) (BatchResult, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	batch, ok := q.batches[id]
	if !ok {
		q.stats.Rejected++
		return BatchResult{}, ErrBatchUnknown
	}
	if batch.State == BatchExpired || q.now >= batch.LeaseUntil {
		q.expireBatchLocked(batch)
		q.stats.Rejected++
		return BatchResult{}, ErrBatchExpired
	}
	if batch.State != BatchLeased {
		q.stats.Rejected++
		return BatchResult{}, ErrBatchUnknown
	}
	destination, ok := q.generations[batch.Generation]
	if !ok {
		q.stats.Rejected++
		return BatchResult{}, ErrGenerationUnknown
	}
	if destination.state == GenerationRetired {
		q.stats.Rejected++
		return BatchResult{}, ErrGenerationRetired
	}

	// Validate every target before touching any of them. This makes a failed
	// batch all-or-nothing and prevents a retired or frozen credential from
	// slipping through as part of a partially applied lease.
	for _, account := range batch.Targets {
		credential := q.accounts[account]
		if credential == nil {
			q.stats.Rejected++
			return BatchResult{}, ErrAccountUnknown
		}
		if credential.frozen {
			q.stats.Rejected++
			return BatchResult{}, ErrAccountFrozen
		}
		generation := q.generations[credential.view.Generation]
		if generation == nil {
			q.stats.Rejected++
			return BatchResult{}, ErrGenerationUnknown
		}
		if generation.state == GenerationRetired {
			q.stats.Rejected++
			return BatchResult{}, ErrGenerationRetired
		}
	}

	promoted := 0
	for _, account := range batch.Targets {
		credential := q.accounts[account]
		if credential.queued != nil {
			q.removeFromQueueLocked(credential)
		}
		if credential.view.Generation < batch.Generation {
			state := CredentialStale
			if destination.state == GenerationActive {
				state = CredentialCurrent
			}
			if q.setCredentialGenerationLocked(credential, batch.Generation, state) {
				promoted++
			}
		} else if credential.view.Generation == batch.Generation {
			q.normalizeStateLocked(credential)
		}
		if credential.leasedBy == batch.ID {
			credential.leasedBy = 0
		}
	}

	batch.State = BatchApplied
	delete(q.batches, batch.ID)
	q.stats.Completed++
	q.stats.Rehashed += int64(promoted)
	q.seq++
	return BatchResult{BatchID: batch.ID, Generation: batch.Generation, Rehashed: promoted}, nil
}

// AbortBatch releases one leased batch back to the queue.
func (q *RehashQueue) AbortBatch(id uint64) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	batch, ok := q.batches[id]
	if !ok {
		q.stats.Rejected++
		return 0, ErrBatchUnknown
	}
	if batch.State == BatchExpired || q.now >= batch.LeaseUntil {
		q.expireBatchLocked(batch)
		q.stats.Rejected++
		return 0, ErrBatchExpired
	}
	if batch.State != BatchLeased {
		q.stats.Rejected++
		return 0, ErrBatchUnknown
	}
	requeued := q.requeueBatchTargetsLocked(batch)
	batch.State = BatchAborted
	delete(q.batches, batch.ID)
	q.seq++
	return requeued, nil
}

// AdvanceTick moves the logical clock forward, refilling expired leases.
func (q *RehashQueue) AdvanceTick(ticks int) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if ticks < 0 {
		q.stats.Rejected++
		return ErrInvalidArgument
	}
	maxInt := int(^uint(0) >> 1)
	if ticks > 0 && q.now > maxInt-ticks {
		q.stats.Rejected++
		return ErrInvalidArgument
	}
	q.now += ticks
	expired := false
	for _, batch := range q.batches {
		if batch.State == BatchLeased && q.now >= batch.LeaseUntil {
			q.expireBatchLocked(batch)
			expired = true
		}
	}
	if expired {
		q.seq++
	}
	return nil
}

// BatchCount reports how many batches have been claimed.
func (q *RehashQueue) BatchCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stats.Batches
}

// ExportQueue writes the queue, its leases and its counters as one payload.
func (q *RehashQueue) ExportQueue() ([]byte, error) {
	q.mu.Lock()
	payload := queuePayload{
		Limits:      q.limits,
		Now:         q.now,
		Seq:         q.seq,
		Gen:         q.gen,
		ActiveGen:   q.activeGen,
		NextBatch:   q.nextBatch,
		Generations: sortedGenerationViews(q.generations),
		Credentials: make([]queueCredential, 0, len(q.order)),
		Queue:       make([]string, 0, q.queueDepth),
		Batches:     make([]RehashBatch, 0, len(q.batches)),
	}
	payload.Stats = q.stats
	payload.Stats.Accounts = len(q.accounts)
	payload.Stats.Generations = len(q.generations)
	payload.Stats.Queued = q.queueDepth
	for _, credential := range q.order {
		payload.Credentials = append(payload.Credentials, queueCredential{
			Account:    credential.view.Account,
			Generation: credential.view.Generation,
			Cost:       credential.view.Cost,
			State:      credential.view.State,
			Secret:     append([]byte(nil), credential.secret[:]...),
			Sequence:   credential.sequence,
			LeasedBy:   credential.leasedBy,
		})
	}
	for node := q.queueHead; node != nil; node = node.next {
		payload.Queue = append(payload.Queue, node.account)
	}
	for _, batch := range q.batches {
		payload.Batches = append(payload.Batches, cloneBatch(batch))
	}
	sort.Slice(payload.Batches, func(i, j int) bool { return payload.Batches[i].ID < payload.Batches[j].ID })
	q.mu.Unlock()

	return marshalQueuePayload(payload)
}

// LoadQueue replaces the whole queue state with one payload after validating
// it. Validation and reconstruction happen before the lock is taken, so a
// rejected payload leaves the existing queue exactly as it was.
func (q *RehashQueue) LoadQueue(data []byte) error {
	payload, err := decodeQueuePayload(data)
	if err != nil {
		return ErrBadPayload
	}
	replacement, err := buildQueueFromPayload(payload)
	if err != nil {
		return ErrBadPayload
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	q.limits = replacement.limits
	q.now = replacement.now
	q.seq = replacement.seq
	q.gen = replacement.gen
	q.activeGen = replacement.activeGen
	q.nextBatch = replacement.nextBatch
	q.generations = replacement.generations
	q.accounts = replacement.accounts
	q.order = replacement.order
	q.batches = replacement.batches
	q.queueHead = replacement.queueHead
	q.queueTail = replacement.queueTail
	q.queueDepth = replacement.queueDepth
	q.stats = replacement.stats
	return nil
}

func cloneBatch(batch *RehashBatch) RehashBatch {
	return RehashBatch{
		ID:         batch.ID,
		Generation: batch.Generation,
		Targets:    append([]string(nil), batch.Targets...),
		State:      batch.State,
		LeaseUntil: batch.LeaseUntil,
		Scanned:    batch.Scanned,
	}
}

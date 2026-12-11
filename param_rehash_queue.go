package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// errNotImplemented is retained for compatibility with the exercise scaffold.
// The completed implementation does not return it.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the parameter re-encryption queue.
var (
	ErrInvalidArgument      = errors.New("invalid argument")
	ErrAccountUnknown       = errors.New("account not enrolled")
	ErrAccountExists        = errors.New("account already enrolled")
	ErrAccountFrozen        = errors.New("account frozen")
	ErrAccountQueued        = errors.New("account already queued")
	ErrCredentialMismatch   = errors.New("credential mismatch")
	ErrGenerationUnknown    = errors.New("parameter generation not found")
	ErrGenerationActive     = errors.New("parameter generation already active")
	ErrGenerationRetired    = errors.New("parameter generation retired")
	ErrGenerationBusy       = errors.New("parameter generation still draining")
	ErrGenerationRegression = errors.New("parameter generation would move backwards")
	ErrQueueEmpty           = errors.New("re-encryption queue empty")
	ErrQueueWatermark       = errors.New("re-encryption queue watermark reached")
	ErrBatchUnknown         = errors.New("re-encryption batch not found")
	ErrBatchExpired         = errors.New("re-encryption batch lease expired")
	ErrBatchBudget          = errors.New("re-encryption batch scan budget exhausted")
	ErrAccountCap           = errors.New("account capacity exhausted")
	ErrGenerationCap        = errors.New("parameter generation capacity exhausted")
	ErrBadPayload           = errors.New("malformed queue payload")
)

// Credential states kept by the queue.
const (
	CredentialCurrent = "current"
	CredentialStale   = "stale"
	CredentialFrozen  = "frozen"
)

// Parameter generation states kept by the queue.
const (
	GenerationActive   = "active"
	GenerationDraining = "draining"
	GenerationRetired  = "retired"
)

// Re-encryption batch states kept by the queue.
const (
	BatchLeased  = "leased"
	BatchApplied = "applied"
	BatchAborted = "aborted"
	// BatchExpired is a terminal state. Expired batches are retained so callers
	// can still receive ErrBatchExpired after their lease expires.
	BatchExpired = "expired"
)

// QueueLimits bounds one parameter re-encryption queue. BaseCost is the hash
// cost of the first parameter generation, BatchSize the largest batch a claim
// may lease, QueueWatermark the largest queue depth a roll may leave behind,
// ScanBudget the number of queue entries one claim may inspect and LeaseTicks
// the number of logical ticks a lease stays valid.
type QueueLimits struct {
	MaxAccounts    int
	MaxGenerations int
	BatchSize      int
	QueueWatermark int
	ScanBudget     int
	LeaseTicks     int
	BaseCost       int
}

// GenerationView reports the observable state of one parameter generation.
type GenerationView struct {
	Generation uint64
	Cost       int
	State      string
	Accounts   int
	Queued     int
}

// CredentialView reports the observable state of one stored credential.
type CredentialView struct {
	Account    string
	Generation uint64
	Cost       int
	State      string
}

// RehashBatch is one lease over queued accounts. Scanned is the number of
// queue entries the claim inspected and never exceeds ScanBudget.
type RehashBatch struct {
	ID         uint64
	Generation uint64
	Targets    []string
	State      string
	LeaseUntil int
	Scanned    int
}

// BatchResult is the outcome of one completed batch.
type BatchResult struct {
	BatchID    uint64
	Generation uint64
	Rehashed   int
}

// LoginOutcome is the result of one successful login. Rehashed reports whether
// the credential was promoted to the active generation during the login.
type LoginOutcome struct {
	Account    string
	Generation uint64
	Rehashed   bool
}

// QueueStats counts the activity of one queue.
type QueueStats struct {
	Accounts    int
	Generations int
	Queued      int
	Batches     int
	Completed   int64
	Rehashed    int64
	Logins      int64
	Rejected    int64
	Scans       int64
}

// generationEntry is one parameter generation and what the queue tracks about
// it.
type generationEntry struct {
	view  GenerationView
	state string
}

// queueNode is an intrusive FIFO node. Credentials keep a direct pointer to
// their node, so a login promotion can remove an account from the middle of the
// queue without scanning it.
type queueNode struct {
	account    string
	generation uint64
	prev       *queueNode
	next       *queueNode
}

// credentialEntry is one stored credential and the secret that is not part of
// its public view. leasedBy records the live batch that currently owns it; a
// leased credential is not eligible for another queue entry.
type credentialEntry struct {
	view     CredentialView
	secret   [32]byte
	queued   *queueNode
	frozen   bool
	leasedBy uint64
	sequence uint64
}

// RehashQueue moves stored credentials from older hash parameter generations to
// the active one through leased re-encryption batches, while logins promote
// stale credentials lazily.
type RehashQueue struct {
	limits QueueLimits
	mu     sync.Mutex

	now       int
	seq       uint64
	gen       uint64
	activeGen uint64
	nextBatch uint64

	generations map[uint64]*generationEntry
	accounts    map[string]*credentialEntry
	order       []*credentialEntry
	batches     map[uint64]*RehashBatch

	queueHead  *queueNode
	queueTail  *queueNode
	queueDepth int

	stats QueueStats
}

// NewRehashQueue builds an empty queue whose first parameter generation is
// active.
func NewRehashQueue(limits QueueLimits) *RehashQueue {
	return &RehashQueue{
		limits:    limits,
		gen:       1,
		activeGen: 1,
		nextBatch: 1,
		generations: map[uint64]*generationEntry{
			1: {
				view:  GenerationView{Generation: 1, Cost: limits.BaseCost, State: GenerationActive},
				state: GenerationActive,
			},
		},
		accounts: make(map[string]*credentialEntry),
		batches:  make(map[uint64]*RehashBatch),
	}
}

// ApplyLimits replaces the bounds of the queue. Existing state is never evicted
// by a shrink: limits that cannot cover the current state are rejected in full.
func (q *RehashQueue) ApplyLimits(limits QueueLimits) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !validQueueLimits(limits) {
		q.stats.Rejected++
		return ErrInvalidArgument
	}
	if limits.MaxAccounts < len(q.accounts) {
		q.stats.Rejected++
		return ErrAccountCap
	}
	if limits.MaxGenerations < len(q.generations) {
		q.stats.Rejected++
		return ErrGenerationCap
	}
	if limits.QueueWatermark < q.queueDepth {
		q.stats.Rejected++
		return ErrQueueWatermark
	}
	q.limits = limits
	return nil
}

// Limits returns the bounds the queue was built with.
func (q *RehashQueue) Limits() QueueLimits {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.limits
}

// Stats reports the counters of the queue. Size-like fields are derived from
// the authoritative maps and queue rather than maintained as independent
// counters, which keeps reconciliation exact after every entry point.
func (q *RehashQueue) Stats() QueueStats {
	q.mu.Lock()
	defer q.mu.Unlock()
	stats := q.stats
	stats.Accounts = len(q.accounts)
	stats.Generations = len(q.generations)
	stats.Queued = q.queueDepth
	return stats
}

// Sequence reports the next logical sequence number.
func (q *RehashQueue) Sequence() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.seq
}

// Scans reports how many queue entries every claim has inspected so far.
func (q *RehashQueue) Scans() int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stats.Scans
}

func hashSecret(password string) [32]byte {
	return sha256.Sum256([]byte(password))
}

func (q *RehashQueue) activeGeneration() (*generationEntry, error) {
	entry, ok := q.generations[q.activeGen]
	if !ok || entry.state != GenerationActive {
		return nil, ErrGenerationUnknown
	}
	return entry, nil
}

func (q *RehashQueue) appendToQueueLocked(credential *credentialEntry) {
	node := &queueNode{
		account:    credential.view.Account,
		generation: credential.view.Generation,
		prev:       q.queueTail,
	}
	if q.queueTail != nil {
		q.queueTail.next = node
	} else {
		q.queueHead = node
	}
	q.queueTail = node
	credential.queued = node
	q.queueDepth++
	if generation := q.generations[node.generation]; generation != nil {
		generation.view.Queued++
	}
}

func (q *RehashQueue) removeFromQueueLocked(credential *credentialEntry) {
	node := credential.queued
	if node == nil {
		return
	}
	if node.prev != nil {
		node.prev.next = node.next
	} else {
		q.queueHead = node.next
	}
	if node.next != nil {
		node.next.prev = node.prev
	} else {
		q.queueTail = node.prev
	}
	node.prev = nil
	node.next = nil
	credential.queued = nil
	if q.queueDepth > 0 {
		q.queueDepth--
	}
	if generation := q.generations[node.generation]; generation != nil && generation.view.Queued > 0 {
		generation.view.Queued--
	}
}

func (q *RehashQueue) removeQueueNodeLocked(node *queueNode) {
	credential := q.accounts[node.account]
	if credential != nil && credential.queued == node {
		q.removeFromQueueLocked(credential)
		return
	}

	// Keep the queue structurally consistent even if a node lacks a credential.
	if node.prev != nil {
		node.prev.next = node.next
	} else {
		q.queueHead = node.next
	}
	if node.next != nil {
		node.next.prev = node.prev
	} else {
		q.queueTail = node.prev
	}
	node.prev = nil
	node.next = nil
	if q.queueDepth > 0 {
		q.queueDepth--
	}
	if generation := q.generations[node.generation]; generation != nil && generation.view.Queued > 0 {
		generation.view.Queued--
	}
}

func (q *RehashQueue) setCredentialGenerationLocked(credential *credentialEntry, generation uint64, state string) bool {
	if generation <= credential.view.Generation {
		return false
	}
	oldGeneration := q.generations[credential.view.Generation]
	newGeneration := q.generations[generation]
	if oldGeneration == nil || newGeneration == nil {
		return false
	}
	if oldGeneration.view.Accounts > 0 {
		oldGeneration.view.Accounts--
	}
	credential.view.Generation = generation
	credential.view.Cost = newGeneration.view.Cost
	credential.view.State = state
	newGeneration.view.Accounts++
	q.seq++
	credential.sequence = q.seq
	return true
}

func (q *RehashQueue) normalizeStateLocked(credential *credentialEntry) {
	if credential.frozen {
		credential.view.State = CredentialFrozen
		return
	}
	generation := q.generations[credential.view.Generation]
	if generation != nil && generation.state == GenerationActive {
		credential.view.State = CredentialCurrent
	} else {
		credential.view.State = CredentialStale
	}
}

func (q *RehashQueue) requeueBatchTargetsLocked(batch *RehashBatch) int {
	requeued := 0
	for _, account := range batch.Targets {
		credential := q.accounts[account]
		if credential == nil {
			continue
		}
		if credential.leasedBy == batch.ID {
			credential.leasedBy = 0
		}
		if credential.frozen || credential.queued != nil || credential.leasedBy != 0 {
			continue
		}
		generation := q.generations[credential.view.Generation]
		if generation == nil || generation.state == GenerationRetired || credential.view.Generation == q.activeGen {
			continue
		}
		if q.queueDepth >= q.limits.QueueWatermark {
			continue
		}
		credential.view.State = CredentialStale
		q.appendToQueueLocked(credential)
		requeued++
	}
	return requeued
}

func (q *RehashQueue) expireBatchLocked(batch *RehashBatch) {
	if batch == nil || batch.State != BatchLeased {
		return
	}
	q.requeueBatchTargetsLocked(batch)
	batch.State = BatchExpired
}

// queuePayload is the serialized form written by ExportQueue. Secrets are kept
// separate from CredentialView because they are required for a resumed process
// to verify subsequent logins.
type queuePayload struct {
	Version     int
	Limits      QueueLimits
	Now         int
	Seq         uint64
	Gen         uint64
	ActiveGen   uint64
	NextBatch   uint64
	Generations []GenerationView
	Credentials []queueCredential
	Queue       []string
	Batches     []RehashBatch
	Stats       QueueStats
}

type queueCredential struct {
	Account    string `json:"a"`
	Generation uint64 `json:"g"`
	Cost       int    `json:"c"`
	State      string `json:"s"`
	Secret     []byte `json:"k"`
	Sequence   uint64 `json:"q"`
	LeasedBy   uint64 `json:"l"`
}

const queuePayloadVersion = 1

const queuePayloadMagic = "rehash-queue-v1\n"

// marshalQueuePayload encodes one queue payload inside a versioned, checksummed
// envelope. The checksum makes truncated or bit-corrupted transports fail
// before any state can be committed.
func marshalQueuePayload(payload queuePayload) ([]byte, error) {
	payload.Version = queuePayloadVersion
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(body)
	envelope := make([]byte, 0, len(queuePayloadMagic)+len(digest)*2+1+len(body))
	envelope = append(envelope, queuePayloadMagic...)
	envelope = append(envelope, hex.EncodeToString(digest[:])...)
	envelope = append(envelope, '\n')
	envelope = append(envelope, body...)
	return envelope, nil
}

// validQueueLimits reports whether the bounds are usable.
func validQueueLimits(limits QueueLimits) bool {
	return limits.MaxAccounts > 0 &&
		limits.MaxGenerations > 0 &&
		limits.BatchSize > 0 &&
		limits.QueueWatermark > 0 &&
		limits.ScanBudget > 0 &&
		limits.LeaseTicks > 0 &&
		limits.BaseCost > 0
}

func decodeQueuePayload(data []byte) (queuePayload, error) {
	var payload queuePayload
	if !bytes.HasPrefix(data, []byte(queuePayloadMagic)) {
		return payload, ErrBadPayload
	}
	rest := data[len(queuePayloadMagic):]
	newline := bytes.IndexByte(rest, '\n')
	if newline != 64 {
		return payload, ErrBadPayload
	}
	envelopeDigest := rest[:newline]
	body := rest[newline+1:]
	if len(body) == 0 {
		return payload, ErrBadPayload
	}
	digest := sha256.Sum256(body)
	if subtle.ConstantTimeCompare(envelopeDigest, []byte(hex.EncodeToString(digest[:]))) != 1 {
		return payload, ErrBadPayload
	}

	payloadDecoder := json.NewDecoder(bytes.NewReader(body))
	payloadDecoder.DisallowUnknownFields()
	if err := payloadDecoder.Decode(&payload); err != nil {
		return payload, ErrBadPayload
	}
	if err := payloadDecoder.Decode(&struct{}{}); err != io.EOF {
		return payload, ErrBadPayload
	}
	if payload.Version != queuePayloadVersion {
		return payload, ErrBadPayload
	}
	return payload, nil
}

func credentialStateValid(state string) bool {
	return state == CredentialCurrent || state == CredentialStale || state == CredentialFrozen
}

func generationStateValid(state string) bool {
	return state == GenerationActive || state == GenerationDraining || state == GenerationRetired
}

func batchStateValid(state string) bool {
	return state == BatchLeased || state == BatchApplied || state == BatchAborted || state == BatchExpired
}

func buildQueueFromPayload(payload queuePayload) (*RehashQueue, error) {
	if payload.Version != queuePayloadVersion {
		return nil, ErrBadPayload
	}
	if !validQueueLimits(payload.Limits) || payload.Now < 0 || payload.Gen == 0 || payload.ActiveGen == 0 || payload.NextBatch == 0 {
		return nil, ErrBadPayload
	}
	if len(payload.Generations) == 0 || len(payload.Generations) > payload.Limits.MaxGenerations {
		return nil, ErrBadPayload
	}
	if len(payload.Credentials) > payload.Limits.MaxAccounts {
		return nil, ErrBadPayload
	}
	if len(payload.Queue) > payload.Limits.QueueWatermark {
		return nil, ErrBadPayload
	}

	generations := make(map[uint64]*generationEntry, len(payload.Generations))
	previousGeneration := uint64(0)
	nextExpectedGeneration := uint64(1)
	maxGeneration := uint64(0)
	activeCount := 0
	activeGeneration := uint64(0)
	for _, view := range payload.Generations {
		if view.Generation == 0 || view.Cost <= 0 || !generationStateValid(view.State) {
			return nil, ErrBadPayload
		}
		if view.Generation <= previousGeneration || view.Accounts < 0 || view.Queued < 0 {
			return nil, ErrBadPayload
		}
		if view.Generation != nextExpectedGeneration {
			return nil, ErrBadPayload
		}
		if _, exists := generations[view.Generation]; exists {
			return nil, ErrBadPayload
		}
		view.Accounts = 0
		view.Queued = 0
		entry := &generationEntry{view: view, state: view.State}
		generations[view.Generation] = entry
		previousGeneration = view.Generation
		nextExpectedGeneration++
		if view.Generation > maxGeneration {
			maxGeneration = view.Generation
		}
		if view.State == GenerationActive {
			activeCount++
			activeGeneration = view.Generation
		}
	}
	if activeCount != 1 || activeGeneration != payload.ActiveGen || activeGeneration != maxGeneration || payload.Gen != maxGeneration {
		return nil, ErrBadPayload
	}

	accounts := make(map[string]*credentialEntry, len(payload.Credentials))
	order := make([]*credentialEntry, 0, len(payload.Credentials))
	for credentialIndex := range payload.Credentials {
		stored := &payload.Credentials[credentialIndex]
		if stored.Account == "" || len(stored.Secret) != 32 || !credentialStateValid(stored.State) {
			return nil, ErrBadPayload
		}
		if stored.Cost <= 0 || stored.Sequence > payload.Seq {
			return nil, ErrBadPayload
		}
		if _, exists := accounts[stored.Account]; exists {
			return nil, ErrBadPayload
		}
		generation := generations[stored.Generation]
		if generation == nil {
			return nil, ErrBadPayload
		}
		if stored.Cost != generation.view.Cost {
			return nil, ErrBadPayload
		}
		if stored.State == CredentialCurrent && generation.state != GenerationActive {
			return nil, ErrBadPayload
		}
		if stored.LeasedBy != 0 && stored.State == CredentialFrozen {
			return nil, ErrBadPayload
		}
		var secret [32]byte
		copy(secret[:], stored.Secret)
		state := CredentialStale
		switch stored.State {
		case CredentialCurrent:
			state = CredentialCurrent
		case CredentialFrozen:
			state = CredentialFrozen
		}
		credential := &credentialEntry{
			view: CredentialView{
				Account:    stored.Account,
				Generation: stored.Generation,
				Cost:       stored.Cost,
				State:      state,
			},
			secret:   secret,
			frozen:   stored.State == CredentialFrozen,
			leasedBy: stored.LeasedBy,
			sequence: stored.Sequence,
		}
		accounts[stored.Account] = credential
		order = append(order, credential)
		generation.view.Accounts++
		payload.Credentials[credentialIndex] = queueCredential{}
	}

	// Queue order is part of the exported state and is restored verbatim.
	var queueHead *queueNode
	var queueTail *queueNode
	queueDepth := 0
	queuedAccounts := make(map[string]struct{}, len(payload.Queue))
	for _, account := range payload.Queue {
		if account == "" {
			return nil, ErrBadPayload
		}
		if _, exists := queuedAccounts[account]; exists {
			return nil, ErrBadPayload
		}
		credential := accounts[account]
		if credential == nil || credential.frozen || credential.leasedBy != 0 || credential.queued != nil {
			return nil, ErrBadPayload
		}
		generation := generations[credential.view.Generation]
		if generation == nil || generation.state != GenerationDraining {
			return nil, ErrBadPayload
		}
		node := &queueNode{account: account, generation: credential.view.Generation, prev: queueTail}
		if queueTail != nil {
			queueTail.next = node
		} else {
			queueHead = node
		}
		queueTail = node
		credential.queued = node
		queuedAccounts[account] = struct{}{}
		queueDepth++
		generation.view.Queued++
	}

	// The generation counts in the payload are part of the state we are
	// reconciling. Verify them against the actual credentials and queue.
	for _, view := range payload.Generations {
		generation := generations[view.Generation]
		if generation.view.Accounts != view.Accounts || generation.view.Queued != view.Queued {
			return nil, ErrBadPayload
		}
	}

	batches := make(map[uint64]*RehashBatch, len(payload.Batches))
	targetsInBatches := make(map[string]uint64)
	maxBatchID := uint64(0)
	leasedBatches := 0
	for _, storedBatch := range payload.Batches {
		if storedBatch.ID == 0 || storedBatch.ID > maxBatchID {
			maxBatchID = storedBatch.ID
		}
		if _, exists := batches[storedBatch.ID]; exists || storedBatch.Generation == 0 || (storedBatch.State != BatchLeased && storedBatch.State != BatchExpired) {
			return nil, ErrBadPayload
		}
		if generations[storedBatch.Generation] == nil || storedBatch.LeaseUntil <= 0 || len(storedBatch.Targets) == 0 || storedBatch.Scanned < 0 {
			return nil, ErrBadPayload
		}
		batch := &RehashBatch{
			ID:         storedBatch.ID,
			Generation: storedBatch.Generation,
			Targets:    append([]string(nil), storedBatch.Targets...),
			State:      storedBatch.State,
			LeaseUntil: storedBatch.LeaseUntil,
			Scanned:    storedBatch.Scanned,
		}
		if batch.State == BatchLeased {
			leasedBatches++
		}
		for _, account := range batch.Targets {
			if account == "" {
				return nil, ErrBadPayload
			}
			if _, exists := targetsInBatches[account]; exists {
				return nil, ErrBadPayload
			}
			targetsInBatches[account] = batch.ID
			credential := accounts[account]
			if credential == nil {
				return nil, ErrBadPayload
			}
			if batch.State == BatchLeased {
				if credential.queued != nil || credential.leasedBy != batch.ID {
					return nil, ErrBadPayload
				}
			}
		}
		batches[batch.ID] = batch
	}
	if payload.NextBatch <= maxBatchID || payload.Stats.Batches < leasedBatches || payload.Stats.Completed > int64(payload.Stats.Batches) {
		return nil, ErrBadPayload
	}
	stats := payload.Stats
	if stats.Accounts < 0 || stats.Generations < 0 || stats.Queued < 0 || stats.Batches < 0 || stats.Completed < 0 || stats.Rehashed < 0 || stats.Logins < 0 || stats.Rejected < 0 || stats.Scans < 0 {
		return nil, ErrBadPayload
	}
	for _, credential := range order {
		if credential.leasedBy != 0 {
			batch := batches[credential.leasedBy]
			if batch == nil || batch.State != BatchLeased {
				return nil, ErrBadPayload
			}
		}
	}
	if payload.Stats.Accounts != len(accounts) || payload.Stats.Generations != len(generations) || payload.Stats.Queued != queueDepth {
		return nil, ErrBadPayload
	}

	return &RehashQueue{
		limits:      payload.Limits,
		now:         payload.Now,
		seq:         payload.Seq,
		gen:         payload.Gen,
		activeGen:   payload.ActiveGen,
		nextBatch:   payload.NextBatch,
		generations: generations,
		accounts:    accounts,
		order:       order,
		batches:     batches,
		queueHead:   queueHead,
		queueTail:   queueTail,
		queueDepth:  queueDepth,
		stats:       payload.Stats,
	}, nil
}

func sortedGenerationViews(generations map[uint64]*generationEntry) []GenerationView {
	views := make([]GenerationView, 0, len(generations))
	for _, generation := range generations {
		views = append(views, generation.view)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Generation < views[j].Generation })
	return views
}

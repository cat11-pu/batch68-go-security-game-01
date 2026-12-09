package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while accepting nonces, resolving records, moving the
// ledger across epochs and generations, compacting retired epochs and
// restoring a snapshot.
var (
	ErrInvalidNonce      = errors.New("nonce epoch ledger: invalid nonce")
	ErrNonceReused       = errors.New("nonce epoch ledger: nonce already accepted")
	ErrNonceUnknown      = errors.New("nonce epoch ledger: nonce not searchable")
	ErrEpochUnknown      = errors.New("nonce epoch ledger: unknown epoch")
	ErrEpochOpen         = errors.New("nonce epoch ledger: epoch is still open")
	ErrEpochEmpty        = errors.New("nonce epoch ledger: epoch has no accepted nonce")
	ErrGenerationUnknown = errors.New("nonce epoch ledger: unknown generation")
	ErrGenerationCurrent = errors.New("nonce epoch ledger: generation is still current")
	ErrBudgetBelowUsage  = errors.New("nonce epoch ledger: live ceiling below current usage")
	ErrBadConfig         = errors.New("nonce epoch ledger: invalid configuration")
	ErrBadSnapshot       = errors.New("nonce epoch ledger: malformed snapshot")
	ErrInconsistent      = errors.New("nonce epoch ledger: internal accounting inconsistent")
)

// Accepted nonce length bounds and ledger-wide hard ceilings.
const (
	MinNonceLength      = 8
	MaxNonceLength      = 128
	DefaultEpochSpan    = 1024
	MaxEpochSpan        = 65536
	DefaultRetain       = 16
	MinRetainEpochs     = 2
	MaxRetainEpochs     = 64
	DefaultMaxLive      = 1000000
	MaxLiveNonces       = 1000000
	DefaultGenSpan      = 8
	MaxGenerationSpan   = 64
	DefaultCompactBatch = 4096
	MaxCompactBatch     = 65536
)

const (
	snapshotFormat  = "gsb-batch68-go-security-nonce-epoch-ledger"
	snapshotVersion = 1
)

// Config bounds one nonce epoch ledger. EpochSpan is the number of accepted
// nonces that fills one epoch and seals it automatically. RetainEpochs is the
// number of sealed epochs that stay searchable; older sealed epochs are
// retired as whole units. MaxLive is the hard ceiling on searchable nonces
// and is raised to at least EpochSpan. GenerationSpan is the number of sealed
// epochs that completes one generation and opens the next. CompactBatch bounds
// how many retired epoch shells one compaction frees. A zero value is
// replaced by the documented default; the constructor clips a value outside
// the hard bounds, while Configure rejects it.
type Config struct {
	EpochSpan      int
	RetainEpochs   int
	MaxLive        int
	GenerationSpan int
	CompactBatch   int
}

// Record is one accepted nonce. Sequence is the ledger-wide acceptance order
// starting at one; Epoch and Generation identify the epoch and generation
// that accepted the nonce.
type Record struct {
	Nonce      string
	Epoch      uint64
	Sequence   uint64
	Generation uint64
}

// Acceptance is returned by Accept for one successful acceptance. Sealed
// reports whether this acceptance filled and sealed its epoch. Retired is the
// number of nonces that stopped being searchable because retention or the live
// ceiling retired sealed epochs while recording this nonce.
type Acceptance struct {
	Record
	Sealed  bool
	Retired int
}

// BatchAcceptance summarizes one AcceptBatch call. Sealed is the number of
// epochs sealed while applying the batch and Retired is the total number of
// nonces that stopped being searchable.
type BatchAcceptance struct {
	Applied    int
	Sealed     int
	Retired    int
	Generation uint64
}

// CheckResult is the outcome of looking up one structurally valid nonce.
// Accepted is false when the nonce is not currently searchable; Epoch,
// Sequence and Generation are zero in that case.
type CheckResult struct {
	Nonce      string
	Accepted   bool
	Epoch      uint64
	Sequence   uint64
	Generation uint64
}

// EpochStamp describes one epoch. FirstSeq and LastSeq are the acceptance
// sequences of the first and last nonce recorded in the epoch; they are zero
// for an epoch without entries. A sealed epoch keeps its stamp until it is
// retired.
type EpochStamp struct {
	Epoch      uint64
	Generation uint64
	Entries    int
	FirstSeq   uint64
	LastSeq    uint64
	Sealed     bool
}

// GenerationStamp describes one generation. FirstEpoch and LastEpoch are the
// bounds of its live epochs, Epochs counts live epochs, Sealed counts live
// sealed epochs and Live is the number of searchable nonces it owns.
type GenerationStamp struct {
	Generation uint64
	FirstEpoch uint64
	LastEpoch  uint64
	Epochs     int
	Sealed     int
	Live       int
	Current    bool
}

// CompactResult summarizes one Compact call. FreedEpochs and FreedNonces count
// the retired epoch shells and the nonces they held that were released by this
// call, DroppedGenerations counts generation buckets that became unreachable,
// Remaining is the number of retired epoch shells left for a later call, Live
// is the searchable nonce count afterwards and Generation is the current
// generation.
type CompactResult struct {
	FreedEpochs        int
	FreedNonces        int
	DroppedGenerations int
	Remaining          int
	Live               int
	Generation         uint64
}

// Stats is a point-in-time counter and gauge view of one ledger.
type Stats struct {
	Accepted    uint64
	Reused      uint64
	Invalid     uint64
	Sealed      uint64
	Retired     uint64
	Lookups     uint64
	Restores    uint64
	Compactions uint64
	Live        int
	Capacity    int
	Epochs      int
	Generations int
	Generation  uint64
}

// ledgerEpoch is one open or sealed epoch. A retired epoch keeps its shell
// and nonce list until compaction frees it.
type ledgerEpoch struct {
	stamp  EpochStamp
	nonces []string
}

// generationBucket groups a run of epochs that belong to one generation.
type generationBucket struct {
	id          uint64
	epochIDs    []uint64
	sealedTotal int
}

// NonceEpochLedger owns the searchable set of accepted nonces and the epoch
// and generation index over that set.
type NonceEpochLedger struct {
	mu          sync.Mutex
	cfg         Config
	generation  uint64
	sequence    uint64
	nextEpoch   uint64
	open        *ledgerEpoch
	sealed      []*ledgerEpoch
	generations []*generationBucket
	retired     []*ledgerEpoch
	index       map[string]uint64
	stats       Stats
}

// NewNonceEpochLedger returns a ready ledger. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil.
func NewNonceEpochLedger(cfg Config) *NonceEpochLedger {
	cfg = normalizeLedgerConfig(cfg)
	return &NonceEpochLedger{
		cfg:         cfg,
		generation:  1,
		nextEpoch:   1,
		index:       make(map[string]uint64, cfg.MaxLive),
		generations: []*generationBucket{{id: 1}},
	}
}

// Config returns the effective configuration of the ledger.
func (l *NonceEpochLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard
// bounds with ErrBadConfig. A live ceiling below the current searchable count
// is rejected with ErrBudgetBelowUsage; the current epoch, the generation and
// the counters are kept on success.
func (l *NonceEpochLedger) Configure(cfg Config) error {
	if err := validateLedgerConfig(cfg); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if cfg.MaxLive < len(l.index) {
		return ErrBudgetBelowUsage
	}
	l.cfg = cfg
	return nil
}

func isValidNonce(nonce string) bool {
	if len(nonce) < MinNonceLength || len(nonce) > MaxNonceLength {
		return false
	}
	for i := 0; i < len(nonce); i++ {
		c := nonce[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return false
	}
	return true
}

func validateNonce(nonce string) error {
	if !isValidNonce(nonce) {
		return ErrInvalidNonce
	}
	return nil
}

func (l *NonceEpochLedger) incrementInvalid() {
	l.mu.Lock()
	l.stats.Invalid++
	l.mu.Unlock()
}

// Accept validates and records one nonce. A valid nonce is 8 to 128 bytes
// long and consists only of lowercase hexadecimal digits. Every structurally
// valid attempt performs exactly one searchable-set map lookup.
func (l *NonceEpochLedger) Accept(nonce string) (Acceptance, error) {
	if err := validateNonce(nonce); err != nil {
		l.incrementInvalid()
		return Acceptance{}, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Lookups++
	if _, exists := l.index[nonce]; exists {
		l.stats.Reused++
		return Acceptance{}, ErrNonceReused
	}
	return l.acceptValidLocked(nonce), nil
}

// AcceptBatch validates the whole batch before accepting anything. A malformed
// nonce or a nonce already recorded, including an earlier nonce in the same
// batch, rejects the entire batch and leaves the ledger unchanged.
func (l *NonceEpochLedger) AcceptBatch(nonces []string) (BatchAcceptance, error) {
	invalid := 0
	for _, nonce := range nonces {
		if !isValidNonce(nonce) {
			invalid++
		}
	}
	if invalid > 0 {
		l.mu.Lock()
		l.stats.Invalid += uint64(invalid)
		l.mu.Unlock()
		return BatchAcceptance{}, ErrInvalidNonce
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	batchSeen := make(map[string]struct{}, len(nonces))
	for _, nonce := range nonces {
		l.stats.Lookups++
		if _, exists := l.index[nonce]; exists {
			l.stats.Reused++
			return BatchAcceptance{}, ErrNonceReused
		}
		if _, duplicate := batchSeen[nonce]; duplicate {
			l.stats.Reused++
			return BatchAcceptance{}, ErrNonceReused
		}
		batchSeen[nonce] = struct{}{}
	}

	result := BatchAcceptance{Applied: len(nonces)}
	for _, nonce := range nonces {
		acceptance := l.acceptValidLocked(nonce)
		if acceptance.Sealed {
			result.Sealed++
		}
		result.Retired += acceptance.Retired
	}
	result.Generation = l.generation
	return result, nil
}

// Resolve returns the record of one searchable nonce after exactly one
// searchable-set lookup.
func (l *NonceEpochLedger) Resolve(nonce string) (Record, error) {
	if err := validateNonce(nonce); err != nil {
		l.incrementInvalid()
		return Record{}, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Lookups++
	sequence, exists := l.index[nonce]
	if !exists {
		return Record{}, ErrNonceUnknown
	}
	epoch := l.epochForSequenceLocked(sequence)
	if epoch == nil {
		return Record{}, ErrInconsistent
	}
	return Record{
		Nonce:      nonce,
		Epoch:      epoch.stamp.Epoch,
		Sequence:   sequence,
		Generation: epoch.stamp.Generation,
	}, nil
}

// Check validates one nonce and reports whether it is searchable. A
// structurally valid nonce performs exactly one map lookup.
func (l *NonceEpochLedger) Check(nonce string) (CheckResult, error) {
	if err := validateNonce(nonce); err != nil {
		l.incrementInvalid()
		return CheckResult{}, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Lookups++
	sequence, exists := l.index[nonce]
	if !exists {
		return CheckResult{Nonce: nonce}, nil
	}
	epoch := l.epochForSequenceLocked(sequence)
	if epoch == nil {
		return CheckResult{}, ErrInconsistent
	}
	return CheckResult{
		Nonce:      nonce,
		Accepted:   true,
		Epoch:      epoch.stamp.Epoch,
		Sequence:   sequence,
		Generation: epoch.stamp.Generation,
	}, nil
}

// LookupGeneration returns the generation that accepted one searchable
// nonce.
func (l *NonceEpochLedger) LookupGeneration(nonce string) (uint64, error) {
	if err := validateNonce(nonce); err != nil {
		l.incrementInvalid()
		return 0, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	sequence, exists := l.index[nonce]
	if !exists {
		return 0, ErrNonceUnknown
	}
	epoch := l.epochForSequenceLocked(sequence)
	if epoch == nil {
		return 0, ErrInconsistent
	}
	return epoch.stamp.Generation, nil
}

// epochForSequenceLocked locates the at most RetainEpochs+1 live epoch that
// owns an acceptance sequence. The map lookup remains the only collected-set
// lookup on a judgment path; this is a bounded epoch-index scan.
func (l *NonceEpochLedger) epochForSequenceLocked(sequence uint64) *ledgerEpoch {
	for _, epoch := range l.sealed {
		if sequence >= epoch.stamp.FirstSeq && sequence <= epoch.stamp.LastSeq {
			return epoch
		}
	}
	if l.open != nil && sequence >= l.open.stamp.FirstSeq && sequence <= l.open.stamp.LastSeq {
		return l.open
	}
	return nil
}

func (l *NonceEpochLedger) generationBucketLocked(id uint64) *generationBucket {
	for _, bucket := range l.generations {
		if bucket.id == id {
			return bucket
		}
	}
	return nil
}

func (l *NonceEpochLedger) generationStampLocked(id uint64) (GenerationStamp, bool) {
	if l.generationBucketLocked(id) == nil {
		return GenerationStamp{}, false
	}
	stamp := GenerationStamp{Generation: id, Current: id == l.generation}
	addEpoch := func(epoch *ledgerEpoch) {
		if epoch.stamp.Generation != id {
			return
		}
		stamp.Epochs++
		if epoch.stamp.Sealed {
			stamp.Sealed++
		}
		stamp.Live += epoch.stamp.Entries
		if stamp.FirstEpoch == 0 || epoch.stamp.Epoch < stamp.FirstEpoch {
			stamp.FirstEpoch = epoch.stamp.Epoch
		}
		if epoch.stamp.Epoch > stamp.LastEpoch {
			stamp.LastEpoch = epoch.stamp.Epoch
		}
	}
	for _, epoch := range l.sealed {
		addEpoch(epoch)
	}
	if l.open != nil {
		addEpoch(l.open)
	}
	return stamp, true
}

// EpochReport returns the stamp of one live open or sealed epoch.
func (l *NonceEpochLedger) EpochReport(epoch uint64) (EpochStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	for _, candidate := range l.sealed {
		if candidate.stamp.Epoch == epoch {
			return candidate.stamp, nil
		}
	}
	if l.open != nil && l.open.stamp.Epoch == epoch {
		return l.open.stamp, nil
	}
	return EpochStamp{}, ErrEpochUnknown
}

// RecentEpochs lists live epoch stamps newest first.
func (l *NonceEpochLedger) RecentEpochs(limit int) ([]EpochStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	result := make([]EpochStamp, 0)
	if limit < 1 {
		return result, nil
	}
	if l.open != nil {
		result = append(result, l.open.stamp)
	}
	for i := len(l.sealed) - 1; i >= 0 && len(result) < limit; i-- {
		result = append(result, l.sealed[i].stamp)
	}
	return result, nil
}

// OpenEpoch returns the stamp of the current open epoch.
func (l *NonceEpochLedger) OpenEpoch() (EpochStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.open == nil || len(l.open.nonces) == 0 {
		return EpochStamp{}, ErrEpochEmpty
	}
	return l.open.stamp, nil
}

func (l *NonceEpochLedger) advanceGenerationLocked() GenerationStamp {
	l.generation++
	l.generations = append(l.generations, &generationBucket{id: l.generation})
	stamp, _ := l.generationStampLocked(l.generation)
	return stamp
}

// SealEpoch seals the open epoch before it is full and advances the epoch
// order exactly like an automatic seal, including generation rollover.
func (l *NonceEpochLedger) SealEpoch() (EpochStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.open == nil || len(l.open.nonces) == 0 {
		return EpochStamp{}, ErrEpochEmpty
	}
	stamp, _ := l.sealOpenLocked(true)
	return stamp, nil
}

func insertRetiredSorted(retired []*ledgerEpoch, epoch *ledgerEpoch) []*ledgerEpoch {
	pos := sort.Search(len(retired), func(i int) bool {
		return retired[i].stamp.Epoch >= epoch.stamp.Epoch
	})
	if pos < len(retired) && retired[pos].stamp.Epoch == epoch.stamp.Epoch {
		return retired
	}
	retired = append(retired, nil)
	copy(retired[pos+1:], retired[pos:])
	retired[pos] = epoch
	return retired
}

func (l *NonceEpochLedger) detachRetiredLocked(epoch *ledgerEpoch) int {
	removed := len(epoch.nonces)
	for _, nonce := range epoch.nonces {
		delete(l.index, nonce)
	}
	l.stats.Retired += uint64(removed)
	epoch.stamp.Sealed = true
	l.retired = insertRetiredSorted(l.retired, epoch)
	return removed
}

func (l *NonceEpochLedger) removeSealedEpochLocked(epochID uint64) *ledgerEpoch {
	for i, epoch := range l.sealed {
		if epoch.stamp.Epoch == epochID {
			l.sealed = append(l.sealed[:i], l.sealed[i+1:]...)
			return epoch
		}
	}
	return nil
}

// enforceLimitsLocked retires whole oldest sealed epochs until both the
// retention-window and live-count ceilings hold.
func (l *NonceEpochLedger) enforceLimitsLocked() int {
	retiredNonces := 0
	for len(l.sealed) > 0 &&
		(len(l.sealed) > l.cfg.RetainEpochs || len(l.index) > l.cfg.MaxLive) {
		epoch := l.sealed[0]
		l.sealed = l.sealed[1:]
		retiredNonces += l.detachRetiredLocked(epoch)
	}
	return retiredNonces
}

func (l *NonceEpochLedger) sealOpenLocked(rollGeneration bool) (EpochStamp, int) {
	epoch := l.open
	if epoch == nil || len(epoch.nonces) == 0 {
		return EpochStamp{}, 0
	}

	epoch.stamp.Sealed = true
	l.open = nil
	l.sealed = append(l.sealed, epoch)
	l.stats.Sealed++

	bucket := l.generationBucketLocked(epoch.stamp.Generation)
	if bucket != nil {
		bucket.sealedTotal++
	}
	retiredNonces := l.enforceLimitsLocked()

	if rollGeneration && bucket != nil &&
		epoch.stamp.Generation == l.generation &&
		bucket.sealedTotal >= l.cfg.GenerationSpan {
		l.advanceGenerationLocked()
	}
	return epoch.stamp, retiredNonces
}

func (l *NonceEpochLedger) createOpenEpochLocked(sequence uint64) *ledgerEpoch {
	epochID := l.nextEpoch
	l.nextEpoch++
	epoch := &ledgerEpoch{
		stamp: EpochStamp{
			Epoch:      epochID,
			Generation: l.generation,
			FirstSeq:   sequence,
			LastSeq:    sequence,
		},
		nonces: make([]string, 0, l.cfg.EpochSpan),
	}
	l.open = epoch
	if bucket := l.generationBucketLocked(l.generation); bucket != nil {
		bucket.epochIDs = append(bucket.epochIDs, epochID)
	}
	return epoch
}

func (l *NonceEpochLedger) acceptValidLocked(nonce string) Acceptance {
	l.sequence++
	sequence := l.sequence

	epoch := l.open
	if epoch == nil {
		epoch = l.createOpenEpochLocked(sequence)
	}

	epoch.nonces = append(epoch.nonces, nonce)
	epoch.stamp.Entries = len(epoch.nonces)
	epoch.stamp.LastSeq = sequence

	record := Record{
		Nonce:      nonce,
		Epoch:      epoch.stamp.Epoch,
		Sequence:   sequence,
		Generation: epoch.stamp.Generation,
	}
	l.index[nonce] = sequence
	l.stats.Accepted++

	retiredNonces := l.enforceLimitsLocked()
	sealed := len(epoch.nonces) >= l.cfg.EpochSpan
	if sealed {
		_, sealedRetired := l.sealOpenLocked(true)
		retiredNonces += sealedRetired
	}

	return Acceptance{Record: record, Sealed: sealed, Retired: retiredNonces}
}

// RetireEpoch retires one live sealed epoch and removes its nonces from the
// searchable set. The shell remains until Compact frees it.
func (l *NonceEpochLedger) RetireEpoch(epoch uint64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.open != nil && l.open.stamp.Epoch == epoch {
		return 0, ErrEpochOpen
	}
	target := l.removeSealedEpochLocked(epoch)
	if target == nil {
		return 0, ErrEpochUnknown
	}
	return l.detachRetiredLocked(target), nil
}

// Generation returns the current generation of the ledger.
func (l *NonceEpochLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.generation
}

// GenerationReport returns the stamp of one tracked generation.
func (l *NonceEpochLedger) GenerationReport(generation uint64) (GenerationStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stamp, ok := l.generationStampLocked(generation)
	if !ok {
		return GenerationStamp{}, ErrGenerationUnknown
	}
	return stamp, nil
}

// RecentGenerations lists tracked generation stamps newest first.
func (l *NonceEpochLedger) RecentGenerations(limit int) ([]GenerationStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	result := make([]GenerationStamp, 0)
	if limit < 1 {
		return result, nil
	}
	start := len(l.generations) - limit
	if start < 0 {
		start = 0
	}
	for i := len(l.generations) - 1; i >= start; i-- {
		stamp, _ := l.generationStampLocked(l.generations[i].id)
		result = append(result, stamp)
	}
	return result, nil
}

// RotateGeneration seals the open epoch when it has entries and then opens a
// new empty current generation.
func (l *NonceEpochLedger) RotateGeneration() (GenerationStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.open != nil && len(l.open.nonces) > 0 {
		_, _ = l.sealOpenLocked(false)
	}
	return l.advanceGenerationLocked(), nil
}

// PurgeGeneration retires every live epoch of a non-current generation.
func (l *NonceEpochLedger) PurgeGeneration(generation uint64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.generationBucketLocked(generation) == nil {
		return 0, ErrGenerationUnknown
	}
	if generation == l.generation {
		return 0, ErrGenerationCurrent
	}

	targets := make([]*ledgerEpoch, 0)
	for _, epoch := range l.sealed {
		if epoch.stamp.Generation == generation {
			targets = append(targets, epoch)
		}
	}
	if l.open != nil && l.open.stamp.Generation == generation {
		targets = append(targets, l.open)
	}

	retiredNonces := 0
	for _, target := range targets {
		if target == l.open {
			l.open = nil
		} else {
			l.removeSealedEpochLocked(target.stamp.Epoch)
		}
		retiredNonces += l.detachRetiredLocked(target)
	}
	return retiredNonces, nil
}

// Compact frees up to CompactBatch retired epoch shells, oldest first, and
// drops generation buckets with neither a live epoch nor a retired shell.
func (l *NonceEpochLedger) Compact() (CompactResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	batch := l.cfg.CompactBatch
	if batch > len(l.retired) {
		batch = len(l.retired)
	}
	freedNonces := 0
	for i := 0; i < batch; i++ {
		epoch := l.retired[i]
		freedNonces += len(epoch.nonces)
		epoch.nonces = nil
	}
	l.retired = l.retired[batch:]

	keptGenerations := make([]*generationBucket, 0, len(l.generations))
	droppedGenerations := 0
	for _, bucket := range l.generations {
		if bucket.id == l.generation {
			keptGenerations = append(keptGenerations, bucket)
			continue
		}
		reachable := false
		for _, epoch := range l.sealed {
			if epoch.stamp.Generation == bucket.id {
				reachable = true
				break
			}
		}
		if !reachable && l.open != nil && l.open.stamp.Generation == bucket.id {
			reachable = true
		}
		if !reachable {
			for _, epoch := range l.retired {
				if epoch.stamp.Generation == bucket.id {
					reachable = true
					break
				}
			}
		}
		if reachable {
			keptGenerations = append(keptGenerations, bucket)
		} else {
			droppedGenerations++
		}
	}
	l.generations = keptGenerations
	l.stats.Compactions++

	return CompactResult{
		FreedEpochs:        batch,
		FreedNonces:        freedNonces,
		DroppedGenerations: droppedGenerations,
		Remaining:          len(l.retired),
		Live:               len(l.index),
		Generation:         l.generation,
	}, nil
}

// Capacity returns the effective live ceiling of the ledger.
func (l *NonceEpochLedger) Capacity() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.MaxLive
}

// LiveCount returns the number of searchable nonces.
func (l *NonceEpochLedger) LiveCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.index)
}

// EpochCount returns the number of live open and sealed epochs.
func (l *NonceEpochLedger) EpochCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	count := len(l.sealed)
	if l.open != nil {
		count++
	}
	return count
}

// Stats returns the counters and current gauges of the ledger. Lookups counts
// the searchable-set lookups performed by structurally valid Accept, Check
// and Resolve calls, plus batch validation lookups.
func (l *NonceEpochLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()

	stats := l.stats
	stats.Live = len(l.index)
	stats.Capacity = l.cfg.MaxLive
	stats.Epochs = len(l.sealed)
	if l.open != nil {
		stats.Epochs++
	}
	stats.Generations = len(l.generations)
	stats.Generation = l.generation
	return stats
}

func epochSequenceConsistent(epoch *ledgerEpoch) bool {
	stamp := epoch.stamp
	return stamp.Entries == len(epoch.nonces) &&
		stamp.Entries > 0 &&
		stamp.FirstSeq > 0 &&
		stamp.LastSeq >= stamp.FirstSeq &&
		stamp.LastSeq-stamp.FirstSeq+1 == uint64(stamp.Entries)
}

// Verify checks that the searchable set, epoch order, generation index and
// counters agree with each other.
func (l *NonceEpochLedger) Verify() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateLedgerConfig(l.cfg); err != nil {
		return ErrInconsistent
	}
	if l.generation == 0 || len(l.generations) == 0 ||
		l.generations[len(l.generations)-1].id != l.generation {
		return ErrInconsistent
	}
	generationIDs := make(map[uint64]struct{}, len(l.generations))
	for i, bucket := range l.generations {
		if bucket.id == 0 || (i > 0 && bucket.id <= l.generations[i-1].id) {
			return ErrInconsistent
		}
		generationIDs[bucket.id] = struct{}{}
	}
	if l.sequence != l.stats.Accepted {
		return ErrInconsistent
	}

	liveCount := 0
	liveNonces := make(map[string]struct{})
	checkLiveEpoch := func(epoch *ledgerEpoch, expectedSealed bool) error {
		if epoch == nil || !epochSequenceConsistent(epoch) {
			return ErrInconsistent
		}
		if _, ok := generationIDs[epoch.stamp.Generation]; !ok {
			return ErrInconsistent
		}
		if epoch.stamp.Sealed != expectedSealed {
			return ErrInconsistent
		}
		for i, nonce := range epoch.nonces {
			if !isValidNonce(nonce) {
				return ErrInconsistent
			}
			if _, duplicate := liveNonces[nonce]; duplicate {
				return ErrInconsistent
			}
			liveNonces[nonce] = struct{}{}
			expectedSequence := epoch.stamp.FirstSeq + uint64(i)
			sequence, exists := l.index[nonce]
			if !exists {
				return ErrInconsistent
			}
			if sequence != expectedSequence {
				return ErrInconsistent
			}
			liveCount++
		}
		return nil
	}

	for i, epoch := range l.sealed {
		if i > 0 && epoch.stamp.Epoch <= l.sealed[i-1].stamp.Epoch {
			return ErrInconsistent
		}
		if err := checkLiveEpoch(epoch, true); err != nil {
			return err
		}
	}
	if l.open != nil {
		if l.open.stamp.Sealed {
			return ErrInconsistent
		}
		if err := checkLiveEpoch(l.open, false); err != nil {
			return err
		}
	}
	if liveCount != len(l.index) {
		return ErrInconsistent
	}

	allEpochs := make([]*ledgerEpoch, 0, len(l.sealed)+len(l.retired)+1)
	allEpochs = append(allEpochs, l.sealed...)
	allEpochs = append(allEpochs, l.retired...)
	if l.open != nil {
		allEpochs = append(allEpochs, l.open)
	}
	sort.Slice(allEpochs, func(i, j int) bool {
		return allEpochs[i].stamp.Epoch < allEpochs[j].stamp.Epoch
	})
	seenEpochIDs := make(map[uint64]struct{}, len(allEpochs))
	var previousLast uint64
	for i, epoch := range allEpochs {
		if epoch == nil || !epochSequenceConsistent(epoch) {
			return ErrInconsistent
		}
		if _, ok := generationIDs[epoch.stamp.Generation]; !ok {
			return ErrInconsistent
		}
		if _, duplicate := seenEpochIDs[epoch.stamp.Epoch]; duplicate {
			return ErrInconsistent
		}
		seenEpochIDs[epoch.stamp.Epoch] = struct{}{}
		if i > 0 && epoch.stamp.FirstSeq != previousLast+1 {
			return ErrInconsistent
		}
		previousLast = epoch.stamp.LastSeq
	}
	return nil
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

type snapshotEpoch struct {
	Stamp  EpochStamp `json:"stamp"`
	Nonces []string   `json:"nonces"`
}

type snapshotGeneration struct {
	ID          uint64   `json:"id"`
	EpochIDs    []uint64 `json:"epoch_ids,omitempty"`
	SealedTotal int      `json:"sealed_total"`
}

type snapshotState struct {
	Version     int                  `json:"version"`
	Config      Config               `json:"config"`
	Generation  uint64               `json:"generation"`
	Sequence    uint64               `json:"sequence"`
	NextEpoch   uint64               `json:"next_epoch"`
	Open        *snapshotEpoch       `json:"open,omitempty"`
	Sealed      []*snapshotEpoch     `json:"sealed"`
	Retired     []*snapshotEpoch     `json:"retired"`
	Generations []snapshotGeneration `json:"generations"`
	Stats       Stats                `json:"stats"`
}

func snapshotEpochDTO(epoch *ledgerEpoch) *snapshotEpoch {
	if epoch == nil {
		return nil
	}
	return &snapshotEpoch{Stamp: epoch.stamp, Nonces: append([]string(nil), epoch.nonces...)}
}

func snapshotEpochDTOs(epochs []*ledgerEpoch) []*snapshotEpoch {
	result := make([]*snapshotEpoch, 0, len(epochs))
	for _, epoch := range epochs {
		result = append(result, snapshotEpochDTO(epoch))
	}
	return result
}

func (l *NonceEpochLedger) snapshotStateLocked() snapshotState {
	stats := l.stats
	stats.Live = len(l.index)
	stats.Capacity = l.cfg.MaxLive
	stats.Epochs = len(l.sealed)
	if l.open != nil {
		stats.Epochs++
	}
	stats.Generations = len(l.generations)
	stats.Generation = l.generation

	generations := make([]snapshotGeneration, 0, len(l.generations))
	for _, bucket := range l.generations {
		generations = append(generations, snapshotGeneration{
			ID:          bucket.id,
			EpochIDs:    append([]uint64(nil), bucket.epochIDs...),
			SealedTotal: bucket.sealedTotal,
		})
	}

	return snapshotState{
		Version:     snapshotVersion,
		Config:      l.cfg,
		Generation:  l.generation,
		Sequence:    l.sequence,
		NextEpoch:   l.nextEpoch,
		Open:        snapshotEpochDTO(l.open),
		Sealed:      snapshotEpochDTOs(l.sealed),
		Retired:     snapshotEpochDTOs(l.retired),
		Generations: generations,
		Stats:       stats,
	}
}

// Snapshot returns one opaque, self-contained and checksummed image.
func (l *NonceEpochLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	state, err := json.Marshal(l.snapshotStateLocked())
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(state)
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		State:    state,
	}
	return json.Marshal(envelope)
}

func snapshotEpochFromDTO(dto *snapshotEpoch) *ledgerEpoch {
	return &ledgerEpoch{stamp: dto.Stamp, nonces: dto.Nonces}
}

func decodeSnapshot(data []byte) (*NonceEpochLedger, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion ||
		len(envelope.State) == 0 || len(envelope.Checksum) != 64 {
		return nil, ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.State)
	expectedChecksum := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(envelope.Checksum), []byte(expectedChecksum)) != 1 {
		return nil, ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.State, &state); err != nil {
		return nil, ErrBadSnapshot
	}
	return ledgerFromSnapshot(&state)
}

func snapshotEpochListSorted(epochs []*snapshotEpoch) bool {
	for i, epoch := range epochs {
		if epoch == nil {
			return false
		}
		if i > 0 && epoch.Stamp.Epoch <= epochs[i-1].Stamp.Epoch {
			return false
		}
	}
	return true
}

func ledgerFromSnapshot(state *snapshotState) (*NonceEpochLedger, error) {
	if state == nil || state.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if err := validateLedgerConfig(state.Config); err != nil {
		return nil, ErrBadSnapshot
	}
	if state.Generation == 0 || state.NextEpoch == 0 || len(state.Generations) == 0 {
		return nil, ErrBadSnapshot
	}

	generationIDs := make(map[uint64]struct{}, len(state.Generations))
	for i, bucket := range state.Generations {
		if bucket.ID == 0 || (i > 0 && bucket.ID <= state.Generations[i-1].ID) {
			return nil, ErrBadSnapshot
		}
		generationIDs[bucket.ID] = struct{}{}
	}
	if state.Generations[len(state.Generations)-1].ID != state.Generation {
		return nil, ErrBadSnapshot
	}
	if !snapshotEpochListSorted(state.Sealed) || !snapshotEpochListSorted(state.Retired) {
		return nil, ErrBadSnapshot
	}
	if state.Open != nil && state.Open.Stamp.Sealed {
		return nil, ErrBadSnapshot
	}

	allEpochs := make([]*snapshotEpoch, 0, len(state.Sealed)+len(state.Retired)+1)
	if state.Open != nil {
		allEpochs = append(allEpochs, state.Open)
	}
	allEpochs = append(allEpochs, state.Sealed...)
	allEpochs = append(allEpochs, state.Retired...)

	epochIDs := make(map[uint64]struct{}, len(allEpochs))
	for _, epoch := range allEpochs {
		if epoch == nil {
			return nil, ErrBadSnapshot
		}
		stamp := epoch.Stamp
		if stamp.Epoch == 0 || stamp.Generation == 0 || stamp.Entries <= 0 ||
			len(epoch.Nonces) != stamp.Entries ||
			stamp.FirstSeq == 0 || stamp.LastSeq < stamp.FirstSeq ||
			stamp.LastSeq-stamp.FirstSeq+1 != uint64(stamp.Entries) {
			return nil, ErrBadSnapshot
		}
		if _, ok := generationIDs[stamp.Generation]; !ok {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := epochIDs[stamp.Epoch]; duplicate {
			return nil, ErrBadSnapshot
		}
		epochIDs[stamp.Epoch] = struct{}{}
		for _, nonce := range epoch.Nonces {
			if !isValidNonce(nonce) {
				return nil, ErrBadSnapshot
			}
		}
	}

	sort.Slice(allEpochs, func(i, j int) bool {
		return allEpochs[i].Stamp.Epoch < allEpochs[j].Stamp.Epoch
	})
	var previousLast uint64
	for i, epoch := range allEpochs {
		if i > 0 && epoch.Stamp.FirstSeq != previousLast+1 {
			return nil, ErrBadSnapshot
		}
		previousLast = epoch.Stamp.LastSeq
		if previousLast > state.Sequence {
			return nil, ErrBadSnapshot
		}
	}
	if state.Open != nil && state.NextEpoch != state.Open.Stamp.Epoch+1 {
		return nil, ErrBadSnapshot
	}

	sealedEpochs := make([]*ledgerEpoch, 0, len(state.Sealed))
	for _, epoch := range state.Sealed {
		if !epoch.Stamp.Sealed {
			return nil, ErrBadSnapshot
		}
		sealedEpochs = append(sealedEpochs, snapshotEpochFromDTO(epoch))
	}
	retiredEpochs := make([]*ledgerEpoch, 0, len(state.Retired))
	for _, epoch := range state.Retired {
		retiredEpochs = append(retiredEpochs, snapshotEpochFromDTO(epoch))
	}
	var openEpoch *ledgerEpoch
	if state.Open != nil {
		openEpoch = snapshotEpochFromDTO(state.Open)
	}

	index := make(map[string]uint64)
	liveCount := 0
	bindLiveEpoch := func(epoch *ledgerEpoch) error {
		for i, nonce := range epoch.nonces {
			if _, exists := index[nonce]; exists {
				return ErrBadSnapshot
			}
			index[nonce] = epoch.stamp.FirstSeq + uint64(i)
			liveCount++
		}
		return nil
	}
	for _, epoch := range sealedEpochs {
		if err := bindLiveEpoch(epoch); err != nil {
			return nil, ErrBadSnapshot
		}
	}
	if openEpoch != nil {
		if err := bindLiveEpoch(openEpoch); err != nil {
			return nil, ErrBadSnapshot
		}
	}

	openCount := 0
	if state.Open != nil {
		openCount = 1
	}
	if state.Stats.Accepted != state.Sequence ||
		state.Stats.Live != liveCount ||
		state.Stats.Capacity != state.Config.MaxLive ||
		state.Stats.Generation != state.Generation ||
		state.Stats.Epochs != len(state.Sealed)+openCount ||
		state.Stats.Generations != len(state.Generations) {
		return nil, ErrBadSnapshot
	}

	ledger := &NonceEpochLedger{
		cfg:         state.Config,
		generation:  state.Generation,
		sequence:    state.Sequence,
		nextEpoch:   state.NextEpoch,
		index:       index,
		stats:       state.Stats,
		generations: make([]*generationBucket, 0, len(state.Generations)),
		sealed:      sealedEpochs,
		retired:     retiredEpochs,
	}
	for _, bucket := range state.Generations {
		ledger.generations = append(ledger.generations, &generationBucket{
			id:          bucket.ID,
			epochIDs:    append([]uint64(nil), bucket.EpochIDs...),
			sealedTotal: bucket.SealedTotal,
		})
	}
	ledger.open = openEpoch
	return ledger, nil
}

// Restore validates a snapshot in full and only then replaces the ledger
// state. A malformed image leaves the current ledger unchanged.
func (l *NonceEpochLedger) Restore(data []byte) error {
	candidate, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.cfg = candidate.cfg
	l.generation = candidate.generation
	l.sequence = candidate.sequence
	l.nextEpoch = candidate.nextEpoch
	l.open = candidate.open
	l.sealed = candidate.sealed
	l.generations = candidate.generations
	l.retired = candidate.retired
	l.index = candidate.index
	l.stats = candidate.stats
	l.stats.Restores++
	return nil
}

// normalizeLedgerConfig clips a configuration into the documented bounds.
func normalizeLedgerConfig(cfg Config) Config {
	if cfg.EpochSpan <= 0 {
		cfg.EpochSpan = DefaultEpochSpan
	}
	if cfg.EpochSpan > MaxEpochSpan {
		cfg.EpochSpan = MaxEpochSpan
	}
	if cfg.RetainEpochs <= 0 {
		cfg.RetainEpochs = DefaultRetain
	}
	if cfg.RetainEpochs < MinRetainEpochs {
		cfg.RetainEpochs = MinRetainEpochs
	}
	if cfg.RetainEpochs > MaxRetainEpochs {
		cfg.RetainEpochs = MaxRetainEpochs
	}
	if cfg.MaxLive <= 0 {
		cfg.MaxLive = DefaultMaxLive
	}
	if cfg.MaxLive > MaxLiveNonces {
		cfg.MaxLive = MaxLiveNonces
	}
	if cfg.MaxLive < cfg.EpochSpan {
		cfg.MaxLive = cfg.EpochSpan
	}
	if cfg.GenerationSpan <= 0 {
		cfg.GenerationSpan = DefaultGenSpan
	}
	if cfg.GenerationSpan > MaxGenerationSpan {
		cfg.GenerationSpan = MaxGenerationSpan
	}
	if cfg.CompactBatch <= 0 {
		cfg.CompactBatch = DefaultCompactBatch
	}
	if cfg.CompactBatch > MaxCompactBatch {
		cfg.CompactBatch = MaxCompactBatch
	}
	return cfg
}

// validateLedgerConfig reports whether a configuration is inside the hard
// bounds.
func validateLedgerConfig(cfg Config) error {
	if cfg.EpochSpan < 1 || cfg.EpochSpan > MaxEpochSpan {
		return ErrBadConfig
	}
	if cfg.RetainEpochs < MinRetainEpochs || cfg.RetainEpochs > MaxRetainEpochs {
		return ErrBadConfig
	}
	if cfg.MaxLive < cfg.EpochSpan || cfg.MaxLive > MaxLiveNonces {
		return ErrBadConfig
	}
	if cfg.GenerationSpan < 1 || cfg.GenerationSpan > MaxGenerationSpan {
		return ErrBadConfig
	}
	if cfg.CompactBatch < 1 || cfg.CompactBatch > MaxCompactBatch {
		return ErrBadConfig
	}
	return nil
}

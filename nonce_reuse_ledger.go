package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// Errors reported while accepting nonces and moving a ledger across epochs.
var (
	ErrInvalidNonce  = errors.New("invalid nonce")
	ErrNonceReused   = errors.New("nonce already accepted")
	ErrNonceUnknown  = errors.New("nonce not recorded")
	ErrEpochUnknown  = errors.New("unknown ledger epoch")
	ErrEpochOpen     = errors.New("epoch still open")
	ErrEpochEmpty    = errors.New("epoch has no accepted nonce")
	ErrLedgerCorrupt = errors.New("ledger state inconsistent")
	ErrBadSnapshot   = errors.New("malformed ledger snapshot")
)

// Hard limits of one nonce reuse ledger.
const (
	DefaultEpochSpan    = 512
	MaxEpochSpan        = 2048
	DefaultRetainEpochs = 16
	MinRetainEpochs     = 2
	MaxRetainEpochs     = 32
	MaxLiveNonces       = 8192
	MinNonceLength      = 8
	MaxNonceLength      = 64
)

// LedgerConfig bounds one nonce reuse ledger. EpochSpan is the number of
// accepted nonces that fills one epoch and seals it automatically.
// RetainEpochs is the number of sealed epochs that stay searchable. A zero or
// negative EpochSpan is replaced by 512 and a span above the hard ceiling of
// 2048 is clipped to 2048. A RetainEpochs below 2 is replaced by 16 and a
// value above the hard ceiling of 32 is clipped to 32. The live ceiling of a
// ledger is the smaller of EpochSpan times RetainEpochs and 8192 nonces.
type LedgerConfig struct {
	EpochSpan    int
	RetainEpochs int
}

// NonceRecord is one accepted nonce. Sequence is the ledger-wide acceptance
// order starting at one; Epoch is the epoch that accepted the nonce.
type NonceRecord struct {
	Nonce    string
	Epoch    uint64
	Sequence uint64
}

// NonceReceipt is returned by AcceptNonce for the one successful acceptance.
// Sealed reports whether the acceptance filled the open epoch and sealed it.
// Retired is the number of nonces that had to be dropped from the oldest
// sealed epoch to stay inside the live ceiling.
type NonceReceipt struct {
	Record  NonceRecord
	Sealed  bool
	Retired int
}

// EpochStamp summarizes one ledger epoch. FirstSeq and LastSeq are the
// acceptance sequences of the first and the last nonce recorded in the epoch
// and are zero for an empty epoch.
type EpochStamp struct {
	Epoch    uint64
	Entries  int
	FirstSeq uint64
	LastSeq  uint64
	Sealed   bool
}

// LedgerStats reports cumulative counters and current gauges of one ledger.
// Accepted, Reused, Invalid, Sealed, Retired and Lookups are monotonic
// counters. Lookups counts the accepted-nonce set lookups performed by
// AcceptNonce attempts that passed nonce validation. Seen, Capacity and
// Generation describe the current state.
type LedgerStats struct {
	Accepted   uint64
	Reused     uint64
	Invalid    uint64
	Sealed     uint64
	Retired    uint64
	Lookups    uint64
	Seen       int
	Capacity   int
	Generation uint64
}

// NonceReuseLedger owns the accepted-nonce set of one authentication gateway.
// Accepted nonces are grouped into epochs of EpochSpan acceptances. The open
// epoch collects new nonces in acceptance order; sealed epochs remain
// searchable while they are inside the retention window. When the live ceiling
// is reached the oldest sealed epoch is retired as a whole and its nonces stop
// being searchable. Every acceptance attempt that passes validation performs
// exactly one lookup in the accepted-nonce set.
type NonceReuseLedger struct {
	mu         sync.Mutex
	cfg        LedgerConfig
	generation uint64
	sequence   uint64
	open       []NonceRecord
	sealed     []ledgerEpoch
	index      map[string]NonceRecord
	stats      LedgerStats
}

// ledgerEpoch is one sealed epoch together with the nonces it accepted, kept
// so that retiring the epoch can drop exactly those nonces from the set.
// sealed is ordered oldest epoch first.
type ledgerEpoch struct {
	stamp  EpochStamp
	nonces []string
}

// snapshotMagic and snapshotVersion identify the self-contained frozen format
// produced by Snapshot and accepted by Restore.
const (
	snapshotMagic   = "gsb-batch68-nonce-reuse-ledger"
	snapshotVersion = 1
)

// snapshotPayload is the on-disk/on-wire frozen ledger. It carries the
// effective bounds, the continuity counters and every live record so that a
// restored instance answers exactly like the source.
type snapshotPayload struct {
	Magic      string          `json:"magic"`
	Version    int             `json:"version"`
	Config     LedgerConfig    `json:"config"`
	Generation uint64          `json:"generation"`
	Sequence   uint64          `json:"sequence"`
	Open       []NonceRecord   `json:"open"`
	Sealed     []snapshotEpoch `json:"sealed"`
	Stats      LedgerStats     `json:"stats"`
}

// snapshotEpoch freezes one sealed epoch with its full records.
type snapshotEpoch struct {
	Stamp   EpochStamp    `json:"stamp"`
	Records []NonceRecord `json:"records"`
}

// NewNonceReuseLedger builds an empty ledger. A zero or out-of-range config is
// clipped to the documented bounds.
func NewNonceReuseLedger(cfg LedgerConfig) *NonceReuseLedger {
	if cfg.EpochSpan <= 0 {
		cfg.EpochSpan = DefaultEpochSpan
	}
	if cfg.EpochSpan > MaxEpochSpan {
		cfg.EpochSpan = MaxEpochSpan
	}
	if cfg.RetainEpochs < MinRetainEpochs {
		cfg.RetainEpochs = DefaultRetainEpochs
	}
	if cfg.RetainEpochs > MaxRetainEpochs {
		cfg.RetainEpochs = MaxRetainEpochs
	}
	return &NonceReuseLedger{
		cfg:   cfg,
		index: make(map[string]NonceRecord),
	}
}

// Config returns the effective bounds of the ledger.
func (l *NonceReuseLedger) Config() LedgerConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// capacityLocked returns the live ceiling without taking the mutex. The
// caller must hold l.mu.
func (l *NonceReuseLedger) capacityLocked() int {
	capacity := l.cfg.EpochSpan * l.cfg.RetainEpochs
	if capacity > MaxLiveNonces {
		capacity = MaxLiveNonces
	}
	return capacity
}

// Capacity returns the live ceiling of the ledger: the smaller of EpochSpan
// times RetainEpochs and 8192 nonces.
func (l *NonceReuseLedger) Capacity() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.capacityLocked()
}

// Generation returns the epoch that currently accepts new nonces. A fresh
// ledger starts at generation zero.
func (l *NonceReuseLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.generation
}

// SeenCount returns the number of nonces that are currently searchable.
func (l *NonceReuseLedger) SeenCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.index)
}

// validNonce reports whether nonce is 8 to 64 bytes of lowercase hexadecimal
// digits.
func validNonce(nonce string) bool {
	if len(nonce) < MinNonceLength || len(nonce) > MaxNonceLength {
		return false
	}
	for i := 0; i < len(nonce); i++ {
		c := nonce[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// openStampLocked builds the stamp of the current open epoch. An empty open
// epoch reports zero FirstSeq and LastSeq. The caller must hold l.mu.
func (l *NonceReuseLedger) openStampLocked() EpochStamp {
	stamp := EpochStamp{Epoch: l.generation, Entries: len(l.open), Sealed: false}
	if len(l.open) > 0 {
		stamp.FirstSeq = l.open[0].Sequence
		stamp.LastSeq = l.open[len(l.open)-1].Sequence
	}
	return stamp
}

// retireSealedAtLocked removes the sealed epoch at position index, deletes
// exactly its nonces from the seen set and returns how many nonces dropped.
// The caller must hold l.mu.
func (l *NonceReuseLedger) retireSealedAtLocked(index int) int {
	epoch := l.sealed[index]
	for _, nonce := range epoch.nonces {
		delete(l.index, nonce)
	}
	dropped := len(epoch.nonces)
	l.stats.Retired += uint64(dropped)
	copy(l.sealed[index:], l.sealed[index+1:])
	last := len(l.sealed) - 1
	l.sealed[last] = ledgerEpoch{}
	l.sealed = l.sealed[:last]
	return dropped
}

// sealOpenLocked moves the open epoch into the sealed list, advances the
// generation and enforces the retention window by retiring the oldest sealed
// epochs. It returns the stamp of the epoch that was sealed. The caller must
// hold l.mu and the open epoch must contain at least one record.
func (l *NonceReuseLedger) sealOpenLocked() EpochStamp {
	epochID := l.generation
	records := l.open
	stamp := EpochStamp{
		Epoch:   epochID,
		Entries: len(records),
		Sealed:  true,
	}
	if len(records) > 0 {
		stamp.FirstSeq = records[0].Sequence
		stamp.LastSeq = records[len(records)-1].Sequence
	}

	nonces := make([]string, len(records))
	for i, record := range records {
		nonces[i] = record.Nonce
	}
	l.sealed = append(l.sealed, ledgerEpoch{stamp: stamp, nonces: nonces})
	l.open = nil
	l.generation++
	l.stats.Sealed++

	for len(l.sealed) > l.cfg.RetainEpochs {
		l.retireSealedAtLocked(0)
	}
	return stamp
}

// AcceptNonce validates and records one nonce. A valid nonce is 8 to 64 bytes
// long and consists only of lowercase hexadecimal digits; anything else is
// rejected with ErrInvalidNonce before any lookup. A valid nonce that is
// already recorded is rejected with ErrNonceReused. Otherwise the nonce is
// appended to the open epoch with the next acceptance sequence, the first
// accepted nonce having sequence one. Filling an epoch of EpochSpan entries
// seals it and advances the generation. Whenever recording the nonce would
// exceed the live ceiling, sealed epochs are retired oldest first; Retired
// reports how many nonces that dropped.
func (l *NonceReuseLedger) AcceptNonce(nonce string) (NonceReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validNonce(nonce) {
		l.stats.Invalid++
		return NonceReceipt{}, ErrInvalidNonce
	}

	// The single seen-set query for this decision: one map lookup decides
	// whether the nonce was accepted before (including after a restart that
	// restored the frozen state).
	l.stats.Lookups++
	if _, known := l.index[nonce]; known {
		l.stats.Reused++
		return NonceReceipt{}, ErrNonceReused
	}

	// Make room for the new record inside the live ceiling by retiring whole
	// oldest sealed epochs until the insertion stays within capacity.
	retired := 0
	capacity := l.capacityLocked()
	for len(l.index)+1 > capacity && len(l.sealed) > 0 {
		retired += l.retireSealedAtLocked(0)
	}

	l.sequence++
	record := NonceRecord{Nonce: nonce, Epoch: l.generation, Sequence: l.sequence}
	l.open = append(l.open, record)
	l.index[nonce] = record
	l.stats.Accepted++

	receipt := NonceReceipt{Record: record, Retired: retired}
	if len(l.open) >= l.cfg.EpochSpan {
		l.sealOpenLocked()
		receipt.Sealed = true
	}
	return receipt, nil
}

// ResolveNonce returns the record of one searchable nonce. An unknown or
// already retired nonce is rejected with ErrNonceUnknown. One call performs
// exactly one lookup in the accepted-nonce set.
func (l *NonceReuseLedger) ResolveNonce(nonce string) (NonceRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	record, ok := l.index[nonce]
	if !ok {
		return NonceRecord{}, ErrNonceUnknown
	}
	return record, nil
}

// EpochReport returns the stamp of one open or sealed epoch. An epoch that was
// never opened or was already retired is rejected with ErrEpochUnknown.
func (l *NonceReuseLedger) EpochReport(epoch uint64) (EpochStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if epoch == l.generation {
		return l.openStampLocked(), nil
	}
	if epoch > l.generation {
		return EpochStamp{}, ErrEpochUnknown
	}
	for _, epochState := range l.sealed {
		if epochState.stamp.Epoch == epoch {
			return epochState.stamp, nil
		}
	}
	return EpochStamp{}, ErrEpochUnknown
}

// RecentEpochs lists epoch stamps newest first. The open epoch comes first
// with Sealed false, followed by sealed epochs from newest to oldest. Retired
// epochs are not listed.
func (l *NonceReuseLedger) RecentEpochs() []EpochStamp {
	l.mu.Lock()
	defer l.mu.Unlock()
	epochs := make([]EpochStamp, 0, len(l.sealed)+1)
	epochs = append(epochs, l.openStampLocked())
	for i := len(l.sealed) - 1; i >= 0; i-- {
		epochs = append(epochs, l.sealed[i].stamp)
	}
	return epochs
}

// SealEpoch seals the open epoch before it is full and advances the
// generation. Sealing an epoch without any accepted nonce is rejected with
// ErrEpochEmpty and leaves the ledger unchanged.
func (l *NonceReuseLedger) SealEpoch() (EpochStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.open) == 0 {
		return EpochStamp{}, ErrEpochEmpty
	}
	return l.sealOpenLocked(), nil
}

// RetireEpoch retires one sealed epoch and drops its nonces from the
// accepted-nonce set. The open epoch is rejected with ErrEpochOpen, an unknown
// or already retired epoch with ErrEpochUnknown. The return value is the
// number of nonces that stopped being searchable.
func (l *NonceReuseLedger) RetireEpoch(epoch uint64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if epoch == l.generation {
		return 0, ErrEpochOpen
	}
	for i, epochState := range l.sealed {
		if epochState.stamp.Epoch == epoch {
			return l.retireSealedAtLocked(i), nil
		}
	}
	return 0, ErrEpochUnknown
}

// VerifyLedger checks that the accepted-nonce set, the open epoch, the sealed
// epochs, the acceptance sequence and the generation agree with each other.
// Any disagreement is reported as ErrLedgerCorrupt.
func (l *NonceReuseLedger) VerifyLedger() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.verifyLocked()
}

// verifyLocked performs the full internal consistency check. The caller must
// hold l.mu.
func (l *NonceReuseLedger) verifyLocked() error {
	if l.cfg.EpochSpan < 1 || l.cfg.EpochSpan > MaxEpochSpan ||
		l.cfg.RetainEpochs < MinRetainEpochs || l.cfg.RetainEpochs > MaxRetainEpochs {
		return fmt.Errorf("%w: effective config out of bounds", ErrLedgerCorrupt)
	}
	if l.generation != l.stats.Sealed {
		return fmt.Errorf("%w: generation %d does not match sealed counter %d", ErrLedgerCorrupt, l.generation, l.stats.Sealed)
	}
	if l.sequence != l.stats.Accepted {
		return fmt.Errorf("%w: sequence %d does not match accepted counter %d", ErrLedgerCorrupt, l.sequence, l.stats.Accepted)
	}
	if l.stats.Lookups != l.stats.Accepted+l.stats.Reused {
		return fmt.Errorf("%w: lookup counter inconsistent", ErrLedgerCorrupt)
	}
	capacity := l.capacityLocked()
	if len(l.index) > capacity {
		return fmt.Errorf("%w: live set %d exceeds capacity %d", ErrLedgerCorrupt, len(l.index), capacity)
	}
	if len(l.sealed) > l.cfg.RetainEpochs {
		return fmt.Errorf("%w: %d sealed epochs exceed retention window %d", ErrLedgerCorrupt, len(l.sealed), l.cfg.RetainEpochs)
	}

	expected := make(map[string]NonceRecord, len(l.index))
	addExpected := func(record NonceRecord) error {
		if !validNonce(record.Nonce) {
			return fmt.Errorf("%w: nonce %q fails validation", ErrLedgerCorrupt, record.Nonce)
		}
		if _, duplicate := expected[record.Nonce]; duplicate {
			return fmt.Errorf("%w: nonce %q recorded in two epochs", ErrLedgerCorrupt, record.Nonce)
		}
		expected[record.Nonce] = record
		return nil
	}

	if len(l.open) > l.cfg.EpochSpan {
		return fmt.Errorf("%w: open epoch holds %d entries beyond span %d", ErrLedgerCorrupt, len(l.open), l.cfg.EpochSpan)
	}
	for i, record := range l.open {
		if record.Epoch != l.generation {
			return fmt.Errorf("%w: open record %q belongs to epoch %d, want %d", ErrLedgerCorrupt, record.Nonce, record.Epoch, l.generation)
		}
		if i > 0 && record.Sequence != l.open[i-1].Sequence+1 {
			return fmt.Errorf("%w: open sequences are not contiguous", ErrLedgerCorrupt)
		}
		if err := addExpected(record); err != nil {
			return err
		}
	}

	for i, epochState := range l.sealed {
		stamp := epochState.stamp
		if !stamp.Sealed {
			return fmt.Errorf("%w: epoch %d is marked open in sealed list", ErrLedgerCorrupt, stamp.Epoch)
		}
		if stamp.Epoch >= l.generation {
			return fmt.Errorf("%w: sealed epoch %d is not older than generation %d", ErrLedgerCorrupt, stamp.Epoch, l.generation)
		}
		if i > 0 && stamp.Epoch <= l.sealed[i-1].stamp.Epoch {
			return fmt.Errorf("%w: sealed epochs are not strictly ordered", ErrLedgerCorrupt)
		}
		if stamp.Entries != len(epochState.nonces) {
			return fmt.Errorf("%w: epoch %d stamp entries %d != nonces %d", ErrLedgerCorrupt, stamp.Epoch, stamp.Entries, len(epochState.nonces))
		}
		if stamp.Entries == 0 || stamp.FirstSeq == 0 || stamp.LastSeq < stamp.FirstSeq {
			return fmt.Errorf("%w: epoch %d has invalid sequence range", ErrLedgerCorrupt, stamp.Epoch)
		}
		if uint64(stamp.Entries) != stamp.LastSeq-stamp.FirstSeq+1 {
			return fmt.Errorf("%w: epoch %d sequence range does not cover entries", ErrLedgerCorrupt, stamp.Epoch)
		}
		for j, nonce := range epochState.nonces {
			record := NonceRecord{Nonce: nonce, Epoch: stamp.Epoch, Sequence: stamp.FirstSeq + uint64(j)}
			if err := addExpected(record); err != nil {
				return err
			}
			indexed, ok := l.index[nonce]
			if !ok {
				return fmt.Errorf("%w: epoch %d nonce %q missing from seen set", ErrLedgerCorrupt, stamp.Epoch, nonce)
			}
			if indexed != record {
				return fmt.Errorf("%w: epoch %d nonce %q indexed as %+v, want %+v", ErrLedgerCorrupt, stamp.Epoch, nonce, indexed, record)
			}
		}
	}

	if len(expected) != len(l.index) {
		return fmt.Errorf("%w: seen set size %d does not match stored records %d", ErrLedgerCorrupt, len(l.index), len(expected))
	}
	for nonce, record := range expected {
		if indexed, ok := l.index[nonce]; !ok || indexed != record {
			return fmt.Errorf("%w: seen set disagrees for nonce %q", ErrLedgerCorrupt, nonce)
		}
	}
	return nil
}

// Stats reports the counters and current gauges of the ledger.
func (l *NonceReuseLedger) Stats() LedgerStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.Seen = len(l.index)
	stats.Capacity = l.capacityLocked()
	stats.Generation = l.generation
	return stats
}

// Snapshot exports the ledger as one self-contained payload: the effective
// bounds, the generation, the acceptance sequence, the open epoch, every
// sealed epoch with its nonces, and all counters. A fresh ledger restored from
// the payload answers every acceptance, resolution, epoch report and count
// exactly like the source ledger.
func (l *NonceReuseLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	payload := snapshotPayload{
		Magic:      snapshotMagic,
		Version:    snapshotVersion,
		Config:     l.cfg,
		Generation: l.generation,
		Sequence:   l.sequence,
		Open:       make([]NonceRecord, 0, len(l.open)),
		Sealed:     make([]snapshotEpoch, 0, len(l.sealed)),
		Stats:      l.stats,
	}
	payload.Stats.Seen = len(l.index)
	payload.Stats.Capacity = l.capacityLocked()
	payload.Stats.Generation = l.generation

	for _, record := range l.open {
		payload.Open = append(payload.Open, record)
	}
	for _, epochState := range l.sealed {
		epochPayload := snapshotEpoch{Stamp: epochState.stamp, Records: make([]NonceRecord, 0, len(epochState.nonces))}
		for _, nonce := range epochState.nonces {
			record, ok := l.index[nonce]
			if !ok {
				return nil, fmt.Errorf("%w: sealed epoch %d nonce %q is missing from the seen set", ErrLedgerCorrupt, epochState.stamp.Epoch, nonce)
			}
			epochPayload.Records = append(epochPayload.Records, record)
		}
		payload.Sealed = append(payload.Sealed, epochPayload)
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode ledger snapshot: %w", err)
	}
	return data, nil
}

// Restore validates a snapshot in full and only then replaces the ledger
// state. A payload that is nil, truncated, corrupted or inconsistent is
// rejected with ErrBadSnapshot and leaves the ledger atomically unchanged.
func (l *NonceReuseLedger) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.cfg = restored.cfg
	l.generation = restored.generation
	l.sequence = restored.sequence
	l.open = restored.open
	l.sealed = restored.sealed
	l.index = restored.index
	l.stats = restored.stats
	l.mu.Unlock()
	return nil
}

// decodeSnapshot parses and fully validates a frozen payload and builds the
// replacement ledger state. It never touches the receiver.
func decodeSnapshot(data []byte) (*NonceReuseLedger, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty payload", ErrBadSnapshot)
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("%w: malformed JSON: %v", ErrBadSnapshot, err)
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return nil, fmt.Errorf("%w: unrecognized snapshot header", ErrBadSnapshot)
	}

	cfg := payload.Config
	if cfg.EpochSpan < 1 || cfg.EpochSpan > MaxEpochSpan ||
		cfg.RetainEpochs < MinRetainEpochs || cfg.RetainEpochs > MaxRetainEpochs {
		return nil, fmt.Errorf("%w: config is outside the effective bounds", ErrBadSnapshot)
	}
	capacity := cfg.EpochSpan * cfg.RetainEpochs
	if capacity > MaxLiveNonces {
		capacity = MaxLiveNonces
	}

	if payload.Generation != payload.Stats.Generation {
		return nil, fmt.Errorf("%w: generation gauge disagrees with header", ErrBadSnapshot)
	}
	if payload.Stats.Capacity != capacity {
		return nil, fmt.Errorf("%w: capacity gauge disagrees with config", ErrBadSnapshot)
	}
	if payload.Generation != payload.Stats.Sealed {
		return nil, fmt.Errorf("%w: generation and sealed counter disagree", ErrBadSnapshot)
	}
	if payload.Sequence != payload.Stats.Accepted {
		return nil, fmt.Errorf("%w: sequence and accepted counter disagree", ErrBadSnapshot)
	}
	if payload.Stats.Lookups != payload.Stats.Accepted+payload.Stats.Reused {
		return nil, fmt.Errorf("%w: lookup counter is inconsistent", ErrBadSnapshot)
	}
	if len(payload.Sealed) > cfg.RetainEpochs {
		return nil, fmt.Errorf("%w: sealed epoch count exceeds retention window", ErrBadSnapshot)
	}

	index := make(map[string]NonceRecord)
	totalRecords := 0
	addRecord := func(record NonceRecord, epochID uint64) error {
		if !validNonce(record.Nonce) {
			return fmt.Errorf("%w: nonce %q is invalid", ErrBadSnapshot, record.Nonce)
		}
		if record.Epoch != epochID {
			return fmt.Errorf("%w: record %q belongs to epoch %d, expected %d", ErrBadSnapshot, record.Nonce, record.Epoch, epochID)
		}
		if _, duplicate := index[record.Nonce]; duplicate {
			return fmt.Errorf("%w: nonce %q appears more than once", ErrBadSnapshot, record.Nonce)
		}
		index[record.Nonce] = record
		totalRecords++
		return nil
	}

	for i, record := range payload.Open {
		if err := addRecord(record, payload.Generation); err != nil {
			return nil, err
		}
		if i > 0 && record.Sequence != payload.Open[i-1].Sequence+1 {
			return nil, fmt.Errorf("%w: open epoch sequences are not contiguous", ErrBadSnapshot)
		}
	}
	if len(payload.Open) > 0 && payload.Open[len(payload.Open)-1].Sequence != payload.Sequence {
		return nil, fmt.Errorf("%w: open epoch does not end at the acceptance sequence", ErrBadSnapshot)
	}

	sealed := make([]ledgerEpoch, 0, len(payload.Sealed))
	for i, epochPayload := range payload.Sealed {
		stamp := epochPayload.Stamp
		records := epochPayload.Records
		if !stamp.Sealed {
			return nil, fmt.Errorf("%w: sealed epoch %d is not marked sealed", ErrBadSnapshot, stamp.Epoch)
		}
		if stamp.Epoch >= payload.Generation {
			return nil, fmt.Errorf("%w: sealed epoch %d is not older than generation %d", ErrBadSnapshot, stamp.Epoch, payload.Generation)
		}
		if i > 0 && stamp.Epoch <= payload.Sealed[i-1].Stamp.Epoch {
			return nil, fmt.Errorf("%w: sealed epochs are not strictly ordered", ErrBadSnapshot)
		}
		if stamp.Entries != len(records) {
			return nil, fmt.Errorf("%w: epoch %d stamp entries %d != records %d", ErrBadSnapshot, stamp.Epoch, stamp.Entries, len(records))
		}
		if stamp.Entries == 0 || stamp.FirstSeq == 0 || stamp.LastSeq < stamp.FirstSeq {
			return nil, fmt.Errorf("%w: epoch %d has an invalid sequence range", ErrBadSnapshot, stamp.Epoch)
		}
		if uint64(stamp.Entries) != stamp.LastSeq-stamp.FirstSeq+1 {
			return nil, fmt.Errorf("%w: epoch %d sequence range does not cover its entries", ErrBadSnapshot, stamp.Epoch)
		}

		nonces := make([]string, len(records))
		for j, record := range records {
			wantSequence := stamp.FirstSeq + uint64(j)
			if record.Sequence != wantSequence {
				return nil, fmt.Errorf("%w: epoch %d nonce %q has sequence %d, expected %d", ErrBadSnapshot, stamp.Epoch, record.Nonce, record.Sequence, wantSequence)
			}
			if err := addRecord(record, stamp.Epoch); err != nil {
				return nil, err
			}
			nonces[j] = record.Nonce
		}
		if records[0].Sequence != stamp.FirstSeq || records[len(records)-1].Sequence != stamp.LastSeq {
			return nil, fmt.Errorf("%w: epoch %d stamp bounds do not match records", ErrBadSnapshot, stamp.Epoch)
		}
		sealed = append(sealed, ledgerEpoch{stamp: stamp, nonces: nonces})
	}

	if totalRecords > capacity {
		return nil, fmt.Errorf("%w: snapshot holds %d live nonces beyond capacity %d", ErrBadSnapshot, totalRecords, capacity)
	}
	if payload.Stats.Seen != totalRecords {
		return nil, fmt.Errorf("%w: seen gauge %d disagrees with %d records", ErrBadSnapshot, payload.Stats.Seen, totalRecords)
	}

	restored := &NonceReuseLedger{
		cfg:        cfg,
		generation: payload.Generation,
		sequence:   payload.Sequence,
		open:       payload.Open,
		sealed:     sealed,
		index:      index,
		stats:      payload.Stats,
	}
	restored.stats.Seen = totalRecords
	restored.stats.Capacity = capacity
	restored.stats.Generation = payload.Generation
	return restored, nil
}

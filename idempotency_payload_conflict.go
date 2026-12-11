package task

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"hash/fnv"
	"sort"
	"sync"
)

// Errors reported by the idempotency table.
var (
	ErrConfig             = errors.New("invalid idempotency config")
	ErrArgument           = errors.New("invalid idempotency argument")
	ErrKeyLimit           = errors.New("idempotency key table full")
	ErrReservationLimit   = errors.New("admission reservation table full")
	ErrUnknownKey         = errors.New("unknown idempotency key")
	ErrAlreadyCompleted   = errors.New("idempotency key already completed")
	ErrPayloadConflict    = errors.New("same key admitted with a different payload")
	ErrInProgress         = errors.New("idempotency key already holds a live admission")
	ErrReservationExpired = errors.New("admission reservation already expired")
	ErrNoReservation      = errors.New("unknown admission reservation")
	ErrStaleGeneration    = errors.New("stale generation")
	ErrSnapshot           = errors.New("malformed idempotency snapshot")
	ErrInvariant          = errors.New("idempotency table invariant violated")
)

// Key states kept by the idempotency table.
const (
	StateReserved  = "reserved"
	StateCompleted = "completed"
)

// Config bounds one idempotency table.
type Config struct {
	MaxKeys         int // idempotency keys the table may hold
	MaxReservations int // admissions that may stay open
	ReservationTTL  int // rounds an admission stays usable
	MaxBody         int // bytes one payload or result may carry
	MaxSweep        int // expired admissions one sweep may release
	MaxScan         int // entries one operation may inspect
}

// KeyView reports one idempotency key.
type KeyView struct {
	Key         string
	Fingerprint uint64
	State       string
	Result      int
}

// Admission is one open two-phase admission.
type Admission struct {
	ID          uint64
	Key         string
	Fingerprint uint64
	ExpiresAt   int
	Generation  uint64
}

// CommitReceipt is the outcome of one accepted admission commit.
type CommitReceipt struct {
	Reservation uint64
	Key         string
	Fingerprint uint64
	Result      int
	Scanned     int
	Generation  uint64
}

// ApplyReceipt is the outcome of one accepted single-call admission. Replayed
// reports that the key was already completed with the same payload and the
// stored result was handed back instead of being recomputed.
type ApplyReceipt struct {
	Key         string
	Fingerprint uint64
	Result      []byte
	Replayed    bool
	Generation  uint64
}

// ResultView reports one stored result together with its bytes.
type ResultView struct {
	Key         string
	Body        []byte
	Fingerprint uint64
	State       string
}

// ConflictView reports one rejected admission that reused a key with a
// different payload.
type ConflictView struct {
	Key         string
	Fingerprint uint64
	Accepted    uint64
	Revision    uint64
}

// RoundReport is the outcome of one accepted clock advance.
type RoundReport struct {
	Now        int
	Advanced   int
	Generation uint64
}

// SweepReport is the outcome of one accepted sweep pass.
type SweepReport struct {
	Released  int
	Remaining int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the table.
type Summary struct {
	Keys         int
	Reserved     int
	Completed    int
	Conflicts    int
	Fingerprints int
	Pending      int
	Generation   uint64
}

// Stats counts the activity of one table.
type Stats struct {
	Admitted   int64
	Completed  int64
	Replayed   int64
	Conflicted int64
	Aborted    int64
	Swept      int64
	Rejected   int64
	Restores   int64
	Keys       int
	Reserved   int
	Done       int
	Now        int
	Generation uint64
}

// keyRow is one idempotency key and the payload it accepted. The key itself is
// the map key, which keeps the per-key footprint small when the table grows.
type keyRow struct {
	fingerprint uint64
	result      []byte
	reservation uint64
	completed   bool
}

func (k *keyRow) state() string {
	if k.completed {
		return StateCompleted
	}
	return StateReserved
}

// reservationRow is one open admission and the payload it reserved.
type reservationRow struct {
	id          uint64
	key         string
	fingerprint uint64
	expiresAt   int
	generation  uint64
}

// IdempotencyPayloadConflict arbitrates the idempotency key table and the
// fingerprint index. The key table keeps one accepted payload fingerprint, one
// stored result and one open admission per key; the fingerprint index keeps, per
// fingerprint, the keys that completed with it, together with the rejected
// conflict records, the sweep budget and the pending expirations. Both sides
// share one key budget, one reservation budget, one body budget, one generation
// and one set of counters.
type IdempotencyPayloadConflict struct {
	cfg Config

	mu           sync.Mutex
	generation   uint64
	now          int
	nextReserve  uint64
	completed    int
	keys         map[string]*keyRow
	reservations map[uint64]*reservationRow
	expired      map[uint64]struct{}
	indexSingle  map[uint64]string
	indexMulti   map[uint64][]string
	conflicts    []ConflictView
	stats        Stats
	lastAdmit    Admission
	lastCommit   CommitReceipt
	lastSweep    SweepReport
}

// NewIdempotencyPayloadConflict builds an empty table with the given bounds. The
// table starts at round 1 with generation 0.
func NewIdempotencyPayloadConflict(cfg Config) *IdempotencyPayloadConflict {
	return &IdempotencyPayloadConflict{
		cfg:          cfg,
		now:          1,
		keys:         make(map[string]*keyRow),
		reservations: make(map[uint64]*reservationRow),
		expired:      make(map[uint64]struct{}),
		indexSingle:  make(map[uint64]string),
		indexMulti:   make(map[uint64][]string),
	}
}

// Fingerprint returns the payload fingerprint the table matches on.
func Fingerprint(payload []byte) uint64 {
	const offset = 14695981039346656037
	const prime = 1099511628211
	hash := uint64(offset)
	for _, b := range payload {
		hash ^= uint64(b)
		hash *= prime
	}
	return hash
}

// Config returns the bounds the table was built with.
func (t *IdempotencyPayloadConflict) Config() Config {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive; tightening a bound below current usage keeps the stored keys.
func (t *IdempotencyPayloadConflict) Configure(cfg Config) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !validConfig(cfg) {
		t.stats.Rejected++
		return ErrConfig
	}
	t.cfg = cfg
	return nil
}

func validConfig(cfg Config) bool {
	return cfg.MaxKeys > 0 &&
		cfg.MaxReservations > 0 &&
		cfg.ReservationTTL > 0 &&
		cfg.MaxBody > 0 &&
		cfg.MaxSweep > 0 &&
		cfg.MaxScan > 0
}

// Generation reports the current revision.
func (t *IdempotencyPayloadConflict) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

// Now reports the current round.
func (t *IdempotencyPayloadConflict) Now() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.now
}

// Advance moves the logical clock forward by the given number of rounds.
func (t *IdempotencyPayloadConflict) Advance(rounds int) (RoundReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if rounds <= 0 {
		t.stats.Rejected++
		return RoundReport{}, ErrArgument
	}
	if rounds > int(^uint(0)>>1)-t.now {
		t.stats.Rejected++
		return RoundReport{}, ErrArgument
	}
	t.now += rounds
	for id, row := range t.reservations {
		if row.expiresAt <= t.now {
			t.expired[id] = struct{}{}
		}
	}
	t.generation++
	t.syncStatsLocked()
	return RoundReport{Now: t.now, Advanced: rounds, Generation: t.generation}, nil
}

// Begin opens one two-phase admission for a key and payload. The generation must
// match the current revision; opening an admission does not advance the
// revision.
func (t *IdempotencyPayloadConflict) Begin(key string, payload []byte, generation uint64) (Admission, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if key == "" || len(payload) == 0 || len(payload) > t.cfg.MaxBody {
		t.stats.Rejected++
		return Admission{}, ErrArgument
	}
	if generation != t.generation {
		t.stats.Rejected++
		return Admission{}, ErrStaleGeneration
	}
	fingerprint := Fingerprint(payload)
	row, exists := t.keys[key]
	if exists {
		switch row.state() {
		case StateCompleted:
			if row.fingerprint == fingerprint {
				t.stats.Rejected++
				return Admission{}, ErrAlreadyCompleted
			}
			t.noteConflictLocked(key, fingerprint, row.fingerprint)
			return Admission{}, ErrPayloadConflict
		case StateReserved:
			reservation := t.reservations[row.reservation]
			if reservation == nil {
				t.stats.Rejected++
				return Admission{}, ErrInvariant
			}
			if t.now < reservation.expiresAt {
				t.stats.Rejected++
				return Admission{}, ErrInProgress
			}
			// An expired admission must not keep blocking the same key while
			// its release waits for the sweep budget.
			t.releaseReservationLocked(reservation)
		default:
			t.stats.Rejected++
			return Admission{}, ErrInvariant
		}
	}
	if len(t.keys) >= t.cfg.MaxKeys {
		t.stats.Rejected++
		return Admission{}, ErrKeyLimit
	}
	if len(t.reservations) >= t.cfg.MaxReservations {
		t.stats.Rejected++
		return Admission{}, ErrReservationLimit
	}
	id := t.nextReserve + 1
	t.nextReserve = id
	expiresAt := t.now + t.cfg.ReservationTTL
	t.keys[key] = &keyRow{fingerprint: fingerprint, reservation: id}
	t.reservations[id] = &reservationRow{
		id:          id,
		key:         key,
		fingerprint: fingerprint,
		expiresAt:   expiresAt,
		generation:  t.generation,
	}
	t.stats.Admitted++
	admission := Admission{
		ID:          id,
		Key:         key,
		Fingerprint: fingerprint,
		ExpiresAt:   expiresAt,
		Generation:  t.generation,
	}
	t.lastAdmit = admission
	t.syncStatsLocked()
	return admission, nil
}

// Commit stores the result of one admission. The admission must still be open,
// must not have passed its expiry round and the generation must match.
func (t *IdempotencyPayloadConflict) Commit(id uint64, result []byte, generation uint64) (CommitReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(result) == 0 || len(result) > t.cfg.MaxBody {
		t.stats.Rejected++
		return CommitReceipt{}, ErrArgument
	}
	reservation := t.reservations[id]
	if reservation == nil {
		t.stats.Rejected++
		return CommitReceipt{}, ErrNoReservation
	}
	row := t.keys[reservation.key]
	if row == nil || row.completed || row.reservation != id || row.fingerprint != reservation.fingerprint {
		t.stats.Rejected++
		return CommitReceipt{}, ErrInvariant
	}
	if t.now >= reservation.expiresAt {
		t.stats.Rejected++
		return CommitReceipt{}, ErrReservationExpired
	}
	if generation != t.generation {
		t.stats.Rejected++
		return CommitReceipt{}, ErrStaleGeneration
	}

	delete(t.reservations, id)
	delete(t.expired, id)
	row.completed = true
	row.result = cloneBytes(result)
	row.reservation = 0
	t.completed++
	t.indexAddLocked(row.fingerprint, reservation.key)
	t.stats.Completed++
	receipt := CommitReceipt{
		Reservation: id,
		Key:         reservation.key,
		Fingerprint: row.fingerprint,
		Result:      len(row.result),
		Scanned:     1,
		Generation:  t.generation,
	}
	t.lastCommit = receipt
	t.syncStatsLocked()
	return receipt, nil
}

// Abort drops one open admission without storing anything.
func (t *IdempotencyPayloadConflict) Abort(id uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	reservation := t.reservations[id]
	if reservation == nil {
		t.stats.Rejected++
		return ErrNoReservation
	}
	row := t.keys[reservation.key]
	if row == nil || row.completed || row.reservation != id {
		t.stats.Rejected++
		return ErrInvariant
	}
	t.releaseReservationLocked(reservation)
	t.stats.Aborted++
	t.syncStatsLocked()
	return nil
}

// Apply admits one key and payload and stores the result in a single call. A key
// that already completed with the same payload hands back the stored result
// instead of recomputing it.
func (t *IdempotencyPayloadConflict) Apply(key string, payload, result []byte, generation uint64) (ApplyReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if key == "" || len(payload) == 0 || len(payload) > t.cfg.MaxBody {
		t.stats.Rejected++
		return ApplyReceipt{}, ErrArgument
	}
	if generation != t.generation {
		t.stats.Rejected++
		return ApplyReceipt{}, ErrStaleGeneration
	}
	fingerprint := Fingerprint(payload)
	row, exists := t.keys[key]
	if exists {
		switch row.state() {
		case StateCompleted:
			if row.fingerprint != fingerprint {
				t.noteConflictLocked(key, fingerprint, row.fingerprint)
				return ApplyReceipt{}, ErrPayloadConflict
			}
			// Replay is exactly a stored-result lookup: the supplied result is
			// deliberately ignored and never recomputed.
			t.stats.Replayed++
			t.syncStatsLocked()
			return ApplyReceipt{
				Key:         key,
				Fingerprint: row.fingerprint,
				Result:      cloneBytes(row.result),
				Replayed:    true,
				Generation:  t.generation,
			}, nil
		case StateReserved:
			reservation := t.reservations[row.reservation]
			if reservation == nil {
				t.stats.Rejected++
				return ApplyReceipt{}, ErrInvariant
			}
			if t.now < reservation.expiresAt {
				t.stats.Rejected++
				return ApplyReceipt{}, ErrInProgress
			}
			t.releaseReservationLocked(reservation)
		default:
			t.stats.Rejected++
			return ApplyReceipt{}, ErrInvariant
		}
	}
	if len(result) == 0 || len(result) > t.cfg.MaxBody {
		t.stats.Rejected++
		return ApplyReceipt{}, ErrArgument
	}
	if len(t.keys) >= t.cfg.MaxKeys {
		t.stats.Rejected++
		return ApplyReceipt{}, ErrKeyLimit
	}
	body := cloneBytes(result)
	t.keys[key] = &keyRow{
		fingerprint: fingerprint,
		result:      body,
		completed:   true,
	}
	t.completed++
	t.indexAddLocked(fingerprint, key)
	t.generation++
	t.stats.Admitted++
	t.stats.Completed++
	t.syncStatsLocked()
	return ApplyReceipt{
		Key:         key,
		Fingerprint: fingerprint,
		Result:      cloneBytes(body),
		Generation:  t.generation,
	}, nil
}

func (t *IdempotencyPayloadConflict) noteConflictLocked(key string, rejected, accepted uint64) {
	t.conflicts = append(t.conflicts, ConflictView{
		Key:         key,
		Fingerprint: rejected,
		Accepted:    accepted,
		Revision:    t.generation,
	})
	t.stats.Conflicted++
	t.stats.Rejected++
}

func (t *IdempotencyPayloadConflict) releaseReservationLocked(row *reservationRow) {
	delete(t.reservations, row.id)
	delete(t.expired, row.id)
	if key := t.keys[row.key]; key != nil && !key.completed && key.reservation == row.id {
		delete(t.keys, row.key)
	}
}

func (t *IdempotencyPayloadConflict) indexAddLocked(fingerprint uint64, key string) {
	t.indexAddToMaps(t.indexSingle, t.indexMulti, fingerprint, key)
}

func (t *IdempotencyPayloadConflict) indexAddToMaps(single map[uint64]string, multi map[uint64][]string, fingerprint uint64, key string) {
	if keys, ok := multi[fingerprint]; ok {
		multi[fingerprint] = append(keys, key)
		return
	}
	if first, ok := single[fingerprint]; ok && first != key {
		delete(single, fingerprint)
		multi[fingerprint] = []string{first, key}
		return
	}
	single[fingerprint] = key
}

func (t *IdempotencyPayloadConflict) indexKeysLocked(fingerprint uint64) []string {
	if keys, ok := t.indexMulti[fingerprint]; ok {
		out := make([]string, len(keys))
		copy(out, keys)
		return out
	}
	if key, ok := t.indexSingle[fingerprint]; ok {
		return []string{key}
	}
	return nil
}

func (t *IdempotencyPayloadConflict) fingerprintCountLocked() int {
	return len(t.indexSingle) + len(t.indexMulti)
}

func (t *IdempotencyPayloadConflict) syncStatsLocked() {
	t.stats.Keys = len(t.keys)
	t.stats.Reserved = len(t.reservations)
	t.stats.Done = t.completed
	t.stats.Now = t.now
	t.stats.Generation = t.generation
}

// Key reports one idempotency key.
func (t *IdempotencyPayloadConflict) Key(key string) (KeyView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.keys[key]
	if !ok {
		return KeyView{}, false
	}
	return KeyView{
		Key:         key,
		Fingerprint: row.fingerprint,
		State:       row.state(),
		Result:      len(row.result),
	}, true
}

// Keys lists the idempotency keys in ascending order.
func (t *IdempotencyPayloadConflict) Keys() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	keys := make([]string, 0, len(t.keys))
	for key := range t.keys {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// KeyCount reports how many idempotency keys the table holds.
func (t *IdempotencyPayloadConflict) KeyCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.keys)
}

// Reserved lists the keys with an open admission in ascending order.
func (t *IdempotencyPayloadConflict) Reserved() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	keys := make([]string, 0, len(t.reservations))
	for _, row := range t.reservations {
		keys = append(keys, row.key)
	}
	sort.Strings(keys)
	return keys
}

// Completed lists the keys with a stored result in ascending order.
func (t *IdempotencyPayloadConflict) Completed() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	keys := make([]string, 0, t.completed)
	for key, row := range t.keys {
		if row.completed {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// Result reports one stored result. The returned bytes belong to the caller and
// never alias the stored body.
func (t *IdempotencyPayloadConflict) Result(key string) (ResultView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.keys[key]
	if !ok || !row.completed {
		return ResultView{}, false
	}
	return ResultView{
		Key:         key,
		Body:        cloneBytes(row.result),
		Fingerprint: row.fingerprint,
		State:       StateCompleted,
	}, true
}

// Reservations lists the open admissions in ascending identifier order.
func (t *IdempotencyPayloadConflict) Reservations() []uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	ids := make([]uint64, 0, len(t.reservations))
	for id := range t.reservations {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// ReservationCount reports how many admissions are open.
func (t *IdempotencyPayloadConflict) ReservationCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.reservations)
}

// ByFingerprint lists, in ascending order, the keys that completed with the
// given payload fingerprint.
func (t *IdempotencyPayloadConflict) ByFingerprint(fingerprint uint64) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	keys := t.indexKeysLocked(fingerprint)
	sort.Strings(keys)
	return keys
}

// FingerprintCount reports how many distinct fingerprints the index holds.
func (t *IdempotencyPayloadConflict) FingerprintCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.fingerprintCountLocked()
}

// Conflicts lists the rejected conflicting admissions in arrival order.
func (t *IdempotencyPayloadConflict) Conflicts() []ConflictView {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]ConflictView, len(t.conflicts))
	copy(out, t.conflicts)
	return out
}

// ConflictCount reports how many conflicting admissions were rejected.
func (t *IdempotencyPayloadConflict) ConflictCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.conflicts)
}

// LastConflict reports the most recent rejected conflicting admission.
func (t *IdempotencyPayloadConflict) LastConflict() (ConflictView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.conflicts) == 0 {
		return ConflictView{}, false
	}
	return t.conflicts[len(t.conflicts)-1], true
}

// PendingExpiry reports how many open admissions have passed their expiry round
// and wait for a sweep.
func (t *IdempotencyPayloadConflict) PendingExpiry() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.expired)
}

// Sweep releases expired admissions, at most the configured batch at a time.
func (t *IdempotencyPayloadConflict) Sweep(generation uint64) (SweepReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if generation != t.generation {
		t.stats.Rejected++
		return SweepReport{}, ErrStaleGeneration
	}
	limit := t.cfg.MaxSweep
	if limit > t.cfg.MaxScan {
		limit = t.cfg.MaxScan
	}
	released := 0
	scanned := 0
	for id := range t.expired {
		if released >= limit || scanned >= t.cfg.MaxScan {
			break
		}
		scanned++
		row := t.reservations[id]
		if row == nil {
			delete(t.expired, id)
			continue
		}
		t.releaseReservationLocked(row)
		t.stats.Swept++
		released++
	}
	t.generation++
	report := SweepReport{
		Released:  released,
		Remaining: len(t.expired),
		Scanned:   scanned,
		Revision:  t.generation,
	}
	t.lastSweep = report
	t.syncStatsLocked()
	return report, nil
}

const snapshotMagic = "IDPCSNAP1"

type snapshotKey struct {
	Key         string
	Fingerprint uint64
	Result      []byte
	Reservation uint64
	Completed   bool
}

type snapshotReservation struct {
	ID          uint64
	Key         string
	Fingerprint uint64
	ExpiresAt   int
	Generation  uint64
}

type snapshotData struct {
	Config       Config
	Generation   uint64
	Now          int
	NextReserve  uint64
	Keys         []snapshotKey
	Reservations []snapshotReservation
	Index        map[uint64][]string
	Conflicts    []ConflictView
	Stats        Stats
	LastAdmit    Admission
	LastCommit   CommitReceipt
	LastSweep    SweepReport
}

// Snapshot exports the table as opaque bytes.
func (t *IdempotencyPayloadConflict) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	snap := snapshotData{
		Config:      t.cfg,
		Generation:  t.generation,
		Now:         t.now,
		NextReserve: t.nextReserve,
		Index:       make(map[uint64][]string, t.fingerprintCountLocked()),
		Stats:       t.stats,
		LastAdmit:   t.lastAdmit,
		LastCommit:  t.lastCommit,
		LastSweep:   t.lastSweep,
	}
	snap.Keys = make([]snapshotKey, 0, len(t.keys))
	for key, row := range t.keys {
		snap.Keys = append(snap.Keys, snapshotKey{
			Key:         key,
			Fingerprint: row.fingerprint,
			Result:      cloneBytes(row.result),
			Reservation: row.reservation,
			Completed:   row.completed,
		})
	}
	snap.Reservations = make([]snapshotReservation, 0, len(t.reservations))
	for _, row := range t.reservations {
		snap.Reservations = append(snap.Reservations, snapshotReservation{
			ID:          row.id,
			Key:         row.key,
			Fingerprint: row.fingerprint,
			ExpiresAt:   row.expiresAt,
			Generation:  row.generation,
		})
	}
	for fingerprint, key := range t.indexSingle {
		snap.Index[fingerprint] = []string{key}
	}
	for fingerprint, keys := range t.indexMulti {
		out := make([]string, len(keys))
		copy(out, keys)
		snap.Index[fingerprint] = out
	}
	snap.Conflicts = make([]ConflictView, len(t.conflicts))
	copy(snap.Conflicts, t.conflicts)

	var encoded bytes.Buffer
	if err := gob.NewEncoder(&encoded).Encode(&snap); err != nil {
		return nil, ErrSnapshot
	}
	body := encoded.Bytes()
	out := make([]byte, 0, len(snapshotMagic)+len(body)+8)
	out = append(out, snapshotMagic...)
	out = append(out, body...)
	out = append(out, 0, 0, 0, 0, 0, 0, 0, 0)
	binary.BigEndian.PutUint64(out[len(out)-8:], checksum(body))
	return out, nil
}

func checksum(data []byte) uint64 {
	hash := fnv.New64a()
	_, _ = hash.Write(data)
	return hash.Sum64()
}

// Restore replaces the whole table with one exported earlier. The bounds, key
// table, fingerprint index, open admissions, conflict records, the round, the
// generation and the counters of the snapshot are restored together; a malformed
// payload is rejected atomically.
func (t *IdempotencyPayloadConflict) Restore(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	reject := func() error {
		t.stats.Rejected++
		return ErrSnapshot
	}
	header := len(snapshotMagic) + 8
	if len(data) < header || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return reject()
	}
	body := data[len(snapshotMagic) : len(data)-8]
	if binary.BigEndian.Uint64(data[len(data)-8:]) != checksum(body) {
		return reject()
	}
	var snap snapshotData
	if err := gob.NewDecoder(bytes.NewReader(body)).Decode(&snap); err != nil {
		return reject()
	}
	if !validConfig(snap.Config) || snap.Now < 1 {
		return reject()
	}
	if snap.Stats.Admitted < 0 || snap.Stats.Completed < 0 || snap.Stats.Replayed < 0 ||
		snap.Stats.Conflicted < 0 || snap.Stats.Aborted < 0 || snap.Stats.Swept < 0 ||
		snap.Stats.Rejected < 0 || snap.Stats.Restores < 0 {
		return reject()
	}

	keys := make(map[string]*keyRow, len(snap.Keys))
	for _, item := range snap.Keys {
		if item.Key == "" {
			return reject()
		}
		if _, duplicate := keys[item.Key]; duplicate {
			return reject()
		}
		row := &keyRow{
			fingerprint: item.Fingerprint,
			reservation: item.Reservation,
			completed:   item.Completed,
		}
		if item.Completed {
			if item.Reservation != 0 || len(item.Result) == 0 {
				return reject()
			}
			row.result = cloneBytes(item.Result)
		} else if item.Reservation == 0 || len(item.Result) != 0 {
			return reject()
		}
		keys[item.Key] = row
	}

	reservations := make(map[uint64]*reservationRow, len(snap.Reservations))
	maxID := uint64(0)
	for _, item := range snap.Reservations {
		if item.ID == 0 || item.Key == "" || item.ExpiresAt <= 0 || item.Generation > snap.Generation {
			return reject()
		}
		if _, duplicate := reservations[item.ID]; duplicate {
			return reject()
		}
		row := keys[item.Key]
		if row == nil || row.completed || row.reservation != item.ID || row.fingerprint != item.Fingerprint {
			return reject()
		}
		reservations[item.ID] = &reservationRow{
			id:          item.ID,
			key:         item.Key,
			fingerprint: item.Fingerprint,
			expiresAt:   item.ExpiresAt,
			generation:  item.Generation,
		}
		if item.ID > maxID {
			maxID = item.ID
		}
	}
	if snap.NextReserve < maxID {
		return reject()
	}
	for key, row := range keys {
		if row.completed {
			continue
		}
		reservation := reservations[row.reservation]
		if reservation == nil || reservation.key != key || reservation.fingerprint != row.fingerprint {
			return reject()
		}
	}

	completed := 0
	single := make(map[uint64]string)
	multi := make(map[uint64][]string)
	for key, row := range keys {
		if !row.completed {
			continue
		}
		completed++
		t.indexAddToMaps(single, multi, row.fingerprint, key)
	}

	expired := make(map[uint64]struct{})
	for id, row := range reservations {
		if row.expiresAt <= snap.Now {
			expired[id] = struct{}{}
		}
	}

	conflicts := make([]ConflictView, len(snap.Conflicts))
	copy(conflicts, snap.Conflicts)
	for _, conflict := range conflicts {
		if conflict.Key == "" || conflict.Revision > snap.Generation {
			return reject()
		}
		row := keys[conflict.Key]
		if row == nil || !row.completed || row.fingerprint != conflict.Accepted {
			return reject()
		}
	}

	stats := snap.Stats
	if stats.Conflicted != int64(len(conflicts)) {
		return reject()
	}
	stats.Keys = len(keys)
	stats.Reserved = len(reservations)
	stats.Done = completed
	stats.Now = snap.Now
	stats.Generation = snap.Generation
	stats.Restores++

	t.cfg = snap.Config
	t.generation = snap.Generation
	t.now = snap.Now
	t.nextReserve = snap.NextReserve
	t.completed = completed
	t.keys = keys
	t.reservations = reservations
	t.expired = expired
	t.indexSingle = single
	t.indexMulti = multi
	t.conflicts = conflicts
	t.stats = stats
	t.lastAdmit = snap.LastAdmit
	t.lastCommit = snap.LastCommit
	t.lastSweep = snap.LastSweep
	return nil
}

// Validate checks the internal consistency of the table.
func (t *IdempotencyPayloadConflict) Validate() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !validConfig(t.cfg) || t.now < 1 {
		return ErrInvariant
	}
	completed := 0
	reserved := 0
	for key, row := range t.keys {
		if key == "" {
			return ErrInvariant
		}
		if row.completed {
			completed++
			if row.reservation != 0 || len(row.result) == 0 {
				return ErrInvariant
			}
			continue
		}
		reserved++
		if row.reservation == 0 {
			return ErrInvariant
		}
		if _, ok := t.reservations[row.reservation]; !ok {
			return ErrInvariant
		}
	}
	indexed := 0
	for fingerprint, key := range t.indexSingle {
		if _, ok := t.indexMulti[fingerprint]; ok {
			return ErrInvariant
		}
		row := t.keys[key]
		if row == nil || !row.completed || row.fingerprint != fingerprint {
			return ErrInvariant
		}
		indexed++
	}
	for fingerprint, keys := range t.indexMulti {
		if len(keys) < 2 {
			return ErrInvariant
		}
		seen := make(map[string]struct{}, len(keys))
		for _, key := range keys {
			if _, duplicate := seen[key]; duplicate {
				return ErrInvariant
			}
			seen[key] = struct{}{}
			row := t.keys[key]
			if row == nil || !row.completed || row.fingerprint != fingerprint {
				return ErrInvariant
			}
			indexed++
		}
	}
	if indexed != completed {
		return ErrInvariant
	}
	for key, row := range t.keys {
		if !row.completed {
			continue
		}
		found := false
		if t.indexSingle[row.fingerprint] == key {
			found = true
		} else {
			for _, candidate := range t.indexMulti[row.fingerprint] {
				if candidate == key {
					found = true
					break
				}
			}
		}
		if !found {
			return ErrInvariant
		}
	}
	for id, row := range t.reservations {
		key := t.keys[row.key]
		if key == nil || key.completed || key.reservation != id ||
			key.fingerprint != row.fingerprint || row.expiresAt <= 0 ||
			row.generation > t.generation {
			return ErrInvariant
		}
	}
	if reserved != len(t.reservations) || completed != t.completed ||
		t.stats.Keys != len(t.keys) || t.stats.Reserved != len(t.reservations) ||
		t.stats.Done != t.completed || t.stats.Generation != t.generation {
		return ErrInvariant
	}
	expectedExpired := make(map[uint64]struct{})
	for id, row := range t.reservations {
		if row.expiresAt <= t.now {
			expectedExpired[id] = struct{}{}
		}
	}
	if len(expectedExpired) != len(t.expired) {
		return ErrInvariant
	}
	for id := range expectedExpired {
		if _, ok := t.expired[id]; !ok {
			return ErrInvariant
		}
	}
	var maxID uint64
	for id := range t.reservations {
		if id > maxID {
			maxID = id
		}
	}
	if t.nextReserve < maxID {
		return ErrInvariant
	}
	for _, conflict := range t.conflicts {
		row := t.keys[conflict.Key]
		if conflict.Key == "" || row == nil || !row.completed ||
			row.fingerprint != conflict.Accepted || conflict.Revision > t.generation {
			return ErrInvariant
		}
	}
	return nil
}

// Summary reports the shape of the table.
func (t *IdempotencyPayloadConflict) Summary() Summary {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Summary{
		Keys:         len(t.keys),
		Reserved:     len(t.reservations),
		Completed:    t.completed,
		Conflicts:    len(t.conflicts),
		Fingerprints: t.fingerprintCountLocked(),
		Pending:      len(t.expired),
		Generation:   t.generation,
	}
}

// Stats reports the counters of the table.
func (t *IdempotencyPayloadConflict) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stats
}

// LastAdmission reports the most recent accepted admission.
func (t *IdempotencyPayloadConflict) LastAdmission() Admission {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastAdmit
}

// LastCommit reports the most recent accepted admission commit.
func (t *IdempotencyPayloadConflict) LastCommit() CommitReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastCommit
}

// LastSweep reports the most recent accepted sweep pass.
func (t *IdempotencyPayloadConflict) LastSweep() SweepReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastSweep
}

func cloneBytes(data []byte) []byte {
	if data == nil {
		return nil
	}
	out := make([]byte, len(data))
	copy(out, data)
	return out
}

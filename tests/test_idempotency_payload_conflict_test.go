package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-idempotency-payload-conflict"
)

func testIdempotencyConfig() impl.Config {
	return impl.Config{
		MaxKeys:         8,
		MaxReservations: 4,
		ReservationTTL:  2,
		MaxBody:         64,
		MaxSweep:        2,
		MaxScan:         32,
	}
}

func newTable(t *testing.T) *impl.IdempotencyPayloadConflict {
	t.Helper()
	return impl.NewIdempotencyPayloadConflict(testIdempotencyConfig())
}

func mustBegin(t *testing.T, table *impl.IdempotencyPayloadConflict, key, payload string, generation uint64) impl.Admission {
	t.Helper()
	admission, err := table.Begin(key, []byte(payload), generation)
	if err != nil {
		t.Fatalf("Begin(%s, %q): %v", key, payload, err)
	}
	return admission
}

func mustCommit(t *testing.T, table *impl.IdempotencyPayloadConflict, id uint64, result string, generation uint64) impl.CommitReceipt {
	t.Helper()
	receipt, err := table.Commit(id, []byte(result), generation)
	if err != nil {
		t.Fatalf("Commit(%d, %q): %v", id, result, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func mustApply(t *testing.T, table *impl.IdempotencyPayloadConflict, key, payload, result string, generation uint64) impl.ApplyReceipt {
	t.Helper()
	receipt, err := table.Apply(key, []byte(payload), []byte(result), generation)
	if err != nil {
		t.Fatalf("Apply(%s, %q): %v", key, payload, err)
	}
	return receipt
}

func mustAdvance(t *testing.T, table *impl.IdempotencyPayloadConflict, rounds int) impl.RoundReport {
	t.Helper()
	report, err := table.Advance(rounds)
	if err != nil {
		t.Fatalf("Advance(%d): %v", rounds, err)
	}
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantKeys(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewTableReportsEmptyState(t *testing.T) {
	table := impl.NewIdempotencyPayloadConflict(testIdempotencyConfig())
	if got := table.Config(); got != testIdempotencyConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testIdempotencyConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.Now(); got != 1 {
		t.Fatalf("Now() = %d, want the initial round 1", got)
	}
	if got := table.KeyCount(); got != 0 {
		t.Fatalf("KeyCount() = %d, want 0", got)
	}
	if got := table.Keys(); len(got) != 0 {
		t.Fatalf("Keys() = %v, want none", got)
	}
	if got := table.Reserved(); len(got) != 0 {
		t.Fatalf("Reserved() = %v, want none", got)
	}
	if got := table.Completed(); len(got) != 0 {
		t.Fatalf("Completed() = %v, want none", got)
	}
	if got := table.Reservations(); len(got) != 0 {
		t.Fatalf("Reservations() = %v, want none", got)
	}
	if got := table.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() = %d, want 0", got)
	}
	if got := table.ConflictCount(); got != 0 {
		t.Fatalf("ConflictCount() = %d, want 0", got)
	}
	if got := table.Conflicts(); len(got) != 0 {
		t.Fatalf("Conflicts() = %v, want none", got)
	}
	if view, ok := table.LastConflict(); ok || view.Key != "" {
		t.Fatalf("LastConflict() = %+v/%v, want none", view, ok)
	}
	if got := table.FingerprintCount(); got != 0 {
		t.Fatalf("FingerprintCount() = %d, want 0", got)
	}
	if got := table.ByFingerprint(impl.Fingerprint([]byte("A"))); len(got) != 0 {
		t.Fatalf("ByFingerprint = %v, want none", got)
	}
	if got := table.PendingExpiry(); got != 0 {
		t.Fatalf("PendingExpiry() = %d, want 0", got)
	}
	if view, ok := table.Key("key-1"); ok || view.Key != "" {
		t.Fatalf("Key(key-1) = %+v/%v, want an unknown key", view, ok)
	}
	if view, ok := table.Result("key-1"); ok || view.Key != "" || len(view.Body) != 0 {
		t.Fatalf("Result(key-1) = %+v/%v, want a miss", view, ok)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastAdmission(); got != (impl.Admission{}) {
		t.Fatalf("LastAdmission() = %+v, want zero", got)
	}
	if got := table.LastCommit(); got != (impl.CommitReceipt{}) {
		t.Fatalf("LastCommit() = %+v, want zero", got)
	}
	if got := table.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := newTable(t)
	mustApply(t, table, "key-1", "A", "ra", 0)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxKeys = 0 },
		func(c *impl.Config) { c.MaxReservations = 0 },
		func(c *impl.Config) { c.ReservationTTL = 0 },
		func(c *impl.Config) { c.MaxBody = 0 },
		func(c *impl.Config) { c.MaxSweep = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testIdempotencyConfig()
		patch(&bad)
		if err := table.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := table.Config(); got != testIdempotencyConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 1", got)
	}
	if got := table.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	table := newTable(t)
	wide := impl.Config{
		MaxKeys:         16,
		MaxReservations: 8,
		ReservationTTL:  4,
		MaxBody:         128,
		MaxSweep:        4,
		MaxScan:         64,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want a wider bound set to leave the revision at 0", got)
	}
	fingerprint := impl.Fingerprint([]byte("A"))
	receipt := mustApply(t, table, "key-1", "A", "ra", 0)
	if receipt.Key != "key-1" || receipt.Fingerprint != fingerprint || string(receipt.Result) != "ra" ||
		receipt.Replayed || receipt.Generation != 1 {
		t.Fatalf("Apply(key-1, A) = %+v, want the admission at revision 1", receipt)
	}
	if view, ok := table.Key("key-1"); !ok || view != (impl.KeyView{Key: "key-1", Fingerprint: fingerprint, State: impl.StateCompleted, Result: 2}) {
		t.Fatalf("Key(key-1) = %+v/%v, want a completed key", view, ok)
	}
	replay := mustApply(t, table, "key-1", "A", "ignored", 1)
	if !replay.Replayed || string(replay.Result) != "ra" || replay.Generation != 1 {
		t.Fatalf("replayed Apply = %+v, want the stored result handed back", replay)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestApplyAndReplayIndexFingerprints(t *testing.T) {
	table := newTable(t)
	firstA := impl.Fingerprint([]byte("A"))
	secondB := impl.Fingerprint([]byte("B"))
	mustApply(t, table, "key-1", "A", "ra", 0)
	second := mustApply(t, table, "key-2", "B", "rb", 1)
	if second.Generation != 2 || second.Replayed {
		t.Fatalf("Apply(key-2, B) = %+v, want a fresh admission at revision 2", second)
	}
	replay := mustApply(t, table, "key-1", "A", "ignored", 2)
	if !replay.Replayed || string(replay.Result) != "ra" {
		t.Fatalf("replayed Apply(key-1) = %+v, want the first result", replay)
	}
	wantKeys(t, "Keys()", table.Keys(), []string{"key-1", "key-2"})
	wantKeys(t, "Completed()", table.Completed(), []string{"key-1", "key-2"})
	wantKeys(t, "Reserved()", table.Reserved(), nil)
	wantKeys(t, "ByFingerprint(A)", table.ByFingerprint(firstA), []string{"key-1"})
	wantKeys(t, "ByFingerprint(B)", table.ByFingerprint(secondB), []string{"key-2"})
	if got := table.FingerprintCount(); got != 2 {
		t.Fatalf("FingerprintCount() = %d, want 2", got)
	}
	if got := table.KeyCount(); got != 2 {
		t.Fatalf("KeyCount() = %d, want 2", got)
	}
	if got := table.Summary(); got != (impl.Summary{Keys: 2, Completed: 2, Fingerprints: 2, Generation: 2}) {
		t.Fatalf("Summary() = %+v, want two completed keys over two fingerprints", got)
	}
	if got := table.Stats().Replayed; got != 1 {
		t.Fatalf("Stats().Replayed = %d, want 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdmissionIsTwoPhase(t *testing.T) {
	table := newTable(t)
	fingerprint := impl.Fingerprint([]byte("A"))
	admission := mustBegin(t, table, "key-1", "A", 0)
	if admission != (impl.Admission{ID: 1, Key: "key-1", Fingerprint: fingerprint, ExpiresAt: 3, Generation: 0}) {
		t.Fatalf("Begin(key-1, A) = %+v, want an admission valid through round 2", admission)
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want opening an admission to leave the revision alone", got)
	}
	wantKeys(t, "Reserved()", table.Reserved(), []string{"key-1"})
	if got := table.ReservationCount(); got != 1 {
		t.Fatalf("ReservationCount() = %d, want 1", got)
	}
	if _, err := table.Begin("key-1", []byte("A"), 0); !errors.Is(err, impl.ErrInProgress) {
		t.Fatalf("second Begin on the same key = %v, want ErrInProgress", err)
	}
	receipt := mustCommit(t, table, admission.ID, "ra", 0)
	if receipt != (impl.CommitReceipt{Reservation: 1, Key: "key-1", Fingerprint: fingerprint, Result: 2, Scanned: 1, Generation: 0}) {
		t.Fatalf("Commit(1, ra) = %+v, want the result stored at revision 0", receipt)
	}
	wantKeys(t, "Completed()", table.Completed(), []string{"key-1"})
	wantKeys(t, "Reserved()", table.Reserved(), nil)
	if got := table.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() = %d, want the commit to close the admission", got)
	}
	view, ok := table.Result("key-1")
	if !ok || string(view.Body) != "ra" || view.State != impl.StateCompleted {
		t.Fatalf("Result(key-1) = %+v/%v, want the stored result", view, ok)
	}
	replay := mustApply(t, table, "key-1", "A", "ignored", 0)
	if !replay.Replayed || string(replay.Result) != "ra" {
		t.Fatalf("replayed Apply after commit = %+v, want the committed result", replay)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortReleasesAdmission(t *testing.T) {
	table := newTable(t)
	first := mustBegin(t, table, "key-1", "A", 0)
	if first.ID != 1 || first.ExpiresAt != 3 {
		t.Fatalf("Begin(key-1, A) = %+v, want the first admission valid through round 2", first)
	}
	wantKeys(t, "Reserved()", table.Reserved(), []string{"key-1"})
	if got := table.KeyCount(); got != 1 {
		t.Fatalf("KeyCount() = %d, want the open admission to hold a key slot", got)
	}
	if err := table.Abort(first.ID); err != nil {
		t.Fatalf("Abort(1): %v", err)
	}
	if got := table.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() after the abort = %d, want 0", got)
	}
	if got := table.KeyCount(); got != 0 {
		t.Fatalf("KeyCount() after the abort = %d, want the key slot released", got)
	}
	second := mustBegin(t, table, "key-1", "A", 0)
	if second.ID != 2 {
		t.Fatalf("Begin(key-1, A) again = %+v, want a fresh admission identifier", second)
	}
	receipt := mustCommit(t, table, second.ID, "ra", 0)
	if receipt.Reservation != 2 || receipt.Key != "key-1" || receipt.Result != 2 {
		t.Fatalf("Commit(2, ra) = %+v, want the result stored", receipt)
	}
	wantKeys(t, "Completed()", table.Completed(), []string{"key-1"})
	stats := table.Stats()
	if stats.Admitted != 2 || stats.Completed != 1 || stats.Aborted != 1 {
		t.Fatalf("Stats() = %+v, want two admissions, one abort and one commit", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepReleasesExpiredAdmissions(t *testing.T) {
	table := newTable(t)
	mustBegin(t, table, "key-1", "A", 0)
	mustBegin(t, table, "key-2", "A", 0)
	mustAdvance(t, table, 2)
	if got := table.PendingExpiry(); got != 2 {
		t.Fatalf("PendingExpiry() = %d, want 2", got)
	}
	report, err := table.Sweep(1)
	if err != nil {
		t.Fatalf("Sweep(1): %v", err)
	}
	checkScanned(t, report.Scanned, testIdempotencyConfig().MaxScan)
	if report != (impl.SweepReport{Released: 2, Remaining: 0, Scanned: 2, Revision: 2}) {
		t.Fatalf("Sweep(1) = %+v, want both expired admissions released at revision 2", report)
	}
	if got := table.KeyCount(); got != 0 {
		t.Fatalf("KeyCount() after the sweep = %d, want the expired keys released", got)
	}
	if got := table.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() after the sweep = %d, want 0", got)
	}
	if got := table.Stats().Swept; got != 2 {
		t.Fatalf("Stats().Swept = %d, want 2", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConflictingPayloadIsRejected(t *testing.T) {
	table := newTable(t)
	mustApply(t, table, "key-1", "A", "ra", 0)
	if _, err := table.Apply("key-1", []byte("B"), []byte("rb"), 1); !errors.Is(err, impl.ErrPayloadConflict) {
		t.Fatalf("second Apply with a different payload = %v, want ErrPayloadConflict", err)
	}
	if got := table.ConflictCount(); got != 1 {
		t.Fatalf("ConflictCount() = %d, want 1", got)
	}
	if got := table.KeyCount(); got != 1 {
		t.Fatalf("KeyCount() = %d, want the conflict to add no key", got)
	}
	if got := table.Stats().Conflicted; got != 1 {
		t.Fatalf("Stats().Conflicted = %d, want 1", got)
	}
	if got := table.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	second := mustApply(t, table, "key-2", "C", "rc", 1)
	if second.Generation != 2 || second.Replayed {
		t.Fatalf("Apply(key-2, C) = %+v, want a fresh admission at revision 2", second)
	}
	if got := table.KeyCount(); got != 2 {
		t.Fatalf("KeyCount() = %d, want two accepted keys", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectStaleGenerationAndExpiredCommit(t *testing.T) {
	table := newTable(t)
	first := mustBegin(t, table, "key-1", "A", 0)
	mustAdvance(t, table, 2)
	if _, err := table.Commit(first.ID, []byte("ra"), 1); !errors.Is(err, impl.ErrReservationExpired) {
		t.Fatalf("Commit past the admission window = %v, want ErrReservationExpired", err)
	}
	second := mustBegin(t, table, "key-2", "B", 1)
	mustAdvance(t, table, 1)
	if _, err := table.Commit(second.ID, []byte("rb"), 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Commit with a stale generation = %v, want ErrStaleGeneration", err)
	}
	receipt := mustCommit(t, table, second.ID, "rb", 2)
	if receipt.Key != "key-2" || receipt.Result != 2 || receipt.Generation != 2 {
		t.Fatalf("Commit with the current generation = %+v, want the result stored", receipt)
	}
	if got := table.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndUnknownIdentifiers(t *testing.T) {
	table := newTable(t)
	if _, err := table.Apply("", []byte("A"), []byte("ra"), 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Apply with an empty key = %v, want ErrArgument", err)
	}
	if _, err := table.Apply("key-1", nil, []byte("ra"), 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Apply with an empty payload = %v, want ErrArgument", err)
	}
	if _, err := table.Begin("", []byte("A"), 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Begin with an empty key = %v, want ErrArgument", err)
	}
	mustApply(t, table, "key-1", "A", "ra", 0)
	if _, err := table.Begin("key-1", []byte("A"), 1); !errors.Is(err, impl.ErrAlreadyCompleted) {
		t.Fatalf("Begin on a completed key = %v, want ErrAlreadyCompleted", err)
	}
	if _, err := table.Begin("key-1", []byte("B"), 1); !errors.Is(err, impl.ErrPayloadConflict) {
		t.Fatalf("Begin on a completed key with a different payload = %v, want ErrPayloadConflict", err)
	}
	if _, err := table.Commit(99, []byte("ra"), 1); !errors.Is(err, impl.ErrNoReservation) {
		t.Fatalf("Commit for an unknown admission = %v, want ErrNoReservation", err)
	}
	if err := table.Abort(99); !errors.Is(err, impl.ErrNoReservation) {
		t.Fatalf("Abort for an unknown admission = %v, want ErrNoReservation", err)
	}
	if got := table.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if view, ok := table.Key("key-1"); !ok || view.State != impl.StateCompleted {
		t.Fatalf("Key(key-1) = %+v/%v, want the completed key unchanged", view, ok)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConflictingPayloadConsumesNoKeySlot(t *testing.T) {
	cfg := impl.Config{
		MaxKeys:         2,
		MaxReservations: 2,
		ReservationTTL:  2,
		MaxBody:         32,
		MaxSweep:        1,
		MaxScan:         16,
	}
	table := impl.NewIdempotencyPayloadConflict(cfg)
	mustApply(t, table, "key-1", "A", "ra", 0)
	if _, err := table.Apply("key-1", []byte("B"), []byte("rb"), 1); !errors.Is(err, impl.ErrPayloadConflict) {
		t.Fatalf("conflicting Apply = %v, want ErrPayloadConflict", err)
	}
	mustApply(t, table, "key-2", "C", "rc", 1)
	if _, err := table.Apply("key-3", []byte("D"), []byte("rd"), 2); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("Apply past the key budget = %v, want ErrKeyLimit", err)
	}
	if got := table.KeyCount(); got != 2 {
		t.Fatalf("KeyCount() = %d, want the conflict to consume no slot", got)
	}
	if got := table.Stats().Conflicted; got != 1 {
		t.Fatalf("Stats().Conflicted = %d, want 1", got)
	}
	if got := table.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReservationBudgetAndSweepBatch(t *testing.T) {
	cfg := impl.Config{
		MaxKeys:         6,
		MaxReservations: 2,
		ReservationTTL:  2,
		MaxBody:         32,
		MaxSweep:        1,
		MaxScan:         16,
	}
	table := impl.NewIdempotencyPayloadConflict(cfg)
	mustBegin(t, table, "key-1", "A", 0)
	mustBegin(t, table, "key-2", "A", 0)
	if _, err := table.Begin("key-3", []byte("A"), 0); !errors.Is(err, impl.ErrReservationLimit) {
		t.Fatalf("Begin past the reservation budget = %v, want ErrReservationLimit", err)
	}
	mustAdvance(t, table, 2)
	first, err := table.Sweep(1)
	if err != nil {
		t.Fatalf("Sweep(1): %v", err)
	}
	checkScanned(t, first.Scanned, cfg.MaxScan)
	if first.Released != 1 || first.Remaining != 1 || first.Revision != 2 {
		t.Fatalf("Sweep(1) = %+v, want one released and one still pending", first)
	}
	second, err := table.Sweep(first.Revision)
	if err != nil {
		t.Fatalf("second Sweep: %v", err)
	}
	checkScanned(t, second.Scanned, cfg.MaxScan)
	if second.Released != 1 || second.Remaining != 0 || second.Revision != 3 {
		t.Fatalf("second Sweep = %+v, want the last expired admission released", second)
	}
	admission := mustBegin(t, table, "key-3", "A", second.Revision)
	if admission.ID != 3 {
		t.Fatalf("Begin(key-3) after the sweep = %+v, want a new admission identifier", admission)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsFingerprints(t *testing.T) {
	source := newTable(t)
	accepted := impl.Fingerprint([]byte("A"))
	second := impl.Fingerprint([]byte("B"))
	mustApply(t, source, "key-1", "A", "ra", 0)
	mustApply(t, source, "key-2", "B", "rb", 1)
	mustBegin(t, source, "key-3", "C", 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewIdempotencyPayloadConflict(impl.Config{
		MaxKeys:         2,
		MaxReservations: 1,
		ReservationTTL:  1,
		MaxBody:         4,
		MaxSweep:        1,
		MaxScan:         4,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testIdempotencyConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testIdempotencyConfig())
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	if got := fresh.Now(); got != 1 {
		t.Fatalf("Now() after restore = %d, want the snapshot round 1", got)
	}
	wantKeys(t, "Keys() after restore", fresh.Keys(), []string{"key-1", "key-2", "key-3"})
	wantKeys(t, "Completed() after restore", fresh.Completed(), []string{"key-1", "key-2"})
	wantKeys(t, "Reserved() after restore", fresh.Reserved(), []string{"key-3"})
	wantKeys(t, "ByFingerprint(A) after restore", fresh.ByFingerprint(accepted), []string{"key-1"})
	wantKeys(t, "ByFingerprint(B) after restore", fresh.ByFingerprint(second), []string{"key-2"})
	if got := fresh.ReservationCount(); got != 1 {
		t.Fatalf("ReservationCount() after restore = %d, want the open admission", got)
	}
	receipt := mustCommit(t, fresh, 1, "rc", 2)
	if receipt.Key != "key-3" || receipt.Generation != 2 {
		t.Fatalf("Commit after restore = %+v, want the restored admission committed", receipt)
	}
	replay := mustApply(t, fresh, "key-2", "B", "ignored", 2)
	if !replay.Replayed || string(replay.Result) != "rb" {
		t.Fatalf("replayed Apply(key-2) after restore = %+v, want the restored result", replay)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsTruncatedPayload(t *testing.T) {
	source := newTable(t)
	mustApply(t, source, "key-1", "A", "ra", 0)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newTable(t)
	for i, payload := range [][]byte{nil, []byte("not-an-idempotency-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.KeyCount(); got != 0 {
			t.Fatalf("KeyCount() after rejected payload %d = %d, want an unchanged table", i, got)
		}
		if got := fresh.Generation(); got != 0 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 0", i, got)
		}
	}
	if got := fresh.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(valid): %v", err)
	}
	if got := fresh.KeyCount(); got != 1 {
		t.Fatalf("KeyCount() after a valid restore = %d, want 1", got)
	}
	if view, ok := fresh.Result("key-1"); !ok || string(view.Body) != "ra" {
		t.Fatalf("Result(key-1) after a valid restore = %+v/%v, want the stored result", view, ok)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after a valid restore = %d, want the snapshot revision 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAdmissionsOnDistinctKeys(t *testing.T) {
	table := newTable(t)
	keys := []string{"key-1", "key-2", "key-3", "key-4", "key-5", "key-6"}
	var wg sync.WaitGroup
	failures := make(chan error, len(keys))
	for index, key := range keys {
		wg.Add(1)
		go func(name, payload, result string) {
			defer wg.Done()
			admission, err := table.Begin(name, []byte(payload), 0)
			if err != nil {
				failures <- err
				return
			}
			if _, err := table.Commit(admission.ID, []byte(result), 0); err != nil {
				failures <- err
			}
		}(key, keys[index], "r"+key)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("admission: %v", err)
	}
	for _, key := range keys {
		view, ok := table.Result(key)
		if !ok || view.State != impl.StateCompleted || string(view.Body) != "r"+key {
			t.Fatalf("Result(%s) = %+v/%v, want the recorded result", key, view, ok)
		}
	}
	if got := table.KeyCount(); got != 6 {
		t.Fatalf("KeyCount() = %d, want 6", got)
	}
	if got := table.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() = %d, want every admission committed", got)
	}
	if got := table.FingerprintCount(); got != 6 {
		t.Fatalf("FingerprintCount() = %d, want 6", got)
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want the admissions to leave the revision at 0", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

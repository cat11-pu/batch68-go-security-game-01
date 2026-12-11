package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-password-pepper-migration"
)

func testQueueLimits() impl.QueueLimits {
	return impl.QueueLimits{
		MaxAccounts:    8,
		MaxGenerations: 3,
		BatchSize:      2,
		QueueWatermark: 6,
		ScanBudget:     3,
		LeaseTicks:     4,
		BaseCost:       10,
	}
}

func enrollTestCredential(t *testing.T, q *impl.RehashQueue, account, password string) impl.CredentialView {
	t.Helper()
	view, err := q.Enroll(account, password)
	if err != nil {
		t.Fatalf("Enroll(%q): %v", account, err)
	}
	return view
}

func seedTestCredential(t *testing.T, q *impl.RehashQueue, account, password string, gen uint64) impl.CredentialView {
	t.Helper()
	view, err := q.SeedStale(account, password, gen)
	if err != nil {
		t.Fatalf("SeedStale(%q,%d): %v", account, gen, err)
	}
	return view
}

func TestApplyLimitsAdoptsQueueBounds(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	if got := q.Limits(); got != testQueueLimits() {
		t.Fatalf("Limits() = %+v, want %+v", got, testQueueLimits())
	}
	next := impl.QueueLimits{
		MaxAccounts:    16,
		MaxGenerations: 4,
		BatchSize:      3,
		QueueWatermark: 9,
		ScanBudget:     5,
		LeaseTicks:     6,
		BaseCost:       10,
	}
	if err := q.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := q.Limits(); got != next {
		t.Fatalf("Limits() after ApplyLimits = %+v, want %+v", got, next)
	}
	if stats := q.Stats(); stats.Accounts != 0 || stats.Queued != 0 || stats.Batches != 0 || stats.Generations != 1 {
		t.Fatalf("Stats() = %+v, want an empty queue with one generation", stats)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	cases := []impl.QueueLimits{
		{MaxAccounts: 0, MaxGenerations: 3, BatchSize: 2, QueueWatermark: 6, ScanBudget: 3, LeaseTicks: 4, BaseCost: 10},
		{MaxAccounts: 8, MaxGenerations: 0, BatchSize: 2, QueueWatermark: 6, ScanBudget: 3, LeaseTicks: 4, BaseCost: 10},
		{MaxAccounts: 8, MaxGenerations: 3, BatchSize: 0, QueueWatermark: 6, ScanBudget: 3, LeaseTicks: 4, BaseCost: 10},
		{MaxAccounts: 8, MaxGenerations: 3, BatchSize: 2, QueueWatermark: 0, ScanBudget: 3, LeaseTicks: 4, BaseCost: 10},
		{MaxAccounts: 8, MaxGenerations: 3, BatchSize: 2, QueueWatermark: 6, ScanBudget: 0, LeaseTicks: 4, BaseCost: 10},
		{MaxAccounts: 8, MaxGenerations: 3, BatchSize: 2, QueueWatermark: 6, ScanBudget: 3, LeaseTicks: 0, BaseCost: 10},
		{MaxAccounts: 8, MaxGenerations: 3, BatchSize: 2, QueueWatermark: 6, ScanBudget: 3, LeaseTicks: 4, BaseCost: 0},
	}
	for i, limits := range cases {
		if err := q.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := q.Limits(); got != testQueueLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestNewQueueStartsActiveGeneration(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	gens := q.Generations()
	if len(gens) != 1 {
		t.Fatalf("Generations() = %+v, want exactly one generation", gens)
	}
	if gens[0].Generation != 1 || gens[0].State != impl.GenerationActive || gens[0].Cost != testQueueLimits().BaseCost {
		t.Fatalf("first generation = %+v, want the active base generation", gens[0])
	}
	if count := q.GenerationCount(); count != 1 {
		t.Fatalf("GenerationCount() = %d, want 1", count)
	}
	if view, ok := q.Generation(1); !ok || view.State != impl.GenerationActive {
		t.Fatalf("Generation(1) = %+v/%v, want the active generation", view, ok)
	}
	if stats := q.Stats(); stats.Accounts != 0 || stats.Queued != 0 || stats.Generations != 1 || stats.Batches != 0 {
		t.Fatalf("Stats() = %+v, want an empty fresh queue", stats)
	}
	if seq := q.Sequence(); seq != 0 {
		t.Fatalf("Sequence() = %d, want 0", seq)
	}
	if sc := q.Scans(); sc != 0 {
		t.Fatalf("Scans() = %d, want 0", sc)
	}
}

func TestEnrollBindsCredentialToActiveGeneration(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	view := enrollTestCredential(t, q, "alice", "secret")
	if view.Account != "alice" || view.Generation != 1 || view.Cost != testQueueLimits().BaseCost || view.State != impl.CredentialCurrent {
		t.Fatalf("Enroll = %+v, want a current credential at the base generation", view)
	}
	stored, ok := q.Account("alice")
	if !ok || stored != view {
		t.Fatalf("Account = %+v/%v, want the enrolled credential", stored, ok)
	}
	if gen, ok := q.AccountGeneration("alice"); !ok || gen != 1 {
		t.Fatalf("AccountGeneration = %d/%v, want 1/true", gen, ok)
	}
	if count := q.AccountCount(); count != 1 {
		t.Fatalf("AccountCount() = %d, want 1", count)
	}
	if stats := q.Stats(); stats.Accounts != 1 || stats.Queued != 0 || stats.Rehashed != 0 {
		t.Fatalf("Stats() = %+v, want one credential and no rehash", stats)
	}
}

func TestActivateGenerationEnqueuesStaleCredentials(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	enrollTestCredential(t, q, "alice", "secret")
	enrollTestCredential(t, q, "bob", "hunter2")
	gen, err := q.ActivateGeneration(12)
	if err != nil {
		t.Fatalf("ActivateGeneration: %v", err)
	}
	if gen.Generation != 2 || gen.Cost != 12 || gen.State != impl.GenerationActive {
		t.Fatalf("ActivateGeneration = %+v, want the active generation two at cost 12", gen)
	}
	if gen.Queued != 2 {
		t.Fatalf("ActivateGeneration queued %d credentials, want 2", gen.Queued)
	}
	old, ok := q.Generation(1)
	if !ok || old.State != impl.GenerationDraining {
		t.Fatalf("Generation(1) = %+v/%v, want the draining generation", old, ok)
	}
	if depth := q.QueueDepth(); depth != 2 {
		t.Fatalf("QueueDepth() = %d, want 2", depth)
	}
	view, ok := q.Account("alice")
	if !ok || view.Generation != 1 || view.State != impl.CredentialStale {
		t.Fatalf("Account = %+v/%v, want a stale generation-one credential", view, ok)
	}
	if stats := q.Stats(); stats.Generations != 2 || stats.Queued != 2 || stats.Rehashed != 0 {
		t.Fatalf("Stats() = %+v, want two generations and two queued credentials", stats)
	}
}

func TestClaimAndCompleteBatchPromotesTargets(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	enrollTestCredential(t, q, "alice", "secret")
	enrollTestCredential(t, q, "bob", "hunter2")
	if _, err := q.ActivateGeneration(12); err != nil {
		t.Fatalf("ActivateGeneration: %v", err)
	}
	batch, err := q.ClaimBatch()
	if err != nil {
		t.Fatalf("ClaimBatch: %v", err)
	}
	if batch.ID == 0 || batch.Generation != 2 || batch.State != impl.BatchLeased {
		t.Fatalf("ClaimBatch = %+v, want a live lease for generation two", batch)
	}
	if len(batch.Targets) != 2 {
		t.Fatalf("ClaimBatch targets = %v, want two credentials", batch.Targets)
	}
	if batch.Scanned < 1 || batch.Scanned > testQueueLimits().ScanBudget {
		t.Fatalf("ClaimBatch scanned %d entries, want 1..%d", batch.Scanned, testQueueLimits().ScanBudget)
	}
	if batch.LeaseUntil <= 0 {
		t.Fatalf("ClaimBatch lease expires at %d, want a positive tick", batch.LeaseUntil)
	}
	if depth := q.QueueDepth(); depth != 0 {
		t.Fatalf("QueueDepth() = %d after a claim, want 0", depth)
	}
	result, err := q.CompleteBatch(batch.ID)
	if err != nil {
		t.Fatalf("CompleteBatch: %v", err)
	}
	if result.BatchID != batch.ID || result.Generation != 2 || result.Rehashed != 2 {
		t.Fatalf("CompleteBatch = %+v, want two credentials promoted to generation two", result)
	}
	view, ok := q.Account("alice")
	if !ok || view.Generation != 2 || view.Cost != 12 || view.State != impl.CredentialCurrent {
		t.Fatalf("Account after the batch = %+v/%v, want the active generation", view, ok)
	}
	if stats := q.Stats(); stats.Completed != 1 || stats.Rehashed != 2 || stats.Batches != 1 {
		t.Fatalf("Stats() = %+v, want one completed batch and two rehashes", stats)
	}
}

func TestLoginLazilyPromotesStaleCredential(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	stale := seedTestCredential(t, q, "alice", "secret", 1)
	if stale.Generation != 1 || stale.State != impl.CredentialStale {
		t.Fatalf("SeedStale = %+v, want a stale generation-one credential", stale)
	}
	if _, err := q.ActivateGeneration(12); err != nil {
		t.Fatalf("ActivateGeneration: %v", err)
	}
	if depth := q.QueueDepth(); depth != 1 {
		t.Fatalf("QueueDepth() = %d, want the stale credential queued", depth)
	}
	outcome, err := q.Login("alice", "secret")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !outcome.Rehashed || outcome.Account != "alice" || outcome.Generation != 2 {
		t.Fatalf("Login = %+v, want a lazy promotion to generation two", outcome)
	}
	if depth := q.QueueDepth(); depth != 0 {
		t.Fatalf("QueueDepth() = %d after a lazy promotion, want 0", depth)
	}
	view, ok := q.Account("alice")
	if !ok || view.Generation != 2 || view.State != impl.CredentialCurrent {
		t.Fatalf("Account = %+v/%v, want the promoted credential", view, ok)
	}
	again, err := q.Login("alice", "secret")
	if err != nil {
		t.Fatalf("second Login: %v", err)
	}
	if again.Rehashed || again.Generation != 2 {
		t.Fatalf("second Login = %+v, want a plain login at generation two", again)
	}
	if stats := q.Stats(); stats.Logins != 2 || stats.Rehashed != 1 {
		t.Fatalf("Stats() = %+v, want two logins and one rehash", stats)
	}
}

func TestEnrollRejectsInvalidAndDuplicateCredentials(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	if _, err := q.Enroll("", "secret"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty account error = %v, want ErrInvalidArgument", err)
	}
	if _, err := q.Enroll("alice", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty password error = %v, want ErrInvalidArgument", err)
	}
	if _, err := q.SeedStale("bob", "secret", 9); !errors.Is(err, impl.ErrGenerationUnknown) {
		t.Fatalf("stale credential on an unknown generation = %v, want ErrGenerationUnknown", err)
	}
	enrollTestCredential(t, q, "alice", "secret")
	if _, err := q.Enroll("alice", "other"); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate account error = %v, want ErrAccountExists", err)
	}
	if _, err := q.SeedStale("alice", "other", 1); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("seeding an existing account = %v, want ErrAccountExists", err)
	}
	if count := q.AccountCount(); count != 1 {
		t.Fatalf("AccountCount() = %d, want the single enrolled credential", count)
	}
	if stats := q.Stats(); stats.Accounts != 1 || stats.Queued != 0 {
		t.Fatalf("Stats() = %+v, want one credential and no queue entry", stats)
	}
}

func TestClaimRejectsEmptyQueueAndExpiredLease(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	if _, err := q.ClaimBatch(); !errors.Is(err, impl.ErrQueueEmpty) {
		t.Fatalf("claim on an empty queue = %v, want ErrQueueEmpty", err)
	}
	enrollTestCredential(t, q, "alice", "secret")
	if _, err := q.ActivateGeneration(12); err != nil {
		t.Fatalf("ActivateGeneration: %v", err)
	}
	batch, err := q.ClaimBatch()
	if err != nil {
		t.Fatalf("ClaimBatch: %v", err)
	}
	if err := q.AdvanceTick(testQueueLimits().LeaseTicks + 1); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	if _, err := q.CompleteBatch(batch.ID); !errors.Is(err, impl.ErrBatchExpired) {
		t.Fatalf("completion of an expired lease = %v, want ErrBatchExpired", err)
	}
	if depth := q.QueueDepth(); depth != 1 {
		t.Fatalf("QueueDepth() = %d after the lease expired, want the target back in the queue", depth)
	}
	if _, err := q.AbortBatch(batch.ID); !errors.Is(err, impl.ErrBatchExpired) {
		t.Fatalf("abort of an expired lease = %v, want ErrBatchExpired", err)
	}
}

func TestCompleteRejectsUnknownBatchAndRetiredGeneration(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	if _, err := q.CompleteBatch(99); !errors.Is(err, impl.ErrBatchUnknown) {
		t.Fatalf("completion of an unknown batch = %v, want ErrBatchUnknown", err)
	}
	enrollTestCredential(t, q, "alice", "secret")
	if _, err := q.ActivateGeneration(12); err != nil {
		t.Fatalf("ActivateGeneration: %v", err)
	}
	batch, err := q.ClaimBatch()
	if err != nil {
		t.Fatalf("ClaimBatch: %v", err)
	}
	if err := q.RetireGeneration(1); err != nil {
		t.Fatalf("RetireGeneration: %v", err)
	}
	if _, err := q.CompleteBatch(batch.ID); !errors.Is(err, impl.ErrGenerationRetired) {
		t.Fatalf("completion against a retired generation = %v, want ErrGenerationRetired", err)
	}
	view, ok := q.Generation(1)
	if !ok || view.State != impl.GenerationRetired {
		t.Fatalf("Generation(1) = %+v/%v, want the retired generation", view, ok)
	}
}

func TestEnqueueRejectsUnknownAndRetiredGeneration(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	if _, err := q.EnqueueStale(9); !errors.Is(err, impl.ErrGenerationUnknown) {
		t.Fatalf("enqueue for an unknown generation = %v, want ErrGenerationUnknown", err)
	}
	if n, err := q.EnqueueStale(1); err != nil || n != 0 {
		t.Fatalf("EnqueueStale(1) on a current generation = %d/%v, want 0/nil", n, err)
	}
	enrollTestCredential(t, q, "alice", "secret")
	if _, err := q.ActivateGeneration(12); err != nil {
		t.Fatalf("ActivateGeneration: %v", err)
	}
	if err := q.RetireGeneration(1); err != nil {
		t.Fatalf("RetireGeneration: %v", err)
	}
	if _, err := q.EnqueueStale(1); !errors.Is(err, impl.ErrGenerationRetired) {
		t.Fatalf("enqueue for a retired generation = %v, want ErrGenerationRetired", err)
	}
	if depth := q.QueueDepth(); depth != 0 {
		t.Fatalf("QueueDepth() = %d after retirement, want the retired targets dropped", depth)
	}
	view, ok := q.Account("alice")
	if !ok || view.Generation != 1 || view.State != impl.CredentialStale {
		t.Fatalf("Account = %+v/%v, want the stale credential preserved", view, ok)
	}
	if _, err := q.Login("alice", "secret"); !errors.Is(err, impl.ErrGenerationRetired) {
		t.Fatalf("login against a retired generation = %v, want ErrGenerationRetired", err)
	}
}

func TestAccountCapEnforced(t *testing.T) {
	limits := testQueueLimits()
	limits.MaxAccounts = 2
	q := impl.NewRehashQueue(limits)
	enrollTestCredential(t, q, "alice", "secret")
	enrollTestCredential(t, q, "bob", "hunter2")
	if _, err := q.Enroll("carol", "s3cret"); !errors.Is(err, impl.ErrAccountCap) {
		t.Fatalf("enrollment over the account cap = %v, want ErrAccountCap", err)
	}
	if count := q.AccountCount(); count != 2 {
		t.Fatalf("AccountCount() = %d, want 2", count)
	}
	if stats := q.Stats(); stats.Accounts != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two credentials and one rejection", stats)
	}
}

func TestQueueWatermarkEnforcedAndReleased(t *testing.T) {
	limits := testQueueLimits()
	limits.MaxAccounts = 4
	limits.QueueWatermark = 2
	limits.BatchSize = 2
	q := impl.NewRehashQueue(limits)
	for _, account := range []string{"a", "b", "c", "d"} {
		enrollTestCredential(t, q, account, "secret")
	}
	gen, err := q.ActivateGeneration(12)
	if err != nil {
		t.Fatalf("ActivateGeneration: %v", err)
	}
	if gen.Queued != 2 {
		t.Fatalf("ActivateGeneration queued %d credentials, want the watermark of 2", gen.Queued)
	}
	if depth := q.QueueDepth(); depth != 2 {
		t.Fatalf("QueueDepth() = %d, want the watermark of 2", depth)
	}
	if _, err := q.EnqueueStale(1); !errors.Is(err, impl.ErrQueueWatermark) {
		t.Fatalf("enqueue over the watermark = %v, want ErrQueueWatermark", err)
	}
	batch, err := q.ClaimBatch()
	if err != nil {
		t.Fatalf("ClaimBatch: %v", err)
	}
	if len(batch.Targets) != 2 {
		t.Fatalf("ClaimBatch targets = %v, want two credentials", batch.Targets)
	}
	if depth := q.QueueDepth(); depth != 0 {
		t.Fatalf("QueueDepth() = %d after the claim, want 0", depth)
	}
	n, err := q.EnqueueStale(1)
	if err != nil || n != 2 {
		t.Fatalf("EnqueueStale after the claim = %d/%v, want 2/nil", n, err)
	}
	if depth := q.QueueDepth(); depth != 2 {
		t.Fatalf("QueueDepth() = %d after the refill, want 2", depth)
	}
}

func TestExportResumeKeepsQueueAndLeases(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	enrollTestCredential(t, q, "alice", "secret")
	enrollTestCredential(t, q, "bob", "hunter2")
	if _, err := q.ActivateGeneration(12); err != nil {
		t.Fatalf("ActivateGeneration: %v", err)
	}
	batch, err := q.ClaimBatch()
	if err != nil {
		t.Fatalf("ClaimBatch: %v", err)
	}
	data, err := q.ExportQueue()
	if err != nil {
		t.Fatalf("ExportQueue: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportQueue returned an empty payload")
	}
	target := impl.NewRehashQueue(impl.QueueLimits{
		MaxAccounts:    1,
		MaxGenerations: 1,
		BatchSize:      1,
		QueueWatermark: 1,
		ScanBudget:     1,
		LeaseTicks:     1,
		BaseCost:       1,
	})
	if err := target.LoadQueue(data); err != nil {
		t.Fatalf("LoadQueue: %v", err)
	}
	if got := target.Limits(); got != testQueueLimits() {
		t.Fatalf("Limits() after LoadQueue = %+v, want %+v", got, testQueueLimits())
	}
	if count := target.AccountCount(); count != 2 {
		t.Fatalf("AccountCount() = %d after LoadQueue, want 2", count)
	}
	if count := target.GenerationCount(); count != 2 {
		t.Fatalf("GenerationCount() = %d after LoadQueue, want 2", count)
	}
	if count := target.BatchCount(); count != 1 {
		t.Fatalf("BatchCount() = %d after LoadQueue, want the leased batch preserved", count)
	}
	if depth := target.QueueDepth(); depth != 0 {
		t.Fatalf("QueueDepth() = %d after LoadQueue, want the leased targets kept out of the queue", depth)
	}
	if err := target.AdvanceTick(testQueueLimits().LeaseTicks + 1); err != nil {
		t.Fatalf("AdvanceTick after LoadQueue: %v", err)
	}
	if depth := target.QueueDepth(); depth != 2 {
		t.Fatalf("QueueDepth() = %d after the loaded lease expired, want 2", depth)
	}
	if _, err := target.CompleteBatch(batch.ID); !errors.Is(err, impl.ErrBatchExpired) {
		t.Fatalf("completion after the loaded lease expired = %v, want ErrBatchExpired", err)
	}
	outcome, err := target.Login("alice", "secret")
	if err != nil {
		t.Fatalf("Login after LoadQueue: %v", err)
	}
	if !outcome.Rehashed || outcome.Generation != 2 {
		t.Fatalf("Login after LoadQueue = %+v, want the lazy promotion to generation two", outcome)
	}
}

func TestLoadQueueRejectsMalformedPayload(t *testing.T) {
	q := impl.NewRehashQueue(testQueueLimits())
	enrollTestCredential(t, q, "alice", "secret")
	data, err := q.ExportQueue()
	if err != nil {
		t.Fatalf("ExportQueue: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-rehash-queue"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := q.LoadQueue(payload); !errors.Is(err, impl.ErrBadPayload) {
			t.Fatalf("LoadQueue(payload %d) = %v, want ErrBadPayload", i, err)
		}
		if view, ok := q.Account("alice"); !ok || view.Generation != 1 {
			t.Fatalf("Account after rejected payload %d = %+v/%v, want the untouched credential", i, view, ok)
		}
	}
}

func TestConcurrentLoginsOnDistinctAccounts(t *testing.T) {
	limits := testQueueLimits()
	limits.MaxAccounts = 16
	q := impl.NewRehashQueue(limits)
	const workers = 8
	for i := 0; i < workers; i++ {
		enrollTestCredential(t, q, fmt.Sprintf("user-%02d", i), "secret")
	}
	if _, err := q.ActivateGeneration(12); err != nil {
		t.Fatalf("ActivateGeneration: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	outcomes := make([]impl.LoginOutcome, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			outcomes[i], errs[i] = q.Login(fmt.Sprintf("user-%02d", i), "secret")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("login %d failed: %v", i, err)
		}
		if !outcomes[i].Rehashed || outcomes[i].Generation != 2 {
			t.Fatalf("login %d = %+v, want a promotion to generation two", i, outcomes[i])
		}
	}
	if stats := q.Stats(); stats.Logins != workers || stats.Rehashed != workers || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want %d promoted logins and no rejection", stats, workers)
	}
	if depth := q.QueueDepth(); depth != 0 {
		t.Fatalf("QueueDepth() = %d, want every queued credential promoted", depth)
	}
}

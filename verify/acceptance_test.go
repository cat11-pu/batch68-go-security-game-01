package main

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch68-go-safety-auth-06"
)

// TestReportedSymptomStories runs the four defect narratives from the task
// brief and requires every symptom to be fixed by the unified judgment.
func TestReportedSymptomStories(t *testing.T) {
	report, err := RunStories()
	if err != nil {
		t.Fatalf("RunStories failed: %v", err)
	}
	t.Logf("\n%s", report.Table)
	if !report.Pass {
		for _, check := range report.Checks {
			if !check.Fixed {
				t.Errorf("story %s not fixed", check.ID)
			}
		}
		t.Fatalf("reported symptom reproduction has unfixed stories")
	}
}

// TestEmptyAndMalformedBoundaries exercises null/empty/garbage inputs that
// must return classified errors instead of panicking.
func TestEmptyAndMalformedBoundaries(t *testing.T) {
	ledger := impl.NewHttpDigestNonceLedger(standardConfig())

	for name, data := range map[string][]byte{
		"nil":         nil,
		"garbage":     []byte("not a snapshot"),
		"empty-json":  []byte("{}"),
		"wrong-magic": []byte(`{"magic":"nope","version":1}`),
		"bad-version": []byte(`{"magic":"gsb-batch68-go-safety-auth-06/http-digest-nonce-ledger","version":99}`),
		"truncated":   []byte(`{"magic":"gsb-batch68-go-safety-auth-06/http-digest-nonce-ledger","version":1,"users":`),
	} {
		if err := ledger.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%s) error=%v, want ErrBadSnapshot", name, err)
		}
	}

	if err := ledger.RegisterSecret("", "pw"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank username register error=%v", err)
	}
	if err := ledger.RegisterSecret("alice", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank password register error=%v", err)
	}
	if _, err := ledger.IssueChallenge("", "/api"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank username issue error=%v", err)
	}
	if _, err := ledger.IssueChallenge("alice", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target issue error=%v", err)
	}
	if err := ledger.SetTick(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative tick error=%v", err)
	}

	if _, err := ledger.Authorize(impl.DigestHeader{}); !errors.Is(err, impl.ErrCredentialMissing) {
		t.Fatalf("empty header error=%v, want ErrCredentialMissing", err)
	}
	if err := ledger.RegisterSecret("alice", "secret"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := ledger.Authorize(impl.DigestHeader{Username: "alice"}); !errors.Is(err, impl.ErrNonceUnknown) {
		t.Fatalf("empty nonce header error=%v, want ErrNonceUnknown", err)
	}

	challenge, err := ledger.IssueChallenge("alice", "/api")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	binaryHeader := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "binary-cnonce")
	binaryHeader.Response = strings.Repeat("\xff\xfe", 32)
	if _, err := ledger.Authorize(binaryHeader); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("binary response error=%v, want ErrDigestMismatch (no panic)", err)
	}

	emptySnapshot, err := impl.NewHttpDigestNonceLedger(standardConfig()).Snapshot()
	if err != nil {
		t.Fatalf("empty snapshot: %v", err)
	}
	restored := impl.NewHttpDigestNonceLedger(standardConfig())
	if err := restored.Restore(emptySnapshot); err != nil {
		t.Fatalf("restore empty snapshot: %v", err)
	}
	if restored.Stats().Issued != 0 || restored.Tick() != 0 || restored.Generation() != 1 {
		t.Fatalf("restored empty ledger state unexpected: stats=%+v tick=%d gen=%d", restored.Stats(), restored.Tick(), restored.Generation())
	}
}

// TestSnapshotConcurrentWithAuthorize interleaves authorization traffic with
// snapshots, self-restores and read accessors under the race detector.
func TestSnapshotConcurrentWithAuthorize(t *testing.T) {
	ledger := impl.NewHttpDigestNonceLedger(highFailureConfig())
	mustRegister(nil, ledger, "alice", "secret")
	challenge, err := ledger.IssueChallenge("alice", "/api")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	var (
		wg         sync.WaitGroup
		countAlloc atomic.Uint64
		badMu      sync.Mutex
		badReasons []string
	)
	noteBad := func(format string, args ...any) {
		badMu.Lock()
		defer badMu.Unlock()
		if len(badReasons) < 20 {
			badReasons = append(badReasons, fmt.Sprintf(format, args...))
		}
	}

	for worker := 0; worker < 6; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				count := countAlloc.Add(1)
				header := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", count,
					fmt.Sprintf("edge-%d-%d", worker, i))
				result, authErr := ledger.Authorize(header)
				switch {
				case authErr == nil && result.Authorized:
				case errors.Is(authErr, impl.ErrCounterReplay):
				case errors.Is(authErr, impl.ErrCounterBudget):
				default:
					noteBad("authorize worker=%d i=%d: %v", worker, i, authErr)
				}
			}
		}(worker)
	}

	for reader := 0; reader < 2; reader++ {
		wg.Add(1)
		go func(reader int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				if _, err := ledger.Snapshot(); err != nil {
					noteBad("snapshot reader=%d i=%d: %v", reader, i, err)
				}
				_ = ledger.Stats()
				_, _ = ledger.CounterState("alice", challenge.Nonce)
				_ = ledger.FailureCount("alice")
				_ = ledger.Tick()
				_ = ledger.Generation()
			}
		}(reader)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 12; i++ {
			data, err := ledger.Snapshot()
			if err != nil {
				noteBad("restore snapshot: %v", err)
				return
			}
			if err := ledger.Restore(data); err != nil {
				noteBad("restore apply i=%d: %v", i, err)
			}
		}
	}()

	wg.Wait()

	if len(badReasons) != 0 {
		t.Fatalf("concurrent snapshot/authorize unexpected errors: %v", badReasons)
	}
	finalChallenge, err := ledger.IssueChallenge("alice", "/api")
	if err != nil {
		t.Fatalf("final issue after interleaving: %v", err)
	}
	good := answerHeader(finalChallenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "post-interleave")
	if result, err := ledger.Authorize(good); err != nil || !result.Authorized {
		t.Fatalf("final authorization after interleaving failed: err=%v result=%+v", err, result)
	}
}

// TestFace1OperationBudget enforces acceptance face one on the real unified
// path: one successful answer bills exactly two operations (one digest
// verification and one atomic counter advance), with an ordered step trace.
func TestFace1OperationBudgetWithStepCount(t *testing.T) {
	report, err := RunFace1(nil)
	if err != nil {
		t.Fatalf("RunFace1 failed: %v", err)
	}
	t.Logf("\n%s", report.StepTable)

	if report.BilledTotal > report.ThresholdMaxOperations {
		t.Fatalf("billed operations=%d exceeds threshold %d", report.BilledTotal, report.ThresholdMaxOperations)
	}
	if report.BilledTotal != 2 {
		t.Fatalf("billed operations=%d, want exactly 2 (digest-verify + counter-advance)", report.BilledTotal)
	}

	var billedStages []string
	for _, step := range report.Steps {
		if step.BilledOperations > 0 {
			billedStages = append(billedStages, step.Stage)
		}
	}
	if len(billedStages) != 2 || billedStages[0] != "digest-verify" || billedStages[1] != "counter-advance" {
		t.Fatalf("billed stages=%v, want [digest-verify counter-advance]", billedStages)
	}
	if report.ReplayReason != "ErrCounterReplay" {
		t.Fatalf("identical replay reason=%s, want ErrCounterReplay", report.ReplayReason)
	}
	if report.ReplayBilledOperations != 0 {
		t.Fatalf("rejected replay billed %d operations, want 0 (counter gate short-circuits)", report.ReplayBilledOperations)
	}
}

// TestFace2TenThousandSamplesZeroAllowance enforces acceptance face two:
// 10,000 replay/rollback/out-of-bounds/downgrade/expiry/boundary samples must
// all be rejected with the precise sentinel and zero allowances.
func TestFace2TenThousandSamplesZeroAllowance(t *testing.T) {
	report, err := RunFace2(20261209, nil)
	if err != nil {
		t.Fatalf("RunFace2 failed: %v", err)
	}
	t.Logf("face2 samples=%d matched=%d allowances=%d rate=%.6f elapsed=%dms pass=%v",
		report.SampleTotal, report.MatchedExpected, report.Allowances, report.OverallRejectRate, report.ElapsedMS, report.Pass)
	for _, category := range report.Categories {
		t.Logf("  %-28s n=%5d matched=%5d allow=%d rate=%.4f breakdown=%v",
			category.Category, category.Samples, category.MatchedExpected, category.Allowances,
			category.RejectionRate, category.Breakdown)
		for _, mismatch := range category.FirstMismatches {
			t.Logf("    unexpected: %s", mismatch)
		}
	}
	for _, check := range report.FunctionalChecks {
		t.Logf("  functional: %s", check)
	}

	if report.SampleTotal != 10000 {
		t.Fatalf("sample total=%d, want 10000", report.SampleTotal)
	}
	if report.Allowances != 0 {
		t.Fatalf("allowances=%d, want 0", report.Allowances)
	}
	if report.MatchedExpected != report.SampleTotal {
		t.Fatalf("classified-matched=%d/%d", report.MatchedExpected, report.SampleTotal)
	}
	if !report.Pass {
		t.Fatalf("face2 acceptance failed")
	}
}

// TestStressConcurrentStability runs the concurrent race/advance/attack mix
// and checks single-winner counts, exact authorization counts and no goroutine
// leak beyond scheduler noise.
func TestStressConcurrentStability(t *testing.T) {
	report, err := RunStress(StressConfig{
		Workers:              16,
		Challenges:           16,
		SequencePerChallenge: 8,
		AttackRequests:       4000,
		Seed:                 42,
	})
	if err != nil {
		t.Fatalf("RunStress failed: %v", err)
	}
	t.Logf("stress total=%d authorized=%d replay=%d budget=%d policy=%d unexpected=%d",
		report.TotalRequests, report.Authorized, report.Replay, report.CounterBudget, report.PolicyRejections, report.UnexpectedErrors)
	t.Logf("stress phase1 winners=%d/16; latency p50=%dns p95=%dns p99=%dns; goroutines %d->%d; pass=%v",
		report.Phase1WinnerPerNonce, report.LatencyP50NS, report.LatencyP95NS, report.LatencyP99NS,
		report.GoroutinesBefore, report.GoroutinesAfter, report.Pass)
	for _, sample := range report.UnexpectedSamples {
		t.Logf("  unexpected: %s", sample)
	}
	if !report.Pass {
		wantAuthorized := int64(16 * (1 + 8))
		t.Fatalf("stress pass=false unexpected=%d authorized=%d want %d phase1Winners=%d want 16",
			report.UnexpectedErrors, report.Authorized, wantAuthorized, report.Phase1WinnerPerNonce)
	}
}

// TestGenerationRotationAndFailureReset exercises generation rotation,
// old-nonce validity until expiry and the admin failure reset path.
func TestGenerationRotationAndFailureReset(t *testing.T) {
	cfg := standardConfig()
	ledger := impl.NewHttpDigestNonceLedger(cfg)
	if ledger.Generation() != 1 {
		t.Fatalf("initial generation=%d, want 1", ledger.Generation())
	}
	if err := ledger.RotateGeneration("signing-key-gen-2"); err != nil {
		t.Fatalf("RotateGeneration: %v", err)
	}
	if ledger.Generation() != 2 {
		t.Fatalf("generation after rotate=%d, want 2", ledger.Generation())
	}
	if err := ledger.RotateGeneration(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty rotation secret error=%v, want ErrInvalidRequest", err)
	}

	if err := ledger.RegisterSecret("alice", "secret"); err != nil {
		t.Fatalf("RegisterSecret: %v", err)
	}
	oldChallenge, err := ledger.IssueChallenge("alice", "/api")
	if err != nil {
		t.Fatalf("IssueChallenge: %v", err)
	}
	if oldChallenge.Generation != 2 {
		t.Fatalf("challenge generation=%d, want 2", oldChallenge.Generation)
	}
	if err := ledger.RotateGeneration("signing-key-gen-3"); err != nil {
		t.Fatalf("second RotateGeneration: %v", err)
	}
	newChallenge, err := ledger.IssueChallenge("alice", "/api")
	if err != nil {
		t.Fatalf("IssueChallenge after rotation: %v", err)
	}
	if newChallenge.Generation != 3 {
		t.Fatalf("new challenge generation=%d, want 3", newChallenge.Generation)
	}

	oldHeader := answerHeader(oldChallenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "old-gen-cnonce")
	if result, err := ledger.Authorize(oldHeader); err != nil || !result.Authorized {
		t.Fatalf("old-generation nonce must stay valid until expiry: err=%v result=%+v", err, result)
	}

	lockedCfg := standardConfig()
	lockedCfg.MaxFailures = 2
	locked := impl.NewHttpDigestNonceLedger(lockedCfg)
	mustRegister(nil, locked, "alice", "secret")
	challenge := mustIssue(t, locked, "alice", "/api")
	for attempt := 0; attempt < 2; attempt++ {
		wrong := answerHeader(challenge, "alice", "wrong", "GET", "/api", "SHA-256", uint64(attempt+1), "bad-"+string(rune('a'+attempt)))
		result, err := locked.Authorize(wrong)
		if !errors.Is(err, impl.ErrDigestMismatch) {
			t.Fatalf("attempt %d error=%v, want ErrDigestMismatch", attempt, err)
		}
		challenge = result.Challenge
	}
	valid := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 3, "after-lock-cnonce")
	if _, err := locked.Authorize(valid); !errors.Is(err, impl.ErrTooManyFailures) {
		t.Fatalf("locked user error=%v, want ErrTooManyFailures", err)
	}
	if err := locked.ResetFailures("alice"); err != nil {
		t.Fatalf("ResetFailures: %v", err)
	}
	recovered := mustIssue(t, locked, "alice", "/api")
	good := answerHeader(recovered, "alice", "secret", "GET", "/api", "SHA-256", 1, "reset-cnonce")
	if result, err := locked.Authorize(good); err != nil || !result.Authorized {
		t.Fatalf("authorized after ResetFailures: err=%v result=%+v", err, result)
	}
	if err := locked.ResetFailures("ghost"); !errors.Is(err, impl.ErrCredentialMissing) {
		t.Fatalf("ResetFailures unknown user error=%v, want ErrCredentialMissing", err)
	}
}

func mustIssue(t *testing.T, ledger *impl.HttpDigestNonceLedger, user, target string) impl.DigestChallenge {
	t.Helper()
	challenge, err := ledger.IssueChallenge(user, target)
	if err != nil {
		t.Fatalf("IssueChallenge: %v", err)
	}
	return challenge
}

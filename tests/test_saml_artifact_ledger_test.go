package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-saml-artifact-ledger"
)

func testArtifactConfig() impl.Config {
	return impl.Config{
		MaxArtifacts:  8,
		ArtifactTTL:   100,
		BatchLimit:    8,
		MaxRetained:   8,
		ByteBudget:    4096,
		MaxPerSubject: 4,
	}
}

func issueArtifact(t *testing.T, ledger *impl.ArtifactLedger, artifact, subject string, at uint64) {
	t.Helper()
	if err := ledger.Issue(artifact, subject, at); err != nil {
		t.Fatalf("Issue(%q, %q, %d) failed: %v", artifact, subject, at, err)
	}
}

func redeemArtifact(t *testing.T, ledger *impl.ArtifactLedger, artifact string, at uint64) impl.RedeemVerdict {
	t.Helper()
	verdict, err := ledger.Redeem(artifact, at)
	if err != nil {
		t.Fatalf("Redeem(%q, %d) failed: %v", artifact, at, err)
	}
	return verdict
}

func TestArtifactLedgerRejectsInvalidConfiguration(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	zeroArtifacts := testArtifactConfig()
	zeroArtifacts.MaxArtifacts = 0
	if err := ledger.Configure(zeroArtifacts); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero artifact limit error = %v, want ErrInvalidArgument", err)
	}
	zeroTTL := testArtifactConfig()
	zeroTTL.ArtifactTTL = 0
	if err := ledger.Configure(zeroTTL); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero artifact window error = %v, want ErrInvalidArgument", err)
	}
	zeroSubject := testArtifactConfig()
	zeroSubject.MaxPerSubject = 0
	if err := ledger.Configure(zeroSubject); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero subject limit error = %v, want ErrInvalidArgument", err)
	}
	good := testArtifactConfig()
	good.MaxPerSubject = 5
	if err := ledger.Configure(good); err != nil {
		t.Fatalf("Configure(good) failed: %v", err)
	}
	if cfg := ledger.Config(); cfg.MaxPerSubject != 5 {
		t.Fatalf("subject limit = %d, want 5", cfg.MaxPerSubject)
	}
}

func TestArtifactLedgerReportsConfiguredBounds(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	cfg := ledger.Config()
	if cfg.MaxArtifacts != 8 || cfg.ArtifactTTL != 100 || cfg.MaxPerSubject != 4 {
		t.Fatalf("config bounds = %+v, want 8 artifacts, 100 ticks and 4 per subject", cfg)
	}
	if cfg.BatchLimit != 8 || cfg.MaxRetained != 8 || cfg.ByteBudget != 4096 {
		t.Fatalf("config limits = %+v, want 8/8/4096", cfg)
	}
	if budget := ledger.ByteLimit(); budget != 4096 {
		t.Fatalf("byte limit = %d, want 4096", budget)
	}
	if generation := ledger.Generation(); generation != 1 {
		t.Fatalf("generation = %d, want 1", generation)
	}
	if artifacts := ledger.Artifacts(); len(artifacts) != 0 {
		t.Fatalf("artifacts = %v, want none", artifacts)
	}
	if live := ledger.Live(); live != 0 {
		t.Fatalf("live artifacts = %d, want 0", live)
	}
	stats := ledger.Stats()
	if stats.Artifacts != 0 || stats.Issued != 0 || stats.Bytes != 0 {
		t.Fatalf("stats = %+v, want zero activity", stats)
	}
	if err := ledger.ResizeBudget(8192); err != nil {
		t.Fatalf("ResizeBudget(8192) failed: %v", err)
	}
	if budget := ledger.ByteLimit(); budget != 8192 {
		t.Fatalf("byte limit after resize = %d, want 8192", budget)
	}
}

func TestArtifactLedgerRejectsNonPositiveBudget(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	if err := ledger.ResizeBudget(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero budget error = %v, want ErrInvalidArgument", err)
	}
	if err := ledger.ResizeBudget(-8); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative budget error = %v, want ErrInvalidArgument", err)
	}
	if err := ledger.ResizeBudget(2048); err != nil {
		t.Fatalf("ResizeBudget(2048) failed: %v", err)
	}
	if budget := ledger.ByteLimit(); budget != 2048 {
		t.Fatalf("byte limit = %d, want 2048", budget)
	}
	if bytes := ledger.ResidentBytes(); bytes != 0 {
		t.Fatalf("resident bytes = %d, want 0", bytes)
	}
}

func TestArtifactLedgerIssueRejectsEmptyAndRepeat(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	if err := ledger.Issue("", "subject-a", 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty artifact error = %v, want ErrInvalidArgument", err)
	}
	if err := ledger.Issue("artifact-a", "", 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty subject error = %v, want ErrInvalidArgument", err)
	}
	issueArtifact(t, ledger, "artifact-a", "subject-a", 10)
	if err := ledger.Issue("artifact-a", "subject-b", 11); !errors.Is(err, impl.ErrArtifactExists) {
		t.Fatalf("repeat artifact error = %v, want ErrArtifactExists", err)
	}
	artifacts := ledger.Artifacts()
	if len(artifacts) != 1 || artifacts[0] != "artifact-a" {
		t.Fatalf("artifacts = %v, want exactly artifact-a", artifacts)
	}
	info, ok := ledger.ArtifactInfo("artifact-a")
	if !ok || info.SubjectID != "subject-a" || info.Consumed {
		t.Fatalf("artifact info = %+v/%v, want an unconsumed artifact of subject-a", info, ok)
	}
	if info.IssuedAt != 10 || info.ExpiresAt != 110 || info.Generation != 1 {
		t.Fatalf("artifact timing = %+v, want issued at 10 expiring at 110 in generation 1", info)
	}
	if live := ledger.Live(); live != 1 {
		t.Fatalf("live artifacts = %d, want 1", live)
	}
	if stats := ledger.Stats(); stats.Issued != 1 || stats.Artifacts != 1 {
		t.Fatalf("stats = %+v, want one issued artifact", stats)
	}
}

func TestArtifactLedgerRedeemMarksConsumed(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	issueArtifact(t, ledger, "artifact-a", "subject-a", 10)
	verdict := redeemArtifact(t, ledger, "artifact-a", 50)
	if !verdict.Accepted || verdict.Reason != impl.ReasonRedeemed {
		t.Fatalf("verdict = %+v, want an accepted redemption", verdict)
	}
	if verdict.ArtifactID != "artifact-a" || verdict.SubjectID != "subject-a" || verdict.Consumed != 1 {
		t.Fatalf("verdict = %+v, want artifact-a of subject-a consumed once", verdict)
	}
	if verdict.Scanned < 0 || verdict.Scanned > 8 {
		t.Fatalf("scanned records = %d, want at most 8", verdict.Scanned)
	}
	if !ledger.Consumed("artifact-a") {
		t.Fatal("artifact-a is not reported consumed")
	}
	info, ok := ledger.ArtifactInfo("artifact-a")
	if !ok || !info.Consumed {
		t.Fatalf("artifact info = %+v/%v, want a consumed artifact", info, ok)
	}
	if stats := ledger.Stats(); stats.Redeemed != 1 || stats.Replays != 0 {
		t.Fatalf("stats = %+v, want one redemption and no replay", stats)
	}
}

func TestArtifactLedgerRedeemRejectsRepeatedArtifact(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	issueArtifact(t, ledger, "artifact-a", "subject-a", 10)
	redeemArtifact(t, ledger, "artifact-a", 50)
	verdict, err := ledger.Redeem("artifact-a", 60)
	if !errors.Is(err, impl.ErrArtifactConsumed) {
		t.Fatalf("repeat redemption error = %v, want ErrArtifactConsumed", err)
	}
	if verdict.Accepted || verdict.Reason != impl.ReasonConsumed {
		t.Fatalf("verdict = %+v, want a consumed rejection", verdict)
	}
	if !ledger.Consumed("artifact-a") {
		t.Fatal("artifact-a lost its consumed state after a rejected replay")
	}
	if stats := ledger.Stats(); stats.Replays != 1 || stats.Redeemed != 1 {
		t.Fatalf("stats = %+v, want one redemption and one replay", stats)
	}
}

func TestArtifactLedgerRedeemRejectsUnknownArtifact(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	verdict, err := ledger.Redeem("artifact-missing", 50)
	if !errors.Is(err, impl.ErrArtifactMissing) {
		t.Fatalf("unknown artifact error = %v, want ErrArtifactMissing", err)
	}
	if verdict.Accepted || verdict.Reason != impl.ReasonMissing {
		t.Fatalf("verdict = %+v, want a missing rejection", verdict)
	}
	issueArtifact(t, ledger, "artifact-a", "subject-a", 10)
	expired, err := ledger.Redeem("artifact-a", 110)
	if !errors.Is(err, impl.ErrArtifactExpired) {
		t.Fatalf("expired artifact error = %v, want ErrArtifactExpired", err)
	}
	if expired.Accepted || expired.Reason != impl.ReasonExpired {
		t.Fatalf("verdict = %+v, want an expired rejection", expired)
	}
	if ledger.Consumed("artifact-a") {
		t.Fatal("an expired redemption marked the artifact consumed")
	}
	if stats := ledger.Stats(); stats.Expired != 1 || stats.Redeemed != 0 {
		t.Fatalf("stats = %+v, want one expired and no redemption", stats)
	}
}

func TestArtifactLedgerBatchRedeemCountsReplays(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	issueArtifact(t, ledger, "artifact-1", "subject-a", 10)
	issueArtifact(t, ledger, "artifact-2", "subject-a", 10)
	issueArtifact(t, ledger, "artifact-3", "subject-a", 10)
	result, err := ledger.RedeemBatch([]string{"artifact-1", "artifact-2", "artifact-2", "artifact-3"}, 50)
	if err != nil {
		t.Fatalf("RedeemBatch failed: %v", err)
	}
	if result.Redeemed != 3 || result.Replays != 1 || result.Missing != 0 || result.Expired != 0 {
		t.Fatalf("batch verdict = %+v, want three redeemed and one replay", result)
	}
	if len(result.Verdicts) != 4 {
		t.Fatalf("verdict count = %d, want 4", len(result.Verdicts))
	}
	if result.Verdicts[2].Accepted || result.Verdicts[2].Reason != impl.ReasonConsumed {
		t.Fatalf("third verdict = %+v, want a consumed rejection", result.Verdicts[2])
	}
	if result.Scanned < 0 || result.Scanned > 8 {
		t.Fatalf("batch scanned records = %d, want at most 8", result.Scanned)
	}
	for _, artifact := range []string{"artifact-1", "artifact-2", "artifact-3"} {
		if !ledger.Consumed(artifact) {
			t.Fatalf("artifact %q was not marked consumed", artifact)
		}
	}
	if stats := ledger.Stats(); stats.Redeemed != 3 || stats.Replays != 1 {
		t.Fatalf("stats = %+v, want three redemptions and one replay", stats)
	}
}

func TestArtifactLedgerRevokeRemovesArtifact(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	issueArtifact(t, ledger, "artifact-a", "subject-a", 10)
	if err := ledger.Revoke("artifact-a"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if artifacts := ledger.Artifacts(); len(artifacts) != 0 {
		t.Fatalf("artifacts = %v, want none", artifacts)
	}
	if ledger.Consumed("artifact-a") {
		t.Fatal("revoked artifact is reported consumed")
	}
	if _, err := ledger.Redeem("artifact-a", 50); !errors.Is(err, impl.ErrArtifactMissing) {
		t.Fatalf("redeem after revoke error = %v, want ErrArtifactMissing", err)
	}
	if err := ledger.Revoke("artifact-a"); !errors.Is(err, impl.ErrArtifactMissing) {
		t.Fatalf("second revoke error = %v, want ErrArtifactMissing", err)
	}
	if stats := ledger.Stats(); stats.Revoked != 1 {
		t.Fatalf("revoked count = %d, want 1", stats.Revoked)
	}
}

func TestArtifactLedgerExpireRemovesStaleArtifacts(t *testing.T) {
	cfg := testArtifactConfig()
	cfg.ArtifactTTL = 10
	ledger := impl.NewArtifactLedger(cfg)
	issueArtifact(t, ledger, "artifact-1", "subject-a", 10)
	issueArtifact(t, ledger, "artifact-2", "subject-a", 15)
	result, err := ledger.Expire(24)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if result.Removed != 1 || result.Remaining != 1 || result.Scanned != 2 {
		t.Fatalf("expire result = %+v, want one removed of two scanned", result)
	}
	if result.Freed < 0 {
		t.Fatalf("freed bytes = %d, want a non-negative amount", result.Freed)
	}
	artifacts := ledger.Artifacts()
	if len(artifacts) != 1 || artifacts[0] != "artifact-2" {
		t.Fatalf("artifacts = %v, want artifact-2 only", artifacts)
	}
	if stats := ledger.Stats(); stats.Expired != 1 {
		t.Fatalf("expired count = %d, want 1", stats.Expired)
	}
}

func TestArtifactLedgerArtifactBudgetCapsLiveArtifacts(t *testing.T) {
	cfg := testArtifactConfig()
	cfg.MaxArtifacts = 2
	ledger := impl.NewArtifactLedger(cfg)
	issueArtifact(t, ledger, "artifact-1", "subject-a", 10)
	issueArtifact(t, ledger, "artifact-2", "subject-b", 10)
	if err := ledger.Issue("artifact-3", "subject-c", 10); !errors.Is(err, impl.ErrArtifactBudget) {
		t.Fatalf("artifact budget error = %v, want ErrArtifactBudget", err)
	}
	artifacts := ledger.Artifacts()
	if len(artifacts) != 2 || artifacts[0] != "artifact-1" || artifacts[1] != "artifact-2" {
		t.Fatalf("artifacts = %v, want the original two", artifacts)
	}
	if live := ledger.Live(); live != 2 {
		t.Fatalf("live artifacts = %d, want 2", live)
	}
	if _, ok := ledger.ArtifactInfo("artifact-3"); ok {
		t.Fatal("the rejected artifact was issued anyway")
	}
	if stats := ledger.Stats(); stats.Artifacts != 2 {
		t.Fatalf("artifact count = %d, want 2", stats.Artifacts)
	}
}

func TestArtifactLedgerSubjectBudgetCapsIssuance(t *testing.T) {
	cfg := testArtifactConfig()
	cfg.MaxPerSubject = 2
	ledger := impl.NewArtifactLedger(cfg)
	issueArtifact(t, ledger, "artifact-1", "subject-a", 10)
	issueArtifact(t, ledger, "artifact-2", "subject-a", 10)
	if err := ledger.Issue("artifact-3", "subject-a", 10); !errors.Is(err, impl.ErrSubjectBudget) {
		t.Fatalf("subject budget error = %v, want ErrSubjectBudget", err)
	}
	issueArtifact(t, ledger, "artifact-4", "subject-b", 10)
	owned := ledger.SubjectArtifacts("subject-a")
	if len(owned) != 2 || owned[0] != "artifact-1" || owned[1] != "artifact-2" {
		t.Fatalf("subject-a artifacts = %v, want artifact-1 and artifact-2", owned)
	}
	if live := ledger.Live(); live != 3 {
		t.Fatalf("live artifacts = %d, want 3", live)
	}
	if stats := ledger.Stats(); stats.Issued != 3 {
		t.Fatalf("issued count = %d, want 3", stats.Issued)
	}
}

func TestArtifactLedgerCompactKeepsVerdicts(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	issueArtifact(t, ledger, "artifact-1", "subject-a", 10)
	issueArtifact(t, ledger, "artifact-2", "subject-a", 10)
	issueArtifact(t, ledger, "artifact-3", "subject-a", 10)
	redeemArtifact(t, ledger, "artifact-1", 20)
	result, err := ledger.Compact()
	if err != nil {
		t.Fatalf("Compact failed: %v", err)
	}
	if result.Artifacts != 1 || result.Before != 3 || result.After != 3 {
		t.Fatalf("compaction = %+v, want one ledger with three artifacts before and after", result)
	}
	if result.Freed < 0 {
		t.Fatalf("freed bytes = %d, want a non-negative amount", result.Freed)
	}
	if !ledger.Consumed("artifact-1") {
		t.Fatal("compaction lost the consumed state of artifact-1")
	}
	if _, err := ledger.Redeem("artifact-1", 30); !errors.Is(err, impl.ErrArtifactConsumed) {
		t.Fatalf("redeem after compact error = %v, want ErrArtifactConsumed", err)
	}
	verdict := redeemArtifact(t, ledger, "artifact-2", 30)
	if !verdict.Accepted {
		t.Fatalf("verdict = %+v, want artifact-2 redeemable after compaction", verdict)
	}
	if stats := ledger.Stats(); stats.Compacted != 1 {
		t.Fatalf("compacted count = %d, want 1", stats.Compacted)
	}
}

func TestArtifactLedgerSnapshotRoundTripKeepsConsumed(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	issueArtifact(t, ledger, "artifact-1", "subject-a", 10)
	issueArtifact(t, ledger, "artifact-2", "subject-a", 10)
	redeemArtifact(t, ledger, "artifact-1", 20)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}
	next := impl.NewArtifactLedger(testArtifactConfig())
	if err := next.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if generation := next.Generation(); generation != 2 {
		t.Fatalf("generation after restore = %d, want 2", generation)
	}
	if live := next.Live(); live != 2 {
		t.Fatalf("live artifacts after restore = %d, want 2", live)
	}
	if !next.Consumed("artifact-1") {
		t.Fatal("restored ledger lost the consumed state of artifact-1")
	}
	if _, err := next.Redeem("artifact-1", 30); !errors.Is(err, impl.ErrArtifactConsumed) {
		t.Fatalf("redeem after restore error = %v, want ErrArtifactConsumed", err)
	}
	verdict, err := next.Redeem("artifact-2", 30)
	if err != nil {
		t.Fatalf("Redeem after restore failed: %v", err)
	}
	if !verdict.Accepted {
		t.Fatalf("verdict = %+v, want artifact-2 redeemable after restore", verdict)
	}
	if stats := next.Stats(); stats.Restored != 1 || stats.Redeemed != 2 {
		t.Fatalf("stats after restore = %+v, want one restore and two redemptions", stats)
	}
}

func TestArtifactLedgerConcurrentDistinctArtifactsRedeemed(t *testing.T) {
	ledger := impl.NewArtifactLedger(testArtifactConfig())
	artifacts := []string{
		"artifact-1", "artifact-2", "artifact-3", "artifact-4",
		"artifact-5", "artifact-6", "artifact-7", "artifact-8",
	}
	for i, artifact := range artifacts {
		issueArtifact(t, ledger, artifact, "subject-"+artifact, uint64(10+i))
	}
	verdicts := make([]impl.RedeemVerdict, len(artifacts))
	errs := make([]error, len(artifacts))
	var wg sync.WaitGroup
	for i := range artifacts {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			verdicts[idx], errs[idx] = ledger.Redeem(artifacts[idx], 50)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Redeem(%q) failed: %v", artifacts[i], err)
		}
	}
	for i, verdict := range verdicts {
		if !verdict.Accepted {
			t.Fatalf("artifact %q = %+v, want it accepted", artifacts[i], verdict)
		}
	}
	for _, artifact := range artifacts {
		if !ledger.Consumed(artifact) {
			t.Fatalf("artifact %q was not marked consumed", artifact)
		}
	}
	if stats := ledger.Stats(); stats.Redeemed != len(artifacts) {
		t.Fatalf("redeemed count = %d, want %d", stats.Redeemed, len(artifacts))
	}
}

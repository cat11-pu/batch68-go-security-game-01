package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-jwt-revocation-index"
)

func testIndexConfig() impl.IndexConfig {
	return impl.IndexConfig{
		MaxTokens:      8,
		MaxScan:        64,
		MaxGenerations: 3,
	}
}

func newIndex(t *testing.T) *impl.RevocationIndex {
	t.Helper()
	return impl.NewRevocationIndex(testIndexConfig())
}

func mustIssue(t *testing.T, r *impl.RevocationIndex, tokenID string) impl.TokenView {
	t.Helper()
	view, err := r.Issue(tokenID)
	if err != nil {
		t.Fatalf("Issue(%s): %v", tokenID, err)
	}
	return view
}

func TestNewRevocationIndexStartsEmpty(t *testing.T) {
	r := newIndex(t)
	if got := r.Config(); got != testIndexConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testIndexConfig())
	}
	if got := r.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want the first generation", got)
	}
	if got := r.TokenCount(); got != 0 {
		t.Fatalf("TokenCount() = %d, want no tokens", got)
	}
	if got := r.RevocationCount(); got != 0 {
		t.Fatalf("RevocationCount() = %d, want no revocations", got)
	}
	if got := r.EpochCount(1); got != 0 {
		t.Fatalf("EpochCount(1) = %d, want no tokens", got)
	}
	if got := r.Epochs(); len(got) != 0 {
		t.Fatalf("Epochs() = %v, want no generations", got)
	}
	if _, ok := r.Lookup("j1"); ok {
		t.Fatal("Lookup reported a token that was never registered")
	}
	if _, ok := r.Revocation("j1"); ok {
		t.Fatal("Revocation reported a record that was never written")
	}
	if got := r.LastPurge(); got != (impl.PurgeReport{}) {
		t.Fatalf("LastPurge() = %+v, want no purge yet", got)
	}
	if got := r.Stats(); got != (impl.IndexStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := r.Summary(); got != (impl.IndexSummary{Generation: 1}) {
		t.Fatalf("Summary() = %+v, want an empty index at generation 1", got)
	}
	view := mustIssue(t, r, "j1")
	if view.TokenID != "j1" || view.Generation != 1 || view.State != impl.TokenActive || view.Revision != 1 {
		t.Fatalf("Issue(j1) = %+v, want an active token at revision 1", view)
	}
	stats := r.Stats()
	if stats.Issued != 1 || stats.Tokens != 1 || stats.Generations != 1 {
		t.Fatalf("Stats() = %+v, want one issued token", stats)
	}
}

func TestReconfigureTightensTokenCapacity(t *testing.T) {
	r := newIndex(t)
	tight := impl.IndexConfig{MaxTokens: 2, MaxScan: 64, MaxGenerations: 3}
	if err := r.Reconfigure(tight); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := r.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	mustIssue(t, r, "j1")
	mustIssue(t, r, "j2")
	if _, err := r.Issue("j3"); !errors.Is(err, impl.ErrCatalogFull) {
		t.Fatalf("Issue past the tightened capacity = %v, want ErrCatalogFull", err)
	}
	stats := r.Stats()
	if stats.Issued != 2 || stats.Rejected != 1 || stats.Tokens != 2 {
		t.Fatalf("Stats() = %+v, want two issued and one rejected", stats)
	}
	if got := r.TokenCount(); got != 2 {
		t.Fatalf("TokenCount() = %d, want two tokens", got)
	}
}

func TestReconfigureWidensTokenCapacity(t *testing.T) {
	narrow := impl.IndexConfig{MaxTokens: 2, MaxScan: 64, MaxGenerations: 3}
	r := impl.NewRevocationIndex(narrow)
	mustIssue(t, r, "j1")
	mustIssue(t, r, "j2")
	if _, err := r.Issue("j3"); !errors.Is(err, impl.ErrCatalogFull) {
		t.Fatalf("Issue past the narrow capacity = %v, want ErrCatalogFull", err)
	}
	wider := narrow
	wider.MaxTokens = 4
	if err := r.Reconfigure(wider); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := r.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	view := mustIssue(t, r, "j3")
	if view.TokenID != "j3" || view.Generation != 1 || view.State != impl.TokenActive || view.Revision != 1 {
		t.Fatalf("Issue(j3) after widening = %+v, want a fresh active token", view)
	}
	if got := r.TokenCount(); got != 3 {
		t.Fatalf("TokenCount() = %d, want three tokens", got)
	}
	if got := r.EpochCount(1); got != 3 {
		t.Fatalf("EpochCount(1) = %d, want three tokens", got)
	}
	if got := r.Epochs(); !reflect.DeepEqual(got, []uint64{1}) {
		t.Fatalf("Epochs() = %v, want [1]", got)
	}
	stats := r.Stats()
	if stats.Issued != 3 || stats.Rejected != 1 || stats.Tokens != 3 || stats.Generations != 1 {
		t.Fatalf("Stats() = %+v, want three issued tokens in one generation", stats)
	}
}

func TestIssueRegistersTokenInCurrentEpoch(t *testing.T) {
	r := newIndex(t)
	first := mustIssue(t, r, "j1")
	if first.TokenID != "j1" || first.Generation != 1 || first.State != impl.TokenActive || first.Revision != 1 {
		t.Fatalf("Issue(j1) = %+v, want an active token at revision 1", first)
	}
	second := mustIssue(t, r, "j2")
	if second.TokenID != "j2" || second.Generation != 1 || second.State != impl.TokenActive || second.Revision != 1 {
		t.Fatalf("Issue(j2) = %+v, want an active token at revision 1", second)
	}
	stored, ok := r.Lookup("j1")
	if !ok || stored.State != impl.TokenActive || stored.Generation != 1 {
		t.Fatalf("Lookup(j1) = %+v/%v, want the active token", stored, ok)
	}
	verdict, err := r.Check("j1")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !verdict.Allowed || verdict.Reason != impl.VerdictAllowed || verdict.TokenID != "j1" || verdict.Generation != 1 {
		t.Fatalf("Check(j1) = %+v, want an allowed verdict", verdict)
	}
	if got := r.TokenCount(); got != 2 {
		t.Fatalf("TokenCount() = %d, want two tokens", got)
	}
	if got := r.RevocationCount(); got != 0 {
		t.Fatalf("RevocationCount() = %d, want no revocations", got)
	}
	if got := r.EpochCount(1); got != 2 {
		t.Fatalf("EpochCount(1) = %d, want two tokens", got)
	}
	summary := r.Summary()
	if summary.Tokens != 2 || summary.Revocations != 0 || summary.Generations != 1 || summary.Generation != 1 {
		t.Fatalf("Summary() = %+v, want two tokens in one generation", summary)
	}
	stats := r.Stats()
	if stats.Issued != 2 || stats.Tokens != 2 || stats.Generations != 1 {
		t.Fatalf("Stats() = %+v, want two issued tokens", stats)
	}
}

func TestRevokeDeniesToken(t *testing.T) {
	r := newIndex(t)
	mustIssue(t, r, "j1")
	revocation, err := r.Revoke("j1", "compromised")
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if revocation.TokenID != "j1" || revocation.Reason != "compromised" || revocation.Generation != 1 || revocation.Revision != 2 {
		t.Fatalf("Revoke(j1) = %+v, want the recorded reason at revision 2", revocation)
	}
	verdict, err := r.Check("j1")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if verdict.Allowed || verdict.Reason != impl.VerdictRevoked || verdict.TokenID != "j1" || verdict.Generation != 1 {
		t.Fatalf("Check(j1) = %+v, want a revoked verdict", verdict)
	}
	stored, ok := r.Lookup("j1")
	if !ok || stored.State != impl.TokenRevoked || stored.Revision != 2 {
		t.Fatalf("Lookup(j1) = %+v/%v, want the revoked token at revision 2", stored, ok)
	}
	recorded, ok := r.Revocation("j1")
	if !ok || recorded.Reason != "compromised" || recorded.Generation != 1 {
		t.Fatalf("Revocation(j1) = %+v/%v, want the recorded revocation", recorded, ok)
	}
	if _, err := r.Revoke("j1", "again"); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("repeated Revoke = %v, want ErrTokenRevoked", err)
	}
	stats := r.Stats()
	if stats.Issued != 1 || stats.Revoked != 1 || stats.Rejected != 1 || stats.Revocations != 1 || stats.Tokens != 1 {
		t.Fatalf("Stats() = %+v, want one revoked token and one rejection", stats)
	}
	if got := r.RevocationCount(); got != 1 {
		t.Fatalf("RevocationCount() = %d, want one revocation", got)
	}
}

func TestRedeemSpendsTokenOnce(t *testing.T) {
	r := newIndex(t)
	mustIssue(t, r, "j1")
	redeemed, err := r.Redeem("j1")
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if redeemed.TokenID != "j1" || redeemed.Generation != 1 || redeemed.State != impl.TokenRedeemed || redeemed.Revision != 2 {
		t.Fatalf("Redeem(j1) = %+v, want a spent token at revision 2", redeemed)
	}
	verdict, err := r.Check("j1")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if verdict.Allowed || verdict.Reason != impl.VerdictSpent {
		t.Fatalf("Check(j1) = %+v, want a spent verdict", verdict)
	}
	if _, err := r.Redeem("j1"); !errors.Is(err, impl.ErrTokenSpent) {
		t.Fatalf("repeated Redeem = %v, want ErrTokenSpent", err)
	}
	if _, err := r.Revoke("j1", "late"); !errors.Is(err, impl.ErrTokenSpent) {
		t.Fatalf("Revoke after Redeem = %v, want ErrTokenSpent", err)
	}
	stored, ok := r.Lookup("j1")
	if !ok || stored.State != impl.TokenRedeemed || stored.Revision != 2 {
		t.Fatalf("Lookup(j1) = %+v/%v, want the spent token at revision 2", stored, ok)
	}
	stats := r.Stats()
	if stats.Redeemed != 1 || stats.Revoked != 0 || stats.Rejected != 2 || stats.Tokens != 1 {
		t.Fatalf("Stats() = %+v, want one redemption and two rejections", stats)
	}
	if got := r.RevocationCount(); got != 0 {
		t.Fatalf("RevocationCount() = %d, want no revocation", got)
	}
}

func TestRotateRetiresPreviousEpoch(t *testing.T) {
	r := newIndex(t)
	mustIssue(t, r, "j1")
	report, err := r.Rotate()
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Retired != 1 || report.Tokens != 1 {
		t.Fatalf("Rotate() = %+v, want generation 2 with the prior generation retired", report)
	}
	if got := r.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	verdict, err := r.Check("j1")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if verdict.Allowed || verdict.Reason != impl.VerdictRetired || verdict.Generation != 2 {
		t.Fatalf("Check(j1) = %+v, want a retired verdict at generation 2", verdict)
	}
	if _, err := r.Redeem("j1"); !errors.Is(err, impl.ErrRetiredEpoch) {
		t.Fatalf("Redeem after rotation = %v, want ErrRetiredEpoch", err)
	}
	view := mustIssue(t, r, "j2")
	if view.Generation != 2 || view.State != impl.TokenActive || view.Revision != 1 {
		t.Fatalf("Issue(j2) = %+v, want an active token in generation 2", view)
	}
	verdict, err = r.Check("j2")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !verdict.Allowed || verdict.Generation != 2 {
		t.Fatalf("Check(j2) = %+v, want an allowed verdict in generation 2", verdict)
	}
	if got := r.EpochCount(1); got != 1 {
		t.Fatalf("EpochCount(1) = %d, want the retired token retained", got)
	}
	if got := r.EpochCount(2); got != 1 {
		t.Fatalf("EpochCount(2) = %d, want the fresh token", got)
	}
	if got := r.Epochs(); !reflect.DeepEqual(got, []uint64{1, 2}) {
		t.Fatalf("Epochs() = %v, want [1 2]", got)
	}
	stats := r.Stats()
	if stats.Issued != 2 || stats.Rotated != 1 || stats.Rejected != 1 || stats.Generations != 2 {
		t.Fatalf("Stats() = %+v, want two issued tokens and one rotation", stats)
	}
}

func TestIssueRejectsBlankTokenID(t *testing.T) {
	r := newIndex(t)
	if _, err := r.Issue(""); !errors.Is(err, impl.ErrTokenRequest) {
		t.Fatalf("Issue of an empty identifier = %v, want ErrTokenRequest", err)
	}
	if _, err := r.Issue("   "); !errors.Is(err, impl.ErrTokenRequest) {
		t.Fatalf("Issue of a blank identifier = %v, want ErrTokenRequest", err)
	}
	stats := r.Stats()
	if stats.Issued != 0 || stats.Rejected != 2 || stats.Tokens != 0 {
		t.Fatalf("Stats() = %+v, want two rejections and no token", stats)
	}
	if got := r.TokenCount(); got != 0 {
		t.Fatalf("TokenCount() = %d, want no token", got)
	}
	if got := r.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want no rotation", got)
	}
}

func TestRevokeRejectsUnknownTokenAndBlankReason(t *testing.T) {
	r := newIndex(t)
	if _, err := r.Revoke("ghost", "stolen"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("Revoke for an unknown token = %v, want ErrUnknownToken", err)
	}
	mustIssue(t, r, "j1")
	if _, err := r.Revoke("j1", ""); !errors.Is(err, impl.ErrTokenRequest) {
		t.Fatalf("Revoke with a blank reason = %v, want ErrTokenRequest", err)
	}
	stored, ok := r.Lookup("j1")
	if !ok || stored.State != impl.TokenActive {
		t.Fatalf("Lookup(j1) = %+v/%v, want the token still active", stored, ok)
	}
	verdict, err := r.Check("j1")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !verdict.Allowed {
		t.Fatalf("Check(j1) = %+v, want an allowed verdict", verdict)
	}
	stats := r.Stats()
	if stats.Rejected != 2 || stats.Revoked != 0 || stats.Revocations != 0 {
		t.Fatalf("Stats() = %+v, want two rejections and no revocation", stats)
	}
	if got := r.RevocationCount(); got != 0 {
		t.Fatalf("RevocationCount() = %d, want no revocation", got)
	}
}

func TestRedeemRejectsUnknownAndRetiredTokens(t *testing.T) {
	r := newIndex(t)
	if _, err := r.Redeem("ghost"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("Redeem for an unknown token = %v, want ErrUnknownToken", err)
	}
	mustIssue(t, r, "j1")
	if _, err := r.Rotate(); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := r.Redeem("j1"); !errors.Is(err, impl.ErrRetiredEpoch) {
		t.Fatalf("Redeem from a retired generation = %v, want ErrRetiredEpoch", err)
	}
	stored, ok := r.Lookup("j1")
	if !ok || stored.State != impl.TokenActive || stored.Generation != 1 {
		t.Fatalf("Lookup(j1) = %+v/%v, want the token unchanged in its old generation", stored, ok)
	}
	stats := r.Stats()
	if stats.Rejected != 2 || stats.Redeemed != 0 || stats.Issued != 1 {
		t.Fatalf("Stats() = %+v, want two rejections and no redemption", stats)
	}
}

func TestTokenCatalogStopsAtConfiguredCapacity(t *testing.T) {
	cfg := impl.IndexConfig{MaxTokens: 3, MaxScan: 64, MaxGenerations: 3}
	r := impl.NewRevocationIndex(cfg)
	mustIssue(t, r, "j1")
	mustIssue(t, r, "j2")
	mustIssue(t, r, "j3")
	if _, err := r.Issue("j4"); !errors.Is(err, impl.ErrCatalogFull) {
		t.Fatalf("Issue past the configured capacity = %v, want ErrCatalogFull", err)
	}
	if got := r.TokenCount(); got != 3 {
		t.Fatalf("TokenCount() = %d, want the capacity unchanged at 3", got)
	}
	if _, err := r.Redeem("j2"); err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if _, err := r.Issue("j4"); !errors.Is(err, impl.ErrCatalogFull) {
		t.Fatalf("Issue after a redemption = %v, want the spent record to keep its slot", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := r.Rotate(); err != nil {
			t.Fatalf("Rotate %d: %v", i, err)
		}
	}
	report, err := r.Purge()
	if err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if report.Generation != 4 || report.Before != 3 || report.After != 0 || report.Dropped != 3 || report.RevocationsDropped != 0 {
		t.Fatalf("Purge() = %+v, want the three retired tokens dropped", report)
	}
	view := mustIssue(t, r, "j4")
	if view.Generation != 4 || view.State != impl.TokenActive || view.Revision != 1 {
		t.Fatalf("Issue(j4) after the purge = %+v, want the freed slot reused", view)
	}
	stats := r.Stats()
	if stats.Issued != 4 || stats.Redeemed != 1 || stats.Rotated != 3 || stats.Purged != 3 || stats.Rejected != 2 || stats.Tokens != 1 {
		t.Fatalf("Stats() = %+v, want three purged records and one live token", stats)
	}
}

func TestPurgeDropsRetiredEpochsWithinScanBudget(t *testing.T) {
	cfg := impl.IndexConfig{MaxTokens: 100, MaxScan: 64, MaxGenerations: 2}
	r := impl.NewRevocationIndex(cfg)
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("j%02d", i)
		mustIssue(t, r, id)
		if scan := r.Stats().Scanned; scan > cfg.MaxScan {
			t.Fatalf("issue %d examined %d records, want at most %d", i, scan, cfg.MaxScan)
		}
	}
	if _, err := r.Revoke("j00", "aged"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, err := r.Rotate(); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	mustIssue(t, r, "j60")
	if _, err := r.Rotate(); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	mustIssue(t, r, "j61")
	report, err := r.Purge()
	if err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if report.Generation != 3 || report.Before != 62 || report.After != 2 || report.Dropped != 60 || report.RevocationsDropped != 1 {
		t.Fatalf("Purge() = %+v, want the first generation dropped", report)
	}
	if scan := r.Stats().Scanned; scan > cfg.MaxScan {
		t.Fatalf("purge examined %d records, want at most %d", scan, cfg.MaxScan)
	}
	if got := r.TokenCount(); got != 2 {
		t.Fatalf("TokenCount() = %d, want two retained tokens", got)
	}
	if got := r.RevocationCount(); got != 0 {
		t.Fatalf("RevocationCount() = %d, want the old revocation dropped", got)
	}
	if got := r.EpochCount(1); got != 0 {
		t.Fatalf("EpochCount(1) = %d, want the first generation empty", got)
	}
	if got := r.Epochs(); !reflect.DeepEqual(got, []uint64{2, 3}) {
		t.Fatalf("Epochs() = %v, want [2 3]", got)
	}
	if _, err := r.Check("j00"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("Check for a purged token = %v, want ErrUnknownToken", err)
	}
	verdict, err := r.Check("j61")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !verdict.Allowed || verdict.Generation != 3 {
		t.Fatalf("Check(j61) = %+v, want an allowed verdict in the current generation", verdict)
	}
	stats := r.Stats()
	if stats.Purged != 60 || stats.Rejected != 1 || stats.Tokens != 2 || stats.Generations != 2 {
		t.Fatalf("Stats() = %+v, want 60 purged tokens and two retained generations", stats)
	}
	if got := r.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestCheckpointRoundTripKeepsTokenStates(t *testing.T) {
	r := newIndex(t)
	mustIssue(t, r, "j1")
	mustIssue(t, r, "j2")
	mustIssue(t, r, "j3")
	if _, err := r.Revoke("j2", "stolen"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, err := r.Redeem("j3"); err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRevocationIndex(testIndexConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want the checkpointed generation", got)
	}
	if got := fresh.TokenCount(); got != 3 {
		t.Fatalf("TokenCount() after restore = %d, want three tokens", got)
	}
	if got := fresh.RevocationCount(); got != 1 {
		t.Fatalf("RevocationCount() after restore = %d, want one revocation", got)
	}
	active, ok := fresh.Lookup("j1")
	if !ok || active.State != impl.TokenActive || active.Revision != 1 {
		t.Fatalf("Lookup(j1) after restore = %+v/%v, want the active token", active, ok)
	}
	revoked, ok := fresh.Lookup("j2")
	if !ok || revoked.State != impl.TokenRevoked || revoked.Revision != 2 {
		t.Fatalf("Lookup(j2) after restore = %+v/%v, want the revoked token", revoked, ok)
	}
	spent, ok := fresh.Lookup("j3")
	if !ok || spent.State != impl.TokenRedeemed || spent.Revision != 2 {
		t.Fatalf("Lookup(j3) after restore = %+v/%v, want the spent token", spent, ok)
	}
	verdict, err := fresh.Check("j2")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if verdict.Allowed || verdict.Reason != impl.VerdictRevoked {
		t.Fatalf("Check(j2) after restore = %+v, want the revoked verdict", verdict)
	}
	stats := fresh.Stats()
	if stats.Issued != 3 || stats.Revoked != 1 || stats.Redeemed != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore = %+v, want the checkpointed counters", stats)
	}
	redeemed, err := fresh.Redeem("j1")
	if err != nil {
		t.Fatalf("Redeem after restore: %v", err)
	}
	if redeemed.State != impl.TokenRedeemed || redeemed.Revision != 2 {
		t.Fatalf("Redeem(j1) after restore = %+v, want the restored token spent", redeemed)
	}
	if _, err := fresh.Rotate(); err != nil {
		t.Fatalf("Rotate after restore: %v", err)
	}
	verdict, err = fresh.Check("j1")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if verdict.Allowed || verdict.Reason != impl.VerdictRetired || verdict.Generation != 2 {
		t.Fatalf("Check(j1) after rotation = %+v, want the retired verdict", verdict)
	}
	next := mustIssue(t, fresh, "j4")
	if next.Generation != 2 || next.State != impl.TokenActive || next.Revision != 1 {
		t.Fatalf("Issue(j4) after restore and rotation = %+v, want a token in generation 2", next)
	}
}

func TestCheckpointRejectsDamagedPayload(t *testing.T) {
	r := newIndex(t)
	mustIssue(t, r, "j1")
	if _, err := r.Revoke("j1", "stolen"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	good, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	payloads := [][]byte{
		nil,
		[]byte("not-a-revocation-checkpoint"),
		good[:len(good)/2],
		good[:len(good)-1],
	}
	for i, payload := range payloads {
		if err := r.Restore(payload); !errors.Is(err, impl.ErrDamagedState) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrDamagedState", i, len(payload), err)
		}
		stored, ok := r.Lookup("j1")
		if !ok || stored.State != impl.TokenRevoked || stored.Revision != 2 {
			t.Fatalf("Lookup(j1) after rejected payload %d = %+v/%v, want the live state intact", i, stored, ok)
		}
	}
	if got := r.TokenCount(); got != 1 {
		t.Fatalf("TokenCount() after rejected payloads = %d, want one token", got)
	}
	if got := r.RevocationCount(); got != 1 {
		t.Fatalf("RevocationCount() after rejected payloads = %d, want one revocation", got)
	}
	stats := r.Stats()
	if stats.Revoked != 1 || stats.Restores != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() after rejected payloads = %+v, want no successful restore", stats)
	}
	if _, err := r.Redeem("j1"); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("Redeem after rejected payloads = %v, want ErrTokenRevoked", err)
	}
}

func TestConcurrentRevocationsOnDistinctTokens(t *testing.T) {
	cfg := testIndexConfig()
	cfg.MaxTokens = 8
	r := impl.NewRevocationIndex(cfg)
	tokens := []string{"j0", "j1", "j2", "j3", "j4", "j5", "j6", "j7"}
	for _, tokenID := range tokens {
		mustIssue(t, r, tokenID)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(tokens))
	for _, tokenID := range tokens {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := r.Revoke(id, "bulk"); err != nil {
				failures <- err
			}
		}(tokenID)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Revoke: %v", err)
	}
	for _, tokenID := range tokens {
		stored, ok := r.Lookup(tokenID)
		if !ok || stored.State != impl.TokenRevoked {
			t.Fatalf("Lookup(%s) = %+v/%v, want the revoked state", tokenID, stored, ok)
		}
		verdict, err := r.Check(tokenID)
		if err != nil {
			t.Fatalf("Check(%s): %v", tokenID, err)
		}
		if verdict.Allowed || verdict.Reason != impl.VerdictRevoked {
			t.Fatalf("Check(%s) = %+v, want the revoked verdict", tokenID, verdict)
		}
	}
	stats := r.Stats()
	if stats.Issued != 8 || stats.Revoked != 8 || stats.Revocations != 8 || stats.Tokens != 8 {
		t.Fatalf("Stats() = %+v, want eight revoked tokens", stats)
	}
	if stats.Scanned > cfg.MaxScan {
		t.Fatalf("Stats().Scanned = %d, want at most %d", stats.Scanned, cfg.MaxScan)
	}
	if got := r.RevocationCount(); got != 8 {
		t.Fatalf("RevocationCount() = %d, want eight revocations", got)
	}
}

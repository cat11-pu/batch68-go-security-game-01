package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-proactive-share-refresh"
)

func testShareConfig() impl.Config {
	return impl.Config{
		MaxHolders:      8,
		MaxSharesPerSet: 6,
		MaxTotalShares:  16,
		MaxThreshold:    5,
		MaxScan:         32,
	}
}

func newShareLedger(t *testing.T) *impl.ShareRefreshLedger {
	t.Helper()
	return impl.NewShareRefreshLedger(testShareConfig())
}

func mustShares(t *testing.T, ledger *impl.ShareRefreshLedger, secret string, threshold int, holders []string) impl.ShareSetView {
	t.Helper()
	view, err := ledger.CreateShares(secret, threshold, holders)
	if err != nil {
		t.Fatalf("CreateShares(%s): %v", secret, err)
	}
	return view
}

func mustRefresh(t *testing.T, ledger *impl.ShareRefreshLedger, epoch uint64) impl.RefreshReport {
	t.Helper()
	report, err := ledger.RefreshShares(epoch)
	if err != nil {
		t.Fatalf("RefreshShares(%d): %v", epoch, err)
	}
	checkShareScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func mustCombine(t *testing.T, ledger *impl.ShareRefreshLedger, refs []impl.ShareRef) impl.CombineReport {
	t.Helper()
	report, err := ledger.Combine(refs)
	if err != nil {
		t.Fatalf("Combine: %v", err)
	}
	checkShareScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func refsOf(t *testing.T, ledger *impl.ShareRefreshLedger, epoch uint64, holders []string) []impl.ShareRef {
	t.Helper()
	refs := make([]impl.ShareRef, 0, len(holders))
	for _, holder := range holders {
		view, ok := ledger.ShareAt(holder, epoch)
		if !ok {
			t.Fatalf("ShareAt(%s, %d) missing", holder, epoch)
		}
		refs = append(refs, impl.ShareRef{Holder: view.Holder, Index: view.Index, Epoch: view.Epoch})
	}
	return refs
}

func checkShareScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewLedgerReportsEmptyShape(t *testing.T) {
	ledger := impl.NewShareRefreshLedger(testShareConfig())
	if got := ledger.Config(); got != testShareConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testShareConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Epoch(); got != 0 {
		t.Fatalf("Epoch() = %d, want 0", got)
	}
	if got := ledger.Threshold(); got != 0 {
		t.Fatalf("Threshold() = %d, want 0", got)
	}
	if got := ledger.ShareSetCount(); got != 0 {
		t.Fatalf("ShareSetCount() = %d, want 0", got)
	}
	if got := ledger.ShareSets(); len(got) != 0 {
		t.Fatalf("ShareSets() = %v, want none", got)
	}
	if view, ok := ledger.ShareSet(1); ok || view.Epoch != 0 {
		t.Fatalf("ShareSet(1) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.Share("h1"); ok || view.Holder != "" {
		t.Fatalf("Share(h1) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.ShareAt("h1", 1); ok || view.Holder != "" {
		t.Fatalf("ShareAt(h1, 1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Shares(); len(got) != 0 {
		t.Fatalf("Shares() = %v, want none", got)
	}
	if got, ok := ledger.Commitment(1); ok || got != "" {
		t.Fatalf("Commitment(1) = %q/%v, want none", got, ok)
	}
	if got, ok := ledger.CurrentCommitment(); ok || got != "" {
		t.Fatalf("CurrentCommitment() = %q/%v, want none", got, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastCombine(); got != (impl.CombineReport{}) {
		t.Fatalf("LastCombine() = %+v, want zero", got)
	}
	if got := ledger.LastRefresh(); got != (impl.RefreshReport{}) {
		t.Fatalf("LastRefresh() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureAcceptsShrinkAndRejectsBadBounds(t *testing.T) {
	ledger := newShareLedger(t)
	mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	shrink := testShareConfig()
	shrink.MaxHolders = 1
	shrink.MaxSharesPerSet = 1
	if err := ledger.Configure(shrink); err != nil {
		t.Fatalf("Configure with smaller holder and share caps: %v", err)
	}
	if got := ledger.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := ledger.Summary().Holders; got != 3 {
		t.Fatalf("Summary().Holders = %d, want the enrolled holders kept", got)
	}
	if got := ledger.ShareSetCount(); got != 1 {
		t.Fatalf("ShareSetCount() = %d, want the share set kept", got)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testShareConfig()
	negative.MaxTotalShares = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative slot cap = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != shrink {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, shrink)
	}
	wide := testShareConfig()
	wide.MaxHolders = 10
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	stats := ledger.Stats()
	if stats.Sets != 1 || stats.Rejected != 2 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one share set over two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCreateSharesIndexesHolders(t *testing.T) {
	ledger := newShareLedger(t)
	if _, err := ledger.CreateShares("", 3, []string{"h1", "h2", "h3"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateShares with an empty secret = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateShares("secret-1", 1, []string{"h1", "h2", "h3"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateShares with threshold one = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateShares("secret-1", 4, []string{"h1", "h2", "h3"}); !errors.Is(err, impl.ErrThreshold) {
		t.Fatalf("CreateShares above the holder count = %v, want ErrThreshold", err)
	}
	if _, err := ledger.CreateShares("secret-1", 3, []string{"h1", "h1", "h2"}); !errors.Is(err, impl.ErrDuplicateHolder) {
		t.Fatalf("CreateShares with a repeated holder = %v, want ErrDuplicateHolder", err)
	}
	if _, err := ledger.CreateShares("secret-1", 2, []string{"h1", "", "h2"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateShares with an empty holder = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateShares("secret-1", 6, []string{"h1", "h2", "h3", "h4", "h5", "h6"}); !errors.Is(err, impl.ErrThreshold) {
		t.Fatalf("CreateShares above the threshold cap = %v, want ErrThreshold", err)
	}
	set := mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	if set.Epoch != 1 || set.Threshold != 3 || set.Shares != 3 || set.Sealed || set.Commitment == "" {
		t.Fatalf("CreateShares = %+v, want a three-of-three set at epoch one", set)
	}
	if got := ledger.Threshold(); got != 3 {
		t.Fatalf("Threshold() = %d, want 3", got)
	}
	if got := ledger.ShareSetCount(); got != 1 {
		t.Fatalf("ShareSetCount() = %d, want 1", got)
	}
	if got := ledger.Shares(); len(got) != 3 || got[0].Holder != "h1" || got[1].Holder != "h2" || got[2].Holder != "h3" {
		t.Fatalf("Shares() = %+v, want ascending holders", got)
	}
	if view, ok := ledger.Share("h2"); !ok || view.Index != 2 || view.Epoch != 1 || view.Commitment != set.Commitment {
		t.Fatalf("Share(h2) = %+v/%v, want the second share", view, ok)
	}
	if got, ok := ledger.Commitment(1); !ok || got != set.Commitment {
		t.Fatalf("Commitment(1) = %q/%v, want %q", got, ok, set.Commitment)
	}
	if got := ledger.Summary(); got != (impl.Summary{Epoch: 1, Holders: 3, Shares: 3, Sets: 1, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one three-holder set", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCombineReconstructsSecret(t *testing.T) {
	ledger := newShareLedger(t)
	set := mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	refs := refsOf(t, ledger, 1, []string{"h1", "h2", "h3"})
	report := mustCombine(t, ledger, refs)
	report.Scanned = 0
	if report != (impl.CombineReport{Secret: "secret-1", Epoch: 1, Used: 3, Revision: 2}) {
		t.Fatalf("Combine = %+v, want the secret reconstructed at revision 2", report)
	}
	if got := ledger.LastCombine(); got != (impl.CombineReport{Secret: "secret-1", Epoch: 1, Used: 3, Revision: 2}) {
		t.Fatalf("LastCombine() = %+v, want the accepted combination", got)
	}
	verified, err := ledger.VerifyCommitment(refs)
	if err != nil {
		t.Fatalf("VerifyCommitment: %v", err)
	}
	checkShareScan(t, verified.Scanned, ledger.Config().MaxScan)
	if !verified.Valid || verified.Used != 3 || verified.Commitment != set.Commitment || verified.Epoch != 1 {
		t.Fatalf("VerifyCommitment = %+v, want the shares matching the commitment", verified)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want the read-only verification to leave it at 2", got)
	}
	stats := ledger.Stats()
	if stats.Sets != 1 || stats.Combines != 1 || stats.Verifies != 1 {
		t.Fatalf("Stats() = %+v, want one set, one combination and one verification", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRefreshSharesAdvancesEpoch(t *testing.T) {
	ledger := newShareLedger(t)
	mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	report := mustRefresh(t, ledger, 2)
	report.Scanned = 0
	if report != (impl.RefreshReport{Epoch: 2, Previous: 1, Shares: 3, Revision: 3}) {
		t.Fatalf("RefreshShares(2) = %+v, want the new epoch at revision 3", report)
	}
	if got := ledger.Epoch(); got != 2 {
		t.Fatalf("Epoch() = %d, want 2", got)
	}
	if got := ledger.ShareSetCount(); got != 2 {
		t.Fatalf("ShareSetCount() = %d, want both epochs retained", got)
	}
	if view, ok := ledger.ShareAt("h1", 1); !ok || view.Epoch != 1 {
		t.Fatalf("ShareAt(h1, 1) = %+v/%v, want the first epoch share", view, ok)
	}
	if view, ok := ledger.Share("h1"); !ok || view.Epoch != 2 {
		t.Fatalf("Share(h1) = %+v/%v, want the current epoch share", view, ok)
	}
	if got, ok := ledger.CurrentCommitment(); !ok || got == "" {
		t.Fatalf("CurrentCommitment() = %q/%v, want a published commitment", got, ok)
	}
	refs := refsOf(t, ledger, 2, []string{"h1", "h2", "h3"})
	combined := mustCombine(t, ledger, refs)
	if combined.Secret != "secret-1" || combined.Used != 3 || combined.Revision != 4 {
		t.Fatalf("Combine = %+v, want the refreshed shares to reconstruct the secret", combined)
	}
	stats := ledger.Stats()
	if stats.Sets != 1 || stats.Refreshes != 1 || stats.Combines != 1 {
		t.Fatalf("Stats() = %+v, want one refresh and one combination", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRevokeHolderReducesSet(t *testing.T) {
	ledger := newShareLedger(t)
	mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	report, err := ledger.RevokeHolder("h3")
	if err != nil {
		t.Fatalf("RevokeHolder(h3): %v", err)
	}
	if report != (impl.RevokeReport{Holder: "h3", Epoch: 1, Shares: 2, Commitment: report.Commitment, Revision: 2}) {
		t.Fatalf("RevokeHolder = %+v, want two remaining shares at revision 2", report)
	}
	if _, ok := ledger.Share("h3"); ok {
		t.Fatalf("Share(h3) still present, want the holder removed")
	}
	if view, ok := ledger.ShareSet(1); !ok || view.Shares != 2 {
		t.Fatalf("ShareSet(1) = %+v/%v, want two shares", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Epoch: 1, Holders: 2, Shares: 2, Sets: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two holders", got)
	}
	refs := refsOf(t, ledger, 1, []string{"h1", "h2"})
	if _, err := ledger.Combine(refs); !errors.Is(err, impl.ErrThreshold) {
		t.Fatalf("Combine below the threshold = %v, want ErrThreshold", err)
	}
	if got := ledger.Stats().Revokes; got != 1 {
		t.Fatalf("Stats().Revokes = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealEpochsDropsOldSets(t *testing.T) {
	ledger := newShareLedger(t)
	mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	mustRefresh(t, ledger, 2)
	mustRefresh(t, ledger, 3)
	report, err := ledger.SealEpochs(2)
	if err != nil {
		t.Fatalf("SealEpochs(2): %v", err)
	}
	checkShareScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.SealReport{UpTo: 2, Dropped: 2, Sets: 1, Shares: 3, Revision: 6}) {
		t.Fatalf("SealEpochs(2) = %+v, want two sets dropped at revision 6", report)
	}
	if got := ledger.ShareSetCount(); got != 1 {
		t.Fatalf("ShareSetCount() = %d, want only the current set", got)
	}
	if _, ok := ledger.ShareSet(1); ok {
		t.Fatalf("ShareSet(1) still present, want it sealed away")
	}
	if got := ledger.Summary().Sets; got != 1 {
		t.Fatalf("Summary().Sets = %d, want 1", got)
	}
	again, err := ledger.SealEpochs(2)
	if err != nil {
		t.Fatalf("repeated SealEpochs(2): %v", err)
	}
	again.Scanned = 0
	if again != (impl.SealReport{UpTo: 2, Dropped: 0, Sets: 1, Shares: 3, Revision: 6}) {
		t.Fatalf("repeated SealEpochs(2) = %+v, want no change at revision 6", again)
	}
	if _, err := ledger.SealEpochs(3); !errors.Is(err, impl.ErrSealedEpoch) {
		t.Fatalf("Sealing the current epoch = %v, want ErrSealedEpoch", err)
	}
	if got := ledger.Stats().Seals; got != 1 {
		t.Fatalf("Stats().Seals = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedShares(t *testing.T) {
	ledger := newShareLedger(t)
	mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	if _, err := ledger.CreateShares("secret-2", 2, []string{"h4", "h5"}); !errors.Is(err, impl.ErrShareSetExists) {
		t.Fatalf("repeated CreateShares = %v, want ErrShareSetExists", err)
	}
	if _, err := ledger.RevokeHolder("ghost"); !errors.Is(err, impl.ErrUnknownHolder) {
		t.Fatalf("RevokeHolder on an unknown holder = %v, want ErrUnknownHolder", err)
	}
	if got := ledger.Epoch(); got != 1 {
		t.Fatalf("Epoch() = %d, want rejected writes to leave it at 1", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRefresh(t *testing.T) {
	ledger := newShareLedger(t)
	mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	if _, err := ledger.RefreshShares(1); !errors.Is(err, impl.ErrEpochOrder) {
		t.Fatalf("RefreshShares to the current epoch = %v, want ErrEpochOrder", err)
	}
	if _, err := ledger.RefreshShares(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RefreshShares at epoch zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.CommitRefresh("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitRefresh on an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	ticket, err := ledger.BeginRefresh(2)
	if err != nil {
		t.Fatalf("BeginRefresh: %v", err)
	}
	if ticket.Epoch != 2 || ticket.Previous != 1 || ticket.Revision != 2 {
		t.Fatalf("BeginRefresh = %+v, want the previous epoch bound at revision 2", ticket)
	}
	mustRefresh(t, ledger, 3)
	if _, err := ledger.CommitRefresh(ticket.ID); !errors.Is(err, impl.ErrStaleTicket) {
		t.Fatalf("CommitRefresh after another refresh = %v, want ErrStaleTicket", err)
	}
	if got := ledger.Epoch(); got != 3 {
		t.Fatalf("Epoch() = %d, want 3", got)
	}
	stats := ledger.Stats()
	if stats.Refreshes != 1 || stats.Rejected != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one refresh over four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedCombines(t *testing.T) {
	ledger := newShareLedger(t)
	mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	if _, err := ledger.Combine(nil); !errors.Is(err, impl.ErrThreshold) {
		t.Fatalf("Combine without shares = %v, want ErrThreshold", err)
	}
	refs := refsOf(t, ledger, 1, []string{"h1", "h2"})
	if _, err := ledger.Combine(refs); !errors.Is(err, impl.ErrThreshold) {
		t.Fatalf("Combine below the threshold = %v, want ErrThreshold", err)
	}
	first := refsOf(t, ledger, 1, []string{"h1"})[0]
	second := refsOf(t, ledger, 1, []string{"h2"})[0]
	if _, err := ledger.Combine([]impl.ShareRef{first, first, second}); !errors.Is(err, impl.ErrDuplicateShare) {
		t.Fatalf("Combine with a repeated share = %v, want ErrDuplicateShare", err)
	}
	if _, err := ledger.Combine([]impl.ShareRef{{Holder: "", Index: 1, Epoch: 1}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Combine with an empty holder = %v, want ErrArgument", err)
	}
	if _, err := ledger.Combine([]impl.ShareRef{{Holder: "ghost", Index: 1, Epoch: 1}}); !errors.Is(err, impl.ErrUnknownHolder) {
		t.Fatalf("Combine with an unknown holder = %v, want ErrUnknownHolder", err)
	}
	if _, err := ledger.Combine([]impl.ShareRef{{Holder: "h1", Index: 9, Epoch: 1}}); !errors.Is(err, impl.ErrCommitment) {
		t.Fatalf("Combine with a wrong share index = %v, want ErrCommitment", err)
	}
	if got := ledger.Stats().Combines; got != 0 {
		t.Fatalf("Stats().Combines = %d, want 0", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestHolderShareAndSlotQuotas(t *testing.T) {
	ledger := impl.NewShareRefreshLedger(impl.Config{
		MaxHolders:      3,
		MaxSharesPerSet: 3,
		MaxTotalShares:  6,
		MaxThreshold:    3,
		MaxScan:         32,
	})
	mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	mustRefresh(t, ledger, 2)
	if _, err := ledger.RefreshShares(3); !errors.Is(err, impl.ErrShareLimit) {
		t.Fatalf("RefreshShares past the slot capacity = %v, want ErrShareLimit", err)
	}
	if got := ledger.Epoch(); got != 2 {
		t.Fatalf("Epoch() = %d, want the rejected refresh to leave it at 2", got)
	}
	small := impl.NewShareRefreshLedger(impl.Config{
		MaxHolders:      2,
		MaxSharesPerSet: 6,
		MaxTotalShares:  16,
		MaxThreshold:    5,
		MaxScan:         32,
	})
	if _, err := small.CreateShares("secret-1", 2, []string{"h1", "h2", "h3"}); !errors.Is(err, impl.ErrHolderLimit) {
		t.Fatalf("CreateShares past the holder capacity = %v, want ErrHolderLimit", err)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := ledger.Summary().Shares; got != 6 {
		t.Fatalf("Summary().Shares = %d, want the two retained epochs", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
	if err := small.Validate(); err != nil {
		t.Fatalf("Validate(small): %v", err)
	}
}

func TestScanBudgetOnCombineAndSeal(t *testing.T) {
	ledger := newShareLedger(t)
	max := ledger.Config().MaxScan
	mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	refs := refsOf(t, ledger, 1, []string{"h1", "h2", "h3"})
	report := mustCombine(t, ledger, refs)
	checkShareScan(t, report.Scanned, max)
	mustRefresh(t, ledger, 2)
	sealed, err := ledger.SealEpochs(1)
	if err != nil {
		t.Fatalf("SealEpochs(1): %v", err)
	}
	checkShareScan(t, sealed.Scanned, max)
	if got := ledger.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := ledger.Summary().Sets; got != 1 {
		t.Fatalf("Summary().Sets = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newShareLedger(t)
	mustShares(t, source, "secret-1", 3, []string{"h1", "h2", "h3"})
	mustRefresh(t, source, 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewShareRefreshLedger(impl.Config{
		MaxHolders:      12,
		MaxSharesPerSet: 12,
		MaxTotalShares:  40,
		MaxThreshold:    10,
		MaxScan:         48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testShareConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.Epoch(); got != 2 {
		t.Fatalf("Epoch() after restore = %d, want 2", got)
	}
	if got := fresh.Threshold(); got != 3 {
		t.Fatalf("Threshold() after restore = %d, want 3", got)
	}
	if got := fresh.ShareSetCount(); got != 2 {
		t.Fatalf("ShareSetCount() after restore = %d, want both epochs", got)
	}
	if view, ok := fresh.ShareAt("h1", 1); !ok || view.Index != 1 {
		t.Fatalf("ShareAt(h1, 1) after restore = %+v/%v, want the first epoch share", view, ok)
	}
	if view, ok := fresh.Share("h1"); !ok || view.Epoch != 2 {
		t.Fatalf("Share(h1) after restore = %+v/%v, want the current epoch share", view, ok)
	}
	if got, ok := fresh.CurrentCommitment(); !ok || got == "" {
		t.Fatalf("CurrentCommitment() after restore = %q/%v, want a published commitment", got, ok)
	}
	refs := refsOf(t, fresh, 2, []string{"h1", "h2", "h3"})
	report := mustCombine(t, fresh, refs)
	if report.Secret != "secret-1" || report.Used != 3 || report.Revision != 4 {
		t.Fatalf("Combine after restore = %+v, want the secret reconstructed", report)
	}
	if _, err := fresh.RevokeHolder("h2"); err != nil {
		t.Fatalf("RevokeHolder after restore: %v", err)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	ledger := newShareLedger(t)
	mustShares(t, ledger, "secret-1", 3, []string{"h1", "h2", "h3"})
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-share-refresh-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := ledger.Share("h1"); !ok || view.Epoch != 1 || view.Index != 1 {
			t.Fatalf("Share(h1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := ledger.Epoch(); got != 1 {
			t.Fatalf("Epoch() after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 1", got)
	}
	if got := ledger.Summary().Holders; got != 3 {
		t.Fatalf("Summary().Holders = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelCombinesOnDistinctShares(t *testing.T) {
	ledger := newShareLedger(t)
	holders := []string{"h1", "h2", "h3", "h4", "h5", "h6"}
	mustShares(t, ledger, "secret-1", 3, holders)
	groups := [][]string{
		{"h1", "h2", "h3"},
		{"h4", "h5", "h6"},
		{"h1", "h3", "h5"},
		{"h2", "h4", "h6"},
		{"h1", "h4", "h5"},
		{"h2", "h3", "h6"},
	}
	refs := make([][]impl.ShareRef, 0, len(groups))
	for _, group := range groups {
		refs = append(refs, refsOf(t, ledger, 1, group))
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(refs))
	for _, set := range refs {
		wg.Add(1)
		go func(items []impl.ShareRef) {
			defer wg.Done()
			if _, err := ledger.Combine(items); err != nil {
				failures <- err
			}
		}(set)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Combine: %v", err)
	}
	if got := ledger.Stats().Combines; got != 6 {
		t.Fatalf("Stats().Combines = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Epoch: 1, Holders: 6, Shares: 6, Sets: 1, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want six holders at revision 7", got)
	}
	if !slices.Equal([]string{"h1", "h2", "h3", "h4", "h5", "h6"}, holders) {
		t.Fatalf("holder list changed")
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

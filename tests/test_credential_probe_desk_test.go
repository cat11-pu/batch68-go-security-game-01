package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-breach-password-prefix"
)

func testProbeLimits() impl.ProbeLimits {
	return impl.ProbeLimits{
		MaxShards:           4,
		MaxSuffixesPerShard: 8,
		MaxCredentials:      8,
		MaxOpenTickets:      8,
	}
}

func mustEnroll(t *testing.T, d *impl.CredentialProbeDesk, account string) impl.CredentialView {
	t.Helper()
	view, err := d.EnrollCredential(account)
	if err != nil {
		t.Fatalf("EnrollCredential(%q) failed: %v", account, err)
	}
	return view
}

func mustMount(t *testing.T, d *impl.CredentialProbeDesk, prefix string, suffixes []string) impl.ShardView {
	t.Helper()
	view, err := d.MountShard(prefix, suffixes)
	if err != nil {
		t.Fatalf("MountShard(%q) failed: %v", prefix, err)
	}
	return view
}

func mustIssue(t *testing.T, d *impl.CredentialProbeDesk, account string) impl.TicketView {
	t.Helper()
	view, err := d.IssueTicket(account)
	if err != nil {
		t.Fatalf("IssueTicket(%q) failed: %v", account, err)
	}
	return view
}

func TestApplyLimitsRaisesShardCap(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	next := testProbeLimits()
	next.MaxShards = 6
	if err := d.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := d.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	for i := 0; i < 6; i++ {
		mustMount(t, d, fmt.Sprintf("A%d", i), []string{"s1"})
	}
	if count := d.ShardCount(); count != 6 {
		t.Fatalf("ShardCount = %d, want 6", count)
	}
}

func TestApplyLimitsRejectsUnusableBounds(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	cases := []impl.ProbeLimits{
		{MaxShards: 0, MaxSuffixesPerShard: 8, MaxCredentials: 8, MaxOpenTickets: 8},
		{MaxShards: 4, MaxSuffixesPerShard: 0, MaxCredentials: 8, MaxOpenTickets: 8},
		{MaxShards: 4, MaxSuffixesPerShard: 8, MaxCredentials: 0, MaxOpenTickets: 8},
		{MaxShards: 4, MaxSuffixesPerShard: 8, MaxCredentials: 8, MaxOpenTickets: 0},
	}
	for i, limits := range cases {
		if err := d.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := d.Limits(); got != testProbeLimits() {
		t.Fatalf("Limits() = %+v, want the original limits", got)
	}
}

func TestApplyLimitsRejectsShrinkBelowUsage(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	mustMount(t, d, "AA", []string{"s1"})
	mustMount(t, d, "BB", []string{"s1"})
	mustEnroll(t, d, "alice")
	mustEnroll(t, d, "bob")
	mustEnroll(t, d, "carol")

	shrinkCredentials := testProbeLimits()
	shrinkCredentials.MaxCredentials = 2
	if err := d.ApplyLimits(shrinkCredentials); !errors.Is(err, impl.ErrLimitsShrink) {
		t.Fatalf("shrunken credential cap error = %v, want ErrLimitsShrink", err)
	}
	shrinkShards := testProbeLimits()
	shrinkShards.MaxShards = 1
	if err := d.ApplyLimits(shrinkShards); !errors.Is(err, impl.ErrLimitsShrink) {
		t.Fatalf("shrunken shard cap error = %v, want ErrLimitsShrink", err)
	}
	if got := d.Limits(); got != testProbeLimits() {
		t.Fatalf("Limits() = %+v, want the original limits", got)
	}
	if count := d.CredentialCount(); count != 3 {
		t.Fatalf("CredentialCount = %d, want 3", count)
	}
}

func TestMountShardDeduplicatesSuffixes(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	view := mustMount(t, d, "A1B2", []string{"c", "a", "a", "b"})
	if view.Prefix != "A1B2" || view.Suffixes != 3 || view.Revision != 1 {
		t.Fatalf("shard view = %+v, want A1B2 with three suffixes at revision 1", view)
	}
	if stored, ok := d.ShardAt("A1B2"); !ok || stored.Suffixes != 3 {
		t.Fatalf("ShardAt = %+v/%v, want the mounted shard", stored, ok)
	}
	if count := d.ShardCount(); count != 1 {
		t.Fatalf("ShardCount = %d, want 1", count)
	}
	if count := d.SuffixCount(); count != 3 {
		t.Fatalf("SuffixCount = %d, want 3", count)
	}
}

func TestIssueTicketPinsCatalogRevision(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	mustEnroll(t, d, "alice")
	mustMount(t, d, "A1B2", []string{"s1"})
	revision, err := d.AdvanceCatalog()
	if err != nil {
		t.Fatalf("AdvanceCatalog failed: %v", err)
	}
	if revision != 2 {
		t.Fatalf("AdvanceCatalog = %d, want 2", revision)
	}
	ticket := mustIssue(t, d, "alice")
	if ticket.Account != "alice" || ticket.State != impl.TicketIssued || ticket.CatalogRevision != 2 {
		t.Fatalf("ticket = %+v, want an issued ticket at revision 2", ticket)
	}
	if stored, ok := d.TicketAt(ticket.ID); !ok || stored.State != impl.TicketIssued {
		t.Fatalf("TicketAt = %+v/%v, want the issued ticket", stored, ok)
	}
}

func TestSettleTicketQuarantinesOnExposure(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	mustEnroll(t, d, "alice")
	mustMount(t, d, "A1B2", []string{"s1", "s2"})
	ticket := mustIssue(t, d, "alice")
	result, err := d.SettleTicket(ticket.ID, "A1B2", "s2")
	if err != nil {
		t.Fatalf("SettleTicket failed: %v", err)
	}
	if !result.Exposed || result.Account != "alice" || result.Hits != 1 || result.Compared > 4 {
		t.Fatalf("result = %+v, want an exposed first settlement", result)
	}
	if hits := d.Hits("alice"); hits != 1 {
		t.Fatalf("Hits = %d, want 1", hits)
	}
	view, ok := d.CredentialAt("alice")
	if !ok || view.State != impl.CredentialQuarantined || view.Hits != 1 {
		t.Fatalf("CredentialAt = %+v/%v, want a quarantined credential with one hit", view, ok)
	}
	if stored, ok := d.TicketAt(ticket.ID); !ok || stored.State != impl.TicketSettled {
		t.Fatalf("TicketAt = %+v/%v, want the settled ticket", stored, ok)
	}
}

func TestSettleTicketReportsCleanSuffix(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	mustEnroll(t, d, "bob")
	mustMount(t, d, "A1B2", []string{"s1"})
	ticket := mustIssue(t, d, "bob")
	result, err := d.SettleTicket(ticket.ID, "A1B2", "clean")
	if err != nil {
		t.Fatalf("SettleTicket failed: %v", err)
	}
	if result.Exposed || result.Hits != 0 || result.CatalogRevision != 1 {
		t.Fatalf("result = %+v, want a clean settlement at revision 1", result)
	}
	if hits := d.Hits("bob"); hits != 0 {
		t.Fatalf("Hits = %d, want 0", hits)
	}
	if view, ok := d.CredentialAt("bob"); !ok || view.State != impl.CredentialClear {
		t.Fatalf("CredentialAt = %+v/%v, want a clear credential", view, ok)
	}
}

func TestSettleRejectsUnknownTicket(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	mustEnroll(t, d, "dave")
	mustMount(t, d, "A1B2", []string{"s1"})
	if _, err := d.SettleTicket("ticket-missing", "A1B2", "s1"); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("unknown ticket error = %v, want ErrTicketUnknown", err)
	}
	if hits := d.Hits("dave"); hits != 0 {
		t.Fatalf("Hits = %d, want 0 after the rejected settlement", hits)
	}
}

func TestSettleRejectsReusedTicket(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	mustEnroll(t, d, "erin")
	mustMount(t, d, "A1B2", []string{"s1"})
	ticket := mustIssue(t, d, "erin")
	if _, err := d.SettleTicket(ticket.ID, "A1B2", "clean"); err != nil {
		t.Fatalf("first settlement failed: %v", err)
	}
	if _, err := d.SettleTicket(ticket.ID, "A1B2", "s1"); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("reused ticket error = %v, want ErrTicketSettled", err)
	}
	if hits := d.Hits("erin"); hits != 0 {
		t.Fatalf("Hits = %d, want 0 after the reused ticket was rejected", hits)
	}
}

func TestSettleRejectsTicketAfterCatalogAdvance(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	mustEnroll(t, d, "frank")
	mustMount(t, d, "A1B2", []string{"s1"})
	ticket := mustIssue(t, d, "frank")
	if _, err := d.AdvanceCatalog(); err != nil {
		t.Fatalf("AdvanceCatalog failed: %v", err)
	}
	if _, err := d.SettleTicket(ticket.ID, "A1B2", "s1"); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("stale ticket error = %v, want ErrTicketExpired", err)
	}
	if hits := d.Hits("frank"); hits != 0 {
		t.Fatalf("Hits = %d, want 0 after the stale ticket was rejected", hits)
	}
	if stored, ok := d.TicketAt(ticket.ID); !ok || stored.CatalogRevision != 1 {
		t.Fatalf("TicketAt = %+v/%v, want the original revision 1 ticket", stored, ok)
	}
}

func TestQuarantinedCredentialCannotSettle(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	mustEnroll(t, d, "grace")
	mustMount(t, d, "A1B2", []string{"s1"})
	ticket := mustIssue(t, d, "grace")
	if _, err := d.QuarantineCredential("grace"); err != nil {
		t.Fatalf("QuarantineCredential failed: %v", err)
	}
	if _, err := d.SettleTicket(ticket.ID, "A1B2", "s1"); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("quarantined credential error = %v, want ErrCredentialQuarantined", err)
	}
	released, err := d.ReleaseCredential("grace")
	if err != nil || released.State != impl.CredentialClear {
		t.Fatalf("ReleaseCredential = %+v/%v, want a clear credential", released, err)
	}
	next := mustIssue(t, d, "grace")
	if _, err := d.SettleTicket(next.ID, "A1B2", "s1"); err != nil {
		t.Fatalf("settlement after release failed: %v", err)
	}
}

func TestSuffixCapPerShardEnforced(t *testing.T) {
	limits := testProbeLimits()
	limits.MaxSuffixesPerShard = 3
	d := impl.NewCredentialProbeDesk(limits)
	mustMount(t, d, "AA", []string{"1", "2", "3"})
	if _, err := d.MountShard("BB", []string{"1", "2", "3", "4"}); !errors.Is(err, impl.ErrSuffixCap) {
		t.Fatalf("over suffix cap error = %v, want ErrSuffixCap", err)
	}
	if err := d.DropShard("AA"); err != nil {
		t.Fatalf("DropShard failed: %v", err)
	}
	mustMount(t, d, "AA", []string{"1", "2", "3", "4"})
	if count := d.SuffixCount(); count != 4 {
		t.Fatalf("SuffixCount = %d, want 4", count)
	}
}

func TestShardCapEnforced(t *testing.T) {
	limits := testProbeLimits()
	limits.MaxShards = 2
	d := impl.NewCredentialProbeDesk(limits)
	mustMount(t, d, "AA", []string{"s1"})
	mustMount(t, d, "BB", []string{"s1"})
	if _, err := d.MountShard("CC", []string{"s1"}); !errors.Is(err, impl.ErrShardCap) {
		t.Fatalf("over shard cap error = %v, want ErrShardCap", err)
	}
	if err := d.DropShard("AA"); err != nil {
		t.Fatalf("DropShard failed: %v", err)
	}
	mustMount(t, d, "CC", []string{"s1"})
	if count := d.ShardCount(); count != 2 {
		t.Fatalf("ShardCount = %d, want 2", count)
	}
}

func TestOpenTicketCapEnforced(t *testing.T) {
	limits := testProbeLimits()
	limits.MaxOpenTickets = 2
	d := impl.NewCredentialProbeDesk(limits)
	mustEnroll(t, d, "alice")
	mustMount(t, d, "A1B2", []string{"s1"})
	first := mustIssue(t, d, "alice")
	mustIssue(t, d, "alice")
	if _, err := d.IssueTicket("alice"); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("over open ticket cap error = %v, want ErrTicketCap", err)
	}
	if _, err := d.SettleTicket(first.ID, "A1B2", "clean"); err != nil {
		t.Fatalf("settlement failed: %v", err)
	}
	mustIssue(t, d, "alice")
}

func TestExportLedgerRoundTrip(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	mustEnroll(t, d, "alice")
	mustEnroll(t, d, "bob")
	mustMount(t, d, "A1B2", []string{"s1", "s2"})
	ticket := mustIssue(t, d, "alice")
	if _, err := d.SettleTicket(ticket.ID, "A1B2", "s1"); err != nil {
		t.Fatalf("SettleTicket failed: %v", err)
	}
	data, err := d.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	restored := impl.NewCredentialProbeDesk(testProbeLimits())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if view, ok := restored.ShardAt("A1B2"); !ok || view.Suffixes != 2 {
		t.Fatalf("restored shard = %+v/%v, want two suffixes", view, ok)
	}
	if view, ok := restored.CredentialAt("alice"); !ok || view.State != impl.CredentialQuarantined || view.Hits != 1 {
		t.Fatalf("restored credential = %+v/%v, want a quarantined credential with one hit", view, ok)
	}
	if view, ok := restored.TicketAt(ticket.ID); !ok || view.State != impl.TicketSettled {
		t.Fatalf("restored ticket = %+v/%v, want a settled ticket", view, ok)
	}
	if _, err := restored.SettleTicket(ticket.ID, "A1B2", "s2"); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("settled ticket after load error = %v, want ErrTicketSettled", err)
	}
}

func TestLoadLedgerRejectsMalformed(t *testing.T) {
	d := impl.NewCredentialProbeDesk(testProbeLimits())
	mustEnroll(t, d, "alice")
	mustMount(t, d, "A1B2", []string{"s1"})
	data, err := d.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	for _, bad := range [][]byte{nil, data[:len(data)/2], []byte("{broken-ledger")} {
		if err := d.LoadLedger(bad); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(%q) error = %v, want ErrBadLedger", bad, err)
		}
	}
	if _, ok := d.ShardAt("A1B2"); !ok {
		t.Fatalf("shard missing after rejected loads")
	}
	if count := d.CredentialCount(); count != 1 {
		t.Fatalf("CredentialCount = %d, want 1", count)
	}
}

func TestConcurrentDistinctCredentialSettles(t *testing.T) {
	limits := testProbeLimits()
	limits.MaxCredentials = 16
	limits.MaxOpenTickets = 16
	d := impl.NewCredentialProbeDesk(limits)
	mustMount(t, d, "A1B2", []string{"s1"})
	const workers = 8
	accounts := make([]string, workers)
	tickets := make([]string, workers)
	for i := 0; i < workers; i++ {
		accounts[i] = fmt.Sprintf("user-%02d", i)
		mustEnroll(t, d, accounts[i])
		tickets[i] = mustIssue(t, d, accounts[i]).ID
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = d.SettleTicket(tickets[i], "A1B2", "s1")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settlement %d failed: %v", i, err)
		}
	}
	total := 0
	for _, account := range accounts {
		hits := d.Hits(account)
		if hits != 1 {
			t.Fatalf("Hits(%q) = %d, want 1", account, hits)
		}
		total += hits
	}
	if total != workers {
		t.Fatalf("total hits = %d, want %d", total, workers)
	}
}

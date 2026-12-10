package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-password-reset-ledger"
)

func resetTestConfig(ttl, maxTokens, perAccount, sweep int) impl.Config {
	return impl.Config{
		TokenTTL:      int64(ttl),
		MaxTokens:     maxTokens,
		MaxPerAccount: perAccount,
		SweepBatch:    sweep,
	}
}

func resetAccount(i int) string {
	return fmt.Sprintf("account-%02d", i)
}

func mustIssueReset(t *testing.T, ledger *impl.PasswordResetLedger, account string, at int64) impl.ResetTicket {
	t.Helper()
	ticket, err := ledger.Issue(account, at)
	if err != nil {
		t.Fatalf("Issue(%q, %d) failed: %v", account, at, err)
	}
	return ticket
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(impl.Config{})
	want := impl.Config{
		TokenTTL:      900,
		MaxTokens:     50000,
		MaxPerAccount: 5,
		SweepBatch:    4096,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Capacity(); got != 50000 {
		t.Fatalf("Capacity() = %d, want 50000", got)
	}
	if ledger.Sequence() != 0 || ledger.LiveCount() != 0 || ledger.RetainedCount() != 0 || ledger.AccountCount() != 0 {
		t.Fatalf("fresh ledger reports sequence %d, live %d, retained %d, accounts %d; want all zero",
			ledger.Sequence(), ledger.LiveCount(), ledger.RetainedCount(), ledger.AccountCount())
	}
	if _, ok := ledger.NextExpiry(); ok {
		t.Fatalf("NextExpiry() on a fresh ledger reported a deadline")
	}
	if err := ledger.Configure(resetTestConfig(60, 64, 4, 8)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsZeroTokenTTL(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(60, 64, 4, 8))
	if err := ledger.Configure(resetTestConfig(0, 64, 4, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero TTL) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowLiveTokens(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(60, 8, 4, 4))
	for i := 1; i <= 4; i++ {
		mustIssueReset(t, ledger, resetAccount(1), int64(i))
	}
	if err := ledger.Configure(resetTestConfig(60, 3, 4, 4)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below live) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestIssueAssignsSequenceAndDeadline(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(30, 16, 4, 4))
	ticket := mustIssueReset(t, ledger, resetAccount(1), 100)

	if ticket.Account != resetAccount(1) || ticket.Sequence != 1 || ticket.IssuedAt != 100 || ticket.ExpiresAt != 130 || ticket.Superseded != 0 {
		t.Fatalf("ticket = %+v, want account %q, sequence 1, issue 100, expiry 130, no supersession",
			ticket, resetAccount(1))
	}
	if len(ticket.Token) != impl.TokenLength || strings.ToLower(ticket.Token) != ticket.Token {
		t.Fatalf("token = %q, want %d lowercase hexadecimal bytes", ticket.Token, impl.TokenLength)
	}
	if deadline, ok := ledger.NextExpiry(); !ok || deadline != 130 {
		t.Fatalf("NextExpiry() = %d/%v, want 130/true", deadline, ok)
	}

	report, err := ledger.AccountReport(resetAccount(1))
	if err != nil {
		t.Fatalf("AccountReport() failed: %v", err)
	}
	if report.Account != resetAccount(1) || report.Issued != 1 || report.Live != 1 {
		t.Fatalf("account report = %+v, want one issued and one live token", report)
	}
	stats := ledger.Stats()
	if stats.Issued != 1 || stats.Live != 1 || stats.Accounts != 1 || stats.Sequence != 1 || stats.Capacity != 16 {
		t.Fatalf("stats = %+v, want one issued token in one account of capacity 16", stats)
	}
}

func TestConsumeMarksTokenUsed(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(100, 8, 4, 4))
	ticket := mustIssueReset(t, ledger, resetAccount(1), 10)

	consumed, err := ledger.Consume(ticket.Token, 20)
	if err != nil {
		t.Fatalf("Consume() failed: %v", err)
	}
	if consumed != ticket {
		t.Fatalf("Consume() = %+v, want the issued ticket %+v", consumed, ticket)
	}
	status, err := ledger.Inspect(ticket.Token, 21)
	if err != nil {
		t.Fatalf("Inspect() failed: %v", err)
	}
	if status.State != impl.ResetConsumed || status.Sequence != 1 || status.ExpiresAt != 110 {
		t.Fatalf("status = %+v, want a consumed token with sequence 1 and expiry 110", status)
	}
	if _, err := ledger.Consume(ticket.Token, 22); !errors.Is(err, impl.ErrTokenConsumed) {
		t.Fatalf("Consume(replayed) = %v, want %v", err, impl.ErrTokenConsumed)
	}

	stats := ledger.Stats()
	if stats.Issued != 1 || stats.Consumed != 1 || stats.Replayed != 1 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want one issue, one consumption and one replay", stats)
	}
	if got := ledger.RetainedCount(); got != 1 {
		t.Fatalf("RetainedCount() = %d, want the consumed shell retained", got)
	}
}

func TestExpireReportsDueTokens(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(5, 16, 4, 4))
	first := mustIssueReset(t, ledger, resetAccount(1), 10)
	mustIssueReset(t, ledger, resetAccount(1), 12)
	mustIssueReset(t, ledger, resetAccount(2), 20)

	if deadline, ok := ledger.NextExpiry(); !ok || deadline != 15 {
		t.Fatalf("NextExpiry() before expiry = %d/%v, want 15/true", deadline, ok)
	}
	expired, err := ledger.Expire(17)
	if err != nil {
		t.Fatalf("Expire() failed: %v", err)
	}
	if expired != 2 {
		t.Fatalf("Expire() = %d, want 2", expired)
	}
	if deadline, ok := ledger.NextExpiry(); !ok || deadline != 25 {
		t.Fatalf("NextExpiry() after expiry = %d/%v, want 25/true", deadline, ok)
	}

	status, err := ledger.Inspect(first.Token, 18)
	if err != nil {
		t.Fatalf("Inspect() failed: %v", err)
	}
	if status.State != impl.ResetExpired {
		t.Fatalf("status = %+v, want an expired token", status)
	}
	if got := ledger.LiveCount(); got != 1 {
		t.Fatalf("LiveCount() = %d, want the one token of the other account", got)
	}
	report, err := ledger.AccountReport(resetAccount(1))
	if err != nil || report.Issued != 2 || report.Live != 0 || report.Expired != 2 {
		t.Fatalf("account report = %+v/%v, want two issued and two expired tokens", report, err)
	}
	stats := ledger.Stats()
	if stats.Expired != 2 || stats.Live != 1 || stats.Sequence != 3 {
		t.Fatalf("stats = %+v, want two expiries and one live token", stats)
	}
}

func TestConsumeRevokesSiblingTokens(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(100, 16, 5, 4))
	first := mustIssueReset(t, ledger, resetAccount(1), 1)
	second := mustIssueReset(t, ledger, resetAccount(1), 2)
	third := mustIssueReset(t, ledger, resetAccount(1), 3)

	if _, err := ledger.Consume(second.Token, 4); err != nil {
		t.Fatalf("Consume() failed: %v", err)
	}
	status, err := ledger.Inspect(first.Token, 5)
	if err != nil || status.State != impl.ResetRevoked {
		t.Fatalf("first sibling = %+v/%v, want revoked", status, err)
	}
	status, err = ledger.Inspect(third.Token, 5)
	if err != nil || status.State != impl.ResetRevoked {
		t.Fatalf("third sibling = %+v/%v, want revoked", status, err)
	}
	if _, err := ledger.Consume(first.Token, 6); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("Consume(revoked sibling) = %v, want %v", err, impl.ErrTokenRevoked)
	}
	report, err := ledger.AccountReport(resetAccount(1))
	if err != nil || report.Live != 0 || report.Consumed != 1 || report.Revoked != 2 || report.Issued != 3 {
		t.Fatalf("account report = %+v/%v, want one consumed and two revoked tokens", report, err)
	}
	stats := ledger.Stats()
	if stats.Consumed != 1 || stats.Revoked != 2 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want one consumption and two sibling revocations", stats)
	}
}

func TestRevokeAccountCascadesToLiveTokens(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(100, 16, 4, 4))
	first := mustIssueReset(t, ledger, resetAccount(1), 10)
	mustIssueReset(t, ledger, resetAccount(1), 11)
	other := mustIssueReset(t, ledger, resetAccount(2), 12)

	revoked, err := ledger.RevokeAccount(resetAccount(1), 20)
	if err != nil {
		t.Fatalf("RevokeAccount() failed: %v", err)
	}
	if revoked != 2 {
		t.Fatalf("RevokeAccount() = %d, want 2", revoked)
	}
	if got := ledger.LiveCount(); got != 1 {
		t.Fatalf("LiveCount() = %d, want the other account's token", got)
	}
	status, err := ledger.Inspect(first.Token, 21)
	if err != nil || status.State != impl.ResetRevoked {
		t.Fatalf("status = %+v/%v, want a revoked token", status, err)
	}
	if _, err := ledger.Consume(first.Token, 21); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("Consume(revoked) = %v, want %v", err, impl.ErrTokenRevoked)
	}
	report, err := ledger.AccountReport(resetAccount(1))
	if err != nil || report.Live != 0 || report.Revoked != 2 {
		t.Fatalf("account report = %+v/%v, want no live and two revoked tokens", report, err)
	}
	if _, err := ledger.RevokeAccount("account-99", 22); !errors.Is(err, impl.ErrAccountUnknown) {
		t.Fatalf("RevokeAccount(unknown) = %v, want %v", err, impl.ErrAccountUnknown)
	}
	stats := ledger.Stats()
	if stats.Issued != 3 || stats.Revoked != 2 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want three issues, two revocations and one live token", stats)
	}
	if _, err := ledger.Consume(other.Token, 23); err != nil {
		t.Fatalf("Consume(other account) failed: %v", err)
	}
}

func TestIssueRejectsInvalidAccount(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(10, 8, 4, 4))
	cases := []string{
		"",
		strings.Repeat("a", impl.MaxAccountIDBytes+1),
		"bad account",
	}
	for _, account := range cases {
		if _, err := ledger.Issue(account, 1); !errors.Is(err, impl.ErrInvalidAccount) {
			t.Fatalf("Issue(%q) = %v, want %v", account, err, impl.ErrInvalidAccount)
		}
	}
	if _, err := ledger.IssueBatch("", 2, 1); !errors.Is(err, impl.ErrInvalidAccount) {
		t.Fatalf("IssueBatch(invalid account) = %v, want %v", err, impl.ErrInvalidAccount)
	}
	stats := ledger.Stats()
	if stats.Invalid != 4 || stats.Issued != 0 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want four invalid attempts and no issued token", stats)
	}
}

func TestConsumeRejectsMalformedToken(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(10, 8, 4, 4))
	cases := []string{
		"",
		"abc",
		strings.Repeat("A", impl.TokenLength),
		strings.Repeat("g", impl.TokenLength),
		strings.Repeat("a", impl.TokenLength+1),
	}
	for _, token := range cases {
		if _, err := ledger.Consume(token, 1); !errors.Is(err, impl.ErrInvalidToken) {
			t.Fatalf("Consume(%q) = %v, want %v", token, err, impl.ErrInvalidToken)
		}
	}
	if _, err := ledger.Inspect(strings.Repeat("Z", impl.TokenLength), 1); !errors.Is(err, impl.ErrInvalidToken) {
		t.Fatalf("Inspect(invalid) = %v, want %v", err, impl.ErrInvalidToken)
	}
	stats := ledger.Stats()
	if stats.Invalid != uint64(len(cases)+1) || stats.Issued != 0 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want rejected tokens only", stats)
	}
}

func TestConsumeRejectsReplayedToken(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(100, 8, 4, 4))
	ticket := mustIssueReset(t, ledger, resetAccount(1), 10)
	if _, err := ledger.Consume(ticket.Token, 11); err != nil {
		t.Fatalf("first Consume() failed: %v", err)
	}
	if _, err := ledger.Consume(ticket.Token, 12); !errors.Is(err, impl.ErrTokenConsumed) {
		t.Fatalf("second Consume() = %v, want %v", err, impl.ErrTokenConsumed)
	}
	status, err := ledger.Inspect(ticket.Token, 13)
	if err != nil || status.State != impl.ResetConsumed {
		t.Fatalf("status = %+v/%v, want a consumed token", status, err)
	}
	stats := ledger.Stats()
	if stats.Consumed != 1 || stats.Replayed != 1 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want one consumption and one replay", stats)
	}
	if got := ledger.RetainedCount(); got != 1 {
		t.Fatalf("RetainedCount() = %d, want the consumed shell retained", got)
	}
}

func TestAccountCapSupersedesOldestToken(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(100, 10, 2, 4))
	first := mustIssueReset(t, ledger, resetAccount(1), 1)
	mustIssueReset(t, ledger, resetAccount(1), 2)
	third := mustIssueReset(t, ledger, resetAccount(1), 3)

	if third.Sequence != 3 || third.Superseded != 1 {
		t.Fatalf("third ticket = %+v, want sequence 3 with one supersession", third)
	}
	if _, err := ledger.Consume(first.Token, 4); !errors.Is(err, impl.ErrTokenSuperseded) {
		t.Fatalf("Consume(superseded) = %v, want %v", err, impl.ErrTokenSuperseded)
	}
	if got := ledger.LiveCount(); got != 2 {
		t.Fatalf("LiveCount() = %d, want 2", got)
	}
	if got := ledger.RetainedCount(); got != 3 {
		t.Fatalf("RetainedCount() = %d, want 3", got)
	}
	report, err := ledger.AccountReport(resetAccount(1))
	if err != nil || report.Live != 2 || report.Superseded != 1 || report.Issued != 3 {
		t.Fatalf("account report = %+v/%v, want three issued with one superseded", report, err)
	}
	stats := ledger.Stats()
	if stats.Superseded != 1 || stats.Live != 2 || stats.Sequence != 3 {
		t.Fatalf("stats = %+v, want one supersession and two live tokens", stats)
	}
}

func TestGlobalCapSupersedesOldestToken(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(100, 3, 5, 4))
	oldest := mustIssueReset(t, ledger, resetAccount(1), 1)
	mustIssueReset(t, ledger, resetAccount(1), 2)
	mustIssueReset(t, ledger, resetAccount(2), 3)
	newest := mustIssueReset(t, ledger, resetAccount(2), 4)

	if newest.Sequence != 4 || newest.Superseded != 1 {
		t.Fatalf("newest ticket = %+v, want sequence 4 with one supersession", newest)
	}
	if _, err := ledger.Consume(oldest.Token, 5); !errors.Is(err, impl.ErrTokenSuperseded) {
		t.Fatalf("Consume(superseded) = %v, want %v", err, impl.ErrTokenSuperseded)
	}
	if got := ledger.LiveCount(); got != 3 {
		t.Fatalf("LiveCount() = %d, want 3", got)
	}
	firstReport, err := ledger.AccountReport(resetAccount(1))
	if err != nil || firstReport.Live != 1 || firstReport.Superseded != 1 {
		t.Fatalf("first account report = %+v/%v, want one live and one superseded", firstReport, err)
	}
	secondReport, err := ledger.AccountReport(resetAccount(2))
	if err != nil || secondReport.Live != 2 || secondReport.Superseded != 0 {
		t.Fatalf("second account report = %+v/%v, want two live tokens", secondReport, err)
	}
	stats := ledger.Stats()
	if stats.Issued != 4 || stats.Superseded != 1 || stats.Live != 3 {
		t.Fatalf("stats = %+v, want four issues, one supersession and three live", stats)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(100, 16, 4, 4))
	first := mustIssueReset(t, ledger, resetAccount(1), 10)
	second := mustIssueReset(t, ledger, resetAccount(1), 11)
	third := mustIssueReset(t, ledger, resetAccount(2), 12)
	if _, err := ledger.Consume(first.Token, 20); err != nil {
		t.Fatalf("Consume() before snapshot failed: %v", err)
	}
	fourth := mustIssueReset(t, ledger, resetAccount(1), 21)

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	if _, err := ledger.Revoke(fourth.Token, 30); err != nil {
		t.Fatalf("Revoke() after snapshot failed: %v", err)
	}
	mustIssueReset(t, ledger, resetAccount(2), 31)

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := ledger.Sequence(); got != 4 {
		t.Fatalf("Sequence() after restore = %d, want 4", got)
	}
	if got := ledger.LiveCount(); got != 2 {
		t.Fatalf("LiveCount() after restore = %d, want 2", got)
	}
	if got := ledger.RetainedCount(); got != 4 {
		t.Fatalf("RetainedCount() after restore = %d, want 4", got)
	}
	if got := ledger.AccountCount(); got != 2 {
		t.Fatalf("AccountCount() after restore = %d, want 2", got)
	}
	status, err := ledger.Inspect(first.Token, 40)
	if err != nil || status.State != impl.ResetConsumed {
		t.Fatalf("restored first token = %+v/%v, want consumed", status, err)
	}
	status, err = ledger.Inspect(second.Token, 40)
	if err != nil || status.State != impl.ResetRevoked {
		t.Fatalf("restored second token = %+v/%v, want the sibling revocation kept", status, err)
	}
	status, err = ledger.Inspect(fourth.Token, 40)
	if err != nil || status.State != impl.ResetLive {
		t.Fatalf("restored fourth token = %+v/%v, want the post-snapshot revocation gone", status, err)
	}

	if _, err := ledger.Consume(fourth.Token, 40); err != nil {
		t.Fatalf("Consume() after restore failed: %v", err)
	}
	if _, err := ledger.Inspect(third.Token, 41); err != nil {
		t.Fatalf("Inspect(other account) failed: %v", err)
	}
	stats := ledger.Stats()
	if stats.Issued != 4 || stats.Consumed != 2 || stats.Revoked != 1 || stats.Restores != 1 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want the restored counters continued by one consumption", stats)
	}

	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	status, err = ledger.Inspect(fourth.Token, 42)
	if err != nil || status.State != impl.ResetConsumed {
		t.Fatalf("state after broken restore = %+v/%v, want the previous state kept", status, err)
	}
}

func TestConcurrentDistinctTokensConsumeOnce(t *testing.T) {
	ledger := impl.NewPasswordResetLedger(resetTestConfig(100, 64, 32, 8))

	const workers = 32
	tickets := make([]impl.ResetTicket, 0, workers)
	for i := 0; i < workers; i++ {
		tickets = append(tickets, mustIssueReset(t, ledger, resetAccount(i), int64(i+1)))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := ledger.Consume(tickets[i].Token, 50); err != nil {
				errs <- fmt.Errorf("Consume(%q): %w", tickets[i].Token, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent consumptions failed: %v", failed, <-errs)
	}

	stats := ledger.Stats()
	if stats.Issued != workers || stats.Consumed != workers || stats.Live != 0 || stats.Sequence != workers || stats.Accounts != workers {
		t.Fatalf("stats = %+v, want %d consumptions in %d accounts", stats, workers, workers)
	}
	sequences := make(map[uint64]struct{}, workers)
	for _, ticket := range tickets {
		status, err := ledger.Inspect(ticket.Token, 60)
		if err != nil || status.State != impl.ResetConsumed {
			t.Fatalf("status(%q) = %+v/%v, want consumed", ticket.Token, status, err)
		}
		sequences[ticket.Sequence] = struct{}{}
	}
	if len(sequences) != workers {
		t.Fatalf("distinct sequences = %d, want %d", len(sequences), workers)
	}
}

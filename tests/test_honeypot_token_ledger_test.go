package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-honeypot-token-ledger"
)

func ledgerConfig(tokenTTL, maxLive, sweepBatch int) impl.Config {
	return impl.Config{
		TokenTTL:   int64(tokenTTL),
		MaxLive:    maxLive,
		SweepBatch: sweepBatch,
	}
}

func trapID(i int) string {
	return fmt.Sprintf("trap-%02d", i)
}

func sessionID(i int) string {
	return fmt.Sprintf("session-%02d", i)
}

func mustRegisterTrap(t *testing.T, ledger *impl.TokenLedger, trap string, capacity int, at int64) impl.TrapRecord {
	t.Helper()
	record, err := ledger.RegisterTrap(trap, capacity, at)
	if err != nil {
		t.Fatalf("RegisterTrap(%q, %d, %d) failed: %v", trap, capacity, at, err)
	}
	return record
}

func mustMint(t *testing.T, ledger *impl.TokenLedger, trap string, at int64) impl.TokenRecord {
	t.Helper()
	record, err := ledger.Mint(trap, at)
	if err != nil {
		t.Fatalf("Mint(%q, %d) failed: %v", trap, at, err)
	}
	return record
}

func mustRedeem(t *testing.T, ledger *impl.TokenLedger, token, session string, at int64) impl.HitRecord {
	t.Helper()
	hit, err := ledger.Redeem(token, session, at)
	if err != nil {
		t.Fatalf("Redeem(%q, %q, %d) failed: %v", token, session, at, err)
	}
	return hit
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewTokenLedger(impl.Config{})
	want := impl.Config{TokenTTL: 300, MaxLive: 50000, SweepBatch: 4096}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if ledger.LiveCount() != 0 || ledger.RetainedCount() != 0 || ledger.SessionCount() != 0 || ledger.TrapCount() != 0 || ledger.Sequence() != 0 {
		t.Fatalf("fresh ledger reports live %d, retained %d, sessions %d, traps %d, sequence %d; want all zero",
			ledger.LiveCount(), ledger.RetainedCount(), ledger.SessionCount(), ledger.TrapCount(), ledger.Sequence())
	}
	if err := ledger.Configure(ledgerConfig(10, 64, 8)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(10, 64, 8))
	if err := ledger.Configure(ledgerConfig(0, 64, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero TTL) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(ledgerConfig(86401, 64, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized TTL) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(ledgerConfig(10, 0, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero live ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(ledgerConfig(10, 1000001, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized live ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(ledgerConfig(10, 64, 0)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero sweep batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowLiveTokens(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(10, 8, 4))
	mustRegisterTrap(t, ledger, trapID(1), 8, 1)
	mustMint(t, ledger, trapID(1), 2)
	mustMint(t, ledger, trapID(1), 3)
	mustMint(t, ledger, trapID(1), 4)
	if err := ledger.Configure(ledgerConfig(10, 2, 4)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below live tokens) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestRegisterTrapAssignsSequence(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(10, 64, 4))

	record := mustRegisterTrap(t, ledger, trapID(1), 16, 100)
	wantRecord := impl.TrapRecord{Trap: trapID(1), Capacity: 16, Sequence: 1, RegisteredAt: 100, Live: 0}
	if record != wantRecord {
		t.Fatalf("RegisterTrap() = %+v, want %+v", record, wantRecord)
	}
	if ledger.TrapCount() != 1 || ledger.Sequence() != 1 {
		t.Fatalf("gauges = traps %d, sequence %d; want 1 and 1", ledger.TrapCount(), ledger.Sequence())
	}
	summary, err := ledger.TrapReport(trapID(1))
	if err != nil {
		t.Fatalf("TrapReport() failed: %v", err)
	}
	wantSummary := impl.TrapSummary{
		Trap:         trapID(1),
		Capacity:     16,
		Live:         0,
		Minted:       0,
		Redeemed:     0,
		Revoked:      0,
		Expired:      0,
		Sequence:     1,
		RegisteredAt: 100,
	}
	if summary != wantSummary {
		t.Fatalf("TrapReport() = %+v, want %+v", summary, wantSummary)
	}
	recent, err := ledger.RecentTraps(1)
	if err != nil || len(recent) != 1 || recent[0].Trap != trapID(1) {
		t.Fatalf("RecentTraps(1) = %+v/%v, want only %q", recent, err, trapID(1))
	}
	stats := ledger.Stats()
	if stats.RegisteredTraps != 1 || stats.Traps != 1 || stats.Capacity != 64 {
		t.Fatalf("Stats() = %+v, want one trap of capacity 64", stats)
	}
}

func TestMintAssignsTokenAndExpiry(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(10, 64, 4))
	mustRegisterTrap(t, ledger, trapID(1), 8, 1)

	record := mustMint(t, ledger, trapID(1), 100)
	if record.Trap != trapID(1) || record.Sequence != 2 || record.IssuedAt != 100 || record.ExpiresAt != 110 {
		t.Fatalf("Mint() = %+v, want the second sequence from 100 to 110", record)
	}
	if !strings.HasPrefix(record.Token, impl.TokenPrefix) || len(record.Token) != impl.TokenLength {
		t.Fatalf("token = %q, want prefix %q and length %d", record.Token, impl.TokenPrefix, impl.TokenLength)
	}
	for _, ch := range record.Token[len(impl.TokenPrefix):] {
		if !strings.ContainsRune("0123456789abcdef", ch) {
			t.Fatalf("token = %q, want lowercase hexadecimal digits after the prefix", record.Token)
		}
	}

	status, err := ledger.Peek(record.Token, 105)
	if err != nil {
		t.Fatalf("Peek() failed: %v", err)
	}
	wantStatus := impl.TokenStatus{
		Token:     record.Token,
		Trap:      trapID(1),
		State:     impl.TokenLive,
		Sequence:  2,
		IssuedAt:  100,
		ExpiresAt: 110,
	}
	if status != wantStatus {
		t.Fatalf("Peek() = %+v, want %+v", status, wantStatus)
	}
	if got := ledger.LiveCount(); got != 1 {
		t.Fatalf("LiveCount() = %d, want 1", got)
	}
	summary, err := ledger.TrapReport(trapID(1))
	if err != nil || summary.Live != 1 || summary.Minted != 1 {
		t.Fatalf("TrapReport() = %+v/%v, want one live minted token", summary, err)
	}
	stats := ledger.Stats()
	if stats.Minted != 1 || stats.Live != 1 || stats.Traps != 1 {
		t.Fatalf("Stats() = %+v, want one live minted token", stats)
	}
}

func TestMintBatchPreservesOrder(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(10, 64, 4))
	mustRegisterTrap(t, ledger, trapID(1), 8, 1)

	records, err := ledger.MintBatch(trapID(1), 3, 50)
	if err != nil {
		t.Fatalf("MintBatch() failed: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("len(records) = %d, want 3", len(records))
	}
	seen := make(map[string]struct{}, len(records))
	for i, record := range records {
		wantSequence := uint64(i + 2)
		if record.Sequence != wantSequence || record.IssuedAt != 50 || record.ExpiresAt != 60 || record.Trap != trapID(1) {
			t.Fatalf("record %d = %+v, want sequence %d from 50 to 60", i, record, wantSequence)
		}
		if _, duplicate := seen[record.Token]; duplicate {
			t.Fatalf("record %d repeats token %q", i, record.Token)
		}
		seen[record.Token] = struct{}{}
	}
	if got := ledger.LiveCount(); got != 3 {
		t.Fatalf("LiveCount() = %d, want 3", got)
	}
	summary, err := ledger.TrapReport(trapID(1))
	if err != nil || summary.Live != 3 || summary.Minted != 3 {
		t.Fatalf("TrapReport() = %+v/%v, want three live minted tokens", summary, err)
	}

	if _, err := ledger.MintBatch(trapID(1), 0, 51); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("MintBatch(zero) = %v, want %v", err, impl.ErrInvalidCount)
	}
	if _, err := ledger.MintBatch(trapID(1), impl.MaxMintBatch+1, 51); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("MintBatch(oversized) = %v, want %v", err, impl.ErrInvalidCount)
	}
	if got := ledger.LiveCount(); got != 3 {
		t.Fatalf("LiveCount() after rejected batches = %d, want 3", got)
	}
	stats := ledger.Stats()
	if stats.Minted != 3 || stats.Invalid != 2 || stats.Live != 3 {
		t.Fatalf("Stats() = %+v, want three mints and two structural rejections", stats)
	}
}

func TestRedeemBurnsTokenAndRecordsSession(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(10, 64, 4))
	mustRegisterTrap(t, ledger, trapID(1), 8, 1)
	record := mustMint(t, ledger, trapID(1), 100)

	hit := mustRedeem(t, ledger, record.Token, sessionID(1), 105)
	wantHit := impl.HitRecord{
		Token:         record.Token,
		Trap:          trapID(1),
		Session:       sessionID(1),
		Sequence:      3,
		TokenSequence: 2,
		At:            105,
	}
	if hit != wantHit {
		t.Fatalf("Redeem() = %+v, want %+v", hit, wantHit)
	}
	status, err := ledger.Peek(record.Token, 106)
	if err != nil || status.State != impl.TokenSpent {
		t.Fatalf("Peek() = %+v/%v, want a spent token", status, err)
	}
	if _, err := ledger.Redeem(record.Token, sessionID(2), 107); !errors.Is(err, impl.ErrTokenSpent) {
		t.Fatalf("Redeem(replayed) = %v, want %v", err, impl.ErrTokenSpent)
	}

	summary, err := ledger.SessionReport(sessionID(1))
	if err != nil {
		t.Fatalf("SessionReport() failed: %v", err)
	}
	wantSummary := impl.SessionSummary{
		Session:  sessionID(1),
		Hits:     1,
		Traps:    1,
		FirstAt:  105,
		LastAt:   105,
		Settled:  false,
		Sequence: 3,
	}
	if summary != wantSummary {
		t.Fatalf("SessionReport() = %+v, want %+v", summary, wantSummary)
	}
	hits, err := ledger.SessionHits(sessionID(1), 10)
	if err != nil || len(hits) != 1 || hits[0] != hit {
		t.Fatalf("SessionHits() = %+v/%v, want the recorded hit", hits, err)
	}
	stats := ledger.Stats()
	if stats.Minted != 1 || stats.Redeemed != 1 || stats.Live != 0 || stats.Sessions != 1 {
		t.Fatalf("Stats() = %+v, want one mint, one redemption and one session", stats)
	}
	trapSummary, err := ledger.TrapReport(trapID(1))
	if err != nil || trapSummary.Live != 0 || trapSummary.Redeemed != 1 {
		t.Fatalf("TrapReport() = %+v/%v, want one redeemed token and no live token", trapSummary, err)
	}
}

func TestRedeemRejectsExpiredAndRevoked(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(10, 64, 4))
	mustRegisterTrap(t, ledger, trapID(1), 8, 1)
	first := mustMint(t, ledger, trapID(1), 100)

	status, err := ledger.Peek(first.Token, 110)
	if err != nil || status.State != impl.TokenExpired {
		t.Fatalf("Peek(at expiry) = %+v/%v, want expired", status, err)
	}
	if _, err := ledger.Redeem(first.Token, sessionID(1), 110); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("Redeem(expired) = %v, want %v", err, impl.ErrTokenExpired)
	}

	second := mustMint(t, ledger, trapID(1), 115)
	if second.Sequence != 3 || second.ExpiresAt != 125 {
		t.Fatalf("second Mint() = %+v, want sequence 3 expiring at 125", second)
	}
	revoked, err := ledger.Revoke(second.Token, 120)
	if err != nil {
		t.Fatalf("Revoke() failed: %v", err)
	}
	if revoked != second {
		t.Fatalf("Revoke() = %+v, want the minted record %+v", revoked, second)
	}
	if _, err := ledger.Redeem(second.Token, sessionID(1), 121); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("Redeem(revoked) = %v, want %v", err, impl.ErrTokenRevoked)
	}
	status, err = ledger.Peek(second.Token, 122)
	if err != nil || status.State != impl.TokenRevoked {
		t.Fatalf("Peek(revoked) = %+v/%v, want revoked", status, err)
	}
	stats := ledger.Stats()
	if stats.Minted != 2 || stats.Expired != 1 || stats.Revoked != 1 || stats.Live != 0 {
		t.Fatalf("Stats() = %+v, want one expiry and one revocation", stats)
	}
}

func TestRevokeTrapRevokesOnlyLiveTokens(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(10, 64, 4))
	mustRegisterTrap(t, ledger, trapID(1), 8, 1)
	tokens := make([]impl.TokenRecord, 0, 3)
	for i := 0; i < 3; i++ {
		tokens = append(tokens, mustMint(t, ledger, trapID(1), int64(10+i)))
	}
	mustRedeem(t, ledger, tokens[1].Token, sessionID(1), 20)

	revoked, err := ledger.RevokeTrap(trapID(1), 21)
	if err != nil {
		t.Fatalf("RevokeTrap() failed: %v", err)
	}
	if revoked != 2 {
		t.Fatalf("RevokeTrap() = %d, want 2", revoked)
	}
	for i, want := range []impl.TokenState{impl.TokenRevoked, impl.TokenSpent, impl.TokenRevoked} {
		status, err := ledger.Peek(tokens[i].Token, 22)
		if err != nil || status.State != want {
			t.Fatalf("token %d = %+v/%v, want state %v", i, status, err, want)
		}
	}
	summary, err := ledger.TrapReport(trapID(1))
	if err != nil || summary.Live != 0 || summary.Minted != 3 || summary.Redeemed != 1 || summary.Revoked != 2 {
		t.Fatalf("TrapReport() = %+v/%v, want three minted, one redeemed and two revoked", summary, err)
	}
	stats := ledger.Stats()
	if stats.Revoked != 2 || stats.Redeemed != 1 || stats.Live != 0 {
		t.Fatalf("Stats() = %+v, want two revocations and one redemption", stats)
	}
}

func TestSessionSettlesExactlyOnce(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(100, 16, 4))
	mustRegisterTrap(t, ledger, trapID(1), 4, 1)
	first := mustMint(t, ledger, trapID(1), 10)
	second := mustMint(t, ledger, trapID(1), 11)
	mustRedeem(t, ledger, first.Token, sessionID(1), 20)
	mustRedeem(t, ledger, second.Token, sessionID(1), 30)

	summary, err := ledger.SessionReport(sessionID(1))
	if err != nil || summary.Hits != 2 || summary.Traps != 1 || summary.FirstAt != 20 || summary.LastAt != 30 || summary.Settled || summary.Sequence != 4 {
		t.Fatalf("SessionReport() = %+v/%v, want two hits in one session created at sequence 4", summary, err)
	}
	settlement, err := ledger.SettleSession(sessionID(1), 40)
	if err != nil {
		t.Fatalf("SettleSession() failed: %v", err)
	}
	wantSettlement := impl.Settlement{
		Session:   sessionID(1),
		Hits:      2,
		Traps:     1,
		FirstAt:   20,
		LastAt:    30,
		SettledAt: 40,
		Sequence:  6,
	}
	if settlement != wantSettlement {
		t.Fatalf("SettleSession() = %+v, want %+v", settlement, wantSettlement)
	}
	if _, err := ledger.SettleSession(sessionID(1), 41); !errors.Is(err, impl.ErrSessionSettled) {
		t.Fatalf("SettleSession(again) = %v, want %v", err, impl.ErrSessionSettled)
	}

	third := mustMint(t, ledger, trapID(1), 42)
	if third.Sequence != 7 {
		t.Fatalf("mint after settlement sequence = %d, want 7", third.Sequence)
	}
	if _, err := ledger.Redeem(third.Token, sessionID(1), 43); !errors.Is(err, impl.ErrSessionSettled) {
		t.Fatalf("Redeem(settled session) = %v, want %v", err, impl.ErrSessionSettled)
	}
	status, err := ledger.Peek(third.Token, 44)
	if err != nil || status.State != impl.TokenLive {
		t.Fatalf("Peek(rejected redemption) = %+v/%v, want the token still live", status, err)
	}
	summary, err = ledger.SessionReport(sessionID(1))
	if err != nil || !summary.Settled || summary.Hits != 2 {
		t.Fatalf("SessionReport() = %+v/%v, want two settled hits", summary, err)
	}
	stats := ledger.Stats()
	if stats.Settled != 1 || stats.Minted != 3 || stats.Redeemed != 2 || stats.Live != 1 {
		t.Fatalf("Stats() = %+v, want one settlement and one rejected redemption", stats)
	}
}

func TestDropSessionRequiresSettlement(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(100, 16, 4))
	mustRegisterTrap(t, ledger, trapID(1), 4, 1)
	record := mustMint(t, ledger, trapID(1), 10)
	mustRedeem(t, ledger, record.Token, sessionID(1), 20)

	if _, err := ledger.DropSession(sessionID(1)); !errors.Is(err, impl.ErrSessionActive) {
		t.Fatalf("DropSession(active) = %v, want %v", err, impl.ErrSessionActive)
	}
	if _, err := ledger.SettleSession(sessionID(1), 30); err != nil {
		t.Fatalf("SettleSession() failed: %v", err)
	}
	freed, err := ledger.DropSession(sessionID(1))
	if err != nil {
		t.Fatalf("DropSession(settled) failed: %v", err)
	}
	if freed != 1 {
		t.Fatalf("DropSession() = %d, want 1", freed)
	}
	if _, err := ledger.SessionReport(sessionID(1)); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("SessionReport(dropped) = %v, want %v", err, impl.ErrSessionUnknown)
	}
	if _, err := ledger.SessionHits(sessionID(1), 10); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("SessionHits(dropped) = %v, want %v", err, impl.ErrSessionUnknown)
	}
	if got := ledger.SessionCount(); got != 0 {
		t.Fatalf("SessionCount() = %d, want 0", got)
	}
	if stats := ledger.Stats(); stats.Settled != 1 {
		t.Fatalf("Stats() = %+v, want one settlement", stats)
	}
}

func TestTrapCapacityRejectsMint(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(100, 64, 4))
	mustRegisterTrap(t, ledger, trapID(1), 2, 1)
	first := mustMint(t, ledger, trapID(1), 10)
	mustMint(t, ledger, trapID(1), 11)

	if _, err := ledger.Mint(trapID(1), 12); !errors.Is(err, impl.ErrTrapCapacity) {
		t.Fatalf("Mint(over trap capacity) = %v, want %v", err, impl.ErrTrapCapacity)
	}
	if got := ledger.LiveCount(); got != 2 {
		t.Fatalf("LiveCount() = %d, want 2", got)
	}
	mustRedeem(t, ledger, first.Token, sessionID(1), 20)
	if got := ledger.LiveCount(); got != 1 {
		t.Fatalf("LiveCount() after redemption = %d, want 1", got)
	}
	third := mustMint(t, ledger, trapID(1), 21)
	if third.Sequence != 5 {
		t.Fatalf("mint after redemption sequence = %d, want 5", third.Sequence)
	}
	summary, err := ledger.TrapReport(trapID(1))
	if err != nil || summary.Capacity != 2 || summary.Live != 2 || summary.Minted != 3 || summary.Redeemed != 1 {
		t.Fatalf("TrapReport() = %+v/%v, want capacity 2 with three minted and one redeemed", summary, err)
	}
	stats := ledger.Stats()
	if stats.Minted != 3 || stats.Redeemed != 1 || stats.Live != 2 {
		t.Fatalf("Stats() = %+v, want three mints, one redemption and two live", stats)
	}
}

func TestGlobalLiveCeilingAcrossTraps(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(100, 3, 4))
	mustRegisterTrap(t, ledger, trapID(1), 5, 1)
	mustRegisterTrap(t, ledger, trapID(2), 5, 2)
	first := mustMint(t, ledger, trapID(1), 10)
	mustMint(t, ledger, trapID(2), 11)
	mustMint(t, ledger, trapID(1), 12)

	if _, err := ledger.Mint(trapID(2), 13); !errors.Is(err, impl.ErrTokenBudget) {
		t.Fatalf("Mint(over live ceiling) = %v, want %v", err, impl.ErrTokenBudget)
	}
	if _, err := ledger.MintBatch(trapID(2), 2, 14); !errors.Is(err, impl.ErrTokenBudget) {
		t.Fatalf("MintBatch(over live ceiling) = %v, want %v", err, impl.ErrTokenBudget)
	}
	if got := ledger.LiveCount(); got != 3 {
		t.Fatalf("LiveCount() after rejected batch = %d, want 3", got)
	}

	if _, err := ledger.Revoke(first.Token, 20); err != nil {
		t.Fatalf("Revoke() failed: %v", err)
	}
	if got := ledger.LiveCount(); got != 2 {
		t.Fatalf("LiveCount() after revocation = %d, want 2", got)
	}
	fourth := mustMint(t, ledger, trapID(2), 21)
	if fourth.Sequence != 6 || fourth.ExpiresAt != 121 {
		t.Fatalf("mint after revocation = %+v, want sequence 6 expiring at 121", fourth)
	}
	stats := ledger.Stats()
	if stats.Minted != 4 || stats.Revoked != 1 || stats.Live != 3 || stats.Capacity != 3 {
		t.Fatalf("Stats() = %+v, want four mints, one revocation and three live", stats)
	}
}

func TestSnapshotRestorePreservesLedgerAndSessions(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(100, 16, 4))
	mustRegisterTrap(t, ledger, trapID(1), 8, 100)
	tokens, err := ledger.MintBatch(trapID(1), 3, 100)
	if err != nil {
		t.Fatalf("MintBatch() failed: %v", err)
	}
	if len(tokens) != 3 {
		t.Fatalf("len(tokens) = %d, want 3", len(tokens))
	}
	mustRedeem(t, ledger, tokens[0].Token, sessionID(1), 110)
	if _, err := ledger.Revoke(tokens[1].Token, 111); err != nil {
		t.Fatalf("Revoke() failed: %v", err)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	mustRedeem(t, ledger, tokens[2].Token, sessionID(1), 120)
	if _, err := ledger.SettleSession(sessionID(1), 121); err != nil {
		t.Fatalf("SettleSession() after snapshot failed: %v", err)
	}
	if freed, err := ledger.DropTrap(trapID(1), 122); err != nil || freed != 3 {
		t.Fatalf("DropTrap() after snapshot = %d/%v, want 3", freed, err)
	}
	mustRegisterTrap(t, ledger, trapID(2), 8, 123)

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := ledger.Sequence(); got != 5 {
		t.Fatalf("Sequence() after restore = %d, want 5", got)
	}
	if ledger.TrapCount() != 1 || ledger.SessionCount() != 1 || ledger.LiveCount() != 1 || ledger.RetainedCount() != 3 {
		t.Fatalf("gauges after restore = traps %d, sessions %d, live %d, retained %d; want 1, 1, 1, 3",
			ledger.TrapCount(), ledger.SessionCount(), ledger.LiveCount(), ledger.RetainedCount())
	}
	for i, want := range []impl.TokenState{impl.TokenSpent, impl.TokenRevoked, impl.TokenLive} {
		status, err := ledger.Peek(tokens[i].Token, 125)
		if err != nil || status.State != want {
			t.Fatalf("restored token %d = %+v/%v, want state %v", i, status, err, want)
		}
	}
	trapSummary, err := ledger.TrapReport(trapID(1))
	if err != nil || trapSummary.Live != 1 || trapSummary.Minted != 3 || trapSummary.Redeemed != 1 || trapSummary.Revoked != 1 || trapSummary.Capacity != 8 {
		t.Fatalf("restored trap = %+v/%v, want one live token with three minted", trapSummary, err)
	}
	sessionSummary, err := ledger.SessionReport(sessionID(1))
	if err != nil || sessionSummary.Hits != 1 || sessionSummary.Traps != 1 || sessionSummary.FirstAt != 110 || sessionSummary.LastAt != 110 || sessionSummary.Settled || sessionSummary.Sequence != 5 {
		t.Fatalf("restored session = %+v/%v, want one unsettled hit", sessionSummary, err)
	}

	hit := mustRedeem(t, ledger, tokens[2].Token, sessionID(1), 130)
	if hit.Sequence != 6 || hit.TokenSequence != 4 || hit.At != 130 {
		t.Fatalf("Redeem() after restore = %+v, want sequence 6 for token sequence 4", hit)
	}
	settlement, err := ledger.SettleSession(sessionID(1), 131)
	if err != nil {
		t.Fatalf("SettleSession() after restore failed: %v", err)
	}
	if settlement.Hits != 2 || settlement.Traps != 1 || settlement.FirstAt != 110 || settlement.LastAt != 130 || settlement.SettledAt != 131 || settlement.Sequence != 7 {
		t.Fatalf("Settlement() after restore = %+v, want two hits settled at sequence 7", settlement)
	}
	stats := ledger.Stats()
	if stats.RegisteredTraps != 1 || stats.Minted != 3 || stats.Redeemed != 2 || stats.Revoked != 1 || stats.Settled != 1 || stats.Restores != 1 || stats.Live != 0 || stats.Sequence != 7 {
		t.Fatalf("Stats() = %+v, want the restored counters continued by one redemption and one settlement", stats)
	}

	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if ledger.TrapCount() != 1 || ledger.LiveCount() != 0 {
		t.Fatalf("gauges after broken restore = traps %d, live %d; want 1 and 0", ledger.TrapCount(), ledger.LiveCount())
	}
	sessionSummary, err = ledger.SessionReport(sessionID(1))
	if err != nil || !sessionSummary.Settled {
		t.Fatalf("state after broken restore = %+v/%v, want the previous settlement kept", sessionSummary, err)
	}
}

func TestConcurrentDistinctTokensRedeemOnce(t *testing.T) {
	ledger := impl.NewTokenLedger(ledgerConfig(100, 64, 8))
	mustRegisterTrap(t, ledger, trapID(1), 64, 1)

	const workers = 32
	tokens, err := ledger.MintBatch(trapID(1), workers, 10)
	if err != nil {
		t.Fatalf("MintBatch() failed: %v", err)
	}
	if len(tokens) != workers {
		t.Fatalf("len(tokens) = %d, want %d", len(tokens), workers)
	}

	hits := make([]impl.HitRecord, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			hit, err := ledger.Redeem(tokens[i].Token, sessionID(i+1), 20)
			if err != nil {
				errs <- fmt.Errorf("Redeem(%q): %w", tokens[i].Token, err)
				return
			}
			hits[i] = hit
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent redemptions failed: %v", failed, <-errs)
	}

	stats := ledger.Stats()
	if stats.Minted != workers || stats.Redeemed != workers || stats.Live != 0 || stats.Sessions != workers {
		t.Fatalf("Stats() = %+v, want %d mints and redemptions in %d sessions", stats, workers, workers)
	}
	sequences := make(map[uint64]struct{}, workers)
	sessions := make(map[string]struct{}, workers)
	for i, hit := range hits {
		if hit.Token != tokens[i].Token || hit.TokenSequence != tokens[i].Sequence || hit.At != 20 {
			t.Fatalf("hit %d = %+v, want the matching token at 20", i, hit)
		}
		sequences[hit.Sequence] = struct{}{}
		sessions[hit.Session] = struct{}{}
		status, err := ledger.Peek(tokens[i].Token, 30)
		if err != nil || status.State != impl.TokenSpent {
			t.Fatalf("Peek(%q) = %+v/%v, want spent", tokens[i].Token, status, err)
		}
	}
	if len(sequences) != workers {
		t.Fatalf("distinct hit sequences = %d, want %d", len(sequences), workers)
	}
	if len(sessions) != workers {
		t.Fatalf("distinct sessions = %d, want %d", len(sessions), workers)
	}
}

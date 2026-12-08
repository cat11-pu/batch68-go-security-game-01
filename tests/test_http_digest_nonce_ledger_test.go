package task

import (
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-auth-06"
)

func newDigestLedger(cfg impl.DigestConfig) *impl.HttpDigestNonceLedger {
	return impl.NewHttpDigestNonceLedger(cfg)
}

func digestConfig() impl.DigestConfig {
	return impl.DigestConfig{
		Realm:          "gsb-realm",
		Algorithms:     []string{"SHA-256", "MD5"},
		NonceTTL:       100,
		MaxCounter:     50,
		MaxFailures:    3,
		MaxDigestBytes: 256,
	}
}

func hashHex(algorithm, data string) string {
	switch algorithm {
	case "MD5":
		sum := md5.Sum([]byte(data))
		return hex.EncodeToString(sum[:])
	case "SHA-256":
		sum := sha256.Sum256([]byte(data))
		return hex.EncodeToString(sum[:])
	case "SHA-512-256":
		sum := sha512.Sum512_256([]byte(data))
		return hex.EncodeToString(sum[:])
	}
	return ""
}

func digestHeader(ch impl.DigestChallenge, username, password, method, uri, algorithm string, count uint64, cnonce string) impl.DigestHeader {
	ha1 := hashHex(algorithm, username+":"+ch.Realm+":"+password)
	ha2 := hashHex(algorithm, method+":"+uri)
	response := hashHex(algorithm, ha1+":"+ch.Nonce+":"+strconv.FormatUint(count, 10)+":"+cnonce+":"+ch.Qop+":"+ha2)
	return impl.DigestHeader{
		Username:  username,
		Realm:     ch.Realm,
		Nonce:     ch.Nonce,
		Opaque:    ch.Opaque,
		Method:    method,
		URI:       uri,
		Algorithm: algorithm,
		Qop:       ch.Qop,
		Count:     count,
		CNonce:    cnonce,
		Response:  response,
	}
}

func mustDigestSecret(t *testing.T, ledger *impl.HttpDigestNonceLedger, username, password string) {
	t.Helper()
	if err := ledger.RegisterSecret(username, password); err != nil {
		t.Fatalf("RegisterSecret(%q) failed: %v", username, err)
	}
}

func mustDigestChallenge(t *testing.T, ledger *impl.HttpDigestNonceLedger, username, target string) impl.DigestChallenge {
	t.Helper()
	challenge, err := ledger.IssueChallenge(username, target)
	if err != nil {
		t.Fatalf("IssueChallenge(%q, %q) failed: %v", username, target, err)
	}
	return challenge
}

func mustDigestTick(t *testing.T, ledger *impl.HttpDigestNonceLedger, tick int64) {
	t.Helper()
	if err := ledger.SetTick(tick); err != nil {
		t.Fatalf("SetTick(%d) failed: %v", tick, err)
	}
}

func TestIssueChallengeRejectsInvalidConfig(t *testing.T) {
	cases := []impl.DigestConfig{
		{Realm: "", Algorithms: []string{"SHA-256"}, NonceTTL: 10, MaxCounter: 5, MaxFailures: 1, MaxDigestBytes: 64},
		{Realm: "r", Algorithms: nil, NonceTTL: 10, MaxCounter: 5, MaxFailures: 1, MaxDigestBytes: 64},
		{Realm: "r", Algorithms: []string{"SHA-1"}, NonceTTL: 10, MaxCounter: 5, MaxFailures: 1, MaxDigestBytes: 64},
		{Realm: "r", Algorithms: []string{"SHA-256", "SHA-256"}, NonceTTL: 10, MaxCounter: 5, MaxFailures: 1, MaxDigestBytes: 64},
		{Realm: "r", Algorithms: []string{"SHA-256"}, NonceTTL: 0, MaxCounter: 5, MaxFailures: 1, MaxDigestBytes: 64},
		{Realm: "r", Algorithms: []string{"SHA-256"}, NonceTTL: 10, MaxCounter: 0, MaxFailures: 1, MaxDigestBytes: 64},
		{Realm: "r", Algorithms: []string{"SHA-256"}, NonceTTL: 10, MaxCounter: 5, MaxFailures: 0, MaxDigestBytes: 64},
		{Realm: "r", Algorithms: []string{"SHA-256"}, NonceTTL: 10, MaxCounter: 5, MaxFailures: 1, MaxDigestBytes: 0},
	}
	for index, cfg := range cases {
		ledger := newDigestLedger(cfg)
		if _, err := ledger.IssueChallenge("alice", "/resource"); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d: IssueChallenge error = %v, want ErrInvalidRequest", index, err)
		}
	}
}

func TestSetTickMovesForwardOnly(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestTick(t, ledger, 10)
	if ledger.Tick() != 10 {
		t.Fatalf("Tick() = %d, want 10", ledger.Tick())
	}
	if err := ledger.SetTick(9); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("backward SetTick error = %v, want ErrInvalidRequest", err)
	}
	if ledger.Tick() != 10 {
		t.Fatalf("Tick() after backward move = %d, want 10", ledger.Tick())
	}
	if err := ledger.SetTick(10); err != nil {
		t.Fatalf("SetTick to the same instant failed: %v", err)
	}
}

func TestRegisterSecretValidatesInputAndDuplicates(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	if err := ledger.RegisterSecret("", "pw"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank username error = %v, want ErrInvalidRequest", err)
	}
	if err := ledger.RegisterSecret("alice", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank password error = %v, want ErrInvalidRequest", err)
	}
	mustDigestSecret(t, ledger, "alice", "pw")
	if err := ledger.RegisterSecret("alice", "other"); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate registration error = %v, want ErrCredentialExists", err)
	}
	if err := ledger.RegisterSecret("bob", "pw"); err != nil {
		t.Fatalf("second registration failed: %v", err)
	}
}

func TestIssueChallengeCarriesRequiredFields(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestTick(t, ledger, 7)
	first := mustDigestChallenge(t, ledger, "alice", "/resource")
	if first.Realm != "gsb-realm" || first.Qop != "auth" || first.Opaque == "" || first.Nonce == "" {
		t.Fatalf("challenge = %+v, want realm, qop, opaque and nonce", first)
	}
	if len(first.Algorithms) != 2 || first.Algorithms[0] != "SHA-256" || first.Algorithms[1] != "MD5" {
		t.Fatalf("challenge algorithms = %v, want the configured list", first.Algorithms)
	}
	if first.IssuedAt != 7 || first.ExpiresAt != 107 || first.Expired {
		t.Fatalf("challenge times = %+v, want issued at 7 and expiring at 107", first)
	}
	if first.Generation != 1 {
		t.Fatalf("challenge generation = %d, want 1", first.Generation)
	}
	second := mustDigestChallenge(t, ledger, "alice", "/resource")
	if second.Nonce == first.Nonce {
		t.Fatalf("two challenges reused nonce %q", first.Nonce)
	}
	if stats := ledger.Stats(); stats.Issued != 2 {
		t.Fatalf("issued = %d, want 2", stats.Issued)
	}
}

func TestAuthorizeSucceedsAndAdvancesCounter(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestTick(t, ledger, 1)
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	header := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 7, "cnonce-a")
	result, err := ledger.Authorize(header)
	if err != nil {
		t.Fatalf("Authorize failed: %v", err)
	}
	if !result.Authorized || result.Count != 7 || result.Nonce != challenge.Nonce || result.Failures != 0 {
		t.Fatalf("result = %+v, want an authorized count 7 answer", result)
	}
	if result.Remaining != 100 {
		t.Fatalf("remaining = %d, want 100", result.Remaining)
	}
	state, err := ledger.CounterState("alice", challenge.Nonce)
	if err != nil {
		t.Fatalf("CounterState failed: %v", err)
	}
	if state.HighWater != 7 || state.LastCNonce != "cnonce-a" || state.Failures != 0 {
		t.Fatalf("counter state = %+v, want high water 7 and cnonce-a", state)
	}
	if stats := ledger.Stats(); stats.Authorized != 1 || stats.Failed != 0 {
		t.Fatalf("stats = %+v, want one authorized answer", stats)
	}
}

func TestAuthorizeRejectsUnknownNonceAndCredential(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	header := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "c1")
	header.Nonce = "000000-deadbeef"
	if _, err := ledger.Authorize(header); !errors.Is(err, impl.ErrNonceUnknown) {
		t.Fatalf("unknown nonce error = %v, want ErrNonceUnknown", err)
	}
	header = digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "c1")
	header.Username = "bob"
	if _, err := ledger.Authorize(header); !errors.Is(err, impl.ErrCredentialMissing) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialMissing", err)
	}
	if stats := ledger.Stats(); stats.Authorized != 0 {
		t.Fatalf("authorized = %d, want 0", stats.Authorized)
	}
}

func TestAuthorizeRejectsRealmAndTargetMismatch(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	wrongRealm := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "c1")
	wrongRealm.Realm = "other-realm"
	if _, err := ledger.Authorize(wrongRealm); !errors.Is(err, impl.ErrRealmMismatch) {
		t.Fatalf("realm mismatch error = %v, want ErrRealmMismatch", err)
	}
	wrongTarget := digestHeader(challenge, "alice", "secret", "GET", "/other", "SHA-256", 1, "c2")
	if _, err := ledger.Authorize(wrongTarget); !errors.Is(err, impl.ErrTargetMismatch) {
		t.Fatalf("target mismatch error = %v, want ErrTargetMismatch", err)
	}
	if _, err := ledger.CounterState("alice", challenge.Nonce); err != nil {
		t.Fatalf("CounterState after rejects failed: %v", err)
	}
}

func TestAuthorizeRejectsUnsupportedAlgorithmAndQop(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	unsupported := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-512-256", 1, "c1")
	if _, err := ledger.Authorize(unsupported); !errors.Is(err, impl.ErrAlgorithmNotAllowed) {
		t.Fatalf("unsupported algorithm error = %v, want ErrAlgorithmNotAllowed", err)
	}
	badQop := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "c2")
	badQop.Qop = "auth-int"
	if _, err := ledger.Authorize(badQop); !errors.Is(err, impl.ErrQopNotAllowed) {
		t.Fatalf("unsupported qop error = %v, want ErrQopNotAllowed", err)
	}
}

func TestAuthorizeRejectsBadDigestAndIssuesFreshChallenge(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	wrong := digestHeader(challenge, "alice", "wrong-secret", "GET", "/api", "SHA-256", 1, "c1")
	result, err := ledger.Authorize(wrong)
	if !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("bad digest error = %v, want ErrDigestMismatch", err)
	}
	if result.Challenge.Nonce == "" || result.Challenge.Nonce == challenge.Nonce {
		t.Fatalf("failure challenge = %+v, want a fresh nonce", result.Challenge)
	}
	if result.Challenge.Expired {
		t.Fatalf("failure challenge is marked expired, want a plain challenge")
	}
	if result.Failures != 1 || ledger.FailureCount("alice") != 1 {
		t.Fatalf("failures = %d/%d, want 1", result.Failures, ledger.FailureCount("alice"))
	}
	if stats := ledger.Stats(); stats.Failed != 1 || stats.Authorized != 0 {
		t.Fatalf("stats = %+v, want one failed answer", stats)
	}
}

func TestAuthorizationRejectsCounterOverBudget(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	over := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 51, "c1")
	if _, err := ledger.Authorize(over); !errors.Is(err, impl.ErrCounterBudget) {
		t.Fatalf("over budget error = %v, want ErrCounterBudget", err)
	}
	zero := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 0, "c2")
	if _, err := ledger.Authorize(zero); !errors.Is(err, impl.ErrCounterBudget) {
		t.Fatalf("zero count error = %v, want ErrCounterBudget", err)
	}
	if state, err := ledger.CounterState("alice", challenge.Nonce); err != nil || state.HighWater != 0 {
		t.Fatalf("counter state = %+v/%v, want untouched high water", state, err)
	}
}

func TestFailureBudgetLocksUser(t *testing.T) {
	cfg := digestConfig()
	cfg.MaxFailures = 2
	ledger := newDigestLedger(cfg)
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	for attempt := 0; attempt < 2; attempt++ {
		header := digestHeader(challenge, "alice", "wrong", "GET", "/api", "SHA-256", uint64(attempt+1), "c"+strconv.Itoa(attempt))
		result, err := ledger.Authorize(header)
		if !errors.Is(err, impl.ErrDigestMismatch) {
			t.Fatalf("attempt %d error = %v, want ErrDigestMismatch", attempt, err)
		}
		challenge = result.Challenge
	}
	if ledger.FailureCount("alice") != 2 {
		t.Fatalf("failures = %d, want 2", ledger.FailureCount("alice"))
	}
	valid := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 3, "c-final")
	if _, err := ledger.Authorize(valid); !errors.Is(err, impl.ErrTooManyFailures) {
		t.Fatalf("locked user error = %v, want ErrTooManyFailures", err)
	}
	if stats := ledger.Stats(); stats.Authorized != 0 || stats.Locked == 0 {
		t.Fatalf("stats = %+v, want zero authorized and a locked count", stats)
	}
}

func TestSuccessfulAuthorizationResetsFailures(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	bad := digestHeader(challenge, "alice", "wrong", "GET", "/api", "SHA-256", 1, "c1")
	result, err := ledger.Authorize(bad)
	if !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("bad digest error = %v, want ErrDigestMismatch", err)
	}
	if ledger.FailureCount("alice") != 1 {
		t.Fatalf("failures before success = %d, want 1", ledger.FailureCount("alice"))
	}
	good := digestHeader(result.Challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "c2")
	if _, err := ledger.Authorize(good); err != nil {
		t.Fatalf("valid answer after one failure failed: %v", err)
	}
	if ledger.FailureCount("alice") != 0 {
		t.Fatalf("failures after success = %d, want 0", ledger.FailureCount("alice"))
	}
	if stats := ledger.Stats(); stats.Authorized != 1 || stats.Failed != 1 {
		t.Fatalf("stats = %+v, want one authorized and one failed", stats)
	}
}

func TestConcurrentCounterAdvanceHasSingleWinner(t *testing.T) {
	cfg := digestConfig()
	cfg.MaxFailures = 20
	ledger := newDigestLedger(cfg)
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	const workers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	replays := 0
	unexpected := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			header := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "c-"+strconv.Itoa(index))
			_, err := ledger.Authorize(header)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, impl.ErrCounterReplay):
				replays++
			default:
				unexpected++
			}
		}(i)
	}
	wg.Wait()
	if unexpected != 0 {
		t.Fatalf("unexpected concurrent errors = %d", unexpected)
	}
	if success != 1 || replays != workers-1 {
		t.Fatalf("success/replay = %d/%d, want 1/%d", success, replays, workers-1)
	}
	state, err := ledger.CounterState("alice", challenge.Nonce)
	if err != nil || state.HighWater != 1 {
		t.Fatalf("counter state = %+v/%v, want high water 1", state, err)
	}
}

func TestSnapshotRestoreKeepsNonceAndHighWater(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestTick(t, ledger, 10)
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	header := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 5, "c1")
	if _, err := ledger.Authorize(header); err != nil {
		t.Fatalf("first Authorize failed: %v", err)
	}
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDigestLedger(digestConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Tick() != 10 {
		t.Fatalf("restored tick = %d, want 10", restored.Tick())
	}
	state, err := restored.CounterState("alice", challenge.Nonce)
	if err != nil {
		t.Fatalf("restored CounterState failed: %v", err)
	}
	if state.HighWater != 5 || state.LastCNonce != "c1" {
		t.Fatalf("restored counter state = %+v, want high water 5", state)
	}
	next := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 6, "c2")
	if _, err := restored.Authorize(next); err != nil {
		t.Fatalf("Authorize on restored ledger failed: %v", err)
	}
	if stats := restored.Stats(); stats.Authorized != 2 || stats.Issued != 1 {
		t.Fatalf("restored stats = %+v, want two authorized answers and one issued challenge", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	ledger := newDigestLedger(digestConfig())
	mustDigestSecret(t, ledger, "alice", "secret")
	challenge := mustDigestChallenge(t, ledger, "alice", "/api")
	if err := ledger.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := ledger.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage Restore error = %v, want ErrBadSnapshot", err)
	}
	valid := digestHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "c1")
	if _, err := ledger.Authorize(valid); err != nil {
		t.Fatalf("Authorize after rejected restore failed: %v", err)
	}
	if stats := ledger.Stats(); stats.Authorized != 1 {
		t.Fatalf("authorized = %d, want 1", stats.Authorized)
	}
}

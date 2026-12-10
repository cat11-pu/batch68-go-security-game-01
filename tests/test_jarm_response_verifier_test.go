package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-jarm-response-verifier"
)

const (
	jarmAudienceOne = "https://rp1.example.com/callback"
	jarmAudienceTwo = "https://rp2.example.com/callback"
)

func testJARMConfig() impl.Config {
	return impl.Config{
		MaxClients:    6,
		MaxResponses:  8,
		MaxCache:      4,
		MaxKeyHistory: 3,
		MaxScan:       32,
	}
}

func newJARMVerifier(t *testing.T) *impl.JARMResponseVerifier {
	t.Helper()
	return impl.NewJARMResponseVerifier(testJARMConfig())
}

func mustRegisterClient(t *testing.T, verifier *impl.JARMResponseVerifier, clientID, audience, keyID string) impl.ClientView {
	t.Helper()
	view, err := verifier.RegisterClient(clientID, audience, keyID)
	if err != nil {
		t.Fatalf("RegisterClient(%s): %v", clientID, err)
	}
	return view
}

func mustRotateKey(t *testing.T, verifier *impl.JARMResponseVerifier, clientID, keyID string, generation uint64) impl.KeyRotation {
	t.Helper()
	rotation, err := verifier.RotateClientKey(clientID, keyID, generation)
	if err != nil {
		t.Fatalf("RotateClientKey(%s, %s, %d): %v", clientID, keyID, generation, err)
	}
	return rotation
}

func mustIssue(t *testing.T, verifier *impl.JARMResponseVerifier, clientID, responseID, audience string, generation uint64) impl.ResponseView {
	t.Helper()
	view, err := verifier.IssueResponse(clientID, responseID, audience, generation)
	if err != nil {
		t.Fatalf("IssueResponse(%s, %s): %v", clientID, responseID, err)
	}
	return view
}

func mustVerify(t *testing.T, verifier *impl.JARMResponseVerifier, responseID string, generation uint64) impl.VerifyReceipt {
	t.Helper()
	receipt, err := verifier.VerifyResponse(responseID, generation)
	if err != nil {
		t.Fatalf("VerifyResponse(%s, %d): %v", responseID, generation, err)
	}
	return receipt
}

func mustRedeem(t *testing.T, verifier *impl.JARMResponseVerifier, responseID string, generation uint64) impl.RedeemReceipt {
	t.Helper()
	receipt, err := verifier.RedeemResponse(responseID, generation)
	if err != nil {
		t.Fatalf("RedeemResponse(%s, %d): %v", responseID, generation, err)
	}
	return receipt
}

func wantJARMStrings(t *testing.T, what string, got, want []string) {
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

func TestNewJARMVerifierReportsEmptyState(t *testing.T) {
	verifier := impl.NewJARMResponseVerifier(testJARMConfig())
	if got := verifier.Config(); got != testJARMConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testJARMConfig())
	}
	if got := verifier.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := verifier.ClientCount(); got != 0 {
		t.Fatalf("ClientCount() = %d, want 0", got)
	}
	if got := verifier.Clients(); len(got) != 0 {
		t.Fatalf("Clients() = %v, want none", got)
	}
	if view, ok := verifier.Client("c1"); ok || view.ClientID != "" {
		t.Fatalf("Client(c1) = %+v/%v, want no client", view, ok)
	}
	if got := verifier.KeyHistory("c1"); len(got) != 0 {
		t.Fatalf("KeyHistory(c1) = %v, want none", got)
	}
	if got := verifier.ResponseCount(); got != 0 {
		t.Fatalf("ResponseCount() = %d, want 0", got)
	}
	if got := verifier.Responses(); len(got) != 0 {
		t.Fatalf("Responses() = %v, want none", got)
	}
	if view, ok := verifier.Response("r1"); ok || view.ResponseID != "" {
		t.Fatalf("Response(r1) = %+v/%v, want no response", view, ok)
	}
	if got := verifier.CachedCount(); got != 0 {
		t.Fatalf("CachedCount() = %d, want 0", got)
	}
	if got := verifier.VerifiedCount(); got != 0 {
		t.Fatalf("VerifiedCount() = %d, want 0", got)
	}
	if got := verifier.Cache(); got != (impl.CacheView{}) {
		t.Fatalf("Cache() = %+v, want an empty cache", got)
	}
	if got := verifier.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := verifier.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := verifier.LastVerify(); got != (impl.VerifyReceipt{}) {
		t.Fatalf("LastVerify() = %+v, want zero", got)
	}
	if got := verifier.LastRotation(); got != (impl.KeyRotation{}) {
		t.Fatalf("LastRotation() = %+v, want zero", got)
	}
	if got := verifier.LastRefresh(); got != (impl.CacheView{}) {
		t.Fatalf("LastRefresh() = %+v, want zero", got)
	}
	if got := verifier.LastRedeem(); got != (impl.RedeemReceipt{}) {
		t.Fatalf("LastRedeem() = %+v, want zero", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate() on an empty verifier: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	verifier := newJARMVerifier(t)
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	mustRegisterClient(t, verifier, "c2", jarmAudienceTwo, "key-b")
	original := verifier.Config()
	for _, cfg := range []impl.Config{
		{},
		{MaxClients: -1, MaxResponses: 8, MaxCache: 4, MaxKeyHistory: 3, MaxScan: 32},
		{MaxClients: 6, MaxResponses: 0, MaxCache: 4, MaxKeyHistory: 3, MaxScan: 32},
		{MaxClients: 6, MaxResponses: 8, MaxCache: 0, MaxKeyHistory: 3, MaxScan: 32},
		{MaxClients: 6, MaxResponses: 8, MaxCache: 4, MaxKeyHistory: 0, MaxScan: 32},
		{MaxClients: 6, MaxResponses: 8, MaxCache: 4, MaxKeyHistory: 3, MaxScan: 0},
		{MaxClients: 1, MaxResponses: 8, MaxCache: 4, MaxKeyHistory: 3, MaxScan: 32},
	} {
		if err := verifier.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	if got := verifier.Config(); got != original {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, original)
	}
	wider := impl.Config{
		MaxClients:    6,
		MaxResponses:  10,
		MaxCache:      6,
		MaxKeyHistory: 5,
		MaxScan:       48,
	}
	if err := verifier.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if got := verifier.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	mustRegisterClient(t, verifier, "c3", jarmAudienceOne, "key-c")
	stats := verifier.Stats()
	if stats.Registered != 3 || stats.Rejected != 7 || stats.Clients != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three clients and seven rejections", stats)
	}
	if got := verifier.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterClientsAndIssueResponses(t *testing.T) {
	verifier := newJARMVerifier(t)
	client := mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	if client != (impl.ClientView{
		ClientID: "c1", Audience: jarmAudienceOne, KeyID: "key-a", KeyGeneration: 1, Revision: 1,
	}) {
		t.Fatalf("RegisterClient(c1) = %+v, want the first key generation at revision 1", client)
	}
	mustRegisterClient(t, verifier, "c2", jarmAudienceTwo, "key-b")
	wantJARMStrings(t, "Clients()", verifier.Clients(), []string{"c1", "c2"})
	if got := verifier.ClientCount(); got != 2 {
		t.Fatalf("ClientCount() = %d, want 2", got)
	}
	if got := verifier.KeyHistory("c1"); len(got) != 0 {
		t.Fatalf("KeyHistory(c1) = %v, want none", got)
	}
	first := mustIssue(t, verifier, "c1", "r1", jarmAudienceOne, 1)
	if first != (impl.ResponseView{
		ResponseID: "r1", ClientID: "c1", Audience: jarmAudienceOne, KeyGeneration: 1, Revision: 3,
	}) {
		t.Fatalf("IssueResponse(r1) = %+v, want an unverified response at revision 3", first)
	}
	mustIssue(t, verifier, "c1", "r2", jarmAudienceOne, 1)
	if view, ok := verifier.Response("r1"); !ok || view != first {
		t.Fatalf("Response(r1) = %+v/%v, want %+v", view, ok, first)
	}
	wantJARMStrings(t, "Responses()", verifier.Responses(), []string{"r1", "r2"})
	if got := verifier.ResponseCount(); got != 2 {
		t.Fatalf("ResponseCount() = %d, want 2", got)
	}
	if view, ok := verifier.Client("c1"); !ok || view.Responses != 2 || view.Revision != 4 {
		t.Fatalf("Client(c1) = %+v/%v, want two responses at revision 4", view, ok)
	}
	if got := verifier.Summary(); got != (impl.Summary{Clients: 2, Responses: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two clients over two responses", got)
	}
	stats := verifier.Stats()
	if stats.Registered != 2 || stats.Issued != 2 || stats.Clients != 2 || stats.Responses != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two registrations and two issues", stats)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVerifyResponseCachesVerdict(t *testing.T) {
	verifier := newJARMVerifier(t)
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	mustIssue(t, verifier, "c1", "r1", jarmAudienceOne, 1)
	receipt := mustVerify(t, verifier, "r1", 1)
	if receipt != (impl.VerifyReceipt{
		ResponseID: "r1", ClientID: "c1", Audience: jarmAudienceOne, KeyGeneration: 1, CacheHit: false, Revision: 3,
	}) {
		t.Fatalf("VerifyResponse(r1) = %+v, want a cache miss at revision 3", receipt)
	}
	if got := verifier.LastVerify(); got != receipt {
		t.Fatalf("LastVerify() = %+v, want %+v", got, receipt)
	}
	if got := verifier.Cache(); got != (impl.CacheView{Entries: 1, Misses: 1, Revision: 3}) {
		t.Fatalf("Cache() = %+v, want one cached miss", got)
	}
	hit := mustVerify(t, verifier, "r1", 1)
	if hit != (impl.VerifyReceipt{
		ResponseID: "r1", ClientID: "c1", Audience: jarmAudienceOne, KeyGeneration: 1, CacheHit: true, Revision: 3,
	}) {
		t.Fatalf("repeated VerifyResponse(r1) = %+v, want a cache hit at revision 3", hit)
	}
	if got := verifier.Cache(); got != (impl.CacheView{Entries: 1, Hits: 1, Misses: 1, Revision: 3}) {
		t.Fatalf("Cache() = %+v, want one hit and one miss", got)
	}
	if view, ok := verifier.Response("r1"); !ok || !view.Verified || !view.Cached || view.Revision != 3 {
		t.Fatalf("Response(r1) = %+v/%v, want a cached verdict", view, ok)
	}
	if got := verifier.CachedCount(); got != 1 {
		t.Fatalf("CachedCount() = %d, want 1", got)
	}
	if got := verifier.VerifiedCount(); got != 1 {
		t.Fatalf("VerifiedCount() = %d, want 1", got)
	}
	if got := verifier.Summary(); got != (impl.Summary{Clients: 1, Responses: 1, Verified: 1, Cached: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one cached verdict", got)
	}
	stats := verifier.Stats()
	if stats.Verifies != 2 || stats.CacheHits != 1 || stats.CacheMisses != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one hit and one miss", stats)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateClientKeyAdvancesGeneration(t *testing.T) {
	verifier := newJARMVerifier(t)
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	rotation := mustRotateKey(t, verifier, "c1", "key-b", 1)
	if rotation != (impl.KeyRotation{
		ClientID: "c1", KeyID: "key-b", KeyGeneration: 2, Retired: "key-a", Revision: 2,
	}) {
		t.Fatalf("RotateClientKey = %+v, want the second generation at revision 2", rotation)
	}
	if got := verifier.LastRotation(); got != rotation {
		t.Fatalf("LastRotation() = %+v, want %+v", got, rotation)
	}
	wantJARMStrings(t, "KeyHistory(c1)", verifier.KeyHistory("c1"), []string{"key-a"})
	if view, ok := verifier.Client("c1"); !ok || view.KeyGeneration != 2 || view.KeyID != "key-b" {
		t.Fatalf("Client(c1) = %+v/%v, want the new key at generation 2", view, ok)
	}
	issued := mustIssue(t, verifier, "c1", "r2", jarmAudienceOne, 2)
	if issued.KeyGeneration != 2 || issued.Revision != 3 {
		t.Fatalf("IssueResponse(r2) = %+v, want generation 2 at revision 3", issued)
	}
	receipt := mustVerify(t, verifier, "r2", 2)
	if receipt.KeyGeneration != 2 || receipt.CacheHit || receipt.Revision != 4 {
		t.Fatalf("VerifyResponse(r2) = %+v, want a miss under generation 2", receipt)
	}
	stats := verifier.Stats()
	if stats.Rotations != 1 || stats.Issued != 1 || stats.Verifies != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one rotation and one verification", stats)
	}
	if got := verifier.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRedeemResponseConsumesOnce(t *testing.T) {
	verifier := newJARMVerifier(t)
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	mustIssue(t, verifier, "c1", "r1", jarmAudienceOne, 1)
	if _, err := verifier.RedeemResponse("r1", 1); !errors.Is(err, impl.ErrNotVerified) {
		t.Fatalf("RedeemResponse before verification = %v, want ErrNotVerified", err)
	}
	mustVerify(t, verifier, "r1", 1)
	receipt := mustRedeem(t, verifier, "r1", 1)
	if receipt != (impl.RedeemReceipt{ResponseID: "r1", ClientID: "c1", KeyGeneration: 1, Revision: 4}) {
		t.Fatalf("RedeemResponse(r1) = %+v, want the first redemption at revision 4", receipt)
	}
	if got := verifier.LastRedeem(); got != receipt {
		t.Fatalf("LastRedeem() = %+v, want %+v", got, receipt)
	}
	if _, err := verifier.RedeemResponse("r1", 1); !errors.Is(err, impl.ErrResponseUsed) {
		t.Fatalf("repeated RedeemResponse = %v, want ErrResponseUsed", err)
	}
	mustIssue(t, verifier, "c1", "r2", jarmAudienceOne, 1)
	if _, err := verifier.RedeemResponse("r2", 1); !errors.Is(err, impl.ErrNotVerified) {
		t.Fatalf("RedeemResponse of an unverified response = %v, want ErrNotVerified", err)
	}
	if view, ok := verifier.Response("r1"); !ok || !view.Redeemed || view.Revision != 4 {
		t.Fatalf("Response(r1) = %+v/%v, want it redeemed at revision 4", view, ok)
	}
	stats := verifier.Stats()
	if stats.Redeems != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one redemption and three rejections", stats)
	}
	if got := verifier.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRefreshAndPurgeCache(t *testing.T) {
	verifier := newJARMVerifier(t)
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	for _, responseID := range []string{"r1", "r2", "r3"} {
		mustIssue(t, verifier, "c1", responseID, jarmAudienceOne, 1)
	}
	for _, responseID := range []string{"r1", "r2", "r3"} {
		receipt := mustVerify(t, verifier, responseID, 1)
		if receipt.CacheHit {
			t.Fatalf("VerifyResponse(%s) = %+v, want a cache miss", responseID, receipt)
		}
	}
	if got := verifier.Cache(); got != (impl.CacheView{Entries: 3, Misses: 3, Revision: 7}) {
		t.Fatalf("Cache() = %+v, want three misses", got)
	}
	refreshed, err := verifier.RefreshResponseCache(7)
	if err != nil {
		t.Fatalf("RefreshResponseCache(7): %v", err)
	}
	if refreshed != (impl.CacheView{Entries: 3, Misses: 3, Generation: 1, Revision: 8}) {
		t.Fatalf("RefreshResponseCache(7) = %+v, want a first cache generation", refreshed)
	}
	if got := verifier.LastRefresh(); got != refreshed {
		t.Fatalf("LastRefresh() = %+v, want %+v", got, refreshed)
	}
	purged, err := verifier.PurgeCache(2)
	if err != nil {
		t.Fatalf("PurgeCache(2): %v", err)
	}
	if purged != (impl.CacheView{Entries: 2, Misses: 3, Generation: 1, Revision: 9}) {
		t.Fatalf("PurgeCache(2) = %+v, want two entries left at revision 9", purged)
	}
	if view, ok := verifier.Response("r1"); !ok || !view.Verified || view.Cached {
		t.Fatalf("Response(r1) = %+v/%v, want the verdict kept but the cache entry gone", view, ok)
	}
	unchanged, err := verifier.PurgeCache(2)
	if err != nil {
		t.Fatalf("repeated PurgeCache(2): %v", err)
	}
	if unchanged != (impl.CacheView{Entries: 2, Misses: 3, Generation: 1, Revision: 9}) {
		t.Fatalf("repeated PurgeCache(2) = %+v, want no change at revision 9", unchanged)
	}
	if _, err := verifier.RefreshResponseCache(8); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("RefreshResponseCache with a stale generation = %v, want ErrGeneration", err)
	}
	miss := mustVerify(t, verifier, "r1", 1)
	if miss.CacheHit || miss.Revision != 10 {
		t.Fatalf("VerifyResponse(r1) = %+v, want a cache miss at revision 10", miss)
	}
	stats := verifier.Stats()
	if stats.Refreshes != 1 || stats.Purges != 1 || stats.Rejected != 1 || stats.CacheMisses != 4 {
		t.Fatalf("Stats() = %+v, want one refresh, one purge and one rejection", stats)
	}
	if got := verifier.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want 10", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadRegistrationAndIssue(t *testing.T) {
	verifier := newJARMVerifier(t)
	if _, err := verifier.RegisterClient("", jarmAudienceOne, "key-a"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClient with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := verifier.RegisterClient("c1", "", "key-a"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClient with an empty audience = %v, want ErrArgument", err)
	}
	if _, err := verifier.RegisterClient("c1", jarmAudienceOne, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClient with an empty key = %v, want ErrArgument", err)
	}
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	if _, err := verifier.RegisterClient("c1", jarmAudienceOne, "key-b"); !errors.Is(err, impl.ErrDuplicateClient) {
		t.Fatalf("repeated RegisterClient = %v, want ErrDuplicateClient", err)
	}
	if _, err := verifier.IssueResponse("ghost", "r1", jarmAudienceOne, 1); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("IssueResponse for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := verifier.IssueResponse("c1", "", jarmAudienceOne, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueResponse with an empty response = %v, want ErrArgument", err)
	}
	if _, err := verifier.IssueResponse("c1", "r1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueResponse with an empty audience = %v, want ErrArgument", err)
	}
	if _, err := verifier.IssueResponse("c1", "r1", jarmAudienceOne, 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("IssueResponse with a future generation = %v, want ErrKeyGeneration", err)
	}
	mustRegisterClient(t, verifier, "c2", jarmAudienceTwo, "key-b")
	if _, err := verifier.IssueResponse("c1", "r1", jarmAudienceTwo, 1); !errors.Is(err, impl.ErrAudienceMismatch) {
		t.Fatalf("IssueResponse with another audience = %v, want ErrAudienceMismatch", err)
	}
	if got := verifier.ResponseCount(); got != 0 {
		t.Fatalf("ResponseCount() = %d, want rejected issues to leave it empty", got)
	}
	if got := verifier.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if got := verifier.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectGenerationAndUnknownResponse(t *testing.T) {
	verifier := newJARMVerifier(t)
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	mustIssue(t, verifier, "c1", "r1", jarmAudienceOne, 1)
	if _, err := verifier.IssueResponse("c1", "r2", jarmAudienceOne, 3); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("IssueResponse with a future generation = %v, want ErrKeyGeneration", err)
	}
	if _, err := verifier.VerifyResponse("ghost", 1); !errors.Is(err, impl.ErrUnknownResponse) {
		t.Fatalf("VerifyResponse for an unknown response = %v, want ErrUnknownResponse", err)
	}
	if _, err := verifier.VerifyResponse("r1", 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("VerifyResponse with a future generation = %v, want ErrKeyGeneration", err)
	}
	if _, err := verifier.RedeemResponse("r1", 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("RedeemResponse with a future generation = %v, want ErrKeyGeneration", err)
	}
	if _, err := verifier.RedeemResponse("ghost", 1); !errors.Is(err, impl.ErrUnknownResponse) {
		t.Fatalf("RedeemResponse for an unknown response = %v, want ErrUnknownResponse", err)
	}
	if err := verifier.DropResponse("ghost", 1); !errors.Is(err, impl.ErrUnknownResponse) {
		t.Fatalf("DropResponse for an unknown response = %v, want ErrUnknownResponse", err)
	}
	if got := verifier.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := verifier.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected writes to leave it at 2", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDroppedAndRedeemedResponses(t *testing.T) {
	verifier := newJARMVerifier(t)
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	mustIssue(t, verifier, "c1", "r1", jarmAudienceOne, 1)
	mustIssue(t, verifier, "c1", "r2", jarmAudienceOne, 1)
	if err := verifier.DropResponse("r1", 1); err != nil {
		t.Fatalf("DropResponse(r1): %v", err)
	}
	if err := verifier.DropResponse("r1", 1); !errors.Is(err, impl.ErrUnknownResponse) {
		t.Fatalf("repeated DropResponse = %v, want ErrUnknownResponse", err)
	}
	if _, err := verifier.VerifyResponse("r1", 1); !errors.Is(err, impl.ErrUnknownResponse) {
		t.Fatalf("VerifyResponse of a dropped response = %v, want ErrUnknownResponse", err)
	}
	if _, err := verifier.RedeemResponse("r2", 1); !errors.Is(err, impl.ErrNotVerified) {
		t.Fatalf("RedeemResponse of an unverified response = %v, want ErrNotVerified", err)
	}
	mustVerify(t, verifier, "r2", 1)
	mustRedeem(t, verifier, "r2", 1)
	if _, err := verifier.RedeemResponse("r2", 1); !errors.Is(err, impl.ErrResponseUsed) {
		t.Fatalf("repeated RedeemResponse = %v, want ErrResponseUsed", err)
	}
	if err := verifier.DropResponse("r2", 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("DropResponse with a wrong generation = %v, want ErrKeyGeneration", err)
	}
	stats := verifier.Stats()
	if stats.Drops != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one drop and five rejections", stats)
	}
	if got := verifier.ResponseCount(); got != 1 {
		t.Fatalf("ResponseCount() = %d, want one retained response", got)
	}
	if got := verifier.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestClientAndResponseQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxClients:    2,
		MaxResponses:  3,
		MaxCache:      4,
		MaxKeyHistory: 2,
		MaxScan:       32,
	}
	verifier := impl.NewJARMResponseVerifier(cfg)
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	mustRegisterClient(t, verifier, "c2", jarmAudienceTwo, "key-b")
	if _, err := verifier.RegisterClient("c3", jarmAudienceOne, "key-c"); !errors.Is(err, impl.ErrClientLimit) {
		t.Fatalf("RegisterClient past the capacity = %v, want ErrClientLimit", err)
	}
	for _, responseID := range []string{"r1", "r2", "r3"} {
		mustIssue(t, verifier, "c1", responseID, jarmAudienceOne, 1)
	}
	if _, err := verifier.IssueResponse("c1", "r4", jarmAudienceOne, 1); !errors.Is(err, impl.ErrResponseLimit) {
		t.Fatalf("IssueResponse past the capacity = %v, want ErrResponseLimit", err)
	}
	tightClients := cfg
	tightClients.MaxClients = 1
	if err := verifier.Configure(tightClients); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the client count = %v, want ErrConfig", err)
	}
	tightResponses := cfg
	tightResponses.MaxResponses = 2
	if err := verifier.Configure(tightResponses); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the response count = %v, want ErrConfig", err)
	}
	zeroHistory := cfg
	zeroHistory.MaxKeyHistory = 0
	if err := verifier.Configure(zeroHistory); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero key history = %v, want ErrConfig", err)
	}
	wider := cfg
	wider.MaxClients = 3
	wider.MaxResponses = 4
	if err := verifier.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	mustRegisterClient(t, verifier, "c3", jarmAudienceOne, "key-c")
	stats := verifier.Stats()
	if stats.Registered != 3 || stats.Issued != 3 || stats.Rejected != 5 || stats.Clients != 3 || stats.Responses != 3 {
		t.Fatalf("Stats() = %+v, want three clients, three responses and five rejections", stats)
	}
	if got := verifier.Summary(); got != (impl.Summary{Clients: 3, Responses: 3, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want three clients over three responses", got)
	}
	if got := verifier.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCacheBudgetAndPurgeKeep(t *testing.T) {
	cfg := impl.Config{
		MaxClients:    4,
		MaxResponses:  6,
		MaxCache:      2,
		MaxKeyHistory: 2,
		MaxScan:       32,
	}
	verifier := impl.NewJARMResponseVerifier(cfg)
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a")
	for _, responseID := range []string{"r1", "r2", "r3"} {
		mustIssue(t, verifier, "c1", responseID, jarmAudienceOne, 1)
	}
	mustVerify(t, verifier, "r1", 1)
	mustVerify(t, verifier, "r2", 1)
	if _, err := verifier.VerifyResponse("r3", 1); !errors.Is(err, impl.ErrCacheFull) {
		t.Fatalf("VerifyResponse past the cache budget = %v, want ErrCacheFull", err)
	}
	purged, err := verifier.PurgeCache(1)
	if err != nil {
		t.Fatalf("PurgeCache(1): %v", err)
	}
	if purged != (impl.CacheView{Entries: 1, Misses: 2, Generation: 0, Revision: 7}) {
		t.Fatalf("PurgeCache(1) = %+v, want one entry left at revision 7", purged)
	}
	miss := mustVerify(t, verifier, "r3", 1)
	if miss.CacheHit || miss.Revision != 8 {
		t.Fatalf("VerifyResponse(r3) = %+v, want a cache miss at revision 8", miss)
	}
	unchanged, err := verifier.PurgeCache(3)
	if err != nil {
		t.Fatalf("PurgeCache(3): %v", err)
	}
	if unchanged != (impl.CacheView{Entries: 2, Misses: 3, Generation: 0, Revision: 8}) {
		t.Fatalf("PurgeCache(3) = %+v, want no change at revision 8", unchanged)
	}
	stats := verifier.Stats()
	if stats.Verifies != 3 || stats.CacheMisses != 3 || stats.Purges != 1 || stats.Rejected != 1 || stats.Cache != 2 {
		t.Fatalf("Stats() = %+v, want three misses and one rejection", stats)
	}
	if got := verifier.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsVerdicts(t *testing.T) {
	source := newJARMVerifier(t)
	mustRegisterClient(t, source, "c1", jarmAudienceOne, "key-a")
	mustRegisterClient(t, source, "c2", jarmAudienceTwo, "key-b")
	mustIssue(t, source, "c1", "r1", jarmAudienceOne, 1)
	mustIssue(t, source, "c1", "r2", jarmAudienceOne, 1)
	mustIssue(t, source, "c2", "r3", jarmAudienceTwo, 1)
	mustVerify(t, source, "r1", 1)
	mustVerify(t, source, "r2", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewJARMResponseVerifier(impl.Config{
		MaxClients:    10,
		MaxResponses:  12,
		MaxCache:      8,
		MaxKeyHistory: 4,
		MaxScan:       48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testJARMConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testJARMConfig())
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	wantJARMStrings(t, "Clients() after restore", fresh.Clients(), []string{"c1", "c2"})
	wantJARMStrings(t, "Responses() after restore", fresh.Responses(), []string{"r1", "r2", "r3"})
	if got := fresh.CachedCount(); got != 2 {
		t.Fatalf("CachedCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Response("r1"); !ok || !view.Verified || !view.Cached || view.Revision != 6 {
		t.Fatalf("Response(r1) after restore = %+v/%v, want the cached verdict", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		Clients: 2, Responses: 3, Verified: 2, Redeemed: 0, Cached: 2, Revision: 7,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	hit := mustVerify(t, fresh, "r1", 1)
	if !hit.CacheHit || hit.Revision != 6 {
		t.Fatalf("VerifyResponse(r1) after restore = %+v, want the restored cache hit", hit)
	}
	receipt := mustRedeem(t, fresh, "r1", 1)
	if receipt.Revision != 8 {
		t.Fatalf("RedeemResponse(r1) after restore = %+v, want revision 8", receipt)
	}
	for i, malformed := range [][]byte{nil, []byte("not-a-jarm-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(malformed); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(malformed), err)
		}
		if got := fresh.Generation(); got != 8 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 8", i, got)
		}
		if view, ok := fresh.Response("r1"); !ok || !view.Redeemed {
			t.Fatalf("Response(r1) after rejected payload %d = %+v/%v, want it redeemed", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentVerificationsOnDistinctClients(t *testing.T) {
	cfg := impl.Config{
		MaxClients:    6,
		MaxResponses:  6,
		MaxCache:      6,
		MaxKeyHistory: 2,
		MaxScan:       32,
	}
	verifier := impl.NewJARMResponseVerifier(cfg)
	clients := []string{"c0", "c1", "c2", "c3", "c4", "c5"}
	for _, clientID := range clients {
		mustRegisterClient(t, verifier, clientID, jarmAudienceOne, "key-"+clientID)
	}
	for _, clientID := range clients {
		mustIssue(t, verifier, clientID, "r-"+clientID, jarmAudienceOne, 1)
	}
	failures := make(chan error, len(clients))
	var wg sync.WaitGroup
	for _, clientID := range clients {
		wg.Add(1)
		go func(clientID string) {
			defer wg.Done()
			if _, err := verifier.VerifyResponse("r-"+clientID, 1); err != nil {
				failures <- err
			}
		}(clientID)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("VerifyResponse: %v", err)
	}
	if got := verifier.CachedCount(); got != len(clients) {
		t.Fatalf("CachedCount() = %d, want %d", got, len(clients))
	}
	if got := verifier.Cache(); got != (impl.CacheView{Entries: 6, Misses: 6, Revision: 18}) {
		t.Fatalf("Cache() = %+v, want six parallel misses", got)
	}
	if got := verifier.Summary(); got != (impl.Summary{
		Clients: 6, Responses: 6, Verified: 6, Redeemed: 0, Cached: 6, Revision: 18,
	}) {
		t.Fatalf("Summary() = %+v, want six verified responses", got)
	}
	stats := verifier.Stats()
	if stats.Verifies != 6 || stats.Rejected != 0 || stats.Clients != 6 || stats.Responses != 6 {
		t.Fatalf("Stats() = %+v, want six parallel verifications", stats)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotationKeepsResponseIndexesAligned(t *testing.T) {
	verifier := newJARMVerifier(t)
	mustRegisterClient(t, verifier, "c1", jarmAudienceOne, "key-a1")
	mustRegisterClient(t, verifier, "c2", jarmAudienceTwo, "key-b1")
	mustRotateKey(t, verifier, "c2", "key-b2", 1)
	mustIssue(t, verifier, "c1", "r1", jarmAudienceOne, 1)
	mustIssue(t, verifier, "c2", "r2", jarmAudienceTwo, 2)
	mustIssue(t, verifier, "c2", "r3", jarmAudienceTwo, 2)
	for _, item := range []struct {
		responseID string
		generation uint64
	}{{"r1", 1}, {"r2", 2}, {"r3", 2}} {
		if receipt := mustVerify(t, verifier, item.responseID, item.generation); receipt.CacheHit {
			t.Fatalf("VerifyResponse(%s) = %+v, want a cache miss", item.responseID, receipt)
		}
	}
	mustRedeem(t, verifier, "r3", 2)
	if view, ok := verifier.Client("c2"); !ok || view.Responses != 2 || view.Cached != 2 || view.KeyGeneration != 2 {
		t.Fatalf("Client(c2) = %+v/%v, want two cached responses under generation 2", view, ok)
	}
	wantJARMStrings(t, "KeyHistory(c2)", verifier.KeyHistory("c2"), []string{"key-b1"})
	if got := verifier.Summary(); got != (impl.Summary{
		Clients: 2, Responses: 3, Verified: 3, Redeemed: 1, Cached: 3, Revision: 10,
	}) {
		t.Fatalf("Summary() = %+v, want three verified responses", got)
	}
	stats := verifier.Stats()
	if stats.Registered != 2 || stats.Rotations != 1 || stats.Issued != 3 || stats.Verifies != 3 || stats.Redeems != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and three verifications", stats)
	}
	if got := verifier.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want 10", got)
	}
	if err := verifier.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

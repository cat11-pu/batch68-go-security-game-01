package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-forwarded-chain-trust"
)

func testEdgeLimits() impl.EdgeLimits {
	return impl.EdgeLimits{
		MaxRoutes:     8,
		MaxKeys:       8,
		MaxClaims:     6,
		MaxClaimBytes: 256,
		MaxInspect:    4,
		MinWeight:     2,
	}
}

func addTestKey(t *testing.T, f *impl.ForwardedTrust, keyID string, weight int) impl.KeyView {
	t.Helper()
	key, err := f.RegisterKey(keyID, weight)
	if err != nil {
		t.Fatalf("RegisterKey(%q, %d) failed: %v", keyID, weight, err)
	}
	return key
}

func openTestRoute(t *testing.T, f *impl.ForwardedTrust, routeID, edgeAddr string) impl.Route {
	t.Helper()
	route, err := f.OpenRoute(routeID, edgeAddr)
	if err != nil {
		t.Fatalf("OpenRoute(%q, %q) failed: %v", routeID, edgeAddr, err)
	}
	return route
}

func claimTestHop(t *testing.T, f *impl.ForwardedTrust, routeID, addr, keyID string) impl.Route {
	t.Helper()
	route, err := f.ClaimHop(routeID, addr, keyID)
	if err != nil {
		t.Fatalf("ClaimHop(%q, %q, %q) failed: %v", routeID, addr, keyID, err)
	}
	return route
}

func TestFreshGuardStartsWithTicketOne(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	if ticket := f.Ticket(); ticket != 1 {
		t.Fatalf("Ticket() = %d, want 1 for a fresh guard", ticket)
	}
	if ids := f.RouteIDs(); len(ids) != 0 {
		t.Fatalf("RouteIDs() = %v, want no routes", ids)
	}
	if keys := f.Keys(); len(keys) != 0 {
		t.Fatalf("Keys() = %+v, want no keys", keys)
	}
	if stats := f.Stats(); stats.Routes != 0 || stats.Sealed != 0 || stats.Claims != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if got := f.Limits(); got != testEdgeLimits() {
		t.Fatalf("Limits() = %+v, want the constructor bounds", got)
	}
}

func TestApplyLimitsReplacesBounds(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	next := impl.EdgeLimits{
		MaxRoutes:     16,
		MaxKeys:       16,
		MaxClaims:     12,
		MaxClaimBytes: 1024,
		MaxInspect:    8,
		MinWeight:     3,
	}
	if err := f.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := f.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	cases := []impl.EdgeLimits{
		{MaxRoutes: 0, MaxKeys: 8, MaxClaims: 6, MaxClaimBytes: 256, MaxInspect: 4, MinWeight: 2},
		{MaxRoutes: 8, MaxKeys: 0, MaxClaims: 6, MaxClaimBytes: 256, MaxInspect: 4, MinWeight: 2},
		{MaxRoutes: 8, MaxKeys: 8, MaxClaims: 0, MaxClaimBytes: 256, MaxInspect: 4, MinWeight: 2},
		{MaxRoutes: 8, MaxKeys: 8, MaxClaims: 6, MaxClaimBytes: 0, MaxInspect: 4, MinWeight: 2},
		{MaxRoutes: 8, MaxKeys: 8, MaxClaims: 6, MaxClaimBytes: 256, MaxInspect: 0, MinWeight: 2},
		{MaxRoutes: 8, MaxKeys: 8, MaxClaims: 6, MaxClaimBytes: 256, MaxInspect: 4, MinWeight: 0},
	}
	for i, limits := range cases {
		if err := f.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := f.Limits(); got != testEdgeLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds after rejected changes", got)
	}
}

func TestSealResolvesOriginBehindAttestedHops(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	addTestKey(t, f, "edge-key", 3)
	addTestKey(t, f, "proxy-key", 2)
	addTestKey(t, f, "client-key", 1)
	openTestRoute(t, f, "route-1", "10.0.1.1")
	claimTestHop(t, f, "route-1", "203.0.113.9", "client-key")
	route := claimTestHop(t, f, "route-1", "10.0.2.2", "proxy-key")
	if route.Hops != 2 || route.Bytes != 27 || route.State != impl.RouteOpen {
		t.Fatalf("route = %+v, want two open claims covering 27 bytes", route)
	}
	seal, err := f.SealRoute("route-1")
	if err != nil {
		t.Fatalf("SealRoute failed: %v", err)
	}
	if seal.Origin != "203.0.113.9" || seal.Hops != 1 || seal.Inspected != 2 || seal.Truncated {
		t.Fatalf("seal = %+v, want the client behind one attested hop", seal)
	}
	if seal.Epoch != 1 || seal.Bytes != 27 {
		t.Fatalf("seal = %+v, want epoch 1 and 27 accounting bytes", seal)
	}
	if got := f.OriginOf("route-1"); got != "203.0.113.9" {
		t.Fatalf("OriginOf = %q, want 203.0.113.9", got)
	}
	claim, ok := f.ClaimAt("route-1", 0)
	if !ok || claim.Addr != "203.0.113.9" || claim.Position != 0 || claim.KeyID != "client-key" {
		t.Fatalf("claim 0 = %+v/%v, want the weak client claim", claim, ok)
	}
	if stats := f.Stats(); stats.Sealed != 1 || stats.Claims != 2 || stats.ClaimBytes != 19 || stats.Inspects != 2 {
		t.Fatalf("stats = %+v, want one seal with two claims and 19 claim bytes", stats)
	}
}

func TestSealTruncatesSpoofedOuterClaims(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	addTestKey(t, f, "proxy-key", 2)
	addTestKey(t, f, "weak-key", 1)
	openTestRoute(t, f, "route-2", "10.0.1.1")
	claimTestHop(t, f, "route-2", "198.51.100.9", "weak-key")
	claimTestHop(t, f, "route-2", "203.0.113.9", "weak-key")
	claimTestHop(t, f, "route-2", "10.0.2.2", "proxy-key")
	seal, err := f.SealRoute("route-2")
	if err != nil {
		t.Fatalf("SealRoute failed: %v", err)
	}
	if seal.Origin != "203.0.113.9" || seal.Hops != 1 || !seal.Truncated {
		t.Fatalf("seal = %+v, want the first weak hop as origin with truncation", seal)
	}
	if seal.Inspected != 3 || seal.Bytes != 39 {
		t.Fatalf("seal = %+v, want three inspected claims over 39 bytes", seal)
	}
	claims := f.ClaimsOf("route-2")
	if len(claims) != 3 || claims[0].Addr != "198.51.100.9" || claims[2].KeyID != "proxy-key" {
		t.Fatalf("ClaimsOf = %+v, want the original delivery order", claims)
	}
	if stats := f.Stats(); stats.Truncated != 1 || stats.Sealed != 1 {
		t.Fatalf("stats = %+v, want one truncated seal", stats)
	}
}

func TestDenyAndDropRouteLifecycle(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	openTestRoute(t, f, "route-3", "10.0.1.1")
	denied, err := f.DenyRoute("route-3", "spoofed outer hop")
	if err != nil {
		t.Fatalf("DenyRoute failed: %v", err)
	}
	if denied.State != impl.RouteDenied || denied.RouteID != "route-3" {
		t.Fatalf("denied route = %+v, want the denied route-3", denied)
	}
	if _, err := f.DenyRoute("route-3", "second denial"); !errors.Is(err, impl.ErrRouteDenied) {
		t.Fatalf("second denial error = %v, want ErrRouteDenied", err)
	}
	dropped, err := f.DropRoute("route-3")
	if err != nil {
		t.Fatalf("DropRoute failed: %v", err)
	}
	if dropped.State != impl.RouteDenied {
		t.Fatalf("dropped route = %+v, want the denied state preserved", dropped)
	}
	if _, ok := f.RouteOf("route-3"); ok {
		t.Fatalf("dropped route still visible")
	}
	if ids := f.RouteIDs(); len(ids) != 0 {
		t.Fatalf("RouteIDs = %v, want no routes after the drop", ids)
	}
	if stats := f.Stats(); stats.Denied != 1 || stats.Dropped != 1 {
		t.Fatalf("stats = %+v, want one denied and one dropped route", stats)
	}
}

func TestOpenRouteRejectsInvalidAndDuplicateInput(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	if _, err := f.OpenRoute("", "10.0.1.1"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty route id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.OpenRoute("route-a", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty edge address error = %v, want ErrInvalidArgument", err)
	}
	openTestRoute(t, f, "route-dup", "10.0.1.1")
	if _, err := f.OpenRoute("route-dup", "10.0.1.2"); !errors.Is(err, impl.ErrRouteExists) {
		t.Fatalf("duplicate route error = %v, want ErrRouteExists", err)
	}
	if ids := f.RouteIDs(); len(ids) != 1 || ids[0] != "route-dup" {
		t.Fatalf("RouteIDs = %v, want the original route only", ids)
	}
}

func TestClaimHopRejectsUnknownAndRevokedKeys(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	addTestKey(t, f, "proxy-key", 2)
	if _, err := f.ClaimHop("route-missing", "203.0.113.9", "proxy-key"); !errors.Is(err, impl.ErrRouteNotFound) {
		t.Fatalf("unknown route error = %v, want ErrRouteNotFound", err)
	}
	openTestRoute(t, f, "route-1", "10.0.1.1")
	if _, err := f.ClaimHop("route-1", "203.0.113.9", "ghost-key"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown key error = %v, want ErrKeyNotFound", err)
	}
	claimTestHop(t, f, "route-1", "203.0.113.9", "proxy-key")
	if _, err := f.RevokeKey("proxy-key"); err != nil {
		t.Fatalf("RevokeKey failed: %v", err)
	}
	if _, err := f.ClaimHop("route-1", "10.0.2.2", "proxy-key"); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("revoked key error = %v, want ErrKeyRevoked", err)
	}
	openTestRoute(t, f, "route-2", "10.0.1.2")
	if _, err := f.DenyRoute("route-2", "denied while testing order"); err != nil {
		t.Fatalf("DenyRoute failed: %v", err)
	}
	if _, err := f.ClaimHop("route-2", "198.51.100.7", "ghost-key"); !errors.Is(err, impl.ErrRouteDenied) {
		t.Fatalf("denied route claim error = %v, want ErrRouteDenied before key lookup", err)
	}
}

func TestSealRejectsSealedRouteAndEmptyClaims(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	addTestKey(t, f, "proxy-key", 2)
	openTestRoute(t, f, "route-1", "10.0.1.1")
	if _, err := f.SealRoute("route-1"); !errors.Is(err, impl.ErrNoClaims) {
		t.Fatalf("empty seal error = %v, want ErrNoClaims", err)
	}
	route, ok := f.RouteOf("route-1")
	if !ok || route.State != impl.RouteOpen {
		t.Fatalf("route after empty seal = %+v/%v, want it still open", route, ok)
	}
	claimTestHop(t, f, "route-1", "203.0.113.9", "proxy-key")
	if _, err := f.SealRoute("route-1"); err != nil {
		t.Fatalf("SealRoute failed: %v", err)
	}
	if _, err := f.SealRoute("route-1"); !errors.Is(err, impl.ErrRouteSealed) {
		t.Fatalf("second seal error = %v, want ErrRouteSealed", err)
	}
	if _, err := f.ClaimHop("route-1", "10.0.2.2", "proxy-key"); !errors.Is(err, impl.ErrRouteSealed) {
		t.Fatalf("claim on sealed route error = %v, want ErrRouteSealed", err)
	}
}

func TestSealRejectsStaleEpochAfterRevocation(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	addTestKey(t, f, "proxy-key", 2)
	openTestRoute(t, f, "route-1", "10.0.1.1")
	claimTestHop(t, f, "route-1", "203.0.113.9", "proxy-key")
	if _, err := f.RevokeKey("proxy-key"); err != nil {
		t.Fatalf("RevokeKey failed: %v", err)
	}
	if _, err := f.SealRoute("route-1"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("stale epoch seal error = %v, want ErrStaleEpoch", err)
	}
	if _, ok := f.SealOf("route-1"); ok {
		t.Fatalf("stale route reported a seal result")
	}
	route, ok := f.RouteOf("route-1")
	if !ok || route.State != impl.RouteOpen {
		t.Fatalf("route after stale seal = %+v/%v, want it still open", route, ok)
	}
	if stats := f.Stats(); stats.Sealed != 0 || stats.Revocations != 1 {
		t.Fatalf("stats = %+v, want no seals and one revocation", stats)
	}
}

func TestRouteAndKeyCapsEnforced(t *testing.T) {
	limits := testEdgeLimits()
	limits.MaxRoutes = 2
	f := impl.NewForwardedTrust(limits)
	addTestKey(t, f, "proxy-key", 2)
	openTestRoute(t, f, "route-1", "10.0.1.1")
	openTestRoute(t, f, "route-2", "10.0.1.2")
	if _, err := f.OpenRoute("route-3", "10.0.1.3"); !errors.Is(err, impl.ErrRouteCap) {
		t.Fatalf("route over capacity error = %v, want ErrRouteCap", err)
	}
	if ids := f.RouteIDs(); len(ids) != 2 {
		t.Fatalf("RouteIDs = %v, want two routes", ids)
	}
	if _, err := f.DropRoute("route-1"); err != nil {
		t.Fatalf("DropRoute failed: %v", err)
	}
	if _, err := f.OpenRoute("route-3", "10.0.1.3"); err != nil {
		t.Fatalf("OpenRoute after capacity was released failed: %v", err)
	}

	keyLimits := testEdgeLimits()
	keyLimits.MaxKeys = 1
	g := impl.NewForwardedTrust(keyLimits)
	addTestKey(t, g, "key-1", 2)
	if _, err := g.RegisterKey("key-1", 3); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if _, err := g.RegisterKey("key-2", 3); !errors.Is(err, impl.ErrKeyCap) {
		t.Fatalf("key over capacity error = %v, want ErrKeyCap", err)
	}
	if _, err := g.RevokeKey("key-1"); err != nil {
		t.Fatalf("RevokeKey failed: %v", err)
	}
	if _, err := g.RegisterKey("key-2", 3); err != nil {
		t.Fatalf("RegisterKey after revocation failed: %v", err)
	}
	keys := g.Keys()
	if len(keys) != 2 || keys[0].KeyID != "key-1" || keys[0].Usable || !keys[1].Usable {
		t.Fatalf("Keys = %+v, want one revoked and one usable key", keys)
	}
}

func TestClaimCountAndByteBudgetsEnforced(t *testing.T) {
	limits := testEdgeLimits()
	limits.MaxClaims = 2
	f := impl.NewForwardedTrust(limits)
	addTestKey(t, f, "proxy-key", 2)
	openTestRoute(t, f, "route-1", "10.0.1.1")
	claimTestHop(t, f, "route-1", "198.51.100.1", "proxy-key")
	route := claimTestHop(t, f, "route-1", "198.51.100.2", "proxy-key")
	if route.Bytes != 32 {
		t.Fatalf("route bytes = %d, want 32", route.Bytes)
	}
	if _, err := f.ClaimHop("route-1", "198.51.100.3", "proxy-key"); !errors.Is(err, impl.ErrClaimLimit) {
		t.Fatalf("claim over count limit error = %v, want ErrClaimLimit", err)
	}
	route, ok := f.RouteOf("route-1")
	if !ok || route.Hops != 2 || route.Bytes != 32 {
		t.Fatalf("route after rejected claim = %+v/%v, want the two-claim route", route, ok)
	}

	byteLimits := testEdgeLimits()
	byteLimits.MaxClaimBytes = 12
	g := impl.NewForwardedTrust(byteLimits)
	addTestKey(t, g, "proxy-key", 2)
	openTestRoute(t, g, "route-b", "10.0.1.1")
	claimTestHop(t, g, "route-b", "203.0.113.9", "proxy-key")
	if _, err := g.ClaimHop("route-b", "10.0.2.2", "proxy-key"); !errors.Is(err, impl.ErrClaimBudget) {
		t.Fatalf("claim over byte budget error = %v, want ErrClaimBudget", err)
	}
	route, ok = g.RouteOf("route-b")
	if !ok || route.Hops != 1 || route.Bytes != 19 {
		t.Fatalf("route after rejected bytes = %+v/%v, want only the first claim", route, ok)
	}
	if stats := g.Stats(); stats.ClaimBytes != 11 {
		t.Fatalf("stats = %+v, want 11 accounted claim bytes", stats)
	}
}

func TestExportLedgerCarriesKeysRoutesAndSeals(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	addTestKey(t, f, "edge-key", 3)
	addTestKey(t, f, "proxy-key", 2)
	addTestKey(t, f, "client-key", 1)
	openTestRoute(t, f, "route-s1", "10.0.1.1")
	claimTestHop(t, f, "route-s1", "203.0.113.9", "client-key")
	claimTestHop(t, f, "route-s1", "10.0.2.2", "proxy-key")
	if _, err := f.SealRoute("route-s1"); err != nil {
		t.Fatalf("SealRoute failed: %v", err)
	}
	openTestRoute(t, f, "route-s2", "10.0.1.2")
	claimTestHop(t, f, "route-s2", "198.51.100.7", "proxy-key")
	openTestRoute(t, f, "route-s3", "10.0.1.3")
	if _, err := f.DenyRoute("route-s3", "spoofed claim"); err != nil {
		t.Fatalf("DenyRoute failed: %v", err)
	}
	data, err := f.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("ExportLedger returned an empty payload")
	}
	restored := impl.NewForwardedTrust(testEdgeLimits())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	route, ok := restored.RouteOf("route-s1")
	if !ok || route.State != impl.RouteSealed || route.Epoch != 1 || route.Bytes != 27 {
		t.Fatalf("restored route-s1 = %+v/%v, want the sealed epoch-1 route", route, ok)
	}
	seal, ok := restored.SealOf("route-s1")
	if !ok || seal.Origin != "203.0.113.9" || seal.Hops != 1 || seal.Inspected != 2 {
		t.Fatalf("restored seal = %+v/%v, want the original seal result", seal, ok)
	}
	claims := restored.ClaimsOf("route-s2")
	if len(claims) != 1 || claims[0].KeyID != "proxy-key" || claims[0].Addr != "198.51.100.7" {
		t.Fatalf("restored claims = %+v, want the single proxy claim", claims)
	}
	denied, ok := restored.RouteOf("route-s3")
	if !ok || denied.State != impl.RouteDenied {
		t.Fatalf("restored route-s3 = %+v/%v, want the denied route", denied, ok)
	}
	keys := restored.Keys()
	if len(keys) != 3 || keys[2].KeyID != "client-key" || keys[2].Weight != 1 || !keys[2].Usable {
		t.Fatalf("restored keys = %+v, want the weighted keyring", keys)
	}
	if stats := restored.Stats(); stats.Sealed != 1 || stats.Denied != 1 || stats.Claims != 3 || stats.ClaimBytes != 31 {
		t.Fatalf("restored stats = %+v, want the original counters", stats)
	}
	route = claimTestHop(t, restored, "route-s2", "10.0.2.2", "proxy-key")
	if route.Hops != 2 {
		t.Fatalf("route after load and claim = %+v, want two hops", route)
	}
}

func TestLoadLedgerRejectsMalformedPayload(t *testing.T) {
	f := impl.NewForwardedTrust(testEdgeLimits())
	addTestKey(t, f, "proxy-key", 2)
	openTestRoute(t, f, "route-v1", "10.0.1.1")
	claimTestHop(t, f, "route-v1", "203.0.113.9", "proxy-key")
	data, err := f.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	if err := f.LoadLedger(nil); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("nil ledger error = %v, want ErrBadLedger", err)
	}
	if err := f.LoadLedger(data[:len(data)/2]); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("truncated ledger error = %v, want ErrBadLedger", err)
	}
	if err := f.LoadLedger([]byte("{not-a-ledger")); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("garbage ledger error = %v, want ErrBadLedger", err)
	}
	route, ok := f.RouteOf("route-v1")
	if !ok || route.State != impl.RouteOpen || route.Hops != 1 || route.Bytes != 19 {
		t.Fatalf("route after rejected loads = %+v/%v, want the untouched open route", route, ok)
	}
	if ids := f.RouteIDs(); len(ids) != 1 {
		t.Fatalf("RouteIDs = %v, want the single original route", ids)
	}
}

func TestConcurrentSealsOfDistinctRoutes(t *testing.T) {
	limits := testEdgeLimits()
	limits.MaxRoutes = 16
	limits.MaxKeys = 16
	f := impl.NewForwardedTrust(limits)
	addTestKey(t, f, "edge-key", 3)
	addTestKey(t, f, "client-key", 1)
	const workers = 8
	for i := 0; i < workers; i++ {
		keyID := fmt.Sprintf("proxy-key-%02d", i)
		addTestKey(t, f, keyID, 2)
		routeID := fmt.Sprintf("route-c%02d", i)
		openTestRoute(t, f, routeID, "10.0.1.1")
		claimTestHop(t, f, routeID, fmt.Sprintf("203.0.113.%d", i+1), "client-key")
		claimTestHop(t, f, routeID, fmt.Sprintf("10.0.2.%d", i+1), keyID)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.SealRoute(fmt.Sprintf("route-c%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("seal %d failed: %v", i, err)
		}
	}
	if sealed := f.SealedCount(); sealed != workers {
		t.Fatalf("SealedCount = %d, want %d", sealed, workers)
	}
	for i := 0; i < workers; i++ {
		route, ok := f.RouteOf(fmt.Sprintf("route-c%02d", i))
		if !ok || route.State != impl.RouteSealed {
			t.Fatalf("route %d = %+v/%v, want the sealed state", i, route, ok)
		}
		if got := f.OriginOf(fmt.Sprintf("route-c%02d", i)); got != fmt.Sprintf("203.0.113.%d", i+1) {
			t.Fatalf("origin %d = %q, want its own client address", i, got)
		}
	}
	if stats := f.Stats(); stats.Sealed != workers || stats.Claims != 2*workers {
		t.Fatalf("stats = %+v, want %d sealed routes with two claims each", stats, workers)
	}
}

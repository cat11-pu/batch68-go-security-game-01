package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-route-lpm-forward"
)

func testFibLimits() impl.FibLimits {
	return impl.FibLimits{
		MaxAdjacencies:    8,
		MaxOrigins:        8,
		MaxPrefixes:       32,
		MaxAdvertisements: 64,
		MaxPrefixLength:   24,
	}
}

func openTestAdjacency(t *testing.T, m *impl.RouteFibMesh, id, address string) impl.AdjacencyView {
	t.Helper()
	adjacency, err := m.OpenAdjacency(id, address)
	if err != nil {
		t.Fatalf("OpenAdjacency(%q) failed: %v", id, err)
	}
	return adjacency
}

func openTestOrigin(t *testing.T, m *impl.RouteFibMesh, id, adjacency string) impl.OriginView {
	t.Helper()
	origin, err := m.OpenOrigin(id, adjacency)
	if err != nil {
		t.Fatalf("OpenOrigin(%q, %q) failed: %v", id, adjacency, err)
	}
	return origin
}

func advertiseTestPrefix(t *testing.T, m *impl.RouteFibMesh, origin string, session uint64, prefix string, prefixLen, metric int, seq uint64) impl.Advertisement {
	t.Helper()
	advert, err := m.AdvertisePrefix(origin, session, prefix, prefixLen, metric, seq)
	if err != nil {
		t.Fatalf("AdvertisePrefix(%q, %q/%d) failed: %v", origin, prefix, prefixLen, err)
	}
	return advert
}

func TestApplyLimitsReplacesFibLimits(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	next := impl.FibLimits{
		MaxAdjacencies:    12,
		MaxOrigins:        12,
		MaxPrefixes:       64,
		MaxAdvertisements: 128,
		MaxPrefixLength:   32,
	}
	if err := m.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := m.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidFibLimits(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	cases := []impl.FibLimits{
		{MaxAdjacencies: 0, MaxOrigins: 2, MaxPrefixes: 4, MaxAdvertisements: 8, MaxPrefixLength: 24},
		{MaxAdjacencies: 2, MaxOrigins: 0, MaxPrefixes: 4, MaxAdvertisements: 8, MaxPrefixLength: 24},
		{MaxAdjacencies: 2, MaxOrigins: 2, MaxPrefixes: 0, MaxAdvertisements: 8, MaxPrefixLength: 24},
		{MaxAdjacencies: 2, MaxOrigins: 2, MaxPrefixes: 4, MaxAdvertisements: 0, MaxPrefixLength: 24},
		{MaxAdjacencies: 2, MaxOrigins: 2, MaxPrefixes: 4, MaxAdvertisements: 8, MaxPrefixLength: 0},
	}
	for i, limits := range cases {
		if err := m.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := m.Limits(); got != testFibLimits() {
		t.Fatalf("Limits() = %+v after rejected limits, want the original %+v", got, testFibLimits())
	}
}

func TestFreshMeshStartsAtFirstEpoch(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	if epoch := m.Epoch(); epoch != 1 {
		t.Fatalf("Epoch() = %d, want 1 for a fresh mesh", epoch)
	}
	if count := m.PrefixCount(); count != 0 {
		t.Fatalf("PrefixCount() = %d, want 0", count)
	}
	if count := m.AdjacencyCount(); count != 0 {
		t.Fatalf("AdjacencyCount() = %d, want 0", count)
	}
	if count := m.OriginCount(); count != 0 {
		t.Fatalf("OriginCount() = %d, want 0", count)
	}
	if stats := m.Stats(); stats.Advertisements != 0 || stats.Resolves != 0 || stats.Epoch != 1 {
		t.Fatalf("Stats() = %+v, want an empty mesh at epoch 1", stats)
	}
}

func TestOpenAdjacencyAndOriginSession(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	adjacency := openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	if adjacency.ID != "edge-a" || adjacency.Address != "192.0.2.1" ||
		adjacency.State != impl.AdjacencyUp || adjacency.Origins != 0 {
		t.Fatalf("adjacency = %+v, want an up adjacency with no origins", adjacency)
	}
	if _, err := m.OpenAdjacency("edge-a", "192.0.2.2"); !errors.Is(err, impl.ErrAdjacencyExists) {
		t.Fatalf("duplicate adjacency error = %v, want ErrAdjacencyExists", err)
	}
	origin := openTestOrigin(t, m, "peer-a", "edge-a")
	if origin.ID != "peer-a" || origin.Adjacency != "edge-a" ||
		origin.State != impl.OriginActive || origin.Session == 0 || origin.Prefixes != 0 {
		t.Fatalf("origin = %+v, want an active origin with a session", origin)
	}
	if _, err := m.OpenOrigin("peer-a", "edge-a"); !errors.Is(err, impl.ErrOriginExists) {
		t.Fatalf("duplicate origin error = %v, want ErrOriginExists", err)
	}
	if stored, ok := m.OriginOf("peer-a"); !ok || stored.Session != origin.Session {
		t.Fatalf("OriginOf = %+v/%v, want the opened session", stored, ok)
	}
	if stats := m.Stats(); stats.Adjacencies != 1 || stats.Origins != 1 {
		t.Fatalf("stats = %+v, want one adjacency and one origin", stats)
	}
}

func TestAdvertiseSelectsLongestPrefix(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	origin := openTestOrigin(t, m, "peer-a", "edge-a")
	advertiseTestPrefix(t, m, "peer-a", origin.Session, "10.0.0.0", 8, 10, 1)
	deep := advertiseTestPrefix(t, m, "peer-a", origin.Session, "10.1.0.0", 16, 20, 1)
	if deep.State != impl.RouteSelected || deep.PrefixLen != 16 || deep.Session != origin.Session {
		t.Fatalf("advertisement = %+v, want the selected /16 of the origin session", deep)
	}
	result, err := m.ResolvePacket("10.1.2.3")
	if err != nil {
		t.Fatalf("ResolvePacket failed: %v", err)
	}
	if result.Prefix != "10.1.0.0" || result.PrefixLen != 16 || result.Origin != "peer-a" ||
		result.Adjacency != "edge-a" {
		t.Fatalf("decision = %+v, want 10.1.2.3 resolved by the /16 via peer-a", result)
	}
	shallow, err := m.ResolvePacket("10.2.3.4")
	if err != nil {
		t.Fatalf("ResolvePacket of the shallow prefix failed: %v", err)
	}
	if shallow.Prefix != "10.0.0.0" || shallow.PrefixLen != 8 {
		t.Fatalf("decision = %+v, want the /8 fallback", shallow)
	}
	if route, ok := m.RouteOf("10.1.0.0", 16); !ok || route.Origin != "peer-a" || route.Metric != 20 {
		t.Fatalf("RouteOf = %+v/%v, want the selected /16 route", route, ok)
	}
	if count := m.PrefixCount(); count != 2 {
		t.Fatalf("PrefixCount = %d, want 2", count)
	}
	if stats := m.Stats(); stats.Resolves != 2 || stats.Hits != 2 || stats.Misses != 0 {
		t.Fatalf("stats = %+v, want two hits", stats)
	}
}

func TestMetricSelectsBestOrigin(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	peerA := openTestOrigin(t, m, "peer-a", "edge-a")
	peerB := openTestOrigin(t, m, "peer-b", "edge-a")
	advertiseTestPrefix(t, m, "peer-b", peerB.Session, "10.1.0.0", 16, 20, 1)
	advertiseTestPrefix(t, m, "peer-a", peerA.Session, "10.1.0.0", 16, 10, 1)
	result, err := m.ResolvePacket("10.1.2.3")
	if err != nil {
		t.Fatalf("ResolvePacket failed: %v", err)
	}
	if result.Origin != "peer-a" || result.Metric != 10 {
		t.Fatalf("decision = %+v, want the metric-10 peer-a route", result)
	}
	advertiseTestPrefix(t, m, "peer-b", peerB.Session, "10.1.0.0", 16, 5, 2)
	updated, err := m.ResolvePacket("10.1.2.3")
	if err != nil {
		t.Fatalf("ResolvePacket after the update failed: %v", err)
	}
	if updated.Origin != "peer-b" || updated.Metric != 5 || updated.Seq != 2 {
		t.Fatalf("decision = %+v, want the updated metric-5 peer-b route", updated)
	}
	routes := m.RoutesOfOrigin("peer-a")
	if len(routes) != 1 || routes[0].State != impl.RouteShadowed {
		t.Fatalf("RoutesOfOrigin(peer-a) = %+v, want the shadowed advertisement", routes)
	}
	ties := m.RoutesOfOrigin("peer-b")
	if len(ties) != 1 || ties[0].State != impl.RouteSelected {
		t.Fatalf("RoutesOfOrigin(peer-b) = %+v, want the selected advertisement", ties)
	}
}

func TestWithdrawFallsBackToNextBest(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	peerA := openTestOrigin(t, m, "peer-a", "edge-a")
	peerB := openTestOrigin(t, m, "peer-b", "edge-a")
	advertiseTestPrefix(t, m, "peer-a", peerA.Session, "10.0.0.0", 8, 10, 1)
	advertiseTestPrefix(t, m, "peer-a", peerA.Session, "10.1.0.0", 16, 30, 1)
	advertiseTestPrefix(t, m, "peer-b", peerB.Session, "10.1.0.0", 16, 20, 1)
	withdrawn, err := m.WithdrawPrefix("peer-b", peerB.Session, "10.1.0.0", 16, 2)
	if err != nil {
		t.Fatalf("WithdrawPrefix failed: %v", err)
	}
	if withdrawn.State != impl.RouteWithdrawn || withdrawn.Origin != "peer-b" {
		t.Fatalf("withdrawn advertisement = %+v, want the peer-b withdrawal", withdrawn)
	}
	fallback, err := m.ResolvePacket("10.1.2.3")
	if err != nil {
		t.Fatalf("ResolvePacket after the withdrawal failed: %v", err)
	}
	if fallback.Origin != "peer-a" || fallback.Metric != 30 {
		t.Fatalf("decision = %+v, want the remaining peer-a /16", fallback)
	}
	if _, err := m.WithdrawPrefix("peer-a", peerA.Session, "10.1.0.0", 16, 2); err != nil {
		t.Fatalf("second WithdrawPrefix failed: %v", err)
	}
	shortest, err := m.ResolvePacket("10.1.2.3")
	if err != nil {
		t.Fatalf("ResolvePacket after the second withdrawal failed: %v", err)
	}
	if shortest.PrefixLen != 8 || shortest.Origin != "peer-a" {
		t.Fatalf("decision = %+v, want the /8 fallback", shortest)
	}
	if _, ok := m.RouteOf("10.1.0.0", 16); ok {
		t.Fatal("withdrawn /16 is still selected")
	}
	if count := m.PrefixCount(); count != 1 {
		t.Fatalf("PrefixCount = %d, want 1", count)
	}
	if stats := m.Stats(); stats.Withdrawn != 2 {
		t.Fatalf("stats = %+v, want two withdrawals", stats)
	}
}

func TestAdvertiseRejectsInvalidInput(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	origin := openTestOrigin(t, m, "peer-a", "edge-a")
	if _, err := m.AdvertisePrefix("peer-a", origin.Session, "", 8, 10, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty prefix error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.AdvertisePrefix("peer-a", origin.Session, "10.0.0.0", -1, 10, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative prefix length error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.AdvertisePrefix("peer-a", origin.Session, "10.0.0.0", 25, 10, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("oversized prefix length error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.AdvertisePrefix("peer-a", origin.Session, "10.0.0.0", 8, -1, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative metric error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.AdvertisePrefix("peer-a", origin.Session, "10.0.0.0", 8, 10, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.AdvertisePrefix("peer-missing", origin.Session, "10.0.0.0", 8, 10, 1); !errors.Is(err, impl.ErrOriginMissing) {
		t.Fatalf("unknown origin error = %v, want ErrOriginMissing", err)
	}
	if count := m.PrefixCount(); count != 0 {
		t.Fatalf("PrefixCount = %d, want 0 after rejected advertisements", count)
	}
}

func TestAdvertiseRejectsStaleSessionAndSequence(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	origin := openTestOrigin(t, m, "peer-a", "edge-a")
	first := advertiseTestPrefix(t, m, "peer-a", origin.Session, "10.0.0.0", 8, 10, 5)
	if _, err := m.AdvertisePrefix("peer-a", origin.Session, "10.0.0.0", 8, 20, 5); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("repeated sequence error = %v, want ErrStaleSequence", err)
	}
	if _, err := m.AdvertisePrefix("peer-a", origin.Session, "10.0.0.0", 8, 20, 4); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("older sequence error = %v, want ErrStaleSequence", err)
	}
	if _, err := m.AdvertisePrefix("peer-a", origin.Session+1, "10.0.0.0", 8, 20, 6); !errors.Is(err, impl.ErrStaleSession) {
		t.Fatalf("stale session error = %v, want ErrStaleSession", err)
	}
	if route, ok := m.RouteOf("10.0.0.0", 8); !ok || route.Metric != 10 || route.Seq != 5 {
		t.Fatalf("RouteOf = %+v/%v, want the original advertisement untouched", route, ok)
	}
	updated := advertiseTestPrefix(t, m, "peer-a", origin.Session, "10.0.0.0", 8, 20, 6)
	if updated.Seq != 6 || updated.Metric != 20 || first.State != impl.RouteSelected {
		t.Fatalf("updated advertisement = %+v, want sequence 6 with metric 20", updated)
	}
}

func TestWithdrawRejectsStaleSequence(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	origin := openTestOrigin(t, m, "peer-a", "edge-a")
	advertiseTestPrefix(t, m, "peer-a", origin.Session, "10.0.0.0", 8, 10, 1)
	advertiseTestPrefix(t, m, "peer-a", origin.Session, "10.0.0.0", 8, 15, 2)
	if _, err := m.WithdrawPrefix("peer-a", origin.Session, "10.0.0.0", 8, 1); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("stale withdrawal error = %v, want ErrStaleSequence", err)
	}
	if route, ok := m.RouteOf("10.0.0.0", 8); !ok || route.Seq != 2 || route.Metric != 15 {
		t.Fatalf("RouteOf = %+v/%v, want the newer advertisement kept", route, ok)
	}
	if _, err := m.WithdrawPrefix("peer-a", origin.Session, "10.0.0.0", 8, 3); err != nil {
		t.Fatalf("current WithdrawPrefix failed: %v", err)
	}
	if _, ok := m.RouteOf("10.0.0.0", 8); ok {
		t.Fatal("withdrawn route is still selected")
	}
	if _, err := m.WithdrawPrefix("peer-a", origin.Session, "10.0.0.0", 8, 4); !errors.Is(err, impl.ErrAdvertisementMissing) {
		t.Fatalf("withdrawal of an absent advertisement error = %v, want ErrAdvertisementMissing", err)
	}
	if count := m.PrefixCount(); count != 0 {
		t.Fatalf("PrefixCount = %d, want 0", count)
	}
}

func TestResolveRejectsNoRoute(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	if _, err := m.ResolvePacket(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty address error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.ResolvePacket("192.0.2.9"); !errors.Is(err, impl.ErrNoRoute) {
		t.Fatalf("resolve without routes error = %v, want ErrNoRoute", err)
	}
	if _, err := m.ForwardPacket("192.0.2.9"); !errors.Is(err, impl.ErrNoRoute) {
		t.Fatalf("forward without routes error = %v, want ErrNoRoute", err)
	}
	stats := m.Stats()
	if stats.Resolves != 1 || stats.Forwards != 0 || stats.Misses != 2 {
		t.Fatalf("stats = %+v, want one resolve and two misses", stats)
	}
}

func TestCloseOriginAndBusyAdjacency(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	first := openTestOrigin(t, m, "peer-a", "edge-a")
	second := openTestOrigin(t, m, "peer-b", "edge-a")
	if second.Session == first.Session {
		t.Fatalf("peer sessions = %d and %d, want distinct session numbers", first.Session, second.Session)
	}
	if _, err := m.CloseAdjacency("edge-a"); !errors.Is(err, impl.ErrAdjacencyBusy) {
		t.Fatalf("close of a busy adjacency error = %v, want ErrAdjacencyBusy", err)
	}
	advertiseTestPrefix(t, m, "peer-a", first.Session, "10.1.0.0", 16, 10, 1)
	closed, err := m.CloseOrigin("peer-a")
	if err != nil {
		t.Fatalf("CloseOrigin failed: %v", err)
	}
	if closed.State != impl.OriginClosed || closed.Prefixes != 0 {
		t.Fatalf("closed origin = %+v, want a closed origin with no prefixes", closed)
	}
	if count := m.PrefixCount(); count != 0 {
		t.Fatalf("PrefixCount = %d, want the closed origin's advertisements purged", count)
	}
	if count := m.OriginCount(); count != 1 {
		t.Fatalf("OriginCount = %d, want one active origin", count)
	}
	if stored, ok := m.OriginOf("peer-a"); !ok || stored.State != impl.OriginClosed {
		t.Fatalf("OriginOf = %+v/%v, want the closed session kept for audit", stored, ok)
	}
	if _, err := m.CloseOrigin("peer-b"); err != nil {
		t.Fatalf("CloseOrigin(peer-b) failed: %v", err)
	}
	if _, err := m.CloseAdjacency("edge-a"); err != nil {
		t.Fatalf("CloseAdjacency after closing the origins failed: %v", err)
	}
	if _, ok := m.AdjacencyOf("edge-a"); ok {
		t.Fatal("closed adjacency is still reported")
	}
	openTestAdjacency(t, m, "edge-b", "192.0.2.9")
	reopened := openTestOrigin(t, m, "peer-a", "edge-b")
	if reopened.Session <= first.Session || reopened.State != impl.OriginActive {
		t.Fatalf("reopened origin = %+v, want a fresh session newer than %d", reopened, first.Session)
	}
}

func TestAdjacencyDownFallsBackAndRecovers(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	openTestAdjacency(t, m, "edge-b", "192.0.2.2")
	peerA := openTestOrigin(t, m, "peer-a", "edge-a")
	peerB := openTestOrigin(t, m, "peer-b", "edge-b")
	advertiseTestPrefix(t, m, "peer-a", peerA.Session, "10.1.0.0", 16, 10, 1)
	advertiseTestPrefix(t, m, "peer-b", peerB.Session, "10.0.0.0", 8, 10, 1)
	result, err := m.ResolvePacket("10.1.2.3")
	if err != nil {
		t.Fatalf("ResolvePacket failed: %v", err)
	}
	if result.PrefixLen != 16 || result.Adjacency != "edge-a" {
		t.Fatalf("decision = %+v, want the /16 via edge-a", result)
	}
	down, err := m.SetAdjacencyState("edge-a", impl.AdjacencyDown)
	if err != nil {
		t.Fatalf("SetAdjacencyState failed: %v", err)
	}
	if down.State != impl.AdjacencyDown {
		t.Fatalf("adjacency = %+v, want the down state", down)
	}
	fallback, err := m.ResolvePacket("10.1.2.3")
	if err != nil {
		t.Fatalf("ResolvePacket after the adjacency went down failed: %v", err)
	}
	if fallback.PrefixLen != 8 || fallback.Adjacency != "edge-b" {
		t.Fatalf("decision = %+v, want the /8 fallback via edge-b", fallback)
	}
	if _, ok := m.RouteOf("10.1.0.0", 16); ok {
		t.Fatal("route through the down adjacency is still selected")
	}
	if _, err := m.SetAdjacencyState("edge-a", "sideways"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("invalid adjacency state error = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.SetAdjacencyState("edge-a", impl.AdjacencyUp); err != nil {
		t.Fatalf("SetAdjacencyState back to up failed: %v", err)
	}
	recovered, err := m.ResolvePacket("10.1.2.3")
	if err != nil {
		t.Fatalf("ResolvePacket after the adjacency recovered failed: %v", err)
	}
	if recovered.PrefixLen != 16 || recovered.Adjacency != "edge-a" {
		t.Fatalf("decision = %+v, want the /16 restored without re-advertising", recovered)
	}
}

func TestPrefixAndAdvertisementCaps(t *testing.T) {
	limits := testFibLimits()
	limits.MaxPrefixes = 2
	limits.MaxAdvertisements = 2
	m := impl.NewRouteFibMesh(limits)
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	first := openTestOrigin(t, m, "peer-a", "edge-a")
	second := openTestOrigin(t, m, "peer-b", "edge-a")
	advertiseTestPrefix(t, m, "peer-a", first.Session, "10.0.0.0", 8, 10, 1)
	advertiseTestPrefix(t, m, "peer-a", first.Session, "10.1.0.0", 16, 10, 1)
	if _, err := m.AdvertisePrefix("peer-a", first.Session, "10.2.0.0", 16, 10, 1); !errors.Is(err, impl.ErrPrefixCap) {
		t.Fatalf("over prefix capacity error = %v, want ErrPrefixCap", err)
	}
	if _, err := m.AdvertisePrefix("peer-b", second.Session, "10.0.0.0", 8, 5, 1); !errors.Is(err, impl.ErrAdvertisementCap) {
		t.Fatalf("over advertisement capacity error = %v, want ErrAdvertisementCap", err)
	}
	if _, err := m.WithdrawPrefix("peer-a", first.Session, "10.1.0.0", 16, 2); err != nil {
		t.Fatalf("WithdrawPrefix failed: %v", err)
	}
	if _, err := m.AdvertisePrefix("peer-b", second.Session, "10.2.0.0", 16, 5, 1); err != nil {
		t.Fatalf("AdvertisePrefix after capacity was released failed: %v", err)
	}
	if count := m.PrefixCount(); count != 2 {
		t.Fatalf("PrefixCount = %d, want 2", count)
	}
	if stats := m.Stats(); stats.Advertisements != 2 || stats.Withdrawn != 1 {
		t.Fatalf("stats = %+v, want two live advertisements and one withdrawal", stats)
	}
}

func TestOriginAndAdjacencyCaps(t *testing.T) {
	limits := testFibLimits()
	limits.MaxAdjacencies = 1
	limits.MaxOrigins = 1
	m := impl.NewRouteFibMesh(limits)
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	if _, err := m.OpenAdjacency("edge-b", "192.0.2.2"); !errors.Is(err, impl.ErrAdjacencyCap) {
		t.Fatalf("over adjacency capacity error = %v, want ErrAdjacencyCap", err)
	}
	first := openTestOrigin(t, m, "peer-a", "edge-a")
	if _, err := m.OpenOrigin("peer-b", "edge-a"); !errors.Is(err, impl.ErrOriginCap) {
		t.Fatalf("over origin capacity error = %v, want ErrOriginCap", err)
	}
	if _, err := m.CloseOrigin("peer-a"); err != nil {
		t.Fatalf("CloseOrigin failed: %v", err)
	}
	second := openTestOrigin(t, m, "peer-b", "edge-a")
	if second.Session <= first.Session {
		t.Fatalf("second origin session = %d, want newer than %d", second.Session, first.Session)
	}
	if _, err := m.CloseOrigin("peer-b"); err != nil {
		t.Fatalf("CloseOrigin(peer-b) failed: %v", err)
	}
	if _, err := m.CloseAdjacency("edge-a"); err != nil {
		t.Fatalf("CloseAdjacency after all origins closed failed: %v", err)
	}
	if _, err := m.OpenAdjacency("edge-b", "192.0.2.2"); err != nil {
		t.Fatalf("OpenAdjacency after capacity was released failed: %v", err)
	}
}

func TestExportFibRoundTrips(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	peerA := openTestOrigin(t, m, "peer-a", "edge-a")
	peerB := openTestOrigin(t, m, "peer-b", "edge-a")
	advertiseTestPrefix(t, m, "peer-a", peerA.Session, "10.0.0.0", 8, 10, 1)
	advertiseTestPrefix(t, m, "peer-a", peerA.Session, "10.1.0.0", 16, 30, 1)
	advertiseTestPrefix(t, m, "peer-b", peerB.Session, "10.1.0.0", 16, 20, 1)
	epoch := m.Epoch()
	data, err := m.ExportFib()
	if err != nil {
		t.Fatalf("ExportFib failed: %v", err)
	}
	restored := impl.NewRouteFibMesh(testFibLimits())
	if err := restored.LoadFib(data); err != nil {
		t.Fatalf("LoadFib failed: %v", err)
	}
	if got := restored.Epoch(); got != epoch {
		t.Fatalf("restored epoch = %d, want %d", got, epoch)
	}
	if count := restored.PrefixCount(); count != 2 {
		t.Fatalf("restored PrefixCount = %d, want 2", count)
	}
	origin, ok := restored.OriginOf("peer-a")
	if !ok || origin.Session != peerA.Session || origin.Adjacency != "edge-a" {
		t.Fatalf("restored origin = %+v/%v, want the peer-a session", origin, ok)
	}
	route, ok := restored.RouteOf("10.1.0.0", 16)
	if !ok || route.Origin != "peer-b" || route.Metric != 20 {
		t.Fatalf("restored route = %+v/%v, want the peer-b /16", route, ok)
	}
	result, err := restored.ResolvePacket("10.1.2.3")
	if err != nil {
		t.Fatalf("ResolvePacket after restore failed: %v", err)
	}
	if result.Origin != "peer-b" || result.PrefixLen != 16 {
		t.Fatalf("decision = %+v, want the peer-b /16", result)
	}
	if _, err := restored.AdvertisePrefix("peer-a", peerA.Session, "10.1.0.0", 16, 5, 1); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("stale sequence after restore error = %v, want ErrStaleSequence", err)
	}
	if _, err := restored.AdvertisePrefix("peer-a", peerA.Session+1, "10.1.0.0", 16, 5, 2); !errors.Is(err, impl.ErrStaleSession) {
		t.Fatalf("stale session after restore error = %v, want ErrStaleSession", err)
	}
	updated := advertiseTestPrefix(t, restored, "peer-a", peerA.Session, "10.1.0.0", 16, 5, 2)
	if updated.State != impl.RouteSelected || updated.Metric != 5 {
		t.Fatalf("updated advertisement = %+v, want the selected metric-5 route", updated)
	}
}

func TestLoadFibRejectsMalformedExport(t *testing.T) {
	m := impl.NewRouteFibMesh(testFibLimits())
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	origin := openTestOrigin(t, m, "peer-a", "edge-a")
	advertiseTestPrefix(t, m, "peer-a", origin.Session, "10.0.0.0", 8, 10, 1)
	data, err := m.ExportFib()
	if err != nil {
		t.Fatalf("ExportFib failed: %v", err)
	}
	if err := m.LoadFib(nil); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("nil export error = %v, want ErrBadExport", err)
	}
	if err := m.LoadFib(data[:len(data)/2]); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("truncated export error = %v, want ErrBadExport", err)
	}
	if err := m.LoadFib([]byte("{not-a-fib-export")); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("garbage export error = %v, want ErrBadExport", err)
	}
	if count := m.PrefixCount(); count != 1 {
		t.Fatalf("PrefixCount after rejected loads = %d, want 1", count)
	}
	if route, ok := m.RouteOf("10.0.0.0", 8); !ok || route.Origin != "peer-a" {
		t.Fatalf("RouteOf = %+v/%v, want the untouched route", route, ok)
	}
	if stats := m.Stats(); stats.Advertisements != 1 {
		t.Fatalf("stats = %+v, want the untouched counters", stats)
	}
}

func TestConcurrentDistinctAdvertisements(t *testing.T) {
	limits := testFibLimits()
	limits.MaxAdjacencies = 1
	limits.MaxOrigins = 8
	limits.MaxPrefixes = 8
	limits.MaxAdvertisements = 8
	m := impl.NewRouteFibMesh(limits)
	openTestAdjacency(t, m, "edge-a", "192.0.2.1")
	const workers = 8
	sessions := make([]uint64, workers)
	for i := 0; i < workers; i++ {
		origin := openTestOrigin(t, m, fmt.Sprintf("peer-%02d", i), "edge-a")
		sessions[i] = origin.Session
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = m.AdvertisePrefix(
				fmt.Sprintf("peer-%02d", i),
				sessions[i],
				fmt.Sprintf("10.%d.0.0", i),
				24,
				10,
				1,
			)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("advertisement %d failed: %v", i, err)
		}
	}
	if count := m.PrefixCount(); count != workers {
		t.Fatalf("PrefixCount = %d, want %d", count, workers)
	}
	if stats := m.Stats(); stats.Advertisements != workers || stats.Active != workers {
		t.Fatalf("stats = %+v, want %d selected advertisements", stats, workers)
	}
	for i := 0; i < workers; i++ {
		result, err := m.ResolvePacket(fmt.Sprintf("10.%d.0.9", i))
		if err != nil {
			t.Fatalf("resolve %d failed: %v", i, err)
		}
		if result.PrefixLen != 24 || result.Origin != fmt.Sprintf("peer-%02d", i) {
			t.Fatalf("decision %d = %+v, want the /24 of peer-%02d", i, result, i)
		}
	}
}

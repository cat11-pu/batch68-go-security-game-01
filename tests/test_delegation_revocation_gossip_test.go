package task

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-14"
)

var gossipNow = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func defaultGossipConfig() impl.RevocationGossipConfig {
	return impl.RevocationGossipConfig{
		MaxChainDepth:       4,
		MaxScopesPerLink:    4,
		MaxTombstones:       32,
		MaxGossipHops:       3,
		MaxGossipTombstones: 16,
		StaleAfter:          10 * time.Minute,
	}
}

func configWith(mutate func(*impl.RevocationGossipConfig)) impl.RevocationGossipConfig {
	cfg := defaultGossipConfig()
	mutate(&cfg)
	return cfg
}

func newGossip(t *testing.T, nodeID string, cfg impl.RevocationGossipConfig) *impl.DelegationRevocationGossip {
	t.Helper()
	g, err := impl.NewDelegationRevocationGossip(nodeID, cfg)
	if err != nil {
		t.Fatalf("NewDelegationRevocationGossip(%q) failed: %v", nodeID, err)
	}
	if err := g.SetNow(gossipNow); err != nil {
		t.Fatalf("SetNow failed: %v", err)
	}
	return g
}

func mustRoot(t *testing.T, g *impl.DelegationRevocationGossip, subject string, scopes []string, ttl time.Duration) impl.DelegationGrant {
	t.Helper()
	grant, err := g.GrantRoot(impl.RootRequest{Subject: subject, Scopes: scopes, TTL: ttl})
	if err != nil {
		t.Fatalf("GrantRoot(%q) failed: %v", subject, err)
	}
	return grant
}

func mustDelegate(t *testing.T, g *impl.DelegationRevocationGossip, parent, subject string, scopes []string, ttl time.Duration) impl.DelegationGrant {
	t.Helper()
	grant, err := g.Delegate(impl.DelegationRequest{
		ParentToken: parent,
		Subject:     subject,
		Scopes:      scopes,
		TTL:         ttl,
	})
	if err != nil {
		t.Fatalf("Delegate(%q) failed: %v", subject, err)
	}
	return grant
}

func containsToken(tokens []string, want string) bool {
	for _, token := range tokens {
		if token == want {
			return true
		}
	}
	return false
}

func sameScopes(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

func subsetScopes(got, parent []string) bool {
	set := make(map[string]struct{}, len(parent))
	for _, scope := range parent {
		set[scope] = struct{}{}
	}
	for _, scope := range got {
		if _, ok := set[scope]; !ok {
			return false
		}
	}
	return true
}

func vectorsEqual(left, right impl.VersionVector) bool {
	if len(left) != len(right) {
		return false
	}
	for origin, version := range left {
		if right[origin] != version {
			return false
		}
	}
	return true
}

func TestNewDelegationRevocationGossipRejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		name string
		node string
		cfg  impl.RevocationGossipConfig
		want error
	}{
		{name: "empty node", node: "", cfg: defaultGossipConfig(), want: impl.ErrInvalidNodeID},
		{name: "zero depth", node: "A", cfg: configWith(func(c *impl.RevocationGossipConfig) { c.MaxChainDepth = 0 }), want: impl.ErrInvalidConfig},
		{name: "zero scopes", node: "A", cfg: configWith(func(c *impl.RevocationGossipConfig) { c.MaxScopesPerLink = 0 }), want: impl.ErrInvalidConfig},
		{name: "zero tombstones", node: "A", cfg: configWith(func(c *impl.RevocationGossipConfig) { c.MaxTombstones = 0 }), want: impl.ErrInvalidConfig},
		{name: "zero hops", node: "A", cfg: configWith(func(c *impl.RevocationGossipConfig) { c.MaxGossipHops = 0 }), want: impl.ErrInvalidConfig},
		{name: "zero gossip entries", node: "A", cfg: configWith(func(c *impl.RevocationGossipConfig) { c.MaxGossipTombstones = 0 }), want: impl.ErrInvalidConfig},
		{name: "zero staleness", node: "A", cfg: configWith(func(c *impl.RevocationGossipConfig) { c.StaleAfter = 0 }), want: impl.ErrInvalidConfig},
	}
	for _, tc := range cases {
		_, err := impl.NewDelegationRevocationGossip(tc.node, tc.cfg)
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s: error = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestGrantRootValidatesRequest(t *testing.T) {
	cfg := configWith(func(c *impl.RevocationGossipConfig) { c.MaxScopesPerLink = 2 })
	g := newGossip(t, "A", cfg)
	requests := []impl.RootRequest{
		{Subject: "", Scopes: []string{"read"}, TTL: time.Minute},
		{Subject: "alice", Scopes: nil, TTL: time.Minute},
		{Subject: "alice", Scopes: []string{}, TTL: time.Minute},
		{Subject: "alice", Scopes: []string{"read", "read"}, TTL: time.Minute},
		{Subject: "alice", Scopes: []string{""}, TTL: time.Minute},
		{Subject: "alice", Scopes: []string{"read", "write", "admin"}, TTL: time.Minute},
		{Subject: "alice", Scopes: []string{"read"}, TTL: 0},
	}
	for index, req := range requests {
		if _, err := g.GrantRoot(req); !errors.Is(err, impl.ErrInvalidRoot) {
			t.Fatalf("request %d: error = %v, want ErrInvalidRoot", index, err)
		}
	}
	grant := mustRoot(t, g, "alice", []string{"read", "write"}, time.Minute)
	if grant.Token == "" || grant.ParentToken != "" || grant.Subject != "alice" {
		t.Fatalf("unexpected root grant: %+v", grant)
	}
	if grant.Depth != 0 || grant.State != impl.ChainStateActive {
		t.Fatalf("root depth/state = %d/%q, want 0/active", grant.Depth, grant.State)
	}
	if !sameScopes(grant.Scopes, []string{"read", "write"}) {
		t.Fatalf("root scopes = %v", grant.Scopes)
	}
	if !grant.ExpiresAt.Equal(gossipNow.Add(time.Minute)) {
		t.Fatalf("root expiry = %v, want %v", grant.ExpiresAt, gossipNow.Add(time.Minute))
	}
	if grant.RevocationFloor["A"] != 1 {
		t.Fatalf("root revocation floor = %v, want A:1", grant.RevocationFloor)
	}
}

func TestDelegateRejectsScopeEscalation(t *testing.T) {
	g := newGossip(t, "A", defaultGossipConfig())
	root := mustRoot(t, g, "alice", []string{"read", "write"}, 30*time.Minute)
	if _, err := g.Delegate(impl.DelegationRequest{
		ParentToken: "A:999", Subject: "bob", Scopes: []string{"read"}, TTL: time.Minute,
	}); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("unknown parent error = %v, want ErrUnknownToken", err)
	}
	if _, err := g.Delegate(impl.DelegationRequest{
		ParentToken: root.Token, Subject: "bob", Scopes: []string{"read", "write", "admin"}, TTL: 5 * time.Minute,
	}); !errors.Is(err, impl.ErrScopeEscalation) {
		t.Fatalf("escalating error = %v, want ErrScopeEscalation", err)
	}
	if _, err := g.Delegate(impl.DelegationRequest{
		ParentToken: root.Token, Subject: "bob", Scopes: []string{"read", "read"}, TTL: 5 * time.Minute,
	}); !errors.Is(err, impl.ErrInvalidDelegation) {
		t.Fatalf("duplicate scope error = %v, want ErrInvalidDelegation", err)
	}
	if _, err := g.Delegate(impl.DelegationRequest{
		ParentToken: root.Token, Subject: "bob", Scopes: nil, TTL: 5 * time.Minute,
	}); !errors.Is(err, impl.ErrInvalidDelegation) {
		t.Fatalf("empty scope error = %v, want ErrInvalidDelegation", err)
	}
	child := mustDelegate(t, g, root.Token, "bob", []string{"read", "write"}, 10*time.Minute)
	if child.Depth != 1 || child.ParentToken != root.Token || !sameScopes(child.Scopes, []string{"read", "write"}) {
		t.Fatalf("unexpected child grant: %+v", child)
	}
	narrow := mustDelegate(t, g, child.Token, "carol", []string{"read"}, 5*time.Minute)
	if narrow.Depth != 2 || !sameScopes(narrow.Scopes, []string{"read"}) {
		t.Fatalf("unexpected narrow grant: %+v", narrow)
	}
	if _, err := g.Delegate(impl.DelegationRequest{
		ParentToken: narrow.Token, Subject: "dave", Scopes: []string{"write"}, TTL: time.Minute,
	}); !errors.Is(err, impl.ErrScopeEscalation) {
		t.Fatalf("re-escalating error = %v, want ErrScopeEscalation", err)
	}
}

func TestDelegateEnforcesDepthAndAttenuation(t *testing.T) {
	cfg := configWith(func(c *impl.RevocationGossipConfig) { c.MaxChainDepth = 2 })
	g := newGossip(t, "A", cfg)
	root := mustRoot(t, g, "alice", []string{"read", "write"}, 30*time.Minute)
	first := mustDelegate(t, g, root.Token, "bob", []string{"read", "write"}, 20*time.Minute)
	second := mustDelegate(t, g, first.Token, "carol", []string{"read"}, 10*time.Minute)
	if _, err := g.Delegate(impl.DelegationRequest{
		ParentToken: second.Token, Subject: "dave", Scopes: []string{"read"}, TTL: 5 * time.Minute,
	}); !errors.Is(err, impl.ErrChainDepthExceeded) {
		t.Fatalf("depth overflow error = %v, want ErrChainDepthExceeded", err)
	}
	links, err := g.ChainOf(second.Token)
	if err != nil {
		t.Fatalf("ChainOf failed: %v", err)
	}
	if len(links) != 3 {
		t.Fatalf("chain length = %d, want 3", len(links))
	}
	if links[0].Token != root.Token || links[1].Token != first.Token || links[2].Token != second.Token {
		t.Fatalf("chain order = %v", []string{links[0].Token, links[1].Token, links[2].Token})
	}
	for index := 1; index < len(links); index++ {
		if links[index].Depth != index {
			t.Fatalf("link %d depth = %d, want %d", index, links[index].Depth, index)
		}
		if !subsetScopes(links[index].Scopes, links[index-1].Scopes) {
			t.Fatalf("link %d scopes %v not subset of parent %v", index, links[index].Scopes, links[index-1].Scopes)
		}
		if links[index].ExpiresAt.After(links[index-1].ExpiresAt) {
			t.Fatalf("link %d expiry %v exceeds parent %v", index, links[index].ExpiresAt, links[index-1].ExpiresAt)
		}
	}
	if _, err := g.ChainOf("A:999"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("unknown chain error = %v, want ErrUnknownToken", err)
	}
}

func TestDelegateLifetimeCannotExceedParent(t *testing.T) {
	cfg := configWith(func(c *impl.RevocationGossipConfig) { c.StaleAfter = time.Hour })
	g := newGossip(t, "A", cfg)
	root := mustRoot(t, g, "alice", []string{"read"}, 10*time.Minute)
	if _, err := g.Delegate(impl.DelegationRequest{
		ParentToken: root.Token, Subject: "bob", Scopes: []string{"read"}, TTL: 11 * time.Minute,
	}); !errors.Is(err, impl.ErrDelegationTTL) {
		t.Fatalf("long lifetime error = %v, want ErrDelegationTTL", err)
	}
	if err := g.SetNow(gossipNow.Add(9 * time.Minute)); err != nil {
		t.Fatalf("SetNow failed: %v", err)
	}
	if _, err := g.Delegate(impl.DelegationRequest{
		ParentToken: root.Token, Subject: "bob", Scopes: []string{"read"}, TTL: 2 * time.Minute,
	}); !errors.Is(err, impl.ErrDelegationTTL) {
		t.Fatalf("overlong remaining error = %v, want ErrDelegationTTL", err)
	}
	child := mustDelegate(t, g, root.Token, "bob", []string{"read"}, time.Minute)
	if child.ExpiresAt.After(root.ExpiresAt) {
		t.Fatalf("child expiry %v exceeds root expiry %v", child.ExpiresAt, root.ExpiresAt)
	}
	if err := g.SetNow(root.ExpiresAt.Add(time.Second)); err != nil {
		t.Fatalf("SetNow failed: %v", err)
	}
	if _, err := g.Authorize(impl.ReadRequest{Token: child.Token}); !errors.Is(err, impl.ErrDelegationExpired) {
		t.Fatalf("expired child error = %v, want ErrDelegationExpired", err)
	}
	if _, err := g.Delegate(impl.DelegationRequest{
		ParentToken: root.Token, Subject: "dave", Scopes: []string{"read"}, TTL: time.Minute,
	}); !errors.Is(err, impl.ErrDelegationExpired) {
		t.Fatalf("delegate from expired error = %v, want ErrDelegationExpired", err)
	}
}

func TestRevokePropagatesThroughDescendants(t *testing.T) {
	g := newGossip(t, "A", defaultGossipConfig())
	root := mustRoot(t, g, "alice", []string{"read", "write"}, 30*time.Minute)
	mid := mustDelegate(t, g, root.Token, "bob", []string{"read", "write"}, 20*time.Minute)
	leaf := mustDelegate(t, g, mid.Token, "carol", []string{"read"}, 10*time.Minute)
	sibling := mustDelegate(t, g, root.Token, "dave", []string{"write"}, 10*time.Minute)

	receipt, err := g.Revoke(impl.RevocationRequest{Token: mid.Token, Reason: "compromised"})
	if err != nil {
		t.Fatalf("Revoke(mid) failed: %v", err)
	}
	if !containsToken(receipt.AffectedTokens, mid.Token) || !containsToken(receipt.AffectedTokens, leaf.Token) {
		t.Fatalf("affected tokens = %v, want mid and leaf", receipt.AffectedTokens)
	}
	if containsToken(receipt.AffectedTokens, sibling.Token) {
		t.Fatalf("affected tokens = %v, must not contain sibling", receipt.AffectedTokens)
	}
	for _, token := range []string{mid.Token, leaf.Token} {
		revoked, err := g.IsRevoked(token)
		if err != nil {
			t.Fatalf("IsRevoked(%s) failed: %v", token, err)
		}
		if !revoked {
			t.Fatalf("token %s should be revoked", token)
		}
	}
	if _, err := g.Authorize(impl.ReadRequest{Token: leaf.Token}); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("leaf authorize error = %v, want ErrRevoked", err)
	}
	if decision, err := g.Authorize(impl.ReadRequest{Token: sibling.Token}); err != nil || !decision.Allowed {
		t.Fatalf("sibling authorize = %+v, %v; want allowed", decision, err)
	}
	if _, err := g.Revoke(impl.RevocationRequest{Token: root.Token, Reason: "root compromised"}); err != nil {
		t.Fatalf("Revoke(root) failed: %v", err)
	}
	revoked, err := g.IsRevoked(sibling.Token)
	if err != nil {
		t.Fatalf("IsRevoked(sibling) failed: %v", err)
	}
	if !revoked {
		t.Fatalf("sibling should be revoked through root")
	}
	if _, err := g.Authorize(impl.ReadRequest{Token: sibling.Token}); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("sibling after root revoke error = %v, want ErrRevoked", err)
	}
}

func TestRevokeUnknownAndDuplicateAreIdempotent(t *testing.T) {
	g := newGossip(t, "A", defaultGossipConfig())
	if _, err := g.Revoke(impl.RevocationRequest{Token: "", Reason: "empty"}); !errors.Is(err, impl.ErrInvalidRevocation) {
		t.Fatalf("empty revoke error = %v, want ErrInvalidRevocation", err)
	}
	if _, err := g.Revoke(impl.RevocationRequest{Token: "A:999", Reason: "unknown"}); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("unknown revoke error = %v, want ErrUnknownToken", err)
	}
	if _, err := g.IsRevoked("A:999"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("unknown IsRevoked error = %v, want ErrUnknownToken", err)
	}
	root := mustRoot(t, g, "alice", []string{"read"}, 30*time.Minute)
	child := mustDelegate(t, g, root.Token, "bob", []string{"read"}, 20*time.Minute)
	first, err := g.Revoke(impl.RevocationRequest{Token: root.Token, Reason: "compromised"})
	if err != nil {
		t.Fatalf("first revoke failed: %v", err)
	}
	if first.Duplicate {
		t.Fatalf("first revoke marked duplicate")
	}
	if first.Version != 2 {
		t.Fatalf("first version = %d, want 2", first.Version)
	}
	stats, err := g.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Tombstones != 1 {
		t.Fatalf("tombstones = %d, want 1", stats.Tombstones)
	}
	duplicate, err := g.Revoke(impl.RevocationRequest{Token: root.Token, Reason: "again"})
	if err != nil {
		t.Fatalf("duplicate revoke failed: %v", err)
	}
	if !duplicate.Duplicate || duplicate.Version != first.Version {
		t.Fatalf("duplicate receipt = %+v, want duplicate at version %d", duplicate, first.Version)
	}
	inherited, err := g.Revoke(impl.RevocationRequest{Token: child.Token, Reason: "covered by ancestor"})
	if err != nil {
		t.Fatalf("descendant revoke failed: %v", err)
	}
	if !inherited.Duplicate || inherited.Version != first.Version {
		t.Fatalf("descendant receipt = %+v, want duplicate at version %d", inherited, first.Version)
	}
	stats, err = g.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Tombstones != 1 {
		t.Fatalf("tombstones after duplicates = %d, want 1", stats.Tombstones)
	}
}

func TestTombstoneLimitFailsClosedAndCompactionPreservesRevocation(t *testing.T) {
	cfg := configWith(func(c *impl.RevocationGossipConfig) { c.MaxTombstones = 2 })
	g := newGossip(t, "A", cfg)
	first := mustRoot(t, g, "alice", []string{"read"}, 30*time.Minute)
	second := mustRoot(t, g, "bob", []string{"write"}, 30*time.Minute)
	third := mustRoot(t, g, "carol", []string{"admin"}, 30*time.Minute)
	if _, err := g.Revoke(impl.RevocationRequest{Token: first.Token, Reason: "one"}); err != nil {
		t.Fatalf("first revoke failed: %v", err)
	}
	if _, err := g.Revoke(impl.RevocationRequest{Token: second.Token, Reason: "two"}); err != nil {
		t.Fatalf("second revoke failed: %v", err)
	}
	if _, err := g.Revoke(impl.RevocationRequest{Token: third.Token, Reason: "three"}); !errors.Is(err, impl.ErrTombstoneLimit) {
		t.Fatalf("limit revoke error = %v, want ErrTombstoneLimit", err)
	}
	revoked, err := g.IsRevoked(third.Token)
	if err != nil {
		t.Fatalf("IsRevoked(third) failed: %v", err)
	}
	if revoked {
		t.Fatalf("third token must stay active after rejected revoke")
	}
	stats, err := g.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Tombstones != 2 {
		t.Fatalf("tombstones = %d, want 2", stats.Tombstones)
	}
	removed, err := g.CompactTombstones(impl.VersionVector{"A": 3})
	if err != nil {
		t.Fatalf("CompactTombstones failed: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}
	stats, err = g.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Tombstones != 0 {
		t.Fatalf("tombstones after compaction = %d, want 0", stats.Tombstones)
	}
	revoked, err = g.IsRevoked(first.Token)
	if err != nil {
		t.Fatalf("IsRevoked(first) failed: %v", err)
	}
	if !revoked {
		t.Fatalf("compaction must preserve revoked status")
	}
	vector, err := g.Vector()
	if err != nil {
		t.Fatalf("Vector failed: %v", err)
	}
	if vector["A"] != 3 {
		t.Fatalf("vector after compaction = %v, want A:3", vector)
	}
	receipt, err := g.Revoke(impl.RevocationRequest{Token: third.Token, Reason: "three"})
	if err != nil {
		t.Fatalf("revoke after compaction failed: %v", err)
	}
	if receipt.Version != 4 {
		t.Fatalf("version after compaction = %d, want 4", receipt.Version)
	}

	bCfg := configWith(func(c *impl.RevocationGossipConfig) { c.MaxTombstones = 1 })
	b := newGossip(t, "B", bCfg)
	envelope := impl.GossipEnvelope{
		Sender: "A",
		Vector: impl.VersionVector{"A": 5},
		Tombstones: []impl.Tombstone{
			{Token: "A:101", Origin: "A", Version: 4, Hops: 1, Reason: "one", RevokedAt: gossipNow},
			{Token: "A:102", Origin: "A", Version: 5, Hops: 1, Reason: "two", RevokedAt: gossipNow},
		},
		Hops: 1,
	}
	if _, err := b.ImportGossip(envelope); !errors.Is(err, impl.ErrTombstoneLimit) {
		t.Fatalf("import over limit error = %v, want ErrTombstoneLimit", err)
	}
	bVector, err := b.Vector()
	if err != nil {
		t.Fatalf("Vector failed: %v", err)
	}
	if len(bVector) != 1 || bVector["B"] != 1 {
		t.Fatalf("import over limit changed vector: %v", bVector)
	}
}

func TestAuthorizeRejectsUnknownAndExpired(t *testing.T) {
	cfg := configWith(func(c *impl.RevocationGossipConfig) { c.StaleAfter = time.Hour })
	g := newGossip(t, "A", cfg)
	if _, err := g.Authorize(impl.ReadRequest{}); !errors.Is(err, impl.ErrInvalidRead) {
		t.Fatalf("empty read error = %v, want ErrInvalidRead", err)
	}
	if _, err := g.Authorize(impl.ReadRequest{Token: "A:999"}); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("unknown read error = %v, want ErrUnknownToken", err)
	}
	root := mustRoot(t, g, "alice", []string{"read"}, 2*time.Minute)
	if err := g.SetNow(gossipNow.Add(3 * time.Minute)); err != nil {
		t.Fatalf("SetNow failed: %v", err)
	}
	decision, err := g.Authorize(impl.ReadRequest{Token: root.Token})
	if !errors.Is(err, impl.ErrDelegationExpired) {
		t.Fatalf("expired read error = %v, want ErrDelegationExpired", err)
	}
	if decision.Allowed || decision.Reason != impl.ReadReasonExpired {
		t.Fatalf("expired decision = %+v, want allowed=false reason=expired", decision)
	}
}

func TestAuthorizeRejectsStaleRevocationView(t *testing.T) {
	cfg := defaultGossipConfig()
	authority := newGossip(t, "A", cfg)
	verifier := newGossip(t, "B", cfg)
	root := mustRoot(t, authority, "alice", []string{"read"}, 30*time.Minute)

	decision, err := verifier.Authorize(impl.ReadRequest{Token: root.Token})
	if !errors.Is(err, impl.ErrStaleRevocation) {
		t.Fatalf("fresh verifier error = %v, want ErrStaleRevocation", err)
	}
	if decision.Allowed || !decision.Stale {
		t.Fatalf("fresh verifier decision = %+v, want allowed=false stale=true", decision)
	}
	envelope, err := authority.ExportGossip("B", 16)
	if err != nil {
		t.Fatalf("ExportGossip failed: %v", err)
	}
	if _, err := verifier.ImportGossip(envelope); err != nil {
		t.Fatalf("initial ImportGossip failed: %v", err)
	}
	if decision, err := verifier.Authorize(impl.ReadRequest{Token: root.Token}); err != nil || !decision.Allowed {
		t.Fatalf("synced verifier decision = %+v, %v; want allowed", decision, err)
	}

	if err := verifier.SetNow(gossipNow.Add(11 * time.Minute)); err != nil {
		t.Fatalf("SetNow failed: %v", err)
	}
	if _, err := verifier.Authorize(impl.ReadRequest{Token: root.Token}); !errors.Is(err, impl.ErrStaleRevocation) {
		t.Fatalf("idle verifier error = %v, want ErrStaleRevocation", err)
	}
	refresh, err := authority.ExportGossip("B", 16)
	if err != nil {
		t.Fatalf("ExportGossip refresh failed: %v", err)
	}
	if _, err := verifier.ImportGossip(refresh); err != nil {
		t.Fatalf("refresh ImportGossip failed: %v", err)
	}
	if decision, err := verifier.Authorize(impl.ReadRequest{Token: root.Token}); err != nil || !decision.Allowed {
		t.Fatalf("refreshed verifier decision = %+v, %v; want allowed", decision, err)
	}

	if _, err := authority.Revoke(impl.RevocationRequest{Token: root.Token, Reason: "compromised"}); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	required := impl.ReadRequest{Token: root.Token, MinVersion: impl.VersionVector{"A": 2}}
	if _, err := verifier.Authorize(required); !errors.Is(err, impl.ErrStaleRevocation) {
		t.Fatalf("stale required view error = %v, want ErrStaleRevocation", err)
	}
	envelope, err = authority.ExportGossip("B", 16)
	if err != nil {
		t.Fatalf("ExportGossip after revoke failed: %v", err)
	}
	if _, err := verifier.ImportGossip(envelope); err != nil {
		t.Fatalf("ImportGossip after revoke failed: %v", err)
	}
	if _, err := verifier.Authorize(required); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("synced revoked error = %v, want ErrRevoked", err)
	}
}

func TestGossipImportRejectsMalformedAndOutOfOrder(t *testing.T) {
	cfg := defaultGossipConfig()
	authority := newGossip(t, "A", cfg)
	root := mustRoot(t, authority, "alice", []string{"read"}, 30*time.Minute)
	if _, err := authority.Revoke(impl.RevocationRequest{Token: root.Token, Reason: "compromised"}); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	valid, err := authority.ExportGossip("B", 16)
	if err != nil {
		t.Fatalf("ExportGossip failed: %v", err)
	}
	if len(valid.Tombstones) != 1 {
		t.Fatalf("valid envelope tombstones = %d, want 1", len(valid.Tombstones))
	}

	malformed := []struct {
		name string
		env  impl.GossipEnvelope
		want error
	}{
		{name: "empty sender", env: impl.GossipEnvelope{Vector: impl.VersionVector{"A": 2}, Hops: 1}, want: impl.ErrMalformedGossip},
		{name: "nil vector", env: impl.GossipEnvelope{Sender: "A", Hops: 1}, want: impl.ErrMalformedGossip},
		{name: "negative hops", env: impl.GossipEnvelope{Sender: "A", Vector: impl.VersionVector{"A": 2}, Hops: -1}, want: impl.ErrMalformedGossip},
		{name: "hops over budget", env: impl.GossipEnvelope{Sender: "A", Vector: impl.VersionVector{"A": 2}, Hops: 99}, want: impl.ErrGossipBudgetExhausted},
		{name: "empty tombstone token", env: impl.GossipEnvelope{Sender: "A", Vector: impl.VersionVector{"A": 2}, Hops: 1, Tombstones: []impl.Tombstone{{Origin: "A", Version: 2, Hops: 1}}}, want: impl.ErrMalformedGossip},
		{name: "zero tombstone version", env: impl.GossipEnvelope{Sender: "A", Vector: impl.VersionVector{"A": 2}, Hops: 1, Tombstones: []impl.Tombstone{{Token: "A:1", Origin: "A", Version: 0, Hops: 1}}}, want: impl.ErrMalformedGossip},
		{name: "tombstone above vector", env: impl.GossipEnvelope{Sender: "A", Vector: impl.VersionVector{"A": 2}, Hops: 1, Tombstones: []impl.Tombstone{{Token: "A:1", Origin: "A", Version: 9, Hops: 1}}}, want: impl.ErrMalformedGossip},
	}
	for _, tc := range malformed {
		verifier := newGossip(t, "B", cfg)
		if _, err := verifier.ImportGossip(tc.env); !errors.Is(err, tc.want) {
			t.Fatalf("%s: error = %v, want %v", tc.name, err, tc.want)
		}
		vector, err := verifier.Vector()
		if err != nil {
			t.Fatalf("%s: Vector failed: %v", tc.name, err)
		}
		if len(vector) != 1 || vector["B"] != 1 {
			t.Fatalf("%s: malformed import changed vector: %v", tc.name, vector)
		}
	}

	verifier := newGossip(t, "B", cfg)
	outOfOrder := impl.GossipEnvelope{
		Sender: "A",
		Vector: impl.VersionVector{"A": 4},
		Tombstones: []impl.Tombstone{
			{Token: "A:201", Origin: "A", Version: 2, Hops: 1, Reason: "one", RevokedAt: gossipNow},
			{Token: "A:202", Origin: "A", Version: 4, Hops: 1, Reason: "three", RevokedAt: gossipNow},
			{Token: "A:203", Origin: "A", Version: 3, Hops: 1, Reason: "two", RevokedAt: gossipNow},
			{Token: "A:201", Origin: "A", Version: 2, Hops: 1, Reason: "one", RevokedAt: gossipNow},
		},
		Hops: 1,
	}
	result, err := verifier.ImportGossip(outOfOrder)
	if err != nil {
		t.Fatalf("out-of-order import failed: %v", err)
	}
	if result.Merged != 3 || result.Duplicates != 1 || result.Ignored != 0 {
		t.Fatalf("out-of-order result = %+v, want merged=3 duplicates=1 ignored=0", result)
	}
	if result.Vector["A"] != 4 {
		t.Fatalf("out-of-order vector = %v, want A:4", result.Vector)
	}
	result, err = verifier.ImportGossip(outOfOrder)
	if err != nil {
		t.Fatalf("duplicate import failed: %v", err)
	}
	if result.Merged != 0 || result.Duplicates != 4 {
		t.Fatalf("duplicate result = %+v, want merged=0 duplicates=4", result)
	}
	stats, err := verifier.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Tombstones != 3 {
		t.Fatalf("tombstones = %d, want 3", stats.Tombstones)
	}
	lower := impl.GossipEnvelope{
		Sender:     "A",
		Vector:     impl.VersionVector{"A": 4},
		Tombstones: []impl.Tombstone{{Token: "A:201", Origin: "A", Version: 1, Hops: 1}},
		Hops:       1,
	}
	result, err = verifier.ImportGossip(lower)
	if err != nil {
		t.Fatalf("lower-version import failed: %v", err)
	}
	if result.Ignored != 1 || result.Merged != 0 {
		t.Fatalf("lower-version result = %+v, want ignored=1 merged=0", result)
	}
	regression := impl.GossipEnvelope{Sender: "A", Vector: impl.VersionVector{"B": 0}, Hops: 1}
	if _, err := verifier.ImportGossip(regression); !errors.Is(err, impl.ErrMalformedGossip) {
		t.Fatalf("own-vector regression error = %v, want ErrMalformedGossip", err)
	}
	vector, err := verifier.Vector()
	if err != nil {
		t.Fatalf("Vector failed: %v", err)
	}
	if vector["B"] != 1 || vector["A"] != 4 {
		t.Fatalf("regression import changed vector: %v", vector)
	}
}

func TestGossipExportHonorsEntryAndHopBudgets(t *testing.T) {
	cfg := configWith(func(c *impl.RevocationGossipConfig) { c.MaxGossipTombstones = 2 })
	authority := newGossip(t, "A", cfg)
	roots := []impl.DelegationGrant{
		mustRoot(t, authority, "alice", []string{"read"}, 30*time.Minute),
		mustRoot(t, authority, "bob", []string{"write"}, 30*time.Minute),
		mustRoot(t, authority, "carol", []string{"admin"}, 30*time.Minute),
	}
	for index, root := range roots {
		if _, err := authority.Revoke(impl.RevocationRequest{Token: root.Token, Reason: "revoked" + string(rune('a'+index))}); err != nil {
			t.Fatalf("revoke %d failed: %v", index, err)
		}
	}
	first, err := authority.ExportGossip("B", 2)
	if err != nil {
		t.Fatalf("first export failed: %v", err)
	}
	if len(first.Tombstones) != 2 || !first.More {
		t.Fatalf("first envelope = %d tombstones more=%v, want 2 true", len(first.Tombstones), first.More)
	}
	if first.Vector["A"] != 4 {
		t.Fatalf("first envelope vector = %v, want A:4", first.Vector)
	}
	verifier := newGossip(t, "B", cfg)
	if _, err := verifier.ImportGossip(first); err != nil {
		t.Fatalf("first import failed: %v", err)
	}
	vector, err := verifier.Vector()
	if err != nil {
		t.Fatalf("Vector failed: %v", err)
	}
	if vector["A"] != 3 {
		t.Fatalf("truncated import vector = %v, want A:3", vector)
	}
	stats, err := verifier.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Tombstones != 2 {
		t.Fatalf("truncated import tombstones = %d, want 2", stats.Tombstones)
	}
	ackEnvelope, err := verifier.ExportGossip("A", 2)
	if err != nil {
		t.Fatalf("verifier export failed: %v", err)
	}
	if _, err := authority.ImportGossip(ackEnvelope); err != nil {
		t.Fatalf("authority ack import failed: %v", err)
	}
	second, err := authority.ExportGossip("B", 2)
	if err != nil {
		t.Fatalf("second export failed: %v", err)
	}
	if len(second.Tombstones) != 1 || second.More {
		t.Fatalf("second envelope = %d tombstones more=%v, want 1 false", len(second.Tombstones), second.More)
	}
	if _, err := verifier.ImportGossip(second); err != nil {
		t.Fatalf("second import failed: %v", err)
	}
	vector, err = verifier.Vector()
	if err != nil {
		t.Fatalf("Vector failed: %v", err)
	}
	if vector["A"] != 4 {
		t.Fatalf("converged vector = %v, want A:4", vector)
	}
	for _, root := range roots {
		if _, err := verifier.Authorize(impl.ReadRequest{Token: root.Token}); !errors.Is(err, impl.ErrRevoked) {
			t.Fatalf("revoked root %s error = %v, want ErrRevoked", root.Token, err)
		}
	}
	authorityVector, err := authority.Vector()
	if err != nil {
		t.Fatalf("authority Vector failed: %v", err)
	}
	if !vectorsEqual(authorityVector, vector) {
		t.Fatalf("vectors did not converge: authority=%v verifier=%v", authorityVector, vector)
	}

	third := newGossip(t, "C", cfg)
	hopEnvelope, err := verifier.ExportGossip("C", 2)
	if err != nil {
		t.Fatalf("hop export to C failed: %v", err)
	}
	if hopEnvelope.Hops != 2 {
		t.Fatalf("hop to C = %d, want 2", hopEnvelope.Hops)
	}
	if _, err := third.ImportGossip(hopEnvelope); err != nil {
		t.Fatalf("hop import to C failed: %v", err)
	}
	fourth := newGossip(t, "D", cfg)
	hopEnvelope, err = third.ExportGossip("D", 2)
	if err != nil {
		t.Fatalf("hop export to D failed: %v", err)
	}
	if hopEnvelope.Hops != 3 {
		t.Fatalf("hop to D = %d, want 3", hopEnvelope.Hops)
	}
	if _, err := fourth.ImportGossip(hopEnvelope); err != nil {
		t.Fatalf("hop import to D failed: %v", err)
	}
	if _, err := fourth.ExportGossip("E", 2); !errors.Is(err, impl.ErrGossipBudgetExhausted) {
		t.Fatalf("hop overflow error = %v, want ErrGossipBudgetExhausted", err)
	}
}

func TestPartitionReconnectConvergesWithoutRegression(t *testing.T) {
	cfg := defaultGossipConfig()
	authority := newGossip(t, "A", cfg)
	verifier := newGossip(t, "B", cfg)
	root := mustRoot(t, authority, "alice", []string{"read"}, 30*time.Minute)

	initial, err := authority.ExportGossip("B", 16)
	if err != nil {
		t.Fatalf("initial export failed: %v", err)
	}
	if _, err := verifier.ImportGossip(initial); err != nil {
		t.Fatalf("initial import failed: %v", err)
	}
	if decision, err := verifier.Authorize(impl.ReadRequest{Token: root.Token}); err != nil || !decision.Allowed {
		t.Fatalf("pre-partition authorize = %+v, %v; want allowed", decision, err)
	}

	if _, err := authority.Revoke(impl.RevocationRequest{Token: root.Token, Reason: "compromised"}); err != nil {
		t.Fatalf("partition revoke failed: %v", err)
	}
	if _, err := verifier.Authorize(impl.ReadRequest{
		Token: root.Token, MinVersion: impl.VersionVector{"A": 2},
	}); !errors.Is(err, impl.ErrStaleRevocation) {
		t.Fatalf("partition stale read error = %v, want ErrStaleRevocation", err)
	}

	reconnect, err := authority.ExportGossip("B", 16)
	if err != nil {
		t.Fatalf("reconnect export failed: %v", err)
	}
	if _, err := verifier.ImportGossip(reconnect); err != nil {
		t.Fatalf("reconnect import failed: %v", err)
	}
	if _, err := verifier.Authorize(impl.ReadRequest{Token: root.Token}); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("reconnected authorize error = %v, want ErrRevoked", err)
	}
	ack, err := verifier.ExportGossip("A", 16)
	if err != nil {
		t.Fatalf("ack export failed: %v", err)
	}
	if _, err := authority.ImportGossip(ack); err != nil {
		t.Fatalf("ack import failed: %v", err)
	}
	replay, err := verifier.ImportGossip(initial)
	if err != nil {
		t.Fatalf("stale replay failed: %v", err)
	}
	if replay.Vector["A"] != 2 {
		t.Fatalf("stale replay vector = %v, want A:2", replay.Vector)
	}
	if _, err := verifier.Authorize(impl.ReadRequest{Token: root.Token}); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("authorize after stale replay error = %v, want ErrRevoked", err)
	}
	tombstones, err := verifier.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if tombstones.Tombstones != 1 {
		t.Fatalf("tombstones after replay = %d, want 1", tombstones.Tombstones)
	}
	authorityVector, err := authority.Vector()
	if err != nil {
		t.Fatalf("authority Vector failed: %v", err)
	}
	verifierVector, err := verifier.Vector()
	if err != nil {
		t.Fatalf("verifier Vector failed: %v", err)
	}
	if !vectorsEqual(authorityVector, verifierVector) {
		t.Fatalf("vectors did not converge: authority=%v verifier=%v", authorityVector, verifierVector)
	}
}

func TestConcurrentRevokeAndAuthorizeLinearizable(t *testing.T) {
	g := newGossip(t, "A", defaultGossipConfig())
	first := mustRoot(t, g, "alice", []string{"read"}, 30*time.Minute)

	const revokers = 32
	receipts := make([]impl.RevocationReceipt, revokers)
	errs := make([]error, revokers)
	var revokeGroup sync.WaitGroup
	start := make(chan struct{})
	for index := 0; index < revokers; index++ {
		revokeGroup.Add(1)
		go func(slot int) {
			defer revokeGroup.Done()
			<-start
			receipts[slot], errs[slot] = g.Revoke(impl.RevocationRequest{Token: first.Token, Reason: "compromised"})
		}(index)
	}
	close(start)
	revokeGroup.Wait()
	primary := 0
	var primaryVersion uint64
	for index := range errs {
		if errs[index] != nil {
			t.Fatalf("concurrent revoke %d failed: %v", index, errs[index])
		}
		if !receipts[index].Duplicate {
			primary++
			primaryVersion = receipts[index].Version
		}
	}
	if primary != 1 || primaryVersion != 2 {
		t.Fatalf("primary revokes = %d version = %d, want 1 and 2", primary, primaryVersion)
	}
	for index := range receipts {
		if receipts[index].Version != primaryVersion {
			t.Fatalf("revoke %d version = %d, want %d", index, receipts[index].Version, primaryVersion)
		}
	}

	second := mustRoot(t, g, "bob", []string{"write"}, 30*time.Minute)
	var stopped atomic.Bool
	var postAllowed atomic.Int64
	var postOther atomic.Int64
	var readerGroup sync.WaitGroup
	for index := 0; index < 64; index++ {
		readerGroup.Add(1)
		go func() {
			defer readerGroup.Done()
			for round := 0; round < 500; round++ {
				wasStopped := stopped.Load()
				_, err := g.Authorize(impl.ReadRequest{Token: second.Token})
				if !wasStopped {
					continue
				}
				if err == nil {
					postAllowed.Add(1)
				} else if !errors.Is(err, impl.ErrRevoked) {
					postOther.Add(1)
				}
			}
		}()
	}
	receipt, err := g.Revoke(impl.RevocationRequest{Token: second.Token, Reason: "concurrent"})
	if err != nil {
		t.Fatalf("overlapping revoke failed: %v", err)
	}
	if receipt.Duplicate {
		t.Fatalf("overlapping revoke marked duplicate")
	}
	stopped.Store(true)
	readerGroup.Wait()
	if postAllowed.Load() != 0 || postOther.Load() != 0 {
		t.Fatalf("post-revoke reads allowed=%d otherErrors=%d, want 0 and 0", postAllowed.Load(), postOther.Load())
	}
	for index := 0; index < 64; index++ {
		if _, err := g.Authorize(impl.ReadRequest{Token: second.Token}); !errors.Is(err, impl.ErrRevoked) {
			t.Fatalf("post-revoke authorize %d error = %v, want ErrRevoked", index, err)
		}
	}
}

func TestSnapshotRestoreAtomicOnFailure(t *testing.T) {
	cfg := defaultGossipConfig()
	authority := newGossip(t, "A", cfg)
	root := mustRoot(t, authority, "alice", []string{"read"}, 30*time.Minute)
	child := mustDelegate(t, authority, root.Token, "bob", []string{"read"}, 20*time.Minute)
	if _, err := authority.Revoke(impl.RevocationRequest{Token: child.Token, Reason: "compromised"}); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	snap, err := authority.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.NodeID != "A" || snap.Digest == "" {
		t.Fatalf("snapshot identity = %q digest=%q", snap.NodeID, snap.Digest)
	}
	if len(snap.Tombstones) != 1 {
		t.Fatalf("snapshot tombstones = %d, want 1", len(snap.Tombstones))
	}
	restored := newGossip(t, "A", cfg)
	if err := restored.RestoreSnapshot(snap); err != nil {
		t.Fatalf("RestoreSnapshot failed: %v", err)
	}
	if _, err := restored.Authorize(impl.ReadRequest{Token: child.Token}); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("restored child error = %v, want ErrRevoked", err)
	}
	if decision, err := restored.Authorize(impl.ReadRequest{Token: root.Token}); err != nil || !decision.Allowed {
		t.Fatalf("restored root = %+v, %v; want allowed", decision, err)
	}

	badDigest := snap
	badDigest.Digest = "0000000000000000"
	fresh := newGossip(t, "A", cfg)
	if err := fresh.RestoreSnapshot(badDigest); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad digest error = %v, want ErrBadSnapshot", err)
	}
	vector, err := fresh.Vector()
	if err != nil {
		t.Fatalf("Vector failed: %v", err)
	}
	if len(vector) != 1 || vector["A"] != 1 {
		t.Fatalf("failed restore changed vector: %v", vector)
	}
	if _, err := fresh.Authorize(impl.ReadRequest{Token: root.Token}); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("failed restore changed chains: %v", err)
	}

	tampered := snap
	tampered.Tombstones = append([]impl.Tombstone(nil), snap.Tombstones...)
	tampered.Tombstones[0].Token = "A:999"
	if err := fresh.RestoreSnapshot(tampered); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("tampered tombstone error = %v, want ErrBadSnapshot", err)
	}

	wrongNode := snap
	wrongNode.NodeID = "B"
	if err := restored.RestoreSnapshot(wrongNode); !errors.Is(err, impl.ErrSnapshotMismatch) {
		t.Fatalf("wrong node error = %v, want ErrSnapshotMismatch", err)
	}
	if decision, err := restored.Authorize(impl.ReadRequest{Token: root.Token}); err != nil || !decision.Allowed {
		t.Fatalf("failed restore changed existing state: %+v, %v", decision, err)
	}

	otherCfg := configWith(func(c *impl.RevocationGossipConfig) { c.MaxTombstones = 8 })
	wrongLimits := newGossip(t, "A", otherCfg)
	if err := wrongLimits.RestoreSnapshot(snap); !errors.Is(err, impl.ErrSnapshotMismatch) {
		t.Fatalf("wrong limits error = %v, want ErrSnapshotMismatch", err)
	}
	vector, err = wrongLimits.Vector()
	if err != nil {
		t.Fatalf("Vector failed: %v", err)
	}
	if len(vector) != 1 || vector["A"] != 1 {
		t.Fatalf("wrong limits changed vector: %v", vector)
	}

	if err := fresh.RestoreSnapshot(snap); err != nil {
		t.Fatalf("valid restore after failures failed: %v", err)
	}
	if _, err := fresh.Authorize(impl.ReadRequest{Token: child.Token}); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("fresh restored child error = %v, want ErrRevoked", err)
	}
}

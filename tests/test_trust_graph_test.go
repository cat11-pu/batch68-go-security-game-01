package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-pgp-web-of-trust"
)

func testTrustConfig() impl.Config {
	return impl.Config{
		MaxKeys:       6,
		MaxSignatures: 6,
		MaxPathLength: 2,
		MaxCache:      5,
		MaxScan:       32,
	}
}

func newTrustGraph(t *testing.T) *impl.TrustGraph {
	t.Helper()
	return impl.NewTrustGraph(testTrustConfig())
}

func mustImportKey(t *testing.T, graph *impl.TrustGraph, owner, fingerprint string, trust impl.TrustLevel) impl.KeyView {
	t.Helper()
	view, err := graph.ImportKey(owner, fingerprint, trust)
	if err != nil {
		t.Fatalf("ImportKey(%s, %s, %s): %v", owner, fingerprint, trust, err)
	}
	return view
}

func mustSignKey(t *testing.T, graph *impl.TrustGraph, signer, target string) impl.SignatureView {
	t.Helper()
	view, err := graph.SignKey(signer, target)
	if err != nil {
		t.Fatalf("SignKey(%s, %s): %v", signer, target, err)
	}
	return view
}

func mustVerify(t *testing.T, graph *impl.TrustGraph, message, owner string) impl.VerifyReport {
	t.Helper()
	report, err := graph.VerifySignature(message, owner)
	if err != nil {
		t.Fatalf("VerifySignature(%q, %s): %v", message, owner, err)
	}
	checkTrustScan(t, report.Scanned, graph.Config().MaxScan)
	return report
}

func checkTrustScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 0 and %d", scanned, max)
	}
}

func wantTrustStrings(t *testing.T, what string, got, want []string) {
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

func TestNewGraphReportsEmptyState(t *testing.T) {
	graph := impl.NewTrustGraph(testTrustConfig())
	if got := graph.Config(); got != testTrustConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTrustConfig())
	}
	if got := graph.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := graph.KeyCount(); got != 0 {
		t.Fatalf("KeyCount() = %d, want 0", got)
	}
	if got := graph.Keys(); len(got) != 0 {
		t.Fatalf("Keys() = %v, want none", got)
	}
	if view, ok := graph.Key("f1"); ok || view.Fingerprint != "" {
		t.Fatalf("Key(f1) = %+v/%v, want none", view, ok)
	}
	if view, ok := graph.KeyByOwner("alice"); ok || view.Owner != "" {
		t.Fatalf("KeyByOwner(alice) = %+v/%v, want none", view, ok)
	}
	if got := graph.SignatureCount(); got != 0 {
		t.Fatalf("SignatureCount() = %d, want 0", got)
	}
	if got := graph.Signatures(); len(got) != 0 {
		t.Fatalf("Signatures() = %v, want none", got)
	}
	if view, ok := graph.Signature("sig-1"); ok || view.Signature != "" {
		t.Fatalf("Signature(sig-1) = %+v/%v, want none", view, ok)
	}
	if got := graph.Revoked(); len(got) != 0 {
		t.Fatalf("Revoked() = %v, want none", got)
	}
	if path, ok := graph.TrustPath("alice"); ok || len(path) != 0 {
		t.Fatalf("TrustPath(alice) = %v/%v, want none", path, ok)
	}
	if hops, ok := graph.PathLength("alice"); ok || hops != 0 {
		t.Fatalf("PathLength(alice) = %d/%v, want none", hops, ok)
	}
	if got := graph.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := graph.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := graph.LastVerify(); got != (impl.VerifyReport{}) {
		t.Fatalf("LastVerify() = %+v, want zero", got)
	}
	if got := graph.LastRevoke(); got != (impl.RevokeReport{}) {
		t.Fatalf("LastRevoke() = %+v, want zero", got)
	}
	if got := graph.LastSignature(); got != (impl.SignatureReport{}) {
		t.Fatalf("LastSignature() = %+v, want zero", got)
	}
	if got := graph.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate() on an empty graph: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	graph := newTrustGraph(t)
	mustImportKey(t, graph, "alice", "f1", impl.TrustFull)
	mustImportKey(t, graph, "bob", "f2", impl.TrustMarginal)
	tight := testTrustConfig()
	tight.MaxKeys = 1
	if err := graph.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the key count = %v, want ErrConfig", err)
	}
	if got := graph.Config(); got != testTrustConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := graph.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testTrustConfig()
	negative.MaxPathLength = -1
	if err := graph.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative path bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxKeys:       8,
		MaxSignatures: 8,
		MaxPathLength: 3,
		MaxCache:      8,
		MaxScan:       40,
	}
	if err := graph.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := graph.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustImportKey(t, graph, "carol", "f3", impl.TrustNone)
	if view != (impl.KeyView{
		Owner: "carol", Fingerprint: "f3", Trust: impl.TrustNone, Valid: true,
	}) {
		t.Fatalf("ImportKey(carol) = %+v, want a fresh untrusted key", view)
	}
	stats := graph.Stats()
	if stats.Imports != 3 || stats.Rejected != 3 || stats.KeysHeld != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three imports and three rejections", stats)
	}
	if got := graph.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestImportKeysAndTrustLevels(t *testing.T) {
	graph := newTrustGraph(t)
	alice := mustImportKey(t, graph, "alice", "f1", impl.TrustFull)
	if alice != (impl.KeyView{
		Owner: "alice", Fingerprint: "f1", Trust: impl.TrustFull, Valid: true,
	}) {
		t.Fatalf("ImportKey(alice) = %+v, want a fully trusted key", alice)
	}
	bob := mustImportKey(t, graph, "bob", "f2", impl.TrustMarginal)
	carol := mustImportKey(t, graph, "carol", "f3", impl.TrustNone)
	if got := graph.Keys(); !slices.Equal(got, []impl.KeyView{alice, bob, carol}) {
		t.Fatalf("Keys() = %+v, want alice, bob and carol", got)
	}
	if view, ok := graph.KeyByOwner("bob"); !ok || view != bob {
		t.Fatalf("KeyByOwner(bob) = %+v/%v, want %+v", view, ok, bob)
	}
	updated, err := graph.SetTrust("f3", impl.TrustFull)
	if err != nil {
		t.Fatalf("SetTrust(f3, full): %v", err)
	}
	if updated.Trust != impl.TrustFull {
		t.Fatalf("SetTrust(f3, full) = %+v, want full trust", updated)
	}
	if _, err := graph.SetTrust("ghost", impl.TrustFull); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("SetTrust for an unknown key = %v, want ErrUnknownKey", err)
	}
	if _, err := graph.SetTrust("f1", impl.TrustLevel("bogus")); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetTrust with an unknown level = %v, want ErrArgument", err)
	}
	stats := graph.Stats()
	if stats.Imports != 3 || stats.Rejected != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three imports, one trust change and two rejections", stats)
	}
	if got := graph.Summary(); got != (impl.Summary{Keys: 3, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want three keys", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVerifySignatureCachesResults(t *testing.T) {
	graph := newTrustGraph(t)
	mustImportKey(t, graph, "root", "r1", impl.TrustFull)
	mustImportKey(t, graph, "alice", "a1", impl.TrustMarginal)
	root := mustVerify(t, graph, "hello", "root")
	if root != (impl.VerifyReport{
		Message: "hello", Owner: "root", Fingerprint: "r1", Valid: true, Revision: 2,
	}) {
		t.Fatalf("VerifySignature(root) = %+v, want a direct trust hit at revision 2", root)
	}
	rootHit := mustVerify(t, graph, "hello", "root")
	if !rootHit.Cached || !rootHit.Valid || rootHit.Revision != 2 {
		t.Fatalf("second VerifySignature(root) = %+v, want a cached hit", rootHit)
	}
	untrusted := mustVerify(t, graph, "hello", "alice")
	if untrusted.Valid || untrusted.Cached || untrusted.Path != 0 {
		t.Fatalf("VerifySignature(alice) before a signature = %+v, want no trust path", untrusted)
	}
	signature := mustSignKey(t, graph, "r1", "a1")
	if signature != (impl.SignatureView{Signature: "sig-1", Signer: "r1", Target: "a1"}) {
		t.Fatalf("SignKey(r1, a1) = %+v, want the first signature", signature)
	}
	trusted := mustVerify(t, graph, "hello", "alice")
	if !trusted.Valid || trusted.Cached || trusted.Path != 1 || trusted.Fingerprint != "a1" {
		t.Fatalf("VerifySignature(alice) after the signature = %+v, want a one-hop path", trusted)
	}
	trustedHit := mustVerify(t, graph, "hello", "alice")
	if !trustedHit.Cached || !trustedHit.Valid {
		t.Fatalf("second VerifySignature(alice) = %+v, want a cached hit", trustedHit)
	}
	if path, ok := graph.TrustPath("root"); !ok || !slices.Equal(path, []string{"root"}) {
		t.Fatalf("TrustPath(root) = %v/%v, want [root]", path, ok)
	}
	if path, ok := graph.TrustPath("alice"); !ok || !slices.Equal(path, []string{"root", "alice"}) {
		t.Fatalf("TrustPath(alice) = %v/%v, want [root alice]", path, ok)
	}
	if hops, ok := graph.PathLength("root"); !ok || hops != 0 {
		t.Fatalf("PathLength(root) = %d/%v, want 0", hops, ok)
	}
	if hops, ok := graph.PathLength("alice"); !ok || hops != 1 {
		t.Fatalf("PathLength(alice) = %d/%v, want 1", hops, ok)
	}
	if view, ok := graph.Key("a1"); !ok || view.Signatures != 1 {
		t.Fatalf("Key(a1) = %+v/%v, want one incoming signature", view, ok)
	}
	if got := graph.LastVerify(); got != trustedHit {
		t.Fatalf("LastVerify() = %+v, want %+v", got, trustedHit)
	}
	if got := graph.Summary(); got != (impl.Summary{Keys: 2, Signatures: 1, Cache: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one signature and one cached result", got)
	}
	stats := graph.Stats()
	if stats.Imports != 2 || stats.Signs != 1 || stats.Verifies != 4 || stats.CacheHits != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two imports, one signature and four verifications", stats)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTrustPathSpansSignatureHops(t *testing.T) {
	graph := newTrustGraph(t)
	mustImportKey(t, graph, "root", "r1", impl.TrustFull)
	mustImportKey(t, graph, "mid", "m1", impl.TrustMarginal)
	mustImportKey(t, graph, "leaf", "l1", impl.TrustNone)
	mustImportKey(t, graph, "deep", "d1", impl.TrustNone)
	mustSignKey(t, graph, "r1", "m1")
	second := mustSignKey(t, graph, "m1", "l1")
	if _, err := graph.SignKey("l1", "d1"); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("SignKey from an untrusted key = %v, want ErrUntrusted", err)
	}
	if _, err := graph.SetTrust("l1", impl.TrustMarginal); err != nil {
		t.Fatalf("SetTrust(l1, marginal): %v", err)
	}
	mustSignKey(t, graph, "l1", "d1")
	if hops, ok := graph.PathLength("leaf"); !ok || hops != 2 {
		t.Fatalf("PathLength(leaf) = %d/%v, want 2", hops, ok)
	}
	if path, ok := graph.TrustPath("leaf"); !ok || !slices.Equal(path, []string{"root", "mid", "leaf"}) {
		t.Fatalf("TrustPath(leaf) = %v/%v, want the two-hop path", path, ok)
	}
	report := mustVerify(t, graph, "message", "leaf")
	if !report.Valid || report.Path != 2 {
		t.Fatalf("VerifySignature(leaf) = %+v, want a two-hop path", report)
	}
	if hops, ok := graph.PathLength("deep"); ok || hops != 0 {
		t.Fatalf("PathLength(deep) = %d/%v, want no path beyond the bound", hops, ok)
	}
	deep := mustVerify(t, graph, "message", "deep")
	if deep.Valid || deep.Path != 0 {
		t.Fatalf("VerifySignature(deep) = %+v, want no path", deep)
	}
	if _, err := graph.RevokeSignature(second.Signature); err != nil {
		t.Fatalf("RevokeSignature(%s): %v", second.Signature, err)
	}
	if hops, ok := graph.PathLength("leaf"); ok || hops != 0 {
		t.Fatalf("PathLength(leaf) after the revocation = %d/%v, want no path", hops, ok)
	}
	stats := graph.Stats()
	if stats.Imports != 4 || stats.Signs != 3 || stats.Rejected != 1 || stats.SignatureRevokes != 1 {
		t.Fatalf("Stats() = %+v, want four imports, three signatures and one rejection", stats)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRevokeKeyUpdatesKeyState(t *testing.T) {
	graph := newTrustGraph(t)
	mustImportKey(t, graph, "root", "r1", impl.TrustFull)
	mustImportKey(t, graph, "alice", "a1", impl.TrustMarginal)
	mustSignKey(t, graph, "r1", "a1")
	mustVerify(t, graph, "hello", "alice")
	report, err := graph.RevokeKey("a1")
	if err != nil {
		t.Fatalf("RevokeKey(a1): %v", err)
	}
	checkTrustScan(t, report.Scanned, graph.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.RevokeReport{Fingerprint: "a1", Revoked: true, Revision: 4}) {
		t.Fatalf("RevokeKey(a1) = %+v, want the key revoked at revision 4", report)
	}
	if view, ok := graph.Key("a1"); !ok || !view.Revoked || view.Valid {
		t.Fatalf("Key(a1) = %+v/%v, want a revoked key", view, ok)
	}
	if got := graph.Revoked(); !slices.Equal(got, []string{"a1"}) {
		t.Fatalf("Revoked() = %v, want [a1]", got)
	}
	if _, err := graph.RevokeKey("a1"); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("repeated RevokeKey = %v, want ErrRevoked", err)
	}
	if _, err := graph.RevokeKey("ghost"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("RevokeKey for an unknown key = %v, want ErrUnknownKey", err)
	}
	if got := graph.LastRevoke(); got != report {
		t.Fatalf("LastRevoke() = %+v, want %+v", got, report)
	}
	stats := graph.Stats()
	if stats.Revocations != 1 || stats.Rejected != 2 || stats.RevokedHeld != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one revocation and two rejections", stats)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireSignatureAndSweepDeadEdges(t *testing.T) {
	graph := newTrustGraph(t)
	mustImportKey(t, graph, "root", "r1", impl.TrustFull)
	mustImportKey(t, graph, "alice", "a1", impl.TrustMarginal)
	signature := mustSignKey(t, graph, "r1", "a1")
	report, err := graph.ExpireSignature(signature.Signature)
	if err != nil {
		t.Fatalf("ExpireSignature(%s): %v", signature.Signature, err)
	}
	if report.Signature != signature.Signature || report.Revision != 4 {
		t.Fatalf("ExpireSignature = %+v, want the first signature expired at revision 4", report)
	}
	if view, ok := graph.Signature(signature.Signature); !ok || !view.Expired {
		t.Fatalf("Signature(sig-1) = %+v/%v, want it expired", view, ok)
	}
	if hops, ok := graph.PathLength("alice"); ok || hops != 0 {
		t.Fatalf("PathLength(alice) = %d/%v, want the expired edge ignored", hops, ok)
	}
	if _, err := graph.ExpireSignature(signature.Signature); !errors.Is(err, impl.ErrSignatureState) {
		t.Fatalf("repeated ExpireSignature = %v, want ErrSignatureState", err)
	}
	if _, err := graph.RevokeSignature(signature.Signature); !errors.Is(err, impl.ErrSignatureState) {
		t.Fatalf("RevokeSignature of an expired signature = %v, want ErrSignatureState", err)
	}
	if _, err := graph.RevokeSignature("ghost"); !errors.Is(err, impl.ErrUnknownSignature) {
		t.Fatalf("RevokeSignature for an unknown signature = %v, want ErrUnknownSignature", err)
	}
	sweep, err := graph.SweepRevoked()
	if err != nil {
		t.Fatalf("SweepRevoked(): %v", err)
	}
	checkTrustScan(t, sweep.Scanned, graph.Config().MaxScan)
	sweep.Scanned = 0
	if sweep != (impl.SweepReport{Before: 1, After: 0, Dropped: 1, Revision: 5}) {
		t.Fatalf("SweepRevoked() = %+v, want the expired edge dropped at revision 5", sweep)
	}
	if got := graph.SignatureCount(); got != 0 {
		t.Fatalf("SignatureCount() after the sweep = %d, want 0", got)
	}
	if got := graph.LastSweep(); got != sweep {
		t.Fatalf("LastSweep() = %+v, want %+v", got, sweep)
	}
	stats := graph.Stats()
	if stats.Expirations != 1 || stats.Sweeps != 1 || stats.Rejected != 3 || stats.SignaturesHeld != 0 {
		t.Fatalf("Stats() = %+v, want one expiration and three rejections", stats)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedKeysAndArguments(t *testing.T) {
	graph := newTrustGraph(t)
	if _, err := graph.ImportKey("", "f1", impl.TrustFull); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportKey with an empty owner = %v, want ErrArgument", err)
	}
	if _, err := graph.ImportKey("alice", "", impl.TrustFull); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportKey with an empty fingerprint = %v, want ErrArgument", err)
	}
	if _, err := graph.ImportKey("alice", "f1", impl.TrustLevel("bogus")); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportKey with an unknown trust level = %v, want ErrArgument", err)
	}
	mustImportKey(t, graph, "alice", "f1", impl.TrustFull)
	if _, err := graph.ImportKey("bob", "f1", impl.TrustFull); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("ImportKey with a repeated fingerprint = %v, want ErrDuplicateKey", err)
	}
	if _, err := graph.ImportKey("alice", "f2", impl.TrustFull); !errors.Is(err, impl.ErrDuplicateOwner) {
		t.Fatalf("ImportKey with a repeated owner = %v, want ErrDuplicateOwner", err)
	}
	mustImportKey(t, graph, "bob", "f2", impl.TrustMarginal)
	if _, err := graph.SetTrust("ghost", impl.TrustFull); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("SetTrust for an unknown key = %v, want ErrUnknownKey", err)
	}
	if _, err := graph.SetTrust("f1", impl.TrustLevel("weird")); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetTrust with an unknown level = %v, want ErrArgument", err)
	}
	if _, err := graph.SignKey("ghost", "f1"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("SignKey from an unknown key = %v, want ErrUnknownKey", err)
	}
	if _, err := graph.SignKey("f1", "f1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SignKey by a key on itself = %v, want ErrArgument", err)
	}
	if _, err := graph.VerifySignature("", "alice"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("VerifySignature without a message = %v, want ErrArgument", err)
	}
	if _, err := graph.VerifySignature("message", "ghost"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("VerifySignature for an unknown owner = %v, want ErrUnknownKey", err)
	}
	stats := graph.Stats()
	if stats.Imports != 2 || stats.Rejected != 11 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two imports and eleven rejections", stats)
	}
	if got := graph.KeyCount(); got != 2 {
		t.Fatalf("KeyCount() = %d, want 2", got)
	}
	if got := graph.SignatureCount(); got != 0 {
		t.Fatalf("SignatureCount() = %d, want 0", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateAndDeadSignatures(t *testing.T) {
	graph := newTrustGraph(t)
	mustImportKey(t, graph, "root", "r1", impl.TrustFull)
	mustImportKey(t, graph, "alice", "a1", impl.TrustMarginal)
	mustImportKey(t, graph, "bob", "b1", impl.TrustNone)
	first := mustSignKey(t, graph, "r1", "a1")
	if _, err := graph.SignKey("r1", "a1"); !errors.Is(err, impl.ErrDuplicateSignature) {
		t.Fatalf("repeated SignKey = %v, want ErrDuplicateSignature", err)
	}
	if _, err := graph.SignKey("b1", "r1"); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("SignKey from an untrusted key = %v, want ErrUntrusted", err)
	}
	if _, err := graph.SignKey("a1", "a1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SignKey by a key on itself = %v, want ErrArgument", err)
	}
	if _, err := graph.RevokeSignature(first.Signature); err != nil {
		t.Fatalf("RevokeSignature(%s): %v", first.Signature, err)
	}
	if _, err := graph.RevokeSignature(first.Signature); !errors.Is(err, impl.ErrSignatureState) {
		t.Fatalf("repeated RevokeSignature = %v, want ErrSignatureState", err)
	}
	if _, err := graph.ExpireSignature(first.Signature); !errors.Is(err, impl.ErrSignatureState) {
		t.Fatalf("ExpireSignature of a revoked signature = %v, want ErrSignatureState", err)
	}
	if _, err := graph.RevokeSignature("ghost"); !errors.Is(err, impl.ErrUnknownSignature) {
		t.Fatalf("RevokeSignature for an unknown signature = %v, want ErrUnknownSignature", err)
	}
	if hops, ok := graph.PathLength("alice"); ok || hops != 0 {
		t.Fatalf("PathLength(alice) after the revocation = %d/%v, want no path", hops, ok)
	}
	second := mustSignKey(t, graph, "r1", "a1")
	if second.Signature != "sig-2" {
		t.Fatalf("re-signing produced %q, want sig-2", second.Signature)
	}
	if hops, ok := graph.PathLength("alice"); !ok || hops != 1 {
		t.Fatalf("PathLength(alice) after re-signing = %d/%v, want 1", hops, ok)
	}
	stats := graph.Stats()
	if stats.Signs != 2 || stats.SignatureRevokes != 1 || stats.Rejected != 6 || stats.SignaturesHeld != 2 {
		t.Fatalf("Stats() = %+v, want two signatures and six rejections", stats)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestKeySignatureAndCacheQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxKeys:       2,
		MaxSignatures: 1,
		MaxPathLength: 1,
		MaxCache:      2,
		MaxScan:       16,
	}
	graph := impl.NewTrustGraph(cfg)
	mustImportKey(t, graph, "alice", "f1", impl.TrustFull)
	mustImportKey(t, graph, "bob", "f2", impl.TrustMarginal)
	if _, err := graph.ImportKey("carol", "f3", impl.TrustNone); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("ImportKey past the key capacity = %v, want ErrKeyLimit", err)
	}
	mustSignKey(t, graph, "f1", "f2")
	if _, err := graph.SignKey("f2", "f1"); !errors.Is(err, impl.ErrSignatureLimit) {
		t.Fatalf("SignKey past the signature capacity = %v, want ErrSignatureLimit", err)
	}
	mustVerify(t, graph, "m1", "alice")
	mustVerify(t, graph, "m2", "alice")
	tightKeys := cfg
	tightKeys.MaxKeys = 1
	if err := graph.Configure(tightKeys); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the key count = %v, want ErrConfig", err)
	}
	tightSignatures := cfg
	tightSignatures.MaxSignatures = 0
	if err := graph.Configure(tightSignatures); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the signature count = %v, want ErrConfig", err)
	}
	tightCache := cfg
	tightCache.MaxCache = 1
	if err := graph.Configure(tightCache); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the cached result count = %v, want ErrConfig", err)
	}
	zeroPath := cfg
	zeroPath.MaxPathLength = 0
	if err := graph.Configure(zeroPath); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero path bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxKeys:       4,
		MaxSignatures: 4,
		MaxPathLength: 2,
		MaxCache:      4,
		MaxScan:       24,
	}
	if err := graph.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustImportKey(t, graph, "carol", "f3", impl.TrustNone)
	mustSignKey(t, graph, "f2", "f3")
	if hops, ok := graph.PathLength("carol"); !ok || hops != 2 {
		t.Fatalf("PathLength(carol) = %d/%v, want 2", hops, ok)
	}
	report := mustVerify(t, graph, "m3", "carol")
	if !report.Valid || report.Path != 2 {
		t.Fatalf("VerifySignature(carol) = %+v, want the two-hop path", report)
	}
	if got := graph.Summary(); got != (impl.Summary{
		Keys: 3, Signatures: 2, Cache: 3, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want three keys and two signatures", got)
	}
	stats := graph.Stats()
	if stats.Imports != 3 || stats.Signs != 2 || stats.Verifies != 3 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want three imports, two signs and six rejections", stats)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVerifyAndSweepScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxKeys:       6,
		MaxSignatures: 6,
		MaxPathLength: 2,
		MaxCache:      5,
		MaxScan:       8,
	}
	graph := impl.NewTrustGraph(cfg)
	mustImportKey(t, graph, "root", "r1", impl.TrustFull)
	mustImportKey(t, graph, "mid", "m1", impl.TrustMarginal)
	mustImportKey(t, graph, "leaf", "l1", impl.TrustNone)
	mustSignKey(t, graph, "r1", "m1")
	mustSignKey(t, graph, "m1", "l1")
	verify := mustVerify(t, graph, "message", "leaf")
	checkTrustScan(t, verify.Scanned, graph.Config().MaxScan)
	sweep, err := graph.SweepRevoked()
	if err != nil {
		t.Fatalf("SweepRevoked(): %v", err)
	}
	checkTrustScan(t, sweep.Scanned, graph.Config().MaxScan)
	if got := graph.Stats().Scanned; got < 0 || got > graph.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 0 and %d", got, graph.Config().MaxScan)
	}
	if got := graph.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsGraph(t *testing.T) {
	source := newTrustGraph(t)
	mustImportKey(t, source, "root", "r1", impl.TrustFull)
	mustImportKey(t, source, "alice", "a1", impl.TrustMarginal)
	mustImportKey(t, source, "bob", "b1", impl.TrustMarginal)
	mustSignKey(t, source, "r1", "a1")
	mustSignKey(t, source, "a1", "b1")
	mustVerify(t, source, "hello", "bob")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTrustGraph(impl.Config{
		MaxKeys:       10,
		MaxSignatures: 10,
		MaxPathLength: 3,
		MaxCache:      10,
		MaxScan:       48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testTrustConfig() {
		t.Fatalf("Config() after restore = %+v, want %+v", got, testTrustConfig())
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.KeyCount(); got != 3 {
		t.Fatalf("KeyCount() after restore = %d, want 3", got)
	}
	if got := fresh.SignatureCount(); got != 2 {
		t.Fatalf("SignatureCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Key("a1"); !ok || !view.Valid || view.Trust != impl.TrustMarginal {
		t.Fatalf("Key(a1) after restore = %+v/%v, want the marginal key", view, ok)
	}
	if view, ok := fresh.Signature("sig-2"); !ok || view.Signer != "a1" || view.Target != "b1" {
		t.Fatalf("Signature(sig-2) after restore = %+v/%v, want the second edge", view, ok)
	}
	if path, ok := fresh.TrustPath("bob"); !ok || !slices.Equal(path, []string{"root", "alice", "bob"}) {
		t.Fatalf("TrustPath(bob) after restore = %v/%v, want the two-hop path", path, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		Keys: 3, Signatures: 2, Cache: 1, Revision: 5,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	mustImportKey(t, fresh, "carol", "c1", impl.TrustNone)
	if _, err := fresh.SignKey("r1", "c1"); err != nil {
		t.Fatalf("SignKey(r1, c1) after restore: %v", err)
	}
	report := mustVerify(t, fresh, "hello", "carol")
	if !report.Valid || report.Path != 1 {
		t.Fatalf("VerifySignature(carol) after restore = %+v, want a one-hop path", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesGraphIntact(t *testing.T) {
	graph := newTrustGraph(t)
	mustImportKey(t, graph, "root", "r1", impl.TrustFull)
	mustImportKey(t, graph, "alice", "a1", impl.TrustMarginal)
	mustSignKey(t, graph, "r1", "a1")
	mustVerify(t, graph, "hello", "alice")
	data, err := graph.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-trust-graph-snapshot"), data[:len(data)/2]} {
		if err := graph.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := graph.Generation(); got != 3 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 3", i, got)
		}
		if got := graph.KeyCount(); got != 2 {
			t.Fatalf("KeyCount() after rejected payload %d = %d, want 2", i, got)
		}
		if got := graph.SignatureCount(); got != 1 {
			t.Fatalf("SignatureCount() after rejected payload %d = %d, want 1", i, got)
		}
		if view, ok := graph.Key("a1"); !ok || view.Revoked || !view.Valid {
			t.Fatalf("Key(a1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := graph.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelVerificationOnDistinctKeys(t *testing.T) {
	cfg := impl.Config{
		MaxKeys:       10,
		MaxSignatures: 10,
		MaxPathLength: 2,
		MaxCache:      10,
		MaxScan:       32,
	}
	graph := impl.NewTrustGraph(cfg)
	mustImportKey(t, graph, "root", "r1", impl.TrustFull)
	owners := []string{"c0", "c1", "c2", "c3", "c4", "c5"}
	for _, owner := range owners {
		mustImportKey(t, graph, owner, "f"+owner, impl.TrustFull)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(owners))
	for _, owner := range owners {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := graph.VerifySignature("message-"+name, name); err != nil {
				failures <- err
			}
		}(owner)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel VerifySignature: %v", err)
	}
	for _, owner := range owners {
		if view, ok := graph.KeyByOwner(owner); !ok || !view.Valid {
			t.Fatalf("KeyByOwner(%s) = %+v/%v, want a valid key", owner, view, ok)
		}
	}
	stats := graph.Stats()
	if stats.Imports != 7 || stats.Verifies != 6 || stats.CacheHits != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want seven imports and six verifications", stats)
	}
	if got := graph.Summary(); got != (impl.Summary{Keys: 7, Cache: 6, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want seven keys over six cached results", got)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDeepPathAndUntrustedSigner(t *testing.T) {
	graph := newTrustGraph(t)
	mustImportKey(t, graph, "root", "r1", impl.TrustFull)
	mustImportKey(t, graph, "mid", "m1", impl.TrustMarginal)
	mustImportKey(t, graph, "leaf", "l1", impl.TrustNone)
	mustImportKey(t, graph, "deep", "d1", impl.TrustNone)
	mustSignKey(t, graph, "r1", "m1")
	mustSignKey(t, graph, "m1", "l1")
	if _, err := graph.SignKey("l1", "d1"); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("SignKey from a key without trust = %v, want ErrUntrusted", err)
	}
	if hops, ok := graph.PathLength("leaf"); !ok || hops != 2 {
		t.Fatalf("PathLength(leaf) = %d/%v, want 2", hops, ok)
	}
	if hops, ok := graph.PathLength("deep"); ok || hops != 0 {
		t.Fatalf("PathLength(deep) = %d/%v, want no path", hops, ok)
	}
	report := mustVerify(t, graph, "message", "deep")
	if report.Valid {
		t.Fatalf("VerifySignature(deep) = %+v, want an unreachable key", report)
	}
	if _, ok := graph.TrustPath("deep"); ok {
		t.Fatalf("TrustPath(deep) = true, want no path")
	}
	stats := graph.Stats()
	if stats.Imports != 4 || stats.Signs != 2 || stats.Rejected != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want four imports and two signatures", stats)
	}
	if err := graph.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

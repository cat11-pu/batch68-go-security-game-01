package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-physics-manifold-cache"
)

func testManifoldConfig() impl.Config {
	return impl.Config{
		MaxBodies:   6,
		MaxPairs:    6,
		MaxContacts: 8,
		MaxScan:     32,
	}
}

func newManifoldCache(t *testing.T) *impl.PhysicsManifoldCache {
	t.Helper()
	return impl.NewPhysicsManifoldCache(testManifoldConfig())
}

func addBody(t *testing.T, cache *impl.PhysicsManifoldCache, body string) impl.BodyView {
	t.Helper()
	view, err := cache.AddBody(body)
	if err != nil {
		t.Fatalf("AddBody(%s): %v", body, err)
	}
	return view
}

func touchPair(t *testing.T, cache *impl.PhysicsManifoldCache, a, b string, contacts int) impl.TouchReceipt {
	t.Helper()
	receipt, err := cache.Touch(a, b, contacts)
	if err != nil {
		t.Fatalf("Touch(%s, %s, %d): %v", a, b, contacts, err)
	}
	checkScan(t, receipt.Scanned, cache.Config().MaxScan)
	return receipt
}

func forgetPair(t *testing.T, cache *impl.PhysicsManifoldCache, a, b string) impl.ForgetReport {
	t.Helper()
	report, err := cache.Forget(a, b)
	if err != nil {
		t.Fatalf("Forget(%s, %s): %v", a, b, err)
	}
	return report
}

func beginSolve(t *testing.T, cache *impl.PhysicsManifoldCache) impl.SolveView {
	t.Helper()
	view, err := cache.BeginSolve()
	if err != nil {
		t.Fatalf("BeginSolve: %v", err)
	}
	return view
}

func commitSolve(t *testing.T, cache *impl.PhysicsManifoldCache, step uint64) impl.SolveReport {
	t.Helper()
	report, err := cache.CommitSolve(step)
	if err != nil {
		t.Fatalf("CommitSolve(%d): %v", step, err)
	}
	checkScan(t, report.Scanned, cache.Config().MaxScan)
	return report
}

func abortSolve(t *testing.T, cache *impl.PhysicsManifoldCache, step uint64) impl.SolveReport {
	t.Helper()
	report, err := cache.AbortSolve(step)
	if err != nil {
		t.Fatalf("AbortSolve(%d): %v", step, err)
	}
	return report
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 0 and %d", scanned, max)
	}
}

func wantBodies(t *testing.T, what string, got, want []string) {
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

func TestNewCacheReportsEmptyState(t *testing.T) {
	cache := impl.NewPhysicsManifoldCache(testManifoldConfig())
	if got := cache.Config(); got != testManifoldConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testManifoldConfig())
	}
	if got := cache.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := cache.Bodies(); len(got) != 0 {
		t.Fatalf("Bodies() = %v, want none", got)
	}
	if got := cache.BodyCount(); got != 0 {
		t.Fatalf("BodyCount() = %d, want 0", got)
	}
	if view, ok := cache.Body("crate"); ok || view.Body != "" {
		t.Fatalf("Body(crate) = %+v/%v, want an unknown body", view, ok)
	}
	if got := cache.Pairs("crate"); len(got) != 0 {
		t.Fatalf("Pairs(crate) = %v, want none", got)
	}
	if got := cache.PairCount(); got != 0 {
		t.Fatalf("PairCount() = %d, want 0", got)
	}
	if view, ok := cache.Pair("crate", "floor"); ok || view.A != "" {
		t.Fatalf("Pair(crate, floor) = %+v/%v, want no pair", view, ok)
	}
	if view, ok := cache.Solve(); ok || view.Open {
		t.Fatalf("Solve() = %+v/%v, want no open solve", view, ok)
	}
	if got := cache.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := cache.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := cache.LastTouch(); got != (impl.TouchReceipt{}) {
		t.Fatalf("LastTouch() = %+v, want zero", got)
	}
	if got := cache.LastForget(); got != (impl.ForgetReport{}) {
		t.Fatalf("LastForget() = %+v, want zero", got)
	}
	if got := cache.LastSolve(); got != (impl.SolveReport{}) {
		t.Fatalf("LastSolve() = %+v, want zero", got)
	}
	if got := cache.LastRemove(); got != (impl.RemoveReport{}) {
		t.Fatalf("LastRemove() = %+v, want zero", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate() on an empty cache: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	cache := newManifoldCache(t)
	addBody(t, cache, "crate")
	addBody(t, cache, "floor")
	tight := testManifoldConfig()
	tight.MaxBodies = 1
	if err := cache.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the live bodies = %v, want ErrConfig", err)
	}
	if got := cache.Config(); got != testManifoldConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxBodies: 8, MaxPairs: 8, MaxContacts: 8, MaxScan: 40}
	if err := cache.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := cache.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := addBody(t, cache, "barrel")
	if view != (impl.BodyView{Body: "barrel", Revision: 3}) {
		t.Fatalf("AddBody(barrel) = %+v, want the third body at revision 3", view)
	}
	if err := cache.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.MaxScan = -1
	if err := cache.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	stats := cache.Stats()
	if stats.Bodies != 3 || stats.Rejected != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three bodies and three rejections", stats)
	}
	if got := cache.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddBodyIndexesBodies(t *testing.T) {
	cache := newManifoldCache(t)
	first := addBody(t, cache, "crate")
	if first != (impl.BodyView{Body: "crate", Revision: 1}) {
		t.Fatalf("AddBody(crate) = %+v, want the first body at revision 1", first)
	}
	second := addBody(t, cache, "floor")
	if second != (impl.BodyView{Body: "floor", Revision: 2}) {
		t.Fatalf("AddBody(floor) = %+v, want the second body at revision 2", second)
	}
	if got := cache.BodyCount(); got != 2 {
		t.Fatalf("BodyCount() = %d, want 2", got)
	}
	wantBodies(t, "Bodies()", cache.Bodies(), []string{"crate", "floor"})
	if view, ok := cache.Body("crate"); !ok || view != (impl.BodyView{Body: "crate", Revision: 1}) {
		t.Fatalf("Body(crate) = %+v/%v, want the registered body", view, ok)
	}
	if _, err := cache.AddBody("crate"); !errors.Is(err, impl.ErrDuplicateBody) {
		t.Fatalf("repeated AddBody(crate) = %v, want ErrDuplicateBody", err)
	}
	if _, err := cache.AddBody(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddBody with an empty identifier = %v, want ErrArgument", err)
	}
	addBody(t, cache, "barrel")
	addBody(t, cache, "post")
	addBody(t, cache, "wall")
	addBody(t, cache, "ramp")
	if _, err := cache.AddBody("overlay"); !errors.Is(err, impl.ErrBodyLimit) {
		t.Fatalf("AddBody past the body cap = %v, want ErrBodyLimit", err)
	}
	if got := cache.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := cache.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTouchCreatesPair(t *testing.T) {
	cache := newManifoldCache(t)
	addBody(t, cache, "crate")
	addBody(t, cache, "floor")
	addBody(t, cache, "barrel")
	first := touchPair(t, cache, "crate", "floor", 4)
	first.Scanned = 0
	if first != (impl.TouchReceipt{
		A: "crate", B: "floor", Contacts: 4, Pairs: 1, Created: true, Revision: 4,
	}) {
		t.Fatalf("Touch(crate, floor, 4) = %+v, want a created pair at revision 4", first)
	}
	if view, ok := cache.Pair("crate", "floor"); !ok || view != (impl.PairView{
		A: "crate", B: "floor", Contacts: 4, Touches: 1, Revision: 4,
	}) {
		t.Fatalf("Pair(crate, floor) = %+v/%v, want the cached pair", view, ok)
	}
	second := touchPair(t, cache, "crate", "barrel", 2)
	second.Scanned = 0
	if second != (impl.TouchReceipt{
		A: "barrel", B: "crate", Contacts: 2, Pairs: 2, Created: true, Revision: 5,
	}) {
		t.Fatalf("Touch(crate, barrel, 2) = %+v, want the canonical pair at revision 5", second)
	}
	if got := cache.PairCount(); got != 2 {
		t.Fatalf("PairCount() = %d, want 2", got)
	}
	wantBodies(t, "Pairs(crate)", cache.Pairs("crate"), []string{"barrel|crate", "crate|floor"})
	wantBodies(t, "Pairs(barrel)", cache.Pairs("barrel"), []string{"barrel|crate"})
	if view, ok := cache.Body("crate"); !ok || view != (impl.BodyView{Body: "crate", Pairs: 2, Touches: 2, Revision: 5}) {
		t.Fatalf("Body(crate) = %+v/%v, want two pairs", view, ok)
	}
	if view, ok := cache.Body("floor"); !ok || view != (impl.BodyView{Body: "floor", Pairs: 1, Touches: 1, Revision: 4}) {
		t.Fatalf("Body(floor) = %+v/%v, want one pair", view, ok)
	}
	if got := cache.Summary(); got != (impl.Summary{Bodies: 3, Pairs: 2, Contacts: 6, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want two pairs over three bodies", got)
	}
	stats := cache.Stats()
	if stats.Bodies != 3 || stats.Touches != 2 || stats.Created != 2 || stats.Pairs != 2 || stats.Contacts != 6 {
		t.Fatalf("Stats() = %+v, want two created pairs", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPairsListByBody(t *testing.T) {
	cache := newManifoldCache(t)
	addBody(t, cache, "crate")
	addBody(t, cache, "floor")
	addBody(t, cache, "barrel")
	touchPair(t, cache, "floor", "barrel", 3)
	touchPair(t, cache, "crate", "floor", 5)
	if view, ok := cache.Pair("floor", "barrel"); !ok || view != (impl.PairView{
		A: "barrel", B: "floor", Contacts: 3, Touches: 1, Revision: 4,
	}) {
		t.Fatalf("Pair(floor, barrel) = %+v/%v, want the canonical pair", view, ok)
	}
	if view, ok := cache.Pair("floor", "crate"); !ok || view != (impl.PairView{
		A: "crate", B: "floor", Contacts: 5, Touches: 1, Revision: 5,
	}) {
		t.Fatalf("Pair(floor, crate) = %+v/%v, want the canonical pair", view, ok)
	}
	wantBodies(t, "Pairs(floor)", cache.Pairs("floor"), []string{"barrel|floor", "crate|floor"})
	wantBodies(t, "Pairs(crate)", cache.Pairs("crate"), []string{"crate|floor"})
	wantBodies(t, "Pairs(barrel)", cache.Pairs("barrel"), []string{"barrel|floor"})
	if view, ok := cache.Body("floor"); !ok || view != (impl.BodyView{Body: "floor", Pairs: 2, Touches: 2, Revision: 5}) {
		t.Fatalf("Body(floor) = %+v/%v, want two pairs", view, ok)
	}
	if got := cache.Summary(); got != (impl.Summary{Bodies: 3, Pairs: 2, Contacts: 8, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want two pairs over eight contacts", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestForgetDropsPair(t *testing.T) {
	cache := newManifoldCache(t)
	addBody(t, cache, "crate")
	addBody(t, cache, "floor")
	touchPair(t, cache, "crate", "floor", 4)
	report := forgetPair(t, cache, "floor", "crate")
	if report != (impl.ForgetReport{
		A: "crate", B: "floor", Contacts: 4, Removed: 1, Pairs: 0, Revision: 4,
	}) {
		t.Fatalf("Forget(floor, crate) = %+v, want the pair dropped at revision 4", report)
	}
	if view, ok := cache.Pair("crate", "floor"); ok || view.A != "" {
		t.Fatalf("Pair(crate, floor) after forget = %+v/%v, want no pair", view, ok)
	}
	if got := cache.PairCount(); got != 0 {
		t.Fatalf("PairCount() = %d, want 0", got)
	}
	wantBodies(t, "Pairs(crate)", cache.Pairs("crate"), nil)
	wantBodies(t, "Pairs(floor)", cache.Pairs("floor"), nil)
	if view, ok := cache.Body("crate"); !ok || view != (impl.BodyView{Body: "crate", Touches: 1, Revision: 4}) {
		t.Fatalf("Body(crate) = %+v/%v, want the touch kept without pairs", view, ok)
	}
	if _, err := cache.Forget("crate", "floor"); !errors.Is(err, impl.ErrUnknownPair) {
		t.Fatalf("repeated Forget = %v, want ErrUnknownPair", err)
	}
	stats := cache.Stats()
	if stats.Forgets != 1 || stats.Rejected != 1 || stats.Pairs != 0 || stats.Contacts != 0 {
		t.Fatalf("Stats() = %+v, want one forget and one rejection", stats)
	}
	if got := cache.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSolvePublishesWarmPairs(t *testing.T) {
	cache := newManifoldCache(t)
	addBody(t, cache, "crate")
	addBody(t, cache, "floor")
	touchPair(t, cache, "crate", "floor", 4)
	view := beginSolve(t, cache)
	if view != (impl.SolveView{Step: 1, Pairs: 1, Contacts: 4, Open: true, Revision: 4}) {
		t.Fatalf("BeginSolve() = %+v, want one captured pair at revision 4", view)
	}
	if got, ok := cache.Solve(); !ok || got != view {
		t.Fatalf("Solve() = %+v/%v, want the open pass", got, ok)
	}
	report := commitSolve(t, cache, 1)
	report.Scanned = 0
	if report != (impl.SolveReport{
		Step: 1, Pairs: 1, Contacts: 4, Published: 1, Revision: 5,
	}) {
		t.Fatalf("CommitSolve(1) = %+v, want one published pair at revision 5", report)
	}
	if got, ok := cache.Solve(); ok || got.Open {
		t.Fatalf("Solve() after commit = %+v/%v, want no open pass", got, ok)
	}
	if view, ok := cache.Pair("crate", "floor"); !ok || view != (impl.PairView{
		A: "crate", B: "floor", Contacts: 4, Touches: 1, Warm: true, Revision: 5,
	}) {
		t.Fatalf("Pair(crate, floor) = %+v/%v, want the warmed manifold", view, ok)
	}
	if got := cache.Summary(); got != (impl.Summary{Bodies: 2, Pairs: 1, Contacts: 4, Warm: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one warm pair", got)
	}
	second := beginSolve(t, cache)
	if second.Step != 2 || second.Revision != 6 {
		t.Fatalf("second BeginSolve() = %+v, want step 2 at revision 6", second)
	}
	commitSolve(t, cache, 2)
	stats := cache.Stats()
	if stats.Begins != 2 || stats.Commits != 2 || stats.Published != 2 || stats.Warm != 1 {
		t.Fatalf("Stats() = %+v, want two solved passes", stats)
	}
	if got := cache.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRemoveEmptyBody(t *testing.T) {
	cache := newManifoldCache(t)
	addBody(t, cache, "crate")
	addBody(t, cache, "floor")
	report, err := cache.RemoveBody("floor")
	if err != nil {
		t.Fatalf("RemoveBody(floor): %v", err)
	}
	if report != (impl.RemoveReport{Body: "floor", Removed: 1, Revision: 3}) {
		t.Fatalf("RemoveBody(floor) = %+v, want the empty body removed at revision 3", report)
	}
	if view, ok := cache.Body("floor"); ok || view.Body != "" {
		t.Fatalf("Body(floor) after removal = %+v/%v, want no body", view, ok)
	}
	if got := cache.BodyCount(); got != 1 {
		t.Fatalf("BodyCount() = %d, want 1", got)
	}
	wantBodies(t, "Bodies()", cache.Bodies(), []string{"crate"})
	if _, err := cache.RemoveBody("floor"); !errors.Is(err, impl.ErrRemovedBody) {
		t.Fatalf("repeated RemoveBody(floor) = %v, want ErrRemovedBody", err)
	}
	view := addBody(t, cache, "floor")
	if view != (impl.BodyView{Body: "floor", Revision: 4}) {
		t.Fatalf("AddBody(floor) after removal = %+v, want a fresh body at revision 4", view)
	}
	stats := cache.Stats()
	if stats.Bodies != 3 || stats.Removes != 1 || stats.Rejected != 1 || stats.Pairs != 0 {
		t.Fatalf("Stats() = %+v, want three registrations and one removal", stats)
	}
	if got := cache.BodyCount(); got != 2 {
		t.Fatalf("BodyCount() = %d, want 2", got)
	}
	if got := cache.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedBodies(t *testing.T) {
	cache := newManifoldCache(t)
	if _, err := cache.AddBody(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddBody with an empty identifier = %v, want ErrArgument", err)
	}
	addBody(t, cache, "crate")
	if _, err := cache.AddBody("crate"); !errors.Is(err, impl.ErrDuplicateBody) {
		t.Fatalf("repeated AddBody = %v, want ErrDuplicateBody", err)
	}
	addBody(t, cache, "floor")
	addBody(t, cache, "barrel")
	addBody(t, cache, "post")
	addBody(t, cache, "wall")
	addBody(t, cache, "ramp")
	if _, err := cache.AddBody("overlay"); !errors.Is(err, impl.ErrBodyLimit) {
		t.Fatalf("AddBody past the cap = %v, want ErrBodyLimit", err)
	}
	if _, err := cache.RemoveBody("ghost"); !errors.Is(err, impl.ErrUnknownBody) {
		t.Fatalf("RemoveBody for an unknown body = %v, want ErrUnknownBody", err)
	}
	if view, ok := cache.Body("ghost"); ok || view.Body != "" {
		t.Fatalf("Body(ghost) = %+v/%v, want no body", view, ok)
	}
	if got := cache.BodyCount(); got != 6 {
		t.Fatalf("BodyCount() = %d, want 6", got)
	}
	stats := cache.Stats()
	if stats.Rejected != 4 || stats.Bodies != 6 || stats.Removes != 0 {
		t.Fatalf("Stats() = %+v, want six bodies and four rejections", stats)
	}
	if got := cache.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 6", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedTouches(t *testing.T) {
	cfg := impl.Config{MaxBodies: 8, MaxPairs: 2, MaxContacts: 8, MaxScan: 32}
	cache := impl.NewPhysicsManifoldCache(cfg)
	addBody(t, cache, "crate")
	addBody(t, cache, "floor")
	addBody(t, cache, "barrel")
	addBody(t, cache, "post")
	if _, err := cache.Touch("", "floor", 4); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Touch with an empty first body = %v, want ErrArgument", err)
	}
	if _, err := cache.Touch("crate", "", 4); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Touch with an empty second body = %v, want ErrArgument", err)
	}
	if _, err := cache.Touch("crate", "crate", 4); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Touch with the same body twice = %v, want ErrArgument", err)
	}
	if _, err := cache.Touch("crate", "floor", 0); !errors.Is(err, impl.ErrContactLimit) {
		t.Fatalf("Touch with zero contacts = %v, want ErrContactLimit", err)
	}
	if _, err := cache.Touch("crate", "floor", -1); !errors.Is(err, impl.ErrContactLimit) {
		t.Fatalf("Touch with negative contacts = %v, want ErrContactLimit", err)
	}
	if _, err := cache.Touch("crate", "floor", 9); !errors.Is(err, impl.ErrContactLimit) {
		t.Fatalf("Touch past the contact budget = %v, want ErrContactLimit", err)
	}
	if _, err := cache.Touch("ghost", "floor", 4); !errors.Is(err, impl.ErrUnknownBody) {
		t.Fatalf("Touch with an unknown first body = %v, want ErrUnknownBody", err)
	}
	if _, err := cache.Touch("crate", "ghost", 4); !errors.Is(err, impl.ErrUnknownBody) {
		t.Fatalf("Touch with an unknown second body = %v, want ErrUnknownBody", err)
	}
	touchPair(t, cache, "crate", "floor", 4)
	touchPair(t, cache, "crate", "barrel", 4)
	if _, err := cache.Touch("crate", "post", 4); !errors.Is(err, impl.ErrPairLimit) {
		t.Fatalf("Touch past the pair cap = %v, want ErrPairLimit", err)
	}
	stats := cache.Stats()
	if stats.Rejected != 9 || stats.Touches != 2 || stats.Created != 2 || stats.Pairs != 2 {
		t.Fatalf("Stats() = %+v, want two pairs and nine rejections", stats)
	}
	if got := cache.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSolves(t *testing.T) {
	cache := newManifoldCache(t)
	addBody(t, cache, "crate")
	addBody(t, cache, "floor")
	touchPair(t, cache, "crate", "floor", 4)
	if _, err := cache.CommitSolve(1); !errors.Is(err, impl.ErrNoSolve) {
		t.Fatalf("CommitSolve without a pass = %v, want ErrNoSolve", err)
	}
	if _, err := cache.AbortSolve(1); !errors.Is(err, impl.ErrNoSolve) {
		t.Fatalf("AbortSolve without a pass = %v, want ErrNoSolve", err)
	}
	view := beginSolve(t, cache)
	if view.Step != 1 {
		t.Fatalf("BeginSolve() = %+v, want step 1", view)
	}
	if _, err := cache.BeginSolve(); !errors.Is(err, impl.ErrSolveOpen) {
		t.Fatalf("second BeginSolve = %v, want ErrSolveOpen", err)
	}
	if _, err := cache.CommitSolve(2); !errors.Is(err, impl.ErrStaleSolve) {
		t.Fatalf("CommitSolve with a wrong token = %v, want ErrStaleSolve", err)
	}
	if _, err := cache.AbortSolve(2); !errors.Is(err, impl.ErrStaleSolve) {
		t.Fatalf("AbortSolve with a wrong token = %v, want ErrStaleSolve", err)
	}
	report := abortSolve(t, cache, 1)
	report.Scanned = 0
	if report != (impl.SolveReport{
		Step: 1, Pairs: 1, Contacts: 4, Aborted: true, Revision: 5,
	}) {
		t.Fatalf("AbortSolve(1) = %+v, want an aborted pass at revision 5", report)
	}
	if got, ok := cache.Solve(); ok || got.Open {
		t.Fatalf("Solve() after abort = %+v/%v, want no open pass", got, ok)
	}
	if view, ok := cache.Pair("crate", "floor"); !ok || view.Warm || view.Contacts != 4 {
		t.Fatalf("Pair(crate, floor) after abort = %+v/%v, want the untouched pair", view, ok)
	}
	if _, err := cache.CommitSolve(1); !errors.Is(err, impl.ErrNoSolve) {
		t.Fatalf("CommitSolve after abort = %v, want ErrNoSolve", err)
	}
	stats := cache.Stats()
	if stats.Begins != 1 || stats.Aborts != 1 || stats.Rejected != 6 || stats.Published != 0 {
		t.Fatalf("Stats() = %+v, want one aborted pass and six rejections", stats)
	}
	if got := cache.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBodyAndPairQuotas(t *testing.T) {
	cfg := impl.Config{MaxBodies: 3, MaxPairs: 2, MaxContacts: 8, MaxScan: 32}
	cache := impl.NewPhysicsManifoldCache(cfg)
	addBody(t, cache, "b0")
	addBody(t, cache, "b1")
	addBody(t, cache, "b2")
	if _, err := cache.AddBody("b3"); !errors.Is(err, impl.ErrBodyLimit) {
		t.Fatalf("AddBody past the body cap = %v, want ErrBodyLimit", err)
	}
	first := touchPair(t, cache, "b0", "b1", 2)
	second := touchPair(t, cache, "b1", "b2", 3)
	if first.Pairs != 1 || second.Pairs != 2 {
		t.Fatalf("pair receipts = %d and %d, want one then two pairs", first.Pairs, second.Pairs)
	}
	if _, err := cache.Touch("b0", "b2", 1); !errors.Is(err, impl.ErrPairLimit) {
		t.Fatalf("Touch past the pair cap = %v, want ErrPairLimit", err)
	}
	forgetPair(t, cache, "b1", "b2")
	third := touchPair(t, cache, "b0", "b2", 1)
	if third.Pairs != 2 || third.Revision != 7 {
		t.Fatalf("Touch(b0, b2, 1) = %+v, want the freed pair slot reused at revision 7", third)
	}
	stats := cache.Stats()
	if stats.Bodies != 3 || stats.Touches != 3 || stats.Created != 3 || stats.Forgets != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want three touches over two rejections", stats)
	}
	if got := cache.Summary(); got != (impl.Summary{Bodies: 3, Pairs: 2, Contacts: 3, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want two pairs", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestContactAndScanBudgets(t *testing.T) {
	cfg := impl.Config{MaxBodies: 6, MaxPairs: 6, MaxContacts: 4, MaxScan: 8}
	cache := impl.NewPhysicsManifoldCache(cfg)
	addBody(t, cache, "a")
	addBody(t, cache, "b")
	addBody(t, cache, "c")
	touchPair(t, cache, "a", "b", 4)
	if _, err := cache.Touch("a", "c", 5); !errors.Is(err, impl.ErrContactLimit) {
		t.Fatalf("Touch past the contact budget = %v, want ErrContactLimit", err)
	}
	touchPair(t, cache, "a", "c", 1)
	view := beginSolve(t, cache)
	if view.Pairs != 2 || view.Contacts != 5 {
		t.Fatalf("BeginSolve() = %+v, want two pairs over five contacts", view)
	}
	report := commitSolve(t, cache, 1)
	if report.Published != 2 || report.Contacts != 5 || report.Revision != 7 {
		t.Fatalf("CommitSolve(1) = %+v, want both pairs published at revision 7", report)
	}
	if report.Scanned < 1 || report.Scanned > cfg.MaxScan {
		t.Fatalf("CommitSolve inspected %d pairs, want between 1 and %d", report.Scanned, cfg.MaxScan)
	}
	if got := cache.Summary(); got != (impl.Summary{Bodies: 3, Pairs: 2, Contacts: 5, Warm: 2, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want two warm pairs", got)
	}
	stats := cache.Stats()
	if stats.Rejected != 1 || stats.Published != 2 || stats.Warm != 2 || stats.Scanned < 1 {
		t.Fatalf("Stats() = %+v, want one rejection and two published pairs", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newManifoldCache(t)
	addBody(t, source, "crate")
	addBody(t, source, "floor")
	addBody(t, source, "barrel")
	touchPair(t, source, "crate", "floor", 4)
	touchPair(t, source, "floor", "barrel", 2)
	view := beginSolve(t, source)
	commitSolve(t, source, view.Step)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPhysicsManifoldCache(impl.Config{MaxBodies: 8, MaxPairs: 8, MaxContacts: 8, MaxScan: 50})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testManifoldConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testManifoldConfig())
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	if got := fresh.BodyCount(); got != 3 {
		t.Fatalf("BodyCount() after restore = %d, want 3", got)
	}
	if got := fresh.PairCount(); got != 2 {
		t.Fatalf("PairCount() after restore = %d, want 2", got)
	}
	if got := fresh.Summary(); got != (impl.Summary{Bodies: 3, Pairs: 2, Contacts: 6, Warm: 2, Revision: 7}) {
		t.Fatalf("Summary() after restore = %+v, want two warm pairs", got)
	}
	if got, ok := fresh.Pair("crate", "floor"); !ok || got != (impl.PairView{
		A: "crate", B: "floor", Contacts: 4, Touches: 1, Warm: true, Revision: 7,
	}) {
		t.Fatalf("Pair(crate, floor) after restore = %+v/%v, want the warm manifold", got, ok)
	}
	if got, ok := fresh.Pair("barrel", "floor"); !ok || got != (impl.PairView{
		A: "barrel", B: "floor", Contacts: 2, Touches: 1, Warm: true, Revision: 7,
	}) {
		t.Fatalf("Pair(barrel, floor) after restore = %+v/%v, want the warm manifold", got, ok)
	}
	wantBodies(t, "Pairs(floor) after restore", fresh.Pairs("floor"), []string{"barrel|floor", "crate|floor"})
	if got, ok := fresh.Solve(); ok || got.Open {
		t.Fatalf("Solve() after restore = %+v/%v, want no open pass", got, ok)
	}
	receipt := touchPair(t, fresh, "crate", "barrel", 3)
	if receipt.Pairs != 3 || receipt.Revision != 8 {
		t.Fatalf("Touch(crate, barrel, 3) after restore = %+v, want a third pair at revision 8", receipt)
	}
	if got := fresh.PairCount(); got != 3 {
		t.Fatalf("PairCount() = %d, want 3", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-manifold-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.PairCount(); got != 3 {
			t.Fatalf("PairCount() after rejected payload %d = %d, want it unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 8", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelTouchesOnDistinctPairs(t *testing.T) {
	cfg := impl.Config{MaxBodies: 8, MaxPairs: 8, MaxContacts: 8, MaxScan: 32}
	cache := impl.NewPhysicsManifoldCache(cfg)
	bodies := []string{"b0", "b1", "b2", "b3", "b4", "b5", "b6", "b7"}
	for _, body := range bodies {
		addBody(t, cache, body)
	}
	jobs := [][2]string{
		{"b0", "b1"},
		{"b2", "b3"},
		{"b4", "b5"},
		{"b6", "b7"},
		{"b1", "b2"},
		{"b3", "b4"},
		{"b5", "b6"},
		{"b0", "b7"},
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(jobs))
	for _, job := range jobs {
		wg.Add(1)
		go func(a, b string) {
			defer wg.Done()
			if _, err := cache.Touch(a, b, 4); err != nil {
				failures <- err
			}
		}(job[0], job[1])
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Touch: %v", err)
	}
	if got := cache.PairCount(); got != 8 {
		t.Fatalf("PairCount() = %d, want 8", got)
	}
	if got := cache.Summary(); got != (impl.Summary{Bodies: 8, Pairs: 8, Contacts: 32, Revision: 16}) {
		t.Fatalf("Summary() = %+v, want eight pairs over thirty-two contacts", got)
	}
	for _, body := range bodies {
		if view, ok := cache.Body(body); !ok || view.Pairs != 2 || view.Touches != 2 {
			t.Fatalf("Body(%s) = %+v/%v, want two pairs", body, view, ok)
		}
	}
	stats := cache.Stats()
	if stats.Touches != 8 || stats.Created != 8 || stats.Rejected != 0 || stats.Pairs != 8 {
		t.Fatalf("Stats() = %+v, want eight parallel touches", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

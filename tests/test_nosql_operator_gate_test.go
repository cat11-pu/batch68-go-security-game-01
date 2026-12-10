package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-nosql-operator-gate"
)

func testGateConfig() impl.Config {
	return impl.Config{
		MaxCollections: 4,
		MaxOperators:   6,
		MaxHistory:     3,
		MaxDepth:       3,
		MaxProjection:  3,
		MaxConditions:  3,
		MaxPaths:       4,
		MaxScan:        2,
	}
}

func newGate(t *testing.T) *impl.QueryOperatorGate {
	t.Helper()
	return impl.NewQueryOperatorGate(testGateConfig())
}

func spec(version uint64, allowed []string, depth int, projection []string) impl.PolicySpec {
	return impl.PolicySpec{Version: version, Allowed: allowed, MaxDepth: depth, Projection: projection}
}

func declare(t *testing.T, gate *impl.QueryOperatorGate, collection string, policy impl.PolicySpec) impl.PolicyView {
	t.Helper()
	view, err := gate.DeclarePolicy(collection, policy)
	if err != nil {
		t.Fatalf("DeclarePolicy(%s): %v", collection, err)
	}
	return view
}

func update(t *testing.T, gate *impl.QueryOperatorGate, collection string, policy impl.PolicySpec) impl.PolicyView {
	t.Helper()
	view, err := gate.UpdatePolicy(collection, policy)
	if err != nil {
		t.Fatalf("UpdatePolicy(%s): %v", collection, err)
	}
	return view
}

func query(field, operator string) impl.QuerySpec {
	return impl.QuerySpec{Conditions: []impl.Condition{{Field: field, Operator: operator, Value: "v"}}}
}

func wantOperators(t *testing.T, what string, got, want []string) {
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

func TestNewGateReportsEmptyState(t *testing.T) {
	gate := impl.NewQueryOperatorGate(testGateConfig())
	if got := gate.Config(); got != testGateConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testGateConfig())
	}
	if got := gate.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := gate.Policies(); len(got) != 0 {
		t.Fatalf("Policies() = %v, want none", got)
	}
	if view, ok := gate.Policy("users"); ok || view.Collection != "" {
		t.Fatalf("Policy(users) = %+v/%v, want an unknown collection", view, ok)
	}
	if got := gate.PolicyVersion("users"); got != 0 {
		t.Fatalf("PolicyVersion(users) = %d, want 0", got)
	}
	if got := gate.Operators("users"); len(got) != 0 {
		t.Fatalf("Operators(users) = %v, want none", got)
	}
	if got := gate.PolicyHistory("users"); len(got) != 0 {
		t.Fatalf("PolicyHistory(users) = %v, want none", got)
	}
	if gate.OperatorAllowed("users", "eq") {
		t.Fatalf("OperatorAllowed(users, eq) = true, want false")
	}
	if got := gate.PathCount(); got != 0 {
		t.Fatalf("PathCount() = %d, want 0", got)
	}
	if got := gate.OperatorCount(); got != 0 {
		t.Fatalf("OperatorCount() = %d, want 0", got)
	}
	if got := gate.MemoryUsed(); got != 0 {
		t.Fatalf("MemoryUsed() = %d, want 0", got)
	}
	if got := gate.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := gate.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := gate.LastDecision(); got != (impl.Decision{}) {
		t.Fatalf("LastDecision() = %+v, want zero", got)
	}
	if got := gate.LastRollback(); got != (impl.PolicyView{}) {
		t.Fatalf("LastRollback() = %+v, want zero", got)
	}
	if got := gate.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate() on an empty gate: %v", err)
	}
}

func TestConfigureAcceptsShrink(t *testing.T) {
	gate := newGate(t)
	declare(t, gate, "users", spec(1, []string{"eq", "in"}, 2, []string{"age"}))
	declare(t, gate, "logs", spec(1, []string{"ne"}, 1, []string{"ip"}))
	if _, err := gate.ValidateQuery("users", query("age", "eq")); err != nil {
		t.Fatalf("ValidateQuery: %v", err)
	}
	shrink := impl.Config{
		MaxCollections: 1,
		MaxOperators:   2,
		MaxHistory:     2,
		MaxDepth:       2,
		MaxProjection:  1,
		MaxConditions:  2,
		MaxPaths:       2,
		MaxScan:        1,
	}
	if err := gate.Configure(shrink); err != nil {
		t.Fatalf("Configure(%+v) above the live state: %v", shrink, err)
	}
	if got := gate.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := gate.Policies(); len(got) != 2 {
		t.Fatalf("Policies() after the shrink = %v, want the two collections kept", got)
	}
	if view, ok := gate.Policy("users"); !ok || view.Version != 1 || view.Operators != 2 {
		t.Fatalf("Policy(users) after the shrink = %+v/%v, want the active policy kept", view, ok)
	}
	decision, err := gate.ValidateQuery("users", query("age", "eq"))
	if err != nil || !decision.Allowed {
		t.Fatalf("ValidateQuery after the shrink = %+v/%v, want the query allowed", decision, err)
	}
	if _, err := gate.DeclarePolicy("audit", spec(1, []string{"exists"}, 1, nil)); !errors.Is(err, impl.ErrCollectionLimit) {
		t.Fatalf("DeclarePolicy above the shrunk collection bound = %v, want ErrCollectionLimit", err)
	}
	if _, err := gate.UpdatePolicy("users", spec(2, []string{"eq", "in", "gt"}, 2, []string{"age"})); !errors.Is(err, impl.ErrOperatorLimit) {
		t.Fatalf("UpdatePolicy above the shrunk operator bound = %v, want ErrOperatorLimit", err)
	}
	if got := gate.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	stats := gate.Stats()
	if stats.Declared != 2 || stats.Validations != 2 || stats.Rejected != 2 || stats.Collections != 2 {
		t.Fatalf("Stats() = %+v, want two declarations, two validations and two rejections", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	gate := newGate(t)
	if err := gate.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	for index := 0; index < 8; index++ {
		cfg := testGateConfig()
		switch index {
		case 0:
			cfg.MaxCollections = -1
		case 1:
			cfg.MaxOperators = 0
		case 2:
			cfg.MaxHistory = -1
		case 3:
			cfg.MaxDepth = 0
		case 4:
			cfg.MaxProjection = -1
		case 5:
			cfg.MaxConditions = 0
		case 6:
			cfg.MaxPaths = -1
		case 7:
			cfg.MaxScan = 0
		}
		if err := gate.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(broken %d) = %v, want ErrConfig", index, err)
		}
	}
	if got := gate.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if got := gate.Config(); got != testGateConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeclarePolicyAndOperators(t *testing.T) {
	gate := newGate(t)
	view := declare(t, gate, "users", spec(1, []string{"in", "eq"}, 2, []string{"name"}))
	if view != (impl.PolicyView{
		Collection: "users", Version: 1, Operators: 2, Depth: 2, Projection: 1, History: 1, Memory: 4, Revision: 1,
	}) {
		t.Fatalf("DeclarePolicy(users) = %+v, want the first policy", view)
	}
	wantOperators(t, "Operators(users)", gate.Operators("users"), []string{"eq", "in"})
	if got := gate.PolicyHistory("users"); !slices.Equal(got, []uint64{1}) {
		t.Fatalf("PolicyHistory(users) = %v, want the first version", got)
	}
	if !gate.OperatorAllowed("users", "eq") || gate.OperatorAllowed("users", "gt") {
		t.Fatalf("OperatorAllowed(users) = eq:%v gt:%v, want only eq allowed", gate.OperatorAllowed("users", "eq"), gate.OperatorAllowed("users", "gt"))
	}
	if got := gate.PathCount(); got != 2 {
		t.Fatalf("PathCount() = %d, want the root and one projection entry", got)
	}
	if got := gate.OperatorCount(); got != 2 {
		t.Fatalf("OperatorCount() = %d, want 2", got)
	}
	if got := gate.MemoryUsed(); got != 4 {
		t.Fatalf("MemoryUsed() = %d, want 4", got)
	}
	if got := gate.Summary(); got != (impl.Summary{Collections: 1, Policies: 1, Operators: 2, Paths: 2, Memory: 4, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one policy over two operators", got)
	}
	stats := gate.Stats()
	if stats.Declared != 1 || stats.Collections != 1 || stats.Operators != 2 || stats.Memory != 4 {
		t.Fatalf("Stats() = %+v, want one declaration", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpdateAndRollbackPolicy(t *testing.T) {
	gate := newGate(t)
	declare(t, gate, "users", spec(1, []string{"eq", "in"}, 2, []string{"age"}))
	second := update(t, gate, "users", spec(2, []string{"eq", "in", "gt"}, 2, []string{"age", "city"}))
	if second != (impl.PolicyView{
		Collection: "users", Version: 2, Operators: 3, Depth: 2, Projection: 2, History: 2, Memory: 6, Revision: 2,
	}) {
		t.Fatalf("UpdatePolicy(users) = %+v, want the second policy", second)
	}
	wantOperators(t, "Operators(users)", gate.Operators("users"), []string{"eq", "gt", "in"})
	rolled, err := gate.RollbackPolicyVersion("users", 1)
	if err != nil {
		t.Fatalf("RollbackPolicyVersion(users, 1): %v", err)
	}
	if rolled != (impl.PolicyView{
		Collection: "users", Version: 1, Operators: 2, Depth: 2, Projection: 1, History: 2, Memory: 4, Revision: 3,
	}) {
		t.Fatalf("RollbackPolicyVersion = %+v, want the first policy active again", rolled)
	}
	if got := gate.PolicyVersion("users"); got != 1 {
		t.Fatalf("PolicyVersion(users) = %d, want 1", got)
	}
	if got := gate.PolicyHistory("users"); !slices.Equal(got, []uint64{1, 2}) {
		t.Fatalf("PolicyHistory(users) = %v, want both retained versions", got)
	}
	allowed, err := gate.ValidateQuery("users", query("age", "eq"))
	if err != nil || !allowed.Allowed {
		t.Fatalf("ValidateQuery(eq) = %+v/%v, want the retained operator allowed", allowed, err)
	}
	if got := gate.MemoryUsed(); got != 10 {
		t.Fatalf("MemoryUsed() = %d, want both retained versions", got)
	}
	if got := gate.LastRollback(); got != rolled {
		t.Fatalf("LastRollback() = %+v, want %+v", got, rolled)
	}
	if got := gate.Stats().Rollbacks; got != 1 {
		t.Fatalf("Stats().Rollbacks = %d, want 1", got)
	}
	if got := gate.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDepthAndProjection(t *testing.T) {
	gate := newGate(t)
	declare(t, gate, "users", spec(1, []string{"eq"}, 2, []string{"name", "city"}))
	shallow, err := gate.CheckPath("users", "profile.age")
	if err != nil {
		t.Fatalf("CheckPath(profile.age): %v", err)
	}
	if shallow != (impl.PathView{Collection: "users", Path: "profile.age", Depth: 2, Allowed: true, Revision: 1}) {
		t.Fatalf("CheckPath(profile.age) = %+v, want the two-segment path allowed", shallow)
	}
	deep, err := gate.CheckPath("users", "profile.address.city")
	if err != nil {
		t.Fatalf("CheckPath(profile.address.city): %v", err)
	}
	if deep != (impl.PathView{Collection: "users", Path: "profile.address.city", Depth: 3, Allowed: false, Revision: 1}) {
		t.Fatalf("CheckPath(profile.address.city) = %+v, want the three-segment path denied", deep)
	}
	denied, err := gate.ValidateQuery("users", query("profile.address.city", "eq"))
	if err != nil {
		t.Fatalf("ValidateQuery(deep path): %v", err)
	}
	if denied.Allowed || denied.Field != "profile.address.city" || denied.Depth != 3 {
		t.Fatalf("ValidateQuery(deep path) = %+v, want the deep field denied", denied)
	}
	allowed, err := gate.ValidateQuery("users", impl.QuerySpec{
		Conditions: []impl.Condition{{Field: "profile.age", Operator: "eq", Value: "18"}},
		Projection: []string{"name"},
	})
	if err != nil {
		t.Fatalf("ValidateQuery(projected): %v", err)
	}
	if !allowed.Allowed || allowed.Projected != 1 || allowed.Scanned != 2 {
		t.Fatalf("ValidateQuery(projected) = %+v, want one projected field", allowed)
	}
	inside, err := gate.CheckProjection("users", []string{"name"})
	if err != nil || !inside.Allowed {
		t.Fatalf("CheckProjection(name) = %+v/%v, want it allowed", inside, err)
	}
	outside, err := gate.CheckProjection("users", []string{"name", "email"})
	if err != nil || outside.Allowed || outside.Fields != 2 {
		t.Fatalf("CheckProjection(name, email) = %+v/%v, want the unknown field denied", outside, err)
	}
	if _, err := gate.CheckProjection("users", []string{"a", "b", "c", "d"}); !errors.Is(err, impl.ErrProjectionLimit) {
		t.Fatalf("CheckProjection past the bound = %v, want ErrProjectionLimit", err)
	}
	if got := gate.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want read-only judgements to leave it at 1", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepCompactsPathIndex(t *testing.T) {
	gate := newGate(t)
	declare(t, gate, "users", spec(1, []string{"eq"}, 2, []string{"age", "name"}))
	declare(t, gate, "logs", spec(1, []string{"in"}, 1, []string{"ip"}))
	if got := gate.PathCount(); got != 4 {
		t.Fatalf("PathCount() = %d, want the compiled index at its bound", got)
	}
	report, err := gate.Sweep()
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}
	if report != (impl.SweepReport{Swept: 2, Remaining: 2, Scanned: 2, Revision: 3}) {
		t.Fatalf("Sweep() = %+v, want the index compacted to two entries", report)
	}
	if got := gate.PathCount(); got != 2 {
		t.Fatalf("PathCount() after the sweep = %d, want 2", got)
	}
	if got := gate.LastSweep(); got != report {
		t.Fatalf("LastSweep() = %+v, want %+v", got, report)
	}
	if got := gate.Stats().Sweeps; got != 1 {
		t.Fatalf("Stats().Sweeps = %d, want 1", got)
	}
	if got := gate.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPolicies(t *testing.T) {
	gate := newGate(t)
	if _, err := gate.DeclarePolicy("", spec(1, []string{"eq"}, 1, nil)); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclarePolicy with an empty collection = %v, want ErrArgument", err)
	}
	if _, err := gate.DeclarePolicy("users", spec(1, nil, 1, nil)); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclarePolicy without operators = %v, want ErrArgument", err)
	}
	if _, err := gate.DeclarePolicy("users", spec(1, []string{"eq", ""}, 1, nil)); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclarePolicy with an empty operator = %v, want ErrArgument", err)
	}
	if _, err := gate.DeclarePolicy("users", spec(1, []string{"eq", "eq"}, 1, nil)); !errors.Is(err, impl.ErrDuplicateOperator) {
		t.Fatalf("DeclarePolicy with a repeated operator = %v, want ErrDuplicateOperator", err)
	}
	if _, err := gate.DeclarePolicy("users", spec(1, []string{"eq"}, 0, nil)); !errors.Is(err, impl.ErrPolicyDepth) {
		t.Fatalf("DeclarePolicy with a zero depth = %v, want ErrPolicyDepth", err)
	}
	if _, err := gate.DeclarePolicy("users", spec(1, []string{"eq"}, 4, nil)); !errors.Is(err, impl.ErrPolicyDepth) {
		t.Fatalf("DeclarePolicy above the depth bound = %v, want ErrPolicyDepth", err)
	}
	if _, err := gate.DeclarePolicy("users", spec(1, []string{"eq"}, 1, []string{"a", "b", "c", "d"})); !errors.Is(err, impl.ErrProjectionLimit) {
		t.Fatalf("DeclarePolicy past the projection bound = %v, want ErrProjectionLimit", err)
	}
	if _, err := gate.DeclarePolicy("users", spec(1, []string{"eq"}, 1, []string{"name", "name"})); !errors.Is(err, impl.ErrDuplicateField) {
		t.Fatalf("DeclarePolicy with a repeated field = %v, want ErrDuplicateField", err)
	}
	declare(t, gate, "users", spec(1, []string{"eq"}, 1, nil))
	if _, err := gate.DeclarePolicy("users", spec(1, []string{"eq"}, 1, nil)); !errors.Is(err, impl.ErrDuplicateCollection) {
		t.Fatalf("repeated DeclarePolicy = %v, want ErrDuplicateCollection", err)
	}
	if _, err := gate.UpdatePolicy("users", spec(1, []string{"eq"}, 1, nil)); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("UpdatePolicy with the current version = %v, want ErrVersionOrder", err)
	}
	declare(t, gate, "c2", spec(1, []string{"in"}, 1, nil))
	declare(t, gate, "c3", spec(1, []string{"ne"}, 1, nil))
	declare(t, gate, "c4", spec(1, []string{"exists"}, 1, nil))
	if _, err := gate.DeclarePolicy("c5", spec(1, []string{"gt"}, 1, nil)); !errors.Is(err, impl.ErrCollectionLimit) {
		t.Fatalf("DeclarePolicy past the collection table = %v, want ErrCollectionLimit", err)
	}
	if got := gate.Stats().Rejected; got != 11 {
		t.Fatalf("Stats().Rejected = %d, want 11", got)
	}
	if got := gate.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedQueries(t *testing.T) {
	gate := newGate(t)
	if _, err := gate.ValidateQuery("ghost", query("age", "eq")); !errors.Is(err, impl.ErrUnknownCollection) {
		t.Fatalf("ValidateQuery for an unknown collection = %v, want ErrUnknownCollection", err)
	}
	declare(t, gate, "users", spec(1, []string{"eq"}, 2, nil))
	if _, err := gate.ValidateQuery("users", impl.QuerySpec{}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ValidateQuery without conditions = %v, want ErrArgument", err)
	}
	if _, err := gate.ValidateQuery("users", impl.QuerySpec{Conditions: []impl.Condition{{Operator: "eq"}}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ValidateQuery with an empty field = %v, want ErrArgument", err)
	}
	if _, err := gate.ValidateQuery("users", impl.QuerySpec{Conditions: []impl.Condition{{Field: "age"}}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ValidateQuery with an empty operator = %v, want ErrArgument", err)
	}
	many := impl.QuerySpec{Conditions: []impl.Condition{
		{Field: "age", Operator: "eq", Value: "1"},
		{Field: "age", Operator: "eq", Value: "2"},
		{Field: "age", Operator: "eq", Value: "3"},
		{Field: "age", Operator: "eq", Value: "4"},
	}}
	if _, err := gate.ValidateQuery("users", many); !errors.Is(err, impl.ErrConditionLimit) {
		t.Fatalf("ValidateQuery past the condition bound = %v, want ErrConditionLimit", err)
	}
	denied, err := gate.ValidateQuery("users", query("age", "gt"))
	if err != nil {
		t.Fatalf("ValidateQuery(gt): %v", err)
	}
	if denied.Allowed || denied.Operator != "gt" {
		t.Fatalf("ValidateQuery(gt) = %+v, want the disallowed operator reported", denied)
	}
	deep, err := gate.ValidateQuery("users", query("a.b.c.d", "eq"))
	if err != nil {
		t.Fatalf("ValidateQuery(deep): %v", err)
	}
	if deep.Allowed || deep.Depth != 4 {
		t.Fatalf("ValidateQuery(deep) = %+v, want the deep field denied", deep)
	}
	allowed, err := gate.ValidateQuery("users", query("age", "eq"))
	if err != nil || !allowed.Allowed {
		t.Fatalf("ValidateQuery(eq) = %+v/%v, want it allowed", allowed, err)
	}
	stats := gate.Stats()
	if stats.Rejected != 5 || stats.Denied != 2 || stats.Allowed != 1 || stats.Validations != 3 {
		t.Fatalf("Stats() = %+v, want five rejections and three judgements", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRollbacks(t *testing.T) {
	gate := newGate(t)
	if _, err := gate.RollbackPolicyVersion("ghost", 1); !errors.Is(err, impl.ErrUnknownCollection) {
		t.Fatalf("RollbackPolicyVersion for an unknown collection = %v, want ErrUnknownCollection", err)
	}
	declare(t, gate, "users", spec(1, []string{"eq"}, 1, nil))
	if _, err := gate.RollbackPolicyVersion("users", 1); !errors.Is(err, impl.ErrSameVersion) {
		t.Fatalf("RollbackPolicyVersion to the active version = %v, want ErrSameVersion", err)
	}
	if _, err := gate.RollbackPolicyVersion("users", 9); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("RollbackPolicyVersion to a missing version = %v, want ErrUnknownVersion", err)
	}
	update(t, gate, "users", spec(2, []string{"eq"}, 1, nil))
	if _, err := gate.RollbackPolicyVersion("users", 1); err != nil {
		t.Fatalf("RollbackPolicyVersion(users, 1): %v", err)
	}
	if _, err := gate.RollbackPolicyVersion("users", 2); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("RollbackPolicyVersion to a newer version = %v, want ErrVersionOrder", err)
	}
	if got := gate.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := gate.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOperatorAndPolicyBudgets(t *testing.T) {
	cfg := testGateConfig()
	cfg.MaxOperators = 4
	cfg.MaxCollections = 2
	gate := impl.NewQueryOperatorGate(cfg)
	declare(t, gate, "users", spec(1, []string{"eq", "in"}, 1, nil))
	update(t, gate, "users", spec(2, []string{"eq", "in", "gt"}, 1, nil))
	declare(t, gate, "logs", spec(1, []string{"ne"}, 1, nil))
	if _, err := gate.DeclarePolicy("audit", spec(1, []string{"exists"}, 1, nil)); !errors.Is(err, impl.ErrOperatorLimit) {
		t.Fatalf("DeclarePolicy past the operator bound = %v, want ErrOperatorLimit", err)
	}
	if got := gate.OperatorCount(); got != 4 {
		t.Fatalf("OperatorCount() = %d, want 4", got)
	}
	if got := gate.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestHistoryAndConditionBudgets(t *testing.T) {
	cfg := testGateConfig()
	cfg.MaxHistory = 2
	gate := impl.NewQueryOperatorGate(cfg)
	declare(t, gate, "users", spec(1, []string{"eq"}, 1, nil))
	update(t, gate, "users", spec(2, []string{"eq", "in"}, 1, nil))
	update(t, gate, "users", spec(3, []string{"eq", "in", "gt"}, 1, nil))
	if got := gate.PolicyHistory("users"); !slices.Equal(got, []uint64{2, 3}) {
		t.Fatalf("PolicyHistory(users) = %v, want the two newest versions", got)
	}
	if _, err := gate.RollbackPolicyVersion("users", 1); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("RollbackPolicyVersion to a dropped version = %v, want ErrUnknownVersion", err)
	}
	if _, err := gate.RollbackPolicyVersion("users", 2); err != nil {
		t.Fatalf("RollbackPolicyVersion(users, 2): %v", err)
	}
	many := impl.QuerySpec{Conditions: []impl.Condition{
		{Field: "a", Operator: "eq", Value: "1"},
		{Field: "b", Operator: "eq", Value: "2"},
		{Field: "c", Operator: "eq", Value: "3"},
		{Field: "d", Operator: "eq", Value: "4"},
	}}
	if _, err := gate.ValidateQuery("users", many); !errors.Is(err, impl.ErrConditionLimit) {
		t.Fatalf("ValidateQuery past the condition bound = %v, want ErrConditionLimit", err)
	}
	if got := gate.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := gate.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsPolicies(t *testing.T) {
	source := newGate(t)
	declare(t, source, "users", spec(1, []string{"eq", "in"}, 2, []string{"age"}))
	update(t, source, "users", spec(2, []string{"eq", "in", "gt"}, 3, []string{"age", "city"}))
	declare(t, source, "logs", spec(1, []string{"ne"}, 1, []string{"ip"}))
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewQueryOperatorGate(impl.Config{
		MaxCollections: 16,
		MaxOperators:   32,
		MaxHistory:     8,
		MaxDepth:       8,
		MaxProjection:  8,
		MaxConditions:  8,
		MaxPaths:       32,
		MaxScan:        8,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testGateConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.Policies(); !slices.Equal(got, []string{"logs", "users"}) {
		t.Fatalf("Policies() after restore = %v, want both collections", got)
	}
	if view, ok := fresh.Policy("users"); !ok || view != (impl.PolicyView{
		Collection: "users", Version: 2, Operators: 3, Depth: 3, Projection: 2, History: 2, Memory: 6, Revision: 2,
	}) {
		t.Fatalf("Policy(users) after restore = %+v/%v, want the second policy", view, ok)
	}
	wantOperators(t, "Operators(users) after restore", fresh.Operators("users"), []string{"eq", "gt", "in"})
	if got := fresh.PolicyHistory("users"); !slices.Equal(got, []uint64{1, 2}) {
		t.Fatalf("PolicyHistory(users) after restore = %v, want both versions", got)
	}
	if allowed, err := fresh.ValidateQuery("users", query("age", "gt")); err != nil || !allowed.Allowed {
		t.Fatalf("ValidateQuery(gt) after restore = %+v/%v, want it allowed", allowed, err)
	}
	if got := fresh.MemoryUsed(); got != 13 {
		t.Fatalf("MemoryUsed() after restore = %d, want the three retained policies", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	for index, payload := range [][]byte{nil, []byte("not-an-operator-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrSnapshot", index, err)
		}
		if view, ok := fresh.Policy("users"); !ok || view.Version != 2 {
			t.Fatalf("Policy(users) after rejected payload %d = %+v/%v, want it unchanged", index, view, ok)
		}
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 4", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoredGateContinuesValidation(t *testing.T) {
	source := newGate(t)
	declare(t, source, "users", spec(1, []string{"eq"}, 2, []string{"age"}))
	update(t, source, "users", spec(2, []string{"eq", "gt"}, 2, []string{"age"}))
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newGate(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if allowed, err := fresh.ValidateQuery("users", query("age", "gt")); err != nil || !allowed.Allowed {
		t.Fatalf("ValidateQuery(gt) after restore = %+v/%v, want it allowed", allowed, err)
	}
	update(t, fresh, "users", spec(3, []string{"eq", "gt", "ne"}, 2, []string{"age"}))
	if _, err := fresh.RollbackPolicyVersion("users", 1); err != nil {
		t.Fatalf("RollbackPolicyVersion(users, 1): %v", err)
	}
	if allowed, err := fresh.ValidateQuery("users", query("age", "eq")); err != nil || !allowed.Allowed {
		t.Fatalf("ValidateQuery(eq) after the rollback = %+v/%v, want it allowed", allowed, err)
	}
	declare(t, fresh, "logs", spec(1, []string{"in"}, 1, []string{"ip"}))
	if got := fresh.Summary(); got != (impl.Summary{Collections: 2, Policies: 4, Operators: 4, Paths: 4, Memory: 15, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want four retained policies", got)
	}
	stats := fresh.Stats()
	if stats.Declared != 2 || stats.Updated != 2 || stats.Rollbacks != 1 || stats.Validations != 2 || stats.Allowed != 2 || stats.Denied != 0 {
		t.Fatalf("Stats() = %+v, want the restored counters plus the new work", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelValidationsOnDistinctCollections(t *testing.T) {
	gate := newGate(t)
	names := []string{"c0", "c1", "c2", "c3"}
	var wg sync.WaitGroup
	failures := make(chan error, len(names))
	for _, name := range names {
		wg.Add(1)
		go func(collection string) {
			defer wg.Done()
			if _, err := gate.DeclarePolicy(collection, impl.PolicySpec{
				Version:    1,
				Allowed:    []string{"eq"},
				MaxDepth:   2,
				Projection: []string{"age"},
			}); err != nil {
				failures <- err
				return
			}
			if _, err := gate.ValidateQuery(collection, impl.QuerySpec{
				Conditions: []impl.Condition{{Field: "age", Operator: "eq", Value: "18"}},
			}); err != nil {
				failures <- err
			}
		}(name)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel validation: %v", err)
	}
	for _, name := range names {
		view, ok := gate.Policy(name)
		if !ok || view.Version != 1 || view.Operators != 1 {
			t.Fatalf("Policy(%s) = %+v/%v, want one operator", name, view, ok)
		}
	}
	if got := gate.PathCount(); got != 4 {
		t.Fatalf("PathCount() = %d, want the compiled index at its bound", got)
	}
	if got := gate.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	stats := gate.Stats()
	if stats.Declared != 4 || stats.Validations != 4 || stats.Allowed != 4 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want four parallel declarations and judgements", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

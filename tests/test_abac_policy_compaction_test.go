package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-abac-policy-compaction"
)

func policyTestConfig() impl.Config {
	return impl.Config{
		MaxPolicies:            100,
		MaxConditionsPerPolicy: 8,
		MaxAttributeValues:     64,
		CompactBatch:           8,
	}
}

func policyID(i int) string {
	return fmt.Sprintf("policy-%02d", i)
}

func readSpec(subject, resource impl.Condition) impl.PolicySpec {
	return impl.PolicySpec{
		Action:   "read",
		Subject:  []impl.Condition{subject},
		Resource: []impl.Condition{resource},
	}
}

func mustPutPolicy(t *testing.T, store *impl.PolicyStore, id string, spec impl.PolicySpec, at int64) impl.PolicyStamp {
	t.Helper()
	stamp, err := store.PutPolicy(id, spec, at)
	if err != nil {
		t.Fatalf("PutPolicy(%q) failed: %v", id, err)
	}
	return stamp
}

func TestConstructorClipsZeroConfig(t *testing.T) {
	store := impl.NewPolicyStore(impl.Config{})
	want := impl.Config{
		MaxPolicies:            50000,
		MaxConditionsPerPolicy: 16,
		MaxAttributeValues:     100000,
		CompactBatch:           4096,
	}
	if got := store.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := store.Capacity(); got != 50000 {
		t.Fatalf("Capacity() = %d, want 50000", got)
	}
	if store.PolicyCount() != 0 || store.LiveCount() != 0 || store.TombstoneCount() != 0 || store.AttributeCount() != 0 || store.AttributeValueCount() != 0 || store.Sequence() != 0 {
		t.Fatalf("fresh store reports policies %d, live %d, tombstones %d, attributes %d, values %d, sequence %d; want all zero",
			store.PolicyCount(), store.LiveCount(), store.TombstoneCount(), store.AttributeCount(), store.AttributeValueCount(), store.Sequence())
	}
	if err := store.Configure(policyTestConfig()); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsOutOfRange(t *testing.T) {
	store := impl.NewPolicyStore(policyTestConfig())
	cases := []impl.Config{
		{MaxPolicies: 0, MaxConditionsPerPolicy: 4, MaxAttributeValues: 8, CompactBatch: 4},
		{MaxPolicies: 8, MaxConditionsPerPolicy: 0, MaxAttributeValues: 8, CompactBatch: 4},
		{MaxPolicies: 8, MaxConditionsPerPolicy: 4, MaxAttributeValues: 0, CompactBatch: 4},
		{MaxPolicies: 8, MaxConditionsPerPolicy: 4, MaxAttributeValues: 8, CompactBatch: 0},
	}
	for _, cfg := range cases {
		if err := store.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(%+v) = %v, want %v", cfg, err, impl.ErrBadConfig)
		}
	}
}

func TestConfigureRejectsPolicyCeilingBelowUsage(t *testing.T) {
	cfg := policyTestConfig()
	cfg.MaxPolicies = 8
	store := impl.NewPolicyStore(cfg)
	for i := 1; i <= 4; i++ {
		spec := impl.PolicySpec{
			Action:  "read",
			Subject: []impl.Condition{{Key: fmt.Sprintf("k%d", i), Value: fmt.Sprintf("v%d", i)}},
		}
		mustPutPolicy(t, store, policyID(i), spec, 0)
	}
	cfg.MaxPolicies = 3
	if err := store.Configure(cfg); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below policies) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestPutPolicyIndexesConditions(t *testing.T) {
	store := impl.NewPolicyStore(policyTestConfig())
	spec := readSpec(impl.Condition{Key: "dept", Value: "eng"}, impl.Condition{Key: "kind", Value: "doc"})
	stamp := mustPutPolicy(t, store, "policy-a", spec, 10)

	if stamp.Policy != "policy-a" || stamp.Version != 1 || stamp.Conditions != 2 || stamp.Indexed != 2 || stamp.Tombstoned {
		t.Fatalf("PutPolicy() = %+v, want policy-a at version 1 with two indexed conditions", stamp)
	}
	view, err := store.Policy("policy-a")
	if err != nil {
		t.Fatalf("Policy() failed: %v", err)
	}
	if view.Version != 1 || view.Spec.Action != "read" || len(view.Spec.Subject) != 1 || view.Spec.Subject[0].Value != "eng" {
		t.Fatalf("Policy() = %+v, want the read rule on dept=eng", view)
	}
	values, err := store.AttributeValues("dept", 8)
	if err != nil || len(values) != 1 || values[0] != "eng" {
		t.Fatalf("AttributeValues(dept) = %v/%v, want [eng]", values, err)
	}
	matched, err := store.PoliciesFor("kind", "doc", 8)
	if err != nil || len(matched) != 1 || matched[0].Policy != "policy-a" {
		t.Fatalf("PoliciesFor(kind=doc) = %+v/%v, want policy-a", matched, err)
	}
	attributes, err := store.Attributes(8)
	if err != nil || len(attributes) != 2 {
		t.Fatalf("Attributes() = %+v/%v, want two keys", attributes, err)
	}
	stats := store.Stats()
	if stats.Put != 1 || stats.Policies != 1 || stats.Live != 1 || stats.Attributes != 2 || stats.AttributeValues != 2 {
		t.Fatalf("stats = %+v, want one policy indexing two values", stats)
	}
}

func TestPutPolicyUpdateReplacesIndex(t *testing.T) {
	store := impl.NewPolicyStore(policyTestConfig())
	first := readSpec(impl.Condition{Key: "dept", Value: "eng"}, impl.Condition{Key: "kind", Value: "doc"})
	mustPutPolicy(t, store, "policy-a", first, 10)
	updated := readSpec(impl.Condition{Key: "dept", Value: "ops"}, impl.Condition{Key: "kind", Value: "doc"})
	stamp := mustPutPolicy(t, store, "policy-a", updated, 20)

	if stamp.Version != 2 || stamp.Conditions != 2 || stamp.Indexed != 2 {
		t.Fatalf("PutPolicy(update) = %+v, want version 2 with two indexed conditions", stamp)
	}
	values, err := store.AttributeValues("dept", 8)
	if err != nil || len(values) != 1 || values[0] != "ops" {
		t.Fatalf("AttributeValues(dept) = %v/%v, want only [ops]", values, err)
	}
	oldMatches, err := store.PoliciesFor("dept", "eng", 8)
	if err != nil || len(oldMatches) != 0 {
		t.Fatalf("PoliciesFor(dept=eng) = %+v/%v, want no stale match", oldMatches, err)
	}
	newMatches, err := store.PoliciesFor("dept", "ops", 8)
	if err != nil || len(newMatches) != 1 || newMatches[0].Version != 2 {
		t.Fatalf("PoliciesFor(dept=ops) = %+v/%v, want the updated policy", newMatches, err)
	}
	stats := store.Stats()
	if stats.Put != 2 || stats.Policies != 1 || stats.Live != 1 || stats.AttributeValues != 2 {
		t.Fatalf("stats = %+v, want two writes over one policy", stats)
	}
}

func TestEvaluateMatchesAllConditions(t *testing.T) {
	store := impl.NewPolicyStore(policyTestConfig())
	spec := readSpec(impl.Condition{Key: "dept", Value: "eng"}, impl.Condition{Key: "kind", Value: "doc"})
	mustPutPolicy(t, store, "policy-a", spec, 10)

	allowed, err := store.Evaluate(map[string]string{"dept": "eng"}, map[string]string{"kind": "doc"}, "read", 20)
	if err != nil {
		t.Fatalf("Evaluate(match) failed: %v", err)
	}
	if !allowed.Allowed || allowed.Policy != "policy-a" || allowed.Version != 1 || allowed.Candidates != 1 || allowed.Evaluated != 1 {
		t.Fatalf("Evaluate(match) = %+v, want an allowed policy-a from one candidate", allowed)
	}
	wrongValue, err := store.Evaluate(map[string]string{"dept": "ops"}, map[string]string{"kind": "doc"}, "read", 30)
	if err != nil {
		t.Fatalf("Evaluate(wrong value) failed: %v", err)
	}
	if wrongValue.Allowed || wrongValue.Policy != "" || wrongValue.Candidates != 0 {
		t.Fatalf("Evaluate(wrong value) = %+v, want a denied decision with no candidate", wrongValue)
	}
	wrongAction, err := store.Evaluate(map[string]string{"dept": "eng"}, map[string]string{"kind": "doc"}, "write", 40)
	if err != nil {
		t.Fatalf("Evaluate(wrong action) failed: %v", err)
	}
	if wrongAction.Allowed || wrongAction.Policy != "" || wrongAction.Candidates != 1 {
		t.Fatalf("Evaluate(wrong action) = %+v, want a denied decision with one index candidate", wrongAction)
	}
	stats := store.Stats()
	if stats.Evaluated != 3 || stats.Allowed != 1 || stats.Denied != 2 || stats.Sequence != 3 {
		t.Fatalf("stats = %+v, want three evaluations with one allow", stats)
	}
}

func TestEvaluateBatchPreservesActionOrder(t *testing.T) {
	store := impl.NewPolicyStore(policyTestConfig())
	subject := impl.Condition{Key: "dept", Value: "eng"}
	resource := impl.Condition{Key: "kind", Value: "doc"}
	read := impl.PolicySpec{Action: "read", Subject: []impl.Condition{subject}, Resource: []impl.Condition{resource}}
	write := impl.PolicySpec{Action: "write", Subject: []impl.Condition{subject}, Resource: []impl.Condition{resource}}
	mustPutPolicy(t, store, "policy-a", read, 10)
	mustPutPolicy(t, store, "policy-b", write, 11)

	decisions, err := store.EvaluateBatch(
		map[string]string{"dept": "eng"},
		map[string]string{"kind": "doc"},
		[]string{"read", "write", "delete"},
		20,
	)
	if err != nil {
		t.Fatalf("EvaluateBatch() failed: %v", err)
	}
	if len(decisions) != 3 {
		t.Fatalf("len(decisions) = %d, want 3", len(decisions))
	}
	if !decisions[0].Allowed || decisions[0].Policy != "policy-a" {
		t.Fatalf("decisions[0] = %+v, want an allow from policy-a", decisions[0])
	}
	if !decisions[1].Allowed || decisions[1].Policy != "policy-b" {
		t.Fatalf("decisions[1] = %+v, want an allow from policy-b", decisions[1])
	}
	if decisions[2].Allowed || decisions[2].Policy != "" {
		t.Fatalf("decisions[2] = %+v, want a deny for delete", decisions[2])
	}
	stats := store.Stats()
	if stats.Put != 2 || stats.Evaluated != 3 || stats.Allowed != 2 || stats.Denied != 1 {
		t.Fatalf("stats = %+v, want two policies and three evaluations", stats)
	}
}

func TestRemovePolicyTombstonesAndDropsIndex(t *testing.T) {
	store := impl.NewPolicyStore(policyTestConfig())
	spec := readSpec(impl.Condition{Key: "dept", Value: "eng"}, impl.Condition{Key: "kind", Value: "doc"})
	mustPutPolicy(t, store, "policy-a", spec, 10)

	removed, err := store.RemovePolicy("policy-a", 20)
	if err != nil {
		t.Fatalf("RemovePolicy() failed: %v", err)
	}
	if !removed.Tombstoned || removed.Indexed != 0 || removed.Version != 1 {
		t.Fatalf("RemovePolicy() = %+v, want a tombstoned policy with no index references", removed)
	}
	if got := store.LiveCount(); got != 0 {
		t.Fatalf("LiveCount() = %d, want 0", got)
	}
	if got := store.TombstoneCount(); got != 1 {
		t.Fatalf("TombstoneCount() = %d, want 1", got)
	}
	view, err := store.Policy("policy-a")
	if err != nil || !view.Tombstoned || view.Spec.Action != "read" {
		t.Fatalf("Policy() = %+v/%v, want the retained tombstoned rule", view, err)
	}
	if _, err := store.AttributeValues("dept", 8); !errors.Is(err, impl.ErrAttributeUnknown) {
		t.Fatalf("AttributeValues(dept) = %v, want %v", err, impl.ErrAttributeUnknown)
	}
	decision, err := store.Evaluate(map[string]string{"dept": "eng"}, map[string]string{"kind": "doc"}, "read", 30)
	if err != nil || decision.Allowed || decision.Candidates != 0 {
		t.Fatalf("Evaluate(removed) = %+v/%v, want a denied decision with no candidate", decision, err)
	}
	if _, err := store.RemovePolicy("policy-a", 40); !errors.Is(err, impl.ErrPolicyTombstoned) {
		t.Fatalf("RemovePolicy(again) = %v, want %v", err, impl.ErrPolicyTombstoned)
	}
	stats := store.Stats()
	if stats.Put != 1 || stats.Removed != 1 || stats.Tombstones != 1 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want one removal with one retained tombstone", stats)
	}
}

func TestPutPolicyRejectsInvalidInput(t *testing.T) {
	store := impl.NewPolicyStore(policyTestConfig())
	badIDs := []string{
		"",
		strings.Repeat("p", impl.MaxPolicyIDBytes+1),
		"bad id",
		"policy/one",
	}
	valid := readSpec(impl.Condition{Key: "dept", Value: "eng"}, impl.Condition{Key: "kind", Value: "doc"})
	for _, id := range badIDs {
		if _, err := store.PutPolicy(id, valid, 0); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("PutPolicy(%q) = %v, want %v", id, err, impl.ErrInvalidPolicy)
		}
	}
	if _, err := store.PutPolicy("policy-a", impl.PolicySpec{Action: "read"}, 0); !errors.Is(err, impl.ErrInvalidCondition) {
		t.Fatalf("PutPolicy(no conditions) = %v, want %v", err, impl.ErrInvalidCondition)
	}
	if _, err := store.PutPolicy("policy-a", impl.PolicySpec{Action: "read", Subject: []impl.Condition{{Key: "", Value: "eng"}}}, 0); !errors.Is(err, impl.ErrInvalidCondition) {
		t.Fatalf("PutPolicy(empty key) = %v, want %v", err, impl.ErrInvalidCondition)
	}
	duplicate := impl.PolicySpec{
		Action:  "read",
		Subject: []impl.Condition{{Key: "dept", Value: "eng"}, {Key: "dept", Value: "ops"}},
	}
	if _, err := store.PutPolicy("policy-a", duplicate, 0); !errors.Is(err, impl.ErrInvalidCondition) {
		t.Fatalf("PutPolicy(duplicate key) = %v, want %v", err, impl.ErrInvalidCondition)
	}
	if _, err := store.PutPolicy("policy-a", impl.PolicySpec{Action: "", Subject: valid.Subject}, 0); !errors.Is(err, impl.ErrInvalidAction) {
		t.Fatalf("PutPolicy(empty action) = %v, want %v", err, impl.ErrInvalidAction)
	}
	stats := store.Stats()
	if stats.Invalid != uint64(len(badIDs)+4) || stats.Policies != 0 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want rejected policies only", stats)
	}
}

func TestPutPolicyRejectsTooManyConditions(t *testing.T) {
	cfg := policyTestConfig()
	cfg.MaxConditionsPerPolicy = 2
	store := impl.NewPolicyStore(cfg)
	spec := impl.PolicySpec{
		Action: "read",
		Subject: []impl.Condition{
			{Key: "dept", Value: "eng"},
			{Key: "level", Value: "3"},
		},
		Resource: []impl.Condition{{Key: "kind", Value: "doc"}},
	}
	if _, err := store.PutPolicy("policy-a", spec, 0); !errors.Is(err, impl.ErrTooManyConditions) {
		t.Fatalf("PutPolicy(three conditions) = %v, want %v", err, impl.ErrTooManyConditions)
	}
	if got := store.PolicyCount(); got != 0 {
		t.Fatalf("PolicyCount() = %d, want 0", got)
	}
	if got := store.AttributeValueCount(); got != 0 {
		t.Fatalf("AttributeValueCount() = %d, want 0", got)
	}
	accepted := impl.PolicySpec{
		Action:   "read",
		Subject:  []impl.Condition{{Key: "dept", Value: "eng"}},
		Resource: []impl.Condition{{Key: "kind", Value: "doc"}},
	}
	stamp := mustPutPolicy(t, store, "policy-b", accepted, 10)
	if stamp.Conditions != 2 || stamp.Indexed != 2 {
		t.Fatalf("PutPolicy(two conditions) = %+v, want two indexed conditions", stamp)
	}
}

func TestLookupRejectsUnknown(t *testing.T) {
	store := impl.NewPolicyStore(policyTestConfig())
	if _, err := store.Policy("ghost"); !errors.Is(err, impl.ErrPolicyUnknown) {
		t.Fatalf("Policy(unknown) = %v, want %v", err, impl.ErrPolicyUnknown)
	}
	if _, err := store.AttributeValues("ghost", 8); !errors.Is(err, impl.ErrAttributeUnknown) {
		t.Fatalf("AttributeValues(unknown key) = %v, want %v", err, impl.ErrAttributeUnknown)
	}
	if _, err := store.PoliciesFor("ghost", "value", 8); !errors.Is(err, impl.ErrAttributeUnknown) {
		t.Fatalf("PoliciesFor(unknown key) = %v, want %v", err, impl.ErrAttributeUnknown)
	}
	spec := readSpec(impl.Condition{Key: "dept", Value: "eng"}, impl.Condition{Key: "kind", Value: "doc"})
	mustPutPolicy(t, store, "policy-a", spec, 10)
	matches, err := store.PoliciesFor("dept", "missing", 8)
	if err != nil {
		t.Fatalf("PoliciesFor(known key, missing value) failed: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("PoliciesFor(missing value) = %+v, want no match", matches)
	}
	if got := store.LiveCount(); got != 1 {
		t.Fatalf("LiveCount() = %d, want 1", got)
	}
}

func TestPolicyCeilingRejectsSurplus(t *testing.T) {
	cfg := policyTestConfig()
	cfg.MaxPolicies = 4
	store := impl.NewPolicyStore(cfg)
	for i := 1; i <= 4; i++ {
		spec := impl.PolicySpec{
			Action:  "read",
			Subject: []impl.Condition{{Key: fmt.Sprintf("k%d", i), Value: fmt.Sprintf("v%d", i)}},
		}
		mustPutPolicy(t, store, policyID(i), spec, 0)
	}
	extra := impl.PolicySpec{Action: "read", Subject: []impl.Condition{{Key: "k5", Value: "v5"}}}
	if _, err := store.PutPolicy("policy-05", extra, 10); !errors.Is(err, impl.ErrPolicyLimit) {
		t.Fatalf("PutPolicy(fifth) = %v, want %v", err, impl.ErrPolicyLimit)
	}
	if got := store.PolicyCount(); got != 4 {
		t.Fatalf("PolicyCount() = %d, want 4", got)
	}
	if got := store.LiveCount(); got != 4 {
		t.Fatalf("LiveCount() = %d, want 4", got)
	}
	stats := store.Stats()
	if stats.Put != 4 || stats.Policies != 4 || stats.Capacity != 4 {
		t.Fatalf("stats = %+v, want four policies against capacity 4", stats)
	}
}

func TestAttributeValueBudgetRejectsSurplus(t *testing.T) {
	cfg := policyTestConfig()
	cfg.MaxAttributeValues = 8
	store := impl.NewPolicyStore(cfg)
	first := impl.PolicySpec{
		Action: "read",
		Subject: []impl.Condition{
			{Key: "k1", Value: "v1"},
			{Key: "k2", Value: "v2"},
			{Key: "k3", Value: "v3"},
			{Key: "k4", Value: "v4"},
		},
	}
	mustPutPolicy(t, store, "policy-a", first, 0)
	if got := store.AttributeValueCount(); got != 4 {
		t.Fatalf("AttributeValueCount() = %d, want 4", got)
	}
	second := impl.PolicySpec{
		Action: "read",
		Subject: []impl.Condition{
			{Key: "k5", Value: "v5"},
			{Key: "k6", Value: "v6"},
			{Key: "k7", Value: "v7"},
			{Key: "k8", Value: "v8"},
			{Key: "k9", Value: "v9"},
		},
	}
	if _, err := store.PutPolicy("policy-b", second, 10); !errors.Is(err, impl.ErrAttributeLimit) {
		t.Fatalf("PutPolicy(over value budget) = %v, want %v", err, impl.ErrAttributeLimit)
	}
	if got := store.AttributeValueCount(); got != 4 {
		t.Fatalf("AttributeValueCount() = %d, want 4 after rejection", got)
	}
	if got := store.PolicyCount(); got != 1 {
		t.Fatalf("PolicyCount() = %d, want 1 after rejection", got)
	}
	third := impl.PolicySpec{Action: "write", Subject: []impl.Condition{{Key: "k1", Value: "v1"}}}
	mustPutPolicy(t, store, "policy-c", third, 20)
	if got := store.AttributeValueCount(); got != 4 {
		t.Fatalf("AttributeValueCount() = %d, want 4 after reusing a value", got)
	}
	if got := store.PolicyCount(); got != 2 {
		t.Fatalf("PolicyCount() = %d, want 2", got)
	}
}

func TestSnapshotRestorePreservesPolicies(t *testing.T) {
	store := impl.NewPolicyStore(policyTestConfig())
	first := readSpec(impl.Condition{Key: "dept", Value: "eng"}, impl.Condition{Key: "kind", Value: "doc"})
	second := readSpec(impl.Condition{Key: "dept", Value: "ops"}, impl.Condition{Key: "kind", Value: "doc"})
	mustPutPolicy(t, store, "policy-a", first, 10)
	mustPutPolicy(t, store, "policy-b", second, 11)
	if decision, err := store.Evaluate(map[string]string{"dept": "eng"}, map[string]string{"kind": "doc"}, "read", 20); err != nil || !decision.Allowed {
		t.Fatalf("Evaluate(before snapshot) = %+v/%v, want allowed", decision, err)
	}

	snapshot, err := store.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	if _, err := store.RemovePolicy("policy-a", 30); err != nil {
		t.Fatalf("RemovePolicy() after snapshot failed: %v", err)
	}
	updated := readSpec(impl.Condition{Key: "dept", Value: "eng"}, impl.Condition{Key: "kind", Value: "doc"})
	if _, err := store.PutPolicy("policy-b", updated, 40); err != nil {
		t.Fatalf("PutPolicy(update) after snapshot failed: %v", err)
	}
	extra := readSpec(impl.Condition{Key: "dept", Value: "sales"}, impl.Condition{Key: "kind", Value: "doc"})
	mustPutPolicy(t, store, "policy-c", extra, 50)

	if err := store.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := store.PolicyCount(); got != 2 {
		t.Fatalf("PolicyCount() after restore = %d, want 2", got)
	}
	if got := store.LiveCount(); got != 2 {
		t.Fatalf("LiveCount() after restore = %d, want 2", got)
	}
	if got := store.TombstoneCount(); got != 0 {
		t.Fatalf("TombstoneCount() after restore = %d, want 0", got)
	}
	if got := store.Sequence(); got != 1 {
		t.Fatalf("Sequence() after restore = %d, want 1", got)
	}
	values, err := store.AttributeValues("dept", 8)
	if err != nil || len(values) != 2 || values[0] != "eng" || values[1] != "ops" {
		t.Fatalf("AttributeValues(dept) = %v/%v, want [eng ops]", values, err)
	}
	decision, err := store.Evaluate(map[string]string{"dept": "eng"}, map[string]string{"kind": "doc"}, "read", 60)
	if err != nil {
		t.Fatalf("Evaluate() after restore failed: %v", err)
	}
	if !decision.Allowed || decision.Policy != "policy-a" || decision.Evaluated != 2 {
		t.Fatalf("Evaluate() after restore = %+v, want policy-a at sequence 2", decision)
	}
	removed, err := store.RemovePolicy("policy-a", 70)
	if err != nil || !removed.Tombstoned {
		t.Fatalf("RemovePolicy() after restore = %+v/%v, want a tombstone", removed, err)
	}
	stats := store.Stats()
	if stats.Restores != 1 || stats.Removed != 1 || stats.Tombstones != 1 {
		t.Fatalf("stats = %+v, want one restore and one removal", stats)
	}

	if err := store.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := store.PolicyCount(); got != 2 {
		t.Fatalf("PolicyCount() after broken restore = %d, want 2", got)
	}
	if got := store.LiveCount(); got != 1 {
		t.Fatalf("LiveCount() after broken restore = %d, want 1", got)
	}
}

func TestConcurrentDistinctPoliciesPutOnce(t *testing.T) {
	store := impl.NewPolicyStore(policyTestConfig())
	const workers = 32

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			spec := impl.PolicySpec{
				Action:  "read",
				Subject: []impl.Condition{{Key: "pool", Value: fmt.Sprintf("v%02d", i)}},
			}
			if _, err := store.PutPolicy(policyID(i), spec, int64(i+1)); err != nil {
				errs <- fmt.Errorf("PutPolicy(%q): %w", policyID(i), err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent writes failed: %v", failed, <-errs)
	}

	stats := store.Stats()
	if stats.Put != workers || stats.Policies != workers || stats.Live != workers || stats.AttributeValues != workers {
		t.Fatalf("stats = %+v, want %d policies each indexing one value", stats, workers)
	}
	values, err := store.AttributeValues("pool", workers+8)
	if err != nil || len(values) != workers {
		t.Fatalf("AttributeValues(pool) = %d/%v, want %d values", len(values), err, workers)
	}
	for i := 0; i < workers; i++ {
		view, err := store.Policy(policyID(i))
		if err != nil {
			t.Fatalf("Policy(%q) failed: %v", policyID(i), err)
		}
		if view.Version != 1 || view.Tombstoned || len(view.Spec.Subject) != 1 || view.Spec.Subject[0].Value != fmt.Sprintf("v%02d", i) {
			t.Fatalf("Policy(%q) = %+v, want version 1 with its own value", policyID(i), view)
		}
	}
}

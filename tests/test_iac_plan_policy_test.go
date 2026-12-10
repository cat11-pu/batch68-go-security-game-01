package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-iac-plan-policy"
)

func testGateConfig() impl.Config {
	return impl.Config{
		MaxResources:    6,
		MaxDependencies: 8,
		MaxRules:        4,
		MaxExemptions:   4,
		MaxScan:         32,
	}
}

func testPublicRule() impl.RuleSpec {
	return impl.RuleSpec{Name: "deny-public", Attribute: "public", Forbidden: "true", Deny: true}
}

func testOwnerRule() impl.RuleSpec {
	return impl.RuleSpec{Name: "warn-owner", Attribute: "owner", Forbidden: "unknown", Deny: false}
}

func testBucketSpec() impl.ResourceSpec {
	return impl.ResourceSpec{
		Address:   "aws_s3_bucket.logs",
		Kind:      "aws_s3_bucket",
		Public:    false,
		Encrypted: true,
		Owner:     "team",
	}
}

func testDatabaseSpec() impl.ResourceSpec {
	return impl.ResourceSpec{
		Address:   "aws_db_instance.main",
		Kind:      "aws_db_instance",
		Encrypted: true,
		Owner:     "dba",
	}
}

func newGate(t *testing.T) *impl.IaCPlanPolicyGate {
	t.Helper()
	return impl.NewIaCPlanPolicyGate(testGateConfig())
}

func importPolicy(t *testing.T, gate *impl.IaCPlanPolicyGate, specs []impl.RuleSpec) impl.PolicyReport {
	t.Helper()
	report, err := gate.ImportPolicy(specs)
	if err != nil {
		t.Fatalf("ImportPolicy: %v", err)
	}
	checkGateScanned(t, report.Scanned, gate.Config().MaxScan)
	return report
}

func planApply(t *testing.T, gate *impl.IaCPlanPolicyGate, name string, specs []impl.ResourceSpec) impl.PlanReport {
	t.Helper()
	report, err := gate.PlanApply(name, specs)
	if err != nil {
		t.Fatalf("PlanApply(%s): %v", name, err)
	}
	checkGateScanned(t, report.Scanned, gate.Config().MaxScan)
	return report
}

func evaluatePlan(t *testing.T, gate *impl.IaCPlanPolicyGate) impl.EvaluationReport {
	t.Helper()
	report, err := gate.EvaluatePlan()
	if err != nil {
		t.Fatalf("EvaluatePlan: %v", err)
	}
	checkGateScanned(t, report.Scanned, gate.Config().MaxScan)
	return report
}

func approvePlan(t *testing.T, gate *impl.IaCPlanPolicyGate) impl.Approval {
	t.Helper()
	approval, err := gate.ApprovePlan()
	if err != nil {
		t.Fatalf("ApprovePlan: %v", err)
	}
	return approval
}

func exemptResource(t *testing.T, gate *impl.IaCPlanPolicyGate, rule, address, reason string) impl.ExemptionView {
	t.Helper()
	view, err := gate.Exempt(rule, address, reason)
	if err != nil {
		t.Fatalf("Exempt(%s, %s): %v", rule, address, err)
	}
	return view
}

func compactGraph(t *testing.T, gate *impl.IaCPlanPolicyGate) impl.CompactReport {
	t.Helper()
	report, err := gate.CompactGraph()
	if err != nil {
		t.Fatalf("CompactGraph: %v", err)
	}
	checkGateScanned(t, report.Scanned, gate.Config().MaxScan)
	return report
}

func checkGateScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantGateStrings(t *testing.T, what string, got, want []string) {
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
	gate := impl.NewIaCPlanPolicyGate(testGateConfig())
	if got := gate.Config(); got != testGateConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testGateConfig())
	}
	if got := gate.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := gate.PolicyVersion(); got != 0 {
		t.Fatalf("PolicyVersion() = %d, want 0", got)
	}
	if got := gate.Rules(); len(got) != 0 {
		t.Fatalf("Rules() = %+v, want none", got)
	}
	if view, ok := gate.Rule("deny-public"); ok || view.Name != "" {
		t.Fatalf("Rule(deny-public) = %+v/%v, want no rule", view, ok)
	}
	if got := gate.Resources(); len(got) != 0 {
		t.Fatalf("Resources() = %v, want none", got)
	}
	if view, ok := gate.Resource("aws_s3_bucket.logs"); ok || view.Address != "" {
		t.Fatalf("Resource = %+v/%v, want no resource", view, ok)
	}
	if got := gate.Exemptions(); len(got) != 0 {
		t.Fatalf("Exemptions() = %+v, want none", got)
	}
	if view, ok := gate.ApprovalRecord(); ok || view.Plan != "" {
		t.Fatalf("ApprovalRecord() = %+v/%v, want no approval", view, ok)
	}
	if got := gate.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := gate.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := gate.LastPlan(); got != (impl.PlanReport{}) {
		t.Fatalf("LastPlan() = %+v, want zero", got)
	}
	if got := gate.LastDiff(); got != (impl.DiffReport{}) {
		t.Fatalf("LastDiff() = %+v, want zero", got)
	}
	if got := gate.LastEvaluation(); got != (impl.EvaluationReport{}) {
		t.Fatalf("LastEvaluation() = %+v, want zero", got)
	}
	if got := gate.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate() on an empty gate: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	gate := newGate(t)
	importPolicy(t, gate, []impl.RuleSpec{testPublicRule(), testOwnerRule()})
	planApply(t, gate, "plan-a", []impl.ResourceSpec{testBucketSpec(), testDatabaseSpec()})
	tight := testGateConfig()
	tight.MaxResources = 1
	if err := gate.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the resource count = %v, want ErrConfig", err)
	}
	if got := gate.Config(); got != testGateConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxResources:    10,
		MaxDependencies: 12,
		MaxRules:        6,
		MaxExemptions:   6,
		MaxScan:         40,
	}
	if err := gate.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := gate.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := gate.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := gate.Configure(impl.Config{
		MaxResources:    10,
		MaxDependencies: 12,
		MaxRules:        6,
		MaxExemptions:   -1,
		MaxScan:         40,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative exemption bound = %v, want ErrConfig", err)
	}
	if got := gate.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := gate.Stats()
	if stats.Policies != 1 || stats.PlanApplies != 1 || stats.Rejected != 3 || stats.Resources != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one import and one plan with three rejections", stats)
	}
	if got := gate.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestImportPolicyIndexesRules(t *testing.T) {
	gate := newGate(t)
	report := importPolicy(t, gate, []impl.RuleSpec{testPublicRule(), testOwnerRule()})
	report.Scanned = 0
	if report != (impl.PolicyReport{Version: 1, Rules: 2, Revision: 1}) {
		t.Fatalf("ImportPolicy = %+v, want the first policy version", report)
	}
	want := []impl.RuleView{
		{Name: "deny-public", Attribute: "public", Forbidden: "true", Deny: true, Policy: 1, Revision: 1},
		{Name: "warn-owner", Attribute: "owner", Forbidden: "unknown", Deny: false, Policy: 1, Revision: 1},
	}
	if got := gate.Rules(); !slices.Equal(got, want) {
		t.Fatalf("Rules() = %+v, want %+v", got, want)
	}
	if view, ok := gate.Rule("deny-public"); !ok || view != want[0] {
		t.Fatalf("Rule(deny-public) = %+v/%v, want the deny rule", view, ok)
	}
	if view, ok := gate.Rule("ghost"); ok || view.Name != "" {
		t.Fatalf("Rule(ghost) = %+v/%v, want no rule", view, ok)
	}
	if _, err := gate.ImportPolicy(nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportPolicy with no rules = %v, want ErrArgument", err)
	}
	if _, err := gate.ImportPolicy([]impl.RuleSpec{{Name: "", Attribute: "public", Forbidden: "true"}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportPolicy with an empty rule name = %v, want ErrArgument", err)
	}
	if _, err := gate.ImportPolicy([]impl.RuleSpec{testPublicRule(), testPublicRule()}); !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("ImportPolicy with repeated rule names = %v, want ErrDuplicateRule", err)
	}
	if _, err := gate.ImportPolicy([]impl.RuleSpec{{Name: "bad", Attribute: "bogus", Forbidden: "x"}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportPolicy with an unknown attribute = %v, want ErrArgument", err)
	}
	if _, err := gate.ImportPolicy([]impl.RuleSpec{{Name: "bad", Attribute: "public", Forbidden: ""}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportPolicy with an empty forbidden value = %v, want ErrArgument", err)
	}
	small := impl.NewIaCPlanPolicyGate(impl.Config{
		MaxResources:    4,
		MaxDependencies: 4,
		MaxRules:        1,
		MaxExemptions:   2,
		MaxScan:         16,
	})
	if _, err := small.ImportPolicy([]impl.RuleSpec{testPublicRule(), testOwnerRule()}); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("ImportPolicy past the rule capacity = %v, want ErrRuleLimit", err)
	}
	second := importPolicy(t, gate, []impl.RuleSpec{testPublicRule()})
	second.Scanned = 0
	if second != (impl.PolicyReport{Version: 2, Rules: 1, Revision: 2}) {
		t.Fatalf("ImportPolicy = %+v, want the second policy version", second)
	}
	if got := gate.PolicyVersion(); got != 2 {
		t.Fatalf("PolicyVersion() = %d, want 2", got)
	}
	stats := gate.Stats()
	if stats.Policies != 2 || stats.Rules != 1 || stats.Rejected != 5 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two imports and five rejections", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlanApplyBuildsResourceGraph(t *testing.T) {
	gate := newGate(t)
	report := planApply(t, gate, "plan-a", []impl.ResourceSpec{testBucketSpec(), testDatabaseSpec()})
	report.Scanned = 0
	if report != (impl.PlanReport{Name: "plan-a", Resources: 2, Added: 2, Revision: 1}) {
		t.Fatalf("PlanApply(plan-a) = %+v, want two added resources", report)
	}
	wantGateStrings(t, "Resources()", gate.Resources(), []string{"aws_db_instance.main", "aws_s3_bucket.logs"})
	if view, ok := gate.Resource("aws_s3_bucket.logs"); !ok || view != (impl.ResourceView{
		Address: "aws_s3_bucket.logs", Kind: "aws_s3_bucket", Encrypted: true, Owner: "team", Revision: 1,
	}) {
		t.Fatalf("Resource(bucket) = %+v/%v, want the planned bucket", view, ok)
	}
	if view, ok := gate.Resource("aws_s3_bucket.ghost"); ok || view.Address != "" {
		t.Fatalf("Resource(ghost) = %+v/%v, want no resource", view, ok)
	}
	changed := testBucketSpec()
	changed.Public = true
	queue := impl.ResourceSpec{Address: "aws_sqs_queue.jobs", Kind: "aws_sqs_queue", Owner: "team"}
	second := planApply(t, gate, "plan-b", []impl.ResourceSpec{changed, testDatabaseSpec(), queue})
	second.Scanned = 0
	if second != (impl.PlanReport{Name: "plan-b", Resources: 3, Added: 1, Updated: 1, Revision: 2}) {
		t.Fatalf("PlanApply(plan-b) = %+v, want one added and one updated resource", second)
	}
	if view, ok := gate.Resource("aws_s3_bucket.logs"); !ok || view.Public || view.Revision != 2 {
		t.Fatalf("Resource(bucket) = %+v/%v, want the updated bucket", view, ok)
	}
	stats := gate.Stats()
	if stats.PlanApplies != 2 || stats.Added != 3 || stats.Updated != 1 || stats.Resources != 3 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two plans over three resources", stats)
	}
	if got := gate.Summary(); got != (impl.Summary{Resources: 3, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want three resources", got)
	}
	if got := gate.LastPlan(); got.Name != "plan-b" || got.Scanned != 3 {
		t.Fatalf("LastPlan() = %+v, want the second plan", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlanDiffComparesState(t *testing.T) {
	gate := newGate(t)
	state, err := gate.StateApply([]impl.ResourceSpec{testBucketSpec(), testDatabaseSpec()})
	if err != nil {
		t.Fatalf("StateApply: %v", err)
	}
	checkGateScanned(t, state.Scanned, gate.Config().MaxScan)
	state.Scanned = 0
	if state != (impl.StateReport{Resources: 2, Added: 2, Revision: 1}) {
		t.Fatalf("StateApply = %+v, want two state resources at revision 1", state)
	}
	changed := testBucketSpec()
	changed.Public = true
	queue := impl.ResourceSpec{Address: "aws_sqs_queue.jobs", Kind: "aws_sqs_queue", Owner: "team"}
	planApply(t, gate, "plan-a", []impl.ResourceSpec{changed, testDatabaseSpec(), queue})
	diff, err := gate.PlanDiff()
	if err != nil {
		t.Fatalf("PlanDiff: %v", err)
	}
	checkGateScanned(t, diff.Scanned, gate.Config().MaxScan)
	diff.Scanned = 0
	if diff != (impl.DiffReport{Plan: "plan-a", Added: 1, Changed: 1, Revision: 2}) {
		t.Fatalf("PlanDiff() = %+v, want one add and one change", diff)
	}
	if got := gate.LastDiff(); got.Plan != "plan-a" || got.Scanned != 3 {
		t.Fatalf("LastDiff() = %+v, want the plan diff", got)
	}
	stats := gate.Stats()
	if stats.StateApplies != 1 || stats.Diffs != 1 || stats.PlanApplies != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one state, one plan and one diff", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvaluateAndApprovePlan(t *testing.T) {
	gate := newGate(t)
	importPolicy(t, gate, []impl.RuleSpec{testPublicRule()})
	planApply(t, gate, "plan-a", []impl.ResourceSpec{testBucketSpec(), testDatabaseSpec()})
	report := evaluatePlan(t, gate)
	report.Scanned = 0
	if report != (impl.EvaluationReport{Plan: "plan-a", Policy: 1, Allowed: 2, Verdict: impl.VerdictAllow, Revision: 3}) {
		t.Fatalf("EvaluatePlan() = %+v, want both resources allowed", report)
	}
	if got := gate.LastEvaluation(); got.Plan != "plan-a" || got.Scanned != 2 {
		t.Fatalf("LastEvaluation() = %+v, want the evaluated plan", got)
	}
	approval := approvePlan(t, gate)
	if approval != (impl.Approval{Plan: "plan-a", Verdict: impl.VerdictAllow, Policy: 1, Revision: 4}) {
		t.Fatalf("ApprovePlan() = %+v, want the plan approved at revision 4", approval)
	}
	if view, ok := gate.ApprovalRecord(); !ok || view != approval {
		t.Fatalf("ApprovalRecord() = %+v/%v, want the recorded approval", view, ok)
	}
	stats := gate.Stats()
	if stats.Policies != 1 || stats.Evaluations != 1 || stats.Approvals != 1 || stats.Findings != 0 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one evaluation and one approval", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvaluateDeniesAndExempts(t *testing.T) {
	gate := newGate(t)
	importPolicy(t, gate, []impl.RuleSpec{testPublicRule(), testOwnerRule()})
	bucket := testBucketSpec()
	bucket.Public = true
	bucket.Owner = "unknown"
	planApply(t, gate, "plan-a", []impl.ResourceSpec{bucket, testDatabaseSpec()})
	report := evaluatePlan(t, gate)
	report.Scanned = 0
	if report != (impl.EvaluationReport{
		Plan: "plan-a", Policy: 1, Allowed: 1, Denied: 1, Warned: 1, Verdict: impl.VerdictDeny, Revision: 3,
	}) {
		t.Fatalf("EvaluatePlan() = %+v, want the public bucket denied and warned", report)
	}
	exemption := exemptResource(t, gate, "deny-public", "aws_s3_bucket.logs", "change window")
	if exemption != (impl.ExemptionView{
		Rule: "deny-public", Address: "aws_s3_bucket.logs", Reason: "change window", Policy: 1, Revision: 4,
	}) {
		t.Fatalf("Exempt = %+v, want the exemption granted under policy 1", exemption)
	}
	second := evaluatePlan(t, gate)
	second.Scanned = 0
	if second != (impl.EvaluationReport{
		Plan: "plan-a", Policy: 1, Allowed: 2, Warned: 1, Exempted: 1, Verdict: impl.VerdictAllow, Revision: 5,
	}) {
		t.Fatalf("EvaluatePlan() after the exemption = %+v, want the deny suppressed", second)
	}
	approval := approvePlan(t, gate)
	if approval != (impl.Approval{Plan: "plan-a", Verdict: impl.VerdictAllow, Policy: 1, Findings: 1, Revision: 6}) {
		t.Fatalf("ApprovePlan() = %+v, want one remaining warning", approval)
	}
	stats := gate.Stats()
	if stats.Evaluations != 2 || stats.Approvals != 1 || stats.Exemptions != 1 || stats.Findings != 4 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two evaluations over four findings", stats)
	}
	if got := gate.Summary(); got != (impl.Summary{
		Resources: 2, Rules: 2, Exemptions: 1, Findings: 1, Policy: 1, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want one non-exempt finding", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPolicyAndExemptions(t *testing.T) {
	gate := newGate(t)
	if _, err := gate.ImportPolicy(nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportPolicy with no rules = %v, want ErrArgument", err)
	}
	if _, err := gate.ImportPolicy([]impl.RuleSpec{{Name: "", Attribute: "public", Forbidden: "true"}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportPolicy with an empty name = %v, want ErrArgument", err)
	}
	if _, err := gate.ImportPolicy([]impl.RuleSpec{testPublicRule(), testPublicRule()}); !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("ImportPolicy with repeated names = %v, want ErrDuplicateRule", err)
	}
	if _, err := gate.ImportPolicy([]impl.RuleSpec{{Name: "bad", Attribute: "bogus", Forbidden: "x"}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportPolicy with an unknown attribute = %v, want ErrArgument", err)
	}
	if _, err := gate.ImportPolicy([]impl.RuleSpec{{Name: "bad", Attribute: "public", Forbidden: ""}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportPolicy with an empty forbidden value = %v, want ErrArgument", err)
	}
	importPolicy(t, gate, []impl.RuleSpec{testPublicRule()})
	planApply(t, gate, "plan-a", []impl.ResourceSpec{testBucketSpec()})
	if _, err := gate.Exempt("ghost", "aws_s3_bucket.logs", "reason"); !errors.Is(err, impl.ErrUnknownRule) {
		t.Fatalf("Exempt for an unknown rule = %v, want ErrUnknownRule", err)
	}
	if _, err := gate.Exempt("deny-public", "ghost", "reason"); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("Exempt for an unknown resource = %v, want ErrUnknownResource", err)
	}
	if _, err := gate.Exempt("deny-public", "aws_s3_bucket.logs", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Exempt with an empty reason = %v, want ErrArgument", err)
	}
	exemptResource(t, gate, "deny-public", "aws_s3_bucket.logs", "reason")
	if _, err := gate.Exempt("deny-public", "aws_s3_bucket.logs", "again"); !errors.Is(err, impl.ErrDuplicateExemption) {
		t.Fatalf("repeated Exempt = %v, want ErrDuplicateExemption", err)
	}
	if err := gate.RevokeExemption("deny-public", "ghost"); !errors.Is(err, impl.ErrUnknownExemption) {
		t.Fatalf("RevokeExemption for an unknown pair = %v, want ErrUnknownExemption", err)
	}
	if err := gate.RevokeExemption("deny-public", "aws_s3_bucket.logs"); err != nil {
		t.Fatalf("RevokeExemption: %v", err)
	}
	if err := gate.RevokeExemption("deny-public", "aws_s3_bucket.logs"); !errors.Is(err, impl.ErrUnknownExemption) {
		t.Fatalf("repeated RevokeExemption = %v, want ErrUnknownExemption", err)
	}
	stats := gate.Stats()
	if stats.Rejected != 11 || stats.Policies != 1 || stats.Exemptions != 0 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want eleven rejections and no retained exemption", stats)
	}
	if got := gate.Exemptions(); len(got) != 0 {
		t.Fatalf("Exemptions() = %+v, want none after the revocation", got)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPlanAndResources(t *testing.T) {
	gate := newGate(t)
	if _, err := gate.PlanApply("", []impl.ResourceSpec{testBucketSpec()}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PlanApply with an empty name = %v, want ErrArgument", err)
	}
	if _, err := gate.PlanApply("plan-a", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PlanApply with no resources = %v, want ErrArgument", err)
	}
	if _, err := gate.PlanApply("plan-a", []impl.ResourceSpec{{Address: "", Kind: "aws_s3_bucket"}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PlanApply with an empty address = %v, want ErrArgument", err)
	}
	if _, err := gate.PlanApply("plan-a", []impl.ResourceSpec{{Address: "aws_s3_bucket.x", Kind: ""}}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PlanApply with an empty kind = %v, want ErrArgument", err)
	}
	if _, err := gate.PlanApply("plan-a", []impl.ResourceSpec{testBucketSpec(), testBucketSpec()}); !errors.Is(err, impl.ErrDuplicateResource) {
		t.Fatalf("PlanApply with repeated addresses = %v, want ErrDuplicateResource", err)
	}
	planApply(t, gate, "plan-a", []impl.ResourceSpec{testBucketSpec()})
	if _, err := gate.UpdateResourceAttribute("aws_s3_bucket.ghost", "public", "true"); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("UpdateResourceAttribute for an unknown resource = %v, want ErrUnknownResource", err)
	}
	if _, err := gate.UpdateResourceAttribute("aws_s3_bucket.logs", "bogus", "value"); !errors.Is(err, impl.ErrAttribute) {
		t.Fatalf("UpdateResourceAttribute with an unknown attribute = %v, want ErrAttribute", err)
	}
	if _, err := gate.UpdateResourceAttribute("aws_s3_bucket.logs", "public", "maybe"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdateResourceAttribute with an unparsable value = %v, want ErrArgument", err)
	}
	view, err := gate.UpdateResourceAttribute("aws_s3_bucket.logs", "public", "true")
	if err != nil {
		t.Fatalf("UpdateResourceAttribute: %v", err)
	}
	if view != (impl.ResourceView{
		Address: "aws_s3_bucket.logs", Kind: "aws_s3_bucket", Public: true, Encrypted: true, Owner: "team", Revision: 2,
	}) {
		t.Fatalf("UpdateResourceAttribute = %+v, want the revised bucket", view)
	}
	if err := gate.AddDependency("aws_s3_bucket.logs", "aws_s3_bucket.ghost"); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("AddDependency to an unknown resource = %v, want ErrUnknownResource", err)
	}
	if err := gate.AddDependency("aws_s3_bucket.logs", "aws_s3_bucket.logs"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddDependency on itself = %v, want ErrArgument", err)
	}
	if _, err := gate.StateApply([]impl.ResourceSpec{testBucketSpec(), testBucketSpec()}); !errors.Is(err, impl.ErrDuplicateResource) {
		t.Fatalf("StateApply with repeated addresses = %v, want ErrDuplicateResource", err)
	}
	stats := gate.Stats()
	if stats.Rejected != 11 || stats.PlanApplies != 1 || stats.Resources != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one plan and eleven rejections", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedEvaluationAndApproval(t *testing.T) {
	gate := newGate(t)
	if _, err := gate.EvaluatePlan(); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("EvaluatePlan without a plan = %v, want ErrNoPlan", err)
	}
	if _, err := gate.ApprovePlan(); !errors.Is(err, impl.ErrNoEvaluation) {
		t.Fatalf("ApprovePlan without an evaluation = %v, want ErrNoEvaluation", err)
	}
	importPolicy(t, gate, []impl.RuleSpec{testPublicRule()})
	bucket := testBucketSpec()
	bucket.Public = true
	planApply(t, gate, "plan-a", []impl.ResourceSpec{bucket})
	if _, err := gate.ApprovePlan(); !errors.Is(err, impl.ErrNoEvaluation) {
		t.Fatalf("ApprovePlan before evaluation = %v, want ErrNoEvaluation", err)
	}
	report := evaluatePlan(t, gate)
	report.Scanned = 0
	if report.Verdict != impl.VerdictDeny || report.Denied != 1 {
		t.Fatalf("EvaluatePlan() = %+v, want the public bucket denied", report)
	}
	if _, err := gate.ApprovePlan(); !errors.Is(err, impl.ErrDenied) {
		t.Fatalf("ApprovePlan on a denied plan = %v, want ErrDenied", err)
	}
	if _, ok := gate.ApprovalRecord(); ok {
		t.Fatalf("ApprovalRecord() = ok, want no approval after the rejection")
	}
	stats := gate.Stats()
	if stats.Rejected != 4 || stats.Evaluations != 1 || stats.Approvals != 0 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want four rejections and no approval", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResourceDependencyAndRuleQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxResources:    3,
		MaxDependencies: 2,
		MaxRules:        2,
		MaxExemptions:   2,
		MaxScan:         16,
	}
	gate := impl.NewIaCPlanPolicyGate(cfg)
	importPolicy(t, gate, []impl.RuleSpec{testPublicRule(), testOwnerRule()})
	if _, err := gate.ImportPolicy([]impl.RuleSpec{
		testPublicRule(), testOwnerRule(),
		{Name: "deny-owner", Attribute: "owner", Forbidden: "root", Deny: true},
	}); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("ImportPolicy past the rule capacity = %v, want ErrRuleLimit", err)
	}
	first := impl.ResourceSpec{Address: "r.a", Kind: "kind", Owner: "team"}
	second := impl.ResourceSpec{Address: "r.b", Kind: "kind", Owner: "team"}
	third := impl.ResourceSpec{Address: "r.c", Kind: "kind", Owner: "team"}
	fourth := impl.ResourceSpec{Address: "r.d", Kind: "kind", Owner: "team"}
	planApply(t, gate, "plan-a", []impl.ResourceSpec{first, second, third})
	if _, err := gate.PlanApply("plan-a", []impl.ResourceSpec{first, second, third, fourth}); !errors.Is(err, impl.ErrResourceLimit) {
		t.Fatalf("PlanApply past the resource capacity = %v, want ErrResourceLimit", err)
	}
	if err := gate.AddDependency("r.a", "r.b"); err != nil {
		t.Fatalf("AddDependency(r.a, r.b): %v", err)
	}
	if err := gate.AddDependency("r.b", "r.c"); err != nil {
		t.Fatalf("AddDependency(r.b, r.c): %v", err)
	}
	if err := gate.AddDependency("r.a", "r.b"); !errors.Is(err, impl.ErrDuplicateDependency) {
		t.Fatalf("repeated AddDependency = %v, want ErrDuplicateDependency", err)
	}
	if err := gate.AddDependency("r.a", "r.c"); !errors.Is(err, impl.ErrDependencyLimit) {
		t.Fatalf("AddDependency past the dependency capacity = %v, want ErrDependencyLimit", err)
	}
	exemptResource(t, gate, "deny-public", "r.a", "reason")
	exemptResource(t, gate, "warn-owner", "r.b", "reason")
	if _, err := gate.Exempt("deny-public", "r.c", "reason"); !errors.Is(err, impl.ErrExemptionLimit) {
		t.Fatalf("Exempt past the exemption capacity = %v, want ErrExemptionLimit", err)
	}
	tight := cfg
	tight.MaxResources = 2
	if err := gate.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the resource count = %v, want ErrConfig", err)
	}
	wide := cfg
	wide.MaxResources = 4
	if err := gate.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	planApply(t, gate, "plan-b", []impl.ResourceSpec{first, second, third, fourth})
	stats := gate.Stats()
	if stats.Rejected != 6 || stats.Policies != 1 || stats.PlanApplies != 2 || stats.Resources != 4 ||
		stats.Dependencies != 2 || stats.Rules != 2 || stats.Exempted != 2 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want four resources and six rejections", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDependencyEdgesAndCompaction(t *testing.T) {
	gate := newGate(t)
	importPolicy(t, gate, []impl.RuleSpec{testPublicRule()})
	first := impl.ResourceSpec{Address: "r.a", Kind: "kind", Owner: "team"}
	second := impl.ResourceSpec{Address: "r.b", Kind: "kind", Owner: "team"}
	third := impl.ResourceSpec{Address: "r.c", Kind: "kind", Owner: "team"}
	planApply(t, gate, "plan-a", []impl.ResourceSpec{first, second, third})
	for _, edge := range [][2]string{{"r.a", "r.b"}, {"r.a", "r.c"}, {"r.b", "r.c"}} {
		if err := gate.AddDependency(edge[0], edge[1]); err != nil {
			t.Fatalf("AddDependency(%s, %s): %v", edge[0], edge[1], err)
		}
	}
	wantGateStrings(t, "Dependencies(r.a)", gate.Dependencies("r.a"), []string{"r.b", "r.c"})
	wantGateStrings(t, "Dependencies(r.b)", gate.Dependencies("r.b"), []string{"r.c"})
	wantGateStrings(t, "Dependencies(r.c)", gate.Dependencies("r.c"), nil)
	if err := gate.RemoveDependency("r.a", "r.b"); err != nil {
		t.Fatalf("RemoveDependency(r.a, r.b): %v", err)
	}
	wantGateStrings(t, "Dependencies(r.a) after removal", gate.Dependencies("r.a"), []string{"r.c"})
	if err := gate.RemoveDependency("r.a", "r.b"); !errors.Is(err, impl.ErrUnknownDependency) {
		t.Fatalf("repeated RemoveDependency = %v, want ErrUnknownDependency", err)
	}
	if err := gate.AddDependency("r.a", "r.c"); !errors.Is(err, impl.ErrDuplicateDependency) {
		t.Fatalf("repeated AddDependency = %v, want ErrDuplicateDependency", err)
	}
	report := compactGraph(t, gate)
	report.Scanned = 0
	if report != (impl.CompactReport{Compacted: 2, Kept: 3, Revision: 7}) {
		t.Fatalf("CompactGraph() = %+v, want two edges compacted over three resources", report)
	}
	if got := gate.LastCompact(); got.Scanned != 3 || got.Compacted != 2 {
		t.Fatalf("LastCompact() = %+v, want the compaction report", got)
	}
	wantGateStrings(t, "Dependencies(r.a) after compaction", gate.Dependencies("r.a"), []string{"r.c"})
	stats := gate.Stats()
	if stats.Compacts != 1 || stats.Rejected != 2 || stats.Dependencies != 2 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one compaction and two rejections", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsGate(t *testing.T) {
	source := newGate(t)
	importPolicy(t, source, []impl.RuleSpec{testPublicRule(), testOwnerRule()})
	bucket := testBucketSpec()
	bucket.Public = true
	bucket.Owner = "unknown"
	planApply(t, source, "plan-a", []impl.ResourceSpec{bucket, testDatabaseSpec()})
	exemptResource(t, source, "deny-public", "aws_s3_bucket.logs", "approved")
	evaluatePlan(t, source)
	approvePlan(t, source)
	if err := source.AddDependency("aws_s3_bucket.logs", "aws_db_instance.main"); err != nil {
		t.Fatalf("AddDependency: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewIaCPlanPolicyGate(impl.Config{
		MaxResources:    10,
		MaxDependencies: 10,
		MaxRules:        6,
		MaxExemptions:   6,
		MaxScan:         64,
	})
	importPolicy(t, fresh, []impl.RuleSpec{testPublicRule(), testOwnerRule()})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testGateConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testGateConfig())
	}
	if got := fresh.PolicyVersion(); got != 1 {
		t.Fatalf("PolicyVersion() after restore = %d, want 1", got)
	}
	if got := fresh.Rules(); !slices.Equal(got, []impl.RuleView{
		{Name: "deny-public", Attribute: "public", Forbidden: "true", Deny: true, Policy: 1, Triggers: 1, Revision: 1},
		{Name: "warn-owner", Attribute: "owner", Forbidden: "unknown", Deny: false, Policy: 1, Triggers: 1, Revision: 1},
	}) {
		t.Fatalf("Rules() after restore = %+v, want the imported rules with their triggers", got)
	}
	wantGateStrings(t, "Resources() after restore", fresh.Resources(), []string{"aws_db_instance.main", "aws_s3_bucket.logs"})
	if view, ok := fresh.Resource("aws_s3_bucket.logs"); !ok || view != (impl.ResourceView{
		Address: "aws_s3_bucket.logs", Kind: "aws_s3_bucket", Public: true, Encrypted: true, Owner: "unknown", Revision: 2,
	}) {
		t.Fatalf("Resource(bucket) after restore = %+v/%v, want the planned bucket", view, ok)
	}
	wantGateStrings(t, "Dependencies(bucket) after restore", fresh.Dependencies("aws_s3_bucket.logs"), []string{"aws_db_instance.main"})
	if got := fresh.Exemptions(); !slices.Equal(got, []impl.ExemptionView{
		{Rule: "deny-public", Address: "aws_s3_bucket.logs", Reason: "approved", Policy: 1, Revision: 3},
	}) {
		t.Fatalf("Exemptions() after restore = %+v, want the granted exemption", got)
	}
	if view, ok := fresh.ApprovalRecord(); !ok || view != (impl.Approval{
		Plan: "plan-a", Verdict: impl.VerdictAllow, Policy: 1, Findings: 1, Revision: 5,
	}) {
		t.Fatalf("ApprovalRecord() after restore = %+v/%v, want the approval", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		Resources: 2, Dependencies: 1, Rules: 2, Exemptions: 1, Findings: 1, Policy: 1, Revision: 6,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	stats := fresh.Stats()
	if stats.Policies != 1 || stats.PlanApplies != 1 || stats.Evaluations != 1 || stats.Approvals != 1 ||
		stats.Exemptions != 1 || stats.Restores != 1 || stats.Resources != 2 || stats.Dependencies != 1 ||
		stats.Revision != 6 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	view, err := fresh.UpdateResourceAttribute("aws_db_instance.main", "encrypted", "false")
	if err != nil {
		t.Fatalf("UpdateResourceAttribute: %v", err)
	}
	if view != (impl.ResourceView{
		Address: "aws_db_instance.main", Kind: "aws_db_instance", Public: false, Encrypted: false, Owner: "dba", Revision: 7,
	}) {
		t.Fatalf("UpdateResourceAttribute(db) after restore = %+v, want the revised database", view)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointAfterApprovalKeepsGate(t *testing.T) {
	source := newGate(t)
	importPolicy(t, source, []impl.RuleSpec{testPublicRule()})
	planApply(t, source, "plan-a", []impl.ResourceSpec{testBucketSpec(), testDatabaseSpec()})
	evaluatePlan(t, source)
	approvePlan(t, source)
	compactGraph(t, source)
	first, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	middle := impl.NewIaCPlanPolicyGate(testGateConfig())
	if err := middle.Restore(first); err != nil {
		t.Fatalf("Restore into the middle gate: %v", err)
	}
	if _, err := middle.StateApply([]impl.ResourceSpec{testBucketSpec()}); err != nil {
		t.Fatalf("StateApply: %v", err)
	}
	if _, err := middle.CompactGraph(); err != nil {
		t.Fatalf("CompactGraph: %v", err)
	}
	second, err := middle.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after compaction: %v", err)
	}
	fresh := impl.NewIaCPlanPolicyGate(testGateConfig())
	if err := fresh.Restore(second); err != nil {
		t.Fatalf("Restore into the fresh gate: %v", err)
	}
	wantGateStrings(t, "Resources() after the second restore", fresh.Resources(), []string{"aws_db_instance.main", "aws_s3_bucket.logs"})
	if view, ok := fresh.ApprovalRecord(); !ok || view != (impl.Approval{
		Plan: "plan-a", Verdict: impl.VerdictAllow, Policy: 1, Revision: 4,
	}) {
		t.Fatalf("ApprovalRecord() after the second restore = %+v/%v, want the approval", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{Resources: 2, Rules: 1, Policy: 1, Revision: 7}) {
		t.Fatalf("Summary() after the second restore = %+v, want the snapshot shape", got)
	}
	if got := fresh.Stats().Restores; got != 2 {
		t.Fatalf("Stats().Restores = %d, want two restores", got)
	}
	if got := fresh.Stats().Compacts; got != 2 {
		t.Fatalf("Stats().Compacts = %d, want two compactions", got)
	}
	queue := impl.ResourceSpec{Address: "aws_sqs_queue.jobs", Kind: "aws_sqs_queue", Owner: "team"}
	report := planApply(t, fresh, "plan-b", []impl.ResourceSpec{testBucketSpec(), testDatabaseSpec(), queue})
	report.Scanned = 0
	if report != (impl.PlanReport{Name: "plan-b", Resources: 3, Added: 1, Revision: 8}) {
		t.Fatalf("PlanApply(plan-b) after the second restore = %+v, want one added resource", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelExemptionsOnDistinctResources(t *testing.T) {
	gate := impl.NewIaCPlanPolicyGate(impl.Config{
		MaxResources:    8,
		MaxDependencies: 8,
		MaxRules:        4,
		MaxExemptions:   8,
		MaxScan:         32,
	})
	importPolicy(t, gate, []impl.RuleSpec{testPublicRule()})
	addresses := []string{"r.a", "r.b", "r.c", "r.d", "r.e", "r.f"}
	specs := make([]impl.ResourceSpec, 0, len(addresses))
	for _, address := range addresses {
		specs = append(specs, impl.ResourceSpec{Address: address, Kind: "kind", Public: true, Owner: "team"})
	}
	planApply(t, gate, "plan-a", specs)
	var wg sync.WaitGroup
	failures := make(chan error, len(addresses))
	for _, address := range addresses {
		wg.Add(1)
		go func(address string) {
			defer wg.Done()
			if _, err := gate.Exempt("deny-public", address, "bulk approval"); err != nil {
				failures <- err
			}
		}(address)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Exempt: %v", err)
	}
	if got := len(gate.Exemptions()); got != len(addresses) {
		t.Fatalf("len(Exemptions()) = %d, want %d", got, len(addresses))
	}
	stats := gate.Stats()
	if stats.Policies != 1 || stats.PlanApplies != 1 || stats.Exemptions != 6 ||
		stats.Resources != 6 || stats.Rejected != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want six parallel exemptions over distinct resources", stats)
	}
	if err := gate.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the plan policy gate.
var (
	ErrConfig              = errors.New("invalid gate config")
	ErrArgument            = errors.New("invalid gate argument")
	ErrUnknownResource     = errors.New("unknown resource")
	ErrDuplicateResource   = errors.New("resource already in the plan")
	ErrResourceLimit       = errors.New("resource graph full")
	ErrUnknownDependency   = errors.New("unknown dependency")
	ErrDuplicateDependency = errors.New("dependency already declared")
	ErrDependencyLimit     = errors.New("dependency graph full")
	ErrUnknownRule         = errors.New("unknown policy rule")
	ErrDuplicateRule       = errors.New("policy rule already declared")
	ErrRuleLimit           = errors.New("policy rule table full")
	ErrUnknownExemption    = errors.New("unknown exemption")
	ErrDuplicateExemption  = errors.New("exemption already granted")
	ErrExemptionLimit      = errors.New("exemption table full")
	ErrAttribute           = errors.New("unknown resource attribute")
	ErrNoPlan              = errors.New("plan has not been applied")
	ErrNoEvaluation        = errors.New("plan has not been evaluated")
	ErrDenied              = errors.New("plan is denied by policy")
	ErrSnapshot            = errors.New("malformed gate snapshot")
	ErrInvariant           = errors.New("gate invariant violated")
)

// Verdict is the overall outcome of one plan evaluation.
type Verdict string

// Verdicts an evaluation or approval may carry.
const (
	VerdictAllow Verdict = "allow"
	VerdictDeny  Verdict = "deny"
)

// Config bounds one plan policy gate. Every bound must be positive.
type Config struct {
	MaxResources    int // resources one plan may hold
	MaxDependencies int // dependency edges the graph may hold
	MaxRules        int // policy rules the gate may hold
	MaxExemptions   int // exemptions the gate may hold
	MaxScan         int // entries one operation may inspect
}

// RuleSpec declares one policy rule: a resource whose named attribute equals
// the forbidden value either denies or warns.
type RuleSpec struct {
	Name      string
	Attribute string
	Forbidden string
	Deny      bool
}

// RuleView reports one policy rule and the findings it produced.
type RuleView struct {
	Name      string
	Attribute string
	Forbidden string
	Deny      bool
	Policy    uint64
	Triggers  int
	Revision  uint64
}

// ResourceSpec declares one planned or current resource.
type ResourceSpec struct {
	Address   string
	Kind      string
	Public    bool
	Encrypted bool
	Owner     string
}

// ResourceView reports one resource in the plan graph.
type ResourceView struct {
	Address   string
	Kind      string
	Public    bool
	Encrypted bool
	Owner     string
	Revision  uint64
}

// PolicyReport describes one accepted policy import.
type PolicyReport struct {
	Version  uint64
	Rules    int
	Scanned  int
	Revision uint64
}

// PlanReport describes one accepted plan application.
type PlanReport struct {
	Name         string
	Resources    int
	Dependencies int
	Added        int
	Updated      int
	Removed      int
	Scanned      int
	Revision     uint64
}

// StateReport describes one accepted state application.
type StateReport struct {
	Resources int
	Added     int
	Updated   int
	Removed   int
	Scanned   int
	Revision  uint64
}

// DiffReport describes one comparison of the plan against the current state.
type DiffReport struct {
	Plan     string
	Added    int
	Removed  int
	Changed  int
	Scanned  int
	Revision uint64
}

// ExemptionView reports one granted exemption.
type ExemptionView struct {
	Rule     string
	Address  string
	Reason   string
	Policy   uint64
	Revision uint64
}

// EvaluationReport describes one accepted plan evaluation.
type EvaluationReport struct {
	Plan     string
	Policy   uint64
	Allowed  int
	Denied   int
	Warned   int
	Exempted int
	Verdict  Verdict
	Scanned  int
	Revision uint64
}

// Approval is the recorded approval of one plan.
type Approval struct {
	Plan     string
	Verdict  Verdict
	Policy   uint64
	Findings int
	Revision uint64
}

// CompactReport describes one graph compaction.
type CompactReport struct {
	Scanned   int
	Compacted int
	Kept      int
	Revision  uint64
}

// Summary reports the shape of the gate.
type Summary struct {
	Resources    int
	Dependencies int
	Rules        int
	Exemptions   int
	Findings     int
	Policy       uint64
	Revision     uint64
}

// Stats counts the activity of one gate.
type Stats struct {
	PlanApplies  int64
	StateApplies int64
	Policies     int64
	Evaluations  int64
	Approvals    int64
	Exemptions   int64
	Revoked      int64
	Compacts     int64
	Diffs        int64
	Restores     int64
	Rejected     int64
	Added        int64
	Updated      int64
	Removed      int64
	Findings     int64
	Resources    int
	Dependencies int
	Rules        int
	Exempted     int
	Scanned      int
	Revision     uint64
}

// resourceRow is one resource and its attributes.
type resourceRow struct {
	address   string
	kind      string
	public    bool
	encrypted bool
	owner     string
	revision  uint64
}

// gateRule is one policy rule.
type gateRule struct {
	name      string
	attribute string
	forbidden string
	deny      bool
	triggers  int
	revision  uint64
}

// IaCPlanPolicyGate arbitrates the resource graph and the policy gate. The
// graph side keeps the planned resources with their attributes, the declared
// dependency edges and the current state the plan is diffed against; the policy
// side keeps the rule table, the policy version, the exemptions and the
// evaluation and approval of the current plan. Both subsystems share one
// resource cap, one dependency cap, one revision and one set of counters.
type IaCPlanPolicyGate struct {
	cfg Config

	mu            sync.Mutex
	revision      uint64
	policy        uint64
	planName      string
	plan          map[string]*resourceRow
	state         map[string]*resourceRow
	edges         map[string]map[string]struct{}
	rules         map[string]*gateRule
	exemptions    map[string]ExemptionView
	evaluation    EvaluationReport
	hasEvaluation bool
	approval      Approval
	hasApproval   bool
	lastPlan      PlanReport
	lastDiff      DiffReport
	lastCompact   CompactReport
	stats         Stats
}

// NewIaCPlanPolicyGate builds a usable, empty gate with the given bounds.
func NewIaCPlanPolicyGate(cfg Config) *IaCPlanPolicyGate {
	return &IaCPlanPolicyGate{
		cfg:        cfg,
		plan:       make(map[string]*resourceRow),
		state:      make(map[string]*resourceRow),
		edges:      make(map[string]map[string]struct{}),
		rules:      make(map[string]*gateRule),
		exemptions: make(map[string]ExemptionView),
	}
}

// Config returns the bounds the gate was built with.
func (g *IaCPlanPolicyGate) Config() Config {
	return g.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the resources, dependencies, rules or
// exemptions the gate already holds.
func (g *IaCPlanPolicyGate) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision.
func (g *IaCPlanPolicyGate) Generation() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.revision
}

// PolicyVersion reports the version of the policy table in force.
func (g *IaCPlanPolicyGate) PolicyVersion() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.policy
}

// ImportPolicy replaces the whole rule table and advances the policy version.
// Every rule needs a unique name, a known attribute and a forbidden value.
// Exemptions granted under an older rule that no longer means the same thing
// must not keep suppressing findings.
func (g *IaCPlanPolicyGate) ImportPolicy(specs []RuleSpec) (PolicyReport, error) {
	return PolicyReport{}, errNotImplemented
}

// Rules lists the policy rules in ascending name order.
func (g *IaCPlanPolicyGate) Rules() []RuleView {
	g.mu.Lock()
	defer g.mu.Unlock()
	return nil
}

// Rule reports one policy rule.
func (g *IaCPlanPolicyGate) Rule(name string) (RuleView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return RuleView{}, false
}

// Exempt grants one exemption for one rule on one planned resource. The rule
// and the resource must exist, the pair must be unused and the table must have
// room.
func (g *IaCPlanPolicyGate) Exempt(rule, address, reason string) (ExemptionView, error) {
	return ExemptionView{}, errNotImplemented
}

// RevokeExemption removes one granted exemption.
func (g *IaCPlanPolicyGate) RevokeExemption(rule, address string) error {
	return errNotImplemented
}

// Exemptions lists the granted exemptions in ascending rule and address order.
func (g *IaCPlanPolicyGate) Exemptions() []ExemptionView {
	g.mu.Lock()
	defer g.mu.Unlock()
	return nil
}

// PlanApply replaces the planned resource graph. The plan name and the
// resources must be non-empty, addresses must be unique and the resource cap
// must hold. Any evaluation or approval retained for the previous graph must
// stop being reusable.
func (g *IaCPlanPolicyGate) PlanApply(name string, specs []ResourceSpec) (PlanReport, error) {
	return PlanReport{}, errNotImplemented
}

// StateApply replaces the current state the plan is diffed against.
func (g *IaCPlanPolicyGate) StateApply(specs []ResourceSpec) (StateReport, error) {
	return StateReport{}, errNotImplemented
}

// PlanDiff compares the planned resources against the current state.
func (g *IaCPlanPolicyGate) PlanDiff() (DiffReport, error) {
	return DiffReport{}, errNotImplemented
}

// UpdateResourceAttribute rewrites one attribute of one planned resource. The
// attribute must be public, encrypted or owner and the value must parse for the
// attribute. The change is a normal revision of the plan and any retained
// evaluation must be recomputed before it can be reused.
func (g *IaCPlanPolicyGate) UpdateResourceAttribute(address, key, value string) (ResourceView, error) {
	return ResourceView{}, errNotImplemented
}

// AddDependency declares one edge between two planned resources.
func (g *IaCPlanPolicyGate) AddDependency(from, to string) error {
	return errNotImplemented
}

// RemoveDependency drops one declared edge.
func (g *IaCPlanPolicyGate) RemoveDependency(from, to string) error {
	return errNotImplemented
}

// Dependencies lists the targets of one resource in ascending order.
func (g *IaCPlanPolicyGate) Dependencies(address string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return nil
}

// Resource reports one planned resource.
func (g *IaCPlanPolicyGate) Resource(address string) (ResourceView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return ResourceView{}, false
}

// Resources lists the planned resources in ascending address order.
func (g *IaCPlanPolicyGate) Resources() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return nil
}

// EvaluatePlan evaluates the current plan against the policy in force,
// honouring the granted exemptions, and retains the report for approval. The
// report must be recomputed whenever the resource graph or the policy version
// changes.
func (g *IaCPlanPolicyGate) EvaluatePlan() (EvaluationReport, error) {
	return EvaluationReport{}, errNotImplemented
}

// ApprovePlan records the approval of the current plan. The plan must carry an
// evaluation made under the policy in force and that evaluation must not deny.
func (g *IaCPlanPolicyGate) ApprovePlan() (Approval, error) {
	return Approval{}, errNotImplemented
}

// ApprovalRecord reports the recorded approval of the current plan.
func (g *IaCPlanPolicyGate) ApprovalRecord() (Approval, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return Approval{}, false
}

// CompactGraph rebuilds the dependency index and reports how much of the graph
// was compacted. The planned resources, their attributes and the plan revision
// must survive compaction unchanged.
func (g *IaCPlanPolicyGate) CompactGraph() (CompactReport, error) {
	return CompactReport{}, errNotImplemented
}

// Snapshot exports the gate as opaque bytes.
func (g *IaCPlanPolicyGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate with one exported earlier. The bounds, the
// policy version and rule table, the exemptions, the planned graph, the current
// state, the recorded evaluation and approval, the revision and the counters
// are restored together; a malformed payload is rejected atomically.
func (g *IaCPlanPolicyGate) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the gate.
func (g *IaCPlanPolicyGate) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the gate.
func (g *IaCPlanPolicyGate) Summary() Summary {
	g.mu.Lock()
	defer g.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the gate.
func (g *IaCPlanPolicyGate) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return Stats{}
}

// LastPlan reports the most recent accepted plan application.
func (g *IaCPlanPolicyGate) LastPlan() PlanReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return PlanReport{}
}

// LastDiff reports the most recent plan diff.
func (g *IaCPlanPolicyGate) LastDiff() DiffReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return DiffReport{}
}

// LastEvaluation reports the most recent accepted evaluation.
func (g *IaCPlanPolicyGate) LastEvaluation() EvaluationReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return EvaluationReport{}
}

// LastCompact reports the most recent graph compaction.
func (g *IaCPlanPolicyGate) LastCompact() CompactReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return CompactReport{}
}

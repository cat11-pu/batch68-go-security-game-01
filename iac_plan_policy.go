package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
)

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

const (
	attrPublic    = "public"
	attrEncrypted = "encrypted"
	attrOwner     = "owner"

	snapshotPrefix  = "iac-plan-policy-snapshot-v1\n"
	snapshotVersion = 1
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
	address    string
	kind       string
	public     bool
	viewPublic bool
	encrypted  bool
	owner      string
	revision   uint64
}

// gateRule is one policy rule.
type gateRule struct {
	id            int
	name          string
	attribute     string
	forbidden     string
	forbiddenBool bool
	deny          bool
	triggers      int
	revision      uint64
}

type exemptionKey struct {
	rule    string
	address string
}

type edgeKey struct {
	from string
	to   string
}

// IaCPlanPolicyGate arbitrates the resource graph and the policy gate. The
// graph side keeps the planned resources with their attributes, the declared
// dependency edges and the current state the plan is diffed against; the policy
// side keeps the rule table, the policy version, the exemptions and the
// evaluation and approval of the current plan. Both subsystems share one
// resource cap, one dependency cap, one revision and one set of counters.
type IaCPlanPolicyGate struct {
	cfg Config

	mu               sync.Mutex
	revision         uint64
	policy           uint64
	planName         string
	plan             map[string]*resourceRow
	state            map[string]*resourceRow
	edges            map[string][]string
	edgeIndex        map[edgeKey]int
	edgeTotal        int
	edgeDeletes      int
	dirtyEdges       map[string]struct{}
	rules            map[string]*gateRule
	rulesByID        []*gateRule
	rulesByPublic    map[bool][]*gateRule
	rulesByEncrypted map[bool][]*gateRule
	rulesByOwner     map[string][]*gateRule
	exemptions       map[exemptionKey]ExemptionView
	exemptMasks      map[string][]uint64
	evaluation       EvaluationReport
	hasEvaluation    bool
	evalPlanEpoch    uint64
	evalExemptEpoch  uint64
	planEpoch        uint64
	exemptEpoch      uint64
	approval         Approval
	hasApproval      bool
	lastPlan         PlanReport
	lastDiff         DiffReport
	lastCompact      CompactReport
	stats            Stats
}

// NewIaCPlanPolicyGate builds a usable, empty gate with the given bounds.
func NewIaCPlanPolicyGate(cfg Config) *IaCPlanPolicyGate {
	return &IaCPlanPolicyGate{
		cfg:              cfg,
		plan:             make(map[string]*resourceRow),
		state:            make(map[string]*resourceRow),
		edges:            make(map[string][]string),
		edgeIndex:        make(map[edgeKey]int),
		dirtyEdges:       make(map[string]struct{}),
		rules:            make(map[string]*gateRule),
		rulesByID:        nil,
		rulesByPublic:    make(map[bool][]*gateRule),
		rulesByEncrypted: make(map[bool][]*gateRule),
		rulesByOwner:     make(map[string][]*gateRule),
		exemptions:       make(map[exemptionKey]ExemptionView),
		exemptMasks:      make(map[string][]uint64),
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxResources > 0 &&
		cfg.MaxDependencies > 0 &&
		cfg.MaxRules > 0 &&
		cfg.MaxExemptions > 0 &&
		cfg.MaxScan > 0
}

func isKnownAttribute(attribute string) bool {
	return attribute == attrPublic || attribute == attrEncrypted || attribute == attrOwner
}

func parseBoolAttribute(value string) (bool, error) {
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, ErrArgument
	}
	return parsed, nil
}

func clampScan(entries, limit int) int {
	if entries < 0 {
		return 0
	}
	if limit > 0 && entries > limit {
		return limit
	}
	return entries
}

func (g *IaCPlanPolicyGate) rejectLocked(err error) error {
	g.stats.Rejected++
	return err
}

func (g *IaCPlanPolicyGate) refreshStatsLocked() {
	g.stats.Resources = len(g.plan)
	g.stats.Dependencies = g.edgeCountLocked()
	g.stats.Rules = len(g.rules)
	g.stats.Exemptions = int64(len(g.exemptions))
	g.stats.Revision = g.revision
}

func (g *IaCPlanPolicyGate) edgeCountLocked() int {
	return g.edgeTotal
}

func (g *IaCPlanPolicyGate) clearEvaluationLocked() {
	g.evaluation = EvaluationReport{}
	g.hasEvaluation = false
	g.evalPlanEpoch = 0
	g.evalExemptEpoch = 0
	for _, rule := range g.rules {
		rule.triggers = 0
	}
}

func (g *IaCPlanPolicyGate) invalidateApprovalLocked() {
	g.approval = Approval{}
	g.hasApproval = false
}

func (g *IaCPlanPolicyGate) planHasResourceLocked(address string) bool {
	_, ok := g.plan[address]
	return ok
}

type evaluationAccumulator struct {
	findings int
	exempted int
	denied   bool
	warned   bool
}

type evaluationCounts struct {
	allowed  int
	denied   int
	warned   int
	exempted int
	findings int
}

func (g *IaCPlanPolicyGate) applyRuleBucket(rules []*gateRule, mask []uint64, acc *evaluationAccumulator) {
	if mask == nil {
		for _, rule := range rules {
			rule.triggers++
			acc.findings++
			if rule.deny {
				acc.denied = true
			} else {
				acc.warned = true
			}
		}
		return
	}
	for _, rule := range rules {
		rule.triggers++
		acc.findings++
		if maskHas(mask, rule.id) {
			acc.exempted++
			continue
		}
		if rule.deny {
			acc.denied = true
		} else {
			acc.warned = true
		}
	}
}

func (g *IaCPlanPolicyGate) computedEvaluationLocked() (evaluationCounts, []int) {
	counts := evaluationCounts{}
	triggers := make([]int, len(g.rulesByID))
	for _, row := range g.plan {
		mask := g.exemptMasks[row.address]
		denied := false
		warned := false
		for _, bucket := range [3][]*gateRule{
			g.rulesByPublic[row.public],
			g.rulesByEncrypted[row.encrypted],
			g.rulesByOwner[row.owner],
		} {
			for _, rule := range bucket {
				triggers[rule.id]++
				counts.findings++
				if maskHas(mask, rule.id) {
					counts.exempted++
					continue
				}
				if rule.deny {
					denied = true
				} else {
					warned = true
				}
			}
		}
		if denied {
			counts.denied++
		} else {
			counts.allowed++
		}
		if warned {
			counts.warned++
		}
	}
	return counts, triggers
}

func buildRuleIndexes(rules map[string]*gateRule) (map[bool][]*gateRule, map[bool][]*gateRule, map[string][]*gateRule) {
	byPublic := make(map[bool][]*gateRule)
	byEncrypted := make(map[bool][]*gateRule)
	byOwner := make(map[string][]*gateRule)
	for _, rule := range rules {
		switch rule.attribute {
		case attrPublic:
			byPublic[rule.forbiddenBool] = append(byPublic[rule.forbiddenBool], rule)
		case attrEncrypted:
			byEncrypted[rule.forbiddenBool] = append(byEncrypted[rule.forbiddenBool], rule)
		case attrOwner:
			byOwner[rule.forbidden] = append(byOwner[rule.forbidden], rule)
		}
	}
	return byPublic, byEncrypted, byOwner
}

func assignRuleIDs(rules map[string]*gateRule) []*gateRule {
	names := sortedRuleNames(rules)
	byID := make([]*gateRule, len(names))
	for id, name := range names {
		rule := rules[name]
		rule.id = id
		byID[id] = rule
	}
	return byID
}

func (g *IaCPlanPolicyGate) rebuildExemptMasksLocked() {
	wordCount := (len(g.rulesByID) + 63) / 64
	masks := make(map[string][]uint64)
	if wordCount == 0 {
		g.exemptMasks = masks
		return
	}
	for key := range g.exemptions {
		rule, ok := g.rules[key.rule]
		if !ok {
			continue
		}
		mask := masks[key.address]
		if mask == nil {
			mask = make([]uint64, wordCount)
			masks[key.address] = mask
		}
		mask[rule.id>>6] |= uint64(1) << uint(rule.id&63)
	}
	g.exemptMasks = masks
}

func maskHas(mask []uint64, id int) bool {
	word := id >> 6
	return word < len(mask) && mask[word]&(uint64(1)<<uint(id&63)) != 0
}

func resourceMatchesSpec(row *resourceRow, spec ResourceSpec) bool {
	return row.address == spec.Address &&
		row.kind == spec.Kind &&
		row.public == spec.Public &&
		row.encrypted == spec.Encrypted &&
		row.owner == spec.Owner
}

func viewOfResource(row *resourceRow) ResourceView {
	return ResourceView{
		Address:   row.address,
		Kind:      row.kind,
		Public:    row.viewPublic,
		Encrypted: row.encrypted,
		Owner:     row.owner,
		Revision:  row.revision,
	}
}

// Config returns the bounds the gate was built with.
func (g *IaCPlanPolicyGate) Config() Config {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the resources, dependencies, rules or
// exemptions the gate already holds.
func (g *IaCPlanPolicyGate) Configure(cfg Config) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(cfg) ||
		len(g.plan) > cfg.MaxResources ||
		len(g.state) > cfg.MaxResources ||
		g.edgeCountLocked() > cfg.MaxDependencies ||
		len(g.rules) > cfg.MaxRules ||
		len(g.exemptions) > cfg.MaxExemptions {
		return g.rejectLocked(ErrConfig)
	}
	g.cfg = cfg
	return nil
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
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return PolicyReport{}, g.rejectLocked(ErrConfig)
	}
	if len(specs) == 0 {
		return PolicyReport{}, g.rejectLocked(ErrArgument)
	}
	if len(specs) > g.cfg.MaxRules {
		return PolicyReport{}, g.rejectLocked(ErrRuleLimit)
	}

	nextRules := make(map[string]*gateRule, len(specs))
	for _, spec := range specs {
		if spec.Name == "" || spec.Forbidden == "" || !isKnownAttribute(spec.Attribute) {
			return PolicyReport{}, g.rejectLocked(ErrArgument)
		}
		if _, exists := nextRules[spec.Name]; exists {
			return PolicyReport{}, g.rejectLocked(ErrDuplicateRule)
		}
		rule := &gateRule{
			name:      spec.Name,
			attribute: spec.Attribute,
			forbidden: spec.Forbidden,
			deny:      spec.Deny,
		}
		if spec.Attribute == attrPublic || spec.Attribute == attrEncrypted {
			parsed, err := parseBoolAttribute(spec.Forbidden)
			if err != nil {
				return PolicyReport{}, g.rejectLocked(ErrArgument)
			}
			rule.forbiddenBool = parsed
		}
		nextRules[spec.Name] = rule
	}

	g.revision++
	g.policy++
	opRevision := g.revision
	for _, rule := range nextRules {
		rule.revision = opRevision
	}
	g.rules = nextRules
	g.rulesByID = assignRuleIDs(nextRules)
	g.rulesByPublic, g.rulesByEncrypted, g.rulesByOwner = buildRuleIndexes(nextRules)
	g.exemptions = make(map[exemptionKey]ExemptionView)
	g.exemptMasks = make(map[string][]uint64)
	g.stats.Exempted = 0
	g.exemptEpoch++
	g.planEpoch++
	g.clearEvaluationLocked()
	g.invalidateApprovalLocked()

	scanned := clampScan(len(specs), g.cfg.MaxScan)
	g.stats.Policies++
	g.stats.Scanned = scanned
	g.refreshStatsLocked()
	return PolicyReport{
		Version:  g.policy,
		Rules:    len(g.rules),
		Scanned:  scanned,
		Revision: g.revision,
	}, nil
}

// Rules lists the policy rules in ascending name order.
func (g *IaCPlanPolicyGate) Rules() []RuleView {
	g.mu.Lock()
	defer g.mu.Unlock()
	names := make([]string, 0, len(g.rules))
	for name := range g.rules {
		names = append(names, name)
	}
	sort.Strings(names)
	views := make([]RuleView, 0, len(names))
	for _, name := range names {
		rule := g.rules[name]
		views = append(views, RuleView{
			Name:      rule.name,
			Attribute: rule.attribute,
			Forbidden: rule.forbidden,
			Deny:      rule.deny,
			Policy:    g.policy,
			Triggers:  rule.triggers,
			Revision:  rule.revision,
		})
	}
	return views
}

// Rule reports one policy rule.
func (g *IaCPlanPolicyGate) Rule(name string) (RuleView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rule, ok := g.rules[name]
	if !ok {
		return RuleView{}, false
	}
	return RuleView{
		Name:      rule.name,
		Attribute: rule.attribute,
		Forbidden: rule.forbidden,
		Deny:      rule.deny,
		Policy:    g.policy,
		Triggers:  rule.triggers,
		Revision:  rule.revision,
	}, true
}

// Exempt grants one exemption for one rule on one planned resource. The rule
// and the resource must exist, the pair must be unused and the table must have
// room.
func (g *IaCPlanPolicyGate) Exempt(rule, address, reason string) (ExemptionView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return ExemptionView{}, g.rejectLocked(ErrConfig)
	}
	if rule == "" || address == "" || reason == "" {
		return ExemptionView{}, g.rejectLocked(ErrArgument)
	}
	if _, ok := g.rules[rule]; !ok {
		return ExemptionView{}, g.rejectLocked(ErrUnknownRule)
	}
	if !g.planHasResourceLocked(address) {
		return ExemptionView{}, g.rejectLocked(ErrUnknownResource)
	}
	key := exemptionKey{rule: rule, address: address}
	if _, exists := g.exemptions[key]; exists {
		return ExemptionView{}, g.rejectLocked(ErrDuplicateExemption)
	}
	if len(g.exemptions) >= g.cfg.MaxExemptions {
		return ExemptionView{}, g.rejectLocked(ErrExemptionLimit)
	}

	g.revision++
	view := ExemptionView{
		Rule:     rule,
		Address:  address,
		Reason:   reason,
		Policy:   g.policy,
		Revision: g.revision,
	}
	g.exemptions[key] = view
	mask := g.exemptMasks[address]
	if mask == nil {
		mask = make([]uint64, (len(g.rulesByID)+63)/64)
		g.exemptMasks[address] = mask
	}
	ruleRow := g.rules[rule]
	mask[ruleRow.id>>6] |= uint64(1) << uint(ruleRow.id&63)
	g.exemptEpoch++
	g.clearEvaluationLocked()
	g.invalidateApprovalLocked()
	g.stats.Scanned = clampScan(1, g.cfg.MaxScan)
	g.stats.Exempted = len(g.exemptions)
	g.refreshStatsLocked()
	return view, nil
}

// RevokeExemption removes one granted exemption.
func (g *IaCPlanPolicyGate) RevokeExemption(rule, address string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return g.rejectLocked(ErrConfig)
	}
	if rule == "" || address == "" {
		return g.rejectLocked(ErrArgument)
	}
	key := exemptionKey{rule: rule, address: address}
	if _, exists := g.exemptions[key]; !exists {
		return g.rejectLocked(ErrUnknownExemption)
	}
	delete(g.exemptions, key)
	if mask := g.exemptMasks[address]; mask != nil && len(mask) > 0 {
		ruleRow := g.rules[rule]
		word := ruleRow.id >> 6
		mask[word] &^= uint64(1) << uint(ruleRow.id&63)
		nonZero := false
		for _, bits := range mask {
			if bits != 0 {
				nonZero = true
				break
			}
		}
		if !nonZero {
			delete(g.exemptMasks, address)
		}
	}
	g.revision++
	g.exemptEpoch++
	g.clearEvaluationLocked()
	g.invalidateApprovalLocked()
	g.stats.Revoked++
	g.stats.Scanned = clampScan(1, g.cfg.MaxScan)
	g.stats.Exempted = len(g.exemptions)
	g.refreshStatsLocked()
	return nil
}

// Exemptions lists the granted exemptions in ascending rule and address order.
func (g *IaCPlanPolicyGate) Exemptions() []ExemptionView {
	g.mu.Lock()
	defer g.mu.Unlock()
	views := make([]ExemptionView, 0, len(g.exemptions))
	for _, view := range g.exemptions {
		views = append(views, view)
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Rule != views[j].Rule {
			return views[i].Rule < views[j].Rule
		}
		return views[i].Address < views[j].Address
	})
	return views
}

// PlanApply replaces the planned resource graph. The plan name and the
// resources must be non-empty, addresses must be unique and the resource cap
// must hold. Any evaluation or approval retained for the previous graph must
// stop being reusable.
func (g *IaCPlanPolicyGate) PlanApply(name string, specs []ResourceSpec) (PlanReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return PlanReport{}, g.rejectLocked(ErrConfig)
	}
	if name == "" || len(specs) == 0 {
		return PlanReport{}, g.rejectLocked(ErrArgument)
	}
	if len(specs) > g.cfg.MaxResources {
		return PlanReport{}, g.rejectLocked(ErrResourceLimit)
	}

	nextPlan := make(map[string]*resourceRow, len(specs))
	for _, spec := range specs {
		if spec.Address == "" || spec.Kind == "" {
			return PlanReport{}, g.rejectLocked(ErrArgument)
		}
		if _, exists := nextPlan[spec.Address]; exists {
			return PlanReport{}, g.rejectLocked(ErrDuplicateResource)
		}
		nextPlan[spec.Address] = nil
	}

	opRevision := g.revision + 1
	added, updated := 0, 0
	replaced := make(map[string]bool, len(specs))
	for _, spec := range specs {
		old := g.plan[spec.Address]
		if old == nil {
			added++
			replaced[spec.Address] = true
			nextPlan[spec.Address] = &resourceRow{
				address:    spec.Address,
				kind:       spec.Kind,
				public:     spec.Public,
				viewPublic: spec.Public,
				encrypted:  spec.Encrypted,
				owner:      spec.Owner,
				revision:   opRevision,
			}
			continue
		}
		if resourceMatchesSpec(old, spec) {
			nextPlan[spec.Address] = old
			continue
		}
		updated++
		replaced[spec.Address] = true
		nextPlan[spec.Address] = &resourceRow{
			address:    spec.Address,
			kind:       spec.Kind,
			public:     spec.Public,
			viewPublic: old.viewPublic,
			encrypted:  spec.Encrypted,
			owner:      spec.Owner,
			revision:   opRevision,
		}
	}
	removed := 0
	for address := range g.plan {
		if _, ok := nextPlan[address]; !ok {
			removed++
			replaced[address] = true
		}
	}

	nextEdges := make(map[string][]string)
	nextEdgeIndex := make(map[edgeKey]int)
	nextEdgeTotal := 0
	for from, targets := range g.edges {
		if _, ok := nextPlan[from]; !ok {
			continue
		}
		for _, to := range targets {
			if _, ok := nextPlan[to]; !ok {
				continue
			}
			key := edgeKey{from: from, to: to}
			nextEdges[from] = append(nextEdges[from], to)
			nextEdgeIndex[key] = len(nextEdges[from]) - 1
			nextEdgeTotal++
		}
	}

	nextExemptions := make(map[exemptionKey]ExemptionView, len(g.exemptions))
	exemptionsChanged := false
	for key, view := range g.exemptions {
		row, ok := nextPlan[key.address]
		if !ok || replaced[key.address] {
			exemptionsChanged = true
			continue
		}
		if row == nil {
			exemptionsChanged = true
			continue
		}
		nextExemptions[key] = view
	}

	g.revision = opRevision
	g.planName = name
	g.plan = nextPlan
	g.edges = nextEdges
	g.edgeIndex = nextEdgeIndex
	g.edgeTotal = nextEdgeTotal
	g.edgeDeletes = 0
	g.dirtyEdges = make(map[string]struct{})
	for from := range nextEdges {
		g.dirtyEdges[from] = struct{}{}
	}
	g.exemptions = nextExemptions
	if exemptionsChanged {
		g.exemptEpoch++
	}
	g.rebuildExemptMasksLocked()
	g.stats.Exempted = len(g.exemptions)
	g.planEpoch++
	g.clearEvaluationLocked()
	g.invalidateApprovalLocked()

	scanned := clampScan(len(nextPlan)+removed, g.cfg.MaxScan)
	g.stats.PlanApplies++
	g.stats.Added += int64(added)
	g.stats.Updated += int64(updated)
	g.stats.Removed += int64(removed)
	g.stats.Scanned = scanned
	g.refreshStatsLocked()
	report := PlanReport{
		Name:         name,
		Resources:    len(nextPlan),
		Dependencies: len(g.edges),
		Added:        added,
		Updated:      updated,
		Removed:      removed,
		Scanned:      scanned,
		Revision:     g.revision,
	}
	report.Dependencies = g.edgeCountLocked()
	g.lastPlan = report
	return report, nil
}

// StateApply replaces the current state the plan is diffed against.
func (g *IaCPlanPolicyGate) StateApply(specs []ResourceSpec) (StateReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return StateReport{}, g.rejectLocked(ErrConfig)
	}
	if len(specs) > g.cfg.MaxResources {
		return StateReport{}, g.rejectLocked(ErrResourceLimit)
	}

	nextState := make(map[string]*resourceRow, len(specs))
	for _, spec := range specs {
		if spec.Address == "" || spec.Kind == "" {
			return StateReport{}, g.rejectLocked(ErrArgument)
		}
		if _, exists := nextState[spec.Address]; exists {
			return StateReport{}, g.rejectLocked(ErrDuplicateResource)
		}
		nextState[spec.Address] = nil
	}

	opRevision := g.revision + 1
	added, updated := 0, 0
	for _, spec := range specs {
		old := g.state[spec.Address]
		if old == nil {
			added++
			nextState[spec.Address] = &resourceRow{
				address:    spec.Address,
				kind:       spec.Kind,
				public:     spec.Public,
				viewPublic: spec.Public,
				encrypted:  spec.Encrypted,
				owner:      spec.Owner,
				revision:   opRevision,
			}
			continue
		}
		if resourceMatchesSpec(old, spec) {
			nextState[spec.Address] = old
			continue
		}
		updated++
		nextState[spec.Address] = &resourceRow{
			address:    spec.Address,
			kind:       spec.Kind,
			public:     spec.Public,
			viewPublic: spec.Public,
			encrypted:  spec.Encrypted,
			owner:      spec.Owner,
			revision:   opRevision,
		}
	}
	removed := 0
	for address := range g.state {
		if _, ok := nextState[address]; !ok {
			removed++
		}
	}

	g.revision = opRevision
	g.state = nextState
	scanned := clampScan(len(nextState)+removed, g.cfg.MaxScan)
	g.stats.StateApplies++
	g.stats.Added += int64(added)
	g.stats.Updated += int64(updated)
	g.stats.Removed += int64(removed)
	g.stats.Scanned = scanned
	g.refreshStatsLocked()
	return StateReport{
		Resources: len(nextState),
		Added:     added,
		Updated:   updated,
		Removed:   removed,
		Scanned:   scanned,
		Revision:  g.revision,
	}, nil
}

// PlanDiff compares the planned resources against the current state.
func (g *IaCPlanPolicyGate) PlanDiff() (DiffReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return DiffReport{}, g.rejectLocked(ErrConfig)
	}
	if g.planName == "" {
		return DiffReport{}, g.rejectLocked(ErrNoPlan)
	}
	added, removed, changed := 0, 0, 0
	for address, planRow := range g.plan {
		stateRow, ok := g.state[address]
		if !ok {
			added++
			continue
		}
		if !resourceMatchesRow(planRow, stateRow) {
			changed++
		}
	}
	for address := range g.state {
		if _, ok := g.plan[address]; !ok {
			removed++
		}
	}
	scanned := clampScan(len(g.plan)+removed, g.cfg.MaxScan)
	report := DiffReport{
		Plan:     g.planName,
		Added:    added,
		Removed:  removed,
		Changed:  changed,
		Scanned:  scanned,
		Revision: g.revision,
	}
	g.lastDiff = report
	g.stats.Diffs++
	g.stats.Scanned = scanned
	g.refreshStatsLocked()
	return report, nil
}

func resourceMatchesRow(a, b *resourceRow) bool {
	return a.address == b.address &&
		a.kind == b.kind &&
		a.public == b.public &&
		a.encrypted == b.encrypted &&
		a.owner == b.owner
}

// UpdateResourceAttribute rewrites one attribute of one planned resource. The
// attribute must be public, encrypted or owner and the value must parse for the
// attribute. The change is a normal revision of the plan and any retained
// evaluation must be recomputed before it can be reused.
func (g *IaCPlanPolicyGate) UpdateResourceAttribute(address, key, value string) (ResourceView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return ResourceView{}, g.rejectLocked(ErrConfig)
	}
	if address == "" {
		return ResourceView{}, g.rejectLocked(ErrArgument)
	}
	if !isKnownAttribute(key) {
		return ResourceView{}, g.rejectLocked(ErrAttribute)
	}
	row := g.plan[address]
	if row == nil {
		return ResourceView{}, g.rejectLocked(ErrUnknownResource)
	}

	switch key {
	case attrPublic:
		parsed, err := parseBoolAttribute(value)
		if err != nil {
			return ResourceView{}, g.rejectLocked(err)
		}
		row.public = parsed
		row.viewPublic = parsed
	case attrEncrypted:
		parsed, err := parseBoolAttribute(value)
		if err != nil {
			return ResourceView{}, g.rejectLocked(err)
		}
		row.encrypted = parsed
	case attrOwner:
		row.owner = value
	}
	row.viewPublic = row.public

	g.revision++
	row.revision = g.revision
	for key := range g.exemptions {
		if key.address == address {
			delete(g.exemptions, key)
			g.exemptEpoch++
		}
	}
	delete(g.exemptMasks, address)
	g.stats.Exempted = len(g.exemptions)
	g.planEpoch++
	g.clearEvaluationLocked()
	g.invalidateApprovalLocked()
	g.stats.Updated++
	g.stats.Scanned = clampScan(1, g.cfg.MaxScan)
	g.refreshStatsLocked()
	return viewOfResource(row), nil
}

// AddDependency declares one edge between two planned resources.
func (g *IaCPlanPolicyGate) AddDependency(from, to string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return g.rejectLocked(ErrConfig)
	}
	if from == "" || to == "" || from == to {
		return g.rejectLocked(ErrArgument)
	}
	if !g.planHasResourceLocked(from) || !g.planHasResourceLocked(to) {
		return g.rejectLocked(ErrUnknownResource)
	}
	targets := g.edges[from]
	key := edgeKey{from: from, to: to}
	if _, exists := g.edgeIndex[key]; exists {
		return g.rejectLocked(ErrDuplicateDependency)
	}
	if g.edgeCountLocked() >= g.cfg.MaxDependencies {
		return g.rejectLocked(ErrDependencyLimit)
	}
	g.edges[from] = append(targets, to)
	g.edgeIndex[key] = len(g.edges[from]) - 1
	g.edgeTotal++
	g.dirtyEdges[from] = struct{}{}
	g.revision++
	g.planEpoch++
	g.stats.Scanned = clampScan(2, g.cfg.MaxScan)
	g.refreshStatsLocked()
	return nil
}

// RemoveDependency drops one declared edge.
func (g *IaCPlanPolicyGate) RemoveDependency(from, to string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return g.rejectLocked(ErrConfig)
	}
	if from == "" || to == "" || from == to {
		return g.rejectLocked(ErrArgument)
	}
	if !g.planHasResourceLocked(from) || !g.planHasResourceLocked(to) {
		return g.rejectLocked(ErrUnknownResource)
	}
	targets := g.edges[from]
	key := edgeKey{from: from, to: to}
	position, exists := g.edgeIndex[key]
	if !exists {
		return g.rejectLocked(ErrUnknownDependency)
	}
	last := len(targets) - 1
	if position != last {
		moved := targets[last]
		targets[position] = moved
		g.edgeIndex[edgeKey{from: from, to: moved}] = position
	}
	targets[last] = ""
	g.edges[from] = targets[:last]
	delete(g.edgeIndex, key)
	g.edgeTotal--
	g.edgeDeletes++
	g.dirtyEdges[from] = struct{}{}
	g.revision++
	g.planEpoch++
	g.stats.Scanned = clampScan(2, g.cfg.MaxScan)
	g.refreshStatsLocked()
	return nil
}

// Dependencies lists the targets of one resource in ascending order.
func (g *IaCPlanPolicyGate) Dependencies(address string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	targets := g.edges[address]
	if len(targets) == 0 {
		return nil
	}
	result := append([]string(nil), targets...)
	sort.Strings(result)
	return result
}

// Resource reports one planned resource.
func (g *IaCPlanPolicyGate) Resource(address string) (ResourceView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.plan[address]
	if !ok {
		return ResourceView{}, false
	}
	return viewOfResource(row), true
}

// Resources lists the planned resources in ascending address order.
func (g *IaCPlanPolicyGate) Resources() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	result := make([]string, 0, len(g.plan))
	for address := range g.plan {
		result = append(result, address)
	}
	sort.Strings(result)
	return result
}

// EvaluatePlan evaluates the current plan against the policy in force,
// honouring the granted exemptions, and retains the report for approval. The
// report must be recomputed whenever the resource graph or the policy version
// changes.
func (g *IaCPlanPolicyGate) EvaluatePlan() (EvaluationReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return EvaluationReport{}, g.rejectLocked(ErrConfig)
	}
	if g.planName == "" {
		return EvaluationReport{}, g.rejectLocked(ErrNoPlan)
	}

	for _, rule := range g.rules {
		rule.triggers = 0
	}
	allowed, denied, warned, exempted, findings := 0, 0, 0, 0, 0
	for _, row := range g.plan {
		acc := evaluationAccumulator{}
		mask := g.exemptMasks[row.address]
		g.applyRuleBucket(g.rulesByPublic[row.public], mask, &acc)
		g.applyRuleBucket(g.rulesByEncrypted[row.encrypted], mask, &acc)
		g.applyRuleBucket(g.rulesByOwner[row.owner], mask, &acc)
		findings += acc.findings
		exempted += acc.exempted
		if acc.denied {
			denied++
		} else {
			allowed++
		}
		if acc.warned {
			warned++
		}
	}
	for _, row := range g.plan {
		row.viewPublic = row.public
	}

	g.revision++
	scanned := clampScan(len(g.plan), g.cfg.MaxScan)
	verdict := VerdictAllow
	if denied > 0 {
		verdict = VerdictDeny
	}
	report := EvaluationReport{
		Plan:     g.planName,
		Policy:   g.policy,
		Allowed:  allowed,
		Denied:   denied,
		Warned:   warned,
		Exempted: exempted,
		Verdict:  verdict,
		Scanned:  scanned,
		Revision: g.revision,
	}
	g.evaluation = report
	g.hasEvaluation = true
	g.evalPlanEpoch = g.planEpoch
	g.evalExemptEpoch = g.exemptEpoch
	g.invalidateApprovalLocked()
	g.stats.Evaluations++
	g.stats.Findings += int64(findings)
	g.stats.Scanned = scanned
	g.stats.Exempted = exempted
	g.refreshStatsLocked()
	return report, nil
}

func (g *IaCPlanPolicyGate) currentFindingsLocked() int {
	findings := 0
	for _, rule := range g.rules {
		findings += rule.triggers
	}
	if g.hasEvaluation {
		findings -= g.evaluation.Exempted
	}
	if findings < 0 {
		return 0
	}
	return findings
}

// ApprovePlan records the approval of the current plan. The plan must carry an
// evaluation made under the policy in force and that evaluation must not deny.
func (g *IaCPlanPolicyGate) ApprovePlan() (Approval, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return Approval{}, g.rejectLocked(ErrConfig)
	}
	if !g.hasEvaluation ||
		g.evaluation.Plan != g.planName ||
		g.evaluation.Policy != g.policy ||
		g.evalPlanEpoch != g.planEpoch ||
		g.evalExemptEpoch != g.exemptEpoch {
		return Approval{}, g.rejectLocked(ErrNoEvaluation)
	}
	if g.planName == "" {
		return Approval{}, g.rejectLocked(ErrNoPlan)
	}
	if g.evaluation.Verdict == VerdictDeny {
		return Approval{}, g.rejectLocked(ErrDenied)
	}
	g.revision++
	approval := Approval{
		Plan:     g.planName,
		Verdict:  g.evaluation.Verdict,
		Policy:   g.policy,
		Findings: g.currentFindingsLocked(),
		Revision: g.revision,
	}
	g.approval = approval
	g.hasApproval = true
	g.stats.Approvals++
	g.refreshStatsLocked()
	return approval, nil
}

// ApprovalRecord reports the recorded approval of the current plan.
func (g *IaCPlanPolicyGate) ApprovalRecord() (Approval, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.hasApproval {
		return Approval{}, false
	}
	return g.approval, true
}

// CompactGraph rebuilds the dependency index and reports how much of the graph
// was compacted. The planned resources, their attributes and the plan revision
// must survive compaction unchanged.
func (g *IaCPlanPolicyGate) CompactGraph() (CompactReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return CompactReport{}, g.rejectLocked(ErrConfig)
	}
	for from := range g.dirtyEdges {
		targets, ok := g.edges[from]
		if !ok {
			continue
		}
		if len(targets) == 0 {
			delete(g.edges, from)
			continue
		}
		compact := make([]string, len(targets))
		copy(compact, targets)
		g.edges[from] = compact
	}
	g.dirtyEdges = make(map[string]struct{})
	if g.edgeDeletes > 0 {
		index := make(map[edgeKey]int, g.edgeTotal)
		for from, targets := range g.edges {
			for position, to := range targets {
				index[edgeKey{from: from, to: to}] = position
			}
		}
		g.edgeIndex = index
		g.edgeDeletes = 0
	}

	g.revision++
	scanned := clampScan(len(g.plan), g.cfg.MaxScan)
	report := CompactReport{
		Scanned:   scanned,
		Compacted: g.edgeCountLocked(),
		Kept:      len(g.plan),
		Revision:  g.revision,
	}
	g.lastCompact = report
	g.stats.Compacts++
	g.stats.Scanned = scanned
	g.refreshStatsLocked()
	return report, nil
}

type snapshotResource struct {
	Address    string `json:"address"`
	Kind       string `json:"kind"`
	Public     bool   `json:"public"`
	ViewPublic bool   `json:"view_public"`
	Encrypted  bool   `json:"encrypted"`
	Owner      string `json:"owner"`
	Revision   uint64 `json:"revision"`
}

type snapshotRule struct {
	Name      string `json:"name"`
	Attribute string `json:"attribute"`
	Forbidden string `json:"forbidden"`
	Deny      bool   `json:"deny"`
	Triggers  int    `json:"triggers"`
	Revision  uint64 `json:"revision"`
}

type snapshotDependency struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type snapshotData struct {
	Format          string               `json:"format"`
	Version         int                  `json:"version"`
	Config          Config               `json:"config"`
	Revision        uint64               `json:"revision"`
	Policy          uint64               `json:"policy"`
	PlanName        string               `json:"plan_name"`
	PlanEpoch       uint64               `json:"plan_epoch"`
	ExemptEpoch     uint64               `json:"exempt_epoch"`
	EvalPlanEpoch   uint64               `json:"eval_plan_epoch"`
	EvalExemptEpoch uint64               `json:"eval_exempt_epoch"`
	Plan            []snapshotResource   `json:"plan"`
	State           []snapshotResource   `json:"state"`
	Dependencies    []snapshotDependency `json:"dependencies"`
	Rules           []snapshotRule       `json:"rules"`
	Exemptions      []ExemptionView      `json:"exemptions"`
	Evaluation      EvaluationReport     `json:"evaluation"`
	HasEvaluation   bool                 `json:"has_evaluation"`
	Approval        Approval             `json:"approval"`
	HasApproval     bool                 `json:"has_approval"`
	LastPlan        PlanReport           `json:"last_plan"`
	LastDiff        DiffReport           `json:"last_diff"`
	LastCompact     CompactReport        `json:"last_compact"`
	Stats           Stats                `json:"stats"`
}

func resourceToSnapshot(row *resourceRow) snapshotResource {
	return snapshotResource{
		Address:    row.address,
		Kind:       row.kind,
		Public:     row.public,
		ViewPublic: row.viewPublic,
		Encrypted:  row.encrypted,
		Owner:      row.owner,
		Revision:   row.revision,
	}
}

func snapshotToResource(row snapshotResource) *resourceRow {
	return &resourceRow{
		address:    row.Address,
		kind:       row.Kind,
		public:     row.Public,
		viewPublic: row.ViewPublic,
		encrypted:  row.Encrypted,
		owner:      row.Owner,
		revision:   row.Revision,
	}
}

// Snapshot exports the gate as opaque bytes.
func (g *IaCPlanPolicyGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refreshStatsLocked()
	data := snapshotData{
		Format:          "iac-plan-policy",
		Version:         snapshotVersion,
		Config:          g.cfg,
		Revision:        g.revision,
		Policy:          g.policy,
		PlanName:        g.planName,
		PlanEpoch:       g.planEpoch,
		ExemptEpoch:     g.exemptEpoch,
		EvalPlanEpoch:   g.evalPlanEpoch,
		EvalExemptEpoch: g.evalExemptEpoch,
		Evaluation:      g.evaluation,
		HasEvaluation:   g.hasEvaluation,
		Approval:        g.approval,
		HasApproval:     g.hasApproval,
		LastPlan:        g.lastPlan,
		LastDiff:        g.lastDiff,
		LastCompact:     g.lastCompact,
		Stats:           g.stats,
	}
	for _, address := range sortedResourceAddresses(g.plan) {
		data.Plan = append(data.Plan, resourceToSnapshot(g.plan[address]))
	}
	for _, address := range sortedResourceAddresses(g.state) {
		data.State = append(data.State, resourceToSnapshot(g.state[address]))
	}
	for from, targets := range g.edges {
		for _, to := range targets {
			data.Dependencies = append(data.Dependencies, snapshotDependency{From: from, To: to})
		}
	}
	sort.Slice(data.Dependencies, func(i, j int) bool {
		if data.Dependencies[i].From != data.Dependencies[j].From {
			return data.Dependencies[i].From < data.Dependencies[j].From
		}
		return data.Dependencies[i].To < data.Dependencies[j].To
	})
	for _, name := range sortedRuleNames(g.rules) {
		rule := g.rules[name]
		data.Rules = append(data.Rules, snapshotRule{
			Name:      rule.name,
			Attribute: rule.attribute,
			Forbidden: rule.forbidden,
			Deny:      rule.deny,
			Triggers:  rule.triggers,
			Revision:  rule.revision,
		})
	}
	for _, view := range g.sortedExemptionsLocked() {
		data.Exemptions = append(data.Exemptions, view)
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	result := make([]byte, 0, len(snapshotPrefix)+len(payload))
	result = append(result, snapshotPrefix...)
	result = append(result, payload...)
	return result, nil
}

func sortedResourceAddresses(resources map[string]*resourceRow) []string {
	result := make([]string, 0, len(resources))
	for address := range resources {
		result = append(result, address)
	}
	sort.Strings(result)
	return result
}

func sortedRuleNames(rules map[string]*gateRule) []string {
	result := make([]string, 0, len(rules))
	for name := range rules {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

func (g *IaCPlanPolicyGate) sortedExemptionsLocked() []ExemptionView {
	result := make([]ExemptionView, 0, len(g.exemptions))
	for _, view := range g.exemptions {
		result = append(result, view)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Rule != result[j].Rule {
			return result[i].Rule < result[j].Rule
		}
		return result[i].Address < result[j].Address
	})
	return result
}

// Restore replaces the whole gate with one exported earlier. The bounds, the
// policy version and rule table, the exemptions, the planned graph, the current
// state, the recorded evaluation and approval, the revision and the counters
// are restored together; a malformed payload is rejected atomically.
func (g *IaCPlanPolicyGate) Restore(data []byte) error {
	if len(data) < len(snapshotPrefix) || string(data[:len(snapshotPrefix)]) != snapshotPrefix {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.rejectLocked(ErrSnapshot)
	}
	var decoded snapshotData
	if err := json.Unmarshal(data[len(snapshotPrefix):], &decoded); err != nil {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.rejectLocked(fmt.Errorf("%w: %v", ErrSnapshot, err))
	}
	if decoded.Format != "iac-plan-policy" || decoded.Version != snapshotVersion {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.rejectLocked(ErrSnapshot)
	}

	restored, err := gateFromSnapshot(decoded)
	if err != nil {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.rejectLocked(fmt.Errorf("%w: %v", ErrSnapshot, err))
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	restored.stats.Restores++
	restored.refreshStatsLocked()
	g.cfg = restored.cfg
	g.revision = restored.revision
	g.policy = restored.policy
	g.planName = restored.planName
	g.plan = restored.plan
	g.state = restored.state
	g.edges = restored.edges
	g.edgeIndex = restored.edgeIndex
	g.edgeTotal = restored.edgeTotal
	g.edgeDeletes = restored.edgeDeletes
	g.dirtyEdges = restored.dirtyEdges
	g.rules = restored.rules
	g.rulesByID = restored.rulesByID
	g.rulesByPublic = restored.rulesByPublic
	g.rulesByEncrypted = restored.rulesByEncrypted
	g.rulesByOwner = restored.rulesByOwner
	g.exemptions = restored.exemptions
	g.exemptMasks = restored.exemptMasks
	g.evaluation = restored.evaluation
	g.hasEvaluation = restored.hasEvaluation
	g.evalPlanEpoch = restored.evalPlanEpoch
	g.evalExemptEpoch = restored.evalExemptEpoch
	g.planEpoch = restored.planEpoch
	g.exemptEpoch = restored.exemptEpoch
	g.approval = restored.approval
	g.hasApproval = restored.hasApproval
	g.lastPlan = restored.lastPlan
	g.lastDiff = restored.lastDiff
	g.lastCompact = restored.lastCompact
	g.stats = restored.stats
	return nil
}

func gateFromSnapshot(data snapshotData) (*IaCPlanPolicyGate, error) {
	gate := &IaCPlanPolicyGate{
		cfg:              data.Config,
		revision:         data.Revision,
		policy:           data.Policy,
		planName:         data.PlanName,
		planEpoch:        data.PlanEpoch,
		exemptEpoch:      data.ExemptEpoch,
		evalPlanEpoch:    data.EvalPlanEpoch,
		evalExemptEpoch:  data.EvalExemptEpoch,
		plan:             make(map[string]*resourceRow, len(data.Plan)),
		state:            make(map[string]*resourceRow, len(data.State)),
		edges:            make(map[string][]string),
		edgeIndex:        make(map[edgeKey]int),
		edgeTotal:        0,
		edgeDeletes:      0,
		dirtyEdges:       make(map[string]struct{}),
		rules:            make(map[string]*gateRule, len(data.Rules)),
		rulesByID:        nil,
		rulesByPublic:    make(map[bool][]*gateRule),
		rulesByEncrypted: make(map[bool][]*gateRule),
		rulesByOwner:     make(map[string][]*gateRule),
		exemptions:       make(map[exemptionKey]ExemptionView, len(data.Exemptions)),
		exemptMasks:      make(map[string][]uint64),
		evaluation:       data.Evaluation,
		hasEvaluation:    data.HasEvaluation,
		approval:         data.Approval,
		hasApproval:      data.HasApproval,
		lastPlan:         data.LastPlan,
		lastDiff:         data.LastDiff,
		lastCompact:      data.LastCompact,
		stats:            data.Stats,
	}
	for _, item := range data.Plan {
		if _, exists := gate.plan[item.Address]; exists {
			return nil, errors.New("duplicate planned resource")
		}
		gate.plan[item.Address] = snapshotToResource(item)
	}
	for _, item := range data.State {
		if _, exists := gate.state[item.Address]; exists {
			return nil, errors.New("duplicate state resource")
		}
		gate.state[item.Address] = snapshotToResource(item)
	}
	for _, item := range data.Dependencies {
		key := edgeKey{from: item.From, to: item.To}
		if _, duplicate := gate.edgeIndex[key]; duplicate {
			return nil, errors.New("duplicate dependency")
		}
		gate.edges[item.From] = append(gate.edges[item.From], item.To)
		gate.edgeIndex[key] = len(gate.edges[item.From]) - 1
		gate.dirtyEdges[item.From] = struct{}{}
		gate.edgeTotal++
	}
	for _, item := range data.Rules {
		if _, exists := gate.rules[item.Name]; exists {
			return nil, errors.New("duplicate policy rule")
		}
		rule := &gateRule{
			name:      item.Name,
			attribute: item.Attribute,
			forbidden: item.Forbidden,
			deny:      item.Deny,
			triggers:  item.Triggers,
			revision:  item.Revision,
		}
		if item.Attribute == attrPublic || item.Attribute == attrEncrypted {
			parsed, err := parseBoolAttribute(item.Forbidden)
			if err != nil {
				return nil, errors.New("invalid rule forbidden value")
			}
			rule.forbiddenBool = parsed
		}
		gate.rules[item.Name] = rule
	}
	for _, view := range data.Exemptions {
		key := exemptionKey{rule: view.Rule, address: view.Address}
		if _, exists := gate.exemptions[key]; exists {
			return nil, errors.New("duplicate exemption")
		}
		gate.exemptions[key] = view
	}
	gate.rulesByID = assignRuleIDs(gate.rules)
	gate.rulesByPublic, gate.rulesByEncrypted, gate.rulesByOwner = buildRuleIndexes(gate.rules)
	gate.rebuildExemptMasksLocked()
	if err := gate.validateCoreLocked(); err != nil {
		return nil, err
	}
	return gate, nil
}

// Validate checks the internal consistency of the gate.
func (g *IaCPlanPolicyGate) Validate() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return ErrConfig
	}
	if err := g.validateCoreLocked(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvariant, err)
	}
	return nil
}

func (g *IaCPlanPolicyGate) validateCoreLocked() error {
	if !validConfig(g.cfg) {
		return errors.New("invalid config")
	}
	if len(g.plan) > g.cfg.MaxResources || len(g.state) > g.cfg.MaxResources {
		return errors.New("resource capacity exceeded")
	}
	if len(g.plan) == 0 && g.planName != "" {
		return errors.New("plan name without resources")
	}
	if len(g.plan) > 0 && g.planName == "" {
		return errors.New("resources without plan name")
	}
	if err := validateResourceMap(g.plan, g.revision, "plan"); err != nil {
		return err
	}
	if err := validateResourceMap(g.state, g.revision, "state"); err != nil {
		return err
	}

	edgeCount := 0
	seenEdges := make(map[edgeKey]struct{}, len(g.edgeIndex))
	for from, targets := range g.edges {
		if _, ok := g.plan[from]; !ok {
			return errors.New("dependency source is not planned")
		}
		for position, to := range targets {
			if from == to {
				return errors.New("self dependency")
			}
			if _, ok := g.plan[to]; !ok {
				return errors.New("dependency target is not planned")
			}
			key := edgeKey{from: from, to: to}
			if _, duplicate := seenEdges[key]; duplicate {
				return errors.New("duplicate dependency edge")
			}
			seenEdges[key] = struct{}{}
			if index, ok := g.edgeIndex[key]; !ok || index != position {
				return errors.New("dependency index is stale")
			}
			edgeCount++
		}
	}
	if len(g.edgeIndex) != edgeCount {
		return errors.New("dependency index has unknown edges")
	}
	if edgeCount > g.cfg.MaxDependencies {
		return errors.New("dependency capacity exceeded")
	}
	if edgeCount != g.edgeTotal {
		return errors.New("dependency count is stale")
	}
	if len(g.rules) > g.cfg.MaxRules {
		return errors.New("rule capacity exceeded")
	}
	if len(g.rulesByID) != len(g.rules) {
		return errors.New("rule id index is stale")
	}
	for name, rule := range g.rules {
		if name == "" || name != rule.name || !isKnownAttribute(rule.attribute) || rule.forbidden == "" {
			return errors.New("invalid policy rule")
		}
		if rule.attribute == attrPublic || rule.attribute == attrEncrypted {
			if _, err := parseBoolAttribute(rule.forbidden); err != nil {
				return errors.New("invalid boolean rule value")
			}
		}
		if rule.triggers < 0 || rule.revision == 0 || rule.revision > g.revision {
			return errors.New("invalid rule counters")
		}
		if rule.id < 0 || rule.id >= len(g.rulesByID) || g.rulesByID[rule.id] != rule {
			return errors.New("rule id is stale")
		}
	}
	if len(g.exemptions) > g.cfg.MaxExemptions {
		return errors.New("exemption capacity exceeded")
	}
	for key, view := range g.exemptions {
		if key.rule == "" || key.address == "" || key.rule != view.Rule || key.address != view.Address {
			return errors.New("invalid exemption key")
		}
		if view.Reason == "" || view.Policy != g.policy || view.Revision == 0 || view.Revision > g.revision {
			return errors.New("invalid exemption")
		}
		if _, ok := g.rules[view.Rule]; !ok {
			return errors.New("exemption references an unknown rule")
		}
		if _, ok := g.plan[view.Address]; !ok {
			return errors.New("exemption references an unknown resource")
		}
		if !maskHas(g.exemptMasks[view.Address], g.rules[view.Rule].id) {
			return errors.New("exemption mask is stale")
		}
	}
	for address, mask := range g.exemptMasks {
		if _, ok := g.plan[address]; !ok {
			return errors.New("exemption mask references an unknown resource")
		}
		for word, bits := range mask {
			for bit := 0; bit < 64; bit++ {
				if bits&(uint64(1)<<uint(bit)) == 0 {
					continue
				}
				id := word*64 + bit
				if id >= len(g.rulesByID) {
					return errors.New("exemption mask has an unknown rule")
				}
				ruleName := g.rulesByID[id].name
				if _, ok := g.exemptions[exemptionKey{rule: ruleName, address: address}]; !ok {
					return errors.New("exemption mask without an exemption")
				}
			}
		}
	}
	if g.stats.Revision != g.revision || g.stats.Policies != int64(g.policy) {
		return errors.New("stale statistics revision")
	}
	if g.stats.Resources != len(g.plan) ||
		g.stats.Dependencies != edgeCount ||
		g.stats.Rules != len(g.rules) ||
		g.stats.Exemptions != int64(len(g.exemptions)) {
		return errors.New("stale statistics gauges")
	}
	if g.stats.Exempted < 0 || g.stats.Exempted > len(g.exemptions) {
		return errors.New("invalid exempted count")
	}
	if g.stats.PlanApplies < 0 || g.stats.StateApplies < 0 || g.stats.Policies < 0 ||
		g.stats.Evaluations < 0 || g.stats.Approvals < 0 || g.stats.Exemptions < 0 ||
		g.stats.Revoked < 0 || g.stats.Compacts < 0 || g.stats.Diffs < 0 ||
		g.stats.Restores < 0 || g.stats.Rejected < 0 || g.stats.Added < 0 ||
		g.stats.Updated < 0 || g.stats.Removed < 0 || g.stats.Findings < 0 ||
		g.stats.Scanned < 0 {
		return errors.New("negative statistics")
	}
	if len(g.plan) > 0 && g.stats.PlanApplies < 1 {
		return errors.New("planned resources without an apply")
	}
	if g.hasEvaluation {
		if g.evaluation.Plan != g.planName || g.evaluation.Policy != g.policy {
			return errors.New("evaluation does not match the current plan and policy")
		}
		if g.evaluation.Allowed < 0 || g.evaluation.Denied < 0 ||
			g.evaluation.Allowed+g.evaluation.Denied != len(g.plan) ||
			g.evaluation.Warned < 0 || g.evaluation.Exempted < 0 || g.evaluation.Scanned < 0 {
			return errors.New("invalid evaluation counts")
		}
		if g.evaluation.Revision == 0 || g.evaluation.Revision > g.revision {
			return errors.New("invalid evaluation revision")
		}
		if (g.evaluation.Verdict == VerdictDeny) != (g.evaluation.Denied > 0) {
			return errors.New("invalid evaluation verdict")
		}
		counts, triggers := g.computedEvaluationLocked()
		if g.evaluation.Allowed != counts.allowed ||
			g.evaluation.Denied != counts.denied ||
			g.evaluation.Warned != counts.warned ||
			g.evaluation.Exempted != counts.exempted {
			return errors.New("evaluation does not match the current graph")
		}
		for id, rule := range g.rulesByID {
			if rule.triggers != triggers[id] {
				return errors.New("rule triggers do not match the current graph")
			}
		}
		if g.stats.Evaluations < 1 {
			return errors.New("evaluation count is zero")
		}
		if g.stats.Exempted != g.evaluation.Exempted {
			return errors.New("exempted count is stale")
		}
		if g.evalPlanEpoch > g.planEpoch || g.evalExemptEpoch > g.exemptEpoch {
			return errors.New("evaluation epoch is ahead of the gate")
		}
	} else {
		if g.evaluation != (EvaluationReport{}) || g.evalPlanEpoch != 0 || g.evalExemptEpoch != 0 {
			return errors.New("stale evaluation retained")
		}
		for _, rule := range g.rulesByID {
			if rule.triggers != 0 {
				return errors.New("rule triggers without an evaluation")
			}
		}
		if g.stats.Exempted != len(g.exemptions) {
			return errors.New("exempted count is stale")
		}
	}
	if g.hasApproval {
		if g.approval.Plan != g.planName || g.approval.Policy != g.policy ||
			g.approval.Verdict != VerdictAllow || g.approval.Findings < 0 ||
			g.approval.Revision == 0 || g.approval.Revision > g.revision {
			return errors.New("invalid approval")
		}
		if g.stats.Approvals < 1 {
			return errors.New("approval count is zero")
		}
		if g.approval.Findings != g.currentFindingsLocked() {
			return errors.New("approval findings are stale")
		}
	} else if g.approval != (Approval{}) {
		return errors.New("stale approval retained")
	}
	if g.lastPlan.Revision > g.revision || g.lastDiff.Revision > g.revision ||
		g.lastCompact.Revision > g.revision {
		return errors.New("last report revision is ahead of the gate")
	}
	return nil
}

func validateResourceMap(resources map[string]*resourceRow, revision uint64, label string) error {
	for address, row := range resources {
		if row == nil || address == "" || address != row.address || row.kind == "" {
			return fmt.Errorf("invalid %s resource", label)
		}
		if row.revision == 0 || row.revision > revision {
			return fmt.Errorf("invalid %s resource revision", label)
		}
	}
	return nil
}

// Summary reports the shape of the gate.
func (g *IaCPlanPolicyGate) Summary() Summary {
	g.mu.Lock()
	defer g.mu.Unlock()
	return Summary{
		Resources:    len(g.plan),
		Dependencies: g.edgeCountLocked(),
		Rules:        len(g.rules),
		Exemptions:   len(g.exemptions),
		Findings:     g.currentFindingsLocked(),
		Policy:       g.policy,
		Revision:     g.revision,
	}
}

// Stats reports the counters of the gate.
func (g *IaCPlanPolicyGate) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refreshStatsLocked()
	return g.stats
}

// LastPlan reports the most recent accepted plan application.
func (g *IaCPlanPolicyGate) LastPlan() PlanReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastPlan
}

// LastDiff reports the most recent plan diff.
func (g *IaCPlanPolicyGate) LastDiff() DiffReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastDiff
}

// LastEvaluation reports the most recent accepted evaluation.
func (g *IaCPlanPolicyGate) LastEvaluation() EvaluationReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.evaluation
}

// LastCompact reports the most recent graph compaction.
func (g *IaCPlanPolicyGate) LastCompact() CompactReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastCompact
}

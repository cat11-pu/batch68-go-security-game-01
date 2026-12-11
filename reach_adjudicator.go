package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the reachability adjudicator.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrModuleUnknown   = errors.New("module not registered")
	ErrModuleExists    = errors.New("module already registered")
	ErrModuleCap       = errors.New("module capacity exhausted")
	ErrEdgeUnknown     = errors.New("call edge not linked")
	ErrEdgeExists      = errors.New("call edge already linked")
	ErrEdgeCap         = errors.New("call edge capacity exhausted")
	ErrFindingUnknown  = errors.New("finding not registered")
	ErrFindingExists   = errors.New("finding already registered")
	ErrFindingCap      = errors.New("finding capacity exhausted")
	ErrRootUnknown     = errors.New("root not pinned")
	ErrRootExists      = errors.New("root already pinned")
	ErrWaiverUnknown   = errors.New("waiver not granted")
	ErrWaiverExists    = errors.New("waiver already active")
	ErrWaiverCap       = errors.New("waiver capacity exhausted")
	ErrWaiverExpired   = errors.New("waiver expired")
	ErrVerdictSealed   = errors.New("verdict already sealed for this epoch")
	ErrBlocked         = errors.New("blocked by a reachable finding")
	ErrBadLedger       = errors.New("malformed ledger")
)

// Finding, waiver and verdict states kept by the adjudicator.
const (
	FindingActive    = "active"
	FindingRetracted = "retracted"
	WaiverActive     = "active"
	WaiverExpired    = "expired"
	WaiverRevoked    = "revoked"
	VerdictClear     = "clear"
	VerdictBlocked   = "blocked"
	VerdictWaived    = "waived"
)

// ReachLimits bounds one reachability adjudicator. MaxEdges counts directed
// call edges across the whole graph and MaxWaivers counts live waivers.
type ReachLimits struct {
	MaxModules  int
	MaxEdges    int
	MaxFindings int
	MaxWaivers  int
}

// ModuleView is the externally visible state of one graph module. Calls counts
// the outgoing call edges, Findings the findings anchored to the module, and
// PinnedRoots the roots entered through the module.
type ModuleView struct {
	Module      string
	Calls       int
	Findings    int
	PinnedRoots int
}

// CallEdge is one directed call edge between two modules. Epoch is the ledger
// epoch at which the edge became visible.
type CallEdge struct {
	From  string
	To    string
	Epoch int
}

// FindingView is one vulnerable symbol anchored to a module. Finding
// identifiers are never reusable, even after the finding is retracted.
type FindingView struct {
	FindingID string
	Module    string
	Symbol    string
	State     string
}

// RootView is one pinned build root. Entry names the symbol through which the
// build enters the module.
type RootView struct {
	Root   string
	Module string
	Entry  string
}

// WaiverView is one accepted risk waiver for a root and a finding. The waiver
// is only valid while the ledger epoch is strictly below ExpiryEpoch.
type WaiverView struct {
	Root        string
	FindingID   string
	GrantEpoch  int
	ExpiryEpoch int
	State       string
}

// Verdict is one reachability adjudication. Path lists the modules from the
// pinned root module to the first reachable vulnerable module and Hops is the
// number of call edges on that path.
type Verdict struct {
	Root      string
	Epoch     int
	State     string
	Path      []string
	Hops      int
	FindingID string
	Blocked   bool
	Waived    bool
}

// moduleEntry keeps one module and its outgoing call edges.
type moduleEntry struct {
	view  ModuleView
	calls map[string]bool
}

// waiverEntry keeps one waiver keyed by root and finding.
type waiverEntry struct {
	view WaiverView
}

// sealedVerdict keeps the verdict of one root together with the epoch and
// waiver generation it was sealed under.
type sealedVerdict struct {
	epoch     int
	waiverGen uint64
	verdict   Verdict
}

// ReachAdjudicator decides whether a pinned build root can reach a vulnerable
// symbol through the dependency call graph. Every graph mutation advances the
// ledger epoch, and every waiver mutation advances the waiver generation.
type ReachAdjudicator struct {
	cfg       ReachLimits
	mu        sync.Mutex
	epoch     int
	waiverGen uint64
	seq       uint64
	modules   map[string]*moduleEntry
	findings  map[string]*FindingView
	roots     map[string]*RootView
	waivers   map[string]*waiverEntry
	verdicts  map[string]*sealedVerdict
}

// NewReachAdjudicator builds an empty adjudicator with the given bounds.
func NewReachAdjudicator(limits ReachLimits) *ReachAdjudicator {
	return &ReachAdjudicator{
		cfg:      limits,
		modules:  make(map[string]*moduleEntry),
		findings: make(map[string]*FindingView),
		roots:    make(map[string]*RootView),
		waivers:  make(map[string]*waiverEntry),
		verdicts: make(map[string]*sealedVerdict),
	}
}

// ApplyLimits replaces the bounds of the adjudicator.
func (r *ReachAdjudicator) ApplyLimits(limits ReachLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the adjudicator was built with.
func (r *ReachAdjudicator) Limits() ReachLimits {
	return ReachLimits{}
}

// RegisterModule adds one module to the call graph.
func (r *ReachAdjudicator) RegisterModule(module string) (ModuleView, error) {
	return ModuleView{}, errNotImplemented
}

// RemoveModule drops one module together with its incident call edges.
func (r *ReachAdjudicator) RemoveModule(module string) error {
	return errNotImplemented
}

// ModuleAt returns the public view of one module.
func (r *ReachAdjudicator) ModuleAt(module string) (ModuleView, bool) {
	return ModuleView{}, false
}

// LinkCall records one directed call edge between two registered modules.
func (r *ReachAdjudicator) LinkCall(from, to string) (CallEdge, error) {
	return CallEdge{}, errNotImplemented
}

// UnlinkCall removes one directed call edge.
func (r *ReachAdjudicator) UnlinkCall(from, to string) error {
	return errNotImplemented
}

// CallsOf lists the outgoing call edges of one module.
func (r *ReachAdjudicator) CallsOf(module string) []CallEdge {
	return nil
}

// AdvanceEpoch moves the ledger to its next epoch and returns it.
func (r *ReachAdjudicator) AdvanceEpoch() (int, error) {
	return 0, errNotImplemented
}

// CurrentEpoch reports the current ledger epoch.
func (r *ReachAdjudicator) CurrentEpoch() int {
	return 0
}

// validReachLimits reports whether the bounds are usable.
func validReachLimits(limits ReachLimits) bool {
	return limits.MaxModules > 0 &&
		limits.MaxEdges > 0 &&
		limits.MaxFindings > 0 &&
		limits.MaxWaivers > 0
}

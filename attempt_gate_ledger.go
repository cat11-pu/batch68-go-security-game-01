package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks operations retained for source compatibility.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the login attempt gate.
var (
	ErrInvalidArgument      = errors.New("invalid argument")
	ErrPrincipalUnknown     = errors.New("principal not enrolled")
	ErrPrincipalExists      = errors.New("principal already enrolled")
	ErrPrincipalQuarantined = errors.New("principal quarantined")
	ErrPrincipalLocked      = errors.New("principal locked out")
	ErrThrottleHold         = errors.New("principal still in the throttle hold")
	ErrPrincipalCap         = errors.New("principal capacity exhausted")
	ErrSourceUnknown        = errors.New("source not enrolled")
	ErrSourceExists         = errors.New("source already enrolled")
	ErrSourceSuspended      = errors.New("source suspended")
	ErrSourceCap            = errors.New("source capacity exhausted")
	ErrTicketUnknown        = errors.New("login ticket not found")
	ErrTicketOpen           = errors.New("principal already holds an open ticket")
	ErrTicketStale          = errors.New("login ticket belongs to an older strike generation")
	ErrTicketExpired        = errors.New("login ticket lease expired")
	ErrTicketSettled        = errors.New("login ticket already settled")
	ErrTicketVoided         = errors.New("login ticket voided")
	ErrTicketCap            = errors.New("open ticket capacity exhausted")
	ErrBudgetExhausted      = errors.New("attempt budget exhausted")
	ErrBadLedger            = errors.New("malformed gate ledger")
)

// Principal, source, ticket and rung states kept by the gate.
const (
	PrincipalActive      = "active"
	PrincipalQuarantined = "quarantined"
	SourceActive         = "active"
	SourceSuspended      = "suspended"
	TicketOpen           = "open"
	TicketSettled        = "settled"
	TicketExpired        = "expired"
	TicketVoided         = "voided"
	RungNormal           = "normal"
	RungChallenge        = "challenge"
	RungThrottle         = "throttle"
	RungLocked           = "locked"
)

// GatePolicy bounds one login attempt gate. ChallengeAfter, ThrottleAfter and
// FailureLimit are ascending strike counts; HoldTicks is the wait after the
// throttle rung and LockoutTicks the wait after the locked rung.
type GatePolicy struct {
	MaxPrincipals  int
	MaxSources     int
	MaxOpenTickets int
	BudgetPerEpoch int
	RefillTicks    int
	LeaseTicks     int
	ChallengeAfter int
	ThrottleAfter  int
	FailureLimit   int
	HoldTicks      int
	LockoutTicks   int
}

// PrincipalView is the externally visible state of one login principal.
type PrincipalView struct {
	Principal   string
	Rung        string
	Strikes     int
	StrikeGen   uint64
	Open        int
	Budget      int
	State       string
	HoldUntil   int
	LockedUntil int
}

// SourceView is the externally visible state of one attempt source.
type SourceView struct {
	Source string
	State  string
	Opened int
}

// Ticket is one single-use login ticket. A ticket is valid only while its
// strike generation matches the principal and its lease has not run out.
type Ticket struct {
	ID         string
	Principal  string
	Source     string
	Gen        uint64
	State      string
	OpenedAt   int
	LeaseUntil int
}

// SettleOutcome is the result of settling one login ticket. WaitTicks and
// LockedUntil describe the hold the principal must observe next.
type SettleOutcome struct {
	TicketID    string
	Principal   string
	Rung        string
	Strikes     int
	WaitTicks   int
	LockedUntil int
	Reason      string
}

// GateStats counts the activity of one gate.
type GateStats struct {
	Principals   int
	Sources      int
	OpenTickets  int
	Settled      int
	Succeeded    int
	Failed       int
	Challenged   int
	Throttled    int
	Locked       int
	Expired      int
	BudgetDenied int
	Rejected     int
}

// principalEntry is the single authoritative account for one principal. The
// current ticket pointer and ordered ticket history make settlement O(1) and
// keep every ladder, generation and budget decision on the same record.
type principalEntry struct {
	view            PrincipalView
	lastRefill      int
	currentTicketID string
	ticketIDs       []string
}

// sourceEntry keeps source state and the small index of its live tickets.
type sourceEntry struct {
	view          SourceView
	openTicketIDs map[string]struct{}
}

// ticketEntry is one login ticket and its one-time settlement state.
type ticketEntry struct {
	ticket  Ticket
	settled bool
}

// AttemptGateLedger issues single-use login tickets, settles them into a
// strike ladder, and drains a per-principal attempt budget that refills on the
// logical clock.
type AttemptGateLedger struct {
	policy      GatePolicy
	mu          sync.Mutex
	now         int
	seq         uint64
	openTickets int
	principals  map[string]*principalEntry
	sources     map[string]*sourceEntry
	tickets     map[string]*ticketEntry
	stats       GateStats
}

// NewAttemptGateLedger builds an empty gate with the given policy.
func NewAttemptGateLedger(policy GatePolicy) *AttemptGateLedger {
	return &AttemptGateLedger{
		policy:     policy,
		principals: make(map[string]*principalEntry),
		sources:    make(map[string]*sourceEntry),
		tickets:    make(map[string]*ticketEntry),
	}
}

// SetPolicy replaces the bounds and ladder of the gate. An invalid policy is
// rejected before the current policy is touched.
func (g *AttemptGateLedger) SetPolicy(policy GatePolicy) error {
	if !validGatePolicy(policy) {
		return ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.policy = policy
	return nil
}

// Policy returns the policy the gate was built with.
func (g *AttemptGateLedger) Policy() GatePolicy {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.policy
}

// EnrollPrincipal adds one login principal with a full attempt budget.
func (g *AttemptGateLedger) EnrollPrincipal(principal string) (PrincipalView, error) {
	if principal == "" {
		return PrincipalView{}, ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.principals[principal]; exists {
		return PrincipalView{}, ErrPrincipalExists
	}
	if len(g.principals) >= g.policy.MaxPrincipals {
		g.stats.Rejected++
		return PrincipalView{}, ErrPrincipalCap
	}
	view := PrincipalView{
		Principal: principal,
		Rung:      RungNormal,
		StrikeGen: 0,
		Budget:    g.policy.BudgetPerEpoch,
		State:     PrincipalActive,
	}
	g.principals[principal] = &principalEntry{
		view:       view,
		lastRefill: g.now,
		ticketIDs:  make([]string, 0),
	}
	return view, nil
}

// PrincipalAt returns the public view of one principal.
func (g *AttemptGateLedger) PrincipalAt(principal string) (PrincipalView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.principals[principal]
	if !ok {
		return PrincipalView{}, false
	}
	g.refreshPrincipalLocked(entry)
	return entry.view, true
}

// EnrollSource adds one attempt source.
func (g *AttemptGateLedger) EnrollSource(source string) (SourceView, error) {
	if source == "" {
		return SourceView{}, ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.sources[source]; exists {
		return SourceView{}, ErrSourceExists
	}
	if len(g.sources) >= g.policy.MaxSources {
		g.stats.Rejected++
		return SourceView{}, ErrSourceCap
	}
	view := SourceView{Source: source, State: SourceActive}
	g.sources[source] = &sourceEntry{
		view:          view,
		openTicketIDs: make(map[string]struct{}),
	}
	return view, nil
}

// SourceAt returns the public view of one source.
func (g *AttemptGateLedger) SourceAt(source string) (SourceView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.sources[source]
	if !ok {
		return SourceView{}, false
	}
	return entry.view, true
}

// PrincipalCount reports how many principals are enrolled.
func (g *AttemptGateLedger) PrincipalCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.principals)
}

// Stats reports the counters of the gate.
func (g *AttemptGateLedger) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsSnapshotLocked()
}

func (g *AttemptGateLedger) statsSnapshotLocked() GateStats {
	stats := g.stats
	stats.Principals = len(g.principals)
	stats.Sources = len(g.sources)
	stats.OpenTickets = g.openTickets
	return stats
}

// gatePayload is the serialized form written by FreezeLedger.
type gatePayload struct {
	Policy               GatePolicy
	Now                  int
	Seq                  uint64
	Principals           []PrincipalView
	Sources              []SourceView
	Tickets              []Ticket
	Stats                GateStats
	PrincipalAnchors     map[string]int
	PrincipalTicketOrder map[string][]string
}

// marshalGatePayload encodes one gate payload.
func marshalGatePayload(payload gatePayload) ([]byte, error) {
	return json.Marshal(payload)
}

// validGatePolicy reports whether the policy and its strike ladder are usable.
func validGatePolicy(policy GatePolicy) bool {
	return policy.MaxPrincipals > 0 &&
		policy.MaxSources > 0 &&
		policy.MaxOpenTickets > 0 &&
		policy.BudgetPerEpoch > 0 &&
		policy.RefillTicks > 0 &&
		policy.LeaseTicks > 0 &&
		policy.ChallengeAfter > 0 &&
		policy.ThrottleAfter > policy.ChallengeAfter &&
		policy.FailureLimit > policy.ThrottleAfter &&
		policy.HoldTicks > 0 &&
		policy.LockoutTicks > 0
}

func validPrincipalState(state string) bool {
	return state == PrincipalActive || state == PrincipalQuarantined
}

func validSourceState(state string) bool {
	return state == SourceActive || state == SourceSuspended
}

func validTicketState(state string) bool {
	return state == TicketOpen || state == TicketSettled ||
		state == TicketExpired || state == TicketVoided
}

func validRung(rung string) bool {
	return rung == RungNormal || rung == RungChallenge ||
		rung == RungThrottle || rung == RungLocked
}

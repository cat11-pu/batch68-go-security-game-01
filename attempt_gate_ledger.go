package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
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

// principalEntry is one principal and the tickets that belong to it.
type principalEntry struct {
	view       PrincipalView
	tickets    map[string]bool
	lastRefill int
}

// sourceEntry is one attempt source and the tickets opened through it.
type sourceEntry struct {
	view    SourceView
	tickets map[string]bool
}

// ticketEntry is one login ticket and its settlement state.
type ticketEntry struct {
	ticket  Ticket
	settled bool
}

// AttemptGateLedger issues single-use login tickets, settles them into a
// strike ladder, and drains a per-principal attempt budget that refills on the
// logical clock.
type AttemptGateLedger struct {
	policy     GatePolicy
	mu         sync.Mutex
	now        int
	seq        uint64
	principals map[string]*principalEntry
	sources    map[string]*sourceEntry
	tickets    map[string]*ticketEntry
	stats      GateStats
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

// SetPolicy replaces the bounds and ladder of the gate.
func (g *AttemptGateLedger) SetPolicy(policy GatePolicy) error {
	return errNotImplemented
}

// Policy returns the policy the gate was built with.
func (g *AttemptGateLedger) Policy() GatePolicy {
	return GatePolicy{}
}

// EnrollPrincipal adds one login principal with a full attempt budget.
func (g *AttemptGateLedger) EnrollPrincipal(principal string) (PrincipalView, error) {
	return PrincipalView{}, errNotImplemented
}

// PrincipalAt returns the public view of one principal.
func (g *AttemptGateLedger) PrincipalAt(principal string) (PrincipalView, bool) {
	return PrincipalView{}, false
}

// EnrollSource adds one attempt source.
func (g *AttemptGateLedger) EnrollSource(source string) (SourceView, error) {
	return SourceView{}, errNotImplemented
}

// SourceAt returns the public view of one source.
func (g *AttemptGateLedger) SourceAt(source string) (SourceView, bool) {
	return SourceView{}, false
}

// PrincipalCount reports how many principals are enrolled.
func (g *AttemptGateLedger) PrincipalCount() int {
	return 0
}

// Stats reports the counters of the gate.
func (g *AttemptGateLedger) Stats() GateStats {
	return GateStats{}
}

// gatePayload is the serialized form written by FreezeLedger.
type gatePayload struct {
	Policy     GatePolicy
	Now        int
	Seq        uint64
	Principals []PrincipalView
	Sources    []SourceView
	Tickets    []Ticket
	Stats      GateStats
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

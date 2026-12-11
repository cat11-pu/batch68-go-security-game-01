package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the hedge arbiter.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrFlightExists    = errors.New("flight already admitted")
	ErrFlightMissing   = errors.New("flight not admitted")
	ErrLaneMissing     = errors.New("lane not found")
	ErrFlightCap       = errors.New("flight capacity exhausted")
	ErrLaneCap         = errors.New("lane capacity exhausted")
	ErrHedgeCap        = errors.New("hedge lane budget exhausted")
	ErrPrimaryPending  = errors.New("primary lane must be opened first")
	ErrFlightAnswered  = errors.New("flight already answered")
	ErrAnswerTaken     = errors.New("answer already recorded")
	ErrLaneAnswered    = errors.New("lane already answered")
	ErrLaneRetired     = errors.New("lane is no longer active")
	ErrStaleLane       = errors.New("lane belongs to an older round")
	ErrNotAnswered     = errors.New("lane has not answered")
	ErrFlightSealed    = errors.New("flight already sealed")
	ErrFlightExpired   = errors.New("flight has expired")
	ErrFlightReleased  = errors.New("flight has been released")
	ErrFlightActive    = errors.New("flight is still active")
	ErrBadExport       = errors.New("malformed flight export")
)

// Flight states kept by the arbiter.
const (
	FlightAdmitted = "admitted"
	FlightRacing   = "racing"
	FlightAnswered = "answered"
	FlightSealed   = "sealed"
	FlightExpired  = "expired"
	FlightReleased = "released"
)

// Lane states kept by the arbiter.
const (
	LaneLaunched  = "launched"
	LaneAnswered  = "answered"
	LaneSealed    = "sealed"
	LaneForfeited = "forfeited"
	LaneStale     = "stale"
)

// HedgeLimits bounds one arbiter.
type HedgeLimits struct {
	MaxFlights    int
	MaxLanes      int
	MaxHedgeLanes int
	MaxDeadlineMs int64
}

// FlightView is the externally visible state of one client request.
type FlightView struct {
	RequestID    string
	Round        uint64
	DeadlineMs   int64
	State        string
	Lanes        int
	HedgeLanes   int
	AnsweredLane string
	SealedLane   string
	Sequence     uint64
}

// LaneView is the externally visible state of one upstream lane.
type LaneView struct {
	LaneID    string
	RequestID string
	Round     uint64
	Ordinal   int
	Hedge     bool
	State     string
	Answer    int64
	Sequence  uint64
}

// SealView is the disposition of one sealed flight.
type SealView struct {
	RequestID string
	LaneID    string
	Round     uint64
	Answer    int64
	Forfeited int
	Sequence  uint64
}

// HedgeStats counts the activity of one arbiter.
type HedgeStats struct {
	Flights    int
	Admitted   int
	Racing     int
	Answered   int
	Sealed     int
	Expired    int
	Released   int
	Lanes      int
	HedgeLanes int
	Forfeited  int
	Stale      int
	Rejected   int
}

// HedgeArbiter admits client requests, opens primary and hedge lanes under a
// deadline round, and seals exactly one answer per round.
type HedgeArbiter struct {
	limits  HedgeLimits
	mu      sync.Mutex
	seq     uint64
	flights map[string]*flightEntry
	lanes   map[string]*laneEntry
	stats   HedgeStats
}

// flightEntry is one flight and the state that is not part of its public view.
type flightEntry struct {
	view    FlightView
	lastSeq uint64
}

// laneEntry is one lane and the state that is not part of its public view.
type laneEntry struct {
	view LaneView
}

// NewHedgeArbiter builds an empty arbiter with the given bounds.
func NewHedgeArbiter(limits HedgeLimits) *HedgeArbiter {
	return &HedgeArbiter{
		limits:  limits,
		seq:     1,
		flights: make(map[string]*flightEntry),
		lanes:   make(map[string]*laneEntry),
	}
}

// ApplyLimits replaces the bounds of the arbiter.
func (a *HedgeArbiter) ApplyLimits(limits HedgeLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the arbiter was built with.
func (a *HedgeArbiter) Limits() HedgeLimits {
	return HedgeLimits{}
}

// Sequence reports the next logical sequence number.
func (a *HedgeArbiter) Sequence() uint64 {
	return 0
}

// AdmitFlight records one client request with its deadline.
func (a *HedgeArbiter) AdmitFlight(requestID string, deadlineMs int64) (FlightView, error) {
	return FlightView{}, errNotImplemented
}

// DispatchLane opens one primary or hedge lane for an admitted flight.
func (a *HedgeArbiter) DispatchLane(requestID string, hedge bool) (LaneView, error) {
	return LaneView{}, errNotImplemented
}

// validHedgeLimits reports whether the bounds are usable.
func validHedgeLimits(limits HedgeLimits) bool {
	return limits.MaxFlights > 0 && limits.MaxLanes > 0 &&
		limits.MaxHedgeLanes > 0 && limits.MaxDeadlineMs > 0
}

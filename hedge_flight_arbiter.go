package task

import (
	"errors"
	"sort"
	"strconv"
	"sync"
)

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
	limits HedgeLimits
	mu     sync.RWMutex
	seq    uint64

	activeFlights  int
	liveHedgeLanes int

	flights  map[string]*flightEntry
	lanes    map[string]*laneEntry
	released map[string]struct{}
	stats    HedgeStats
}

// flightEntry is one flight and the state that is not part of its public view.
type flightEntry struct {
	view    FlightView
	lastSeq uint64

	// allLanes keeps every lane of every round in dispatch order. Lanes in
	// the current round start at roundStart, which lets seal and expiry avoid
	// walking old-round lanes.
	allLanes   []*laneEntry
	roundStart int
	liveHedge  int
}

// laneEntry is one lane and the state that is not part of its public view.
type laneEntry struct {
	view LaneView
}

// NewHedgeArbiter builds an empty arbiter with the given bounds.
func NewHedgeArbiter(limits HedgeLimits) *HedgeArbiter {
	return &HedgeArbiter{
		limits:   limits,
		seq:      1,
		flights:  make(map[string]*flightEntry),
		lanes:    make(map[string]*laneEntry),
		released: make(map[string]struct{}),
	}
}

// ApplyLimits replaces the bounds of the arbiter.
func (a *HedgeArbiter) ApplyLimits(limits HedgeLimits) error {
	if !validHedgeLimits(limits) {
		return ErrInvalidArgument
	}
	a.mu.Lock()
	a.limits = limits
	a.mu.Unlock()
	return nil
}

// Limits returns the bounds the arbiter was built with.
func (a *HedgeArbiter) Limits() HedgeLimits {
	a.mu.RLock()
	limits := a.limits
	a.mu.RUnlock()
	return limits
}

// Sequence reports the next logical sequence number.
func (a *HedgeArbiter) Sequence() uint64 {
	a.mu.RLock()
	seq := a.seq
	a.mu.RUnlock()
	return seq
}

// rejectLocked records a rejected mutation. The caller holds a.mu.
func (a *HedgeArbiter) rejectLocked(err error) error {
	a.stats.Rejected++
	return err
}

// nextSequenceLocked reserves one logical sequence number. The caller holds
// a.mu.
func (a *HedgeArbiter) nextSequenceLocked() uint64 {
	seq := a.seq
	a.seq++
	return seq
}

// lookupFlightLocked finds a live flight or reports the correct terminal
// error for a released tombstone. The caller holds a.mu.
func (a *HedgeArbiter) lookupFlightLocked(requestID string) (*flightEntry, error) {
	if flight, ok := a.flights[requestID]; ok {
		return flight, nil
	}
	if _, ok := a.released[requestID]; ok {
		return nil, ErrFlightReleased
	}
	return nil, ErrFlightMissing
}

// AdmitFlight records one client request with its deadline.
func (a *HedgeArbiter) AdmitFlight(requestID string, deadlineMs int64) (FlightView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if requestID == "" || deadlineMs <= 0 || deadlineMs > a.limits.MaxDeadlineMs {
		return FlightView{}, a.rejectLocked(ErrInvalidArgument)
	}
	if _, exists := a.flights[requestID]; exists {
		return FlightView{}, a.rejectLocked(ErrFlightExists)
	}
	if _, exists := a.released[requestID]; exists {
		return FlightView{}, a.rejectLocked(ErrFlightExists)
	}
	if a.activeFlights >= a.limits.MaxFlights {
		return FlightView{}, a.rejectLocked(ErrFlightCap)
	}

	seq := a.nextSequenceLocked()
	entry := &flightEntry{
		view: FlightView{
			RequestID:  requestID,
			Round:      1,
			DeadlineMs: deadlineMs,
			State:      FlightAdmitted,
			Sequence:   seq,
		},
		lastSeq: seq,
	}
	a.flights[requestID] = entry
	a.activeFlights++
	a.stats.Flights++
	a.stats.Admitted++
	return entry.view, nil
}

// DispatchLane opens one primary or hedge lane for an admitted flight.
func (a *HedgeArbiter) DispatchLane(requestID string, hedge bool) (LaneView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if requestID == "" {
		return LaneView{}, a.rejectLocked(ErrInvalidArgument)
	}
	flight, lookupErr := a.lookupFlightLocked(requestID)
	if lookupErr != nil {
		return LaneView{}, a.rejectLocked(lookupErr)
	}
	switch flight.view.State {
	case FlightAnswered:
		return LaneView{}, a.rejectLocked(ErrFlightAnswered)
	case FlightSealed:
		return LaneView{}, a.rejectLocked(ErrFlightSealed)
	case FlightExpired:
		return LaneView{}, a.rejectLocked(ErrFlightExpired)
	case FlightReleased:
		return LaneView{}, a.rejectLocked(ErrFlightReleased)
	}
	if hedge && flight.view.Lanes == 0 {
		return LaneView{}, a.rejectLocked(ErrPrimaryPending)
	}
	if flight.view.Lanes >= a.limits.MaxLanes {
		return LaneView{}, a.rejectLocked(ErrLaneCap)
	}
	if hedge && flight.liveHedge >= a.limits.MaxHedgeLanes {
		return LaneView{}, a.rejectLocked(ErrHedgeCap)
	}

	seq := a.nextSequenceLocked()
	ordinal := flight.view.Lanes + 1
	lane := &laneEntry{
		view: LaneView{
			LaneID:    "lane-" + strconv.FormatUint(seq, 10),
			RequestID: requestID,
			Round:     flight.view.Round,
			Ordinal:   ordinal,
			Hedge:     hedge,
			State:     LaneLaunched,
			Sequence:  seq,
		},
	}
	a.lanes[lane.view.LaneID] = lane
	flight.allLanes = append(flight.allLanes, lane)
	flight.view.Lanes = ordinal
	flight.view.Sequence = seq
	flight.lastSeq = seq
	if flight.view.State == FlightAdmitted {
		flight.view.State = FlightRacing
		a.stats.Racing++
	}
	if hedge {
		flight.liveHedge++
		flight.view.HedgeLanes = flight.liveHedge
		a.liveHedgeLanes++
	}
	a.stats.Lanes++
	return lane.view, nil
}

// validHedgeLimits reports whether the bounds are usable.
func validHedgeLimits(limits HedgeLimits) bool {
	return limits.MaxFlights > 0 && limits.MaxLanes > 0 &&
		limits.MaxHedgeLanes > 0 && limits.MaxDeadlineMs > 0
}

// currentLanesLocked returns the lanes belonging to the flight's current
// round. The caller holds a.mu.
func (a *HedgeArbiter) currentLanesLocked(flight *flightEntry) []*laneEntry {
	return flight.allLanes[flight.roundStart:]
}

func validFlightState(state string) bool {
	switch state {
	case FlightAdmitted, FlightRacing, FlightAnswered, FlightSealed, FlightExpired, FlightReleased:
		return true
	default:
		return false
	}
}

func validLaneState(state string) bool {
	switch state {
	case LaneLaunched, LaneAnswered, LaneSealed, LaneForfeited, LaneStale:
		return true
	default:
		return false
	}
}

func (s HedgeStats) nonNegative() bool {
	return s.Flights >= 0 && s.Admitted >= 0 && s.Racing >= 0 &&
		s.Answered >= 0 && s.Sealed >= 0 && s.Expired >= 0 &&
		s.Released >= 0 && s.Lanes >= 0 && s.HedgeLanes >= 0 &&
		s.Forfeited >= 0 && s.Stale >= 0 && s.Rejected >= 0
}

func sortedFlightIDs(flights map[string]*flightEntry) []string {
	ids := make([]string, 0, len(flights))
	for id := range flights {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedReleasedIDs(released map[string]struct{}) []string {
	ids := make([]string, 0, len(released))
	for id := range released {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the route guard.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrRouteExists     = errors.New("route already bound")
	ErrRouteNotFound   = errors.New("route not bound")
	ErrRouteCap        = errors.New("route capacity exhausted")
	ErrRouteBusy       = errors.New("route still owns an unsettled probe round")
	ErrRoundBusy       = errors.New("route already has an unsettled probe round")
	ErrProbeNotFound   = errors.New("probe not found")
	ErrProbeClosed     = errors.New("probe already settled")
	ErrProbeCap        = errors.New("active probe capacity exhausted")
	ErrStaleProbe      = errors.New("probe belongs to an older round")
	ErrStateConflict   = errors.New("route state does not allow the operation")
	ErrBadLedger       = errors.New("malformed ledger payload")
)

// Route states kept by the guard.
const (
	RouteServing = "serving"
	RouteTripped = "tripped"
	RouteProbing = "probing"
)

// Probe states kept by the guard.
const (
	ProbeAdmitted = "admitted"
	ProbeHealthy  = "healthy"
	ProbeFaulty   = "faulty"
	ProbeLapsed   = "lapsed"
)

// Reasons reported by one admission decision.
const (
	ReasonServing   = "serving"
	ReasonCooling   = "cooling"
	ReasonProbe     = "probe"
	ReasonRoundBusy = "round-busy"
)

// GuardLimits bounds one route guard. ProbeSlots is the number of probes one
// round opens; MaxActiveProbes bounds probes that are admitted but not
// settled.
type GuardLimits struct {
	MaxRoutes       int
	WindowSlots     int
	MinSamples      int
	FailureRate     int
	Cooldown        int64
	ProbeSlots      int
	MaxActiveProbes int
}

// RouteView is the externally visible state of one downstream route.
type RouteView struct {
	RouteID   string
	State     string
	Epoch     uint64
	Samples   int
	Failures  int
	RoundID   string
	TrippedAt int64
}

// Admission is the disposition of one request for a downstream route.
type Admission struct {
	RouteID string
	Allowed bool
	ProbeID string
	RoundID string
	Reason  string
	Epoch   uint64
}

// ProbeView is the externally visible state of one probe slot.
type ProbeView struct {
	ProbeID  string
	RouteID  string
	RoundID  string
	Slot     int
	State    string
	Epoch    uint64
	IssuedAt int64
}

// GuardStats counts the activity of one guard.
type GuardStats struct {
	Routes   int
	Serving  int
	Tripped  int
	Probing  int
	Rounds   int64
	Allowed  int64
	Rejected int64
	Issued   int64
	Healthy  int64
	Faulty   int64
	Lapsed   int64
}

// RouteGuard tracks the failure window, breaker epoch and probe round of every
// downstream route. A cooldown expiry opens one round with a fixed number of
// probe slots; the round decides the next route state as a whole.
type RouteGuard struct {
	cfg          GuardLimits
	mu           sync.Mutex
	seq          uint64
	routes       map[string]*routeEntry
	probes       map[string]*probeEntry
	stats        GuardStats
	activeProbes int
}

// routeEntry is one downstream route and the bookkeeping that is not part of
// its public view.
type routeEntry struct {
	view        RouteView
	window      []byte
	head        int
	windowCount int
	round       *roundEntry
	lastRound   *roundEntry
}

type roundEntry struct {
	id       string
	routeID  string
	epoch    uint64
	issuedAt int64
	capacity int
	issued   int
	settled  int
	healthy  int
	faulty   int
	lapsed   int
	closed   bool
	slots    []*probeEntry
}

// probeEntry is one probe slot and the bookkeeping that is not part of its
// public view.
type probeEntry struct {
	view  ProbeView
	round *roundEntry
}

// NewRouteGuard builds an empty guard with the given bounds.
func NewRouteGuard(limits GuardLimits) *RouteGuard {
	return &RouteGuard{
		cfg:    limits,
		seq:    1,
		routes: make(map[string]*routeEntry),
		probes: make(map[string]*probeEntry),
	}
}

func validGuardLimits(limits GuardLimits) bool {
	if limits.MaxRoutes <= 0 || limits.WindowSlots <= 0 || limits.MinSamples <= 0 {
		return false
	}
	if limits.MinSamples > limits.WindowSlots {
		return false
	}
	if limits.FailureRate <= 0 || limits.FailureRate > 100 {
		return false
	}
	if limits.Cooldown <= 0 || limits.ProbeSlots <= 0 || limits.MaxActiveProbes <= 0 {
		return false
	}
	return true
}

// ApplyLimits replaces the bounds of the guard. Invalid bounds leave the
// previous limits untouched.
func (g *RouteGuard) ApplyLimits(limits GuardLimits) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validGuardLimits(limits) {
		return ErrInvalidArgument
	}
	previousWindowSlots := g.cfg.WindowSlots
	g.cfg = limits
	if previousWindowSlots != limits.WindowSlots {
		for _, route := range g.routes {
			resizeWindowLocked(route, limits.WindowSlots)
		}
	}
	return nil
}

// Limits reports the bounds the guard currently uses.
func (g *RouteGuard) Limits() GuardLimits {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RouteOf returns the public view of one downstream route.
func (g *RouteGuard) RouteOf(routeID string) (RouteView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	route := g.routes[routeID]
	if route == nil {
		return RouteView{}, false
	}
	return route.view, true
}

// RouteIDs lists every downstream route known to the guard.
func (g *RouteGuard) RouteIDs() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	routeIDs := make([]string, 0, len(g.routes))
	for routeID := range g.routes {
		routeIDs = append(routeIDs, routeID)
	}
	sort.Strings(routeIDs)
	return routeIDs
}

// StateOf reports the breaker state of one route.
func (g *RouteGuard) StateOf(routeID string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	route := g.routes[routeID]
	if route == nil {
		return ""
	}
	return route.view.State
}

// EpochOf reports the breaker epoch of one route.
func (g *RouteGuard) EpochOf(routeID string) uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	route := g.routes[routeID]
	if route == nil {
		return 0
	}
	return route.view.Epoch
}

// WindowOf reports the number of samples and failures currently held for one
// route.
func (g *RouteGuard) WindowOf(routeID string) (int, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	route := g.routes[routeID]
	if route == nil {
		return 0, 0
	}
	return route.view.Samples, route.view.Failures
}

// RoundProbes lists every probe slot opened for the current or most recent
// round of one route, in slot order.
func (g *RouteGuard) RoundProbes(routeID string) []ProbeView {
	g.mu.Lock()
	defer g.mu.Unlock()
	route := g.routes[routeID]
	if route == nil {
		return nil
	}
	round := route.round
	if round == nil {
		round = route.lastRound
	}
	if round == nil {
		return nil
	}
	probes := make([]ProbeView, 0, len(round.slots))
	for _, probe := range round.slots {
		if probe != nil {
			probes = append(probes, probe.view)
		}
	}
	return probes
}

// ProbeOf returns the public view of one probe slot.
func (g *RouteGuard) ProbeOf(probeID string) (ProbeView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	probe := g.probes[probeID]
	if probe == nil {
		return ProbeView{}, false
	}
	return probe.view, true
}

// TrippedCount reports how many routes are tripped.
func (g *RouteGuard) TrippedCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats.Tripped
}

// ProbingCount reports how many routes are probing.
func (g *RouteGuard) ProbingCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats.Probing
}

// Stats reports the counters of the guard.
func (g *RouteGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

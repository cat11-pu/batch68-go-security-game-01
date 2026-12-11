package task

import (
	"sort"
	"strconv"
)

// BindRoute records one downstream route in the serving state.
func (g *RouteGuard) BindRoute(routeID string, _ int64) (RouteView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if routeID == "" {
		return RouteView{}, ErrInvalidArgument
	}
	if _, exists := g.routes[routeID]; exists {
		return RouteView{}, ErrRouteExists
	}
	if len(g.routes) >= g.cfg.MaxRoutes {
		return RouteView{}, ErrRouteCap
	}

	route := &routeEntry{
		view: RouteView{
			RouteID: routeID,
			State:   RouteServing,
			Epoch:   1,
		},
		window: make([]byte, g.cfg.WindowSlots),
	}
	g.routes[routeID] = route
	g.stats.Routes = len(g.routes)
	g.stats.Serving++
	return route.view, nil
}

// UnbindRoute forgets one route that owns no unsettled probe round.
func (g *RouteGuard) UnbindRoute(routeID string, _ int64) (RouteView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	route := g.routes[routeID]
	if route == nil {
		return RouteView{}, ErrRouteNotFound
	}
	if route.round != nil {
		return RouteView{}, ErrRouteBusy
	}

	view := route.view
	for probeID, probe := range g.probes {
		if probe.view.RouteID == routeID {
			delete(g.probes, probeID)
		}
	}
	delete(g.routes, routeID)
	g.stats.Routes = len(g.routes)
	g.adjustStateCountLocked(view.State, -1)
	return view, nil
}

// Observe records one request outcome in the failure window of a serving
// route. The rate check trips the route as soon as the minimum sample count is
// reached and the configured failure rate is met.
func (g *RouteGuard) Observe(routeID string, healthy bool, now int64) (RouteView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	route := g.routes[routeID]
	if route == nil {
		return RouteView{}, ErrRouteNotFound
	}
	if route.view.State != RouteServing {
		return RouteView{}, ErrStateConflict
	}

	g.recordWindowLocked(route, healthy)
	limits := g.cfg
	if route.view.Samples >= limits.MinSamples &&
		route.view.Failures*100 >= limits.FailureRate*route.view.Samples {
		g.tripServingRouteLocked(route, now)
	}
	return route.view, nil
}

// Admit decides whether one request may reach a downstream route. A tripped
// route whose cooldown has elapsed opens a probe round and hands out its free
// probe slots; further requests wait until the round settles.
func (g *RouteGuard) Admit(routeID string, now int64) (Admission, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	route := g.routes[routeID]
	if route == nil {
		return Admission{}, ErrRouteNotFound
	}

	switch route.view.State {
	case RouteServing:
		g.stats.Allowed++
		return Admission{
			RouteID: routeID,
			Allowed: true,
			Reason:  ReasonServing,
			Epoch:   route.view.Epoch,
		}, nil

	case RouteTripped:
		if now < route.view.TrippedAt+g.cfg.Cooldown {
			g.stats.Rejected++
			return Admission{
				RouteID: routeID,
				Allowed: false,
				Reason:  ReasonCooling,
				Epoch:   route.view.Epoch,
			}, nil
		}
		if g.activeProbes >= g.cfg.MaxActiveProbes {
			return Admission{}, ErrProbeCap
		}
		round := g.newRoundLocked(route, now)
		probe := g.addProbeSlotLocked(route, round, now)
		g.stats.Allowed++
		return probeAdmissionLocked(routeID, probe), nil

	case RouteProbing:
		round := route.round
		if round == nil {
			return Admission{}, ErrStateConflict
		}
		if round.issued >= round.capacity {
			g.stats.Rejected++
			return Admission{
				RouteID: routeID,
				Allowed: false,
				Reason:  ReasonRoundBusy,
				Epoch:   route.view.Epoch,
			}, nil
		}
		if g.activeProbes >= g.cfg.MaxActiveProbes {
			return Admission{}, ErrProbeCap
		}
		probe := g.addProbeSlotLocked(route, round, now)
		g.stats.Allowed++
		return probeAdmissionLocked(routeID, probe), nil

	default:
		return Admission{}, ErrStateConflict
	}
}

// OpenProbeRound opens every probe slot of a new round for a tripped route
// with no unsettled round.
func (g *RouteGuard) OpenProbeRound(routeID string, now int64) ([]ProbeView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	route := g.routes[routeID]
	if route == nil {
		return nil, ErrRouteNotFound
	}
	if route.view.State == RouteProbing || route.round != nil {
		return nil, ErrRoundBusy
	}
	if route.view.State != RouteTripped {
		return nil, ErrStateConflict
	}
	if g.activeProbes+g.cfg.ProbeSlots > g.cfg.MaxActiveProbes {
		return nil, ErrProbeCap
	}

	round := g.newRoundLocked(route, now)
	probes := make([]ProbeView, 0, round.capacity)
	for range round.capacity {
		probe := g.addProbeSlotLocked(route, round, now)
		probes = append(probes, probe.view)
	}
	return probes, nil
}

// SettleProbe settles one probe slot with its observed outcome. One faulty
// slot re-trips the route; the round closes once every slot is settled.
func (g *RouteGuard) SettleProbe(probeID string, healthy bool, now int64) (RouteView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	probe := g.probes[probeID]
	if probe == nil {
		return RouteView{}, ErrProbeNotFound
	}
	if probe.view.State != ProbeAdmitted {
		return RouteView{}, ErrProbeClosed
	}

	round := probe.round
	route := g.routes[probe.view.RouteID]
	if round == nil || round.closed || route == nil || route.round != round ||
		route.view.Epoch != probe.view.Epoch {
		return RouteView{}, ErrStaleProbe
	}

	if healthy {
		probe.view.State = ProbeHealthy
		round.healthy++
		g.stats.Healthy++
	} else {
		probe.view.State = ProbeFaulty
		round.faulty++
		g.stats.Faulty++
	}
	round.settled++
	g.activeProbes--

	if !healthy {
		return g.abortRoundLocked(route, round, now), nil
	}
	if round.issued == round.capacity && round.settled == round.capacity {
		return g.completeRoundHealthyLocked(route, round), nil
	}
	return route.view, nil
}

// LapseProbes expires active probe slots whose issue time plus the cooldown
// has passed and reports the slots that were lapsed.
func (g *RouteGuard) LapseProbes(now int64) ([]ProbeView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	var expired []*probeEntry
	for _, probe := range g.probes {
		if probe.view.State != ProbeAdmitted || probe.round == nil || probe.round.closed {
			continue
		}
		route := g.routes[probe.view.RouteID]
		if route == nil || route.round != probe.round {
			continue
		}
		if now < probe.view.IssuedAt+g.cfg.Cooldown {
			continue
		}

		probe.view.State = ProbeLapsed
		probe.round.settled++
		probe.round.lapsed++
		g.activeProbes--
		g.stats.Lapsed++
		expired = append(expired, probe)
	}

	for _, probe := range expired {
		round := probe.round
		route := g.routes[probe.view.RouteID]
		if route != nil && route.round == round && !round.closed {
			g.abortRoundLocked(route, round, now)
		}
	}

	sort.SliceStable(expired, func(i, j int) bool {
		left := expired[i].view
		right := expired[j].view
		if left.RouteID != right.RouteID {
			return left.RouteID < right.RouteID
		}
		return left.Slot < right.Slot
	})

	views := make([]ProbeView, 0, len(expired))
	for _, probe := range expired {
		views = append(views, probe.view)
	}
	return views, nil
}

// ForceTrip moves one route to the tripped state for an operator and closes
// any unsettled round.
func (g *RouteGuard) ForceTrip(routeID string, now int64) (RouteView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	route := g.routes[routeID]
	if route == nil {
		return RouteView{}, ErrRouteNotFound
	}
	if route.round != nil {
		g.detachRoundLocked(route, route.round)
	}

	g.setStateLocked(route, RouteTripped)
	route.view.Epoch++
	route.view.TrippedAt = now
	route.view.RoundID = ""
	return route.view, nil
}

// ForceServe moves one route back to the serving state for an operator,
// clears its failure window and closes any unsettled round.
func (g *RouteGuard) ForceServe(routeID string) (RouteView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	route := g.routes[routeID]
	if route == nil {
		return RouteView{}, ErrRouteNotFound
	}
	previousState := route.view.State
	if route.round != nil {
		g.detachRoundLocked(route, route.round)
	}

	g.clearWindowLocked(route)
	g.setStateLocked(route, RouteServing)
	if previousState != RouteServing {
		route.view.Epoch++
	}
	route.view.RoundID = ""
	return route.view, nil
}

func probeAdmissionLocked(routeID string, probe *probeEntry) Admission {
	return Admission{
		RouteID: routeID,
		Allowed: true,
		ProbeID: probe.view.ProbeID,
		RoundID: probe.view.RoundID,
		Reason:  ReasonProbe,
		Epoch:   probe.view.Epoch,
	}
}

func (g *RouteGuard) nextIdentifierLocked(prefix string) string {
	identifier := g.seq
	g.seq++
	return prefix + strconv.FormatUint(identifier, 10)
}

func (g *RouteGuard) adjustStateCountLocked(state string, delta int) {
	switch state {
	case RouteServing:
		g.stats.Serving += delta
	case RouteTripped:
		g.stats.Tripped += delta
	case RouteProbing:
		g.stats.Probing += delta
	}
}

func (g *RouteGuard) setStateLocked(route *routeEntry, state string) {
	previous := route.view.State
	if previous == state {
		return
	}
	g.adjustStateCountLocked(previous, -1)
	g.adjustStateCountLocked(state, 1)
	route.view.State = state
}

func (g *RouteGuard) newRoundLocked(route *routeEntry, now int64) *roundEntry {
	roundID := g.nextIdentifierLocked("round-")
	round := &roundEntry{
		id:       roundID,
		routeID:  route.view.RouteID,
		epoch:    route.view.Epoch,
		issuedAt: now,
		capacity: g.cfg.ProbeSlots,
		slots:    make([]*probeEntry, 0, g.cfg.ProbeSlots),
	}
	route.round = round
	route.view.RoundID = roundID
	g.setStateLocked(route, RouteProbing)
	g.stats.Rounds++
	return round
}

func (g *RouteGuard) addProbeSlotLocked(route *routeEntry, round *roundEntry, now int64) *probeEntry {
	slot := round.issued
	probeID := g.nextIdentifierLocked("probe-")
	probe := &probeEntry{
		view: ProbeView{
			ProbeID:  probeID,
			RouteID:  route.view.RouteID,
			RoundID:  round.id,
			Slot:     slot,
			State:    ProbeAdmitted,
			Epoch:    round.epoch,
			IssuedAt: now,
		},
		round: round,
	}
	g.probes[probeID] = probe
	round.slots = append(round.slots, probe)
	round.issued++
	g.activeProbes++
	g.stats.Issued++
	return probe
}

func (g *RouteGuard) recordWindowLocked(route *routeEntry, healthy bool) {
	slots := g.cfg.WindowSlots
	if len(route.window) != slots {
		resizeWindowLocked(route, slots)
	}

	index := route.head
	if route.windowCount >= slots {
		route.view.Failures -= int(route.window[index])
	} else {
		route.windowCount++
		route.view.Samples = route.windowCount
	}

	if healthy {
		route.window[index] = 0
	} else {
		route.window[index] = 1
		route.view.Failures++
	}
	route.head = (index + 1) % slots
}

func resizeWindowLocked(route *routeEntry, slots int) {
	if slots <= 0 {
		slots = 1
	}
	oldWindow := route.window
	oldSlots := len(oldWindow)

	ordered := make([]byte, 0, route.windowCount)
	start := route.head
	if route.windowCount < oldSlots {
		start = 0
	}
	for index := 0; index < route.windowCount && index < oldSlots; index++ {
		ordered = append(ordered, oldWindow[(start+index)%oldSlots])
	}
	if len(ordered) > slots {
		ordered = ordered[len(ordered)-slots:]
	}

	window := make([]byte, slots)
	copy(window, ordered)
	route.window = window
	route.windowCount = len(ordered)
	route.head = route.windowCount % slots

	failures := 0
	for _, outcome := range ordered {
		failures += int(outcome)
	}
	route.view.Samples = route.windowCount
	route.view.Failures = failures
}

func (g *RouteGuard) clearWindowLocked(route *routeEntry) {
	for index := range route.window {
		route.window[index] = 0
	}
	route.head = 0
	route.windowCount = 0
	route.view.Samples = 0
	route.view.Failures = 0
}

func (g *RouteGuard) tripServingRouteLocked(route *routeEntry, now int64) {
	g.setStateLocked(route, RouteTripped)
	route.view.Epoch++
	route.view.TrippedAt = now
	route.view.RoundID = ""
}

func (g *RouteGuard) detachRoundLocked(route *routeEntry, round *roundEntry) {
	if route.lastRound != nil && route.lastRound != round {
		for _, previousProbe := range route.lastRound.slots {
			if previousProbe != nil {
				delete(g.probes, previousProbe.view.ProbeID)
			}
		}
	}

	round.closed = true
	for _, probe := range round.slots {
		if probe != nil && probe.view.State == ProbeAdmitted {
			g.activeProbes--
		}
	}
	route.lastRound = round
	route.round = nil
}

func (g *RouteGuard) abortRoundLocked(route *routeEntry, round *roundEntry, now int64) RouteView {
	g.detachRoundLocked(route, round)
	g.setStateLocked(route, RouteTripped)
	route.view.Epoch++
	route.view.TrippedAt = now
	route.view.RoundID = ""
	return route.view
}

func (g *RouteGuard) completeRoundHealthyLocked(route *routeEntry, round *roundEntry) RouteView {
	g.detachRoundLocked(route, round)
	g.clearWindowLocked(route)
	g.setStateLocked(route, RouteServing)
	route.view.Epoch++
	route.view.RoundID = ""
	return route.view
}

package task

// BindRoute records one downstream route in the serving state.
func (g *RouteGuard) BindRoute(routeID string, now int64) (RouteView, error) {
	return RouteView{}, errNotImplemented
}

// UnbindRoute forgets one route that owns no unsettled probe round.
func (g *RouteGuard) UnbindRoute(routeID string, now int64) (RouteView, error) {
	return RouteView{}, errNotImplemented
}

// Observe records one request outcome in the failure window of a serving
// route. The rate check trips the route as soon as the minimum sample count is
// reached and the configured failure rate is met.
func (g *RouteGuard) Observe(routeID string, healthy bool, now int64) (RouteView, error) {
	return RouteView{}, errNotImplemented
}

// Admit decides whether one request may reach a downstream route. A tripped
// route whose cooldown has elapsed opens a probe round and hands out its free
// probe slots; further requests wait until the round settles.
func (g *RouteGuard) Admit(routeID string, now int64) (Admission, error) {
	return Admission{}, errNotImplemented
}

// OpenProbeRound opens every probe slot of a new round when the cooldown of a
// tripped route has elapsed and no round is unsettled.
func (g *RouteGuard) OpenProbeRound(routeID string, now int64) ([]ProbeView, error) {
	return nil, errNotImplemented
}

// SettleProbe settles one probe slot with its observed outcome. One faulty slot
// re-trips the route; the round closes once every slot is settled.
func (g *RouteGuard) SettleProbe(probeID string, healthy bool, now int64) (RouteView, error) {
	return RouteView{}, errNotImplemented
}

// LapseProbes expires probe slots whose issue time plus the cooldown has
// passed and reports the slots that were lapsed.
func (g *RouteGuard) LapseProbes(now int64) ([]ProbeView, error) {
	return nil, errNotImplemented
}

// ForceTrip moves one route to the tripped state for an operator and closes any
// unsettled round.
func (g *RouteGuard) ForceTrip(routeID string, now int64) (RouteView, error) {
	return RouteView{}, errNotImplemented
}

// ForceServe moves one route back to the serving state for an operator, clears
// its failure window and closes any unsettled round.
func (g *RouteGuard) ForceServe(routeID string) (RouteView, error) {
	return RouteView{}, errNotImplemented
}

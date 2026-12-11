package task

// AdvertisePrefix records one prefix advertisement from an origin session.
// The session must be current and the sequence must be newer than any
// advertisement or withdrawal already accepted for the same origin and prefix.
func (m *RouteFibMesh) AdvertisePrefix(origin string, session uint64, prefix string, prefixLen, metric int, seq uint64) (Advertisement, error) {
	return Advertisement{}, errNotImplemented
}

// WithdrawPrefix removes one advertisement from an origin session and
// reselects the remaining best route for the prefix.
func (m *RouteFibMesh) WithdrawPrefix(origin string, session uint64, prefix string, prefixLen int, seq uint64) (Advertisement, error) {
	return Advertisement{}, errNotImplemented
}

// RouteOf reports the selected route of one prefix.
func (m *RouteFibMesh) RouteOf(prefix string, prefixLen int) (InstalledRoute, bool) {
	return InstalledRoute{}, false
}

// RoutesOfOrigin lists every advertisement carried by one origin session.
func (m *RouteFibMesh) RoutesOfOrigin(origin string) []InstalledRoute {
	return nil
}

// ResolvePacket resolves one packet address by longest matching prefix among
// the routes whose adjacency is up.
func (m *RouteFibMesh) ResolvePacket(address string) (ForwardDecision, error) {
	return ForwardDecision{}, errNotImplemented
}

// ForwardPacket resolves one packet address and records the forwarding
// decision.
func (m *RouteFibMesh) ForwardPacket(address string) (ForwardDecision, error) {
	return ForwardDecision{}, errNotImplemented
}

// PrefixCount reports how many prefixes carry at least one advertisement.
func (m *RouteFibMesh) PrefixCount() int {
	return 0
}

// AdjacencyCount reports how many adjacencies the mesh holds.
func (m *RouteFibMesh) AdjacencyCount() int {
	return 0
}

// OriginCount reports how many origin sessions are active.
func (m *RouteFibMesh) OriginCount() int {
	return 0
}

// Stats reports the counters of the mesh.
func (m *RouteFibMesh) Stats() FibStats {
	return FibStats{}
}

// ExportFib exports adjacencies, origin sessions, advertisements and
// counters.
func (m *RouteFibMesh) ExportFib() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadFib replaces the whole mesh state with an export.
func (m *RouteFibMesh) LoadFib(data []byte) error {
	return errNotImplemented
}

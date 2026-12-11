package task

import "encoding/json"

// OpenRoute starts tracking one inbound route window. The route records the
// keyring epoch it was opened under.
func (f *ForwardedTrust) OpenRoute(routeID, edgeAddr string) (Route, error) {
	if routeID == "" || edgeAddr == "" {
		f.mu.Lock()
		f.stats.Rejected++
		f.mu.Unlock()
		return Route{}, ErrInvalidArgument
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.routes[routeID]; ok {
		f.stats.Rejected++
		return Route{}, ErrRouteExists
	}
	if len(f.routes) >= f.limits.MaxRoutes {
		f.stats.Rejected++
		return Route{}, ErrRouteCap
	}

	claimCapacity := f.limits.MaxClaims
	if claimCapacity < 0 {
		claimCapacity = 0
	}
	if claimCapacity > 2 {
		claimCapacity = 2
	}
	entry := &routeEntry{
		route: Route{
			RouteID:  routeID,
			EdgeAddr: edgeAddr,
			Bytes:    len(edgeAddr),
			State:    RouteOpen,
			Epoch:    f.epoch,
		},
		claims: make([]claimEntry, 0, claimCapacity),
	}
	f.routes[routeID] = entry
	f.order = append(f.order, routeID)
	f.ticket++
	f.stats.Routes = len(f.routes)
	f.stats.Open++
	return entry.route, nil
}

// ClaimHop appends one forwarded address claim to an open route. The key must
// be registered and usable, and the claim must stay inside the count and byte
// budgets.
func (f *ForwardedTrust) ClaimHop(routeID, addr, keyID string) (Route, error) {
	if routeID == "" || addr == "" || keyID == "" {
		f.mu.Lock()
		f.stats.Rejected++
		f.mu.Unlock()
		return Route{}, ErrInvalidArgument
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	entry, ok := f.routes[routeID]
	if !ok {
		f.stats.Rejected++
		return Route{}, ErrRouteNotFound
	}
	switch entry.route.State {
	case RouteDenied:
		f.stats.Rejected++
		return Route{}, ErrRouteDenied
	case RouteSealed:
		f.stats.Rejected++
		return Route{}, ErrRouteSealed
	}

	key, ok := f.keys[keyID]
	if !ok {
		f.stats.Rejected++
		return Route{}, ErrKeyNotFound
	}
	if !key.Usable {
		f.stats.Rejected++
		return Route{}, ErrKeyRevoked
	}
	if entry.route.Epoch != f.epoch {
		f.stats.Rejected++
		return Route{}, ErrStaleEpoch
	}
	if len(entry.claims) >= f.limits.MaxClaims {
		f.stats.Rejected++
		return Route{}, ErrClaimLimit
	}
	if routeClaimBytes(entry)+len(addr) > f.limits.MaxClaimBytes {
		f.stats.Rejected++
		return Route{}, ErrClaimBudget
	}

	entry.claims = append(entry.claims, claimEntry{addr: addr, keyID: keyID})
	entry.route.Hops = len(entry.claims)
	entry.route.Bytes += len(addr)
	f.stats.Claims++
	f.stats.ClaimBytes += int64(len(addr))
	return entry.route, nil
}

// SealRoute resolves the origin of one open route. Claims are walked from the
// closest hop outward; the first claim whose key weight falls below the trust
// floor becomes the origin. A seal that cannot resolve the origin inside the
// inspection budget is rejected.
func (f *ForwardedTrust) SealRoute(routeID string) (RouteSeal, error) {
	if routeID == "" {
		f.mu.Lock()
		f.stats.Rejected++
		f.mu.Unlock()
		return RouteSeal{}, ErrInvalidArgument
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	entry, ok := f.routes[routeID]
	if !ok {
		f.stats.Rejected++
		return RouteSeal{}, ErrRouteNotFound
	}
	switch entry.route.State {
	case RouteDenied:
		f.stats.Rejected++
		return RouteSeal{}, ErrRouteDenied
	case RouteSealed:
		f.stats.Rejected++
		return RouteSeal{}, ErrRouteSealed
	}
	if entry.route.Epoch != f.epoch {
		f.stats.Rejected++
		return RouteSeal{}, ErrStaleEpoch
	}
	if len(entry.claims) == 0 {
		f.stats.Rejected++
		return RouteSeal{}, ErrNoClaims
	}

	inspect := f.limits.MaxInspect
	if inspect > hardMaxInspect {
		inspect = hardMaxInspect
	}
	if inspect > len(entry.claims) {
		inspect = len(entry.claims)
	}

	originIndex := -1
	origin := ""
	hops := 0
	for i := len(entry.claims) - 1; i >= len(entry.claims)-inspect; i-- {
		if originIndex >= 0 {
			continue
		}
		key, ok := f.keys[entry.claims[i].keyID]
		if !ok {
			f.stats.Rejected++
			return RouteSeal{}, ErrBadLedger
		}
		if !key.Usable {
			f.stats.Rejected++
			return RouteSeal{}, ErrStaleEpoch
		}
		if key.Weight < f.limits.MinWeight {
			originIndex = i
			origin = entry.claims[i].addr
			continue
		}
		hops++
	}
	if originIndex < 0 {
		if inspect != len(entry.claims) {
			f.stats.Rejected++
			return RouteSeal{}, ErrInspectBudget
		}
		originIndex = 0
		origin = entry.claims[0].addr
		hops = inspect - 1
	}

	seal := RouteSeal{
		RouteID:   routeID,
		Origin:    origin,
		Hops:      hops,
		Inspected: inspect,
		Truncated: originIndex > 0,
		Epoch:     entry.route.Epoch,
		Bytes:     entry.route.Bytes,
	}
	entry.seal = seal
	entry.route.State = RouteSealed
	f.ticket++
	f.stats.Sealed++
	f.stats.Seals++
	f.stats.Inspects += int64(inspect)
	if seal.Truncated {
		f.stats.Truncated++
	}
	return seal, nil
}

// DenyRoute marks one open route as denied. A denied route accepts no further
// claims and cannot be sealed.
func (f *ForwardedTrust) DenyRoute(routeID, reason string) (Route, error) {
	if routeID == "" {
		f.mu.Lock()
		f.stats.Rejected++
		f.mu.Unlock()
		return Route{}, ErrInvalidArgument
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	entry, ok := f.routes[routeID]
	if !ok {
		f.stats.Rejected++
		return Route{}, ErrRouteNotFound
	}
	switch entry.route.State {
	case RouteDenied:
		f.stats.Rejected++
		return Route{}, ErrRouteDenied
	case RouteSealed:
		f.stats.Rejected++
		return Route{}, ErrRouteSealed
	}

	entry.route.State = RouteDenied
	f.stats.Denied++
	return entry.route, nil
}

// DropRoute removes one route window from the guard.
func (f *ForwardedTrust) DropRoute(routeID string) (Route, error) {
	if routeID == "" {
		f.mu.Lock()
		f.stats.Rejected++
		f.mu.Unlock()
		return Route{}, ErrInvalidArgument
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	entry, ok := f.routes[routeID]
	if !ok {
		f.stats.Rejected++
		return Route{}, ErrRouteNotFound
	}
	delete(f.routes, routeID)
	for i, id := range f.order {
		if id == routeID {
			copy(f.order[i:], f.order[i+1:])
			f.order = f.order[:len(f.order)-1]
			break
		}
	}
	f.stats.Routes = len(f.routes)
	f.stats.Dropped++
	return entry.route, nil
}

// SealOf reports the seal result of one route.
func (f *ForwardedTrust) SealOf(routeID string) (RouteSeal, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	entry, ok := f.routes[routeID]
	if !ok || entry.route.State != RouteSealed {
		return RouteSeal{}, false
	}
	return entry.seal, true
}

// OriginOf reports the resolved origin address of one route.
func (f *ForwardedTrust) OriginOf(routeID string) string {
	f.mu.RLock()
	defer f.mu.RUnlock()

	entry, ok := f.routes[routeID]
	if !ok || entry.route.State != RouteSealed {
		return ""
	}
	return entry.seal.Origin
}

// ClaimsOf lists the forwarded claims of one route in delivery order.
func (f *ForwardedTrust) ClaimsOf(routeID string) []HopClaim {
	f.mu.RLock()
	defer f.mu.RUnlock()

	entry, ok := f.routes[routeID]
	if !ok {
		return nil
	}
	claims := make([]HopClaim, len(entry.claims))
	for i := range entry.claims {
		claims[i] = HopClaim{
			RouteID:  routeID,
			Position: i,
			Addr:     entry.claims[i].addr,
			KeyID:    entry.claims[i].keyID,
			Bytes:    len(entry.claims[i].addr),
		}
	}
	return claims
}

// ClaimAt reports the claim at one position of a route.
func (f *ForwardedTrust) ClaimAt(routeID string, position int) (HopClaim, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	entry, ok := f.routes[routeID]
	if !ok || position < 0 || position >= len(entry.claims) {
		return HopClaim{}, false
	}
	claim := entry.claims[position]
	return HopClaim{
		RouteID:  routeID,
		Position: position,
		Addr:     claim.addr,
		KeyID:    claim.keyID,
		Bytes:    len(claim.addr),
	}, true
}

// ExportLedger exports the keyring, route windows, claims, seals and counters
// as an opaque byte string.
func (f *ForwardedTrust) ExportLedger() ([]byte, error) {
	f.mu.RLock()
	snap := ledgerSnapshot{
		Limits: f.limits,
		Ticket: f.ticket,
		Epoch:  f.epoch,
		Keys:   make([]KeyView, 0, len(f.keyOrder)),
		Routes: make([]routeSnapshot, 0, len(f.order)),
		Seals:  make([]RouteSeal, 0),
		Stats:  f.stats,
	}
	for _, keyID := range f.keyOrder {
		if key, ok := f.keys[keyID]; ok {
			snap.Keys = append(snap.Keys, *key)
		}
	}
	for _, routeID := range f.order {
		entry, ok := f.routes[routeID]
		if !ok {
			continue
		}
		claims := make([]HopClaim, len(entry.claims))
		for i := range entry.claims {
			claims[i] = HopClaim{
				RouteID:  routeID,
				Position: i,
				Addr:     entry.claims[i].addr,
				KeyID:    entry.claims[i].keyID,
				Bytes:    len(entry.claims[i].addr),
			}
		}
		snap.Routes = append(snap.Routes, routeSnapshot{Route: entry.route, Claims: claims})
		if entry.route.State == RouteSealed {
			snap.Seals = append(snap.Seals, entry.seal)
		}
	}
	f.mu.RUnlock()

	return marshalLedgerSnapshot(snap)
}

// LoadLedger replaces the whole guard state with an exported ledger after
// validating the complete payload. A malformed payload leaves the guard
// untouched.
func (f *ForwardedTrust) LoadLedger(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedger
	}
	var snap ledgerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadLedger
	}
	next, err := restoreLedger(snap)
	if err != nil {
		return ErrBadLedger
	}

	f.mu.Lock()
	f.limits = next.limits
	f.ticket = next.ticket
	f.epoch = next.epoch
	f.routes = next.routes
	f.keys = next.keys
	f.order = next.order
	f.keyOrder = next.keyOrder
	f.usableKeys = next.usableKeys
	f.stats = next.stats
	f.mu.Unlock()
	return nil
}

// ledgerSnapshot is the internal form sealed inside the opaque ledger
// envelope. It carries the keyring epoch and claim order so a loaded guard
// resolves the same origins.
type ledgerSnapshot struct {
	Limits EdgeLimits
	Ticket uint64
	Epoch  uint64
	Keys   []KeyView
	Routes []routeSnapshot
	Seals  []RouteSeal
	Stats  RouteStats
}

// routeSnapshot is the serialized state of one route window.
type routeSnapshot struct {
	Route  Route
	Claims []HopClaim
}

// marshalLedgerSnapshot encodes the payload that ExportLedger seals into its
// opaque envelope.
func marshalLedgerSnapshot(snap ledgerSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// routeClaimBytes is the cumulative address claim budget used by a route. The
// edge address itself is accounting bytes on Route.Bytes, but not part of the
// claim byte budget.
func routeClaimBytes(entry *routeEntry) int {
	return entry.route.Bytes - len(entry.route.EdgeAddr)
}

// restoreLedger validates a snapshot and builds a fresh state. It never
// mutates the receiver, which is what makes a failed load atomic.
func restoreLedger(snap ledgerSnapshot) (*ForwardedTrust, error) {
	if !validEdgeLimits(snap.Limits) || snap.Ticket == 0 || snap.Epoch == 0 {
		return nil, ErrBadLedger
	}

	keys := make(map[string]*KeyView, len(snap.Keys))
	keyOrder := make([]string, 0, len(snap.Keys))
	usableKeys := 0
	for i := range snap.Keys {
		key := snap.Keys[i]
		if key.KeyID == "" || key.Weight <= 0 || key.Epoch == 0 || key.Epoch > snap.Epoch {
			return nil, ErrBadLedger
		}
		if _, exists := keys[key.KeyID]; exists {
			return nil, ErrBadLedger
		}
		copy := key
		keys[key.KeyID] = &copy
		keyOrder = append(keyOrder, key.KeyID)
		if key.Usable {
			usableKeys++
		}
	}

	routes := make(map[string]*routeEntry, len(snap.Routes))
	order := make([]string, 0, len(snap.Routes))
	var claimCount int64
	var claimBytes int64
	for i := range snap.Routes {
		serialized := snap.Routes[i]
		route := serialized.Route
		if route.RouteID == "" || route.EdgeAddr == "" || route.Epoch == 0 || route.Epoch > snap.Epoch {
			return nil, ErrBadLedger
		}
		if route.State != RouteOpen && route.State != RouteSealed && route.State != RouteDenied {
			return nil, ErrBadLedger
		}
		if route.Hops != len(serialized.Claims) {
			return nil, ErrBadLedger
		}
		if _, exists := routes[route.RouteID]; exists {
			return nil, ErrBadLedger
		}

		entry := &routeEntry{
			route:  route,
			claims: make([]claimEntry, 0, len(serialized.Claims)),
		}
		expectedBytes := len(route.EdgeAddr)
		for position := range serialized.Claims {
			claim := serialized.Claims[position]
			if claim.RouteID != route.RouteID || claim.Position != position ||
				claim.Addr == "" || claim.KeyID == "" || claim.Bytes != len(claim.Addr) {
				return nil, ErrBadLedger
			}
			if _, exists := keys[claim.KeyID]; !exists {
				return nil, ErrBadLedger
			}
			entry.claims = append(entry.claims, claimEntry{addr: claim.Addr, keyID: claim.KeyID})
			expectedBytes += len(claim.Addr)
			claimCount++
			claimBytes += int64(len(claim.Addr))
		}
		if route.Bytes != expectedBytes {
			return nil, ErrBadLedger
		}
		routes[route.RouteID] = entry
		order = append(order, route.RouteID)
	}

	sealed := 0
	for _, entry := range routes {
		if entry.route.State == RouteSealed {
			sealed++
		}
	}
	seenSeals := make(map[string]struct{}, len(snap.Seals))
	var persistedInspects int64
	var persistedTruncated int64
	for _, seal := range snap.Seals {
		if seal.RouteID == "" {
			return nil, ErrBadLedger
		}
		if _, exists := seenSeals[seal.RouteID]; exists {
			return nil, ErrBadLedger
		}
		entry, exists := routes[seal.RouteID]
		if !exists || entry.route.State != RouteSealed {
			return nil, ErrBadLedger
		}
		expected, ok := resolveStoredSeal(entry, seal)
		if !ok || expected != seal {
			return nil, ErrBadLedger
		}
		entry.seal = seal
		seenSeals[seal.RouteID] = struct{}{}
		persistedInspects += int64(seal.Inspected)
		if seal.Truncated {
			persistedTruncated++
		}
	}
	if len(seenSeals) != sealed {
		return nil, ErrBadLedger
	}

	stats := snap.Stats
	if stats.Routes != len(routes) || stats.Keys != len(keys) {
		return nil, ErrBadLedger
	}
	if !validRouteStats(stats, claimCount, claimBytes, persistedInspects, persistedTruncated, routes) {
		return nil, ErrBadLedger
	}

	return &ForwardedTrust{
		limits:     snap.Limits,
		ticket:     snap.Ticket,
		epoch:      snap.Epoch,
		routes:     routes,
		keys:       keys,
		order:      order,
		keyOrder:   keyOrder,
		usableKeys: usableKeys,
		stats:      stats,
	}, nil
}

// resolveStoredSeal verifies the structural invariants of a persisted seal
// against its claim order. Key weights are deliberately not re-evaluated here:
// a valid seal may predate a later trust-floor change, while the persisted
// origin is the authoritative result of the historical decision.
func resolveStoredSeal(entry *routeEntry, seal RouteSeal) (RouteSeal, bool) {
	if len(entry.claims) == 0 || seal.Inspected <= 0 || seal.Inspected > hardMaxInspect || seal.Inspected > len(entry.claims) || seal.Hops < 0 {
		return RouteSeal{}, false
	}
	originIndex := len(entry.claims) - 1 - seal.Hops
	if originIndex < 0 || originIndex < len(entry.claims)-seal.Inspected {
		return RouteSeal{}, false
	}
	if originIndex == 0 && seal.Inspected != len(entry.claims) {
		return RouteSeal{}, false
	}
	if seal.Origin != entry.claims[originIndex].addr {
		return RouteSeal{}, false
	}
	return RouteSeal{
		RouteID:   entry.route.RouteID,
		Origin:    entry.claims[originIndex].addr,
		Hops:      seal.Hops,
		Inspected: seal.Inspected,
		Truncated: originIndex > 0,
		Epoch:     entry.route.Epoch,
		Bytes:     entry.route.Bytes,
	}, true
}

func validRouteStats(stats RouteStats, claimCount, claimBytes, persistedInspects, persistedTruncated int64, routes map[string]*routeEntry) bool {
	if stats.Routes < 0 || stats.Open < 0 || stats.Sealed < 0 || stats.Denied < 0 ||
		stats.Dropped < 0 || stats.Truncated < 0 || stats.Keys < 0 ||
		stats.Claims < 0 || stats.ClaimBytes < 0 || stats.Inspects < 0 ||
		stats.Seals < 0 || stats.Rejected < 0 || stats.Revocations < 0 {
		return false
	}
	open := 0
	sealed := 0
	denied := 0
	for _, entry := range routes {
		switch entry.route.State {
		case RouteOpen:
			open++
		case RouteSealed:
			sealed++
		case RouteDenied:
			denied++
		}
	}
	return stats.Claims >= claimCount &&
		stats.ClaimBytes >= claimBytes &&
		stats.Open >= open &&
		stats.Open >= stats.Sealed &&
		stats.Open >= stats.Denied &&
		stats.Sealed >= sealed &&
		stats.Sealed == int(stats.Seals) &&
		stats.Denied >= denied &&
		stats.Seals >= int64(sealed) &&
		stats.Inspects >= persistedInspects &&
		stats.Truncated >= int(persistedTruncated) &&
		stats.Truncated <= stats.Sealed
}

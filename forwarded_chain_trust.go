package task

import (
	"errors"
	"sync"
)

// Errors reported by the forwarded chain guard.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrKeyExists       = errors.New("attestation key already registered")
	ErrKeyNotFound     = errors.New("attestation key not registered")
	ErrKeyRevoked      = errors.New("attestation key is revoked")
	ErrKeyCap          = errors.New("attestation key capacity exhausted")
	ErrRouteExists     = errors.New("route already opened")
	ErrRouteNotFound   = errors.New("route not found")
	ErrRouteCap        = errors.New("route capacity exhausted")
	ErrRouteSealed     = errors.New("route is already sealed")
	ErrRouteDenied     = errors.New("route is denied")
	ErrNoClaims        = errors.New("route has no hop claims")
	ErrClaimLimit      = errors.New("hop claim count exceeds the limit")
	ErrClaimBudget     = errors.New("hop claim bytes exceed the budget")
	ErrInspectBudget   = errors.New("seal inspection budget exhausted")
	ErrStaleEpoch      = errors.New("attestation epoch is stale")
	ErrBadLedger       = errors.New("malformed ledger")
)

// Route states kept by the guard.
const (
	RouteOpen   = "open"
	RouteSealed = "sealed"
	RouteDenied = "denied"
)

// EdgeLimits bounds one ingress edge guard. MaxClaims is the per-route claim
// count, MaxClaimBytes the cumulative address bytes a route may claim, and
// MaxInspect the number of claims one seal may inspect. MinWeight is the trust
// floor a claim key must reach to be treated as an attested hop.
type EdgeLimits struct {
	MaxRoutes     int
	MaxKeys       int
	MaxClaims     int
	MaxClaimBytes int
	MaxInspect    int
	MinWeight     int
}

// KeyView is the externally visible state of one attestation key.
type KeyView struct {
	KeyID  string
	Weight int
	Epoch  uint64
	Usable bool
}

// Route is the externally visible state of one inbound route window.
type Route struct {
	RouteID  string
	EdgeAddr string
	Hops     int
	Bytes    int
	State    string
	Epoch    uint64
}

// HopClaim is one forwarded address claim appended to a route.
type HopClaim struct {
	RouteID  string
	Position int
	Addr     string
	KeyID    string
	Bytes    int
}

// RouteSeal is the resolved outcome of one sealed route. Inspected reports how
// many claims the seal looked at, and Truncated reports whether claims farther
// out than the origin were dropped.
type RouteSeal struct {
	RouteID   string
	Origin    string
	Hops      int
	Inspected int
	Truncated bool
	Epoch     uint64
	Bytes     int
}

// RouteStats counts the activity of one guard.
type RouteStats struct {
	Routes      int
	Open        int
	Sealed      int
	Denied      int
	Dropped     int
	Truncated   int
	Keys        int
	Claims      int64
	ClaimBytes  int64
	Inspects    int64
	Seals       int64
	Rejected    int64
	Revocations int
}

// ForwardedTrust authenticates forwarded hop claims against a weighted keyring
// and seals the origin that survives the attestation walk.
type ForwardedTrust struct {
	limits EdgeLimits
	mu     sync.RWMutex
	ticket uint64
	epoch  uint64
	routes map[string]*routeEntry
	keys   map[string]*KeyView
	order  []string
	// keyOrder preserves registration order independently from route order.
	keyOrder   []string
	usableKeys int
	stats      RouteStats
}

// routeEntry is one route window and the state that is not part of its public
// view.
type routeEntry struct {
	route  Route
	claims []claimEntry
	seal   RouteSeal
}

// claimEntry is the compact resident form of a hop claim. The route id,
// position and address byte count are reconstructed from the route ledger so
// they do not have to be repeated for every claim.
type claimEntry struct {
	addr  string
	keyID string
}

// hardMaxInspect is the absolute ceiling for one seal. Early claims must be
// enough to establish the origin; scanning an unbounded spoofed tail would let
// an attacker turn sealing into linear work.
const hardMaxInspect = 24

// NewForwardedTrust builds an empty guard with the given bounds.
func NewForwardedTrust(limits EdgeLimits) *ForwardedTrust {
	routeCapacity := limits.MaxRoutes
	if routeCapacity < 0 {
		routeCapacity = 0
	}
	if routeCapacity > 65536 {
		routeCapacity = 65536
	}
	keyCapacity := limits.MaxKeys
	if keyCapacity < 0 {
		keyCapacity = 0
	}
	if keyCapacity > 4096 {
		keyCapacity = 4096
	}
	return &ForwardedTrust{
		limits:   limits,
		ticket:   1,
		epoch:    1,
		routes:   make(map[string]*routeEntry, routeCapacity),
		keys:     make(map[string]*KeyView, keyCapacity),
		order:    make([]string, 0, routeCapacity),
		keyOrder: make([]string, 0, keyCapacity),
	}
}

// ApplyLimits replaces the bounds of the guard. Every bound must be positive;
// a rejected update leaves the previous bounds in place.
func (f *ForwardedTrust) ApplyLimits(limits EdgeLimits) error {
	if !validEdgeLimits(limits) {
		return ErrInvalidArgument
	}
	f.mu.Lock()
	f.limits = limits
	f.mu.Unlock()
	return nil
}

// Limits returns the bounds the guard was built with.
func (f *ForwardedTrust) Limits() EdgeLimits {
	f.mu.RLock()
	limits := f.limits
	f.mu.RUnlock()
	return limits
}

// Ticket reports the next logical ticket handed to routes and seals.
func (f *ForwardedTrust) Ticket() uint64 {
	f.mu.RLock()
	ticket := f.ticket
	f.mu.RUnlock()
	return ticket
}

// RegisterKey records one attestation key with its trust weight. The weight
// must be positive.
func (f *ForwardedTrust) RegisterKey(keyID string, weight int) (KeyView, error) {
	if keyID == "" || weight <= 0 {
		f.mu.Lock()
		f.stats.Rejected++
		f.mu.Unlock()
		return KeyView{}, ErrInvalidArgument
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.keys[keyID]; ok {
		f.stats.Rejected++
		return KeyView{}, ErrKeyExists
	}
	if f.usableKeys >= f.limits.MaxKeys {
		f.stats.Rejected++
		return KeyView{}, ErrKeyCap
	}

	key := &KeyView{
		KeyID:  keyID,
		Weight: weight,
		Epoch:  f.epoch,
		Usable: true,
	}
	f.keys[keyID] = key
	f.keyOrder = append(f.keyOrder, keyID)
	f.usableKeys++
	f.stats.Keys = len(f.keys)
	return *key, nil
}

// RevokeKey revokes one attestation key and advances the keyring epoch. Routes
// opened under an older epoch can no longer be sealed.
func (f *ForwardedTrust) RevokeKey(keyID string) (KeyView, error) {
	if keyID == "" {
		f.mu.Lock()
		f.stats.Rejected++
		f.mu.Unlock()
		return KeyView{}, ErrInvalidArgument
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	key, ok := f.keys[keyID]
	if !ok {
		f.stats.Rejected++
		return KeyView{}, ErrKeyNotFound
	}
	if !key.Usable {
		f.stats.Rejected++
		return KeyView{}, ErrKeyRevoked
	}

	key.Usable = false
	f.usableKeys--
	f.epoch++
	f.stats.Revocations++
	return *key, nil
}

// Keys lists every registered attestation key in registration order,
// including revoked ones.
func (f *ForwardedTrust) Keys() []KeyView {
	f.mu.RLock()
	defer f.mu.RUnlock()

	keys := make([]KeyView, 0, len(f.keyOrder))
	for _, keyID := range f.keyOrder {
		if key, ok := f.keys[keyID]; ok {
			keys = append(keys, *key)
		}
	}
	return keys
}

// RouteIDs lists every route window in opening order.
func (f *ForwardedTrust) RouteIDs() []string {
	f.mu.RLock()
	defer f.mu.RUnlock()

	ids := make([]string, len(f.order))
	copy(ids, f.order)
	return ids
}

// RouteOf reports the public view of one route window.
func (f *ForwardedTrust) RouteOf(routeID string) (Route, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	entry, ok := f.routes[routeID]
	if !ok {
		return Route{}, false
	}
	return entry.route, true
}

// SealedCount reports how many routes have been sealed.
func (f *ForwardedTrust) SealedCount() int {
	f.mu.RLock()
	sealed := int(f.stats.Seals)
	f.mu.RUnlock()
	return sealed
}

// Stats reports the counters of the guard.
func (f *ForwardedTrust) Stats() RouteStats {
	f.mu.RLock()
	stats := f.stats
	f.mu.RUnlock()
	return stats
}

// validEdgeLimits reports whether the bounds are usable.
func validEdgeLimits(limits EdgeLimits) bool {
	return limits.MaxRoutes > 0 &&
		limits.MaxKeys > 0 &&
		limits.MaxClaims > 0 &&
		limits.MaxClaimBytes > 0 &&
		limits.MaxInspect > 0 &&
		limits.MinWeight > 0
}

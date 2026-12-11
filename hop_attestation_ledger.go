package task

import "encoding/json"

// OpenRoute starts tracking one inbound route window. The route records the
// keyring epoch it was opened under.
func (f *ForwardedTrust) OpenRoute(routeID, edgeAddr string) (Route, error) {
	return Route{}, errNotImplemented
}

// ClaimHop appends one forwarded address claim to an open route. The key must
// be registered and usable, and the claim must stay inside the count and byte
// budgets.
func (f *ForwardedTrust) ClaimHop(routeID, addr, keyID string) (Route, error) {
	return Route{}, errNotImplemented
}

// SealRoute resolves the origin of one open route. Claims are walked from the
// closest hop outward; the first claim whose key weight falls below the trust
// floor becomes the origin. A seal that cannot resolve the origin inside the
// inspection budget is rejected.
func (f *ForwardedTrust) SealRoute(routeID string) (RouteSeal, error) {
	return RouteSeal{}, errNotImplemented
}

// DenyRoute marks one open route as denied. A denied route accepts no further
// claims and cannot be sealed.
func (f *ForwardedTrust) DenyRoute(routeID, reason string) (Route, error) {
	return Route{}, errNotImplemented
}

// DropRoute removes one route window from the guard.
func (f *ForwardedTrust) DropRoute(routeID string) (Route, error) {
	return Route{}, errNotImplemented
}

// SealOf reports the seal result of one route.
func (f *ForwardedTrust) SealOf(routeID string) (RouteSeal, bool) {
	return RouteSeal{}, false
}

// OriginOf reports the resolved origin address of one route.
func (f *ForwardedTrust) OriginOf(routeID string) string {
	return ""
}

// ClaimsOf lists the forwarded claims of one route in delivery order.
func (f *ForwardedTrust) ClaimsOf(routeID string) []HopClaim {
	return nil
}

// ClaimAt reports the claim at one position of a route.
func (f *ForwardedTrust) ClaimAt(routeID string, position int) (HopClaim, bool) {
	return HopClaim{}, false
}

// ExportLedger exports the keyring, route windows, claims, seals and counters
// as an opaque byte string.
func (f *ForwardedTrust) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole guard state with an exported ledger after
// validating the complete payload. A malformed payload leaves the guard
// untouched.
func (f *ForwardedTrust) LoadLedger(data []byte) error {
	return errNotImplemented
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

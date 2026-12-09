package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while minting, attenuating and verifying capability tokens.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrRootExists        = errors.New("root already registered")
	ErrRootUnknown       = errors.New("root not registered")
	ErrRootInactive      = errors.New("root epoch is no longer active")
	ErrTokenFormat       = errors.New("malformed token")
	ErrTokenExpired      = errors.New("token expired")
	ErrTokenRevoked      = errors.New("token revoked")
	ErrSignatureMismatch = errors.New("signature mismatch")
	ErrCaveatBudget      = errors.New("caveat budget exceeded")
	ErrCaveatMismatch    = errors.New("caveat does not match the verification context")
	ErrDischargeMissing  = errors.New("third-party discharge missing")
	ErrDischargeInvalid  = errors.New("third-party discharge invalid")
	ErrDischargeDepth    = errors.New("discharge depth exceeded")
	ErrRevocationFull    = errors.New("revocation table is full")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// MacaroonConfig bounds one capability token service.
type MacaroonConfig struct {
	MaxCaveats        int
	MaxDischargeDepth int
	TokenTTLSec       int64
	RevocationLimit   int
}

// RootKey is one issuer root and its rotation epoch.
type RootKey struct {
	Issuer string
	Epoch  int
	Active bool
}

// CapabilityToken is an attenuated bearer token. Every appended caveat is
// covered by a new signature that chains from the previous signature.
type CapabilityToken struct {
	ID         string
	Issuer     string
	Epoch      int
	Subject    string
	Signature  string
	Caveats    []string
	Discharges map[string]string
	IssuedAt   int64
	ExpiresAt  int64
}

// MacaroonStats reports root, token and revocation counters.
type MacaroonStats struct {
	Roots      int
	Minted     int
	Attenuated int
	Verified   int
	Rejected   int
	Revoked    int
	Purged     int
}

// MacaroonCaveatAttenuation owns issuer roots, capability tokens and the
// revocation table.
type MacaroonCaveatAttenuation struct {
	cfg MacaroonConfig
}

// NewMacaroonCaveatAttenuation builds an empty capability token service.
func NewMacaroonCaveatAttenuation(cfg MacaroonConfig) *MacaroonCaveatAttenuation {
	return &MacaroonCaveatAttenuation{cfg: cfg}
}

// Config returns the service configuration.
func (s *MacaroonCaveatAttenuation) Config() MacaroonConfig {
	return s.cfg
}

// RegisterRoot registers one issuer root at epoch one.
func (s *MacaroonCaveatAttenuation) RegisterRoot(issuer, secret string) (RootKey, error) {
	return RootKey{}, errNotImplemented
}

// RotateRoot retires the current root epoch and starts the next one.
func (s *MacaroonCaveatAttenuation) RotateRoot(issuer string) (RootKey, error) {
	return RootKey{}, errNotImplemented
}

// RootInfo returns the active root of one issuer.
func (s *MacaroonCaveatAttenuation) RootInfo(issuer string) (RootKey, bool) {
	return RootKey{}, false
}

// Mint creates one capability token bound to an issuer, subject and caveat
// set. The token expires after the configured lifetime.
func (s *MacaroonCaveatAttenuation) Mint(issuer, subject string, caveats []string, now int64) (CapabilityToken, error) {
	return CapabilityToken{}, errNotImplemented
}

// Attenuate appends one caveat and recomputes the chained signature.
func (s *MacaroonCaveatAttenuation) Attenuate(token CapabilityToken, caveat string) (CapabilityToken, error) {
	return CapabilityToken{}, errNotImplemented
}

// AttachDischarge binds a third-party discharge to an existing third-party
// caveat.
func (s *MacaroonCaveatAttenuation) AttachDischarge(token CapabilityToken, caveatID, discharge string) (CapabilityToken, error) {
	return CapabilityToken{}, errNotImplemented
}

// IssueDischarge creates the discharge value a third party returns for one
// caveat identifier and subject.
func (s *MacaroonCaveatAttenuation) IssueDischarge(issuer, caveatID, subject string) (string, error) {
	return "", errNotImplemented
}

// Verify checks signature, epoch, expiry, revocation, caveats and discharges
// against the supplied verification context.
func (s *MacaroonCaveatAttenuation) Verify(token CapabilityToken, context map[string]string, now int64) error {
	return errNotImplemented
}

// Revoke adds one token identifier to the revocation table.
func (s *MacaroonCaveatAttenuation) Revoke(tokenID string) error {
	return errNotImplemented
}

// IsRevoked reports whether one token identifier is revoked.
func (s *MacaroonCaveatAttenuation) IsRevoked(tokenID string) bool {
	return false
}

// PurgeExpired removes expired token records and expired revocations and
// reports how many entries were removed.
func (s *MacaroonCaveatAttenuation) PurgeExpired(now int64) int {
	return 0
}

// Stats reports root, token and revocation counters.
func (s *MacaroonCaveatAttenuation) Stats() MacaroonStats {
	return MacaroonStats{}
}

// Snapshot exports roots, tokens, revocations and counters.
func (s *MacaroonCaveatAttenuation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the service state from a snapshot.
func (s *MacaroonCaveatAttenuation) Restore(data []byte) error {
	return errNotImplemented
}

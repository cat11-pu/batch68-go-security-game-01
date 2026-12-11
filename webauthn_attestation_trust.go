package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the attestation trust service.
var (
	ErrInvalidArgument       = errors.New("invalid argument")
	ErrRootUnknown           = errors.New("trust root not registered")
	ErrRootExists            = errors.New("trust root already registered")
	ErrRootRevoked           = errors.New("trust root revoked")
	ErrRootCap               = errors.New("trust root capacity exhausted")
	ErrTenantMismatch        = errors.New("tenant mismatch")
	ErrChainTooDeep          = errors.New("attestation chain too deep")
	ErrChainBroken           = errors.New("attestation chain does not reach the root")
	ErrAAGUIDDenied          = errors.New("authenticator model not allowed")
	ErrAAGUIDCap             = errors.New("authenticator model capacity exhausted")
	ErrPolicyGenerationStale = errors.New("policy generation stale")
	ErrAttestationDuplicate  = errors.New("attestation already submitted")
	ErrAttestationCap        = errors.New("attestation capacity exhausted")
	ErrBadSnapshot           = errors.New("malformed snapshot")
)

// Root, policy and attestation states kept by the service.
const (
	RootActive         = "active"
	RootRevoked        = "revoked"
	PolicyActive       = "active"
	PolicyStale        = "stale"
	PolicyRevoked      = "revoked"
	AttestationActive  = "active"
	AttestationRetired = "retired"
)

// TrustConfig bounds one attestation trust service.
type TrustConfig struct {
	MaxRoots          int
	MaxRootsPerTenant int
	MaxChainDepth     int
	MaxAAGUIDs        int
	MaxAttestations   int
	MaxComparisons    int
}

// RootView reports the observable state of one trust root.
type RootView struct {
	ID           string
	Tenant       string
	State        string
	Attestations int
}

// PolicyView reports the observable state of one authenticator policy.
type PolicyView struct {
	AAGUID     string
	Tenant     string
	Generation int
	State      string
}

// AttestationRequest is one attestation submitted for verification.
type AttestationRequest struct {
	ID     string
	Tenant string
	AAGUID string
	Root   string
	Chain  []string
}

// AttestationView reports the observable state of one attestation.
type AttestationView struct {
	ID          string
	Tenant      string
	AAGUID      string
	Root        string
	ChainDepth  int
	Comparisons int
	State       string
}

// TrustStats counts the activity of one trust service.
type TrustStats struct {
	Roots         int
	Policies      int
	Attestations  int
	Verifications int
	Rejections    int
	Revocations   int
	Duplicates    int
	Comparisons   int
}

// rootEntry is one registered trust root.
type rootEntry struct {
	view RootView
}

// policyEntry is one allowed authenticator model.
type policyEntry struct {
	view PolicyView
}

// tenantEntry is the policy generation of one tenant.
type tenantEntry struct {
	generation int
}

// AttestationTrust verifies WebAuthn attestation chains and model policies.
type AttestationTrust struct {
	cfg          TrustConfig
	mu           sync.Mutex
	sequence     uint64
	roots        map[string]*rootEntry
	policies     map[string]*policyEntry
	tenants      map[string]*tenantEntry
	attestations map[string]*AttestationView
	stats        TrustStats
}

// NewAttestationTrust builds an empty trust service with the given bounds.
func NewAttestationTrust(cfg TrustConfig) *AttestationTrust {
	return &AttestationTrust{
		cfg:          cfg,
		roots:        make(map[string]*rootEntry),
		policies:     make(map[string]*policyEntry),
		tenants:      make(map[string]*tenantEntry),
		attestations: make(map[string]*AttestationView),
	}
}

// Configure replaces the bounds of the trust service.
func (t *AttestationTrust) Configure(cfg TrustConfig) error {
	return errNotImplemented
}

// Config returns the bounds the trust service was built with.
func (t *AttestationTrust) Config() TrustConfig {
	return t.cfg
}

// RegisterRoot registers one attestation trust root for a tenant.
func (t *AttestationTrust) RegisterRoot(id, tenant string) (RootView, error) {
	return RootView{}, errNotImplemented
}

// RevokeRoot revokes one trust root.
func (t *AttestationTrust) RevokeRoot(id string) error {
	return errNotImplemented
}

// Root returns the public view of one trust root.
func (t *AttestationTrust) Root(id string) (RootView, bool) {
	return RootView{}, false
}

// RegisterPolicy allows one authenticator model for a tenant.
func (t *AttestationTrust) RegisterPolicy(aaguid, tenant string) (PolicyView, error) {
	return PolicyView{}, errNotImplemented
}

// RevokePolicy removes one authenticator model from the allow list.
func (t *AttestationTrust) RevokePolicy(aaguid, tenant string) error {
	return errNotImplemented
}

// Policy returns the public view of one authenticator policy.
func (t *AttestationTrust) Policy(aaguid, tenant string) (PolicyView, bool) {
	return PolicyView{}, false
}

// RotatePolicyGeneration advances the policy generation of one tenant.
func (t *AttestationTrust) RotatePolicyGeneration(tenant string) (int, error) {
	return 0, errNotImplemented
}

// PolicyGeneration reports the current policy generation of one tenant.
func (t *AttestationTrust) PolicyGeneration(tenant string) (int, error) {
	return 0, errNotImplemented
}

// SubmitAttestation verifies one attestation chain and records it once.
func (t *AttestationTrust) SubmitAttestation(req AttestationRequest) (AttestationView, error) {
	return AttestationView{}, errNotImplemented
}

// Attestation returns the public view of one submitted attestation.
func (t *AttestationTrust) Attestation(id string) (AttestationView, bool) {
	return AttestationView{}, false
}

// VerifyChain verifies one certificate chain against a registered root.
func (t *AttestationTrust) VerifyChain(rootID string, chain []string) (int, error) {
	return 0, errNotImplemented
}

// RetireAttestation retires one submitted attestation.
func (t *AttestationTrust) RetireAttestation(id string) error {
	return errNotImplemented
}

// RootCount reports how many trust roots are registered.
func (t *AttestationTrust) RootCount() int {
	return 0
}

// TenantRootCount reports how many trust roots one tenant registered.
func (t *AttestationTrust) TenantRootCount(tenant string) int {
	return 0
}

// AAGUIDCount reports how many authenticator models one tenant allows.
func (t *AttestationTrust) AAGUIDCount(tenant string) int {
	return 0
}

// AttestationCount reports how many attestations are recorded.
func (t *AttestationTrust) AttestationCount() int {
	return 0
}

// Stats reports the counters of the trust service.
func (t *AttestationTrust) Stats() TrustStats {
	return TrustStats{}
}

// Snapshot exports roots, policies, attestation dedup state and counters.
func (t *AttestationTrust) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole trust state with a snapshot.
func (t *AttestationTrust) Restore(data []byte) error {
	return errNotImplemented
}

// Sequence reports the next logical sequence number.
func (t *AttestationTrust) Sequence() uint64 {
	return 0
}

// trustSnapshot is the serialized form written by Snapshot.
type trustSnapshot struct {
	Config       TrustConfig
	Sequence     uint64
	Roots        []RootView
	Policies     []PolicyView
	Attestations []AttestationView
	Stats        TrustStats
}

// marshalTrustSnapshot encodes a snapshot.
func marshalTrustSnapshot(snap trustSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validTrustConfig reports whether the bounds are usable.
func validTrustConfig(cfg TrustConfig) bool {
	return cfg.MaxRoots > 0 && cfg.MaxRootsPerTenant > 0 && cfg.MaxChainDepth > 0 && cfg.MaxAAGUIDs > 0 && cfg.MaxAttestations > 0 && cfg.MaxComparisons > 0
}

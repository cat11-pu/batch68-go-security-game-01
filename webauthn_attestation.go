package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the enterprise attestation registry.
var (
	ErrConfig            = errors.New("invalid attestation config")
	ErrArgument          = errors.New("invalid attestation argument")
	ErrUnknownRP         = errors.New("unknown relying party")
	ErrDuplicateRP       = errors.New("relying party already registered")
	ErrRPLimit           = errors.New("relying party table full")
	ErrUnknownVendor     = errors.New("unknown attestation vendor")
	ErrDuplicateVendor   = errors.New("attestation vendor already trusted")
	ErrVendorLimit       = errors.New("vendor table full")
	ErrVendorUntrusted   = errors.New("attestation vendor is not trusted")
	ErrUnknownSession    = errors.New("unknown registration session")
	ErrSessionUsed       = errors.New("registration session already finished")
	ErrSessionEvicted    = errors.New("registration session was evicted")
	ErrSessionLimit      = errors.New("registration session table full")
	ErrEnterprisePolicy  = errors.New("enterprise attestation policy withdrawn")
	ErrCredentialLimit   = errors.New("credential table full")
	ErrUnknownCredential = errors.New("unknown credential")
	ErrSnapshot          = errors.New("malformed attestation snapshot")
	ErrInvariant         = errors.New("attestation registry invariant violated")
)

// Config bounds one enterprise attestation registry. Every bound must be
// positive.
type Config struct {
	MaxRPs         int // relying parties that may be registered
	MaxVendors     int // attestation vendors that may be trusted
	MaxCredentials int // credentials the registry may hold
	MaxSessions    int // registration sessions that may be in flight
	MaxScan        int // entries one policy pass may inspect
}

// RPSpec declares one relying party. EnterprisePolicy seeds the enterprise
// attestation policy of the new relying party.
type RPSpec struct {
	RPID             string
	Origin           string
	EnterprisePolicy bool
}

// RPView reports one relying party.
type RPView struct {
	RPID        string
	Origin      string
	Enterprise  bool
	Credentials int
	Revision    uint64
}

// VendorView reports one trusted attestation vendor.
type VendorView struct {
	VendorID    string
	CertID      string
	Trusted     bool
	Credentials int
	Revision    uint64
}

// PolicyView reports the enterprise attestation policy of one relying party.
type PolicyView struct {
	RPID            string
	AllowEnterprise bool
	Vendors         int
	Revision        uint64
}

// SessionView reports one registration session.
type SessionView struct {
	SessionID string
	User      string
	RPID      string
	State     string
	Revision  uint64
}

// BeginReceipt is the outcome of one accepted registration start.
type BeginReceipt struct {
	SessionID  string
	User       string
	RPID       string
	Generation uint64
	Revision   uint64
}

// CompleteReceipt is the outcome of one accepted registration completion.
type CompleteReceipt struct {
	CredentialID    string
	User            string
	RPID            string
	AttestationType string
	Vendor          string
	Generation      uint64
	Revision        uint64
}

// CredentialView reports one stored credential.
type CredentialView struct {
	CredentialID    string
	User            string
	RPID            string
	AttestationType string
	Vendor          string
	Revision        uint64
}

// AttestationReport is the outcome of one attestation recheck.
type AttestationReport struct {
	CredentialID    string
	RPID            string
	AttestationType string
	Enterprise      bool
	Vendors         int
	Checked         int
	Revision        uint64
}

// EvictReport describes one eviction pass over in-flight sessions.
type EvictReport struct {
	Evicted   int
	Remaining int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the registry.
type Summary struct {
	RPs                   int
	Vendors               int
	Credentials           int
	Sessions              int
	EnterpriseCredentials int
	Policies              int
	Revision              uint64
}

// Stats counts the activity of one registry.
type Stats struct {
	RPsRegistered    int64
	RPRemoved        int64
	VendorsTrusted   int64
	VendorsUntrusted int64
	PoliciesUpdated  int64
	Begins           int64
	Completes        int64
	Aborts           int64
	Evictions        int64
	Rechecks         int64
	Rejected         int64
	Restores         int64
	Scanned          int
	RPs              int
	Vendors          int
	Credentials      int
	Sessions         int
	Revision         uint64
}

// rpRow indexes one relying party and its enterprise policy.
type rpRow struct {
	rpid       string
	origin     string
	enterprise bool
	revision   uint64
}

// vendorRow indexes one trusted attestation vendor and its certificate.
type vendorRow struct {
	vendorID string
	certID   string
	trusted  bool
	revision uint64
}

// sessionRow keeps one two-phase registration session.
type sessionRow struct {
	sessionID string
	user      string
	rpid      string
	state     string
	revision  uint64
}

// credentialRow keeps one stored credential and the attestation facts captured
// when it was written.
type credentialRow struct {
	credentialID    string
	user            string
	rpid            string
	attestationType string
	vendor          string
	revision        uint64
}

// WebAuthnAttestation arbitrates the relying-party registry and the two-phase
// registration flow. The registry side keeps relying parties, their enterprise
// policies, trusted vendors and the credentials written from them; the flow
// side keeps in-flight sessions, their attestation facts and eviction. Both
// sides share one relying-party cap, one vendor budget, one credential budget,
// one generation and one set of counters.
type WebAuthnAttestation struct {
	cfg Config

	mu           sync.Mutex
	generation   uint64
	rps          map[string]*rpRow
	vendors      map[string]*vendorRow
	sessions     map[string]*sessionRow
	credentials  map[string]*credentialRow
	lastBegin    BeginReceipt
	lastComplete CompleteReceipt
	stats        Stats
}

// NewWebAuthnAttestation builds an empty registry with the given bounds.
func NewWebAuthnAttestation(cfg Config) *WebAuthnAttestation {
	return &WebAuthnAttestation{
		cfg:         cfg,
		rps:         make(map[string]*rpRow),
		vendors:     make(map[string]*vendorRow),
		sessions:    make(map[string]*sessionRow),
		credentials: make(map[string]*credentialRow),
	}
}

// Config returns the bounds the registry was built with.
func (w *WebAuthnAttestation) Config() Config {
	return w.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the relying parties, vendors, credentials or
// in-flight sessions already held.
func (w *WebAuthnAttestation) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole registry.
func (w *WebAuthnAttestation) Generation() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.generation
}

// RegisterRP declares one relying party. A duplicate identifier is rejected.
func (w *WebAuthnAttestation) RegisterRP(spec RPSpec) (RPView, error) {
	return RPView{}, errNotImplemented
}

// RemoveRP withdraws one relying party from the whitelist. Credentials already
// written for it are kept.
func (w *WebAuthnAttestation) RemoveRP(rpid string) error {
	return errNotImplemented
}

// RP reports one registered relying party.
func (w *WebAuthnAttestation) RP(rpid string) (RPView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return RPView{}, false
}

// RPs lists the registered relying party identifiers in ascending order.
func (w *WebAuthnAttestation) RPs() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return nil
}

// RPCount reports how many relying parties are registered.
func (w *WebAuthnAttestation) RPCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return 0
}

// TrustVendor trusts one attestation vendor with the given certificate.
func (w *WebAuthnAttestation) TrustVendor(vendorID, certID string) (VendorView, error) {
	return VendorView{}, errNotImplemented
}

// UntrustVendor withdraws the trust of one attestation vendor.
func (w *WebAuthnAttestation) UntrustVendor(vendorID string) error {
	return errNotImplemented
}

// Vendor reports one trusted attestation vendor.
func (w *WebAuthnAttestation) Vendor(vendorID string) (VendorView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return VendorView{}, false
}

// Vendors lists the trusted vendor identifiers in ascending order.
func (w *WebAuthnAttestation) Vendors() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return nil
}

// VendorCount reports how many attestation vendors are trusted.
func (w *WebAuthnAttestation) VendorCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return 0
}

// SetEnterprisePolicy replaces the enterprise attestation policy of one
// relying party.
func (w *WebAuthnAttestation) SetEnterprisePolicy(rpid string, allow bool) (PolicyView, error) {
	return PolicyView{}, errNotImplemented
}

// Policy reports the enterprise attestation policy of one relying party.
func (w *WebAuthnAttestation) Policy(rpid string) (PolicyView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return PolicyView{}, false
}

// BeginRegistration starts one registration session for one user and one
// relying party. The returned session handle is bound to the generation that
// created it.
func (w *WebAuthnAttestation) BeginRegistration(user, rpid string) (BeginReceipt, error) {
	return BeginReceipt{}, errNotImplemented
}

// CompleteRegistration finishes one in-flight registration. The enterprise
// attestation policy and the vendor trust are rechecked in the same critical
// section that writes the credential.
func (w *WebAuthnAttestation) CompleteRegistration(sessionID, vendorID string) (CompleteReceipt, error) {
	return CompleteReceipt{}, errNotImplemented
}

// AbortRegistration abandons one in-flight registration.
func (w *WebAuthnAttestation) AbortRegistration(sessionID string) error {
	return errNotImplemented
}

// Session reports one registration session.
func (w *WebAuthnAttestation) Session(sessionID string) (SessionView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return SessionView{}, false
}

// Sessions lists the session identifiers in ascending order.
func (w *WebAuthnAttestation) Sessions() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return nil
}

// SessionCount reports how many sessions the registry holds.
func (w *WebAuthnAttestation) SessionCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return 0
}

// Credential reports one stored credential.
func (w *WebAuthnAttestation) Credential(credentialID string) (CredentialView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return CredentialView{}, false
}

// Credentials lists the credential identifiers of one user in ascending order.
func (w *WebAuthnAttestation) Credentials(user string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return nil
}

// CredentialCount reports how many credentials are stored.
func (w *WebAuthnAttestation) CredentialCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return 0
}

// EvictSessions keeps at most the given number of in-flight sessions and
// evicts the oldest ones. Evicted session handles must stop working.
func (w *WebAuthnAttestation) EvictSessions(keep int) (EvictReport, error) {
	return EvictReport{}, errNotImplemented
}

// RecheckAttestation recomputes the attestation standing of one stored
// credential against the current policy and vendor trust.
func (w *WebAuthnAttestation) RecheckAttestation(credentialID string) (AttestationReport, error) {
	return AttestationReport{}, errNotImplemented
}

// Snapshot exports the whole registry as opaque bytes.
func (w *WebAuthnAttestation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry with one exported earlier. A malformed
// payload is rejected atomically.
func (w *WebAuthnAttestation) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the registry.
func (w *WebAuthnAttestation) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the registry.
func (w *WebAuthnAttestation) Summary() Summary {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the registry.
func (w *WebAuthnAttestation) Stats() Stats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Stats{}
}

// LastBegin reports the most recent accepted registration start.
func (w *WebAuthnAttestation) LastBegin() BeginReceipt {
	w.mu.Lock()
	defer w.mu.Unlock()
	return BeginReceipt{}
}

// LastComplete reports the most recent accepted registration completion.
func (w *WebAuthnAttestation) LastComplete() CompleteReceipt {
	w.mu.Lock()
	defer w.mu.Unlock()
	return CompleteReceipt{}
}

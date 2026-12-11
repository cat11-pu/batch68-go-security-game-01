package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the lineage issuer.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrDomainExists     = errors.New("trust domain already open")
	ErrDomainUnknown    = errors.New("trust domain not found")
	ErrDomainClosed     = errors.New("trust domain closed")
	ErrDomainCap        = errors.New("trust domain capacity exhausted")
	ErrEvidenceUnknown  = errors.New("attestation evidence not found")
	ErrEvidenceRedeemed = errors.New("attestation evidence already redeemed")
	ErrEvidenceExpired  = errors.New("attestation evidence expired")
	ErrEvidenceCap      = errors.New("attestation evidence capacity exhausted")
	ErrLineageCap       = errors.New("lineage capacity exhausted")
	ErrLineageDepth     = errors.New("lineage depth exhausted")
	ErrSVIDUnknown      = errors.New("identity document not found")
	ErrSVIDSuperseded   = errors.New("identity document superseded by a renewal")
	ErrSVIDRevoked      = errors.New("identity document revoked")
	ErrSVIDExpired      = errors.New("identity document expired")
	ErrBundleStale      = errors.New("trust bundle version is stale")
	ErrPeerUnknown      = errors.New("federated peer not found")
	ErrPeerExists       = errors.New("federated peer already recorded")
	ErrPeerWithdrawn    = errors.New("federated peer withdrawn")
	ErrBadIssuance      = errors.New("malformed issuance state")
)

// Trust domain, evidence, identity document and peer states kept by the issuer.
const (
	DomainOpen       = "open"
	DomainClosed     = "closed"
	EvidenceAttested = "attested"
	EvidenceRedeemed = "redeemed"
	EvidenceExpired  = "expired"
	SVIDCurrent      = "current"
	SVIDSuperseded   = "superseded"
	SVIDRevoked      = "revoked"
	SVIDExpired      = "expired"
	PeerFederated    = "federated"
	PeerWithdrawn    = "withdrawn"
)

// IssuanceLimits bounds one lineage issuer. MaxEvidence is the global number
// of attestation tickets, MaxSVIDsPerLineage the live documents one lineage may
// carry, MaxLineageDepth the longest renewal chain, and MaxLeaseTTL the longest
// evidence or document lifetime the issuer accepts.
type IssuanceLimits struct {
	MaxDomains         int
	MaxEvidence        int
	MaxSVIDsPerLineage int
	MaxLineageDepth    int
	MaxLeaseTTL        int
}

// DomainView is the externally visible state of one trust domain.
type DomainView struct {
	Name          string
	BundleVersion uint64
	State         string
	SVIDs         int
}

// EvidenceView is the externally visible state of one attestation ticket.
type EvidenceView struct {
	TicketID     string
	Domain       string
	Selector     string
	State        string
	RemainingTTL int
}

// SVIDView is the externally visible state of one identity document. Depth is
// the position of the document in its renewal lineage.
type SVIDView struct {
	SVIDID        string
	Domain        string
	LineageID     string
	ParentID      string
	Depth         int
	BundleVersion uint64
	State         string
	RemainingTTL  int
}

// SVIDClaim is the workload identity carried by a verifiable document.
type SVIDClaim struct {
	SVIDID        string
	Domain        string
	LineageID     string
	Depth         int
	BundleVersion uint64
	Valid         bool
}

// PeerBundleView is the externally visible state of one federated peer.
type PeerBundleView struct {
	Peer          string
	Domain        string
	BundleVersion uint64
	State         string
}

// domainEntry is one open trust domain and its evidence index.
type domainEntry struct {
	view      DomainView
	evidences []string
	lineages  map[string]bool
}

// evidenceEntry is one attestation ticket and its expiry tick.
type evidenceEntry struct {
	view    EvidenceView
	expires int
}

// svidEntry is one identity document and its expiry tick.
type svidEntry struct {
	view    SVIDView
	expires int
}

// SVIDLineageIssuer turns single-use attestation evidence into lineage-scoped
// identity documents. A renewal supersedes its parent, and every document is
// valid only while its bundle version remains current.
type SVIDLineageIssuer struct {
	limits    IssuanceLimits
	mu        sync.Mutex
	seq       uint64
	clock     int
	domains   map[string]*domainEntry
	evidences map[string]*evidenceEntry
	svids     map[string]*svidEntry
	peers     map[string]*PeerBundleView
}

// NewSVIDLineageIssuer builds an empty issuer with the given bounds.
func NewSVIDLineageIssuer(limits IssuanceLimits) *SVIDLineageIssuer {
	return &SVIDLineageIssuer{
		limits:    limits,
		domains:   make(map[string]*domainEntry),
		evidences: make(map[string]*evidenceEntry),
		svids:     make(map[string]*svidEntry),
		peers:     make(map[string]*PeerBundleView),
	}
}

// ApplyLimits replaces the bounds of the issuer. Every bound must be positive;
// a rejected update leaves the previous bounds in place.
func (i *SVIDLineageIssuer) ApplyLimits(limits IssuanceLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the issuer was built with.
func (i *SVIDLineageIssuer) Limits() IssuanceLimits {
	return i.limits
}

// OpenDomain opens one trust domain at bundle version one.
func (i *SVIDLineageIssuer) OpenDomain(name string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// DomainOf returns the public view of one trust domain.
func (i *SVIDLineageIssuer) DomainOf(name string) (DomainView, bool) {
	return DomainView{}, false
}

// Domains lists every open trust domain in name order.
func (i *SVIDLineageIssuer) Domains() []DomainView {
	return nil
}

// CloseDomain closes one trust domain and blocks new evidence and documents.
func (i *SVIDLineageIssuer) CloseDomain(name string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// PublishBundle advances the bundle version of one trust domain. Documents
// issued under older versions become stale.
func (i *SVIDLineageIssuer) PublishBundle(name string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// Attest records one single-use attestation ticket for a workload selector.
func (i *SVIDLineageIssuer) Attest(domain, selector string, ttl int) (EvidenceView, error) {
	return EvidenceView{}, errNotImplemented
}

// EvidenceOf returns the public view of one attestation ticket.
func (i *SVIDLineageIssuer) EvidenceOf(ticketID string) (EvidenceView, bool) {
	return EvidenceView{}, false
}

// RedeemEvidence consumes one attestation ticket and issues a root identity
// document bound to the domain's current bundle version.
func (i *SVIDLineageIssuer) RedeemEvidence(ticketID string) (SVIDView, error) {
	return SVIDView{}, errNotImplemented
}

// RenewSVID issues one child document in the same lineage. The parent becomes
// superseded, so only the newest document of a lineage can verify.
func (i *SVIDLineageIssuer) RenewSVID(svidID string) (SVIDView, error) {
	return SVIDView{}, errNotImplemented
}

// VerifySVID verifies one identity document against its lineage, expiry and
// the current bundle version of its trust domain.
func (i *SVIDLineageIssuer) VerifySVID(svidID string) (SVIDClaim, error) {
	return SVIDClaim{}, errNotImplemented
}

// SVIDOf returns the public view of one identity document.
func (i *SVIDLineageIssuer) SVIDOf(svidID string) (SVIDView, bool) {
	return SVIDView{}, false
}

// validIssuanceLimits reports whether the bounds are usable.
func validIssuanceLimits(limits IssuanceLimits) bool {
	return limits.MaxDomains > 0 &&
		limits.MaxEvidence > 0 &&
		limits.MaxSVIDsPerLineage > 0 &&
		limits.MaxLineageDepth > 0 &&
		limits.MaxLeaseTTL > 0
}

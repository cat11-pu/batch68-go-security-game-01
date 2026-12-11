package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the client certificate authenticator.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrCAUnknown       = errors.New("certificate authority not found")
	ErrCAExists        = errors.New("certificate authority already registered")
	ErrCAStale         = errors.New("certificate authority generation is stale")
	ErrCACap           = errors.New("certificate authority capacity exhausted")
	ErrCertUnknown     = errors.New("client certificate not found")
	ErrCertExists      = errors.New("client certificate already issued")
	ErrCertRevoked     = errors.New("client certificate revoked")
	ErrCertExpired     = errors.New("client certificate expired")
	ErrCertCap         = errors.New("client certificate capacity exhausted")
	ErrSANMismatch     = errors.New("subject alternative name mismatch")
	ErrChainIncomplete = errors.New("certificate chain incomplete")
	ErrChainDepth      = errors.New("certificate chain depth exceeded")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// CA and certificate states kept by the authenticator.
const (
	CAActive    = "active"
	CARetired   = "retired"
	CertActive  = "active"
	CertRevoked = "revoked"
	CertExpired = "expired"
)

// CertConfig bounds one client certificate authenticator.
type CertConfig struct {
	MaxCAs          int
	MaxCerts        int
	MaxCachedChains int
	MaxChainDepth   int
	MaxComparisons  int
	CertTTL         int
}

// CAView reports the observable state of one certificate authority.
type CAView struct {
	ID         string
	Generation uint64
	State      string
	Issued     int
}

// ClientCert is the input describing one certificate to issue.
type ClientCert struct {
	Serial    string
	CA        string
	SAN       string
	IssuedAt  int
	ExpiresAt int
	Chain     []string
}

// ClientIdentity is the identity produced by one successful authentication.
type ClientIdentity struct {
	ID         string
	Subject    string
	SAN        string
	CA         string
	Generation uint64
}

// CertView reports the public view of one issued certificate.
type CertView struct {
	Serial string
	CA     string
	SAN    string
	State  string
}

// CertStats counts the activity of one authenticator.
type CertStats struct {
	CAs         int
	Certs       int
	ActiveCerts int
	Auths       int
	Succeeded   int
	Revoked     int
	Rejected    int
	ChainBuilds int
	Comparisons int
}

// caEntry is one certificate authority and its generation.
type caEntry struct {
	view    CAView
	serials []string
}

// certEntry is one issued certificate and the chain that proves it.
type certEntry struct {
	cert       CertView
	chain      []string
	expires    int
	generation uint64
}

// ClientCertAuthenticator validates client certificate chains and maps them
// to workload identities.
type ClientCertAuthenticator struct {
	cfg   CertConfig
	mu    sync.Mutex
	now   int
	seq   uint64
	cas   map[string]*caEntry
	certs map[string]*certEntry
	cache map[string]bool
	stats CertStats
}

// NewClientCertAuthenticator builds an empty authenticator with the given
// bounds.
func NewClientCertAuthenticator(cfg CertConfig) *ClientCertAuthenticator {
	return &ClientCertAuthenticator{
		cfg:   cfg,
		cas:   make(map[string]*caEntry),
		certs: make(map[string]*certEntry),
		cache: make(map[string]bool),
	}
}

// Configure replaces the bounds of the authenticator.
func (a *ClientCertAuthenticator) Configure(cfg CertConfig) error {
	return errNotImplemented
}

// Config returns the bounds the authenticator was built with.
func (a *ClientCertAuthenticator) Config() CertConfig {
	return a.cfg
}

// RegisterCA adds one certificate authority at generation one.
func (a *ClientCertAuthenticator) RegisterCA(id string) (CAView, error) {
	return CAView{}, errNotImplemented
}

// CA returns the public view of one certificate authority.
func (a *ClientCertAuthenticator) CA(id string) (CAView, bool) {
	return CAView{}, false
}

// CAs lists every certificate authority in ascending order.
func (a *ClientCertAuthenticator) CAs() []CAView {
	return nil
}

// RotateCA advances the generation of one certificate authority.
func (a *ClientCertAuthenticator) RotateCA(id string) (CAView, error) {
	return CAView{}, errNotImplemented
}

// RetireCA retires one certificate authority and its certificates.
func (a *ClientCertAuthenticator) RetireCA(id string) error {
	return errNotImplemented
}

// IssueCert issues one client certificate under a certificate authority.
func (a *ClientCertAuthenticator) IssueCert(cert ClientCert) (CertView, error) {
	return CertView{}, errNotImplemented
}

// RevokeCert revokes one issued client certificate.
func (a *ClientCertAuthenticator) RevokeCert(serial string) error {
	return errNotImplemented
}

// CertView returns the public view of one issued certificate.
func (a *ClientCertAuthenticator) CertView(serial string) (CertView, bool) {
	return CertView{}, false
}

// Authenticate validates one certificate chain and returns its identity.
func (a *ClientCertAuthenticator) Authenticate(serial, ca, san string, chain []string) (ClientIdentity, error) {
	return ClientIdentity{}, errNotImplemented
}

// VerifyChain validates the shape and depth of one presented chain.
func (a *ClientCertAuthenticator) VerifyChain(chain []string) error {
	return errNotImplemented
}

// SANOf reports the subject alternative name of one certificate.
func (a *ClientCertAuthenticator) SANOf(serial string) (string, bool) {
	return "", false
}

// CertCount reports how many certificates one authority has issued.
func (a *ClientCertAuthenticator) CertCount(ca string) (int, error) {
	return 0, errNotImplemented
}

// ActiveCertCount reports how many certificates of one authority are active.
func (a *ClientCertAuthenticator) ActiveCertCount(ca string) (int, error) {
	return 0, errNotImplemented
}

// CacheSize reports how many chains are currently cached.
func (a *ClientCertAuthenticator) CacheSize() int {
	return 0
}

// AdvanceTick moves the logical clock forward.
func (a *ClientCertAuthenticator) AdvanceTick(ticks int) error {
	return errNotImplemented
}

// Sequence reports the next logical sequence number.
func (a *ClientCertAuthenticator) Sequence() uint64 {
	return 0
}

// Stats reports the counters of the authenticator.
func (a *ClientCertAuthenticator) Stats() CertStats {
	return CertStats{}
}

// Snapshot exports authorities, certificates, cached chains and counters.
func (a *ClientCertAuthenticator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole authenticator state with a snapshot.
func (a *ClientCertAuthenticator) Restore(data []byte) error {
	return errNotImplemented
}

// certSnapshot is the serialized form written by Snapshot.
type certSnapshot struct {
	Config CertConfig
	Now    int
	Seq    uint64
	CAs    []CAView
	Certs  []CertView
	Stats  CertStats
}

// marshalCertSnapshot encodes a snapshot.
func marshalCertSnapshot(snap certSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validCertConfig reports whether the bounds are usable.
func validCertConfig(cfg CertConfig) bool {
	return cfg.MaxCAs > 0 && cfg.MaxCerts > 0 && cfg.MaxCachedChains > 0 && cfg.MaxChainDepth > 0 && cfg.MaxComparisons > 0 && cfg.CertTTL > 0
}

package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

const (
	certSnapshotMagic   = "gsb-batch69-mtls-client-cert-auth"
	certSnapshotVersion = 1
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
	active  int
}

// certEntry is one issued certificate and the chain that proves it.
type certEntry struct {
	cert       CertView
	chain      []string
	issued     int
	expires    int
	generation uint64
}

// chainCacheKey includes both the certificate and the exact presented chain.
// A serial alone is not enough: two presentations of the same serial with
// different chain contents must never share a cached verdict.
type chainCacheKey struct {
	serial string
	chain  string
}

// ClientCertAuthenticator validates client certificate chains and maps them
// to workload identities.
type ClientCertAuthenticator struct {
	cfg    CertConfig
	mu     sync.Mutex
	now    int
	seq    uint64
	active int
	cas    map[string]*caEntry
	certs  map[string]*certEntry
	cache  map[chainCacheKey]struct{}
	order  []chainCacheKey
	stats  CertStats
}

// NewClientCertAuthenticator builds an empty authenticator with the given
// bounds.
func NewClientCertAuthenticator(cfg CertConfig) *ClientCertAuthenticator {
	return &ClientCertAuthenticator{
		cfg:   cfg,
		cas:   make(map[string]*caEntry),
		certs: make(map[string]*certEntry),
		cache: make(map[chainCacheKey]struct{}),
	}
}

// Configure replaces the bounds of the authenticator.
func (a *ClientCertAuthenticator) Configure(cfg CertConfig) error {
	if !validCertConfig(cfg) {
		return fmt.Errorf("%w: every certificate bound must be positive", ErrInvalidArgument)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = cfg
	a.trimCacheLocked()
	a.seq++
	return nil
}

// Config returns the bounds the authenticator was built with.
func (a *ClientCertAuthenticator) Config() CertConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterCA adds one certificate authority at generation one.
func (a *ClientCertAuthenticator) RegisterCA(id string) (CAView, error) {
	if id == "" {
		return CAView{}, fmt.Errorf("%w: authority identifier is required", ErrInvalidArgument)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.cas[id]; exists {
		return CAView{}, ErrCAExists
	}
	if len(a.cas) >= a.cfg.MaxCAs {
		return CAView{}, ErrCACap
	}
	entry := &caEntry{view: CAView{ID: id, Generation: 1, State: CAActive}}
	a.cas[id] = entry
	a.seq++
	return entry.view, nil
}

// CA returns the public view of one certificate authority.
func (a *ClientCertAuthenticator) CA(id string) (CAView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.cas[id]
	if entry == nil {
		return CAView{}, false
	}
	return entry.view, true
}

// CAs lists every certificate authority in ascending order.
func (a *ClientCertAuthenticator) CAs() []CAView {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make([]string, 0, len(a.cas))
	for id := range a.cas {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]CAView, 0, len(ids))
	for _, id := range ids {
		views = append(views, a.cas[id].view)
	}
	return views
}

// RotateCA advances the generation of one certificate authority.
func (a *ClientCertAuthenticator) RotateCA(id string) (CAView, error) {
	if id == "" {
		return CAView{}, fmt.Errorf("%w: authority identifier is required", ErrInvalidArgument)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.cas[id]
	if entry == nil || entry.view.State != CAActive {
		return CAView{}, ErrCAUnknown
	}
	entry.view.Generation++
	// The old entries cannot be reused after a trust-anchor generation change.
	a.clearCacheLocked()
	a.seq++
	return entry.view, nil
}

// RetireCA retires one certificate authority and its certificates.
func (a *ClientCertAuthenticator) RetireCA(id string) error {
	if id == "" {
		return fmt.Errorf("%w: authority identifier is required", ErrInvalidArgument)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.cas[id]
	if entry == nil {
		return ErrCAUnknown
	}
	if entry.view.State == CARetired {
		return nil
	}
	entry.view.State = CARetired
	for _, serial := range entry.serials {
		stored := a.certs[serial]
		if stored == nil {
			continue
		}
		a.expireCertLocked(stored, serial, false)
		if stored.cert.State == CertActive {
			stored.cert.State = CertRevoked
			a.active--
			entry.active--
		}
	}
	a.clearCacheLocked()
	a.seq++
	return nil
}

// IssueCert issues one client certificate under a certificate authority.
func (a *ClientCertAuthenticator) IssueCert(cert ClientCert) (CertView, error) {
	if cert.Serial == "" || cert.CA == "" || cert.SAN == "" {
		return CertView{}, fmt.Errorf("%w: serial, authority and SAN are required", ErrInvalidArgument)
	}
	if cert.IssuedAt < 0 || cert.ExpiresAt < 0 {
		return CertView{}, fmt.Errorf("%w: certificate times must be non-negative", ErrInvalidArgument)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.certs[cert.Serial]; exists {
		return CertView{}, ErrCertExists
	}
	ca := a.cas[cert.CA]
	if ca == nil || ca.view.State != CAActive {
		return CertView{}, ErrCAUnknown
	}
	if a.active >= a.cfg.MaxCerts {
		return CertView{}, ErrCertCap
	}
	if err := validateIssuedChain(cert.Chain, cert.CA); err != nil {
		return CertView{}, err
	}

	issuedAt := cert.IssuedAt
	if issuedAt == 0 {
		issuedAt = a.now
	}
	expires := cert.ExpiresAt
	if expires == 0 {
		if issuedAt > int(^uint(0)>>1)-a.cfg.CertTTL {
			return CertView{}, fmt.Errorf("%w: certificate expiry overflows", ErrInvalidArgument)
		}
		expires = issuedAt + a.cfg.CertTTL
	}

	state := CertActive
	if expires <= a.now {
		state = CertExpired
	}
	entry := &certEntry{
		cert: CertView{
			Serial: cert.Serial,
			CA:     cert.CA,
			SAN:    cert.SAN,
			State:  state,
		},
		chain:      append([]string(nil), cert.Chain...),
		issued:     issuedAt,
		expires:    expires,
		generation: ca.view.Generation,
	}
	a.certs[cert.Serial] = entry
	ca.serials = append(ca.serials, cert.Serial)
	ca.view.Issued++
	if state == CertActive {
		a.active++
		ca.active++
	}
	a.seq++
	return entry.cert, nil
}

// RevokeCert revokes one issued client certificate.
func (a *ClientCertAuthenticator) RevokeCert(serial string) error {
	if serial == "" {
		return fmt.Errorf("%w: certificate serial is required", ErrInvalidArgument)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.certs[serial]
	if entry == nil {
		return ErrCertUnknown
	}
	a.refreshExpiryLocked(entry, serial)
	if entry.cert.State == CertRevoked {
		return nil
	}
	if entry.cert.State != CertActive {
		return ErrCertExpired
	}
	entry.cert.State = CertRevoked
	a.active--
	if ca := a.cas[entry.cert.CA]; ca != nil && ca.active > 0 {
		ca.active--
	}
	a.removeSerialFromCacheLocked(serial)
	a.stats.Revoked++
	a.seq++
	return nil
}

// CertView returns the public view of one issued certificate.
func (a *ClientCertAuthenticator) CertView(serial string) (CertView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.certs[serial]
	if entry == nil {
		return CertView{}, false
	}
	a.refreshExpiryLocked(entry, serial)
	return entry.cert, true
}

// Authenticate validates one certificate chain and returns its identity.
func (a *ClientCertAuthenticator) Authenticate(serial, ca, san string, chain []string) (ClientIdentity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.stats.Auths++
	if serial == "" || ca == "" || san == "" {
		return ClientIdentity{}, a.rejectAuthLocked(fmt.Errorf("%w: serial, authority and SAN are required", ErrInvalidArgument))
	}

	entry := a.certs[serial]
	if entry == nil {
		return ClientIdentity{}, a.rejectAuthLocked(ErrCertUnknown)
	}
	a.refreshExpiryLocked(entry, serial)

	caEntry := a.cas[ca]
	if caEntry == nil || caEntry.view.State != CAActive || entry.cert.CA != ca {
		return ClientIdentity{}, a.rejectAuthLocked(ErrCAUnknown)
	}
	if entry.generation != caEntry.view.Generation {
		return ClientIdentity{}, a.rejectAuthLocked(ErrCAStale)
	}
	switch entry.cert.State {
	case CertRevoked:
		return ClientIdentity{}, a.rejectAuthLocked(ErrCertRevoked)
	case CertExpired:
		return ClientIdentity{}, a.rejectAuthLocked(ErrCertExpired)
	case CertActive:
	default:
		return ClientIdentity{}, a.rejectAuthLocked(ErrCertUnknown)
	}
	if _, err := a.verifyChainShapeLocked(chain, ca, true); err != nil {
		return ClientIdentity{}, a.rejectAuthLocked(err)
	}
	if san != entry.cert.SAN {
		return ClientIdentity{}, a.rejectAuthLocked(ErrSANMismatch)
	}

	key := chainCacheKey{serial: serial, chain: chainFingerprint(chain)}
	if _, cached := a.cache[key]; !cached {
		a.stats.ChainBuilds++
		a.stats.Comparisons += len(chain)
		a.addCacheLocked(key)
	}
	a.stats.Succeeded++
	return ClientIdentity{
		ID:         serial,
		Subject:    entry.cert.SAN,
		SAN:        entry.cert.SAN,
		CA:         entry.cert.CA,
		Generation: entry.generation,
	}, nil
}

// VerifyChain validates the shape and depth of one presented chain.
func (a *ClientCertAuthenticator) VerifyChain(chain []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	inspected, err := a.verifyChainShapeLocked(chain, "", false)
	if err == nil {
		a.stats.ChainBuilds++
		a.stats.Comparisons += inspected
	}
	return err
}

// SANOf reports the subject alternative name of one certificate.
func (a *ClientCertAuthenticator) SANOf(serial string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.certs[serial]
	if entry == nil {
		return "", false
	}
	a.refreshExpiryLocked(entry, serial)
	return entry.cert.SAN, true
}

// CertCount reports how many certificates one authority has issued.
func (a *ClientCertAuthenticator) CertCount(ca string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.cas[ca]
	if entry == nil {
		return 0, ErrCAUnknown
	}
	return len(entry.serials), nil
}

// ActiveCertCount reports how many certificates of one authority are active.
func (a *ClientCertAuthenticator) ActiveCertCount(ca string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.cas[ca]
	if entry == nil {
		return 0, ErrCAUnknown
	}
	return entry.active, nil
}

// CacheSize reports how many chains are currently cached.
func (a *ClientCertAuthenticator) CacheSize() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.cache)
}

// AdvanceTick moves the logical clock forward.
func (a *ClientCertAuthenticator) AdvanceTick(ticks int) error {
	if ticks < 0 {
		return ErrInvalidArgument
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	maxInt := int(^uint(0) >> 1)
	if a.now > maxInt-ticks {
		return fmt.Errorf("%w: logical clock overflow", ErrInvalidArgument)
	}
	a.now += ticks
	expired := false
	for serial, entry := range a.certs {
		if a.expireCertLocked(entry, serial, false) {
			expired = true
		}
	}
	if expired {
		a.clearCacheLocked()
	}
	a.seq++
	return nil
}

// Sequence reports the next logical sequence number.
func (a *ClientCertAuthenticator) Sequence() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.seq
}

// Stats reports the counters of the authenticator.
func (a *ClientCertAuthenticator) Stats() CertStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := a.stats
	stats.CAs = len(a.cas)
	stats.Certs = len(a.certs)
	stats.ActiveCerts = a.active
	return stats
}

// Snapshot exports authorities, certificates, cached chains and counters.
func (a *ClientCertAuthenticator) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	ids := make([]string, 0, len(a.cas))
	for id := range a.cas {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	snap := certSnapshot{
		Magic:   certSnapshotMagic,
		Version: certSnapshotVersion,
		Config:  a.cfg,
		Now:     a.now,
		Seq:     a.seq,
		Stats:   a.stats,
	}
	snap.CAs = make([]snapshotCA, 0, len(ids))
	for _, id := range ids {
		entry := a.cas[id]
		snap.CAs = append(snap.CAs, snapshotCA{
			View:    entry.view,
			Serials: append([]string(nil), entry.serials...),
		})
	}

	serials := make([]string, 0, len(a.certs))
	for serial := range a.certs {
		serials = append(serials, serial)
	}
	sort.Strings(serials)
	snap.Certs = make([]snapshotCert, 0, len(serials))
	for _, serial := range serials {
		entry := a.certs[serial]
		snap.Certs = append(snap.Certs, snapshotCert{
			View:       entry.cert,
			Chain:      append([]string(nil), entry.chain...),
			Issued:     entry.issued,
			Expires:    entry.expires,
			Generation: entry.generation,
		})
	}

	snap.Cache = make([]snapshotCache, 0, len(a.cache))
	for _, key := range a.order {
		if _, exists := a.cache[key]; !exists {
			continue
		}
		snap.Cache = append(snap.Cache, snapshotCache{
			Serial: key.serial,
			Chain:  splitChainFingerprint(key.chain),
		})
	}
	return marshalCertSnapshot(snap)
}

// Restore replaces the whole authenticator state with a snapshot.
func (a *ClientCertAuthenticator) Restore(data []byte) error {
	next, err := decodeCertSnapshot(data)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = next.cfg
	a.now = next.now
	a.seq = next.seq
	a.active = next.active
	a.cas = next.cas
	a.certs = next.certs
	a.cache = next.cache
	a.order = next.order
	a.stats = next.stats
	a.trimCacheLocked()
	return nil
}

// certSnapshot is the serialized form written by Snapshot.
type certSnapshot struct {
	Magic   string          `json:"magic"`
	Version int             `json:"version"`
	Config  CertConfig      `json:"config"`
	Now     int             `json:"now"`
	Seq     uint64          `json:"seq"`
	CAs     []snapshotCA    `json:"cas"`
	Certs   []snapshotCert  `json:"certs"`
	Cache   []snapshotCache `json:"cache"`
	Stats   CertStats       `json:"stats"`
}

type snapshotCA struct {
	View    CAView   `json:"view"`
	Serials []string `json:"serials"`
}

type snapshotCert struct {
	View       CertView `json:"view"`
	Chain      []string `json:"chain"`
	Issued     int      `json:"issued"`
	Expires    int      `json:"expires"`
	Generation uint64   `json:"generation"`
}

type snapshotCache struct {
	Serial string   `json:"serial"`
	Chain  []string `json:"chain"`
}

type decodedSnapshot struct {
	cfg    CertConfig
	now    int
	seq    uint64
	active int
	cas    map[string]*caEntry
	certs  map[string]*certEntry
	cache  map[chainCacheKey]struct{}
	order  []chainCacheKey
	stats  CertStats
}

// marshalCertSnapshot encodes a snapshot.
func marshalCertSnapshot(snap certSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validCertConfig reports whether the bounds are usable.
func validCertConfig(cfg CertConfig) bool {
	return cfg.MaxCAs > 0 && cfg.MaxCerts > 0 && cfg.MaxCachedChains > 0 && cfg.MaxChainDepth > 0 && cfg.MaxComparisons > 0 && cfg.CertTTL > 0
}

func (a *ClientCertAuthenticator) rejectAuthLocked(err error) error {
	a.stats.Rejected++
	return err
}

func (a *ClientCertAuthenticator) refreshExpiryLocked(entry *certEntry, serial string) {
	a.expireCertLocked(entry, serial, true)
}

func (a *ClientCertAuthenticator) expireCertLocked(entry *certEntry, serial string, purgeCache bool) bool {
	if entry == nil || entry.cert.State != CertActive || a.now < entry.expires {
		return false
	}
	entry.cert.State = CertExpired
	if a.active > 0 {
		a.active--
	}
	if ca := a.cas[entry.cert.CA]; ca != nil && ca.active > 0 {
		ca.active--
	}
	if purgeCache {
		a.removeSerialFromCacheLocked(serial)
	}
	return true
}

func (a *ClientCertAuthenticator) verifyChainShapeLocked(chain []string, expectedCA string, requireIssuer bool) (int, error) {
	return validateChainShape(a.cfg, chain, expectedCA, requireIssuer)
}

func chainFingerprint(chain []string) string {
	return strings.Join(chain, "\x00")
}

func splitChainFingerprint(fingerprint string) []string {
	if fingerprint == "" {
		return []string{""}
	}
	return strings.Split(fingerprint, "\x00")
}

func (a *ClientCertAuthenticator) addCacheLocked(key chainCacheKey) {
	if a.cfg.MaxCachedChains <= 0 {
		return
	}
	if _, exists := a.cache[key]; exists {
		return
	}
	for len(a.cache) >= a.cfg.MaxCachedChains && len(a.order) > 0 {
		oldest := a.order[0]
		a.order = a.order[1:]
		delete(a.cache, oldest)
	}
	a.cache[key] = struct{}{}
	a.order = append(a.order, key)
}

func (a *ClientCertAuthenticator) trimCacheLocked() {
	for len(a.cache) > a.cfg.MaxCachedChains && len(a.order) > 0 {
		oldest := a.order[0]
		a.order = a.order[1:]
		delete(a.cache, oldest)
	}
	a.compactCacheOrderLocked()
}

func (a *ClientCertAuthenticator) clearCacheLocked() {
	a.cache = make(map[chainCacheKey]struct{})
	a.order = nil
}

func (a *ClientCertAuthenticator) removeSerialFromCacheLocked(serial string) {
	for key := range a.cache {
		if key.serial == serial {
			delete(a.cache, key)
		}
	}
	a.compactCacheOrderLocked()
}

func (a *ClientCertAuthenticator) compactCacheOrderLocked() {
	kept := a.order[:0]
	for _, key := range a.order {
		if _, exists := a.cache[key]; exists {
			kept = append(kept, key)
		}
	}
	a.order = kept
}

func decodeCertSnapshot(data []byte) (*decodedSnapshot, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}
	var snap certSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snap.Magic != certSnapshotMagic || snap.Version != certSnapshotVersion || !validCertConfig(snap.Config) {
		return nil, fmt.Errorf("%w: unsupported snapshot header or bounds", ErrBadSnapshot)
	}
	if snap.Now < 0 || snap.Seq == 0 && (len(snap.CAs) > 0 || len(snap.Certs) > 0) {
		return nil, ErrBadSnapshot
	}
	if len(snap.CAs) > snap.Config.MaxCAs {
		return nil, fmt.Errorf("%w: authority count exceeds the restored bound", ErrBadSnapshot)
	}

	result := &decodedSnapshot{
		cfg:   snap.Config,
		now:   snap.Now,
		seq:   snap.Seq,
		cas:   make(map[string]*caEntry, len(snap.CAs)),
		certs: make(map[string]*certEntry, len(snap.Certs)),
		cache: make(map[chainCacheKey]struct{}, len(snap.Cache)),
		stats: snap.Stats,
	}
	serialOwner := make(map[string]string, len(snap.Certs))
	for _, caSnap := range snap.CAs {
		view := caSnap.View
		if view.ID == "" || view.Generation == 0 || (view.State != CAActive && view.State != CARetired) || view.Issued < 0 {
			return nil, fmt.Errorf("%w: invalid authority record", ErrBadSnapshot)
		}
		if _, duplicate := result.cas[view.ID]; duplicate {
			return nil, fmt.Errorf("%w: duplicate authority %q", ErrBadSnapshot, view.ID)
		}
		if len(caSnap.Serials) != view.Issued {
			return nil, fmt.Errorf("%w: authority %q issue count does not match its serials", ErrBadSnapshot, view.ID)
		}
		ca := &caEntry{view: view, serials: append([]string(nil), caSnap.Serials...)}
		result.cas[view.ID] = ca
		for _, serial := range ca.serials {
			if serial == "" {
				return nil, fmt.Errorf("%w: empty serial in authority %q", ErrBadSnapshot, view.ID)
			}
			if previous, exists := serialOwner[serial]; exists {
				return nil, fmt.Errorf("%w: serial %q belongs to %q and %q", ErrBadSnapshot, serial, previous, view.ID)
			}
			serialOwner[serial] = view.ID
		}
	}

	for _, certSnap := range snap.Certs {
		view := certSnap.View
		if view.Serial == "" || view.CA == "" || view.SAN == "" || certSnap.Generation == 0 || certSnap.Issued < 0 || certSnap.Expires < 0 {
			return nil, fmt.Errorf("%w: invalid certificate record", ErrBadSnapshot)
		}
		if view.State != CertActive && view.State != CertRevoked && view.State != CertExpired {
			return nil, fmt.Errorf("%w: invalid certificate state %q", ErrBadSnapshot, view.State)
		}
		if _, duplicate := result.certs[view.Serial]; duplicate {
			return nil, fmt.Errorf("%w: duplicate certificate %q", ErrBadSnapshot, view.Serial)
		}
		ca := result.cas[view.CA]
		if ca == nil || certSnap.Generation > ca.view.Generation {
			return nil, fmt.Errorf("%w: certificate %q references an invalid authority generation", ErrBadSnapshot, view.Serial)
		}
		if owner, known := serialOwner[view.Serial]; !known || owner != view.CA {
			return nil, fmt.Errorf("%w: certificate %q is absent from its authority index", ErrBadSnapshot, view.Serial)
		}
		if err := validateIssuedChain(certSnap.Chain, view.CA); err != nil {
			return nil, fmt.Errorf("%w: certificate %q has an invalid chain: %v", ErrBadSnapshot, view.Serial, err)
		}
		entry := &certEntry{
			cert:       view,
			chain:      append([]string(nil), certSnap.Chain...),
			issued:     certSnap.Issued,
			expires:    certSnap.Expires,
			generation: certSnap.Generation,
		}
		result.certs[view.Serial] = entry
		if view.State == CertActive {
			result.active++
			ca.active++
		}
	}
	if result.active > snap.Config.MaxCerts {
		return nil, fmt.Errorf("%w: active certificates exceed the restored bound", ErrBadSnapshot)
	}
	if len(snap.Cache) > snap.Config.MaxCachedChains {
		return nil, fmt.Errorf("%w: chain cache exceeds the restored bound", ErrBadSnapshot)
	}
	for _, cached := range snap.Cache {
		cert := result.certs[cached.Serial]
		if cert == nil {
			return nil, fmt.Errorf("%w: cached chain references an unknown certificate", ErrBadSnapshot)
		}
		if err := validateIssuedChain(cached.Chain, cert.cert.CA); err != nil {
			return nil, fmt.Errorf("%w: cached chain is invalid: %v", ErrBadSnapshot, err)
		}
		key := chainCacheKey{serial: cached.Serial, chain: chainFingerprint(cached.Chain)}
		if _, duplicate := result.cache[key]; duplicate {
			return nil, fmt.Errorf("%w: duplicate cached chain", ErrBadSnapshot)
		}
		result.cache[key] = struct{}{}
		result.order = append(result.order, key)
	}
	if err := validateSnapshotStats(snap.Stats); err != nil {
		return nil, err
	}
	return result, nil
}

func validateChainShape(cfg CertConfig, chain []string, expectedCA string, requireIssuer bool) (int, error) {
	if len(chain) == 0 {
		return 0, ErrChainIncomplete
	}
	limit := cfg.MaxChainDepth
	if cfg.MaxComparisons < limit {
		limit = cfg.MaxComparisons
	}
	if len(chain) > limit {
		return 0, ErrChainDepth
	}
	for _, node := range chain {
		if node == "" || strings.Contains(node, "\x00") {
			return 0, ErrChainIncomplete
		}
	}
	if requireIssuer && chain[0] != expectedCA {
		return 0, ErrChainIncomplete
	}
	return len(chain), nil
}

func validateIssuedChain(chain []string, expectedCA string) error {
	if len(chain) == 0 {
		return ErrChainIncomplete
	}
	for _, node := range chain {
		if node == "" || strings.Contains(node, "\x00") {
			return ErrChainIncomplete
		}
	}
	if chain[0] != expectedCA {
		return ErrChainIncomplete
	}
	return nil
}

func validateSnapshotStats(stats CertStats) error {
	if stats.CAs < 0 || stats.Certs < 0 || stats.ActiveCerts < 0 || stats.Auths < 0 ||
		stats.Succeeded < 0 || stats.Revoked < 0 || stats.Rejected < 0 ||
		stats.ChainBuilds < 0 || stats.Comparisons < 0 {
		return fmt.Errorf("%w: snapshot counters cannot be negative", ErrBadSnapshot)
	}
	if stats.Succeeded > stats.Auths || stats.Rejected > stats.Auths {
		return fmt.Errorf("%w: snapshot authentication counters are inconsistent", ErrBadSnapshot)
	}
	return nil
}

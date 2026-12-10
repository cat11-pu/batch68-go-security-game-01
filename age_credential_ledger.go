package task

import (
	"errors"
	"sort"
	"strconv"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the age-assurance credential ledger.
var (
	ErrConfig              = errors.New("invalid credential config")
	ErrArgument            = errors.New("invalid credential argument")
	ErrUnknownIssuer       = errors.New("unknown credential issuer")
	ErrDuplicateIssuer     = errors.New("credential issuer already registered")
	ErrIssuerLimit         = errors.New("credential issuer table full")
	ErrUnknownKey          = errors.New("unknown issuer key generation")
	ErrKeyOrder            = errors.New("issuer key generation must advance one step")
	ErrKeyHistory          = errors.New("issuer key history full")
	ErrUnknownCredential   = errors.New("unknown credential")
	ErrDuplicateCredential = errors.New("user already holds a credential")
	ErrCredentialLimit     = errors.New("credential table full")
	ErrAgeLimit            = errors.New("credential age exceeds the issuance limit")
	ErrRevoked             = errors.New("credential is revoked")
	ErrExpired             = errors.New("credential is expired")
	ErrIssuerKeyStale      = errors.New("credential issuer key generation is stale")
	ErrSnapshot            = errors.New("malformed credential snapshot")
	ErrInvariant           = errors.New("credential ledger invariant violated")
)

// Config bounds one age-assurance credential ledger. Every bound must be
// positive. MaxCredentialAgeDays is an issuance limit: shrinking it never
// invalidates credentials that were already issued.
type Config struct {
	MaxCredentials       int // credentials the ledger may hold at once
	MaxIssuers           int // issuers that may be registered at once
	MaxKeyHistory        int // key generations one issuer may hold
	MaxCredentialAgeDays int // oldest credential age, in days, that may be issued
	MaxScan              int // entries one operation may inspect
}

// IssuerView reports one registered issuer.
type IssuerView struct {
	Issuer      string
	KeyGen      uint64
	Keys        int
	Credentials int
}

// KeyView reports one issuer key generation.
type KeyView struct {
	Issuer      string
	KeyGen      uint64
	Credentials int
	Active      bool
}

// CredentialView reports one issued credential.
type CredentialView struct {
	User         string
	Issuer       string
	IssuerKeyGen uint64
	AgeDays      int
	Revoked      bool
	Expired      bool
}

// PresentationReport is the outcome of one presentation.
type PresentationReport struct {
	User      string
	Issuer    string
	MinAge    int
	Valid     bool
	AgeOver   bool
	Disclosed int
	Cached    bool
	Scanned   int
	Revision  uint64
}

// RevokeReport is the outcome of one accepted revocation.
type RevokeReport struct {
	User     string
	Revoked  int
	Scanned  int
	Revision uint64
}

// ExpireReport describes one expiration pass.
type ExpireReport struct {
	Limit    int
	Expired  int
	Dropped  int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Credentials int
	Issuers     int
	Revoked     int
	Expired     int
	Keys        int
	Revision    uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	IssuerRegistrations int64
	Issues              int64
	Presents            int64
	Revokes             int64
	Expires             int64
	Rotations           int64
	Rejected            int64
	Restores            int64
	CacheHits           int64
	CacheDrops          int64
	CredentialsHeld     int
	IssuersHeld         int
	KeysHeld            int
	Scanned             int
	Revision            uint64
}

// issuerKeyRow keeps one issuer key generation and its credential count.
type issuerKeyRow struct {
	keyGen      uint64
	credentials int
	active      bool
}

// issuerRow keeps one issuer and its key generations.
type issuerRow struct {
	issuer string
	keyGen uint64
	keys   map[uint64]*issuerKeyRow
}

// credentialRow keeps one issued credential.
type credentialRow struct {
	user         string
	issuer       string
	issuerKeyGen uint64
	ageDays      int
	revoked      bool
	expired      bool
}

// cacheRow keeps one cached presentation result.
type cacheRow struct {
	minAge  int
	valid   bool
	ageOver bool
}

// AgeCredentialLedger arbitrates the issuer key ring and the credential table.
// The issuer side keeps key generations and per-generation credential counts;
// the credential side keeps the issued claims, revocations and expirations. Both
// sides share one credential cap, one issuer cap, one key-history cap, one
// issuance-age limit, one revision and one set of counters.
type AgeCredentialLedger struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	issuers     map[string]*issuerRow
	credentials map[string]*credentialRow
	cache       map[string]*cacheRow
	lastIssue   CredentialView
	lastPresent PresentationReport
	lastRevoke  RevokeReport
	lastExpire  ExpireReport
	stats       Stats
}

// NewAgeCredentialLedger builds an empty, usable ledger with the given bounds.
func NewAgeCredentialLedger(cfg Config) *AgeCredentialLedger {
	return &AgeCredentialLedger{
		cfg:         cfg,
		issuers:     make(map[string]*issuerRow),
		credentials: make(map[string]*credentialRow),
		cache:       make(map[string]*cacheRow),
	}
}

// Config returns the bounds the ledger was built with.
func (l *AgeCredentialLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive, the credential, issuer and key capacities must not fall below the
// usage already held, and the issuance-age limit may be raised or lowered
// freely: existing credentials keep the age they were issued with.
func (l *AgeCredentialLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole ledger.
func (l *AgeCredentialLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// IssuerCount reports how many issuers are registered.
func (l *AgeCredentialLedger) IssuerCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.issuers)
}

// Issuer reports one registered issuer.
func (l *AgeCredentialLedger) Issuer(issuer string) (IssuerView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.issuers[issuer]
	if !ok {
		return IssuerView{}, false
	}
	return l.issuerView(row), true
}

// Issuers lists the registered issuers in ascending identifier order.
func (l *AgeCredentialLedger) Issuers() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.issuers))
	for id := range l.issuers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// RegisterIssuer registers one issuer and installs its first key generation.
func (l *AgeCredentialLedger) RegisterIssuer(issuer string) (IssuerView, error) {
	return IssuerView{}, errNotImplemented
}

// KeyCount reports how many key generations one issuer holds.
func (l *AgeCredentialLedger) KeyCount(issuer string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.issuers[issuer]
	if !ok {
		return 0
	}
	return len(row.keys)
}

// Keys lists the key generations of one issuer in ascending order.
func (l *AgeCredentialLedger) Keys(issuer string) []KeyView {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.issuers[issuer]
	if !ok {
		return nil
	}
	gens := make([]uint64, 0, len(row.keys))
	for gen := range row.keys {
		gens = append(gens, gen)
	}
	sort.Slice(gens, func(i, j int) bool { return gens[i] < gens[j] })
	views := make([]KeyView, 0, len(gens))
	for _, gen := range gens {
		views = append(views, keyView(issuer, row.keys[gen]))
	}
	return views
}

// KeyAt reports one issuer key generation.
func (l *AgeCredentialLedger) KeyAt(issuer string, keyGen uint64) (KeyView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.issuers[issuer]
	if !ok {
		return KeyView{}, false
	}
	key, ok := row.keys[keyGen]
	if !ok {
		return KeyView{}, false
	}
	return keyView(issuer, key), true
}

// CurrentIssuerKey reports the key generation that signs new credentials.
func (l *AgeCredentialLedger) CurrentIssuerKey(issuer string) (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.issuers[issuer]
	if !ok {
		return 0, false
	}
	return row.keyGen, true
}

// RotateIssuerKey installs the next key generation of one issuer. The requested
// generation must follow the current one by exactly one step and the key
// history must still have room. Credentials bound to an older generation stop
// presenting once the new generation is installed.
func (l *AgeCredentialLedger) RotateIssuerKey(issuer string, next uint64) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// IssueCredential issues one credential for a user. The user and issuer must
// exist, the user must not already hold a credential, the age must be positive
// and within the current issuance limit and the credential table must still
// have room. The credential is bound to the issuer's current key generation.
func (l *AgeCredentialLedger) IssueCredential(user string, issuer string, ageDays int) (CredentialView, error) {
	return CredentialView{}, errNotImplemented
}

// CredentialCount reports how many credentials are held.
func (l *AgeCredentialLedger) CredentialCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.credentials)
}

// Credential reports one issued credential.
func (l *AgeCredentialLedger) Credential(user string) (CredentialView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.credentials[user]
	if !ok {
		return CredentialView{}, false
	}
	return credentialView(row), true
}

// Credentials lists the held credentials in ascending user order.
func (l *AgeCredentialLedger) Credentials() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.credentials))
	for id := range l.credentials {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// PresentCredential presents one credential to a verifier asking for a minimum
// age. The credential must exist, must not be revoked or expired and must still
// be bound to the issuer's current key generation. Only the minimum-age answer
// and the validity verdict are disclosed. Results are cached per user and
// minimum age.
func (l *AgeCredentialLedger) PresentCredential(user string, minAge int) (PresentationReport, error) {
	return PresentationReport{}, errNotImplemented
}

// RevokeCredential revokes one credential. A revoked credential cannot present
// and cached presentations that mention the user are discarded.
func (l *AgeCredentialLedger) RevokeCredential(user string) (RevokeReport, error) {
	return RevokeReport{}, errNotImplemented
}

// Revoked lists the revoked users in ascending order.
func (l *AgeCredentialLedger) Revoked() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0)
	for user, row := range l.credentials {
		if row.revoked {
			ids = append(ids, user)
		}
	}
	sort.Strings(ids)
	return ids
}

// ExpireCredentials marks every credential older than the given limit as
// expired. The limit must be positive; a credential exactly at the limit stays
// usable. The pass clears cached presentations.
func (l *AgeCredentialLedger) ExpireCredentials(maxAgeDays int) (ExpireReport, error) {
	return ExpireReport{}, errNotImplemented
}

// Expired lists the expired users in ascending order.
func (l *AgeCredentialLedger) Expired() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0)
	for user, row := range l.credentials {
		if row.expired {
			ids = append(ids, user)
		}
	}
	sort.Strings(ids)
	return ids
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *AgeCredentialLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, revision,
// issuers, key generations, credentials, revocations, expirations and cached
// presentations are restored together. Already-issued credentials are not
// re-judged against the current issuance-age limit: a self-produced snapshot is
// always accepted. A malformed payload is rejected atomically.
func (l *AgeCredentialLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *AgeCredentialLedger) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (l *AgeCredentialLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := Summary{
		Credentials: len(l.credentials),
		Issuers:     len(l.issuers),
		Keys:        l.keyCount(),
		Revision:    l.revision,
	}
	for _, row := range l.credentials {
		if row.revoked {
			summary.Revoked++
		}
		if row.expired {
			summary.Expired++
		}
	}
	return summary
}

// Stats reports the counters of the ledger.
func (l *AgeCredentialLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.CredentialsHeld = len(l.credentials)
	stats.IssuersHeld = len(l.issuers)
	stats.KeysHeld = l.keyCount()
	stats.Revision = l.revision
	return stats
}

// LastIssue reports the most recent issued credential.
func (l *AgeCredentialLedger) LastIssue() CredentialView {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastIssue
}

// LastPresent reports the most recent presentation.
func (l *AgeCredentialLedger) LastPresent() PresentationReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastPresent
}

// LastRevoke reports the most recent revocation.
func (l *AgeCredentialLedger) LastRevoke() RevokeReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastRevoke
}

// LastExpire reports the most recent expiration pass.
func (l *AgeCredentialLedger) LastExpire() ExpireReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastExpire
}

func (l *AgeCredentialLedger) issuerView(row *issuerRow) IssuerView {
	view := IssuerView{Issuer: row.issuer, KeyGen: row.keyGen, Keys: len(row.keys)}
	for _, key := range row.keys {
		view.Credentials += key.credentials
	}
	return view
}

func keyView(issuer string, row *issuerKeyRow) KeyView {
	return KeyView{
		Issuer:      issuer,
		KeyGen:      row.keyGen,
		Credentials: row.credentials,
		Active:      row.active,
	}
}

func credentialView(row *credentialRow) CredentialView {
	return CredentialView{
		User:         row.user,
		Issuer:       row.issuer,
		IssuerKeyGen: row.issuerKeyGen,
		AgeDays:      row.ageDays,
		Revoked:      row.revoked,
		Expired:      row.expired,
	}
}

func (l *AgeCredentialLedger) keyCount() int {
	total := 0
	for _, issuer := range l.issuers {
		total += len(issuer.keys)
	}
	return total
}

func (l *AgeCredentialLedger) cacheKey(user string, minAge int) string {
	return user + "\x00" + strconv.Itoa(minAge)
}

func (l *AgeCredentialLedger) clearCache() {
	l.stats.CacheDrops += int64(len(l.cache))
	l.cache = make(map[string]*cacheRow)
}

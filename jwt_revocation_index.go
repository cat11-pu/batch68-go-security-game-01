package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the revocation index.
var (
	ErrIndexConfig   = errors.New("invalid revocation index config")
	ErrTokenRequest  = errors.New("invalid token request")
	ErrTokenExists   = errors.New("token already registered")
	ErrCatalogFull   = errors.New("token catalog full")
	ErrUnknownToken  = errors.New("token not registered")
	ErrTokenRevoked  = errors.New("token is revoked")
	ErrTokenSpent    = errors.New("token already spent")
	ErrRetiredEpoch  = errors.New("token epoch retired")
	ErrDamagedState  = errors.New("malformed revocation checkpoint")
	ErrStateMismatch = errors.New("revocation index inconsistent")
)

// Token states kept by the index.
const (
	TokenActive   = "active"
	TokenRedeemed = "redeemed"
	TokenRevoked  = "revoked"
)

// Verdict reasons reported by a check.
const (
	VerdictAllowed = "allowed"
	VerdictRevoked = "revoked"
	VerdictSpent   = "spent"
	VerdictRetired = "retired"
)

// IndexConfig bounds one revocation index instance.
type IndexConfig struct {
	// MaxTokens caps the number of token records kept in the catalog.
	MaxTokens int
	// MaxScan caps the comparisons one decision may perform.
	MaxScan int
	// MaxGenerations is how many generations of records are retained.
	MaxGenerations int
}

// TokenView is the observable state of one token record.
type TokenView struct {
	TokenID    string
	Generation uint64
	State      string
	Revision   uint64
}

// RevocationView is the observable state of one revocation.
type RevocationView struct {
	TokenID    string
	Reason     string
	Generation uint64
	Revision   uint64
}

// Verdict is the disposition of one check or redemption.
type Verdict struct {
	TokenID    string
	Allowed    bool
	Reason     string
	Generation uint64
}

// RotationReport describes one generation rotation.
type RotationReport struct {
	Generation uint64
	Retired    uint64
	Tokens     int
}

// PurgeReport describes one retention purge.
type PurgeReport struct {
	Generation         uint64
	Before             int
	After              int
	Dropped            int
	RevocationsDropped int
}

// IndexStats counts the activity of one revocation index.
type IndexStats struct {
	Issued      int64
	Redeemed    int64
	Revoked     int64
	Rotated     int64
	Purged      int64
	Rejected    int64
	Restores    int64
	Scanned     int
	Tokens      int
	Revocations int
	Generations int
}

// IndexSummary reports the shape of the live index.
type IndexSummary struct {
	Tokens      int
	Revocations int
	Generations int
	Generation  uint64
}

// tokenRecord is the private record of one token.
type tokenRecord struct {
	generation uint64
	state      string
	revision   uint64
}

// revocationRecord is the private record of one revocation.
type revocationRecord struct {
	reason     string
	generation uint64
	revision   uint64
}

// RevocationIndex arbitrates token redemption, revocation and generation
// retention.
type RevocationIndex struct {
	cfg IndexConfig

	mu          sync.Mutex
	generation  uint64
	tokens      map[string]tokenRecord
	revocations map[string]revocationRecord
	lastPurge   PurgeReport
	stats       IndexStats
}

// NewRevocationIndex builds a usable, empty revocation index with the given
// bounds.
func NewRevocationIndex(cfg IndexConfig) *RevocationIndex {
	return &RevocationIndex{
		cfg:         cfg,
		generation:  1,
		tokens:      make(map[string]tokenRecord),
		revocations: make(map[string]revocationRecord),
	}
}

// Config returns the bounds the index was built with.
func (r *RevocationIndex) Config() IndexConfig {
	return r.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (r *RevocationIndex) Reconfigure(cfg IndexConfig) error {
	return errNotImplemented
}

// Issue registers one token in the current generation.
func (r *RevocationIndex) Issue(tokenID string) (TokenView, error) {
	return TokenView{}, errNotImplemented
}

// Revoke makes one token permanently unavailable.
func (r *RevocationIndex) Revoke(tokenID, reason string) (RevocationView, error) {
	return RevocationView{}, errNotImplemented
}

// Redeem allows one token through exactly once.
func (r *RevocationIndex) Redeem(tokenID string) (TokenView, error) {
	return TokenView{}, errNotImplemented
}

// Check reports whether one token may still be allowed through.
func (r *RevocationIndex) Check(tokenID string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Lookup returns the observable state of one token.
func (r *RevocationIndex) Lookup(tokenID string) (TokenView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return TokenView{TokenID: tokenID}, false
}

// Revocation returns the revocation record of one token.
func (r *RevocationIndex) Revocation(tokenID string) (RevocationView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RevocationView{TokenID: tokenID}, false
}

// Rotate retires the current generation and opens a new one.
func (r *RevocationIndex) Rotate() (RotationReport, error) {
	return RotationReport{}, errNotImplemented
}

// Purge drops token and revocation records outside the retention window.
func (r *RevocationIndex) Purge() (PurgeReport, error) {
	return PurgeReport{}, errNotImplemented
}

// LastPurge reports the most recent retention purge.
func (r *RevocationIndex) LastPurge() PurgeReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return PurgeReport{}
}

// EpochCount reports how many token records belong to one generation.
func (r *RevocationIndex) EpochCount(generation uint64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return 0
}

// Epochs lists the generations that still hold token records.
func (r *RevocationIndex) Epochs() []uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return nil
}

// TokenCount reports how many token records are indexed.
func (r *RevocationIndex) TokenCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return 0
}

// RevocationCount reports how many revocation records are indexed.
func (r *RevocationIndex) RevocationCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return 0
}

// Stats reports the counters of the index.
func (r *RevocationIndex) Stats() IndexStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return IndexStats{}
}

// Summary reports the shape of the live index.
func (r *RevocationIndex) Summary() IndexSummary {
	r.mu.Lock()
	defer r.mu.Unlock()
	return IndexSummary{}
}

// Generation reports the current generation.
func (r *RevocationIndex) Generation() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation
}

// Validate checks the internal consistency of the index.
func (r *RevocationIndex) Validate() error {
	return errNotImplemented
}

// Snapshot exports the index as opaque bytes.
func (r *RevocationIndex) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole index with one exported earlier.
func (r *RevocationIndex) Restore(data []byte) error {
	return errNotImplemented
}

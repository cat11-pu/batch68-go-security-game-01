package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

// epochBucket indexes the identifiers that still have records in one
// generation. Purging a whole generation therefore never has to scan the
// global token or revocation maps to discover what belongs to it.
type epochBucket struct {
	tokens      map[string]struct{}
	revocations map[string]struct{}
}

// RevocationIndex arbitrates token redemption, revocation and generation
// retention.
type RevocationIndex struct {
	cfg IndexConfig

	mu          sync.Mutex
	generation  uint64
	tokens      map[string]tokenRecord
	revocations map[string]revocationRecord
	epochs      map[uint64]*epochBucket
	issued      map[string]struct{}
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
		epochs:      make(map[uint64]*epochBucket),
		issued:      make(map[string]struct{}),
	}
}

// Config returns the bounds the index was built with.
func (r *RevocationIndex) Config() IndexConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (r *RevocationIndex) Reconfigure(cfg IndexConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !validIndexConfig(cfg) {
		return ErrIndexConfig
	}
	r.cfg = cfg
	return nil
}

// Issue registers one token in the current generation.
func (r *RevocationIndex) Issue(tokenID string) (TokenView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.stats.Scanned = 1
	if !validIndexConfig(r.cfg) {
		return TokenView{}, ErrIndexConfig
	}
	if isBlank(tokenID) {
		r.stats.Rejected++
		return TokenView{}, ErrTokenRequest
	}
	if _, exists := r.issued[tokenID]; exists {
		r.stats.Rejected++
		return TokenView{}, ErrTokenExists
	}
	if len(r.tokens) >= r.cfg.MaxTokens {
		r.stats.Rejected++
		return TokenView{}, ErrCatalogFull
	}

	record := tokenRecord{
		generation: r.generation,
		state:      TokenActive,
		revision:   1,
	}
	r.tokens[tokenID] = record
	r.issued[tokenID] = struct{}{}
	r.addTokenToEpochLocked(tokenID, r.generation)
	r.stats.Issued++
	return tokenView(tokenID, record), nil
}

// Revoke makes one token permanently unavailable.
func (r *RevocationIndex) Revoke(tokenID, reason string) (RevocationView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.stats.Scanned = 1
	if !validIndexConfig(r.cfg) {
		return RevocationView{}, ErrIndexConfig
	}
	if isBlank(tokenID) || isBlank(reason) {
		r.stats.Rejected++
		return RevocationView{}, ErrTokenRequest
	}

	record, ok := r.tokens[tokenID]
	if !ok {
		r.stats.Rejected++
		return RevocationView{}, ErrUnknownToken
	}
	switch record.state {
	case TokenRevoked:
		r.stats.Rejected++
		return RevocationView{}, ErrTokenRevoked
	case TokenActive:
		// Handled below.
	case TokenRedeemed:
		// Handled below.
	default:
		r.stats.Rejected++
		return RevocationView{}, ErrStateMismatch
	}
	if record.generation != r.generation {
		r.stats.Rejected++
		return RevocationView{}, ErrRetiredEpoch
	}
	if record.state == TokenRedeemed {
		r.stats.Rejected++
		return RevocationView{}, ErrTokenSpent
	}

	record.state = TokenRevoked
	record.revision++
	r.tokens[tokenID] = record
	revocation := revocationRecord{
		reason:     reason,
		generation: record.generation,
		revision:   record.revision,
	}
	r.revocations[tokenID] = revocation
	r.addRevocationToEpochLocked(tokenID, record.generation)
	r.stats.Revoked++
	return revocationView(tokenID, revocation), nil
}

// Redeem allows one token through exactly once.
func (r *RevocationIndex) Redeem(tokenID string) (TokenView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.stats.Scanned = 1
	if !validIndexConfig(r.cfg) {
		return TokenView{}, ErrIndexConfig
	}
	if isBlank(tokenID) {
		r.stats.Rejected++
		return TokenView{}, ErrTokenRequest
	}

	record, ok := r.tokens[tokenID]
	if !ok {
		r.stats.Rejected++
		return TokenView{}, ErrUnknownToken
	}
	switch record.state {
	case TokenRevoked:
		r.stats.Rejected++
		return TokenView{}, ErrTokenRevoked
	case TokenActive:
		// Handled below.
	case TokenRedeemed:
		// Handled below.
	default:
		r.stats.Rejected++
		return TokenView{}, ErrStateMismatch
	}
	if record.generation != r.generation {
		r.stats.Rejected++
		return TokenView{}, ErrRetiredEpoch
	}
	if record.state == TokenRedeemed {
		r.stats.Rejected++
		return TokenView{}, ErrTokenSpent
	}

	record.state = TokenRedeemed
	record.revision++
	r.tokens[tokenID] = record
	r.stats.Redeemed++
	return tokenView(tokenID, record), nil
}

// Check reports whether one token may still be allowed through.
func (r *RevocationIndex) Check(tokenID string) (Verdict, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.stats.Scanned = 1
	if !validIndexConfig(r.cfg) {
		return Verdict{}, ErrIndexConfig
	}
	if isBlank(tokenID) {
		r.stats.Rejected++
		return Verdict{}, ErrTokenRequest
	}
	record, ok := r.tokens[tokenID]
	if !ok {
		r.stats.Rejected++
		return Verdict{}, ErrUnknownToken
	}

	verdict := Verdict{
		TokenID:    tokenID,
		Allowed:    false,
		Generation: r.generation,
	}
	if record.state == TokenRevoked {
		verdict.Reason = VerdictRevoked
		return verdict, nil
	}
	if record.generation != r.generation {
		verdict.Reason = VerdictRetired
		return verdict, nil
	}
	switch record.state {
	case TokenActive:
		verdict.Allowed = true
		verdict.Reason = VerdictAllowed
	case TokenRedeemed:
		verdict.Reason = VerdictSpent
	default:
		return Verdict{}, ErrStateMismatch
	}
	return verdict, nil
}

// Lookup returns the observable state of one token.
func (r *RevocationIndex) Lookup(tokenID string) (TokenView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, ok := r.tokens[tokenID]
	if !ok {
		return TokenView{TokenID: tokenID}, false
	}
	return tokenView(tokenID, record), true
}

// Revocation returns the revocation record of one token.
func (r *RevocationIndex) Revocation(tokenID string) (RevocationView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, ok := r.revocations[tokenID]
	if !ok {
		return RevocationView{TokenID: tokenID}, false
	}
	return revocationView(tokenID, record), true
}

// Rotate retires the current generation and opens a new one.
func (r *RevocationIndex) Rotate() (RotationReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.stats.Scanned = 1
	if !validIndexConfig(r.cfg) {
		return RotationReport{}, ErrIndexConfig
	}
	if r.generation == ^uint64(0) {
		return RotationReport{}, ErrIndexConfig
	}

	retired := r.generation
	retiredTokens := r.epochCountLocked(retired)
	r.generation++
	r.stats.Rotated++
	return RotationReport{
		Generation: r.generation,
		Retired:    retired,
		Tokens:     retiredTokens,
	}, nil
}

// Purge drops token and revocation records outside the retention window.
func (r *RevocationIndex) Purge() (PurgeReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.stats.Scanned = 1
	if !validIndexConfig(r.cfg) {
		return PurgeReport{}, ErrIndexConfig
	}

	cutoff := uint64(1)
	if uint64(r.cfg.MaxGenerations) <= r.generation {
		cutoff = r.generation - uint64(r.cfg.MaxGenerations) + 1
	}

	report := PurgeReport{
		Generation: r.generation,
		Before:     len(r.tokens),
	}
	for generation, bucket := range r.epochs {
		if generation >= cutoff {
			continue
		}
		for tokenID := range bucket.tokens {
			delete(r.tokens, tokenID)
		}
		for tokenID := range bucket.revocations {
			delete(r.revocations, tokenID)
		}
		report.Dropped += len(bucket.tokens)
		report.RevocationsDropped += len(bucket.revocations)
		delete(r.epochs, generation)
	}
	report.After = len(r.tokens)
	r.lastPurge = report
	r.stats.Purged += int64(report.Dropped)
	return report, nil
}

// LastPurge reports the most recent retention purge.
func (r *RevocationIndex) LastPurge() PurgeReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastPurge
}

// EpochCount reports how many token records belong to one generation.
func (r *RevocationIndex) EpochCount(generation uint64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epochCountLocked(generation)
}

// Epochs lists the generations that still hold token records.
func (r *RevocationIndex) Epochs() []uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	generations := make([]uint64, 0, len(r.epochs))
	for generation, bucket := range r.epochs {
		if len(bucket.tokens) != 0 {
			generations = append(generations, generation)
		}
	}
	sort.Slice(generations, func(i, j int) bool { return generations[i] < generations[j] })
	return generations
}

// TokenCount reports how many token records are indexed.
func (r *RevocationIndex) TokenCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.tokens)
}

// RevocationCount reports how many revocation records are indexed.
func (r *RevocationIndex) RevocationCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.revocations)
}

// Stats reports the counters of the index.
func (r *RevocationIndex) Stats() IndexStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	stats := r.stats
	stats.Tokens = len(r.tokens)
	stats.Revocations = len(r.revocations)
	stats.Generations = r.generationCountLocked()
	return stats
}

// Summary reports the shape of the live index.
func (r *RevocationIndex) Summary() IndexSummary {
	r.mu.Lock()
	defer r.mu.Unlock()
	return IndexSummary{
		Tokens:      len(r.tokens),
		Revocations: len(r.revocations),
		Generations: r.generationCountLocked(),
		Generation:  r.generation,
	}
}

// Generation reports the current generation.
func (r *RevocationIndex) Generation() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation
}

// Validate checks the internal consistency of the index.
func (r *RevocationIndex) Validate() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.validateLocked()
}

const (
	checkpointVersion = 1
	checkpointMagic   = "RVI1"
	checkpointHashLen = sha256.Size
)

type checkpointToken struct {
	TokenID    string `json:"token_id"`
	Generation uint64 `json:"generation"`
	State      string `json:"state"`
	Revision   uint64 `json:"revision"`
}

type checkpointRevocation struct {
	TokenID    string `json:"token_id"`
	Reason     string `json:"reason"`
	Generation uint64 `json:"generation"`
	Revision   uint64 `json:"revision"`
}

type checkpoint struct {
	Version     int                    `json:"version"`
	Config      IndexConfig            `json:"config"`
	Generation  uint64                 `json:"generation"`
	Issued      []string               `json:"issued"`
	Tokens      []checkpointToken      `json:"tokens"`
	Revocations []checkpointRevocation `json:"revocations"`
	Stats       IndexStats             `json:"stats"`
	LastPurge   PurgeReport            `json:"last_purge"`
}

// Snapshot exports the index as opaque bytes.
func (r *RevocationIndex) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.validateLocked(); err != nil {
		return nil, err
	}
	cp := checkpoint{
		Version:     checkpointVersion,
		Config:      r.cfg,
		Generation:  r.generation,
		Issued:      make([]string, 0, len(r.issued)),
		Tokens:      make([]checkpointToken, 0, len(r.tokens)),
		Revocations: make([]checkpointRevocation, 0, len(r.revocations)),
		Stats:       r.stats,
		LastPurge:   r.lastPurge,
	}
	cp.Stats.Tokens = len(r.tokens)
	cp.Stats.Revocations = len(r.revocations)
	cp.Stats.Generations = r.generationCountLocked()
	for tokenID := range r.issued {
		cp.Issued = append(cp.Issued, tokenID)
	}
	for tokenID, record := range r.tokens {
		cp.Tokens = append(cp.Tokens, checkpointToken{
			TokenID:    tokenID,
			Generation: record.generation,
			State:      record.state,
			Revision:   record.revision,
		})
	}
	for tokenID, record := range r.revocations {
		cp.Revocations = append(cp.Revocations, checkpointRevocation{
			TokenID:    tokenID,
			Reason:     record.reason,
			Generation: record.generation,
			Revision:   record.revision,
		})
	}
	sort.Strings(cp.Issued)
	sort.Slice(cp.Tokens, func(i, j int) bool { return cp.Tokens[i].TokenID < cp.Tokens[j].TokenID })
	sort.Slice(cp.Revocations, func(i, j int) bool { return cp.Revocations[i].TokenID < cp.Revocations[j].TokenID })

	payload, err := json.Marshal(cp)
	if err != nil {
		return nil, ErrStateMismatch
	}
	sum := sha256.Sum256(payload)
	out := make([]byte, 0, len(checkpointMagic)+checkpointHashLen+len(payload))
	out = append(out, checkpointMagic...)
	out = append(out, sum[:]...)
	out = append(out, payload...)
	return out, nil
}

// Restore replaces the whole index with one exported earlier.
func (r *RevocationIndex) Restore(data []byte) error {
	prefixLen := len(checkpointMagic) + checkpointHashLen
	if len(data) < prefixLen || string(data[:len(checkpointMagic)]) != checkpointMagic {
		return ErrDamagedState
	}
	payload := data[prefixLen:]
	sum := sha256.Sum256(payload)
	if !bytes.Equal(data[len(checkpointMagic):prefixLen], sum[:]) {
		return ErrDamagedState
	}

	var cp checkpoint
	if err := json.Unmarshal(payload, &cp); err != nil {
		return ErrDamagedState
	}
	if cp.Version != checkpointVersion || !validIndexConfig(cp.Config) || cp.Generation == 0 {
		return ErrDamagedState
	}

	restored := &RevocationIndex{
		cfg:         cp.Config,
		generation:  cp.Generation,
		tokens:      make(map[string]tokenRecord, len(cp.Tokens)),
		revocations: make(map[string]revocationRecord, len(cp.Revocations)),
		epochs:      make(map[uint64]*epochBucket),
		issued:      make(map[string]struct{}, len(cp.Issued)+len(cp.Tokens)),
		lastPurge:   cp.LastPurge,
		stats:       cp.Stats,
	}
	for _, tokenID := range cp.Issued {
		if isBlank(tokenID) {
			return ErrDamagedState
		}
		restored.issued[tokenID] = struct{}{}
	}
	for _, item := range cp.Tokens {
		if isBlank(item.TokenID) {
			return ErrDamagedState
		}
		if _, duplicate := restored.tokens[item.TokenID]; duplicate {
			return ErrDamagedState
		}
		record := tokenRecord{
			generation: item.Generation,
			state:      item.State,
			revision:   item.Revision,
		}
		restored.tokens[item.TokenID] = record
		restored.issued[item.TokenID] = struct{}{}
		restored.addTokenToEpochLocked(item.TokenID, item.Generation)
	}
	for _, item := range cp.Revocations {
		if isBlank(item.TokenID) || isBlank(item.Reason) {
			return ErrDamagedState
		}
		if _, duplicate := restored.revocations[item.TokenID]; duplicate {
			return ErrDamagedState
		}
		record := revocationRecord{
			reason:     item.Reason,
			generation: item.Generation,
			revision:   item.Revision,
		}
		restored.revocations[item.TokenID] = record
		restored.addRevocationToEpochLocked(item.TokenID, item.Generation)
	}
	if err := restored.validateLocked(); err != nil {
		return ErrStateMismatch
	}
	restored.stats.Restores++

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = restored.cfg
	r.generation = restored.generation
	r.tokens = restored.tokens
	r.revocations = restored.revocations
	r.epochs = restored.epochs
	r.issued = restored.issued
	r.lastPurge = restored.lastPurge
	r.stats = restored.stats
	return nil
}

func validIndexConfig(cfg IndexConfig) bool {
	return cfg.MaxTokens > 0 && cfg.MaxScan > 0 && cfg.MaxGenerations > 0
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func tokenView(tokenID string, record tokenRecord) TokenView {
	return TokenView{
		TokenID:    tokenID,
		Generation: record.generation,
		State:      record.state,
		Revision:   record.revision,
	}
}

func revocationView(tokenID string, record revocationRecord) RevocationView {
	return RevocationView{
		TokenID:    tokenID,
		Reason:     record.reason,
		Generation: record.generation,
		Revision:   record.revision,
	}
}

func (r *RevocationIndex) addTokenToEpochLocked(tokenID string, generation uint64) {
	bucket := r.epochs[generation]
	if bucket == nil {
		bucket = &epochBucket{
			tokens:      make(map[string]struct{}),
			revocations: make(map[string]struct{}),
		}
		r.epochs[generation] = bucket
	}
	bucket.tokens[tokenID] = struct{}{}
}

func (r *RevocationIndex) addRevocationToEpochLocked(tokenID string, generation uint64) {
	bucket := r.epochs[generation]
	if bucket == nil {
		bucket = &epochBucket{
			tokens:      make(map[string]struct{}),
			revocations: make(map[string]struct{}),
		}
		r.epochs[generation] = bucket
	}
	bucket.revocations[tokenID] = struct{}{}
}

func (r *RevocationIndex) epochCountLocked(generation uint64) int {
	bucket := r.epochs[generation]
	if bucket == nil {
		return 0
	}
	return len(bucket.tokens)
}

func (r *RevocationIndex) generationCountLocked() int {
	count := 0
	for _, bucket := range r.epochs {
		if len(bucket.tokens) != 0 {
			count++
		}
	}
	return count
}

func (r *RevocationIndex) validateLocked() error {
	if !validIndexConfig(r.cfg) || r.generation == 0 {
		return ErrIndexConfig
	}
	if r.stats.Issued < 0 || r.stats.Redeemed < 0 || r.stats.Revoked < 0 ||
		r.stats.Rotated < 0 || r.stats.Purged < 0 || r.stats.Rejected < 0 ||
		r.stats.Restores < 0 || r.stats.Scanned < 0 {
		return ErrStateMismatch
	}
	if r.lastPurge.Before < 0 || r.lastPurge.After < 0 || r.lastPurge.Dropped < 0 ||
		r.lastPurge.RevocationsDropped < 0 || r.lastPurge.After > r.lastPurge.Before ||
		r.lastPurge.Dropped != r.lastPurge.Before-r.lastPurge.After ||
		r.lastPurge.Generation > r.generation {
		return ErrStateMismatch
	}
	for tokenID := range r.issued {
		if isBlank(tokenID) {
			return ErrStateMismatch
		}
	}
	for tokenID, record := range r.tokens {
		if isBlank(tokenID) || record.generation == 0 || record.generation > r.generation {
			return ErrStateMismatch
		}
		if _, ok := r.issued[tokenID]; !ok {
			return ErrStateMismatch
		}
		bucket := r.epochs[record.generation]
		if bucket == nil {
			return ErrStateMismatch
		}
		if _, ok := bucket.tokens[tokenID]; !ok {
			return ErrStateMismatch
		}
		switch record.state {
		case TokenActive:
			if record.revision != 1 {
				return ErrStateMismatch
			}
			if _, ok := r.revocations[tokenID]; ok {
				return ErrStateMismatch
			}
		case TokenRedeemed:
			if record.revision != 2 {
				return ErrStateMismatch
			}
			if _, ok := r.revocations[tokenID]; ok {
				return ErrStateMismatch
			}
		case TokenRevoked:
			revocation, ok := r.revocations[tokenID]
			if !ok || isBlank(revocation.reason) || revocation.generation != record.generation ||
				revocation.revision != record.revision || record.revision != 2 {
				return ErrStateMismatch
			}
		default:
			return ErrStateMismatch
		}
	}
	for tokenID, revocation := range r.revocations {
		if isBlank(tokenID) || isBlank(revocation.reason) || revocation.generation == 0 ||
			revocation.generation > r.generation || revocation.revision != 2 {
			return ErrStateMismatch
		}
		record, ok := r.tokens[tokenID]
		if !ok || record.state != TokenRevoked || record.generation != revocation.generation ||
			record.revision != revocation.revision {
			return ErrStateMismatch
		}
		bucket := r.epochs[revocation.generation]
		if bucket == nil {
			return ErrStateMismatch
		}
		if _, ok := bucket.revocations[tokenID]; !ok {
			return ErrStateMismatch
		}
	}
	for generation, bucket := range r.epochs {
		if generation == 0 || generation > r.generation || bucket == nil {
			return ErrStateMismatch
		}
		if len(bucket.tokens) == 0 && len(bucket.revocations) == 0 {
			return ErrStateMismatch
		}
		for tokenID := range bucket.tokens {
			record, ok := r.tokens[tokenID]
			if !ok || record.generation != generation {
				return ErrStateMismatch
			}
		}
		for tokenID := range bucket.revocations {
			revocation, ok := r.revocations[tokenID]
			if !ok || revocation.generation != generation {
				return ErrStateMismatch
			}
		}
	}
	return nil
}

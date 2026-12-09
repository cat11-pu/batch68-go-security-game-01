package task

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

const (
	thirdPartyPrefix = "thirdparty:"
	snapshotFormat   = "macaroon-caveat-attenuation/74373/v1"
	macDomain        = "mac74373"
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

// rootGeneration is one immutable root key generation. Rotation appends a new
// generation and retires the previous one; generations are never deleted or
// reordered, so root epochs are strictly monotonic.
type rootGeneration struct {
	key    RootKey
	secret string
}

// MacaroonCaveatAttenuation owns issuer roots, capability tokens and the
// revocation table.
type MacaroonCaveatAttenuation struct {
	cfg         MacaroonConfig
	mu          sync.Mutex
	roots       map[string][]*rootGeneration
	tokens      map[string]int64
	revocations map[string]int64
	stats       MacaroonStats
}

// NewMacaroonCaveatAttenuation builds an empty capability token service.
func NewMacaroonCaveatAttenuation(cfg MacaroonConfig) *MacaroonCaveatAttenuation {
	return &MacaroonCaveatAttenuation{
		cfg:         cfg,
		roots:       make(map[string][]*rootGeneration),
		tokens:      make(map[string]int64),
		revocations: make(map[string]int64),
	}
}

// Config returns the service configuration.
func (s *MacaroonCaveatAttenuation) Config() MacaroonConfig {
	return s.cfg
}

// encodeFramed renders fields as 4-byte big-endian length-prefixed strings so
// that separators or NUL bytes inside a field can never create ambiguous
// canonical messages (e.g. ("a", "b\x00alice") vs ("a\x00b", "alice")).
func encodeFramed(fields ...string) []byte {
	buf := make([]byte, 0, 64)
	var length [4]byte
	for _, field := range fields {
		binary.BigEndian.PutUint32(length[:], uint32(len(field)))
		buf = append(buf, length[:]...)
		buf = append(buf, field...)
	}
	return buf
}

// macDigest computes a domain-separated HMAC-SHA256 over length-framed fields.
// The key may be a root secret or the previous chained signature.
func macDigest(key, purpose string, fields ...string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(macDomain))
	mac.Write([]byte(purpose))
	mac.Write(encodeFramed(fields...))
	return hex.EncodeToString(mac.Sum(nil))
}

// tokenHeadMAC commits the token identity, issuer, epoch, subject and lifetime
// to the root generation secret.
func tokenHeadMAC(secret string, token CapabilityToken) string {
	return macDigest(secret, "token-head",
		token.ID,
		token.Issuer,
		token.Subject,
		strconv.Itoa(token.Epoch),
		strconv.FormatInt(token.IssuedAt, 10),
		strconv.FormatInt(token.ExpiresAt, 10),
	)
}

// chainSignature recomputes the full caveat chain: the head MAC over the bound
// fields followed by one chained MAC per caveat in order.
func chainSignature(secret string, token CapabilityToken) string {
	signature := tokenHeadMAC(secret, token)
	for _, caveat := range token.Caveats {
		signature = macDigest(signature, "caveat", caveat)
	}
	return signature
}

// appendCaveatSignature extends a verified chain with exactly one caveat.
func appendCaveatSignature(previousSignature, caveat string) string {
	return macDigest(previousSignature, "caveat", caveat)
}

// dischargeMAC binds a third-party discharge to the issuer, root epoch, exact
// caveat identifier and subject.
func dischargeMAC(secret, issuer, caveatID, subject string, epoch int) string {
	return macDigest(secret, "discharge",
		issuer,
		strconv.Itoa(epoch),
		caveatID,
		subject,
	)
}

func equalMAC(expected, actual string) bool {
	return subtle.ConstantTimeCompare([]byte(expected), []byte(actual)) == 1
}

func randomHex(byteCount int) string {
	buf := make([]byte, byteCount)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return hex.EncodeToString(buf)
}

func cloneCaveats(caveats []string) []string {
	out := make([]string, len(caveats))
	copy(out, caveats)
	return out
}

func cloneDischarges(discharges map[string]string) map[string]string {
	out := make(map[string]string, len(discharges))
	for key, value := range discharges {
		out[key] = value
	}
	return out
}

// activeGeneration returns the current (latest) root generation of an issuer.
// The caller must hold s.mu.
func (s *MacaroonCaveatAttenuation) activeGeneration(issuer string) (*rootGeneration, error) {
	generations, ok := s.roots[issuer]
	if !ok || len(generations) == 0 {
		return nil, ErrRootUnknown
	}
	return generations[len(generations)-1], nil
}

// generation returns the exact epoch generation carried by a token. A missing
// or retired generation is reported as ErrRootInactive so old epochs can never
// verify or be extended. The caller must hold s.mu.
func (s *MacaroonCaveatAttenuation) generation(issuer string, epoch int) (*rootGeneration, error) {
	generations, ok := s.roots[issuer]
	if !ok {
		return nil, ErrRootUnknown
	}
	for _, generation := range generations {
		if generation.key.Epoch == epoch {
			if !generation.key.Active {
				return nil, ErrRootInactive
			}
			return generation, nil
		}
	}
	return nil, ErrRootInactive
}

// RegisterRoot registers one issuer root at epoch one.
func (s *MacaroonCaveatAttenuation) RegisterRoot(issuer, secret string) (RootKey, error) {
	if issuer == "" || secret == "" {
		return RootKey{}, ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.roots[issuer]; exists {
		return RootKey{}, ErrRootExists
	}
	generation := &rootGeneration{
		key:    RootKey{Issuer: issuer, Epoch: 1, Active: true},
		secret: secret,
	}
	s.roots[issuer] = []*rootGeneration{generation}
	return generation.key, nil
}

// RotateRoot retires the current root epoch and starts the next one with a
// fresh independent key. Epoch numbers only increase and history is retained.
func (s *MacaroonCaveatAttenuation) RotateRoot(issuer string) (RootKey, error) {
	if issuer == "" {
		return RootKey{}, ErrRootUnknown
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	generations, ok := s.roots[issuer]
	if !ok || len(generations) == 0 {
		return RootKey{}, ErrRootUnknown
	}
	for _, generation := range generations {
		generation.key.Active = false
	}
	next := &rootGeneration{
		key: RootKey{
			Issuer: issuer,
			Epoch:  generations[len(generations)-1].key.Epoch + 1,
			Active: true,
		},
		secret: randomHex(32),
	}
	s.roots[issuer] = append(generations, next)
	return next.key, nil
}

// RootInfo returns the active root of one issuer.
func (s *MacaroonCaveatAttenuation) RootInfo(issuer string) (RootKey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	generation, err := s.activeGeneration(issuer)
	if err != nil {
		return RootKey{}, false
	}
	return generation.key, true
}

// Mint creates one capability token bound to an issuer, subject and caveat
// set. The token expires after the configured lifetime.
func (s *MacaroonCaveatAttenuation) Mint(issuer, subject string, caveats []string, now int64) (CapabilityToken, error) {
	if issuer == "" || subject == "" {
		return CapabilityToken{}, ErrInvalidRequest
	}
	for _, caveat := range caveats {
		if caveat == "" {
			return CapabilityToken{}, ErrInvalidRequest
		}
	}
	if s.cfg.MaxCaveats > 0 && len(caveats) > s.cfg.MaxCaveats {
		return CapabilityToken{}, ErrCaveatBudget
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	generation, err := s.activeGeneration(issuer)
	if err != nil {
		return CapabilityToken{}, err
	}

	token := CapabilityToken{
		ID:         randomHex(16),
		Issuer:     issuer,
		Epoch:      generation.key.Epoch,
		Subject:    subject,
		Caveats:    cloneCaveats(caveats),
		Discharges: make(map[string]string),
		IssuedAt:   now,
		ExpiresAt:  now + s.cfg.TokenTTLSec,
	}
	token.Signature = chainSignature(generation.secret, token)

	s.tokens[token.ID] = token.ExpiresAt
	s.stats.Minted++
	return token, nil
}

// Attenuate appends one caveat and recomputes the chained signature. The input
// token is never mutated; the returned token owns fresh caveat and discharge
// collections so concurrent branches from one base stay independent.
func (s *MacaroonCaveatAttenuation) Attenuate(token CapabilityToken, caveat string) (CapabilityToken, error) {
	if caveat == "" {
		return CapabilityToken{}, ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	generation, err := s.generation(token.Issuer, token.Epoch)
	if err != nil {
		return CapabilityToken{}, err
	}
	if !equalMAC(chainSignature(generation.secret, token), token.Signature) {
		return CapabilityToken{}, ErrSignatureMismatch
	}
	if s.cfg.MaxCaveats > 0 && len(token.Caveats) >= s.cfg.MaxCaveats {
		return CapabilityToken{}, ErrCaveatBudget
	}

	out := token
	out.Caveats = make([]string, 0, len(token.Caveats)+1)
	out.Caveats = append(out.Caveats, token.Caveats...)
	out.Caveats = append(out.Caveats, caveat)
	out.Discharges = cloneDischarges(token.Discharges)
	out.Signature = appendCaveatSignature(token.Signature, caveat)

	s.stats.Attenuated++
	return out, nil
}

// AttachDischarge binds a third-party discharge to an existing third-party
// caveat. The discharge MAC must match the exact caveat identifier, issuer,
// epoch and subject of the token.
func (s *MacaroonCaveatAttenuation) AttachDischarge(token CapabilityToken, caveatID, discharge string) (CapabilityToken, error) {
	if caveatID == "" || discharge == "" {
		return CapabilityToken{}, ErrInvalidRequest
	}
	targetCaveat := thirdPartyPrefix + caveatID
	knownCaveat := false
	for _, caveat := range token.Caveats {
		if caveat == targetCaveat {
			knownCaveat = true
			break
		}
	}
	if !knownCaveat {
		return CapabilityToken{}, ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	generation, err := s.generation(token.Issuer, token.Epoch)
	if err != nil {
		return CapabilityToken{}, err
	}
	if !equalMAC(chainSignature(generation.secret, token), token.Signature) {
		return CapabilityToken{}, ErrSignatureMismatch
	}
	if _, alreadyAttached := token.Discharges[caveatID]; !alreadyAttached &&
		s.cfg.MaxDischargeDepth > 0 && len(token.Discharges) >= s.cfg.MaxDischargeDepth {
		return CapabilityToken{}, ErrDischargeDepth
	}

	expected := dischargeMAC(generation.secret, token.Issuer, caveatID, token.Subject, token.Epoch)
	if !equalMAC(expected, discharge) {
		return CapabilityToken{}, ErrDischargeInvalid
	}

	out := token
	out.Caveats = cloneCaveats(token.Caveats)
	out.Discharges = cloneDischarges(token.Discharges)
	out.Discharges[caveatID] = discharge
	return out, nil
}

// IssueDischarge creates the discharge value a third party returns for one
// caveat identifier and subject, signed by the active root generation.
func (s *MacaroonCaveatAttenuation) IssueDischarge(issuer, caveatID, subject string) (string, error) {
	if issuer == "" || caveatID == "" || subject == "" {
		return "", ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	generation, err := s.activeGeneration(issuer)
	if err != nil {
		return "", err
	}
	return dischargeMAC(generation.secret, issuer, caveatID, subject, generation.key.Epoch), nil
}

// Verify checks signature, epoch, expiry, revocation, caveats and discharges
// against the supplied verification context. Every decision runs under the
// service lock, so Verify is linearizable with Revoke and root rotation.
func (s *MacaroonCaveatAttenuation) Verify(token CapabilityToken, context map[string]string, now int64) error {
	if token.ID == "" || token.Issuer == "" || token.Signature == "" {
		return ErrTokenFormat
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.verifyLocked(token, context, now); err != nil {
		s.stats.Rejected++
		return err
	}
	s.stats.Verified++
	return nil
}

// verifyLocked performs the full acceptance chain. The caller holds s.mu.
func (s *MacaroonCaveatAttenuation) verifyLocked(token CapabilityToken, context map[string]string, now int64) error {
	if _, revoked := s.revocations[token.ID]; revoked {
		return ErrTokenRevoked
	}
	if now > token.ExpiresAt {
		return ErrTokenExpired
	}
	generation, err := s.generation(token.Issuer, token.Epoch)
	if err != nil {
		return err
	}
	if !equalMAC(chainSignature(generation.secret, token), token.Signature) {
		return ErrSignatureMismatch
	}

	for _, caveat := range token.Caveats {
		if caveatID, isThirdParty := strings.CutPrefix(caveat, thirdPartyPrefix); isThirdParty {
			discharge, present := token.Discharges[caveatID]
			if !present || discharge == "" {
				return ErrDischargeMissing
			}
			expected := dischargeMAC(generation.secret, token.Issuer, caveatID, token.Subject, token.Epoch)
			if !equalMAC(expected, discharge) {
				return ErrDischargeInvalid
			}
			continue
		}

		key, required, hasEquals := strings.Cut(caveat, "=")
		contextValue, contextPresent := context[key]
		if !contextPresent {
			return ErrCaveatMismatch
		}
		if hasEquals && contextValue != required {
			return ErrCaveatMismatch
		}
	}
	return nil
}

// Revoke adds one token identifier to the revocation table. Revoking an
// already revoked identifier is idempotent and never consumes table capacity.
func (s *MacaroonCaveatAttenuation) Revoke(tokenID string) error {
	if tokenID == "" {
		return ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.revocations[tokenID]; exists {
		return nil
	}
	if s.cfg.RevocationLimit > 0 && len(s.revocations) >= s.cfg.RevocationLimit {
		return ErrRevocationFull
	}
	s.revocations[tokenID] = s.tokens[tokenID]
	s.stats.Revoked++
	return nil
}

// IsRevoked reports whether one token identifier is revoked.
func (s *MacaroonCaveatAttenuation) IsRevoked(tokenID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, revoked := s.revocations[tokenID]
	return revoked
}

// PurgeExpired removes expired token records and expired revocations and
// reports how many entries were removed. Revocations for identifiers without a
// known token lifetime are retained.
func (s *MacaroonCaveatAttenuation) PurgeExpired(now int64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	for tokenID, expiresAt := range s.tokens {
		if expiresAt < now {
			delete(s.tokens, tokenID)
			removed++
		}
	}
	for tokenID, expiresAt := range s.revocations {
		if expiresAt > 0 && expiresAt < now {
			delete(s.revocations, tokenID)
			removed++
		}
	}
	s.stats.Purged += removed
	return removed
}

// Stats reports root, token and revocation counters.
func (s *MacaroonCaveatAttenuation) Stats() MacaroonStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := s.stats
	stats.Roots = len(s.roots)
	return stats
}

type snapshotRoot struct {
	Issuer string `json:"issuer"`
	Epoch  int    `json:"epoch"`
	Active bool   `json:"active"`
	Secret string `json:"secret"`
}

type snapshotState struct {
	Format      string           `json:"format"`
	Roots       []snapshotRoot   `json:"roots"`
	Tokens      map[string]int64 `json:"tokens"`
	Revocations map[string]int64 `json:"revocations"`
	Stats       MacaroonStats    `json:"stats"`
}

// Snapshot exports roots (all generations), tokens, revocations and counters.
func (s *MacaroonCaveatAttenuation) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := snapshotState{
		Format:      snapshotFormat,
		Roots:       make([]snapshotRoot, 0, 1),
		Tokens:      make(map[string]int64, len(s.tokens)),
		Revocations: make(map[string]int64, len(s.revocations)),
		Stats:       s.stats,
	}
	for _, generations := range s.roots {
		for _, generation := range generations {
			state.Roots = append(state.Roots, snapshotRoot{
				Issuer: generation.key.Issuer,
				Epoch:  generation.key.Epoch,
				Active: generation.key.Active,
				Secret: generation.secret,
			})
		}
	}
	sort.Slice(state.Roots, func(i, j int) bool {
		if state.Roots[i].Issuer != state.Roots[j].Issuer {
			return state.Roots[i].Issuer < state.Roots[j].Issuer
		}
		return state.Roots[i].Epoch < state.Roots[j].Epoch
	})
	for tokenID, expiresAt := range s.tokens {
		state.Tokens[tokenID] = expiresAt
	}
	for tokenID, expiresAt := range s.revocations {
		state.Revocations[tokenID] = expiresAt
	}

	data, err := json.Marshal(state)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the service state from a snapshot. All validation happens
// before the live state is touched, so a malformed snapshot leaves the running
// service unchanged. The configured limits are retained.
func (s *MacaroonCaveatAttenuation) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Format != snapshotFormat {
		return ErrBadSnapshot
	}

	roots := make(map[string][]*rootGeneration)
	seenEpochs := make(map[string]map[int]bool)
	for _, root := range state.Roots {
		if root.Issuer == "" || root.Epoch < 1 || root.Secret == "" {
			return ErrBadSnapshot
		}
		if seenEpochs[root.Issuer] == nil {
			seenEpochs[root.Issuer] = make(map[int]bool)
		}
		if seenEpochs[root.Issuer][root.Epoch] {
			return ErrBadSnapshot
		}
		seenEpochs[root.Issuer][root.Epoch] = true
		roots[root.Issuer] = append(roots[root.Issuer], &rootGeneration{
			key:    RootKey{Issuer: root.Issuer, Epoch: root.Epoch, Active: root.Active},
			secret: root.Secret,
		})
	}
	for issuer, generations := range roots {
		sort.Slice(generations, func(i, j int) bool {
			return generations[i].key.Epoch < generations[j].key.Epoch
		})
		for index, generation := range generations {
			if generation.key.Epoch != index+1 {
				return ErrBadSnapshot
			}
		}
		_ = issuer
	}

	tokens := make(map[string]int64, len(state.Tokens))
	for tokenID, expiresAt := range state.Tokens {
		if tokenID == "" {
			return ErrBadSnapshot
		}
		tokens[tokenID] = expiresAt
	}
	revocations := make(map[string]int64, len(state.Revocations))
	for tokenID, expiresAt := range state.Revocations {
		if tokenID == "" {
			return ErrBadSnapshot
		}
		revocations[tokenID] = expiresAt
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.roots = roots
	s.tokens = tokens
	s.revocations = revocations
	s.stats = state.Stats
	return nil
}

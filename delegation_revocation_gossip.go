// Package task provides delegated authorization chains whose revocation
// tombstones propagate between nodes and whose reads fail closed on stale
// revocation views.
package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sentinel errors returned by the delegation chain and revocation gossip
// module.
var (
	ErrInvalidConfig         = errorsNew("invalid configuration")
	ErrInvalidNodeID         = errorsNew("invalid node identifier")
	ErrInvalidRoot           = errorsNew("invalid root grant request")
	ErrInvalidDelegation     = errorsNew("invalid delegation request")
	ErrInvalidRead           = errorsNew("invalid read request")
	ErrInvalidRevocation     = errorsNew("invalid revocation request")
	ErrUnknownToken          = errorsNew("unknown token")
	ErrDelegationExpired     = errorsNew("delegation expired")
	ErrDelegationTTL         = errorsNew("delegation lifetime exceeds parent")
	ErrChainDepthExceeded    = errorsNew("delegation chain depth exceeded")
	ErrScopeEscalation       = errorsNew("delegated scopes escalate parent authority")
	ErrRevoked               = errorsNew("token revoked")
	ErrTombstoneLimit        = errorsNew("revocation tombstone limit reached")
	ErrStaleRevocation       = errorsNew("stale revocation view")
	ErrGossipBudgetExhausted = errorsNew("revocation propagation budget exhausted")
	ErrMalformedGossip       = errorsNew("malformed revocation gossip")
	ErrBadSnapshot           = errorsNew("malformed gossip snapshot")
	ErrSnapshotMismatch      = errorsNew("snapshot node or limits mismatch")
)

func errorsNew(message string) error { return &simpleError{message: message} }

type simpleError struct{ message string }

func (e *simpleError) Error() string { return e.message }

// Chain states reported by DelegationGrant.State.
const (
	ChainStateActive  = "active"
	ChainStateRevoked = "revoked"
	ChainStateExpired = "expired"
)

// Reasons reported by ReadDecision.Reason.
const (
	ReadReasonAllowed = "allowed"
	ReadReasonRevoked = "revoked"
	ReadReasonExpired = "expired"
	ReadReasonStale   = "stale-revocation-view"
	ReadReasonUnknown = "unknown-token"
)

// RevocationGossipConfig carries the strict limits used by one node.
type RevocationGossipConfig struct {
	MaxChainDepth       int
	MaxScopesPerLink    int
	MaxTombstones       int
	MaxGossipHops       int
	MaxGossipTombstones int
	StaleAfter          time.Duration
}

// RootRequest asks the local node to mint a root token.
type RootRequest struct {
	Subject string
	Scopes  []string
	TTL     time.Duration
}

// DelegationRequest asks to extend one active token by one attenuated hop.
type DelegationRequest struct {
	ParentToken string
	Subject     string
	Scopes      []string
	TTL         time.Duration
}

// DelegationGrant is one node of a delegation chain.
type DelegationGrant struct {
	Token           string
	ParentToken     string
	Subject         string
	Scopes          []string
	Depth           int
	IssuedAt        time.Time
	ExpiresAt       time.Time
	RevocationFloor VersionVector
	State           string
}

// DelegationLink is the immutable view of one chain node used by ChainOf and
// by snapshots.
type DelegationLink struct {
	Token       string
	ParentToken string
	Subject     string
	Scopes      []string
	Depth       int
	IssuedAt    time.Time
	ExpiresAt   time.Time
}

// ReadRequest asks to authorize one token. MinVersion is the revocation view
// the caller requires the node to have observed; a nil or empty vector means
// the caller makes no additional freshness demand.
type ReadRequest struct {
	Token      string
	MinVersion VersionVector
}

// ReadDecision is the outcome of Authorize. A policy denial is reported both
// as Allowed false with a Reason and as one sentinel error.
type ReadDecision struct {
	Allowed           bool
	Reason            string
	Token             string
	Subject           string
	Scopes            []string
	Depth             int
	RevocationVersion VersionVector
	Stale             bool
	DecidedAt         time.Time
}

// RevocationRequest asks to revoke one token and, transitively, its
// descendants.
type RevocationRequest struct {
	Token  string
	Reason string
}

// RevocationReceipt is the result of a revocation attempt. Duplicate is true
// when the token or one of its ancestors was already revoked; in that case no
// new tombstone is recorded and Version is the version of the covering
// tombstone.
type RevocationReceipt struct {
	Token          string
	Origin         string
	Version        uint64
	Tombstone      Tombstone
	AffectedTokens []string
	Duplicate      bool
	RevokedAt      time.Time
}

// Tombstone records one revocation for gossip. Version is monotonic within its
// Origin, and Hops counts how many gossip hops the record has travelled.
type Tombstone struct {
	Token     string
	Origin    string
	Version   uint64
	Hops      int
	Reason    string
	RevokedAt time.Time
}

// VersionVector maps an origin node identifier to the highest revocation
// version of that origin the holder has observed. Merging is component-wise
// maximum and a node never lowers its own component.
type VersionVector map[string]uint64

// GossipEnvelope is one bounded synchronization message.
//
// Vector advertises the sender's complete view. When More is true the envelope
// was truncated by the entry budget: the receiver may only advance each origin
// up to the highest tombstones actually included for that origin. A complete
// envelope (More false) may advance the whole vector.
//
// Links and Floors are the additive chain catalog that lets a peer evaluate
// foreign tokens and their ancestor chains; they are metadata and do not count
// against the tombstone entry budget.
type GossipEnvelope struct {
	Sender     string
	Vector     VersionVector
	Tombstones []Tombstone
	Hops       int
	More       bool
	Links      []DelegationLink
	Floors     map[string]VersionVector
}

// GossipResult reports how one envelope was merged. Merged counts newly
// recorded tombstones, Duplicates counts tombstones already known at the same
// version, and Ignored counts lower-version tombstone records.
type GossipResult struct {
	Sender     string
	Merged     int
	Duplicates int
	Ignored    int
	Vector     VersionVector
	More       bool
}

// GossipSnapshot is the digest-protected state of one node.
type GossipSnapshot struct {
	NodeID        string
	Limits        RevocationGossipConfig
	Vector        VersionVector
	Chains        []DelegationLink
	Tombstones    []Tombstone
	RevokedTokens []string
	LastMergeAt   time.Time
	SavedAt       time.Time
	Digest        string
	Floors        map[string]VersionVector
	Covering      map[string]Tombstone
}

// GossipStats reports counters kept by the module.
type GossipStats struct {
	Roots                int
	Links                int
	RevokedTokens        int
	Tombstones           int
	Revocations          int
	DuplicateRevocations int
	StaleRejects         int
	GossipMerged         int
	GossipDuplicates     int
	GossipRejected       int
}

// chainRecord is the local mutable view of one minted or replicated token.
type chainRecord struct {
	link  DelegationLink
	floor VersionVector
}

// coverRef points at the tombstone that covers a token (the token itself or
// one of its ancestors).
type coverRef struct {
	key     string
	origin  string
	version uint64
	rootTok string
}

// DelegationRevocationGossip verifies delegated tokens, records revocation
// tombstones, merges gossip from peers and rejects reads made against a stale
// revocation view.
type DelegationRevocationGossip struct {
	cfg RevocationGossipConfig
	mu  sync.Mutex

	id        string
	now       time.Time
	lastFresh time.Time

	tokenSeq int

	chains   map[string]*chainRecord
	children map[string][]string

	tombstones map[string]Tombstone
	tombByTok  map[string]string
	cover      map[string]coverRef

	vector VersionVector

	// peerAck records the highest per-origin version already handed to a peer
	// by ExportGossip or learned from a peer's advertised vector.
	peerAck map[string]VersionVector

	stats GossipStats
}

// NewDelegationRevocationGossip builds an empty node. The node starts its own
// revocation component at version 1 and records the construction time as its
// last fresh observation.
func NewDelegationRevocationGossip(nodeID string, cfg RevocationGossipConfig) (*DelegationRevocationGossip, error) {
	if nodeID == "" {
		return nil, ErrInvalidNodeID
	}
	if cfg.MaxChainDepth <= 0 || cfg.MaxScopesPerLink <= 0 || cfg.MaxTombstones <= 0 ||
		cfg.MaxGossipHops <= 0 || cfg.MaxGossipTombstones <= 0 || cfg.StaleAfter <= 0 {
		return nil, ErrInvalidConfig
	}
	now := time.Now()
	return &DelegationRevocationGossip{
		cfg:        cfg,
		id:         nodeID,
		now:        now,
		lastFresh:  now,
		chains:     make(map[string]*chainRecord),
		children:   make(map[string][]string),
		tombstones: make(map[string]Tombstone),
		tombByTok:  make(map[string]string),
		cover:      make(map[string]coverRef),
		vector:     VersionVector{nodeID: 1},
		peerAck:    make(map[string]VersionVector),
	}, nil
}

// NodeID returns the identifier this node signs into gossip and tombstones.
func (g *DelegationRevocationGossip) NodeID() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.id, nil
}

// Config returns the limits the node was built with.
func (g *DelegationRevocationGossip) Config() (RevocationGossipConfig, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg, nil
}

// SetNow moves the clock used for expiry and staleness decisions.
func (g *DelegationRevocationGossip) SetNow(now time.Time) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
	return nil
}

func tombKey(origin string, version uint64) string {
	return origin + "\x00" + strconv.FormatUint(version, 10)
}

func cloneVector(in VersionVector) VersionVector {
	out := make(VersionVector, len(in))
	for origin, version := range in {
		out[origin] = version
	}
	return out
}

func cloneScopes(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneFloors(in map[string]VersionVector) map[string]VersionVector {
	if in == nil {
		return nil
	}
	out := make(map[string]VersionVector, len(in))
	for token, vec := range in {
		out[token] = cloneVector(vec)
	}
	return out
}

// tokenOrigin extracts the signing node prefix of a "<nodeID>:<seq>" token.
func tokenOrigin(token string) string {
	if index := strings.IndexByte(token, ':'); index > 0 {
		return token[:index]
	}
	return ""
}

func validateScopeShape(scopes []string, maxPerLink int) error {
	if len(scopes) == 0 {
		return ErrInvalidDelegation
	}
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		if scope == "" {
			return ErrInvalidDelegation
		}
		if _, duplicate := seen[scope]; duplicate {
			return ErrInvalidDelegation
		}
		seen[scope] = struct{}{}
	}
	if len(scopes) > maxPerLink {
		return ErrInvalidDelegation
	}
	return nil
}

func scopesAreSubset(child, parent []string) bool {
	allowed := make(map[string]struct{}, len(parent))
	for _, scope := range parent {
		allowed[scope] = struct{}{}
	}
	for _, scope := range child {
		if _, ok := allowed[scope]; !ok {
			return false
		}
	}
	return true
}

// touchFreshLocked records a fresh observation in the injected clock frame.
// Local issuance/revocation and successful imports all count as local
// knowledge that keeps the revocation view fresh.
func (g *DelegationRevocationGossip) touchFreshLocked() {
	g.lastFresh = g.now
}

func (g *DelegationRevocationGossip) mintTokenLocked() string {
	g.tokenSeq++
	return fmt.Sprintf("%s:%d", g.id, g.tokenSeq)
}

func linkFromGrant(grant DelegationGrant) DelegationLink {
	return DelegationLink{
		Token:       grant.Token,
		ParentToken: grant.ParentToken,
		Subject:     grant.Subject,
		Scopes:      cloneScopes(grant.Scopes),
		Depth:       grant.Depth,
		IssuedAt:    grant.IssuedAt,
		ExpiresAt:   grant.ExpiresAt,
	}
}

// subtreeTokensLocked returns the target token followed by every transitive
// descendant, in deterministic parent-before-child order.
func (g *DelegationRevocationGossip) subtreeTokensLocked(root string) []string {
	affected := []string{root}
	queue := append([]string{}, g.children[root]...)
	for len(queue) > 0 {
		token := queue[0]
		queue = queue[1:]
		affected = append(affected, token)
		queue = append(queue, g.children[token]...)
	}
	return affected
}

// chainCoveredLocked reports whether token or any ancestor on its parent chain
// has a covering tombstone.
func (g *DelegationRevocationGossip) chainCoveredLocked(token string) bool {
	current := token
	for current != "" {
		if _, covered := g.cover[current]; covered {
			return true
		}
		record, ok := g.chains[current]
		if !ok {
			return false
		}
		current = record.link.ParentToken
	}
	return false
}

// applyTombstoneLocked records the covering relationship for the revoked
// token and its whole descendant subtree. Already covered tokens keep their
// earlier covering reference so duplicate receipts stay stable.
func (g *DelegationRevocationGossip) applyTombstoneLocked(tomb Tombstone) coverRef {
	ref := coverRef{
		key:     tombKey(tomb.Origin, tomb.Version),
		origin:  tomb.Origin,
		version: tomb.Version,
		rootTok: tomb.Token,
	}
	if _, exists := g.cover[tomb.Token]; !exists {
		g.cover[tomb.Token] = ref
	}
	queue := append([]string{}, g.children[tomb.Token]...)
	for len(queue) > 0 {
		token := queue[0]
		queue = queue[1:]
		if _, exists := g.cover[token]; !exists {
			g.cover[token] = ref
		}
		queue = append(queue, g.children[token]...)
	}
	return ref
}

func (g *DelegationRevocationGossip) allLinksLocked() []DelegationLink {
	links := make([]DelegationLink, 0, len(g.chains))
	for _, record := range g.chains {
		link := record.link
		link.Scopes = cloneScopes(record.link.Scopes)
		links = append(links, link)
	}
	sort.Slice(links, func(i, j int) bool { return links[i].Token < links[j].Token })
	return links
}

func (g *DelegationRevocationGossip) mergeLinkLocked(link DelegationLink, floor VersionVector) {
	if _, exists := g.chains[link.Token]; exists {
		return
	}
	stored := link
	stored.Scopes = cloneScopes(link.Scopes)
	g.chains[link.Token] = &chainRecord{link: stored, floor: cloneVector(floor)}
	if link.ParentToken != "" {
		g.children[link.ParentToken] = append(g.children[link.ParentToken], link.Token)
	}
}

// GrantRoot mints a depth-zero token and records the current revocation view
// as its RevocationFloor.
func (g *DelegationRevocationGossip) GrantRoot(req RootRequest) (DelegationGrant, error) {
	if req.Subject == "" || req.TTL <= 0 {
		return DelegationGrant{}, ErrInvalidRoot
	}
	if err := validateScopeShapeRoot(req.Scopes, g.cfg.MaxScopesPerLink); err != nil {
		return DelegationGrant{}, ErrInvalidRoot
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now
	token := g.mintTokenLocked()
	floor := cloneVector(g.vector)
	grant := DelegationGrant{
		Token:           token,
		ParentToken:     "",
		Subject:         req.Subject,
		Scopes:          cloneScopes(req.Scopes),
		Depth:           0,
		IssuedAt:        now,
		ExpiresAt:       now.Add(req.TTL),
		RevocationFloor: floor,
		State:           ChainStateActive,
	}
	g.chains[token] = &chainRecord{link: linkFromGrant(grant), floor: cloneVector(floor)}
	g.stats.Roots++
	g.stats.Links++
	g.touchFreshLocked()
	return grant, nil
}

func validateScopeShapeRoot(scopes []string, maxPerLink int) error {
	if len(scopes) == 0 {
		return ErrInvalidRoot
	}
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		if scope == "" {
			return ErrInvalidRoot
		}
		if _, duplicate := seen[scope]; duplicate {
			return ErrInvalidRoot
		}
		seen[scope] = struct{}{}
	}
	if len(scopes) > maxPerLink {
		return ErrInvalidRoot
	}
	return nil
}

// Delegate extends one active parent token. The child scopes must be a
// non-empty subset of the parent scopes, the depth grows by one, and the child
// expiry must not exceed the parent expiry.
func (g *DelegationRevocationGossip) Delegate(req DelegationRequest) (DelegationGrant, error) {
	if req.ParentToken == "" || req.TTL <= 0 {
		return DelegationGrant{}, ErrInvalidDelegation
	}
	if validateScopeShape(req.Scopes, g.cfg.MaxScopesPerLink) != nil {
		return DelegationGrant{}, ErrInvalidDelegation
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	parent, ok := g.chains[req.ParentToken]
	if !ok {
		return DelegationGrant{}, ErrUnknownToken
	}
	if !scopesAreSubset(req.Scopes, parent.link.Scopes) {
		return DelegationGrant{}, ErrScopeEscalation
	}
	depth := parent.link.Depth + 1
	if depth > g.cfg.MaxChainDepth {
		return DelegationGrant{}, ErrChainDepthExceeded
	}
	now := g.now
	if !now.Before(parent.link.ExpiresAt) {
		return DelegationGrant{}, ErrDelegationExpired
	}
	expiresAt := now.Add(req.TTL)
	if expiresAt.After(parent.link.ExpiresAt) {
		return DelegationGrant{}, ErrDelegationTTL
	}
	if g.chainCoveredLocked(req.ParentToken) {
		return DelegationGrant{}, ErrRevoked
	}

	token := g.mintTokenLocked()
	floor := cloneVector(g.vector)
	grant := DelegationGrant{
		Token:           token,
		ParentToken:     req.ParentToken,
		Subject:         req.Subject,
		Scopes:          cloneScopes(req.Scopes),
		Depth:           depth,
		IssuedAt:        now,
		ExpiresAt:       expiresAt,
		RevocationFloor: floor,
		State:           ChainStateActive,
	}
	g.chains[token] = &chainRecord{link: linkFromGrant(grant), floor: cloneVector(floor)}
	g.children[req.ParentToken] = append(g.children[req.ParentToken], token)
	g.stats.Links++
	g.touchFreshLocked()
	return grant, nil
}

// Authorize checks the token and its whole ancestor chain against expiry,
// revocation tombstones, the token's RevocationFloor, the caller's MinVersion
// and the node's staleness window.
func (g *DelegationRevocationGossip) Authorize(req ReadRequest) (ReadDecision, error) {
	if req.Token == "" {
		return ReadDecision{}, ErrInvalidRead
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now
	decision := ReadDecision{
		Token:             req.Token,
		RevocationVersion: cloneVector(g.vector),
		DecidedAt:         now,
	}

	record, known := g.chains[req.Token]
	if !known {
		if ref, covered := g.cover[req.Token]; covered {
			decision.Allowed = false
			decision.Reason = ReadReasonRevoked
			decision.Stale = false
			_ = ref
			return decision, ErrRevoked
		}
		if origin := tokenOrigin(req.Token); origin != "" && origin != g.id {
			// A foreign token without a replicated chain cannot be evaluated
			// against authoritative state: fail closed as a stale view.
			decision.Allowed = false
			decision.Reason = ReadReasonStale
			decision.Stale = true
			g.stats.StaleRejects++
			return decision, ErrStaleRevocation
		}
		decision.Allowed = false
		decision.Reason = ReadReasonUnknown
		return decision, ErrUnknownToken
	}

	decision.Subject = record.link.Subject
	decision.Scopes = cloneScopes(record.link.Scopes)
	decision.Depth = record.link.Depth

	if !now.Before(record.link.ExpiresAt) {
		decision.Allowed = false
		decision.Reason = ReadReasonExpired
		return decision, ErrDelegationExpired
	}

	if g.chainCoveredLocked(req.Token) {
		decision.Allowed = false
		decision.Reason = ReadReasonRevoked
		return decision, ErrRevoked
	}

	if now.Sub(g.lastFresh) > g.cfg.StaleAfter {
		decision.Allowed = false
		decision.Reason = ReadReasonStale
		decision.Stale = true
		g.stats.StaleRejects++
		return decision, ErrStaleRevocation
	}

	for origin, required := range record.floor {
		if g.vector[origin] < required {
			decision.Allowed = false
			decision.Reason = ReadReasonStale
			decision.Stale = true
			g.stats.StaleRejects++
			return decision, ErrStaleRevocation
		}
	}
	for origin, required := range req.MinVersion {
		if g.vector[origin] < required {
			decision.Allowed = false
			decision.Reason = ReadReasonStale
			decision.Stale = true
			g.stats.StaleRejects++
			return decision, ErrStaleRevocation
		}
	}

	decision.Allowed = true
	decision.Reason = ReadReasonAllowed
	decision.Stale = false
	return decision, nil
}

// Revoke records one tombstone for the token, marks the token and all local
// descendants revoked, and advances this node's version component. Revoking an
// already covered token is idempotent.
func (g *DelegationRevocationGossip) Revoke(req RevocationRequest) (RevocationReceipt, error) {
	if req.Token == "" {
		return RevocationReceipt{}, ErrInvalidRevocation
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now
	if _, known := g.chains[req.Token]; !known {
		if _, covered := g.cover[req.Token]; !covered {
			return RevocationReceipt{}, ErrUnknownToken
		}
	}

	if ref, covered := g.cover[req.Token]; covered {
		g.stats.Revocations++
		g.stats.DuplicateRevocations++
		tombstone := g.tombstones[ref.key]
		if tombstone.Token == "" {
			tombstone = Tombstone{
				Token:     ref.rootTok,
				Origin:    ref.origin,
				Version:   ref.version,
				RevokedAt: now,
			}
		}
		return RevocationReceipt{
			Token:          req.Token,
			Origin:         ref.origin,
			Version:        ref.version,
			Tombstone:      tombstone,
			AffectedTokens: g.subtreeTokensLocked(ref.rootTok),
			Duplicate:      true,
			RevokedAt:      now,
		}, nil
	}

	if len(g.tombstones) >= g.cfg.MaxTombstones {
		return RevocationReceipt{}, ErrTombstoneLimit
	}

	g.vector[g.id]++
	version := g.vector[g.id]
	tombstone := Tombstone{
		Token:     req.Token,
		Origin:    g.id,
		Version:   version,
		Hops:      0,
		Reason:    req.Reason,
		RevokedAt: now,
	}
	key := tombKey(g.id, version)
	g.tombstones[key] = tombstone
	g.tombByTok[req.Token] = key
	g.applyTombstoneLocked(tombstone)

	g.stats.Revocations++
	g.touchFreshLocked()

	return RevocationReceipt{
		Token:          req.Token,
		Origin:         g.id,
		Version:        version,
		Tombstone:      tombstone,
		AffectedTokens: g.subtreeTokensLocked(req.Token),
		Duplicate:      false,
		RevokedAt:      now,
	}, nil
}

// IsRevoked reports whether the token or any ancestor has a tombstone. Tokens
// that are neither known nor tombstoned yield ErrUnknownToken.
func (g *DelegationRevocationGossip) IsRevoked(token string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, covered := g.cover[token]; covered {
		return true, nil
	}
	if _, known := g.chains[token]; known {
		return g.chainCoveredLocked(token), nil
	}
	return false, ErrUnknownToken
}

// ChainOf returns the lineage from the root to the token, ordered by depth.
func (g *DelegationRevocationGossip) ChainOf(token string) ([]DelegationLink, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.chains[token]
	if !ok {
		return nil, ErrUnknownToken
	}
	var reversed []DelegationLink
	current := token
	for current != "" {
		linkRecord, exists := g.chains[current]
		if !exists {
			return nil, ErrUnknownToken
		}
		link := linkRecord.link
		link.Scopes = cloneScopes(linkRecord.link.Scopes)
		reversed = append(reversed, link)
		if link.ParentToken == "" {
			break
		}
		current = link.ParentToken
	}
	links := make([]DelegationLink, 0, len(reversed))
	for index := len(reversed) - 1; index >= 0; index-- {
		links = append(links, reversed[index])
	}
	_ = record
	return links, nil
}

type exportCandidate struct {
	tombstone Tombstone
	key       string
}

// ExportGossip builds one bounded envelope for a peer, selecting tombstones
// the peer is not known to have covered yet. Truncation sets More and advances
// the peer's acknowledged view only as far as the included records.
func (g *DelegationRevocationGossip) ExportGossip(peer string, maxItems int) (GossipEnvelope, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	limit := g.cfg.MaxGossipTombstones
	if maxItems > 0 {
		if maxItems < limit {
			limit = maxItems
		}
	}

	ack := g.peerAck[peer]
	candidates := make([]exportCandidate, 0, len(g.tombstones))
	for key, tombstone := range g.tombstones {
		if tombstone.Version > ack[tombstone.Origin] {
			candidates = append(candidates, exportCandidate{tombstone: tombstone, key: key})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].tombstone.Origin != candidates[j].tombstone.Origin {
			return candidates[i].tombstone.Origin < candidates[j].tombstone.Origin
		}
		return candidates[i].tombstone.Version < candidates[j].tombstone.Version
	})

	selected := candidates
	more := false
	if len(candidates) > limit {
		selected = candidates[:limit]
		more = true
	}

	outTombstones := make([]Tombstone, 0, len(selected))
	envelopeHops := 0
	for _, candidate := range selected {
		out := candidate.tombstone
		out.Hops = candidate.tombstone.Hops + 1
		if out.Hops > envelopeHops {
			envelopeHops = out.Hops
		}
		outTombstones = append(outTombstones, out)
	}
	if envelopeHops > g.cfg.MaxGossipHops {
		return GossipEnvelope{}, ErrGossipBudgetExhausted
	}

	if g.peerAck[peer] == nil {
		g.peerAck[peer] = make(VersionVector)
	}
	for _, candidate := range selected {
		if candidate.tombstone.Version > g.peerAck[peer][candidate.tombstone.Origin] {
			g.peerAck[peer][candidate.tombstone.Origin] = candidate.tombstone.Version
		}
	}

	floors := make(map[string]VersionVector, len(g.chains))
	for token, record := range g.chains {
		floors[token] = cloneVector(record.floor)
	}

	return GossipEnvelope{
		Sender:     g.id,
		Vector:     cloneVector(g.vector),
		Tombstones: outTombstones,
		Hops:       envelopeHops,
		More:       more,
		Links:      g.allLinksLocked(),
		Floors:     floors,
	}, nil
}

type importPlan struct {
	merges     []Tombstone
	duplicates int
	ignored    int
}

// ImportGossip merges one envelope atomically. Malformed envelopes, vectors
// that would lower the local own component, tombstones above the advertised
// vector and envelopes that would overflow MaxTombstones are rejected without
// changing any state.
func (g *DelegationRevocationGossip) ImportGossip(env GossipEnvelope) (GossipResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	result := GossipResult{Sender: env.Sender, More: env.More, Vector: cloneVector(g.vector)}

	if env.Sender == "" {
		return result, ErrMalformedGossip
	}
	if env.Vector == nil {
		return result, ErrMalformedGossip
	}
	if env.Hops < 0 {
		return result, ErrMalformedGossip
	}
	if env.Hops > g.cfg.MaxGossipHops {
		g.stats.GossipRejected++
		return result, ErrGossipBudgetExhausted
	}
	for origin, version := range env.Vector {
		if origin == "" || version == 0 {
			return result, ErrMalformedGossip
		}
	}
	// A well-formed vector clock always advertises the sender's own positive
	// component. The crafted regression envelope {"B":0} from sender A lacks
	// A's component and carries a zero component, so it is rejected before any
	// merge can touch the local vector.
	if env.Vector[env.Sender] == 0 {
		return result, ErrMalformedGossip
	}

	plan := importPlan{}
	batchKeys := make(map[string]struct{})
	batchTokenVersion := make(map[string]uint64)
	for _, tombstone := range env.Tombstones {
		if tombstone.Token == "" || tombstone.Origin == "" || tombstone.Version == 0 {
			return result, ErrMalformedGossip
		}
		if tombstone.Hops < 0 {
			return result, ErrMalformedGossip
		}
		if env.Vector[tombstone.Origin] < tombstone.Version {
			return result, ErrMalformedGossip
		}

		key := tombKey(tombstone.Origin, tombstone.Version)
		if _, known := g.tombstones[key]; known {
			plan.duplicates++
			continue
		}
		if _, inBatch := batchKeys[key]; inBatch {
			plan.duplicates++
			continue
		}

		// A record for a token already covered by an equal-or-newer record (in
		// the store or earlier in this batch) is a stale low-version replay.
		if existingKey := g.tombByTok[tombstone.Token]; existingKey != "" {
			existing := g.tombstones[existingKey]
			if existing.Origin == tombstone.Origin && existing.Version >= tombstone.Version {
				plan.ignored++
				continue
			}
		}
		if batchVersion, seen := batchTokenVersion[tombstone.Token]; seen && batchVersion >= tombstone.Version {
			plan.ignored++
			continue
		}

		batchKeys[key] = struct{}{}
		if tombstone.Version > batchTokenVersion[tombstone.Token] {
			batchTokenVersion[tombstone.Token] = tombstone.Version
		}
		plan.merges = append(plan.merges, tombstone)
	}

	// Validate the chain catalog before any mutation so an envelope carrying
	// an empty link token is rejected atomically with no partial merge.
	for _, link := range env.Links {
		if link.Token == "" {
			g.stats.GossipRejected++
			return result, ErrMalformedGossip
		}
	}

	if len(g.tombstones)+len(plan.merges) > g.cfg.MaxTombstones {
		g.stats.GossipRejected++
		return result, ErrTombstoneLimit
	}

	// Commit chain catalog metadata first so descendant walks resolve.
	for index := range env.Links {
		link := env.Links[index]
		if link.Token == "" {
			g.stats.GossipRejected++
			return GossipResult{Sender: env.Sender, More: env.More}, ErrMalformedGossip
		}
		g.mergeLinkLocked(link, env.Floors[link.Token])
	}

	for _, tombstone := range plan.merges {
		key := tombKey(tombstone.Origin, tombstone.Version)
		g.tombstones[key] = tombstone
		g.tombByTok[tombstone.Token] = key
		g.applyTombstoneLocked(tombstone)
		if tombstone.Version > g.vector[tombstone.Origin] {
			g.vector[tombstone.Origin] = tombstone.Version
		}
		result.Merged++
	}
	result.Duplicates += plan.duplicates
	result.Ignored += plan.ignored

	if !env.More {
		// A complete envelope may advance every component to its advertised
		// value; merging component-wise maximum can never regress a vector.
		for origin, version := range env.Vector {
			if version > g.vector[origin] {
				g.vector[origin] = version
			}
		}
	}

	if g.peerAck[env.Sender] == nil {
		g.peerAck[env.Sender] = make(VersionVector)
	}
	for origin, version := range env.Vector {
		if version > g.peerAck[env.Sender][origin] {
			g.peerAck[env.Sender][origin] = version
		}
	}

	g.lastFresh = g.now
	g.stats.GossipMerged += result.Merged
	g.stats.GossipDuplicates += result.Duplicates
	result.Vector = cloneVector(g.vector)
	return result, nil
}

// Vector returns a copy of the node's revocation version vector.
func (g *DelegationRevocationGossip) Vector() (VersionVector, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return cloneVector(g.vector), nil
}

type snapshotDigestPayload struct {
	Version       int                      `json:"version"`
	NodeID        string                   `json:"node_id"`
	Limits        RevocationGossipConfig   `json:"limits"`
	Vector        VersionVector            `json:"vector"`
	Chains        []DelegationLink         `json:"chains"`
	Tombstones    []Tombstone              `json:"tombstones"`
	RevokedTokens []string                 `json:"revoked_tokens"`
	LastMergeAt   time.Time                `json:"last_merge_at"`
	SavedAt       time.Time                `json:"saved_at"`
	Floors        map[string]VersionVector `json:"floors"`
	Covering      map[string]Tombstone     `json:"covering"`
}

func snapshotDigest(snap GossipSnapshot) string {
	payload := snapshotDigestPayload{
		Version:       1,
		NodeID:        snap.NodeID,
		Limits:        snap.Limits,
		Vector:        snap.Vector,
		Chains:        snap.Chains,
		Tombstones:    snap.Tombstones,
		RevokedTokens: snap.RevokedTokens,
		LastMergeAt:   snap.LastMergeAt,
		SavedAt:       snap.SavedAt,
		Floors:        snap.Floors,
		Covering:      snap.Covering,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Snapshot returns a digest-protected copy of the chains, tombstones, revoked
// set, vector and limits.
func (g *DelegationRevocationGossip) Snapshot() (GossipSnapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	tombstones := make([]Tombstone, 0, len(g.tombstones))
	for _, tombstone := range g.tombstones {
		tombstones = append(tombstones, tombstone)
	}
	sort.Slice(tombstones, func(i, j int) bool {
		if tombstones[i].Origin != tombstones[j].Origin {
			return tombstones[i].Origin < tombstones[j].Origin
		}
		return tombstones[i].Version < tombstones[j].Version
	})

	revokedTokens := make([]string, 0, len(g.cover))
	for token := range g.cover {
		revokedTokens = append(revokedTokens, token)
	}
	sort.Strings(revokedTokens)

	floors := make(map[string]VersionVector, len(g.chains))
	for token, record := range g.chains {
		floors[token] = cloneVector(record.floor)
	}

	covering := make(map[string]Tombstone, len(g.cover))
	for token, ref := range g.cover {
		if tombstone, ok := g.tombstones[ref.key]; ok {
			covering[token] = tombstone
		} else if ref.version > 0 {
			covering[token] = Tombstone{Token: ref.rootTok, Origin: ref.origin, Version: ref.version}
		}
	}

	snap := GossipSnapshot{
		NodeID:        g.id,
		Limits:        g.cfg,
		Vector:        cloneVector(g.vector),
		Chains:        g.allLinksLocked(),
		Tombstones:    tombstones,
		RevokedTokens: revokedTokens,
		LastMergeAt:   g.lastFresh,
		SavedAt:       g.now,
		Floors:        floors,
		Covering:      covering,
	}
	snap.Digest = snapshotDigest(snap)
	return snap, nil
}

// RestoreSnapshot validates the digest, node identifier and limits, then
// atomically replaces the node state. Any validation failure leaves the
// existing state untouched.
func (g *DelegationRevocationGossip) RestoreSnapshot(snap GossipSnapshot) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if snap.NodeID != g.id {
		return ErrSnapshotMismatch
	}
	if snap.Limits != g.cfg {
		return ErrSnapshotMismatch
	}
	if snap.Digest == "" || snapshotDigest(snap) != snap.Digest {
		return ErrBadSnapshot
	}
	if snap.Vector == nil {
		return ErrBadSnapshot
	}

	chains := make(map[string]*chainRecord, len(snap.Chains))
	children := make(map[string][]string)
	for _, link := range snap.Chains {
		if link.Token == "" {
			return ErrBadSnapshot
		}
		stored := link
		stored.Scopes = cloneScopes(link.Scopes)
		floor := snap.Floors[link.Token]
		chains[link.Token] = &chainRecord{link: stored, floor: cloneVector(floor)}
		if link.ParentToken != "" {
			children[link.ParentToken] = append(children[link.ParentToken], link.Token)
		}
	}

	tombstones := make(map[string]Tombstone, len(snap.Tombstones))
	tombByTok := make(map[string]string, len(snap.Tombstones))
	cover := make(map[string]coverRef)
	restored := &DelegationRevocationGossip{
		cfg:        g.cfg,
		id:         g.id,
		now:        g.now,
		lastFresh:  snap.LastMergeAt,
		chains:     chains,
		children:   children,
		tombstones: tombstones,
		tombByTok:  tombByTok,
		cover:      cover,
		vector:     cloneVector(snap.Vector),
		peerAck:    make(map[string]VersionVector),
	}
	for _, tombstone := range snap.Tombstones {
		if tombstone.Token == "" || tombstone.Origin == "" || tombstone.Version == 0 {
			return ErrBadSnapshot
		}
		key := tombKey(tombstone.Origin, tombstone.Version)
		tombstones[key] = tombstone
		tombByTok[tombstone.Token] = key
		restored.applyTombstoneLocked(tombstone)
	}
	for _, token := range snap.RevokedTokens {
		if _, exists := cover[token]; !exists {
			if covering, ok := snap.Covering[token]; ok && covering.Version > 0 {
				cover[token] = coverRef{
					key:     tombKey(covering.Origin, covering.Version),
					origin:  covering.Origin,
					version: covering.Version,
					rootTok: covering.Token,
				}
			} else {
				cover[token] = coverRef{rootTok: token}
			}
		}
	}

	// Atomic replacement: every validation and rebuild succeeded before this
	// point, so the live state is swapped in one assignment group.
	g.chains = restored.chains
	g.children = restored.children
	g.tombstones = restored.tombstones
	g.tombByTok = restored.tombByTok
	g.cover = restored.cover
	g.vector = restored.vector
	g.peerAck = restored.peerAck
	g.lastFresh = restored.lastFresh
	maxLocalSeq := 0
	for token := range chains {
		if tokenOrigin(token) != g.id {
			continue
		}
		if index := strings.LastIndexByte(token, ':'); index >= 0 {
			if sequence, parseErr := strconv.Atoi(token[index+1:]); parseErr == nil && sequence > maxLocalSeq {
				maxLocalSeq = sequence
			}
		}
	}
	g.tokenSeq = maxLocalSeq
	g.stats = GossipStats{}
	return nil
}

// CompactTombstones removes tombstones whose origin and version are covered by
// the horizon. Local revoked status and the version vector are retained, so
// already revoked tokens stay rejected. It returns the number of removed
// tombstones.
func (g *DelegationRevocationGossip) CompactTombstones(horizon VersionVector) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	removed := 0
	for key, tombstone := range g.tombstones {
		if horizon[tombstone.Origin] >= tombstone.Version {
			delete(g.tombstones, key)
			if g.tombByTok[tombstone.Token] == key {
				delete(g.tombByTok, tombstone.Token)
			}
			removed++
		}
	}
	return removed, nil
}

// Stats returns a snapshot of the module counters.
func (g *DelegationRevocationGossip) Stats() (GossipStats, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := g.stats
	stats.Tombstones = len(g.tombstones)
	stats.RevokedTokens = len(g.cover)
	return stats, nil
}

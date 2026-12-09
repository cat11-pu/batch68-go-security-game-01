// Package task provides delegated authorization chains whose revocation
// tombstones propagate between nodes and whose reads fail closed on stale
// revocation views.
package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors returned by the delegation chain and revocation gossip
// module.
var (
	ErrInvalidConfig         = errors.New("invalid configuration")
	ErrInvalidNodeID         = errors.New("invalid node identifier")
	ErrInvalidRoot           = errors.New("invalid root grant request")
	ErrInvalidDelegation     = errors.New("invalid delegation request")
	ErrInvalidRead           = errors.New("invalid read request")
	ErrInvalidRevocation     = errors.New("invalid revocation request")
	ErrUnknownToken          = errors.New("unknown token")
	ErrDelegationExpired     = errors.New("delegation expired")
	ErrDelegationTTL         = errors.New("delegation lifetime exceeds parent")
	ErrChainDepthExceeded    = errors.New("delegation chain depth exceeded")
	ErrScopeEscalation       = errors.New("delegated scopes escalate parent authority")
	ErrRevoked               = errors.New("token revoked")
	ErrTombstoneLimit        = errors.New("revocation tombstone limit reached")
	ErrStaleRevocation       = errors.New("stale revocation view")
	ErrGossipBudgetExhausted = errors.New("revocation propagation budget exhausted")
	ErrMalformedGossip       = errors.New("malformed revocation gossip")
	ErrBadSnapshot           = errors.New("malformed gossip snapshot")
	ErrSnapshotMismatch      = errors.New("snapshot node or limits mismatch")
)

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
//
// MaxChainDepth is the maximum number of delegation hops below a root, so a
// root lives at depth 0. MaxScopesPerLink bounds the permission set of every
// root and delegated token. MaxTombstones bounds the number of tombstones the
// node keeps for propagation. MaxGossipHops bounds how many hops a tombstone
// may travel. MaxGossipTombstones bounds one gossip envelope. StaleAfter
// bounds how long a node may go without local knowledge or a successful import
// before reads fail closed as stale.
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
type GossipEnvelope struct {
	Sender     string
	Vector     VersionVector
	Tombstones []Tombstone
	Hops       int
	More       bool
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

// DelegationRevocationGossip verifies delegated tokens, records revocation
// tombstones, merges gossip from peers and rejects reads made against a stale
// revocation view.
type DelegationRevocationGossip struct {
	cfg RevocationGossipConfig
	mu  sync.Mutex
}

// NewDelegationRevocationGossip builds an empty node. The node starts its own
// revocation component at version 1 and records the construction time as its
// last fresh observation.
func NewDelegationRevocationGossip(nodeID string, cfg RevocationGossipConfig) (*DelegationRevocationGossip, error) {
	return nil, errNotImplemented
}

// NodeID returns the identifier this node signs into gossip and tombstones.
func (g *DelegationRevocationGossip) NodeID() (string, error) {
	return "", errNotImplemented
}

// Config returns the limits the node was built with.
func (g *DelegationRevocationGossip) Config() (RevocationGossipConfig, error) {
	return RevocationGossipConfig{}, errNotImplemented
}

// SetNow moves the clock used for expiry and staleness decisions.
func (g *DelegationRevocationGossip) SetNow(now time.Time) error {
	return errNotImplemented
}

// GrantRoot mints a depth-zero token and records the current revocation view
// as its RevocationFloor.
func (g *DelegationRevocationGossip) GrantRoot(req RootRequest) (DelegationGrant, error) {
	return DelegationGrant{}, errNotImplemented
}

// Delegate extends one active parent token. The child scopes must be a
// non-empty subset of the parent scopes, the depth grows by one, and the child
// expiry must not exceed the parent expiry.
func (g *DelegationRevocationGossip) Delegate(req DelegationRequest) (DelegationGrant, error) {
	return DelegationGrant{}, errNotImplemented
}

// Authorize checks the token and its whole ancestor chain against expiry,
// revocation tombstones, the token's RevocationFloor, the caller's MinVersion
// and the node's staleness window.
func (g *DelegationRevocationGossip) Authorize(req ReadRequest) (ReadDecision, error) {
	return ReadDecision{}, errNotImplemented
}

// Revoke records one tombstone for the token, marks the token and all local
// descendants revoked, and advances this node's version component. Revoking an
// already covered token is idempotent.
func (g *DelegationRevocationGossip) Revoke(req RevocationRequest) (RevocationReceipt, error) {
	return RevocationReceipt{}, errNotImplemented
}

// IsRevoked reports whether the token or any ancestor has a tombstone. Tokens
// that are neither known nor tombstoned yield ErrUnknownToken.
func (g *DelegationRevocationGossip) IsRevoked(token string) (bool, error) {
	return false, errNotImplemented
}

// ChainOf returns the lineage from the root to the token, ordered by depth.
func (g *DelegationRevocationGossip) ChainOf(token string) ([]DelegationLink, error) {
	return nil, errNotImplemented
}

// ExportGossip builds one bounded envelope for a peer, selecting tombstones
// the peer is not known to have covered yet. Truncation sets More and advances
// the peer's acknowledged view only as far as the included records.
func (g *DelegationRevocationGossip) ExportGossip(peer string, maxItems int) (GossipEnvelope, error) {
	return GossipEnvelope{}, errNotImplemented
}

// ImportGossip merges one envelope atomically. Malformed envelopes, vectors
// that would lower the local own component, tombstones above the advertised
// vector and envelopes that would overflow MaxTombstones are rejected without
// changing any state.
func (g *DelegationRevocationGossip) ImportGossip(env GossipEnvelope) (GossipResult, error) {
	return GossipResult{}, errNotImplemented
}

// Vector returns a copy of the node's revocation version vector.
func (g *DelegationRevocationGossip) Vector() (VersionVector, error) {
	return VersionVector{}, errNotImplemented
}

// Snapshot returns a digest-protected copy of the chains, tombstones, revoked
// set, vector and limits.
func (g *DelegationRevocationGossip) Snapshot() (GossipSnapshot, error) {
	return GossipSnapshot{}, errNotImplemented
}

// RestoreSnapshot validates the digest, node identifier and limits, then
// atomically replaces the node state. Any validation failure leaves the
// existing state untouched.
func (g *DelegationRevocationGossip) RestoreSnapshot(snap GossipSnapshot) error {
	return errNotImplemented
}

// CompactTombstones removes tombstones whose origin and version are covered by
// the horizon. Local revoked status and the version vector are retained, so
// already revoked tokens stay rejected. It returns the number of removed
// tombstones.
func (g *DelegationRevocationGossip) CompactTombstones(horizon VersionVector) (int, error) {
	return 0, errNotImplemented
}

// Stats returns a snapshot of the module counters.
func (g *DelegationRevocationGossip) Stats() (GossipStats, error) {
	return GossipStats{}, errNotImplemented
}

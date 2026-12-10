package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// TrustLevel is the amount of trust placed in one key.
type TrustLevel string

// Trust levels accepted by the trust graph.
const (
	TrustNone     TrustLevel = "none"
	TrustMarginal TrustLevel = "marginal"
	TrustFull     TrustLevel = "full"
)

// Errors reported by the web-of-trust graph.
var (
	ErrConfig             = errors.New("invalid trust graph config")
	ErrArgument           = errors.New("invalid trust graph argument")
	ErrUnknownKey         = errors.New("unknown key")
	ErrDuplicateKey       = errors.New("fingerprint already imported")
	ErrDuplicateOwner     = errors.New("owner already holds a key")
	ErrKeyLimit           = errors.New("key table full")
	ErrRevoked            = errors.New("key is revoked")
	ErrUnknownSignature   = errors.New("unknown signature")
	ErrDuplicateSignature = errors.New("signature already exists")
	ErrSignatureState     = errors.New("signature is revoked or expired")
	ErrSignatureLimit     = errors.New("signature table full")
	ErrUntrusted          = errors.New("signing key has no usable trust")
	ErrSnapshot           = errors.New("malformed trust graph snapshot")
	ErrInvariant          = errors.New("trust graph invariant violated")
)

// Config bounds one web-of-trust graph. Every bound must be positive.
type Config struct {
	MaxKeys       int // keys the graph may hold at once
	MaxSignatures int // signatures the graph may hold at once
	MaxPathLength int // signature hops a trust path may span
	MaxCache      int // cached verification results
	MaxScan       int // entries one operation may inspect
}

// KeyView reports one imported key.
type KeyView struct {
	Owner       string
	Fingerprint string
	Trust       TrustLevel
	Revoked     bool
	Valid       bool
	Signatures  int
}

// SignatureView reports one trust signature.
type SignatureView struct {
	Signature string
	Signer    string
	Target    string
	Revoked   bool
	Expired   bool
}

// VerifyReport is the outcome of one signature verification.
type VerifyReport struct {
	Message     string
	Owner       string
	Fingerprint string
	Valid       bool
	Cached      bool
	Path        int
	Scanned     int
	Revision    uint64
}

// RevokeReport is the outcome of one accepted key revocation.
type RevokeReport struct {
	Fingerprint string
	Revoked     bool
	Scanned     int
	Revision    uint64
}

// SignatureReport is the outcome of one accepted signature change.
type SignatureReport struct {
	Signature string
	Signer    string
	Target    string
	Scanned   int
	Revision  uint64
}

// SweepReport is the outcome of one sweep over dead signatures and cache
// entries.
type SweepReport struct {
	Before   int
	After    int
	Dropped  int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the graph.
type Summary struct {
	Keys       int
	Signatures int
	Revoked    int
	Cache      int
	Revision   uint64
}

// Stats counts the activity of one graph.
type Stats struct {
	Imports          int64
	Signs            int64
	Verifies         int64
	Revocations      int64
	SignatureRevokes int64
	Expirations      int64
	Sweeps           int64
	Rejected         int64
	Restores         int64
	CacheHits        int64
	CacheDrops       int64
	KeysHeld         int
	SignaturesHeld   int
	RevokedHeld      int
	CacheHeld        int
	Scanned          int
	Revision         uint64
}

// keyRow keeps one imported key and its trust level.
type keyRow struct {
	owner       string
	fingerprint string
	trust       TrustLevel
	revoked     bool
}

// signatureRow keeps one signature from a signer key to a target key.
type signatureRow struct {
	id      string
	signer  string
	target  string
	revoked bool
	expired bool
}

// cacheRow keeps one cached verification result.
type cacheRow struct {
	message     string
	owner       string
	fingerprint string
	valid       bool
	path        int
}

// TrustGraph arbitrates the key table and the signature graph. The key side
// keeps owners, fingerprints, trust levels and revocations; the signature side
// keeps the directed trust edges and the verification cache. Both sides share
// one key cap, one signature cap, one path-length bound, one cache bound, one
// revision and one set of counters.
type TrustGraph struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	keysByFP    map[string]*keyRow
	keysByOwner map[string]string
	signatures  map[string]*signatureRow
	revocations map[string]bool
	cache       map[string]*cacheRow
	nextSig     uint64
	lastVerify  VerifyReport
	lastRevoke  RevokeReport
	lastSig     SignatureReport
	lastSweep   SweepReport
	stats       Stats
}

// NewTrustGraph builds an empty, usable graph with the given bounds.
func NewTrustGraph(cfg Config) *TrustGraph {
	return &TrustGraph{
		cfg:         cfg,
		keysByFP:    make(map[string]*keyRow),
		keysByOwner: make(map[string]string),
		signatures:  make(map[string]*signatureRow),
		revocations: make(map[string]bool),
		cache:       make(map[string]*cacheRow),
	}
}

// Config returns the bounds the graph was built with.
func (g *TrustGraph) Config() Config {
	return g.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the keys, signatures or cached results the
// graph already holds. A rejected configuration leaves the previous bounds
// untouched.
func (g *TrustGraph) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole graph.
func (g *TrustGraph) Generation() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.revision
}

// KeyCount reports how many keys are imported.
func (g *TrustGraph) KeyCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.keysByFP)
}

// Key reports one key by fingerprint.
func (g *TrustGraph) Key(fingerprint string) (KeyView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.keysByFP[fingerprint]
	if !ok {
		return KeyView{}, false
	}
	return g.keyView(row), true
}

// KeyByOwner reports one key by owner.
func (g *TrustGraph) KeyByOwner(owner string) (KeyView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	fingerprint, ok := g.keysByOwner[owner]
	if !ok {
		return KeyView{}, false
	}
	return g.keyView(g.keysByFP[fingerprint]), true
}

// Keys lists the imported keys in ascending fingerprint order.
func (g *TrustGraph) Keys() []KeyView {
	g.mu.Lock()
	defer g.mu.Unlock()
	fps := make([]string, 0, len(g.keysByFP))
	for fp := range g.keysByFP {
		fps = append(fps, fp)
	}
	sort.Strings(fps)
	views := make([]KeyView, 0, len(fps))
	for _, fp := range fps {
		views = append(views, g.keyView(g.keysByFP[fp]))
	}
	return views
}

// ImportKey imports one key with its initial trust level. The owner and the
// fingerprint must be non-empty and unique, the trust level must be one of the
// supported levels and the key table must still have room.
func (g *TrustGraph) ImportKey(owner string, fingerprint string, trust TrustLevel) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// SetTrust replaces the trust level of one key. The key must exist, must not be
// revoked and the level must be supported. A changed trust level invalidates
// cached verification results.
func (g *TrustGraph) SetTrust(fingerprint string, trust TrustLevel) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// SignatureCount reports how many signatures the graph holds.
func (g *TrustGraph) SignatureCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.signatures)
}

// Signature reports one signature by identifier.
func (g *TrustGraph) Signature(signature string) (SignatureView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.signatures[signature]
	if !ok {
		return SignatureView{}, false
	}
	return signatureView(row), true
}

// Signatures lists the held signatures in ascending identifier order.
func (g *TrustGraph) Signatures() []SignatureView {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := make([]string, 0, len(g.signatures))
	for id := range g.signatures {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]SignatureView, 0, len(ids))
	for _, id := range ids {
		views = append(views, signatureView(g.signatures[id]))
	}
	return views
}

// SignKey records one trust signature from a signer key to a target key. Both
// keys must exist and must not be revoked, the signer must carry a usable trust
// level, a signer cannot sign itself and the same directed edge may not be
// repeated while it is still live.
func (g *TrustGraph) SignKey(signerFingerprint string, targetFingerprint string) (SignatureView, error) {
	return SignatureView{}, errNotImplemented
}

// RevokeSignature revokes one live signature.
func (g *TrustGraph) RevokeSignature(signature string) (SignatureReport, error) {
	return SignatureReport{}, errNotImplemented
}

// ExpireSignature expires one live signature.
func (g *TrustGraph) ExpireSignature(signature string) (SignatureReport, error) {
	return SignatureReport{}, errNotImplemented
}

// RevokeKey revokes one key. A revoked key cannot verify signatures, cannot
// sign and cannot be reached by a trust path; cached results that mention it
// are discarded.
func (g *TrustGraph) RevokeKey(fingerprint string) (RevokeReport, error) {
	return RevokeReport{}, errNotImplemented
}

// Revoked lists the revoked fingerprints in ascending order.
func (g *TrustGraph) Revoked() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	fps := make([]string, 0, len(g.revocations))
	for fp := range g.revocations {
		fps = append(fps, fp)
	}
	sort.Strings(fps)
	return fps
}

// VerifySignature verifies one message against one owner's key. The owner must
// hold a key, the key must not be revoked and a trust path no longer than the
// configured bound must lead from a fully trusted key to the owner's key. The
// result is cached per owner and message.
func (g *TrustGraph) VerifySignature(message string, owner string) (VerifyReport, error) {
	return VerifyReport{}, errNotImplemented
}

// TrustPath lists the owners along the shortest trust path from a fully trusted
// key to the given owner.
func (g *TrustGraph) TrustPath(owner string) ([]string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	path, ok := g.trustPath(owner)
	if !ok {
		return nil, false
	}
	return path, true
}

// PathLength reports the number of signature hops on the shortest trust path to
// one owner. A fully trusted key has length zero.
func (g *TrustGraph) PathLength(owner string) (int, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	path, ok := g.trustPath(owner)
	if !ok {
		return 0, false
	}
	return len(path) - 1, true
}

// SweepRevoked drops signatures whose signer or target is revoked or which are
// themselves revoked or expired, then clears the verification cache. The report
// counts the signatures held before and after the pass.
func (g *TrustGraph) SweepRevoked() (SweepReport, error) {
	return SweepReport{}, errNotImplemented
}

// Snapshot exports the whole graph as opaque bytes.
func (g *TrustGraph) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole graph with one exported earlier. Bounds, revision,
// keys, signatures, revocations and cache are restored together. A revocation is
// permanent: a payload that would bring back a key the target already revoked is
// rejected as a whole. A malformed payload is rejected without changing the
// current graph.
func (g *TrustGraph) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the graph.
func (g *TrustGraph) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the graph.
func (g *TrustGraph) Summary() Summary {
	g.mu.Lock()
	defer g.mu.Unlock()
	summary := Summary{
		Keys:       len(g.keysByFP),
		Signatures: len(g.signatures),
		Revoked:    len(g.revocations),
		Cache:      len(g.cache),
		Revision:   g.revision,
	}
	return summary
}

// Stats reports the counters of the graph.
func (g *TrustGraph) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := g.stats
	stats.KeysHeld = len(g.keysByFP)
	stats.SignaturesHeld = len(g.signatures)
	stats.RevokedHeld = len(g.revocations)
	stats.CacheHeld = len(g.cache)
	stats.Revision = g.revision
	return stats
}

// LastVerify reports the most recent verification.
func (g *TrustGraph) LastVerify() VerifyReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastVerify
}

// LastRevoke reports the most recent key revocation.
func (g *TrustGraph) LastRevoke() RevokeReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastRevoke
}

// LastSignature reports the most recent signature change.
func (g *TrustGraph) LastSignature() SignatureReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastSig
}

// LastSweep reports the most recent sweep.
func (g *TrustGraph) LastSweep() SweepReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastSweep
}

func (g *TrustGraph) keyView(row *keyRow) KeyView {
	view := KeyView{
		Owner:       row.owner,
		Fingerprint: row.fingerprint,
		Trust:       row.trust,
		Revoked:     row.revoked,
		Valid:       !row.revoked,
	}
	for _, sig := range g.signatures {
		if sig.target == row.fingerprint {
			view.Signatures++
		}
	}
	return view
}

func signatureView(row *signatureRow) SignatureView {
	return SignatureView{
		Signature: row.id,
		Signer:    row.signer,
		Target:    row.target,
		Revoked:   row.revoked,
		Expired:   row.expired,
	}
}

// trustPath walks the live signature edges from every fully trusted key and
// returns the shortest path of owners that reaches the requested owner.
func (g *TrustGraph) trustPath(owner string) ([]string, bool) {
	fingerprint, ok := g.keysByOwner[owner]
	if !ok {
		return nil, false
	}
	key := g.keysByFP[fingerprint]
	if key == nil || key.revoked {
		return nil, false
	}
	type step struct {
		fingerprint string
		path        []string
	}
	seen := map[string]bool{}
	queue := make([]step, 0, len(g.keysByFP))
	for _, row := range g.keysByFP {
		if row.revoked || row.trust != TrustFull {
			continue
		}
		queue = append(queue, step{fingerprint: row.fingerprint, path: []string{row.owner}})
		seen[row.fingerprint] = true
	}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.fingerprint == fingerprint {
			return current.path, true
		}
		if len(current.path)-1 >= g.cfg.MaxPathLength {
			continue
		}
		for _, sig := range g.signatures {
			if sig.revoked || sig.expired || sig.signer != current.fingerprint {
				continue
			}
			target := g.keysByFP[sig.target]
			if target == nil || target.revoked || seen[target.fingerprint] {
				continue
			}
			seen[target.fingerprint] = true
			path := make([]string, len(current.path), len(current.path)+1)
			copy(path, current.path)
			path = append(path, target.owner)
			queue = append(queue, step{fingerprint: target.fingerprint, path: path})
		}
	}
	return nil, false
}

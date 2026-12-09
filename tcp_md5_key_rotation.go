package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported while installing key rings and judging segments.
var (
	ErrInvalidArgument      = errors.New("invalid argument")
	ErrDuplicateFingerprint = errors.New("duplicate key fingerprint")
	ErrStaleGeneration      = errors.New("key generation does not advance")
	ErrKeyBudget            = errors.New("key budget exhausted")
	ErrKeyLength            = errors.New("key length out of range")
	ErrGraceWindow          = errors.New("grace window exceeded")
	ErrPeerFrozen           = errors.New("peer rotation frozen")
	ErrUnknownPeer          = errors.New("unknown peer")
	ErrNoKeyRing            = errors.New("no key ring published")
	ErrBadSnapshot          = errors.New("malformed snapshot")
)

// Reasons recorded on a sign or verify decision.
const (
	ReasonCurrent    = "current"
	ReasonPrevious   = "previous"
	ReasonUnknownKey = "unknown-key"
	ReasonUnbound    = "unbound"
	ReasonFrozen     = "frozen"
)

// RotationConfig bounds one key ring manager. Non-positive limits mean the
// validator treats the corresponding budget as closed.
type RotationConfig struct {
	MaxKeysPerPeer int
	MinKeyLength   int
	MaxKeyLength   int
	MaxGraceTicks  int64
	MaxFailures    int
}

// KeySpec is one key offered for installation into a peer ring.
type KeySpec struct {
	Generation  uint64
	Key         []byte
	Fingerprint string
	AddedAt     int64
}

// KeyFingerprint is the published view of one key inside a ring.
type KeyFingerprint struct {
	Generation  uint64
	Fingerprint string
	Length      int
	AddedAt     int64
	GraceEndsAt int64
}

// ConnectionBinding pins one established connection to a key generation.
type ConnectionBinding struct {
	Peer       string
	ConnID     string
	Generation uint64
	BoundAt    int64
}

// SignOutcome is the disposition of one outbound segment signature.
type SignOutcome struct {
	Accepted   bool
	Generation uint64
	Reason     string
}

// VerifyOutcome is the disposition of one inbound segment signature.
type VerifyOutcome struct {
	Accepted    bool
	Generation  uint64
	Fingerprint string
	Reason      string
}

// PeerStats counts the activity of one peer key ring.
type PeerStats struct {
	Rotations int
	Signs     int
	Verifies  int
	Accepted  int
	Rejected  int
	Failures  int
	Expired   int
	Frozen    bool
	Bindings  int
}

// TcpMd5KeyRotation keeps one generational key ring per peer.
type TcpMd5KeyRotation struct {
	cfg       RotationConfig
	mu        sync.Mutex
	rings     map[string][]KeyFingerprint
	current   map[string]uint64
	bindings  map[string]map[string]ConnectionBinding
	stats     map[string]PeerStats
	watermark uint64
}

// NewTcpMd5KeyRotation builds an empty key ring manager with the given
// bounds.
func NewTcpMd5KeyRotation(cfg RotationConfig) *TcpMd5KeyRotation {
	return &TcpMd5KeyRotation{
		cfg:      cfg,
		rings:    make(map[string][]KeyFingerprint),
		current:  make(map[string]uint64),
		bindings: make(map[string]map[string]ConnectionBinding),
		stats:    make(map[string]PeerStats),
	}
}

// Config returns the bounds the manager was built with.
func (r *TcpMd5KeyRotation) Config() RotationConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// InstallRing publishes a complete key ring for one peer atomically.
func (r *TcpMd5KeyRotation) InstallRing(peer string, keys []KeySpec, generation uint64, tick int64) error {
	if peer == "" {
		return ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureState()

	if st := r.stats[peer]; st.Frozen {
		return ErrPeerFrozen
	}
	if old, ok := r.current[peer]; ok && generation <= old {
		return ErrStaleGeneration
	}
	if len(keys) == 0 || r.cfg.MaxKeysPerPeer <= 0 || len(keys) > r.cfg.MaxKeysPerPeer {
		if len(keys) == 0 {
			return ErrInvalidArgument
		}
		return ErrKeyBudget
	}

	seen := make(map[string]struct{}, len(keys))
	currentKeys := 0
	suppliedPrevious := false
	for _, key := range keys {
		if key.Fingerprint == "" || key.Generation > generation || key.AddedAt > tick {
			return ErrInvalidArgument
		}
		if _, ok := seen[key.Fingerprint]; ok {
			return ErrDuplicateFingerprint
		}
		seen[key.Fingerprint] = struct{}{}
		if !validKeyLength(len(key.Key), r.cfg) {
			return ErrKeyLength
		}
		if key.Generation == generation {
			currentKeys++
			continue
		}
		suppliedPrevious = true
		if !withinGrace(key.AddedAt, tick, r.cfg.MaxGraceTicks) {
			return ErrGraceWindow
		}
	}
	if currentKeys == 0 {
		return ErrInvalidArgument
	}

	published := make([]KeyFingerprint, 0, len(keys))
	for _, key := range keys {
		graceEndsAt := int64(0)
		if key.Generation != generation {
			graceEndsAt = saturatingAdd(tick, r.cfg.MaxGraceTicks)
		}
		published = append(published, KeyFingerprint{
			Generation:  key.Generation,
			Fingerprint: key.Fingerprint,
			Length:      len(key.Key),
			AddedAt:     key.AddedAt,
			GraceEndsAt: graceEndsAt,
		})
	}

	// A caller that supplies a complete ring has already chosen which
	// predecessor generations to retain. If it supplies only new-generation
	// keys, preserve the immediately preceding generation for a fresh grace
	// window and retain older keys that are still inside their original
	// window. This keeps every in-flight binding alive without ever
	// publishing more than MaxKeysPerPeer.
	if !suppliedPrevious && r.cfg.MaxGraceTicks > 0 {
		if old, ok := r.current[peer]; ok {
			for _, key := range r.rings[peer] {
				if key.Generation == generation || key.Generation > old {
					continue
				}
				if key.AddedAt > tick {
					return ErrInvalidArgument
				}
				if key.Generation != old && !(key.GraceEndsAt > 0 && tick <= key.GraceEndsAt) {
					continue
				}
				if _, ok := seen[key.Fingerprint]; ok {
					return ErrDuplicateFingerprint
				}
				seen[key.Fingerprint] = struct{}{}
				if key.Generation == old {
					key.GraceEndsAt = saturatingAdd(tick, r.cfg.MaxGraceTicks)
				}
				published = append(published, key)
			}
		}
	}

	if r.cfg.MaxKeysPerPeer <= 0 || len(published) > r.cfg.MaxKeysPerPeer {
		return ErrKeyBudget
	}

	r.rings[peer] = sortFingerprints(published)
	r.current[peer] = generation
	if generation > r.watermark {
		r.watermark = generation
	}
	st := r.stats[peer]
	st.Rotations++
	st.Bindings = len(r.bindings[peer])
	r.stats[peer] = st
	return nil
}

// CurrentGeneration returns the published generation of one peer.
func (r *TcpMd5KeyRotation) CurrentGeneration(peer string) (uint64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	generation, ok := r.current[peer]
	return generation, ok
}

// KeyFingerprints returns the published keys of one peer in a deterministic
// order.
func (r *TcpMd5KeyRotation) KeyFingerprints(peer string) []KeyFingerprint {
	r.mu.Lock()
	defer r.mu.Unlock()
	return sortFingerprints(r.rings[peer])
}

// BindConnection pins one connection to the current key generation.
func (r *TcpMd5KeyRotation) BindConnection(peer, connID string, tick int64) (ConnectionBinding, error) {
	if peer == "" || connID == "" {
		return ConnectionBinding{}, ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureState()

	generation, ok := r.current[peer]
	if !ok {
		return ConnectionBinding{}, ErrNoKeyRing
	}
	if binding, ok := r.bindings[peer][connID]; ok {
		return binding, nil
	}
	binding := ConnectionBinding{
		Peer:       peer,
		ConnID:     connID,
		Generation: generation,
		BoundAt:    tick,
	}
	if r.bindings[peer] == nil {
		r.bindings[peer] = make(map[string]ConnectionBinding)
	}
	r.bindings[peer][connID] = binding
	st := r.stats[peer]
	st.Bindings = len(r.bindings[peer])
	r.stats[peer] = st
	return binding, nil
}

// SignSegment signs one outbound segment with the key bound to the
// connection.
func (r *TcpMd5KeyRotation) SignSegment(peer, connID string, tick int64) (SignOutcome, error) {
	if peer == "" || connID == "" {
		return SignOutcome{}, ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureState()

	generation, ok := r.current[peer]
	if !ok {
		return SignOutcome{}, ErrNoKeyRing
	}
	binding, ok := r.bindings[peer][connID]
	if !ok {
		return SignOutcome{}, ErrInvalidArgument
	}

	outcome := SignOutcome{Generation: binding.Generation, Reason: ReasonUnknownKey}
	for _, key := range r.rings[peer] {
		if key.Generation != binding.Generation {
			continue
		}
		switch {
		case binding.Generation == generation:
			outcome.Accepted = true
			outcome.Reason = ReasonCurrent
		case key.GraceEndsAt > 0 && tick <= key.GraceEndsAt:
			outcome.Accepted = true
			outcome.Reason = ReasonPrevious
		}
		break
	}

	st := r.stats[peer]
	st.Signs++
	if outcome.Accepted {
		st.Accepted++
	} else {
		st.Rejected++
	}
	r.stats[peer] = st
	return outcome, nil
}

// VerifySegment verifies one inbound segment against a generation and
// fingerprint.
func (r *TcpMd5KeyRotation) VerifySegment(peer string, generation uint64, fingerprint string, tick int64) (VerifyOutcome, error) {
	if peer == "" {
		return VerifyOutcome{}, ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureState()

	current, ok := r.current[peer]
	if !ok {
		return VerifyOutcome{}, ErrNoKeyRing
	}
	outcome := VerifyOutcome{
		Generation:  generation,
		Fingerprint: fingerprint,
		Reason:      ReasonUnknownKey,
	}
	for _, key := range r.rings[peer] {
		if key.Generation != generation || key.Fingerprint != fingerprint {
			continue
		}
		switch {
		case generation == current:
			outcome.Accepted = true
			outcome.Reason = ReasonCurrent
		case key.GraceEndsAt > 0 && tick <= key.GraceEndsAt:
			outcome.Accepted = true
			outcome.Reason = ReasonPrevious
		}
		break
	}

	st := r.stats[peer]
	st.Verifies++
	if outcome.Accepted {
		st.Accepted++
	} else {
		st.Rejected++
	}
	r.stats[peer] = st
	return outcome, nil
}

// ExpireGrace removes previous-generation keys whose grace window has ended
// and reports how many were removed.
func (r *TcpMd5KeyRotation) ExpireGrace(peer string, tick int64) int {
	if peer == "" {
		return 0
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureState()

	current, ok := r.current[peer]
	if !ok {
		return 0
	}
	kept := make([]KeyFingerprint, 0, len(r.rings[peer]))
	removed := 0
	for _, key := range r.rings[peer] {
		if key.Generation != current && graceExpired(key, tick) {
			removed++
			continue
		}
		kept = append(kept, key)
	}
	if removed == 0 {
		return 0
	}
	r.rings[peer] = sortFingerprints(kept)
	st := r.stats[peer]
	st.Expired += removed
	r.stats[peer] = st
	return removed
}

// RecordFailure counts one signature failure for one peer and freezes the peer
// once the budget is exceeded.
func (r *TcpMd5KeyRotation) RecordFailure(peer string, tick int64) error {
	if peer == "" {
		return ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureState()

	st := r.stats[peer]
	st.Failures++
	if st.Failures > r.cfg.MaxFailures {
		st.Frozen = true
	}
	r.stats[peer] = st
	if st.Frozen {
		return ErrPeerFrozen
	}
	return nil
}

// ResetFailures clears the failure count and freeze of one peer.
func (r *TcpMd5KeyRotation) ResetFailures(peer string) error {
	if peer == "" {
		return ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureState()

	if _, ok := r.stats[peer]; !ok {
		return ErrUnknownPeer
	}
	st := r.stats[peer]
	st.Failures = 0
	st.Frozen = false
	r.stats[peer] = st
	return nil
}

// Frozen reports whether rotation is frozen for one peer.
func (r *TcpMd5KeyRotation) Frozen(peer string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats[peer].Frozen
}

// Stats reports the counters of one peer.
func (r *TcpMd5KeyRotation) Stats(peer string) PeerStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats[peer]
}

// Bindings returns the connection bindings of one peer in a deterministic
// order.
func (r *TcpMd5KeyRotation) Bindings(peer string) []ConnectionBinding {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]ConnectionBinding, 0, len(r.bindings[peer]))
	for _, binding := range r.bindings[peer] {
		out = append(out, binding)
	}
	return sortBindings(out)
}

// Snapshot exports the rings, bindings and counters.
func (r *TcpMd5KeyRotation) Snapshot() ([]byte, error) {
	r.mu.Lock()
	peers := make(map[string]struct{}, len(r.current))
	for peer := range r.current {
		peers[peer] = struct{}{}
	}
	for peer := range r.stats {
		peers[peer] = struct{}{}
	}
	peerNames := make([]string, 0, len(peers))
	for peer := range peers {
		peerNames = append(peerNames, peer)
	}
	sort.Strings(peerNames)

	generation := r.watermark
	for _, current := range r.current {
		if current > generation {
			generation = current
		}
	}
	rings := make([]peerRingSnapshot, 0, len(peerNames))
	stats := make([]peerStatsSnapshot, 0, len(peerNames))
	bindings := make([]ConnectionBinding, 0)
	for _, peer := range peerNames {
		st := r.stats[peer]
		st.Bindings = len(r.bindings[peer])
		rings = append(rings, peerRingSnapshot{
			Peer:      peer,
			Current:   r.current[peer],
			Keys:      sortFingerprints(r.rings[peer]),
			Failures:  st.Failures,
			Frozen:    st.Frozen,
			Expired:   st.Expired,
			Rotations: st.Rotations,
			Signs:     st.Signs,
			Verifies:  st.Verifies,
			Accepted:  st.Accepted,
			Rejected:  st.Rejected,
		})
		stats = append(stats, peerStatsSnapshot{Peer: peer, Stats: st})
		for _, binding := range r.bindings[peer] {
			bindings = append(bindings, binding)
		}
	}
	sort.Slice(bindings, func(i, j int) bool {
		if bindings[i].Peer != bindings[j].Peer {
			return bindings[i].Peer < bindings[j].Peer
		}
		return bindings[i].ConnID < bindings[j].ConnID
	})
	snap := rotationSnapshot{
		Config:     r.cfg,
		Rings:      rings,
		Bindings:   bindings,
		Stats:      stats,
		Generation: generation,
	}
	r.mu.Unlock()
	return marshalRotationSnapshot(snap)
}

// Restore replaces the whole manager state with a snapshot.
func (r *TcpMd5KeyRotation) Restore(data []byte) error {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil || envelope == nil {
		return ErrBadSnapshot
	}
	for _, field := range []string{"Config", "Rings", "Bindings", "Stats", "Generation"} {
		if _, ok := envelope[field]; !ok {
			return ErrBadSnapshot
		}
	}
	var snap rotationSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snap); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureState()

	generation := snap.Generation
	for _, ring := range snap.Rings {
		if ring.Current > generation {
			generation = ring.Current
		}
		if current, ok := r.current[ring.Peer]; ok && ring.Current < current {
			return ErrStaleGeneration
		}
	}
	if generation < r.watermark {
		return ErrStaleGeneration
	}

	rings := make(map[string][]KeyFingerprint, len(snap.Rings))
	current := make(map[string]uint64, len(snap.Rings))
	for _, ring := range snap.Rings {
		if ring.Current == 0 && len(ring.Keys) == 0 {
			continue
		}
		rings[ring.Peer] = sortFingerprints(ring.Keys)
		current[ring.Peer] = ring.Current
	}
	stats := make(map[string]PeerStats, len(snap.Stats))
	for _, entry := range snap.Stats {
		stats[entry.Peer] = entry.Stats
	}
	bindings := make(map[string]map[string]ConnectionBinding)
	for _, binding := range snap.Bindings {
		if bindings[binding.Peer] == nil {
			bindings[binding.Peer] = make(map[string]ConnectionBinding)
		}
		bindings[binding.Peer][binding.ConnID] = binding
	}

	r.cfg = snap.Config
	r.rings = rings
	r.current = current
	r.bindings = bindings
	r.stats = stats
	r.watermark = generation
	return nil
}

// rotationSnapshot is the serialized form written by Snapshot.
type rotationSnapshot struct {
	Config     RotationConfig
	Rings      []peerRingSnapshot
	Bindings   []ConnectionBinding
	Stats      []peerStatsSnapshot
	Generation uint64
}

// peerRingSnapshot is one peer ring inside a snapshot.
type peerRingSnapshot struct {
	Peer      string
	Current   uint64
	Keys      []KeyFingerprint
	Failures  int
	Frozen    bool
	Expired   int
	Rotations int
	Signs     int
	Verifies  int
	Accepted  int
	Rejected  int
}

// peerStatsSnapshot is the counter view of one peer inside a snapshot.
type peerStatsSnapshot struct {
	Peer  string
	Stats PeerStats
}

// sortFingerprints orders a ring by descending generation.
func sortFingerprints(keys []KeyFingerprint) []KeyFingerprint {
	out := make([]KeyFingerprint, len(keys))
	copy(out, keys)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Generation != out[j].Generation {
			return out[i].Generation > out[j].Generation
		}
		return out[i].Fingerprint < out[j].Fingerprint
	})
	return out
}

// sortBindings orders bindings by connection identifier.
func sortBindings(bindings []ConnectionBinding) []ConnectionBinding {
	out := make([]ConnectionBinding, len(bindings))
	copy(out, bindings)
	sort.Slice(out, func(i, j int) bool {
		return out[i].ConnID < out[j].ConnID
	})
	return out
}

// ensureState makes the manager usable even when it was not built through
// NewTcpMd5KeyRotation.
func (r *TcpMd5KeyRotation) ensureState() {
	if r.rings == nil {
		r.rings = make(map[string][]KeyFingerprint)
	}
	if r.current == nil {
		r.current = make(map[string]uint64)
	}
	if r.bindings == nil {
		r.bindings = make(map[string]map[string]ConnectionBinding)
	}
	if r.stats == nil {
		r.stats = make(map[string]PeerStats)
	}
}

func validKeyLength(length int, cfg RotationConfig) bool {
	if length <= 0 || cfg.MaxKeyLength <= 0 {
		return false
	}
	if cfg.MinKeyLength > 0 && length < cfg.MinKeyLength {
		return false
	}
	return length <= cfg.MaxKeyLength
}

func withinGrace(addedAt, tick, graceTicks int64) bool {
	if graceTicks <= 0 || addedAt > tick {
		return false
	}
	if addedAt < 0 && tick > math.MaxInt64+addedAt {
		return false
	}
	return tick-addedAt <= graceTicks
}

func saturatingAdd(tick, delta int64) int64 {
	if delta <= 0 {
		return tick
	}
	if tick > math.MaxInt64-delta {
		return math.MaxInt64
	}
	return tick + delta
}

func graceExpired(key KeyFingerprint, tick int64) bool {
	return key.GraceEndsAt <= 0 || tick > key.GraceEndsAt
}

// validateSnapshot checks every invariant before a snapshot is allowed to
// replace live state.
func validateSnapshot(snap rotationSnapshot) error {
	rings := make(map[string]peerRingSnapshot, len(snap.Rings))
	for _, ring := range snap.Rings {
		if ring.Peer == "" {
			return ErrBadSnapshot
		}
		if _, ok := rings[ring.Peer]; ok {
			return ErrBadSnapshot
		}
		if len(ring.Keys) > 0 && (snap.Config.MaxKeysPerPeer <= 0 || len(ring.Keys) > snap.Config.MaxKeysPerPeer) {
			return ErrBadSnapshot
		}
		fingerprints := make(map[string]struct{}, len(ring.Keys))
		currentKeys := 0
		for _, key := range ring.Keys {
			if key.Fingerprint == "" || key.Generation > ring.Current {
				return ErrBadSnapshot
			}
			if _, ok := fingerprints[key.Fingerprint]; ok {
				return ErrBadSnapshot
			}
			fingerprints[key.Fingerprint] = struct{}{}
			if !validKeyLength(key.Length, snap.Config) {
				return ErrBadSnapshot
			}
			if key.Generation == ring.Current {
				currentKeys++
			}
		}
		if currentKeys == 0 && !(ring.Current == 0 && len(ring.Keys) == 0) {
			return ErrBadSnapshot
		}
		rings[ring.Peer] = ring
	}

	stats := make(map[string]PeerStats, len(snap.Stats))
	for _, entry := range snap.Stats {
		if entry.Peer == "" {
			return ErrBadSnapshot
		}
		if _, ok := stats[entry.Peer]; ok {
			return ErrBadSnapshot
		}
		if !validStats(entry.Stats) {
			return ErrBadSnapshot
		}
		stats[entry.Peer] = entry.Stats
	}
	if len(rings) != len(stats) {
		return ErrBadSnapshot
	}
	for peer, ring := range rings {
		st, ok := stats[peer]
		if !ok || st.Failures != ring.Failures || st.Frozen != ring.Frozen ||
			st.Expired != ring.Expired || st.Rotations != ring.Rotations ||
			st.Signs != ring.Signs || st.Verifies != ring.Verifies ||
			st.Accepted != ring.Accepted || st.Rejected != ring.Rejected {
			return ErrBadSnapshot
		}
	}

	bindingCounts := make(map[string]int)
	seenBindings := make(map[string]map[string]struct{})
	for _, binding := range snap.Bindings {
		ring, ok := rings[binding.Peer]
		if binding.Peer == "" || binding.ConnID == "" || !ok || binding.Generation > ring.Current {
			return ErrBadSnapshot
		}
		if seenBindings[binding.Peer] == nil {
			seenBindings[binding.Peer] = make(map[string]struct{})
		}
		if _, ok := seenBindings[binding.Peer][binding.ConnID]; ok {
			return ErrBadSnapshot
		}
		seenBindings[binding.Peer][binding.ConnID] = struct{}{}
		bindingCounts[binding.Peer]++
	}
	for peer, st := range stats {
		if st.Bindings != bindingCounts[peer] {
			return ErrBadSnapshot
		}
	}

	maximum := snap.Generation
	for _, ring := range snap.Rings {
		if ring.Current > maximum {
			maximum = ring.Current
		}
	}
	if snap.Generation < maximum {
		return ErrBadSnapshot
	}
	return nil
}

func validStats(st PeerStats) bool {
	if st.Rotations < 0 || st.Signs < 0 || st.Verifies < 0 || st.Accepted < 0 ||
		st.Rejected < 0 || st.Failures < 0 || st.Expired < 0 || st.Bindings < 0 {
		return false
	}
	signDecisions := int64(st.Accepted) + int64(st.Rejected)
	attempts := int64(st.Signs) + int64(st.Verifies)
	return signDecisions == attempts
}

// marshalRotationSnapshot encodes a snapshot.
func marshalRotationSnapshot(snap rotationSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

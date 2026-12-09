package task

import (
	"bytes"
	"container/heap"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"sort"
	"sync"
)

// Errors reported while recording observations, resolving prefix rollups,
// compacting expired windows and restoring a snapshot.
var (
	ErrInvalidAddress  = errors.New("ip reputation index: invalid address")
	ErrInvalidWeight   = errors.New("ip reputation index: invalid observation weight")
	ErrInvalidTick     = errors.New("ip reputation index: invalid logical tick")
	ErrStaleTick       = errors.New("ip reputation index: tick older than the retained window")
	ErrAddressUnknown  = errors.New("ip reputation index: address not tracked")
	ErrUnknownPrefix   = errors.New("ip reputation index: prefix has no live member")
	ErrNotBlocked      = errors.New("ip reputation index: prefix is not manually blocked")
	ErrBadConfig       = errors.New("ip reputation index: invalid configuration")
	ErrConfigBusy      = errors.New("ip reputation index: configuration conflicts with live state")
	ErrStaleGeneration = errors.New("ip reputation index: stale index generation")
	ErrInconsistent    = errors.New("ip reputation index: internal accounting inconsistent")
	ErrBadSnapshot     = errors.New("ip reputation index: malformed snapshot")
)

// Accepted weight bounds for one observation.
const (
	MinWeight = 1
	MaxWeight = 8
)

// Hard bounds and defaults of one reputation index. A constructor clips a zero
// or out-of-range configuration into these bounds; Configure rejects a
// configuration that falls outside them.
const (
	DefaultWindowSlots      = 8
	MaxWindowSlots          = 64
	DefaultSlotSpan         = 10
	MaxSlotSpan             = 3600
	DefaultMaxAddresses     = 100000
	MaxAddresses            = 100000
	DefaultSampleBudget     = 1000000
	MaxSampleBudget         = 1000000
	DefaultBlockScore       = 12
	DefaultPrefixBlockScore = 24
	DefaultPrefixBits       = 24
	MinPrefixBits           = 1
	MaxPrefixBits           = 32
	DefaultCompactBatch     = 4096
	MaxCompactBatch         = 65536
)

// Config bounds one reputation index. One slot covers SlotSpan logical ticks
// and one address window keeps WindowSlots slots. SampleBudget caps the number
// of live window slots across all addresses, and MaxAddresses caps the number
// of tracked addresses. PrefixBits selects the aggregation prefix of an
// address. A zero value is replaced by the documented defaults; an effective
// SampleBudget is never smaller than WindowSlots so that one window always
// fits.
type Config struct {
	WindowSlots      int
	SlotSpan         int64
	MaxAddresses     int
	SampleBudget     int
	BlockScore       int
	PrefixBlockScore int
	PrefixBits       int
	CompactBatch     int
}

// Observation is one weighted event attributed to an address at a logical
// tick. Weight must be between MinWeight and MaxWeight. Observations that land
// in the same slot share that slot instead of creating a new sample slot.
type Observation struct {
	Address string
	Weight  int
	Tick    int64
}

// Decision is the outcome of one observation or one read-only verdict. Score
// is the address window score, PrefixScore is the current sum of the live
// window scores of every member of the address prefix, Blocked reports whether
// either threshold or a manual prefix block denies the address, and Evicted is
// the number of address windows reclaimed while recording the observation.
type Decision struct {
	Address     string
	Prefix      string
	Score       int
	PrefixScore int
	Blocked     bool
	Allowed     bool
	Evicted     int
	Generation  uint64
}

// WindowView is the externally visible state of one address window. It carries
// only identity, counts, scores and the index generation; the internal slot
// layout stays private.
type WindowView struct {
	Address    string
	Prefix     string
	Samples    int
	Score      int
	LastTick   int64
	Generation uint64
}

// PrefixDecision is the visible verdict of one address prefix. Members is the
// number of addresses currently contributing to the prefix score.
type PrefixDecision struct {
	Prefix     string
	Members    int
	Score      int
	Blocked    bool
	Generation uint64
}

// BatchResult summarizes one ObserveBatch call. Blocked counts the applied
// observations whose decision was blocked and Evicted is the total number of
// address windows reclaimed while applying the batch.
type BatchResult struct {
	Applied    int
	Blocked    int
	Evicted    int
	Generation uint64
}

// RotationResult reports the generation opened by Rotate and the number of
// manual prefix blocks cleared by the rotation.
type RotationResult struct {
	Generation uint64
	Cleared    int
}

// CompactResult summarizes one Compact call. Removed is the number of expired
// address windows reclaimed by this call, Prefixes is the number of prefix
// buckets still alive afterwards, Remaining is the number of expired windows
// left for later calls, and Generation is the index generation opened by the
// completed compaction.
type CompactResult struct {
	Removed    int
	Prefixes   int
	Generation uint64
	Remaining  int
}

// Stats is a point-in-time counter and gauge view of one index.
type Stats struct {
	Observations uint64
	Rejected     uint64
	Evictions    uint64
	Compactions  uint64
	Rotations    uint64
	Restores     uint64
	Addresses    int
	Samples      int
	Prefixes     int
	Generation   uint64
}

// addressWindow is one address history. Slots are indexed by logical tick span
// and hold the accumulated weight and observation count of that span.
type addressWindow struct {
	slots      []windowSlot
	newestTick int64
	score      int
	samples    int
	prefix     string
	address    string
	addr       netip.Addr
	heapIndex  int
}

// windowSlot is one live time span of an address window.
type windowSlot struct {
	slotIndex int64
	weight    int
	count     int
}

// prefixBucket is the rollup state of one aggregation prefix.
type prefixBucket struct {
	members         map[string]struct{}
	scoreSum        int
	samples         int
	manualBlock     bool
	blockGeneration uint64
}

// IpReputationIndex couples per-address sliding reputation windows with a
// prefix rollup index over the same live sample slots. Both views share one
// sample budget, one address ceiling and one index generation. Manual prefix
// blocks carry the generation they were declared in, and compaction removes
// expired windows from both views.
type IpReputationIndex struct {
	mu         sync.Mutex
	cfg        Config
	generation uint64
	now        int64
	windows    map[netip.Addr]*addressWindow
	prefixes   map[string]*prefixBucket
	evictHeap  addressHeap
	stats      Stats
}

// NewIpReputationIndex returns a ready index. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil.
func NewIpReputationIndex(cfg Config) *IpReputationIndex {
	cfg = normalizeConfig(cfg)
	return &IpReputationIndex{
		cfg:       cfg,
		windows:   make(map[netip.Addr]*addressWindow),
		prefixes:  make(map[string]*prefixBucket),
		evictHeap: make(addressHeap, 0),
	}
}

// Config returns the effective configuration of the index.
func (r *IpReputationIndex) Config() Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value that is outside the
// hard bounds with ErrBadConfig. Changing PrefixBits while the index still
// tracks addresses is rejected with ErrConfigBusy. A successful call keeps the
// tracked windows, the current generation and the counters; a smaller sample
// budget is enforced by the next observation.
func (r *IpReputationIndex) Configure(cfg Config) error {
	if err := validateConfig(cfg); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if cfg.PrefixBits != r.cfg.PrefixBits && len(r.windows) > 0 {
		return ErrConfigBusy
	}
	r.cfg = cfg
	return nil
}

// Observe records one weighted observation at obs.Tick and returns the
// resulting decision for the address and its prefix. The address must be an
// IPv4 or IPv6 literal without a zone and the weight must be between MinWeight
// and MaxWeight. A negative tick, or a tick older than the address's retained
// window, is rejected with ErrStaleTick. When the observation would push the
// live slot count above SampleBudget, whole address windows are evicted oldest
// first, ordered by newest tick and then by address; a new address that would
// exceed MaxAddresses triggers the same eviction. The decision reflects the
// address score, the prefix rollup score, any manual prefix block and the
// current generation.
func (r *IpReputationIndex) Observe(obs Observation) (Decision, error) {
	addr, address, err := parseAddressLiteral(obs.Address)
	if err != nil {
		r.mu.Lock()
		r.stats.Rejected++
		r.mu.Unlock()
		return Decision{}, ErrInvalidAddress
	}
	if obs.Weight < MinWeight || obs.Weight > MaxWeight {
		r.mu.Lock()
		r.stats.Rejected++
		r.mu.Unlock()
		return Decision{}, ErrInvalidWeight
	}
	if obs.Tick < 0 {
		r.mu.Lock()
		r.stats.Rejected++
		r.mu.Unlock()
		return Decision{}, ErrInvalidTick
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	prefix := ""
	if w := r.windows[addr]; w != nil {
		prefix = w.prefix
	} else {
		prefix = r.prefixForAddr(addr)
	}
	return r.applyObservationLocked(obs, addr, address, prefix)
}

// ObserveBatch validates the whole batch before applying anything and then
// records the observations in order. An invalid address, weight or tick, and
// an observation older than the receiving window, rejects the entire batch and
// leaves the index unchanged. The returned counts describe the applied batch.
func (r *IpReputationIndex) ObserveBatch(batch []Observation) (BatchResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(batch) == 0 {
		return BatchResult{Generation: r.generation}, nil
	}

	type preparedObservation struct {
		obs     Observation
		addr    netip.Addr
		address string
		prefix  string
	}
	prepared := make([]preparedObservation, len(batch))
	for i, obs := range batch {
		addr, address, err := parseAddressLiteral(obs.Address)
		if err == nil && (obs.Weight < MinWeight || obs.Weight > MaxWeight) {
			err = ErrInvalidWeight
		}
		if err == nil && obs.Tick < 0 {
			err = ErrInvalidTick
		}
		if err != nil {
			r.stats.Rejected += uint64(len(batch))
			return BatchResult{}, err
		}
		prepared[i] = preparedObservation{obs: obs, addr: addr, address: address}
	}

	projectedNewest := make(map[netip.Addr]int64, len(prepared))
	for _, item := range prepared {
		newest, tracked := projectedNewest[item.addr]
		if !tracked {
			if w := r.windows[item.addr]; w != nil {
				newest = w.newestTick
				tracked = true
			}
		}
		if tracked {
			slotIndex := item.obs.Tick / r.cfg.SlotSpan
			newestSlot := newest / r.cfg.SlotSpan
			if slotIndex < newestSlot-int64(r.cfg.WindowSlots)+1 {
				r.stats.Rejected += uint64(len(batch))
				return BatchResult{}, ErrStaleTick
			}
		}
		if !tracked || item.obs.Tick > newest {
			projectedNewest[item.addr] = item.obs.Tick
		}
	}

	for i := range prepared {
		item := &prepared[i]
		if w := r.windows[item.addr]; w != nil {
			item.prefix = w.prefix
		} else {
			item.prefix = r.prefixForAddr(item.addr)
		}
	}

	result := BatchResult{Generation: r.generation}
	for _, item := range prepared {
		decision, err := r.applyObservationLocked(item.obs, item.addr, item.address, item.prefix)
		if err != nil {
			return BatchResult{}, err
		}
		result.Applied++
		result.Evicted += decision.Evicted
		if decision.Blocked {
			result.Blocked++
		}
	}
	result.Generation = r.generation
	return result, nil
}

// Score returns the current score of one tracked address. The score is the sum
// of the weights of the live slots of its window; expired slots do not
// contribute. An address that is not tracked is rejected with
// ErrAddressUnknown.
func (r *IpReputationIndex) Score(address string) (int, error) {
	addr, _, err := parseAddressLiteral(address)
	if err != nil {
		return 0, ErrAddressUnknown
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	w := r.windows[addr]
	if w == nil {
		return 0, ErrAddressUnknown
	}
	return w.score, nil
}

// Verdict returns the current decision of one tracked address without
// recording an observation. It applies the address threshold, the prefix
// threshold and the manual prefix block exactly like Observe.
func (r *IpReputationIndex) Verdict(address string) (Decision, error) {
	addr, _, err := parseAddressLiteral(address)
	if err != nil {
		return Decision{}, ErrAddressUnknown
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	w := r.windows[addr]
	if w == nil {
		return Decision{}, ErrAddressUnknown
	}
	return r.decisionLocked(w), nil
}

// Window returns the visible state of one tracked address. The boolean is
// false when the address is not tracked.
func (r *IpReputationIndex) Window(address string) (WindowView, bool) {
	addr, _, err := parseAddressLiteral(address)
	if err != nil {
		return WindowView{}, false
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	w := r.windows[addr]
	if w == nil {
		return WindowView{}, false
	}
	return WindowView{
		Address:    w.address,
		Prefix:     w.prefix,
		Samples:    w.samples,
		Score:      w.score,
		LastTick:   w.newestTick,
		Generation: r.generation,
	}, true
}

// Forget removes one tracked address window and its contribution to the prefix
// rollup. An unknown address is rejected with ErrAddressUnknown.
func (r *IpReputationIndex) Forget(address string) error {
	addr, _, err := parseAddressLiteral(address)
	if err != nil {
		return ErrAddressUnknown
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	w := r.windows[addr]
	if w == nil {
		return ErrAddressUnknown
	}
	r.removeWindowLocked(w)
	return nil
}

// AddressCount returns the number of tracked addresses.
func (r *IpReputationIndex) AddressCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.windows)
}

// SampleCount returns the number of live window slots across all addresses.
func (r *IpReputationIndex) SampleCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats.Samples
}

// PrefixFor returns the canonical aggregation prefix of address under the
// configured PrefixBits. The address is validated the same way as Observe.
func (r *IpReputationIndex) PrefixFor(address string) (string, error) {
	addr, _, err := parseAddressLiteral(address)
	if err != nil {
		return "", ErrInvalidAddress
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	return r.prefixForAddr(addr), nil
}

// PrefixScore returns the current rollup score of one prefix: the sum of the
// live window scores of its members. A prefix without a live member is
// rejected with ErrUnknownPrefix.
func (r *IpReputationIndex) PrefixScore(prefix string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.prefixes[prefix]
	if b == nil || len(b.members) == 0 {
		return 0, ErrUnknownPrefix
	}
	return b.scoreSum, nil
}

// PrefixVerdict returns the current verdict of one prefix. A prefix is blocked
// when its rollup score reaches PrefixBlockScore or when it carries a manual
// block in the current generation. A prefix without a live member is rejected
// with ErrUnknownPrefix.
func (r *IpReputationIndex) PrefixVerdict(prefix string) (PrefixDecision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.prefixes[prefix]
	if b == nil || len(b.members) == 0 {
		return PrefixDecision{}, ErrUnknownPrefix
	}
	return r.prefixDecisionLocked(prefix, b), nil
}

// PrefixVerdictAt returns the verdict of one prefix as seen by the given
// index generation. A generation other than the current one is rejected with
// ErrStaleGeneration before the prefix is resolved.
func (r *IpReputationIndex) PrefixVerdictAt(prefix string, generation uint64) (PrefixDecision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if generation != r.generation {
		return PrefixDecision{}, ErrStaleGeneration
	}
	b := r.prefixes[prefix]
	if b == nil || len(b.members) == 0 {
		return PrefixDecision{}, ErrUnknownPrefix
	}
	return r.prefixDecisionLocked(prefix, b), nil
}

// BlockPrefix marks one prefix with a manual block in the current generation.
// The prefix must already have a live member, otherwise ErrUnknownPrefix is
// returned. The returned decision reports the blocked prefix.
func (r *IpReputationIndex) BlockPrefix(prefix string) (PrefixDecision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.prefixes[prefix]
	if b == nil || len(b.members) == 0 {
		return PrefixDecision{}, ErrUnknownPrefix
	}
	b.manualBlock = true
	b.blockGeneration = r.generation
	return r.prefixDecisionLocked(prefix, b), nil
}

// UnblockPrefix clears the manual block of one prefix. A prefix without a live
// member is rejected with ErrUnknownPrefix; a live prefix without a manual
// block is rejected with ErrNotBlocked.
func (r *IpReputationIndex) UnblockPrefix(prefix string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.prefixes[prefix]
	if b == nil || len(b.members) == 0 {
		return ErrUnknownPrefix
	}
	if !b.manualBlock {
		return ErrNotBlocked
	}
	b.manualBlock = false
	b.blockGeneration = 0
	return nil
}

// PrefixMembers returns the sorted member addresses of one prefix. A prefix
// without a live member is rejected with ErrUnknownPrefix.
func (r *IpReputationIndex) PrefixMembers(prefix string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.prefixes[prefix]
	if b == nil || len(b.members) == 0 {
		return nil, ErrUnknownPrefix
	}
	members := make([]string, 0, len(b.members))
	for member := range b.members {
		members = append(members, member)
	}
	sort.Strings(members)
	return members, nil
}

// Compact removes up to CompactBatch address windows that have no live slot at
// the given logical tick, oldest window first, and drops prefix buckets that
// lose their last member. The completed call advances the index generation by
// one and reports the number of expired windows still waiting for a later
// call. A negative tick is rejected with ErrInvalidTick.
func (r *IpReputationIndex) Compact(tick int64) (CompactResult, error) {
	if tick < 0 {
		return CompactResult{}, ErrInvalidTick
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	oldestLiveSlot := tick/r.cfg.SlotSpan - int64(r.cfg.WindowSlots) + 1
	expired := make([]*addressWindow, 0)
	for _, w := range r.windows {
		if w.newestTick/r.cfg.SlotSpan < oldestLiveSlot {
			expired = append(expired, w)
		}
	}
	sort.Slice(expired, func(i, j int) bool {
		if expired[i].newestTick != expired[j].newestTick {
			return expired[i].newestTick < expired[j].newestTick
		}
		return expired[i].address < expired[j].address
	})

	remove := len(expired)
	if remove > r.cfg.CompactBatch {
		remove = r.cfg.CompactBatch
	}
	for _, w := range expired[:remove] {
		r.removeWindowLocked(w)
	}

	if tick > r.now {
		r.now = tick
	}
	r.generation++
	r.stats.Compactions++
	r.stats.Generation = r.generation
	return CompactResult{
		Removed:    remove,
		Prefixes:   len(r.prefixes),
		Generation: r.generation,
		Remaining:  len(expired) - remove,
	}, nil
}

// Rotate opens a new index generation. Every manual prefix block is cleared,
// tracked windows and their scores are kept, and the number of cleared blocks
// is reported. Decisions taken with the previous generation become stale.
func (r *IpReputationIndex) Rotate() (RotationResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	cleared := 0
	for _, b := range r.prefixes {
		if b.manualBlock {
			b.manualBlock = false
			b.blockGeneration = 0
			cleared++
		}
	}
	r.generation++
	r.stats.Rotations++
	r.stats.Generation = r.generation
	return RotationResult{Generation: r.generation, Cleared: cleared}, nil
}

// Generation returns the current index generation.
func (r *IpReputationIndex) Generation() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation
}

// Stats returns the counters and current gauges of the index.
func (r *IpReputationIndex) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statsLocked()
}

// Verify checks that the address windows, the prefix rollups, the sample count
// and the counters agree with each other. Any disagreement is reported as
// ErrInconsistent.
func (r *IpReputationIndex) Verify() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.verifyLocked()
}

// Snapshot returns one opaque, self-contained image of the index: the
// effective configuration, the generation, every address window, every prefix
// rollup and the counters. A fresh index restored from the image answers every
// read and continues every write exactly like the source index.
func (r *IpReputationIndex) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.verifyLocked(); err != nil {
		return nil, err
	}
	payload := snapshotPayload{
		Config:     r.cfg,
		Generation: r.generation,
		Now:        r.now,
		Stats:      r.statsLocked(),
		Windows:    make(map[string]snapshotWindow, len(r.windows)),
		Prefixes:   make(map[string]snapshotPrefix, len(r.prefixes)),
	}
	for _, w := range r.windows {
		slots := make([]snapshotSlot, len(w.slots))
		for i, slot := range w.slots {
			slots[i] = snapshotSlot{SlotIndex: slot.slotIndex, Weight: slot.weight, Count: slot.count}
		}
		payload.Windows[w.address] = snapshotWindow{
			Address:    w.address,
			Prefix:     w.prefix,
			NewestTick: w.newestTick,
			Score:      w.score,
			Samples:    w.samples,
			Slots:      slots,
		}
	}
	for prefix, b := range r.prefixes {
		members := make([]string, 0, len(b.members))
		for member := range b.members {
			members = append(members, member)
		}
		sort.Strings(members)
		payload.Prefixes[prefix] = snapshotPrefix{
			Members:         members,
			Score:           b.scoreSum,
			Samples:         b.samples,
			ManualBlock:     b.manualBlock,
			BlockGeneration: b.blockGeneration,
		}
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrInconsistent
	}
	digest := sha256.Sum256(payloadBytes)
	checksum := hex.EncodeToString(digest[:])
	envelopeBytes, err := json.Marshal(snapshotEnvelope{
		Version:  snapshotVersion,
		Payload:  json.RawMessage(payloadBytes),
		Checksum: checksum,
	})
	if err != nil {
		return nil, ErrInconsistent
	}
	return envelopeBytes, nil
}

// Restore validates a snapshot in full and only then replaces the index state.
// A nil, truncated, corrupted or internally inconsistent image is rejected
// with ErrBadSnapshot and leaves the index unchanged.
func (r *IpReputationIndex) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	digest := sha256.Sum256(envelope.Payload)
	if !bytes.Equal([]byte(hex.EncodeToString(digest[:])), []byte(envelope.Checksum)) {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateConfig(payload.Config); err != nil {
		return ErrBadSnapshot
	}
	if payload.Stats.Generation != payload.Generation ||
		payload.Stats.Addresses != len(payload.Windows) ||
		payload.Stats.Prefixes != len(payload.Prefixes) {
		return ErrBadSnapshot
	}

	restored := &IpReputationIndex{
		cfg:        payload.Config,
		generation: payload.Generation,
		now:        payload.Now,
		windows:    make(map[netip.Addr]*addressWindow, len(payload.Windows)),
		prefixes:   make(map[string]*prefixBucket, len(payload.Prefixes)),
		stats:      payload.Stats,
	}
	for key, snapshot := range payload.Windows {
		addr, address, err := parseAddressLiteral(key)
		if err != nil || address != key || snapshot.Address != key {
			return ErrBadSnapshot
		}
		if _, exists := restored.windows[addr]; exists {
			return ErrBadSnapshot
		}
		slots := make([]windowSlot, len(snapshot.Slots))
		for i, slot := range snapshot.Slots {
			slots[i] = windowSlot{slotIndex: slot.SlotIndex, weight: slot.Weight, count: slot.Count}
		}
		restored.windows[addr] = &addressWindow{
			slots:      slots,
			newestTick: snapshot.NewestTick,
			score:      snapshot.Score,
			samples:    snapshot.Samples,
			prefix:     snapshot.Prefix,
			address:    key,
			addr:       addr,
			heapIndex:  -1,
		}
	}
	for prefix, snapshot := range payload.Prefixes {
		if len(snapshot.Members) == 0 {
			return ErrBadSnapshot
		}
		b := &prefixBucket{
			members:         make(map[string]struct{}, len(snapshot.Members)),
			scoreSum:        snapshot.Score,
			samples:         snapshot.Samples,
			manualBlock:     snapshot.ManualBlock,
			blockGeneration: snapshot.BlockGeneration,
		}
		for _, member := range snapshot.Members {
			addr, address, err := parseAddressLiteral(member)
			if err != nil || address != member {
				return ErrBadSnapshot
			}
			if restored.windows[addr] == nil {
				return ErrBadSnapshot
			}
			if _, exists := b.members[member]; exists {
				return ErrBadSnapshot
			}
			b.members[member] = struct{}{}
		}
		restored.prefixes[prefix] = b
	}
	if err := restored.verifyLocked(); err != nil {
		return ErrBadSnapshot
	}
	restored.stats.Restores++
	restored.stats.Generation = restored.generation
	restored.stats.Addresses = len(restored.windows)
	restored.stats.Prefixes = len(restored.prefixes)
	for _, w := range restored.windows {
		restored.evictHeap = append(restored.evictHeap, w)
	}
	heap.Init(&restored.evictHeap)
	for i, w := range restored.evictHeap {
		w.heapIndex = i
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = restored.cfg
	r.generation = restored.generation
	r.now = restored.now
	r.windows = restored.windows
	r.prefixes = restored.prefixes
	r.evictHeap = restored.evictHeap
	r.stats = restored.stats
	return nil
}

const snapshotVersion = 1

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

type snapshotPayload struct {
	Config     Config                    `json:"config"`
	Generation uint64                    `json:"generation"`
	Now        int64                     `json:"now"`
	Stats      Stats                     `json:"stats"`
	Windows    map[string]snapshotWindow `json:"windows"`
	Prefixes   map[string]snapshotPrefix `json:"prefixes"`
}

type snapshotWindow struct {
	Address    string         `json:"address"`
	Prefix     string         `json:"prefix"`
	NewestTick int64          `json:"newest_tick"`
	Score      int            `json:"score"`
	Samples    int            `json:"samples"`
	Slots      []snapshotSlot `json:"slots"`
}

type snapshotSlot struct {
	SlotIndex int64 `json:"slot_index"`
	Weight    int   `json:"weight"`
	Count     int   `json:"count"`
}

type snapshotPrefix struct {
	Members         []string `json:"members"`
	Score           int      `json:"score"`
	Samples         int      `json:"samples"`
	ManualBlock     bool     `json:"manual_block"`
	BlockGeneration uint64   `json:"block_generation"`
}

type addressHeap []*addressWindow

func (h addressHeap) Len() int { return len(h) }

func (h addressHeap) Less(i, j int) bool {
	if h[i].newestTick != h[j].newestTick {
		return h[i].newestTick < h[j].newestTick
	}
	return h[i].address < h[j].address
}

func (h addressHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}

func (h *addressHeap) Push(x any) {
	w := x.(*addressWindow)
	w.heapIndex = len(*h)
	*h = append(*h, w)
}

func (h *addressHeap) Pop() any {
	old := *h
	n := len(old)
	w := old[n-1]
	old[n-1] = nil
	w.heapIndex = -1
	*h = old[:n-1]
	return w
}

func parseAddressLiteral(address string) (netip.Addr, string, error) {
	addr, err := netip.ParseAddr(address)
	if err != nil || !addr.IsValid() || addr.Zone() != "" {
		return netip.Addr{}, "", ErrInvalidAddress
	}
	return addr, addr.String(), nil
}

func (r *IpReputationIndex) prefixForAddr(addr netip.Addr) string {
	bits := r.cfg.PrefixBits
	if bits > addr.BitLen() {
		bits = addr.BitLen()
	}
	return netip.PrefixFrom(addr, bits).Masked().String()
}

func (r *IpReputationIndex) statsLocked() Stats {
	stats := r.stats
	stats.Addresses = len(r.windows)
	stats.Samples = r.stats.Samples
	stats.Prefixes = len(r.prefixes)
	stats.Generation = r.generation
	return stats
}

func (r *IpReputationIndex) prefixDecisionLocked(prefix string, b *prefixBucket) PrefixDecision {
	blocked := b.manualBlock || b.scoreSum >= r.cfg.PrefixBlockScore
	return PrefixDecision{
		Prefix:     prefix,
		Members:    len(b.members),
		Score:      b.scoreSum,
		Blocked:    blocked,
		Generation: r.generation,
	}
}

func (r *IpReputationIndex) decisionLocked(w *addressWindow) Decision {
	prefixScore := 0
	manualBlock := false
	if b := r.prefixes[w.prefix]; b != nil {
		prefixScore = b.scoreSum
		manualBlock = b.manualBlock
	}
	blocked := manualBlock || w.score >= r.cfg.BlockScore || prefixScore >= r.cfg.PrefixBlockScore
	return Decision{
		Address:     w.address,
		Prefix:      w.prefix,
		Score:       w.score,
		PrefixScore: prefixScore,
		Blocked:     blocked,
		Allowed:     !blocked,
		Generation:  r.generation,
	}
}

func slotPosition(slots []windowSlot, slotIndex int64) (int, bool) {
	pos := sort.Search(len(slots), func(i int) bool {
		return slots[i].slotIndex >= slotIndex
	})
	return pos, pos < len(slots) && slots[pos].slotIndex == slotIndex
}

func insertSlot(slots []windowSlot, pos int, slot windowSlot) []windowSlot {
	slots = append(slots, windowSlot{})
	copy(slots[pos+1:], slots[pos:])
	slots[pos] = slot
	return slots
}

func (r *IpReputationIndex) trimWindowLocked(w *addressWindow, oldestLiveSlot int64) {
	remove := 0
	for remove < len(w.slots) && w.slots[remove].slotIndex < oldestLiveSlot {
		remove++
	}
	if remove == 0 {
		return
	}

	removedScore := 0
	for _, slot := range w.slots[:remove] {
		removedScore += slot.weight
	}
	copy(w.slots, w.slots[remove:])
	w.slots = w.slots[:len(w.slots)-remove]
	w.score -= removedScore
	w.samples -= remove
	r.stats.Samples -= remove
	if b := r.prefixes[w.prefix]; b != nil {
		b.scoreSum -= removedScore
		b.samples -= remove
	}
}

func (r *IpReputationIndex) ensureBucketLocked(w *addressWindow) *prefixBucket {
	b, ok := r.prefixes[w.prefix]
	if !ok {
		b = &prefixBucket{
			members:  make(map[string]struct{}),
			scoreSum: w.score,
			samples:  w.samples,
		}
		b.members[w.address] = struct{}{}
		r.prefixes[w.prefix] = b
		return b
	}
	if _, member := b.members[w.address]; !member {
		b.members[w.address] = struct{}{}
		b.scoreSum += w.score
		b.samples += w.samples
	}
	return b
}

func (r *IpReputationIndex) detachWindowLocked(w *addressWindow) {
	if b := r.prefixes[w.prefix]; b != nil {
		b.scoreSum -= w.score
		b.samples -= w.samples
		delete(b.members, w.address)
		if len(b.members) == 0 {
			delete(r.prefixes, w.prefix)
		}
	}
	delete(r.windows, w.addr)
	r.stats.Samples -= w.samples
}

func (r *IpReputationIndex) removeWindowLocked(w *addressWindow) {
	if w.heapIndex >= 0 && w.heapIndex < len(r.evictHeap) && r.evictHeap[w.heapIndex] == w {
		heap.Remove(&r.evictHeap, w.heapIndex)
	} else {
		w.heapIndex = -1
	}
	r.detachWindowLocked(w)
}

func (r *IpReputationIndex) popOldestExceptLocked(exclude netip.Addr, haveExclude bool) *addressWindow {
	if len(r.evictHeap) == 0 {
		return nil
	}
	if !haveExclude || r.evictHeap[0].addr != exclude {
		return heap.Pop(&r.evictHeap).(*addressWindow)
	}
	if len(r.evictHeap) == 1 {
		return nil
	}
	current := heap.Pop(&r.evictHeap).(*addressWindow)
	victim := heap.Pop(&r.evictHeap).(*addressWindow)
	heap.Push(&r.evictHeap, current)
	return victim
}

func (r *IpReputationIndex) enforceLimitsLocked(exclude netip.Addr, haveExclude bool, needSamples int, addingAddress bool) int {
	evicted := 0
	for {
		tooManyAddresses := false
		if addingAddress {
			tooManyAddresses = len(r.windows) >= r.cfg.MaxAddresses
		} else {
			tooManyAddresses = len(r.windows) > r.cfg.MaxAddresses
		}
		tooManySamples := r.stats.Samples+needSamples > r.cfg.SampleBudget
		if !tooManyAddresses && !tooManySamples {
			break
		}
		victim := r.popOldestExceptLocked(exclude, haveExclude)
		if victim == nil {
			break
		}
		r.detachWindowLocked(victim)
		r.stats.Evictions++
		evicted++
	}
	return evicted
}

func (r *IpReputationIndex) applyObservationLocked(obs Observation, addr netip.Addr, address, prefix string) (Decision, error) {
	span := r.cfg.SlotSpan
	slotIndex := obs.Tick / span
	w := r.windows[addr]
	evicted := 0

	if w != nil {
		oldNewest := w.newestTick
		newestSlot := oldNewest / span
		if slotIndex < newestSlot-int64(r.cfg.WindowSlots)+1 {
			r.stats.Rejected++
			return Decision{}, ErrStaleTick
		}

		newestTick := oldNewest
		if obs.Tick > newestTick {
			newestTick = obs.Tick
		}
		oldestLiveSlot := newestTick/span - int64(r.cfg.WindowSlots) + 1
		r.trimWindowLocked(w, oldestLiveSlot)

		pos, found := slotPosition(w.slots, slotIndex)
		needSamples := 0
		if !found {
			needSamples = 1
		}
		evicted += r.enforceLimitsLocked(addr, true, needSamples, false)
		b := r.ensureBucketLocked(w)

		if found {
			w.slots[pos].weight += obs.Weight
			w.slots[pos].count++
			w.score += obs.Weight
			b.scoreSum += obs.Weight
		} else {
			w.slots = insertSlot(w.slots, pos, windowSlot{slotIndex: slotIndex, weight: obs.Weight, count: 1})
			w.score += obs.Weight
			w.samples++
			b.scoreSum += obs.Weight
			b.samples++
			r.stats.Samples++
		}
		if obs.Tick > oldNewest {
			w.newestTick = obs.Tick
			if w.heapIndex >= 0 {
				heap.Fix(&r.evictHeap, w.heapIndex)
			}
		}
	} else {
		evicted += r.enforceLimitsLocked(addr, false, 1, true)
		capacity := r.cfg.WindowSlots
		if capacity > 4 {
			capacity = 4
		}
		w = &addressWindow{
			slots:      make([]windowSlot, 1, capacity),
			newestTick: obs.Tick,
			score:      obs.Weight,
			samples:    1,
			prefix:     prefix,
			address:    address,
			addr:       addr,
			heapIndex:  -1,
		}
		w.slots[0] = windowSlot{slotIndex: slotIndex, weight: obs.Weight, count: 1}
		r.windows[addr] = w
		r.stats.Samples++
		heap.Push(&r.evictHeap, w)
		r.ensureBucketLocked(w)
	}

	r.stats.Observations++
	if obs.Tick > r.now {
		r.now = obs.Tick
	}
	decision := r.decisionLocked(w)
	decision.Evicted = evicted
	return decision, nil
}

func (r *IpReputationIndex) verifyLocked() error {
	if err := validateConfig(r.cfg); err != nil {
		return ErrInconsistent
	}
	if r.stats.Samples < 0 || r.stats.Generation != r.generation {
		return ErrInconsistent
	}

	calculatedSamples := 0
	maxNewestTick := int64(0)
	for key, w := range r.windows {
		addr, address, err := parseAddressLiteral(w.address)
		if err != nil || address != w.address || addr != key || w.addr != addr {
			return ErrInconsistent
		}
		if w.prefix != r.prefixForAddr(addr) {
			return ErrInconsistent
		}
		if w.samples != len(w.slots) || len(w.slots) == 0 || len(w.slots) > r.cfg.WindowSlots {
			return ErrInconsistent
		}
		if w.newestTick < 0 || w.score < 0 {
			return ErrInconsistent
		}
		if w.newestTick > maxNewestTick {
			maxNewestTick = w.newestTick
		}
		newestSlot := w.newestTick / r.cfg.SlotSpan
		oldestLiveSlot := newestSlot - int64(r.cfg.WindowSlots) + 1
		score := 0
		lastSlot := int64(-1)
		for _, slot := range w.slots {
			if slot.slotIndex <= lastSlot || slot.slotIndex < oldestLiveSlot || slot.slotIndex > newestSlot {
				return ErrInconsistent
			}
			if slot.count < 1 || slot.weight < slot.count*MinWeight || slot.weight > slot.count*MaxWeight {
				return ErrInconsistent
			}
			lastSlot = slot.slotIndex
			score += slot.weight
		}
		if lastSlot != newestSlot || w.score != score {
			return ErrInconsistent
		}
		b := r.prefixes[w.prefix]
		if b == nil {
			return ErrInconsistent
		}
		if _, member := b.members[w.address]; !member {
			return ErrInconsistent
		}
		calculatedSamples += w.samples
	}

	for prefix, b := range r.prefixes {
		if len(b.members) == 0 || b.scoreSum < 0 || b.samples < 0 {
			return ErrInconsistent
		}
		if b.manualBlock {
			if b.blockGeneration > r.generation {
				return ErrInconsistent
			}
		} else if b.blockGeneration != 0 {
			return ErrInconsistent
		}
		score := 0
		samples := 0
		for member := range b.members {
			addr, address, err := parseAddressLiteral(member)
			if err != nil || address != member {
				return ErrInconsistent
			}
			w := r.windows[addr]
			if w == nil || w.prefix != prefix {
				return ErrInconsistent
			}
			score += w.score
			samples += w.samples
		}
		if b.scoreSum != score || b.samples != samples {
			return ErrInconsistent
		}
	}

	if r.stats.Samples != calculatedSamples || r.now < maxNewestTick {
		return ErrInconsistent
	}
	return nil
}

// normalizeConfig clips a configuration into the documented bounds.
func normalizeConfig(cfg Config) Config {
	if cfg.WindowSlots <= 0 {
		cfg.WindowSlots = DefaultWindowSlots
	}
	if cfg.WindowSlots > MaxWindowSlots {
		cfg.WindowSlots = MaxWindowSlots
	}
	if cfg.SlotSpan <= 0 {
		cfg.SlotSpan = DefaultSlotSpan
	}
	if cfg.SlotSpan > MaxSlotSpan {
		cfg.SlotSpan = MaxSlotSpan
	}
	if cfg.MaxAddresses <= 0 {
		cfg.MaxAddresses = DefaultMaxAddresses
	}
	if cfg.MaxAddresses > MaxAddresses {
		cfg.MaxAddresses = MaxAddresses
	}
	if cfg.SampleBudget <= 0 {
		cfg.SampleBudget = DefaultSampleBudget
	}
	if cfg.SampleBudget > MaxSampleBudget {
		cfg.SampleBudget = MaxSampleBudget
	}
	if cfg.SampleBudget < cfg.WindowSlots {
		cfg.SampleBudget = cfg.WindowSlots
	}
	if cfg.BlockScore <= 0 {
		cfg.BlockScore = DefaultBlockScore
	}
	if cfg.PrefixBlockScore <= 0 {
		cfg.PrefixBlockScore = DefaultPrefixBlockScore
	}
	if cfg.PrefixBits <= 0 {
		cfg.PrefixBits = DefaultPrefixBits
	}
	if cfg.PrefixBits > MaxPrefixBits {
		cfg.PrefixBits = MaxPrefixBits
	}
	if cfg.CompactBatch <= 0 {
		cfg.CompactBatch = DefaultCompactBatch
	}
	if cfg.CompactBatch > MaxCompactBatch {
		cfg.CompactBatch = MaxCompactBatch
	}
	return cfg
}

// validateConfig reports whether a configuration is inside the hard bounds.
func validateConfig(cfg Config) error {
	if cfg.WindowSlots < 1 || cfg.WindowSlots > MaxWindowSlots {
		return ErrBadConfig
	}
	if cfg.SlotSpan < 1 || cfg.SlotSpan > MaxSlotSpan {
		return ErrBadConfig
	}
	if cfg.MaxAddresses < 1 || cfg.MaxAddresses > MaxAddresses {
		return ErrBadConfig
	}
	if cfg.SampleBudget < cfg.WindowSlots || cfg.SampleBudget > MaxSampleBudget {
		return ErrBadConfig
	}
	if cfg.BlockScore < 1 || cfg.PrefixBlockScore < 1 {
		return ErrBadConfig
	}
	if cfg.PrefixBits < MinPrefixBits || cfg.PrefixBits > MaxPrefixBits {
		return ErrBadConfig
	}
	if cfg.CompactBatch < 1 || cfg.CompactBatch > MaxCompactBatch {
		return ErrBadConfig
	}
	return nil
}

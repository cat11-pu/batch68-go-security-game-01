package task

import (
	"errors"
	"sync"
)

// Errors reported by the link aggregation controller.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrBundleExists    = errors.New("aggregation bundle already exists")
	ErrBundleNotFound  = errors.New("aggregation bundle not found")
	ErrBundleCap       = errors.New("aggregation bundle capacity exhausted")
	ErrBundleBusy      = errors.New("aggregation bundle still has members")
	ErrMemberExists    = errors.New("member port already in the bundle")
	ErrMemberNotFound  = errors.New("member port not found")
	ErrMemberCap       = errors.New("member capacity exhausted")
	ErrBundleMemberCap = errors.New("bundle member capacity exhausted")
	ErrPortBound       = errors.New("port already bound to another bundle")
	ErrPartnerMismatch = errors.New("partner aggregation key does not match")
	ErrNotSynchronized = errors.New("member is not synchronized")
	ErrNotCollecting   = errors.New("member is not collecting")
	ErrBundleNotReady  = errors.New("bundle members are not all collecting")
	ErrMemberExpired   = errors.New("member synchronization window elapsed")
	ErrStaleGeneration = errors.New("member generation is stale")
	ErrBadState        = errors.New("malformed lacp state")
)

// Member states kept by the aggregator. A member walks detached ->
// negotiating -> synced -> collecting -> distributing.
const (
	MemberDetached     = "detached"
	MemberNegotiating  = "negotiating"
	MemberSynced       = "synced"
	MemberCollecting   = "collecting"
	MemberDistributing = "distributing"
	MemberStandby      = "standby"
	MemberExpired      = "expired"
)

// Aggregation bundle states derived from the member states.
const (
	BundleEmpty        = "empty"
	BundleNegotiating  = "negotiating"
	BundleCollecting   = "collecting"
	BundleDistributing = "distributing"
)

// LacpPolicy bounds one aggregator. SyncWindowMicros is the time a member may
// stay without a fresh negotiation before it expires, and
// MaxComparesPerNegotiation is the number of member records one negotiation may
// inspect.
type LacpPolicy struct {
	MaxBundles                int
	MaxMembers                int
	MaxMembersPerBundle       int
	SyncWindowMicros          int64
	MaxComparesPerNegotiation int
}

// PartnerInfo is the peer view exchanged during one LACP negotiation.
type PartnerInfo struct {
	SystemID     string
	Key          int
	PortNumber   int
	PortPriority int
}

// BundleView is the externally visible state of one aggregation bundle.
type BundleView struct {
	BundleID     string
	ActorSystem  string
	ActorKey     int
	Generation   uint64
	Members      int
	Synced       int
	Collecting   int
	Distributing int
	State        string
}

// MemberView is the externally visible state of one member port. Compared is
// the number of member records inspected by the last negotiation.
type MemberView struct {
	PortID          string
	BundleID        string
	ActorPriority   int
	ActorPort       int
	PartnerSystem   string
	PartnerKey      int
	PartnerPort     int
	PartnerPriority int
	State           string
	Generation      uint64
	LastSeenMicros  int64
	Compared        int
}

// ExpireResult is the outcome of advancing the aggregation clock.
type ExpireResult struct {
	Expired   int
	Clocks    int
	NowMicros int64
}

// LacpStats counts the activity of one aggregator. Negotiating, Synced,
// Collecting, Distributing, Standby and Expired are current member counts;
// the remaining fields are cumulative.
type LacpStats struct {
	Bundles      int
	Members      int
	Negotiating  int
	Synced       int
	Collecting   int
	Distributing int
	Standby      int
	Expired      int
	Generations  int64
	Negotiates   int64
	Expirations  int64
	Rejected     int64
	Compares     int64
}

// LacpAggregator tracks aggregation bundles, their member ports, the actor
// generation of every bundle and the synchronization window of every member.
type LacpAggregator struct {
	policy      LacpPolicy
	mu          sync.Mutex
	clockMicros int64
	bundleOrder []string
	bundles     map[string]*bundleEntry
	members     map[string]*memberEntry
	stats       LacpStats
}

// bundleEntry is one aggregation bundle and the state that is not part of its
// public view.
type bundleEntry struct {
	view      BundleView
	memberIDs []string
}

// memberEntry is one member port and the state that is not part of its public
// view.
type memberEntry struct {
	view MemberView
}

// NewLacpAggregator builds an empty aggregator with the given policy.
func NewLacpAggregator(policy LacpPolicy) *LacpAggregator {
	return &LacpAggregator{
		policy:  policy,
		bundles: make(map[string]*bundleEntry),
		members: make(map[string]*memberEntry),
	}
}

// SetPolicy replaces the bounds of the aggregator.
func (a *LacpAggregator) SetPolicy(policy LacpPolicy) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validLacpPolicy(policy) {
		a.stats.Rejected++
		return ErrInvalidArgument
	}
	a.policy = policy
	return nil
}

// Policy returns the bounds the aggregator was built with.
func (a *LacpAggregator) Policy() LacpPolicy {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.policy
}

// CreateBundle opens one aggregation bundle at generation one.
func (a *LacpAggregator) CreateBundle(bundleID, actorSystem string, actorKey int) (BundleView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if bundleID == "" || actorKey <= 0 {
		return BundleView{}, a.rejectLocked(ErrInvalidArgument)
	}
	if _, exists := a.bundles[bundleID]; exists {
		return BundleView{}, a.rejectLocked(ErrBundleExists)
	}
	if len(a.bundles) >= a.policy.MaxBundles {
		return BundleView{}, a.rejectLocked(ErrBundleCap)
	}

	bundle := &bundleEntry{
		view: BundleView{
			BundleID:    bundleID,
			ActorSystem: actorSystem,
			ActorKey:    actorKey,
			Generation:  1,
			State:       BundleEmpty,
		},
	}
	a.bundles[bundleID] = bundle
	a.bundleOrder = append(a.bundleOrder, bundleID)
	a.stats.Bundles = len(a.bundles)
	return bundle.view, nil
}

// RemoveBundle forgets one aggregation bundle that has no member ports.
func (a *LacpAggregator) RemoveBundle(bundleID string) (BundleView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	bundle, ok := a.bundles[bundleID]
	if !ok {
		return BundleView{}, a.rejectLocked(ErrBundleNotFound)
	}
	if len(bundle.memberIDs) != 0 {
		return bundle.view, a.rejectLocked(ErrBundleBusy)
	}

	delete(a.bundles, bundleID)
	a.bundleOrder = removeString(a.bundleOrder, bundleID)
	a.stats.Bundles = len(a.bundles)
	return bundle.view, nil
}

// BundleInfo returns the public view of one aggregation bundle.
func (a *LacpAggregator) BundleInfo(bundleID string) (BundleView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	bundle, ok := a.bundles[bundleID]
	if !ok {
		return BundleView{}, false
	}
	return bundle.view, true
}

// BundleIDs lists every aggregation bundle known to the controller in creation
// order.
func (a *LacpAggregator) BundleIDs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.bundleOrder...)
}

// AddMember attaches one port to a bundle in the detached state.
func (a *LacpAggregator) AddMember(portID, bundleID string, portPriority, portNumber int) (MemberView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if portID == "" || bundleID == "" || portNumber <= 0 {
		return MemberView{}, a.rejectLocked(ErrInvalidArgument)
	}
	if existing, exists := a.members[portID]; exists {
		if existing.view.BundleID == bundleID {
			return MemberView{}, a.rejectLocked(ErrMemberExists)
		}
		return MemberView{}, a.rejectLocked(ErrPortBound)
	}

	bundle, ok := a.bundles[bundleID]
	if !ok {
		return MemberView{}, a.rejectLocked(ErrBundleNotFound)
	}
	if len(bundle.memberIDs) >= a.policy.MaxMembersPerBundle {
		return MemberView{}, a.rejectLocked(ErrBundleMemberCap)
	}
	if len(a.members) >= a.policy.MaxMembers {
		return MemberView{}, a.rejectLocked(ErrMemberCap)
	}

	member := &memberEntry{
		view: MemberView{
			PortID:        portID,
			BundleID:      bundleID,
			ActorPriority: portPriority,
			ActorPort:     portNumber,
			State:         MemberDetached,
			Generation:    bundle.view.Generation,
		},
	}
	a.members[portID] = member
	bundle.memberIDs = append(bundle.memberIDs, portID)
	bundle.view.Members = len(bundle.memberIDs)
	bundle.refreshStateLocked()
	a.stats.Members = len(a.members)
	return member.view, nil
}

// RemoveMember detaches one member port from its bundle.
func (a *LacpAggregator) RemoveMember(portID string) (MemberView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	member, ok := a.members[portID]
	if !ok {
		return MemberView{}, a.rejectLocked(ErrMemberNotFound)
	}

	bundle := a.bundles[member.view.BundleID]
	a.adjustStateCountLocked(member.view.State, -1)
	switch member.view.State {
	case MemberSynced:
		bundle.view.Synced--
	case MemberCollecting:
		bundle.view.Collecting--
	case MemberDistributing:
		bundle.view.Distributing--
	}

	delete(a.members, portID)
	if bundle != nil {
		bundle.memberIDs = removeString(bundle.memberIDs, portID)
		bundle.view.Members = len(bundle.memberIDs)
		bundle.refreshStateLocked()
	}
	a.stats.Members = len(a.members)
	return member.view, nil
}

// MemberInfo returns the public view of one member port.
func (a *LacpAggregator) MemberInfo(portID string) (MemberView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	member, ok := a.members[portID]
	if !ok {
		return MemberView{}, false
	}
	return member.view, true
}

// MembersOf lists every member port of one bundle in attachment order.
func (a *LacpAggregator) MembersOf(bundleID string) []MemberView {
	a.mu.Lock()
	defer a.mu.Unlock()
	bundle, ok := a.bundles[bundleID]
	if !ok {
		return nil
	}
	members := make([]MemberView, 0, len(bundle.memberIDs))
	for _, portID := range bundle.memberIDs {
		members = append(members, a.members[portID].view)
	}
	return members
}

// SetActorKey replaces the aggregation key of one bundle, advances its
// generation and sends every member back to negotiation.
func (a *LacpAggregator) SetActorKey(bundleID string, key int) (BundleView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	bundle, ok := a.bundles[bundleID]
	if !ok {
		return BundleView{}, a.rejectLocked(ErrBundleNotFound)
	}
	if key <= 0 {
		return BundleView{}, a.rejectLocked(ErrInvalidArgument)
	}
	if key == bundle.view.ActorKey {
		return BundleView{}, a.rejectLocked(ErrInvalidArgument)
	}

	nextGeneration := bundle.view.Generation + 1
	for _, portID := range bundle.memberIDs {
		member := a.members[portID]
		a.transitionMemberLocked(bundle, member, MemberNegotiating)
		member.view.Generation = nextGeneration
		member.view.PartnerSystem = ""
		member.view.PartnerKey = 0
		member.view.PartnerPort = 0
		member.view.PartnerPriority = 0
		member.view.LastSeenMicros = 0
		member.view.Compared = 0
	}

	bundle.view.ActorKey = key
	bundle.view.Generation = nextGeneration
	bundle.view.Synced = 0
	bundle.view.Collecting = 0
	bundle.view.Distributing = 0
	bundle.view.State = BundleNegotiating
	a.stats.Generations++
	return bundle.view, nil
}

// StateOf reports the LACP state of one member port.
func (a *LacpAggregator) StateOf(portID string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	member, ok := a.members[portID]
	if !ok {
		return ""
	}
	return member.view.State
}

// GenerationOf reports the current aggregation generation of one bundle.
func (a *LacpAggregator) GenerationOf(bundleID string) uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	bundle, ok := a.bundles[bundleID]
	if !ok {
		return 0
	}
	return bundle.view.Generation
}

// SyncedCount reports how many member ports of one bundle are synchronized
// (synced, collecting or distributing).
func (a *LacpAggregator) SyncedCount(bundleID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	bundle, ok := a.bundles[bundleID]
	if !ok {
		return 0
	}
	return bundle.view.Synced + bundle.view.Collecting + bundle.view.Distributing
}

// DistributingPorts lists the member ports of one bundle that are forwarding.
func (a *LacpAggregator) DistributingPorts(bundleID string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	bundle, ok := a.bundles[bundleID]
	if !ok {
		return nil
	}
	ports := make([]string, 0, bundle.view.Distributing)
	for _, portID := range bundle.memberIDs {
		if a.members[portID].view.State == MemberDistributing {
			ports = append(ports, portID)
		}
	}
	return ports
}

// Stats reports the counters of the aggregator.
func (a *LacpAggregator) Stats() LacpStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

func (a *LacpAggregator) rejectLocked(err error) error {
	a.stats.Rejected++
	return err
}

func (a *LacpAggregator) adjustStateCountLocked(state string, delta int) {
	switch state {
	case MemberNegotiating:
		a.stats.Negotiating += delta
	case MemberSynced:
		a.stats.Synced += delta
	case MemberCollecting:
		a.stats.Collecting += delta
	case MemberDistributing:
		a.stats.Distributing += delta
	case MemberStandby:
		a.stats.Standby += delta
	case MemberExpired:
		a.stats.Expired += delta
	}
}

func (a *LacpAggregator) transitionMemberLocked(bundle *bundleEntry, member *memberEntry, nextState string) {
	oldState := member.view.State
	if oldState == nextState {
		return
	}

	a.adjustStateCountLocked(oldState, -1)
	a.adjustStateCountLocked(nextState, 1)

	switch oldState {
	case MemberSynced:
		bundle.view.Synced--
	case MemberCollecting:
		bundle.view.Collecting--
	case MemberDistributing:
		bundle.view.Distributing--
	}
	switch nextState {
	case MemberSynced:
		bundle.view.Synced++
	case MemberCollecting:
		bundle.view.Collecting++
	case MemberDistributing:
		bundle.view.Distributing++
	}

	member.view.State = nextState
	bundle.refreshStateLocked()
}

func (b *bundleEntry) refreshStateLocked() {
	b.view.State = deriveBundleState(b.view.Members, b.view.Collecting, b.view.Distributing)
}

func deriveBundleState(memberCount, collecting, distributing int) string {
	switch {
	case memberCount == 0:
		return BundleEmpty
	case distributing == memberCount:
		return BundleDistributing
	case collecting > 0 && collecting+distributing == memberCount:
		return BundleCollecting
	default:
		return BundleNegotiating
	}
}

func removeString(values []string, target string) []string {
	for index, value := range values {
		if value == target {
			return append(values[:index], values[index+1:]...)
		}
	}
	return values
}

func validMemberState(state string) bool {
	switch state {
	case MemberDetached,
		MemberNegotiating,
		MemberSynced,
		MemberCollecting,
		MemberDistributing,
		MemberStandby,
		MemberExpired:
		return true
	default:
		return false
	}
}

// validLacpPolicy reports whether the bounds are usable.
func validLacpPolicy(policy LacpPolicy) bool {
	return policy.MaxBundles > 0 &&
		policy.MaxMembers > 0 &&
		policy.MaxMembersPerBundle > 0 &&
		policy.SyncWindowMicros > 0 &&
		policy.MaxComparesPerNegotiation > 0
}

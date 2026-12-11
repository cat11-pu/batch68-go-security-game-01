package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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
	bundles     map[string]*bundleEntry
	members     map[string]*memberEntry
	stats       LacpStats
}

// bundleEntry is one aggregation bundle and the state that is not part of its
// public view.
type bundleEntry struct {
	view BundleView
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
	return errNotImplemented
}

// Policy returns the bounds the aggregator was built with.
func (a *LacpAggregator) Policy() LacpPolicy {
	return LacpPolicy{}
}

// CreateBundle opens one aggregation bundle at generation one.
func (a *LacpAggregator) CreateBundle(bundleID, actorSystem string, actorKey int) (BundleView, error) {
	return BundleView{}, errNotImplemented
}

// RemoveBundle forgets one aggregation bundle that has no member ports.
func (a *LacpAggregator) RemoveBundle(bundleID string) (BundleView, error) {
	return BundleView{}, errNotImplemented
}

// BundleInfo returns the public view of one aggregation bundle.
func (a *LacpAggregator) BundleInfo(bundleID string) (BundleView, bool) {
	return BundleView{}, false
}

// BundleIDs lists every aggregation bundle known to the controller.
func (a *LacpAggregator) BundleIDs() []string {
	return nil
}

// AddMember attaches one port to a bundle in the detached state.
func (a *LacpAggregator) AddMember(portID, bundleID string, portPriority, portNumber int) (MemberView, error) {
	return MemberView{}, errNotImplemented
}

// RemoveMember detaches one member port from its bundle.
func (a *LacpAggregator) RemoveMember(portID string) (MemberView, error) {
	return MemberView{}, errNotImplemented
}

// MemberInfo returns the public view of one member port.
func (a *LacpAggregator) MemberInfo(portID string) (MemberView, bool) {
	return MemberView{}, false
}

// MembersOf lists every member port of one bundle in attachment order.
func (a *LacpAggregator) MembersOf(bundleID string) []MemberView {
	return nil
}

// SetActorKey replaces the aggregation key of one bundle, advances its
// generation and sends every member back to negotiation.
func (a *LacpAggregator) SetActorKey(bundleID string, key int) (BundleView, error) {
	return BundleView{}, errNotImplemented
}

// StateOf reports the LACP state of one member port.
func (a *LacpAggregator) StateOf(portID string) string {
	return ""
}

// GenerationOf reports the current aggregation generation of one bundle.
func (a *LacpAggregator) GenerationOf(bundleID string) uint64 {
	return 0
}

// SyncedCount reports how many member ports of one bundle are synchronized
// (synced, collecting or distributing).
func (a *LacpAggregator) SyncedCount(bundleID string) int {
	return 0
}

// DistributingPorts lists the member ports of one bundle that are forwarding.
func (a *LacpAggregator) DistributingPorts(bundleID string) []string {
	return nil
}

// Stats reports the counters of the aggregator.
func (a *LacpAggregator) Stats() LacpStats {
	return LacpStats{}
}

// validLacpPolicy reports whether the bounds are usable.
func validLacpPolicy(policy LacpPolicy) bool {
	return policy.MaxBundles > 0 &&
		policy.MaxMembers > 0 &&
		policy.MaxMembersPerBundle > 0 &&
		policy.SyncWindowMicros > 0 &&
		policy.MaxComparesPerNegotiation > 0
}

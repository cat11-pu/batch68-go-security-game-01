package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the source-specific multicast filter table.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrGroupExists     = errors.New("multicast group already declared")
	ErrGroupNotFound   = errors.New("multicast group not declared")
	ErrGroupCap        = errors.New("multicast group capacity exhausted")
	ErrPortCap         = errors.New("downstream port capacity exhausted")
	ErrMembershipCap   = errors.New("membership capacity exhausted")
	ErrSourceCap       = errors.New("source filter capacity exhausted")
	ErrUpstreamReport  = errors.New("report arrived on the upstream port")
	ErrUnknownMode     = errors.New("unknown source filter mode")
	ErrStaleEpoch      = errors.New("multicast epoch is stale")
	ErrBadTable        = errors.New("malformed filter table")
)

// Source filter modes kept by the table.
const (
	ModeInclude = "include"
	ModeExclude = "exclude"
)

// Group states kept by the table.
const (
	GroupLive    = "live"
	GroupDormant = "dormant"
)

// Downstream port states kept by the table.
const (
	PortJoining    = "joining"
	PortForwarding = "forwarding"
	PortPruned     = "pruned"
)

// FilterLimits bounds one filter table. MaxGroups caps the declared groups,
// MaxPortsPerGroup caps downstream ports, MaxSourcesPerPort caps one filter
// source list, MaxMemberships caps memberships across all groups, AgingWindow
// is the silence after which a port is pruned and MaxComparePerLookup caps the
// filters one forwarding lookup may inspect.
type FilterLimits struct {
	MaxGroups           int
	MaxPortsPerGroup    int
	MaxSourcesPerPort   int
	MaxMemberships      int
	AgingWindow         int64
	MaxComparePerLookup int
}

// GroupView is the externally visible state of one multicast group.
type GroupView struct {
	GroupID   string
	Upstream  int
	State     string
	Ports     int
	Epoch     uint64
	UpdatedAt int64
}

// PortView is one downstream port and its source filter.
type PortView struct {
	GroupID string
	Port    int
	Mode    string
	Sources []string
	State   string
	Epoch   uint64
	SeenAt  int64
}

// ForwardView is the outcome of one forwarding lookup. Compared is the number
// of port filters inspected and never exceeds MaxComparePerLookup.
type ForwardView struct {
	GroupID  string
	Source   string
	Ports    []int
	Compared int
	Filtered bool
}

// TableStats counts the activity of one filter table.
type TableStats struct {
	Groups     int
	Live       int
	Dormant    int
	Ports      int
	Forwarding int
	Pruned     int
	Reports    int64
	Blocks     int64
	Allows     int64
	Expired    int64
	Rejected   int64
	Compares   int64
}

// MulticastFilterTable tracks multicast groups, their upstream port, the
// source-specific filter of every downstream port and the aging clock that
// prunes silent memberships.
type MulticastFilterTable struct {
	cfg     FilterLimits
	mu      sync.Mutex
	epoch   uint64
	groups  map[string]*groupEntry
	byPort  map[int]map[string]bool
	querier int
	stats   TableStats
}

// groupEntry keeps one group and its downstream port filters.
type groupEntry struct {
	view  GroupView
	ports map[int]*PortView
}

// NewMulticastFilterTable builds an empty table at epoch one.
func NewMulticastFilterTable(cfg FilterLimits) *MulticastFilterTable {
	return &MulticastFilterTable{
		cfg:    cfg,
		epoch:  1,
		groups: make(map[string]*groupEntry),
		byPort: make(map[int]map[string]bool),
	}
}

// Rebind replaces the bounds of the filter table.
func (m *MulticastFilterTable) Rebind(cfg FilterLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the table was built with.
func (m *MulticastFilterTable) Limits() FilterLimits {
	return m.cfg
}

// Epoch reports the current multicast epoch.
func (m *MulticastFilterTable) Epoch() uint64 {
	return 0
}

// DeclareGroup registers one multicast group with its upstream port.
func (m *MulticastFilterTable) DeclareGroup(groupID string, upstream int, epoch uint64, now int64) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// WithdrawGroup forgets one group and every downstream filter under it.
func (m *MulticastFilterTable) WithdrawGroup(groupID string, epoch uint64) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// Report replaces the source filter of one downstream port.
func (m *MulticastFilterTable) Report(groupID string, port int, mode string, sources []string, epoch uint64, now int64) (PortView, error) {
	return PortView{}, errNotImplemented
}

// BlockSources adds sources to the blocked set of one downstream filter.
func (m *MulticastFilterTable) BlockSources(groupID string, port int, sources []string, epoch uint64, now int64) (PortView, error) {
	return PortView{}, errNotImplemented
}

// AllowSources removes sources from the blocked set of one downstream filter.
func (m *MulticastFilterTable) AllowSources(groupID string, port int, sources []string, epoch uint64, now int64) (PortView, error) {
	return PortView{}, errNotImplemented
}

// SetQuerier records the port that acts as the multicast querier.
func (m *MulticastFilterTable) SetQuerier(port int, epoch uint64, now int64) error {
	return errNotImplemented
}

// Querier reports the current querier port.
func (m *MulticastFilterTable) Querier() int {
	return 0
}

// Expire prunes downstream filters whose aging clock passed the idle window.
func (m *MulticastFilterTable) Expire(now int64) ([]PortView, error) {
	return nil, errNotImplemented
}

// AdvanceEpoch moves the multicast epoch strictly forward and returns the new
// value.
func (m *MulticastFilterTable) AdvanceEpoch() (uint64, error) {
	return 0, errNotImplemented
}

// Forward returns the downstream ports that admit one source under their
// filters.
func (m *MulticastFilterTable) Forward(groupID, source string) (ForwardView, error) {
	return ForwardView{}, errNotImplemented
}

// GroupOf returns the public view of one group.
func (m *MulticastFilterTable) GroupOf(groupID string) (GroupView, bool) {
	return GroupView{}, false
}

// Groups lists every declared group in identifier order.
func (m *MulticastFilterTable) Groups() []string {
	return nil
}

// PortStateOf returns one downstream port filter.
func (m *MulticastFilterTable) PortStateOf(groupID string, port int) (PortView, bool) {
	return PortView{}, false
}

// ModeOf reports the filter mode of one downstream port.
func (m *MulticastFilterTable) ModeOf(groupID string, port int) (string, bool) {
	return "", false
}

// SourcesOf lists the sources carried by one downstream filter.
func (m *MulticastFilterTable) SourcesOf(groupID string, port int) []string {
	return nil
}

// PortsOf lists the downstream ports of one group.
func (m *MulticastFilterTable) PortsOf(groupID string) []int {
	return nil
}

// GroupsOfPort lists the groups one port has reported for.
func (m *MulticastFilterTable) GroupsOfPort(port int) []string {
	return nil
}

// MemberCount reports how many downstream ports one group tracks.
func (m *MulticastFilterTable) MemberCount(groupID string) int {
	return 0
}

// ForwardingCount reports how many downstream ports are forwarding.
func (m *MulticastFilterTable) ForwardingCount(groupID string) int {
	return 0
}

// GroupCount reports how many groups are declared.
func (m *MulticastFilterTable) GroupCount() int {
	return 0
}

// Stats reports the counters of the table.
func (m *MulticastFilterTable) Stats() TableStats {
	return TableStats{}
}

// ValidateTable checks that the group table, the per-port reverse index and
// the forwarding state agree.
func (m *MulticastFilterTable) ValidateTable() error {
	return errNotImplemented
}

// ExportTable exports groups, filters, the querier and counters as an opaque
// archive.
func (m *MulticastFilterTable) ExportTable() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadTable replaces the whole table state with an archive.
func (m *MulticastFilterTable) LoadTable(data []byte) error {
	return errNotImplemented
}

// validFilterLimits reports whether the bounds are usable.
func validFilterLimits(cfg FilterLimits) bool {
	return cfg.MaxGroups > 0 &&
		cfg.MaxPortsPerGroup > 0 &&
		cfg.MaxSourcesPerPort > 0 &&
		cfg.MaxMemberships > 0 &&
		cfg.AgingWindow > 0 &&
		cfg.MaxComparePerLookup > 0
}

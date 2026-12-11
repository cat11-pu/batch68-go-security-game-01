package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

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
	byPort  map[int][]*membership
	querier int
	stats   TableStats

	memberships int
	forwarding  int
	liveGroups  int
	dormant     int
}

type filterMode uint8

const (
	filterInclude filterMode = iota + 1
	filterExclude
)

type portState uint8

const (
	stateJoining portState = iota + 1
	stateForwarding
)

// groupEntry keeps one group and its downstream port filters. ports is kept
// sorted by port, which makes a forwarding lookup deterministic and avoids
// sorting a map on the hot path.
type groupEntry struct {
	view  GroupView
	ports []*membership
}

// membership is the single source of truth for a group/port subscription.
type membership struct {
	group   *groupEntry
	port    int
	mode    filterMode
	sources []string
	state   portState
	epoch   uint64
	seenAt  int64

	reversePos int
}

// NewMulticastFilterTable builds an empty table at epoch one.
func NewMulticastFilterTable(cfg FilterLimits) *MulticastFilterTable {
	return &MulticastFilterTable{
		cfg:    cfg,
		epoch:  1,
		groups: make(map[string]*groupEntry),
		byPort: make(map[int][]*membership),
	}
}

// Rebind replaces the bounds of the filter table. A rebind that would make the
// existing table exceed its new bounds is rejected without changing anything.
func (m *MulticastFilterTable) Rebind(cfg FilterLimits) error {
	if !validFilterLimits(cfg) {
		return ErrInvalidArgument
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.groups) > cfg.MaxGroups || m.memberships > cfg.MaxMemberships {
		return ErrInvalidArgument
	}
	for _, entry := range m.groups {
		if len(entry.ports) > cfg.MaxPortsPerGroup {
			return ErrInvalidArgument
		}
		for _, member := range entry.ports {
			if len(member.sources) > cfg.MaxSourcesPerPort {
				return ErrInvalidArgument
			}
		}
	}
	m.cfg = cfg
	return nil
}

// Limits returns the bounds the table was built with.
func (m *MulticastFilterTable) Limits() FilterLimits {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// Epoch reports the current multicast epoch.
func (m *MulticastFilterTable) Epoch() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.epoch
}

// DeclareGroup registers one multicast group with its upstream port.
func (m *MulticastFilterTable) DeclareGroup(groupID string, upstream int, epoch uint64, now int64) (GroupView, error) {
	if groupID == "" || upstream < 0 {
		return GroupView{}, m.reject(ErrInvalidArgument)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if epoch != m.epoch {
		return GroupView{}, m.rejectLocked(ErrStaleEpoch)
	}
	if _, exists := m.groups[groupID]; exists {
		return GroupView{}, m.rejectLocked(ErrGroupExists)
	}
	if len(m.groups) >= m.cfg.MaxGroups {
		return GroupView{}, m.rejectLocked(ErrGroupCap)
	}
	entry := &groupEntry{view: GroupView{
		GroupID:   groupID,
		Upstream:  upstream,
		State:     GroupLive,
		Epoch:     m.epoch,
		UpdatedAt: now,
	}}
	m.groups[groupID] = entry
	m.liveGroups++
	return m.viewOfGroupLocked(entry), nil
}

// WithdrawGroup forgets one group and every downstream filter under it.
func (m *MulticastFilterTable) WithdrawGroup(groupID string, epoch uint64) (GroupView, error) {
	if groupID == "" {
		return GroupView{}, m.reject(ErrInvalidArgument)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if epoch != m.epoch {
		return GroupView{}, m.rejectLocked(ErrStaleEpoch)
	}
	entry, ok := m.groups[groupID]
	if !ok {
		return GroupView{}, m.rejectLocked(ErrGroupNotFound)
	}
	view := m.viewOfGroupLocked(entry)
	for _, member := range entry.ports {
		m.removeFromReverseLocked(member)
		if member.state == stateForwarding {
			m.forwarding--
		}
		m.memberships--
	}
	delete(m.groups, groupID)
	if entry.view.State == GroupLive {
		m.liveGroups--
	} else {
		m.dormant--
	}
	return view, nil
}

// Report replaces the source filter of one downstream port.
func (m *MulticastFilterTable) Report(groupID string, port int, mode string, sources []string, epoch uint64, now int64) (PortView, error) {
	parsedMode, err := parseMode(mode)
	if err != nil {
		return PortView{}, m.reject(err)
	}
	normalized, err := normalizeSources(sources)
	if err != nil {
		return PortView{}, m.reject(err)
	}
	if groupID == "" || port < 0 {
		return PortView{}, m.reject(ErrInvalidArgument)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if epoch != m.epoch {
		return PortView{}, m.rejectLocked(ErrStaleEpoch)
	}
	entry, ok := m.groups[groupID]
	if !ok {
		return PortView{}, m.rejectLocked(ErrGroupNotFound)
	}
	if port == entry.view.Upstream {
		return PortView{}, m.rejectLocked(ErrUpstreamReport)
	}
	if len(normalized) > m.cfg.MaxSourcesPerPort {
		return PortView{}, m.rejectLocked(ErrSourceCap)
	}

	index, found := findPort(entry.ports, port)
	if found {
		member := entry.ports[index]
		if member.state != stateForwarding {
			m.forwarding++
		}
		member.mode = parsedMode
		member.sources = normalized
		member.state = stateForwarding
		member.epoch = m.epoch
		member.seenAt = now
	} else {
		if len(entry.ports) >= m.cfg.MaxPortsPerGroup {
			return PortView{}, m.rejectLocked(ErrPortCap)
		}
		if m.memberships >= m.cfg.MaxMemberships {
			return PortView{}, m.rejectLocked(ErrMembershipCap)
		}
		member := &membership{
			group:   entry,
			port:    port,
			mode:    parsedMode,
			sources: normalized,
			state:   stateForwarding,
			epoch:   m.epoch,
			seenAt:  now,
		}
		entry.ports = insertPort(entry.ports, index, member)
		m.byPort[port] = append(m.byPort[port], member)
		member.reversePos = len(m.byPort[port]) - 1
		m.memberships++
		m.forwarding++
	}
	entry.view.Ports = len(entry.ports)
	entry.view.Epoch = m.epoch
	entry.view.UpdatedAt = now
	m.activateGroupLocked(entry)
	m.stats.Reports++
	return m.viewOfPortLocked(entry.ports[index]), nil
}

// BlockSources adds sources to the blocked set of one downstream filter.
func (m *MulticastFilterTable) BlockSources(groupID string, port int, sources []string, epoch uint64, now int64) (PortView, error) {
	return m.changeSources(groupID, port, sources, epoch, now, true)
}

// AllowSources removes sources from the blocked set of one downstream filter.
func (m *MulticastFilterTable) AllowSources(groupID string, port int, sources []string, epoch uint64, now int64) (PortView, error) {
	return m.changeSources(groupID, port, sources, epoch, now, false)
}

func (m *MulticastFilterTable) changeSources(groupID string, port int, sources []string, epoch uint64, now int64, block bool) (PortView, error) {
	changes, err := normalizeSources(sources)
	if err != nil {
		return PortView{}, m.reject(err)
	}
	if groupID == "" || port < 0 {
		return PortView{}, m.reject(ErrInvalidArgument)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if epoch != m.epoch {
		return PortView{}, m.rejectLocked(ErrStaleEpoch)
	}
	entry, ok := m.groups[groupID]
	if !ok {
		return PortView{}, m.rejectLocked(ErrGroupNotFound)
	}
	if port == entry.view.Upstream {
		return PortView{}, m.rejectLocked(ErrUpstreamReport)
	}
	index, found := findPort(entry.ports, port)
	if !found {
		return PortView{}, m.rejectLocked(ErrInvalidArgument)
	}
	member := entry.ports[index]

	var next []string
	adding := (member.mode == filterInclude && !block) || (member.mode == filterExclude && block)
	if adding {
		next = unionSources(member.sources, changes)
		if len(next) > m.cfg.MaxSourcesPerPort {
			return PortView{}, m.rejectLocked(ErrSourceCap)
		}
	} else {
		next = subtractSources(member.sources, changes)
	}

	member.sources = next
	member.epoch = m.epoch
	member.seenAt = now
	if member.state != stateForwarding {
		m.forwarding++
	}
	member.state = stateForwarding
	entry.view.Epoch = m.epoch
	entry.view.UpdatedAt = now
	m.activateGroupLocked(entry)
	if block {
		m.stats.Blocks++
	} else {
		m.stats.Allows++
	}
	return m.viewOfPortLocked(member), nil
}

// SetQuerier records the port that acts as the multicast querier.
func (m *MulticastFilterTable) SetQuerier(port int, epoch uint64, now int64) error {
	if port < 0 {
		return m.reject(ErrInvalidArgument)
	}
	_ = now
	m.mu.Lock()
	defer m.mu.Unlock()
	if epoch != m.epoch {
		return m.rejectLocked(ErrStaleEpoch)
	}
	m.querier = port
	return nil
}

// Querier reports the current querier port.
func (m *MulticastFilterTable) Querier() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.querier
}

// Expire prunes downstream filters whose aging clock passed the idle window.
func (m *MulticastFilterTable) Expire(now int64) ([]PortView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	type prunedMembership struct {
		group  *groupEntry
		member *membership
	}
	var detached []prunedMembership
	for _, entry := range m.groups {
		kept := entry.ports[:0]
		prunedHere := 0
		for _, member := range entry.ports {
			if now > member.seenAt && now-member.seenAt > m.cfg.AgingWindow {
				detached = append(detached, prunedMembership{group: entry, member: member})
				if member.state == stateForwarding {
					m.forwarding--
				}
				m.memberships--
				prunedHere++
				continue
			}
			kept = append(kept, member)
		}
		for i := len(kept); i < len(entry.ports); i++ {
			entry.ports[i] = nil
		}
		entry.ports = kept
		entry.view.Ports = len(entry.ports)
		if len(entry.ports) == 0 {
			m.dormantifyLocked(entry, now)
		} else if prunedHere > 0 {
			entry.view.UpdatedAt = now
		}
	}

	if len(detached) > 0 {
		if len(detached) > 256 {
			m.rebuildReverseLocked()
		} else {
			for _, item := range detached {
				m.removeFromReverseLocked(item.member)
			}
		}
		m.stats.Expired += int64(len(detached))
		m.stats.Pruned += len(detached)
	}

	pruned := make([]PortView, 0, len(detached))
	for _, item := range detached {
		view := m.viewOfPortLocked(item.member)
		view.State = PortPruned
		pruned = append(pruned, view)
	}
	sort.Slice(pruned, func(i, j int) bool {
		if pruned[i].GroupID == pruned[j].GroupID {
			return pruned[i].Port < pruned[j].Port
		}
		return pruned[i].GroupID < pruned[j].GroupID
	})
	return pruned, nil
}

// AdvanceEpoch moves the multicast epoch strictly forward and returns the new
// value.
func (m *MulticastFilterTable) AdvanceEpoch() (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.epoch == ^uint64(0) {
		return 0, m.rejectLocked(ErrInvalidArgument)
	}
	m.epoch++
	return m.epoch, nil
}

// Forward returns the downstream ports that admit one source under their
// filters.
func (m *MulticastFilterTable) Forward(groupID, source string) (ForwardView, error) {
	if groupID == "" || source == "" {
		return ForwardView{}, ErrInvalidArgument
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.groups[groupID]
	if !ok {
		return ForwardView{}, ErrGroupNotFound
	}
	view := ForwardView{GroupID: groupID, Source: source, Ports: make([]int, 0)}
	limit := m.cfg.MaxComparePerLookup
	blocked := false
	for _, member := range entry.ports {
		if view.Compared >= limit {
			break
		}
		view.Compared++
		if member.state != stateForwarding {
			continue
		}
		admit := member.mode == filterInclude && hasSource(member.sources, source)
		if member.mode == filterExclude {
			admit = !hasSource(member.sources, source)
			blocked = blocked || !admit
		}
		if admit {
			view.Ports = append(view.Ports, member.port)
		}
	}
	view.Filtered = blocked || (view.Compared > 0 && len(view.Ports) == 0)
	m.stats.Compares += int64(view.Compared)
	return view, nil
}

// GroupOf returns the public view of one group.
func (m *MulticastFilterTable) GroupOf(groupID string) (GroupView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.groups[groupID]
	if !ok {
		return GroupView{}, false
	}
	return m.viewOfGroupLocked(entry), true
}

// Groups lists every declared group in identifier order.
func (m *MulticastFilterTable) Groups() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	groups := make([]string, 0, len(m.groups))
	for groupID := range m.groups {
		groups = append(groups, groupID)
	}
	sort.Strings(groups)
	return groups
}

// PortStateOf returns one downstream port filter.
func (m *MulticastFilterTable) PortStateOf(groupID string, port int) (PortView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.groups[groupID]
	if !ok {
		return PortView{}, false
	}
	index, ok := findPort(entry.ports, port)
	if !ok {
		return PortView{}, false
	}
	return m.viewOfPortLocked(entry.ports[index]), true
}

// ModeOf reports the filter mode of one downstream port.
func (m *MulticastFilterTable) ModeOf(groupID string, port int) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.groups[groupID]
	if !ok {
		return "", false
	}
	index, ok := findPort(entry.ports, port)
	if !ok {
		return "", false
	}
	return entry.ports[index].mode.String(), true
}

// SourcesOf lists the sources carried by one downstream filter.
func (m *MulticastFilterTable) SourcesOf(groupID string, port int) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.groups[groupID]
	if !ok {
		return nil
	}
	index, ok := findPort(entry.ports, port)
	if !ok {
		return nil
	}
	return cloneSources(entry.ports[index].sources)
}

// PortsOf lists the downstream ports of one group.
func (m *MulticastFilterTable) PortsOf(groupID string) []int {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.groups[groupID]
	if !ok {
		return nil
	}
	ports := make([]int, 0, len(entry.ports))
	for _, member := range entry.ports {
		ports = append(ports, member.port)
	}
	return ports
}

// GroupsOfPort lists the groups one port has reported for.
func (m *MulticastFilterTable) GroupsOfPort(port int) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	members := m.byPort[port]
	groups := make([]string, 0, len(members))
	for _, member := range members {
		groups = append(groups, member.group.view.GroupID)
	}
	sort.Strings(groups)
	return groups
}

// MemberCount reports how many downstream ports one group tracks.
func (m *MulticastFilterTable) MemberCount(groupID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.groups[groupID]
	if !ok {
		return 0
	}
	return len(entry.ports)
}

// ForwardingCount reports how many downstream ports are forwarding.
func (m *MulticastFilterTable) ForwardingCount(groupID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.groups[groupID]
	if !ok {
		return 0
	}
	count := 0
	for _, member := range entry.ports {
		if member.state == stateForwarding {
			count++
		}
	}
	return count
}

// GroupCount reports how many groups are declared.
func (m *MulticastFilterTable) GroupCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.groups)
}

// Stats reports the counters of the table.
func (m *MulticastFilterTable) Stats() TableStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	stats := m.stats
	stats.Groups = len(m.groups)
	stats.Live = m.liveGroups
	stats.Dormant = m.dormant
	stats.Ports = m.memberships
	stats.Forwarding = m.forwarding
	return stats
}

// ValidateTable checks that the group table, the per-port reverse index and
// the forwarding state agree.
func (m *MulticastFilterTable) ValidateTable() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.validateLocked()
}

// ExportTable exports groups, filters, the querier and counters as an opaque
// archive.
func (m *MulticastFilterTable) ExportTable() ([]byte, error) {
	m.mu.Lock()
	archive := tableArchive{
		Magic:   archiveMagic,
		Version: archiveVersion,
		Limits:  m.cfg,
		Epoch:   m.epoch,
		Querier: m.querier,
		Stats: TableStats{
			Groups:     len(m.groups),
			Live:       m.liveGroups,
			Dormant:    m.dormant,
			Ports:      m.memberships,
			Forwarding: m.forwarding,
			Pruned:     m.stats.Pruned,
			Reports:    m.stats.Reports,
			Blocks:     m.stats.Blocks,
			Allows:     m.stats.Allows,
			Expired:    m.stats.Expired,
			Rejected:   m.stats.Rejected,
			Compares:   m.stats.Compares,
		},
		Groups: make([]archiveGroup, 0, len(m.groups)),
	}
	groupIDs := make([]string, 0, len(m.groups))
	for groupID := range m.groups {
		groupIDs = append(groupIDs, groupID)
	}
	sort.Strings(groupIDs)
	for _, groupID := range groupIDs {
		entry := m.groups[groupID]
		group := archiveGroup{
			ID:        entry.view.GroupID,
			Upstream:  entry.view.Upstream,
			State:     entry.view.State,
			Epoch:     entry.view.Epoch,
			UpdatedAt: entry.view.UpdatedAt,
			Ports:     make([]archivePort, 0, len(entry.ports)),
		}
		for _, member := range entry.ports {
			group.Ports = append(group.Ports, archivePort{
				Port:    member.port,
				Mode:    member.mode.String(),
				Sources: cloneSources(member.sources),
				State:   member.state.String(),
				Epoch:   member.epoch,
				SeenAt:  member.seenAt,
			})
		}
		archive.Groups = append(archive.Groups, group)
	}
	m.mu.Unlock()
	return sealArchive(archive)
}

// LoadTable replaces the whole table state with an archive.
func (m *MulticastFilterTable) LoadTable(data []byte) error {
	archive, err := decodeArchive(data)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg := m.cfg
	if !validFilterLimits(cfg) {
		if !validFilterLimits(archive.Limits) {
			return badTable("no usable filter limits")
		}
		cfg = archive.Limits
	}
	next, err := buildTableFromArchive(cfg, archive)
	if err != nil {
		return err
	}
	m.cfg = next.cfg
	m.epoch = next.epoch
	m.groups = next.groups
	m.byPort = next.byPort
	m.querier = next.querier
	m.stats = next.stats
	m.memberships = next.memberships
	m.forwarding = next.forwarding
	m.liveGroups = next.liveGroups
	m.dormant = next.dormant
	return nil
}

func (m *MulticastFilterTable) rejectLocked(err error) error {
	m.stats.Rejected++
	return err
}

func (m *MulticastFilterTable) reject(err error) error {
	m.mu.Lock()
	m.stats.Rejected++
	m.mu.Unlock()
	return err
}

func (m *MulticastFilterTable) viewOfGroupLocked(entry *groupEntry) GroupView {
	view := entry.view
	view.Ports = len(entry.ports)
	return view
}

func (m *MulticastFilterTable) viewOfPortLocked(member *membership) PortView {
	return PortView{
		GroupID: member.group.view.GroupID,
		Port:    member.port,
		Mode:    member.mode.String(),
		Sources: cloneSources(member.sources),
		State:   member.state.String(),
		Epoch:   member.epoch,
		SeenAt:  member.seenAt,
	}
}

func (m *MulticastFilterTable) activateGroupLocked(entry *groupEntry) {
	if entry.view.State == GroupDormant {
		entry.view.State = GroupLive
		m.dormant--
		m.liveGroups++
	}
}

func (m *MulticastFilterTable) dormantifyLocked(entry *groupEntry, now int64) {
	entry.view.Ports = 0
	if entry.view.State == GroupLive {
		entry.view.State = GroupDormant
		m.liveGroups--
		m.dormant++
		entry.view.UpdatedAt = now
	}
}

func (m *MulticastFilterTable) removeFromReverseLocked(member *membership) {
	list := m.byPort[member.port]
	position := member.reversePos
	if position < 0 || position >= len(list) || list[position] != member {
		position = -1
		for i, candidate := range list {
			if candidate == member {
				position = i
				break
			}
		}
	}
	if position < 0 {
		return
	}
	last := len(list) - 1
	if position != last {
		moved := list[last]
		list[position] = moved
		moved.reversePos = position
	}
	list[last] = nil
	if last == 0 {
		delete(m.byPort, member.port)
	} else {
		m.byPort[member.port] = list[:last]
	}
}

func (m *MulticastFilterTable) rebuildReverseLocked() {
	reverse := make(map[int][]*membership, m.memberships)
	for _, entry := range m.groups {
		for _, member := range entry.ports {
			member.reversePos = len(reverse[member.port])
			reverse[member.port] = append(reverse[member.port], member)
		}
	}
	m.byPort = reverse
}

func (m *MulticastFilterTable) validateLocked() error {
	if m.liveGroups+m.dormant != len(m.groups) {
		return badTable("group state counters disagree")
	}
	if m.forwarding > m.memberships {
		return badTable("forwarding counter exceeds membership count")
	}
	actualMemberships := 0
	actualForwarding := 0
	seen := make(map[*membership]bool, m.memberships)
	for groupID, entry := range m.groups {
		if entry.view.GroupID != groupID || entry.view.Upstream < 0 {
			return badTable("invalid group %q", groupID)
		}
		if entry.view.State != GroupLive && entry.view.State != GroupDormant {
			return badTable("invalid group state for %q", groupID)
		}
		if entry.view.Epoch == 0 || entry.view.Epoch > m.epoch {
			return badTable("invalid group epoch for %q", groupID)
		}
		if entry.view.Ports != len(entry.ports) {
			return badTable("group port count disagrees for %q", groupID)
		}
		if entry.view.State == GroupDormant && len(entry.ports) != 0 {
			return badTable("dormant group %q still has ports", groupID)
		}
		lastPort := -1
		for _, member := range entry.ports {
			if member == nil || member.group != entry {
				return badTable("invalid membership for %q", groupID)
			}
			if member.port <= lastPort {
				return badTable("group %q ports are not unique and ordered", groupID)
			}
			lastPort = member.port
			if member.port == entry.view.Upstream {
				return badTable("upstream port also present in group %q", groupID)
			}
			if member.mode != filterInclude && member.mode != filterExclude {
				return badTable("invalid filter mode for %q/%d", groupID, member.port)
			}
			if member.state != stateJoining && member.state != stateForwarding {
				return badTable("invalid port state for %q/%d", groupID, member.port)
			}
			if member.epoch == 0 || member.epoch > m.epoch {
				return badTable("invalid membership epoch for %q/%d", groupID, member.port)
			}
			if !sourcesValid(member.sources) {
				return badTable("invalid source set for %q/%d", groupID, member.port)
			}
			seen[member] = true
			actualMemberships++
			if member.state == stateForwarding {
				actualForwarding++
			}
		}
	}
	if actualMemberships != m.memberships || actualForwarding != m.forwarding {
		return badTable("membership counters disagree")
	}
	reverseCount := 0
	for port, members := range m.byPort {
		for _, member := range members {
			if member == nil || member.port != port || !seen[member] {
				return badTable("reverse index contains an unknown membership for port %d", port)
			}
			if member.reversePos < 0 || member.reversePos >= len(members) || members[member.reversePos] != member {
				return badTable("reverse index position disagrees for port %d", port)
			}
			reverseCount++
		}
	}
	if reverseCount != actualMemberships {
		return badTable("reverse index count disagrees")
	}
	return nil
}

func parseMode(mode string) (filterMode, error) {
	switch mode {
	case ModeInclude:
		return filterInclude, nil
	case ModeExclude:
		return filterExclude, nil
	default:
		return 0, ErrUnknownMode
	}
}

func (mode filterMode) String() string {
	switch mode {
	case filterInclude:
		return ModeInclude
	case filterExclude:
		return ModeExclude
	default:
		return ""
	}
}

func (state portState) String() string {
	switch state {
	case stateJoining:
		return PortJoining
	case stateForwarding:
		return PortForwarding
	default:
		return ""
	}
}

func normalizeSources(sources []string) ([]string, error) {
	if len(sources) == 0 {
		return []string{}, nil
	}
	out := append([]string(nil), sources...)
	for _, source := range out {
		if source == "" {
			return nil, ErrInvalidArgument
		}
	}
	sort.Strings(out)
	deduped := out[:0]
	for _, source := range out {
		if len(deduped) == 0 || deduped[len(deduped)-1] != source {
			deduped = append(deduped, source)
		}
	}
	return deduped, nil
}

func cloneSources(sources []string) []string {
	out := make([]string, len(sources))
	copy(out, sources)
	return out
}

func sourcesValid(sources []string) bool {
	if len(sources) == 0 {
		return true
	}
	for i, source := range sources {
		if source == "" {
			return false
		}
		if i > 0 && sources[i-1] >= source {
			return false
		}
	}
	return true
}

func hasSource(sources []string, source string) bool {
	index := sort.SearchStrings(sources, source)
	return index < len(sources) && sources[index] == source
}

func unionSources(left, right []string) []string {
	if len(right) == 0 {
		return cloneSources(left)
	}
	out := make([]string, 0, len(left)+len(right))
	out = append(out, left...)
	out = append(out, right...)
	sort.Strings(out)
	deduped := out[:0]
	for _, source := range out {
		if len(deduped) == 0 || deduped[len(deduped)-1] != source {
			deduped = append(deduped, source)
		}
	}
	return deduped
}

func subtractSources(base, remove []string) []string {
	if len(remove) == 0 {
		return cloneSources(base)
	}
	out := make([]string, 0, len(base))
	for _, source := range base {
		if !hasSource(remove, source) {
			out = append(out, source)
		}
	}
	return out
}

func findPort(ports []*membership, port int) (int, bool) {
	index := sort.Search(len(ports), func(i int) bool {
		return ports[i].port >= port
	})
	return index, index < len(ports) && ports[index].port == port
}

func insertPort(ports []*membership, index int, member *membership) []*membership {
	ports = append(ports, nil)
	copy(ports[index+1:], ports[index:])
	ports[index] = member
	return ports
}

const archiveMagic = "gsb/multicast-filter-table"
const archiveVersion = 1

type tableArchive struct {
	Magic    string         `json:"magic"`
	Version  int            `json:"version"`
	Limits   FilterLimits   `json:"limits"`
	Epoch    uint64         `json:"epoch"`
	Querier  int            `json:"querier"`
	Stats    TableStats     `json:"stats"`
	Groups   []archiveGroup `json:"groups"`
	Checksum string         `json:"checksum"`
}

type archiveGroup struct {
	ID        string        `json:"id"`
	Upstream  int           `json:"upstream"`
	State     string        `json:"state"`
	Epoch     uint64        `json:"epoch"`
	UpdatedAt int64         `json:"updated_at"`
	Ports     []archivePort `json:"ports"`
}

type archivePort struct {
	Port    int      `json:"port"`
	Mode    string   `json:"mode"`
	Sources []string `json:"sources"`
	State   string   `json:"state"`
	Epoch   uint64   `json:"epoch"`
	SeenAt  int64    `json:"seen_at"`
}

func decodeArchive(data []byte) (*tableArchive, error) {
	if len(data) == 0 {
		return nil, badTable("empty archive")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var archive tableArchive
	if err := decoder.Decode(&archive); err != nil {
		return nil, badTable("cannot decode archive: %v", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, badTable("trailing archive data")
	}
	if archive.Magic != archiveMagic || archive.Version != archiveVersion {
		return nil, badTable("unknown archive format")
	}
	if !archiveChecksumValid(&archive) {
		return nil, badTable("archive checksum mismatch")
	}
	return &archive, nil
}

func sealArchive(archive tableArchive) ([]byte, error) {
	archive.Checksum = ""
	payload, err := json.Marshal(archive)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	archive.Checksum = hex.EncodeToString(sum[:])
	return json.Marshal(archive)
}

func archiveChecksumValid(archive *tableArchive) bool {
	if archive.Checksum == "" {
		return false
	}
	expected := archive.Checksum
	archive.Checksum = ""
	payload, err := json.Marshal(archive)
	archive.Checksum = expected
	if err != nil {
		return false
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]) == expected
}

func buildTableFromArchive(cfg FilterLimits, archive *tableArchive) (*MulticastFilterTable, error) {
	if archive.Epoch == 0 {
		return nil, badTable("invalid epoch")
	}
	if archive.Querier < 0 {
		return nil, badTable("invalid querier")
	}
	if !statsCountersValid(archive.Stats) {
		return nil, badTable("invalid counters")
	}
	if len(archive.Groups) > cfg.MaxGroups {
		return nil, badTable("group capacity exceeded")
	}
	next := &MulticastFilterTable{
		cfg:     cfg,
		epoch:   archive.Epoch,
		groups:  make(map[string]*groupEntry, len(archive.Groups)),
		byPort:  make(map[int][]*membership),
		querier: archive.Querier,
		stats:   archive.Stats,
	}
	archivePorts := 0
	archiveForwarding := 0
	archiveLive := 0
	archiveDormant := 0
	for _, group := range archive.Groups {
		if group.ID == "" || group.Upstream < 0 {
			return nil, badTable("invalid group")
		}
		if _, exists := next.groups[group.ID]; exists {
			return nil, badTable("duplicate group %q", group.ID)
		}
		if group.State != GroupLive && group.State != GroupDormant {
			return nil, badTable("invalid group state for %q", group.ID)
		}
		if group.Epoch == 0 || group.Epoch > archive.Epoch {
			return nil, badTable("invalid group epoch for %q", group.ID)
		}
		if len(group.Ports) > cfg.MaxPortsPerGroup {
			return nil, badTable("port capacity exceeded for %q", group.ID)
		}
		if group.State == GroupDormant && len(group.Ports) > 0 {
			return nil, badTable("dormant group %q has ports", group.ID)
		}
		entry := &groupEntry{view: GroupView{
			GroupID:   group.ID,
			Upstream:  group.Upstream,
			State:     group.State,
			Epoch:     group.Epoch,
			UpdatedAt: group.UpdatedAt,
		}}
		ports := make(map[int]bool, len(group.Ports))
		for _, port := range group.Ports {
			if port.Port < 0 || port.Port == group.Upstream || ports[port.Port] {
				return nil, badTable("invalid port in group %q", group.ID)
			}
			ports[port.Port] = true
			mode, err := parseMode(port.Mode)
			if err != nil {
				return nil, badTable("invalid mode in group %q", group.ID)
			}
			if port.State != PortForwarding && port.State != PortJoining {
				return nil, badTable("invalid port state in group %q", group.ID)
			}
			if port.Epoch == 0 || port.Epoch > archive.Epoch {
				return nil, badTable("invalid membership epoch in group %q", group.ID)
			}
			sources, err := normalizeSources(port.Sources)
			if err != nil || !sameSources(sources, port.Sources) {
				return nil, badTable("invalid sources in group %q", group.ID)
			}
			if len(sources) > cfg.MaxSourcesPerPort {
				return nil, badTable("source capacity exceeded in group %q", group.ID)
			}
			member := &membership{
				group:   entry,
				port:    port.Port,
				mode:    mode,
				sources: sources,
				state:   stateForwarding,
				epoch:   port.Epoch,
				seenAt:  port.SeenAt,
			}
			if port.State == PortJoining {
				member.state = stateJoining
			}
			entry.ports = append(entry.ports, member)
			archivePorts++
			if member.state == stateForwarding {
				archiveForwarding++
			}
		}
		sort.Slice(entry.ports, func(i, j int) bool {
			return entry.ports[i].port < entry.ports[j].port
		})
		entry.view.Ports = len(entry.ports)
		if entry.view.State == GroupLive {
			archiveLive++
		} else {
			archiveDormant++
		}
		next.groups[group.ID] = entry
	}
	if archivePorts > cfg.MaxMemberships || archivePorts != archive.Stats.Ports {
		return nil, badTable("membership capacity or count mismatch")
	}
	if archiveLive != archive.Stats.Live || archiveDormant != archive.Stats.Dormant ||
		len(archive.Groups) != archive.Stats.Groups || archiveForwarding != archive.Stats.Forwarding {
		return nil, badTable("archive counters disagree with state")
	}
	next.memberships = archivePorts
	next.forwarding = archiveForwarding
	next.liveGroups = archiveLive
	next.dormant = archiveDormant
	next.rebuildReverseLocked()
	return next, nil
}

func sameSources(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func statsCountersValid(stats TableStats) bool {
	return stats.Groups >= 0 && stats.Live >= 0 && stats.Dormant >= 0 &&
		stats.Ports >= 0 && stats.Forwarding >= 0 && stats.Pruned >= 0 &&
		stats.Reports >= 0 && stats.Blocks >= 0 && stats.Allows >= 0 &&
		stats.Expired >= 0 && stats.Rejected >= 0 && stats.Compares >= 0
}

func badTable(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadTable, fmt.Sprintf(format, args...))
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

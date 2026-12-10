package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the Matter fabric access-control ledger.
var (
	ErrConfig          = errors.New("invalid fabric config")
	ErrArgument        = errors.New("invalid fabric argument")
	ErrUnknownFabric   = errors.New("unknown fabric")
	ErrDuplicateFabric = errors.New("fabric already commissioned")
	ErrFabricLimit     = errors.New("fabric table full")
	ErrACLLimit        = errors.New("acl table full")
	ErrSubjectLimit    = errors.New("subject table full")
	ErrClusterLimit    = errors.New("cluster table full")
	ErrUnknownACL      = errors.New("unknown acl entry")
	ErrStaleRevision   = errors.New("stale fabric revision")
	ErrUnknownTicket   = errors.New("unknown removal ticket")
	ErrDuplicateTicket = errors.New("fabric already has a pending removal")
	ErrTicketClosed    = errors.New("removal ticket already closed")
	ErrSnapshot        = errors.New("malformed fabric snapshot")
	ErrInvariant       = errors.New("fabric ledger invariant violated")
)

// Config bounds one fabric access-control ledger. Every bound must be positive.
type Config struct {
	MaxFabrics      int // fabrics that may be commissioned at once
	MaxACLPerFabric int // access-control entries one fabric may hold
	MaxSubjects     int // distinct subjects that may hold entries
	MaxClusters     int // distinct clusters that may be named by entries
	MaxScan         int // entries one operation may inspect
}

// FabricView reports one commissioned fabric.
type FabricView struct {
	Fabric        string
	Node          string
	Vendor        int32
	ACLs          int
	GroupKeyEpoch int32
	Revision      uint64
}

// ACLView reports one access-control entry of one fabric.
type ACLView struct {
	Fabric   string
	Subject  string
	Cluster  string
	Allow    bool
	AuthMode int32
	Revision uint64
}

// Decision is the outcome of one access arbitration.
type Decision struct {
	Fabric     string
	Subject    string
	Cluster    string
	Allow      bool
	AuthMode   int32
	Cached     bool
	Revision   uint64
	Scanned    int
	Generation uint64
}

// ACLReceipt is the outcome of one accepted entry removal.
type ACLReceipt struct {
	Fabric     string
	Subject    string
	Cluster    string
	Removed    bool
	ACLs       int
	Scanned    int
	Revision   uint64
	Generation uint64
}

// GroupKeyReceipt is the outcome of one accepted group-key rotation.
type GroupKeyReceipt struct {
	Fabric      string
	Epoch       int32
	Invalidated int
	Scanned     int
	Revision    uint64
	Generation  uint64
}

// RemovalTicket is one open fabric-removal ceremony.
type RemovalTicket struct {
	Ticket   string
	Fabric   string
	ACLs     int
	Revision uint64
}

// RemovalReport describes one confirmed fabric removal.
type RemovalReport struct {
	Fabric      string
	Ticket      string
	ACLs        int
	Subjects    int
	Clusters    int
	Invalidated int
	Scanned     int
	Generation  uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Fabrics   int
	ACLs      int
	Subjects  int
	Clusters  int
	Decisions int
	Pending   int
	Revision  uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Commissioned int64
	Removals     int64
	ACLSets      int64
	ACLRemovals  int64
	Rotations    int64
	Decisions    int64
	CacheHits    int64
	Tickets      int64
	Aborts       int64
	Rejected     int64
	Restores     int64
	Scanned      int
	Fabrics      int
	ACLs         int
	Subjects     int
	Clusters     int
	Revision     uint64
}

// aclRow is one access-control entry held by one fabric.
type aclRow struct {
	fabric   string
	subject  string
	cluster  string
	allow    bool
	authMode int32
	revision uint64
}

// fabricRow keeps one commissioned fabric and its entries.
type fabricRow struct {
	fabric     string
	node       string
	vendor     int32
	groupEpoch int32
	revision   uint64
	acl        map[string]*aclRow
}

// decisionKey identifies one cached access decision.
type decisionKey struct {
	fabric  string
	subject string
	cluster string
}

// cachedDecision is one arbitrated access decision together with the fabric
// revision and group-key epoch it was computed from.
type cachedDecision struct {
	allow    bool
	authMode int32
	revision uint64
	epoch    int32
}

// removalRow is one fabric-removal ceremony.
type removalRow struct {
	ticket   string
	fabric   string
	acls     int
	revision uint64
	open     bool
}

// MatterFabricACL arbitrates the fabric table and the access-decision cache.
// The fabric side keeps commissioned fabrics, their group-key epoch and their
// access-control entries plus the subject and cluster reverse listings; the
// decision side keeps arbitrated decisions and the removal ceremonies. Both
// sides share one fabric cap, one subject cap, one cluster cap, one revision
// and one set of counters.
type MatterFabricACL struct {
	cfg Config

	mu         sync.Mutex
	generation uint64
	fabrics    map[string]*fabricRow
	byCluster  map[string]map[string]struct{}
	bySubject  map[string]map[string]struct{}
	members    map[string]int
	cache      map[decisionKey]cachedDecision
	tickets    map[string]*removalRow
	pending    map[string]string
	nextTicket uint64
	lastAccess Decision
	lastRemove RemovalReport
	stats      Stats
}

// NewMatterFabricACL builds an empty ledger with the given bounds.
func NewMatterFabricACL(cfg Config) *MatterFabricACL {
	return &MatterFabricACL{
		cfg:       cfg,
		fabrics:   make(map[string]*fabricRow),
		byCluster: make(map[string]map[string]struct{}),
		bySubject: make(map[string]map[string]struct{}),
		members:   make(map[string]int),
		cache:     make(map[decisionKey]cachedDecision),
		tickets:   make(map[string]*removalRow),
		pending:   make(map[string]string),
	}
}

// Config returns the bounds the ledger was built with.
func (m *MatterFabricACL) Config() Config {
	return m.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the fabrics, entries, subjects or clusters
// the ledger already holds. A rejected configuration leaves the previous bounds
// untouched.
func (m *MatterFabricACL) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole ledger.
func (m *MatterFabricACL) Generation() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.generation
}

// FabricCount reports how many fabrics are commissioned.
func (m *MatterFabricACL) FabricCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.fabrics)
}

// Fabrics lists the commissioned fabrics in ascending identifier order.
func (m *MatterFabricACL) Fabrics() []FabricView {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.fabrics))
	for id := range m.fabrics {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]FabricView, 0, len(ids))
	for _, id := range ids {
		views = append(views, m.fabricView(m.fabrics[id]))
	}
	return views
}

// Fabric reports one commissioned fabric. The view's Revision is the current
// fabric revision.
func (m *MatterFabricACL) Fabric(fabricID string) (FabricView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.fabrics[fabricID]
	if !ok {
		return FabricView{}, false
	}
	return m.fabricView(row), true
}

// ACL reports one access-control entry. The view's Revision is the fabric
// revision produced by the write that installed the entry.
func (m *MatterFabricACL) ACL(fabricID, subject, cluster string) (ACLView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.fabrics[fabricID]
	if !ok {
		return ACLView{}, false
	}
	entry, ok := row.acl[aclKey(subject, cluster)]
	if !ok {
		return ACLView{}, false
	}
	return m.aclView(entry), true
}

// ACLs lists the access-control entries of one fabric ordered by subject and
// cluster. Every view carries the revision produced by the write that installed
// the entry.
func (m *MatterFabricACL) ACLs(fabricID string) []ACLView {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.fabrics[fabricID]
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(row.acl))
	for key := range row.acl {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	views := make([]ACLView, 0, len(keys))
	for _, key := range keys {
		views = append(views, m.aclView(row.acl[key]))
	}
	return views
}

// ACLCount reports how many access-control entries one fabric holds.
func (m *MatterFabricACL) ACLCount(fabricID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.fabrics[fabricID]
	if !ok {
		return 0
	}
	return len(row.acl)
}

// GroupKeyEpoch reports the group-key epoch one fabric currently uses.
func (m *MatterFabricACL) GroupKeyEpoch(fabricID string) (int32, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.fabrics[fabricID]
	if !ok {
		return 0, false
	}
	return row.groupEpoch, true
}

// SubjectsForCluster lists, in ascending identifier order, the subjects with an
// entry on one cluster.
func (m *MatterFabricACL) SubjectsForCluster(cluster string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return sortedSet(m.byCluster[cluster])
}

// FabricsForSubject lists, in ascending identifier order, the fabrics that hold
// an entry for one subject.
func (m *MatterFabricACL) FabricsForSubject(subject string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return sortedSet(m.bySubject[subject])
}

// ClusterMemberCount reports how many subjects have an entry on one cluster.
func (m *MatterFabricACL) ClusterMemberCount(cluster string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.members[cluster]
}

// PendingRemoval reports the open removal ticket of one fabric.
func (m *MatterFabricACL) PendingRemoval(fabricID string) (RemovalTicket, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ticketID, ok := m.pending[fabricID]
	if !ok {
		return RemovalTicket{}, false
	}
	row, ok := m.tickets[ticketID]
	if !ok || !row.open {
		return RemovalTicket{}, false
	}
	return RemovalTicket{Ticket: row.ticket, Fabric: row.fabric, ACLs: row.acls, Revision: row.revision}, true
}

// AddFabric commissions one fabric. The identifier and the node certificate
// identifier must be non-empty, the vendor must be positive, and the fabric
// table must still have room. A newly commissioned fabric starts at revision
// zero and group-key epoch zero.
func (m *MatterFabricACL) AddFabric(fabricID, nodeID string, vendorID int32) (FabricView, error) {
	return FabricView{}, errNotImplemented
}

// SetACL installs or replaces one access-control entry. The expected revision
// must equal the current fabric revision; a stale revision is rejected with
// ErrStaleRevision. An accepted write advances the fabric revision and the
// ledger generation, and drops the cached decision for that entry. The
// returned view reports the fabric revision produced by the write.
func (m *MatterFabricACL) SetACL(fabricID, subject, cluster string, allow bool, authMode int32, expected uint64) (ACLView, error) {
	return ACLView{}, errNotImplemented
}

// RemoveACL drops one access-control entry. The expected revision must equal
// the current fabric revision. An accepted removal advances the fabric revision
// and the ledger generation, updates the subject and cluster listings and drops
// the cached decision for that entry.
func (m *MatterFabricACL) RemoveACL(fabricID, subject, cluster string, expected uint64) (ACLReceipt, error) {
	return ACLReceipt{}, errNotImplemented
}

// CheckAccess arbitrates one access request. A cached decision is reused only
// while the fabric revision and group-key epoch it was computed from are still
// current; otherwise the decision is recomputed from the entry table. An entry
// that is absent yields a deny decision, and a fabric that no longer exists is
// reported as unknown. The decision's Revision is the fabric revision it was
// arbitrated against.
func (m *MatterFabricACL) CheckAccess(fabricID, subject, cluster string) (Decision, error) {
	return Decision{}, errNotImplemented
}

// CheckAccessAt is CheckAccess for a caller that states the fabric revision it
// observed. A revision other than the current fabric revision is rejected with
// ErrStaleRevision.
func (m *MatterFabricACL) CheckAccessAt(fabricID, subject, cluster string, expected uint64) (Decision, error) {
	return Decision{}, errNotImplemented
}

// RotateGroupKey moves one fabric to the next group-key epoch. The expected
// revision must equal the current fabric revision. An accepted rotation
// advances the fabric revision and the ledger generation and drops every cached
// decision of the fabric because the old epoch no longer authorizes access. The
// receipt's Revision is the fabric revision after the rotation.
func (m *MatterFabricACL) RotateGroupKey(fabricID string, expected uint64) (GroupKeyReceipt, error) {
	return GroupKeyReceipt{}, errNotImplemented
}

// BeginFabricRemoval opens one removal ceremony for a fabric. The ticket
// records the fabric revision and the number of entries at the moment it is
// opened. One fabric may carry at most one open ticket. The ticket's Revision is
// the fabric revision at open time.
func (m *MatterFabricACL) BeginFabricRemoval(fabricID string) (RemovalTicket, error) {
	return RemovalTicket{}, errNotImplemented
}

// ConfirmFabricRemoval completes one removal ceremony. The ticket must still be
// open, the fabric must still exist, and the fabric revision must still equal
// the revision captured when the ticket was opened; a fabric that changed in
// between is rejected with ErrStaleRevision. An accepted confirmation drops the
// fabric, every entry bound to it, the reverse listings and the cached
// decisions computed from it.
func (m *MatterFabricACL) ConfirmFabricRemoval(ticketID string) (RemovalReport, error) {
	return RemovalReport{}, errNotImplemented
}

// AbortFabricRemoval closes one open removal ticket without touching the
// fabric. A ticket that was already confirmed or aborted is reported as closed.
func (m *MatterFabricACL) AbortFabricRemoval(ticketID string) error {
	return errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (m *MatterFabricACL) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds,
// generation, fabrics, entries, group-key epochs, reverse listings, removal
// tickets and counters are restored together; a malformed payload is rejected
// without changing the current ledger.
func (m *MatterFabricACL) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (m *MatterFabricACL) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger. Decisions counts the cached
// decisions currently held and Pending the open removal tickets.
func (m *MatterFabricACL) Summary() Summary {
	m.mu.Lock()
	defer m.mu.Unlock()
	summary := Summary{Fabrics: len(m.fabrics), Decisions: len(m.cache), Pending: len(m.pending), Revision: m.generation}
	subjects := make(map[string]struct{})
	clusters := make(map[string]struct{})
	for _, row := range m.fabrics {
		summary.ACLs += len(row.acl)
		for _, entry := range row.acl {
			subjects[entry.subject] = struct{}{}
			clusters[entry.cluster] = struct{}{}
		}
	}
	summary.Subjects = len(subjects)
	summary.Clusters = len(clusters)
	return summary
}

// Stats reports the counters of the ledger.
func (m *MatterFabricACL) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	stats := m.stats
	stats.Fabrics = len(m.fabrics)
	stats.ACLs = 0
	stats.Subjects = 0
	stats.Clusters = 0
	subjects := make(map[string]struct{})
	clusters := make(map[string]struct{})
	for _, row := range m.fabrics {
		stats.ACLs += len(row.acl)
		for _, entry := range row.acl {
			subjects[entry.subject] = struct{}{}
			clusters[entry.cluster] = struct{}{}
		}
	}
	stats.Subjects = len(subjects)
	stats.Clusters = len(clusters)
	stats.Revision = m.generation
	return stats
}

// LastDecision reports the most recent accepted access arbitration.
func (m *MatterFabricACL) LastDecision() Decision {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastAccess
}

// LastRemoval reports the most recent confirmed fabric removal.
func (m *MatterFabricACL) LastRemoval() RemovalReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastRemove
}

func (m *MatterFabricACL) fabricView(row *fabricRow) FabricView {
	return FabricView{
		Fabric:        row.fabric,
		Node:          row.node,
		Vendor:        row.vendor,
		ACLs:          len(row.acl),
		GroupKeyEpoch: row.groupEpoch,
		Revision:      row.revision,
	}
}

func (m *MatterFabricACL) aclView(row *aclRow) ACLView {
	return ACLView{
		Fabric:   row.fabric,
		Subject:  row.subject,
		Cluster:  row.cluster,
		Allow:    row.allow,
		AuthMode: row.authMode,
		Revision: row.revision,
	}
}

func aclKey(subject, cluster string) string {
	return subject + "\x00" + cluster
}

func sortedSet(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for item := range set {
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

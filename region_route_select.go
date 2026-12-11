package task

import (
	"bytes"
	"container/heap"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"hash/maphash"
	"sort"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the region route table.
var (
	ErrConfig           = errors.New("invalid route config")
	ErrArgument         = errors.New("invalid route argument")
	ErrUnknownRoute     = errors.New("unknown route")
	ErrDuplicateRoute   = errors.New("route already registered")
	ErrRouteLimit       = errors.New("route table full")
	ErrRegionRouteLimit = errors.New("route table for the region is full")
	ErrNotActive        = errors.New("route is not active")
	ErrUnknownUser      = errors.New("unknown user")
	ErrDuplicateUser    = errors.New("user already bound")
	ErrUserLimit        = errors.New("user table full")
	ErrNoRoute          = errors.New("no active route serves the region")
	ErrNoSelection      = errors.New("user has no selected route")
	ErrSelectBusy       = errors.New("another selection is still open")
	ErrNoSelect         = errors.New("no selection is open")
	ErrSelectStale      = errors.New("route table changed while the selection was open")
	ErrStaleSnapshot    = errors.New("snapshot predates a committed route change")
	ErrSnapshot         = errors.New("malformed route snapshot")
	ErrInvariant        = errors.New("route table invariant violated")
)

// Config bounds one region route table. MaxRoutesPerRegion is a forward limit:
// shrinking it below the routes a region already holds keeps those routes and
// only blocks later additions.
type Config struct {
	MaxRoutes          int // routes the table may hold
	MaxRoutesPerRegion int // routes one region may add from now on
	MaxUsers           int // users the table may bind
	MaxScan            int // entries one operation may inspect
}

// RouteView reports one access route and its lease generation.
type RouteView struct {
	Route      string
	Region     string
	Latency    uint64
	Active     bool
	Generation uint64
	Revision   uint64
}

// UserView reports one bound user and the route currently pinned for it.
type UserView struct {
	User     string
	Region   string
	Route    string
	Revision uint64
}

// ProbeReceipt is the outcome of one accepted latency probe.
type ProbeReceipt struct {
	Route      string
	Region     string
	Latency    uint64
	Generation uint64
	Scanned    int
	Revision   uint64
}

// ExpireReport is the outcome of one accepted route expiry.
type ExpireReport struct {
	Route      string
	Region     string
	Generation uint64
	Dropped    int
	Scanned    int
	Revision   uint64
}

// SelectView describes one open two-phase selection.
type SelectView struct {
	User       string
	Region     string
	Route      string
	Latency    uint64
	Generation uint64
	Scanned    int
	Revision   uint64
}

// SelectReport is the outcome of one accepted route selection.
type SelectReport struct {
	User       string
	Region     string
	Route      string
	Latency    uint64
	Generation uint64
	Cached     bool
	Voided     bool
	Aborted    bool
	Scanned    int
	Revision   uint64
}

// SelectionView reports the route pinned for one user.
type SelectionView struct {
	User       string
	Region     string
	Route      string
	Latency    uint64
	Generation uint64
	Valid      bool
}

// ReleaseReport is the outcome of one accepted selection release.
type ReleaseReport struct {
	User     string
	Route    string
	Revision uint64
}

// CompactReport is the outcome of one accepted route table compaction.
type CompactReport struct {
	Before   int
	After    int
	Dropped  int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the route table.
type Summary struct {
	Routes   int
	Active   int
	Users    int
	Selected int
	Revision uint64
}

// Stats counts the activity of one route table.
type Stats struct {
	Added         int64
	Probed        int64
	Expired       int64
	Bound         int64
	Selected      int64
	Released      int64
	Compacts      int64
	Begins        int64
	Commits       int64
	Voids         int64
	Aborts        int64
	Rejected      int64
	Restores      int64
	Routes        int
	Users         int
	SelectedUsers int
	Scanned       int
	Revision      uint64
}

// pendingSelect is one open two-phase selection.
type pendingSelect struct {
	user       string
	region     string
	route      string
	latency    uint64
	generation uint64
	scanned    int
	revision   uint64
}

// routeRow is one registered access route.
type routeRow struct {
	route      string
	region     *regionState
	latency    uint64
	active     bool
	generation uint64
	revision   uint64
	id         uint16
	token      uint16
	heapIndex  int
	pins       int
}

// regionState owns the registered routes of one region and an indexed min-heap
// of its active routes. The heap keeps exactly one node per active route.
type regionState struct {
	id     uint16
	name   string
	routes map[string]*routeRow
	active []*routeRow
	pins   int
}

// userRecord is a compact view of one arena-backed user binding.
type userRecord struct {
	offset   int
	regionID uint16
	pin      uint32
	revision uint32
}

// userStore keeps user keys and their fixed-width state in one packed arena.
// The open-addressed index stores arena offsets, so no per-user string header,
// pointer or map bucket survives in the resident set.
type userStore struct {
	count int
	arena []byte
	index []uint32
	seed  maphash.Seed
}

func newUserStore() userStore {
	return userStore{index: make([]uint32, 64), seed: maphash.MakeSeed()}
}

func (s *userStore) hashKey(key string) uint64 {
	return maphash.String(s.seed, key)
}

func (s *userStore) recordAt(offset int) (userRecord, []byte, bool) {
	if offset < 0 || offset >= len(s.arena) {
		return userRecord{}, nil, false
	}
	length, size := binary.Uvarint(s.arena[offset:])
	if size <= 0 || length > uint64(len(s.arena)) {
		return userRecord{}, nil, false
	}
	keyStart := offset + size
	fields := keyStart + int(length)
	if fields > len(s.arena)-10 {
		return userRecord{}, nil, false
	}
	return userRecord{
		offset:   offset,
		regionID: binary.BigEndian.Uint16(s.arena[fields : fields+2]),
		pin:      binary.BigEndian.Uint32(s.arena[fields+2 : fields+6]),
		revision: binary.BigEndian.Uint32(s.arena[fields+6 : fields+10]),
	}, s.arena[keyStart:fields], true
}

func (s *userStore) fieldsAt(offset int) (int, bool) {
	if offset < 0 || offset >= len(s.arena) {
		return 0, false
	}
	length, size := binary.Uvarint(s.arena[offset:])
	if size <= 0 || length > uint64(len(s.arena)) {
		return 0, false
	}
	fields := offset + size + int(length)
	if fields > len(s.arena)-10 {
		return 0, false
	}
	return fields, true
}

func (s *userStore) find(key string) (userRecord, bool) {
	if len(s.index) == 0 {
		return userRecord{}, false
	}
	mask := len(s.index) - 1
	pos := int(s.hashKey(key)) & mask
	for {
		slot := s.index[pos]
		if slot == 0 {
			return userRecord{}, false
		}
		offset := int(slot - 1)
		rec, stored, ok := s.recordAt(offset)
		if ok && equalStringBytes(key, stored) {
			return rec, true
		}
		pos = (pos + 1) & mask
	}
}

func equalStringBytes(value string, stored []byte) bool {
	if len(value) != len(stored) {
		return false
	}
	for i := range stored {
		if value[i] != stored[i] {
			return false
		}
	}
	return true
}

func (s *userStore) place(index []uint32, offset int, hash uint64) {
	mask := len(index) - 1
	pos := int(hash) & mask
	dist := 0
	carried := uint32(offset + 1)
	for {
		current := index[pos]
		if current == 0 {
			index[pos] = carried
			return
		}
		currentOffset := int(current - 1)
		_, currentKey, ok := s.recordAt(currentOffset)
		if !ok {
			index[pos] = carried
			return
		}
		currentHash := maphash.Bytes(s.seed, currentKey)
		currentDist := (pos - int(currentHash&uint64(mask)) + len(index)) & mask
		if currentDist < dist {
			index[pos] = carried
			carried = current
			dist = currentDist
		}
		pos = (pos + 1) & mask
		dist++
	}
}

func (s *userStore) growIndex() {
	grown := make([]uint32, len(s.index)*2)
	for _, slot := range s.index {
		if slot == 0 {
			continue
		}
		offset := int(slot - 1)
		_, key, ok := s.recordAt(offset)
		if ok {
			s.place(grown, offset, maphash.Bytes(s.seed, key))
		}
	}
	s.index = grown
}

func (s *userStore) reserve(limit int, key string) {
	if limit <= 0 {
		return
	}
	target := 64
	for target*97 < limit*100 {
		target *= 2
	}
	if len(s.index) < target {
		grown := make([]uint32, target)
		for _, slot := range s.index {
			if slot == 0 {
				continue
			}
			offset := int(slot - 1)
			_, stored, ok := s.recordAt(offset)
			if ok {
				s.place(grown, offset, maphash.Bytes(s.seed, stored))
			}
		}
		s.index = grown
	}
	if cap(s.arena) == 0 {
		width := len(key)
		if width < 8 {
			width = 8
		}
		s.arena = make([]byte, 0, limit*(width+11))
	}
}

func (s *userStore) insert(key string, regionID uint16, revision uint32) (userRecord, bool) {
	if key == "" || uint64(len(key)) > uint64(^uint32(0)) {
		return userRecord{}, false
	}
	if (s.count+1)*100 > len(s.index)*97 {
		s.growIndex()
	}
	offset := len(s.arena)
	var prefix [binary.MaxVarintLen64]byte
	size := binary.PutUvarint(prefix[:], uint64(len(key)))
	s.arena = append(s.arena, prefix[:size]...)
	s.arena = append(s.arena, key...)
	var fields [10]byte
	binary.BigEndian.PutUint16(fields[0:2], regionID)
	binary.BigEndian.PutUint32(fields[2:6], 0)
	binary.BigEndian.PutUint32(fields[6:10], revision)
	s.arena = append(s.arena, fields[:]...)
	s.count++
	s.place(s.index, offset, s.hashKey(key))
	rec, _, _ := s.recordAt(offset)
	return rec, true
}

func (s *userStore) setPin(rec userRecord, pin uint32) {
	fields, ok := s.fieldsAt(rec.offset)
	if !ok {
		return
	}
	binary.BigEndian.PutUint32(s.arena[fields+2:fields+6], pin)
}

func (s *userStore) setRevision(rec userRecord, revision uint32) {
	fields, ok := s.fieldsAt(rec.offset)
	if !ok {
		return
	}
	binary.BigEndian.PutUint32(s.arena[fields+6:fields+10], revision)
}

func (s *userStore) keys() []string {
	out := make([]string, 0, s.count)
	for _, slot := range s.index {
		if slot == 0 {
			continue
		}
		_, key, ok := s.recordAt(int(slot - 1))
		if ok {
			out = append(out, string(key))
		}
	}
	sort.Strings(out)
	return out
}

func (r *regionState) Len() int { return len(r.active) }

func (r *regionState) Less(i, j int) bool {
	a, b := r.active[i], r.active[j]
	if a.latency != b.latency {
		return a.latency < b.latency
	}
	return a.route < b.route
}

func (r *regionState) Swap(i, j int) {
	r.active[i], r.active[j] = r.active[j], r.active[i]
	r.active[i].heapIndex = i
	r.active[j].heapIndex = j
}

func (r *regionState) Push(value any) {
	row := value.(*routeRow)
	row.heapIndex = len(r.active)
	r.active = append(r.active, row)
}

func (r *regionState) Pop() any {
	last := len(r.active) - 1
	row := r.active[last]
	r.active[last] = nil
	r.active = r.active[:last]
	row.heapIndex = -1
	return row
}

func (r *regionState) best() *routeRow {
	if len(r.active) == 0 {
		return nil
	}
	return r.active[0]
}

// RegionRouteTable arbitrates the route table and the per-user selection pins.
// The route side keeps every access route, its region, latency, active flag and
// lease generation; the selection side keeps one pinned route per user with the
// generation it was pinned under. Both sides share one global route cap, one
// per-region forward cap, one user cap, one scan budget and one revision. A pin
// stays valid only while its route is active and its lease generation is
// unchanged.
type RegionRouteTable struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	routes      map[string]*routeRow
	routeByID   []*routeRow
	freeRouteID []uint16
	users       userStore
	regions     map[string]*regionState
	regionByID  []*regionState
	activeCount int
	selected    int
	routeSerial uint32
	open        *pendingSelect
	lastProbe   ProbeReceipt
	lastSelect  SelectReport
	lastExpire  ExpireReport
	lastCompact CompactReport
	stats       Stats
}

// NewRegionRouteTable builds a usable, empty route table with the given bounds.
func NewRegionRouteTable(cfg Config) *RegionRouteTable {
	return &RegionRouteTable{
		cfg:        cfg,
		routes:     make(map[string]*routeRow),
		users:      newUserStore(),
		regions:    make(map[string]*regionState),
		regionByID: make([]*regionState, 1),
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxRoutes > 0 && cfg.MaxRoutesPerRegion > 0 && cfg.MaxUsers > 0 && cfg.MaxScan > 0
}

func (t *RegionRouteTable) ensureRegion(name string) *regionState {
	if state := t.regions[name]; state != nil {
		return state
	}
	if len(t.regionByID) > 0xffff {
		return nil
	}
	state := &regionState{id: uint16(len(t.regionByID)), name: name, routes: make(map[string]*routeRow)}
	t.regionByID = append(t.regionByID, state)
	t.regions[name] = state
	return state
}

func (t *RegionRouteTable) allocateRouteID() (uint16, bool) {
	if n := len(t.freeRouteID); n > 0 {
		id := t.freeRouteID[n-1]
		t.freeRouteID = t.freeRouteID[:n-1]
		return id, true
	}
	if len(t.routeByID) > 0xffff {
		return 0, false
	}
	if len(t.routeByID) == 0 {
		t.routeByID = append(t.routeByID, nil)
	}
	id := uint16(len(t.routeByID))
	t.routeByID = append(t.routeByID, nil)
	return id, true
}

func (t *RegionRouteTable) newPinToken() uint16 {
	t.routeSerial++
	if t.routeSerial == 0 {
		t.routeSerial = 1
	}
	token := uint16(t.routeSerial)
	if token == 0 {
		token = 1
	}
	return token
}

func routeView(row *routeRow) RouteView {
	region := ""
	if row.region != nil {
		region = row.region.name
	}
	return RouteView{
		Route:      row.route,
		Region:     region,
		Latency:    row.latency,
		Active:     row.active,
		Generation: row.generation,
		Revision:   row.revision,
	}
}

func userView(user string, region string, revision uint32, route string) UserView {
	return UserView{
		User:     user,
		Region:   region,
		Route:    route,
		Revision: uint64(revision),
	}
}

func validRoutePins(row *routeRow) int {
	if row == nil || row.region == nil || !row.active || row.pins <= 0 {
		return 0
	}
	return row.pins
}

func routeIDFromPin(pin uint32) uint16 {
	return uint16(pin >> 16)
}

func tokenFromPin(pin uint32) uint16 {
	return uint16(pin)
}

func packPin(route *routeRow) uint32 {
	return uint32(route.id)<<16 | uint32(route.token)
}

func (t *RegionRouteTable) routeForPin(rec userRecord) *routeRow {
	routeID := routeIDFromPin(rec.pin)
	if routeID == 0 || int(routeID) >= len(t.routeByID) {
		return nil
	}
	route := t.routeByID[routeID]
	if route == nil || route.token != tokenFromPin(rec.pin) || !route.active || route.region.id != rec.regionID {
		return nil
	}
	return route
}

func (t *RegionRouteTable) pinValid(rec userRecord) bool {
	return t.routeForPin(rec) != nil
}

func (t *RegionRouteTable) forgetUserPin(rec userRecord) {
	route := t.routeForPin(rec)
	if route == nil || route.pins <= 0 {
		return
	}
	route.pins--
	route.region.pins--
	t.selected--
}

func (t *RegionRouteTable) forgetRoutePins(state *regionState, count int) {
	if count <= 0 {
		return
	}
	state.pins -= count
	if state.pins < 0 {
		state.pins = 0
	}
	t.selected -= count
	if t.selected < 0 {
		t.selected = 0
	}
}

func (t *RegionRouteTable) writePin(rec userRecord, route *routeRow, revision uint32) userRecord {
	state := route.region
	if t.pinValid(rec) {
		t.forgetUserPin(rec)
	}
	route.pins++
	state.pins++
	t.selected++
	rec.pin = packPin(route)
	rec.revision = revision
	t.users.setPin(rec, rec.pin)
	t.users.setRevision(rec, revision)
	return rec
}

func (t *RegionRouteTable) scanCost(state *regionState) int {
	if state == nil || len(state.active) == 0 {
		return 0
	}
	scanned := len(state.active)
	if scanned > t.cfg.MaxScan {
		scanned = t.cfg.MaxScan
	}
	if scanned < 1 {
		scanned = 1
	}
	return scanned
}

func (t *RegionRouteTable) selectFreshLocked(user string, rec userRecord) (SelectReport, error) {
	state := t.regionByID[rec.regionID]
	if state == nil {
		t.stats.Rejected++
		return SelectReport{}, ErrUnknownUser
	}
	var route *routeRow
	route = state.best()
	if route == nil {
		t.stats.Rejected++
		return SelectReport{}, ErrNoRoute
	}
	t.revision++
	rec = t.writePin(rec, route, uint32(t.revision))
	scanned := t.scanCost(state)
	report := SelectReport{
		User:       user,
		Region:     state.name,
		Route:      route.route,
		Latency:    route.latency,
		Generation: route.generation,
		Scanned:    scanned,
		Revision:   t.revision,
	}
	t.lastSelect = report
	t.stats.Selected++
	t.stats.Scanned = scanned
	return report, nil
}

// Config returns the bounds the table was built with.
func (t *RegionRouteTable) Config() Config {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and the global route and user caps must not fall below the rows
// already held. The per-region cap is a forward limit and may shrink below the
// routes a region already holds.
func (t *RegionRouteTable) Configure(cfg Config) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !validConfig(cfg) || cfg.MaxRoutes < len(t.routes) || cfg.MaxUsers < t.users.count {
		t.stats.Rejected++
		return ErrConfig
	}
	t.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (t *RegionRouteTable) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.revision
}

// AddRoute registers one access route in one region. A fresh route is inactive
// with generation zero.
func (t *RegionRouteTable) AddRoute(route string, region string) (RouteView, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if route == "" || region == "" {
		t.stats.Rejected++
		return RouteView{}, ErrArgument
	}
	if _, ok := t.routes[route]; ok {
		t.stats.Rejected++
		return RouteView{}, ErrDuplicateRoute
	}
	state := t.regions[region]
	if state != nil && len(state.routes) >= t.cfg.MaxRoutesPerRegion {
		t.stats.Rejected++
		return RouteView{}, ErrRegionRouteLimit
	}
	if len(t.routes) >= t.cfg.MaxRoutes {
		t.stats.Rejected++
		return RouteView{}, ErrRouteLimit
	}
	if state == nil {
		state = t.ensureRegion(region)
		if state == nil {
			t.stats.Rejected++
			return RouteView{}, ErrRegionRouteLimit
		}
	}
	id, ok := t.allocateRouteID()
	if !ok {
		t.stats.Rejected++
		return RouteView{}, ErrRouteLimit
	}
	t.revision++
	row := &routeRow{
		route:     route,
		region:    state,
		revision:  t.revision,
		id:        id,
		token:     t.newPinToken(),
		heapIndex: -1,
	}
	t.routes[route] = row
	t.routeByID[id] = row
	state.routes[route] = row
	t.stats.Added++
	t.stats.Scanned = 1
	return routeView(row), nil
}

// Route reports one registered route.
func (t *RegionRouteTable) Route(route string) (RouteView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, ok := t.routes[route]
	if !ok {
		return RouteView{}, false
	}
	return routeView(row), true
}

// Routes lists the registered routes in ascending identifier order.
func (t *RegionRouteTable) Routes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, 0, len(t.routes))
	for route := range t.routes {
		out = append(out, route)
	}
	sort.Strings(out)
	return out
}

// RoutesIn lists the registered routes of one region in ascending identifier
// order.
func (t *RegionRouteTable) RoutesIn(region string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	state, ok := t.regions[region]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(state.routes))
	for route := range state.routes {
		out = append(out, route)
	}
	sort.Strings(out)
	return out
}

// Regions lists the regions that hold at least one route.
func (t *RegionRouteTable) Regions() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, 0, len(t.regions))
	for region, state := range t.regions {
		if len(state.routes) != 0 {
			out = append(out, region)
		}
	}
	sort.Strings(out)
	return out
}

// RouteCount reports how many routes are registered.
func (t *RegionRouteTable) RouteCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.routes)
}

// RegionCount reports how many routes one region holds.
func (t *RegionRouteTable) RegionCount(region string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	state, ok := t.regions[region]
	if !ok {
		return 0
	}
	return len(state.routes)
}

// Probe records one latency observation for a route. The route becomes active
// under a new lease generation.
func (t *RegionRouteTable) Probe(route string, latency uint64) (ProbeReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if route == "" || latency == 0 {
		t.stats.Rejected++
		return ProbeReceipt{}, ErrArgument
	}
	row, ok := t.routes[route]
	if !ok {
		t.stats.Rejected++
		return ProbeReceipt{}, ErrUnknownRoute
	}

	state := row.region
	oldPins := validRoutePins(row)
	wasActive := row.active

	t.revision++
	row.latency = latency
	row.generation++
	row.token = t.newPinToken()
	row.revision = t.revision
	if wasActive {
		heap.Fix(state, row.heapIndex)
	} else {
		row.active = true
		t.activeCount++
		heap.Push(state, row)
	}

	t.forgetRoutePins(state, oldPins)
	row.pins = 0

	receipt := ProbeReceipt{
		Route:      route,
		Region:     state.name,
		Latency:    latency,
		Generation: row.generation,
		Scanned:    1,
		Revision:   t.revision,
	}
	t.lastProbe = receipt
	t.stats.Probed++
	t.stats.Scanned = 1
	return receipt, nil
}

// Expire takes one route offline and retires every selection pinned to it. The
// lease generation is left at the value the last probe produced.
func (t *RegionRouteTable) Expire(route string) (ExpireReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if route == "" {
		t.stats.Rejected++
		return ExpireReport{}, ErrArgument
	}
	row, ok := t.routes[route]
	if !ok {
		t.stats.Rejected++
		return ExpireReport{}, ErrUnknownRoute
	}
	if !row.active {
		t.stats.Rejected++
		return ExpireReport{}, ErrNotActive
	}

	state := row.region
	dropped := validRoutePins(row)
	t.revision++
	heap.Remove(state, row.heapIndex)
	row.active = false
	row.token = t.newPinToken()
	row.revision = t.revision
	t.activeCount--

	t.forgetRoutePins(state, dropped)
	row.pins = 0

	report := ExpireReport{
		Route:      route,
		Region:     state.name,
		Generation: row.generation,
		Dropped:    dropped,
		Scanned:    1,
		Revision:   t.revision,
	}
	t.lastExpire = report
	t.stats.Expired++
	t.stats.Scanned = 1
	return report, nil
}

// Bind binds one user to one region.
func (t *RegionRouteTable) Bind(user string, region string) (UserView, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if user == "" || region == "" {
		t.stats.Rejected++
		return UserView{}, ErrArgument
	}
	if _, ok := t.users.find(user); ok {
		t.stats.Rejected++
		return UserView{}, ErrDuplicateUser
	}
	if t.users.count >= t.cfg.MaxUsers {
		t.stats.Rejected++
		return UserView{}, ErrUserLimit
	}
	state := t.ensureRegion(region)
	if state == nil {
		t.stats.Rejected++
		return UserView{}, ErrArgument
	}
	t.revision++
	t.users.reserve(t.cfg.MaxUsers, user)
	rec, ok := t.users.insert(user, state.id, uint32(t.revision))
	if !ok {
		t.stats.Rejected++
		return UserView{}, ErrArgument
	}
	t.stats.Bound++
	t.stats.Scanned = 1
	return userView(user, region, rec.revision, ""), nil
}

// User reports one bound user.
func (t *RegionRouteTable) User(user string) (UserView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, ok := t.users.find(user)
	if !ok {
		return UserView{}, false
	}
	state := t.regionByID[rec.regionID]
	if state == nil {
		return UserView{}, false
	}
	route := ""
	if pinned := t.routeForPin(rec); pinned != nil {
		route = pinned.route
	}
	return userView(user, state.name, rec.revision, route), true
}

// Users lists the bound users in ascending identifier order.
func (t *RegionRouteTable) Users() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.users.keys()
}

// UserCount reports how many users are bound.
func (t *RegionRouteTable) UserCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.users.count
}

// Select picks the lowest-latency active route of the user's region and pins
// it. A pin is reused only while its route is still active and its generation
// is unchanged.
func (t *RegionRouteTable) Select(user string) (SelectReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if user == "" {
		t.stats.Rejected++
		return SelectReport{}, ErrArgument
	}
	rec, ok := t.users.find(user)
	if !ok {
		t.stats.Rejected++
		return SelectReport{}, ErrUnknownUser
	}
	state := t.regionByID[rec.regionID]
	if state == nil {
		t.stats.Rejected++
		return SelectReport{}, ErrUnknownUser
	}
	if route := t.routeForPin(rec); route != nil {
		if state == nil || state.best() != route {
			return t.selectFreshLocked(user, rec)
		}
		report := SelectReport{
			User:       user,
			Region:     state.name,
			Route:      route.route,
			Latency:    route.latency,
			Generation: route.generation,
			Cached:     true,
			Scanned:    1,
			Revision:   t.revision,
		}
		t.lastSelect = report
		t.stats.Selected++
		t.stats.Scanned = 1
		return report, nil
	}

	return t.selectFreshLocked(user, rec)
}

// BeginSelect opens a two-phase selection for one user and captures the region,
// the current best route, its latency, its lease generation and the comparison
// count.
func (t *RegionRouteTable) BeginSelect(user string) (SelectView, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if user == "" {
		t.stats.Rejected++
		return SelectView{}, ErrArgument
	}
	rec, ok := t.users.find(user)
	if !ok {
		t.stats.Rejected++
		return SelectView{}, ErrUnknownUser
	}
	if t.open != nil {
		t.stats.Rejected++
		return SelectView{}, ErrSelectBusy
	}
	state := t.regionByID[rec.regionID]
	if state == nil {
		t.stats.Rejected++
		return SelectView{}, ErrUnknownUser
	}
	var route *routeRow
	route = state.best()
	if route == nil {
		t.stats.Rejected++
		return SelectView{}, ErrNoRoute
	}

	t.revision++
	scanned := t.scanCost(state)
	t.open = &pendingSelect{
		user:       user,
		region:     state.name,
		route:      route.route,
		latency:    route.latency,
		generation: route.generation,
		scanned:    scanned,
		revision:   t.revision,
	}
	view := SelectView{
		User:       user,
		Region:     state.name,
		Route:      route.route,
		Latency:    route.latency,
		Generation: route.generation,
		Scanned:    scanned,
		Revision:   t.revision,
	}
	t.stats.Begins++
	t.stats.Scanned = scanned
	return view, nil
}

// CommitSelect closes the open selection. The route must still be active under
// the captured lease generation and must still be the best route of the region
// when the pin is written; otherwise the whole selection is voided.
func (t *RegionRouteTable) CommitSelect(user string) (SelectReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if user == "" {
		t.stats.Rejected++
		return SelectReport{}, ErrArgument
	}
	pending := t.open
	if pending == nil || pending.user != user {
		t.stats.Rejected++
		return SelectReport{}, ErrNoSelect
	}
	t.open = nil
	t.revision++

	rec, rowOK := t.users.find(user)
	route, routeOK := t.routes[pending.route]
	state := t.regions[pending.region]
	stillBest := rowOK && routeOK && route.active && state != nil &&
		route.region == state && route.generation == pending.generation && state.best() == route
	report := SelectReport{
		User:       user,
		Region:     pending.region,
		Route:      pending.route,
		Latency:    pending.latency,
		Generation: pending.generation,
		Scanned:    1,
		Revision:   t.revision,
	}
	if !stillBest {
		report.Voided = true
		t.lastSelect = report
		t.stats.Rejected++
		t.stats.Voids++
		t.stats.Scanned = 1
		return report, ErrSelectStale
	}

	t.writePin(rec, route, uint32(t.revision))
	report.Latency = route.latency
	report.Generation = route.generation
	t.lastSelect = report
	t.stats.Commits++
	t.stats.Selected++
	t.stats.Scanned = 1
	return report, nil
}

// AbortSelect closes the open selection without pinning a route.
func (t *RegionRouteTable) AbortSelect(user string) (SelectReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if user == "" {
		t.stats.Rejected++
		return SelectReport{}, ErrArgument
	}
	pending := t.open
	if pending == nil || pending.user != user {
		t.stats.Rejected++
		return SelectReport{}, ErrNoSelect
	}
	t.open = nil
	t.revision++
	scanned := pending.scanned
	if scanned < 1 {
		scanned = 1
	}
	report := SelectReport{
		User:       user,
		Region:     pending.region,
		Route:      pending.route,
		Latency:    pending.latency,
		Generation: pending.generation,
		Aborted:    true,
		Scanned:    scanned,
		Revision:   t.revision,
	}
	t.lastSelect = report
	t.stats.Aborts++
	t.stats.Scanned = scanned
	return report, nil
}

// OpenSelect reports the two-phase selection that is currently open.
func (t *RegionRouteTable) OpenSelect() (SelectView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open == nil {
		return SelectView{}, false
	}
	pending := t.open
	return SelectView{
		User:       pending.user,
		Region:     pending.region,
		Route:      pending.route,
		Latency:    pending.latency,
		Generation: pending.generation,
		Scanned:    pending.scanned,
		Revision:   pending.revision,
	}, true
}

// Selection reports the route currently pinned for one user.
func (t *RegionRouteTable) Selection(user string) (SelectionView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, ok := t.users.find(user)
	if !ok {
		return SelectionView{}, false
	}
	route := t.routeForPin(rec)
	if route == nil {
		return SelectionView{}, false
	}
	state := t.regionByID[rec.regionID]
	if state == nil {
		return SelectionView{}, false
	}
	return SelectionView{
		User:       user,
		Region:     state.name,
		Route:      route.route,
		Latency:    route.latency,
		Generation: route.generation,
		Valid:      true,
	}, true
}

// Release drops the route pinned for one user.
func (t *RegionRouteTable) Release(user string) (ReleaseReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if user == "" {
		t.stats.Rejected++
		return ReleaseReport{}, ErrArgument
	}
	rec, ok := t.users.find(user)
	if !ok {
		t.stats.Rejected++
		return ReleaseReport{}, ErrUnknownUser
	}
	route := t.routeForPin(rec)
	if route == nil {
		t.stats.Rejected++
		return ReleaseReport{}, ErrNoSelection
	}
	t.forgetUserPin(rec)
	t.revision++
	rec.revision = uint32(t.revision)
	t.users.setPin(rec, 0)
	t.users.setRevision(rec, rec.revision)
	report := ReleaseReport{User: user, Route: route.route, Revision: t.revision}
	t.stats.Released++
	t.stats.Scanned = 1
	return report, nil
}

// Best reports the lowest-latency active route of one region.
func (t *RegionRouteTable) Best(region string) (RouteView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if region == "" {
		return RouteView{}, false
	}
	state := t.regions[region]
	if state == nil {
		return RouteView{}, false
	}
	row := state.best()
	if row == nil {
		return RouteView{}, false
	}
	return routeView(row), true
}

// Compact drops the inactive routes and their region entries, and retires any
// pin still pointing at them.
func (t *RegionRouteTable) Compact() (CompactReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	before := len(t.routes)
	scanned := before
	if scanned > t.cfg.MaxScan {
		scanned = t.cfg.MaxScan
	}
	if scanned < 0 {
		scanned = 0
	}
	t.revision++
	dropped := 0
	for route, row := range t.routes {
		if row.active {
			continue
		}
		delete(t.routes, route)
		delete(row.region.routes, route)
		t.routeByID[row.id] = nil
		t.freeRouteID = append(t.freeRouteID, row.id)
		dropped++
	}
	report := CompactReport{
		Before:   before,
		After:    len(t.routes),
		Dropped:  dropped,
		Scanned:  scanned,
		Revision: t.revision,
	}
	t.lastCompact = report
	t.stats.Compacts++
	t.stats.Scanned = scanned
	return report, nil
}

var snapshotMagic = [8]byte{'R', 'R', 'T', 'S', 'N', 'A', 'P', '1'}

const snapshotHeaderSize = 20

type snapshotWriter struct {
	bytes.Buffer
	err error
}

func (w *snapshotWriter) uint32(value uint32) {
	if w.err != nil {
		return
	}
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], value)
	_, w.err = w.Write(buf[:])
}

func (w *snapshotWriter) uint64(value uint64) {
	if w.err != nil {
		return
	}
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], value)
	_, w.err = w.Write(buf[:])
}

func (w *snapshotWriter) int64(value int64) {
	w.uint64(uint64(value))
}

func (w *snapshotWriter) boolean(value bool) {
	if w.err != nil {
		return
	}
	if value {
		w.err = w.WriteByte(1)
	} else {
		w.err = w.WriteByte(0)
	}
}

func (w *snapshotWriter) string(value string) {
	if w.err != nil {
		return
	}
	if uint64(len(value)) > uint64(^uint32(0)) {
		w.err = ErrSnapshot
		return
	}
	w.uint32(uint32(len(value)))
	if w.err == nil {
		_, w.err = w.WriteString(value)
	}
}

func (w *snapshotWriter) config(cfg Config) {
	w.uint64(uint64(cfg.MaxRoutes))
	w.uint64(uint64(cfg.MaxRoutesPerRegion))
	w.uint64(uint64(cfg.MaxUsers))
	w.uint64(uint64(cfg.MaxScan))
}

func (w *snapshotWriter) stats(stats Stats) {
	w.int64(stats.Added)
	w.int64(stats.Probed)
	w.int64(stats.Expired)
	w.int64(stats.Bound)
	w.int64(stats.Selected)
	w.int64(stats.Released)
	w.int64(stats.Compacts)
	w.int64(stats.Begins)
	w.int64(stats.Commits)
	w.int64(stats.Voids)
	w.int64(stats.Aborts)
	w.int64(stats.Rejected)
	w.int64(stats.Restores)
	w.uint32(uint32(stats.Scanned))
}

func (w *snapshotWriter) probe(value ProbeReceipt) {
	w.string(value.Route)
	w.string(value.Region)
	w.uint64(value.Latency)
	w.uint64(value.Generation)
	w.uint32(uint32(value.Scanned))
	w.uint64(value.Revision)
}

func (w *snapshotWriter) selectReport(value SelectReport) {
	w.string(value.User)
	w.string(value.Region)
	w.string(value.Route)
	w.uint64(value.Latency)
	w.uint64(value.Generation)
	w.boolean(value.Cached)
	w.boolean(value.Voided)
	w.boolean(value.Aborted)
	w.uint32(uint32(value.Scanned))
	w.uint64(value.Revision)
}

func (w *snapshotWriter) expire(value ExpireReport) {
	w.string(value.Route)
	w.string(value.Region)
	w.uint64(value.Generation)
	w.uint32(uint32(value.Dropped))
	w.uint32(uint32(value.Scanned))
	w.uint64(value.Revision)
}

func (w *snapshotWriter) compact(value CompactReport) {
	w.uint32(uint32(value.Before))
	w.uint32(uint32(value.After))
	w.uint32(uint32(value.Dropped))
	w.uint32(uint32(value.Scanned))
	w.uint64(value.Revision)
}

type snapshotReader struct {
	data []byte
	off  int
	err  error
}

func (r *snapshotReader) take(size int) []byte {
	if r.err != nil {
		return nil
	}
	if size < 0 || r.off > len(r.data)-size {
		r.err = ErrSnapshot
		return nil
	}
	out := r.data[r.off : r.off+size]
	r.off += size
	return out
}

func (r *snapshotReader) uint32() uint32 {
	buf := r.take(4)
	if buf == nil {
		return 0
	}
	return binary.BigEndian.Uint32(buf)
}

func (r *snapshotReader) uint64() uint64 {
	buf := r.take(8)
	if buf == nil {
		return 0
	}
	return binary.BigEndian.Uint64(buf)
}

func (r *snapshotReader) int64() int64 {
	return int64(r.uint64())
}

func (r *snapshotReader) boolean() bool {
	buf := r.take(1)
	if buf == nil {
		return false
	}
	if buf[0] > 1 {
		r.err = ErrSnapshot
		return false
	}
	return buf[0] == 1
}

func (r *snapshotReader) string() string {
	size := r.uint32()
	if r.err != nil {
		return ""
	}
	buf := r.take(int(size))
	if buf == nil {
		return ""
	}
	return string(buf)
}

func (r *snapshotReader) config() Config {
	maxInt := uint64(^uint(0) >> 1)
	values := [4]uint64{r.uint64(), r.uint64(), r.uint64(), r.uint64()}
	if r.err != nil {
		return Config{}
	}
	for _, value := range values {
		if value > maxInt {
			r.err = ErrSnapshot
			return Config{}
		}
	}
	return Config{
		MaxRoutes:          int(values[0]),
		MaxRoutesPerRegion: int(values[1]),
		MaxUsers:           int(values[2]),
		MaxScan:            int(values[3]),
	}
}

func (r *snapshotReader) stats() Stats {
	return Stats{
		Added:    r.int64(),
		Probed:   r.int64(),
		Expired:  r.int64(),
		Bound:    r.int64(),
		Selected: r.int64(),
		Released: r.int64(),
		Compacts: r.int64(),
		Begins:   r.int64(),
		Commits:  r.int64(),
		Voids:    r.int64(),
		Aborts:   r.int64(),
		Rejected: r.int64(),
		Restores: r.int64(),
		Scanned:  int(r.uint32()),
	}
}

func (r *snapshotReader) probe() ProbeReceipt {
	return ProbeReceipt{
		Route:      r.string(),
		Region:     r.string(),
		Latency:    r.uint64(),
		Generation: r.uint64(),
		Scanned:    int(r.uint32()),
		Revision:   r.uint64(),
	}
}

func (r *snapshotReader) selectReport() SelectReport {
	return SelectReport{
		User:       r.string(),
		Region:     r.string(),
		Route:      r.string(),
		Latency:    r.uint64(),
		Generation: r.uint64(),
		Cached:     r.boolean(),
		Voided:     r.boolean(),
		Aborted:    r.boolean(),
		Scanned:    int(r.uint32()),
		Revision:   r.uint64(),
	}
}

func (r *snapshotReader) expire() ExpireReport {
	return ExpireReport{
		Route:      r.string(),
		Region:     r.string(),
		Generation: r.uint64(),
		Dropped:    int(r.uint32()),
		Scanned:    int(r.uint32()),
		Revision:   r.uint64(),
	}
}

func (r *snapshotReader) compact() CompactReport {
	return CompactReport{
		Before:   int(r.uint32()),
		After:    int(r.uint32()),
		Dropped:  int(r.uint32()),
		Scanned:  int(r.uint32()),
		Revision: r.uint64(),
	}
}

func decodeSnapshot(data []byte) (*RegionRouteTable, error) {
	if len(data) < snapshotHeaderSize || !bytes.Equal(data[:8], snapshotMagic[:]) {
		return nil, ErrSnapshot
	}
	bodySize := binary.BigEndian.Uint64(data[8:16])
	if bodySize != uint64(len(data)-snapshotHeaderSize) {
		return nil, ErrSnapshot
	}
	body := data[snapshotHeaderSize:]
	if binary.BigEndian.Uint32(data[16:20]) != crc32.ChecksumIEEE(body) {
		return nil, ErrSnapshot
	}

	reader := &snapshotReader{data: body}
	cfg := reader.config()
	if reader.err != nil || !validConfig(cfg) {
		return nil, ErrSnapshot
	}
	revision := reader.uint64()
	routeCount := reader.uint32()
	if reader.err != nil || uint64(routeCount) > uint64(len(body)) || int(routeCount) > cfg.MaxRoutes {
		return nil, ErrSnapshot
	}
	table := &RegionRouteTable{
		cfg:        cfg,
		revision:   revision,
		routes:     make(map[string]*routeRow, int(routeCount)),
		users:      newUserStore(),
		regions:    make(map[string]*regionState),
		regionByID: make([]*regionState, 1),
	}
	for i := uint32(0); i < routeCount; i++ {
		id := reader.string()
		regionName := reader.string()
		latency := reader.uint64()
		active := reader.boolean()
		generation := reader.uint64()
		rowRevision := reader.uint64()
		if reader.err != nil || id == "" || regionName == "" {
			return nil, ErrSnapshot
		}
		if _, exists := table.routes[id]; exists {
			return nil, ErrSnapshot
		}
		state := table.ensureRegion(regionName)
		if state == nil {
			return nil, ErrSnapshot
		}
		routeID, ok := table.allocateRouteID()
		if !ok {
			return nil, ErrSnapshot
		}
		row := &routeRow{
			route:      id,
			region:     state,
			latency:    latency,
			active:     active,
			generation: generation,
			revision:   rowRevision,
			id:         routeID,
			token:      table.newPinToken(),
			heapIndex:  -1,
		}
		table.routes[id] = row
		table.routeByID[routeID] = row
		state.routes[id] = row
		if active {
			if latency == 0 || generation == 0 || rowRevision > revision {
				return nil, ErrSnapshot
			}
			table.activeCount++
			heap.Push(state, row)
		}
	}

	userCount := reader.uint32()
	if reader.err != nil || uint64(userCount) > uint64(len(body)) {
		return nil, ErrSnapshot
	}
	if int(userCount) > cfg.MaxUsers {
		return nil, ErrSnapshot
	}
	for i := uint32(0); i < userCount; i++ {
		id := reader.string()
		regionName := reader.string()
		valid := reader.boolean()
		routeName := reader.string()
		generation := reader.uint64()
		rowRevision := reader.uint64()
		if reader.err != nil || id == "" || regionName == "" || rowRevision > revision {
			return nil, ErrSnapshot
		}
		if _, exists := table.users.find(id); exists {
			return nil, ErrSnapshot
		}
		state := table.ensureRegion(regionName)
		if state == nil {
			return nil, ErrSnapshot
		}
		table.users.reserve(cfg.MaxUsers, id)
		rec, inserted := table.users.insert(id, state.id, uint32(rowRevision))
		if !inserted {
			return nil, ErrSnapshot
		}
		if !valid {
			if routeName != "" || generation != 0 {
				return nil, ErrSnapshot
			}
			continue
		}
		route := table.routes[routeName]
		if route == nil || !route.active || route.region.name != regionName ||
			route.generation != generation {
			return nil, ErrSnapshot
		}
		table.writePin(rec, route, uint32(rowRevision))
	}

	if reader.boolean() {
		pending := &pendingSelect{
			user:       reader.string(),
			region:     reader.string(),
			route:      reader.string(),
			latency:    reader.uint64(),
			generation: reader.uint64(),
			scanned:    int(reader.uint32()),
			revision:   reader.uint64(),
		}
		table.open = pending
	}
	table.stats = reader.stats()
	table.lastProbe = reader.probe()
	table.lastSelect = reader.selectReport()
	table.lastExpire = reader.expire()
	table.lastCompact = reader.compact()
	if reader.err != nil || reader.off != len(reader.data) {
		return nil, ErrSnapshot
	}
	table.stats.Routes = len(table.routes)
	table.stats.Users = table.users.count
	table.stats.SelectedUsers = table.selected
	table.stats.Revision = table.revision
	if table.validateLocked() != nil {
		return nil, ErrSnapshot
	}
	return table, nil
}

func (t *RegionRouteTable) validateLocked() error {
	if !validConfig(t.cfg) || len(t.routes) > t.cfg.MaxRoutes || t.users.count < 0 || t.users.count > t.cfg.MaxUsers {
		return ErrInvariant
	}
	if t.routes == nil || t.users.index == nil || t.regions == nil {
		return ErrInvariant
	}
	if t.stats.Added < 0 || t.stats.Probed < 0 || t.stats.Expired < 0 || t.stats.Bound < 0 ||
		t.stats.Selected < 0 || t.stats.Released < 0 || t.stats.Compacts < 0 || t.stats.Begins < 0 ||
		t.stats.Commits < 0 || t.stats.Voids < 0 || t.stats.Aborts < 0 || t.stats.Rejected < 0 ||
		t.stats.Restores < 0 || t.stats.Scanned < 0 {
		return ErrInvariant
	}

	active := 0
	for id, row := range t.routes {
		if id == "" || row == nil || row.route != id || row.region == nil || row.region.name == "" {
			return ErrInvariant
		}
		state := row.region
		if t.regions[state.name] != state || state.routes[id] != row ||
			int(state.id) >= len(t.regionByID) || t.regionByID[state.id] != state ||
			row.id == 0 || int(row.id) >= len(t.routeByID) || t.routeByID[row.id] != row {
			return ErrInvariant
		}
		if row.revision > t.revision {
			return ErrInvariant
		}
		if row.active {
			active++
			if row.latency == 0 || row.generation == 0 || row.heapIndex < 0 || row.heapIndex >= len(state.active) || state.active[row.heapIndex] != row {
				return ErrInvariant
			}
		} else if row.heapIndex != -1 {
			return ErrInvariant
		}
	}
	if active != t.activeCount {
		return ErrInvariant
	}
	for name, state := range t.regions {
		if state == nil || name == "" || state.name != name || state.id == 0 ||
			int(state.id) >= len(t.regionByID) || t.regionByID[state.id] != state {
			return ErrInvariant
		}
		for id, row := range state.routes {
			if t.routes[id] != row {
				return ErrInvariant
			}
		}
		for i, row := range state.active {
			if !row.active || row.region != state || row.heapIndex != i {
				return ErrInvariant
			}
			if i > 0 {
				parent := (i - 1) / 2
				if state.Less(i, parent) {
					return ErrInvariant
				}
			}
		}
	}

	selected := 0
	pins := make(map[*routeRow]int)
	seenUsers := 0
	for _, slot := range t.users.index {
		if slot == 0 {
			continue
		}
		seenUsers++
		rec, key, ok := t.users.recordAt(int(slot - 1))
		if !ok || len(key) == 0 || rec.regionID == 0 || int(rec.regionID) >= len(t.regionByID) ||
			t.regionByID[rec.regionID] == nil || uint64(rec.revision) > t.revision {
			return ErrInvariant
		}
		if route := t.routeForPin(rec); route != nil {
			selected++
			pins[route]++
		}
	}
	if seenUsers != t.users.count {
		return ErrInvariant
	}
	if selected != t.selected {
		return ErrInvariant
	}
	for _, state := range t.regions {
		total := 0
		for _, row := range state.routes {
			want := pins[row]
			count := validRoutePins(row)
			if count != want {
				return ErrInvariant
			}
			total += want
		}
		if total != state.pins {
			return ErrInvariant
		}
	}
	if t.open != nil {
		rec, ok := t.users.find(t.open.user)
		if t.open.user == "" || !ok || int(rec.regionID) >= len(t.regionByID) ||
			t.regionByID[rec.regionID] == nil || t.regionByID[rec.regionID].name != t.open.region ||
			t.open.revision > t.revision {
			return ErrInvariant
		}
	}
	return nil
}

// Snapshot exports the routes, the bindings, the selection pins, the revisions
// and the counters as opaque bytes.
func (t *RegionRouteTable) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	var body snapshotWriter
	body.config(t.cfg)
	body.uint64(t.revision)

	routeIDs := make([]string, 0, len(t.routes))
	for route := range t.routes {
		routeIDs = append(routeIDs, route)
	}
	sort.Strings(routeIDs)
	body.uint32(uint32(len(routeIDs)))
	for _, id := range routeIDs {
		row := t.routes[id]
		body.string(id)
		body.string(row.region.name)
		body.uint64(row.latency)
		body.boolean(row.active)
		body.uint64(row.generation)
		body.uint64(row.revision)
	}

	userIDs := t.users.keys()
	body.uint32(uint32(len(userIDs)))
	for _, id := range userIDs {
		rec, ok := t.users.find(id)
		if !ok || int(rec.regionID) >= len(t.regionByID) || t.regionByID[rec.regionID] == nil {
			return nil, ErrSnapshot
		}
		state := t.regionByID[rec.regionID]
		route := t.routeForPin(rec)
		body.string(id)
		body.string(state.name)
		body.boolean(route != nil)
		if route != nil {
			body.string(route.route)
			body.uint64(route.generation)
		} else {
			body.string("")
			body.uint64(0)
		}
		body.uint64(uint64(rec.revision))
	}

	body.boolean(t.open != nil)
	if t.open != nil {
		body.string(t.open.user)
		body.string(t.open.region)
		body.string(t.open.route)
		body.uint64(t.open.latency)
		body.uint64(t.open.generation)
		body.uint32(uint32(t.open.scanned))
		body.uint64(t.open.revision)
	}

	body.stats(t.stats)
	body.probe(t.lastProbe)
	body.selectReport(t.lastSelect)
	body.expire(t.lastExpire)
	body.compact(t.lastCompact)
	if body.err != nil {
		return nil, ErrSnapshot
	}

	payload := body.Bytes()
	out := make([]byte, snapshotHeaderSize+len(payload))
	copy(out[:8], snapshotMagic[:])
	binary.BigEndian.PutUint64(out[8:16], uint64(len(payload)))
	binary.BigEndian.PutUint32(out[16:20], crc32.ChecksumIEEE(payload))
	copy(out[snapshotHeaderSize:], payload)
	return out, nil
}

// Restore replaces the whole route table with one exported earlier. The bounds,
// the revisions, the routes with their lease generations, the bindings, the
// pins and the counters are restored together; a payload whose route lease
// generation is older than the current one, or whose routes and users are
// missing from the payload, is rejected atomically, as is a malformed payload.
func (t *RegionRouteTable) Restore(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	restored, err := decodeSnapshot(data)
	if err != nil {
		t.stats.Rejected++
		return err
	}

	// A restore may add state, but it may not silently roll back a committed
	// route/user change or resurrect an older lease.
	if restored.revision < t.revision {
		t.stats.Rejected++
		return ErrStaleSnapshot
	}
	for id, current := range t.routes {
		incoming, ok := restored.routes[id]
		if !ok || incoming.region == nil || current.region == nil ||
			incoming.region.name != current.region.name || incoming.generation < current.generation ||
			incoming.revision < current.revision {
			t.stats.Rejected++
			return ErrStaleSnapshot
		}
	}
	for _, id := range t.users.keys() {
		current, ok := t.users.find(id)
		incoming, incomingOK := restored.users.find(id)
		if !ok || !incomingOK || int(current.regionID) >= len(t.regionByID) ||
			int(incoming.regionID) >= len(restored.regionByID) || t.regionByID[current.regionID] == nil ||
			restored.regionByID[incoming.regionID] == nil ||
			t.regionByID[current.regionID].name != restored.regionByID[incoming.regionID].name ||
			uint64(incoming.revision) < uint64(current.revision) {
			t.stats.Rejected++
			return ErrStaleSnapshot
		}
	}

	restored.stats.Restores++
	restored.stats.Routes = len(restored.routes)
	restored.stats.Users = restored.users.count
	restored.stats.SelectedUsers = restored.selected
	restored.stats.Revision = restored.revision

	t.cfg = restored.cfg
	t.revision = restored.revision
	t.routes = restored.routes
	t.routeByID = restored.routeByID
	t.freeRouteID = restored.freeRouteID
	t.users = restored.users
	t.regions = restored.regions
	t.regionByID = restored.regionByID
	t.activeCount = restored.activeCount
	t.selected = restored.selected
	t.routeSerial = restored.routeSerial
	t.open = restored.open
	t.lastProbe = restored.lastProbe
	t.lastSelect = restored.lastSelect
	t.lastExpire = restored.lastExpire
	t.lastCompact = restored.lastCompact
	t.stats = restored.stats
	return nil
}

// Validate checks the internal consistency of the route table.
func (t *RegionRouteTable) Validate() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.validateLocked()
}

// Summary reports the shape of the route table.
func (t *RegionRouteTable) Summary() Summary {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Summary{
		Routes:   len(t.routes),
		Active:   t.activeCount,
		Users:    t.users.count,
		Selected: t.selected,
		Revision: t.revision,
	}
}

// Stats reports the counters of the route table.
func (t *RegionRouteTable) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	stats := t.stats
	stats.Routes = len(t.routes)
	stats.Users = t.users.count
	stats.SelectedUsers = t.selected
	stats.Revision = t.revision
	return stats
}

// LastProbe reports the most recent accepted probe.
func (t *RegionRouteTable) LastProbe() ProbeReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastProbe
}

// LastSelect reports the most recent accepted selection.
func (t *RegionRouteTable) LastSelect() SelectReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastSelect
}

// LastExpire reports the most recent accepted expiry.
func (t *RegionRouteTable) LastExpire() ExpireReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastExpire
}

// LastCompact reports the most recent accepted compaction.
func (t *RegionRouteTable) LastCompact() CompactReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastCompact
}

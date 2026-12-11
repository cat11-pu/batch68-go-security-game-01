package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
)

// Errors reported by the migration guard.
var (
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrConnectionExists   = errors.New("connection already registered")
	ErrConnectionNotFound = errors.New("connection not found")
	ErrConnectionClosed   = errors.New("connection is closed")
	ErrConnectionCap      = errors.New("connection capacity exhausted")
	ErrCIDUnknown         = errors.New("connection id unknown")
	ErrCIDRetired         = errors.New("connection id retired")
	ErrCIDCap             = errors.New("connection id capacity exhausted")
	ErrLastCID            = errors.New("last active connection id")
	ErrPathExists         = errors.New("path already opened")
	ErrPathNotFound       = errors.New("path not found")
	ErrPathAbandoned      = errors.New("path abandoned")
	ErrPathNotValidated   = errors.New("path not validated")
	ErrPathNotChallenged  = errors.New("path has no probe")
	ErrPathActive         = errors.New("path is the active path")
	ErrPathCap            = errors.New("path capacity exhausted")
	ErrAmplification      = errors.New("amplification limit reached")
	ErrBadSnapshot        = errors.New("malformed snapshot")
)

// Connection states kept by the guard.
const (
	ConnOpen   = "open"
	ConnClosed = "closed"
)

// Connection id states kept by the guard.
const (
	CIDActive  = "active"
	CIDRetired = "retired"
)

// Path states kept by the guard.
const (
	PathProbing   = "probing"
	PathValidated = "validated"
	PathActive    = "active"
	PathAbandoned = "abandoned"
)

const (
	connShardBits  = 6
	connShardCount = 1 << connShardBits
	maxPathCompare = 16
)

// GuardConfig bounds one migration guard.
type GuardConfig struct {
	MaxConnections        int
	MaxPathsPerConnection int
	MaxCIDsPerConnection  int
	MaxComparisons        int
	AmplificationFactor   int64
}

// Connection is the externally visible state of one migrated connection.
type Connection struct {
	ID         string
	PeerCID    string
	ActivePath string
	State      string
	CIDCount   int
	PathCount  int
}

// ConnectionID is one connection id issued for a connection.
type ConnectionID struct {
	Value      string
	Connection string
	Sequence   uint64
	State      string
}

// PathState is the validation state of one network path.
type PathState struct {
	Connection string
	Path       string
	State      string
	Received   int64
	Sent       int64
	Probes     int
}

// GuardStats counts the activity of one guard.
type GuardStats struct {
	Connections          int
	Closed               int
	CIDs                 int
	RetiredCIDs          int
	Paths                int
	Validated            int
	Migrations           int
	Blocked              int
	AmplificationRejects int
	Comparisons          int
}

// MigrationGuard tracks connection ids, candidate paths and the anti
// amplification budget of every path that has not been validated yet.
//
// Connections live in independent shards, and each connection has its own
// lock. A decision for one connection therefore never queues behind work on
// unrelated connections. The single active pointer in a connection entry is
// the source of truth for path ownership.
type MigrationGuard struct {
	stateMu   sync.RWMutex
	cfg       GuardConfig
	seq       atomic.Uint64
	shards    *[connShardCount]connectionShard
	stats     guardCounters
	openConns atomic.Int64
}

type connectionShard struct {
	mu    sync.RWMutex
	conns map[string]*connectionEntry
}

// connectionEntry is one connection and the state that is not part of its
// public view.
type connectionEntry struct {
	mu sync.Mutex

	conn      Connection
	active    *pathEntry
	activeCID int
	livePaths int

	cids  []*cidEntry
	paths []*pathEntry

	// The maps are only installed once linear scanning would exceed the
	// comparison bound. Small connections therefore do not pay for maps.
	cidIndex  map[string]*cidEntry
	pathIndex map[string]*pathEntry
}

// cidEntry is one connection id.
type cidEntry struct {
	value    string
	sequence uint64
	state    string
}

// pathEntry is one path and its probe accounting. Accounting is deliberately
// attached to the path entry, not to the connection's active path: late bytes
// on an old path can never extend the budget of a new path.
type pathEntry struct {
	path     string
	state    string
	received int64
	sent     int64
	probes   int
}

type guardCounters struct {
	connections          atomic.Int64
	closed               atomic.Int64
	cids                 atomic.Int64
	retiredCIDs          atomic.Int64
	paths                atomic.Int64
	validated            atomic.Int64
	migrations           atomic.Int64
	blocked              atomic.Int64
	amplificationRejects atomic.Int64
	comparisons          atomic.Int64
}

// NewMigrationGuard builds an empty guard with the given bounds.
func NewMigrationGuard(cfg GuardConfig) *MigrationGuard {
	g := &MigrationGuard{cfg: cfg}
	g.seq.Store(1)
	g.shards = newShardTable()
	return g
}

func newShardTable() *[connShardCount]connectionShard {
	shards := new([connShardCount]connectionShard)
	for i := range shards {
		shards[i].conns = make(map[string]*connectionEntry)
	}
	return shards
}

// Configure replaces the bounds of the guard.
func (g *MigrationGuard) Configure(cfg GuardConfig) error {
	if !validGuardConfig(cfg) {
		return ErrInvalidArgument
	}
	g.stateMu.Lock()
	g.cfg = cfg
	g.stateMu.Unlock()
	return nil
}

// Config returns the bounds the guard was built with.
func (g *MigrationGuard) Config() GuardConfig {
	g.stateMu.RLock()
	cfg := g.cfg
	g.stateMu.RUnlock()
	return cfg
}

// Sequence reports the next logical sequence number.
func (g *MigrationGuard) Sequence() uint64 {
	return g.seq.Load()
}

// RegisterConnection records one connection and its initial peer connection
// id.
func (g *MigrationGuard) RegisterConnection(id, peerCID string) (Connection, error) {
	if id == "" || peerCID == "" {
		return Connection{}, ErrInvalidArgument
	}

	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	shard := g.shardFor(id)
	shard.mu.Lock()
	if shard.conns[id] != nil {
		shard.mu.Unlock()
		return Connection{}, ErrConnectionExists
	}
	for {
		current := g.stats.connections.Load()
		if current >= int64(g.cfg.MaxConnections) {
			shard.mu.Unlock()
			return Connection{}, ErrConnectionCap
		}
		if g.stats.connections.CompareAndSwap(current, current+1) {
			break
		}
	}

	seq := g.nextSequence()
	entry := &connectionEntry{
		conn: Connection{
			ID:       id,
			PeerCID:  peerCID,
			State:    ConnOpen,
			CIDCount: 1,
		},
		activeCID: 1,
	}
	entry.cids = append(entry.cids, &cidEntry{value: peerCID, sequence: seq, state: CIDActive})
	shard.conns[id] = entry
	shard.mu.Unlock()

	g.stats.cids.Add(1)
	g.openConns.Add(1)
	return entry.conn, nil
}

// Connection returns the public view of one connection.
func (g *MigrationGuard) Connection(id string) (Connection, bool) {
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(id)
	if entry == nil {
		return Connection{}, false
	}
	entry.mu.Lock()
	conn := entry.conn
	entry.mu.Unlock()
	return conn, true
}

// Connections reports how many connections are registered.
func (g *MigrationGuard) Connections() int {
	return int(g.stats.connections.Load())
}

// ActiveConnections reports how many connections are still open.
func (g *MigrationGuard) ActiveConnections() int {
	return int(g.openConns.Load())
}

// IssueCID adds one connection id to an open connection.
func (g *MigrationGuard) IssueCID(connection string) (ConnectionID, error) {
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return ConnectionID{}, ErrConnectionNotFound
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.conn.State == ConnClosed {
		return ConnectionID{}, ErrConnectionClosed
	}

	limit := g.compareLimit()
	seq := g.nextSequence()
	value := fmt.Sprintf("cid-%d", seq)
	for entry.findCID(value, limit, &g.stats) != nil {
		seq = g.nextSequence()
		value = fmt.Sprintf("cid-%d", seq)
	}
	if entry.activeCID >= g.cfg.MaxCIDsPerConnection {
		return ConnectionID{}, ErrCIDCap
	}

	cid := &cidEntry{value: value, sequence: seq, state: CIDActive}
	entry.cids = append(entry.cids, cid)
	entry.maybeBuildCIDIndex(limit)
	entry.activeCID++
	entry.conn.CIDCount = entry.activeCID
	g.stats.cids.Add(1)
	return entry.publicCID(cid), nil
}

// RetireCID retires one connection id of a connection.
func (g *MigrationGuard) RetireCID(connection, cid string) error {
	if cid == "" {
		return ErrInvalidArgument
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return ErrConnectionNotFound
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.conn.State == ConnClosed {
		return ErrConnectionClosed
	}
	item := entry.findCID(cid, g.compareLimit(), &g.stats)
	if item == nil {
		return ErrCIDUnknown
	}
	if item.state == CIDRetired {
		return ErrCIDRetired
	}
	if entry.activeCID <= 1 {
		return ErrLastCID
	}

	item.state = CIDRetired
	entry.activeCID--
	entry.conn.CIDCount = entry.activeCID
	g.stats.cids.Add(-1)
	g.stats.retiredCIDs.Add(1)
	return nil
}

// ValidateCID reports whether a connection id may still be used.
func (g *MigrationGuard) ValidateCID(connection, cid string) bool {
	if cid == "" {
		return false
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return false
	}
	entry.mu.Lock()
	valid := entry.conn.State == ConnOpen
	if valid {
		item := entry.findCID(cid, g.compareLimit(), &g.stats)
		valid = item != nil && item.state == CIDActive
	}
	entry.mu.Unlock()
	return valid
}

// CIDState reports the state of one connection id.
func (g *MigrationGuard) CIDState(connection, cid string) (string, bool) {
	if cid == "" {
		return "", false
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return "", false
	}
	entry.mu.Lock()
	item := entry.findCID(cid, g.compareLimit(), &g.stats)
	if item == nil {
		entry.mu.Unlock()
		return "", false
	}
	state := item.state
	entry.mu.Unlock()
	return state, true
}

// CIDCount reports how many active connection ids one connection holds.
func (g *MigrationGuard) CIDCount(connection string) int {
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return 0
	}
	entry.mu.Lock()
	count := entry.activeCID
	entry.mu.Unlock()
	return count
}

// OpenPath adds one candidate path to an open connection.
func (g *MigrationGuard) OpenPath(connection, path string) (PathState, error) {
	if path == "" {
		return PathState{}, ErrInvalidArgument
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return PathState{}, ErrConnectionNotFound
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.conn.State == ConnClosed {
		return PathState{}, ErrConnectionClosed
	}
	limit := g.compareLimit()
	if existing := entry.findPath(path, limit, &g.stats); existing != nil {
		if existing.state == PathAbandoned {
			return PathState{}, ErrPathExists
		}
		return entry.publicPath(existing), nil
	}
	if entry.livePaths >= g.cfg.MaxPathsPerConnection {
		return PathState{}, ErrPathCap
	}

	item := &pathEntry{path: path, state: PathProbing}
	entry.paths = append(entry.paths, item)
	entry.maybeBuildPathIndex(limit)
	entry.livePaths++
	entry.conn.PathCount = entry.livePaths
	g.stats.paths.Add(1)
	return entry.publicPath(item), nil
}

// Path returns the state of one path.
func (g *MigrationGuard) Path(connection, path string) (PathState, bool) {
	if path == "" {
		return PathState{}, false
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return PathState{}, false
	}
	entry.mu.Lock()
	item := entry.findPath(path, g.compareLimit(), &g.stats)
	if item == nil {
		entry.mu.Unlock()
		return PathState{}, false
	}
	state := entry.publicPath(item)
	entry.mu.Unlock()
	return state, true
}

// PathsOf lists the paths of one connection in ascending order.
func (g *MigrationGuard) PathsOf(connection string) []string {
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return nil
	}
	entry.mu.Lock()
	paths := make([]string, 0, entry.livePaths)
	for _, item := range entry.paths {
		if item.state != PathAbandoned {
			paths = append(paths, item.path)
		}
	}
	entry.mu.Unlock()
	sort.Strings(paths)
	return paths
}

// ReceiveBytes records bytes received on one path and extends its anti
// amplification budget.
func (g *MigrationGuard) ReceiveBytes(connection, path string, bytes int64) (PathState, error) {
	if path == "" || bytes <= 0 {
		return PathState{}, ErrInvalidArgument
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return PathState{}, ErrConnectionNotFound
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.conn.State == ConnClosed {
		return PathState{}, ErrConnectionClosed
	}
	item := entry.findPath(path, g.compareLimit(), &g.stats)
	if item == nil {
		return PathState{}, ErrPathNotFound
	}
	if item.state == PathAbandoned {
		return PathState{}, ErrPathAbandoned
	}
	item.received = saturatingAdd(item.received, bytes)
	return entry.publicPath(item), nil
}

// SendProbe records probe bytes sent on one path under the anti amplification
// budget.
func (g *MigrationGuard) SendProbe(connection, path string, bytes int64) (PathState, error) {
	if path == "" || bytes <= 0 {
		return PathState{}, ErrInvalidArgument
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return PathState{}, ErrConnectionNotFound
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.conn.State == ConnClosed {
		return PathState{}, ErrConnectionClosed
	}
	item := entry.findPath(path, g.compareLimit(), &g.stats)
	if item == nil {
		return PathState{}, ErrPathNotFound
	}
	if item.state == PathAbandoned {
		return PathState{}, ErrPathAbandoned
	}
	if item.state == PathProbing {
		if bytes > allowance(item, g.cfg.AmplificationFactor) {
			g.stats.amplificationRejects.Add(1)
			return PathState{}, ErrAmplification
		}
	}
	item.sent = saturatingAdd(item.sent, bytes)
	item.probes++
	return entry.publicPath(item), nil
}

// RemainingAllowance reports how many probe bytes may still be sent on a path
// before it is validated.
func (g *MigrationGuard) RemainingAllowance(connection, path string) int64 {
	if path == "" {
		return 0
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return 0
	}
	entry.mu.Lock()
	item := entry.findPath(path, g.compareLimit(), &g.stats)
	var remaining int64
	if item != nil && item.state == PathProbing {
		remaining = allowance(item, g.cfg.AmplificationFactor)
	}
	entry.mu.Unlock()
	return remaining
}

// ConfirmPath marks one probed path as validated.
func (g *MigrationGuard) ConfirmPath(connection, path string) (PathState, error) {
	if path == "" {
		return PathState{}, ErrInvalidArgument
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return PathState{}, ErrConnectionNotFound
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.conn.State == ConnClosed {
		return PathState{}, ErrConnectionClosed
	}
	item := entry.findPath(path, g.compareLimit(), &g.stats)
	if item == nil {
		return PathState{}, ErrPathNotFound
	}
	switch item.state {
	case PathAbandoned:
		return PathState{}, ErrPathAbandoned
	case PathProbing:
		if item.probes == 0 {
			return PathState{}, ErrPathNotChallenged
		}
		item.state = PathValidated
		g.stats.validated.Add(1)
	case PathValidated, PathActive:
		// Confirmation is idempotent once the path has reached a validated
		// state. This also lets a standby path be reconfirmed safely.
	default:
		return PathState{}, ErrInvalidArgument
	}
	return entry.publicPath(item), nil
}

// Migrate makes one validated path the active path of a connection.
func (g *MigrationGuard) Migrate(connection, path string) (Connection, error) {
	if path == "" {
		g.stats.blocked.Add(1)
		return Connection{}, ErrInvalidArgument
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		g.stats.blocked.Add(1)
		return Connection{}, ErrConnectionNotFound
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.conn.State == ConnClosed {
		g.stats.blocked.Add(1)
		return Connection{}, ErrConnectionClosed
	}
	item := entry.findPath(path, g.compareLimit(), &g.stats)
	if item == nil {
		g.stats.blocked.Add(1)
		return Connection{}, ErrPathNotFound
	}
	switch item.state {
	case PathAbandoned:
		g.stats.blocked.Add(1)
		return Connection{}, ErrPathAbandoned
	case PathActive:
		g.stats.blocked.Add(1)
		return Connection{}, ErrPathActive
	case PathValidated:
		// Eligible.
	default:
		g.stats.blocked.Add(1)
		return Connection{}, ErrPathNotValidated
	}

	// Moving the pointer is the single atomic truth change. The previous
	// path immediately becomes a validated standby and can be migrated back.
	if entry.active != nil && entry.active != item {
		entry.active.state = PathValidated
	}
	item.state = PathActive
	entry.active = item
	entry.conn.ActivePath = item.path
	g.stats.migrations.Add(1)
	return entry.conn, nil
}

// AbandonPath retires one path that is not active.
func (g *MigrationGuard) AbandonPath(connection, path string) error {
	if path == "" {
		return ErrInvalidArgument
	}
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return ErrConnectionNotFound
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.conn.State == ConnClosed {
		return ErrConnectionClosed
	}
	item := entry.findPath(path, g.compareLimit(), &g.stats)
	if item == nil {
		return ErrPathNotFound
	}
	switch item.state {
	case PathAbandoned:
		return ErrPathAbandoned
	case PathActive:
		return ErrPathActive
	case PathValidated:
		g.stats.validated.Add(-1)
	}
	item.state = PathAbandoned
	entry.livePaths--
	entry.conn.PathCount = entry.livePaths
	g.stats.paths.Add(-1)
	return nil
}

// ActivePath returns the path currently carrying traffic for a connection.
func (g *MigrationGuard) ActivePath(connection string) (PathState, bool) {
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(connection)
	if entry == nil {
		return PathState{}, false
	}
	entry.mu.Lock()
	item := entry.active
	if item == nil || entry.conn.State != ConnOpen || item.state != PathActive {
		entry.mu.Unlock()
		return PathState{}, false
	}
	state := entry.publicPath(item)
	entry.mu.Unlock()
	return state, true
}

// CloseConnection closes one connection and retires its connection ids.
func (g *MigrationGuard) CloseConnection(id string) error {
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	entry := g.lookupConnection(id)
	if entry == nil {
		return ErrConnectionNotFound
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.conn.State == ConnClosed {
		return ErrConnectionClosed
	}

	validated := 0
	for _, item := range entry.paths {
		if item.state == PathValidated || item.state == PathActive {
			validated++
		}
		if item.state != PathAbandoned {
			item.state = PathAbandoned
		}
	}
	g.stats.paths.Add(int64(-entry.livePaths))
	g.stats.validated.Add(int64(-validated))
	entry.livePaths = 0
	entry.conn.PathCount = 0
	entry.active = nil
	entry.conn.ActivePath = ""

	retired := 0
	for _, item := range entry.cids {
		if item.state == CIDActive {
			item.state = CIDRetired
			retired++
		}
	}
	g.stats.cids.Add(int64(-retired))
	g.stats.retiredCIDs.Add(int64(retired))
	entry.activeCID = 0
	entry.conn.CIDCount = 0

	entry.conn.State = ConnClosed
	g.stats.closed.Add(1)
	g.openConns.Add(-1)
	return nil
}

// Stats reports the counters of the guard.
func (g *MigrationGuard) Stats() GuardStats {
	return GuardStats{
		Connections:          int(g.stats.connections.Load()),
		Closed:               int(g.stats.closed.Load()),
		CIDs:                 int(g.stats.cids.Load()),
		RetiredCIDs:          int(g.stats.retiredCIDs.Load()),
		Paths:                int(g.stats.paths.Load()),
		Validated:            int(g.stats.validated.Load()),
		Migrations:           int(g.stats.migrations.Load()),
		Blocked:              int(g.stats.blocked.Load()),
		AmplificationRejects: int(g.stats.amplificationRejects.Load()),
		Comparisons:          int(g.stats.comparisons.Load()),
	}
}

// Snapshot exports connections, connection ids, paths and counters.
func (g *MigrationGuard) Snapshot() ([]byte, error) {
	// An exclusive state lock gives the exported arrays one consistent cut,
	// while ordinary path operations only take the shared side.
	g.stateMu.Lock()
	snap := guardSnapshot{Config: g.cfg, Seq: g.seq.Load()}
	for i := range g.shards {
		shard := &g.shards[i]
		shard.mu.RLock()
		for _, entry := range shard.conns {
			entry.mu.Lock()
			snap.Connections = append(snap.Connections, entry.conn)
			for _, cid := range entry.cids {
				snap.CIDs = append(snap.CIDs, entry.publicCID(cid))
			}
			for _, path := range entry.paths {
				snap.Paths = append(snap.Paths, entry.publicPath(path))
			}
			entry.mu.Unlock()
		}
		shard.mu.RUnlock()
	}
	snap.Stats = g.statsNoLock()
	g.stateMu.Unlock()

	sort.Slice(snap.Connections, func(i, j int) bool { return snap.Connections[i].ID < snap.Connections[j].ID })
	sort.Slice(snap.CIDs, func(i, j int) bool {
		if snap.CIDs[i].Connection != snap.CIDs[j].Connection {
			return snap.CIDs[i].Connection < snap.CIDs[j].Connection
		}
		if snap.CIDs[i].Sequence != snap.CIDs[j].Sequence {
			return snap.CIDs[i].Sequence < snap.CIDs[j].Sequence
		}
		return snap.CIDs[i].Value < snap.CIDs[j].Value
	})
	sort.Slice(snap.Paths, func(i, j int) bool {
		if snap.Paths[i].Connection != snap.Paths[j].Connection {
			return snap.Paths[i].Connection < snap.Paths[j].Connection
		}
		return snap.Paths[i].Path < snap.Paths[j].Path
	})
	return marshalGuardSnapshot(snap)
}

func (g *MigrationGuard) statsNoLock() GuardStats {
	return GuardStats{
		Connections:          int(g.stats.connections.Load()),
		Closed:               int(g.stats.closed.Load()),
		CIDs:                 int(g.stats.cids.Load()),
		RetiredCIDs:          int(g.stats.retiredCIDs.Load()),
		Paths:                int(g.stats.paths.Load()),
		Validated:            int(g.stats.validated.Load()),
		Migrations:           int(g.stats.migrations.Load()),
		Blocked:              int(g.stats.blocked.Load()),
		AmplificationRejects: int(g.stats.amplificationRejects.Load()),
		Comparisons:          int(g.stats.comparisons.Load()),
	}
}

// Restore replaces the whole guard state with a snapshot.
func (g *MigrationGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap guardSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	shards, seq, stats, open, err := buildRestoredState(snap)
	if err != nil {
		return ErrBadSnapshot
	}

	g.stateMu.Lock()
	g.cfg = snap.Config
	g.seq.Store(seq)
	g.shards = shards
	g.openConns.Store(open)
	g.stats.connections.Store(int64(stats.Connections))
	g.stats.closed.Store(int64(stats.Closed))
	g.stats.cids.Store(int64(stats.CIDs))
	g.stats.retiredCIDs.Store(int64(stats.RetiredCIDs))
	g.stats.paths.Store(int64(stats.Paths))
	g.stats.validated.Store(int64(stats.Validated))
	g.stats.migrations.Store(int64(stats.Migrations))
	g.stats.blocked.Store(int64(stats.Blocked))
	g.stats.amplificationRejects.Store(int64(stats.AmplificationRejects))
	g.stats.comparisons.Store(int64(stats.Comparisons))
	g.stateMu.Unlock()
	return nil
}

func buildRestoredState(snap guardSnapshot) (*[connShardCount]connectionShard, uint64, GuardStats, int64, error) {
	shards := newShardTable()
	if !validGuardConfig(snap.Config) || snap.Seq == 0 {
		return shards, 0, GuardStats{}, 0, ErrBadSnapshot
	}

	conns := make(map[string]*connectionEntry, len(snap.Connections))
	for _, stored := range snap.Connections {
		if stored.ID == "" || stored.PeerCID == "" || stored.CIDCount < 0 || stored.PathCount < 0 {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		if stored.State != ConnOpen && stored.State != ConnClosed {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		if conns[stored.ID] != nil {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		entry := &connectionEntry{conn: stored}
		conns[stored.ID] = entry
		shard := connectionShardIndex(stored.ID)
		shards[shard].conns[stored.ID] = entry
	}

	seenCIDs := make(map[string]struct{}, len(snap.CIDs))
	seenSequences := make(map[uint64]struct{}, len(snap.CIDs))
	var maxSequence uint64
	for _, stored := range snap.CIDs {
		entry := conns[stored.Connection]
		if entry == nil || stored.Value == "" || stored.Sequence == 0 {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		if stored.State != CIDActive && stored.State != CIDRetired {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		key := stored.Connection + "\x00" + stored.Value
		if _, exists := seenCIDs[key]; exists {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		if _, exists := seenSequences[stored.Sequence]; exists {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		seenCIDs[key] = struct{}{}
		seenSequences[stored.Sequence] = struct{}{}
		if stored.Sequence > maxSequence {
			maxSequence = stored.Sequence
		}
		item := &cidEntry{value: stored.Value, sequence: stored.Sequence, state: stored.State}
		entry.cids = append(entry.cids, item)
		if stored.State == CIDActive {
			entry.activeCID++
		}
	}
	if maxSequence >= snap.Seq {
		return shards, 0, GuardStats{}, 0, ErrBadSnapshot
	}

	seenPaths := make(map[string]struct{}, len(snap.Paths))
	for _, stored := range snap.Paths {
		entry := conns[stored.Connection]
		if entry == nil || stored.Path == "" || stored.Received < 0 || stored.Sent < 0 || stored.Probes < 0 {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		if stored.State != PathProbing && stored.State != PathValidated && stored.State != PathActive && stored.State != PathAbandoned {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		key := stored.Connection + "\x00" + stored.Path
		if _, exists := seenPaths[key]; exists {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		seenPaths[key] = struct{}{}
		if stored.State == PathProbing && stored.Sent > amplificationLimit(stored.Received, snap.Config.AmplificationFactor) {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		if stored.State == PathActive && entry.active != nil {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		item := &pathEntry{
			path:     stored.Path,
			state:    stored.State,
			received: stored.Received,
			sent:     stored.Sent,
			probes:   stored.Probes,
		}
		entry.paths = append(entry.paths, item)
		if stored.State != PathAbandoned {
			entry.livePaths++
		}
		if stored.State == PathActive {
			entry.active = item
		}
	}

	stats := GuardStats{
		Connections:          len(snap.Connections),
		Closed:               snap.Stats.Closed,
		CIDs:                 snap.Stats.CIDs,
		RetiredCIDs:          snap.Stats.RetiredCIDs,
		Paths:                snap.Stats.Paths,
		Validated:            snap.Stats.Validated,
		Migrations:           snap.Stats.Migrations,
		Blocked:              snap.Stats.Blocked,
		AmplificationRejects: snap.Stats.AmplificationRejects,
		Comparisons:          snap.Stats.Comparisons,
	}
	if snap.Stats.Connections != stats.Connections ||
		stats.Closed < 0 || stats.CIDs < 0 || stats.RetiredCIDs < 0 || stats.Paths < 0 || stats.Validated < 0 ||
		stats.Migrations < 0 || stats.Blocked < 0 || stats.AmplificationRejects < 0 || stats.Comparisons < 0 {
		return shards, 0, GuardStats{}, 0, ErrBadSnapshot
	}

	var activeCIDs, retiredCIDs, livePaths, validated, closed, open int
	for _, entry := range conns {
		if entry.conn.CIDCount != entry.activeCID || entry.conn.PathCount != entry.livePaths {
			return shards, 0, GuardStats{}, 0, ErrBadSnapshot
		}
		switch entry.conn.State {
		case ConnOpen:
			open++
			if entry.activeCID == 0 {
				return shards, 0, GuardStats{}, 0, ErrBadSnapshot
			}
			if entry.active == nil && entry.conn.ActivePath != "" {
				return shards, 0, GuardStats{}, 0, ErrBadSnapshot
			}
			if entry.active != nil && (entry.conn.ActivePath != entry.active.path || entry.active.state != PathActive) {
				return shards, 0, GuardStats{}, 0, ErrBadSnapshot
			}
		case ConnClosed:
			closed++
			if entry.activeCID != 0 || entry.active != nil || entry.conn.ActivePath != "" || entry.livePaths != 0 {
				return shards, 0, GuardStats{}, 0, ErrBadSnapshot
			}
		}
		activeCIDs += entry.activeCID
		for _, item := range entry.cids {
			if item.state == CIDRetired {
				retiredCIDs++
			}
		}
		for _, item := range entry.paths {
			if item.state == PathAbandoned {
				continue
			}
			livePaths++
			if item.state == PathValidated || item.state == PathActive {
				validated++
			}
			if item.state == PathProbing && item.sent > amplificationLimit(item.received, snap.Config.AmplificationFactor) {
				return shards, 0, GuardStats{}, 0, ErrBadSnapshot
			}
		}
		limit := compareLimitForConfig(snap.Config)
		entry.maybeBuildCIDIndex(limit)
		entry.maybeBuildPathIndex(limit)
	}
	if stats.Closed != closed || stats.CIDs != activeCIDs || stats.RetiredCIDs != retiredCIDs ||
		stats.Paths != livePaths || stats.Validated != validated {
		return shards, 0, GuardStats{}, 0, ErrBadSnapshot
	}
	return shards, snap.Seq, stats, int64(open), nil
}

// guardSnapshot is the serialized form written by Snapshot.
type guardSnapshot struct {
	Config      GuardConfig
	Seq         uint64
	Connections []Connection
	CIDs        []ConnectionID
	Paths       []PathState
	Stats       GuardStats
}

// marshalGuardSnapshot encodes a snapshot.
func marshalGuardSnapshot(snap guardSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validGuardConfig reports whether the bounds are usable.
func validGuardConfig(cfg GuardConfig) bool {
	return cfg.MaxConnections > 0 && cfg.MaxPathsPerConnection > 0 && cfg.MaxCIDsPerConnection > 0 && cfg.MaxComparisons > 0 && cfg.AmplificationFactor > 0
}

func (g *MigrationGuard) nextSequence() uint64 {
	return g.seq.Add(1) - 1
}

func (g *MigrationGuard) compareLimit() int {
	return compareLimitForConfig(g.cfg)
}

func compareLimitForConfig(cfg GuardConfig) int {
	limit := cfg.MaxComparisons
	if limit > maxPathCompare {
		limit = maxPathCompare
	}
	if limit < 1 {
		limit = 1
	}
	return limit
}

func connectionShardIndex(id string) int {
	// FNV-1a is sufficient here and avoids allocating a hash state per call.
	var hash uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		hash ^= uint32(id[i])
		hash *= 16777619
	}
	return int(hash >> (32 - connShardBits))
}

func (g *MigrationGuard) shardFor(id string) *connectionShard {
	return &g.shards[connectionShardIndex(id)]
}

func (g *MigrationGuard) lookupConnection(id string) *connectionEntry {
	shard := g.shardFor(id)
	shard.mu.RLock()
	entry := shard.conns[id]
	shard.mu.RUnlock()
	return entry
}

func (e *connectionEntry) publicCID(item *cidEntry) ConnectionID {
	return ConnectionID{Value: item.value, Connection: e.conn.ID, Sequence: item.sequence, State: item.state}
}

func (e *connectionEntry) publicPath(item *pathEntry) PathState {
	return PathState{
		Connection: e.conn.ID,
		Path:       item.path,
		State:      item.state,
		Received:   item.received,
		Sent:       item.sent,
		Probes:     item.probes,
	}
}

func (e *connectionEntry) findCID(value string, limit int, stats *guardCounters) *cidEntry {
	e.maybeBuildCIDIndex(limit)
	if e.cidIndex != nil {
		stats.comparisons.Add(1)
		return e.cidIndex[value]
	}
	for _, item := range e.cids {
		stats.comparisons.Add(1)
		if item.value == value {
			return item
		}
	}
	return nil
}

func (e *connectionEntry) findPath(path string, limit int, stats *guardCounters) *pathEntry {
	e.maybeBuildPathIndex(limit)
	if e.pathIndex != nil {
		stats.comparisons.Add(1)
		return e.pathIndex[path]
	}
	for _, item := range e.paths {
		stats.comparisons.Add(1)
		if item.path == path {
			return item
		}
	}
	return nil
}

func (e *connectionEntry) maybeBuildCIDIndex(limit int) {
	if e.cidIndex != nil || len(e.cids) <= limit {
		return
	}
	e.cidIndex = make(map[string]*cidEntry, len(e.cids))
	for _, item := range e.cids {
		e.cidIndex[item.value] = item
	}
}

func (e *connectionEntry) maybeBuildPathIndex(limit int) {
	if e.pathIndex != nil || len(e.paths) <= limit {
		return
	}
	e.pathIndex = make(map[string]*pathEntry, len(e.paths))
	for _, item := range e.paths {
		e.pathIndex[item.path] = item
	}
}

func allowance(item *pathEntry, factor int64) int64 {
	limit := amplificationLimit(item.received, factor)
	if item.sent >= limit {
		return 0
	}
	return limit - item.sent
}

func amplificationLimit(received, factor int64) int64 {
	if received <= 0 || factor <= 0 {
		return 0
	}
	const maxInt64 = int64(^uint64(0) >> 1)
	if received > maxInt64/factor {
		return maxInt64
	}
	return received * factor
}

func saturatingAdd(a, b int64) int64 {
	const maxInt64 = int64(^uint64(0) >> 1)
	if b > 0 && a > maxInt64-b {
		return maxInt64
	}
	return a + b
}

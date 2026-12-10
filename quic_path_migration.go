package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the QUIC path ledger.
var (
	ErrConfig           = errors.New("invalid quic path config")
	ErrArgument         = errors.New("invalid quic path argument")
	ErrUnknownConn      = errors.New("unknown connection")
	ErrDuplicateConn    = errors.New("connection already registered")
	ErrConnLimit        = errors.New("connection table full")
	ErrUnknownPath      = errors.New("unknown path")
	ErrDuplicatePath    = errors.New("path already registered")
	ErrPathLimit        = errors.New("path table full")
	ErrPathCurrent      = errors.New("path is already current")
	ErrPathNotCurrent   = errors.New("path is not the current path")
	ErrPathNotValidated = errors.New("path has not been validated")
	ErrPathRetired      = errors.New("path has been retired")
	ErrStaleKey         = errors.New("stale path key generation")
	ErrMigrationLimit   = errors.New("migration table full")
	ErrUnknownTicket    = errors.New("unknown migration ticket")
	ErrTicketCommitted  = errors.New("migration already committed")
	ErrSnapshot         = errors.New("malformed quic path snapshot")
	ErrInvariant        = errors.New("quic path invariant violated")
)

// Config bounds one QUIC path ledger. EvictBatch is the number of paths one
// eviction pass may drop.
type Config struct {
	MaxConnections int // connections the ledger may hold
	MaxPaths       int // paths one connection may hold
	MaxMigrations  int // pending migration tickets retained
	EvictBatch     int // paths one eviction pass may drop
	MaxScan        int // entries one operation may inspect
}

// PathSpec declares one network path.
type PathSpec struct {
	Name    string
	Address string
}

// ConnView reports one connection.
type ConnView struct {
	ID            string
	Current       string
	KeyGeneration uint64
	Paths         int
	DataSent      int64
	Revision      uint64
}

// PathView reports one path of one connection.
type PathView struct {
	Conn          string
	Name          string
	Address       string
	State         string
	KeyGeneration uint64
	DataSent      int64
	Revision      uint64
}

// PathReport is the outcome of one accepted path registration or validation.
type PathReport struct {
	Conn          string
	Path          string
	State         string
	KeyGeneration uint64
	Paths         int
	Scanned       int
	Revision      uint64
}

// MigrationTicket is the reservation returned by the first stage of a
// migration.
type MigrationTicket struct {
	ID             string
	Conn           string
	FromPath       string
	ToPath         string
	FromGeneration uint64
	KeyGeneration  uint64
	Pending        bool
	Revision       uint64
}

// MigrationReceipt is the outcome of one committed migration.
type MigrationReceipt struct {
	ID            string
	Conn          string
	FromPath      string
	ToPath        string
	KeyGeneration uint64
	Paths         int
	Revision      uint64
}

// DataReceipt is the outcome of one accepted data send.
type DataReceipt struct {
	Conn          string
	Path          string
	Address       string
	KeyGeneration uint64
	Bytes         int64
	DataSent      int64
	Scanned       int
	Revision      uint64
}

// EvictReport describes one eviction pass.
type EvictReport struct {
	Conn     string
	Evicted  []string
	Paths    int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Connections int
	Paths       int
	Validated   int
	Retired     int
	DataSent    int64
	Revision    uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Opens       int64
	Adds        int64
	Validates   int64
	Begins      int64
	Commits     int64
	Sends       int64
	Evictions   int64
	Rejected    int64
	Restores    int64
	Connections int
	Paths       int
	DataSent    int64
	Scanned     int
	Revision    uint64
}

// pathRow is one path of one connection.
type pathRow struct {
	name          string
	address       string
	state         string
	keyGeneration uint64
	dataSent      int64
	revision      uint64
}

// connRow is one connection.
type connRow struct {
	id            string
	current       string
	keyGeneration uint64
	paths         map[string]*pathRow
	dataSent      int64
	revision      uint64
}

// ticketRow is one two-stage migration reservation.
type ticketRow struct {
	id             string
	conn           string
	fromPath       string
	toPath         string
	fromGeneration uint64
	keyGeneration  uint64
	pending        bool
	revision       uint64
}

// QUICPathMigration arbitrates the connection table, the per-connection path
// table and the migration reservations. The path table keeps the validation
// state and key generation of every path; the reservation table keeps the
// checked path and generation of every migration that has not committed yet.
// Both subsystems share one connection cap, one path cap, one eviction batch and
// one set of counters.
type QUICPathMigration struct {
	cfg Config

	mu         sync.Mutex
	revision   uint64
	nextTicket uint64
	conns      map[string]*connRow
	tickets    map[string]*ticketRow
	stats      Stats
	lastPath   PathReport
	lastTicket MigrationTicket
	lastCommit MigrationReceipt
	lastData   DataReceipt
	lastEvict  EvictReport
}

// NewQUICPathMigration builds an empty ledger.
func NewQUICPathMigration(cfg Config) *QUICPathMigration {
	return &QUICPathMigration{
		cfg:     cfg,
		conns:   make(map[string]*connRow),
		tickets: make(map[string]*ticketRow),
	}
}

// Config returns the bounds the ledger was built with.
func (s *QUICPathMigration) Config() Config {
	return s.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and the path cap may be tightened below the number of paths held; the
// held paths are kept.
func (s *QUICPathMigration) Configure(cfg Config) error {
	return errNotImplemented
}

// Revision reports the current revision.
func (s *QUICPathMigration) Revision() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// OpenConnection opens one connection on its first path. The path starts as the
// current path at key generation one.
func (s *QUICPathMigration) OpenConnection(id string, spec PathSpec) (ConnView, error) {
	return ConnView{}, errNotImplemented
}

// AddPath registers one candidate path. A candidate carries the next key
// generation but may not carry data until it has been validated and committed.
func (s *QUICPathMigration) AddPath(conn string, spec PathSpec) (PathReport, error) {
	return PathReport{}, errNotImplemented
}

// ValidatePath marks one candidate path validated under the next key
// generation.
func (s *QUICPathMigration) ValidatePath(conn, path string, keyGeneration uint64) (PathReport, error) {
	return PathReport{}, errNotImplemented
}

// BeginMigration is the first stage of a path migration. It checks and reserves
// the target path without switching the connection.
func (s *QUICPathMigration) BeginMigration(conn, path string, keyGeneration uint64) (MigrationTicket, error) {
	return MigrationTicket{}, errNotImplemented
}

// CommitMigration is the second stage. It re-checks the reserved path and key
// generation, then switches the connection and retires the previous path.
func (s *QUICPathMigration) CommitMigration(ticket string) (MigrationReceipt, error) {
	return MigrationReceipt{}, errNotImplemented
}

// SendData sends one packet on the current path. The path must still be the
// current path and the key generation must match both the path and the
// connection.
func (s *QUICPathMigration) SendData(conn, path string, keyGeneration uint64, bytes int64) (DataReceipt, error) {
	return DataReceipt{}, errNotImplemented
}

// EvictPaths drops up to the configured batch of non-current paths whose key
// generation is below the given one. The current path is kept.
func (s *QUICPathMigration) EvictPaths(conn string, keyGeneration uint64) (EvictReport, error) {
	return EvictReport{}, errNotImplemented
}

// Conn reports one connection.
func (s *QUICPathMigration) Conn(id string) (ConnView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ConnView{}, false
}

// Conns lists every connection identifier in ascending order.
func (s *QUICPathMigration) Conns() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// ConnCount reports how many connections are open.
func (s *QUICPathMigration) ConnCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// Path reports one path of one connection.
func (s *QUICPathMigration) Path(conn, path string) (PathView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return PathView{}, false
}

// Paths lists every path of one connection in ascending name order.
func (s *QUICPathMigration) Paths(conn string) []PathView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// PathNames lists the path names of one connection in ascending order.
func (s *QUICPathMigration) PathNames(conn string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil
}

// Migration reports one migration reservation.
func (s *QUICPathMigration) Migration(id string) (MigrationTicket, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return MigrationTicket{}, false
}

// Snapshot exports the ledger as opaque bytes.
func (s *QUICPathMigration) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. The bounds,
// connections, paths with their validation state and generations, pending
// reservations and counters of the snapshot are restored together; a malformed
// payload is rejected atomically.
func (s *QUICPathMigration) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (s *QUICPathMigration) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (s *QUICPathMigration) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the ledger.
func (s *QUICPathMigration) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Stats{}
}

// LastPath reports the most recent accepted path registration or validation.
func (s *QUICPathMigration) LastPath() PathReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return PathReport{}
}

// LastMigration reports the most recent reservation.
func (s *QUICPathMigration) LastMigration() MigrationTicket {
	s.mu.Lock()
	defer s.mu.Unlock()
	return MigrationTicket{}
}

// LastCommit reports the most recent committed migration.
func (s *QUICPathMigration) LastCommit() MigrationReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return MigrationReceipt{}
}

// LastData reports the most recent accepted send.
func (s *QUICPathMigration) LastData() DataReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return DataReceipt{}
}

// LastEvict reports the most recent eviction pass.
func (s *QUICPathMigration) LastEvict() EvictReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return EvictReport{}
}

package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the transfer ledger.
var (
	ErrConfig             = errors.New("invalid transfer config")
	ErrArgument           = errors.New("invalid transfer argument")
	ErrUnknownServer      = errors.New("unknown server")
	ErrDuplicateServer    = errors.New("server already registered")
	ErrServerLimit        = errors.New("server table full")
	ErrServerSealed       = errors.New("server is sealed")
	ErrUnknownCharacter   = errors.New("unknown character")
	ErrDuplicateCharacter = errors.New("character already created")
	ErrCharacterLimit     = errors.New("character table full")
	ErrNotExported        = errors.New("character is not exported")
	ErrAlreadyExported    = errors.New("character is already exported")
	ErrNotResident        = errors.New("character is not held by that server")
	ErrDuplicateLease     = errors.New("lease already held on that server")
	ErrLeaseLimit         = errors.New("lease index full")
	ErrNotLeased          = errors.New("no lease on that server")
	ErrLeaseRevoked       = errors.New("lease generation revoked")
	ErrSameServer         = errors.New("cannot import onto the holding server")
	ErrStaleSnapshot      = errors.New("snapshot predates the current seal generation")
	ErrSnapshot           = errors.New("malformed transfer snapshot")
	ErrInvariant          = errors.New("transfer ledger invariant violated")
)

// Config bounds one transfer ledger.
type Config struct {
	MaxCharacters int // characters the ledger may hold at once
	MaxServers    int // servers that may be registered
	MaxLeases     int // leases the lease index may hold at once
	MaxScan       int // entries one operation may inspect
}

// CharacterView reports one character and the server that currently holds it.
type CharacterView struct {
	Character string
	Home      string
	Server    string
	Identity  string
	Exported  bool
	Value     int64
	Revision  uint64
}

// ServerView reports one registered server and the rows indexed under it.
type ServerView struct {
	Server     string
	Characters int
	Leases     int
	Sealed     bool
	Revision   uint64
}

// LeaseView reports one lease held for a character on one server. A lease that
// outlived a seal stays visible but is no longer active.
type LeaseView struct {
	Character  string
	Server     string
	Generation uint64
	Writes     int
	Value      int64
	Active     bool
}

// MigrationView reports one completed transfer.
type MigrationView struct {
	Character  string
	From       string
	To         string
	Identity   string
	Generation uint64
}

// ExportReceipt is the outcome of one accepted export.
type ExportReceipt struct {
	Character string
	From      string
	Exported  bool
	Scanned   int
	Revision  uint64
}

// ImportReceipt is the outcome of one accepted import.
type ImportReceipt struct {
	Character  string
	From       string
	To         string
	Identity   string
	Generation uint64
	Migrations int
	Scanned    int
	Revision   uint64
}

// SealReport is the outcome of one accepted seal.
type SealReport struct {
	Server    string
	Sealed    bool
	Residents int
	Migrated  int
	Scanned   int
	Revision  uint64
}

// WriteReceipt is the outcome of one accepted write.
type WriteReceipt struct {
	Character string
	Server    string
	Value     int64
	Lease     uint64
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Characters int
	Servers    int
	Leases     int
	Migrations int
	Exported   int
	Sealed     int
	Revision   uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Registrations int64
	Created       int64
	Exports       int64
	Imports       int64
	Seals         int64
	Writes        int64
	Rejects       int64
	Restores      int64
	Characters    int
	Servers       int
	Leases        int
	Migrations    int
	Scanned       int
	Revision      uint64
}

// serverRow is one registered server and its lease generation.
type serverRow struct {
	name       string
	sealed     bool
	generation uint64
	revision   uint64
}

// characterRow is one character and the server that currently holds it.
type characterRow struct {
	name     string
	home     string
	server   string
	identity string
	exported bool
	value    int64
	revision uint64
}

// leaseRow is one lease indexed by server and character.
type leaseRow struct {
	character  string
	server     string
	generation uint64
	writes     int
	value      int64
}

// ServerTransfer arbitrates a character ledger together with a lease index. The
// character ledger keeps the home server, the holding server, the reachable
// identity and the authoritative value of every character; the lease index
// keeps one lease per character and server with the generation it was issued
// under. Both subsystems share one character ceiling, one lease ceiling, one
// seal generation and one revision. Every accepted create, export, import, seal
// and write advances the revision by one; registration, configuration and
// rejected calls leave it untouched.
type ServerTransfer struct {
	cfg Config

	mu         sync.Mutex
	revision   uint64
	sealFloor  uint64
	servers    map[string]*serverRow
	characters map[string]*characterRow
	leases     map[string]*leaseRow
	migrations []MigrationView
	lastExport ExportReceipt
	lastImport ImportReceipt
	lastSeal   SealReport
	lastWrite  WriteReceipt
	stats      Stats
}

// NewServerTransfer builds a usable, empty ledger with the given bounds.
func NewServerTransfer(cfg Config) *ServerTransfer {
	return &ServerTransfer{
		cfg:        cfg,
		servers:    make(map[string]*serverRow),
		characters: make(map[string]*characterRow),
		leases:     make(map[string]*leaseRow),
	}
}

// Config returns the bounds the ledger was built with.
func (t *ServerTransfer) Config() Config {
	return t.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the characters, servers or leases already
// held.
func (t *ServerTransfer) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision.
func (t *ServerTransfer) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.revision
}

// Server reports one registered server.
func (t *ServerTransfer) Server(server string) (ServerView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return ServerView{}, false
}

// Servers lists the registered servers in ascending name order.
func (t *ServerTransfer) Servers() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// ServerCount reports how many servers are registered.
func (t *ServerTransfer) ServerCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// Character reports one character.
func (t *ServerTransfer) Character(character string) (CharacterView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return CharacterView{}, false
}

// Characters lists the characters in ascending identifier order.
func (t *ServerTransfer) Characters() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// ServerCharacters lists, in ascending identifier order, the characters whose
// holding server is the given one.
func (t *ServerTransfer) ServerCharacters(server string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// ServerLeases lists, in ascending identifier order, the characters holding a
// lease on the given server, whether or not that lease is still active.
func (t *ServerTransfer) ServerLeases(server string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// Lease reports one lease by server and character.
func (t *ServerTransfer) Lease(character, server string) (LeaseView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return LeaseView{}, false
}

// Value reports the authoritative value of one character.
func (t *ServerTransfer) Value(character string) (int64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0, false
}

// Migration reports the most recent completed transfer of one character.
func (t *ServerTransfer) Migration(character string) (MigrationView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return MigrationView{}, false
}

// Migrations lists the completed transfers in commit order.
func (t *ServerTransfer) Migrations() []MigrationView {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// Summary reports the shape of the ledger.
func (t *ServerTransfer) Summary() Summary {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the ledger.
func (t *ServerTransfer) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Stats{}
}

// LastExport reports the most recent accepted export.
func (t *ServerTransfer) LastExport() ExportReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return ExportReceipt{}
}

// LastImport reports the most recent accepted import.
func (t *ServerTransfer) LastImport() ImportReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return ImportReceipt{}
}

// LastSeal reports the most recent accepted seal.
func (t *ServerTransfer) LastSeal() SealReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return SealReport{}
}

// LastWrite reports the most recent accepted write.
func (t *ServerTransfer) LastWrite() WriteReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return WriteReceipt{}
}

// RegisterServer declares one server. The server is admitted under lease
// generation one. Declaring a server does not advance the revision.
func (t *ServerTransfer) RegisterServer(server string) error {
	return errNotImplemented
}

// CreateCharacter creates one character on the named server, opens its first
// lease and seeds the authoritative value with zero.
func (t *ServerTransfer) CreateCharacter(character, server string) (CharacterView, error) {
	return CharacterView{}, errNotImplemented
}

// Export detaches one character from its holding server so that a later import
// can move it. The source lease stays in force until the source server is
// sealed.
func (t *ServerTransfer) Export(character, from string) (ExportReceipt, error) {
	return ExportReceipt{}, errNotImplemented
}

// Import lands one exported character on another server. The target server
// issues a new identity of the form identifier followed by an at sign and the
// target name, opens a lease under the target lease generation and records one
// migration entry; the source lease is kept until the source server is sealed.
func (t *ServerTransfer) Import(character, to string) (ImportReceipt, error) {
	return ImportReceipt{}, errNotImplemented
}

// Seal closes one server. Sealing advances the server lease generation, so every
// lease issued under an earlier generation is revoked, including the source
// leases of characters that already moved away. A write offered under a revoked
// lease must be rejected and must not reach the character.
func (t *ServerTransfer) Seal(server string) (SealReport, error) {
	return SealReport{}, errNotImplemented
}

// Write stores one value for one character through one server. A write on the
// holding server updates the authoritative value; a write on a server that still
// holds a retained lease updates only that lease. The lease must be active: a
// lease whose generation was revoked by a seal accepts no further writes.
func (t *ServerTransfer) Write(character, server string, value int64) (WriteReceipt, error) {
	return WriteReceipt{}, errNotImplemented
}

// Snapshot exports the ledger, the lease index and the seal generation as
// opaque bytes.
func (t *ServerTransfer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. A malformed
// payload, or one whose seal generation is older than the seal generation
// already reached, is rejected atomically.
func (t *ServerTransfer) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (t *ServerTransfer) Validate() error {
	return errNotImplemented
}

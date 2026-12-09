package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the drop table set.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrInvalidConfig   = errors.New("invalid config")
	ErrBadSnapshot     = errors.New("malformed snapshot")
	ErrEmptyTable      = errors.New("drop table has no usable entries")
	ErrTableExists     = errors.New("drop table already defined")
	ErrTableMissing    = errors.New("drop table not found")
	ErrTableLimit      = errors.New("drop table limit reached")
)

// DropConfig bounds one drop table set.
type DropConfig struct {
	MaxTables  int
	MaxEntries int
	MaxBatch   int
}

// LootEntry is one weighted item of a drop table.
type LootEntry struct {
	ItemID string
	Weight uint64
}

// DropResult is one issued drop.
type DropResult struct {
	Table    string `json:"table"`
	ItemID   string `json:"item"`
	Roll     uint64 `json:"roll"`
	Position uint64 `json:"position"`
}

// DropStats counts the activity of one drop table set.
type DropStats struct {
	Tables   int   `json:"tables"`
	Entries  int   `json:"entries"`
	Drops    int64 `json:"drops"`
	Batches  int64 `json:"batches"`
	RngSteps int64 `json:"rng_steps"`
	Reseeded int64 `json:"reseeded"`
	Rejected int64 `json:"rejected"`
}

// dropTable is one registered weighted table with its own random stream.
type dropTable struct {
	seed     uint64
	state    uint64
	position uint64
	total    uint64
	entries  []LootEntry
}

// DropTableSet owns the registered drop tables and their random streams.
type DropTableSet struct {
	cfg DropConfig

	mu     sync.Mutex
	tables map[string]dropTable
	stats  DropStats
}

// NewDropTableSet builds a usable, empty drop table set with the given bounds.
func NewDropTableSet(cfg DropConfig) *DropTableSet {
	return &DropTableSet{
		cfg:    cfg,
		tables: make(map[string]dropTable),
	}
}

// Config returns the bounds the set was built with.
func (s *DropTableSet) Config() DropConfig {
	return s.cfg
}

// Configure replaces the bounds without touching defined tables.
func (s *DropTableSet) Configure(cfg DropConfig) error {
	return errNotImplemented
}

// DefineTable registers one weighted table under the given seed.
func (s *DropTableSet) DefineTable(id string, seed uint64, entries []LootEntry) error {
	return errNotImplemented
}

// RemoveTable removes one registered table.
func (s *DropTableSet) RemoveTable(id string) error {
	return errNotImplemented
}

// Drop issues one drop from the named table.
func (s *DropTableSet) Drop(table string) (DropResult, error) {
	return DropResult{}, errNotImplemented
}

// DropBatch issues count drops from the named table.
func (s *DropTableSet) DropBatch(table string, count int) ([]DropResult, error) {
	return nil, errNotImplemented
}

// Reseed restarts the random stream of one table from the given seed.
func (s *DropTableSet) Reseed(table string, seed uint64) error {
	return errNotImplemented
}

// Seed reports the declared seed of one table.
func (s *DropTableSet) Seed(table string) (uint64, bool) {
	return 0, false
}

// Position reports how many drops one table has issued.
func (s *DropTableSet) Position(table string) (uint64, bool) {
	return 0, false
}

// Entries returns a copy of the weighted entries of one table.
func (s *DropTableSet) Entries(table string) []LootEntry {
	return nil
}

// Tables returns the registered table identifiers in sorted order.
func (s *DropTableSet) Tables() []string {
	return nil
}

// Stats reports the counters of the set.
func (s *DropTableSet) Stats() DropStats {
	return DropStats{}
}

// Snapshot serializes the defined tables, their stream positions and the
// counters.
func (s *DropTableSet) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole set state with one snapshot atomically.
func (s *DropTableSet) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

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

// nextRoll advances a splitmix64 stream by one step and returns the value.
// The function is pure: every table keeps its own state, so interleaved draws
// across tables can never drag one another's streams off course, and the
// stream resumes from exactly the saved position after a restore.
func nextRoll(state uint64) (uint64, uint64) {
	state += 0x9e3779b97f4a7c15
	roll := state
	roll = (roll ^ (roll >> 30)) * 0xbf58476d1ce4e5b9
	roll = (roll ^ (roll >> 27)) * 0x94d049bb133111eb
	roll ^= roll >> 31
	return state, roll
}

// pick walks the cumulative weights with a roll reduced into the weight range.
func (t *dropTable) pick(roll uint64) string {
	cut := roll % t.total
	var cumulative uint64
	for _, entry := range t.entries {
		cumulative += entry.Weight
		if cut < cumulative {
			return entry.ItemID
		}
	}
	return t.entries[len(t.entries)-1].ItemID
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

// validConfig reports whether every bound is a positive integer.
func validConfig(cfg DropConfig) bool {
	return cfg.MaxTables > 0 && cfg.MaxEntries > 0 && cfg.MaxBatch > 0
}

// validateEntries checks one weighted entry set and totals its weights.
func validateEntries(entries []LootEntry, maxEntries int) (uint64, error) {
	if len(entries) == 0 {
		return 0, ErrEmptyTable
	}
	if len(entries) > maxEntries {
		return 0, ErrTableLimit
	}
	seen := make(map[string]struct{}, len(entries))
	var total uint64
	for _, entry := range entries {
		if entry.ItemID == "" || entry.Weight == 0 {
			return 0, ErrInvalidArgument
		}
		if _, dup := seen[entry.ItemID]; dup {
			return 0, ErrInvalidArgument
		}
		seen[entry.ItemID] = struct{}{}
		if total > math.MaxUint64-entry.Weight {
			return 0, ErrInvalidArgument
		}
		total += entry.Weight
	}
	return total, nil
}

// Config returns the bounds the set was built with.
func (s *DropTableSet) Config() DropConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Configure replaces the bounds without touching defined tables.
func (s *DropTableSet) Configure(cfg DropConfig) error {
	if !validConfig(cfg) {
		return ErrInvalidConfig
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
	return nil
}

// DefineTable registers one weighted table under the given seed.
func (s *DropTableSet) DefineTable(id string, seed uint64, entries []LootEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if id == "" {
		s.stats.Rejected++
		return ErrInvalidArgument
	}
	if _, exists := s.tables[id]; exists {
		s.stats.Rejected++
		return ErrTableExists
	}
	if len(s.tables) >= s.cfg.MaxTables {
		s.stats.Rejected++
		return ErrTableLimit
	}
	total, err := validateEntries(entries, s.cfg.MaxEntries)
	if err != nil {
		s.stats.Rejected++
		return err
	}

	copied := make([]LootEntry, len(entries))
	copy(copied, entries)
	s.tables[id] = dropTable{
		seed:    seed,
		state:   seed,
		entries: copied,
		total:   total,
	}
	return nil
}

// RemoveTable removes one registered table.
func (s *DropTableSet) RemoveTable(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tables[id]; !ok {
		return ErrTableMissing
	}
	delete(s.tables, id)
	return nil
}

// dropOnce consumes exactly one random value and issues one drop. The caller
// must hold the mutex; DropBatch reuses it so a batch never costs extra rolls.
func (s *DropTableSet) dropOnce(table string) (DropResult, error) {
	t, ok := s.tables[table]
	if !ok {
		return DropResult{}, ErrTableMissing
	}
	position := t.position
	next, roll := nextRoll(t.state)
	item := t.pick(roll)
	t.state = next
	t.position = position + 1
	s.tables[table] = t
	s.stats.Drops++
	s.stats.RngSteps++
	return DropResult{
		Table:    table,
		ItemID:   item,
		Roll:     roll,
		Position: position,
	}, nil
}

// Drop issues one drop from the named table.
func (s *DropTableSet) Drop(table string) (DropResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropOnce(table)
}

// DropBatch issues count drops from the named table.
func (s *DropTableSet) DropBatch(table string, count int) ([]DropResult, error) {
	if count <= 0 || count > s.cfg.MaxBatch {
		return nil, ErrInvalidArgument
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.tables[table]; !ok {
		return nil, ErrTableMissing
	}
	results := make([]DropResult, 0, count)
	for i := 0; i < count; i++ {
		result, err := s.dropOnce(table)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	s.stats.Batches++
	return results, nil
}

// Reseed restarts the random stream of one table from the given seed.
func (s *DropTableSet) Reseed(table string, seed uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tables[table]
	if !ok {
		return ErrTableMissing
	}
	t.seed = seed
	t.state = seed
	t.position = 0
	s.tables[table] = t
	s.stats.Reseeded++
	return nil
}

// Seed reports the declared seed of one table.
func (s *DropTableSet) Seed(table string) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tables[table]
	if !ok {
		return 0, false
	}
	return t.seed, true
}

// Position reports how many drops one table has issued.
func (s *DropTableSet) Position(table string) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tables[table]
	if !ok {
		return 0, false
	}
	return t.position, true
}

// Entries returns a copy of the weighted entries of one table.
func (s *DropTableSet) Entries(table string) []LootEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tables[table]
	if !ok {
		return nil
	}
	copied := make([]LootEntry, len(t.entries))
	copy(copied, t.entries)
	return copied
}

// Tables returns the registered table identifiers in sorted order.
func (s *DropTableSet) Tables() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.tables))
	for id := range s.tables {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Stats reports the counters of the set.
func (s *DropTableSet) Stats() DropStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := s.stats
	stats.Tables = len(s.tables)
	stats.Entries = 0
	for _, t := range s.tables {
		stats.Entries += len(t.entries)
	}
	return stats
}

// snapshotTable is the serialized view of one table, including the full RNG
// state so the stream continues at its exact position after a restore.
type snapshotTable struct {
	Seed     uint64      `json:"seed"`
	State    uint64      `json:"state"`
	Position uint64      `json:"position"`
	Total    uint64      `json:"total"`
	Entries  []LootEntry `json:"entries"`
}

// snapshotPayload is the on-disk form of one DropTableSet.
type snapshotPayload struct {
	Config DropConfig               `json:"config"`
	Tables map[string]snapshotTable `json:"tables"`
	Stats  DropStats                `json:"stats"`
}

// Snapshot serializes the defined tables, their stream positions and the
// counters.
func (s *DropTableSet) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	payload := snapshotPayload{
		Config: s.cfg,
		Tables: make(map[string]snapshotTable, len(s.tables)),
		Stats:  s.stats,
	}
	payload.Stats.Tables = len(s.tables)
	payload.Stats.Entries = 0
	for id, t := range s.tables {
		entries := make([]LootEntry, len(t.entries))
		copy(entries, t.entries)
		payload.Tables[id] = snapshotTable{
			Seed:     t.seed,
			State:    t.state,
			Position: t.position,
			Total:    t.total,
			Entries:  entries,
		}
		payload.Stats.Entries += len(entries)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole set state with one snapshot atomically.
func (s *DropTableSet) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if !validConfig(payload.Config) || payload.Tables == nil {
		return ErrBadSnapshot
	}

	tables := make(map[string]dropTable, len(payload.Tables))
	var entriesCount int
	for id, st := range payload.Tables {
		if id == "" {
			return ErrBadSnapshot
		}
		total, err := validateEntries(st.Entries, payload.Config.MaxEntries)
		if err != nil || total != st.Total {
			return ErrBadSnapshot
		}
		if len(tables) >= payload.Config.MaxTables {
			return ErrBadSnapshot
		}
		entries := make([]LootEntry, len(st.Entries))
		copy(entries, st.Entries)
		tables[id] = dropTable{
			seed:     st.Seed,
			state:    st.State,
			position: st.Position,
			total:    st.Total,
			entries:  entries,
		}
		entriesCount += len(entries)
	}

	stats := payload.Stats
	stats.Tables = len(tables)
	stats.Entries = entriesCount

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = payload.Config
	s.tables = tables
	s.stats = stats
	return nil
}

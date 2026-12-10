package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported by the buff registry.
var (
	ErrInvalidConfig   = errors.New("invalid buff config")
	ErrInvalidArgument = errors.New("invalid buff argument")
	ErrUnknownBuff     = errors.New("unknown buff kind")
	ErrDuplicateBuff   = errors.New("buff kind already registered")
	ErrKindLimit       = errors.New("buff kind table full")
	ErrPlayerLimit     = errors.New("player table full")
	ErrSlotLimit       = errors.New("player buff slots exhausted")
	ErrInactiveBuff    = errors.New("buff is not active")
	ErrOverdraw        = errors.New("stack removal exceeds current stacks")
	ErrClockBackwards  = errors.New("clock moved backwards")
	ErrBadSnapshot     = errors.New("malformed buff snapshot")
	ErrInvariant       = errors.New("buff registry invariant violated")
)

// BuffConfig bounds one buff registry instance.
type BuffConfig struct {
	MaxPlayers     int
	MaxBuffKinds   int
	MaxPlayerBuffs int
	MaxScan        int
}

// BuffSpec defines one buff kind.
type BuffSpec struct {
	ID        string
	MaxStacks int32
	Duration  int64
}

// BuffView reports one active buff row.
type BuffView struct {
	Player    string
	Buff      string
	Stacks    int32
	MaxStacks int32
	ExpiresAt int64
	Revision  uint64
}

// ExpiryView reports the earliest entry of the timing index.
type ExpiryView struct {
	Player    string
	Buff      string
	ExpiresAt int64
}

// ExpiryReport describes one advance of the clock.
type ExpiryReport struct {
	Now        int64
	Expired    int
	Remaining  int
	Generation uint64
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Generation uint64
	Before     int
	After      int
	Dropped    int
}

// RegistrySummary reports the shape of the retained materials.
type RegistrySummary struct {
	Players      int
	Buffs        int
	IndexEntries int
	Events       int
	Segments     int
	Generation   uint64
}

// BuffStats counts the activity of one registry.
type BuffStats struct {
	Applied      int64
	Refreshed    int64
	Removed      int64
	Expired      int64
	Cleared      int64
	Rejected     int64
	Active       int
	Players      int
	IndexEntries int
	Events       int
	Compacted    int64
	Compactions  int64
	Scanned      int
	Restores     int64
}

// buffRow is one internal stack row.
type buffRow struct {
	player    string
	buff      string
	stacks    int32
	maxStacks int32
	expiresAt int64
	revision  uint64
	heapPos   int
}

// BuffRegistry arbitrates buff stacks and their timing index.
type BuffRegistry struct {
	cfg BuffConfig

	mu           sync.Mutex
	generation   uint64
	now          int64
	expiryCutoff int64
	kinds        map[string]BuffSpec
	players      map[string]map[string]*buffRow
	index        []*buffRow
	segments     int
	lastFold     CompactionReport
	stats        BuffStats
}

// NewBuffRegistry builds a usable, empty registry with the given bounds.
func NewBuffRegistry(cfg BuffConfig) *BuffRegistry {
	return &BuffRegistry{
		cfg:          cfg,
		kinds:        make(map[string]BuffSpec),
		players:      make(map[string]map[string]*buffRow),
		expiryCutoff: minClock,
	}
}

const minClock = int64(-1 << 63)

const maxCompactionExpiryScan = 1024

func validConfig(cfg BuffConfig) bool {
	return cfg.MaxPlayers > 0 &&
		cfg.MaxBuffKinds > 0 &&
		cfg.MaxPlayerBuffs > 0 &&
		cfg.MaxScan > 0
}

func validSpec(spec BuffSpec) bool {
	return spec.ID != "" && spec.MaxStacks > 0 && spec.Duration > 0
}

func addDuration(at, duration int64) (int64, bool) {
	if duration <= 0 || at > int64(^uint64(0)>>1)-duration {
		return 0, false
	}
	return at + duration, true
}

// Config returns the bounds the registry was built with.
func (r *BuffRegistry) Config() BuffConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (r *BuffRegistry) Reconfigure(cfg BuffConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !validConfig(cfg) {
		r.stats.Rejected++
		return ErrInvalidConfig
	}
	r.cfg = cfg
	return nil
}

// RegisterBuff declares one buff kind.
func (r *BuffRegistry) RegisterBuff(spec BuffSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !validConfig(r.cfg) {
		r.stats.Rejected++
		return ErrInvalidConfig
	}
	if !validSpec(spec) {
		r.stats.Rejected++
		return ErrInvalidArgument
	}
	if _, exists := r.kinds[spec.ID]; exists {
		r.stats.Rejected++
		return ErrDuplicateBuff
	}
	if len(r.kinds) >= r.cfg.MaxBuffKinds {
		r.stats.Rejected++
		return ErrKindLimit
	}
	r.kinds[spec.ID] = spec
	return nil
}

// Apply adds stack levels to one buff of one player.
func (r *BuffRegistry) Apply(player, buff string, stacks int32, at int64) (BuffView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Scanned = 0

	if !validConfig(r.cfg) {
		r.stats.Rejected++
		return BuffView{}, ErrInvalidConfig
	}
	if player == "" || buff == "" || stacks <= 0 {
		r.stats.Rejected++
		return BuffView{}, ErrInvalidArgument
	}
	if at < r.now {
		r.stats.Rejected++
		return BuffView{}, ErrClockBackwards
	}
	spec, exists := r.kinds[buff]
	if !exists {
		r.stats.Rejected++
		return BuffView{}, ErrUnknownBuff
	}
	expiresAt, ok := addDuration(at, spec.Duration)
	if !ok {
		r.stats.Rejected++
		return BuffView{}, ErrInvalidArgument
	}

	r.stats.Scanned = 1
	var row *buffRow
	if playerRows := r.players[player]; playerRows != nil {
		row = playerRows[buff]
		if row != nil && row.expiresAt <= r.expiryCutoff {
			r.expireRowLocked(row, true)
			row = nil
		}
	}

	if row == nil {
		playerRows := r.players[player]
		newPlayer := playerRows == nil
		if playerRows == nil {
			if len(r.players) >= r.cfg.MaxPlayers {
				r.stats.Rejected++
				return BuffView{}, ErrPlayerLimit
			}
			playerRows = make(map[string]*buffRow)
		} else if len(playerRows) >= r.cfg.MaxPlayerBuffs {
			r.stats.Rejected++
			return BuffView{}, ErrSlotLimit
		}

		added := stacks
		if added > spec.MaxStacks {
			added = spec.MaxStacks
		}
		row = &buffRow{
			player:    player,
			buff:      buff,
			stacks:    added,
			maxStacks: spec.MaxStacks,
			expiresAt: expiresAt,
			heapPos:   -1,
		}
		row.revision = r.nextGenerationLocked()
		playerRows[buff] = row
		if newPlayer {
			r.stats.Players++
		}
		r.players[player] = playerRows
		r.pushRowLocked(row)
		r.stats.Active++
		r.stats.IndexEntries++
		r.stats.Applied += int64(added)
	} else {
		added := stacks
		if remaining := row.maxStacks - row.stacks; added > remaining {
			added = remaining
		}
		row.stacks += added
		row.expiresAt = expiresAt
		row.revision = r.nextGenerationLocked()
		r.fixRowLocked(row)
		r.stats.Applied += int64(added)
	}

	r.now = at
	r.noteEventLocked(1)
	return buffView(row), nil
}

// Refresh restarts the timer of one active buff without changing its stacks.
func (r *BuffRegistry) Refresh(player, buff string, at int64) (BuffView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Scanned = 0

	if !validConfig(r.cfg) {
		r.stats.Rejected++
		return BuffView{}, ErrInvalidConfig
	}
	if player == "" || buff == "" {
		r.stats.Rejected++
		return BuffView{}, ErrInvalidArgument
	}
	if at < r.now {
		r.stats.Rejected++
		return BuffView{}, ErrClockBackwards
	}
	spec, exists := r.kinds[buff]
	if !exists {
		r.stats.Rejected++
		return BuffView{}, ErrUnknownBuff
	}
	expiresAt, ok := addDuration(at, spec.Duration)
	if !ok {
		r.stats.Rejected++
		return BuffView{}, ErrInvalidArgument
	}
	r.now = at
	r.stats.Scanned = 1

	var row *buffRow
	if playerRows := r.players[player]; playerRows != nil {
		row = playerRows[buff]
	}
	if row == nil || row.expiresAt <= r.expiryCutoff {
		if row != nil {
			r.expireRowLocked(row, true)
		}
		r.stats.Rejected++
		return BuffView{}, ErrInactiveBuff
	}

	row.expiresAt = expiresAt
	row.revision = r.nextGenerationLocked()
	r.fixRowLocked(row)
	r.stats.Refreshed++
	r.noteEventLocked(1)
	return buffView(row), nil
}

// RemoveStack removes stack levels and drops the row once it reaches zero.
func (r *BuffRegistry) RemoveStack(player, buff string, stacks int32) (BuffView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Scanned = 0

	if !validConfig(r.cfg) {
		r.stats.Rejected++
		return BuffView{}, ErrInvalidConfig
	}
	if player == "" || buff == "" || stacks <= 0 {
		r.stats.Rejected++
		return BuffView{}, ErrInvalidArgument
	}
	if _, exists := r.kinds[buff]; !exists {
		r.stats.Rejected++
		return BuffView{}, ErrUnknownBuff
	}
	r.stats.Scanned = 1

	var row *buffRow
	if playerRows := r.players[player]; playerRows != nil {
		row = playerRows[buff]
	}
	if row == nil {
		r.stats.Rejected++
		return BuffView{}, ErrInactiveBuff
	}
	if row.expiresAt <= r.expiryCutoff {
		r.expireRowLocked(row, true)
		r.stats.Rejected++
		return BuffView{}, ErrInactiveBuff
	}
	if stacks > row.stacks {
		r.stats.Rejected++
		return BuffView{}, ErrOverdraw
	}

	row.revision = r.nextGenerationLocked()
	row.stacks -= stacks
	r.stats.Removed += int64(stacks)
	r.noteEventLocked(1)
	if row.stacks == 0 {
		view := buffView(row)
		r.removeRowLocked(row)
		return view, nil
	}
	return buffView(row), nil
}

// ClearPlayer drops every buff of one player.
func (r *BuffRegistry) ClearPlayer(player string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Scanned = 0

	if !validConfig(r.cfg) {
		r.stats.Rejected++
		return 0, ErrInvalidConfig
	}
	if player == "" {
		r.stats.Rejected++
		return 0, ErrInvalidArgument
	}
	playerRows := r.players[player]
	if len(playerRows) == 0 {
		return 0, nil
	}

	count := len(playerRows)
	r.stats.Scanned = count
	if r.stats.Scanned > r.cfg.MaxScan {
		r.stats.Scanned = r.cfg.MaxScan
	}
	for _, row := range playerRows {
		r.removeRowLocked(row)
	}
	// removeRowLocked deletes the final row's now-empty player map.
	r.stats.Cleared += int64(count)
	r.noteEventLocked(count)
	r.nextGenerationLocked()
	return count, nil
}

// Advance moves the clock and expires every buff that is due.
func (r *BuffRegistry) Advance(now int64) (ExpiryReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Scanned = 0

	if !validConfig(r.cfg) {
		r.stats.Rejected++
		return ExpiryReport{}, ErrInvalidConfig
	}
	if now < r.now {
		r.stats.Rejected++
		return ExpiryReport{}, ErrClockBackwards
	}
	r.now = now
	r.expiryCutoff = now

	expired := 0
	for len(r.index) > 0 {
		row := r.index[0]
		if row.expiresAt > now {
			break
		}
		r.removeRowLocked(row)
		expired++
	}
	r.stats.Scanned = expired
	if r.stats.Scanned > r.cfg.MaxScan {
		r.stats.Scanned = r.cfg.MaxScan
	}
	if expired > 0 {
		r.stats.Expired += int64(expired)
		r.noteEventLocked(expired)
		r.nextGenerationLocked()
	}
	return ExpiryReport{
		Now:        r.now,
		Expired:    expired,
		Remaining:  r.stats.Active,
		Generation: r.generation,
	}, nil
}

// PlayerBuffs lists the active buffs of one player.
func (r *BuffRegistry) PlayerBuffs(player string) ([]BuffView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	playerRows := r.players[player]
	if len(playerRows) == 0 {
		return nil, false
	}
	ids := make([]string, 0, len(playerRows))
	for id := range playerRows {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]BuffView, 0, len(ids))
	for _, id := range ids {
		views = append(views, buffView(playerRows[id]))
	}
	return views, true
}

// BuffState reports one active buff row.
func (r *BuffRegistry) BuffState(player, buff string) (BuffView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row := r.players[player][buff]
	if row == nil {
		return BuffView{}, false
	}
	return buffView(row), true
}

// StackCount reports the current stack levels of one buff.
func (r *BuffRegistry) StackCount(player, buff string) (int32, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row := r.players[player][buff]
	if row == nil {
		return 0, false
	}
	return row.stacks, true
}

// ActiveCount reports how many buffs one player has.
func (r *BuffRegistry) ActiveCount(player string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.players[player])
}

// EarliestExpiry reports the next entry of the timing index.
func (r *BuffRegistry) EarliestExpiry() (ExpiryView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.index) == 0 {
		return ExpiryView{}, false
	}
	row := r.index[0]
	return ExpiryView{Player: row.player, Buff: row.buff, ExpiresAt: row.expiresAt}, true
}

// IndexSize reports how many entries the timing index holds.
func (r *BuffRegistry) IndexSize() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats.IndexEntries
}

// Compact folds ended materials into live baselines.
func (r *BuffRegistry) Compact() (CompactionReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Scanned = 0

	if !validConfig(r.cfg) {
		r.stats.Rejected++
		return CompactionReport{}, ErrInvalidConfig
	}
	// Compaction happens at the current clock. Advancing the cutoff here
	// prevents a row that could not be popped within this pass from being
	// mistaken for a live row by a later refresh.
	if r.now > r.expiryCutoff {
		r.expiryCutoff = r.now
	}

	// Expiry is folded first so an ended row can never survive compaction and
	// become refreshable again. Both the configured scan limit and a fixed
	// latency ceiling bound this pass; later passes consume the remainder.
	expiryScanLimit := r.cfg.MaxScan
	if expiryScanLimit > maxCompactionExpiryScan {
		expiryScanLimit = maxCompactionExpiryScan
	}
	for len(r.index) > 0 && r.stats.Scanned < expiryScanLimit {
		row := r.index[0]
		if row.expiresAt > r.expiryCutoff {
			r.stats.Scanned++
			break
		}
		r.stats.Scanned++
		r.removeRowLocked(row)
		r.stats.Expired++
		r.noteEventLocked(1)
	}

	before := r.stats.Events
	after := r.stats.Players
	if before < after {
		// This can only be reached with a corrupt in-memory state. Keeping the
		// baseline count monotonic makes the report well formed.
		after = before
	}
	dropped := before - after
	r.stats.Events = after
	if after == 0 {
		r.segments = 0
	} else {
		r.segments = 1
	}
	r.stats.Compacted += int64(dropped)
	r.stats.Compactions++
	r.nextGenerationLocked()

	report := CompactionReport{
		Generation: r.generation,
		Before:     before,
		After:      after,
		Dropped:    dropped,
	}
	r.lastFold = report
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (r *BuffRegistry) LastCompaction() CompactionReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastFold
}

// RegistrySummary reports the shape of the retained materials.
func (r *BuffRegistry) RegistrySummary() RegistrySummary {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RegistrySummary{
		Players:      r.stats.Players,
		Buffs:        r.stats.Active,
		IndexEntries: r.stats.IndexEntries,
		Events:       r.stats.Events,
		Segments:     r.segments,
		Generation:   r.generation,
	}
}

// Stats reports the counters of the registry.
func (r *BuffRegistry) Stats() BuffStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// Generation reports the current revision.
func (r *BuffRegistry) Generation() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation
}

// Validate checks the internal consistency of the registry.
func (r *BuffRegistry) Validate() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !validConfig(r.cfg) {
		return fmt.Errorf("%w: invalid config", ErrInvariant)
	}
	for id, spec := range r.kinds {
		if id != spec.ID || !validSpec(spec) {
			return fmt.Errorf("%w: invalid kind %q", ErrInvariant, id)
		}
	}

	active := 0
	for player, rows := range r.players {
		if len(rows) == 0 {
			return fmt.Errorf("%w: player %q has no rows", ErrInvariant, player)
		}
		for id, row := range rows {
			if row == nil || row.player != player || row.buff != id {
				return fmt.Errorf("%w: row key mismatch for %q/%q", ErrInvariant, player, id)
			}
			spec, exists := r.kinds[id]
			if !exists || row.maxStacks != spec.MaxStacks {
				return fmt.Errorf("%w: row kind mismatch for %q/%q", ErrInvariant, player, id)
			}
			if row.stacks <= 0 || row.stacks > row.maxStacks {
				return fmt.Errorf("%w: invalid stacks for %q/%q", ErrInvariant, player, id)
			}
			if row.revision > r.generation {
				return fmt.Errorf("%w: row revision exceeds generation", ErrInvariant)
			}
			if row.heapPos < 0 || row.heapPos >= len(r.index) || r.index[row.heapPos] != row {
				return fmt.Errorf("%w: row missing from timing index", ErrInvariant)
			}
			active++
		}
	}
	if len(r.index) != active {
		return fmt.Errorf("%w: index has %d rows, want %d", ErrInvariant, len(r.index), active)
	}
	for i, row := range r.index {
		if row == nil || row.heapPos != i {
			return fmt.Errorf("%w: broken timing index position", ErrInvariant)
		}
		if i > 0 && r.rowLessLocked(r.index[i], r.index[(i-1)/2]) {
			return fmt.Errorf("%w: timing index heap order", ErrInvariant)
		}
	}
	if r.stats.Active != active || r.stats.IndexEntries != active || r.stats.Players != len(r.players) {
		return fmt.Errorf("%w: counters do not match rows", ErrInvariant)
	}
	if r.stats.Events < 0 || r.stats.Events < r.stats.Players {
		return fmt.Errorf("%w: invalid material count", ErrInvariant)
	}
	if r.stats.Events > 0 && r.segments == 0 {
		return fmt.Errorf("%w: material segments missing", ErrInvariant)
	}
	if r.expiryCutoff != minClock && r.expiryCutoff > r.now {
		return fmt.Errorf("%w: expiry cutoff exceeds clock", ErrInvariant)
	}
	return nil
}

// Snapshot exports the registry as opaque bytes.
func (r *BuffRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	kinds := make([]BuffSpec, 0, len(r.kinds))
	for _, spec := range r.kinds {
		kinds = append(kinds, spec)
	}
	sort.Slice(kinds, func(i, j int) bool { return kinds[i].ID < kinds[j].ID })

	players := make([]snapshotPlayer, 0, len(r.players))
	for player, rows := range r.players {
		if len(rows) == 0 {
			continue
		}
		buffs := make([]snapshotRow, 0, len(rows))
		for _, row := range rows {
			buffs = append(buffs, snapshotRow{
				Buff:      row.buff,
				Stacks:    row.stacks,
				MaxStacks: row.maxStacks,
				ExpiresAt: row.expiresAt,
				Revision:  row.revision,
			})
		}
		sort.Slice(buffs, func(i, j int) bool { return buffs[i].Buff < buffs[j].Buff })
		players = append(players, snapshotPlayer{Player: player, Buffs: buffs})
	}
	sort.Slice(players, func(i, j int) bool { return players[i].Player < players[j].Player })

	state := snapshotState{
		Now:          r.now,
		ExpiryCutoff: r.expiryCutoff,
		Generation:   r.generation,
		Kinds:        kinds,
		Players:      players,
		Segments:     r.segments,
		LastFold:     r.lastFold,
		Stats:        r.stats,
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(payload)
	out := make([]byte, 0, len(snapshotMagic)+8+len(payload)+len(digest))
	out = append(out, snapshotMagic...)
	var size [8]byte
	binary.LittleEndian.PutUint64(size[:], uint64(len(payload)))
	out = append(out, size[:]...)
	out = append(out, payload...)
	out = append(out, digest[:]...)
	return out, nil
}

// Restore replaces the whole registry with one exported earlier.
func (r *BuffRegistry) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	if !validConfig(r.cfg) {
		return ErrInvalidConfig
	}

	kinds := make(map[string]BuffSpec, len(state.Kinds))
	for _, spec := range state.Kinds {
		if !validSpec(spec) {
			return ErrBadSnapshot
		}
		if _, exists := kinds[spec.ID]; exists {
			return ErrBadSnapshot
		}
		kinds[spec.ID] = spec
	}
	if len(kinds) > r.cfg.MaxBuffKinds {
		return ErrBadSnapshot
	}

	players := make(map[string]map[string]*buffRow, len(state.Players))
	index := make([]*buffRow, 0)
	active := 0
	for _, sp := range state.Players {
		if sp.Player == "" || len(sp.Buffs) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := players[sp.Player]; exists {
			return ErrBadSnapshot
		}
		if len(sp.Buffs) > r.cfg.MaxPlayerBuffs {
			return ErrBadSnapshot
		}
		rows := make(map[string]*buffRow, len(sp.Buffs))
		for _, sr := range sp.Buffs {
			spec, exists := kinds[sr.Buff]
			if !exists || sr.Buff == "" {
				return ErrBadSnapshot
			}
			if sr.Stacks <= 0 || sr.Stacks > sr.MaxStacks || sr.MaxStacks != spec.MaxStacks {
				return ErrBadSnapshot
			}
			if sr.Revision > state.Generation {
				return ErrBadSnapshot
			}
			row := &buffRow{
				player:    sp.Player,
				buff:      sr.Buff,
				stacks:    sr.Stacks,
				maxStacks: sr.MaxStacks,
				expiresAt: sr.ExpiresAt,
				revision:  sr.Revision,
				heapPos:   -1,
			}
			if _, exists := rows[sr.Buff]; exists {
				return ErrBadSnapshot
			}
			rows[sr.Buff] = row
			index = append(index, row)
			active++
		}
		players[sp.Player] = rows
	}
	if len(players) > r.cfg.MaxPlayers {
		return ErrBadSnapshot
	}
	heap := indexHeap{rows: index}
	heap.init()
	for i, row := range heap.rows {
		index[i] = row
		row.heapPos = i
	}

	stats := state.Stats
	stats.Active = active
	stats.Players = len(players)
	stats.IndexEntries = active
	stats.Events = state.Stats.Events
	stats.Restores = state.Stats.Restores + 1
	stats.Scanned = 0
	if stats.Events < stats.Players {
		return ErrBadSnapshot
	}
	if stats.Events > 0 && state.Segments == 0 {
		return ErrBadSnapshot
	}
	if state.ExpiryCutoff != minClock && state.ExpiryCutoff > state.Now {
		return ErrBadSnapshot
	}

	r.now = state.Now
	r.expiryCutoff = state.ExpiryCutoff
	r.generation = state.Generation
	r.kinds = kinds
	r.players = players
	r.index = heap.rows
	r.segments = state.Segments
	r.lastFold = state.LastFold
	r.stats = stats
	return nil
}

// BuffKinds lists the declared buff kinds.
func (r *BuffRegistry) BuffKinds() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	kinds := make([]string, 0, len(r.kinds))
	for id := range r.kinds {
		kinds = append(kinds, id)
	}
	sort.Strings(kinds)
	return kinds
}

// Players lists the players that currently carry at least one buff.
func (r *BuffRegistry) Players() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	players := make([]string, 0, len(r.players))
	for player := range r.players {
		players = append(players, player)
	}
	sort.Strings(players)
	return players
}

func buffView(row *buffRow) BuffView {
	return BuffView{
		Player:    row.player,
		Buff:      row.buff,
		Stacks:    row.stacks,
		MaxStacks: row.maxStacks,
		ExpiresAt: row.expiresAt,
		Revision:  row.revision,
	}
}

func (r *BuffRegistry) nextGenerationLocked() uint64 {
	r.generation++
	return r.generation
}

func (r *BuffRegistry) noteEventLocked(count int) {
	if count <= 0 {
		return
	}
	r.stats.Events += count
	r.segments = 1
}

// removeRowLocked removes a live row from the player table and timing index.
// It does not increment the material counters; callers decide whether the
// removal is visible as an expiry or as part of a larger operation.
func (r *BuffRegistry) removeRowLocked(row *buffRow) {
	r.dropRowLocked(row)
	if r.stats.Active > 0 {
		r.stats.Active--
	}
	if r.stats.IndexEntries > 0 {
		r.stats.IndexEntries--
	}
}

// dropRowLocked removes only the player row and heap entry. Callers account
// for active and index counters separately.
func (r *BuffRegistry) dropRowLocked(row *buffRow) {
	rows := r.players[row.player]
	if rows == nil {
		return
	}
	if current := rows[row.buff]; current != row {
		return
	}
	if row.heapPos >= 0 && row.heapPos < len(r.index) && r.index[row.heapPos] == row {
		r.removeIndexLocked(row.heapPos)
	}
	delete(rows, row.buff)
	if len(rows) == 0 {
		delete(r.players, row.player)
		if r.stats.Players > 0 {
			r.stats.Players--
		}
	}
}

// expireRowLocked removes one row whose deadline has passed. The material
// line is retained as an ended record until the next compaction.
func (r *BuffRegistry) expireRowLocked(row *buffRow, countExpired bool) {
	r.removeRowLocked(row)
	if countExpired {
		r.stats.Expired++
		r.noteEventLocked(1)
	}
}

func (r *BuffRegistry) rowLessLocked(a, b *buffRow) bool {
	if a.expiresAt != b.expiresAt {
		return a.expiresAt < b.expiresAt
	}
	if a.player != b.player {
		return a.player < b.player
	}
	return a.buff < b.buff
}

func (r *BuffRegistry) pushRowLocked(row *buffRow) {
	row.heapPos = len(r.index)
	r.index = append(r.index, row)
	r.siftUpLocked(row.heapPos)
}

func (r *BuffRegistry) fixRowLocked(row *buffRow) {
	if row.heapPos < 0 || row.heapPos >= len(r.index) || r.index[row.heapPos] != row {
		return
	}
	pos := row.heapPos
	if pos > 0 && r.rowLessLocked(row, r.index[(pos-1)/2]) {
		r.siftUpLocked(pos)
		return
	}
	r.siftDownLocked(pos)
}

func (r *BuffRegistry) siftUpLocked(pos int) {
	for pos > 0 {
		parent := (pos - 1) / 2
		if !r.rowLessLocked(r.index[pos], r.index[parent]) {
			break
		}
		r.swapIndexLocked(pos, parent)
		pos = parent
	}
}

func (r *BuffRegistry) siftDownLocked(pos int) {
	n := len(r.index)
	for {
		left := pos*2 + 1
		if left >= n {
			return
		}
		smallest := left
		right := left + 1
		if right < n && r.rowLessLocked(r.index[right], r.index[left]) {
			smallest = right
		}
		if !r.rowLessLocked(r.index[smallest], r.index[pos]) {
			return
		}
		r.swapIndexLocked(pos, smallest)
		pos = smallest
	}
}

func (r *BuffRegistry) swapIndexLocked(i, j int) {
	r.index[i], r.index[j] = r.index[j], r.index[i]
	r.index[i].heapPos = i
	r.index[j].heapPos = j
}

func (r *BuffRegistry) removeIndexLocked(pos int) {
	n := len(r.index) - 1
	r.swapIndexLocked(pos, n)
	removed := r.index[n]
	r.index = r.index[:n]
	removed.heapPos = -1
	if pos < n {
		r.fixRowLocked(r.index[pos])
	}
}

// indexHeap is a small helper used while validating a restored heap in place.
type indexHeap struct {
	rows []*buffRow
}

func (h *indexHeap) init() {
	for i := len(h.rows)/2 - 1; i >= 0; i-- {
		h.siftDown(i)
	}
}

func (h *indexHeap) less(a, b *buffRow) bool {
	if a.expiresAt != b.expiresAt {
		return a.expiresAt < b.expiresAt
	}
	if a.player != b.player {
		return a.player < b.player
	}
	return a.buff < b.buff
}

func (h *indexHeap) siftDown(pos int) {
	n := len(h.rows)
	for {
		left := pos*2 + 1
		if left >= n {
			return
		}
		smallest := left
		right := left + 1
		if right < n && h.less(h.rows[right], h.rows[left]) {
			smallest = right
		}
		if !h.less(h.rows[smallest], h.rows[pos]) {
			return
		}
		h.rows[pos], h.rows[smallest] = h.rows[smallest], h.rows[pos]
		pos = smallest
	}
}

var snapshotMagic = []byte("BUFFSNAP\x01")

type snapshotState struct {
	Now          int64            `json:"now"`
	ExpiryCutoff int64            `json:"expiryCutoff"`
	Generation   uint64           `json:"generation"`
	Kinds        []BuffSpec       `json:"kinds"`
	Players      []snapshotPlayer `json:"players"`
	Segments     int              `json:"segments"`
	LastFold     CompactionReport `json:"lastFold"`
	Stats        BuffStats        `json:"stats"`
}

type snapshotPlayer struct {
	Player string        `json:"player"`
	Buffs  []snapshotRow `json:"buffs"`
}

type snapshotRow struct {
	Buff      string `json:"buff"`
	Stacks    int32  `json:"stacks"`
	MaxStacks int32  `json:"maxStacks"`
	ExpiresAt int64  `json:"expiresAt"`
	Revision  uint64 `json:"revision"`
}

func decodeSnapshot(data []byte) (snapshotState, error) {
	var empty snapshotState
	header := len(snapshotMagic) + 8
	if len(data) < header+sha256.Size {
		return empty, ErrBadSnapshot
	}
	if !bytes.Equal(data[:len(snapshotMagic)], snapshotMagic) {
		return empty, ErrBadSnapshot
	}
	size := binary.LittleEndian.Uint64(data[len(snapshotMagic):header])
	if size > uint64(len(data)-header-sha256.Size) {
		return empty, ErrBadSnapshot
	}
	payloadEnd := header + int(size)
	if len(data) != payloadEnd+sha256.Size {
		return empty, ErrBadSnapshot
	}
	payload := data[header:payloadEnd]
	checksum := data[payloadEnd:]
	digest := sha256.Sum256(payload)
	if !bytes.Equal(checksum, digest[:]) {
		return empty, ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(payload, &state); err != nil {
		return empty, ErrBadSnapshot
	}
	return state, nil
}

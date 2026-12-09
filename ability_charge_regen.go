package task

import (
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Errors reported by the ability charge pool.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrInvalidConfig   = errors.New("invalid config")
	ErrBadSnapshot     = errors.New("malformed snapshot")
	ErrAbilityExists   = errors.New("ability already registered")
	ErrAbilityMissing  = errors.New("ability not registered")
	ErrChargesSpent    = errors.New("no charge available")
	ErrRegistryFull    = errors.New("ability registry full")
)

// maxAbilityLimit caps the number of simultaneously active abilities.
const maxAbilityLimit = 8192

// snapshotVersion tags the snapshot layout so foreign payloads are rejected.
const snapshotVersion = 1

// RegenConfig bounds one charge pool.
type RegenConfig struct {
	MaxAbilities  int
	DefaultMax    int
	DefaultRefill time.Duration
	MaxRefill     time.Duration
}

// AbilitySpec registers one ability for one player.
type AbilitySpec struct {
	Player       string
	Ability      string
	MaxCharges   int
	Refill       time.Duration
	StartCharges int
}

// ChargeView is the observable state of one ability charge pool.
type ChargeView struct {
	Player     string
	Ability    string
	Charges    int
	MaxCharges int
	Refill     time.Duration
	NextIn     time.Duration
	Full       bool
}

// ChargeStats counts the activity of one charge pool.
type ChargeStats struct {
	Registered  int   `json:"registered"`
	Retired     int   `json:"retired"`
	Spent       int64 `json:"spent"`
	Refilled    int64 `json:"refilled"`
	Regenerated int64 `json:"regenerated"`
	Rejected    int64 `json:"rejected"`
	Active      int   `json:"active"`
	Rounds      int64 `json:"rounds"`
	Traversals  int64 `json:"traversals"`
}

// abilityRow is one registered ability charge pool.
type abilityRow struct {
	player   string
	ability  string
	charges  int
	max      int
	refill   time.Duration
	progress time.Duration
	anchor   time.Time
}

// ChargeRegen tracks per-player ability charges and their regeneration.
type ChargeRegen struct {
	cfg RegenConfig

	mu    sync.Mutex
	now   time.Time
	rows  map[string]abilityRow
	stats ChargeStats
}

// NewChargeRegen builds a usable, empty charge pool with the given bounds.
func NewChargeRegen(cfg RegenConfig) *ChargeRegen {
	return &ChargeRegen{
		cfg:  clampConfig(cfg),
		now:  time.Unix(0, 0),
		rows: make(map[string]abilityRow),
	}
}

// Config returns the bounds the pool was built with.
func (c *ChargeRegen) Config() RegenConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Configure replaces the bounds without touching registered abilities.
func (c *ChargeRegen) Configure(cfg RegenConfig) error {
	if err := validateConfig(cfg); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = clampConfig(cfg)
	return nil
}

// Now reports the time of the most recent regeneration step.
func (c *ChargeRegen) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// RegisterAbility adds one charge pool for a player ability.
func (c *ChargeRegen) RegisterAbility(spec AbilitySpec) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	maxCharges := spec.MaxCharges
	if maxCharges == 0 {
		maxCharges = c.cfg.DefaultMax
	}
	refill := spec.Refill
	if refill == 0 {
		refill = c.cfg.DefaultRefill
	}
	if spec.Player == "" || spec.Ability == "" ||
		maxCharges <= 0 || refill <= 0 || refill > c.cfg.MaxRefill ||
		spec.StartCharges < 0 || spec.StartCharges > maxCharges {
		c.stats.Rejected++
		return ErrInvalidArgument
	}
	key := abilityKey(spec.Player, spec.Ability)
	if _, ok := c.rows[key]; ok {
		c.stats.Rejected++
		return ErrAbilityExists
	}
	if len(c.rows) >= c.abilityLimit() {
		c.stats.Rejected++
		return ErrRegistryFull
	}
	c.rows[key] = abilityRow{
		player:   spec.Player,
		ability:  spec.Ability,
		charges:  spec.StartCharges,
		max:      maxCharges,
		refill:   refill,
		progress: 0,
		anchor:   c.now,
	}
	c.stats.Registered++
	return nil
}

// RetireAbility removes one registered ability charge pool.
func (c *ChargeRegen) RetireAbility(player, ability string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := abilityKey(player, ability)
	if _, ok := c.rows[key]; !ok {
		c.stats.Rejected++
		return ErrAbilityMissing
	}
	delete(c.rows, key)
	c.stats.Retired++
	return nil
}

// TuneRefill changes the regeneration cadence of one registered ability.
func (c *ChargeRegen) TuneRefill(player, ability string, interval time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.rows[abilityKey(player, ability)]
	if !ok {
		c.stats.Rejected++
		return ErrAbilityMissing
	}
	if interval <= 0 || interval > c.cfg.MaxRefill {
		c.stats.Rejected++
		return ErrInvalidArgument
	}
	row.refill = interval
	if row.progress >= interval {
		row.progress = interval - 1
	}
	c.rows[abilityKey(player, ability)] = row
	return nil
}

// SpendCharge consumes exactly one charge and reports the remaining count.
func (c *ChargeRegen) SpendCharge(player, ability string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := abilityKey(player, ability)
	row, ok := c.rows[key]
	if !ok {
		c.stats.Rejected++
		return 0, ErrAbilityMissing
	}
	if row.charges == 0 {
		c.stats.Rejected++
		return 0, ErrChargesSpent
	}
	row.charges--
	c.rows[key] = row
	c.stats.Spent++
	return row.charges, nil
}

// RefillCharges brings one ability back to its maximum charge count.
func (c *ChargeRegen) RefillCharges(player, ability string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := abilityKey(player, ability)
	row, ok := c.rows[key]
	if !ok {
		c.stats.Rejected++
		return 0, ErrAbilityMissing
	}
	row.charges = row.max
	row.progress = 0
	c.rows[key] = row
	c.stats.Refilled++
	return row.charges, nil
}

// AdvanceRegen advances every ability to now and reports how many charges
// were restored.
func (c *ChargeRegen) AdvanceRegen(now time.Time) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	restored := 0
	for key, row := range c.rows {
		var delta time.Duration
		if now.After(row.anchor) {
			delta = now.Sub(row.anchor)
			row.anchor = now
		}
		if row.charges < row.max && delta > 0 {
			row.progress += delta
			for row.progress >= row.refill && row.charges < row.max {
				row.progress -= row.refill
				row.charges++
				restored++
			}
			if row.charges >= row.max {
				row.progress = 0
			}
		}
		c.rows[key] = row
	}
	c.now = now
	c.stats.Rounds++
	c.stats.Traversals += int64(len(c.rows))
	c.stats.Regenerated += int64(restored)
	return restored, nil
}

// ChargeState reports the observable charge view of one ability.
func (c *ChargeRegen) ChargeState(player, ability string) (ChargeView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.rows[abilityKey(player, ability)]
	if !ok {
		return ChargeView{}, false
	}
	view := ChargeView{
		Player:     row.player,
		Ability:    row.ability,
		Charges:    row.charges,
		MaxCharges: row.max,
		Refill:     row.refill,
	}
	if row.charges >= row.max {
		view.Full = true
	} else {
		view.NextIn = row.refill - row.progress
	}
	return view, true
}

// Stats reports the counters of the pool.
func (c *ChargeRegen) Stats() ChargeStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := c.stats
	stats.Active = len(c.rows)
	return stats
}

// snapshotRow is the serialized form of one ability charge pool.
type snapshotRow struct {
	Player   string        `json:"player"`
	Ability  string        `json:"ability"`
	Charges  int           `json:"charges"`
	Max      int           `json:"max"`
	Refill   time.Duration `json:"refill"`
	Progress time.Duration `json:"progress"`
	Anchor   time.Time     `json:"anchor"`
}

// snapshot is the serialized form of the whole pool.
type snapshot struct {
	Version int           `json:"version"`
	Config  RegenConfig   `json:"config"`
	Now     time.Time     `json:"now"`
	Rows    []snapshotRow `json:"rows"`
	Stats   ChargeStats   `json:"stats"`
}

// Snapshot serializes the registered abilities, their charge views and the
// counters.
func (c *ChargeRegen) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	snap := snapshot{
		Version: snapshotVersion,
		Config:  c.cfg,
		Now:     c.now,
		Rows:    make([]snapshotRow, 0, len(c.rows)),
		Stats:   c.stats,
	}
	snap.Stats.Active = len(c.rows)
	for _, row := range c.rows {
		snap.Rows = append(snap.Rows, snapshotRow{
			Player:   row.player,
			Ability:  row.ability,
			Charges:  row.charges,
			Max:      row.max,
			Refill:   row.refill,
			Progress: row.progress,
			Anchor:   row.anchor,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole pool state with one snapshot atomically.
func (c *ChargeRegen) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateConfig(snap.Config); err != nil {
		return ErrBadSnapshot
	}
	if snap.Stats.Registered < 0 || snap.Stats.Retired < 0 ||
		snap.Stats.Spent < 0 || snap.Stats.Refilled < 0 ||
		snap.Stats.Regenerated < 0 || snap.Stats.Rejected < 0 ||
		snap.Stats.Active < 0 || snap.Stats.Rounds < 0 || snap.Stats.Traversals < 0 {
		return ErrBadSnapshot
	}
	rows := make(map[string]abilityRow, len(snap.Rows))
	for _, entry := range snap.Rows {
		if entry.Player == "" || entry.Ability == "" ||
			entry.Max <= 0 || entry.Refill <= 0 ||
			entry.Charges < 0 || entry.Charges > entry.Max ||
			entry.Progress < 0 || entry.Progress >= entry.Refill {
			return ErrBadSnapshot
		}
		key := abilityKey(entry.Player, entry.Ability)
		if _, dup := rows[key]; dup {
			return ErrBadSnapshot
		}
		rows[key] = abilityRow{
			player:   entry.Player,
			ability:  entry.Ability,
			charges:  entry.Charges,
			max:      entry.Max,
			refill:   entry.Refill,
			progress: entry.Progress,
			anchor:   entry.Anchor,
		}
	}
	if len(rows) > maxAbilityLimit {
		return ErrBadSnapshot
	}
	stats := snap.Stats
	stats.Active = len(rows)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = clampConfig(snap.Config)
	c.now = snap.Now
	c.rows = rows
	c.stats = stats
	return nil
}

// abilityLimit reports how many abilities may be active at once.
func (c *ChargeRegen) abilityLimit() int {
	if c.cfg.MaxAbilities < maxAbilityLimit {
		return c.cfg.MaxAbilities
	}
	return maxAbilityLimit
}

// abilityKey builds the registry key for one player ability pair.
func abilityKey(player, ability string) string {
	return player + "\x00" + ability
}

// validateConfig rejects bounds the pool cannot honour.
func validateConfig(cfg RegenConfig) error {
	if cfg.MaxAbilities <= 0 || cfg.DefaultMax <= 0 ||
		cfg.DefaultRefill <= 0 || cfg.MaxRefill < cfg.DefaultRefill {
		return ErrInvalidConfig
	}
	return nil
}

// clampConfig enforces the hard registry cap on the given bounds.
func clampConfig(cfg RegenConfig) RegenConfig {
	if cfg.MaxAbilities > maxAbilityLimit {
		cfg.MaxAbilities = maxAbilityLimit
	}
	return cfg
}

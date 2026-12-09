package task

import (
	"errors"
	"sync"
	"time"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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
		cfg:  cfg,
		now:  time.Unix(0, 0),
		rows: make(map[string]abilityRow),
	}
}

// Config returns the bounds the pool was built with.
func (c *ChargeRegen) Config() RegenConfig {
	return c.cfg
}

// Configure replaces the bounds without touching registered abilities.
func (c *ChargeRegen) Configure(cfg RegenConfig) error {
	return errNotImplemented
}

// Now reports the time of the most recent regeneration step.
func (c *ChargeRegen) Now() time.Time {
	return c.now
}

// RegisterAbility adds one charge pool for a player ability.
func (c *ChargeRegen) RegisterAbility(spec AbilitySpec) error {
	return errNotImplemented
}

// RetireAbility removes one registered ability charge pool.
func (c *ChargeRegen) RetireAbility(player, ability string) error {
	return errNotImplemented
}

// TuneRefill changes the regeneration cadence of one registered ability.
func (c *ChargeRegen) TuneRefill(player, ability string, interval time.Duration) error {
	return errNotImplemented
}

// SpendCharge consumes exactly one charge and reports the remaining count.
func (c *ChargeRegen) SpendCharge(player, ability string) (int, error) {
	return 0, errNotImplemented
}

// RefillCharges brings one ability back to its maximum charge count.
func (c *ChargeRegen) RefillCharges(player, ability string) (int, error) {
	return 0, errNotImplemented
}

// AdvanceRegen advances every ability to now and reports how many charges
// were restored.
func (c *ChargeRegen) AdvanceRegen(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// ChargeState reports the observable charge view of one ability.
func (c *ChargeRegen) ChargeState(player, ability string) (ChargeView, bool) {
	return ChargeView{}, false
}

// Stats reports the counters of the pool.
func (c *ChargeRegen) Stats() ChargeStats {
	return ChargeStats{}
}

// Snapshot serializes the registered abilities, their charge views and the
// counters.
func (c *ChargeRegen) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole pool state with one snapshot atomically.
func (c *ChargeRegen) Restore(data []byte) error {
	return errNotImplemented
}

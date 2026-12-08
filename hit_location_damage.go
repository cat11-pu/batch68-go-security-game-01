package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while resolving hits, healing parts and moving the ledger
// across snapshots.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrUnknownPart    = errors.New("unknown body part")
	ErrDuplicateHit   = errors.New("duplicate hit id")
	ErrPlateNotFound  = errors.New("armor plate not found")
	ErrDead           = errors.New("subject is dead")
	ErrBadSnapshot    = errors.New("bad hit location snapshot")
)

// PartState is the wound state of one body part.
type PartState int

// Part states.
const (
	StateIntact PartState = iota
	StateInjured
	StateDisabled
)

// String renders the part state for diagnostics.
func (s PartState) String() string {
	switch s {
	case StateIntact:
		return "intact"
	case StateInjured:
		return "injured"
	case StateDisabled:
		return "disabled"
	default:
		return "unknown"
	}
}

// PartSpec is the damage multiplier and wound thresholds of one body part.
type PartSpec struct {
	Name              string
	DamagePercent     int
	BleedPerStack     int
	InjuredThreshold  int
	DisabledThreshold int
}

// ArmorPlate is one armor segment covering a half-open angle interval of a
// body part.
type ArmorPlate struct {
	ID            string
	Part          string
	CoverageStart int
	CoverageEnd   int
	Durability    int
	MaxDurability int
}

// DamageConfig carries the health pool and the stacking limits of one ledger.
type DamageConfig struct {
	MaxHealth      int
	MaxPartDamage  int
	MaxBleedStacks int
}

// HitRequest is one incoming hit at one impact angle.
type HitRequest struct {
	HitID       string
	Part        string
	ImpactAngle int
	Damage      int
	Penetration int
}

// HitResult reports the armor split and the wound state after one hit.
type HitResult struct {
	HitID         string
	Part          string
	PlateID       string
	ArmorDamage   int
	ThroughDamage int
	PartDamage    int
	TotalDamage   int
	State         PartState
	BleedStacks   int
}

// PartStatus is the current wound and armor summary of one part.
type PartStatus struct {
	Part         string
	Damage       int
	State        PartState
	BleedStacks  int
	ActivePlates int
}

// TickResult reports the bleeding applied over one time slice.
type TickResult struct {
	BleedDamage int
	Health      int
	Dead        bool
}

// DamageStats reports cumulative counters and the current health.
type DamageStats struct {
	Hits           int
	Rejected       int
	Absorbed       int
	PartDamage     int
	DisabledEvents int
	Heals          int
	Patches        int
	BleedDamage    int
	Health         int
	Dead           bool
}

type partRecord struct {
	spec        PartSpec
	damage      int
	state       PartState
	bleedStacks int
}

// HitLocationDamage owns the body part ledger, the armor plates and the bleeding
// state of one subject.
type HitLocationDamage struct {
	mu     sync.Mutex
	cfg    DamageConfig
	parts  map[string]*partRecord
	order  []string
	plates []ArmorPlate
	seen   map[string]bool
	health int
	dead   bool
	stats  DamageStats
}

// NewHitLocationDamage builds a ledger with intact parts, full health and the
// registered armor plates.
func NewHitLocationDamage(parts []PartSpec, plates []ArmorPlate, cfg DamageConfig) *HitLocationDamage {
	return &HitLocationDamage{
		cfg:    cfg,
		parts:  make(map[string]*partRecord),
		plates: append([]ArmorPlate(nil), plates...),
		seen:   make(map[string]bool),
		health: cfg.MaxHealth,
	}
}

// Config returns the limits the ledger was built with.
func (h *HitLocationDamage) Config() DamageConfig {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg
}

// Parts returns the registered part specifications in registration order.
func (h *HitLocationDamage) Parts() []PartSpec {
	h.mu.Lock()
	defer h.mu.Unlock()
	return nil
}

// ArmorPlates returns the registered plates of one part in registration order.
func (h *HitLocationDamage) ArmorPlates(part string) []ArmorPlate {
	h.mu.Lock()
	defer h.mu.Unlock()
	return nil
}

// Hit resolves one incoming hit against armor and the body part.
func (h *HitLocationDamage) Hit(req HitRequest) (HitResult, error) {
	return HitResult{}, errNotImplemented
}

// Heal restores accumulated damage and removes one bleeding stack.
func (h *HitLocationDamage) Heal(part string, amount int) (PartStatus, error) {
	return PartStatus{}, errNotImplemented
}

// PatchPlate restores one armor plate to a given durability.
func (h *HitLocationDamage) PatchPlate(plateID string, durability int) error {
	return errNotImplemented
}

// PartStatus reports the wound and armor summary of one part.
func (h *HitLocationDamage) PartStatus(part string) (PartStatus, error) {
	return PartStatus{}, errNotImplemented
}

// Health returns the remaining health.
func (h *HitLocationDamage) Health() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return 0
}

// Dead reports whether health reached zero.
func (h *HitLocationDamage) Dead() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return false
}

// Tick applies bleeding damage for the given number of seconds.
func (h *HitLocationDamage) Tick(seconds int) (TickResult, error) {
	return TickResult{}, errNotImplemented
}

// Stats reports cumulative counters and the current health.
func (h *HitLocationDamage) Stats() DamageStats {
	h.mu.Lock()
	defer h.mu.Unlock()
	return DamageStats{}
}

// Snapshot exports part damage, states, bleeding, plate durability, health and
// counters.
func (h *HitLocationDamage) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger state from a snapshot.
func (h *HitLocationDamage) Restore(data []byte) error {
	return errNotImplemented
}

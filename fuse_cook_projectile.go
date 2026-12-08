package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while advancing the fuse and projectile.
var (
	ErrInvalidConfig      = errors.New("invalid fuse config")
	ErrInvalidInput       = errors.New("invalid input")
	ErrAlreadyArmed       = errors.New("projectile already armed")
	ErrNotArmed           = errors.New("projectile not armed")
	ErrInvalidDirection   = errors.New("invalid throw direction")
	ErrProjectileInactive = errors.New("projectile inactive")
	ErrNotDud             = errors.New("projectile is not a dud")
	ErrInvalidTarget      = errors.New("invalid target")
	ErrDuplicateTarget    = errors.New("duplicate target")
	ErrBadSnapshot        = errors.New("bad fuse snapshot")
)

// Vec is one integer cell coordinate.
type Vec struct {
	X int
	Y int
}

// SurfaceKind classifies one registered surface cell.
type SurfaceKind int

const (
	SurfaceOpen SurfaceKind = iota
	SurfaceWall
	SurfaceWater
	SurfaceInert
)

// String renders the surface kind for diagnostics.
func (s SurfaceKind) String() string {
	switch s {
	case SurfaceOpen:
		return "open"
	case SurfaceWall:
		return "wall"
	case SurfaceWater:
		return "water"
	case SurfaceInert:
		return "inert"
	default:
		return "unknown"
	}
}

// ThrowPhase is the lifecycle phase of one projectile.
type ThrowPhase int

const (
	PhaseIdle ThrowPhase = iota
	PhaseArmed
	PhaseFlying
	PhaseSliding
	PhaseDud
	PhaseExploded
)

// String renders the projectile phase for diagnostics.
func (p ThrowPhase) String() string {
	switch p {
	case PhaseIdle:
		return "idle"
	case PhaseArmed:
		return "armed"
	case PhaseFlying:
		return "flying"
	case PhaseSliding:
		return "sliding"
	case PhaseDud:
		return "dud"
	case PhaseExploded:
		return "exploded"
	default:
		return "unknown"
	}
}

// FuseConfig bounds one throwable ledger.
type FuseConfig struct {
	FuseFrames      int
	MaxBounces      int
	Speed           int
	DampingPercent  int
	StepCells       int
	BlastRadius     int
	MaxBlastTargets int
	BlastDamage     int
	OwnerHP         int
}

// ProjectileState is the observable throwable snapshot.
type ProjectileState struct {
	Phase         ThrowPhase
	FuseRemaining int
	Position      Vec
	Velocity      Vec
	Bounces       int
	Held          bool
}

// StepEvent reports one advanced frame.
type StepEvent struct {
	Frame     int
	Position  Vec
	Bounced   bool
	Surface   SurfaceKind
	BecameDud bool
	Exploded  bool
}

// BlastHit is one target inside the blast set.
type BlastHit struct {
	ID        string
	Damage    int
	Distance  int
	Knockback int
}

// ExplosionResult is the settled blast of one detonation.
type ExplosionResult struct {
	At             Vec
	Hits           []BlastHit
	OwnerDamaged   bool
	ExplosionIndex int
}

// FuseStats reports cumulative ledger counters.
type FuseStats struct {
	Arms              int
	Throws            int
	Frames            int
	Bounces           int
	Explosions        int
	Duds              int
	CookingExplosions int
	Pickups           int
}

type fuseTarget struct {
	at Vec
	hp int
}

// FuseCookProjectile owns one throwable, its fuse, surface map and blast set.
type FuseCookProjectile struct {
	mu          sync.Mutex
	cfg         FuseConfig
	ownerID     string
	ownerAt     Vec
	ownerHP     int
	phase       ThrowPhase
	held        bool
	fuse        int
	pos         Vec
	velocity    Vec
	bounces     int
	frames      int
	targets     map[string]*fuseTarget
	targetOrder []string
	surfaces    map[Vec]SurfaceKind
	explosions  int
	lastBlast   ExplosionResult
	hasBlast    bool
	stats       FuseStats
}

// NewFuseCookProjectile validates the bounds and places an idle throwable at
// the origin with the owner registered as a blast target.
func NewFuseCookProjectile(cfg FuseConfig, ownerID string) (*FuseCookProjectile, error) {
	return nil, errNotImplemented
}

// Config returns the bounds this ledger was built with.
func (p *FuseCookProjectile) Config() FuseConfig {
	return FuseConfig{}
}

// Owner returns the thrower identifier.
func (p *FuseCookProjectile) Owner() string {
	return ""
}

// OwnerHP returns the remaining health of the thrower.
func (p *FuseCookProjectile) OwnerHP() int {
	return 0
}

// State returns the observable projectile state.
func (p *FuseCookProjectile) State() ProjectileState {
	return ProjectileState{}
}

// Arm pulls the pin and starts the fuse while the throwable is held.
func (p *FuseCookProjectile) Arm() (ProjectileState, error) {
	return ProjectileState{}, errNotImplemented
}

// Hold cooks the fuse for the given number of held frames.
func (p *FuseCookProjectile) Hold(frames int) (ProjectileState, error) {
	return ProjectileState{}, errNotImplemented
}

// Throw releases the armed projectile along a unit direction.
func (p *FuseCookProjectile) Throw(direction Vec) (ProjectileState, error) {
	return ProjectileState{}, errNotImplemented
}

// Advance runs the fuse and sweep for the given number of logical frames.
func (p *FuseCookProjectile) Advance(frames int) ([]StepEvent, error) {
	return nil, errNotImplemented
}

// AddTarget registers one blast target.
func (p *FuseCookProjectile) AddTarget(id string, at Vec, hp int) error {
	return errNotImplemented
}

// TargetHP returns the remaining health of one target.
func (p *FuseCookProjectile) TargetHP(id string) (int, bool) {
	return 0, false
}

// SetSurface registers one special surface cell.
func (p *FuseCookProjectile) SetSurface(at Vec, kind SurfaceKind) error {
	return errNotImplemented
}

// Pickup picks up a retained dud, which no longer counts down.
func (p *FuseCookProjectile) Pickup() error {
	return errNotImplemented
}

// Explosions returns how many detonations were settled.
func (p *FuseCookProjectile) Explosions() int {
	return 0
}

// LastExplosion returns the settled blast of the latest detonation.
func (p *FuseCookProjectile) LastExplosion() (ExplosionResult, bool) {
	return ExplosionResult{}, false
}

// Stats reports cumulative ledger counters.
func (p *FuseCookProjectile) Stats() FuseStats {
	return FuseStats{}
}

// Snapshot exports the fuse, bounce budget, surface map and blast history.
func (p *FuseCookProjectile) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full projectile state from a snapshot.
func (p *FuseCookProjectile) Restore(data []byte) error {
	return errNotImplemented
}

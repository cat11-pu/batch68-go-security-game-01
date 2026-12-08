package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while adjusting the scope, freezing shots and resolving
// ballistic records.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidZero     = errors.New("invalid zero distance")
	ErrNotAimed        = errors.New("scope is not raised")
	ErrFrameRegression = errors.New("frame regression")
	ErrDuplicateShot   = errors.New("duplicate shot id")
	ErrShotCap         = errors.New("shot record limit reached")
	ErrShotUnknown     = errors.New("shot record not found")
	ErrBadSnapshot     = errors.New("bad scope snapshot")
)

// ScopeConfig carries the zeroing steps, the windage scale and the ballistic
// constants of one scope.
type ScopeConfig struct {
	MaxZeroDistance      int
	ZeroStep             int
	MaxWindageClicks     int
	ClickValueMM         int
	StabilityFrames      int
	MaxBreathSwayMM      int
	MaxShots             int
	BallisticCoefficient int
	DropFactorMM         int
	HitRadiusMM          int
}

// ShotRequest is one trigger pull at one logical frame.
type ShotRequest struct {
	ShotID         string
	Frame          int
	TargetDistance int
	CrossWind      int
}

// ShotSnapshot is the frozen aim state of one shot.
type ShotSnapshot struct {
	ShotID         string
	FireFrame      int
	ZeroDistance   int
	WindageClicks  int
	CrossWind      int
	TargetDistance int
	Stability      int
	Stable         bool
	SwayMM         int
	FlightFrames   int
}

// ShotResult is the ballistic outcome kept for one shot.
type ShotResult struct {
	ShotID        string
	Snapshot      ShotSnapshot
	VerticalMM    int
	HorizontalMM  int
	Hit           bool
	ResolvedFrame int
}

// ScopeStats reports cumulative counters of one scope.
type ScopeStats struct {
	Shots         int
	Rejected      int
	Adjustments   int
	Clamps        int
	StableShots   int
	UnstableShots int
	Hits          int
}

// ScopeZeroWindage owns the zero distance, the windage clicks, the stability
// progress and the frozen shot records of one weapon.
type ScopeZeroWindage struct {
	mu           sync.Mutex
	cfg          ScopeConfig
	frame        int
	aimed        bool
	zeroDistance int
	windage      int
	stability    int
	shots        map[string]ShotResult
	order        []string
	stats        ScopeStats
}

// NewScopeZeroWindage builds a lowered scope with the configured base zero.
func NewScopeZeroWindage(cfg ScopeConfig) *ScopeZeroWindage {
	return &ScopeZeroWindage{cfg: cfg, zeroDistance: cfg.ZeroStep, shots: make(map[string]ShotResult)}
}

// Config returns the limits the scope was built with.
func (s *ScopeZeroWindage) Config() ScopeConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Aim raises the scope and clears the stability progress.
func (s *ScopeZeroWindage) Aim() error {
	return errNotImplemented
}

// Stow lowers the scope and clears the stability progress.
func (s *ScopeZeroWindage) Stow() error {
	return errNotImplemented
}

// Reload clears the stability progress without changing zero or windage.
func (s *ScopeZeroWindage) Reload() error {
	return errNotImplemented
}

// Aimed reports whether the scope is raised.
func (s *ScopeZeroWindage) Aimed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return false
}

// SetZero changes the zero distance and resets the stability progress.
func (s *ScopeZeroWindage) SetZero(distance int) error {
	return errNotImplemented
}

// ZeroDistance returns the current zero distance.
func (s *ScopeZeroWindage) ZeroDistance() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// AdjustWindage changes the windage clicks and returns the clamped value.
func (s *ScopeZeroWindage) AdjustWindage(clicks int) (int, error) {
	return 0, errNotImplemented
}

// WindageClicks returns the current windage clicks.
func (s *ScopeZeroWindage) WindageClicks() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// AdvanceFrame moves the logical frame forward and builds stability progress.
func (s *ScopeZeroWindage) AdvanceFrame(frame int) error {
	return errNotImplemented
}

// Frame returns the current logical frame.
func (s *ScopeZeroWindage) Frame() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// Stability returns the current stability progress in frames.
func (s *ScopeZeroWindage) Stability() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// Fire freezes the current aim state and records one ballistic outcome.
func (s *ScopeZeroWindage) Fire(req ShotRequest) (ShotResult, error) {
	return ShotResult{}, errNotImplemented
}

// Resolve returns the stored outcome of one shot.
func (s *ScopeZeroWindage) Resolve(shotID string) (ShotResult, error) {
	return ShotResult{}, errNotImplemented
}

// LastShot returns the most recent frozen snapshot.
func (s *ScopeZeroWindage) LastShot() (ShotSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ShotSnapshot{}, false
}

// PendingShots returns the number of stored shot records.
func (s *ScopeZeroWindage) PendingShots() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return 0
}

// Stats reports cumulative counters of the scope.
func (s *ScopeZeroWindage) Stats() ScopeStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ScopeStats{}
}

// Snapshot exports the frame, zero, windage, stability, aim state and shot
// records.
func (s *ScopeZeroWindage) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the scope state from a snapshot.
func (s *ScopeZeroWindage) Restore(data []byte) error {
	return errNotImplemented
}

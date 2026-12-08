package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while scoring candidates, holding occlusion grace and
// switching the soft lock target of one player.
var (
	ErrInvalidConfig     = errors.New("invalid lock config")
	ErrFrameRegression   = errors.New("frame regression")
	ErrSwitchCoolingDown = errors.New("manual switch is cooling down")
	ErrBadSnapshot       = errors.New("bad lock snapshot")
)

// LockConfig carries the score weights, switch margin, grace and cooldown of
// one soft lock controller.
type LockConfig struct {
	MaxCandidates        int
	SwitchMargin         int
	GraceFrames          int
	SwitchCooldownFrames int
	MaxAngleDegrees      int
	DistanceWeight       int
	AngleWeight          int
	ThreatWeight         int
	VisibleBonus         int
	MaxScreenDistance    int
}

// Candidate is one potential target inside a world snapshot.
type Candidate struct {
	ID           string
	ScreenX      int
	ScreenY      int
	AngleDegrees int
	Threat       int
	Visible      bool
	Alive        bool
}

// WorldSnapshot is the candidate list of one logical frame.
type WorldSnapshot struct {
	Frame      int
	Candidates []Candidate
}

// CandidateScore is the ranked score of one candidate.
type CandidateScore struct {
	ID      string
	Score   int
	Rank    int
	Visible bool
}

// LockTarget is the observable locked target.
type LockTarget struct {
	ID             string
	Score          int
	Visible        bool
	LastVisibleX   int
	LastVisibleY   int
	GraceRemaining int
}

// LockState is the observable controller state.
type LockState struct {
	Frame             int
	Locked            bool
	TargetID          string
	GraceRemaining    int
	CooldownRemaining int
	AimAssist         bool
	CameraFollow      bool
	DamageModified    bool
}

// ManualSwitchRequest is one directional switch input.
type ManualSwitchRequest struct {
	Frame              int
	DirectionDegrees   int
	SectorWidthDegrees int
}

// ManualSwitchResult reports one manual switch attempt.
type ManualSwitchResult struct {
	Switched          bool
	TargetID          string
	Score             int
	CooldownRemaining int
}

// LockStats reports cumulative counters.
type LockStats struct {
	Evaluations     int
	AutoSwitches    int
	ManualSwitches  int
	GraceStarts     int
	GraceRecoveries int
	GraceExpiries   int
	RejectedFrames  int
	ManualFailures  int
}

// SoftLockTargeting owns the current target, the candidate scores, the
// occlusion grace window and the manual switch cooldown.
type SoftLockTargeting struct {
	cfg       LockConfig
	frame     int
	target    LockTarget
	grace     int
	cooldown  int
	scores    []CandidateScore
	stats     LockStats
	evaluated bool
}

// NewSoftLockTargeting builds a controller with no locked target.
func NewSoftLockTargeting(cfg LockConfig) (*SoftLockTargeting, error) {
	return &SoftLockTargeting{cfg: cfg}, errNotImplemented
}

// Config returns the bounds the controller was built with.
func (s *SoftLockTargeting) Config() LockConfig {
	return s.cfg
}

// Evaluate scores the given world snapshot and updates the locked target.
func (s *SoftLockTargeting) Evaluate(snap WorldSnapshot) (LockState, error) {
	return LockState{}, errNotImplemented
}

// ManualSwitch attempts a directional target switch.
func (s *SoftLockTargeting) ManualSwitch(req ManualSwitchRequest) (ManualSwitchResult, error) {
	return ManualSwitchResult{}, errNotImplemented
}

// ClearLock drops the current target without grace.
func (s *SoftLockTargeting) ClearLock() LockState {
	return LockState{}
}

// State reports the observable controller state.
func (s *SoftLockTargeting) State() LockState {
	return LockState{}
}

// Target reports the current locked target.
func (s *SoftLockTargeting) Target() (LockTarget, bool) {
	return LockTarget{}, false
}

// Scores reports the ranked candidate scores of the last evaluation.
func (s *SoftLockTargeting) Scores() []CandidateScore {
	return nil
}

// Snapshot exports the full controller state.
func (s *SoftLockTargeting) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full controller state from a snapshot.
func (s *SoftLockTargeting) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative counters.
func (s *SoftLockTargeting) Stats() LockStats {
	return LockStats{}
}

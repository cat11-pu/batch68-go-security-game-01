package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering radiation sources, integrating dose and
// driving the sickness stage of one character.
var (
	ErrInvalidConfig        = errors.New("invalid dose config")
	ErrInvalidSource        = errors.New("invalid radiation source")
	ErrDuplicateSource      = errors.New("duplicate radiation source")
	ErrUnknownSource        = errors.New("unknown radiation source")
	ErrSourceLimit          = errors.New("radiation source limit reached")
	ErrFrameRegression      = errors.New("frame regression")
	ErrTreatmentUnavailable = errors.New("treatment unavailable")
	ErrBadSnapshot          = errors.New("bad dose snapshot")
)

// SicknessStage is the radiation sickness stage of the tracked character.
type SicknessStage int

const (
	StageSafe SicknessStage = iota
	StageExposed
	StageMild
	StageModerate
	StageSevere
	StageTreatment
	StageRecovered
)

// String renders the sickness stage for diagnostics.
func (s SicknessStage) String() string {
	switch s {
	case StageSafe:
		return "safe"
	case StageExposed:
		return "exposed"
	case StageMild:
		return "mild"
	case StageModerate:
		return "moderate"
	case StageSevere:
		return "severe"
	case StageTreatment:
		return "treatment"
	case StageRecovered:
		return "recovered"
	default:
		return "unknown"
	}
}

// DoseConfig carries the rate bounds, stage thresholds, half life, treatment
// length and drug budget of one dose ledger.
type DoseConfig struct {
	SafeRate        int
	MaxRate         int
	MaxDose         int
	MildDose        int
	ModerateDose    int
	SevereDose      int
	HalfLifeFrames  int
	TreatmentFrames int
	StageDrop       int
	DrugRatePercent int
	DrugFrames      int
	MaxSources      int
	MaxShieldPermil int
}

// RadiationSource is one emitting object registered on the ledger.
type RadiationSource struct {
	ID             string
	Intensity      int
	Distance       int
	ShieldPermille int
}

// ShieldLayer is one worn layer contributing a multiplicative shield factor.
type ShieldLayer struct {
	ID       string
	Permille int
}

// DoseTick reports the outcome of one integration step.
type DoseTick struct {
	Frame       int
	Rate        int
	Accumulated int
	Stage       SicknessStage
	Decayed     int
	DrugFrames  int
	RateCapped  bool
	DoseCapped  bool
}

// TreatmentResult reports one treatment transition.
type TreatmentResult struct {
	Stage       SicknessStage
	Progress    int
	Remaining   int
	Completed   bool
	Accumulated int
}

// DrugStatus reports the active anti radiation drug.
type DrugStatus struct {
	Frames      int
	RatePercent int
	Refreshed   bool
}

// DoseState is the observable ledger state.
type DoseState struct {
	Frame             int
	Rate              int
	Accumulated       int
	Stage             SicknessStage
	TreatmentProgress int
	DrugFrames        int
	Sources           int
	ShieldPermille    int
}

// DoseStats reports cumulative counters.
type DoseStats struct {
	Ticks               int
	RateCapped          int
	DoseCapped          int
	DecayTicks          int
	TreatmentsStarted   int
	TreatmentsCompleted int
	DrugsTaken          int
	SourcesAdded        int
}

// RadiationDoseLedger owns the source table, the shield stack, the accumulated
// dose, the sickness stage and the treatment progress of one character.
type RadiationDoseLedger struct {
	cfg         DoseConfig
	frame       int
	sources     []RadiationSource
	layers      []ShieldLayer
	shield      int
	rate        int
	accumulated int
	stage       SicknessStage
	stageBase   int
	preStage    SicknessStage
	progress    int
	inTreatment bool
	drugFrames  int
	decayLeft   int
	stats       DoseStats
}

// NewRadiationDoseLedger builds a ledger standing in a safe area with an empty
// source table.
func NewRadiationDoseLedger(cfg DoseConfig) (*RadiationDoseLedger, error) {
	return &RadiationDoseLedger{cfg: cfg, stage: StageSafe, shield: 1000}, errNotImplemented
}

// Config returns the bounds the ledger was built with.
func (l *RadiationDoseLedger) Config() DoseConfig {
	return l.cfg
}

// AddSource registers one emitting object.
func (l *RadiationDoseLedger) AddSource(src RadiationSource) error {
	return errNotImplemented
}

// RemoveSource unregisters one emitting object.
func (l *RadiationDoseLedger) RemoveSource(id string) error {
	return errNotImplemented
}

// SetShieldLayers replaces the worn shield stack and returns the effective
// permille.
func (l *RadiationDoseLedger) SetShieldLayers(layers []ShieldLayer) (int, error) {
	return 0, errNotImplemented
}

// Tick integrates one logical frame.
func (l *RadiationDoseLedger) Tick(frame int) (DoseTick, error) {
	return DoseTick{}, errNotImplemented
}

// StartTreatment begins or resumes a treatment course.
func (l *RadiationDoseLedger) StartTreatment() (TreatmentResult, error) {
	return TreatmentResult{}, errNotImplemented
}

// StopTreatment interrupts the current course and keeps its progress.
func (l *RadiationDoseLedger) StopTreatment() (TreatmentResult, error) {
	return TreatmentResult{}, errNotImplemented
}

// TakeDrug takes one anti radiation drug and reports the active window.
func (l *RadiationDoseLedger) TakeDrug() (DrugStatus, error) {
	return DrugStatus{}, errNotImplemented
}

// State reports the observable ledger state.
func (l *RadiationDoseLedger) State() DoseState {
	return DoseState{}
}

// Snapshot exports the full ledger state.
func (l *RadiationDoseLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full ledger state from a snapshot.
func (l *RadiationDoseLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative counters.
func (l *RadiationDoseLedger) Stats() DoseStats {
	return DoseStats{}
}

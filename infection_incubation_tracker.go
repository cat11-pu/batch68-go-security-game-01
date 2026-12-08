package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering hosts, advancing incubation and settling
// contact snapshots of one outbreak tracker.
var (
	ErrInvalidConfig   = errors.New("invalid infection config")
	ErrInvalidHost     = errors.New("invalid host")
	ErrDuplicateHost   = errors.New("duplicate host")
	ErrUnknownHost     = errors.New("unknown host")
	ErrHostLimit       = errors.New("host limit reached")
	ErrHostDead        = errors.New("host is dead")
	ErrRecordLimit     = errors.New("infection record limit reached")
	ErrFrameRegression = errors.New("frame regression")
	ErrNotSymptomatic  = errors.New("host is not symptomatic")
	ErrBadSnapshot     = errors.New("bad infection snapshot")
)

// InfectionStage is the infection stage of one host and pathogen pair.
type InfectionStage int

const (
	StageSusceptible InfectionStage = iota
	StageIncubating
	StageSymptomatic
	StageRecovered
	StageImmune
	StageDead
)

// String renders the infection stage for diagnostics.
func (s InfectionStage) String() string {
	switch s {
	case StageSusceptible:
		return "susceptible"
	case StageIncubating:
		return "incubating"
	case StageSymptomatic:
		return "symptomatic"
	case StageRecovered:
		return "recovered"
	case StageImmune:
		return "immune"
	case StageDead:
		return "dead"
	default:
		return "unknown"
	}
}

// InfectionConfig carries the incubation, symptomatic and immunity frames plus
// the contact probability bounds of one tracker.
type InfectionConfig struct {
	BaseProbabilityPermille    int
	MaxProbabilityPermille     int
	InfectionThresholdPermille int
	IncubationFrames           int
	SymptomaticFrames          int
	SeverityStepFrames         int
	MaxSeverity                int
	TransmissionWindowFrames   int
	ImmunityFrames             int
	TreatmentShaveFrames       int
	MaxRecords                 int
	MaxHosts                   int
	MaxExposureCount           int
}

// HostSpec is one registered host with its worn protection.
type HostSpec struct {
	ID                 string
	ProtectionPermille int
}

// Contact is one ordered exposure pair inside a single frame snapshot.
type Contact struct {
	PathogenID     string
	SourceID       string
	TargetID       string
	Distance       int
	ExposureFrames int
}

// ExposureEvent registers one pathogen exposure against a host.
type ExposureEvent struct {
	PathogenID string
	HostID     string
	Frame      int
}

// ExposureResult reports how an exposure was recorded.
type ExposureResult struct {
	Created       bool
	Immune        bool
	RecordCount   int
	ExposureCount int
	Stage         InfectionStage
}

// InfectionRecord is the single active record of one pathogen on one host.
type InfectionRecord struct {
	PathogenID            string
	HostID                string
	Stage                 InfectionStage
	IncubationRemaining   int
	SymptomaticRemaining  int
	Severity              int
	TransmissionRemaining int
	ImmunityRemaining     int
	ExposureCount         int
	Contagious            bool
	MovementPermille      int
}

// AdvanceResult reports the transitions of one frame step.
type AdvanceResult struct {
	Frame         int
	Incubated     int
	Onset         int
	Recovered     int
	ImmunityEnded int
	Records       int
}

// Transmission is one settled contact pair.
type Transmission struct {
	PathogenID          string
	SourceID            string
	TargetID            string
	ProbabilityPermille int
	Infected            bool
	Recorded            bool
}

// ContactResult reports one contact snapshot settlement.
type ContactResult struct {
	Transmissions []Transmission
	Settled       int
	Rejected      int
}

// TreatmentResult reports one symptomatic treatment.
type TreatmentResult struct {
	HostID               string
	Stage                InfectionStage
	SymptomaticRemaining int
	Shortened            int
}

// DropResult reports the cleanup performed when a host dies.
type DropResult struct {
	HostID    string
	Cleared   int
	Pathogens []string
}

// InfectionState is the observable tracker state.
type InfectionState struct {
	Frame            int
	Hosts            int
	Records          int
	ImmuneHosts      int
	SymptomaticHosts int
}

// InfectionStats reports cumulative counters.
type InfectionStats struct {
	Exposures        int
	RecordsCreated   int
	Transmissions    int
	Treatments       int
	Deaths           int
	ImmunityEnded    int
	RejectedContacts int
}

// InfectionIncubationTracker owns the host registry, the active infection
// records, the contact settlement window and the immunity bookkeeping.
type InfectionIncubationTracker struct {
	cfg       InfectionConfig
	frame     int
	hosts     map[string]*HostSpec
	records   map[string]*InfectionRecord
	settled   map[string]bool
	deadHosts map[string]bool
	stats     InfectionStats
}

// NewInfectionIncubationTracker builds a tracker with an empty host registry.
func NewInfectionIncubationTracker(cfg InfectionConfig) (*InfectionIncubationTracker, error) {
	return &InfectionIncubationTracker{cfg: cfg}, errNotImplemented
}

// Config returns the bounds the tracker was built with.
func (t *InfectionIncubationTracker) Config() InfectionConfig {
	return t.cfg
}

// RegisterHost adds one host to the registry.
func (t *InfectionIncubationTracker) RegisterHost(spec HostSpec) error {
	return errNotImplemented
}

// RemoveHost drops one host from the registry.
func (t *InfectionIncubationTracker) RemoveHost(id string) error {
	return errNotImplemented
}

// Expose records one exposure event against a host.
func (t *InfectionIncubationTracker) Expose(ev ExposureEvent) (ExposureResult, error) {
	return ExposureResult{}, errNotImplemented
}

// Advance moves the tracker to the given frame and progresses all records.
func (t *InfectionIncubationTracker) Advance(frame int) (AdvanceResult, error) {
	return AdvanceResult{}, errNotImplemented
}

// ResolveContacts settles one contact snapshot for the current frame.
func (t *InfectionIncubationTracker) ResolveContacts(contacts []Contact) (ContactResult, error) {
	return ContactResult{}, errNotImplemented
}

// Treat shortens the symptomatic period of one host.
func (t *InfectionIncubationTracker) Treat(hostID string) (TreatmentResult, error) {
	return TreatmentResult{}, errNotImplemented
}

// MarkDead clears the active records of a host under the drop rule.
func (t *InfectionIncubationTracker) MarkDead(hostID string) (DropResult, error) {
	return DropResult{}, errNotImplemented
}

// Record returns the active record of one pathogen on one host.
func (t *InfectionIncubationTracker) Record(pathogenID, hostID string) (InfectionRecord, error) {
	return InfectionRecord{}, errNotImplemented
}

// State reports the observable tracker state.
func (t *InfectionIncubationTracker) State() InfectionState {
	return InfectionState{}
}

// Snapshot exports the full tracker state.
func (t *InfectionIncubationTracker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full tracker state from a snapshot.
func (t *InfectionIncubationTracker) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative counters.
func (t *InfectionIncubationTracker) Stats() InfectionStats {
	return InfectionStats{}
}

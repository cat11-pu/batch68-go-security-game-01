package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-12"
)

var infectionCfg = impl.InfectionConfig{
	BaseProbabilityPermille:    400,
	MaxProbabilityPermille:     900,
	InfectionThresholdPermille: 300,
	IncubationFrames:           5,
	SymptomaticFrames:          10,
	SeverityStepFrames:         3,
	MaxSeverity:                3,
	TransmissionWindowFrames:   8,
	ImmunityFrames:             20,
	TreatmentShaveFrames:       4,
	MaxRecords:                 4,
	MaxHosts:                   8,
	MaxExposureCount:           9,
}

func mustNewTracker(t *testing.T, cfg impl.InfectionConfig) *impl.InfectionIncubationTracker {
	t.Helper()
	tracker, err := impl.NewInfectionIncubationTracker(cfg)
	if err != nil {
		t.Fatalf("NewInfectionIncubationTracker: %v", err)
	}
	return tracker
}

func mustRegisterHost(t *testing.T, tracker *impl.InfectionIncubationTracker, spec impl.HostSpec) {
	t.Helper()
	if err := tracker.RegisterHost(spec); err != nil {
		t.Fatalf("RegisterHost(%q): %v", spec.ID, err)
	}
}

func mustExpose(t *testing.T, tracker *impl.InfectionIncubationTracker, pathogen, host string, frame int) impl.ExposureResult {
	t.Helper()
	result, err := tracker.Expose(impl.ExposureEvent{PathogenID: pathogen, HostID: host, Frame: frame})
	if err != nil {
		t.Fatalf("Expose(%s, %s, %d): %v", pathogen, host, frame, err)
	}
	return result
}

func mustAdvanceInfection(t *testing.T, tracker *impl.InfectionIncubationTracker, frame int) impl.AdvanceResult {
	t.Helper()
	result, err := tracker.Advance(frame)
	if err != nil {
		t.Fatalf("Advance(%d): %v", frame, err)
	}
	return result
}

func TestNewTrackerStartsEmpty(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	if got := tracker.Config(); got.IncubationFrames != 5 || got.ImmunityFrames != 20 || got.MaxHosts != 8 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	state := tracker.State()
	if state.Frame != 0 || state.Hosts != 0 || state.Records != 0 || state.ImmuneHosts != 0 {
		t.Fatalf("initial state = %+v, want all zero counters", state)
	}
	if tracker.Stats().Exposures != 0 || tracker.Stats().RecordsCreated != 0 {
		t.Fatalf("initial stats = %+v, want zero counters", tracker.Stats())
	}
}

func TestInvalidConfigRejected(t *testing.T) {
	bad := infectionCfg
	bad.IncubationFrames = 0
	if _, err := impl.NewInfectionIncubationTracker(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero incubation error = %v, want ErrInvalidConfig", err)
	}
	bad = infectionCfg
	bad.InfectionThresholdPermille = 0
	if _, err := impl.NewInfectionIncubationTracker(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero threshold error = %v, want ErrInvalidConfig", err)
	}
}

func TestRegisterHostValidatesAndDeduplicates(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	if err := tracker.RegisterHost(impl.HostSpec{ID: "", ProtectionPermille: 0}); !errors.Is(err, impl.ErrInvalidHost) {
		t.Fatalf("empty host id error = %v, want ErrInvalidHost", err)
	}
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "h1", ProtectionPermille: 200})
	if err := tracker.RegisterHost(impl.HostSpec{ID: "h1", ProtectionPermille: 0}); !errors.Is(err, impl.ErrDuplicateHost) {
		t.Fatalf("duplicate host error = %v, want ErrDuplicateHost", err)
	}
	if got := tracker.State().Hosts; got != 1 {
		t.Fatalf("host count = %d, want 1", got)
	}
}

func TestHostLimitEnforced(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	for i := 0; i < 8; i++ {
		mustRegisterHost(t, tracker, impl.HostSpec{ID: string(rune('a' + i)), ProtectionPermille: 0})
	}
	err := tracker.RegisterHost(impl.HostSpec{ID: "over", ProtectionPermille: 0})
	if !errors.Is(err, impl.ErrHostLimit) {
		t.Fatalf("ninth host error = %v, want ErrHostLimit", err)
	}
}

func TestExposureStartsSingleIncubationRecord(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "h1", ProtectionPermille: 0})
	result := mustExpose(t, tracker, "pox", "h1", 0)
	if !result.Created || result.Immune || result.RecordCount != 1 {
		t.Fatalf("exposure result = %+v, want one new record", result)
	}
	record, err := tracker.Record("pox", "h1")
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if record.Stage != impl.StageIncubating || record.IncubationRemaining != 5 {
		t.Fatalf("record stage/incubation = %v/%d, want incubating/5", record.Stage, record.IncubationRemaining)
	}
	if !record.Contagious {
		t.Fatalf("record contagious = false, want true during incubation")
	}
	if record.MovementPermille != 1000 {
		t.Fatalf("movement = %d, want 1000 during incubation", record.MovementPermille)
	}
}

func TestRepeatedExposureKeepsOneRecord(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "h1", ProtectionPermille: 0})
	mustExpose(t, tracker, "pox", "h1", 0)
	second := mustExpose(t, tracker, "pox", "h1", 1)
	if second.Created || second.RecordCount != 1 {
		t.Fatalf("second exposure = %+v, want no extra record", second)
	}
	if second.ExposureCount != 2 {
		t.Fatalf("exposure count = %d, want 2", second.ExposureCount)
	}
}

func TestAdvanceMovesIncubationToSymptomatic(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "h1", ProtectionPermille: 0})
	mustExpose(t, tracker, "pox", "h1", 0)
	result := mustAdvanceInfection(t, tracker, 5)
	if result.Incubated != 1 || result.Onset != 1 {
		t.Fatalf("advance result = %+v, want one incubation completion and one onset", result)
	}
	record, err := tracker.Record("pox", "h1")
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if record.Stage != impl.StageSymptomatic || record.Severity != 1 {
		t.Fatalf("record stage/severity = %v/%d, want symptomatic/1", record.Stage, record.Severity)
	}
	if record.SymptomaticRemaining != 10 || record.TransmissionRemaining != 8 {
		t.Fatalf("symptomatic/transmission remaining = %d/%d, want 10/8",
			record.SymptomaticRemaining, record.TransmissionRemaining)
	}
}

func TestSeverityRisesAndSlowsMovement(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "h1", ProtectionPermille: 0})
	mustExpose(t, tracker, "pox", "h1", 0)
	mustAdvanceInfection(t, tracker, 5)
	mustAdvanceInfection(t, tracker, 14)
	record, err := tracker.Record("pox", "h1")
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if record.Severity != 3 {
		t.Fatalf("severity = %d, want the configured maximum 3", record.Severity)
	}
	if record.MovementPermille != 250 {
		t.Fatalf("movement = %d, want 250 at maximum severity", record.MovementPermille)
	}
}

func TestIncubationContactTransmits(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "source", ProtectionPermille: 0})
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "target", ProtectionPermille: 0})
	mustExpose(t, tracker, "pox", "source", 0)
	result, err := tracker.ResolveContacts([]impl.Contact{{
		PathogenID:     "pox",
		SourceID:       "source",
		TargetID:       "target",
		Distance:       1,
		ExposureFrames: 10,
	}})
	if err != nil {
		t.Fatalf("ResolveContacts: %v", err)
	}
	if result.Settled != 1 || len(result.Transmissions) != 1 {
		t.Fatalf("contact result = %+v, want one settled transmission", result)
	}
	if !result.Transmissions[0].Infected || !result.Transmissions[0].Recorded {
		t.Fatalf("transmission = %+v, want an infected target", result.Transmissions[0])
	}
	if _, err := tracker.Record("pox", "target"); err != nil {
		t.Fatalf("target record: %v", err)
	}
}

func TestImmuneReexposureOnlyCounts(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "h1", ProtectionPermille: 0})
	mustExpose(t, tracker, "pox", "h1", 0)
	mustAdvanceInfection(t, tracker, 5)
	mustAdvanceInfection(t, tracker, 15)
	record, err := tracker.Record("pox", "h1")
	if err != nil {
		t.Fatalf("Record after recovery: %v", err)
	}
	if record.Stage != impl.StageImmune || record.ImmunityRemaining != 20 {
		t.Fatalf("recovered record = %+v, want immune with 20 frames left", record)
	}
	result := mustExpose(t, tracker, "pox", "h1", 16)
	if !result.Immune || result.Created {
		t.Fatalf("exposure during immunity = %+v, want counted without a new record", result)
	}
	if result.RecordCount != 1 {
		t.Fatalf("record count = %d, want the single immune record", result.RecordCount)
	}
}

func TestTreatShortensSymptomaticOnly(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "h1", ProtectionPermille: 0})
	mustExpose(t, tracker, "pox", "h1", 0)
	if _, err := tracker.Treat("h1"); !errors.Is(err, impl.ErrNotSymptomatic) {
		t.Fatalf("treatment during incubation error = %v, want ErrNotSymptomatic", err)
	}
	mustAdvanceInfection(t, tracker, 5)
	treatment, err := tracker.Treat("h1")
	if err != nil {
		t.Fatalf("Treat: %v", err)
	}
	if treatment.Shortened != 4 || treatment.SymptomaticRemaining != 6 {
		t.Fatalf("treatment = %+v, want 4 shortened and 6 remaining", treatment)
	}
}

func TestDeathClearsActiveRecord(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "h1", ProtectionPermille: 0})
	mustExpose(t, tracker, "pox", "h1", 0)
	drop, err := tracker.MarkDead("h1")
	if err != nil {
		t.Fatalf("MarkDead: %v", err)
	}
	if drop.Cleared != 1 {
		t.Fatalf("cleared records = %d, want 1", drop.Cleared)
	}
	if got := tracker.State().Records; got != 0 {
		t.Fatalf("records after death = %d, want 0", got)
	}
	if _, err := tracker.Expose(impl.ExposureEvent{PathogenID: "pox", HostID: "h1", Frame: 1}); !errors.Is(err, impl.ErrHostDead) {
		t.Fatalf("exposure of dead host error = %v, want ErrHostDead", err)
	}
}

func TestContactSnapshotSettlesPairOnce(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "source", ProtectionPermille: 0})
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "target", ProtectionPermille: 0})
	mustExpose(t, tracker, "pox", "source", 0)
	contact := impl.Contact{PathogenID: "pox", SourceID: "source", TargetID: "target", Distance: 1, ExposureFrames: 10}
	result, err := tracker.ResolveContacts([]impl.Contact{contact, contact})
	if err != nil {
		t.Fatalf("ResolveContacts: %v", err)
	}
	if result.Settled != 1 || result.Rejected != 1 {
		t.Fatalf("settled/rejected = %d/%d, want 1/1", result.Settled, result.Rejected)
	}
	if len(result.Transmissions) != 1 {
		t.Fatalf("transmissions = %d, want 1", len(result.Transmissions))
	}
}

func TestImmunityExpiresToSusceptible(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "h1", ProtectionPermille: 0})
	mustExpose(t, tracker, "pox", "h1", 0)
	mustAdvanceInfection(t, tracker, 15)
	mustAdvanceInfection(t, tracker, 35)
	if got := tracker.State().Records; got != 0 {
		t.Fatalf("records after immunity expiry = %d, want 0", got)
	}
	again := mustExpose(t, tracker, "pox", "h1", 36)
	if !again.Created {
		t.Fatalf("exposure after immunity expiry = %+v, want a new record", again)
	}
}

func TestSnapshotRestoresIncubationStage(t *testing.T) {
	tracker := mustNewTracker(t, infectionCfg)
	mustRegisterHost(t, tracker, impl.HostSpec{ID: "h1", ProtectionPermille: 0})
	mustExpose(t, tracker, "pox", "h1", 0)
	mustAdvanceInfection(t, tracker, 2)
	data, err := tracker.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	mustAdvanceInfection(t, tracker, 5)
	if err := tracker.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	record, err := tracker.Record("pox", "h1")
	if err != nil {
		t.Fatalf("Record after restore: %v", err)
	}
	if record.Stage != impl.StageIncubating || record.IncubationRemaining != 3 {
		t.Fatalf("restored stage/incubation = %v/%d, want incubating/3",
			record.Stage, record.IncubationRemaining)
	}
	if err := tracker.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
}

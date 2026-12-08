package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-game-dev-03"
)

var driftCfg = impl.DriftConfig{
	GripMax:             100,
	GripRecoverPerFrame: 10,
	SlipDriftMilli:      10000,
	SlipSpinMilli:       40000,
	MinDriftSpeed:       20,
	NitroMax:            500,
	ChargeBase:          2,
	ChargeDivisor:       10000,
	MaxChargePerFrame:   20,
	NitroBurnPerFrame:   25,
	NitroThrust:         8,
	OverheatFrames:      5,
	SpinGripDrain:       20,
}

func mustNewDrift(t *testing.T, cfg impl.DriftConfig) *impl.DriftNitroLedger {
	t.Helper()
	ledger, err := impl.NewDriftNitroLedger(cfg)
	if err != nil {
		t.Fatalf("NewDriftNitroLedger failed: %v", err)
	}
	return ledger
}

func mustStepDrift(t *testing.T, ledger *impl.DriftNitroLedger, input impl.VehicleInput) impl.StepResult {
	t.Helper()
	result, err := ledger.Step(input)
	if err != nil {
		t.Fatalf("Step(%+v) failed: %v", input, err)
	}
	return result
}

func driftInput(frame int, speed int, velocityDir int) impl.VehicleInput {
	return impl.VehicleInput{Frame: frame, Speed: speed, HeadingMilli: 0, VelocityDirMilli: velocityDir}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.DriftConfig{
		{GripMax: 0, SlipDriftMilli: 1, SlipSpinMilli: 2, NitroMax: 1, ChargeDivisor: 1, MaxChargePerFrame: 1, NitroBurnPerFrame: 1},
		{GripMax: 1, SlipDriftMilli: 0, SlipSpinMilli: 2, NitroMax: 1, ChargeDivisor: 1, MaxChargePerFrame: 1, NitroBurnPerFrame: 1},
		{GripMax: 1, SlipDriftMilli: 5, SlipSpinMilli: 4, NitroMax: 1, ChargeDivisor: 1, MaxChargePerFrame: 1, NitroBurnPerFrame: 1},
		{GripMax: 1, SlipDriftMilli: 1, SlipSpinMilli: 2, NitroMax: 1, ChargeDivisor: 0, MaxChargePerFrame: 1, NitroBurnPerFrame: 1},
		{GripMax: 1, SlipDriftMilli: 1, SlipSpinMilli: 2, NitroMax: 1, ChargeDivisor: 1, MaxChargePerFrame: 0, NitroBurnPerFrame: 1},
		{GripMax: 1, SlipDriftMilli: 1, SlipSpinMilli: 2, NitroMax: 1, ChargeDivisor: 1, MaxChargePerFrame: 1, NitroBurnPerFrame: 0},
		{GripMax: 1, SlipDriftMilli: 1, SlipSpinMilli: 2, NitroMax: 1, ChargeDivisor: 1, MaxChargePerFrame: 1, NitroBurnPerFrame: 1, OverheatFrames: -1},
		{GripMax: 1, SlipDriftMilli: 1, SlipSpinMilli: 2, NitroMax: 1, ChargeDivisor: 1, MaxChargePerFrame: 1, NitroBurnPerFrame: 1, SpinGripDrain: -1},
	}
	for _, cfg := range cases {
		if _, err := impl.NewDriftNitroLedger(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestInitialStateIsGrounded(t *testing.T) {
	ledger := mustNewDrift(t, driftCfg)
	state := ledger.State()
	if state.Frame != 0 || state.Grip != 100 || state.Band != impl.BandGrip {
		t.Fatalf("initial state = %+v, want frame 0, full grip and grip band", state)
	}
	if state.Nitro != 0 || state.Boost || state.Overheated || state.Collisions != 0 {
		t.Fatalf("initial nitro/boost/overheat = %d/%v/%v/%d, want 0/false/false/0",
			state.Nitro, state.Boost, state.Overheated, state.Collisions)
	}
	if ledger.Config().GripMax != 100 || ledger.Frame() != 0 || ledger.Nitro() != 0 || ledger.Band() != impl.BandGrip {
		t.Fatalf("accessors = %+v/%d/%d/%v, want configured values", ledger.Config(), ledger.Frame(), ledger.Nitro(), ledger.Band())
	}
}

func TestDriftBandChargesNitro(t *testing.T) {
	ledger := mustNewDrift(t, driftCfg)
	result := mustStepDrift(t, ledger, driftInput(1, 100, 12000))
	if result.State.Band != impl.BandDrift {
		t.Fatalf("band = %v, want drift", result.State.Band)
	}
	if result.State.SlipMilli != 12000 {
		t.Fatalf("slip = %d, want 12000", result.State.SlipMilli)
	}
	if result.NitroGained != 3 || result.State.Nitro != 3 {
		t.Fatalf("gained/nitro = %d/%d, want 3/3", result.NitroGained, result.State.Nitro)
	}
	if ledger.Stats().DriftFrames != 1 || ledger.Stats().ChargeGained != 3 {
		t.Fatalf("stats = %+v, want one drift frame and three charge", ledger.Stats())
	}
}

func TestChargeRemainderCarriesAcrossFrames(t *testing.T) {
	ledger := mustNewDrift(t, driftCfg)
	first := mustStepDrift(t, ledger, driftInput(1, 100, 12000))
	second := mustStepDrift(t, ledger, driftInput(2, 100, 18000))
	if first.NitroGained != 3 {
		t.Fatalf("first gain = %d, want 3", first.NitroGained)
	}
	if second.NitroGained != 4 {
		t.Fatalf("second gain = %d, want 4 carried from the previous remainder", second.NitroGained)
	}
	if second.State.Nitro != 7 {
		t.Fatalf("nitro = %d, want 7", second.State.Nitro)
	}
}

func TestNitroCapDropsExcess(t *testing.T) {
	cfg := driftCfg
	cfg.NitroMax = 5
	cfg.MaxChargePerFrame = 5
	ledger := mustNewDrift(t, cfg)
	mustStepDrift(t, ledger, driftInput(1, 100, 12000))
	second := mustStepDrift(t, ledger, driftInput(2, 100, 18000))
	if second.State.Nitro != 5 || second.NitroGained != 2 || second.ChargeDropped != 2 {
		t.Fatalf("second step = %+v, want nitro 5, gain 2 and two dropped", second)
	}
	third := mustStepDrift(t, ledger, driftInput(3, 100, 12000))
	if third.State.Nitro != 5 || third.NitroGained != 0 {
		t.Fatalf("third step = %+v, want a full tank with no gain", third)
	}
}

func TestMaxChargePerFrameCapsGain(t *testing.T) {
	cfg := driftCfg
	cfg.MaxChargePerFrame = 4
	ledger := mustNewDrift(t, cfg)
	result := mustStepDrift(t, ledger, driftInput(1, 100, 30000))
	if result.NitroGained != 4 || result.State.Nitro != 4 {
		t.Fatalf("gain/nitro = %d/%d, want the per-frame cap of 4", result.NitroGained, result.State.Nitro)
	}
}

func TestBoostConsumesNitroAndAddsThrust(t *testing.T) {
	cfg := driftCfg
	cfg.NitroMax = 100
	cfg.MaxChargePerFrame = 100
	cfg.ChargeBase = 1000
	ledger := mustNewDrift(t, cfg)
	charged := mustStepDrift(t, ledger, driftInput(1, 100, 12000))
	if charged.State.Nitro != 100 {
		t.Fatalf("charged nitro = %d, want 100", charged.State.Nitro)
	}
	state, err := ledger.SetBoost(true)
	if err != nil || !state.Boost {
		t.Fatalf("SetBoost(true) = %+v/%v, want boost on", state, err)
	}
	boosted := mustStepDrift(t, ledger, driftInput(2, 100, 0))
	if boosted.NitroSpent != 25 || boosted.State.Nitro != 75 {
		t.Fatalf("spent/nitro = %d/%d, want 25/75", boosted.NitroSpent, boosted.State.Nitro)
	}
	if boosted.State.Speed != 108 {
		t.Fatalf("speed = %d, want 100 plus the thrust bonus", boosted.State.Speed)
	}
	mustStepDrift(t, ledger, driftInput(3, 100, 0))
	mustStepDrift(t, ledger, driftInput(4, 100, 0))
	final := mustStepDrift(t, ledger, driftInput(5, 100, 0))
	if final.State.Nitro != 0 || final.State.Boost || !final.State.Overheated {
		t.Fatalf("final state = %+v, want empty tank, boost off and overheat on", final.State)
	}
	if ledger.Stats().NitroBurned != 100 {
		t.Fatalf("burned = %d, want 100", ledger.Stats().NitroBurned)
	}
}

func TestOverheatBlocksChargeUntilCooldown(t *testing.T) {
	cfg := driftCfg
	cfg.NitroMax = 25
	cfg.MaxChargePerFrame = 25
	cfg.ChargeBase = 1000
	ledger := mustNewDrift(t, cfg)
	mustStepDrift(t, ledger, driftInput(1, 100, 12000))
	if _, err := ledger.SetBoost(true); err != nil {
		t.Fatalf("SetBoost failed: %v", err)
	}
	mustStepDrift(t, ledger, driftInput(2, 100, 0))
	if !ledger.State().Overheated {
		t.Fatal("ledger did not enter overheat after the tank ran dry")
	}
	if _, err := ledger.SetBoost(true); !errors.Is(err, impl.ErrBoostNotReady) {
		t.Fatalf("SetBoost during overheat error = %v, want ErrBoostNotReady", err)
	}
	blocked := mustStepDrift(t, ledger, driftInput(3, 100, 12000))
	if blocked.NitroGained != 0 || blocked.State.Nitro != 0 {
		t.Fatalf("overheated drift = %+v, want no charge", blocked)
	}
	for frame := 4; frame <= 7; frame++ {
		mustStepDrift(t, ledger, driftInput(frame, 100, 0))
	}
	if ledger.State().Overheated {
		t.Fatal("overheat did not expire after the configured frames")
	}
	after := mustStepDrift(t, ledger, driftInput(8, 100, 12000))
	if after.NitroGained != 25 || after.State.Nitro != 25 {
		t.Fatalf("post-overheat drift = %+v, want charge to resume", after)
	}
}

func TestCollisionDrainsNitroAndInterruptsDrift(t *testing.T) {
	ledger := mustNewDrift(t, driftCfg)
	mustStepDrift(t, ledger, driftInput(1, 100, 12000))
	input := driftInput(2, 100, 12000)
	input.CollisionImpact = 50
	result := mustStepDrift(t, ledger, input)
	if result.State.Nitro != 0 {
		t.Fatalf("nitro = %d, want zero and never negative", result.State.Nitro)
	}
	if result.NitroGained != 0 {
		t.Fatalf("gain = %d, want no charge on a collision frame", result.NitroGained)
	}
	if result.State.Band != impl.BandGrip {
		t.Fatalf("band = %v, want grip after the collision", result.State.Band)
	}
	if result.State.Collisions != 1 || ledger.Stats().Collisions != 1 {
		t.Fatalf("collisions = %d/%d, want 1", result.State.Collisions, ledger.Stats().Collisions)
	}
}

func TestSpinDrainsGripWithoutCharging(t *testing.T) {
	ledger := mustNewDrift(t, driftCfg)
	result := mustStepDrift(t, ledger, driftInput(1, 100, 50000))
	if result.State.Band != impl.BandSpin {
		t.Fatalf("band = %v, want spin", result.State.Band)
	}
	if result.State.Grip != 80 {
		t.Fatalf("grip = %d, want 80 after the spin drain", result.State.Grip)
	}
	if result.NitroGained != 0 || result.State.Nitro != 0 {
		t.Fatalf("gain/nitro = %d/%d, want no charge in spin", result.NitroGained, result.State.Nitro)
	}
}

func TestGripRecoversAfterDrift(t *testing.T) {
	ledger := mustNewDrift(t, driftCfg)
	mustStepDrift(t, ledger, driftInput(1, 100, 50000))
	first := mustStepDrift(t, ledger, driftInput(2, 50, 0))
	second := mustStepDrift(t, ledger, driftInput(3, 50, 0))
	third := mustStepDrift(t, ledger, driftInput(4, 50, 0))
	if first.GripRecovered != 10 || second.GripRecovered != 10 || third.GripRecovered != 0 {
		t.Fatalf("recovered = %d/%d/%d, want 10/10/0 capped at full grip", first.GripRecovered, second.GripRecovered, third.GripRecovered)
	}
	if ledger.State().Grip != 100 {
		t.Fatalf("grip = %d, want 100", ledger.State().Grip)
	}
}

func TestPartialGripScalesCharge(t *testing.T) {
	cfg := driftCfg
	cfg.SpinGripDrain = 50
	ledger := mustNewDrift(t, cfg)
	spin := mustStepDrift(t, ledger, driftInput(1, 100, 50000))
	if spin.State.Grip != 50 {
		t.Fatalf("grip after spin = %d, want 50", spin.State.Grip)
	}
	drift := mustStepDrift(t, ledger, driftInput(2, 100, 12000))
	if drift.NitroGained != 1 {
		t.Fatalf("gain = %d, want 1 scaled by half grip", drift.NitroGained)
	}
}

func TestReplayIsDeterministic(t *testing.T) {
	inputs := []impl.VehicleInput{
		driftInput(1, 100, 12000),
		driftInput(2, 100, 18000),
		driftInput(3, 60, 0),
		driftInput(4, 100, 50000),
		{Frame: 5, Speed: 100, VelocityDirMilli: 12000, CollisionImpact: 10},
	}
	firstLedger := mustNewDrift(t, driftCfg)
	secondLedger := mustNewDrift(t, driftCfg)
	first, err := firstLedger.Replay(inputs)
	if err != nil {
		t.Fatalf("first Replay failed: %v", err)
	}
	second, err := secondLedger.Replay(inputs)
	if err != nil {
		t.Fatalf("second Replay failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("replaying the same input sequence produced different nitro curves")
	}
	if len(first) != len(inputs) {
		t.Fatalf("results = %d, want %d", len(first), len(inputs))
	}
	for index := 1; index < len(first); index++ {
		if first[index].State.Frame != first[index-1].State.Frame+1 {
			t.Fatalf("frame %d followed frame %d, want consecutive logical frames", first[index].State.Frame, first[index-1].State.Frame)
		}
	}
}

func TestFrameRegressionAndInvalidInput(t *testing.T) {
	ledger := mustNewDrift(t, driftCfg)
	mustStepDrift(t, ledger, driftInput(1, 100, 0))
	if _, err := ledger.Step(driftInput(1, 100, 0)); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("repeated frame error = %v, want ErrFrameRegression", err)
	}
	if _, err := ledger.Step(driftInput(3, 100, 0)); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("skipped frame error = %v, want ErrFrameRegression", err)
	}
	badInputs := []impl.VehicleInput{
		{Frame: 2, Speed: -1},
		{Frame: 2, Speed: 100, HeadingMilli: 200000},
		{Frame: 2, Speed: 100, VelocityDirMilli: -200000},
		{Frame: 2, Speed: 100, CollisionImpact: -1},
	}
	for _, input := range badInputs {
		if _, err := ledger.Step(input); !errors.Is(err, impl.ErrInvalidInput) {
			t.Fatalf("input %+v error = %v, want ErrInvalidInput", input, err)
		}
	}
	if ledger.Frame() != 1 {
		t.Fatalf("frame = %d, want 1 after rejected inputs", ledger.Frame())
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	ledger := mustNewDrift(t, driftCfg)
	mustStepDrift(t, ledger, driftInput(1, 100, 12000))
	mustStepDrift(t, ledger, driftInput(2, 100, 18000))
	if _, err := ledger.SetBoost(true); err != nil {
		t.Fatalf("SetBoost failed: %v", err)
	}
	mustStepDrift(t, ledger, driftInput(3, 100, 0))
	data, err := ledger.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := mustNewDrift(t, driftCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.State(), ledger.State()) {
		t.Fatalf("restored state = %+v, want %+v", restored.State(), ledger.State())
	}
	next := driftInput(4, 100, 12000)
	originalResult := mustStepDrift(t, ledger, next)
	restoredResult := mustStepDrift(t, restored, next)
	if !reflect.DeepEqual(originalResult, restoredResult) {
		t.Fatalf("post-restore step = %+v, want %+v", restoredResult, originalResult)
	}
	for _, bad := range [][]byte{nil, []byte("{"), []byte(`{"Config":{"GripMax":0}}`)} {
		if err := restored.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", string(bad), err)
		}
	}
	if restored.Frame() != 4 || restored.Nitro() != 0 {
		t.Fatalf("rejected restore changed frame/nitro = %d/%d", restored.Frame(), restored.Nitro())
	}
}

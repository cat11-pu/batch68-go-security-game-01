package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-cc-diminishing-ledger"
)

func testControlConfig() impl.Config {
	return impl.Config{
		MaxTier:    3,
		MaxEffects: 6,
		MaxTargets: 6,
		MaxScan:    32,
	}
}

func newControlLedger(t *testing.T) *impl.CCDiminishingLedger {
	t.Helper()
	return impl.NewCCDiminishingLedger(testControlConfig())
}

func declareEffect(t *testing.T, ledger *impl.CCDiminishingLedger, effect string) impl.EffectView {
	t.Helper()
	view, err := ledger.Declare(effect)
	if err != nil {
		t.Fatalf("Declare(%s): %v", effect, err)
	}
	return view
}

func registerTarget(t *testing.T, ledger *impl.CCDiminishingLedger, target string) impl.TargetView {
	t.Helper()
	view, err := ledger.RegisterTarget(target)
	if err != nil {
		t.Fatalf("RegisterTarget(%s): %v", target, err)
	}
	return view
}

func applyControl(t *testing.T, ledger *impl.CCDiminishingLedger, effect, target string, duration int64) impl.ApplyReceipt {
	t.Helper()
	receipt, err := ledger.Apply(effect, target, duration)
	if err != nil {
		t.Fatalf("Apply(%s, %s, %d): %v", effect, target, duration, err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func advanceControl(t *testing.T, ledger *impl.CCDiminishingLedger, elapsed int64) impl.DecayReport {
	t.Helper()
	report, err := ledger.Advance(elapsed)
	if err != nil {
		t.Fatalf("Advance(%d): %v", elapsed, err)
	}
	checkScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func resetControl(t *testing.T, ledger *impl.CCDiminishingLedger, effect, target string) impl.ResetReport {
	t.Helper()
	report, err := ledger.Reset(effect, target)
	if err != nil {
		t.Fatalf("Reset(%s, %s): %v", effect, target, err)
	}
	return report
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation inspected %d records, want between 0 and %d", scanned, max)
	}
}

func wantControlStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewCCDiminishingLedger(testControlConfig())
	if got := ledger.Config(); got != testControlConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testControlConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Effects(); len(got) != 0 {
		t.Fatalf("Effects() = %v, want none", got)
	}
	if got := ledger.EffectCount(); got != 0 {
		t.Fatalf("EffectCount() = %d, want 0", got)
	}
	if view, ok := ledger.Effect("stun"); ok || view.Effect != "" {
		t.Fatalf("Effect(stun) = %+v/%v, want an unknown effect", view, ok)
	}
	if got := ledger.Targets(); len(got) != 0 {
		t.Fatalf("Targets() = %v, want none", got)
	}
	if got := ledger.TargetCount(); got != 0 {
		t.Fatalf("TargetCount() = %d, want 0", got)
	}
	if view, ok := ledger.Target("mob-1"); ok || view.Target != "" {
		t.Fatalf("Target(mob-1) = %+v/%v, want an unknown target", view, ok)
	}
	if got := ledger.Active(); len(got) != 0 {
		t.Fatalf("Active() = %v, want none", got)
	}
	if remaining, ok := ledger.Remaining("stun", "mob-1"); ok || remaining != 0 {
		t.Fatalf("Remaining(stun, mob-1) = %d/%v, want no record", remaining, ok)
	}
	if tier, ok := ledger.Tier("stun", "mob-1"); ok || tier != 0 {
		t.Fatalf("Tier(stun, mob-1) = %d/%v, want no record", tier, ok)
	}
	if got := ledger.Uses("stun", "mob-1"); got != 0 {
		t.Fatalf("Uses(stun, mob-1) = %d, want 0", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastApply(); got != (impl.ApplyReceipt{}) {
		t.Fatalf("LastApply() = %+v, want zero", got)
	}
	if got := ledger.LastAdvance(); got != (impl.DecayReport{}) {
		t.Fatalf("LastAdvance() = %+v, want zero", got)
	}
	if got := ledger.LastReset(); got != (impl.ResetReport{}) {
		t.Fatalf("LastReset() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newControlLedger(t)
	declareEffect(t, ledger, "stun")
	declareEffect(t, ledger, "slow")
	registerTarget(t, ledger, "mob-1")
	registerTarget(t, ledger, "mob-2")
	tight := testControlConfig()
	tight.MaxEffects = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the declared effects = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testControlConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxTier: 4, MaxEffects: 8, MaxTargets: 8, MaxScan: 40}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := declareEffect(t, ledger, "burn")
	if view != (impl.EffectView{Effect: "burn", Revision: 5}) {
		t.Fatalf("Declare(burn) = %+v, want the third effect at revision 5", view)
	}
	target := registerTarget(t, ledger, "mob-3")
	if target != (impl.TargetView{Target: "mob-3", Revision: 6}) {
		t.Fatalf("RegisterTarget(mob-3) = %+v, want the third target at revision 6", target)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.MaxTargets = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative target cap = %v, want ErrConfig", err)
	}
	stats := ledger.Stats()
	if stats.EffectCount != 3 || stats.TargetCount != 3 || stats.Rejected != 3 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want three effects, three targets and three rejections", stats)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeclareAndRegisterIndexes(t *testing.T) {
	ledger := newControlLedger(t)
	first := declareEffect(t, ledger, "stun")
	if first != (impl.EffectView{Effect: "stun", Revision: 1}) {
		t.Fatalf("Declare(stun) = %+v, want the first effect at revision 1", first)
	}
	second := declareEffect(t, ledger, "slow")
	if second != (impl.EffectView{Effect: "slow", Revision: 2}) {
		t.Fatalf("Declare(slow) = %+v, want the second effect at revision 2", second)
	}
	if got := ledger.EffectCount(); got != 2 {
		t.Fatalf("EffectCount() = %d, want 2", got)
	}
	wantControlStrings(t, "Effects()", ledger.Effects(), []string{"slow", "stun"})
	if view, ok := ledger.Effect("stun"); !ok || view != (impl.EffectView{Effect: "stun", Revision: 1}) {
		t.Fatalf("Effect(stun) = %+v/%v, want the declared effect", view, ok)
	}
	if _, err := ledger.Declare("stun"); !errors.Is(err, impl.ErrDuplicateEffect) {
		t.Fatalf("repeated Declare = %v, want ErrDuplicateEffect", err)
	}
	if _, err := ledger.Declare(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Declare with an empty identifier = %v, want ErrArgument", err)
	}
	target := registerTarget(t, ledger, "mob-1")
	if target != (impl.TargetView{Target: "mob-1", Revision: 3}) {
		t.Fatalf("RegisterTarget(mob-1) = %+v, want the first target at revision 3", target)
	}
	registerTarget(t, ledger, "mob-2")
	wantControlStrings(t, "Targets()", ledger.Targets(), []string{"mob-1", "mob-2"})
	if _, err := ledger.RegisterTarget("mob-1"); !errors.Is(err, impl.ErrDuplicateTarget) {
		t.Fatalf("repeated RegisterTarget = %v, want ErrDuplicateTarget", err)
	}
	if _, err := ledger.RegisterTarget(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterTarget with an empty identifier = %v, want ErrArgument", err)
	}
	for _, effect := range []string{"burn", "fear", "root", "charm"} {
		declareEffect(t, ledger, effect)
	}
	if _, err := ledger.Declare("sleep"); !errors.Is(err, impl.ErrEffectLimit) {
		t.Fatalf("Declare past the effect cap = %v, want ErrEffectLimit", err)
	}
	for _, target := range []string{"mob-3", "mob-4", "mob-5", "mob-6"} {
		registerTarget(t, ledger, target)
	}
	if _, err := ledger.RegisterTarget("mob-7"); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("RegisterTarget past the target cap = %v, want ErrTargetLimit", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 6 || stats.EffectCount != 6 || stats.TargetCount != 6 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want six effects, six targets and six rejections", stats)
	}
	if got := ledger.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestApplyCreatesActiveRecord(t *testing.T) {
	ledger := newControlLedger(t)
	declareEffect(t, ledger, "stun")
	registerTarget(t, ledger, "mob-1")
	receipt := applyControl(t, ledger, "stun", "mob-1", 3000)
	receipt.Scanned = 0
	if receipt != (impl.ApplyReceipt{
		Effect: "stun", Target: "mob-1", Tier: 1, Duration: 3000, Remaining: 3000, Active: 1, Revision: 3,
	}) {
		t.Fatalf("Apply(stun, mob-1, 3000) = %+v, want a first-tier record at revision 3", receipt)
	}
	if remaining, ok := ledger.Remaining("stun", "mob-1"); !ok || remaining != 3000 {
		t.Fatalf("Remaining(stun, mob-1) = %d/%v, want 3000", remaining, ok)
	}
	if tier, ok := ledger.Tier("stun", "mob-1"); !ok || tier != 1 {
		t.Fatalf("Tier(stun, mob-1) = %d/%v, want tier 1", tier, ok)
	}
	if got := ledger.Uses("stun", "mob-1"); got != 1 {
		t.Fatalf("Uses(stun, mob-1) = %d, want 1", got)
	}
	if view, ok := ledger.Effect("stun"); !ok || view != (impl.EffectView{Effect: "stun", Uses: 1, Active: 1, Revision: 3}) {
		t.Fatalf("Effect(stun) = %+v/%v, want one active use", view, ok)
	}
	if view, ok := ledger.Target("mob-1"); !ok || view != (impl.TargetView{Target: "mob-1", Uses: 1, Active: 1, Revision: 3}) {
		t.Fatalf("Target(mob-1) = %+v/%v, want one active effect", view, ok)
	}
	active := ledger.Active()
	if len(active) != 1 || active[0] != (impl.ActiveView{
		Effect: "stun", Target: "mob-1", Tier: 1, Remaining: 3000, Revision: 3,
	}) {
		t.Fatalf("Active() = %+v, want the single record", active)
	}
	if got := ledger.Summary(); got != (impl.Summary{Effects: 1, Targets: 1, Active: 1, Applies: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one active record", got)
	}
	if got := ledger.LastApply(); got.Tier != 1 || got.Remaining != 3000 {
		t.Fatalf("LastApply() = %+v, want the recorded application", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceDecaysRemaining(t *testing.T) {
	ledger := newControlLedger(t)
	declareEffect(t, ledger, "stun")
	registerTarget(t, ledger, "mob-1")
	applyControl(t, ledger, "stun", "mob-1", 1000)
	first := advanceControl(t, ledger, 400)
	first.Scanned = 0
	if first != (impl.DecayReport{Elapsed: 400, Remaining: 1, Revision: 4}) {
		t.Fatalf("Advance(400) = %+v, want one record decayed at revision 4", first)
	}
	if remaining, ok := ledger.Remaining("stun", "mob-1"); !ok || remaining != 600 {
		t.Fatalf("Remaining(stun, mob-1) = %d/%v, want 600", remaining, ok)
	}
	if tier, ok := ledger.Tier("stun", "mob-1"); !ok || tier != 1 {
		t.Fatalf("Tier(stun, mob-1) = %d/%v, want tier 1 kept", tier, ok)
	}
	second := advanceControl(t, ledger, 100)
	second.Scanned = 0
	if second != (impl.DecayReport{Elapsed: 100, Remaining: 1, Revision: 5}) {
		t.Fatalf("Advance(100) = %+v, want the record still active", second)
	}
	if remaining, ok := ledger.Remaining("stun", "mob-1"); !ok || remaining != 500 {
		t.Fatalf("Remaining(stun, mob-1) = %d/%v, want 500", remaining, ok)
	}
	stats := ledger.Stats()
	if stats.Advances != 2 || stats.Expired != 0 || stats.Applies != 1 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want two partial decays", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Effects: 1, Targets: 1, Active: 1, Applies: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one active record", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResetClearsRecord(t *testing.T) {
	ledger := newControlLedger(t)
	declareEffect(t, ledger, "stun")
	registerTarget(t, ledger, "mob-1")
	applyControl(t, ledger, "stun", "mob-1", 3000)
	report := resetControl(t, ledger, "stun", "mob-1")
	if report != (impl.ResetReport{Effect: "stun", Target: "mob-1", Tier: 1, Cleared: 1, Revision: 4}) {
		t.Fatalf("Reset(stun, mob-1) = %+v, want the record cleared at revision 4", report)
	}
	if remaining, ok := ledger.Remaining("stun", "mob-1"); ok || remaining != 0 {
		t.Fatalf("Remaining(stun, mob-1) = %d/%v, want no record", remaining, ok)
	}
	if tier, ok := ledger.Tier("stun", "mob-1"); ok || tier != 0 {
		t.Fatalf("Tier(stun, mob-1) = %d/%v, want no tier", tier, ok)
	}
	if got := ledger.Active(); len(got) != 0 {
		t.Fatalf("Active() = %+v, want none", got)
	}
	if view, ok := ledger.Effect("stun"); !ok || view != (impl.EffectView{Effect: "stun", Uses: 1, Revision: 4}) {
		t.Fatalf("Effect(stun) = %+v/%v, want the lifetime use kept", view, ok)
	}
	if view, ok := ledger.Target("mob-1"); !ok || view != (impl.TargetView{Target: "mob-1", Uses: 1, Revision: 4}) {
		t.Fatalf("Target(mob-1) = %+v/%v, want the lifetime use kept", view, ok)
	}
	if _, err := ledger.Reset("stun", "mob-1"); !errors.Is(err, impl.ErrNotActive) {
		t.Fatalf("repeated Reset = %v, want ErrNotActive", err)
	}
	stats := ledger.Stats()
	if stats.Resets != 1 || stats.Rejected != 1 || stats.Active != 0 || stats.Applies != 1 {
		t.Fatalf("Stats() = %+v, want one reset and one rejection", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Effects: 1, Targets: 1, Applies: 1, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want no active record", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestActiveListsDistinctPairs(t *testing.T) {
	ledger := newControlLedger(t)
	declareEffect(t, ledger, "stun")
	declareEffect(t, ledger, "slow")
	registerTarget(t, ledger, "mob-1")
	registerTarget(t, ledger, "mob-2")
	applyControl(t, ledger, "stun", "mob-1", 3000)
	applyControl(t, ledger, "slow", "mob-1", 2000)
	applyControl(t, ledger, "stun", "mob-2", 4000)
	want := []impl.ActiveView{
		{Effect: "slow", Target: "mob-1", Tier: 1, Remaining: 2000, Revision: 6},
		{Effect: "stun", Target: "mob-1", Tier: 1, Remaining: 3000, Revision: 5},
		{Effect: "stun", Target: "mob-2", Tier: 1, Remaining: 4000, Revision: 7},
	}
	if got := ledger.Active(); !slices.Equal(got, want) {
		t.Fatalf("Active() = %+v, want %+v", got, want)
	}
	if view, ok := ledger.Target("mob-1"); !ok || view != (impl.TargetView{Target: "mob-1", Uses: 2, Active: 2, Revision: 6}) {
		t.Fatalf("Target(mob-1) = %+v/%v, want two active effects", view, ok)
	}
	if view, ok := ledger.Target("mob-2"); !ok || view != (impl.TargetView{Target: "mob-2", Uses: 1, Active: 1, Revision: 7}) {
		t.Fatalf("Target(mob-2) = %+v/%v, want one active effect", view, ok)
	}
	if view, ok := ledger.Effect("stun"); !ok || view != (impl.EffectView{Effect: "stun", Uses: 2, Active: 2, Revision: 7}) {
		t.Fatalf("Effect(stun) = %+v/%v, want two active records", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Effects: 2, Targets: 2, Active: 3, Applies: 3, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want three active records", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedDeclarations(t *testing.T) {
	ledger := newControlLedger(t)
	if _, err := ledger.Declare(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Declare with an empty identifier = %v, want ErrArgument", err)
	}
	declareEffect(t, ledger, "stun")
	if _, err := ledger.Declare("stun"); !errors.Is(err, impl.ErrDuplicateEffect) {
		t.Fatalf("repeated Declare = %v, want ErrDuplicateEffect", err)
	}
	for _, effect := range []string{"slow", "burn", "fear", "root", "charm"} {
		declareEffect(t, ledger, effect)
	}
	if _, err := ledger.Declare("sleep"); !errors.Is(err, impl.ErrEffectLimit) {
		t.Fatalf("Declare past the cap = %v, want ErrEffectLimit", err)
	}
	if _, err := ledger.RegisterTarget(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterTarget with an empty identifier = %v, want ErrArgument", err)
	}
	registerTarget(t, ledger, "mob-1")
	if _, err := ledger.RegisterTarget("mob-1"); !errors.Is(err, impl.ErrDuplicateTarget) {
		t.Fatalf("repeated RegisterTarget = %v, want ErrDuplicateTarget", err)
	}
	for _, target := range []string{"mob-2", "mob-3", "mob-4", "mob-5", "mob-6"} {
		registerTarget(t, ledger, target)
	}
	if _, err := ledger.RegisterTarget("mob-7"); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("RegisterTarget past the cap = %v, want ErrTargetLimit", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 6 || stats.EffectCount != 6 || stats.TargetCount != 6 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want six tables and six rejections", stats)
	}
	if got := ledger.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 12", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedApplies(t *testing.T) {
	ledger := newControlLedger(t)
	declareEffect(t, ledger, "stun")
	registerTarget(t, ledger, "mob-1")
	if _, err := ledger.Apply("ghost", "mob-1", 1000); !errors.Is(err, impl.ErrUnknownEffect) {
		t.Fatalf("Apply with an unknown effect = %v, want ErrUnknownEffect", err)
	}
	if _, err := ledger.Apply("stun", "ghost", 1000); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("Apply to an unknown target = %v, want ErrUnknownTarget", err)
	}
	if _, err := ledger.Apply("stun", "mob-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Apply with a zero duration = %v, want ErrArgument", err)
	}
	if _, err := ledger.Apply("stun", "mob-1", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Apply with a negative duration = %v, want ErrArgument", err)
	}
	receipt := applyControl(t, ledger, "stun", "mob-1", 1000)
	if receipt.Remaining != 1000 || receipt.Tier != 1 {
		t.Fatalf("Apply(stun, mob-1, 1000) = %+v, want the first tier", receipt)
	}
	stats := ledger.Stats()
	if stats.Rejected != 4 || stats.Applies != 1 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want one apply and four rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedAdvanceAndReset(t *testing.T) {
	ledger := newControlLedger(t)
	declareEffect(t, ledger, "stun")
	registerTarget(t, ledger, "mob-1")
	if _, err := ledger.Advance(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance with zero elapsed = %v, want ErrArgument", err)
	}
	if _, err := ledger.Advance(-1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance with negative elapsed = %v, want ErrArgument", err)
	}
	if _, err := ledger.Reset("stun", "mob-1"); !errors.Is(err, impl.ErrNotActive) {
		t.Fatalf("Reset without an active record = %v, want ErrNotActive", err)
	}
	if _, err := ledger.Reset("ghost", "mob-1"); !errors.Is(err, impl.ErrUnknownEffect) {
		t.Fatalf("Reset with an unknown effect = %v, want ErrUnknownEffect", err)
	}
	if _, err := ledger.Reset("stun", "ghost"); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("Reset on an unknown target = %v, want ErrUnknownTarget", err)
	}
	applyControl(t, ledger, "stun", "mob-1", 1000)
	resetControl(t, ledger, "stun", "mob-1")
	if _, err := ledger.Reset("stun", "mob-1"); !errors.Is(err, impl.ErrNotActive) {
		t.Fatalf("repeated Reset = %v, want ErrNotActive", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 6 || stats.Resets != 1 || stats.Applies != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one reset over six rejections", stats)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEffectAndTargetQuotas(t *testing.T) {
	cfg := impl.Config{MaxTier: 3, MaxEffects: 2, MaxTargets: 2, MaxScan: 32}
	ledger := impl.NewCCDiminishingLedger(cfg)
	declareEffect(t, ledger, "stun")
	declareEffect(t, ledger, "slow")
	if _, err := ledger.Declare("burn"); !errors.Is(err, impl.ErrEffectLimit) {
		t.Fatalf("Declare past the effect cap = %v, want ErrEffectLimit", err)
	}
	registerTarget(t, ledger, "mob-1")
	registerTarget(t, ledger, "mob-2")
	if _, err := ledger.RegisterTarget("mob-3"); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("RegisterTarget past the target cap = %v, want ErrTargetLimit", err)
	}
	applyControl(t, ledger, "stun", "mob-1", 1000)
	applyControl(t, ledger, "slow", "mob-2", 1000)
	stats := ledger.Stats()
	if stats.Rejected != 2 || stats.Applies != 2 || stats.Active != 2 || stats.EffectCount != 2 || stats.TargetCount != 2 {
		t.Fatalf("Stats() = %+v, want two effects and two targets", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Effects: 2, Targets: 2, Active: 2, Applies: 2, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want two active records", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTierAndScanReports(t *testing.T) {
	ledger := newControlLedger(t)
	declareEffect(t, ledger, "stun")
	registerTarget(t, ledger, "mob-1")
	registerTarget(t, ledger, "mob-2")
	first := applyControl(t, ledger, "stun", "mob-1", 3000)
	if first.Tier != 1 || first.Duration != 3000 || first.Remaining != 3000 {
		t.Fatalf("Apply(stun, mob-1, 3000) = %+v, want the undiminished first tier", first)
	}
	second := applyControl(t, ledger, "stun", "mob-2", 3000)
	if second.Tier != 1 || second.Duration != 3000 {
		t.Fatalf("Apply(stun, mob-2, 3000) = %+v, want an independent first tier", second)
	}
	report := advanceControl(t, ledger, 1000)
	if report.Expired != 0 || report.Remaining != 2 || report.Scanned != 2 {
		t.Fatalf("Advance(1000) = %+v, want two records decayed", report)
	}
	if report.Scanned > ledger.Config().MaxScan {
		t.Fatalf("Advance inspected %d records, want at most %d", report.Scanned, ledger.Config().MaxScan)
	}
	for _, target := range []string{"mob-1", "mob-2"} {
		if remaining, ok := ledger.Remaining("stun", target); !ok || remaining != 2000 {
			t.Fatalf("Remaining(stun, %s) = %d/%v, want 2000", target, remaining, ok)
		}
		if tier, ok := ledger.Tier("stun", target); !ok || tier != 1 {
			t.Fatalf("Tier(stun, %s) = %d/%v, want tier 1", target, tier, ok)
		}
	}
	if got := ledger.Summary(); got != (impl.Summary{Effects: 1, Targets: 2, Active: 2, Applies: 2, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want two active records", got)
	}
	if got := ledger.Stats().Scanned; got != 2 {
		t.Fatalf("Stats().Scanned = %d, want the last decay count", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newControlLedger(t)
	declareEffect(t, source, "stun")
	declareEffect(t, source, "slow")
	registerTarget(t, source, "mob-1")
	registerTarget(t, source, "mob-2")
	applyControl(t, source, "stun", "mob-1", 3000)
	applyControl(t, source, "slow", "mob-1", 2000)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewCCDiminishingLedger(impl.Config{MaxTier: 4, MaxEffects: 8, MaxTargets: 8, MaxScan: 50})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testControlConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testControlConfig())
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.EffectCount(); got != 2 {
		t.Fatalf("EffectCount() after restore = %d, want 2", got)
	}
	if got := fresh.TargetCount(); got != 2 {
		t.Fatalf("TargetCount() after restore = %d, want 2", got)
	}
	if got := fresh.Summary(); got != (impl.Summary{Effects: 2, Targets: 2, Active: 2, Applies: 2, Revision: 6}) {
		t.Fatalf("Summary() after restore = %+v, want two active records", got)
	}
	if remaining, ok := fresh.Remaining("stun", "mob-1"); !ok || remaining != 3000 {
		t.Fatalf("Remaining(stun, mob-1) after restore = %d/%v, want 3000", remaining, ok)
	}
	if tier, ok := fresh.Tier("stun", "mob-1"); !ok || tier != 1 {
		t.Fatalf("Tier(stun, mob-1) after restore = %d/%v, want tier 1", tier, ok)
	}
	if got := fresh.Uses("slow", "mob-1"); got != 1 {
		t.Fatalf("Uses(slow, mob-1) after restore = %d, want 1", got)
	}
	if view, ok := fresh.Effect("stun"); !ok || view != (impl.EffectView{Effect: "stun", Uses: 1, Active: 1, Revision: 5}) {
		t.Fatalf("Effect(stun) after restore = %+v/%v, want the restored counters", view, ok)
	}
	receipt := applyControl(t, fresh, "stun", "mob-2", 4000)
	if receipt.Revision != 7 || receipt.Tier != 1 || receipt.Duration != 4000 {
		t.Fatalf("Apply(stun, mob-2, 4000) after restore = %+v, want a new first-tier record", receipt)
	}
	if got := len(fresh.Active()); got != 3 {
		t.Fatalf("Active() after restore and one application = %d records, want 3", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-control-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := len(fresh.Active()); got != 3 {
			t.Fatalf("Active() after rejected payload %d = %d records, want it unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 7", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAppliesOnDistinctTargets(t *testing.T) {
	cfg := impl.Config{MaxTier: 3, MaxEffects: 2, MaxTargets: 8, MaxScan: 32}
	ledger := impl.NewCCDiminishingLedger(cfg)
	declareEffect(t, ledger, "stun")
	declareEffect(t, ledger, "slow")
	targets := []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6", "t7"}
	for _, target := range targets {
		registerTarget(t, ledger, target)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(targets))
	for _, target := range targets {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := ledger.Apply("stun", name, 3000); err != nil {
				failures <- err
			}
		}(target)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Apply: %v", err)
	}
	if got := len(ledger.Active()); got != 8 {
		t.Fatalf("Active() = %d records, want 8", got)
	}
	for _, target := range targets {
		if remaining, ok := ledger.Remaining("stun", target); !ok || remaining != 3000 {
			t.Fatalf("Remaining(stun, %s) = %d/%v, want 3000", target, remaining, ok)
		}
		if view, ok := ledger.Target(target); !ok || view.Uses != 1 || view.Active != 1 {
			t.Fatalf("Target(%s) = %+v/%v, want one active use", target, view, ok)
		}
	}
	if view, ok := ledger.Effect("stun"); !ok || view.Uses != 8 || view.Active != 8 {
		t.Fatalf("Effect(stun) = %+v/%v, want eight active records", view, ok)
	}
	stats := ledger.Stats()
	if stats.Applies != 8 || stats.Active != 8 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want eight parallel applications", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Effects: 2, Targets: 8, Active: 8, Applies: 8, Revision: 18}) {
		t.Fatalf("Summary() = %+v, want eight active records", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestApplyAcrossEffectsSameTarget(t *testing.T) {
	ledger := newControlLedger(t)
	declareEffect(t, ledger, "stun")
	declareEffect(t, ledger, "slow")
	registerTarget(t, ledger, "mob-1")
	applyControl(t, ledger, "stun", "mob-1", 3000)
	applyControl(t, ledger, "slow", "mob-1", 2000)
	if view, ok := ledger.Target("mob-1"); !ok || view != (impl.TargetView{Target: "mob-1", Uses: 2, Active: 2, Revision: 5}) {
		t.Fatalf("Target(mob-1) = %+v/%v, want two active effects", view, ok)
	}
	if remaining, ok := ledger.Remaining("stun", "mob-1"); !ok || remaining != 3000 {
		t.Fatalf("Remaining(stun, mob-1) = %d/%v, want 3000", remaining, ok)
	}
	if remaining, ok := ledger.Remaining("slow", "mob-1"); !ok || remaining != 2000 {
		t.Fatalf("Remaining(slow, mob-1) = %d/%v, want 2000", remaining, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Effects: 2, Targets: 1, Active: 2, Applies: 2, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want two active records on one target", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

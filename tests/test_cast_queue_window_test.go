package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-cast-queue-window"
)

func testCastConfig() impl.Config {
	return impl.Config{
		MaxSpells: 6,
		MaxQueue:  6,
		MaxWindow: 4000,
		MaxScan:   32,
	}
}

func newCastWindow(t *testing.T) *impl.CastQueueWindow {
	t.Helper()
	return impl.NewCastQueueWindow(testCastConfig())
}

func registerSpell(t *testing.T, window *impl.CastQueueWindow, spell string, cooldown int64) impl.SpellView {
	t.Helper()
	view, err := window.RegisterSpell(spell, cooldown)
	if err != nil {
		t.Fatalf("RegisterSpell(%s, %d): %v", spell, cooldown, err)
	}
	return view
}

func beginCast(t *testing.T, window *impl.CastQueueWindow, spell string) impl.CastView {
	t.Helper()
	view, err := window.BeginCast(spell)
	if err != nil {
		t.Fatalf("BeginCast(%s): %v", spell, err)
	}
	return view
}

func queueSpell(t *testing.T, window *impl.CastQueueWindow, spell string, generation uint64) impl.QueueReceipt {
	t.Helper()
	receipt, err := window.Queue(spell, generation)
	if err != nil {
		t.Fatalf("Queue(%s, %d): %v", spell, generation, err)
	}
	checkScan(t, receipt.Scanned, window.Config().MaxScan)
	return receipt
}

func advanceCooldown(t *testing.T, window *impl.CastQueueWindow, elapsed int64) impl.CooldownReport {
	t.Helper()
	report, err := window.Advance(elapsed)
	if err != nil {
		t.Fatalf("Advance(%d): %v", elapsed, err)
	}
	return report
}

func beginPop(t *testing.T, window *impl.CastQueueWindow, spell string, generation uint64) impl.PopView {
	t.Helper()
	view, err := window.BeginPop(spell, generation)
	if err != nil {
		t.Fatalf("BeginPop(%s, %d): %v", spell, generation, err)
	}
	return view
}

func commitPop(t *testing.T, window *impl.CastQueueWindow, spell string, generation uint64) impl.PopReport {
	t.Helper()
	report, err := window.CommitPop(spell, generation)
	if err != nil {
		t.Fatalf("CommitPop(%s, %d): %v", spell, generation, err)
	}
	checkScan(t, report.Scanned, window.Config().MaxScan)
	return report
}

func abortPop(t *testing.T, window *impl.CastQueueWindow, spell string, generation uint64) impl.PopReport {
	t.Helper()
	report, err := window.AbortPop(spell, generation)
	if err != nil {
		t.Fatalf("AbortPop(%s, %d): %v", spell, generation, err)
	}
	return report
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 0 and %d", scanned, max)
	}
}

func wantCastStrings(t *testing.T, what string, got, want []string) {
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

func TestNewWindowReportsEmptyState(t *testing.T) {
	window := impl.NewCastQueueWindow(testCastConfig())
	if got := window.Config(); got != testCastConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testCastConfig())
	}
	if got := window.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := window.Spells(); len(got) != 0 {
		t.Fatalf("Spells() = %v, want none", got)
	}
	if got := window.SpellCount(); got != 0 {
		t.Fatalf("SpellCount() = %d, want 0", got)
	}
	if view, ok := window.Spell("fireball"); ok || view.Spell != "" {
		t.Fatalf("Spell(fireball) = %+v/%v, want an unknown spell", view, ok)
	}
	if view, ok := window.ActiveCast(); ok || view.Spell != "" {
		t.Fatalf("ActiveCast() = %+v/%v, want no cast", view, ok)
	}
	if got := window.Queued(); len(got) != 0 {
		t.Fatalf("Queued() = %v, want none", got)
	}
	if got := window.QueueLen(); got != 0 {
		t.Fatalf("QueueLen() = %d, want 0", got)
	}
	if view, ok := window.OpenPop(); ok || view.Spell != "" {
		t.Fatalf("OpenPop() = %+v/%v, want no pop", view, ok)
	}
	if got := window.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := window.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := window.LastCast(); got != (impl.CastView{}) {
		t.Fatalf("LastCast() = %+v, want zero", got)
	}
	if got := window.LastQueue(); got != (impl.QueueReceipt{}) {
		t.Fatalf("LastQueue() = %+v, want zero", got)
	}
	if got := window.LastPop(); got != (impl.PopReport{}) {
		t.Fatalf("LastPop() = %+v, want zero", got)
	}
	if got := window.LastReset(); got != (impl.ResetReport{}) {
		t.Fatalf("LastReset() = %+v, want zero", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate() on an empty state: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	window := newCastWindow(t)
	registerSpell(t, window, "fireball", 3000)
	registerSpell(t, window, "frostbolt", 2000)
	tight := testCastConfig()
	tight.MaxSpells = 1
	if err := window.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered spells = %v, want ErrConfig", err)
	}
	if got := window.Config(); got != testCastConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxSpells: 8, MaxQueue: 8, MaxWindow: 5000, MaxScan: 40}
	if err := window.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := window.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := registerSpell(t, window, "icebolt", 1500)
	if view != (impl.SpellView{Spell: "icebolt", Cooldown: 1500, Revision: 3}) {
		t.Fatalf("RegisterSpell(icebolt) = %+v, want the third spell at revision 3", view)
	}
	if err := window.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.MaxQueue = -1
	if err := window.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative queue cap = %v, want ErrConfig", err)
	}
	stats := window.Stats()
	if stats.SpellCount != 3 || stats.Rejected != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three spells and three rejections", stats)
	}
	if got := window.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterSpellIndexesSpells(t *testing.T) {
	window := newCastWindow(t)
	first := registerSpell(t, window, "fireball", 3000)
	if first != (impl.SpellView{Spell: "fireball", Cooldown: 3000, Revision: 1}) {
		t.Fatalf("RegisterSpell(fireball) = %+v, want the first spell at revision 1", first)
	}
	second := registerSpell(t, window, "frostbolt", 2000)
	if second != (impl.SpellView{Spell: "frostbolt", Cooldown: 2000, Revision: 2}) {
		t.Fatalf("RegisterSpell(frostbolt) = %+v, want the second spell at revision 2", second)
	}
	if got := window.SpellCount(); got != 2 {
		t.Fatalf("SpellCount() = %d, want 2", got)
	}
	wantCastStrings(t, "Spells()", window.Spells(), []string{"fireball", "frostbolt"})
	if view, ok := window.Spell("fireball"); !ok || view != (impl.SpellView{Spell: "fireball", Cooldown: 3000, Revision: 1}) {
		t.Fatalf("Spell(fireball) = %+v/%v, want the registered spell", view, ok)
	}
	if _, err := window.RegisterSpell("fireball", 3000); !errors.Is(err, impl.ErrDuplicateSpell) {
		t.Fatalf("repeated RegisterSpell = %v, want ErrDuplicateSpell", err)
	}
	if _, err := window.RegisterSpell("", 1000); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSpell with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := window.RegisterSpell("nova", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSpell with a zero cooldown = %v, want ErrArgument", err)
	}
	if _, err := window.RegisterSpell("nova", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSpell with a negative cooldown = %v, want ErrArgument", err)
	}
	for _, spell := range []string{"icebolt", "arcane", "blink", "barrier"} {
		registerSpell(t, window, spell, 1500)
	}
	if _, err := window.RegisterSpell("nova", 1500); !errors.Is(err, impl.ErrSpellLimit) {
		t.Fatalf("RegisterSpell past the spell cap = %v, want ErrSpellLimit", err)
	}
	stats := window.Stats()
	if stats.Rejected != 5 || stats.SpellCount != 6 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want six spells and five rejections", stats)
	}
	if got := window.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginCastAndAdvance(t *testing.T) {
	window := newCastWindow(t)
	registerSpell(t, window, "fireball", 3000)
	first := beginCast(t, window, "fireball")
	if first != (impl.CastView{Spell: "fireball", Remaining: 3000, Generation: 1, Revision: 2}) {
		t.Fatalf("BeginCast(fireball) = %+v, want the first cast at revision 2", first)
	}
	if view, ok := window.ActiveCast(); !ok || view != first {
		t.Fatalf("ActiveCast() = %+v/%v, want the running cast", view, ok)
	}
	if _, err := window.BeginCast("fireball"); !errors.Is(err, impl.ErrCastBusy) {
		t.Fatalf("BeginCast while on cooldown = %v, want ErrCastBusy", err)
	}
	firstReport := advanceCooldown(t, window, 1000)
	if firstReport != (impl.CooldownReport{Elapsed: 1000, Remaining: 2000, Revision: 3}) {
		t.Fatalf("Advance(1000) = %+v, want 2000 remaining at revision 3", firstReport)
	}
	secondReport := advanceCooldown(t, window, 2500)
	if secondReport != (impl.CooldownReport{Elapsed: 2500, Remaining: 0, Revision: 4}) {
		t.Fatalf("Advance(2500) = %+v, want the cooldown finished", secondReport)
	}
	second := beginCast(t, window, "fireball")
	if second != (impl.CastView{Spell: "fireball", Remaining: 3000, Generation: 2, Revision: 5}) {
		t.Fatalf("BeginCast after the cooldown = %+v, want a new generation", second)
	}
	stats := window.Stats()
	if stats.Casts != 2 || stats.Advances != 2 || stats.Rejected != 1 || stats.Casting != 1 {
		t.Fatalf("Stats() = %+v, want two casts and two advances", stats)
	}
	if got := window.Summary(); got != (impl.Summary{Spells: 1, Casting: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one running cast", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQueueAndPeekInsideWindow(t *testing.T) {
	window := newCastWindow(t)
	registerSpell(t, window, "fireball", 3000)
	registerSpell(t, window, "frostbolt", 2000)
	registerSpell(t, window, "icebolt", 1500)
	beginCast(t, window, "fireball")
	first := queueSpell(t, window, "frostbolt", 1)
	first.Scanned = 0
	if first != (impl.QueueReceipt{
		Spell: "frostbolt", Position: 1, Pending: 1, Remaining: 3000, Generation: 1, Revision: 5,
	}) {
		t.Fatalf("Queue(frostbolt, 1) = %+v, want the first position at revision 5", first)
	}
	second := queueSpell(t, window, "icebolt", 1)
	second.Scanned = 0
	if second != (impl.QueueReceipt{
		Spell: "icebolt", Position: 2, Pending: 2, Remaining: 3000, Generation: 1, Revision: 6,
	}) {
		t.Fatalf("Queue(icebolt, 1) = %+v, want the second position at revision 6", second)
	}
	if got := window.Queued(); !slices.Equal(got, []string{"frostbolt", "icebolt"}) {
		t.Fatalf("Queued() = %v, want the queue order", got)
	}
	if got := window.QueueLen(); got != 2 {
		t.Fatalf("QueueLen() = %d, want 2", got)
	}
	peek, err := window.Peek("frostbolt", 1)
	if err != nil {
		t.Fatalf("Peek(frostbolt, 1): %v", err)
	}
	if peek != (impl.QueueView{
		Spell: "frostbolt", Position: 1, Pending: 2, Remaining: 3000, Generation: 1, Revision: 6,
	}) {
		t.Fatalf("Peek(frostbolt, 1) = %+v, want the first entry", peek)
	}
	tail, err := window.Peek("icebolt", 1)
	if err != nil {
		t.Fatalf("Peek(icebolt, 1): %v", err)
	}
	if tail.Position != 2 || tail.Pending != 2 {
		t.Fatalf("Peek(icebolt, 1) = %+v, want the second entry", tail)
	}
	stats := window.Stats()
	if stats.Queues != 2 || stats.Peeks != 2 || stats.Pending != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two admissions and two peeks", stats)
	}
	if got := window.Summary(); got != (impl.Summary{Spells: 3, Casting: 1, Pending: 2, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want two pending commands", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCommitPopExecutesQueuedSpell(t *testing.T) {
	window := newCastWindow(t)
	registerSpell(t, window, "fireball", 3000)
	registerSpell(t, window, "frostbolt", 2000)
	beginCast(t, window, "fireball")
	queueSpell(t, window, "frostbolt", 1)
	advanceCooldown(t, window, 3000)
	view := beginPop(t, window, "frostbolt", 1)
	if view != (impl.PopView{Spell: "frostbolt", Position: 1, Pending: 1, Generation: 1, Revision: 6}) {
		t.Fatalf("BeginPop(frostbolt, 1) = %+v, want the head captured at revision 6", view)
	}
	if got, ok := window.OpenPop(); !ok || got != view {
		t.Fatalf("OpenPop() = %+v/%v, want the open pop", got, ok)
	}
	report := commitPop(t, window, "frostbolt", 1)
	report.Scanned = 0
	if report != (impl.PopReport{
		Spell: "frostbolt", Position: 1, Executed: true, Pending: 0, Remaining: 2000, Generation: 1, Revision: 7,
	}) {
		t.Fatalf("CommitPop(frostbolt, 1) = %+v, want the command executed at revision 7", report)
	}
	if got, ok := window.OpenPop(); ok || got.Spell != "" {
		t.Fatalf("OpenPop() after commit = %+v/%v, want no pop", got, ok)
	}
	if got, ok := window.ActiveCast(); !ok || got != (impl.CastView{Spell: "frostbolt", Remaining: 2000, Generation: 1, Revision: 7}) {
		t.Fatalf("ActiveCast() after commit = %+v/%v, want the queued spell casting", got, ok)
	}
	if got := window.QueueLen(); got != 0 {
		t.Fatalf("QueueLen() = %d, want 0", got)
	}
	if view, ok := window.Spell("frostbolt"); !ok || view != (impl.SpellView{Spell: "frostbolt", Cooldown: 2000, Casts: 1, Revision: 7}) {
		t.Fatalf("Spell(frostbolt) = %+v/%v, want one executed cast", view, ok)
	}
	stats := window.Stats()
	if stats.Queues != 1 || stats.Pops != 1 || stats.Executed != 1 || stats.Voided != 0 {
		t.Fatalf("Stats() = %+v, want one executed pop", stats)
	}
	if got := window.Summary(); got != (impl.Summary{Spells: 2, Casting: 1, Casts: 1, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want one executed cast", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCancelRemovesQueuedSpell(t *testing.T) {
	window := newCastWindow(t)
	registerSpell(t, window, "fireball", 3000)
	registerSpell(t, window, "frostbolt", 2000)
	beginCast(t, window, "fireball")
	queueSpell(t, window, "frostbolt", 1)
	report, err := window.Cancel("frostbolt", 1)
	if err != nil {
		t.Fatalf("Cancel(frostbolt, 1): %v", err)
	}
	if report != (impl.CancelReport{Spell: "frostbolt", Position: 1, Removed: 1, Revision: 5}) {
		t.Fatalf("Cancel(frostbolt, 1) = %+v, want the command removed at revision 5", report)
	}
	if got := window.QueueLen(); got != 0 {
		t.Fatalf("QueueLen() = %d, want 0", got)
	}
	wantCastStrings(t, "Queued()", window.Queued(), nil)
	if _, err := window.Peek("frostbolt", 1); !errors.Is(err, impl.ErrNotQueued) {
		t.Fatalf("Peek after cancel = %v, want ErrNotQueued", err)
	}
	stats := window.Stats()
	if stats.Cancels != 1 || stats.Pending != 0 || stats.Queues != 1 {
		t.Fatalf("Stats() = %+v, want one cancellation", stats)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortPopKeepsEntryQueued(t *testing.T) {
	window := newCastWindow(t)
	registerSpell(t, window, "fireball", 3000)
	registerSpell(t, window, "frostbolt", 2000)
	beginCast(t, window, "fireball")
	queueSpell(t, window, "frostbolt", 1)
	advanceCooldown(t, window, 3000)
	beginPop(t, window, "frostbolt", 1)
	report := abortPop(t, window, "frostbolt", 1)
	if report != (impl.PopReport{
		Spell: "frostbolt", Position: 1, Aborted: true, Pending: 1, Generation: 1, Revision: 7,
	}) {
		t.Fatalf("AbortPop(frostbolt, 1) = %+v, want the entry kept at revision 7", report)
	}
	if got, ok := window.OpenPop(); ok || got.Spell != "" {
		t.Fatalf("OpenPop() after abort = %+v/%v, want no pop", got, ok)
	}
	if got := window.QueueLen(); got != 1 {
		t.Fatalf("QueueLen() = %d, want the entry kept", got)
	}
	if stats := window.Stats(); stats.Pops != 1 || stats.Executed != 0 || stats.Voided != 0 {
		t.Fatalf("Stats() = %+v, want one aborted pop", stats)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSpells(t *testing.T) {
	window := newCastWindow(t)
	if _, err := window.RegisterSpell("", 1000); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSpell with an empty identifier = %v, want ErrArgument", err)
	}
	registerSpell(t, window, "fireball", 3000)
	if _, err := window.RegisterSpell("fireball", 3000); !errors.Is(err, impl.ErrDuplicateSpell) {
		t.Fatalf("repeated RegisterSpell = %v, want ErrDuplicateSpell", err)
	}
	if _, err := window.RegisterSpell("nova", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSpell with a zero cooldown = %v, want ErrArgument", err)
	}
	if _, err := window.RegisterSpell("nova", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSpell with a negative cooldown = %v, want ErrArgument", err)
	}
	for _, spell := range []string{"frostbolt", "icebolt", "arcane", "blink", "barrier"} {
		registerSpell(t, window, spell, 1500)
	}
	if _, err := window.RegisterSpell("nova", 1500); !errors.Is(err, impl.ErrSpellLimit) {
		t.Fatalf("RegisterSpell past the cap = %v, want ErrSpellLimit", err)
	}
	stats := window.Stats()
	if stats.Rejected != 5 || stats.SpellCount != 6 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want six spells and five rejections", stats)
	}
	if got := window.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 6", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedQueueAdmissions(t *testing.T) {
	window := newCastWindow(t)
	registerSpell(t, window, "fireball", 3000)
	registerSpell(t, window, "slow", 5000)
	if _, err := window.Queue("frostbolt", 1); !errors.Is(err, impl.ErrUnknownSpell) {
		t.Fatalf("Queue for an unknown spell = %v, want ErrUnknownSpell", err)
	}
	if _, err := window.Queue("fireball", 1); !errors.Is(err, impl.ErrNoCast) {
		t.Fatalf("Queue without a running cast = %v, want ErrNoCast", err)
	}
	beginCast(t, window, "fireball")
	if _, err := window.Queue("fireball", 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Queue with a zero generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := window.Queue("fireball", 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Queue with a future generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := window.Queue("slow", 1); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("Queue outside the window = %v, want ErrWindowClosed", err)
	}
	advanceCooldown(t, window, 3000)
	if _, err := window.Queue("fireball", 1); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("Queue after the cooldown finished = %v, want ErrWindowClosed", err)
	}
	reset, err := window.ResetCooldown("fireball")
	if err != nil {
		t.Fatalf("ResetCooldown(fireball): %v", err)
	}
	if reset != (impl.ResetReport{Spell: "fireball", Generation: 2, Revision: 5}) {
		t.Fatalf("ResetCooldown(fireball) = %+v, want the cooldown ended at generation 2", reset)
	}
	if _, err := window.Queue("fireball", 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Queue after the cooldown reset = %v, want ErrStaleGeneration", err)
	}
	stats := window.Stats()
	if stats.Rejected != 7 || stats.Queues != 0 || stats.Pending != 0 || stats.Resets != 1 {
		t.Fatalf("Stats() = %+v, want seven rejections and an empty queue", stats)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPops(t *testing.T) {
	window := newCastWindow(t)
	registerSpell(t, window, "fireball", 3000)
	registerSpell(t, window, "frostbolt", 2000)
	if _, err := window.CommitPop("frostbolt", 1); !errors.Is(err, impl.ErrNoPop) {
		t.Fatalf("CommitPop without an open pop = %v, want ErrNoPop", err)
	}
	if _, err := window.BeginPop("frostbolt", 1); !errors.Is(err, impl.ErrNotQueued) {
		t.Fatalf("BeginPop for a spell that is not queued = %v, want ErrNotQueued", err)
	}
	beginCast(t, window, "fireball")
	queueSpell(t, window, "frostbolt", 1)
	if _, err := window.BeginPop("frostbolt", 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("BeginPop with a stale generation = %v, want ErrStaleGeneration", err)
	}
	beginPop(t, window, "frostbolt", 1)
	if _, err := window.BeginPop("frostbolt", 1); !errors.Is(err, impl.ErrPopOpen) {
		t.Fatalf("second BeginPop = %v, want ErrPopOpen", err)
	}
	if _, err := window.CommitPop("frostbolt", 1); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("CommitPop before the cooldown finished = %v, want ErrNotReady", err)
	}
	if _, err := window.AbortPop("frostbolt", 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("AbortPop with a stale generation = %v, want ErrStaleGeneration", err)
	}
	abortPop(t, window, "frostbolt", 1)
	stats := window.Stats()
	if stats.Rejected != 6 || stats.Pops != 1 || stats.Pending != 1 || stats.Queues != 1 {
		t.Fatalf("Stats() = %+v, want one aborted pop over six rejections", stats)
	}
	if got := window.QueueLen(); got != 1 {
		t.Fatalf("QueueLen() = %d, want the entry kept", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSpellAndQueueQuotas(t *testing.T) {
	cfg := impl.Config{MaxSpells: 3, MaxQueue: 2, MaxWindow: 4000, MaxScan: 32}
	window := impl.NewCastQueueWindow(cfg)
	registerSpell(t, window, "s0", 3000)
	registerSpell(t, window, "s1", 2000)
	registerSpell(t, window, "s2", 1500)
	if _, err := window.RegisterSpell("s3", 1500); !errors.Is(err, impl.ErrSpellLimit) {
		t.Fatalf("RegisterSpell past the spell cap = %v, want ErrSpellLimit", err)
	}
	beginCast(t, window, "s0")
	first := queueSpell(t, window, "s1", 1)
	second := queueSpell(t, window, "s2", 1)
	if first.Position != 1 || second.Position != 2 || second.Pending != 2 {
		t.Fatalf("queue receipts = %d and %d, want positions 1 and 2", first.Position, second.Position)
	}
	if _, err := window.Queue("s0", 1); !errors.Is(err, impl.ErrQueueLimit) {
		t.Fatalf("Queue past the queue cap = %v, want ErrQueueLimit", err)
	}
	stats := window.Stats()
	if stats.Rejected != 2 || stats.Queues != 2 || stats.Pending != 2 || stats.SpellCount != 3 {
		t.Fatalf("Stats() = %+v, want two queued commands over two rejections", stats)
	}
	if got := window.Summary(); got != (impl.Summary{Spells: 3, Casting: 1, Pending: 2, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want two pending commands", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWindowAndScanBudgets(t *testing.T) {
	cfg := impl.Config{MaxSpells: 6, MaxQueue: 6, MaxWindow: 1000, MaxScan: 8}
	window := impl.NewCastQueueWindow(cfg)
	registerSpell(t, window, "fireball", 3000)
	registerSpell(t, window, "frostbolt", 2000)
	beginCast(t, window, "fireball")
	if _, err := window.Queue("frostbolt", 1); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("Queue before the window opened = %v, want ErrWindowClosed", err)
	}
	advanceCooldown(t, window, 2500)
	receipt := queueSpell(t, window, "frostbolt", 1)
	if receipt.Remaining != 500 || receipt.Pending != 1 {
		t.Fatalf("Queue(frostbolt, 1) = %+v, want the last 500 milliseconds of the window", receipt)
	}
	beginPop(t, window, "frostbolt", 1)
	advanceCooldown(t, window, 500)
	report := commitPop(t, window, "frostbolt", 1)
	if !report.Executed || report.Voided || report.Scanned < 1 || report.Scanned > cfg.MaxScan {
		t.Fatalf("CommitPop(frostbolt, 1) = %+v, want one execution inside the scan budget", report)
	}
	stats := window.Stats()
	if stats.Advances != 2 || stats.Queues != 1 || stats.Executed != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one accepted admission and one execution", stats)
	}
	if got := window.Summary(); got != (impl.Summary{Spells: 2, Casting: 1, Casts: 1, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want one executed cast", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newCastWindow(t)
	registerSpell(t, source, "fireball", 3000)
	registerSpell(t, source, "frostbolt", 2000)
	registerSpell(t, source, "icebolt", 1500)
	beginCast(t, source, "fireball")
	queueSpell(t, source, "frostbolt", 1)
	queueSpell(t, source, "icebolt", 1)
	advanceCooldown(t, source, 1000)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewCastQueueWindow(impl.Config{MaxSpells: 8, MaxQueue: 8, MaxWindow: 5000, MaxScan: 40})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testCastConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testCastConfig())
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	if got := fresh.SpellCount(); got != 3 {
		t.Fatalf("SpellCount() after restore = %d, want 3", got)
	}
	if view, ok := fresh.ActiveCast(); !ok || view != (impl.CastView{Spell: "fireball", Remaining: 2000, Generation: 1, Revision: 7}) {
		t.Fatalf("ActiveCast() after restore = %+v/%v, want the running cast", view, ok)
	}
	if got := fresh.QueueLen(); got != 2 {
		t.Fatalf("QueueLen() after restore = %d, want 2", got)
	}
	wantCastStrings(t, "Queued() after restore", fresh.Queued(), []string{"frostbolt", "icebolt"})
	if view, err := fresh.Peek("frostbolt", 1); err != nil || view.Position != 1 || view.Pending != 2 {
		t.Fatalf("Peek(frostbolt, 1) after restore = %+v/%v, want the first entry", view, err)
	}
	if got := fresh.Summary(); got != (impl.Summary{Spells: 3, Casting: 1, Pending: 2, Revision: 7}) {
		t.Fatalf("Summary() after restore = %+v, want two pending commands", got)
	}
	advanceCooldown(t, fresh, 2000)
	beginPop(t, fresh, "frostbolt", 1)
	report := commitPop(t, fresh, "frostbolt", 1)
	if !report.Executed || report.Pending != 1 || report.Revision != 10 {
		t.Fatalf("CommitPop(frostbolt, 1) after restore = %+v, want one execution at revision 10", report)
	}
	wantCastStrings(t, "Queued() after commit", fresh.Queued(), []string{"icebolt"})
	for i, payload := range [][]byte{nil, []byte("not-a-cast-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.QueueLen(); got != 1 {
			t.Fatalf("QueueLen() after rejected payload %d = %d, want it unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 10", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelQueuesOnDistinctSpells(t *testing.T) {
	cfg := impl.Config{MaxSpells: 8, MaxQueue: 8, MaxWindow: 4000, MaxScan: 32}
	window := impl.NewCastQueueWindow(cfg)
	spells := []string{"s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7"}
	for _, spell := range spells {
		registerSpell(t, window, spell, 3000)
	}
	beginCast(t, window, "s0")
	var wg sync.WaitGroup
	failures := make(chan error, len(spells)-1)
	for _, spell := range spells[1:] {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := window.Queue(name, 1); err != nil {
				failures <- err
			}
		}(spell)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Queue: %v", err)
	}
	if got := window.QueueLen(); got != 7 {
		t.Fatalf("QueueLen() = %d, want 7", got)
	}
	for _, spell := range spells[1:] {
		view, err := window.Peek(spell, 1)
		if err != nil {
			t.Fatalf("Peek(%s, 1): %v", spell, err)
		}
		if view.Pending != 7 || view.Generation != 1 || view.Position < 1 || view.Position > 7 {
			t.Fatalf("Peek(%s, 1) = %+v, want a dense position", spell, view)
		}
	}
	stats := window.Stats()
	if stats.Queues != 7 || stats.Rejected != 0 || stats.Pending != 7 || stats.Casting != 1 {
		t.Fatalf("Stats() = %+v, want seven parallel admissions", stats)
	}
	if got := window.Summary(); got != (impl.Summary{Spells: 8, Casting: 1, Pending: 7, Revision: 16}) {
		t.Fatalf("Summary() = %+v, want seven pending commands", got)
	}
	if err := window.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

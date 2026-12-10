package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-audio-voice-steal"
)

func testMixerConfig() impl.Config {
	return impl.Config{
		MaxVoices:   4,
		MaxBuses:    3,
		MaxVirtual:  2,
		MaxPriority: 9,
		MaxScan:     16,
	}
}

func newMixer(t *testing.T) *impl.AudioVoiceSteal {
	t.Helper()
	return impl.NewAudioVoiceSteal(testMixerConfig())
}

func registerBus(t *testing.T, mixer *impl.AudioVoiceSteal, name string, share int32) {
	t.Helper()
	if err := mixer.RegisterBus(name, share); err != nil {
		t.Fatalf("RegisterBus(%s, %d): %v", name, share, err)
	}
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func playVoice(t *testing.T, mixer *impl.AudioVoiceSteal, bus, sound string, priority int32) impl.PlayReceipt {
	t.Helper()
	receipt, err := mixer.Play(bus, sound, priority)
	if err != nil {
		t.Fatalf("Play(%s, %s, %d): %v", bus, sound, priority, err)
	}
	checkScanned(t, receipt.Scanned, mixer.Config().MaxScan)
	return receipt
}

func stopVoice(t *testing.T, mixer *impl.AudioVoiceSteal, sound string) impl.StopReport {
	t.Helper()
	report, err := mixer.Stop(sound)
	if err != nil {
		t.Fatalf("Stop(%s): %v", sound, err)
	}
	checkScanned(t, report.Scanned, mixer.Config().MaxScan)
	return report
}

func suspendVoice(t *testing.T, mixer *impl.AudioVoiceSteal, sound string) impl.VoiceView {
	t.Helper()
	view, err := mixer.Suspend(sound)
	if err != nil {
		t.Fatalf("Suspend(%s): %v", sound, err)
	}
	return view
}

func resumeVoice(t *testing.T, mixer *impl.AudioVoiceSteal, sound string) impl.ResumeReceipt {
	t.Helper()
	receipt, err := mixer.Resume(sound)
	if err != nil {
		t.Fatalf("Resume(%s): %v", sound, err)
	}
	checkScanned(t, receipt.Scanned, mixer.Config().MaxScan)
	return receipt
}

func stealVoice(t *testing.T, mixer *impl.AudioVoiceSteal) impl.StealReport {
	t.Helper()
	report, err := mixer.Steal()
	if err != nil {
		t.Fatalf("Steal(): %v", err)
	}
	checkScanned(t, report.Scanned, mixer.Config().MaxScan)
	return report
}

func commitTicket(t *testing.T, mixer *impl.AudioVoiceSteal, ticket impl.Ticket) impl.PlayReceipt {
	t.Helper()
	receipt, err := mixer.CommitPlay(ticket)
	if err != nil {
		t.Fatalf("CommitPlay(%+v): %v", ticket, err)
	}
	checkScanned(t, receipt.Scanned, mixer.Config().MaxScan)
	return receipt
}

func wantStrings(t *testing.T, what string, got, want []string) {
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

func TestNewMixerReportsEmptyTable(t *testing.T) {
	mixer := impl.NewAudioVoiceSteal(testMixerConfig())
	if got := mixer.Config(); got != testMixerConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testMixerConfig())
	}
	if got := mixer.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := mixer.BusCount(); got != 0 {
		t.Fatalf("BusCount() = %d, want 0", got)
	}
	wantStrings(t, "Buses()", mixer.Buses(), nil)
	if view, ok := mixer.Bus("music"); ok || view.Bus != "" {
		t.Fatalf("Bus(music) = %+v/%v, want no bus", view, ok)
	}
	if view, ok := mixer.Voice("bgm"); ok || view.Sound != "" {
		t.Fatalf("Voice(bgm) = %+v/%v, want no voice", view, ok)
	}
	wantStrings(t, "Voices()", mixer.Voices(), nil)
	wantStrings(t, "VirtualVoices()", mixer.VirtualVoices(), nil)
	if got := mixer.VoiceCount(); got != 0 {
		t.Fatalf("VoiceCount() = %d, want 0", got)
	}
	if got := mixer.Occupancy(); got != (impl.Occupancy{Free: testMixerConfig().MaxVoices}) {
		t.Fatalf("Occupancy() = %+v, want four free channels", got)
	}
	if got := mixer.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := mixer.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := mixer.LastPlay(); got != (impl.PlayReceipt{}) {
		t.Fatalf("LastPlay() = %+v, want zero", got)
	}
	if got := mixer.LastStop(); got != (impl.StopReport{}) {
		t.Fatalf("LastStop() = %+v, want zero", got)
	}
	if got := mixer.LastSteal(); got != (impl.StealReport{}) {
		t.Fatalf("LastSteal() = %+v, want zero", got)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	mixer := newMixer(t)
	registerBus(t, mixer, "music", 2)
	registerBus(t, mixer, "sfx", 2)
	playVoice(t, mixer, "music", "bgm", 1)
	playVoice(t, mixer, "sfx", "step", 5)
	tight := testMixerConfig()
	tight.MaxVoices = 1
	if err := mixer.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the used channels = %v, want ErrConfig", err)
	}
	if got := mixer.Config(); got != testMixerConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxVoices:   5,
		MaxBuses:    4,
		MaxVirtual:  3,
		MaxPriority: 9,
		MaxScan:     24,
	}
	if err := mixer.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := mixer.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	receipt := playVoice(t, mixer, "music", "alarm", 9)
	if receipt.Used != 3 || receipt.Revision != 3 {
		t.Fatalf("Play after the wider bounds = %+v, want three channels at revision 3", receipt)
	}
	if err := mixer.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := mixer.Configure(impl.Config{
		MaxVoices:   5,
		MaxBuses:    4,
		MaxVirtual:  3,
		MaxPriority: 0,
		MaxScan:     24,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero priority ceiling = %v, want ErrConfig", err)
	}
	if got := mixer.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := mixer.Stats()
	if stats.Plays != 3 || stats.Rejects != 3 || stats.Used != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three plays and three rejections", stats)
	}
	if got := mixer.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterBusTable(t *testing.T) {
	mixer := newMixer(t)
	registerBus(t, mixer, "music", 2)
	if err := mixer.RegisterBus("music", 2); !errors.Is(err, impl.ErrDuplicateBus) {
		t.Fatalf("repeated RegisterBus = %v, want ErrDuplicateBus", err)
	}
	if err := mixer.RegisterBus("", 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterBus with an empty name = %v, want ErrArgument", err)
	}
	if err := mixer.RegisterBus("sfx", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterBus with a zero share = %v, want ErrArgument", err)
	}
	if err := mixer.RegisterBus("sfx", 5); !errors.Is(err, impl.ErrBusShare) {
		t.Fatalf("RegisterBus above the channel ceiling = %v, want ErrBusShare", err)
	}
	registerBus(t, mixer, "sfx", 2)
	registerBus(t, mixer, "amb", 1)
	if err := mixer.RegisterBus("ui", 1); !errors.Is(err, impl.ErrBusLimit) {
		t.Fatalf("RegisterBus past the bus capacity = %v, want ErrBusLimit", err)
	}
	if got := mixer.BusCount(); got != 3 {
		t.Fatalf("BusCount() = %d, want 3", got)
	}
	wantStrings(t, "Buses()", mixer.Buses(), []string{"amb", "music", "sfx"})
	if view, ok := mixer.Bus("music"); !ok || view != (impl.BusView{Bus: "music", Share: 2, Voices: 0}) {
		t.Fatalf("Bus(music) = %+v/%v, want the registered share", view, ok)
	}
	if got := mixer.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declarations to leave it at 0", got)
	}
	stats := mixer.Stats()
	if stats.Rejects != 5 {
		t.Fatalf("Stats().Rejects = %d, want 5", stats.Rejects)
	}
	if got := mixer.Summary(); got != (impl.Summary{Buses: 3}) {
		t.Fatalf("Summary() = %+v, want three buses", got)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlayAndStealLowestPriority(t *testing.T) {
	mixer := newMixer(t)
	registerBus(t, mixer, "music", 2)
	registerBus(t, mixer, "sfx", 2)
	first := playVoice(t, mixer, "music", "bgm", 1)
	if first != (impl.PlayReceipt{Sound: "bgm", Bus: "music", Priority: 1, Used: 1, Virtual: 0, Scanned: first.Scanned, Revision: 1}) {
		t.Fatalf("Play(bgm) = %+v, want the first channel at revision 1", first)
	}
	second := playVoice(t, mixer, "sfx", "step", 5)
	if second.Used != 2 || second.Revision != 2 {
		t.Fatalf("Play(step) = %+v, want two channels at revision 2", second)
	}
	third := playVoice(t, mixer, "sfx", "alarm", 9)
	if third.Used != 3 || third.Revision != 3 {
		t.Fatalf("Play(alarm) = %+v, want three channels at revision 3", third)
	}
	report := stealVoice(t, mixer)
	if report != (impl.StealReport{Victim: "bgm", Bus: "music", Priority: 1, Used: 2, Virtual: 0, Free: 2, Scanned: report.Scanned, Revision: 4}) {
		t.Fatalf("Steal() = %+v, want the lowest priority voice preempted", report)
	}
	if view, ok := mixer.Voice("bgm"); ok || view.Sound != "" {
		t.Fatalf("Voice(bgm) after the steal = %+v/%v, want it gone", view, ok)
	}
	wantStrings(t, "Voices()", mixer.Voices(), []string{"alarm", "step"})
	if view, ok := mixer.Voice("step"); !ok || view.Virtual || view.Priority != 5 {
		t.Fatalf("Voice(step) = %+v/%v, want a playing priority-five voice", view, ok)
	}
	last := playVoice(t, mixer, "music", "wind", 4)
	if last.Used != 3 || last.Revision != 5 {
		t.Fatalf("Play(wind) after the steal = %+v, want the freed channel reused", last)
	}
	stats := mixer.Stats()
	if stats.Plays != 4 || stats.Steals != 1 || stats.Used != 3 || stats.Virtual != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four plays and one steal", stats)
	}
	if got := mixer.Summary(); got != (impl.Summary{Used: 3, Virtual: 0, Buses: 2, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three playing voices", got)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSuspendResumeReleasesChannel(t *testing.T) {
	mixer := newMixer(t)
	registerBus(t, mixer, "music", 2)
	registerBus(t, mixer, "sfx", 2)
	playVoice(t, mixer, "music", "bgm", 1)
	playVoice(t, mixer, "sfx", "step", 5)
	view := suspendVoice(t, mixer, "step")
	if view != (impl.VoiceView{Sound: "step", Bus: "sfx", Priority: 5, Virtual: true, Revision: 3}) {
		t.Fatalf("Suspend(step) = %+v, want the channel parked at revision 3", view)
	}
	if got := mixer.VoiceCount(); got != 1 {
		t.Fatalf("VoiceCount() = %d, want one playing voice", got)
	}
	wantStrings(t, "Voices()", mixer.Voices(), []string{"bgm"})
	wantStrings(t, "VirtualVoices()", mixer.VirtualVoices(), []string{"step"})
	receipt := resumeVoice(t, mixer, "step")
	if receipt != (impl.ResumeReceipt{Sound: "step", Bus: "sfx", Priority: 5, Used: 2, Virtual: 0, Scanned: receipt.Scanned, Revision: 4}) {
		t.Fatalf("Resume(step) = %+v, want the voice back at revision 4", receipt)
	}
	report := stopVoice(t, mixer, "step")
	if report != (impl.StopReport{Sound: "step", Bus: "sfx", Released: true, Used: 1, Virtual: 0, Scanned: report.Scanned, Revision: 5}) {
		t.Fatalf("Stop(step) = %+v, want the channel released at revision 5", report)
	}
	if _, err := mixer.Stop("step"); !errors.Is(err, impl.ErrUnknownSound) {
		t.Fatalf("repeated Stop = %v, want ErrUnknownSound", err)
	}
	if got := suspendVoice(t, mixer, "bgm"); got.Revision != 6 || !got.Virtual {
		t.Fatalf("Suspend(bgm) = %+v, want it parked at revision 6", got)
	}
	last := stopVoice(t, mixer, "bgm")
	if last.Released || last.Virtual != 0 || last.Revision != 7 {
		t.Fatalf("Stop(bgm) = %+v, want a virtual release at revision 7", last)
	}
	stats := mixer.Stats()
	if stats.Plays != 2 || stats.Stops != 2 || stats.Suspends != 2 || stats.Resumes != 1 || stats.Rejects != 1 {
		t.Fatalf("Stats() = %+v, want the suspend and release counters", stats)
	}
	if got := mixer.Summary(); got != (impl.Summary{Used: 0, Virtual: 0, Buses: 2, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want an empty table", got)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhasePlayCommitAndAbort(t *testing.T) {
	mixer := newMixer(t)
	registerBus(t, mixer, "music", 2)
	registerBus(t, mixer, "sfx", 2)
	ticket, err := mixer.BeginPlay("music", "bgm", 3)
	if err != nil {
		t.Fatalf("BeginPlay(bgm): %v", err)
	}
	checkScanned(t, ticket.Scanned, testMixerConfig().MaxScan)
	if ticket.Generation != 0 || ticket.Sound != "bgm" || ticket.Bus != "music" || ticket.Priority != 3 {
		t.Fatalf("BeginPlay(bgm) = %+v, want a reservation at revision 0", ticket)
	}
	if got := mixer.Generation(); got != 0 {
		t.Fatalf("Generation() after the reservation = %d, want 0", got)
	}
	if view, ok := mixer.Voice("bgm"); ok || view.Sound != "" {
		t.Fatalf("Voice(bgm) before the commit = %+v/%v, want no channel", view, ok)
	}
	receipt := commitTicket(t, mixer, ticket)
	if receipt != (impl.PlayReceipt{Sound: "bgm", Bus: "music", Priority: 3, Used: 1, Virtual: 0, Scanned: receipt.Scanned, Revision: 1}) {
		t.Fatalf("CommitPlay(bgm) = %+v, want the channel started at revision 1", receipt)
	}
	second, err := mixer.BeginPlay("sfx", "step", 5)
	if err != nil {
		t.Fatalf("BeginPlay(step): %v", err)
	}
	if second.Generation != 1 {
		t.Fatalf("BeginPlay(step).Generation = %d, want 1", second.Generation)
	}
	if err := mixer.AbortPlay(second); err != nil {
		t.Fatalf("AbortPlay(step): %v", err)
	}
	if view, ok := mixer.Voice("step"); ok || view.Sound != "" {
		t.Fatalf("Voice(step) after the abort = %+v/%v, want no channel", view, ok)
	}
	if got := mixer.Generation(); got != 1 {
		t.Fatalf("Generation() after the abort = %d, want 1", got)
	}
	third, err := mixer.BeginPlay("sfx", "step", 5)
	if err != nil {
		t.Fatalf("BeginPlay(step) again: %v", err)
	}
	if got := commitTicket(t, mixer, third); got.Used != 2 || got.Revision != 2 {
		t.Fatalf("CommitPlay(step) = %+v, want two channels at revision 2", got)
	}
	if _, err := mixer.CommitPlay(third); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("repeated CommitPlay = %v, want ErrTicket", err)
	}
	stats := mixer.Stats()
	if stats.Plays != 2 || stats.Rejects != 1 || stats.Used != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two plays and one rejection", stats)
	}
	if got := mixer.LastPlay(); got.Sound != "step" || got.Revision != 2 {
		t.Fatalf("LastPlay() = %+v, want the committed step", got)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStealBreaksPriorityTiesBySound(t *testing.T) {
	mixer := newMixer(t)
	registerBus(t, mixer, "music", 2)
	registerBus(t, mixer, "sfx", 1)
	playVoice(t, mixer, "music", "alpha", 5)
	playVoice(t, mixer, "music", "beta", 5)
	playVoice(t, mixer, "sfx", "gamma", 5)
	report := stealVoice(t, mixer)
	if report.Victim != "alpha" || report.Priority != 5 || report.Bus != "music" || report.Revision != 4 {
		t.Fatalf("Steal() = %+v, want the first identifier among equal priorities", report)
	}
	wantStrings(t, "Voices()", mixer.Voices(), []string{"beta", "gamma"})
	last := playVoice(t, mixer, "music", "delta", 7)
	if last.Used != 3 || last.Revision != 5 {
		t.Fatalf("Play(delta) = %+v, want the freed channel reused at revision 5", last)
	}
	stop := stopVoice(t, mixer, "beta")
	if stop.Used != 2 || stop.Revision != 6 {
		t.Fatalf("Stop(beta) = %+v, want two channels left at revision 6", stop)
	}
	stats := mixer.Stats()
	if stats.Plays != 4 || stats.Steals != 1 || stats.Stops != 1 || stats.Rejects != 0 {
		t.Fatalf("Stats() = %+v, want four plays, one steal and one release", stats)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownMixerArguments(t *testing.T) {
	mixer := newMixer(t)
	if _, err := mixer.Play("music", "bgm", 1); !errors.Is(err, impl.ErrUnknownBus) {
		t.Fatalf("Play on an unknown bus = %v, want ErrUnknownBus", err)
	}
	if _, err := mixer.Play("", "bgm", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Play with an empty bus = %v, want ErrArgument", err)
	}
	registerBus(t, mixer, "music", 2)
	if _, err := mixer.Play("music", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Play with an empty sound = %v, want ErrArgument", err)
	}
	if _, err := mixer.Play("music", "bgm", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Play at priority zero = %v, want ErrArgument", err)
	}
	if _, err := mixer.Play("music", "bgm", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Play above the priority ceiling = %v, want ErrArgument", err)
	}
	playVoice(t, mixer, "music", "bgm", 1)
	if _, err := mixer.Play("music", "bgm", 1); !errors.Is(err, impl.ErrDuplicateSound) {
		t.Fatalf("repeated Play = %v, want ErrDuplicateSound", err)
	}
	if _, err := mixer.Suspend("ghost"); !errors.Is(err, impl.ErrUnknownSound) {
		t.Fatalf("Suspend of an unknown sound = %v, want ErrUnknownSound", err)
	}
	if _, err := mixer.Resume("bgm"); !errors.Is(err, impl.ErrNotVirtual) {
		t.Fatalf("Resume of a playing sound = %v, want ErrNotVirtual", err)
	}
	stats := mixer.Stats()
	if stats.Plays != 1 || stats.Rejects != 8 || stats.Used != 1 {
		t.Fatalf("Stats() = %+v, want one play and eight rejections", stats)
	}
	if got := mixer.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 1", got)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateAndVirtualReplays(t *testing.T) {
	mixer := newMixer(t)
	registerBus(t, mixer, "music", 2)
	playVoice(t, mixer, "music", "bgm", 1)
	suspendVoice(t, mixer, "bgm")
	if _, err := mixer.Play("music", "bgm", 1); !errors.Is(err, impl.ErrVirtualSound) {
		t.Fatalf("Play of a virtualized sound = %v, want ErrVirtualSound", err)
	}
	if _, err := mixer.Play("music", "bgm", 4); !errors.Is(err, impl.ErrVirtualSound) {
		t.Fatalf("Play of a virtualized sound at another priority = %v, want ErrVirtualSound", err)
	}
	if got := resumeVoice(t, mixer, "bgm"); got.Revision != 3 || got.Virtual != 0 {
		t.Fatalf("Resume(bgm) = %+v, want the voice back at revision 3", got)
	}
	if _, err := mixer.Play("music", "bgm", 5); !errors.Is(err, impl.ErrDuplicateSound) {
		t.Fatalf("Play of a playing sound = %v, want ErrDuplicateSound", err)
	}
	stopVoice(t, mixer, "bgm")
	replay := playVoice(t, mixer, "music", "bgm", 5)
	if replay.Used != 1 || replay.Priority != 5 || replay.Revision != 5 {
		t.Fatalf("replayed Play = %+v, want the released sound restarted at revision 5", replay)
	}
	stats := mixer.Stats()
	if stats.Plays != 2 || stats.Suspends != 1 || stats.Resumes != 1 || stats.Stops != 1 || stats.Rejects != 3 {
		t.Fatalf("Stats() = %+v, want the virtual replay rejections counted", stats)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectTicketMisuse(t *testing.T) {
	mixer := newMixer(t)
	registerBus(t, mixer, "music", 2)
	ticket, err := mixer.BeginPlay("music", "bgm", 1)
	if err != nil {
		t.Fatalf("BeginPlay(bgm): %v", err)
	}
	if _, err := mixer.BeginPlay("music", "step", 2); !errors.Is(err, impl.ErrPending) {
		t.Fatalf("second BeginPlay = %v, want ErrPending", err)
	}
	if _, err := mixer.CommitPlay(impl.Ticket{}); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("CommitPlay of a zero ticket = %v, want ErrTicket", err)
	}
	if err := mixer.AbortPlay(ticket); err != nil {
		t.Fatalf("AbortPlay: %v", err)
	}
	opened, err := mixer.BeginPlay("music", "bgm", 1)
	if err != nil {
		t.Fatalf("BeginPlay(bgm) after the abort: %v", err)
	}
	if got := commitTicket(t, mixer, opened); got.Revision != 1 {
		t.Fatalf("CommitPlay = %+v, want revision 1", got)
	}
	if _, err := mixer.CommitPlay(opened); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("repeated CommitPlay = %v, want ErrTicket", err)
	}
	again, err := mixer.BeginPlay("music", "step", 2)
	if err != nil {
		t.Fatalf("BeginPlay(step): %v", err)
	}
	if err := mixer.AbortPlay(again); err != nil {
		t.Fatalf("AbortPlay(step): %v", err)
	}
	if err := mixer.AbortPlay(again); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("repeated AbortPlay = %v, want ErrTicket", err)
	}
	stats := mixer.Stats()
	if stats.Plays != 1 || stats.Rejects != 4 || stats.Used != 1 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one play and four rejections", stats)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVoiceAndShareQuota(t *testing.T) {
	mixer := newMixer(t)
	registerBus(t, mixer, "music", 2)
	registerBus(t, mixer, "sfx", 2)
	playVoice(t, mixer, "sfx", "a", 3)
	playVoice(t, mixer, "sfx", "b", 4)
	if _, err := mixer.Play("sfx", "c", 5); !errors.Is(err, impl.ErrBusShare) {
		t.Fatalf("Play past the bus share = %v, want ErrBusShare", err)
	}
	playVoice(t, mixer, "music", "c", 5)
	playVoice(t, mixer, "music", "d", 6)
	if _, err := mixer.Play("music", "e", 9); !errors.Is(err, impl.ErrVoiceLimit) {
		t.Fatalf("Play past the channel ceiling = %v, want ErrVoiceLimit", err)
	}
	report := stealVoice(t, mixer)
	if report.Victim != "a" || report.Free != 1 || report.Revision != 5 {
		t.Fatalf("Steal() = %+v, want the lowest priority voice and one free channel", report)
	}
	if _, err := mixer.Play("music", "e", 9); !errors.Is(err, impl.ErrBusShare) {
		t.Fatalf("Play past the bus share after the steal = %v, want ErrBusShare", err)
	}
	last := playVoice(t, mixer, "sfx", "e", 9)
	if last.Used != 4 || last.Revision != 6 {
		t.Fatalf("Play(e) = %+v, want the freed channel used at revision 6", last)
	}
	stats := mixer.Stats()
	if stats.Plays != 5 || stats.Steals != 1 || stats.Rejects != 3 || stats.Free != 0 {
		t.Fatalf("Stats() = %+v, want five plays and three rejections", stats)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVirtualQuotaAndScanBudget(t *testing.T) {
	mixer := newMixer(t)
	registerBus(t, mixer, "music", 2)
	registerBus(t, mixer, "sfx", 2)
	playVoice(t, mixer, "music", "a", 1)
	playVoice(t, mixer, "music", "b", 2)
	playVoice(t, mixer, "sfx", "c", 3)
	playVoice(t, mixer, "sfx", "d", 4)
	suspendVoice(t, mixer, "a")
	suspendVoice(t, mixer, "b")
	if _, err := mixer.Suspend("c"); !errors.Is(err, impl.ErrVirtualLimit) {
		t.Fatalf("Suspend past the virtual ceiling = %v, want ErrVirtualLimit", err)
	}
	report := stealVoice(t, mixer)
	if report.Victim != "c" || report.Used != 1 || report.Revision != 7 {
		t.Fatalf("Steal() = %+v, want the lowest priority playing voice", report)
	}
	virtualStop := stopVoice(t, mixer, "a")
	if virtualStop.Released || virtualStop.Virtual != 1 || virtualStop.Revision != 8 {
		t.Fatalf("Stop(a) = %+v, want the parked voice dropped from the virtual list", virtualStop)
	}
	got := resumeVoice(t, mixer, "b")
	if got.Used != 2 || got.Virtual != 0 || got.Revision != 9 {
		t.Fatalf("Resume(b) = %+v, want two channels at revision 9", got)
	}
	if got := mixer.Summary(); got != (impl.Summary{Used: 2, Virtual: 0, Buses: 2, Revision: 9}) {
		t.Fatalf("Summary() = %+v, want two playing voices", got)
	}
	if got := mixer.Occupancy(); got != (impl.Occupancy{Used: 2, Virtual: 0, Free: 2, Buses: 2}) {
		t.Fatalf("Occupancy() = %+v, want two used and two free channels", got)
	}
	stats := mixer.Stats()
	if stats.Plays != 4 || stats.Suspends != 2 || stats.Steals != 1 || stats.Stops != 1 || stats.Resumes != 1 || stats.Rejects != 1 {
		t.Fatalf("Stats() = %+v, want the mixed counters", stats)
	}
	if stats.Comparisons < 1 || stats.Comparisons > int64(9*testMixerConfig().MaxScan) {
		t.Fatalf("Stats().Comparisons = %d, want the operations inside the scan budget", stats.Comparisons)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsTable(t *testing.T) {
	source := newMixer(t)
	registerBus(t, source, "music", 2)
	registerBus(t, source, "sfx", 2)
	playVoice(t, source, "music", "bgm", 1)
	playVoice(t, source, "sfx", "step", 5)
	suspendVoice(t, source, "step")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewAudioVoiceSteal(impl.Config{
		MaxVoices:   6,
		MaxBuses:    4,
		MaxVirtual:  3,
		MaxPriority: 9,
		MaxScan:     32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testMixerConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.VoiceCount(); got != 1 {
		t.Fatalf("VoiceCount() after restore = %d, want 1", got)
	}
	wantStrings(t, "Voices() after restore", fresh.Voices(), []string{"bgm"})
	wantStrings(t, "VirtualVoices() after restore", fresh.VirtualVoices(), []string{"step"})
	if view, ok := fresh.Bus("music"); !ok || view.Voices != 1 || view.Share != 2 {
		t.Fatalf("Bus(music) after restore = %+v/%v, want one channel of share two", view, ok)
	}
	if got := fresh.Occupancy(); got != (impl.Occupancy{Used: 1, Virtual: 1, Free: 3, Buses: 2}) {
		t.Fatalf("Occupancy() after restore = %+v, want the restored split", got)
	}
	stats := fresh.Stats()
	if stats.Plays != 2 || stats.Suspends != 1 || stats.Restores != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := playVoice(t, fresh, "sfx", "alarm", 9); got.Used != 2 || got.Revision != 4 {
		t.Fatalf("Play after restore = %+v, want the table to keep working", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	source := newMixer(t)
	registerBus(t, source, "music", 2)
	playVoice(t, source, "music", "bgm", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newMixer(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-mixer-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.VoiceCount(); got != 1 {
			t.Fatalf("VoiceCount() after rejected payload %d = %d, want 1", i, got)
		}
		if got := fresh.Generation(); got != 1 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelPlaysOnDistinctKeys(t *testing.T) {
	cfg := impl.Config{
		MaxVoices:   64,
		MaxBuses:    4,
		MaxVirtual:  8,
		MaxPriority: 9,
		MaxScan:     64,
	}
	mixer := impl.NewAudioVoiceSteal(cfg)
	registerBus(t, mixer, "a", 32)
	registerBus(t, mixer, "b", 32)
	sounds := []string{"s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10", "s11"}
	var wg sync.WaitGroup
	failures := make(chan error, len(sounds))
	for index, sound := range sounds {
		wg.Add(1)
		go func(index int, sound string) {
			defer wg.Done()
			bus := "a"
			if index%2 == 1 {
				bus = "b"
			}
			if _, err := mixer.Play(bus, sound, int32(index%4+1)); err != nil {
				failures <- err
			}
		}(index, sound)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Play: %v", err)
	}
	if got := mixer.VoiceCount(); got != len(sounds) {
		t.Fatalf("VoiceCount() = %d, want %d", got, len(sounds))
	}
	stats := mixer.Stats()
	if stats.Plays != int64(len(sounds)) || stats.Rejects != 0 || stats.Used != len(sounds) || stats.Revision != uint64(len(sounds)) {
		t.Fatalf("Stats() = %+v, want one play per sound", stats)
	}
	if err := mixer.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

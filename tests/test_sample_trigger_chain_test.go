package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-sample-event-scheduler"
)

func testChainConfig() impl.ChainConfig {
	return impl.ChainConfig{
		MaxTracks:         6,
		MaxTriggers:       12,
		MaxLoopSamples:    96000,
		MaxVoices:         4,
		MaxFiresPerPass:   3,
		MaxComparePerFire: 48,
	}
}

func armTestTrack(t *testing.T, c *impl.TriggerChain, id string, loopSamples int64) impl.TrackView {
	t.Helper()
	view, err := c.ArmTrack(id, loopSamples)
	if err != nil {
		t.Fatalf("ArmTrack(%q,%d) failed: %v", id, loopSamples, err)
	}
	return view
}

func addTestTrigger(t *testing.T, c *impl.TriggerChain, id, trigger string, atSample int64, patch, gainPPM int, pass uint64) impl.TriggerView {
	t.Helper()
	view, err := c.AddTrigger(id, trigger, atSample, patch, gainPPM, pass)
	if err != nil {
		t.Fatalf("AddTrigger(%q,%q,%d,%d,%d,%d) failed: %v", id, trigger, atSample, patch, gainPPM, pass, err)
	}
	return view
}

func TestApplyLimitsAdoptsChainBounds(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	want := impl.ChainConfig{
		MaxTracks:         8,
		MaxTriggers:       16,
		MaxLoopSamples:    192000,
		MaxVoices:         6,
		MaxFiresPerPass:   4,
		MaxComparePerFire: 64,
	}
	if err := c.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	bad := want
	bad.MaxVoices = 0
	if err := c.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with zero voices = %v, want ErrInvalidArgument", err)
	}
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous bounds %+v", got, want)
	}
	if stats := c.Stats(); stats.Tracks != 0 || stats.Fires != 0 || stats.Steals != 0 {
		t.Fatalf("Stats() = %+v, want an empty chain", stats)
	}
}

func TestArmTrackReportsPassOne(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	track := armTestTrack(t, c, "music", 48000)
	if track.TrackID != "music" || track.Pass != 1 || track.LoopSamples != 48000 {
		t.Fatalf("ArmTrack = %+v, want music at pass one over 48000 samples", track)
	}
	if track.Voices != testChainConfig().MaxVoices || track.Triggers != 0 || track.Pending != 0 || track.Active != 0 {
		t.Fatalf("ArmTrack = %+v, want an empty track with the configured voices", track)
	}
	if track.FiresThisPass != 0 || track.Stolen != 0 {
		t.Fatalf("ArmTrack = %+v, want zero fire and steal counters", track)
	}
	stored, ok := c.TrackInfo("music")
	if !ok || stored != track {
		t.Fatalf("TrackInfo = %+v/%v, want the armed track", stored, ok)
	}
	list := c.ListTracks()
	if len(list) != 1 || list[0] != track {
		t.Fatalf("ListTracks() = %+v, want the armed track", list)
	}
	if pending := c.PendingTriggers("music"); pending != 0 {
		t.Fatalf("PendingTriggers() = %d, want 0", pending)
	}
	if active := c.ActiveVoices("music"); active != 0 {
		t.Fatalf("ActiveVoices() = %d, want 0", active)
	}
}

func TestArmTrackRejectsDuplicateAndBadLoop(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	if _, err := c.ArmTrack("", 48000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ArmTrack with an empty id = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.ArmTrack("music", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ArmTrack with a zero loop = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.ArmTrack("music", testChainConfig().MaxLoopSamples+1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ArmTrack above the loop bound = %v, want ErrInvalidArgument", err)
	}
	armTestTrack(t, c, "music", 48000)
	if _, err := c.ArmTrack("music", 48000); !errors.Is(err, impl.ErrTrackExists) {
		t.Fatalf("duplicate ArmTrack = %v, want ErrTrackExists", err)
	}
	if err := c.DisarmTrack("ghost"); !errors.Is(err, impl.ErrTrackMissing) {
		t.Fatalf("DisarmTrack for an unknown track = %v, want ErrTrackMissing", err)
	}
	if list := c.ListTracks(); len(list) != 1 {
		t.Fatalf("ListTracks() = %+v, want only the original track", list)
	}
}

func TestAddTriggerReportsPendingSlot(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	armTestTrack(t, c, "music", 48000)
	view := addTestTrigger(t, c, "music", "kick", 24000, 1, 600, 1)
	want := impl.TriggerView{
		TrackID:   "music",
		TriggerID: "kick",
		AtSample:  24000,
		Pass:      1,
		Patch:     1,
		GainPPM:   600,
		Voice:     -1,
		State:     impl.TriggerPending,
		FiredAt:   0,
	}
	if view != want {
		t.Fatalf("AddTrigger = %+v, want %+v", view, want)
	}
	stored, ok := c.TriggerInfo("music", "kick")
	if !ok || stored != want {
		t.Fatalf("TriggerInfo = %+v/%v, want the scheduled trigger", stored, ok)
	}
	list, err := c.Triggers("music")
	if err != nil || len(list) != 1 || list[0] != want {
		t.Fatalf("Triggers = %+v/%v, want the scheduled trigger", list, err)
	}
	if pending := c.PendingTriggers("music"); pending != 1 {
		t.Fatalf("PendingTriggers() = %d, want 1", pending)
	}
	track, ok := c.TrackInfo("music")
	if !ok || track.Triggers != 1 || track.Pending != 1 {
		t.Fatalf("TrackInfo = %+v/%v, want one pending trigger", track, ok)
	}
}

func TestAdvanceSamplesFiresDueTriggers(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	armTestTrack(t, c, "music", 48000)
	addTestTrigger(t, c, "music", "kick", 12000, 1, 600, 1)
	addTestTrigger(t, c, "music", "snare", 24000, 2, 400, 1)
	view, err := c.AdvanceSamples("music", 24000)
	if err != nil {
		t.Fatalf("AdvanceSamples failed: %v", err)
	}
	if view.TrackID != "music" || view.FromSample != 0 || view.ToSample != 24000 || view.Pass != 1 {
		t.Fatalf("AdvanceSamples = %+v, want a pass-one advance from 0 to 24000", view)
	}
	if view.Fired != 2 || view.Deferred != 0 || view.Stolen != 0 || view.Budget != testChainConfig().MaxFiresPerPass {
		t.Fatalf("AdvanceSamples = %+v, want two fires inside the budget", view)
	}
	for index, id := range []string{"kick", "snare"} {
		trigger, ok := c.TriggerInfo("music", id)
		if !ok || trigger.State != impl.TriggerFired || trigger.Voice != index || trigger.FiredAt != 24000 {
			t.Fatalf("TriggerInfo(%q) = %+v/%v, want a fired voice %d at sample 24000", id, trigger, ok, index)
		}
		if voice, ok := c.VoiceAt("music", index); !ok || voice.TriggerID != id {
			t.Fatalf("VoiceAt(%d) = %+v/%v, want %q", index, voice, ok, id)
		}
	}
	if active := c.ActiveVoices("music"); active != 2 {
		t.Fatalf("ActiveVoices() = %d, want 2", active)
	}
	if pending := c.PendingTriggers("music"); pending != 0 {
		t.Fatalf("PendingTriggers() = %d, want 0", pending)
	}
}

func TestAdvanceSamplesLeavesFutureTrigger(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	armTestTrack(t, c, "music", 48000)
	addTestTrigger(t, c, "music", "early", 36000, 1, 500, 1)
	// 48000 is the exclusive loop endpoint (rejected by AddTrigger); the
	// future trigger must stay strictly inside the 48000-sample loop.
	addTestTrigger(t, c, "music", "late", 47999, 2, 500, 1)
	view, err := c.AdvanceSamples("music", 36000)
	if err != nil {
		t.Fatalf("AdvanceSamples failed: %v", err)
	}
	if view.Fired != 1 || view.Deferred != 0 {
		t.Fatalf("AdvanceSamples = %+v, want only the trigger at the boundary to fire", view)
	}
	early, ok := c.TriggerInfo("music", "early")
	if !ok || early.State != impl.TriggerFired || early.FiredAt != 36000 {
		t.Fatalf("TriggerInfo(early) = %+v/%v, want a fire at sample 36000", early, ok)
	}
	late, ok := c.TriggerInfo("music", "late")
	if !ok || late.State != impl.TriggerPending || late.FiredAt != 0 || late.Voice != -1 {
		t.Fatalf("TriggerInfo(late) = %+v/%v, want the future trigger untouched", late, ok)
	}
	if pending := c.PendingTriggers("music"); pending != 1 {
		t.Fatalf("PendingTriggers() = %d, want 1", pending)
	}
}

func TestWrapLoopRetiresOldPass(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	armTestTrack(t, c, "music", 48000)
	addTestTrigger(t, c, "music", "kick", 1000, 1, 600, 1)
	addTestTrigger(t, c, "music", "snare", 2000, 2, 400, 1)
	if _, err := c.AdvanceSamples("music", 2000); err != nil {
		t.Fatalf("AdvanceSamples failed: %v", err)
	}
	track, err := c.WrapLoop("music", 2)
	if err != nil {
		t.Fatalf("WrapLoop failed: %v", err)
	}
	if track.Pass != 2 || track.Triggers != 0 || track.Pending != 0 || track.Active != 0 {
		t.Fatalf("WrapLoop = %+v, want pass two with every old trigger retired", track)
	}
	if track.FiresThisPass != 0 || track.Stolen != 0 {
		t.Fatalf("WrapLoop = %+v, want the per-pass counters reset", track)
	}
	if _, ok := c.TriggerInfo("music", "kick"); ok {
		t.Fatal("an old-pass trigger survived the loop wrap")
	}
	if _, err := c.AddTrigger("music", "kick", 1000, 1, 600, 1); !errors.Is(err, impl.ErrPassStale) {
		t.Fatalf("AddTrigger under the retired pass = %v, want ErrPassStale", err)
	}
	if _, err := c.AddTrigger("music", "kick", 1000, 1, 600, 2); err != nil {
		t.Fatalf("AddTrigger under the new pass failed: %v", err)
	}
	if stats := c.Stats(); stats.Wraps != 1 || stats.Releases != 2 {
		t.Fatalf("Stats() = %+v, want one wrap and two retirements", stats)
	}
}

func TestStealVoiceRebindsTrigger(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxVoices = 1
	c := impl.NewTriggerChain(cfg)
	armTestTrack(t, c, "music", 48000)
	addTestTrigger(t, c, "music", "kick", 1000, 1, 600, 1)
	if _, err := c.AdvanceSamples("music", 1000); err != nil {
		t.Fatalf("AdvanceSamples failed: %v", err)
	}
	stolen, err := c.StealVoice("music", 0)
	if err != nil {
		t.Fatalf("StealVoice failed: %v", err)
	}
	if stolen.TriggerID != "kick" || stolen.State != impl.TriggerStolen || stolen.Voice != 0 {
		t.Fatalf("StealVoice = %+v, want the kick trigger marked stolen", stolen)
	}
	if _, ok := c.VoiceAt("music", 0); ok {
		t.Fatal("VoiceAt reports a voice after it was stolen")
	}
	if active := c.ActiveVoices("music"); active != 0 {
		t.Fatalf("ActiveVoices() = %d, want 0", active)
	}
	addTestTrigger(t, c, "music", "snare", 2000, 2, 400, 1)
	if _, err := c.AdvanceSamples("music", 2000); err != nil {
		t.Fatalf("AdvanceSamples after the steal failed: %v", err)
	}
	addTestTrigger(t, c, "music", "hat", 3000, 3, 300, 1)
	view, err := c.AdvanceSamples("music", 3000)
	if err != nil {
		t.Fatalf("AdvanceSamples with a busy voice pool failed: %v", err)
	}
	if view.Fired != 1 || view.Stolen != 1 {
		t.Fatalf("AdvanceSamples = %+v, want one fire that steals the oldest voice", view)
	}
	old, ok := c.TriggerInfo("music", "snare")
	if !ok || old.State != impl.TriggerStolen {
		t.Fatalf("TriggerInfo(snare) = %+v/%v, want it stolen", old, ok)
	}
	newest, ok := c.TriggerInfo("music", "hat")
	if !ok || newest.State != impl.TriggerFired || newest.Voice != 0 || newest.FiredAt != 3000 {
		t.Fatalf("TriggerInfo(hat) = %+v/%v, want it fired on the stolen voice", newest, ok)
	}
	if track, ok := c.TrackInfo("music"); !ok || track.Stolen != 2 {
		t.Fatalf("TrackInfo = %+v/%v, want two steals", track, ok)
	}
}

func TestAddTriggerRejectsStalePass(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	armTestTrack(t, c, "music", 48000)
	if _, err := c.AddTrigger("music", "old", 1000, 1, 600, 0); !errors.Is(err, impl.ErrPassStale) {
		t.Fatalf("AddTrigger at pass zero = %v, want ErrPassStale", err)
	}
	if _, err := c.AddTrigger("music", "future", 1000, 1, 600, 2); !errors.Is(err, impl.ErrPassStale) {
		t.Fatalf("AddTrigger at a future pass = %v, want ErrPassStale", err)
	}
	if _, err := c.AddTrigger("music", "bad-sample", 48000, 1, 600, 1); !errors.Is(err, impl.ErrAtSampleOutOfRange) {
		t.Fatalf("AddTrigger at the loop end = %v, want ErrAtSampleOutOfRange", err)
	}
	if _, err := c.AddTrigger("music", "negative", -1, 1, 600, 1); !errors.Is(err, impl.ErrAtSampleOutOfRange) {
		t.Fatalf("AddTrigger at a negative sample = %v, want ErrAtSampleOutOfRange", err)
	}
	addTestTrigger(t, c, "music", "kick", 1000, 1, 600, 1)
	if _, err := c.AddTrigger("music", "kick", 2000, 1, 600, 1); !errors.Is(err, impl.ErrTriggerExists) {
		t.Fatalf("duplicate AddTrigger = %v, want ErrTriggerExists", err)
	}
	if list, err := c.Triggers("music"); err != nil || len(list) != 1 || list[0].AtSample != 1000 {
		t.Fatalf("Triggers = %+v/%v, want the original trigger intact", list, err)
	}
}

func TestRemoveTriggerRejectsUnknown(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	if _, err := c.AddTrigger("ghost", "kick", 1000, 1, 600, 1); !errors.Is(err, impl.ErrTrackMissing) {
		t.Fatalf("AddTrigger on an unknown track = %v, want ErrTrackMissing", err)
	}
	armTestTrack(t, c, "music", 48000)
	if _, err := c.RemoveTrigger("music", "ghost"); !errors.Is(err, impl.ErrTriggerMissing) {
		t.Fatalf("RemoveTrigger for an unknown trigger = %v, want ErrTriggerMissing", err)
	}
	if _, ok := c.TriggerInfo("music", "ghost"); ok {
		t.Fatal("TriggerInfo reports a trigger that was never scheduled")
	}
	if list, err := c.Triggers("ghost"); !errors.Is(err, impl.ErrTrackMissing) || list != nil {
		t.Fatalf("Triggers on an unknown track = %+v/%v, want ErrTrackMissing", list, err)
	}
}

func TestAdvanceSamplesRejectsBackwardSample(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	armTestTrack(t, c, "music", 48000)
	if _, err := c.AdvanceSamples("music", 0); !errors.Is(err, impl.ErrSampleBehind) {
		t.Fatalf("AdvanceSamples at the current sample = %v, want ErrSampleBehind", err)
	}
	if _, err := c.AdvanceSamples("music", -5); !errors.Is(err, impl.ErrSampleBehind) {
		t.Fatalf("AdvanceSamples behind the current sample = %v, want ErrSampleBehind", err)
	}
	if _, err := c.AdvanceSamples("music", 1000); err != nil {
		t.Fatalf("forward AdvanceSamples failed: %v", err)
	}
	if _, err := c.AdvanceSamples("music", 1000); !errors.Is(err, impl.ErrSampleBehind) {
		t.Fatalf("repeated AdvanceSamples = %v, want ErrSampleBehind", err)
	}
	if _, err := c.AdvanceSamples("music", 500); !errors.Is(err, impl.ErrSampleBehind) {
		t.Fatalf("backward AdvanceSamples = %v, want ErrSampleBehind", err)
	}
	if stats := c.Stats(); stats.Advances != 1 {
		t.Fatalf("Stats() = %+v, want one accepted advance", stats)
	}
}

func TestTrackAndTriggerCaps(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxTracks = 2
	cfg.MaxTriggers = 2
	c := impl.NewTriggerChain(cfg)
	armTestTrack(t, c, "music-a", 48000)
	armTestTrack(t, c, "music-b", 48000)
	if _, err := c.ArmTrack("music-c", 48000); !errors.Is(err, impl.ErrTrackCap) {
		t.Fatalf("ArmTrack over the track cap = %v, want ErrTrackCap", err)
	}
	addTestTrigger(t, c, "music-a", "one", 1000, 1, 600, 1)
	addTestTrigger(t, c, "music-a", "two", 2000, 2, 600, 1)
	if _, err := c.AddTrigger("music-a", "three", 3000, 3, 600, 1); !errors.Is(err, impl.ErrTriggerCap) {
		t.Fatalf("AddTrigger over the trigger cap = %v, want ErrTriggerCap", err)
	}
	if list, err := c.Triggers("music-a"); err != nil || len(list) != 2 {
		t.Fatalf("Triggers = %+v/%v, want two triggers", list, err)
	}
}

func TestFireBudgetDefersExcessTriggers(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxFiresPerPass = 1
	c := impl.NewTriggerChain(cfg)
	armTestTrack(t, c, "music", 48000)
	addTestTrigger(t, c, "music", "one", 100, 1, 600, 1)
	addTestTrigger(t, c, "music", "two", 200, 2, 600, 1)
	addTestTrigger(t, c, "music", "three", 300, 3, 600, 1)
	first, err := c.AdvanceSamples("music", 300)
	if err != nil {
		t.Fatalf("first AdvanceSamples failed: %v", err)
	}
	if first.Fired != 1 || first.Deferred != 2 || first.Budget != 1 {
		t.Fatalf("first AdvanceSamples = %+v, want one fire and two deferred", first)
	}
	if pending := c.PendingTriggers("music"); pending != 2 {
		t.Fatalf("PendingTriggers() = %d, want 2", pending)
	}
	second, err := c.AdvanceSamples("music", 400)
	if err != nil {
		t.Fatalf("second AdvanceSamples failed: %v", err)
	}
	if second.Fired != 1 || second.Deferred != 1 {
		t.Fatalf("second AdvanceSamples = %+v, want one fire and one deferred", second)
	}
	third, err := c.AdvanceSamples("music", 500)
	if err != nil {
		t.Fatalf("third AdvanceSamples failed: %v", err)
	}
	if third.Fired != 1 || third.Deferred != 0 {
		t.Fatalf("third AdvanceSamples = %+v, want the last trigger to fire", third)
	}
	if active := c.ActiveVoices("music"); active != 3 {
		t.Fatalf("ActiveVoices() = %d, want 3", active)
	}
}

func TestVoiceRangeRejected(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	armTestTrack(t, c, "music", 48000)
	if _, err := c.SetVoiceCount("music", 0); !errors.Is(err, impl.ErrVoiceOutOfRange) {
		t.Fatalf("SetVoiceCount(0) = %v, want ErrVoiceOutOfRange", err)
	}
	if _, err := c.SetVoiceCount("music", testChainConfig().MaxVoices+1); !errors.Is(err, impl.ErrVoiceOutOfRange) {
		t.Fatalf("SetVoiceCount above the bound = %v, want ErrVoiceOutOfRange", err)
	}
	track, err := c.SetVoiceCount("music", 2)
	if err != nil {
		t.Fatalf("SetVoiceCount(2) failed: %v", err)
	}
	if track.Voices != 2 {
		t.Fatalf("SetVoiceCount = %+v, want two voices", track)
	}
	if _, err := c.StealVoice("music", 2); !errors.Is(err, impl.ErrVoiceOutOfRange) {
		t.Fatalf("StealVoice out of range = %v, want ErrVoiceOutOfRange", err)
	}
	if _, err := c.StealVoice("music", 0); !errors.Is(err, impl.ErrTriggerMissing) {
		t.Fatalf("StealVoice on a free voice = %v, want ErrTriggerMissing", err)
	}
}

func TestExportChainRestoresPassAndVoices(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	armTestTrack(t, c, "music", 48000)
	if _, err := c.SetVoiceCount("music", 3); err != nil {
		t.Fatalf("SetVoiceCount failed: %v", err)
	}
	addTestTrigger(t, c, "music", "kick", 1000, 1, 600, 1)
	addTestTrigger(t, c, "music", "snare", 2000, 2, 400, 1)
	if _, err := c.AdvanceSamples("music", 2000); err != nil {
		t.Fatalf("AdvanceSamples failed: %v", err)
	}
	data, err := c.ExportChain()
	if err != nil {
		t.Fatalf("ExportChain failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportChain returned an empty payload")
	}
	target := impl.NewTriggerChain(impl.ChainConfig{MaxTracks: 1, MaxTriggers: 1, MaxLoopSamples: 1000, MaxVoices: 1, MaxFiresPerPass: 1, MaxComparePerFire: 1})
	if err := target.LoadChain(data); err != nil {
		t.Fatalf("LoadChain failed: %v", err)
	}
	if got := target.Limits(); got != testChainConfig() {
		t.Fatalf("Limits() after load = %+v, want %+v", got, testChainConfig())
	}
	track, ok := target.TrackInfo("music")
	if !ok || track.Pass != 1 || track.LoopSamples != 48000 || track.Voices != 3 || track.Triggers != 2 || track.Active != 2 {
		t.Fatalf("TrackInfo after load = %+v/%v, want the exported pass and voices", track, ok)
	}
	kick, ok := target.TriggerInfo("music", "kick")
	if !ok || kick.State != impl.TriggerFired || kick.Voice != 0 || kick.FiredAt != 2000 {
		t.Fatalf("TriggerInfo(kick) after load = %+v/%v, want its voice and fire sample", kick, ok)
	}
	addTestTrigger(t, target, "music", "hat", 3000, 3, 300, 1)
	view, err := target.AdvanceSamples("music", 3000)
	if err != nil {
		t.Fatalf("AdvanceSamples after load failed: %v", err)
	}
	if view.Fired != 1 || view.Stolen != 0 {
		t.Fatalf("AdvanceSamples after load = %+v, want the third voice to fire", view)
	}
	hat, ok := target.TriggerInfo("music", "hat")
	if !ok || hat.Voice != 2 || hat.State != impl.TriggerFired {
		t.Fatalf("TriggerInfo(hat) = %+v/%v, want the free third voice", hat, ok)
	}
	if stats := target.Stats(); stats.Fires != 3 {
		t.Fatalf("Stats() after load = %+v, want three fires", stats)
	}
}

func TestLoadChainRejectsMalformedPayload(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	armTestTrack(t, c, "music", 48000)
	addTestTrigger(t, c, "music", "kick", 1000, 1, 600, 1)
	data, err := c.ExportChain()
	if err != nil {
		t.Fatalf("ExportChain failed: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	target := impl.NewTriggerChain(testChainConfig())
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-trigger-chain"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := target.LoadChain(payload); !errors.Is(err, impl.ErrBadChain) {
			t.Fatalf("LoadChain(payload %d) = %v, want ErrBadChain", i, err)
		}
		if list := target.ListTracks(); len(list) != 0 {
			t.Fatalf("rejected payload %d left tracks behind: %+v", i, list)
		}
		if stats := target.Stats(); stats.Tracks != 0 || stats.Arms != 0 {
			t.Fatalf("rejected payload %d changed the stats: %+v", i, stats)
		}
	}
}

func TestClearPassReleasesVoices(t *testing.T) {
	c := impl.NewTriggerChain(testChainConfig())
	armTestTrack(t, c, "music", 48000)
	addTestTrigger(t, c, "music", "kick", 1000, 1, 600, 1)
	addTestTrigger(t, c, "music", "snare", 2000, 2, 400, 1)
	if _, err := c.AdvanceSamples("music", 2000); err != nil {
		t.Fatalf("AdvanceSamples failed: %v", err)
	}
	released, err := c.ClearPass("music", 1)
	if err != nil {
		t.Fatalf("ClearPass failed: %v", err)
	}
	if released != 2 {
		t.Fatalf("ClearPass = %d, want 2", released)
	}
	if active := c.ActiveVoices("music"); active != 0 {
		t.Fatalf("ActiveVoices() = %d, want 0", active)
	}
	if pending := c.PendingTriggers("music"); pending != 0 {
		t.Fatalf("PendingTriggers() = %d, want 0", pending)
	}
	if _, ok := c.VoiceAt("music", 0); ok {
		t.Fatal("VoiceAt reports a voice after the pass was cleared")
	}
	track, ok := c.TrackInfo("music")
	if !ok || track.Triggers != 0 || track.Active != 0 {
		t.Fatalf("TrackInfo = %+v/%v, want the pass cleared", track, ok)
	}
	if _, err := c.ClearPass("music", 2); !errors.Is(err, impl.ErrPassStale) {
		t.Fatalf("ClearPass on a future pass = %v, want ErrPassStale", err)
	}
}

func TestConcurrentTriggersOnSeparateTracks(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxTracks = 8
	c := impl.NewTriggerChain(cfg)
	tracks := []string{"drums", "bass", "keys", "strings"}
	for _, track := range tracks {
		armTestTrack(t, c, track, 48000)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(tracks))
	for i, track := range tracks {
		wg.Add(1)
		go func(index int, id string) {
			defer wg.Done()
			_, errs[index] = c.AddTrigger(id, "hit", 24000, 1, 500, 1)
		}(i, track)
	}
	wg.Wait()
	for i, track := range tracks {
		if errs[i] != nil {
			t.Fatalf("AddTrigger(%q) failed: %v", track, errs[i])
		}
		trigger, ok := c.TriggerInfo(track, "hit")
		if !ok || trigger.AtSample != 24000 || trigger.State != impl.TriggerPending {
			t.Fatalf("TriggerInfo(%q,hit) = %+v/%v, want a pending trigger", track, trigger, ok)
		}
		if pending := c.PendingTriggers(track); pending != 1 {
			t.Fatalf("PendingTriggers(%q) = %d, want 1", track, pending)
		}
	}
	if stats := c.Stats(); stats.Adds != int64(len(tracks)) {
		t.Fatalf("Stats() = %+v, want %d adds", stats, len(tracks))
	}
}

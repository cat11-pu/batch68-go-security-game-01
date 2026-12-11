package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-game-subtitle-cue-window"
)

func timelineLimits() impl.TimelineLimits {
	return impl.TimelineLimits{
		MaxTracks:          8,
		MaxLayers:          4,
		MaxCues:            64,
		MaxFrames:          10000,
		MaxVisible:         4,
		MaxComparePerFrame: 512,
	}
}

func addTestTrack(t *testing.T, c *impl.SubtitleTimelineComposer, id string, layer, priority int) impl.TrackView {
	t.Helper()
	view, err := c.AddTrack(id, layer, priority)
	if err != nil {
		t.Fatalf("AddTrack(%q,%d,%d): %v", id, layer, priority, err)
	}
	return view
}

func addTestCue(t *testing.T, c *impl.SubtitleTimelineComposer, trackID, cueID string, startFrame, endFrame int) impl.CueView {
	t.Helper()
	view, err := c.AddCue(trackID, cueID, startFrame, endFrame)
	if err != nil {
		t.Fatalf("AddCue(%q,%q,%d,%d): %v", trackID, cueID, startFrame, endFrame, err)
	}
	return view
}

func TestApplyLimitsAdoptsTimelineBounds(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	want := impl.TimelineLimits{
		MaxTracks:          12,
		MaxLayers:          6,
		MaxCues:            96,
		MaxFrames:          20000,
		MaxVisible:         6,
		MaxComparePerFrame: 256,
	}
	if err := c.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	bad := want
	bad.MaxComparePerFrame = 0
	if err := c.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous bounds %+v", got, want)
	}
	if stats := c.Stats(); stats.Tracks != 0 || stats.Cues != 0 || stats.Composes != 0 {
		t.Fatalf("Stats() = %+v, want an empty composer", stats)
	}
	if frame := c.Playhead(); frame != 0 {
		t.Fatalf("Playhead() = %d, want 0", frame)
	}
	if visible := c.VisibleCues(); len(visible) != 0 {
		t.Fatalf("VisibleCues() = %+v, want none", visible)
	}
}

func TestAddTrackReportsLayerAndMute(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	view := addTestTrack(t, c, "dialogue", 0, 2)
	want := impl.TrackView{
		TrackID:  "dialogue",
		Layer:    0,
		Priority: 2,
	}
	if view != want {
		t.Fatalf("AddTrack = %+v, want %+v", view, want)
	}
	stored, ok := c.TrackInfo("dialogue")
	if !ok || stored != want {
		t.Fatalf("TrackInfo = %+v/%v, want the added track", stored, ok)
	}
	list := c.ListTracks()
	if len(list) != 1 || list[0] != want {
		t.Fatalf("ListTracks() = %+v, want the added track", list)
	}
	muted, err := c.MuteTrack("dialogue", true)
	if err != nil {
		t.Fatalf("MuteTrack: %v", err)
	}
	if !muted.Muted || muted.TrackID != "dialogue" {
		t.Fatalf("MuteTrack = %+v, want the track muted", muted)
	}
	if _, err := c.MuteTrack("ghost", true); !errors.Is(err, impl.ErrTrackMissing) {
		t.Fatalf("MuteTrack on an unknown track = %v, want ErrTrackMissing", err)
	}
	if stats := c.Stats(); stats.Tracks != 1 || stats.AddedTracks != 1 || stats.Mutes != 1 {
		t.Fatalf("Stats() = %+v, want one track and one mute", stats)
	}
}

func TestAddCueReportsFrameWindow(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	addTestTrack(t, c, "dialogue", 0, 1)
	view := addTestCue(t, c, "dialogue", "c1", 100, 200)
	want := impl.CueView{
		TrackID:    "dialogue",
		CueID:      "c1",
		StartFrame: 100,
		EndFrame:   200,
		Revision:   1,
	}
	if view != want {
		t.Fatalf("AddCue = %+v, want %+v", view, want)
	}
	stored, ok := c.CueInfo("dialogue", "c1")
	if !ok || stored != want {
		t.Fatalf("CueInfo = %+v/%v, want the added cue", stored, ok)
	}
	cues, err := c.CuesOnTrack("dialogue")
	if err != nil || len(cues) != 1 || cues[0] != want {
		t.Fatalf("CuesOnTrack = %+v/%v, want the added cue", cues, err)
	}
	track, ok := c.TrackInfo("dialogue")
	if !ok || track.Cues != 1 {
		t.Fatalf("TrackInfo = %+v/%v, want one cue on the track", track, ok)
	}
	if stats := c.Stats(); stats.Cues != 1 || stats.AddedCues != 1 || stats.Tracks != 1 {
		t.Fatalf("Stats() = %+v, want one cue", stats)
	}
}

func TestComposeFramePicksTopPriorityPerLayer(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	addTestTrack(t, c, "low", 0, 1)
	addTestTrack(t, c, "high", 0, 5)
	addTestTrack(t, c, "top", 1, 3)
	addTestTrack(t, c, "muted", 1, 9)
	addTestCue(t, c, "low", "c-low", 100, 200)
	addTestCue(t, c, "high", "c-high", 120, 180)
	addTestCue(t, c, "top", "c-top", 100, 160)
	addTestCue(t, c, "muted", "c-mute", 100, 300)
	if _, err := c.MuteTrack("muted", true); err != nil {
		t.Fatalf("MuteTrack: %v", err)
	}

	frame, err := c.ComposeFrame(130)
	if err != nil {
		t.Fatalf("ComposeFrame: %v", err)
	}
	if frame.Frame != 130 || frame.Count != 2 || len(frame.Visible) != 2 {
		t.Fatalf("ComposeFrame = %+v, want two visible cues at frame 130", frame)
	}
	if frame.Visible[0].CueID != "c-high" || frame.Visible[1].CueID != "c-top" {
		t.Fatalf("ComposeFrame visible = %+v, want c-high on layer 0 and c-top on layer 1", frame.Visible)
	}
	if frame.Changed != 2 {
		t.Fatalf("ComposeFrame changed = %d, want 2", frame.Changed)
	}
	if frame.Compared <= 0 || frame.Compared > 512 {
		t.Fatalf("ComposeFrame compared %d records, want 1..512", frame.Compared)
	}
	if playhead := c.Playhead(); playhead != 0 {
		t.Fatalf("Playhead() = %d, want composition to leave it at 0", playhead)
	}

	seek, err := c.Seek(130)
	if err != nil {
		t.Fatalf("Seek: %v", err)
	}
	if seek.Frame != 130 || seek.Count != 2 || c.Playhead() != 130 || c.ActiveCount() != 2 {
		t.Fatalf("Seek = %+v with playhead %d and %d active, want two cues at frame 130", seek, c.Playhead(), c.ActiveCount())
	}
	visible := c.VisibleCues()
	if len(visible) != 2 || visible[0].CueID != "c-high" || visible[1].CueID != "c-top" {
		t.Fatalf("VisibleCues() = %+v, want the composed pair", visible)
	}

	frame, err = c.ComposeFrame(190)
	if err != nil {
		t.Fatalf("ComposeFrame after the high cue ended: %v", err)
	}
	if frame.Count != 1 || frame.Visible[0].CueID != "c-low" {
		t.Fatalf("ComposeFrame at 190 = %+v, want c-low only", frame)
	}
	if playhead := c.Playhead(); playhead != 130 {
		t.Fatalf("Playhead() = %d, want 130", playhead)
	}

	if _, err := c.MuteTrack("muted", false); err != nil {
		t.Fatalf("unmute: %v", err)
	}
	frame, err = c.ComposeFrame(130)
	if err != nil {
		t.Fatalf("ComposeFrame after unmute: %v", err)
	}
	if frame.Count != 2 || frame.Visible[0].CueID != "c-high" || frame.Visible[1].CueID != "c-mute" {
		t.Fatalf("ComposeFrame after unmute = %+v, want c-high and c-mute", frame)
	}
	if stats := c.Stats(); stats.Composes != 3 || stats.Seeks != 1 {
		t.Fatalf("Stats() = %+v, want three compositions and one seek", stats)
	}
}

func TestSeekBackwardRebuildsVisible(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	addTestTrack(t, c, "dialogue", 0, 1)
	addTestCue(t, c, "dialogue", "c1", 100, 200)
	addTestCue(t, c, "dialogue", "c2", 300, 400)

	view, err := c.Seek(350)
	if err != nil {
		t.Fatalf("Seek(350): %v", err)
	}
	if view.Count != 1 || view.Visible[0].CueID != "c2" || c.Playhead() != 350 {
		t.Fatalf("Seek(350) = %+v with playhead %d, want c2", view, c.Playhead())
	}
	view, err = c.Seek(150)
	if err != nil {
		t.Fatalf("Seek(150): %v", err)
	}
	if view.Count != 1 || view.Visible[0].CueID != "c1" || view.Changed != 2 {
		t.Fatalf("Seek(150) = %+v, want c1 rebuilt after a backward seek", view)
	}
	if c.Playhead() != 150 || c.ActiveCount() != 1 {
		t.Fatalf("playhead/active = %d/%d, want 150/1", c.Playhead(), c.ActiveCount())
	}
	view, err = c.Seek(50)
	if err != nil {
		t.Fatalf("Seek(50): %v", err)
	}
	if view.Count != 0 || len(view.Visible) != 0 || c.ActiveCount() != 0 {
		t.Fatalf("Seek(50) = %+v, want nothing visible before the first cue", view)
	}
	view, err = c.Seek(250)
	if err != nil {
		t.Fatalf("Seek(250): %v", err)
	}
	if view.Count != 0 || view.Changed != 0 {
		t.Fatalf("Seek(250) = %+v, want the same empty composition", view)
	}
	if stats := c.Stats(); stats.Seeks != 4 {
		t.Fatalf("Stats() = %+v, want four seeks", stats)
	}
}

func TestTrimCueUpdatesWindowAndRevision(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	addTestTrack(t, c, "dialogue", 0, 1)
	addTestCue(t, c, "dialogue", "c1", 100, 200)

	view, err := c.TrimCue("dialogue", "c1", 120, 180, 1)
	if err != nil {
		t.Fatalf("TrimCue: %v", err)
	}
	if view.StartFrame != 120 || view.EndFrame != 180 || view.Revision != 2 {
		t.Fatalf("TrimCue = %+v, want 120..180 at revision two", view)
	}
	if _, err := c.TrimCue("dialogue", "c1", 130, 170, 1); !errors.Is(err, impl.ErrStaleRevision) {
		t.Fatalf("TrimCue with a stale revision = %v, want ErrStaleRevision", err)
	}
	if stored, ok := c.CueInfo("dialogue", "c1"); !ok || stored.StartFrame != 120 || stored.EndFrame != 180 {
		t.Fatalf("CueInfo after a rejected trim = %+v/%v, want 120..180", stored, ok)
	}
	view, err = c.MoveCue("dialogue", "c1", 50, 2)
	if err != nil {
		t.Fatalf("MoveCue: %v", err)
	}
	if view.StartFrame != 170 || view.EndFrame != 230 || view.Revision != 3 {
		t.Fatalf("MoveCue = %+v, want 170..230 at revision three", view)
	}
	if _, err := c.MoveCue("dialogue", "c1", -1000, 3); !errors.Is(err, impl.ErrFrameOutOfRange) {
		t.Fatalf("MoveCue before frame zero = %v, want ErrFrameOutOfRange", err)
	}
	if _, err := c.TrimCue("dialogue", "c1", 300, 200, 3); !errors.Is(err, impl.ErrFrameOutOfRange) {
		t.Fatalf("TrimCue with a reversed window = %v, want ErrFrameOutOfRange", err)
	}
	if stored, ok := c.CueInfo("dialogue", "c1"); !ok || stored.StartFrame != 170 || stored.Revision != 3 {
		t.Fatalf("CueInfo after rejected edits = %+v/%v, want the revision three window", stored, ok)
	}
	if stats := c.Stats(); stats.Trimmed != 1 || stats.Moved != 1 {
		t.Fatalf("Stats() = %+v, want one trim and one move", stats)
	}
}

func TestAddCueRejectsUnknownTrackAndBadWindow(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	addTestTrack(t, c, "dialogue", 0, 1)
	addTestTrack(t, c, "other", 1, 1)

	if _, err := c.AddCue("ghost", "c1", 10, 20); !errors.Is(err, impl.ErrTrackMissing) {
		t.Fatalf("cue on an unknown track = %v, want ErrTrackMissing", err)
	}
	addTestCue(t, c, "dialogue", "c1", 10, 20)
	if _, err := c.AddCue("dialogue", "c1", 30, 40); !errors.Is(err, impl.ErrCueExists) {
		t.Fatalf("duplicate cue id = %v, want ErrCueExists", err)
	}
	if _, err := c.AddCue("other", "c1", 30, 40); !errors.Is(err, impl.ErrCueExists) {
		t.Fatalf("duplicate cue id on another track = %v, want ErrCueExists", err)
	}
	if _, err := c.AddCue("dialogue", "c2", -1, 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("cue starting before frame zero = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.AddCue("dialogue", "c2", 10, 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero width cue = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.AddCue("dialogue", "c2", 10, 10001); !errors.Is(err, impl.ErrFrameOutOfRange) {
		t.Fatalf("cue past the timeline = %v, want ErrFrameOutOfRange", err)
	}
	if _, err := c.AddCue("dialogue", "c2", 15, 25); !errors.Is(err, impl.ErrCueOverlap) {
		t.Fatalf("overlapping cue = %v, want ErrCueOverlap", err)
	}
	view := addTestCue(t, c, "dialogue", "c2", 20, 30)
	if view.StartFrame != 20 || view.Revision != 1 {
		t.Fatalf("AddCue = %+v, want an adjacent cue at revision one", view)
	}
	cues, err := c.CuesOnTrack("dialogue")
	if err != nil || len(cues) != 2 || cues[0].CueID != "c1" || cues[1].CueID != "c2" {
		t.Fatalf("CuesOnTrack = %+v/%v, want c1 then c2", cues, err)
	}
	if stats := c.Stats(); stats.Cues != 2 || stats.AddedCues != 2 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want two cues and seven rejections", stats)
	}
}

func TestMoveRejectsStaleRevision(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	addTestTrack(t, c, "dialogue", 0, 1)
	addTestCue(t, c, "dialogue", "c1", 100, 200)

	if _, err := c.MoveCue("dialogue", "c1", 10, 2); !errors.Is(err, impl.ErrStaleRevision) {
		t.Fatalf("move at an unknown revision = %v, want ErrStaleRevision", err)
	}
	view, err := c.MoveCue("dialogue", "c1", 10, 1)
	if err != nil {
		t.Fatalf("MoveCue: %v", err)
	}
	if view.StartFrame != 110 || view.EndFrame != 210 || view.Revision != 2 {
		t.Fatalf("MoveCue = %+v, want 110..210 at revision two", view)
	}
	if _, err := c.MoveCue("dialogue", "c1", 10, 1); !errors.Is(err, impl.ErrStaleRevision) {
		t.Fatalf("replaying an old revision = %v, want ErrStaleRevision", err)
	}
	if _, err := c.MoveCue("dialogue", "c1", -1000, 1); !errors.Is(err, impl.ErrStaleRevision) {
		t.Fatalf("stale move that would also leave the timeline = %v, want ErrStaleRevision first", err)
	}
	if _, err := c.MoveCue("dialogue", "c1", -200, 2); !errors.Is(err, impl.ErrFrameOutOfRange) {
		t.Fatalf("move before frame zero = %v, want ErrFrameOutOfRange", err)
	}
	if stored, ok := c.CueInfo("dialogue", "c1"); !ok || stored.StartFrame != 110 || stored.Revision != 2 {
		t.Fatalf("CueInfo after rejected moves = %+v/%v, want the revision two window", stored, ok)
	}
	if _, err := c.MoveCue("dialogue", "ghost", 10, 2); !errors.Is(err, impl.ErrCueMissing) {
		t.Fatalf("move of an unknown cue = %v, want ErrCueMissing", err)
	}
	if _, err := c.MoveCue("ghost", "c1", 10, 2); !errors.Is(err, impl.ErrTrackMissing) {
		t.Fatalf("move on an unknown track = %v, want ErrTrackMissing", err)
	}
	if stats := c.Stats(); stats.Moved != 1 {
		t.Fatalf("Stats() = %+v, want one move", stats)
	}
}

func TestRemoveTrackAndCueRejectBoundaries(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	addTestTrack(t, c, "a", 0, 1)
	addTestTrack(t, c, "b", 1, 1)
	addTestCue(t, c, "a", "c1", 10, 20)

	if _, err := c.RemoveTrack("a"); !errors.Is(err, impl.ErrTrackNotEmpty) {
		t.Fatalf("removing a track that still holds cues = %v, want ErrTrackNotEmpty", err)
	}
	view, err := c.RemoveCue("a", "c1")
	if err != nil {
		t.Fatalf("RemoveCue: %v", err)
	}
	if view.CueID != "c1" || view.StartFrame != 10 {
		t.Fatalf("RemoveCue = %+v, want the removed cue", view)
	}
	if _, err := c.RemoveCue("a", "c1"); !errors.Is(err, impl.ErrCueMissing) {
		t.Fatalf("removing a missing cue = %v, want ErrCueMissing", err)
	}
	if _, err := c.RemoveCue("ghost", "c1"); !errors.Is(err, impl.ErrTrackMissing) {
		t.Fatalf("removing a cue from an unknown track = %v, want ErrTrackMissing", err)
	}
	removed, err := c.RemoveTrack("a")
	if err != nil {
		t.Fatalf("RemoveTrack: %v", err)
	}
	if removed.TrackID != "a" || removed.Cues != 0 {
		t.Fatalf("RemoveTrack = %+v, want the emptied track", removed)
	}
	if _, ok := c.TrackInfo("a"); ok {
		t.Fatal("TrackInfo still reports the removed track")
	}
	if list := c.ListTracks(); len(list) != 1 || list[0].TrackID != "b" {
		t.Fatalf("ListTracks() = %+v, want only track b", list)
	}
	if _, err := c.RemoveTrack("a"); !errors.Is(err, impl.ErrTrackMissing) {
		t.Fatalf("removing an already removed track = %v, want ErrTrackMissing", err)
	}
	if stats := c.Stats(); stats.Tracks != 1 || stats.Cues != 0 || stats.Removed != 2 {
		t.Fatalf("Stats() = %+v, want one track, no cues and two removals", stats)
	}
}

func TestCueOverlapAndVisibleCap(t *testing.T) {
	limits := impl.TimelineLimits{
		MaxTracks:          4,
		MaxLayers:          2,
		MaxCues:            8,
		MaxFrames:          10000,
		MaxVisible:         1,
		MaxComparePerFrame: 64,
	}
	c := impl.NewSubtitleTimelineComposer(limits)
	addTestTrack(t, c, "a", 0, 1)
	addTestTrack(t, c, "b", 1, 2)
	addTestCue(t, c, "a", "c1", 0, 100)
	addTestCue(t, c, "b", "c2", 50, 150)

	if _, err := c.ComposeFrame(60); !errors.Is(err, impl.ErrVisibleCap) {
		t.Fatalf("compose with two layers visible = %v, want ErrVisibleCap", err)
	}
	if c.ActiveCount() != 0 || len(c.VisibleCues()) != 0 {
		t.Fatalf("ActiveCount/VisibleCues = %d/%+v after a rejected compose, want none", c.ActiveCount(), c.VisibleCues())
	}
	if _, err := c.MuteTrack("b", true); err != nil {
		t.Fatalf("MuteTrack: %v", err)
	}
	frame, err := c.ComposeFrame(60)
	if err != nil {
		t.Fatalf("ComposeFrame with one layer visible: %v", err)
	}
	if frame.Count != 1 || frame.Visible[0].CueID != "c1" || c.ActiveCount() != 1 {
		t.Fatalf("ComposeFrame = %+v with %d active, want c1 only", frame, c.ActiveCount())
	}
	if _, err := c.MuteTrack("b", false); err != nil {
		t.Fatalf("unmute: %v", err)
	}
	if _, err := c.ComposeFrame(60); !errors.Is(err, impl.ErrVisibleCap) {
		t.Fatalf("compose after unmute = %v, want ErrVisibleCap", err)
	}
	if c.ActiveCount() != 1 {
		t.Fatalf("ActiveCount() = %d, want the previous composition kept", c.ActiveCount())
	}
	if _, err := c.AddCue("a", "c3", 50, 80); !errors.Is(err, impl.ErrCueOverlap) {
		t.Fatalf("overlapping cue on the same track = %v, want ErrCueOverlap", err)
	}
	view := addTestCue(t, c, "a", "c3", 100, 150)
	if view.StartFrame != 100 {
		t.Fatalf("AddCue = %+v, want the cue starting at the previous end", view)
	}
}

func TestTrackAndCueCaps(t *testing.T) {
	limits := impl.TimelineLimits{
		MaxTracks:          2,
		MaxLayers:          2,
		MaxCues:            3,
		MaxFrames:          1000,
		MaxVisible:         2,
		MaxComparePerFrame: 64,
	}
	c := impl.NewSubtitleTimelineComposer(limits)
	addTestTrack(t, c, "a", 0, 1)
	addTestTrack(t, c, "b", 1, 1)
	if _, err := c.AddTrack("c", 2, 1); !errors.Is(err, impl.ErrLayerCap) {
		t.Fatalf("track on a layer outside the limit = %v, want ErrLayerCap", err)
	}
	if _, err := c.AddTrack("c", 0, 1); !errors.Is(err, impl.ErrTrackCap) {
		t.Fatalf("track over the cap = %v, want ErrTrackCap", err)
	}
	addTestCue(t, c, "a", "c1", 0, 10)
	addTestCue(t, c, "a", "c2", 20, 30)
	addTestCue(t, c, "b", "c3", 40, 50)
	if _, err := c.AddCue("a", "c4", 60, 1001); !errors.Is(err, impl.ErrFrameOutOfRange) {
		t.Fatalf("cue past the timeline = %v, want ErrFrameOutOfRange", err)
	}
	if _, err := c.AddCue("a", "c4", 60, 70); !errors.Is(err, impl.ErrCueCap) {
		t.Fatalf("cue over the cap = %v, want ErrCueCap", err)
	}
	if stats := c.Stats(); stats.Tracks != 2 || stats.Cues != 3 {
		t.Fatalf("Stats() = %+v, want two tracks and three cues", stats)
	}
	if cues, err := c.CuesOnTrack("a"); err != nil || len(cues) != 2 {
		t.Fatalf("CuesOnTrack = %+v/%v, want two cues", cues, err)
	}
}

func TestWideComposeMeetsBudget(t *testing.T) {
	const trackCount = 32
	for _, total := range []int{40000, 80000} {
		maxFrames := total*10 + 10
		limits := impl.TimelineLimits{
			MaxTracks:          trackCount,
			MaxLayers:          trackCount,
			MaxCues:            total,
			MaxFrames:          maxFrames,
			MaxVisible:         trackCount,
			MaxComparePerFrame: 512,
		}
		c := impl.NewSubtitleTimelineComposer(limits)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)

		for track := 0; track < trackCount; track++ {
			addTestTrack(t, c, fmt.Sprintf("track-%02d", track), track, track%8)
		}
		for i := 0; i < total; i++ {
			trackID := fmt.Sprintf("track-%02d", i%trackCount)
			cueID := fmt.Sprintf("cue-%06d", i)
			addTestCue(t, c, trackID, cueID, i*10, i*10+5)
		}

		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
			t.Fatalf("%d cues use %d bytes, want at most 48 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			frame := (i*7919*10 + 3) % maxFrames
			start := time.Now()
			view, err := c.ComposeFrame(frame)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d cues: ComposeFrame(%d): %v", total, frame, err)
			}
			if view.Compared <= 0 || view.Compared > 512 {
				t.Fatalf("%d cues: ComposeFrame compared %d records, want 1..512", total, view.Compared)
			}
			if view.Count > trackCount {
				t.Fatalf("%d cues: ComposeFrame visible %d cues, want at most %d", total, view.Count, trackCount)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 180*time.Microsecond {
			t.Fatalf("%d cues p99 compose = %v, want at most 180us", total, p99)
		}
		if stats := c.Stats(); stats.Cues != total || stats.Tracks != trackCount || stats.Composes != probes {
			t.Fatalf("%d cues: Stats() = %+v, want every cue and track counted", total, stats)
		}
	}
}

func TestExportTimelineRoundTrip(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	addTestTrack(t, c, "dialogue", 0, 2)
	addTestTrack(t, c, "signs", 1, 1)
	addTestCue(t, c, "dialogue", "c1", 100, 200)
	addTestCue(t, c, "dialogue", "c2", 300, 400)
	addTestCue(t, c, "signs", "c3", 100, 500)
	if _, err := c.MuteTrack("signs", true); err != nil {
		t.Fatalf("MuteTrack: %v", err)
	}
	if _, err := c.Seek(150); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	data, err := c.ExportTimeline()
	if err != nil {
		t.Fatalf("ExportTimeline: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportTimeline returned an empty payload")
	}

	target := impl.NewSubtitleTimelineComposer(impl.TimelineLimits{MaxTracks: 1, MaxLayers: 1, MaxCues: 1, MaxFrames: 1, MaxVisible: 1, MaxComparePerFrame: 1})
	if err := target.LoadTimeline(data); err != nil {
		t.Fatalf("LoadTimeline: %v", err)
	}
	if got := target.Limits(); got != timelineLimits() {
		t.Fatalf("Limits after load = %+v, want %+v", got, timelineLimits())
	}
	if frame := target.Playhead(); frame != 150 {
		t.Fatalf("Playhead() = %d, want 150", frame)
	}
	signs, ok := target.TrackInfo("signs")
	if !ok || !signs.Muted || signs.Cues != 1 {
		t.Fatalf("TrackInfo(signs) = %+v/%v, want the muted sign track", signs, ok)
	}
	visible := target.VisibleCues()
	if len(visible) != 1 || visible[0].CueID != "c1" || target.ActiveCount() != 1 {
		t.Fatalf("VisibleCues() = %+v with %d active, want c1", visible, target.ActiveCount())
	}
	back, err := target.Seek(150)
	if err != nil {
		t.Fatalf("Seek after load: %v", err)
	}
	if back.Count != 1 || back.Visible[0].CueID != "c1" {
		t.Fatalf("Seek after load = %+v, want c1", back)
	}
	later, err := target.ComposeFrame(350)
	if err != nil {
		t.Fatalf("ComposeFrame after load: %v", err)
	}
	if later.Count != 1 || later.Visible[0].CueID != "c2" {
		t.Fatalf("ComposeFrame(350) = %+v, want c2", later)
	}
	back, err = target.Seek(120)
	if err != nil {
		t.Fatalf("backward Seek after load: %v", err)
	}
	if back.Count != 1 || back.Visible[0].CueID != "c1" || target.Playhead() != 120 {
		t.Fatalf("backward Seek = %+v with playhead %d, want c1 at 120", back, target.Playhead())
	}
	if cue, ok := target.CueInfo("dialogue", "c1"); !ok || cue.Revision != 1 {
		t.Fatalf("CueInfo after load = %+v/%v, want revision one", cue, ok)
	}
	if stats := target.Stats(); stats.Tracks != 2 || stats.Cues != 3 || stats.Mutes != 1 {
		t.Fatalf("Stats() after load = %+v, want two tracks, three cues and one mute", stats)
	}
}

func TestLoadTimelineRejectsBadPayloadAtomically(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	addTestTrack(t, c, "keep", 0, 1)
	addTestCue(t, c, "keep", "c1", 10, 20)
	baseline := c.Limits()
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-subtitle-timeline"),
		[]byte("{"),
		[]byte(`{"tracks":[],"cues":[]}`),
	}
	for i, payload := range payloads {
		if err := c.LoadTimeline(payload); !errors.Is(err, impl.ErrBadTimeline) {
			t.Fatalf("LoadTimeline(payload %d) = %v, want ErrBadTimeline", i, err)
		}
		if got := c.Limits(); got != baseline {
			t.Fatalf("Limits after rejected payload %d = %+v, want the previous bounds", i, got)
		}
		if track, ok := c.TrackInfo("keep"); !ok || track.Cues != 1 {
			t.Fatalf("TrackInfo after rejected payload %d = %+v/%v, want the untouched track", i, track, ok)
		}
		if cue, ok := c.CueInfo("keep", "c1"); !ok || cue.StartFrame != 10 {
			t.Fatalf("CueInfo after rejected payload %d = %+v/%v, want the untouched cue", i, cue, ok)
		}
		if frame := c.Playhead(); frame != 0 {
			t.Fatalf("Playhead after rejected payload %d = %d, want 0", i, frame)
		}
	}
}

func TestConcurrentDistinctCuesMoveIndependently(t *testing.T) {
	c := impl.NewSubtitleTimelineComposer(timelineLimits())
	addTestTrack(t, c, "dialogue", 0, 1)
	const writers = 8
	ids := make([]string, writers)
	for i := 0; i < writers; i++ {
		ids[i] = fmt.Sprintf("c%d", i)
		addTestCue(t, c, "dialogue", ids[i], i*100, i*100+50)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = c.MoveCue("dialogue", ids[n], 5, 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: MoveCue: %v", i, err)
		}
	}
	for i, id := range ids {
		cue, ok := c.CueInfo("dialogue", id)
		if !ok || cue.StartFrame != i*100+5 || cue.EndFrame != i*100+55 || cue.Revision != 2 {
			t.Fatalf("CueInfo(%q) = %+v/%v, want the window shifted by five at revision two", id, cue, ok)
		}
	}
	if stats := c.Stats(); stats.Cues != writers || stats.Moved != writers {
		t.Fatalf("Stats() = %+v, want %d cues and %d moves", stats, writers, writers)
	}
}

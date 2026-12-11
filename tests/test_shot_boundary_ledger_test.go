package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-scene-cut-detect"
)

func testCutLimits() impl.CutLimits {
	return impl.CutLimits{
		MaxStreams:           6,
		MaxBoundaries:        8,
		EvidenceFrames:       8,
		DefaultLowPPM:        30000,
		DefaultHighPPM:       150000,
		DefaultRevokeGrace:   12,
		MaxComparePerObserve: 64,
	}
}

func openTestStream(t *testing.T, l *impl.ShotLedger, id string, anchorFrame int64) impl.StreamView {
	t.Helper()
	view, err := l.OpenStream(id, anchorFrame)
	if err != nil {
		t.Fatalf("OpenStream(%q,%d) failed: %v", id, anchorFrame, err)
	}
	return view
}

func observeTestFrame(t *testing.T, l *impl.ShotLedger, id string, frame int64, lumaPPM, chromaPPM int, epoch uint64) impl.ObserveView {
	t.Helper()
	view, err := l.ObserveFrame(id, frame, lumaPPM, chromaPPM, epoch)
	if err != nil {
		t.Fatalf("ObserveFrame(%q,%d,%d,%d,%d) failed: %v", id, frame, lumaPPM, chromaPPM, epoch, err)
	}
	return view
}

func confirmTestCut(t *testing.T, l *impl.ShotLedger, id string, frame int64) impl.BoundaryView {
	t.Helper()
	view, err := l.ConfirmCut(id, frame)
	if err != nil {
		t.Fatalf("ConfirmCut(%q,%d) failed: %v", id, frame, err)
	}
	return view
}

func TestApplyLimitsAdoptsCutBounds(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	want := impl.CutLimits{
		MaxStreams:           8,
		MaxBoundaries:        16,
		EvidenceFrames:       12,
		DefaultLowPPM:        32000,
		DefaultHighPPM:       160000,
		DefaultRevokeGrace:   20,
		MaxComparePerObserve: 128,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	bad := want
	bad.EvidenceFrames = 0
	if err := l.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with zero evidence frames = %v, want ErrInvalidArgument", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous bounds %+v", got, want)
	}
	if stats := l.Stats(); stats.Streams != 0 || stats.Observes != 0 || stats.Confirms != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
}

func TestOpenStreamReportsAnchor(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	stream := openTestStream(t, l, "cam-a", 0)
	if stream.StreamID != "cam-a" || stream.Epoch != 1 || stream.AnchorFrame != 0 {
		t.Fatalf("OpenStream = %+v, want cam-a at epoch one anchored at frame zero", stream)
	}
	if stream.Observed != 0 || stream.Boundaries != 0 || stream.Sealed {
		t.Fatalf("OpenStream = %+v, want an empty open stream", stream)
	}
	if stream.LowPPM != testCutLimits().DefaultLowPPM || stream.HighPPM != testCutLimits().DefaultHighPPM {
		t.Fatalf("OpenStream = %+v, want the configured hysteresis planes", stream)
	}
	if stream.RevokeGrace != testCutLimits().DefaultRevokeGrace {
		t.Fatalf("OpenStream grace = %d, want %d", stream.RevokeGrace, testCutLimits().DefaultRevokeGrace)
	}
	stored, ok := l.StreamInfo("cam-a")
	if !ok || stored != stream {
		t.Fatalf("StreamInfo = %+v/%v, want the opened stream", stored, ok)
	}
	list := l.ListStreams()
	if len(list) != 1 || list[0] != stream {
		t.Fatalf("ListStreams() = %+v, want the opened stream", list)
	}
	if observed := l.ObservedFrames("cam-a"); observed != 0 {
		t.Fatalf("ObservedFrames() = %d, want 0", observed)
	}
}

func TestOpenStreamRejectsDuplicateAndBadAnchor(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	if _, err := l.OpenStream("", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("OpenStream with an empty id = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.OpenStream("cam-a", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("OpenStream with a negative anchor = %v, want ErrInvalidArgument", err)
	}
	openTestStream(t, l, "cam-a", 0)
	if _, err := l.OpenStream("cam-a", 0); !errors.Is(err, impl.ErrStreamExists) {
		t.Fatalf("duplicate OpenStream = %v, want ErrStreamExists", err)
	}
	if err := l.CloseStream("ghost"); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("CloseStream for an unknown stream = %v, want ErrStreamMissing", err)
	}
	if list := l.ListStreams(); len(list) != 1 {
		t.Fatalf("ListStreams() = %+v, want only the original stream", list)
	}
}

func TestObserveFrameBuildsCandidate(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	openTestStream(t, l, "cam-a", 0)
	view := observeTestFrame(t, l, "cam-a", 10, 40000, 35000, 1)
	if view.StreamID != "cam-a" || view.Frame != 10 || view.LumaPPM != 40000 || view.ChromaPPM != 35000 {
		t.Fatalf("ObserveFrame = %+v, want the frame difference echoed back", view)
	}
	if !view.Candidate || view.Confirmed || view.Boundary != -1 || view.Votes != 2 {
		t.Fatalf("ObserveFrame = %+v, want a two-plane candidate without a boundary", view)
	}
	if view.Compared <= 0 || view.Compared > testCutLimits().MaxComparePerObserve {
		t.Fatalf("ObserveFrame compared %d evidence rows, want 1..%d", view.Compared, testCutLimits().MaxComparePerObserve)
	}
	stream, ok := l.StreamInfo("cam-a")
	if !ok || stream.Observed != 1 || stream.Boundaries != 0 {
		t.Fatalf("StreamInfo = %+v/%v, want one observation and no boundary", stream, ok)
	}
	if stats := l.Stats(); stats.Candidates != 1 || stats.Confirms != 0 {
		t.Fatalf("Stats() = %+v, want one candidate", stats)
	}
}

func TestCandidateVotesConfirmCut(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	openTestStream(t, l, "cam-a", 0)
	first := observeTestFrame(t, l, "cam-a", 10, 40000, 35000, 1)
	if !first.Candidate || first.Confirmed {
		t.Fatalf("first ObserveFrame = %+v, want an unconfirmed candidate", first)
	}
	second := observeTestFrame(t, l, "cam-a", 11, 42000, 36000, 1)
	if !second.Candidate || !second.Confirmed || second.Boundary != 0 || second.Votes != 2 {
		t.Fatalf("second ObserveFrame = %+v, want the second candidate to confirm the cut", second)
	}
	boundary, ok := l.BoundaryAt("cam-a", 0)
	if !ok || boundary.Frame != 11 || boundary.LumaPPM != 42000 || boundary.ChromaPPM != 36000 {
		t.Fatalf("BoundaryAt(0) = %+v/%v, want the confirmed frame 11", boundary, ok)
	}
	if boundary.State != impl.BoundaryConfirmed || boundary.Votes != 2 || boundary.Epoch != 1 {
		t.Fatalf("BoundaryAt(0) = %+v, want a confirmed two-vote boundary", boundary)
	}
	stream, ok := l.StreamInfo("cam-a")
	if !ok || stream.Observed != 2 || stream.Boundaries != 1 {
		t.Fatalf("StreamInfo = %+v/%v, want two observations and one boundary", stream, ok)
	}
	if stats := l.Stats(); stats.Confirms != 1 {
		t.Fatalf("Stats() = %+v, want one confirmation", stats)
	}
}

func TestAnchorKeyframeMovesBoundary(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	openTestStream(t, l, "cam-a", 0)
	hard := observeTestFrame(t, l, "cam-a", 10, 200000, 50000, 1)
	if !hard.Confirmed || hard.Boundary != 0 {
		t.Fatalf("hard ObserveFrame = %+v, want a confirmed boundary", hard)
	}
	observeTestFrame(t, l, "cam-a", 12, 1000, 1000, 1)
	if _, err := l.AnchorKeyframe("cam-a", 10, 30); !errors.Is(err, impl.ErrBoundaryNotAdjacent) {
		t.Fatalf("AnchorKeyframe beyond the observed frames = %v, want ErrBoundaryNotAdjacent", err)
	}
	if _, err := l.AnchorKeyframe("cam-a", 999, 10); !errors.Is(err, impl.ErrBoundaryMissing) {
		t.Fatalf("AnchorKeyframe for an unknown boundary = %v, want ErrBoundaryMissing", err)
	}
	anchored, err := l.AnchorKeyframe("cam-a", 10, 12)
	if err != nil {
		t.Fatalf("AnchorKeyframe failed: %v", err)
	}
	if anchored.Frame != 12 || anchored.State != impl.BoundaryAnchored || anchored.Index != 0 {
		t.Fatalf("AnchorKeyframe = %+v, want the boundary moved to keyframe 12", anchored)
	}
	stored, ok := l.BoundaryAt("cam-a", 0)
	if !ok || stored.Frame != 12 || stored.State != impl.BoundaryAnchored {
		t.Fatalf("BoundaryAt(0) = %+v/%v, want the anchored boundary", stored, ok)
	}
	if stats := l.Stats(); stats.Anchors != 1 {
		t.Fatalf("Stats() = %+v, want one anchor", stats)
	}
}

func TestRevokeCutRestoresShotRange(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	openTestStream(t, l, "cam-a", 0)
	confirmTestCut(t, l, "cam-a", 10)
	observeTestFrame(t, l, "cam-a", 14, 1000, 1000, 1)
	revoked, err := l.RevokeCut("cam-a", 10)
	if err != nil {
		t.Fatalf("RevokeCut failed: %v", err)
	}
	if revoked.Frame != 10 || revoked.State != impl.BoundaryRevoked {
		t.Fatalf("RevokeCut = %+v, want the frame 10 boundary revoked", revoked)
	}
	if list, err := l.Boundaries("cam-a"); err != nil || len(list) != 0 {
		t.Fatalf("Boundaries = %+v/%v, want no live boundary", list, err)
	}
	current, ok := l.CurrentShot("cam-a")
	if !ok || current.StartFrame != 0 || current.EndFrame != 14 || current.Closed {
		t.Fatalf("CurrentShot = %+v/%v, want the anchor to frame 14 as one open shot", current, ok)
	}
	if _, err := l.RevokeCut("cam-a", 10); !errors.Is(err, impl.ErrBoundaryMissing) {
		t.Fatalf("second RevokeCut = %v, want ErrBoundaryMissing", err)
	}
	if stats := l.Stats(); stats.Revokes != 1 {
		t.Fatalf("Stats() = %+v, want one revoke", stats)
	}
}

func TestMergeShotsFoldsBoundary(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	openTestStream(t, l, "cam-a", 0)
	observeTestFrame(t, l, "cam-a", 10, 200000, 50000, 1)
	observeTestFrame(t, l, "cam-a", 20, 200000, 50000, 1)
	observeTestFrame(t, l, "cam-a", 25, 1000, 1000, 1)
	stream, err := l.MergeShots("cam-a", 0)
	if err != nil {
		t.Fatalf("MergeShots failed: %v", err)
	}
	if stream.Boundaries != 1 {
		t.Fatalf("MergeShots = %+v, want one boundary left", stream)
	}
	list, err := l.Boundaries("cam-a")
	if err != nil || len(list) != 1 || list[0].Frame != 20 {
		t.Fatalf("Boundaries = %+v/%v, want only the frame 20 boundary", list, err)
	}
	first, ok := l.ShotRange("cam-a", 0)
	if !ok || first.StartFrame != 0 || first.EndFrame != 20 || !first.Closed {
		t.Fatalf("ShotRange(0) = %+v/%v, want the merged shot ending at 20", first, ok)
	}
	second, ok := l.ShotRange("cam-a", 1)
	if !ok || second.StartFrame != 20 || second.EndFrame != 25 || second.Closed {
		t.Fatalf("ShotRange(1) = %+v/%v, want the open shot from 20 to 25", second, ok)
	}
	if _, err := l.MergeShots("cam-a", 5); !errors.Is(err, impl.ErrBoundaryMissing) {
		t.Fatalf("MergeShots with an unknown index = %v, want ErrBoundaryMissing", err)
	}
	if stats := l.Stats(); stats.Merges != 1 {
		t.Fatalf("Stats() = %+v, want one merge", stats)
	}
}

func TestSealShotRejectsLaterObservation(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	openTestStream(t, l, "cam-a", 0)
	stream, err := l.SealShot("cam-a")
	if err != nil {
		t.Fatalf("SealShot failed: %v", err)
	}
	if !stream.Sealed {
		t.Fatalf("SealShot = %+v, want the stream sealed", stream)
	}
	if _, err := l.ObserveFrame("cam-a", 10, 200000, 50000, 1); !errors.Is(err, impl.ErrShotSealed) {
		t.Fatalf("ObserveFrame after sealing = %v, want ErrShotSealed", err)
	}
	if _, err := l.ConfirmCut("cam-a", 20); !errors.Is(err, impl.ErrShotSealed) {
		t.Fatalf("ConfirmCut after sealing = %v, want ErrShotSealed", err)
	}
	if list, err := l.Boundaries("cam-a"); err != nil || len(list) != 0 {
		t.Fatalf("Boundaries = %+v/%v, want no boundary after the rejected writes", list, err)
	}
	if stats := l.Stats(); stats.Seals != 1 {
		t.Fatalf("Stats() = %+v, want one seal", stats)
	}
}

func TestObserveRejectsStaleEpochAndBackwardFrame(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	openTestStream(t, l, "cam-a", 0)
	observeTestFrame(t, l, "cam-a", 10, 40000, 35000, 1)
	if _, err := l.ObserveFrame("cam-a", 11, 40000, 35000, 2); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("ObserveFrame under a stale epoch = %v, want ErrEpochStale", err)
	}
	if _, err := l.ObserveFrame("cam-a", 10, 40000, 35000, 1); !errors.Is(err, impl.ErrFrameBehind) {
		t.Fatalf("ObserveFrame at the last frame = %v, want ErrFrameBehind", err)
	}
	if _, err := l.ObserveFrame("cam-a", 9, 40000, 35000, 1); !errors.Is(err, impl.ErrFrameBehind) {
		t.Fatalf("ObserveFrame before the last frame = %v, want ErrFrameBehind", err)
	}
	if observed := l.ObservedFrames("cam-a"); observed != 1 {
		t.Fatalf("ObservedFrames() = %d, want 1", observed)
	}
	if stats := l.Stats(); stats.Observes != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one observation and three rejections", stats)
	}
}

func TestHysteresisRangeRejected(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	openTestStream(t, l, "cam-a", 0)
	if _, err := l.SetHysteresis("cam-a", 50000, 40000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetHysteresis with high below low = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.SetHysteresis("cam-a", 0, 100000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetHysteresis with a zero low plane = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.SetHysteresis("cam-a", 40000, 2000000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetHysteresis above one million ppm = %v, want ErrInvalidArgument", err)
	}
	low, high, ok := l.Hysteresis("cam-a")
	if !ok || low != testCutLimits().DefaultLowPPM || high != testCutLimits().DefaultHighPPM {
		t.Fatalf("Hysteresis = %d/%d/%v, want the defaults after rejected updates", low, high, ok)
	}
	stream, err := l.SetHysteresis("cam-a", 40000, 50000)
	if err != nil {
		t.Fatalf("SetHysteresis failed: %v", err)
	}
	if stream.LowPPM != 40000 || stream.HighPPM != 50000 {
		t.Fatalf("SetHysteresis = %+v, want the new planes", stream)
	}
	low, high, ok = l.Hysteresis("cam-a")
	if !ok || low != 40000 || high != 50000 {
		t.Fatalf("Hysteresis = %d/%d/%v, want 40000/50000", low, high, ok)
	}
}

func TestStreamCapacityRejectsOpen(t *testing.T) {
	cfg := testCutLimits()
	cfg.MaxStreams = 2
	l := impl.NewShotLedger(cfg)
	openTestStream(t, l, "cam-a", 0)
	openTestStream(t, l, "cam-b", 0)
	if _, err := l.OpenStream("cam-c", 0); !errors.Is(err, impl.ErrStreamCap) {
		t.Fatalf("OpenStream over the stream cap = %v, want ErrStreamCap", err)
	}
	if list := l.ListStreams(); len(list) != 2 {
		t.Fatalf("ListStreams() = %+v, want two streams", list)
	}
	if stats := l.Stats(); stats.Streams != 2 {
		t.Fatalf("Stats() = %+v, want two streams", stats)
	}
}

func TestBoundaryCapacityRejectsCut(t *testing.T) {
	cfg := testCutLimits()
	cfg.MaxBoundaries = 1
	l := impl.NewShotLedger(cfg)
	openTestStream(t, l, "cam-a", 0)
	confirmTestCut(t, l, "cam-a", 10)
	if _, err := l.ConfirmCut("cam-a", 20); !errors.Is(err, impl.ErrBoundaryCap) {
		t.Fatalf("ConfirmCut over the boundary cap = %v, want ErrBoundaryCap", err)
	}
	if _, err := l.ObserveFrame("cam-a", 30, 200000, 50000, 1); !errors.Is(err, impl.ErrBoundaryCap) {
		t.Fatalf("ObserveFrame confirming over the boundary cap = %v, want ErrBoundaryCap", err)
	}
	list, err := l.Boundaries("cam-a")
	if err != nil || len(list) != 1 || list[0].Frame != 10 {
		t.Fatalf("Boundaries = %+v/%v, want the single original boundary", list, err)
	}
}

func TestExportTimelineRestoresEvidence(t *testing.T) {
	l := impl.NewShotLedger(testCutLimits())
	openTestStream(t, l, "cam-a", 0)
	observeTestFrame(t, l, "cam-a", 10, 40000, 35000, 1)
	observeTestFrame(t, l, "cam-a", 11, 42000, 36000, 1)
	if _, err := l.SetHysteresis("cam-a", 35000, 180000); err != nil {
		t.Fatalf("SetHysteresis failed: %v", err)
	}
	if _, err := l.SetRevokeGrace("cam-a", 20); err != nil {
		t.Fatalf("SetRevokeGrace failed: %v", err)
	}
	data, err := l.ExportTimeline()
	if err != nil {
		t.Fatalf("ExportTimeline failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportTimeline returned an empty payload")
	}
	target := impl.NewShotLedger(impl.CutLimits{MaxStreams: 1, MaxBoundaries: 1, EvidenceFrames: 1, DefaultLowPPM: 1, DefaultHighPPM: 2, DefaultRevokeGrace: 0, MaxComparePerObserve: 1})
	if err := target.LoadTimeline(data); err != nil {
		t.Fatalf("LoadTimeline failed: %v", err)
	}
	if got := target.Limits(); got != testCutLimits() {
		t.Fatalf("Limits() after load = %+v, want %+v", got, testCutLimits())
	}
	stream, ok := target.StreamInfo("cam-a")
	if !ok || stream.Epoch != 1 || stream.AnchorFrame != 0 || stream.Observed != 2 || stream.Boundaries != 1 {
		t.Fatalf("StreamInfo after load = %+v/%v, want the exported stream", stream, ok)
	}
	if stream.LowPPM != 35000 || stream.HighPPM != 180000 || stream.RevokeGrace != 20 {
		t.Fatalf("StreamInfo after load = %+v, want the exported planes and grace", stream)
	}
	boundary, ok := target.BoundaryAt("cam-a", 0)
	if !ok || boundary.Frame != 11 || boundary.State != impl.BoundaryConfirmed {
		t.Fatalf("BoundaryAt(0) after load = %+v/%v, want the frame 11 boundary", boundary, ok)
	}
	first := observeTestFrame(t, target, "cam-a", 12, 40000, 35000, 1)
	if !first.Candidate || first.Confirmed {
		t.Fatalf("first continued ObserveFrame = %+v, want a single new candidate", first)
	}
	second := observeTestFrame(t, target, "cam-a", 13, 41000, 36000, 1)
	if !second.Confirmed || second.Boundary != 1 {
		t.Fatalf("second continued ObserveFrame = %+v, want the preserved evidence to confirm frame 13", second)
	}
	if list, err := target.Boundaries("cam-a"); err != nil || len(list) != 2 || list[1].Frame != 13 {
		t.Fatalf("Boundaries after load = %+v/%v, want the continued boundary at frame 13", list, err)
	}

	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-shot-timeline"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := target.LoadTimeline(payload); !errors.Is(err, impl.ErrBadTimeline) {
			t.Fatalf("LoadTimeline(payload %d) = %v, want ErrBadTimeline", i, err)
		}
		stream, ok := target.StreamInfo("cam-a")
		if !ok || stream.Observed != 4 || stream.Boundaries != 2 {
			t.Fatalf("StreamInfo after rejected payload %d = %+v/%v, want the untouched stream", i, stream, ok)
		}
	}
	if stats := target.Stats(); stats.Observes != 4 || stats.Confirms != 2 {
		t.Fatalf("Stats() after load = %+v, want four observations and two confirmations", stats)
	}
}

func TestConcurrentObserveSeparateStreams(t *testing.T) {
	cfg := testCutLimits()
	cfg.MaxStreams = 8
	l := impl.NewShotLedger(cfg)
	streams := []string{"cam-a", "cam-b", "cam-c", "cam-d"}
	for _, stream := range streams {
		openTestStream(t, l, stream, 0)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(streams))
	for i, stream := range streams {
		wg.Add(1)
		go func(index int, id string) {
			defer wg.Done()
			_, errs[index] = l.ObserveFrame(id, 10, 200000, 50000, 1)
		}(i, stream)
	}
	wg.Wait()
	for i, stream := range streams {
		if errs[i] != nil {
			t.Fatalf("ObserveFrame(%q) failed: %v", stream, errs[i])
		}
		view, ok := l.StreamInfo(stream)
		if !ok || view.Observed != 1 || view.Boundaries != 1 {
			t.Fatalf("StreamInfo(%q) = %+v/%v, want one observation and one boundary", stream, view, ok)
		}
	}
	if stats := l.Stats(); stats.Observes != int64(len(streams)) || stats.Confirms != int64(len(streams)) {
		t.Fatalf("Stats() = %+v, want %d observations and confirmations", stats, len(streams))
	}
}

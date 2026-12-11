package task

import (
	"errors"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-game-frame-reorder-buffer"
)

func testFrameLimits() impl.FrameLimits {
	return impl.FrameLimits{
		MaxFrames:           8,
		MaxSlicesPerFrame:   4,
		MaxPendingFrames:    4,
		MaxComparePerAttach: 24,
	}
}

func openTestFrame(t *testing.T, a *impl.SliceFrameAssembler, frame uint64, slices int) impl.FrameView {
	t.Helper()
	view, err := a.OpenFrame(frame, slices)
	if err != nil {
		t.Fatalf("OpenFrame(%d,%d): %v", frame, slices, err)
	}
	return view
}

func attachTestSlice(t *testing.T, a *impl.SliceFrameAssembler, frame uint64, index, ptsMs int, generation uint64) impl.SliceView {
	t.Helper()
	slice, err := a.AttachSlice(frame, index, ptsMs, generation)
	if err != nil {
		t.Fatalf("AttachSlice(%d,%d,%d,%d): %v", frame, index, ptsMs, generation, err)
	}
	return slice
}

func completeTestFrame(t *testing.T, a *impl.SliceFrameAssembler, frame uint64, slices int) impl.FrameView {
	t.Helper()
	openTestFrame(t, a, frame, slices)
	for i := 0; i < slices; i++ {
		attachTestSlice(t, a, frame, i, i*10, 1)
	}
	view, err := a.SealFrame(frame)
	if err != nil {
		t.Fatalf("SealFrame(%d): %v", frame, err)
	}
	return view
}

func TestApplyLimitsAdoptsAssemblyBudget(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	want := impl.FrameLimits{
		MaxFrames:           16,
		MaxSlicesPerFrame:   8,
		MaxPendingFrames:    6,
		MaxComparePerAttach: 32,
	}
	if err := a.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := a.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := a.Stats(); stats.Frames != 0 || stats.Slices != 0 || stats.Presents != 0 {
		t.Fatalf("Stats() = %+v, want an empty assembler", stats)
	}
	if watermark := a.Watermark(); watermark != 0 {
		t.Fatalf("Watermark() = %d, want 0", watermark)
	}
	if generation := a.Generation(); generation != 1 {
		t.Fatalf("Generation() = %d, want 1", generation)
	}
	if _, ok := a.FrameInfo(1); ok {
		t.Fatal("FrameInfo reports an unknown frame")
	}
}

func TestApplyLimitsRejectsInvalidBudget(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	bad := []impl.FrameLimits{
		{MaxFrames: 0, MaxSlicesPerFrame: 1, MaxPendingFrames: 1, MaxComparePerAttach: 1},
		{MaxFrames: 1, MaxSlicesPerFrame: 0, MaxPendingFrames: 1, MaxComparePerAttach: 1},
		{MaxFrames: 1, MaxSlicesPerFrame: 1, MaxPendingFrames: 0, MaxComparePerAttach: 1},
		{MaxFrames: 1, MaxSlicesPerFrame: 1, MaxPendingFrames: 1, MaxComparePerAttach: 0},
	}
	for i, limits := range bad {
		if err := a.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(%d) = %v, want ErrInvalidArgument", i, err)
		}
	}
	if got := a.Limits(); got != testFrameLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds %+v", got, testFrameLimits())
	}
	if generation := a.Generation(); generation != 1 {
		t.Fatalf("Generation() = %d, want the original generation 1", generation)
	}
}

func TestOpenFrameReportsSlicePlan(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	view := openTestFrame(t, a, 5, 3)
	if view.Frame != 5 || view.Generation != 1 || view.Slices != 3 || view.Attached != 0 {
		t.Fatalf("OpenFrame = %+v, want a generation-one frame with three planned slices", view)
	}
	if view.Stage != impl.FrameCollecting {
		t.Fatalf("OpenFrame stage = %q, want %q", view.Stage, impl.FrameCollecting)
	}
	stored, ok := a.FrameInfo(5)
	if !ok || stored != view {
		t.Fatalf("FrameInfo = %+v/%v, want the opened frame", stored, ok)
	}
	if list := a.ListFrames(); len(list) != 1 || list[0].Frame != 5 {
		t.Fatalf("ListFrames() = %+v, want one frame", list)
	}
	if stats := a.Stats(); stats.Frames != 1 || stats.Opens != 1 {
		t.Fatalf("Stats() = %+v, want one opened frame", stats)
	}
}

func TestAttachSliceRecordsSlice(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	openTestFrame(t, a, 5, 3)
	late := attachTestSlice(t, a, 5, 1, 1000, 1)
	if late.Frame != 5 || late.Index != 1 || late.PTSms != 1000 || late.Generation != 1 {
		t.Fatalf("AttachSlice = %+v, want slice 1 of frame 5 at 1000 ms", late)
	}
	if late.Compared < 1 || late.Compared > testFrameLimits().MaxComparePerAttach {
		t.Fatalf("AttachSlice compared %d records, want 1..%d", late.Compared, testFrameLimits().MaxComparePerAttach)
	}
	early := attachTestSlice(t, a, 5, 0, 990, 1)
	if early.Index != 0 || early.PTSms != 990 {
		t.Fatalf("AttachSlice = %+v, want slice 0 of frame 5 at 990 ms", early)
	}
	view, ok := a.FrameInfo(5)
	if !ok || view.Attached != 2 || view.Slices != 3 {
		t.Fatalf("FrameInfo = %+v/%v, want two of three slices attached", view, ok)
	}
	slices, err := a.SlicesOf(5)
	if err != nil || len(slices) != 2 || slices[0].Index != 0 || slices[1].Index != 1 {
		t.Fatalf("SlicesOf = %+v/%v, want slices ordered by index", slices, err)
	}
	if stats := a.Stats(); stats.Slices != 2 || stats.Compares < 2 {
		t.Fatalf("Stats() = %+v, want two slices and at least two compares", stats)
	}
}

func TestSealFrameQueuesCompleteFrame(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	openTestFrame(t, a, 5, 2)
	attachTestSlice(t, a, 5, 0, 100, 1)
	attachTestSlice(t, a, 5, 1, 110, 1)
	sealed, err := a.SealFrame(5)
	if err != nil {
		t.Fatalf("SealFrame: %v", err)
	}
	if sealed.Stage != impl.FrameSealed || sealed.Attached != 2 || sealed.Slices != 2 {
		t.Fatalf("SealFrame = %+v, want a sealed frame with both slices", sealed)
	}
	if _, err := a.AttachSlice(5, 1, 120, 1); !errors.Is(err, impl.ErrFrameState) {
		t.Fatalf("AttachSlice after sealing = %v, want ErrFrameState", err)
	}
	if _, err := a.SealFrame(5); !errors.Is(err, impl.ErrFrameState) {
		t.Fatalf("second SealFrame = %v, want ErrFrameState", err)
	}
	if stats := a.Stats(); stats.Seals != 1 {
		t.Fatalf("Stats() = %+v, want one seal", stats)
	}
}

func TestPromoteAndPresentAdvancesWatermark(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	completeTestFrame(t, a, 6, 1)
	completeTestFrame(t, a, 7, 1)
	first, ok := a.PromoteFrame()
	if !ok || first.Frame != 6 || first.Stage != impl.FrameQueued {
		t.Fatalf("PromoteFrame = %+v/%v, want frame 6 queued", first, ok)
	}
	second, ok := a.PromoteFrame()
	if !ok || second.Frame != 7 || second.Stage != impl.FrameQueued {
		t.Fatalf("second PromoteFrame = %+v/%v, want frame 7 queued", second, ok)
	}
	if third, ok := a.PromoteFrame(); ok {
		t.Fatalf("third PromoteFrame = %+v, want no sealed frame", third)
	}
	presented, err := a.PresentFrame(6)
	if err != nil {
		t.Fatalf("PresentFrame(6): %v", err)
	}
	if presented.Stage != impl.FramePresented || presented.Frame != 6 {
		t.Fatalf("PresentFrame = %+v, want frame 6 presented", presented)
	}
	if watermark := a.Watermark(); watermark != 6 {
		t.Fatalf("Watermark() = %d, want 6", watermark)
	}
	if _, ok := a.FrameInfo(6); ok {
		t.Fatal("FrameInfo reports the retired frame 6")
	}
	if _, err := a.PresentFrame(7); err != nil {
		t.Fatalf("PresentFrame(7): %v", err)
	}
	if watermark := a.Watermark(); watermark != 7 {
		t.Fatalf("Watermark() = %d, want 7", watermark)
	}
	if stats := a.Stats(); stats.Promotes != 2 || stats.Presents != 2 {
		t.Fatalf("Stats() = %+v, want two promotions and two presentations", stats)
	}
}

func TestMissingSlicesAndAbandon(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	openTestFrame(t, a, 9, 3)
	attachTestSlice(t, a, 9, 0, 10, 1)
	attachTestSlice(t, a, 9, 2, 30, 1)
	missing, err := a.MissingSlices(9)
	if err != nil || len(missing) != 1 || missing[0] != 1 {
		t.Fatalf("MissingSlices = %+v/%v, want only slice 1 missing", missing, err)
	}
	abandoned, err := a.AbandonFrame(9)
	if err != nil {
		t.Fatalf("AbandonFrame: %v", err)
	}
	if abandoned.Stage != impl.FrameAbandoned || abandoned.Attached != 2 {
		t.Fatalf("AbandonFrame = %+v, want two slices abandoned", abandoned)
	}
	if _, ok := a.FrameInfo(9); ok {
		t.Fatal("FrameInfo reports the abandoned frame")
	}
	if _, err := a.MissingSlices(9); !errors.Is(err, impl.ErrFrameMissing) {
		t.Fatalf("MissingSlices on an abandoned frame = %v, want ErrFrameMissing", err)
	}
	if stats := a.Stats(); stats.Abandons != 1 || stats.Frames != 0 {
		t.Fatalf("Stats() = %+v, want one abandon and no live frame", stats)
	}
}

func TestOpenFrameRejectsDuplicateAndRetired(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	openTestFrame(t, a, 4, 2)
	if _, err := a.OpenFrame(4, 1); !errors.Is(err, impl.ErrFrameExists) {
		t.Fatalf("duplicate frame = %v, want ErrFrameExists", err)
	}
	completeTestFrame(t, a, 5, 1)
	if _, err := a.PresentFrame(5); err != nil {
		t.Fatalf("PresentFrame: %v", err)
	}
	if _, err := a.OpenFrame(3, 1); !errors.Is(err, impl.ErrFrameRetired) {
		t.Fatalf("frame below the watermark = %v, want ErrFrameRetired", err)
	}
	if _, err := a.OpenFrame(5, 1); !errors.Is(err, impl.ErrFrameRetired) {
		t.Fatalf("frame at the watermark = %v, want ErrFrameRetired", err)
	}
	if view, ok := a.FrameInfo(4); !ok || view.Stage != impl.FrameCollecting {
		t.Fatalf("FrameInfo = %+v/%v, want the original collecting frame", view, ok)
	}
	if stats := a.Stats(); stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three rejections", stats)
	}
}

func TestAttachRejectsBadSlice(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	openTestFrame(t, a, 5, 3)
	if _, err := a.AttachSlice(5, 3, 10, 1); !errors.Is(err, impl.ErrSliceIndex) {
		t.Fatalf("slice index over the plan = %v, want ErrSliceIndex", err)
	}
	if _, err := a.AttachSlice(5, -1, 10, 1); !errors.Is(err, impl.ErrSliceIndex) {
		t.Fatalf("negative slice index = %v, want ErrSliceIndex", err)
	}
	if _, err := a.AttachSlice(5, 0, 10, 2); !errors.Is(err, impl.ErrStaleSlice) {
		t.Fatalf("slice from another generation = %v, want ErrStaleSlice", err)
	}
	attachTestSlice(t, a, 5, 0, 10, 1)
	if _, err := a.AttachSlice(5, 0, 11, 1); !errors.Is(err, impl.ErrSliceRepeated) {
		t.Fatalf("repeated slice index = %v, want ErrSliceRepeated", err)
	}
	if _, err := a.AttachSlice(8, 0, 10, 1); !errors.Is(err, impl.ErrFrameMissing) {
		t.Fatalf("slice for an unknown frame = %v, want ErrFrameMissing", err)
	}
	if view, ok := a.FrameInfo(5); !ok || view.Attached != 1 {
		t.Fatalf("FrameInfo = %+v/%v, want exactly one attached slice", view, ok)
	}
	if stats := a.Stats(); stats.Slices != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one slice and five rejections", stats)
	}
}

func TestSealRejectsIncompleteFrame(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	openTestFrame(t, a, 5, 3)
	attachTestSlice(t, a, 5, 0, 10, 1)
	if _, err := a.SealFrame(5); !errors.Is(err, impl.ErrFrameIncomplete) {
		t.Fatalf("seal with missing slices = %v, want ErrFrameIncomplete", err)
	}
	view, ok := a.FrameInfo(5)
	if !ok || view.Stage != impl.FrameCollecting || view.Attached != 1 {
		t.Fatalf("FrameInfo = %+v/%v, want the collecting frame untouched", view, ok)
	}
	if stats := a.Stats(); stats.Seals != 0 {
		t.Fatalf("Stats() = %+v, want no seal", stats)
	}
	attachTestSlice(t, a, 5, 1, 20, 1)
	attachTestSlice(t, a, 5, 2, 30, 1)
	if _, err := a.SealFrame(5); err != nil {
		t.Fatalf("seal after filling the plan: %v", err)
	}
	if stats := a.Stats(); stats.Seals != 1 {
		t.Fatalf("Stats() = %+v, want one seal", stats)
	}
}

func TestSetGenerationFencesOldSlices(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	openTestFrame(t, a, 7, 2)
	attachTestSlice(t, a, 7, 0, 10, 1)
	swept, err := a.SetGeneration(2)
	if err != nil {
		t.Fatalf("SetGeneration: %v", err)
	}
	if swept != 1 {
		t.Fatalf("SetGeneration = %d, want one frame abandoned", swept)
	}
	if generation := a.Generation(); generation != 2 {
		t.Fatalf("Generation() = %d, want 2", generation)
	}
	if _, ok := a.FrameInfo(7); ok {
		t.Fatal("FrameInfo reports the frame from the old generation")
	}
	if _, err := a.SetGeneration(2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("repeated generation = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.SetGeneration(1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("older generation = %v, want ErrInvalidArgument", err)
	}
	reopened := openTestFrame(t, a, 7, 2)
	if reopened.Generation != 2 {
		t.Fatalf("OpenFrame after the generation change = %+v, want generation 2", reopened)
	}
	if _, err := a.AttachSlice(7, 0, 10, 1); !errors.Is(err, impl.ErrStaleSlice) {
		t.Fatalf("slice from the old generation = %v, want ErrStaleSlice", err)
	}
	if _, err := a.AttachSlice(7, 0, 10, 2); err != nil {
		t.Fatalf("slice from the current generation: %v", err)
	}
	if stats := a.Stats(); stats.Abandons != 1 {
		t.Fatalf("Stats() = %+v, want one abandoned frame", stats)
	}
}

func TestFrameAndSliceCaps(t *testing.T) {
	limits := testFrameLimits()
	limits.MaxFrames = 2
	limits.MaxSlicesPerFrame = 3
	a := impl.NewSliceFrameAssembler(limits)
	openTestFrame(t, a, 1, 2)
	openTestFrame(t, a, 2, 2)
	if _, err := a.OpenFrame(3, 2); !errors.Is(err, impl.ErrFrameCap) {
		t.Fatalf("frame over the cap = %v, want ErrFrameCap", err)
	}
	if stats := a.Stats(); stats.Frames != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two frames and one rejection", stats)
	}

	sliceCapped := impl.NewSliceFrameAssembler(limits)
	openTestFrame(t, sliceCapped, 1, 2)
	openTestFrame(t, sliceCapped, 2, 2)
	if _, err := sliceCapped.OpenFrame(3, 4); !errors.Is(err, impl.ErrSliceCap) {
		t.Fatalf("slice plan over the cap = %v, want ErrSliceCap", err)
	}
	if _, err := sliceCapped.OpenFrame(4, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty slice plan = %v, want ErrInvalidArgument", err)
	}
	if stats := sliceCapped.Stats(); stats.Frames != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two frames and two rejections", stats)
	}
}

func TestPendingQueueCap(t *testing.T) {
	limits := testFrameLimits()
	limits.MaxPendingFrames = 1
	a := impl.NewSliceFrameAssembler(limits)
	completeTestFrame(t, a, 5, 1)
	openTestFrame(t, a, 6, 1)
	attachTestSlice(t, a, 6, 0, 60, 1)
	if _, err := a.SealFrame(6); !errors.Is(err, impl.ErrPendingCap) {
		t.Fatalf("seal over the pending cap = %v, want ErrPendingCap", err)
	}
	if view, ok := a.FrameInfo(6); !ok || view.Stage != impl.FrameCollecting || view.Attached != 1 {
		t.Fatalf("FrameInfo = %+v/%v, want the frame still collecting", view, ok)
	}
	if _, err := a.PresentFrame(5); err != nil {
		t.Fatalf("PresentFrame: %v", err)
	}
	if _, err := a.SealFrame(6); err != nil {
		t.Fatalf("seal after the queue drained: %v", err)
	}
	if stats := a.Stats(); stats.Seals != 2 {
		t.Fatalf("Stats() = %+v, want two seals", stats)
	}
}

func TestFreezeThawRestoresFenceAndQueue(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	completeTestFrame(t, a, 2, 1)
	if _, err := a.PresentFrame(2); err != nil {
		t.Fatalf("PresentFrame: %v", err)
	}
	completeTestFrame(t, a, 7, 2)
	if _, ok := a.PromoteFrame(); !ok {
		t.Fatal("PromoteFrame reports no sealed frame")
	}
	openTestFrame(t, a, 9, 3)
	attachTestSlice(t, a, 9, 1, 910, 1)
	data, err := a.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("FreezeLedger returned an empty payload")
	}

	restored := impl.NewSliceFrameAssembler(testFrameLimits())
	openTestFrame(t, restored, 3, 1)
	if err := restored.ThawLedger(data); err != nil {
		t.Fatalf("ThawLedger: %v", err)
	}
	if _, ok := restored.FrameInfo(3); ok {
		t.Fatal("ThawLedger kept a frame that was not frozen")
	}
	if watermark := restored.Watermark(); watermark != 2 {
		t.Fatalf("Watermark() after thaw = %d, want 2", watermark)
	}
	if generation := restored.Generation(); generation != 1 {
		t.Fatalf("Generation() after thaw = %d, want 1", generation)
	}
	queued, ok := restored.FrameInfo(7)
	if !ok || queued.Stage != impl.FrameQueued || queued.Attached != 2 || queued.Slices != 2 {
		t.Fatalf("FrameInfo(7) after thaw = %+v/%v, want the queued frame", queued, ok)
	}
	collecting, ok := restored.FrameInfo(9)
	if !ok || collecting.Stage != impl.FrameCollecting || collecting.Attached != 1 {
		t.Fatalf("FrameInfo(9) after thaw = %+v/%v, want the partial frame", collecting, ok)
	}
	if stats := restored.Stats(); stats.Frames != 2 || stats.Seals != 2 || stats.Presents != 1 {
		t.Fatalf("Stats() after thaw = %+v, want two frames and the frozen counters", stats)
	}
	if _, err := restored.SetGeneration(1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("generation equal to the restored one = %v, want ErrInvalidArgument", err)
	}
	attachTestSlice(t, restored, 9, 0, 900, 1)
	attachTestSlice(t, restored, 9, 2, 920, 1)
	if _, err := restored.SealFrame(9); err != nil {
		t.Fatalf("SealFrame after thaw: %v", err)
	}
	promoted, ok := restored.PromoteFrame()
	if !ok || promoted.Frame != 9 {
		t.Fatalf("PromoteFrame after thaw = %+v/%v, want frame 9", promoted, ok)
	}
	if _, err := restored.PresentFrame(9); err != nil {
		t.Fatalf("PresentFrame after thaw: %v", err)
	}
	if watermark := restored.Watermark(); watermark != 9 {
		t.Fatalf("Watermark() = %d, want 9", watermark)
	}
}

func TestThawRejectsCorruptLedgerAtomically(t *testing.T) {
	a := impl.NewSliceFrameAssembler(testFrameLimits())
	completeTestFrame(t, a, 4, 2)
	openTestFrame(t, a, 8, 2)
	attachTestSlice(t, a, 8, 0, 800, 1)
	data, err := a.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger: %v", err)
	}
	restored := impl.NewSliceFrameAssembler(testFrameLimits())
	if err := restored.ThawLedger(data); err != nil {
		t.Fatalf("ThawLedger: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{nil, {}, []byte("not-a-frame-ledger"), data[:len(data)/2], corrupt}
	for i, payload := range bad {
		if err := restored.ThawLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("ThawLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		frame, ok := restored.FrameInfo(4)
		if !ok || frame.Stage != impl.FrameSealed || frame.Attached != 2 {
			t.Fatalf("FrameInfo(4) after rejected payload %d = %+v/%v, want the untouched frame", i, frame, ok)
		}
		if _, ok := restored.FrameInfo(8); !ok {
			t.Fatalf("rejected payload %d dropped the partial frame", i)
		}
		if watermark := restored.Watermark(); watermark != 0 {
			t.Fatalf("Watermark() after rejected payload %d = %d, want 0", i, watermark)
		}
	}
}

func TestConcurrentSlicesOnSeparateFrames(t *testing.T) {
	limits := testFrameLimits()
	limits.MaxFrames = 8
	a := impl.NewSliceFrameAssembler(limits)
	frames := []uint64{10, 11, 12, 13}
	for _, frame := range frames {
		openTestFrame(t, a, frame, 2)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(frames)*2)
	for i, frame := range frames {
		for index := 0; index < 2; index++ {
			wg.Add(1)
			go func(slot int, at uint64, sliceIndex int) {
				defer wg.Done()
				_, errs[slot] = a.AttachSlice(at, sliceIndex, sliceIndex*10, 1)
			}(i*2+index, frame, index)
		}
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("slice %d failed: %v", i, err)
		}
	}
	for _, frame := range frames {
		view, ok := a.FrameInfo(frame)
		if !ok || view.Attached != 2 || view.Slices != 2 {
			t.Fatalf("FrameInfo(%d) = %+v/%v, want both slices attached", frame, view, ok)
		}
		slices, err := a.SlicesOf(frame)
		if err != nil || len(slices) != 2 {
			t.Fatalf("SlicesOf(%d) = %+v/%v, want two slices", frame, slices, err)
		}
	}
	if stats := a.Stats(); stats.Slices != 8 || stats.Frames != 4 {
		t.Fatalf("Stats() = %+v, want four frames and eight slices", stats)
	}
}

func TestWideAssemblyMeetsCommitBudget(t *testing.T) {
	const compareBudget = 24
	for _, total := range []int{50000, 100000} {
		limits := impl.FrameLimits{
			MaxFrames:           total,
			MaxSlicesPerFrame:   2,
			MaxPendingFrames:    total,
			MaxComparePerAttach: compareBudget,
		}
		a := impl.NewSliceFrameAssembler(limits)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			frame := uint64(i + 1)
			openTestFrame(t, a, frame, 2)
			attachTestSlice(t, a, frame, 0, i*10, 1)
		}
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 88<<20 {
			t.Fatalf("%d frames use %d bytes, want at most 88 MiB", total, used)
		}

		const probes = 2000
		latencies := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			attached, err := a.AttachSlice(uint64(i+1), 1, 1000+i, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("AttachSlice at %d frames: %v", total, err)
			}
			if attached.Compared <= 0 || attached.Compared > compareBudget {
				t.Fatalf("AttachSlice compared %d records, want 1..%d", attached.Compared, compareBudget)
			}
			latencies = append(latencies, elapsed)
		}
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p99 := latencies[len(latencies)*99/100-1]
		if p99 > 700*time.Microsecond {
			t.Fatalf("%d frames p99 slice commit = %v, want at most 700us", total, p99)
		}
		if stats := a.Stats(); stats.Frames != total {
			t.Fatalf("Stats() = %+v, want %d live frames", stats, total)
		}
	}
}

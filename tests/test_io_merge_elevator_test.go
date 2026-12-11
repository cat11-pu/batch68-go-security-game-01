package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-io-merge-elevator"
)

func testArenaConfig() impl.ArenaConfig {
	return impl.ArenaConfig{
		MaxDisks:       8,
		MaxExtents:     8,
		MaxDirtyBlocks: 512,
		MaxFlushBatch:  4,
		MergeGap:       16,
	}
}

func attachTestDisk(t *testing.T, a *impl.WriteBackArena, diskID string) impl.DiskView {
	t.Helper()
	disk, err := a.AttachDisk(diskID)
	if err != nil {
		t.Fatalf("AttachDisk(%q) failed: %v", diskID, err)
	}
	return disk
}

func stageTestExtent(t *testing.T, a *impl.WriteBackArena, diskID, extentID string, start, blocks int64, op string) impl.StageResult {
	t.Helper()
	result, err := a.Stage(diskID, extentID, start, blocks, op)
	if err != nil {
		t.Fatalf("Stage(%q, %q, %d, %d) failed: %v", diskID, extentID, start, blocks, err)
	}
	return result
}

func TestFreshArenaStartsWithTicketOne(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	if ticket := a.Ticket(); ticket != 1 {
		t.Fatalf("Ticket() = %d, want 1 for a fresh arena", ticket)
	}
	if ids := a.DiskIDs(); len(ids) != 0 {
		t.Fatalf("DiskIDs() = %v, want no disks", ids)
	}
	if stats := a.Stats(); stats.Disks != 0 || stats.Staged != 0 || stats.DirtyBlocks != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if got := a.Limits(); got != testArenaConfig() {
		t.Fatalf("Limits() = %+v, want the constructor bounds", got)
	}
}

func TestApplyLimitsReplacesBounds(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	next := impl.ArenaConfig{
		MaxDisks:       16,
		MaxExtents:     16,
		MaxDirtyBlocks: 4096,
		MaxFlushBatch:  8,
		MergeGap:       64,
	}
	if err := a.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := a.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	cases := []impl.ArenaConfig{
		{MaxDisks: 0, MaxExtents: 8, MaxDirtyBlocks: 512, MaxFlushBatch: 4, MergeGap: 16},
		{MaxDisks: 8, MaxExtents: 0, MaxDirtyBlocks: 512, MaxFlushBatch: 4, MergeGap: 16},
		{MaxDisks: 8, MaxExtents: 8, MaxDirtyBlocks: 0, MaxFlushBatch: 4, MergeGap: 16},
		{MaxDisks: 8, MaxExtents: 8, MaxDirtyBlocks: 512, MaxFlushBatch: 0, MergeGap: 16},
		{MaxDisks: 8, MaxExtents: 8, MaxDirtyBlocks: 512, MaxFlushBatch: 4, MergeGap: -1},
	}
	for i, limits := range cases {
		if err := a.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := a.Limits(); got != testArenaConfig() {
		t.Fatalf("Limits() = %+v, want the original bounds after rejected changes", got)
	}
}

func TestAttachDiskAndStageExtent(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	disk := attachTestDisk(t, a, "disk-1")
	if disk.DiskID != "disk-1" || disk.Extents != 0 || disk.DirtyBlocks != 0 || disk.Watermark != 0 || disk.Epoch != 1 || disk.Pending != 0 {
		t.Fatalf("disk = %+v, want an empty first-epoch disk", disk)
	}
	result := stageTestExtent(t, a, "disk-1", "ext-1", 100, 50, impl.OpRead)
	if result.Coalesced || result.TargetID != "" {
		t.Fatalf("result = %+v, want a fresh unmerged extent", result)
	}
	extent := result.Extent
	if extent.ExtentID != "ext-1" || extent.DiskID != "disk-1" || extent.Start != 100 || extent.Blocks != 50 {
		t.Fatalf("extent = %+v, want a 50-block read at 100", extent)
	}
	if extent.Op != impl.OpRead || extent.State != impl.ExtentStaged || extent.Epoch != 1 || extent.MergedInto != "" {
		t.Fatalf("extent = %+v, want the staged first-epoch state", extent)
	}
	view, ok := a.DiskOf("disk-1")
	if !ok || view.Extents != 1 || view.DirtyBlocks != 50 || view.Watermark != 0 || view.Pending != 0 {
		t.Fatalf("disk view = %+v/%v, want one dirty extent", view, ok)
	}
	if blocks, ok := a.DirtyBlocks("disk-1"); !ok || blocks != 50 {
		t.Fatalf("DirtyBlocks = %d/%v, want 50", blocks, ok)
	}
	if extents := a.DirtyExtents("disk-1"); extents != 1 {
		t.Fatalf("DirtyExtents = %d, want 1", extents)
	}
	if watermark, ok := a.Watermark("disk-1"); !ok || watermark != 0 {
		t.Fatalf("Watermark = %d/%v, want 0", watermark, ok)
	}
	if clean, ok := a.CleanBlocks("disk-1"); !ok || clean != 0 {
		t.Fatalf("CleanBlocks = %d/%v, want 0", clean, ok)
	}
	extents := a.ExtentsOf("disk-1")
	if len(extents) != 1 || extents[0].ExtentID != "ext-1" {
		t.Fatalf("ExtentsOf = %+v, want the single staged extent", extents)
	}
	if stats := a.Stats(); stats.Disks != 1 || stats.Extents != 1 || stats.Dirty != 1 || stats.Staged != 1 || stats.DirtyBlocks != 50 {
		t.Fatalf("stats = %+v, want one staged extent on one disk", stats)
	}
}

func TestStageCoalescesAdjacentSameOpExtents(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	attachTestDisk(t, a, "disk-1")
	first := stageTestExtent(t, a, "disk-1", "ext-1", 100, 100, impl.OpRead)
	if first.Coalesced {
		t.Fatalf("first = %+v, want no coalescing", first)
	}
	second := stageTestExtent(t, a, "disk-1", "ext-2", 180, 60, impl.OpRead)
	if !second.Coalesced || second.TargetID != "ext-1" {
		t.Fatalf("second = %+v, want it coalesced into ext-1", second)
	}
	if second.Extent.ExtentID != "ext-1" || second.Extent.Start != 100 || second.Extent.Blocks != 140 {
		t.Fatalf("coalesced extent = %+v, want the 140-block target", second.Extent)
	}
	absorbed, ok := a.ExtentOf("ext-2")
	if !ok || absorbed.State != impl.ExtentMerged || absorbed.MergedInto != "ext-1" {
		t.Fatalf("absorbed extent = %+v/%v, want it marked merged into ext-1", absorbed, ok)
	}
	if blocks, _ := a.DirtyBlocks("disk-1"); blocks != 140 {
		t.Fatalf("DirtyBlocks = %d, want 140", blocks)
	}
	if extents := a.ExtentsOf("disk-1"); len(extents) != 1 || extents[0].ExtentID != "ext-1" {
		t.Fatalf("ExtentsOf = %+v, want only the coalesced target", extents)
	}
	third := stageTestExtent(t, a, "disk-1", "ext-3", 300, 20, impl.OpRead)
	if third.Coalesced {
		t.Fatalf("third = %+v, want a separate extent across the gap", third)
	}
	if blocks, _ := a.DirtyBlocks("disk-1"); blocks != 160 {
		t.Fatalf("DirtyBlocks = %d, want 160 across two extents", blocks)
	}
	if stats := a.Stats(); stats.Staged != 3 || stats.Coalesced != 1 || stats.Dirty != 2 || stats.Extents != 2 {
		t.Fatalf("stats = %+v, want three stages and one coalescing", stats)
	}
}

func TestSealBarrierAdvancesEpoch(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	attachTestDisk(t, a, "disk-1")
	stageTestExtent(t, a, "disk-1", "ext-1", 100, 100, impl.OpRead)
	stageTestExtent(t, a, "disk-1", "ext-2", 300, 20, impl.OpWrite)
	barrier, err := a.SealBarrier("disk-1")
	if err != nil {
		t.Fatalf("SealBarrier failed: %v", err)
	}
	if barrier.DiskID != "disk-1" || barrier.Epoch != 2 || barrier.Extents != 2 || barrier.Blocks != 120 {
		t.Fatalf("barrier = %+v, want the two dirty extents sealed into epoch 2", barrier)
	}
	view, ok := a.DiskOf("disk-1")
	if !ok || view.Epoch != 2 {
		t.Fatalf("disk = %+v/%v, want epoch 2", view, ok)
	}
	if epoch, ok := a.EpochOf("disk-1"); !ok || epoch != 2 {
		t.Fatalf("EpochOf = %d/%v, want 2", epoch, ok)
	}
	last, ok := a.BarrierOf("disk-1")
	if !ok || last != barrier {
		t.Fatalf("BarrierOf = %+v/%v, want the sealed barrier", last, ok)
	}
	staged := stageTestExtent(t, a, "disk-1", "ext-3", 400, 10, impl.OpRead)
	if staged.Extent.Epoch != 2 {
		t.Fatalf("post-barrier extent = %+v, want epoch 2", staged.Extent)
	}
	if blocks, _ := a.DirtyBlocks("disk-1"); blocks != 130 {
		t.Fatalf("DirtyBlocks = %d, want 130", blocks)
	}
	if stats := a.Stats(); stats.Barriers != 1 {
		t.Fatalf("stats = %+v, want one barrier", stats)
	}
}

func TestFlushDrainsOldestSealedGroupInStartOrder(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	attachTestDisk(t, a, "disk-1")
	stageTestExtent(t, a, "disk-1", "ext-a", 300, 20, impl.OpWrite)
	stageTestExtent(t, a, "disk-1", "ext-b", 100, 30, impl.OpWrite)
	if _, err := a.SealBarrier("disk-1"); err != nil {
		t.Fatalf("SealBarrier failed: %v", err)
	}
	batch, err := a.Flush("disk-1", 2)
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if batch.BatchID == "" || batch.DiskID != "disk-1" || batch.Epoch != 1 {
		t.Fatalf("batch = %+v, want a named first-epoch batch", batch)
	}
	if len(batch.Extents) != 2 || batch.Extents[0].ExtentID != "ext-b" || batch.Extents[1].ExtentID != "ext-a" {
		t.Fatalf("batch extents = %+v, want ext-b then ext-a in start order", batch.Extents)
	}
	if batch.Start != 100 || batch.End != 320 || batch.Blocks != 50 {
		t.Fatalf("batch range = %d..%d/%d, want 100..320 over 50 blocks", batch.Start, batch.End, batch.Blocks)
	}
	dispatched, ok := a.ExtentOf("ext-b")
	if !ok || dispatched.State != impl.ExtentInflight {
		t.Fatalf("ext-b = %+v/%v, want the inflight state", dispatched, ok)
	}
	if blocks, _ := a.DirtyBlocks("disk-1"); blocks != 0 {
		t.Fatalf("DirtyBlocks = %d, want 0 after the flush", blocks)
	}
	if pending := a.PendingBatches("disk-1"); pending != 1 {
		t.Fatalf("PendingBatches = %d, want 1", pending)
	}
	view, ok := a.DiskOf("disk-1")
	if !ok || view.Pending != 1 || view.Watermark != 0 {
		t.Fatalf("disk = %+v/%v, want one pending batch before the ack", view, ok)
	}
	if stats := a.Stats(); stats.Batches != 1 || stats.Inflight != 2 || stats.Dirty != 0 {
		t.Fatalf("stats = %+v, want one batch with two inflight extents", stats)
	}
}

func TestAckFlushMarksCleanAndAdvancesWatermark(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	attachTestDisk(t, a, "disk-1")
	stageTestExtent(t, a, "disk-1", "ext-1", 100, 20, impl.OpRead)
	stageTestExtent(t, a, "disk-1", "ext-2", 300, 30, impl.OpWrite)
	if _, err := a.SealBarrier("disk-1"); err != nil {
		t.Fatalf("SealBarrier failed: %v", err)
	}
	batch, err := a.Flush("disk-1", 2)
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	acked, err := a.AckFlush(batch.BatchID)
	if err != nil {
		t.Fatalf("AckFlush failed: %v", err)
	}
	if len(acked.Extents) != 2 || acked.Blocks != 50 {
		t.Fatalf("acked batch = %+v, want the original two-extent batch", acked)
	}
	clean, ok := a.ExtentOf("ext-1")
	if !ok || clean.State != impl.ExtentClean {
		t.Fatalf("ext-1 = %+v/%v, want the clean state", clean, ok)
	}
	if watermark, _ := a.Watermark("disk-1"); watermark != 330 {
		t.Fatalf("Watermark = %d, want 330", watermark)
	}
	if clean, _ := a.CleanBlocks("disk-1"); clean != 330 {
		t.Fatalf("CleanBlocks = %d, want 330", clean)
	}
	if pending := a.PendingBatches("disk-1"); pending != 0 {
		t.Fatalf("PendingBatches = %d, want 0", pending)
	}
	stageTestExtent(t, a, "disk-1", "ext-3", 500, 10, impl.OpRead)
	if _, err := a.Flush("disk-1", 1); !errors.Is(err, impl.ErrNoSealedGroup) {
		t.Fatalf("flush before a new barrier error = %v, want ErrNoSealedGroup", err)
	}
	barrier, err := a.SealBarrier("disk-1")
	if err != nil {
		t.Fatalf("second SealBarrier failed: %v", err)
	}
	if barrier.Extents != 1 || barrier.Blocks != 10 || barrier.Epoch != 3 {
		t.Fatalf("second barrier = %+v, want the single 10-block extent in epoch 3", barrier)
	}
	tail, err := a.Flush("disk-1", 1)
	if err != nil {
		t.Fatalf("Flush after the second barrier failed: %v", err)
	}
	if len(tail.Extents) != 1 || tail.Extents[0].ExtentID != "ext-3" {
		t.Fatalf("tail batch = %+v, want ext-3", tail.Extents)
	}
	if stats := a.Stats(); stats.Clean != 2 || stats.CleanBlocks != 50 || stats.Batches != 2 {
		t.Fatalf("stats = %+v, want two acked extents and two batches", stats)
	}
}

func TestAttachAndStageRejectInvalidInput(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	if _, err := a.AttachDisk(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty disk error = %v, want ErrInvalidArgument", err)
	}
	attachTestDisk(t, a, "disk-dup")
	if _, err := a.AttachDisk("disk-dup"); !errors.Is(err, impl.ErrDiskExists) {
		t.Fatalf("duplicate disk error = %v, want ErrDiskExists", err)
	}
	if _, err := a.Stage("disk-missing", "ext-x", 0, 10, impl.OpRead); !errors.Is(err, impl.ErrDiskNotFound) {
		t.Fatalf("missing disk error = %v, want ErrDiskNotFound", err)
	}
	if _, err := a.Stage("disk-dup", "", 0, 10, impl.OpRead); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty extent error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.Stage("disk-dup", "ext-neg", -1, 10, impl.OpRead); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative start error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.Stage("disk-dup", "ext-zero", 0, 0, impl.OpRead); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero blocks error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.Stage("disk-dup", "ext-op", 0, 10, "flush"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("bad operation error = %v, want ErrInvalidArgument", err)
	}
	stageTestExtent(t, a, "disk-dup", "ext-1", 0, 10, impl.OpRead)
	if _, err := a.Stage("disk-dup", "ext-1", 100, 10, impl.OpRead); !errors.Is(err, impl.ErrExtentExists) {
		t.Fatalf("duplicate extent error = %v, want ErrExtentExists", err)
	}
	if extents := a.DirtyExtents("disk-dup"); extents != 1 {
		t.Fatalf("DirtyExtents = %d, want 1", extents)
	}
	if stats := a.Stats(); stats.Rejected != 8 {
		t.Fatalf("stats = %+v, want eight rejected operations", stats)
	}
}

func TestStageRejectsOverlappingDifferentOperation(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	attachTestDisk(t, a, "disk-1")
	stageTestExtent(t, a, "disk-1", "ext-1", 100, 100, impl.OpRead)
	if _, err := a.Stage("disk-1", "ext-2", 150, 20, impl.OpWrite); !errors.Is(err, impl.ErrExtentConflict) {
		t.Fatalf("overlapping write error = %v, want ErrExtentConflict", err)
	}
	if blocks, _ := a.DirtyBlocks("disk-1"); blocks != 100 {
		t.Fatalf("DirtyBlocks = %d, want the original 100 blocks", blocks)
	}
	if extents := a.DirtyExtents("disk-1"); extents != 1 {
		t.Fatalf("DirtyExtents = %d, want 1", extents)
	}
	if _, ok := a.ExtentOf("ext-2"); ok {
		t.Fatalf("conflicting extent is visible")
	}
	stageTestExtent(t, a, "disk-1", "ext-3", 400, 10, impl.OpWrite)
	if extents := a.DirtyExtents("disk-1"); extents != 2 {
		t.Fatalf("DirtyExtents = %d, want the separate write extent", extents)
	}
	if stats := a.Stats(); stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejected stage", stats)
	}
}

func TestSealBarrierRejectsEmptyAndRepeatedSeals(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	attachTestDisk(t, a, "disk-1")
	if _, err := a.SealBarrier("disk-missing"); !errors.Is(err, impl.ErrDiskNotFound) {
		t.Fatalf("unknown disk barrier error = %v, want ErrDiskNotFound", err)
	}
	if _, err := a.SealBarrier("disk-1"); !errors.Is(err, impl.ErrEmptyBarrier) {
		t.Fatalf("empty barrier error = %v, want ErrEmptyBarrier", err)
	}
	if _, ok := a.BarrierOf("disk-1"); ok {
		t.Fatalf("empty disk reported a barrier")
	}
	stageTestExtent(t, a, "disk-1", "ext-1", 100, 10, impl.OpRead)
	first, err := a.SealBarrier("disk-1")
	if err != nil {
		t.Fatalf("SealBarrier failed: %v", err)
	}
	if _, err := a.SealBarrier("disk-1"); !errors.Is(err, impl.ErrEmptyBarrier) {
		t.Fatalf("repeated barrier error = %v, want ErrEmptyBarrier", err)
	}
	stageTestExtent(t, a, "disk-1", "ext-2", 300, 10, impl.OpRead)
	second, err := a.SealBarrier("disk-1")
	if err != nil {
		t.Fatalf("second SealBarrier failed: %v", err)
	}
	if second.Epoch != first.Epoch+1 || second.Extents != 1 || second.Blocks != 10 {
		t.Fatalf("second barrier = %+v, want only the newly staged extent", second)
	}
	if last, ok := a.BarrierOf("disk-1"); !ok || last != second {
		t.Fatalf("BarrierOf = %+v/%v, want the latest barrier", last, ok)
	}
}

func TestFlushAndAckRejectInvalidState(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	attachTestDisk(t, a, "disk-1")
	stageTestExtent(t, a, "disk-1", "ext-1", 100, 10, impl.OpRead)
	if _, err := a.Flush("disk-1", 1); !errors.Is(err, impl.ErrNoSealedGroup) {
		t.Fatalf("flush without barrier error = %v, want ErrNoSealedGroup", err)
	}
	if _, err := a.SealBarrier("disk-1"); err != nil {
		t.Fatalf("SealBarrier failed: %v", err)
	}
	if _, err := a.Flush("disk-1", 0); !errors.Is(err, impl.ErrFlushBatch) {
		t.Fatalf("zero batch error = %v, want ErrFlushBatch", err)
	}
	if _, err := a.Flush("disk-1", 5); !errors.Is(err, impl.ErrFlushBatch) {
		t.Fatalf("over batch error = %v, want ErrFlushBatch", err)
	}
	if _, err := a.Flush("disk-missing", 1); !errors.Is(err, impl.ErrDiskNotFound) {
		t.Fatalf("unknown disk flush error = %v, want ErrDiskNotFound", err)
	}
	batch, err := a.Flush("disk-1", 1)
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if _, err := a.AckFlush("batch-missing"); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("unknown batch error = %v, want ErrBatchNotFound", err)
	}
	if _, err := a.AckFlush(batch.BatchID); err != nil {
		t.Fatalf("AckFlush failed: %v", err)
	}
	if _, err := a.AckFlush(batch.BatchID); !errors.Is(err, impl.ErrBatchClosed) {
		t.Fatalf("second ack error = %v, want ErrBatchClosed", err)
	}
}

func TestDropAndDetachRespectExtentState(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	attachTestDisk(t, a, "disk-1")
	stageTestExtent(t, a, "disk-1", "ext-1", 100, 10, impl.OpRead)
	if _, err := a.SealBarrier("disk-1"); err != nil {
		t.Fatalf("SealBarrier failed: %v", err)
	}
	batch, err := a.Flush("disk-1", 1)
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if _, err := a.Drop("ext-1"); !errors.Is(err, impl.ErrExtentInflight) {
		t.Fatalf("drop of an inflight extent error = %v, want ErrExtentInflight", err)
	}
	if _, err := a.AckFlush(batch.BatchID); err != nil {
		t.Fatalf("AckFlush failed: %v", err)
	}
	if _, err := a.Drop("ext-1"); !errors.Is(err, impl.ErrExtentClosed) {
		t.Fatalf("drop of a clean extent error = %v, want ErrExtentClosed", err)
	}
	stageTestExtent(t, a, "disk-1", "ext-2", 300, 10, impl.OpRead)
	stageTestExtent(t, a, "disk-1", "ext-3", 305, 5, impl.OpRead)
	if _, err := a.Drop("ext-3"); !errors.Is(err, impl.ErrExtentMerged) {
		t.Fatalf("drop of a merged extent error = %v, want ErrExtentMerged", err)
	}
	dropped, err := a.Drop("ext-2")
	if err != nil {
		t.Fatalf("Drop failed: %v", err)
	}
	if dropped.State != impl.ExtentDropped {
		t.Fatalf("dropped extent = %+v, want the dropped state", dropped)
	}
	if blocks, _ := a.DirtyBlocks("disk-1"); blocks != 0 {
		t.Fatalf("DirtyBlocks = %d, want 0", blocks)
	}
	if _, err := a.DetachDisk("disk-1"); err != nil {
		t.Fatalf("DetachDisk failed: %v", err)
	}
	if _, err := a.DetachDisk("disk-1"); !errors.Is(err, impl.ErrDiskNotFound) {
		t.Fatalf("second detach error = %v, want ErrDiskNotFound", err)
	}
	attachTestDisk(t, a, "disk-2")
	stageTestExtent(t, a, "disk-2", "ext-4", 0, 10, impl.OpRead)
	if _, err := a.DetachDisk("disk-2"); !errors.Is(err, impl.ErrDiskBusy) {
		t.Fatalf("busy detach error = %v, want ErrDiskBusy", err)
	}
	if _, err := a.Drop("ext-4"); err != nil {
		t.Fatalf("Drop failed: %v", err)
	}
	if _, err := a.DetachDisk("disk-2"); err != nil {
		t.Fatalf("DetachDisk after the drop failed: %v", err)
	}
	if _, err := a.Drop("ext-missing"); !errors.Is(err, impl.ErrExtentNotFound) {
		t.Fatalf("unknown extent error = %v, want ErrExtentNotFound", err)
	}
}

func TestDiskAndExtentCapsEnforced(t *testing.T) {
	cfg := testArenaConfig()
	cfg.MaxDisks = 2
	a := impl.NewWriteBackArena(cfg)
	attachTestDisk(t, a, "disk-1")
	attachTestDisk(t, a, "disk-2")
	if _, err := a.AttachDisk("disk-3"); !errors.Is(err, impl.ErrDiskCap) {
		t.Fatalf("disk over capacity error = %v, want ErrDiskCap", err)
	}
	if ids := a.DiskIDs(); len(ids) != 2 {
		t.Fatalf("DiskIDs = %v, want two disks", ids)
	}
	if _, err := a.DetachDisk("disk-1"); err != nil {
		t.Fatalf("DetachDisk failed: %v", err)
	}
	if _, err := a.AttachDisk("disk-3"); err != nil {
		t.Fatalf("AttachDisk after capacity was released failed: %v", err)
	}

	extentCfg := testArenaConfig()
	extentCfg.MaxExtents = 2
	extentCfg.MergeGap = 0
	b := impl.NewWriteBackArena(extentCfg)
	attachTestDisk(t, b, "disk-1")
	stageTestExtent(t, b, "disk-1", "ext-1", 0, 10, impl.OpRead)
	stageTestExtent(t, b, "disk-1", "ext-2", 100, 10, impl.OpRead)
	if _, err := b.Stage("disk-1", "ext-3", 300, 10, impl.OpRead); !errors.Is(err, impl.ErrExtentCap) {
		t.Fatalf("extent over capacity error = %v, want ErrExtentCap", err)
	}
	if extents := b.DirtyExtents("disk-1"); extents != 2 {
		t.Fatalf("DirtyExtents = %d, want 2", extents)
	}
	if _, err := b.Drop("ext-1"); err != nil {
		t.Fatalf("Drop failed: %v", err)
	}
	if _, err := b.Stage("disk-1", "ext-3", 300, 10, impl.OpRead); err != nil {
		t.Fatalf("Stage after capacity was released failed: %v", err)
	}
}

func TestDirtyBlockBudgetEnforced(t *testing.T) {
	cfg := testArenaConfig()
	cfg.MaxDirtyBlocks = 100
	cfg.MergeGap = 0
	a := impl.NewWriteBackArena(cfg)
	attachTestDisk(t, a, "disk-1")
	stageTestExtent(t, a, "disk-1", "ext-1", 0, 80, impl.OpRead)
	if _, err := a.Stage("disk-1", "ext-2", 200, 30, impl.OpWrite); !errors.Is(err, impl.ErrDirtyBudget) {
		t.Fatalf("dirty over budget error = %v, want ErrDirtyBudget", err)
	}
	if blocks, _ := a.DirtyBlocks("disk-1"); blocks != 80 {
		t.Fatalf("DirtyBlocks = %d, want the original 80 blocks", blocks)
	}
	stageTestExtent(t, a, "disk-1", "ext-3", 210, 20, impl.OpRead)
	if blocks, _ := a.DirtyBlocks("disk-1"); blocks != 100 {
		t.Fatalf("DirtyBlocks = %d, want exactly the 100-block budget", blocks)
	}
	if stats := a.Stats(); stats.DirtyBlocks != 100 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want a full budget and one rejection", stats)
	}
}

func TestExportArenaCarriesBarrierAndOrder(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	attachTestDisk(t, a, "disk-1")
	stageTestExtent(t, a, "disk-1", "ext-1", 100, 20, impl.OpRead)
	stageTestExtent(t, a, "disk-1", "ext-2", 300, 30, impl.OpWrite)
	if _, err := a.SealBarrier("disk-1"); err != nil {
		t.Fatalf("SealBarrier failed: %v", err)
	}
	batch, err := a.Flush("disk-1", 1)
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if _, err := a.AckFlush(batch.BatchID); err != nil {
		t.Fatalf("AckFlush failed: %v", err)
	}
	stageTestExtent(t, a, "disk-1", "ext-3", 400, 10, impl.OpRead)
	data, err := a.ExportArena()
	if err != nil {
		t.Fatalf("ExportArena failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("ExportArena returned an empty payload")
	}
	restored := impl.NewWriteBackArena(testArenaConfig())
	if err := restored.LoadArena(data); err != nil {
		t.Fatalf("LoadArena failed: %v", err)
	}
	disk, ok := restored.DiskOf("disk-1")
	if !ok || disk.Watermark != 120 || disk.Epoch != 2 || disk.Extents != 1 || disk.DirtyBlocks != 10 || disk.Pending != 0 {
		t.Fatalf("restored disk = %+v/%v, want watermark 120 at epoch 2", disk, ok)
	}
	clean, ok := restored.ExtentOf("ext-1")
	if !ok || clean.State != impl.ExtentClean || clean.Start != 100 || clean.Blocks != 20 {
		t.Fatalf("restored ext-1 = %+v/%v, want the clean extent", clean, ok)
	}
	pending, ok := restored.ExtentOf("ext-2")
	if !ok || pending.State != impl.ExtentStaged || pending.Epoch != 1 {
		t.Fatalf("restored ext-2 = %+v/%v, want the staged first-epoch extent", pending, ok)
	}
	if watermark, _ := restored.CleanBlocks("disk-1"); watermark != 120 {
		t.Fatalf("restored CleanBlocks = %d, want 120", watermark)
	}
	last, ok := restored.BatchOf(batch.BatchID)
	if !ok || len(last.Extents) != 1 || last.Extents[0].ExtentID != "ext-1" || last.Blocks != 20 {
		t.Fatalf("restored batch = %+v/%v, want the acked ext-1 batch", last, ok)
	}
	if stats := restored.Stats(); stats.Staged != 3 || stats.Batches != 1 || stats.Barriers != 1 || stats.Clean != 1 || stats.CleanBlocks != 20 {
		t.Fatalf("restored stats = %+v, want the original counters", stats)
	}
	merged := stageTestExtent(t, restored, "disk-1", "ext-4", 410, 5, impl.OpRead)
	if !merged.Coalesced || merged.TargetID != "ext-3" || merged.Extent.Blocks != 15 {
		t.Fatalf("post-load stage = %+v, want coalescing into ext-3", merged)
	}
	barrier, err := restored.SealBarrier("disk-1")
	if err != nil {
		t.Fatalf("SealBarrier after load failed: %v", err)
	}
	if barrier.Epoch != 3 || barrier.Extents != 1 || barrier.Blocks != 15 {
		t.Fatalf("barrier after load = %+v, want the coalesced 15-block epoch 3", barrier)
	}
}

func TestLoadArenaRejectsMalformedPayload(t *testing.T) {
	a := impl.NewWriteBackArena(testArenaConfig())
	attachTestDisk(t, a, "disk-1")
	stageTestExtent(t, a, "disk-1", "ext-1", 100, 10, impl.OpRead)
	data, err := a.ExportArena()
	if err != nil {
		t.Fatalf("ExportArena failed: %v", err)
	}
	if err := a.LoadArena(nil); !errors.Is(err, impl.ErrBadArena) {
		t.Fatalf("nil export error = %v, want ErrBadArena", err)
	}
	if err := a.LoadArena(data[:len(data)/2]); !errors.Is(err, impl.ErrBadArena) {
		t.Fatalf("truncated export error = %v, want ErrBadArena", err)
	}
	if err := a.LoadArena([]byte("{not-an-arena")); !errors.Is(err, impl.ErrBadArena) {
		t.Fatalf("garbage export error = %v, want ErrBadArena", err)
	}
	extent, ok := a.ExtentOf("ext-1")
	if !ok || extent.State != impl.ExtentStaged || extent.Blocks != 10 {
		t.Fatalf("extent after rejected loads = %+v/%v, want the untouched staged extent", extent, ok)
	}
	if blocks, _ := a.DirtyBlocks("disk-1"); blocks != 10 {
		t.Fatalf("DirtyBlocks = %d, want 10", blocks)
	}
	if ids := a.DiskIDs(); len(ids) != 1 {
		t.Fatalf("DiskIDs = %v, want the single original disk", ids)
	}
}

func TestConcurrentStagesOnDistinctDisks(t *testing.T) {
	cfg := testArenaConfig()
	cfg.MaxDisks = 16
	a := impl.NewWriteBackArena(cfg)
	const workers = 8
	for i := 0; i < workers; i++ {
		attachTestDisk(t, a, fmt.Sprintf("disk-c%02d", i))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = a.Stage(fmt.Sprintf("disk-c%02d", i), fmt.Sprintf("ext-c%02d", i), 100, 10, impl.OpRead)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("stage %d failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		disk, ok := a.DiskOf(fmt.Sprintf("disk-c%02d", i))
		if !ok || disk.Extents != 1 || disk.DirtyBlocks != 10 {
			t.Fatalf("disk %d = %+v/%v, want one 10-block extent", i, disk, ok)
		}
		if extents := a.ExtentsOf(fmt.Sprintf("disk-c%02d", i)); len(extents) != 1 {
			t.Fatalf("disk %d extents = %+v, want one", i, extents)
		}
	}
	if stats := a.Stats(); stats.Disks != workers || stats.Dirty != workers || stats.Staged != workers || stats.DirtyBlocks != 80 {
		t.Fatalf("stats = %+v, want %d staged disks", stats, workers)
	}
}

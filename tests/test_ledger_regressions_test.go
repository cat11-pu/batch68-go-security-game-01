package task

import (
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-io-merge-elevator"
)

func regressionConfig() impl.ArenaConfig {
	return impl.ArenaConfig{
		MaxDisks:       4,
		MaxExtents:     64,
		MaxDirtyBlocks: 1 << 20,
		MaxFlushBatch:  8,
		MergeGap:       4,
	}
}

func TestConcurrentDuplicateStageIsAccountedOnce(t *testing.T) {
	a := impl.NewWriteBackArena(regressionConfig())
	attachTestDisk(t, a, "disk")

	start := make(chan struct{})
	results := make([]error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	for i := range results {
		go func(i int) {
			defer wg.Done()
			<-start
			_, results[i] = a.Stage("disk", "same-extent", 100, 10, impl.OpRead)
		}(i)
	}
	close(start)
	wg.Wait()

	successes, duplicates := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrExtentExists):
			duplicates++
		default:
			t.Fatalf("unexpected Stage error: %v", err)
		}
	}
	if successes != 1 || duplicates != 1 {
		t.Fatalf("successes=%d duplicates=%d, want one of each", successes, duplicates)
	}
	disk, _ := a.DiskOf("disk")
	if disk.Extents != 1 || disk.DirtyBlocks != 10 || a.DirtyExtents("disk") != 1 {
		t.Fatalf("disk=%+v dirty extents=%d, want one extent with ten blocks", disk, a.DirtyExtents("disk"))
	}
	stats := a.Stats()
	if stats.Staged != 1 || stats.Dirty != 1 || stats.Extents != 1 || stats.DirtyBlocks != 10 || stats.Rejected != 1 {
		t.Fatalf("stats=%+v, want one stage and one rejection", stats)
	}
}

func TestSealAndStageAreSerializedAcrossEpochs(t *testing.T) {
	a := impl.NewWriteBackArena(regressionConfig())
	attachTestDisk(t, a, "disk")
	stageTestExtent(t, a, "disk", "old", 100, 10, impl.OpRead)

	var barrier impl.Barrier
	var sealErr error
	var staged impl.StageResult
	var stageErr error
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		barrier, sealErr = a.SealBarrier("disk")
	}()
	go func() {
		defer wg.Done()
		<-start
		staged, stageErr = a.Stage("disk", "new", 200, 10, impl.OpRead)
	}()
	close(start)
	wg.Wait()
	if sealErr != nil || stageErr != nil {
		t.Fatalf("seal=%v stage=%v", sealErr, stageErr)
	}
	if barrier.Epoch != 2 {
		t.Fatalf("barrier=%+v, want epoch 2", barrier)
	}
	old, _ := a.ExtentOf("old")
	if old.Epoch != 1 {
		t.Fatalf("old extent epoch=%d, want 1", old.Epoch)
	}
	if staged.Extent.Epoch == 1 {
		if barrier.Extents != 2 || barrier.Blocks != 20 {
			t.Fatalf("pre-seal stage must be sealed: barrier=%+v", barrier)
		}
	} else if staged.Extent.Epoch == 2 {
		if barrier.Extents != 1 || barrier.Blocks != 10 {
			t.Fatalf("post-seal stage must stay in epoch 2: barrier=%+v", barrier)
		}
	} else {
		t.Fatalf("new extent epoch=%d, want 1 or 2", staged.Extent.Epoch)
	}

	batch, err := a.Flush("disk", 8)
	if err != nil {
		t.Fatalf("Flush: %v", err)
	}
	for _, extent := range batch.Extents {
		if extent.Epoch != 1 {
			t.Fatalf("flush batch crossed epochs: %+v", batch)
		}
	}
}

func TestNewerEpochCannotOvertakeOlderWrite(t *testing.T) {
	a := impl.NewWriteBackArena(regressionConfig())
	attachTestDisk(t, a, "disk")
	stageTestExtent(t, a, "disk", "old", 100, 10, impl.OpWrite)
	if _, err := a.SealBarrier("disk"); err != nil {
		t.Fatal(err)
	}
	stageTestExtent(t, a, "disk", "new", 100, 10, impl.OpWrite)

	batch, err := a.Flush("disk", 8)
	if err != nil {
		t.Fatalf("Flush oldest: %v", err)
	}
	if len(batch.Extents) != 1 || batch.Extents[0].ExtentID != "old" {
		t.Fatalf("first batch=%+v, want only old", batch)
	}
	if _, err := a.AckFlush(batch.BatchID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Flush("disk", 8); !errors.Is(err, impl.ErrNoSealedGroup) {
		t.Fatalf("flush of unsealed newer extent error=%v, want ErrNoSealedGroup", err)
	}
	if _, err := a.SealBarrier("disk"); err != nil {
		t.Fatal(err)
	}
	next, err := a.Flush("disk", 8)
	if err != nil || len(next.Extents) != 1 || next.Extents[0].ExtentID != "new" {
		t.Fatalf("second batch=%+v err=%v, want only new", next, err)
	}
}

func TestLateAckDoesNotAdvanceWatermarkPastOlderBatch(t *testing.T) {
	a := impl.NewWriteBackArena(regressionConfig())
	attachTestDisk(t, a, "disk")
	stageTestExtent(t, a, "disk", "left", 10, 10, impl.OpWrite)
	stageTestExtent(t, a, "disk", "right", 100, 10, impl.OpWrite)
	if _, err := a.SealBarrier("disk"); err != nil {
		t.Fatal(err)
	}
	first, err := a.Flush("disk", 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.Flush("disk", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.AckFlush(second.BatchID); err != nil {
		t.Fatal(err)
	}
	if watermark, _ := a.Watermark("disk"); watermark != 0 {
		t.Fatalf("watermark=%d before the older batch settles, want 0", watermark)
	}
	if _, err := a.AckFlush(first.BatchID); err != nil {
		t.Fatal(err)
	}
	if watermark, _ := a.Watermark("disk"); watermark != 110 {
		t.Fatalf("watermark=%d after both batches settle, want 110", watermark)
	}
	if stats := a.Stats(); stats.CleanBlocks != 20 {
		t.Fatalf("stats.CleanBlocks=%d, want 20", stats.CleanBlocks)
	}
}

func TestExportLoadPreservesPendingBatchAndPreventsReflush(t *testing.T) {
	a := impl.NewWriteBackArena(regressionConfig())
	attachTestDisk(t, a, "disk")
	stageTestExtent(t, a, "disk", "one", 10, 10, impl.OpWrite)
	stageTestExtent(t, a, "disk", "two", 100, 10, impl.OpWrite)
	if _, err := a.SealBarrier("disk"); err != nil {
		t.Fatal(err)
	}
	first, err := a.Flush("disk", 1)
	if err != nil {
		t.Fatal(err)
	}

	data, err := a.ExportArena()
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewWriteBackArena(regressionConfig())
	if err := restored.LoadArena(data); err != nil {
		t.Fatalf("LoadArena: %v", err)
	}
	if pending := restored.PendingBatches("disk"); pending != 1 {
		t.Fatalf("pending=%d, want 1", pending)
	}
	if _, err := restored.AckFlush(first.BatchID); err != nil {
		t.Fatalf("AckFlush after load: %v", err)
	}
	next, err := restored.Flush("disk", 1)
	if err != nil {
		t.Fatalf("Flush remaining sealed extent: %v", err)
	}
	if len(next.Extents) != 1 || next.Extents[0].ExtentID != "two" {
		t.Fatalf("next batch=%+v, want only two", next)
	}
	clean, _ := restored.ExtentOf("one")
	if clean.State != impl.ExtentClean {
		t.Fatalf("one state=%s, want clean", clean.State)
	}
	if watermark, _ := restored.Watermark("disk"); watermark != 20 {
		t.Fatalf("watermark=%d after first ack, want 20", watermark)
	}
}

func TestExportLoadAfterDetachKeepsHistoricalLedger(t *testing.T) {
	a := impl.NewWriteBackArena(regressionConfig())
	attachTestDisk(t, a, "disk")
	stageTestExtent(t, a, "disk", "ext", 10, 10, impl.OpRead)
	if _, err := a.SealBarrier("disk"); err != nil {
		t.Fatal(err)
	}
	batch, err := a.Flush("disk", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.AckFlush(batch.BatchID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.DetachDisk("disk"); err != nil {
		t.Fatal(err)
	}
	data, err := a.ExportArena()
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewWriteBackArena(regressionConfig())
	if err := restored.LoadArena(data); err != nil {
		t.Fatalf("LoadArena: %v", err)
	}
	if ids := restored.DiskIDs(); len(ids) != 0 {
		t.Fatalf("DiskIDs=%v, want none", ids)
	}
	extent, ok := restored.ExtentOf("ext")
	if !ok || extent.State != impl.ExtentClean {
		t.Fatalf("historical extent=%+v/%v, want clean", extent, ok)
	}
	if stats := restored.Stats(); stats.Staged != 1 || stats.Clean != 1 || stats.Batches != 1 {
		t.Fatalf("stats=%+v, want preserved historical counters", stats)
	}
}

func TestExportLoadAfterSameDiskReattach(t *testing.T) {
	a := impl.NewWriteBackArena(regressionConfig())
	attachTestDisk(t, a, "disk")
	stageTestExtent(t, a, "disk", "old", 10, 10, impl.OpWrite)
	if _, err := a.SealBarrier("disk"); err != nil {
		t.Fatal(err)
	}
	batch, err := a.Flush("disk", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.AckFlush(batch.BatchID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.DetachDisk("disk"); err != nil {
		t.Fatal(err)
	}
	replacement := attachTestDisk(t, a, "disk")
	if replacement.Watermark != 0 || replacement.Epoch != 1 || replacement.Pending != 0 {
		t.Fatalf("replacement=%+v, want a fresh disk incarnation", replacement)
	}

	data, err := a.ExportArena()
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewWriteBackArena(regressionConfig())
	if err := restored.LoadArena(data); err != nil {
		t.Fatalf("LoadArena after reattach: %v", err)
	}
	disk, _ := restored.DiskOf("disk")
	if disk.Watermark != 0 || disk.Epoch != 1 || disk.Pending != 0 {
		t.Fatalf("restored disk=%+v, want the fresh incarnation", disk)
	}
	if old, ok := restored.ExtentOf("old"); !ok || old.State != impl.ExtentClean {
		t.Fatalf("old extent=%+v/%v, want preserved clean history", old, ok)
	}
	if oldBatch, ok := restored.BatchOf(batch.BatchID); !ok || oldBatch.DiskID != "disk" {
		t.Fatalf("old batch=%+v/%v, want preserved batch history", oldBatch, ok)
	}
}

func TestUnionExpansionCannotSwallowDifferentOperation(t *testing.T) {
	cfg := regressionConfig()
	cfg.MergeGap = 4
	a := impl.NewWriteBackArena(cfg)
	attachTestDisk(t, a, "disk")
	stageTestExtent(t, a, "disk", "base", 0, 10, impl.OpRead)
	stageTestExtent(t, a, "disk", "reader", 20, 5, impl.OpRead)
	stageTestExtent(t, a, "disk", "writer", 12, 5, impl.OpWrite)

	_, err := a.Stage("disk", "bridge", 0, 30, impl.OpRead)
	if !errors.Is(err, impl.ErrExtentConflict) {
		t.Fatalf("bridging read error=%v, want ErrExtentConflict", err)
	}
	if _, ok := a.ExtentOf("bridge"); ok {
		t.Fatal("rejected bridge extent is visible")
	}
	if blocks, _ := a.DirtyBlocks("disk"); blocks != 20 {
		t.Fatalf("DirtyBlocks=%d, want the original 20 blocks", blocks)
	}
	if extents := a.DirtyExtents("disk"); extents != 3 {
		t.Fatalf("DirtyExtents=%d, want 3", extents)
	}
}

func TestMergeGapGrowthCoalescesLeftChain(t *testing.T) {
	cfg := regressionConfig()
	cfg.MergeGap = 0
	a := impl.NewWriteBackArena(cfg)
	attachTestDisk(t, a, "disk")
	stageTestExtent(t, a, "disk", "far-left", 70, 10, impl.OpRead)
	stageTestExtent(t, a, "disk", "left", 90, 10, impl.OpRead)
	stageTestExtent(t, a, "disk", "right", 120, 10, impl.OpRead)

	cfg.MergeGap = 15
	if err := a.ApplyLimits(cfg); err != nil {
		t.Fatal(err)
	}
	result := stageTestExtent(t, a, "disk", "bridge", 110, 10, impl.OpRead)
	if !result.Coalesced || result.TargetID != "far-left" || result.Extent.ExtentID != "far-left" {
		t.Fatalf("result=%+v, want coalescing into far-left", result)
	}
	if result.Extent.Start != 70 || result.Extent.Blocks != 60 {
		t.Fatalf("coverage=%d..%d, want 70..130", result.Extent.Start, result.Extent.Start+result.Extent.Blocks)
	}
	if extents := a.DirtyExtents("disk"); extents != 1 {
		t.Fatalf("DirtyExtents=%d, want one coalesced extent", extents)
	}
	if blocks, _ := a.DirtyBlocks("disk"); blocks != 60 {
		t.Fatalf("DirtyBlocks=%d, want 60", blocks)
	}
}

func TestLargePartitionedStageLatency(t *testing.T) {
	if testing.Short() {
		t.Skip("large latency check")
	}
	cfg := impl.ArenaConfig{MaxDisks: 80000, MaxExtents: 8, MaxDirtyBlocks: 1 << 30, MaxFlushBatch: 16, MergeGap: 0}
	a := impl.NewWriteBackArena(cfg)
	const disks = 80000
	for i := 0; i < disks; i++ {
		if _, err := a.AttachDisk(fmt.Sprintf("d%06d", i)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 200000; i++ {
		if _, err := a.Stage(fmt.Sprintf("d%06d", i%disks), fmt.Sprintf("e%06d", i), int64(i+1)*1000, 10, impl.OpRead); err != nil {
			t.Fatal(err)
		}
	}
	const samples = 2000
	durations := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		disk := i % disks
		begin := time.Now()
		if _, err := a.Stage(fmt.Sprintf("d%06d", disk), fmt.Sprintf("hot%06d", i), int64(1_000_000_000+i*20), 10, impl.OpRead); err != nil {
			t.Fatal(err)
		}
		durations = append(durations, time.Since(begin))
	}
	stats := a.Stats()
	if stats.Disks != disks || stats.Staged < 200000 {
		t.Fatalf("large arena stats=%+v", stats)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[(len(durations)*99)/100]
	runtime.GC()
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	runtime.KeepAlive(a)
	t.Logf("200k extents: stage p99=%s heap=%d MiB", p99, memory.HeapAlloc/(1<<20))
	if p99 > 120*time.Microsecond {
		t.Fatalf("stage p99=%s, want <=120us", p99)
	}
	if memory.HeapAlloc > 96<<20 {
		t.Fatalf("heap=%d MiB, want <=96 MiB", memory.HeapAlloc/(1<<20))
	}
}

func TestRandomizedOperationsRoundTrip(t *testing.T) {
	for seed := int64(1); seed <= 16; seed++ {
		seed := seed
		t.Run(fmt.Sprintf("seed-%02d", seed), func(t *testing.T) {
			randomizedRoundTrip(t, seed)
		})
	}
}

func randomizedRoundTrip(t *testing.T, seed int64) {
	cfg := regressionConfig()
	cfg.MaxExtents = 80
	cfg.MaxDirtyBlocks = 2000
	cfg.MaxFlushBatch = 8
	cfg.MergeGap = 3
	a := impl.NewWriteBackArena(cfg)
	attachTestDisk(t, a, "disk")
	random := rand.New(rand.NewSource(seed))
	var extentIDs []string
	var batchIDs []string
	var openBatches []string

	allowedStageErrors := func(err error) bool {
		return errors.Is(err, impl.ErrExtentConflict) || errors.Is(err, impl.ErrExtentCap) || errors.Is(err, impl.ErrDirtyBudget)
	}
	allowedDropErrors := func(err error) bool {
		return errors.Is(err, impl.ErrExtentInflight) || errors.Is(err, impl.ErrExtentClosed) || errors.Is(err, impl.ErrExtentMerged)
	}
	checkSame := func(t *testing.T, live, restored *impl.WriteBackArena) {
		t.Helper()
		if got, want := restored.Stats(), live.Stats(); got != want {
			t.Fatalf("stats after load=%+v, want %+v", got, want)
		}
		gotDisk, _ := restored.DiskOf("disk")
		wantDisk, _ := live.DiskOf("disk")
		if gotDisk != wantDisk {
			t.Fatalf("disk after load=%+v, want %+v", gotDisk, wantDisk)
		}
		for _, id := range extentIDs {
			got, gotOK := restored.ExtentOf(id)
			want, wantOK := live.ExtentOf(id)
			if got != want || gotOK != wantOK {
				t.Fatalf("extent %s after load=%+v/%v, want %+v/%v", id, got, gotOK, want, wantOK)
			}
		}
		for _, id := range batchIDs {
			got, gotOK := restored.BatchOf(id)
			want, wantOK := live.BatchOf(id)
			if gotOK != wantOK || fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("batch %s after load=%+v/%v, want %+v/%v", id, got, gotOK, want, wantOK)
			}
		}
	}

	for step := 0; step < 3000; step++ {
		switch random.Intn(10) {
		case 0, 1, 2, 3, 4, 5:
			id := fmt.Sprintf("e-%04d", step)
			op := impl.OpRead
			if random.Intn(2) == 0 {
				op = impl.OpWrite
			}
			_, err := a.Stage("disk", id, int64(random.Intn(500)), int64(1+random.Intn(20)), op)
			if err == nil {
				extentIDs = append(extentIDs, id)
			} else if !allowedStageErrors(err) {
				t.Fatalf("stage %d: %v", step, err)
			}
		case 6, 7:
			if _, err := a.SealBarrier("disk"); err != nil && !errors.Is(err, impl.ErrEmptyBarrier) {
				t.Fatalf("seal %d: %v", step, err)
			}
		case 8:
			batch, err := a.Flush("disk", 1+random.Intn(cfg.MaxFlushBatch))
			if err == nil {
				batchIDs = append(batchIDs, batch.BatchID)
				openBatches = append(openBatches, batch.BatchID)
			} else if !errors.Is(err, impl.ErrNoSealedGroup) {
				t.Fatalf("flush %d: %v", step, err)
			}
		case 9:
			if len(openBatches) > 0 {
				index := random.Intn(len(openBatches))
				id := openBatches[index]
				openBatches = append(openBatches[:index], openBatches[index+1:]...)
				if _, err := a.AckFlush(id); err != nil {
					t.Fatalf("ack %d: %v", step, err)
				}
			} else if len(extentIDs) > 0 {
				id := extentIDs[random.Intn(len(extentIDs))]
				if _, err := a.Drop(id); err != nil && !allowedDropErrors(err) {
					t.Fatalf("drop %d: %v", step, err)
				}
			}
		}
		if step%137 == 0 {
			data, err := a.ExportArena()
			if err != nil {
				t.Fatal(err)
			}
			restored := impl.NewWriteBackArena(cfg)
			if err := restored.LoadArena(data); err != nil {
				t.Fatalf("step %d load: %v", step, err)
			}
			checkSame(t, a, restored)
			a = restored
		}
	}
}

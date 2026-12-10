package task

import (
	"errors"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-game-buff-stack-compaction"
)

func TestExtraParallelSameBuffCountsEveryApply(t *testing.T) {
	registry := impl.NewBuffRegistry(impl.BuffConfig{MaxPlayers: 1, MaxBuffKinds: 1, MaxPlayerBuffs: 1, MaxScan: 64})
	if err := registry.RegisterBuff(impl.BuffSpec{ID: "haste", MaxStacks: 1000, Duration: 10}); err != nil {
		t.Fatal(err)
	}
	const workers = 64
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := registry.Apply("alice", "haste", 1, 100); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Apply failed: %v", err)
	}
	if got, ok := registry.StackCount("alice", "haste"); !ok || got != workers {
		t.Fatalf("StackCount = %d/%v, want %d", got, ok, workers)
	}
	stats := registry.Stats()
	if stats.Applied != workers || stats.Active != 1 || stats.IndexEntries != 1 || registry.Generation() != workers {
		t.Fatalf("Stats = %+v generation = %d", stats, registry.Generation())
	}
	if err := registry.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestExtraExpiryKeepsViewsIndexAndCountsAligned(t *testing.T) {
	registry := impl.NewBuffRegistry(impl.BuffConfig{MaxPlayers: 4, MaxBuffKinds: 1, MaxPlayerBuffs: 1, MaxScan: 1})
	if err := registry.RegisterBuff(impl.BuffSpec{ID: "haste", MaxStacks: 5, Duration: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Apply("a", "haste", 2, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Apply("b", "haste", 1, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Advance(110); err != nil {
		t.Fatal(err)
	}
	if got := registry.IndexSize(); got != 0 {
		t.Fatalf("IndexSize = %d, want an empty index", got)
	}
	if _, err := registry.Refresh("b", "haste", 111); !errors.Is(err, impl.ErrInactiveBuff) {
		t.Fatalf("Refresh on expired row = %v, want ErrInactiveBuff", err)
	}
	if got := registry.IndexSize(); got != 0 {
		t.Fatalf("IndexSize = %d, want 0", got)
	}
	if _, ok := registry.BuffState("b", "haste"); ok {
		t.Fatal("expired row is still visible")
	}
	if err := registry.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestExtraLargeCompactionBudget(t *testing.T) {
	const records = 100000
	cfg := impl.BuffConfig{MaxPlayers: 1, MaxBuffKinds: 1, MaxPlayerBuffs: 1, MaxScan: 256}
	registry := impl.NewBuffRegistry(cfg)
	if err := registry.RegisterBuff(impl.BuffSpec{ID: "haste", MaxStacks: 1, Duration: 1000}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < records-1; i++ {
		if _, err := registry.Apply("alice", "haste", 1, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := registry.RemoveStack("alice", "haste", 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := registry.Apply("alice", "haste", 1, 1); err != nil {
		t.Fatal(err)
	}

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	durations := make([]time.Duration, 0, 200)
	for i := 0; i < 200; i++ {
		start := time.Now()
		report, err := registry.Compact()
		if err != nil {
			t.Fatal(err)
		}
		durations = append(durations, time.Since(start))
		if report.After != 1 || report.Before < 1 {
			t.Fatalf("report = %+v", report)
		}
	}
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100]
	if p99 > 5*time.Millisecond {
		t.Fatalf("compaction p99 = %v", p99)
	}
	if delta := after.HeapAlloc - before.HeapAlloc; delta > 128<<20 {
		t.Fatalf("heap delta = %d bytes", delta)
	}
	if scan := registry.Stats().Scanned; scan > cfg.MaxScan {
		t.Fatalf("Scanned = %d", scan)
	}
	if err := registry.Validate(); err != nil {
		t.Fatal(err)
	}
}

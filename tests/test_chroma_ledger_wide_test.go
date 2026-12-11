package task

import (
	"runtime"
	"sort"
	"testing"
	"time"

	impl "gsb/batch69-go-game-chroma-plane-region"
)

func TestWideSealMeetsScanBudget(t *testing.T) {
	const (
		scanBudget = 1024
		memoryCap  = 72 << 20
		p99Cap     = 2 * time.Millisecond
	)
	for _, total := range []int{50000, 100000} {
		cfg := impl.LedgerConfig{
			MaxPlanes:        1,
			MaxClaimsPerPass: scanBudget,
			MaxSpansPerPlane: total + 4000,
			MaxScanPerSeal:   scanBudget,
		}
		l := impl.NewChromaTileLedger(cfg)
		plane, err := l.BindPlane("wide", total, 4)
		if err != nil {
			t.Fatalf("%d tiles: BindPlane: %v", total, err)
		}
		if plane.Cols != total || plane.Rows != 4 {
			t.Fatalf("%d tiles: BindPlane = %+v, want a %dx4 grid", total, plane, total)
		}

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			if _, err := l.OpenPass("wide"); err != nil {
				t.Fatalf("%d tiles: OpenPass(%d): %v", total, i, err)
			}
			if _, err := l.ClaimTile("wide", i, 0); err != nil {
				t.Fatalf("%d tiles: ClaimTile(%d): %v", total, i, err)
			}
			seal, err := l.SealPass("wide")
			if err != nil {
				t.Fatalf("%d tiles: SealPass(%d): %v", total, i, err)
			}
			if seal.Scanned <= 0 || seal.Scanned > scanBudget {
				t.Fatalf("%d tiles: SealPass(%d) scanned %d records, want 1..%d", total, i, seal.Scanned, scanBudget)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > memoryCap {
			t.Fatalf("%d tiles use %d bytes, want at most %d", total, used, int64(memoryCap))
		}

		for i := 0; i < 200; i++ {
			if _, err := l.OpenPass("wide"); err != nil {
				t.Fatalf("%d tiles: warm-up OpenPass: %v", total, err)
			}
			if _, err := l.ClaimTile("wide", (i*31)%total, 1); err != nil {
				t.Fatalf("%d tiles: warm-up ClaimTile: %v", total, err)
			}
			if _, err := l.SealPass("wide"); err != nil {
				t.Fatalf("%d tiles: warm-up SealPass: %v", total, err)
			}
		}
		const probes = 2000
		latencies := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			if _, err := l.OpenPass("wide"); err != nil {
				t.Fatalf("%d tiles: OpenPass probe: %v", total, err)
			}
			if _, err := l.ClaimTile("wide", (i*7919)%total, 2); err != nil {
				t.Fatalf("%d tiles: ClaimTile probe: %v", total, err)
			}
			start := time.Now()
			seal, err := l.SealPass("wide")
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tiles: SealPass probe: %v", total, err)
			}
			if seal.Scanned <= 0 || seal.Scanned > scanBudget {
				t.Fatalf("%d tiles: probe seal scanned %d records, want 1..%d", total, seal.Scanned, scanBudget)
			}
			latencies = append(latencies, elapsed)
		}
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p99 := latencies[len(latencies)*99/100-1]
		if p99 > p99Cap {
			t.Fatalf("%d tiles p99 seal = %v, want at most %v", total, p99, p99Cap)
		}
		if scans := l.Scans(); scans <= 0 || scans > scanBudget {
			t.Fatalf("%d tiles: Scans() = %d, want 1..%d", total, scans, scanBudget)
		}
		if stats := l.Stats(); stats.Spans != total+2200 || stats.Tiles != int64(total+2200) {
			t.Fatalf("%d tiles: Stats() = %+v, want %d live spans", total, stats, total+2200)
		}
	}
}

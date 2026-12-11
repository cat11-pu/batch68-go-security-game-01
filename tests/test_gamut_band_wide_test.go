package task

import (
	"runtime"
	"sort"
	"strconv"
	"testing"
	"time"

	impl "gsb/batch69-go-game-color-gamut-convert"
)

func TestWideRemapMeetsScanBudget(t *testing.T) {
	const (
		bandsPerSpace = 500
		scanBudget    = 640
		memoryCap     = 80 << 20
		p99Cap        = 4 * time.Millisecond
	)
	for _, total := range []int{50000, 100000} {
		spaces := total / bandsPerSpace
		cfg := impl.BandConfig{
			MaxSpaces:       spaces,
			MaxBands:        bandsPerSpace + 16,
			MaxPixelsPerRev: int64(1) << 40,
			MaxScanPerRemap: scanBudget,
		}
		g := impl.NewGamutBandRemap(cfg)
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for s := 0; s < spaces; s++ {
			id := "s" + strconv.Itoa(s)
			if _, err := g.RegisterSpace(id, "display-p3"); err != nil {
				t.Fatalf("%d bands: RegisterSpace(%q): %v", total, id, err)
			}
			for i := 0; i < bandsPerSpace; i++ {
				if _, err := g.AddBand(id, i*2, i*2+1, 1000000); err != nil {
					t.Fatalf("%d bands: AddBand(%q,%d): %v", total, id, i*2, err)
				}
			}
			if _, err := g.SealRevision(id); err != nil {
				t.Fatalf("%d bands: SealRevision(%q): %v", total, id, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > memoryCap {
			t.Fatalf("%d bands use %d bytes, want at most %d", total, used, int64(memoryCap))
		}

		for i := 0; i < 100; i++ {
			if _, err := g.RemapFrame("s0", 1, 1); err != nil {
				t.Fatalf("%d bands: warm-up RemapFrame: %v", total, err)
			}
		}
		const probes = 2000
		latencies := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			remap, err := g.RemapFrame("s0", 1, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d bands: RemapFrame probe: %v", total, err)
			}
			if remap.Bands != bandsPerSpace || remap.Scanned != bandsPerSpace {
				t.Fatalf("%d bands: probe remap = %+v, want %d scanned bands", total, remap, bandsPerSpace)
			}
			if remap.Scanned > scanBudget {
				t.Fatalf("%d bands: remap scanned %d records, want at most %d", total, remap.Scanned, scanBudget)
			}
			latencies = append(latencies, elapsed)
		}
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p99 := latencies[len(latencies)*99/100-1]
		if p99 > p99Cap {
			t.Fatalf("%d bands p99 remap = %v, want at most %v", total, p99, p99Cap)
		}
		if scans := g.Stats().Scanned; scans != bandsPerSpace {
			t.Fatalf("%d bands: Stats().Scanned = %d, want %d", total, scans, bandsPerSpace)
		}
		if used, ok := g.PixelsUsed("s0"); !ok || used != 2100 {
			t.Fatalf("%d bands: PixelsUsed(s0) = %d/%v, want 2100", total, used, ok)
		}
		if stats := g.Stats(); stats.Bands != total || stats.Remaps != 2100 || stats.Pixels != 2100 {
			t.Fatalf("%d bands: Stats() = %+v, want %d bands and 2100 remapped pixels", total, stats, total)
		}
	}
}

package main

import (
	"fmt"
	"runtime"
	"sort"
	"time"

	impl "gsb/batch69-go-game-effect-chain-latency"
)

func p99(d []time.Duration) time.Duration {
	sorted := append([]time.Duration(nil), d...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted[(len(sorted)*99)/100]
}

func run(n int) {
	limits := impl.PaceLimits{
		MaxEffects:         n,
		MaxFrameMicros:     1_000_000,
		MaxAdmitsPerFrame:  1536,
		MaxComparePerFrame: 1536,
	}
	c := impl.NewChainPacer(limits)
	ids := make([]string, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("effect-%06d", i)
		ids[i] = id
		if _, err := c.AttachEffect(id, i, 50); err != nil {
			panic(err)
		}
	}
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	const frames = 200
	admitLat := make([]time.Duration, 0, frames*1536)
	frameLat := make([]time.Duration, frames)
	var maxCompares int64
	for f := 0; f < frames; f++ {
		ticket, err := c.OpenFrame()
		if err != nil {
			panic(err)
		}
		frameStart := time.Now()
		base := (f * 1537) % (n - 1536)
		for k := 0; k < 1536; k++ {
			start := time.Now()
			view, err := c.Admit(ticket.Ticket, ids[base+k])
			d := time.Since(start)
			if err != nil {
				panic(err)
			}
			if !view.Admitted {
				panic("admit not admitted")
			}
			admitLat = append(admitLat, d)
		}
		frameLat[f] = time.Since(frameStart)
		if got := c.Compares(); got > maxCompares {
			maxCompares = got
		}
		if _, err := c.CloseFrame(ticket.Ticket); err != nil {
			panic(err)
		}
	}
	runtime.ReadMemStats(&ms)
	admitP99 := p99(admitLat)
	frameP99 := p99(frameLat)
	heapMB := float64(ms.HeapAlloc) / 1024 / 1024
	sysMB := float64(ms.Sys) / 1024 / 1024
	fmt.Printf("effects=%d  admit p99=%v  frame(1536 admits) p99=%v  heap=%.2fMB sys=%.2fMB  compares/frame=%d\n",
		n, admitP99, frameP99, heapMB, sysMB, maxCompares)
	if admitP99 > 350*time.Microsecond {
		panic("admit p99 over budget")
	}
	if heapMB > 32 {
		panic("heap over 32MB")
	}
	if maxCompares > 1536 {
		panic("compares over 1536")
	}
}

func main() {
	run(50_000)
	run(100_000)
	fmt.Println("SCALE_OK")
}

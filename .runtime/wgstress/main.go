package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-net-01"
)

type report struct {
	StartedAt                 time.Time `json:"started_at"`
	DurationMS                int64     `json:"duration_ms"`
	FingerprintRounds         int       `json:"fingerprint_rounds"`
	FingerprintWorkers        int       `json:"fingerprint_workers"`
	FingerprintOneSessionFail int64     `json:"fingerprint_one_session_failures"`
	WrongAccepts              int64     `json:"wrong_accepts"`
	WrongAcceptRounds         int       `json:"wrong_accept_rounds"`
	BudgetStormRequests       int       `json:"budget_storm_requests"`
	BudgetStormReplies        int64     `json:"budget_storm_replies"`
	BudgetStormRejected       int64     `json:"budget_storm_rejected"`
	BudgetStormBytes          int64     `json:"budget_storm_bytes"`
	BudgetStormLimit          int64     `json:"budget_storm_limit"`
	BudgetOverruns            int64     `json:"budget_overruns"`
	BudgetStormSessions       int       `json:"budget_storm_sessions"`
	MixedWorkers              int       `json:"mixed_workers"`
	MixedIterations           int       `json:"mixed_iterations"`
	MixedOperations           int64     `json:"mixed_operations"`
	MixedErrors               int64     `json:"mixed_errors"`
	GoroutinesBefore          int       `json:"goroutines_before"`
	GoroutinesAfter           int       `json:"goroutines_after"`
	HeapAllocBefore           uint64    `json:"heap_alloc_before"`
	HeapAllocAfter            uint64    `json:"heap_alloc_after"`
	OK                        bool      `json:"ok"`
	Failures                  []string  `json:"failures,omitempty"`
}

func cfg(maxSessions, maxCookies int, budget int64) impl.Config {
	return impl.Config{
		MaxCookies:          maxCookies,
		MaxSessions:         maxSessions,
		CookieTTL:           50,
		ReplayWindow:        100,
		PreviousKeyGrace:    20,
		SessionTTL:          10,
		AmplificationFactor: 3,
		ResponseByteBudget:  budget,
		BudgetWindow:        1,
	}
}

func material(id uint32) []byte { return bytes.Repeat([]byte{byte(id)}, impl.KeyMaterialSize) }

func source(i int) impl.SourceAddr {
	return impl.SourceAddr{IP: fmt.Sprintf("192.0.2.%d", 1+(i%250)), Port: uint16(40000 + i%20000)}
}

func install(h *impl.WireGuardCookieHandshake, id uint32, from, until int64) error {
	return h.InstallKey(id, material(id), from, until)
}

func runFingerprint(rounds, workers int) int64 {
	var failures int64
	for round := 0; round < rounds; round++ {
		h, err := impl.NewWireGuardCookieHandshake(cfg(16, 16, 1<<20))
		if err != nil {
			failures++
			continue
		}
		if err := install(h, 1, 0, 1_000_000); err != nil {
			failures++
			continue
		}
		src := source(round)
		init, err := h.BuildInitiation(7, 77, src, 100, nil)
		if err != nil {
			failures++
			continue
		}

		var successes, replays, other int64
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := h.HandleInitiation(init, src, 100)
				switch {
				case err == nil:
					atomic.AddInt64(&successes, 1)
				case errors.Is(err, impl.ErrReplay):
					atomic.AddInt64(&replays, 1)
				default:
					atomic.AddInt64(&other, 1)
				}
			}()
		}
		close(start)
		wg.Wait()
		if successes != 1 || replays != int64(workers-1) || other != 0 || h.SessionCount() != 1 {
			failures++
		}
	}
	return failures
}

func runWrongAcceptMatrix(rounds int) (wrong, extra int64) {
	for round := 0; round < rounds; round++ {
		c := cfg(8, 8, 1<<20)
		h, err := impl.NewWireGuardCookieHandshake(c)
		if err != nil {
			extra++
			continue
		}
		if err := install(h, 1, 0, 1_000_000); err != nil {
			extra++
			continue
		}
		srcA, srcB := source(round*2), source(round*2+1)
		cookie, err := h.IssueCookie(srcA, 100)
		if err != nil {
			extra++
			continue
		}
		h.SetUnderLoad(true)
		init, err := h.BuildInitiation(1, uint32(round+10), srcA, 100, &cookie)
		if err != nil {
			extra++
			continue
		}
		if _, err := h.HandleInitiation(init, srcB, 100); err == nil {
			wrong++
		}
		if _, err := h.HandleInitiation(init, srcA, 100); err != nil {
			extra++
		}
		if _, err := h.HandleInitiation(init, srcA, 101); err == nil {
			wrong++
		}

		old := cfg(8, 8, 1<<20)
		old.PreviousKeyGrace = 20
		old.ReplayWindow = 100
		hk, err := impl.NewWireGuardCookieHandshake(old)
		if err != nil {
			extra++
			continue
		}
		if err := install(hk, 1, 0, 1_000_000); err != nil {
			extra++
			continue
		}
		inGrace, err := hk.BuildInitiation(1, uint32(round+100000), srcA, 100, nil)
		if err != nil {
			extra++
			continue
		}
		afterGrace, err := hk.BuildInitiation(2, uint32(round+200000), srcA, 101, nil)
		if err != nil {
			extra++
			continue
		}
		if err := install(hk, 2, 0, 1_000_000); err != nil {
			extra++
			continue
		}
		if err := hk.RotateKey(110); err != nil {
			extra++
			continue
		}
		if _, err := hk.HandleInitiation(inGrace, srcA, 129); err != nil {
			extra++
		}
		if _, err := hk.HandleInitiation(afterGrace, srcA, 130); err == nil {
			wrong++
		}
	}
	return wrong, extra
}

func runBudgetStorm(requests int, budget int64) (replies, rejected, bytesSent, overruns int64, sessions int) {
	h, err := impl.NewWireGuardCookieHandshake(cfg(4, requests+1, budget))
	if err != nil {
		return 0, 0, 0, 1, 0
	}
	if err := install(h, 1, 0, 1_000_000); err != nil {
		return 0, 0, 0, 1, 0
	}
	h.SetUnderLoad(true)
	inits := make([]impl.HandshakeInit, requests)
	sources := make([]impl.SourceAddr, requests)
	for i := 0; i < requests; i++ {
		sources[i] = source(i)
		inits[i], err = h.BuildInitiation(uint32(i+1), uint32(i+1), sources[i], 100, nil)
		if err != nil {
			return 0, 0, 0, 1, h.SessionCount()
		}
		if _, err := h.HandleInitiation(inits[i], sources[i], 100); !errors.Is(err, impl.ErrCookieRequired) {
			return 0, 0, 0, 1, h.SessionCount()
		}
	}
	for i := 0; i < requests; i++ {
		if _, err := h.CookieReplyFor(inits[i], sources[i], 100); err == nil {
			replies++
		} else if errors.Is(err, impl.ErrAmplification) {
			rejected++
		} else {
			overruns++
		}
	}
	stats := h.Stats()
	bytesSent = stats.BytesSent
	sessions = h.SessionCount()
	if stats.BytesSent > budget || stats.BytesSent != replies*impl.CookieReplySize {
		overruns++
	}
	return replies, rejected, bytesSent, overruns, sessions
}

func runMixed(workers, iterations int) (ops, errs int64) {
	h, err := impl.NewWireGuardCookieHandshake(impl.Config{
		MaxCookies:          1024,
		MaxSessions:         workers*4 + 16,
		CookieTTL:           1000,
		ReplayWindow:        1_000_000,
		PreviousKeyGrace:    1000,
		SessionTTL:          2,
		AmplificationFactor: 3,
		ResponseByteBudget:  1 << 40,
		BudgetWindow:        1,
	})
	if err != nil {
		return 0, 1
	}
	if err := install(h, 1, 0, 10_000_000); err != nil {
		return 0, 1
	}
	var nextIndex atomic.Uint64
	nextIndex.Store(1)
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			src := source(worker)
			for i := 0; i < iterations; i++ {
				now := int64(1000 + i)
				idx := uint32(nextIndex.Add(1))
				init, err := h.BuildInitiation(uint32(worker+1), idx, src, now, nil)
				if err != nil {
					atomic.AddInt64(&errs, 1)
					continue
				}
				if _, err := h.HandleInitiation(init, src, now); err != nil {
					atomic.AddInt64(&errs, 1)
					continue
				}
				atomic.AddInt64(&ops, 1)
				if i%7 == 0 {
					_ = h.Snapshot()
				}
				_ = h.RetireSessions(now)
				if i%17 == 0 {
					_, _ = h.Session(uint32((i % (workers + 16)) + 1))
					_ = h.Stats()
				}
			}
		}(worker)
	}
	wg.Wait()
	runtime.GC()
	return ops, errs
}

func main() {
	rounds := flag.Int("fingerprint-rounds", 200, "rounds of concurrent identical fingerprints")
	workers := flag.Int("fingerprint-workers", 64, "workers per fingerprint round")
	wrongRounds := flag.Int("wrong-accept-rounds", 200, "rounds of drift/replay/retired-key matrix")
	stormRequests := flag.Int("budget-storm-requests", 256, "requests in load/budget storm")
	stormBudget := flag.Int64("budget-storm-limit", 1024, "response byte budget for storm")
	mixedWorkers := flag.Int("mixed-workers", 32, "mixed workload workers")
	mixedIterations := flag.Int("mixed-iterations", 2000, "mixed workload iterations per worker")
	jsonPath := flag.String("json", "", "write JSON report")
	heapPath := flag.String("heap", "", "write heap profile")
	cpuPath := flag.String("cpu", "", "write CPU profile")
	tracePath := flag.String("trace", "", "write runtime execution trace")
	flag.Parse()

	if *tracePath != "" {
		file, err := os.Create(*tracePath)
		if err != nil {
			panic(err)
		}
		if err := trace.Start(file); err != nil {
			panic(err)
		}
		defer func() {
			trace.Stop()
			_ = file.Close()
		}()
	}
	if *cpuPath != "" {
		file, err := os.Create(*cpuPath)
		if err != nil {
			panic(err)
		}
		if err := pprof.StartCPUProfile(file); err != nil {
			panic(err)
		}
		defer func() {
			pprof.StopCPUProfile()
			_ = file.Close()
		}()
	}

	started := time.Now()
	var memBefore runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&memBefore)
	goroutinesBefore := runtime.NumGoroutine()

	fpFailures := runFingerprint(*rounds, *workers)
	wrong, wrongExtra := runWrongAcceptMatrix(*wrongRounds)
	replies, rejected, bytesSent, overruns, sessions := runBudgetStorm(*stormRequests, *stormBudget)
	mixedOps, mixedErrors := runMixed(*mixedWorkers, *mixedIterations)

	runtime.GC()
	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)
	goroutinesAfter := runtime.NumGoroutine()
	if *heapPath != "" {
		file, err := os.Create(*heapPath)
		if err != nil {
			panic(err)
		}
		if err := pprof.WriteHeapProfile(file); err != nil {
			panic(err)
		}
		_ = file.Close()
	}

	r := report{
		StartedAt:                 started.UTC(),
		DurationMS:                time.Since(started).Milliseconds(),
		FingerprintRounds:         *rounds,
		FingerprintWorkers:        *workers,
		FingerprintOneSessionFail: fpFailures,
		WrongAccepts:              wrong,
		WrongAcceptRounds:         *wrongRounds,
		BudgetStormRequests:       *stormRequests,
		BudgetStormReplies:        replies,
		BudgetStormRejected:       rejected,
		BudgetStormBytes:          bytesSent,
		BudgetStormLimit:          *stormBudget,
		BudgetOverruns:            overruns,
		BudgetStormSessions:       sessions,
		MixedWorkers:              *mixedWorkers,
		MixedIterations:           *mixedIterations,
		MixedOperations:           mixedOps,
		MixedErrors:               mixedErrors,
		GoroutinesBefore:          goroutinesBefore,
		GoroutinesAfter:           goroutinesAfter,
		HeapAllocBefore:           memBefore.HeapAlloc,
		HeapAllocAfter:            memAfter.HeapAlloc,
	}
	expectedMixed := int64(*mixedWorkers) * int64(*mixedIterations)
	r.OK = fpFailures == 0 && wrong == 0 && wrongExtra == 0 && overruns == 0 && sessions == 0 &&
		mixedOps == expectedMixed && mixedErrors == 0 && goroutinesAfter == goroutinesBefore
	if fpFailures != 0 {
		r.Failures = append(r.Failures, fmt.Sprintf("fingerprint one-session failures: %d", fpFailures))
	}
	if wrong != 0 || wrongExtra != 0 {
		r.Failures = append(r.Failures, fmt.Sprintf("wrong accepts=%d matrix errors=%d", wrong, wrongExtra))
	}
	if overruns != 0 || sessions != 0 {
		r.Failures = append(r.Failures, fmt.Sprintf("budget overruns=%d storm sessions=%d", overruns, sessions))
	}
	if mixedOps != expectedMixed || mixedErrors != 0 {
		r.Failures = append(r.Failures, fmt.Sprintf("mixed ops=%d/%d errors=%d", mixedOps, expectedMixed, mixedErrors))
	}
	if goroutinesAfter != goroutinesBefore {
		r.Failures = append(r.Failures, fmt.Sprintf("goroutines before=%d after=%d", goroutinesBefore, goroutinesAfter))
	}

	encoded, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		panic(err)
	}
	fmt.Println(string(encoded))
	if *jsonPath != "" {
		if err := os.WriteFile(*jsonPath, encoded, 0o644); err != nil {
			panic(err)
		}
	}
	if !r.OK {
		os.Exit(1)
	}
}

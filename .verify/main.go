package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-net-05"
)

type latencyStats struct {
	samples []time.Duration
	mu      sync.Mutex
}

func (l *latencyStats) add(d time.Duration) {
	l.mu.Lock()
	l.samples = append(l.samples, d)
	l.mu.Unlock()
}

func (l *latencyStats) percentile(p float64) time.Duration {
	l.mu.Lock()
	values := append([]time.Duration(nil), l.samples...)
	l.mu.Unlock()
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	if len(values) == 0 {
		return 0
	}
	index := int(float64(len(values)-1) * p)
	return values[index]
}

func config(id uint32, material byte, before, after int64) impl.KeyConfig {
	return impl.KeyConfig{
		KeyID:     id,
		KEM:       "x25519",
		PublicKey: bytes.Repeat([]byte{material}, 32),
		SymAlg:    "aes-128-gcm",
		NotBefore: before,
		NotAfter:  after,
	}
}

func request(id string, keyID uint32) impl.RequestContext {
	return impl.RequestContext{RequestID: id, KeyID: keyID, SymAlg: "aes-128-gcm", CreatedAt: 0}
}

func runGateOne() error {
	const rounds = 16
	const workers = 256
	for round := 0; round < rounds; round++ {
		gateway := impl.NewOhttpRelayGateway(4096, 1000)
		if err := gateway.InstallConfig(config(5, 7, 0, 1_000_000)); err != nil {
			return err
		}
		req, err := gateway.Encapsulate(request(fmt.Sprintf("stress-conc-%d", round), 5), []byte("same-ciphertext-digest"), 8, 100)
		if err != nil {
			return err
		}
		var wins, replays, origins, unexpected atomic.Int64
		var wg sync.WaitGroup
		start := make(chan struct{})
		errCh := make(chan error, workers)
		for worker := 0; worker < workers; worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				ctx, acceptErr := gateway.Accept(req, 100)
				if acceptErr != nil {
					switch {
					case errors.Is(acceptErr, impl.ErrReplay):
						replays.Add(1)
					default:
						unexpected.Add(1)
						errCh <- acceptErr
					}
					return
				}
				wins.Add(1)
				origins.Add(1)
				rc, fetchErr := gateway.FetchSource(ctx, []byte("origin"))
				if fetchErr != nil {
					errCh <- fetchErr
					return
				}
				if _, respondErr := gateway.Respond(rc, []byte("origin"), []byte(fmt.Sprintf("nonce-%d", round))); respondErr != nil {
					errCh <- respondErr
				}
			}()
		}
		close(start)
		wg.Wait()
		close(errCh)
		for err := range errCh {
			return err
		}
		if wins.Load() != 1 || replays.Load() != workers-1 || unexpected.Load() != 0 || origins.Load() != 1 {
			return fmt.Errorf("gate1 round %d: wins=%d replays=%d unexpected=%d origins=%d", round, wins.Load(), replays.Load(), unexpected.Load(), origins.Load())
		}
		if count := gateway.ReplayCount(); count != 1 {
			return fmt.Errorf("gate1 round %d replay count=%d", round, count)
		}
		fmt.Printf("GATE1 round=%02d workers=%d wins=1 replay_rejections=%d origin_calls=1 replay_entries=%d OK\n", round, workers, replays.Load(), gateway.ReplayCount())
	}
	return nil
}

func runGateTwo() error {
	const entries = 50000
	gateway := impl.NewOhttpRelayGateway(1<<20, 100)
	if err := gateway.InstallConfig(config(5, 7, 0, 1_000_000)); err != nil {
		return err
	}
	start := time.Now()
	for i := 0; i < entries; i++ {
		req, err := gateway.Encapsulate(request(fmt.Sprintf("cache-%05d", i), 5), []byte(fmt.Sprintf("payload-%05d", i)), i%8, 0)
		if err != nil {
			return err
		}
		if _, err := gateway.Accept(req, 0); err != nil {
			return fmt.Errorf("first accept %d: %w", i, err)
		}
		if _, err := gateway.Accept(req, 0); !errors.Is(err, impl.ErrReplay) {
			return fmt.Errorf("duplicate %d: %w", i, err)
		}
	}
	build := time.Since(start)
	before := gateway.ReplayCount()
	snapshot := gateway.Snapshot()
	if before != entries || snapshot.ReplayEntries != entries || len(snapshot.Pending) != entries {
		return fmt.Errorf("gate2 before purge count=%d snapshot=%d pending=%d", before, snapshot.ReplayEntries, len(snapshot.Pending))
	}
	purgeStart := time.Now()
	removed := gateway.Purge(101)
	purge := time.Since(purgeStart)
	after := gateway.ReplayCount()
	if removed != entries || after != 0 {
		return fmt.Errorf("gate2 purge removed=%d after=%d", removed, after)
	}
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	fmt.Printf("GATE2 entries=%d duplicate_checks=%d before=%d removed=%d after=%d build=%s purge=%s heap_inuse=%dKB OK\n", entries, entries, before, removed, after, build, purge, mem.HeapInuse/1024)
	return nil
}

func runThroughput() error {
	const workers = 64
	const cycles = 1000
	const total = workers * cycles
	gateway := impl.NewOhttpRelayGateway(1<<20, 100000)
	if err := gateway.InstallConfig(config(5, 7, 0, 1_000_000)); err != nil {
		return err
	}
	latencies := &latencyStats{}
	var accepted, fetched, decrypted, replays atomic.Int64
	var failed atomic.Int64
	var firstFailure sync.Once
	var failureText string
	recordFailure := func(err error) {
		failed.Add(1)
		firstFailure.Do(func() { failureText = err.Error() })
	}
	start := time.Now()
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for cycle := 0; cycle < cycles; cycle++ {
				id := fmt.Sprintf("flow-%d-%d", worker, cycle)
				body := []byte(fmt.Sprintf("origin-body-%d-%d", worker, cycle))
				operationStart := time.Now()
				req, err := gateway.Encapsulate(request(id, 5), body, cycle%4, 0)
				if err != nil {
					recordFailure(err)
					return
				}
				acceptedCtx, err := gateway.Accept(req, 0)
				if err != nil {
					recordFailure(err)
					return
				}
				accepted.Add(1)
				rc, err := gateway.FetchSource(acceptedCtx, body)
				if err != nil {
					recordFailure(err)
					return
				}
				fetched.Add(1)
				resp, err := gateway.Respond(rc, body, []byte(fmt.Sprintf("nonce-%d-%d", worker, cycle)))
				if err != nil {
					recordFailure(err)
					return
				}
				opened, err := gateway.DecryptResponse(rc, resp, 1)
				if err != nil || !bytes.Equal(opened, body) {
					recordFailure(fmt.Errorf("roundtrip %s: %w", id, err))
					return
				}
				decrypted.Add(1)
				if _, err := gateway.Accept(req, 0); !errors.Is(err, impl.ErrReplay) {
					recordFailure(fmt.Errorf("replay %s: %w", id, err))
					return
				}
				replays.Add(1)
				latencies.add(time.Since(operationStart))
			}
		}(worker)
	}
	wg.Wait()
	elapsed := time.Since(start)
	if failed.Load() != 0 {
		return fmt.Errorf("throughput failures=%d first=%s", failed.Load(), failureText)
	}
	stats := gateway.Stats()
	if accepted.Load() != total || fetched.Load() != total || decrypted.Load() != total || replays.Load() != total {
		return fmt.Errorf("throughput counters accepted=%d fetched=%d decrypted=%d replays=%d", accepted.Load(), fetched.Load(), decrypted.Load(), replays.Load())
	}
	if stats.Accepted != total || stats.Fetched != total || stats.Replayed != total {
		return fmt.Errorf("throughput stats=%+v", stats)
	}
	if count := gateway.ReplayCount(); count != total {
		return fmt.Errorf("throughput replay count=%d want %d", count, total)
	}
	removed := gateway.Purge(1_000_000)
	if removed != total || gateway.ReplayCount() != 0 {
		return fmt.Errorf("throughput purge removed=%d count=%d", removed, gateway.ReplayCount())
	}
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	fmt.Printf("THROUGHPUT flows=%d workers=%d elapsed=%s rate=%.0f flows/s p50=%s p95=%s p99=%s purge_removed=%d residual=0 heap_inuse=%dKB OK\n", total, workers, elapsed, float64(total)/elapsed.Seconds(), latencies.percentile(0.50), latencies.percentile(0.95), latencies.percentile(0.99), removed, mem.HeapInuse/1024)
	return nil
}

func main() {
	profile := os.Getenv("UID74391_PROFILE") == "1"
	var cpuFile, traceFile, mutexFile, heapFile *os.File
	if profile {
		var err error
		cpuFile, err = os.Create("artifacts/uid74391-cpu.pprof")
		if err != nil {
			panic(err)
		}
		if err := pprof.StartCPUProfile(cpuFile); err != nil {
			panic(err)
		}
		traceFile, err = os.Create("artifacts/uid74391-trace.out")
		if err != nil {
			panic(err)
		}
		if err := trace.Start(traceFile); err != nil {
			panic(err)
		}
		runtime.SetMutexProfileFraction(1)
		mutexFile, err = os.Create("artifacts/uid74391-mutex.pprof")
		if err != nil {
			panic(err)
		}
		heapFile, err = os.Create("artifacts/uid74391-heap.pprof")
		if err != nil {
			panic(err)
		}
	}

	defer func() {
		if profile {
			trace.Stop()
			_ = traceFile.Close()
			pprof.StopCPUProfile()
			_ = cpuFile.Close()
			runtime.GC()
			_ = pprof.WriteHeapProfile(heapFile)
			_ = heapFile.Close()
			_ = pprof.Lookup("mutex").WriteTo(mutexFile, 0)
			_ = mutexFile.Close()
		}
	}()

	if err := runGateOne(); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL gate1:", err)
		os.Exit(1)
	}
	if err := runGateTwo(); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL gate2:", err)
		os.Exit(1)
	}
	if err := runThroughput(); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL throughput:", err)
		os.Exit(1)
	}
	fmt.Println("UID74391_STRESS_ALL_OK")
}

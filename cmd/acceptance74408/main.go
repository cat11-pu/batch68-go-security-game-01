package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-sys-08"
)

type categoryReport struct {
	Name       string         `json:"name"`
	Samples    int            `json:"samples"`
	Rejected   int            `json:"rejected"`
	Allowed    int            `json:"allowed"`
	Rate       float64        `json:"reject_rate"`
	Expected   string         `json:"expected_error"`
	Breakdown  map[string]int `json:"breakdown,omitempty"`
	FirstError string         `json:"first_unexpected_error,omitempty"`
}

type stepReport struct {
	RequestID   uint64           `json:"request_id"`
	Steps       []impl.CheckStep `json:"steps"`
	StepCount   int              `json:"step_count"`
	Threshold   int              `json:"threshold"`
	AuthorizeMS float64          `json:"authorize_ms"`
	Pass        bool             `json:"pass"`
	StepTable   string           `json:"step_table"`
}

type stressReport struct {
	Sockets          int   `json:"sockets"`
	Workers          int   `json:"workers"`
	Rounds           int   `json:"rounds_per_worker"`
	ReaderBatches    int   `json:"reader_batches"`
	ReplayCalls      int   `json:"replay_calls"`
	AuthorizationOK  int64 `json:"authorization_ok"`
	SnapshotCalls    int64 `json:"snapshot_calls"`
	UnexpectedErrors int64 `json:"unexpected_errors"`
	GoroutinesBefore int   `json:"goroutines_before"`
	GoroutinesAfter  int   `json:"goroutines_after"`
	ElapsedMS        int64 `json:"elapsed_ms"`
	Pass             bool  `json:"pass"`
}

type report struct {
	GeneratedAt   time.Time        `json:"generated_at"`
	Seed          int64            `json:"seed"`
	Face1         stepReport       `json:"face1_step_budget"`
	Categories    []categoryReport `json:"face2_categories"`
	NormalOK      int              `json:"normal_controls_allowed"`
	NormalTotal   int              `json:"normal_controls_total"`
	TotalSamples  int              `json:"total_anomaly_samples"`
	TotalRejected int              `json:"total_rejected"`
	OverallRate   float64          `json:"overall_reject_rate"`
	Stress        stressReport     `json:"stress"`
	Pass          bool             `json:"pass"`
}

type traceRecord struct {
	Seq      int64  `json:"seq"`
	Category string `json:"category"`
	Index    int    `json:"index"`
	Input    string `json:"input"`
	Expected string `json:"expected"`
	Actual   string `json:"actual_error"`
	Rejected bool   `json:"rejected"`
}

type traceWriter struct {
	mu sync.Mutex
	f  *os.File
	n  int64
}

func (w *traceWriter) write(record traceRecord) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	record.Seq = atomic.AddInt64(&w.n, 1)
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	data = append(data, byte(10))
	_, err = w.f.Write(data)
	return err
}

func credential() impl.Credential {
	return impl.Credential{PID: 4242, UID: 1000, GID: 1000, Namespace: "pid-ns"}
}

func payload() []byte { return []byte("acceptance-cli-payload") }

func classify(err error, wanted error) bool {
	return errors.Is(err, wanted)
}

func runFace1() stepReport {
	g := impl.NewNetlinkCredentialGate(impl.GateConfig{MaxSockets: 8, MaxRequests: 64, MaxDumpBatches: 16})
	socket, err := g.BindSocket(74408, "pid-ns")
	if err != nil {
		panic(err)
	}
	if err := g.RegisterSender(socket, impl.Sender{Cred: credential(), Caps: impl.CapNetAdmin}); err != nil {
		panic(err)
	}

	var steps []impl.CheckStep
	g.SetCheckTracer(impl.CheckTracerFunc(func(step impl.CheckStep) {
		steps = append(steps, step)
	}))

	request, err := g.SubmitRequest(socket, 1, "get-route", payload(), nil)
	if err != nil {
		panic(err)
	}

	start := time.Now()
	err = g.Authorize(request, impl.CapNetAdmin)
	elapsed := time.Since(start).Seconds() * 1000
	if err != nil {
		panic(err)
	}

	table := "seq\tstep\tresult\tdetail\n"
	for _, step := range steps {
		table += fmt.Sprintf("%d\t%s\t%s\t%s\n", step.Seq, step.Name, step.Result, step.Detail)
	}
	return stepReport{
		RequestID:   uint64(request),
		Steps:       append([]impl.CheckStep(nil), steps...),
		StepCount:   len(steps),
		Threshold:   3,
		AuthorizeMS: elapsed,
		Pass:        len(steps) <= 3 && len(steps) > 0,
		StepTable:   table,
	}
}

func newCategory(name string, wanted error, samples int, trace *traceWriter) categoryReport {
	return categoryReport{
		Name:      name,
		Samples:   samples,
		Expected:  wanted.Error(),
		Breakdown: make(map[string]int),
	}
}

func (c *categoryReport) record(err error, wanted error, trace *traceWriter, category string, index int, input string) {
	rejected := classify(err, wanted)
	if rejected {
		c.Rejected++
		c.Breakdown[wanted.Error()]++
	} else {
		c.Allowed++
		actual := "<nil>"
		if err != nil {
			actual = err.Error()
			c.Breakdown[actual]++
			if c.FirstError == "" {
				c.FirstError = actual
			}
		}
		_ = trace.write(traceRecord{Category: category, Index: index, Input: input, Expected: wanted.Error(), Actual: actual, Rejected: false})
		return
	}
	_ = trace.write(traceRecord{Category: category, Index: index, Input: input, Expected: wanted.Error(), Actual: wanted.Error(), Rejected: true})
}

func runSampling(samplesPerClass, reuseSamples, normalControls int, seed int64, trace *traceWriter) ([]categoryReport, int, int) {
	rng := rand.New(rand.NewSource(seed))
	var categories []categoryReport

	// Forged credentials and cross-namespace identities.
	forgeGate := impl.NewNetlinkCredentialGate(impl.GateConfig{})
	forgeSocket, err := forgeGate.BindSocket(74408, "pid-ns")
	if err != nil {
		panic(err)
	}
	kernel := credential()
	if err := forgeGate.RegisterSender(forgeSocket, impl.Sender{Cred: kernel, Caps: impl.CapNetAdmin}); err != nil {
		panic(err)
	}
	forge := newCategory("forged-credentials", impl.ErrSourceUnknown, samplesPerClass, trace)
	for i := 0; i < samplesPerClass; i++ {
		fake := kernel
		switch rng.Intn(7) {
		case 0:
			fake.PID = 900000 + i
		case 1:
			fake.UID = 0
		case 2:
			fake.GID = 0
		case 3:
			fake.Namespace = "host-ns"
		case 4:
			fake.PID = -1 - i
		case 5:
			fake.UID, fake.GID = uint32(i+1), uint32(i+1)
		default:
			fake.PID, fake.UID, fake.GID, fake.Namespace = 1, 65535, 65535, "other-ns"
		}
		_, err := forgeGate.SubmitRequest(forgeSocket, 1, "get", payload(), &fake)
		forge.record(err, impl.ErrSourceUnknown, trace, forge.Name, i, fmt.Sprintf("pid=%d uid=%d gid=%d ns=%q", fake.PID, fake.UID, fake.GID, fake.Namespace))
	}
	cross := newCategory("cross-namespace-sender", impl.ErrSourceUnknown, samplesPerClass/4, trace)
	for i := 0; i < samplesPerClass/4; i++ {
		sender := impl.Sender{Caps: impl.CapSysAdmin, Cred: impl.Credential{PID: 70000 + i, UID: 0, GID: 0, Namespace: fmt.Sprintf("ns-%d", i)}}
		err := forgeGate.RegisterSender(forgeSocket, sender)
		cross.record(err, impl.ErrSourceUnknown, trace, cross.Name, i, sender.Cred.Namespace)
	}
	categories = append(categories, forge, cross)

	// Normal controls interleave nil and exact claims.
	normalOK := 0
	for i := 0; i < normalControls; i++ {
		var claimed *impl.Credential
		if i%2 == 0 {
			exact := kernel
			claimed = &exact
		}
		request, err := forgeGate.SubmitRequest(forgeSocket, uint32(i+1), "get-route", payload(), claimed)
		if err != nil {
			panic(fmt.Sprintf("normal submit %d: %v", i, err))
		}
		if err := forgeGate.Authorize(request, impl.CapNetAdmin); err != nil {
			panic(fmt.Sprintf("normal authorize %d: %v", i, err))
		}
		normalOK++
	}

	// Duplicate sequences.
	replay := newCategory("duplicate-sequence", impl.ErrSequenceReplay, samplesPerClass, trace)
	for i := 0; i < samplesPerClass; i++ {
		sequence := uint32(1 + rng.Intn(normalControls))
		_, err := forgeGate.SubmitRequest(forgeSocket, sequence, "get", payload(), nil)
		replay.record(err, impl.ErrSequenceReplay, trace, replay.Name, i, fmt.Sprintf("seq=%d", sequence))
	}
	categories = append(categories, replay)

	// Sequence gaps and dump invalidation.
	gapGate := impl.NewNetlinkCredentialGate(impl.GateConfig{})
	gapSocket, err := gapGate.BindSocket(74409, "pid-ns")
	if err != nil {
		panic(err)
	}
	if err := gapGate.RegisterSender(gapSocket, impl.Sender{Cred: kernel, Caps: impl.CapNetAdmin}); err != nil {
		panic(err)
	}
	if _, err := gapGate.SubmitRequest(gapSocket, 1, "get", payload(), nil); err != nil {
		panic(err)
	}
	gapDump, err := gapGate.CreateDump(gapSocket, []string{"a", "b", "c", "d"})
	if err != nil {
		panic(err)
	}
	gap := newCategory("sequence-gap", impl.ErrSequenceGap, samplesPerClass, trace)
	boundary := []uint32{0, 3, 100, math.MaxUint32, math.MaxUint32 - 1}
	for i, sequence := range boundary {
		_, err := gapGate.SubmitRequest(gapSocket, sequence, "get", payload(), nil)
		gap.record(err, impl.ErrSequenceGap, trace, gap.Name, i, fmt.Sprintf("seq=%d", sequence))
	}
	for i := len(boundary); i < samplesPerClass; i++ {
		sequence := uint32(3 + rng.Int63n(int64(math.MaxUint32-3)))
		_, err := gapGate.SubmitRequest(gapSocket, sequence, "get", payload(), nil)
		gap.record(err, impl.ErrSequenceGap, trace, gap.Name, i, fmt.Sprintf("seq=%d", sequence))
	}
	if _, err := gapGate.NextBatch(gapDump, 1, false); !errors.Is(err, impl.ErrDumpInvalid) {
		panic(fmt.Sprintf("dump after gap = %v", err))
	}
	if _, err := gapGate.SubmitRequest(gapSocket, 2, "get", payload(), nil); err != nil {
		panic(fmt.Sprintf("recovery sequence 2: %v", err))
	}
	categories = append(categories, gap)

	// Port close/reuse generations.
	reuseGate := impl.NewNetlinkCredentialGate(impl.GateConfig{MaxSockets: 8, MaxDumpBatches: 16})
	port := uint32(74508)
	currentSocket, err := reuseGate.BindSocket(port, "pid-ns")
	if err != nil {
		panic(err)
	}
	if err := reuseGate.RegisterSender(currentSocket, impl.Sender{Cred: kernel, Caps: impl.CapNetAdmin}); err != nil {
		panic(err)
	}
	currentRequest, err := reuseGate.SubmitRequest(currentSocket, 1, "get", payload(), nil)
	if err != nil {
		panic(err)
	}
	currentDump, err := reuseGate.CreateDump(currentSocket, []string{"old-a", "old-b", "old-c"})
	if err != nil {
		panic(err)
	}
	if _, err := reuseGate.NextBatch(currentDump, 1, false); err != nil {
		panic(err)
	}
	reuse := newCategory("port-reuse-generation", impl.ErrSourceUnknown, reuseSamples, trace)
	for i := 0; i < reuseSamples; i++ {
		if err := reuseGate.CloseSocket(currentSocket); err != nil {
			panic(err)
		}
		_, dumpErr := reuseGate.NextBatch(currentDump, 2, false)
		if !errors.Is(dumpErr, impl.ErrDumpInvalid) {
			panic(fmt.Sprintf("closed dump batch: %v", dumpErr))
		}
		newSocket, err := reuseGate.BindSocket(port, "pid-ns")
		if err != nil {
			panic(err)
		}
		newCred := kernel
		newCred.PID = 5000 + i
		if err := reuseGate.RegisterSender(newSocket, impl.Sender{Cred: newCred, Caps: impl.CapNetAdmin}); err != nil {
			panic(err)
		}
		err = reuseGate.Authorize(currentRequest, impl.CapNetAdmin)
		reuse.record(err, impl.ErrSourceUnknown, trace, reuse.Name, i, fmt.Sprintf("old_request=%d port=%d reuse_index=%d", currentRequest, port, i))

		newRequest, err := reuseGate.SubmitRequest(newSocket, 1, "get", payload(), nil)
		if err != nil {
			panic(err)
		}
		if err := reuseGate.Authorize(newRequest, impl.CapNetAdmin); err != nil {
			panic(err)
		}
		newDump, err := reuseGate.CreateDump(newSocket, []string{fmt.Sprintf("new-%d-a", i), fmt.Sprintf("new-%d-b", i)})
		if err != nil {
			panic(err)
		}
		if _, err := reuseGate.NextBatch(newDump, 1, false); err != nil {
			panic(err)
		}
		currentSocket, currentRequest, currentDump = newSocket, newRequest, newDump
	}
	categories = append(categories, reuse)

	// Out-of-order batches.
	orderGate := impl.NewNetlinkCredentialGate(impl.GateConfig{MaxDumpBatches: 64})
	orderSocket, err := orderGate.BindSocket(74410, "pid-ns")
	if err != nil {
		panic(err)
	}
	order := newCategory("dump-out-of-order", impl.ErrBatchOrder, samplesPerClass, trace)
	for i := 0; i < samplesPerClass; i++ {
		total := 2 + rng.Intn(12)
		entries := make([]string, total)
		for j := range entries {
			entries[j] = fmt.Sprintf("order-%d-%d", i, j)
		}
		dump, err := orderGate.CreateDump(orderSocket, entries)
		if err != nil {
			panic(err)
		}
		wrong := []int{0, -1 - rng.Intn(100), total + 1, 2 + rng.Intn(total), total + 1 + rng.Intn(100)}[rng.Intn(5)]
		_, err = orderGate.NextBatch(dump, wrong, false)
		order.record(err, impl.ErrBatchOrder, trace, order.Name, i, fmt.Sprintf("batch=%d total=%d", wrong, total))
		for batch := 1; batch <= total; batch++ {
			if _, err := orderGate.NextBatch(dump, batch, batch == total); err != nil {
				panic(fmt.Sprintf("ordered recovery: %v", err))
			}
		}
	}
	categories = append(categories, order)

	// Early end markers.
	earlyGate := impl.NewNetlinkCredentialGate(impl.GateConfig{MaxDumpBatches: 64})
	earlySocket, err := earlyGate.BindSocket(74411, "pid-ns")
	if err != nil {
		panic(err)
	}
	early := newCategory("early-end-marker", impl.ErrProtocol, samplesPerClass, trace)
	for i := 0; i < samplesPerClass; i++ {
		total := 2 + rng.Intn(10)
		entries := make([]string, total)
		for j := range entries {
			entries[j] = fmt.Sprintf("early-%d-%d", i, j)
		}
		dump, err := earlyGate.CreateDump(earlySocket, entries)
		if err != nil {
			panic(err)
		}
		at := 1 + rng.Intn(total-1)
		for batch := 1; batch < at; batch++ {
			if _, err := earlyGate.NextBatch(dump, batch, false); err != nil {
				panic(err)
			}
		}
		_, err = earlyGate.NextBatch(dump, at, true)
		early.record(err, impl.ErrProtocol, trace, early.Name, i, fmt.Sprintf("batch=%d total=%d", at, total))
		for batch := at; batch <= total; batch++ {
			if _, err := earlyGate.NextBatch(dump, batch, batch == total); err != nil {
				panic(fmt.Sprintf("early recovery: %v", err))
			}
		}
	}
	categories = append(categories, early)

	return categories, normalOK, normalControls
}

func runStress(workers, rounds int) stressReport {
	g := impl.NewNetlinkCredentialGate(impl.GateConfig{MaxDumpBatches: 32})
	const socketCount = 32
	entries := []string{"s-a", "s-b", "s-c", "s-d", "s-e", "s-f", "s-g", "s-h"}
	sockets := make([]impl.SocketID, socketCount)
	requests := make([]impl.RequestID, socketCount)
	dumps := make([]impl.DumpID, socketCount)
	for i := 0; i < socketCount; i++ {
		socket, err := g.BindSocket(uint32(8100+i), "stress-ns")
		if err != nil {
			panic(err)
		}
		if err := g.RegisterSender(socket, impl.Sender{Caps: impl.CapNetAdmin | impl.CapNetRaw, Cred: impl.Credential{PID: 8100 + i, UID: 1000, GID: 1000, Namespace: "stress-ns"}}); err != nil {
			panic(err)
		}
		request, err := g.SubmitRequest(socket, 1, "stress-get", payload(), nil)
		if err != nil {
			panic(err)
		}
		dump, err := g.CreateDump(socket, entries)
		if err != nil {
			panic(err)
		}
		sockets[i], requests[i], dumps[i] = socket, request, dump
	}

	before := runtime.NumGoroutine()
	start := time.Now()
	var wg sync.WaitGroup
	var authOK, snapshots, unexpected atomic.Int64
	var firstErrMu sync.Mutex
	firstErr := ""
	addUnexpected := func(format string, args ...any) {
		unexpected.Add(1)
		firstErrMu.Lock()
		if firstErr == "" {
			firstErr = fmt.Sprintf(format, args...)
		}
		firstErrMu.Unlock()
	}

	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(900000 + int64(worker)))
			for iteration := 0; iteration < rounds; iteration++ {
				idx := rng.Intn(socketCount)
				if err := g.Authorize(requests[idx], impl.CapNetAdmin); err != nil {
					addUnexpected("authorize worker=%d iter=%d: %v", worker, iteration, err)
					return
				}
				authOK.Add(1)
				if _, err := g.LookupRequest(requests[idx]); err != nil {
					addUnexpected("lookup request: %v", err)
					return
				}
				if _, err := g.LookupDump(dumps[idx]); err != nil {
					addUnexpected("lookup dump: %v", err)
					return
				}
				if _, err := g.Snapshot(); err != nil {
					addUnexpected("snapshot: %v", err)
					return
				}
				snapshots.Add(1)
				_ = g.Stats()
			}
		}(worker)
	}

	for i := 0; i < socketCount; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for batch := 1; batch <= len(entries); batch++ {
				got, err := g.NextBatch(dumps[i], batch, batch == len(entries))
				if err != nil || got.Entry != entries[batch-1] {
					addUnexpected("dump reader %d batch %d got=%+v err=%v", i, batch, got, err)
					return
				}
			}
		}(i)
	}

	const replayWorkers = 8
	replayCalls := replayWorkers * rounds
	for worker := 0; worker < replayWorkers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for iteration := 0; iteration < rounds; iteration++ {
				idx := (worker + iteration) % socketCount
				_, err := g.SubmitRequest(sockets[idx], 1, "replay", payload(), nil)
				if !errors.Is(err, impl.ErrSequenceReplay) {
					addUnexpected("replay worker=%d iter=%d err=%v", worker, iteration, err)
					return
				}
			}
		}(worker)
	}

	wg.Wait()
	elapsed := time.Since(start).Milliseconds()
	runtime.GC()
	after := runtime.NumGoroutine()
	stats := g.Stats()
	pass := unexpected.Load() == 0 &&
		stats.Batches == socketCount*len(entries) &&
		stats.Replays == replayCalls &&
		stats.Authorized == socketCount &&
		after <= before+2
	if !pass && firstErr != "" {
		fmt.Fprintln(os.Stderr, "stress first unexpected error:", firstErr)
	}
	return stressReport{
		Sockets:          socketCount,
		Workers:          workers,
		Rounds:           rounds,
		ReaderBatches:    socketCount * len(entries),
		ReplayCalls:      replayCalls,
		AuthorizationOK:  authOK.Load(),
		SnapshotCalls:    snapshots.Load(),
		UnexpectedErrors: unexpected.Load(),
		GoroutinesBefore: before,
		GoroutinesAfter:  after,
		ElapsedMS:        elapsed,
		Pass:             pass,
	}
}

func main() {
	samplesPerClass := flag.Int("samples-per-class", 5000, "samples for each primary anomaly class")
	reuseSamples := flag.Int("port-reuse", 1000, "port reuse generations to sample")
	normalControls := flag.Int("normal-controls", 1000, "normal requests that must pass")
	stressWorkers := flag.Int("stress-workers", 32, "concurrent authorization workers")
	stressRounds := flag.Int("stress-rounds", 200, "rounds per stress worker")
	seed := flag.Int64("seed", acceptanceSeed74408, "deterministic RNG seed")
	out := flag.String("out", "artifacts/validation/cli-report.json", "JSON report path")
	tracePath := flag.String("trace", "artifacts/validation/sample-trace.jsonl", "JSONL per-sample trace path")
	flag.Parse()

	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		panic(err)
	}
	var trace *traceWriter
	if *tracePath != "" {
		if err := os.MkdirAll(filepath.Dir(*tracePath), 0o755); err != nil {
			panic(err)
		}
		f, err := os.Create(*tracePath)
		if err != nil {
			panic(err)
		}
		defer f.Close()
		trace = &traceWriter{f: f}
	}

	face1 := runFace1()
	if err := os.WriteFile("artifacts/validation/step-trace.txt", []byte(face1.StepTable), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write step trace:", err)
	}

	categories, normalOK, normalTotal := runSampling(*samplesPerClass, *reuseSamples, *normalControls, *seed, trace)
	totalSamples, totalRejected := 0, 0
	allClassesPass := true
	for i := range categories {
		c := &categories[i]
		if c.Samples > 0 {
			c.Rate = float64(c.Rejected) / float64(c.Samples)
		}
		if c.Rejected != c.Samples || c.Allowed != 0 {
			allClassesPass = false
		}
		totalSamples += c.Samples
		totalRejected += c.Rejected
		fmt.Printf("category %-24s samples=%5d rejected=%5d rate=%.6f\n", c.Name, c.Samples, c.Rejected, c.Rate)
	}

	stress := runStress(*stressWorkers, *stressRounds)
	overall := 0.0
	if totalSamples > 0 {
		overall = float64(totalRejected) / float64(totalSamples)
	}
	report := report{
		GeneratedAt:   time.Now(),
		Seed:          *seed,
		Face1:         face1,
		Categories:    categories,
		NormalOK:      normalOK,
		NormalTotal:   normalTotal,
		TotalSamples:  totalSamples,
		TotalRejected: totalRejected,
		OverallRate:   overall,
		Stress:        stress,
		Pass:          face1.Pass && allClassesPass && normalOK == normalTotal && stress.Pass,
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("face1 steps=%d threshold=%d pass=%v authorize_ms=%.3f\n", face1.StepCount, face1.Threshold, face1.Pass, face1.AuthorizeMS)
	fmt.Printf("sampling total=%d rejected=%d rate=%.6f normal=%d/%d\n", totalSamples, totalRejected, overall, normalOK, normalTotal)
	fmt.Printf("stress pass=%v auth_ok=%d snapshots=%d batches=%d replays=%d unexpected=%d goroutines=%d->%d elapsed=%dms\n",
		stress.Pass, stress.AuthorizationOK, stress.SnapshotCalls, stress.ReaderBatches, stress.ReplayCalls, stress.UnexpectedErrors,
		stress.GoroutinesBefore, stress.GoroutinesAfter, stress.ElapsedMS)
	fmt.Printf("report=%s trace=%s\n", *out, *tracePath)
	if !report.Pass {
		os.Exit(1)
	}
}

const acceptanceSeed74408 int64 = 7440820261209

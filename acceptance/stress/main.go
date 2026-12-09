package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-auth-11"
)

const fixedClock = "2026-12-09T09:00:00Z"

type wireEntry struct {
	version    uint16
	configID   uint8
	publicName string
	publicKey  []byte
	suites     []uint16
}

func appendUint16(dst []byte, value uint16) []byte {
	return append(dst, byte(value>>8), byte(value))
}

func encodeEntry(entry wireEntry) []byte {
	body := make([]byte, 0, 64)
	body = append(body, entry.configID, byte(len(entry.publicName)), byte(len(entry.publicName)))
	body = append(body, entry.publicName...)
	body = appendUint16(body, uint16(len(entry.publicKey)))
	body = append(body, entry.publicKey...)
	body = append(body, byte(len(entry.suites)))
	for _, suite := range entry.suites {
		body = appendUint16(body, suite)
	}
	out := make([]byte, 0, 4+len(body))
	out = appendUint16(out, entry.version)
	out = appendUint16(out, uint16(len(body)))
	return append(out, body...)
}

func encodeList(entries ...wireEntry) []byte {
	payload := make([]byte, 0, 128)
	for _, entry := range entries {
		payload = append(payload, encodeEntry(entry)...)
	}
	out := make([]byte, 0, 2+len(payload))
	out = appendUint16(out, uint16(len(payload)))
	return append(out, payload...)
}

func stableEntries(gen int64) []wireEntry {
	key := func(name string) []byte { return []byte("public-key-" + name) }
	return []wireEntry{
		{version: 0xfe0c, configID: 1, publicName: "alpha.example.net", publicKey: key("alpha.example.net"), suites: []uint16{0x1301, 0x1302}},
		{version: 0xfe0d, configID: 2, publicName: "alpha.example.net", publicKey: key("alpha.example.net"), suites: []uint16{0x1301, 0x1302}},
		{version: 0xfe0c, configID: 3, publicName: "beta.example.net", publicKey: key("beta.example.net"), suites: []uint16{0x1301, 0x1302}},
		{version: 0xfe0d, configID: 4, publicName: "beta.example.net", publicKey: key("beta.example.net"), suites: []uint16{0x1301, 0x1302}},
		{version: 0xfe0c, configID: 5, publicName: "gamma.example.net", publicKey: key("gamma.example.net"), suites: []uint16{0x1301, 0x1302}},
		{version: 0xfe0d, configID: 6, publicName: "gamma.example.net", publicKey: key("gamma.example.net"), suites: []uint16{0x1301, 0x1302}},
		{version: 0xfe0d, configID: 7, publicName: fmt.Sprintf("rot-%d.example.net", gen), publicKey: key(fmt.Sprintf("rot-%d.example.net", gen)), suites: []uint16{0x1301}},
	}
}

func overLimitEntries(bound int) []wireEntry {
	entries := make([]wireEntry, 0, bound+1)
	for i := 0; i < bound+1; i++ {
		name := fmt.Sprintf("limit-%d.example.net", i)
		entries = append(entries, wireEntry{
			version:    0xfe0d,
			configID:   uint8(i + 1),
			publicName: name,
			publicKey:  []byte("limit-key-" + name),
			suites:     []uint16{0x1301},
		})
	}
	return entries
}

type traceEvent struct {
	Seq        int64  `json:"seq"`
	TSNanos    int64  `json:"ts_nanos"`
	Worker     int    `json:"worker"`
	Kind       string `json:"kind"`
	Outer      string `json:"outer,omitempty"`
	Generation int    `json:"generation,omitempty"`
	OK         bool   `json:"ok"`
	Err        string `json:"err,omitempty"`
	PublicName string `json:"public_name,omitempty"`
	Version    uint16 `json:"version,omitempty"`
	ConfigID   uint8  `json:"config_id,omitempty"`
	Violation  int    `json:"violation,omitempty"`
}

type traceLogger struct {
	mu   sync.Mutex
	file *os.File
	enc  *json.Encoder
	seq  atomic.Int64
}

func newTraceLogger(path string) (*traceLogger, error) {
	if path == "" {
		return nil, nil
	}
	file, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &traceLogger{file: file, enc: json.NewEncoder(file)}, nil
}

func (t *traceLogger) close() {
	if t == nil || t.file == nil {
		return
	}
	_ = t.file.Close()
}

func (t *traceLogger) emit(event traceEvent) {
	if t == nil || t.enc == nil {
		return
	}
	event.Seq = t.seq.Add(1)
	event.TSNanos = time.Now().UnixNano()
	t.mu.Lock()
	defer t.mu.Unlock()
	_ = t.enc.Encode(event)
}

type counters struct {
	rotationAttempts     atomic.Int64
	rotationAccepted     atomic.Int64
	rotationLinearReject atomic.Int64
	rotationErrors       atomic.Int64
	selectCalls          atomic.Int64
	selectOK             atomic.Int64
	bindingViolations    atomic.Int64
	historyViolations    atomic.Int64
	decisionErrors       atomic.Int64
	suffixProbes         atomic.Int64
	suffixCorrect        atomic.Int64
	suffixUnexpected     atomic.Int64
	nameProbes           atomic.Int64
	nameCorrect          atomic.Int64
	nameUnexpected       atomic.Int64
	limitAttempts        atomic.Int64
	limitRejected        atomic.Int64
	limitBad             atomic.Int64
	traceEvents          atomic.Int64
}

type report struct {
	Tool                   string   `json:"tool"`
	GeneratedAt            string   `json:"generated_at"`
	DurationMS             int64    `json:"duration_ms"`
	Workers                int      `json:"workers"`
	Iterations             int      `json:"iterations"`
	Limiters               int      `json:"limiters"`
	LimitAttemptsPerWorker int      `json:"limit_attempts_per_worker"`
	ConfigBound            int      `json:"config_bound"`
	RotationAttempts       int64    `json:"rotation_attempts"`
	RotationAccepted       int64    `json:"rotation_accepted"`
	RotationLinearRejected int64    `json:"rotation_linear_rejected"`
	RotationErrors         int64    `json:"rotation_errors"`
	SelectCalls            int64    `json:"select_calls"`
	SelectOK               int64    `json:"select_ok"`
	BindingViolations      int64    `json:"binding_violations"`
	HistoryViolations      int64    `json:"history_violations"`
	DecisionErrors         int64    `json:"decision_errors"`
	SuffixProbes           int64    `json:"suffix_probes"`
	SuffixCorrect          int64    `json:"suffix_correct"`
	SuffixUnexpected       int64    `json:"suffix_unexpected"`
	NameProbes             int64    `json:"name_probes"`
	NameCorrect            int64    `json:"name_correct"`
	NameUnexpected         int64    `json:"name_unexpected"`
	LimitAttempts          int64    `json:"limit_attempts"`
	LimitRejected          int64    `json:"limit_rejected"`
	LimitBad               int64    `json:"limit_bad"`
	SeqLimitAttempts       int      `json:"seq_limit_attempts"`
	SeqLimitRejected       int      `json:"seq_limit_rejected"`
	GoroutinesBefore       int      `json:"goroutines_before"`
	GoroutinesAfter        int      `json:"goroutines_after"`
	TracePath              string   `json:"trace_path,omitempty"`
	TraceEvents            int64    `json:"trace_events"`
	Pass                   bool     `json:"pass"`
	Failures               []string `json:"failures"`
}

func goroutineCount() int {
	runtime.GC()
	runtime.Gosched()
	time.Sleep(10 * time.Millisecond)
	runtime.GC()
	return runtime.NumGoroutine()
}

func main() {
	workers := flag.Int("workers", 64, "number of concurrent rotate+sample workers")
	iterations := flag.Int("iterations", 200, "iterations per worker")
	limiters := flag.Int("limiters", 16, "concurrent over-limit attack goroutines")
	limitAttempts := flag.Int("limit-attempts", 40, "over-limit attempts per limiter")
	configBound := flag.Int("config-bound", 8, "gate MaxConfigEntries bound")
	tracePath := flag.String("trace", "", "JSONL trace output path")
	reportPath := flag.String("report", "", "JSON report output path")
	flag.Parse()

	clock, err := time.Parse(time.RFC3339, fixedClock)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bad fixed clock: %v\n", err)
		os.Exit(2)
	}
	gate, err := impl.NewTLSECHRetryConfigGate(impl.TLSECHConfig{
		MaxConfigEntries: *configBound,
		MaxRetryEntries:  8,
		MaxPublicNameLen: 64,
		MaxRetryLifetime: 5 * time.Minute,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "gate construction failed: %v\n", err)
		os.Exit(2)
	}
	gate.SetNow(clock)

	tracer, err := newTraceLogger(*tracePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "trace open failed: %v\n", err)
		os.Exit(2)
	}
	defer tracer.close()

	baseData := encodeList(stableEntries(1)...)
	if err := gate.InstallConfigList(1, baseData); err != nil {
		fmt.Fprintf(os.Stderr, "base install failed: %v\n", err)
		os.Exit(2)
	}

	beforeGoroutines := goroutineCount()
	start := time.Now()
	var c counters
	var genSeq atomic.Int64
	genSeq.Store(1)
	var limitSeq atomic.Int64

	names := []string{"alpha.example.net", "beta.example.net", "gamma.example.net"}
	startBarrier := make(chan struct{})
	var wg sync.WaitGroup

	for worker := 0; worker < *workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-startBarrier
			for i := 0; i < *iterations; i++ {
				gen := int(genSeq.Add(1))
				rotationErr := gate.InstallConfigList(gen, encodeList(stableEntries(int64(gen))...))
				c.rotationAttempts.Add(1)
				switch {
				case rotationErr == nil:
					c.rotationAccepted.Add(1)
					tracer.emit(traceEvent{Worker: worker, Kind: "rotation", Generation: gen, OK: true})
				case errors.Is(rotationErr, impl.ErrGenerationRollback), errors.Is(rotationErr, impl.ErrDuplicateGeneration):
					c.rotationLinearReject.Add(1)
					tracer.emit(traceEvent{Worker: worker, Kind: "rotation", Generation: gen, OK: false, Err: rotationErr.Error()})
				default:
					c.rotationErrors.Add(1)
					tracer.emit(traceEvent{Worker: worker, Kind: "rotation", Generation: gen, OK: false, Err: rotationErr.Error(), Violation: 1})
				}

				outer := names[(worker+i)%len(names)]
				selection, selectErr := gate.Select(outer, []uint16{0xfe0c, 0xfe0d})
				c.selectCalls.Add(1)
				if selectErr != nil {
					c.decisionErrors.Add(1)
					tracer.emit(traceEvent{Worker: worker, Kind: "select", Outer: outer, OK: false, Err: selectErr.Error(), Violation: 1})
				} else {
					c.selectOK.Add(1)
					violation := 0
					if selection.PublicName != outer || selection.OuterSNI != outer {
						c.bindingViolations.Add(1)
						violation = 1
					}
					historyOK := false
					if configs, ok := gate.ConfigList(selection.Generation); ok {
						for _, entry := range configs {
							if entry.PublicName == outer && entry.Version == selection.Version && entry.ConfigID == selection.ConfigID {
								historyOK = true
								break
							}
						}
					}
					if !historyOK {
						c.historyViolations.Add(1)
						violation = 1
					}
					tracer.emit(traceEvent{
						Worker: worker, Kind: "select", Outer: outer,
						Generation: selection.Generation, OK: violation == 0,
						PublicName: selection.PublicName, Version: selection.Version,
						ConfigID: selection.ConfigID, Violation: violation,
					})
				}

				if i%25 == 24 {
					c.suffixProbes.Add(1)
					_, probeErr := gate.Select("example.net", []uint16{0xfe0d})
					if errors.Is(probeErr, impl.ErrOuterSNIMismatch) {
						c.suffixCorrect.Add(1)
						tracer.emit(traceEvent{Worker: worker, Kind: "probe_suffix", Outer: "example.net", OK: true})
					} else {
						c.suffixUnexpected.Add(1)
						tracer.emit(traceEvent{Worker: worker, Kind: "probe_suffix", Outer: "example.net", OK: false, Err: fmt.Sprint(probeErr), Violation: 1})
					}
				}
				if i%25 == 23 {
					c.nameProbes.Add(1)
					_, probeErr := gate.Select("Alpha.Example.Net", []uint16{0xfe0d})
					if errors.Is(probeErr, impl.ErrInvalidPublicName) {
						c.nameCorrect.Add(1)
						tracer.emit(traceEvent{Worker: worker, Kind: "probe_name", Outer: "Alpha.Example.Net", OK: true})
					} else {
						c.nameUnexpected.Add(1)
						tracer.emit(traceEvent{Worker: worker, Kind: "probe_name", Outer: "Alpha.Example.Net", OK: false, Err: fmt.Sprint(probeErr), Violation: 1})
					}
				}
			}
		}(worker)
	}

	overLimitData := encodeList(overLimitEntries(*configBound)...)
	for limiter := 0; limiter < *limiters; limiter++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-startBarrier
			for i := 0; i < *limitAttempts; i++ {
				gen := int(limitSeq.Add(1_000_000))
				err := gate.InstallConfigList(gen, overLimitData)
				c.limitAttempts.Add(1)
				if errors.Is(err, impl.ErrConfigListLimit) {
					c.limitRejected.Add(1)
					tracer.emit(traceEvent{Worker: worker, Kind: "limit", Generation: gen, OK: true})
				} else {
					c.limitBad.Add(1)
					tracer.emit(traceEvent{Worker: worker, Kind: "limit", Generation: gen, OK: false, Err: fmt.Sprint(err), Violation: 1})
				}
			}
		}(limiter)
	}

	close(startBarrier)
	wg.Wait()
	durationMS := time.Since(start).Milliseconds()

	seqAttempts, seqRejected := 100, 0
	generationBeforeSeq := gate.CurrentGeneration()
	for i := 0; i < seqAttempts; i++ {
		err := gate.InstallConfigList(9_000_000+i, overLimitData)
		if errors.Is(err, impl.ErrConfigListLimit) {
			seqRejected++
		}
		tracer.emit(traceEvent{Worker: -1, Kind: "seq_limit", Generation: 9_000_000 + i, OK: errors.Is(err, impl.ErrConfigListLimit)})
	}
	generationAfterSeq := gate.CurrentGeneration()

	afterGoroutines := goroutineCount()

	failures := make([]string, 0)
	if c.bindingViolations.Load() != 0 {
		failures = append(failures, fmt.Sprintf("binding violations=%d", c.bindingViolations.Load()))
	}
	if c.historyViolations.Load() != 0 {
		failures = append(failures, fmt.Sprintf("history invariant violations=%d", c.historyViolations.Load()))
	}
	if c.decisionErrors.Load() != 0 {
		failures = append(failures, fmt.Sprintf("decision errors on stable names=%d", c.decisionErrors.Load()))
	}
	if c.suffixUnexpected.Load() != 0 || c.nameUnexpected.Load() != 0 {
		failures = append(failures, fmt.Sprintf("probe misclassification suffix=%d name=%d", c.suffixUnexpected.Load(), c.nameUnexpected.Load()))
	}
	if c.rotationErrors.Load() != 0 {
		failures = append(failures, fmt.Sprintf("unexpected rotation errors=%d", c.rotationErrors.Load()))
	}
	if c.limitBad.Load() != 0 || c.limitRejected.Load() != c.limitAttempts.Load() {
		failures = append(failures, fmt.Sprintf("concurrent limit rejection %d/%d (bad=%d)", c.limitRejected.Load(), c.limitAttempts.Load(), c.limitBad.Load()))
	}
	if seqRejected != seqAttempts {
		failures = append(failures, fmt.Sprintf("sequential limit rejection %d/%d", seqRejected, seqAttempts))
	}
	if generationAfterSeq != generationBeforeSeq {
		failures = append(failures, fmt.Sprintf("generation moved during limit storm %d -> %d", generationBeforeSeq, generationAfterSeq))
	}
	if afterGoroutines > beforeGoroutines+2 {
		failures = append(failures, fmt.Sprintf("goroutine leak suspect: before=%d after=%d", beforeGoroutines, afterGoroutines))
	}
	passed := len(failures) == 0

	rep := report{
		Tool:                   "uid74377-ech-64way-acceptance",
		GeneratedAt:            time.Now().UTC().Format(time.RFC3339),
		DurationMS:             durationMS,
		Workers:                *workers,
		Iterations:             *iterations,
		Limiters:               *limiters,
		LimitAttemptsPerWorker: *limitAttempts,
		ConfigBound:            *configBound,
		RotationAttempts:       c.rotationAttempts.Load(),
		RotationAccepted:       c.rotationAccepted.Load(),
		RotationLinearRejected: c.rotationLinearReject.Load(),
		RotationErrors:         c.rotationErrors.Load(),
		SelectCalls:            c.selectCalls.Load(),
		SelectOK:               c.selectOK.Load(),
		BindingViolations:      c.bindingViolations.Load(),
		HistoryViolations:      c.historyViolations.Load(),
		DecisionErrors:         c.decisionErrors.Load(),
		SuffixProbes:           c.suffixProbes.Load(),
		SuffixCorrect:          c.suffixCorrect.Load(),
		SuffixUnexpected:       c.suffixUnexpected.Load(),
		NameProbes:             c.nameProbes.Load(),
		NameCorrect:            c.nameCorrect.Load(),
		NameUnexpected:         c.nameUnexpected.Load(),
		LimitAttempts:          c.limitAttempts.Load(),
		LimitRejected:          c.limitRejected.Load(),
		LimitBad:               c.limitBad.Load(),
		SeqLimitAttempts:       seqAttempts,
		SeqLimitRejected:       seqRejected,
		GoroutinesBefore:       beforeGoroutines,
		GoroutinesAfter:        afterGoroutines,
		TracePath:              *tracePath,
		TraceEvents:            tracer.seq.Load(),
		Pass:                   passed,
		Failures:               failures,
	}

	summary, _ := json.MarshalIndent(rep, "", "  ")
	if *reportPath != "" {
		if err := os.WriteFile(*reportPath, summary, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "report write failed: %v\n", err)
			os.Exit(2)
		}
	}
	fmt.Println(string(summary))
	fmt.Printf("\n[SURFACE-1] exact outer==public binding: %d/%d selections clean, mismatches=%d\n",
		c.selectOK.Load(), c.selectCalls.Load(), c.bindingViolations.Load())
	fmt.Printf("[SURFACE-2] 64-way decision errors=%d; limit rejection concurrent=%d/%d sequential=%d/%d\n",
		c.decisionErrors.Load(), c.limitRejected.Load(), c.limitAttempts.Load(), seqRejected, seqAttempts)
	fmt.Printf("[STABILITY] goroutines %d -> %d; duration=%dms; trace_events=%d\n",
		beforeGoroutines, afterGoroutines, durationMS, tracer.seq.Load())
	if passed {
		fmt.Println("ACCEPTANCE PASS: both surfaces meet thresholds")
		return
	}
	fmt.Println("ACCEPTANCE FAIL:")
	for _, failure := range failures {
		fmt.Printf("  - %s\n", failure)
	}
	os.Exit(1)
}

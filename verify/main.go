package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"runtime/trace"
)

func main() {
	mode := flag.String("mode", "all", "run mode: face1|face2|stress|all")
	outDir := flag.String("outdir", "artifacts/acceptance", "directory for reports and traces")
	seed := flag.Int64("seed", 20261209, "deterministic sampling seed")
	stressWorkers := flag.Int("stress-workers", 64, "stress worker count")
	stressChallenges := flag.Int("stress-challenges", 64, "stress nonce/challenge count")
	stressSequence := flag.Int("stress-seq", 12, "ordered advances per challenge")
	stressRequests := flag.Int("stress-requests", 20000, "attack stream request count")
	flag.Parse()

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "create output directory: %v\n", err)
		os.Exit(2)
	}

	failed := false
	switch *mode {
	case "face1":
		failed = !runFace1CLI(*outDir)
	case "face2":
		failed = !runFace2CLI(*outDir, *seed)
	case "stories":
		failed = !runStoriesCLI(*outDir)
	case "stress":
		failed = !runStressCLI(*outDir, StressConfig{
			Workers:              *stressWorkers,
			Challenges:           *stressChallenges,
			SequencePerChallenge: *stressSequence,
			AttackRequests:       *stressRequests,
			Seed:                 *seed,
		})
	case "all":
		if !runFace1CLI(*outDir) {
			failed = true
		}
		if !runFace2CLI(*outDir, *seed) {
			failed = true
		}
		if !runStoriesCLI(*outDir) {
			failed = true
		}
		if !runStressCLI(*outDir, StressConfig{
			Workers:              *stressWorkers,
			Challenges:           *stressChallenges,
			SequencePerChallenge: *stressSequence,
			AttackRequests:       *stressRequests,
			Seed:                 *seed,
		}) {
			failed = true
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q\n", *mode)
		os.Exit(2)
	}

	if failed {
		fmt.Println("ACCEPTANCE_HARNESS_FAILED")
		os.Exit(1)
	}
	fmt.Println("ACCEPTANCE_HARNESS_OK")
}

func runFace1CLI(outDir string) bool {
	sink, err := newJSONLRecorder(filepath.Join(outDir, "request-trace-face1.jsonl"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "face1 trace recorder: %v\n", err)
		return false
	}
	report, err := RunFace1(sink)
	_ = sink.Close()
	if err != nil {
		fmt.Printf("FACE1 ERROR: %v\n", err)
		return false
	}
	fmt.Print(report.StepTable)
	fmt.Printf("FACE1 RESULT pass=%v billed_total=%d threshold<=%d replay=%s replay_billed=%d\n",
		report.Pass, report.BilledTotal, report.ThresholdMaxOperations, report.ReplayReason, report.ReplayBilledOperations)
	if err := writeJSONReport(filepath.Join(outDir, "face1-operation-count.json"), report); err != nil {
		fmt.Printf("FACE1 write json: %v\n", err)
		return false
	}
	if err := os.WriteFile(filepath.Join(outDir, "face1-operation-count.txt"), []byte(report.StepTable), 0o644); err != nil {
		fmt.Printf("FACE1 write txt: %v\n", err)
		return false
	}
	return report.Pass
}

func runStoriesCLI(outDir string) bool {
	report, err := RunStories()
	if err != nil {
		fmt.Printf("STORIES ERROR: %v\n", err)
		return false
	}
	fmt.Print(report.Table)
	fmt.Printf("STORIES RESULT pass=%v checks=%d/%d fixed\n", report.Pass, countFixed(report.Checks), len(report.Checks))
	if err := writeJSONReport(filepath.Join(outDir, "stories-reproduction.json"), report); err != nil {
		fmt.Printf("STORIES write json: %v\n", err)
		return false
	}
	if err := os.WriteFile(filepath.Join(outDir, "stories-reproduction.txt"), []byte(report.Table), 0o644); err != nil {
		fmt.Printf("STORIES write txt: %v\n", err)
		return false
	}
	return report.Pass
}

func countFixed(checks []StoryCheck) int {
	total := 0
	for _, check := range checks {
		if check.Fixed {
			total++
		}
	}
	return total
}

func runFace2CLI(outDir string, seed int64) bool {
	sink, err := newJSONLRecorder(filepath.Join(outDir, "request-trace.jsonl"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "face2 trace recorder: %v\n", err)
		return false
	}
	report, err := RunFace2(seed, sink)
	_ = sink.Close()
	if err != nil {
		fmt.Printf("FACE2 ERROR: %v\n", err)
		return false
	}
	fmt.Printf("FACE2 samples=%d matched=%d allowances=%d rejection_rate=%.6f elapsed=%dms pass=%v\n",
		report.SampleTotal, report.MatchedExpected, report.Allowances, report.OverallRejectRate, report.ElapsedMS, report.Pass)
	for _, category := range report.Categories {
		fmt.Printf("  %-28s n=%5d matched=%5d allow=%d rate=%.4f expected=%s breakdown=%v\n",
			category.Category, category.Samples, category.MatchedExpected, category.Allowances,
			category.RejectionRate, category.ExpectedError, category.Breakdown)
	}
	for _, check := range report.FunctionalChecks {
		fmt.Printf("  functional: %s\n", check)
	}
	if err := writeJSONReport(filepath.Join(outDir, "face2-sampling-10000.json"), report); err != nil {
		fmt.Printf("FACE2 write json: %v\n", err)
		return false
	}
	return report.Pass
}

func runStressCLI(outDir string, cfg StressConfig) bool {
	cpuFile, err := os.Create(filepath.Join(outDir, "stress-cpu.pprof"))
	if err != nil {
		fmt.Printf("stress cpu profile create: %v\n", err)
		return false
	}
	traceFile, err := os.Create(filepath.Join(outDir, "stress.trace"))
	if err != nil {
		fmt.Printf("stress trace create: %v\n", err)
		_ = cpuFile.Close()
		return false
	}
	if err := pprof.StartCPUProfile(cpuFile); err != nil {
		fmt.Printf("cpu profile start: %v\n", err)
	}
	if err := trace.Start(traceFile); err != nil {
		fmt.Printf("trace start: %v\n", err)
	}

	report, err := RunStress(cfg)
	trace.Stop()
	pprof.StopCPUProfile()
	_ = cpuFile.Close()
	_ = traceFile.Close()
	if err != nil {
		fmt.Printf("STRESS ERROR: %v\n", err)
		return false
	}

	heapFile, err := os.Create(filepath.Join(outDir, "stress-heap.pprof"))
	if err == nil {
		_ = pprof.WriteHeapProfile(heapFile)
		_ = heapFile.Close()
	}
	if err := writeJSONReport(filepath.Join(outDir, "stress-report.json"), report); err != nil {
		fmt.Printf("STRESS write json: %v\n", err)
		return false
	}
	fmt.Printf("STRESS total=%d authorized=%d replay=%d budget=%d policy=%d unexpected=%d\n",
		report.TotalRequests, report.Authorized, report.Replay, report.CounterBudget, report.PolicyRejections, report.UnexpectedErrors)
	fmt.Printf("STRESS phase1 winners=%d/%d nonces; latency p50=%dns p95=%dns p99=%dns max=%dns; goroutines %d->%d; elapsed=%dms pass=%v\n",
		report.Phase1WinnerPerNonce, cfg.Challenges, report.LatencyP50NS, report.LatencyP95NS, report.LatencyP99NS,
		report.MaxLatencyNS, report.GoroutinesBefore, report.GoroutinesAfter, report.ElapsedMS, report.Pass)
	for _, sample := range report.UnexpectedSamples {
		fmt.Printf("  unexpected: %s\n", sample)
	}
	return report.Pass
}

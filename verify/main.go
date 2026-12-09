package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
	"strings"
)

func runtimeNumGoroutine() int { return runtime.NumGoroutine() }

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func writeJSONL(path string, lines []SampleResult) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, ev := range lines {
		if err := enc.Encode(ev); err != nil {
			return err
		}
	}
	return nil
}

func run() int {
	mode := flag.String("mode", "all", "one of all|stories|face1|face2|edges|race|stress")
	outdir := flag.String("outdir", "artifacts/acceptance", "evidence output directory")
	seed := flag.Int64("seed", 20261209, "random seed")
	samples := flag.Int("samples", 10000, "face2 randomized samples")
	workers := flag.Int("workers", 64, "stress workers")
	requests := flag.Int("requests", 20000, "stress operations per worker-ish total")
	cpuProfile := flag.String("cpuprofile", "", "write CPU profile to path")
	memProfile := flag.String("memprofile", "", "write heap profile to path")
	mutexProfile := flag.String("mutexprofile", "", "write mutex profile to path")
	traceFile := flag.String("trace", "", "write Go execution trace to path")
	flag.Parse()

	if err := os.MkdirAll(*outdir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir outdir: %v\n", err)
		return 2
	}

	if *cpuProfile != "" {
		f, err := os.Create(*cpuProfile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cpu profile: %v\n", err)
			return 2
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			fmt.Fprintf(os.Stderr, "start cpu profile: %v\n", err)
			return 2
		}
		defer func() { pprof.StopCPUProfile(); f.Close() }()
	}
	if *traceFile != "" {
		f, err := os.Create(*traceFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "trace file: %v\n", err)
			return 2
		}
		if err := trace.Start(f); err != nil {
			fmt.Fprintf(os.Stderr, "start trace: %v\n", err)
			return 2
		}
		defer func() { trace.Stop(); f.Close() }()
	}

	pass := true
	var reportName string

	runStories := func() *StoryReport {
		r := RunStories()
		fmt.Println("== stories ==")
		fmt.Println(r.Table)
		fmt.Printf("stories pass=%v checks=%d\n\n", r.Pass, len(r.Checks))
		if err := writeJSON(filepath.Join(*outdir, "stories.json"), r); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		if !r.Pass {
			pass = false
		}
		return r
	}
	runFace1 := func() *Face1Report {
		r := RunFace1()
		fmt.Println("== face1 (snapshot/decision budget) ==")
		fmt.Println(r.StepTable)
		fmt.Printf("face1 pass=%v snaps=%d judg=%d maxSteps=%d violations=%v\n\n", r.Pass, r.Snapshots, r.Judgements, r.MaxSteps, r.Violations)
		if err := writeJSON(filepath.Join(*outdir, "face1.json"), r); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		if !r.Pass {
			pass = false
		}
		return r
	}
	runFace2 := func(n int) *Face2Report {
		r := RunFace2(n, *seed)
		fmt.Printf("== face2 samples=%d matched=%d mismatches=%d allowances=%d invariantViolations=%d elapsed=%dms pass=%v ==\n",
			r.Samples, r.Matched, r.Mismatches, r.Allowances, r.InvariantViolations, r.ElapsedMS, r.Pass)
		cats := make([]string, 0, len(r.Categories))
		for cat := range r.Categories {
			cats = append(cats, cat)
		}
		sortStrings(cats)
		for _, cat := range cats {
			cs := r.Categories[cat]
			fmt.Printf("  %-22s n=%5d matched=%5d allow=%d\n", cat, cs.Samples, cs.Matched, cs.Allowances)
		}
		for _, m := range r.FirstMismatches {
			fmt.Println("  MISMATCH", m)
		}
		if err := writeJSON(filepath.Join(*outdir, "face2.json"), r); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		if err := writeJSONL(filepath.Join(*outdir, "face2-samples.jsonl"), r.Events); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		if !r.Pass {
			pass = false
		}
		return r
	}
	runEdges := func() []Check {
		cs := RunEdges()
		fmt.Println("== edges ==")
		for _, c := range cs {
			mark := "PASS"
			if !c.Pass {
				mark = "FAIL"
				pass = false
			}
			fmt.Printf("[%s] %-34s %s\n", mark, c.ID, c.Detail)
		}
		fmt.Println()
		_ = writeJSON(filepath.Join(*outdir, "edges.json"), cs)
		return cs
	}
	runRace := func() []Check {
		cs := RunRaceScenarios()
		fmt.Println("== race scenarios ==")
		for _, c := range cs {
			mark := "PASS"
			if !c.Pass {
				mark = "FAIL"
				pass = false
			}
			fmt.Printf("[%s] %-34s %s\n", mark, c.ID, c.Detail)
		}
		fmt.Println()
		_ = writeJSON(filepath.Join(*outdir, "race.json"), cs)
		return cs
	}
	runStress := func() *StressReport {
		r := RunStress(StressConfig{Workers: *workers, Requests: *requests, Seed: *seed})
		fmt.Println("== mixed stress ==")
		fmt.Printf("workers=%d calls=%d linkOK=%d linkReject=%d removeOK=%d renameOK=%d admin=%d unexpected=%d shadowModel=%v invariant=%v external=%v staleFences=%d\n",
			r.Workers, r.TotalCalls, r.LinkOK, r.LinkReject, r.RemoveOK, r.RenameOK, r.AdminCalls, r.Unexpected, r.ReconcileOK, r.InvariantOK, r.ExternalOK, r.StaleFences)
		fmt.Printf("latency p50=%dns p95=%dns p99=%dns goroutines %d->%d pass=%v\n",
			r.LatencyP50NS, r.LatencyP95NS, r.LatencyP99NS, r.GoroutinesBefore, r.GoroutinesAfter, r.Pass)
		for _, s := range r.UnexpectedSamples {
			fmt.Println("  UNEXPECTED", s)
		}
		if !r.InvariantOK {
			fmt.Println("  INVARIANT", r.InvariantDetail)
		}
		if !r.ExternalOK {
			fmt.Println("  EXTERNAL", r.ExternalDetail)
		}
		if !r.ReconcileOK {
			fmt.Println("  SHADOW-MODEL (informational)", r.ReconcileDetail)
		}
		if err := writeJSON(filepath.Join(*outdir, "stress.json"), r); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		if !r.Pass {
			pass = false
		}
		return r
	}

	switch strings.ToLower(*mode) {
	case "stories":
		runStories()
		reportName = "stories"
	case "face1":
		runFace1()
		reportName = "face1"
	case "face2":
		runFace2(*samples)
		reportName = "face2"
	case "edges":
		runEdges()
		reportName = "edges"
	case "race":
		runRace()
		reportName = "race"
	case "stress":
		runStress()
		reportName = "stress"
	case "all":
		runStories()
		runFace1()
		runFace2(*samples)
		runEdges()
		runRace()
		runStress()
		summary := map[string]any{"mode": "all", "pass": pass, "seed": *seed, "samples": *samples, "workers": *workers, "requests": *requests}
		_ = writeJSON(filepath.Join(*outdir, "summary.json"), summary)
		reportName = "all"
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q\n", *mode)
		return 2
	}

	if *memProfile != "" {
		f, err := os.Create(*memProfile)
		if err == nil {
			runtime.GC()
			_ = pprof.WriteHeapProfile(f)
			f.Close()
		}
	}
	if *mutexProfile != "" {
		f, err := os.Create(*mutexProfile)
		if err == nil {
			_ = pprof.Lookup("mutex").WriteTo(f, 0)
			f.Close()
		}
	}

	fmt.Printf("ACCEPTANCE_%s pass=%v\n", strings.ToUpper(reportName), pass)
	if !pass {
		return 1
	}
	return 0
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func main() {
	os.Exit(run())
}

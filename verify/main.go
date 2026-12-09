package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func createFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return os.Create(path)
}

func writeJSON(path string, value any) error {
	file, err := createFile(path)
	if err != nil {
		return err
	}
	defer file.Close()
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func runCampaignCLI(outdir string, seed int64, workers, iterations, matrix int) int {
	result, err := RunCampaign(CampaignConfig{Seed: seed, Workers: workers, Iterations: iterations, Matrix: matrix})
	if err != nil {
		fmt.Fprintln(os.Stderr, "campaign failed:", err)
		return 2
	}
	report := result.Report
	if err := writeJSON(filepath.Join(outdir, "campaign-report.json"), report); err != nil {
		fmt.Fprintln(os.Stderr, "write report:", err)
		return 2
	}
	if err := writeJSONL(filepath.Join(outdir, "mixed-trace.jsonl"), result.Trace); err != nil {
		fmt.Fprintln(os.Stderr, "write trace:", err)
		return 2
	}
	if err := writeJSON(filepath.Join(outdir, "sampling-report.json"), result.Samples); err != nil {
		fmt.Fprintln(os.Stderr, "write sampling:", err)
		return 2
	}
	summary, ok := ReconcileRecords(result.Trace, report)
	if err := os.WriteFile(filepath.Join(outdir, "trace-summary.txt"), []byte(summary), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write summary:", err)
		return 2
	}
	fmt.Print(summary)
	fmt.Printf("CAMPAIGN ok=%v total_assert_sync=%d matrix=%d/%d allowances=%d violations=%d duration_seed=%d\n",
		report.OK, report.TotalAssertSync, report.MatrixRejected, report.MatrixSamples,
		report.MatrixAllowances, len(report.Violations), seed)
	if !ok || !report.OK {
		return 1
	}
	return 0
}

func runSoakCLI(outdir string, seed int64, workers, iterations int) int {
	report, trace := RunSoak(workers, iterations, seed)
	if err := writeJSON(filepath.Join(outdir, "soak-report.json"), report); err != nil {
		fmt.Fprintln(os.Stderr, "write soak report:", err)
		return 2
	}
	if err := writeJSONL(filepath.Join(outdir, "soak-trace.jsonl"), trace); err != nil {
		fmt.Fprintln(os.Stderr, "write soak trace:", err)
		return 2
	}
	fmt.Printf("SOAK ok=%v ops=%d assert=%d sync=%d accepted=%d rejected=%d violations=%d duration_ms=%d goroutines=%d->%d\n",
		report.OK, report.TotalOps, report.AssertOps, report.SyncOps, report.Accepted, report.Rejected,
		len(report.Violations), report.DurationMillis, report.GoroutinesBefore, report.GoroutinesAfter)
	for _, violation := range report.Violations {
		fmt.Println("VIOLATION:", violation)
	}
	if !report.OK {
		return 1
	}
	return 0
}

func runReconcileCLI(tracePath, reportPath, outdir string) int {
	file, err := os.Open(tracePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open trace:", err)
		return 2
	}
	defer file.Close()
	records := []TraceRecord{}
	decoder := json.NewDecoder(file)
	for decoder.More() {
		var record TraceRecord
		if err := decoder.Decode(&record); err != nil {
			fmt.Fprintln(os.Stderr, "decode trace:", err)
			return 2
		}
		records = append(records, record)
	}
	var report *CampaignReport
	if reportPath != "" {
		data, err := os.ReadFile(reportPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "read report:", err)
			return 2
		}
		report = &CampaignReport{}
		if err := json.Unmarshal(data, report); err != nil {
			fmt.Fprintln(os.Stderr, "decode report:", err)
			return 2
		}
	}
	summary, ok := ReconcileRecords(records, report)
	fmt.Print(summary)
	if outdir != "" {
		_ = os.WriteFile(filepath.Join(outdir, "trace-summary.txt"), []byte(summary), 0o644)
	}
	if !ok {
		return 1
	}
	return 0
}

func main() {
	mode := flag.String("mode", "all", "one of campaign|soak|all|reconcile")
	outdir := flag.String("outdir", "artifacts/ledger-acceptance", "evidence output directory")
	seed := flag.Int64("seed", 20261209, "deterministic random seed")
	workers := flag.Int("workers", 32, "mixed lane workers")
	iterations := flag.Int("iterations", 200, "iterations per mixed lane")
	matrix := flag.Int("matrix", 5000, "concurrent attack matrix samples")
	soakWorkers := flag.Int("soak-workers", 64, "soak worker count")
	soakIterations := flag.Int("soak-iterations", 2000, "soak iterations per worker")
	tracePath := flag.String("trace", "", "trace file for reconcile mode")
	reportPath := flag.String("report", "", "campaign report for reconcile mode")
	flag.Parse()

	switch *mode {
	case "campaign":
		os.Exit(runCampaignCLI(*outdir, *seed, *workers, *iterations, *matrix))
	case "soak":
		os.Exit(runSoakCLI(*outdir, *seed, *soakWorkers, *soakIterations))
	case "reconcile":
		os.Exit(runReconcileCLI(*tracePath, *reportPath, *outdir))
	case "all":
		if code := runCampaignCLI(*outdir, *seed, *workers, *iterations, *matrix); code != 0 {
			os.Exit(code)
		}
		if code := runSoakCLI(*outdir, *seed+1, *soakWorkers, *soakIterations); code != 0 {
			os.Exit(code)
		}
		fmt.Println("ALL ACCEPTANCE MODES PASSED")
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q\n", *mode)
		os.Exit(2)
	}
}

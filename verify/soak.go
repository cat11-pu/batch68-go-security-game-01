package main

import (
	"fmt"
	"math/rand"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-auth-08"
)

type WorkerSoakReport struct {
	Worker     int    `json:"worker"`
	Credential string `json:"credential"`
	Generation uint64 `json:"generation"`
	Counter    uint32 `json:"counter"`
	State      int    `json:"backup_state"`
	Status     string `json:"status"`
	Ops        int64  `json:"ops"`
	Syncs      int64  `json:"syncs"`
}

type SoakReport struct {
	Seed             int64              `json:"seed"`
	Workers          int                `json:"workers"`
	Iterations       int                `json:"iterations_per_worker"`
	TotalOps         int64              `json:"total_assert_sync_ops"`
	AssertOps        int64              `json:"assert_ops"`
	SyncOps          int64              `json:"sync_ops"`
	Accepted         int64              `json:"accepted"`
	Rejected         int64              `json:"rejected"`
	Violations       []string           `json:"violations"`
	WorkersFinal     []WorkerSoakReport `json:"workers_final"`
	GoroutinesBefore int                `json:"goroutines_before"`
	GoroutinesAfter  int                `json:"goroutines_after"`
	DurationMillis   int64              `json:"duration_ms"`
	OK               bool               `json:"ok"`
}

// RunSoak drives a long honest mixed workload on private per-worker shards.
// Each worker keeps an exact local oracle for generation/state/counter and
// reconciles the public view after every batch, so any counter drift, state
// corruption or race-visible anomaly is recorded as a violation.
func RunSoak(workers, iterations int, seed int64) (*SoakReport, []TraceRecord) {
	if workers <= 0 {
		workers = 64
	}
	if iterations <= 0 {
		iterations = 2000
	}
	config := impl.BackupLedgerConfig{
		MaxDevices:       workers + 8,
		MaxCredentials:   workers,
		MaxUserGrants:    workers*4 + 16,
		MaxCloneEvents:   10_000,
		MaxSyncNonces:    1_000_000,
		CloneStrikeLimit: 64,
		MaxCounterJump:   1 << 20,
		MaxCounterValue:  1 << 30,
		MaxGenerations:   1 << 20,
	}
	ledger, err := impl.NewWebauthnBackupEligibilityLedger(config)
	if err != nil {
		return &SoakReport{Violations: []string{"config: " + err.Error()}, OK: false}, nil
	}
	trace := &tracer{}
	started := time.Now()
	goroutinesBefore := runtime.NumGoroutine()

	var violationsMu sync.Mutex
	violations := []string{}
	addViolation := func(format string, args ...any) {
		violationsMu.Lock()
		violations = append(violations, fmt.Sprintf(format, args...))
		violationsMu.Unlock()
	}

	var totalOps, assertOps, syncOps, accepted, rejected atomic.Int64
	var wg sync.WaitGroup
	finalReports := make([]WorkerSoakReport, workers)

	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			deviceID := fmt.Sprintf("soak-dev-%d", worker)
			credentialID := fmt.Sprintf("soak-cred-%d", worker)
			if _, err := ledger.RegisterDevice(deviceID, "alice"); err != nil {
				addViolation("worker %d register device: %v", worker, err)
				return
			}
			if _, err := ledger.RegisterCredential(impl.CredentialSpec{
				ID: credentialID, UserID: "alice", DeviceID: deviceID,
				Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp,
			}); err != nil {
				addViolation("worker %d register credential: %v", worker, err)
				return
			}
			rng := rand.New(rand.NewSource(seed + int64(worker)*7919))
			var generation uint64 = 1
			var counter uint32 = 0
			state := impl.BackupStateNotBackedUp
			var workerOps, workerSyncs int64

			checkView := func(context string) {
				view, err := ledger.Credential(credentialID)
				if err != nil {
					addViolation("worker %d %s Credential: %v", worker, context, err)
					return
				}
				if view.Generation != generation || view.SignCounter != counter || view.BackupState != state ||
					view.Status != impl.CredentialActive || view.Strikes != 0 {
					addViolation(fmt.Sprintf("worker %d %s drift ledger(gen=%d c=%d state=%d strikes=%d status=%s) oracle(gen=%d c=%d state=%d)",
						worker, context, view.Generation, view.SignCounter, view.BackupState, view.Strikes, statusKey(view.Status),
						generation, counter, state))
				}
			}

			for iteration := 0; iteration < iterations; iteration++ {
				if rng.Intn(100) < 85 {
					grant, err := ledger.ProveUserVerification(credentialID)
					if err != nil {
						addViolation("worker %d iter %d grant: %v", worker, iteration, err)
						rejected.Add(1)
						continue
					}
					next := counter + 1
					receipt, err := ledger.Assert(assertEvidence(credentialID, deviceID, grant.ID, next,
						impl.EligibilityEligible, state, generation))
					totalOps.Add(1)
					assertOps.Add(1)
					workerOps++
					trace.record(TraceRecord{Worker: fmt.Sprintf("soak-%d", worker), Phase: "soak-assert", Op: "assert",
						CredentialID: credentialID, DeviceID: deviceID, Generation: generation, Counter: next,
						Accepted: err == nil && receipt.Accepted, Sentinel: sentinelKey(err), Error: errText(err)})
					if err != nil || !receipt.Accepted {
						rejected.Add(1)
						addViolation("worker %d iter %d assert c=%d rejected: %v", worker, iteration, next, err)
						continue
					}
					accepted.Add(1)
					counter = next
				} else {
					target := state
					if rng.Intn(2) == 0 {
						if target == impl.BackupStateNotBackedUp {
							target = impl.BackupStateBackedUp
						} else {
							target = impl.BackupStateNotBackedUp
						}
					}
					envelope := impl.SyncEnvelope{
						CredentialID: credentialID, DeviceID: deviceID, ExpectedGeneration: generation,
						NextBackupState: target, Nonce: fmt.Sprintf("soak-%d-%d", worker, iteration),
					}
					_, err := ledger.SyncBackupState(envelope)
					totalOps.Add(1)
					syncOps.Add(1)
					workerOps++
					workerSyncs++
					trace.record(TraceRecord{Worker: fmt.Sprintf("soak-%d", worker), Phase: "soak-sync", Op: "sync",
						CredentialID: credentialID, DeviceID: deviceID, Generation: generation, Nonce: envelope.Nonce,
						Accepted: err == nil, Sentinel: sentinelKey(err), Error: errText(err)})
					if err != nil {
						rejected.Add(1)
						addViolation("worker %d iter %d sync rejected: %v", worker, iteration, err)
						continue
					}
					if target != state {
						state = target
						generation++
					}
				}
				if iteration%64 == 63 {
					checkView(fmt.Sprintf("iter-%d", iteration))
				}
			}
			checkView("final")
			view, _ := ledger.Credential(credentialID)
			finalReports[worker] = WorkerSoakReport{
				Worker: worker, Credential: credentialID, Generation: view.Generation, Counter: view.SignCounter,
				State: int(view.BackupState), Status: statusKey(view.Status), Ops: workerOps, Syncs: workerSyncs,
			}
		}(worker)
	}
	wg.Wait()

	stats, err := ledger.Stats()
	if err != nil {
		violations = append(violations, "final stats: "+err.Error())
	} else if stats.Assertions != stats.AssertionsAccepted+stats.AssertionsRejected {
		violations = append(violations, fmt.Sprintf("stats invariant broken: %+v", stats))
	}
	goroutinesAfter := runtime.NumGoroutine()
	duration := time.Since(started).Milliseconds()
	report := &SoakReport{
		Seed: seed, Workers: workers, Iterations: iterations,
		TotalOps: totalOps.Load(), AssertOps: assertOps.Load(), SyncOps: syncOps.Load(),
		Accepted: accepted.Load(), Rejected: rejected.Load(),
		Violations: violations, WorkersFinal: finalReports,
		GoroutinesBefore: goroutinesBefore, GoroutinesAfter: goroutinesAfter,
		DurationMillis: duration, OK: len(violations) == 0 && rejected.Load() == 0,
	}
	return report, trace.all()
}

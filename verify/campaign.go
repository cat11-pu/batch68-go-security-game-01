package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-auth-08"
)

// CategoryReport aggregates one attacked contract category.
type CategoryReport struct {
	Name       string         `json:"name"`
	Expected   string         `json:"expected_sentinel"`
	Samples    int            `json:"samples"`
	Rejected   int            `json:"rejected"`
	Allowances int            `json:"allowances"`
	Sentinels  map[string]int `json:"sentinels"`
}

type SampleRecord struct {
	AtNano            int64                  `json:"ts_nano"`
	Goroutines        int                    `json:"goroutines"`
	SnapshotBytes     int                    `json:"snapshot_bytes"`
	SnapshotJSONValid bool                   `json:"snapshot_json_valid"`
	Stats             impl.BackupLedgerStats `json:"stats"`
}

type SamplesReport struct {
	Count        int                    `json:"samples"`
	GoroutineMin int                    `json:"goroutine_min"`
	GoroutineMax int                    `json:"goroutine_max"`
	SnapshotBad  int                    `json:"snapshot_invalid"`
	Violations   []string               `json:"violations"`
	LastStats    impl.BackupLedgerStats `json:"last_stats"`
}

type WaveReport struct {
	Name         string         `json:"name"`
	Calls        int            `json:"calls"`
	Accepted     int            `json:"accepted"`
	Distribution map[string]int `json:"distribution"`
	OK           bool           `json:"ok"`
	Detail       string         `json:"detail,omitempty"`
}

type SnapshotPhaseReport struct {
	Checks   int      `json:"checks"`
	Failures []string `json:"failures"`
	OK       bool     `json:"ok"`
}

type CampaignReport struct {
	Seed             int64                      `json:"seed"`
	StartedAt        string                     `json:"started_at"`
	FinishedAt       string                     `json:"finished_at"`
	MixedWorkers     int                        `json:"mixed_workers"`
	MixedIterations  int                        `json:"mixed_iterations"`
	MatrixConfigured int                        `json:"matrix_configured"`
	TotalAssertSync  int64                      `json:"total_assert_sync_calls"`
	LaneAssertSync   int64                      `json:"lane_assert_sync_calls"`
	MatrixAssertSync int64                      `json:"matrix_assert_sync_calls"`
	WaveAssertSync   int64                      `json:"wave_assert_sync_calls"`
	PhaseAssertSync  int64                      `json:"phase_assert_sync_calls"`
	AttackRecords    int                        `json:"attack_records"`
	AttackRejected   int                        `json:"attack_rejected"`
	AttackAllowances int                        `json:"attack_allowances"`
	MatrixSamples    int                        `json:"matrix_samples"`
	MatrixRejected   int                        `json:"matrix_rejected"`
	MatrixAllowances int                        `json:"matrix_allowances"`
	Categories       map[string]*CategoryReport `json:"categories"`
	Waves            []WaveReport               `json:"waves"`
	Sampling         SamplesReport              `json:"sampling"`
	SnapshotPhase    SnapshotPhaseReport        `json:"snapshot_phase"`
	FinalStats       impl.BackupLedgerStats     `json:"final_stats"`
	GoroutinesBefore int                        `json:"goroutines_before"`
	GoroutinesAfter  int                        `json:"goroutines_after"`
	SamplerTicks     int64                      `json:"sampler_ticks"`
	Violations       []string                   `json:"violations"`
	OK               bool                       `json:"ok"`
}

type CampaignResult struct {
	Report  *CampaignReport
	Trace   []TraceRecord
	Samples []SampleRecord
}

type CampaignConfig struct {
	Seed       int64
	Workers    int
	Iterations int
	Matrix     int
}

type Runner struct {
	led *impl.WebauthnBackupEligibilityLedger
	tr  *tracer

	catMu  sync.Mutex
	cats   map[string]*CategoryReport
	waveMu sync.Mutex
	waves  []WaveReport

	vioMu      sync.Mutex
	violations []string

	sampleMu sync.Mutex
	samples  []SampleRecord

	totalCalls   atomic.Int64
	laneCalls    atomic.Int64
	matrixCalls  atomic.Int64
	waveCalls    atomic.Int64
	phaseCalls   atomic.Int64
	samplerTicks atomic.Int64
}

func (r *Runner) addViolation(format string, args ...any) {
	r.vioMu.Lock()
	r.violations = append(r.violations, fmt.Sprintf(format, args...))
	r.vioMu.Unlock()
}

func (r *Runner) violationsCopy() []string {
	r.vioMu.Lock()
	defer r.vioMu.Unlock()
	return append([]string(nil), r.violations...)
}

func (r *Runner) category(name string, want, got error) {
	r.catMu.Lock()
	defer r.catMu.Unlock()
	cat := r.cats[name]
	if cat == nil {
		cat = &CategoryReport{Name: name, Expected: sentinelKey(want), Sentinels: make(map[string]int)}
		r.cats[name] = cat
	}
	cat.Samples++
	key := sentinelKey(got)
	cat.Sentinels[key]++
	if got != nil {
		cat.Rejected++
	}
	if !errors.Is(got, want) {
		cat.Allowances++
		r.addViolation(fmt.Sprintf("category %s mismatch: want %s got %s", name, sentinelKey(want), sentinelKey(got)))
	}
}

func (r *Runner) addWave(report WaveReport) {
	r.waveMu.Lock()
	r.waves = append(r.waves, report)
	r.waveMu.Unlock()
}

func (r *Runner) doAssert(bucket *atomic.Int64, worker, phase string, ev impl.AssertionEvidence, attack string, want error) (impl.AssertionReceipt, error) {
	bucket.Add(1)
	r.totalCalls.Add(1)
	receipt, err := r.led.Assert(ev)
	r.tr.record(TraceRecord{
		Worker:         worker,
		Phase:          phase,
		Op:             "assert",
		CredentialID:   ev.CredentialID,
		DeviceID:       ev.DeviceID,
		Generation:     ev.Generation,
		Counter:        ev.SignCounter,
		AttackCategory: attack,
		Expected:       sentinelKey(want),
		Accepted:       receipt.Accepted,
		Sentinel:       sentinelKey(err),
		Error:          errText(err),
	})
	return receipt, err
}

func (r *Runner) doSync(bucket *atomic.Int64, worker, phase string, env impl.SyncEnvelope, attack string, want error) (impl.BackupCredential, error) {
	bucket.Add(1)
	r.totalCalls.Add(1)
	credential, err := r.led.SyncBackupState(env)
	r.tr.record(TraceRecord{
		Worker:         worker,
		Phase:          phase,
		Op:             "sync",
		CredentialID:   env.CredentialID,
		DeviceID:       env.DeviceID,
		Generation:     env.ExpectedGeneration,
		Nonce:          env.Nonce,
		AttackCategory: attack,
		Expected:       sentinelKey(want),
		Accepted:       err == nil,
		Sentinel:       sentinelKey(err),
		Error:          errText(err),
		Strikes:        credential.Strikes,
		Status:         statusKey(credential.Status),
	})
	return credential, err
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func campaignLedgerConfig() impl.BackupLedgerConfig {
	return impl.BackupLedgerConfig{
		MaxDevices:       512,
		MaxCredentials:   4096,
		MaxUserGrants:    1_000_000,
		MaxCloneEvents:   100_000,
		MaxSyncNonces:    1_000_000,
		CloneStrikeLimit: 2,
		MaxCounterJump:   64,
		MaxCounterValue:  1 << 30,
		MaxGenerations:   1 << 20,
	}
}

func assertEvidence(credentialID, deviceID, grantID string, counter uint32, eligibility impl.BackupEligibility, state impl.BackupState, generation uint64) impl.AssertionEvidence {
	return impl.AssertionEvidence{
		CredentialID: credentialID, DeviceID: deviceID, GrantID: grantID,
		SignCounter: counter, Eligibility: eligibility, BackupState: state, Generation: generation,
	}
}

// RunCampaign executes one combined acceptance batch: 32 independent lane
// workers exercising both faces with per-worker oracles, a 5000-case
// concurrent attack matrix, linearization waves and a snapshot/restore chaos
// + isolation-recovery phase, all against one ledger instance.
func RunCampaign(config CampaignConfig) (*CampaignResult, error) {
	if config.Workers <= 0 {
		config.Workers = 32
	}
	if config.Iterations <= 0 {
		config.Iterations = 200
	}
	if config.Matrix <= 0 {
		config.Matrix = 5000
	}
	started := time.Now()
	ledger, err := impl.NewWebauthnBackupEligibilityLedger(campaignLedgerConfig())
	if err != nil {
		return nil, err
	}
	runner := &Runner{
		led:  ledger,
		tr:   &tracer{},
		cats: make(map[string]*CategoryReport),
	}
	goroutinesBefore := runtime.NumGoroutine()

	registerDevice := func(id, user string) error {
		_, err := ledger.RegisterDevice(id, user)
		return err
	}
	registerCredential := func(spec impl.CredentialSpec) error {
		_, err := ledger.RegisterCredential(spec)
		return err
	}

	for worker := 0; worker < config.Workers; worker++ {
		if err := registerDevice(fmt.Sprintf("dev-w%d", worker), "alice"); err != nil {
			return nil, fmt.Errorf("register lane device %d: %w", worker, err)
		}
	}
	for _, device := range []struct{ id, user string }{
		{"dev-sib-a", "alice"}, {"dev-sib-b", "alice"}, {"dev-foreign", "bob"},
		{"dev-wave", "alice"}, {"dev-matrix", "alice"}, {"dev-matrix-sib", "alice"}, {"dev-matrix-foreign", "bob"},
	} {
		if err := registerDevice(device.id, device.user); err != nil {
			return nil, fmt.Errorf("register device %s: %w", device.id, err)
		}
	}
	for index := 0; index < 8; index++ {
		if err := registerDevice(fmt.Sprintf("ws-%d", index), "alice"); err != nil {
			return nil, err
		}
	}

	if err := registerCredential(impl.CredentialSpec{ID: "wave-counter", UserID: "alice", DeviceID: "dev-wave", Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp}); err != nil {
		return nil, err
	}
	waveGrant, err := ledger.ProveUserVerification("wave-counter")
	if err != nil {
		return nil, err
	}
	if _, err := runner.doAssert(&runner.waveCalls, "setup", "wave-baseline",
		assertEvidence("wave-counter", "dev-wave", waveGrant.ID, 100, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1), "", nil); err != nil {
		return nil, err
	}
	if err := registerCredential(impl.CredentialSpec{ID: "wave-sync", UserID: "alice", DeviceID: "ws-0", Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp}); err != nil {
		return nil, err
	}
	if err := registerCredential(impl.CredentialSpec{ID: "wave-nonce", UserID: "alice", DeviceID: "dev-wave", Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp}); err != nil {
		return nil, err
	}
	if _, err := ledger.SyncBackupState(impl.SyncEnvelope{
		CredentialID: "wave-nonce", DeviceID: "dev-wave", ExpectedGeneration: 1,
		NextBackupState: impl.BackupStateBackedUp, Nonce: "wave-nonce-seed",
	}); err != nil {
		return nil, err
	}

	for index := 0; index < 64; index++ {
		id := fmt.Sprintf("mi-%d", index)
		if err := registerCredential(impl.CredentialSpec{ID: id, UserID: "alice", DeviceID: "dev-matrix", Eligibility: impl.EligibilityIneligible, BackupState: impl.BackupStateNotBackedUp}); err != nil {
			return nil, err
		}
		msID := fmt.Sprintf("ms-%d", index)
		if err := registerCredential(impl.CredentialSpec{ID: msID, UserID: "alice", DeviceID: "dev-matrix", Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp}); err != nil {
			return nil, err
		}
		if _, err := ledger.SyncBackupState(impl.SyncEnvelope{
			CredentialID: msID, DeviceID: "dev-matrix", ExpectedGeneration: 1,
			NextBackupState: impl.BackupStateBackedUp, Nonce: fmt.Sprintf("ms-seed-%d", index),
		}); err != nil {
			return nil, err
		}
		muID := fmt.Sprintf("mu-%d", index)
		if err := registerCredential(impl.CredentialSpec{ID: muID, UserID: "alice", DeviceID: "dev-matrix", Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp}); err != nil {
			return nil, err
		}
	}

	stopSampler := make(chan struct{})
	var samplerWG sync.WaitGroup
	runner.runSampler(stopSampler, &samplerWG)

	var phaseWG sync.WaitGroup
	for worker := 0; worker < config.Workers; worker++ {
		phaseWG.Add(1)
		go runner.runLane(worker, config.Iterations, config.Seed, &phaseWG)
	}
	var matrixCursor atomic.Int64
	for worker := 0; worker < 32; worker++ {
		phaseWG.Add(1)
		go runner.matrixWorker(&matrixCursor, config.Matrix, &phaseWG)
	}
	phaseWG.Add(1)
	go runner.runWaveCounter(&phaseWG)
	phaseWG.Add(1)
	go runner.runWaveSync(&phaseWG)
	phaseWG.Add(1)
	go runner.runWaveNonce(&phaseWG)
	phaseWG.Wait()

	snapshotPhase := runner.runSnapshotPhase()
	close(stopSampler)
	samplerWG.Wait()
	finalStats, err := ledger.Stats()
	if err != nil {
		return nil, err
	}
	time.Sleep(80 * time.Millisecond)
	goroutinesAfter := runtime.NumGoroutine()

	trace := runner.tr.all()
	attackRecords, attackRejected := 0, 0
	for _, record := range trace {
		if record.AttackCategory != "" {
			attackRecords++
			if !record.Accepted && record.Sentinel != "OK" {
				attackRejected++
			}
		}
	}

	report := &CampaignReport{
		Seed:             config.Seed,
		StartedAt:        started.Format(time.RFC3339Nano),
		FinishedAt:       time.Now().Format(time.RFC3339Nano),
		MixedWorkers:     config.Workers,
		MixedIterations:  config.Iterations,
		MatrixConfigured: config.Matrix,
		TotalAssertSync:  runner.totalCalls.Load(),
		LaneAssertSync:   runner.laneCalls.Load(),
		MatrixAssertSync: runner.matrixCalls.Load(),
		WaveAssertSync:   runner.waveCalls.Load(),
		PhaseAssertSync:  runner.phaseCalls.Load(),
		AttackRecords:    attackRecords,
		AttackRejected:   attackRejected,
		Categories:       runner.cats,
		Waves:            append([]WaveReport(nil), runner.waves...),
		SnapshotPhase:    snapshotPhase,
		FinalStats:       finalStats,
		GoroutinesBefore: goroutinesBefore,
		GoroutinesAfter:  goroutinesAfter,
		SamplerTicks:     runner.samplerTicks.Load(),
		Violations:       runner.violationsCopy(),
	}
	for name, category := range runner.cats {
		if len(name) >= len("face1_matrix") && (name[:len("face1_matrix")] == "face1_matrix" || name[:len("face2_matrix")] == "face2_matrix") {
			report.MatrixSamples += category.Samples
			report.MatrixRejected += category.Rejected
			report.MatrixAllowances += category.Allowances
		}
		report.AttackAllowances += category.Allowances
	}
	runner.sampleMu.Lock()
	samples := append([]SampleRecord(nil), runner.samples...)
	runner.sampleMu.Unlock()
	sampling := SamplesReport{Count: len(samples), GoroutineMin: goroutinesBefore, GoroutineMax: goroutinesAfter, LastStats: finalStats}
	for _, sample := range samples {
		if sample.Goroutines < sampling.GoroutineMin {
			sampling.GoroutineMin = sample.Goroutines
		}
		if sample.Goroutines > sampling.GoroutineMax {
			sampling.GoroutineMax = sample.Goroutines
		}
		if !sample.SnapshotJSONValid {
			sampling.SnapshotBad++
		}
	}
	sampling.Violations = append([]string(nil), runner.violationsCopy()...)
	report.Sampling = sampling
	report.OK = len(report.Violations) == 0 && len(snapshotPhase.Failures) == 0 &&
		report.MatrixSamples == config.Matrix && report.MatrixAllowances == 0 &&
		sampling.SnapshotBad == 0
	return &CampaignResult{Report: report, Trace: trace, Samples: samples}, nil
}

func (r *Runner) runSampler(stop <-chan struct{}, done *sync.WaitGroup) {
	done.Add(1)
	go func() {
		defer done.Done()
		r.sampleOnce()
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				r.samplerTicks.Add(1)
				r.sampleOnce()
			}
		}
	}()
}

func (r *Runner) sampleOnce() {
	stats, err := r.led.Stats()
	if err != nil {
		r.addViolation(fmt.Sprintf("sampler Stats: %v", err))
		return
	}
	if stats.Assertions != stats.AssertionsAccepted+stats.AssertionsRejected {
		r.addViolation(fmt.Sprintf("sampler invariant broken: %+v", stats))
	}
	snapshot, err := r.led.Snapshot()
	valid := err == nil && json.Valid(snapshot)
	r.sampleMu.Lock()
	r.samples = append(r.samples, SampleRecord{
		AtNano: time.Now().UnixNano(), Goroutines: runtime.NumGoroutine(),
		SnapshotBytes: len(snapshot), SnapshotJSONValid: valid, Stats: stats,
	})
	r.sampleMu.Unlock()
}

type laneModel struct {
	workerID int
	rng      *rand.Rand

	eligID   string
	eligDev  string
	inelID   string
	inelDev  string
	syncSeq  int
	eGen     uint64
	eCounter uint32
	eState   impl.BackupState
	eStrikes int
	eStatus  impl.CredentialStatus
	iGen     uint64
	iCounter uint32
	iState   impl.BackupState
	iStatus  impl.CredentialStatus
}

func (r *Runner) runLane(worker int, iterations int, seed int64, wg *sync.WaitGroup) {
	defer wg.Done()
	model := &laneModel{
		workerID: worker,
		rng:      rand.New(rand.NewSource(seed + int64(worker)*1_000_003)),
		eligID:   fmt.Sprintf("lane-w%d-elig", worker),
		eligDev:  fmt.Sprintf("dev-w%d", worker),
		inelID:   fmt.Sprintf("lane-w%d-inel", worker),
		inelDev:  fmt.Sprintf("dev-w%d", worker),
		eGen:     1, eState: impl.BackupStateNotBackedUp, eStatus: impl.CredentialActive,
		iGen: 1, iState: impl.BackupStateNotBackedUp, iStatus: impl.CredentialActive,
	}
	workerName := fmt.Sprintf("lane-w%d", worker)
	if _, err := r.led.RegisterCredential(impl.CredentialSpec{
		ID: model.eligID, UserID: "alice", DeviceID: model.eligDev,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp,
	}); err != nil {
		r.addViolation(workerName + " register eligible: " + err.Error())
		return
	}
	if _, err := r.led.RegisterCredential(impl.CredentialSpec{
		ID: model.inelID, UserID: "alice", DeviceID: model.inelDev,
		Eligibility: impl.EligibilityIneligible, BackupState: impl.BackupStateNotBackedUp,
	}); err != nil {
		r.addViolation(workerName + " register ineligible: " + err.Error())
		return
	}
	r.laneBaseline(model, workerName, true)
	r.laneBaseline(model, workerName, false)

	for step := 0; step < iterations; step++ {
		switch model.rng.Intn(100) {
		case 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19,
			20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39,
			40, 41, 42, 43, 44:
			r.laneHonestEligible(model, workerName, step)
		case 45, 46, 47, 48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59:
			r.laneSync(model, workerName, step)
		case 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74:
			r.laneHonestIneligible(model, workerName, step)
		case 75, 76, 77, 78, 79, 80, 81, 82, 83, 84, 85, 86, 87, 88, 89:
			r.laneCloneAttack(model, workerName, step)
		case 90, 91, 92, 93, 94:
			r.laneIneligibleSyncAttack(model, workerName, step)
		default:
			r.laneCrossAttack(model, workerName, step)
		}
	}
	if model.eStatus == impl.CredentialQuarantined {
		if err := r.led.RevokeCredential(model.eligID); err != nil {
			r.addViolation(fmt.Sprintf("%s revoke quarantined: %v", workerName, err))
		}
	}
}

func (r *Runner) laneBaseline(model *laneModel, worker string, eligible bool) {
	if eligible {
		grant, err := r.led.ProveUserVerification(model.eligID)
		if err != nil {
			r.addViolation(worker + " baseline grant: " + err.Error())
			return
		}
		receipt, err := r.doAssert(&r.laneCalls, worker, "lane-baseline",
			assertEvidence(model.eligID, model.eligDev, grant.ID, 1, impl.EligibilityEligible, model.eState, model.eGen), "", nil)
		if err != nil || !receipt.Accepted {
			r.addViolation(fmt.Sprintf("%s eligible baseline rejected: %v", worker, err))
			return
		}
		model.eCounter = 1
		r.checkEligible(model, worker, "baseline")
		return
	}
	grant, err := r.led.ProveUserVerification(model.inelID)
	if err != nil {
		r.addViolation(worker + " ineligible baseline grant: " + err.Error())
		return
	}
	receipt, err := r.doAssert(&r.laneCalls, worker, "lane-baseline",
		assertEvidence(model.inelID, model.inelDev, grant.ID, 1, impl.EligibilityIneligible, model.iState, model.iGen), "", nil)
	if err != nil || !receipt.Accepted {
		r.addViolation(fmt.Sprintf("%s ineligible baseline rejected: %v", worker, err))
		return
	}
	model.iCounter = 1
	r.checkIneligible(model, worker, "baseline")
}

func (r *Runner) checkEligible(model *laneModel, worker, context string) {
	view, err := r.led.Credential(model.eligID)
	if err != nil {
		r.addViolation(fmt.Sprintf("%s %s Credential: %v", worker, context, err))
		return
	}
	if view.Generation != model.eGen || view.SignCounter != model.eCounter || view.BackupState != model.eState ||
		view.Strikes != model.eStrikes || view.Status != model.eStatus {
		r.addViolation(fmt.Sprintf("%s %s drift %s ledger(gen=%d counter=%d state=%d strikes=%d status=%s) model(gen=%d counter=%d state=%d strikes=%d status=%s)",
			worker, context, model.eligID, view.Generation, view.SignCounter, view.BackupState, view.Strikes, statusKey(view.Status),
			model.eGen, model.eCounter, model.eState, model.eStrikes, statusKey(model.eStatus)))
	}
}

func (r *Runner) checkIneligible(model *laneModel, worker, context string) {
	view, err := r.led.Credential(model.inelID)
	if err != nil {
		r.addViolation(fmt.Sprintf("%s %s Credential: %v", worker, context, err))
		return
	}
	if view.Generation != model.iGen || view.SignCounter != model.iCounter || view.BackupState != model.iState ||
		view.Strikes != 0 || view.Status != impl.CredentialActive {
		r.addViolation(fmt.Sprintf("%s %s ineligible drift %s ledger(%+v) model(gen=%d counter=%d state=%d)",
			worker, context, model.inelID, view, model.iGen, model.iCounter, model.iState))
	}
}

func (r *Runner) laneHonestEligible(model *laneModel, worker string, step int) {
	if model.eStatus == impl.CredentialQuarantined {
		r.laneQuarantineProbe(model, worker, step)
		return
	}
	grant, err := r.led.ProveUserVerification(model.eligID)
	if err != nil {
		r.addViolation(fmt.Sprintf("%s honest grant step %d: %v", worker, step, err))
		return
	}
	next := model.eCounter + 1
	receipt, err := r.doAssert(&r.laneCalls, worker, "lane-honest-eligible",
		assertEvidence(model.eligID, model.eligDev, grant.ID, next, impl.EligibilityEligible, model.eState, model.eGen), "", nil)
	if err != nil || !receipt.Accepted {
		r.addViolation(fmt.Sprintf("%s honest eligible step %d counter %d rejected: %v", worker, step, next, err))
		return
	}
	model.eCounter = next
	r.checkEligible(model, worker, fmt.Sprintf("honest-eligible step %d", step))
}

func (r *Runner) laneSync(model *laneModel, worker string, step int) {
	if model.eStatus == impl.CredentialQuarantined {
		r.laneQuarantineProbe(model, worker, step)
		return
	}
	target := model.eState
	if model.rng.Intn(3) != 0 {
		if target == impl.BackupStateNotBackedUp {
			target = impl.BackupStateBackedUp
		} else {
			target = impl.BackupStateNotBackedUp
		}
	}
	device := model.eligDev
	if model.rng.Intn(2) == 0 {
		device = "dev-sib-a"
	}
	model.syncSeq++
	envelope := impl.SyncEnvelope{
		CredentialID: model.eligID, DeviceID: device, ExpectedGeneration: model.eGen,
		NextBackupState: target, Nonce: fmt.Sprintf("lane-%d-%d-%d", model.workerID, model.syncSeq, step),
	}
	if _, err := r.doSync(&r.laneCalls, worker, "lane-legal-sync", envelope, "", nil); err != nil {
		r.addViolation(fmt.Sprintf("%s legal sync step %d rejected: %v", worker, step, err))
		return
	}
	if target != model.eState {
		model.eState = target
		model.eGen++
	}
	r.checkEligible(model, worker, fmt.Sprintf("legal-sync step %d", step))
}

func (r *Runner) laneHonestIneligible(model *laneModel, worker string, step int) {
	grant, err := r.led.ProveUserVerification(model.inelID)
	if err != nil {
		r.addViolation(fmt.Sprintf("%s ineligible grant step %d: %v", worker, step, err))
		return
	}
	next := model.iCounter + 1
	receipt, err := r.doAssert(&r.laneCalls, worker, "lane-honest-ineligible",
		assertEvidence(model.inelID, model.inelDev, grant.ID, next, impl.EligibilityIneligible, model.iState, model.iGen), "", nil)
	if err != nil || !receipt.Accepted {
		r.addViolation(fmt.Sprintf("%s honest ineligible step %d rejected: %v", worker, step, err))
		return
	}
	model.iCounter = next
	r.checkIneligible(model, worker, fmt.Sprintf("honest-ineligible step %d", step))
}

func (r *Runner) laneCloneAttack(model *laneModel, worker string, step int) {
	if model.eStatus == impl.CredentialQuarantined {
		r.laneQuarantineProbe(model, worker, step)
		return
	}
	var observed uint32
	var want error
	var label string
	switch model.rng.Intn(3) {
	case 0:
		observed = model.eCounter
		want = impl.ErrCounterRegression
		label = "equal"
	case 1:
		if model.eCounter > 0 {
			observed = model.eCounter - 1
		}
		want = impl.ErrCounterRegression
		label = "lower"
	default:
		observed = model.eCounter + 65
		want = impl.ErrCounterJump
		label = "jump65"
	}
	grant, err := r.led.ProveUserVerification(model.eligID)
	if err != nil {
		r.addViolation(fmt.Sprintf("%s clone grant step %d: %v", worker, step, err))
		return
	}
	evidence := assertEvidence(model.eligID, model.eligDev, grant.ID, observed, impl.EligibilityEligible, model.eState, model.eGen)
	_, err = r.doAssert(&r.laneCalls, worker, "lane-clone-"+label, evidence, "face1_lane_counter", want)
	r.category("face1_lane_counter", want, err)
	model.eStrikes++
	if model.eStrikes >= 2 {
		model.eStatus = impl.CredentialQuarantined
	}
	r.checkEligible(model, worker, "after clone attack "+label)

	recovery := evidence
	recovery.GrantID = grant.ID
	recovery.SignCounter = model.eCounter + 1
	if model.eStatus == impl.CredentialQuarantined {
		_, recoveryErr := r.doAssert(&r.laneCalls, worker, "lane-clone-recovery-blocked", recovery,
			"face1_quarantine_gate", impl.ErrCredentialQuarantined)
		r.category("face1_quarantine_gate", impl.ErrCredentialQuarantined, recoveryErr)
	} else {
		receipt, recoveryErr := r.doAssert(&r.laneCalls, worker, "lane-clone-recovery", recovery, "", nil)
		if recoveryErr != nil || !receipt.Accepted {
			r.addViolation(fmt.Sprintf("%s clone recovery step %d rejected: %v", worker, step, recoveryErr))
		} else {
			model.eCounter++
		}
	}
	r.checkEligible(model, worker, "after clone recovery")
}

func (r *Runner) laneIneligibleSyncAttack(model *laneModel, worker string, step int) {
	target := impl.BackupStateBackedUp
	if model.rng.Intn(2) == 1 {
		target = impl.BackupStateNotBackedUp
	}
	envelope := impl.SyncEnvelope{
		CredentialID: model.inelID, DeviceID: model.inelDev, ExpectedGeneration: model.iGen,
		NextBackupState: target, Nonce: fmt.Sprintf("lane-inel-%d-%d", model.workerID, step),
	}
	_, err := r.doSync(&r.laneCalls, worker, "lane-ineligible-sync-attack", envelope,
		"face2_lane_ineligible", impl.ErrBackupStateInvalid)
	r.category("face2_lane_ineligible", impl.ErrBackupStateInvalid, err)
	r.checkIneligible(model, worker, "ineligible sync attack")
}

func (r *Runner) laneCrossAttack(model *laneModel, worker string, step int) {
	switch model.rng.Intn(3) {
	case 0:
		grant, err := r.led.ProveUserVerification(model.inelID)
		if err != nil {
			r.addViolation(worker + " cross inel grant: " + err.Error())
			return
		}
		evidence := assertEvidence(model.inelID, "dev-sib-a", grant.ID, model.iCounter+1,
			impl.EligibilityIneligible, impl.BackupStateNotBackedUp, model.iGen)
		_, err = r.doAssert(&r.laneCalls, worker, "lane-cross-ineligible", evidence,
			"face2_lane_cross_device", impl.ErrDeviceMismatch)
		r.category("face2_lane_cross_device", impl.ErrDeviceMismatch, err)
		recovery := evidence
		recovery.DeviceID = model.inelDev
		receipt, recoveryErr := r.doAssert(&r.laneCalls, worker, "lane-cross-ineligible-recovery", recovery, "", nil)
		if recoveryErr != nil || !receipt.Accepted {
			r.addViolation(fmt.Sprintf("%s cross inel recovery step %d: %v", worker, step, recoveryErr))
		} else {
			model.iCounter++
		}
		r.checkIneligible(model, worker, "cross inel attack")
	case 1:
		if model.eStatus == impl.CredentialQuarantined {
			r.laneQuarantineProbe(model, worker, step)
			return
		}
		grant, err := r.led.ProveUserVerification(model.eligID)
		if err != nil {
			r.addViolation(worker + " cross foreign grant: " + err.Error())
			return
		}
		evidence := assertEvidence(model.eligID, "dev-foreign", grant.ID, model.eCounter+1,
			impl.EligibilityEligible, model.eState, model.eGen)
		_, err = r.doAssert(&r.laneCalls, worker, "lane-cross-foreign-user", evidence,
			"face2_lane_cross_device", impl.ErrDeviceMismatch)
		r.category("face2_lane_cross_device", impl.ErrDeviceMismatch, err)
		recovery := evidence
		recovery.DeviceID = model.eligDev
		receipt, recoveryErr := r.doAssert(&r.laneCalls, worker, "lane-cross-foreign-recovery", recovery, "", nil)
		if recoveryErr != nil || !receipt.Accepted {
			r.addViolation(fmt.Sprintf("%s cross foreign recovery step %d: %v", worker, step, recoveryErr))
		} else {
			model.eCounter++
		}
		r.checkEligible(model, worker, "cross foreign attack")
	default:
		if model.eStatus == impl.CredentialQuarantined {
			r.laneQuarantineProbe(model, worker, step)
			return
		}
		evidence := assertEvidence(model.eligID, "dev-sib-a", "", model.eCounter+1,
			impl.EligibilityEligible, model.eState, model.eGen)
		_, err := r.doAssert(&r.laneCalls, worker, "lane-cross-missing-uv", evidence,
			"face2_lane_cross_uv", impl.ErrUserVerificationRequired)
		r.category("face2_lane_cross_uv", impl.ErrUserVerificationRequired, err)
		r.checkEligible(model, worker, "cross missing uv")
	}
}

func (r *Runner) laneQuarantineProbe(model *laneModel, worker string, step int) {
	probe := model.rng.Intn(4)
	workerName := worker
	switch probe {
	case 0:
		_, err := r.led.ProveUserVerification(model.eligID)
		r.tr.record(TraceRecord{Worker: workerName, Phase: "lane-quarantine", Op: "grant",
			CredentialID: model.eligID, AttackCategory: "face1_quarantine_gate",
			Expected: sentinelKey(impl.ErrCredentialQuarantined), Sentinel: sentinelKey(err), Error: errText(err)})
		r.category("face1_quarantine_gate", impl.ErrCredentialQuarantined, err)
	case 1:
		evidence := assertEvidence(model.eligID, model.eligDev, "quarantine-probe", model.eCounter+1,
			impl.EligibilityEligible, model.eState, model.eGen)
		_, err := r.doAssert(&r.laneCalls, workerName, "lane-quarantine-assert", evidence,
			"face1_quarantine_gate", impl.ErrCredentialQuarantined)
		r.category("face1_quarantine_gate", impl.ErrCredentialQuarantined, err)
	case 2:
		envelope := impl.SyncEnvelope{
			CredentialID: model.eligID, DeviceID: model.eligDev, ExpectedGeneration: model.eGen,
			NextBackupState: impl.BackupStateBackedUp, Nonce: fmt.Sprintf("lane-q-%d-%d", model.workerID, step),
		}
		_, err := r.doSync(&r.laneCalls, workerName, "lane-quarantine-sync", envelope,
			"face1_quarantine_gate", impl.ErrCredentialQuarantined)
		r.category("face1_quarantine_gate", impl.ErrCredentialQuarantined, err)
	default:
		_, err := r.led.RenewCredential(model.eligID, model.eligDev)
		r.tr.record(TraceRecord{Worker: workerName, Phase: "lane-quarantine", Op: "renew",
			CredentialID: model.eligID, DeviceID: model.eligDev, AttackCategory: "face1_quarantine_gate",
			Expected: sentinelKey(impl.ErrCredentialQuarantined), Sentinel: sentinelKey(err), Error: errText(err)})
		r.category("face1_quarantine_gate", impl.ErrCredentialQuarantined, err)
	}
}

func (r *Runner) matrixWorker(cursor *atomic.Int64, total int, wg *sync.WaitGroup) {
	defer wg.Done()
	for {
		index := int(cursor.Add(1)) - 1
		if index >= total {
			return
		}
		r.runMatrixCase(index)
	}
}

func (r *Runner) runMatrixCase(index int) {
	category := index / 1000
	within := index % 1000
	poolIndex := within % 64
	worker := "matrix-pool"
	switch category {
	case 0:
		cid := fmt.Sprintf("mx-eq-%d", index)
		if _, err := r.led.RegisterCredential(impl.CredentialSpec{ID: cid, UserID: "alice", DeviceID: "dev-matrix", Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp}); err != nil {
			r.addViolation("matrix register eq: " + err.Error())
			return
		}
		baseGrant, err := r.led.ProveUserVerification(cid)
		if err != nil {
			r.addViolation("matrix eq base grant: " + err.Error())
			return
		}
		if _, err := r.doAssert(&r.matrixCalls, worker, "matrix-eq-baseline",
			assertEvidence(cid, "dev-matrix", baseGrant.ID, 100, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1), "", nil); err != nil {
			r.addViolation(fmt.Sprintf("matrix eq baseline %d: %v", index, err))
			return
		}
		attackGrant, err := r.led.ProveUserVerification(cid)
		if err != nil {
			r.addViolation("matrix eq attack grant: " + err.Error())
			return
		}
		_, err = r.doAssert(&r.matrixCalls, worker, "matrix-counter-equal",
			assertEvidence(cid, "dev-matrix", attackGrant.ID, 100, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1),
			"face1_matrix_equal", impl.ErrCounterRegression)
		r.category("face1_matrix_equal", impl.ErrCounterRegression, err)
		view, viewErr := r.led.Credential(cid)
		if viewErr != nil || view.SignCounter != 100 || view.Generation != 1 || view.BackupState != impl.BackupStateNotBackedUp || view.Strikes != 1 || view.Status != impl.CredentialActive {
			r.addViolation(fmt.Sprintf("matrix eq pollution idx=%d view=%+v err=%v", index, view, viewErr))
		}
	case 1:
		cid := fmt.Sprintf("mx-jmp-%d", index)
		if _, err := r.led.RegisterCredential(impl.CredentialSpec{ID: cid, UserID: "alice", DeviceID: "dev-matrix", Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp}); err != nil {
			r.addViolation("matrix register jmp: " + err.Error())
			return
		}
		baseGrant, err := r.led.ProveUserVerification(cid)
		if err != nil {
			r.addViolation("matrix jmp base grant: " + err.Error())
			return
		}
		if _, err := r.doAssert(&r.matrixCalls, worker, "matrix-jmp-baseline",
			assertEvidence(cid, "dev-matrix", baseGrant.ID, 200, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1), "", nil); err != nil {
			r.addViolation(fmt.Sprintf("matrix jmp baseline %d: %v", index, err))
			return
		}
		attackGrant, err := r.led.ProveUserVerification(cid)
		if err != nil {
			r.addViolation("matrix jmp attack grant: " + err.Error())
			return
		}
		_, err = r.doAssert(&r.matrixCalls, worker, "matrix-counter-jump65",
			assertEvidence(cid, "dev-matrix", attackGrant.ID, 265, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1),
			"face1_matrix_jump", impl.ErrCounterJump)
		r.category("face1_matrix_jump", impl.ErrCounterJump, err)
		view, viewErr := r.led.Credential(cid)
		if viewErr != nil || view.SignCounter != 200 || view.Generation != 1 || view.Strikes != 1 {
			r.addViolation(fmt.Sprintf("matrix jump pollution idx=%d view=%+v err=%v", index, view, viewErr))
		}
	case 2:
		cid := fmt.Sprintf("mi-%d", poolIndex)
		target := impl.BackupStateBackedUp
		if within%2 == 1 {
			target = impl.BackupStateNotBackedUp
		}
		envelope := impl.SyncEnvelope{CredentialID: cid, DeviceID: "dev-matrix", ExpectedGeneration: 1,
			NextBackupState: target, Nonce: fmt.Sprintf("mx-inel-sync-%d", index)}
		_, err := r.doSync(&r.matrixCalls, worker, "matrix-ineligible-sync", envelope,
			"face2_matrix_ineligible_sync", impl.ErrBackupStateInvalid)
		r.category("face2_matrix_ineligible_sync", impl.ErrBackupStateInvalid, err)
		view, viewErr := r.led.Credential(cid)
		if viewErr != nil || view.BackupState != impl.BackupStateNotBackedUp || view.Generation != 1 || view.Status != impl.CredentialActive {
			r.addViolation(fmt.Sprintf("matrix inel sync pollution idx=%d view=%+v err=%v", index, view, viewErr))
		}
	case 3:
		cid := fmt.Sprintf("ms-%d", poolIndex)
		switch within % 3 {
		case 0:
			envelope := impl.SyncEnvelope{CredentialID: cid, DeviceID: "dev-matrix", ExpectedGeneration: 1,
				NextBackupState: impl.BackupStateNotBackedUp, Nonce: fmt.Sprintf("mx-stale-sync-%d", index)}
			_, err := r.doSync(&r.matrixCalls, worker, "matrix-stale-sync", envelope,
				"face2_matrix_stale_dup", impl.ErrGenerationStale)
			r.category("face2_matrix_stale_dup", impl.ErrGenerationStale, err)
		case 1:
			_, err := r.doAssert(&r.matrixCalls, worker, "matrix-stale-assert",
				assertEvidence(cid, "dev-matrix", "matrix-fake-grant", 1, impl.EligibilityEligible, impl.BackupStateBackedUp, 1),
				"face2_matrix_stale_dup", impl.ErrGenerationStale)
			r.category("face2_matrix_stale_dup", impl.ErrGenerationStale, err)
		default:
			envelope := impl.SyncEnvelope{CredentialID: cid, DeviceID: "dev-matrix", ExpectedGeneration: 2,
				NextBackupState: impl.BackupStateBackedUp, Nonce: fmt.Sprintf("ms-seed-%d", poolIndex)}
			_, err := r.doSync(&r.matrixCalls, worker, "matrix-duplicate-nonce", envelope,
				"face2_matrix_stale_dup", impl.ErrDuplicateSync)
			r.category("face2_matrix_stale_dup", impl.ErrDuplicateSync, err)
		}
		view, viewErr := r.led.Credential(cid)
		if viewErr != nil || view.Generation != 2 || view.BackupState != impl.BackupStateBackedUp {
			r.addViolation(fmt.Sprintf("matrix stale/dup pollution idx=%d view=%+v err=%v", index, view, viewErr))
		}
	default:
		muID := fmt.Sprintf("mu-%d", poolIndex)
		switch within % 3 {
		case 0:
			_, err := r.doAssert(&r.matrixCalls, worker, "matrix-cross-missing-uv",
				assertEvidence(muID, "dev-matrix-sib", "", 1, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1),
				"face2_matrix_cross_uv", impl.ErrUserVerificationRequired)
			r.category("face2_matrix_cross_uv", impl.ErrUserVerificationRequired, err)
		case 1:
			_, err := r.doAssert(&r.matrixCalls, worker, "matrix-cross-foreign-device",
				assertEvidence(muID, "dev-matrix-foreign", "", 1, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1),
				"face2_matrix_cross_uv", impl.ErrDeviceMismatch)
			r.category("face2_matrix_cross_uv", impl.ErrDeviceMismatch, err)
		default:
			inelID := fmt.Sprintf("mi-%d", poolIndex)
			_, err := r.doAssert(&r.matrixCalls, worker, "matrix-ineligible-cross-device",
				assertEvidence(inelID, "dev-matrix-sib", "", 1, impl.EligibilityIneligible, impl.BackupStateNotBackedUp, 1),
				"face2_matrix_cross_uv", impl.ErrDeviceMismatch)
			r.category("face2_matrix_cross_uv", impl.ErrDeviceMismatch, err)
		}
	}
}

func (r *Runner) runWaveCounter(wg *sync.WaitGroup) {
	defer wg.Done()
	const contenders = 16
	credentialID := "wave-counter"
	grants := make([]impl.UserVerificationGrant, contenders)
	for index := range grants {
		grant, err := r.led.ProveUserVerification(credentialID)
		if err != nil {
			r.addViolation("wave counter grant: " + err.Error())
			return
		}
		grants[index] = grant
	}
	start := make(chan struct{})
	var fanout sync.WaitGroup
	var mu sync.Mutex
	distribution := make(map[string]int)
	var accepted int64
	for index := 0; index < contenders; index++ {
		fanout.Add(1)
		go func(index int) {
			defer fanout.Done()
			<-start
			receipt, err := r.doAssert(&r.waveCalls, "wave-counter", "wave-counter-equal",
				assertEvidence(credentialID, "dev-wave", grants[index].ID, 101,
					impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1), "", nil)
			key := sentinelKey(err)
			mu.Lock()
			distribution[key]++
			mu.Unlock()
			if err == nil && receipt.Accepted {
				atomic.AddInt64(&accepted, 1)
			}
			if err != nil && !errors.Is(err, impl.ErrCounterRegression) && !errors.Is(err, impl.ErrCredentialQuarantined) {
				r.addViolation(fmt.Sprintf("wave counter unexpected error: %v", err))
			}
		}(index)
	}
	close(start)
	fanout.Wait()

	view, err := r.led.Credential(credentialID)
	ok := accepted == 1 && distribution[sentinelKey(impl.ErrCounterRegression)] == 2 &&
		distribution[sentinelKey(impl.ErrCredentialQuarantined)] == 13 &&
		err == nil && view.SignCounter == 101 && view.Strikes == 2 && view.Status == impl.CredentialQuarantined
	r.addWave(WaveReport{Name: "counter-equal-16-threshold2", Calls: contenders, Accepted: int(accepted), Distribution: distribution, OK: ok,
		Detail: "exactly one linearized accept; first two clones raise strikes to quarantine; remaining 13 hit the quarantine gate"})
	if !ok {
		r.addViolation(fmt.Sprintf("wave counter linearization failed accepted=%d dist=%v view=%+v err=%v", accepted, distribution, view, err))
	}

	const uvContenders = 16
	uvStart := make(chan struct{})
	var uvWG sync.WaitGroup
	uvDist := make(map[string]int)
	var uvMu sync.Mutex
	for index := 0; index < uvContenders; index++ {
		uvWG.Add(1)
		go func() {
			defer uvWG.Done()
			<-uvStart
			_, uvErr := r.led.ProveUserVerification(credentialID)
			key := sentinelKey(uvErr)
			uvMu.Lock()
			uvDist[key]++
			uvMu.Unlock()
			r.tr.record(TraceRecord{Worker: "wave-uv", Phase: "wave-quarantine-uv", Op: "grant",
				CredentialID: credentialID, AttackCategory: "face1_quarantine_gate",
				Expected: sentinelKey(impl.ErrCredentialQuarantined), Sentinel: key, Error: errText(uvErr)})
			r.category("face1_quarantine_gate", impl.ErrCredentialQuarantined, uvErr)
		}()
	}
	close(uvStart)
	uvWG.Wait()
	if uvDist[sentinelKey(impl.ErrCredentialQuarantined)] != uvContenders {
		r.addViolation(fmt.Sprintf("quarantine UV wave distribution=%v", uvDist))
	}
	if err := r.led.RevokeCredential(credentialID); err != nil {
		r.addViolation("wave counter revoke: " + err.Error())
	}
}

func (r *Runner) runWaveSync(wg *sync.WaitGroup) {
	defer wg.Done()
	const contenders = 8
	start := make(chan struct{})
	var fanout sync.WaitGroup
	var mu sync.Mutex
	distribution := make(map[string]int)
	var accepted int64
	for index := 0; index < contenders; index++ {
		deviceID := fmt.Sprintf("ws-%d", index)
		envelope := impl.SyncEnvelope{CredentialID: "wave-sync", DeviceID: deviceID, ExpectedGeneration: 1,
			NextBackupState: impl.BackupStateBackedUp, Nonce: fmt.Sprintf("ws-nonce-%d", index)}
		fanout.Add(1)
		go func() {
			defer fanout.Done()
			<-start
			_, err := r.doSync(&r.waveCalls, "wave-sync", "wave-sync-race", envelope, "", nil)
			key := sentinelKey(err)
			mu.Lock()
			distribution[key]++
			mu.Unlock()
			if err == nil {
				atomic.AddInt64(&accepted, 1)
			}
		}()
	}
	close(start)
	fanout.Wait()
	view, err := r.led.Credential("wave-sync")
	totalDeviceSyncs := 0
	for index := 0; index < contenders; index++ {
		device, deviceErr := r.led.Device(fmt.Sprintf("ws-%d", index))
		if deviceErr == nil {
			totalDeviceSyncs += device.Syncs
		}
	}
	ok := accepted == 1 && distribution[sentinelKey(nil)] == 1 &&
		distribution[sentinelKey(impl.ErrGenerationStale)] == contenders-1 &&
		err == nil && view.Generation == 2 && view.BackupState == impl.BackupStateBackedUp && totalDeviceSyncs == 1
	r.addWave(WaveReport{Name: "sync-generation-race-8", Calls: contenders, Accepted: int(accepted), Distribution: distribution, OK: ok,
		Detail: "one optimistic sync wins and advances generation; seven stale generations rejected; acting device sync count sums to one"})
	if !ok {
		r.addViolation(fmt.Sprintf("wave sync failed accepted=%d dist=%v view=%+v deviceSyncs=%d err=%v", accepted, distribution, view, totalDeviceSyncs, err))
	}
}

func (r *Runner) runWaveNonce(wg *sync.WaitGroup) {
	defer wg.Done()
	const contenders = 32
	envelope := impl.SyncEnvelope{CredentialID: "wave-nonce", DeviceID: "dev-wave", ExpectedGeneration: 2,
		NextBackupState: impl.BackupStateBackedUp, Nonce: "wave-nonce-seed"}
	start := make(chan struct{})
	var fanout sync.WaitGroup
	var mu sync.Mutex
	distribution := make(map[string]int)
	for index := 0; index < contenders; index++ {
		fanout.Add(1)
		go func() {
			defer fanout.Done()
			<-start
			_, err := r.doSync(&r.waveCalls, "wave-nonce", "wave-duplicate-nonce", envelope,
				"face2_duplicate_nonce_wave", impl.ErrDuplicateSync)
			key := sentinelKey(err)
			mu.Lock()
			distribution[key]++
			mu.Unlock()
			r.category("face2_duplicate_nonce_wave", impl.ErrDuplicateSync, err)
		}()
	}
	close(start)
	fanout.Wait()
	view, err := r.led.Credential("wave-nonce")
	ok := distribution[sentinelKey(impl.ErrDuplicateSync)] == contenders && err == nil &&
		view.Generation == 2 && view.BackupState == impl.BackupStateBackedUp
	r.addWave(WaveReport{Name: "duplicate-nonce-replay-32", Calls: contenders, Accepted: 0, Distribution: distribution, OK: ok,
		Detail: "concurrent replays of one consumed nonce are all idempotency-rejected and never advance generation twice"})
	if !ok {
		r.addViolation(fmt.Sprintf("wave nonce failed dist=%v view=%+v err=%v", distribution, view, err))
	}
}

func (r *Runner) runSnapshotPhase() SnapshotPhaseReport {
	report := SnapshotPhaseReport{OK: true}
	fail := func(format string, args ...any) {
		message := fmt.Sprintf(format, args...)
		report.Failures = append(report.Failures, message)
		r.addViolation("snapshot phase: " + message)
	}

	snapshot, err := r.led.Snapshot()
	if err != nil {
		fail("initial snapshot: %v", err)
		return report
	}
	before, err := r.led.Stats()
	if err != nil {
		fail("stats before chaos: %v", err)
		return report
	}

	var chaosWG sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		chaosWG.Add(1)
		go func(seed int) {
			defer chaosWG.Done()
			rng := rand.New(rand.NewSource(int64(9000 + seed)))
			for iteration := 0; iteration < 25; iteration++ {
				switch rng.Intn(4) {
				case 0:
					_, _ = r.led.Stats()
				case 1:
					_, _ = r.led.Credential(fmt.Sprintf("lane-w%d-elig", rng.Intn(32)))
				case 2:
					_, _ = r.led.CloneEvents("")
				default:
					_, _ = r.led.Snapshot()
				}
			}
		}(worker)
	}
	chaosWG.Add(1)
	go func() {
		defer chaosWG.Done()
		badSnapshots := [][]byte{nil, []byte("garbage"), snapshot[:len(snapshot)/2], []byte("{}"), {0x00}, []byte(`{"format":"forged"}`)}
		for iteration := 0; iteration < 24; iteration++ {
			if iteration%2 == 0 {
				if restoreErr := r.led.Restore(snapshot); restoreErr != nil {
					fail("good snapshot restore: %v", restoreErr)
				}
			} else {
				bad := badSnapshots[iteration%len(badSnapshots)]
				if restoreErr := r.led.Restore(bad); !errors.Is(restoreErr, impl.ErrBadSnapshot) {
					fail("bad snapshot iteration %d returned %v", iteration, restoreErr)
				}
			}
			report.Checks++
		}
	}()
	chaosWG.Wait()

	after, err := r.led.Stats()
	if err != nil {
		fail("stats after chaos: %v", err)
	} else if after != before {
		fail("stats mutated by snapshot chaos: before=%+v after=%+v", before, after)
	}
	waveSyncView, err := r.led.Credential("wave-sync")
	if err != nil || waveSyncView.Generation != 2 || waveSyncView.BackupState != impl.BackupStateBackedUp {
		fail("wave-sync state not preserved across snapshot chaos: %+v err=%v", waveSyncView, err)
	}

	const isoID = "iso-rec"
	if _, err := r.led.RegisterCredential(impl.CredentialSpec{ID: isoID, UserID: "alice", DeviceID: "dev-wave", Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp}); err != nil {
		fail("register isolation credential: %v", err)
		return report
	}
	baselineGrant, err := r.led.ProveUserVerification(isoID)
	if err != nil {
		fail("iso baseline grant: %v", err)
		return report
	}
	if _, err := r.led.Assert(assertEvidence(isoID, "dev-wave", baselineGrant.ID, 1, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1)); err != nil {
		fail("iso baseline assertion: %v", err)
	}
	strikeGrant, err := r.led.ProveUserVerification(isoID)
	if err != nil {
		fail("iso strike grant: %v", err)
		return report
	}
	for strike := 0; strike < 2; strike++ {
		_, strikeErr := r.doAssert(&r.phaseCalls, "snapshot-phase", "iso-clone-strike",
			assertEvidence(isoID, "dev-wave", strikeGrant.ID, 1, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1),
			"face1_iso_recovery", impl.ErrCounterRegression)
		r.category("face1_iso_recovery", impl.ErrCounterRegression, strikeErr)
	}
	isoView, err := r.led.Credential(isoID)
	if err != nil || isoView.Status != impl.CredentialQuarantined || isoView.Strikes != 2 {
		fail("iso not quarantined after two strikes: %+v err=%v", isoView, err)
	}
	isoSnapshot, err := r.led.Snapshot()
	if err != nil {
		fail("iso snapshot: %v", err)
		return report
	}
	if err := r.led.Restore(isoSnapshot); err != nil {
		fail("restore iso snapshot: %v", err)
	}
	restoredIso, err := r.led.Credential(isoID)
	if err != nil || restoredIso.Status != impl.CredentialQuarantined || restoredIso.Strikes != 2 {
		fail("isolation marker lost after snapshot restore: %+v err=%v", restoredIso, err)
	}
	if _, grantErr := r.led.ProveUserVerification(isoID); !errors.Is(grantErr, impl.ErrCredentialQuarantined) {
		fail("UV grant after isolation restore returned %v", grantErr)
	}
	_, assertErr := r.doAssert(&r.phaseCalls, "snapshot-phase", "iso-assert-restored",
		assertEvidence(isoID, "dev-wave", "after-restore-probe", 9, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1),
		"face1_iso_recovery", impl.ErrCredentialQuarantined)
	r.category("face1_iso_recovery", impl.ErrCredentialQuarantined, assertErr)
	if restoreErr := r.led.Restore([]byte("corrupted-snapshot-bytes")); !errors.Is(restoreErr, impl.ErrBadSnapshot) {
		fail("corrupt restore after isolation returned %v", restoreErr)
	}
	postBadIso, err := r.led.Credential(isoID)
	if err != nil || postBadIso.Status != impl.CredentialQuarantined {
		fail("isolation changed by failed restore: %+v err=%v", postBadIso, err)
	}
	if err := r.led.RevokeCredential(isoID); err != nil {
		fail("revoke iso: %v", err)
	}
	revokedSnapshot, err := r.led.Snapshot()
	if err != nil {
		fail("revoked snapshot: %v", err)
		return report
	}
	if err := r.led.Restore(revokedSnapshot); err != nil {
		fail("restore revoked snapshot: %v", err)
	}
	revokedView, err := r.led.Credential(isoID)
	if err != nil || revokedView.Status != impl.CredentialRevoked {
		fail("revoked state lost after restore: %+v err=%v", revokedView, err)
	}
	_, revokedAssertErr := r.doAssert(&r.phaseCalls, "snapshot-phase", "iso-assert-revoked",
		assertEvidence(isoID, "dev-wave", "revoked-probe", 9, impl.EligibilityEligible, impl.BackupStateNotBackedUp, 1),
		"face1_iso_recovery", impl.ErrCredentialRevoked)
	r.category("face1_iso_recovery", impl.ErrCredentialRevoked, revokedAssertErr)

	report.OK = len(report.Failures) == 0
	return report
}

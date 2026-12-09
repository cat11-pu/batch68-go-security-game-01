// Command mac74373verify is the repeatable real-load acceptance harness for
// batch68-go-safety-auth-07 (macaroon caveat attenuation). It exercises both
// acceptance surfaces with real goroutine concurrency, snapshot recovery,
// request tracing and runtime sampling, and writes a JSON report plus JSONL
// trace under -outdir. It exits non-zero when any threshold is violated.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-auth-07"
)

type traceEvent struct {
	Seq    int64  `json:"seq"`
	Time   string `json:"ts"`
	Gate   string `json:"gate"`
	Round  int    `json:"round,omitempty"`
	Worker int    `json:"worker,omitempty"`
	OK     bool   `json:"ok"`
	Err    string `json:"err,omitempty"`
	Note   string `json:"note,omitempty"`
}

type tracer struct {
	mu  sync.Mutex
	f   *os.File
	seq int64
}

func (tr *tracer) log(gate string, event traceEvent) {
	event.Seq = atomic.AddInt64(&tr.seq, 1)
	event.Time = time.Now().Format(time.RFC3339Nano)
	event.Gate = gate
	line, _ := json.Marshal(event)
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.f != nil {
		_, _ = tr.f.Write(append(line, '\n'))
	}
}

type gateReport struct {
	Name    string           `json:"name"`
	Pass    bool             `json:"pass"`
	Detail  string           `json:"detail"`
	Metrics map[string]int64 `json:"metrics,omitempty"`
}

type report struct {
	GeneratedAt string       `json:"generated_at"`
	GoVersion   string       `json:"go_version"`
	GOMAXPROCS  int          `json:"gomaxprocs"`
	NumCPU      int          `json:"num_cpu"`
	Rounds      int          `json:"rounds"`
	Gates       []gateReport `json:"gates"`
	OverallPass bool         `json:"overall_pass"`
}

func standardConfig() impl.MacaroonConfig {
	return impl.MacaroonConfig{
		MaxCaveats:        4,
		MaxDischargeDepth: 2,
		TokenTTLSec:       1000,
		RevocationLimit:   4096,
	}
}

func newService(cfg impl.MacaroonConfig) *impl.MacaroonCaveatAttenuation {
	service := impl.NewMacaroonCaveatAttenuation(cfg)
	if _, err := service.RegisterRoot("issuer-1", "root-secret"); err != nil {
		panic(fmt.Sprintf("RegisterRoot: %v", err))
	}
	return service
}

func gateFace1Concurrent(trace *tracer) gateReport {
	const workers = 64
	service := newService(standardConfig())
	base, err := service.Mint("issuer-1", "alice", nil, 1000)
	if err != nil {
		return gateReport{Name: "face1_concurrent_64", Pass: false, Detail: fmt.Sprintf("mint: %v", err)}
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	tokens := make([]impl.CapabilityToken, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			tokens[index], errs[index] = service.Attenuate(base, fmt.Sprintf("slot=%d", index))
			trace.log("face1_concurrent_64", traceEvent{Worker: index, OK: errs[index] == nil, Err: errText(errs[index])})
		}(i)
	}
	close(start)
	wg.Wait()

	successes, ownCaveat, verified, uniqueSigs := int64(0), int64(0), int64(0), int64(0)
	sigs := make(map[string]struct{}, workers)
	for i := 0; i < workers; i++ {
		if errs[i] == nil {
			successes++
		}
		want := fmt.Sprintf("slot=%d", i)
		if len(tokens[i].Caveats) == 1 && tokens[i].Caveats[0] == want {
			ownCaveat++
		}
		if err := service.Verify(tokens[i], map[string]string{"slot": fmt.Sprintf("%d", i)}, 1000); err == nil {
			verified++
		}
		if _, dup := sigs[tokens[i].Signature]; !dup && tokens[i].Signature != "" {
			sigs[tokens[i].Signature] = struct{}{}
		}
	}
	uniqueSigs = int64(len(sigs))
	pass := successes == workers && ownCaveat == workers && verified == workers && uniqueSigs == workers
	return gateReport{
		Name:   "face1_concurrent_64",
		Pass:   pass,
		Detail: fmt.Sprintf("success=%d/%d own_caveat=%d verify=%d unique_sig=%d", successes, workers, ownCaveat, verified, uniqueSigs),
		Metrics: map[string]int64{
			"workers": workers, "successes": successes, "own_caveat": ownCaveat,
			"verified": verified, "unique_signatures": uniqueSigs,
		},
	}
}

func gateFace1TamperAndBudget(trace *tracer) gateReport {
	service := newService(standardConfig())
	base, err := service.Mint("issuer-1", "alice", []string{"role=user"}, 1000)
	if err != nil {
		return gateReport{Name: "face1_tamper_budget", Pass: false, Detail: fmt.Sprintf("mint: %v", err)}
	}
	var branches []impl.CapabilityToken
	for i := 0; i < 64; i++ {
		token, err := service.Attenuate(base, fmt.Sprintf("slot=%d", i))
		if err != nil {
			return gateReport{Name: "face1_tamper_budget", Pass: false, Detail: fmt.Sprintf("setup %d: %v", i, err)}
		}
		branches = append(branches, token)
	}

	accepted := int64(0)
	attackCount := int64(0)
	check := func(label string, token impl.CapabilityToken, ctx map[string]string) {
		attackCount++
		err := service.Verify(token, ctx, 1000)
		ok := err != nil
		trace.log("face1_tamper", traceEvent{OK: ok, Err: errText(err), Note: label})
		if err == nil {
			atomic.AddInt64(&accepted, 1)
		}
	}
	for i, token := range branches {
		slotCtx := map[string]string{"role": "user", "slot": fmt.Sprintf("%d", i)}
		dropLast := token
		dropLast.Caveats = append([]string{}, token.Caveats[:len(token.Caveats)-1]...)
		check("drop-caveat", dropLast, map[string]string{"role": "user"})
		dropAll := token
		dropAll.Caveats = nil
		check("drop-all", dropAll, nil)
		oldSig := token
		oldSig.Signature = base.Signature
		check("revert-old-signature", oldSig, slotCtx)
		esc := token
		esc.Caveats = append(append([]string{}, token.Caveats...), "role=admin")
		check("escalate-caveat", esc, map[string]string{"role": "admin", "slot": fmt.Sprintf("%d", i)})
		subj := token
		subj.Subject = "mallory"
		check("tamper-subject", subj, slotCtx)
	}
	escBase := base
	escBase.Caveats = []string{"role=admin"}
	check("base-escalation", escBase, map[string]string{"role": "admin"})

	// Budget: 100 oversized Mints + 20 sequential overflows + 64 concurrent.
	attempts, budgetRejects := int64(0), int64(0)
	for round := 0; round < 20; round++ {
		for count := 5; count <= 9; count++ {
			caveats := make([]string, count)
			for i := range caveats {
				caveats[i] = fmt.Sprintf("c%d=%d", i, round*10+i)
			}
			attempts++
			_, mintErr := service.Mint("issuer-1", "alice", caveats, 1000)
			if isErr(mintErr, impl.ErrCaveatBudget) {
				budgetRejects++
			} else {
				trace.log("face1_budget", traceEvent{OK: false, Err: errText(mintErr), Note: "oversized mint not budget"})
			}
		}
	}
	chain := newMustMint(service, "alice", nil)
	for i := 0; i < 4; i++ {
		chain, err = service.Attenuate(chain, fmt.Sprintf("chain=%d", i))
		if err != nil {
			return gateReport{Name: "face1_tamper_budget", Pass: false, Detail: fmt.Sprintf("legit append %d: %v", i, err)}
		}
	}
	for i := 0; i < 20; i++ {
		attempts++
		_, attErr := service.Attenuate(chain, fmt.Sprintf("overflow=%d", i))
		if isErr(attErr, impl.ErrCaveatBudget) {
			budgetRejects++
		}
	}
	var wg sync.WaitGroup
	var concurrentBudget int64
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, attErr := service.Attenuate(chain, fmt.Sprintf("conc-overflow=%d", index))
			if isErr(attErr, impl.ErrCaveatBudget) {
				atomic.AddInt64(&concurrentBudget, 1)
			}
		}(i)
	}
	wg.Wait()
	attempts += 64
	budgetRejects += concurrentBudget
	rejectRate := float64(0)
	if attempts > 0 {
		rejectRate = float64(budgetRejects) / float64(attempts)
	}

	pass := accepted == 0 && budgetRejects == attempts && concurrentBudget == 64
	return gateReport{
		Name:   "face1_tamper_budget",
		Pass:   pass,
		Detail: fmt.Sprintf("tamper_accepts=%d/%d budget_reject_rate=%.4f (%d/%d) concurrent_budget=%d", accepted, attackCount, rejectRate, budgetRejects, attempts, concurrentBudget),
		Metrics: map[string]int64{
			"tamper_attacks": attackCount, "tamper_accepts": accepted,
			"budget_attempts": attempts, "budget_rejects": budgetRejects,
			"concurrent_budget_rejects": concurrentBudget,
		},
	}
}

func gateFace2Discharges(trace *tracer) gateReport {
	cfg := standardConfig()
	cfg.MaxDischargeDepth = 4
	service := newService(cfg)
	if _, err := service.RegisterRoot("issuer-2", "other-secret"); err != nil {
		return gateReport{Name: "face2_discharge_binding", Pass: false, Detail: err.Error()}
	}
	token := newMustMint(service, "alice", []string{"thirdparty:a", "thirdparty:b", "thirdparty:c"})
	dA := mustDischarge(service, "issuer-1", "a", "alice")
	dB := mustDischarge(service, "issuer-1", "b", "alice")
	dC := mustDischarge(service, "issuer-1", "c", "alice")
	dMallory := mustDischarge(service, "issuer-1", "a", "mallory")
	dI2 := mustDischarge(service, "issuer-2", "a", "alice")
	collisionD := mustDischarge(service, "issuer-1", "a", "b\x00alice")

	wrongAccepts := int64(0)
	attachCases := []struct {
		id, d   string
		wantErr error
	}{
		{"b", dA, impl.ErrDischargeInvalid}, {"a", dB, impl.ErrDischargeInvalid},
		{"c", dA, impl.ErrDischargeInvalid}, {"a", dMallory, impl.ErrDischargeInvalid},
		{"a", dI2, impl.ErrDischargeInvalid}, {"a", "forged", impl.ErrDischargeInvalid},
		{"a\x00b", collisionD, impl.ErrDischargeInvalid},
		{"zzz", dA, impl.ErrInvalidRequest}, {"a", "", impl.ErrInvalidRequest},
	}
	collisionToken := newMustMint(service, "alice", []string{"thirdparty:a\x00b"})
	for _, tc := range attachCases {
		target := token
		if tc.id == "a\x00b" {
			target = collisionToken
		}
		_, err := service.AttachDischarge(target, tc.id, tc.d)
		ok := isErr(err, tc.wantErr)
		trace.log("face2_discharge", traceEvent{OK: ok, Err: errText(err), Note: "attach:" + tc.id})
		if err == nil || !isErr(err, tc.wantErr) {
			wrongAccepts++
		}
	}

	withA, err := service.AttachDischarge(token, "a", dA)
	if err != nil {
		return gateReport{Name: "face2_discharge_binding", Pass: false, Detail: fmt.Sprintf("attach a: %v", err)}
	}
	withAB, _ := service.AttachDischarge(withA, "b", dB)
	full, err := service.AttachDischarge(withAB, "c", dC)
	if err != nil || service.Verify(full, nil, 1000) != nil {
		return gateReport{Name: "face2_discharge_binding", Pass: false, Detail: "valid discharge flow broken"}
	}

	cloneMap := func(in map[string]string) map[string]string {
		out := make(map[string]string, len(in))
		for k, v := range in {
			out[k] = v
		}
		return out
	}
	verifyCases := []struct {
		mutate func(map[string]string)
		want   error
	}{
		{func(m map[string]string) { m["a"], m["b"] = dB, dA }, impl.ErrDischargeInvalid},
		{func(m map[string]string) { m["a"] = dC }, impl.ErrDischargeInvalid},
		{func(m map[string]string) { m["b"] = "deadbeef" }, impl.ErrDischargeInvalid},
		{func(m map[string]string) { delete(m, "c") }, impl.ErrDischargeMissing},
	}
	for i, tc := range verifyCases {
		attack := full
		attack.Discharges = cloneMap(full.Discharges)
		tc.mutate(attack.Discharges)
		err := service.Verify(attack, nil, 1000)
		ok := isErr(err, tc.want)
		trace.log("face2_discharge", traceEvent{Round: i, OK: ok, Err: errText(err), Note: "verify-swap"})
		if err == nil || !isErr(err, tc.want) {
			wrongAccepts++
		}
	}

	// Symmetric NUL collision orientation must also be rejected.
	col2 := newMustMint(service, "b\x00alice", []string{"thirdparty:a"})
	colD2 := mustDischarge(service, "issuer-1", "a\x00b", "alice")
	if _, err := service.AttachDischarge(col2, "a", colD2); !isErr(err, impl.ErrDischargeInvalid) {
		wrongAccepts++
		trace.log("face2_discharge", traceEvent{OK: false, Err: errText(err), Note: "collision-orientation-2"})
	}

	pass := wrongAccepts == 0
	return gateReport{
		Name:   "face2_discharge_binding",
		Pass:   pass,
		Detail: fmt.Sprintf("wrong_discharge_accepts=%d (attach+verify swap matrix incl. NUL collisions)", wrongAccepts),
		Metrics: map[string]int64{
			"wrong_accepts": wrongAccepts,
			"attach_cases":  int64(len(attachCases)),
			"verify_cases":  int64(len(verifyCases)),
		},
	}
}

func gateFace2Rotation(trace *tracer) gateReport {
	service := newService(standardConfig())
	old1 := newMustMint(service, "carol", nil)
	root2, err := service.RotateRoot("issuer-1")
	if err != nil || root2.Epoch != 2 {
		return gateReport{Name: "face2_root_rotation", Pass: false, Detail: fmt.Sprintf("rotate1: %+v %v", root2, err)}
	}
	old2 := newMustMint(service, "carol", []string{"role=user"})
	root3, err := service.RotateRoot("issuer-1")
	if err != nil || root3.Epoch != 3 {
		return gateReport{Name: "face2_root_rotation", Pass: false, Detail: fmt.Sprintf("rotate2: %+v %v", root3, err)}
	}
	oldAccepts := int64(0)
	checks := int64(0)
	for i := 0; i < 100; i++ {
		checks++
		if err := service.Verify(old1, nil, 1000); err == nil {
			oldAccepts++
		} else if !isErr(err, impl.ErrRootInactive) {
			trace.log("face2_rotation", traceEvent{Round: i, OK: false, Err: errText(err), Note: "old1 unexpected"})
		}
		checks++
		if err := service.Verify(old2, map[string]string{"role": "user"}, 1000); err == nil {
			oldAccepts++
		} else if !isErr(err, impl.ErrRootInactive) {
			trace.log("face2_rotation", traceEvent{Round: i, OK: false, Err: errText(err), Note: "old2 unexpected"})
		}
	}
	fresh := newMustMint(service, "carol", nil)
	freshOK := service.Verify(fresh, nil, 1000) == nil && fresh.Epoch == 3
	data, snapErr := service.Snapshot()
	restored := impl.NewMacaroonCaveatAttenuation(standardConfig())
	restoreOK := snapErr == nil && restored.Restore(data) == nil
	restoredOK := restoreOK && func() bool {
		info, ok := restored.RootInfo("issuer-1")
		return ok && info.Epoch == 3 && restored.Verify(fresh, nil, 1000) == nil &&
			isErr(restored.Verify(old1, nil, 1000), impl.ErrRootInactive)
	}()
	pass := oldAccepts == 0 && freshOK && restoredOK && old2.Epoch == 2
	return gateReport{
		Name:   "face2_root_rotation",
		Pass:   pass,
		Detail: fmt.Sprintf("old_epoch_accepts=%d/%d fresh_epoch3_ok=%v snapshot_restore_ok=%v", oldAccepts, checks, freshOK, restoredOK),
		Metrics: map[string]int64{
			"old_verify_checks": checks, "old_epoch_accepts": oldAccepts,
			"final_epoch": int64(root3.Epoch),
		},
	}
}

func gateRevokeRace(rounds int, trace *tracer) gateReport {
	service := impl.NewMacaroonCaveatAttenuation(standardConfig())
	if _, err := service.RegisterRoot("issuer-1", "root-secret"); err != nil {
		return gateReport{Name: "face2_revoke_race_2000", Pass: false, Detail: err.Error()}
	}
	var wg sync.WaitGroup
	var passMu sync.Mutex
	postPasses := int64(0)
	revokeFailures := int64(0)
	start := time.Now()
	for round := 0; round < rounds; round++ {
		victim, err := service.Mint("issuer-1", "dave", nil, 1000)
		if err != nil {
			return gateReport{Name: "face2_revoke_race_2000", Pass: false, Detail: fmt.Sprintf("mint round %d: %v", round, err)}
		}
		done := make(chan struct{})
		wg.Add(2)
		go func(id string) {
			defer wg.Done()
			revErr := service.Revoke(id)
			if revErr != nil {
				atomic.AddInt64(&revokeFailures, 1)
			}
			close(done)
		}(victim.ID)
		go func(token impl.CapabilityToken, round int) {
			defer wg.Done()
			<-done
			verifyErr := service.Verify(token, nil, 1000)
			ok := verifyErr == nil
			trace.log("face2_revoke_race", traceEvent{Round: round, OK: !ok || isErr(verifyErr, impl.ErrTokenRevoked), Err: errText(verifyErr)})
			if verifyErr == nil {
				passMu.Lock()
				atomic.AddInt64(&postPasses, 1)
				passMu.Unlock()
			}
		}(victim, round)
	}
	wg.Wait()
	durationMS := time.Since(start).Milliseconds()
	pass := postPasses == 0 && revokeFailures == 0
	return gateReport{
		Name:   "face2_revoke_race_rounds",
		Pass:   pass,
		Detail: fmt.Sprintf("rounds=%d post_revoke_passes=%d revoke_failures=%d duration_ms=%d", rounds, postPasses, revokeFailures, durationMS),
		Metrics: map[string]int64{
			"rounds": int64(rounds), "post_revoke_passes": postPasses,
			"revoke_failures": revokeFailures, "duration_ms": durationMS,
		},
	}
}

func gateRevocationCap(trace *tracer) gateReport {
	cfg := standardConfig()
	cfg.RevocationLimit = 4096
	service := newService(cfg)
	for i := 0; i < 4096; i++ {
		if err := service.Revoke(fmt.Sprintf("token-%d", i)); err != nil {
			return gateReport{Name: "face2_revocation_cap_4096", Pass: false, Detail: fmt.Sprintf("boundary revoke %d: %v", i, err)}
		}
	}
	overflowErr := service.Revoke("token-overflow")
	boundaryOK := isErr(overflowErr, impl.ErrRevocationFull)
	trace.log("face2_revocation_cap", traceEvent{OK: boundaryOK, Err: errText(overflowErr), Note: "4097th"})

	stormService := newService(cfg)

	var wg sync.WaitGroup
	var accepted, full, other int64
	for i := 0; i < 5000; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			err := stormService.Revoke(fmt.Sprintf("storm-%d", index))
			switch {
			case err == nil:
				atomic.AddInt64(&accepted, 1)
			case isErr(err, impl.ErrRevocationFull):
				atomic.AddInt64(&full, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}(i)
	}
	wg.Wait()
	pass := boundaryOK && accepted == 4096 && full == 904 && other == 0 && stormService.Stats().Revoked == 4096
	return gateReport{
		Name: "face2_revocation_cap_4096",
		Pass: pass,
		Detail: fmt.Sprintf("sequential_4096_ok boundary_4097=%v concurrent accepted=%d full=%d other=%d stats_revoked=%d",
			boundaryOK, accepted, full, other, stormService.Stats().Revoked),
		Metrics: map[string]int64{
			"limit": 4096, "concurrent_accepted": accepted,
			"concurrent_full": full, "concurrent_other": other,
		},
	}
}

func gateSnapshotRecovery(trace *tracer) gateReport {
	cfg := standardConfig()
	service := newService(cfg)
	good := newMustMint(service, "alice", []string{"role=user"})
	revoked := newMustMint(service, "bob", nil)
	if err := service.Revoke(revoked.ID); err != nil {
		return gateReport{Name: "snapshot_recovery", Pass: false, Detail: err.Error()}
	}
	data, err := service.Snapshot()
	if err != nil {
		return gateReport{Name: "snapshot_recovery", Pass: false, Detail: fmt.Sprintf("snapshot: %v", err)}
	}
	restored := impl.NewMacaroonCaveatAttenuation(cfg)
	if err := restored.Restore(data); err != nil {
		return gateReport{Name: "snapshot_recovery", Pass: false, Detail: fmt.Sprintf("restore: %v", err)}
	}
	goodOK := restored.Verify(good, map[string]string{"role": "user"}, 1000) == nil
	revokedOK := isErr(restored.Verify(revoked, nil, 1000), impl.ErrTokenRevoked)
	revokeKept := restored.IsRevoked(revoked.ID)

	bad := [][]byte{nil, []byte("garbage"), []byte(`{"format":"nope"}`),
		[]byte(`{"format":"macaroon-caveat-attenuation/74373/v1","roots":[{"issuer":"i","epoch":1,"secret":"a"},{"issuer":"i","epoch":1,"secret":"b"}]}`)}
	badRejected := int64(0)
	for i, b := range bad {
		err := restored.Restore(b)
		if isErr(err, impl.ErrBadSnapshot) {
			badRejected++
		}
		trace.log("snapshot_recovery", traceEvent{Round: i, OK: isErr(err, impl.ErrBadSnapshot), Err: errText(err), Note: "bad-snapshot"})
	}
	stateIntact := restored.Verify(good, map[string]string{"role": "user"}, 1000) == nil && restored.IsRevoked(revoked.ID)
	pass := goodOK && revokedOK && revokeKept && badRejected == int64(len(bad)) && stateIntact
	return gateReport{
		Name:    "snapshot_recovery",
		Pass:    pass,
		Detail:  fmt.Sprintf("token_restore=%v revocation_restore=%v bad_snapshots_rejected=%d/%d state_intact=%v", goodOK, revokedOK, badRejected, len(bad), stateIntact),
		Metrics: map[string]int64{"bad_snapshots": int64(len(bad)), "bad_rejected": badRejected},
	}
}

func gateChaos(trace *tracer) gateReport {
	cfg := standardConfig()
	service := newService(cfg)
	base := newMustMint(service, "alice", []string{"role=user"})
	third := newMustMint(service, "alice", []string{"thirdparty:auth"})
	d := mustDischarge(service, "issuer-1", "auth", "alice")
	withD, err := service.AttachDischarge(third, "auth", d)
	if err != nil {
		return gateReport{Name: "chaos_mixed", Pass: false, Detail: err.Error()}
	}
	target := impl.NewMacaroonCaveatAttenuation(cfg)
	stop := make(chan struct{})
	var snapWG sync.WaitGroup
	snapWG.Add(1)
	go func() {
		defer snapWG.Done()
		for {
			select {
			case <-stop:
				return
			default:
				data, snapErr := service.Snapshot()
				if snapErr == nil {
					_ = target.Restore(data)
				}
			}
		}
	}()

	beforeG := runtime.NumGoroutine()
	var beforeMem runtime.MemStats
	runtime.ReadMemStats(&beforeMem)
	var wg sync.WaitGroup
	var panics, unexpected, ops int64
	const workers, iterations = 16, 100
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					atomic.AddInt64(&panics, 1)
					trace.log("chaos_mixed", traceEvent{Worker: id, OK: false, Note: fmt.Sprintf("panic:%v", r)})
				}
			}()
			for i := 0; i < iterations; i++ {
				switch (id + i) % 8 {
				case 0:
					if _, e := service.Attenuate(base, fmt.Sprintf("w%d-c%d", id, i)); e != nil {
						atomic.AddInt64(&unexpected, 1)
					}
				case 1:
					if e := service.Verify(base, map[string]string{"role": "user"}, 1000); e != nil {
						atomic.AddInt64(&unexpected, 1)
					}
				case 2:
					if e := service.Verify(withD, nil, 1000); e != nil {
						atomic.AddInt64(&unexpected, 1)
					}
				case 3:
					if e := service.Revoke(fmt.Sprintf("chaos-%d-%d", id, i)); e != nil {
						atomic.AddInt64(&unexpected, 1)
					}
				case 4:
					_ = service.IsRevoked(fmt.Sprintf("chaos-%d-%d", id, i))
				case 5:
					_, _ = service.Snapshot()
				case 6:
					_ = service.Stats()
				case 7:
					_, _ = service.RootInfo("issuer-1")
				}
				atomic.AddInt64(&ops, 1)
			}
		}(w)
	}
	wg.Wait()
	close(stop)
	snapWG.Wait()
	time.Sleep(50 * time.Millisecond)
	afterG := runtime.NumGoroutine()
	var afterMem runtime.MemStats
	runtime.ReadMemStats(&afterMem)
	heapMB := float64(afterMem.HeapAlloc) / 1024 / 1024

	pass := panics == 0 && unexpected == 0 && ops == workers*iterations && afterG <= beforeG+4
	return gateReport{
		Name: "chaos_mixed_stability",
		Pass: pass,
		Detail: fmt.Sprintf("ops=%d panics=%d unexpected=%d goroutines_before=%d_after=%d heap_alloc_mb=%.3f",
			ops, panics, unexpected, beforeG, afterG, heapMB),
		Metrics: map[string]int64{
			"operations": ops, "panics": panics, "unexpected_errors": unexpected,
			"goroutines_before": int64(beforeG), "goroutines_after": int64(afterG),
			"heap_alloc_bytes": int64(afterMem.HeapAlloc),
		},
	}
}

func newMustMint(service *impl.MacaroonCaveatAttenuation, subject string, caveats []string) impl.CapabilityToken {
	token, err := service.Mint("issuer-1", subject, caveats, 1000)
	if err != nil {
		panic(fmt.Sprintf("Mint(%s): %v", subject, err))
	}
	return token
}

func mustDischarge(service *impl.MacaroonCaveatAttenuation, issuer, caveatID, subject string) string {
	value, err := service.IssueDischarge(issuer, caveatID, subject)
	if err != nil {
		panic(fmt.Sprintf("IssueDischarge(%s,%s,%s): %v", issuer, caveatID, subject, err))
	}
	return value
}

func isErr(err, target error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, target)
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func main() {
	rounds := flag.Int("rounds", 2000, "revoke/verify race rounds")
	outdir := flag.String("outdir", filepath.Join("artifacts", "mac74373"), "directory for report and trace")
	flag.Parse()

	if err := os.MkdirAll(*outdir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir outdir: %v\n", err)
		os.Exit(2)
	}
	traceFile, err := os.Create(filepath.Join(*outdir, "mac74373-trace.jsonl"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "create trace: %v\n", err)
		os.Exit(2)
	}
	defer traceFile.Close()
	trace := &tracer{f: traceFile}

	gates := []gateReport{
		gateFace1Concurrent(trace),
		gateFace1TamperAndBudget(trace),
		gateFace2Discharges(trace),
		gateFace2Rotation(trace),
		gateRevokeRace(*rounds, trace),
		gateRevocationCap(trace),
		gateSnapshotRecovery(trace),
		gateChaos(trace),
	}
	overall := true
	for _, gate := range gates {
		status := "PASS"
		if !gate.Pass {
			status = "FAIL"
			overall = false
		}
		fmt.Printf("[%s] %s: %s\n", status, gate.Name, gate.Detail)
	}

	rep := report{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		GoVersion:   runtime.Version(),
		GOMAXPROCS:  runtime.GOMAXPROCS(0),
		NumCPU:      runtime.NumCPU(),
		Rounds:      *rounds,
		Gates:       gates,
		OverallPass: overall,
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "marshal report: %v\n", err)
		os.Exit(2)
	}
	reportPath := filepath.Join(*outdir, "mac74373-acceptance-report.json")
	if err := os.WriteFile(reportPath, data, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write report: %v\n", err)
		os.Exit(2)
	}
	fmt.Printf("\nreport: %s\n trace: %s\n", reportPath, filepath.Join(*outdir, "mac74373-trace.jsonl"))
	if !overall {
		fmt.Println("OVERALL: FAIL")
		os.Exit(1)
	}
	fmt.Println("OVERALL: PASS")
}

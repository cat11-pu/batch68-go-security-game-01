package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-07"
)

func mac74373StandardConfig() impl.MacaroonConfig {
	return impl.MacaroonConfig{
		MaxCaveats:        4,
		MaxDischargeDepth: 2,
		TokenTTLSec:       1000,
		RevocationLimit:   4096,
	}
}

func mac74373NewService(t *testing.T, cfg impl.MacaroonConfig) *impl.MacaroonCaveatAttenuation {
	t.Helper()
	service := impl.NewMacaroonCaveatAttenuation(cfg)
	if _, err := service.RegisterRoot("issuer-1", "root-secret"); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	return service
}

func mac74373MustMint(t *testing.T, service *impl.MacaroonCaveatAttenuation, subject string, caveats []string, now int64) impl.CapabilityToken {
	t.Helper()
	token, err := service.Mint("issuer-1", subject, caveats, now)
	if err != nil {
		t.Fatalf("Mint failed: %v", err)
	}
	return token
}

func mac74373CloneDischarges(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

// Acceptance face 1: 64 goroutines append different caveats to the same base
// token; every call succeeds and each branch keeps only its own caveat.
func TestMac74373Face1SixtyFourConcurrentBranches(t *testing.T) {
	service := mac74373NewService(t, mac74373StandardConfig())
	base := mac74373MustMint(t, service, "alice", nil, 1000)

	const workers = 64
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
		}(i)
	}
	close(start)
	wg.Wait()

	signatures := make(map[string]int, workers)
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d Attenuate failed: %v", i, errs[i])
		}
		token := tokens[i]
		wantCaveat := fmt.Sprintf("slot=%d", i)
		if len(token.Caveats) != 1 || token.Caveats[0] != wantCaveat {
			t.Fatalf("worker %d caveats = %v, want only [%s]", i, token.Caveats, wantCaveat)
		}
		if token.ID != base.ID || token.Issuer != base.Issuer || token.Epoch != base.Epoch || token.Subject != base.Subject {
			t.Fatalf("worker %d lost token identity: %+v vs base %+v", i, token, base)
		}
		if err := service.Verify(token, map[string]string{"slot": fmt.Sprintf("%d", i)}, 1000); err != nil {
			t.Fatalf("worker %d own-slot Verify failed: %v", i, err)
		}
		wrongSlot := fmt.Sprintf("%d", (i+1)%workers)
		if err := service.Verify(token, map[string]string{"slot": wrongSlot}, 1000); !errors.Is(err, impl.ErrCaveatMismatch) {
			t.Fatalf("worker %d cross-slot Verify err = %v, want ErrCaveatMismatch", i, err)
		}
		signatures[token.Signature]++
	}
	if len(signatures) != workers {
		t.Fatalf("unique signatures = %d, want %d", len(signatures), workers)
	}
	if stats := service.Stats(); stats.Attenuated != workers || stats.Minted != 1 {
		t.Fatalf("stats = %+v, want Minted=1 Attenuated=%d", stats, workers)
	}
}

// Deleting caveats, reverting to an old signature or adding escalation caveats
// must never verify; the accepted-attack count is zero.
func TestMac74373Face1DeleteAndEscalationZeroAccept(t *testing.T) {
	service := mac74373NewService(t, mac74373StandardConfig())
	base := mac74373MustMint(t, service, "alice", []string{"role=user"}, 1000)

	const branches = 64
	tokens := make([]impl.CapabilityToken, branches)
	for i := 0; i < branches; i++ {
		token, err := service.Attenuate(base, fmt.Sprintf("slot=%d", i))
		if err != nil {
			t.Fatalf("setup attenuation %d failed: %v", i, err)
		}
		tokens[i] = token
	}

	accepted := 0
	rejections := make(map[string]int)
	reject := func(label string, token impl.CapabilityToken, context map[string]string) {
		t.Helper()
		err := service.Verify(token, context, 1000)
		if err == nil {
			accepted++
			t.Errorf("attack %s was ACCEPTED", label)
			return
		}
		rejections[err.Error()]++
	}

	for i, token := range tokens {
		label := fmt.Sprintf("branch-%d", i)
		slotContext := map[string]string{"role": "user", "slot": fmt.Sprintf("%d", i)}

		dropLast := token
		dropLast.Caveats = append([]string{}, token.Caveats[:len(token.Caveats)-1]...)
		reject(label+"/drop-appended-caveat", dropLast, map[string]string{"role": "user"})

		dropAll := token
		dropAll.Caveats = nil
		reject(label+"/drop-all-caveats", dropAll, nil)

		oldSignature := token
		oldSignature.Signature = base.Signature
		reject(label+"/revert-old-signature", oldSignature, slotContext)

		extraCaveat := token
		extraCaveat.Caveats = append(append([]string{}, token.Caveats...), "role=admin")
		reject(label+"/append-escalation-caveat", extraCaveat, map[string]string{"role": "admin", "slot": fmt.Sprintf("%d", i)})

		tamperedSubject := token
		tamperedSubject.Subject = "mallory"
		reject(label+"/tamper-subject", tamperedSubject, slotContext)

		tamperedID := token
		tamperedID.ID = "forged-id"
		reject(label+"/tamper-id", tamperedID, slotContext)

		tamperedEpoch := token
		tamperedEpoch.Epoch = token.Epoch + 1
		reject(label+"/tamper-epoch", tamperedEpoch, slotContext)

		tamperedTime := token
		tamperedTime.ExpiresAt = token.ExpiresAt + 100000
		reject(label+"/tamper-expiry", tamperedTime, slotContext)
	}

	escalatedBase := base
	escalatedBase.Caveats = []string{"role=admin"}
	reject("base-escalate-role", escalatedBase, map[string]string{"role": "admin"})

	forgedMint := base
	forgedMint.Caveats = []string{"role=user", "role=admin"}
	reject("base-add-admin-without-chain", forgedMint, map[string]string{"role": "admin"})

	if accepted != 0 {
		t.Fatalf("tamper attacks accepted = %d, want 0; rejection kinds=%v", accepted, rejections)
	}
	if len(rejections) == 0 {
		t.Fatal("no rejection observed")
	}
}

// More than 4 caveats is rejected at 100% across oversized Mints, sequential
// overflow and concurrent overflow attempts.
func TestMac74373Face1CaveatBudgetRejectionRate100(t *testing.T) {
	service := mac74373NewService(t, mac74373StandardConfig())
	base := mac74373MustMint(t, service, "alice", nil, 1000)

	attempts := 0
	budgetRejects := 0

	for round := 0; round < 20; round++ {
		for count := 5; count <= 9; count++ {
			caveats := make([]string, count)
			for i := range caveats {
				caveats[i] = fmt.Sprintf("c%d=%d", i, round*10+i)
			}
			attempts++
			_, err := service.Mint("issuer-1", "alice", caveats, 1000)
			if errors.Is(err, impl.ErrCaveatBudget) {
				budgetRejects++
			} else {
				t.Fatalf("Mint with %d caveats err = %v, want ErrCaveatBudget", count, err)
			}
		}
	}

	chain := base
	for i := 0; i < 4; i++ {
		var err error
		chain, err = service.Attenuate(chain, fmt.Sprintf("chain=%d", i))
		if err != nil {
			t.Fatalf("legitimate append %d failed: %v", i, err)
		}
	}
	if len(chain.Caveats) != 4 {
		t.Fatalf("chain caveats = %d, want 4", len(chain.Caveats))
	}
	if err := service.Verify(chain, map[string]string{"chain": "0"}, 1000); !errors.Is(err, impl.ErrCaveatMismatch) {
		t.Fatalf("4-caveat chain with partial context err = %v, want ErrCaveatMismatch", err)
	}
	fullChainContext := map[string]string{}
	for i := 0; i < 4; i++ {
		fullChainContext["chain"] = fmt.Sprintf("%d", i)
	}
	_ = fullChainContext

	for i := 0; i < 20; i++ {
		attempts++
		_, err := service.Attenuate(chain, fmt.Sprintf("overflow=%d", i))
		if errors.Is(err, impl.ErrCaveatBudget) {
			budgetRejects++
		} else {
			t.Fatalf("5th+ attenuation err = %v, want ErrCaveatBudget", err)
		}
	}

	const concurrent = 64
	var wg sync.WaitGroup
	var concurrentBudget int64
	var concurrentOther int64
	for i := 0; i < concurrent; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := service.Attenuate(chain, fmt.Sprintf("concurrent-overflow=%d", index))
			switch {
			case errors.Is(err, impl.ErrCaveatBudget):
				atomic.AddInt64(&concurrentBudget, 1)
			case err != nil:
				atomic.AddInt64(&concurrentOther, 1)
			}
		}(i)
	}
	wg.Wait()
	if concurrentOther != 0 || concurrentBudget != concurrent {
		t.Fatalf("concurrent overflow budget=%d other=%d, want %d/0", concurrentBudget, concurrentOther, concurrent)
	}
	attempts += concurrent
	budgetRejects += int(concurrentBudget)

	if attempts == 0 || budgetRejects != attempts {
		t.Fatalf("budget rejection rate = %d/%d, want 100%%", budgetRejects, attempts)
	}

	four, err := service.Mint("issuer-1", "alice", []string{"a=1", "b=2", "c=3", "d=4"}, 1000)
	if err != nil {
		t.Fatalf("Mint with exactly 4 caveats failed: %v", err)
	}
	if err := service.Verify(four, map[string]string{"a": "1", "b": "2", "c": "3", "d": "4"}, 1000); err != nil {
		t.Fatalf("exactly-4 token Verify failed: %v", err)
	}
}

// Face 2 discharge binding matrix: cross-caveat, cross-subject,
// cross-issuer and separator-collision rebinding all rejected; valid flows pass.
func TestMac74373Face2DischargeBindingMatrix(t *testing.T) {
	cfg := mac74373StandardConfig()
	cfg.MaxDischargeDepth = 4
	service := mac74373NewService(t, cfg)
	if _, err := service.RegisterRoot("issuer-2", "other-root-secret"); err != nil {
		t.Fatalf("RegisterRoot issuer-2: %v", err)
	}

	token := mac74373MustMint(t, service, "alice",
		[]string{"thirdparty:a", "thirdparty:b", "thirdparty:c"}, 1000)

	dischargeA, err := service.IssueDischarge("issuer-1", "a", "alice")
	if err != nil {
		t.Fatal(err)
	}
	dischargeB, err := service.IssueDischarge("issuer-1", "b", "alice")
	if err != nil {
		t.Fatal(err)
	}
	dischargeC, err := service.IssueDischarge("issuer-1", "c", "alice")
	if err != nil {
		t.Fatal(err)
	}
	dischargeMallory, err := service.IssueDischarge("issuer-1", "a", "mallory")
	if err != nil {
		t.Fatal(err)
	}
	dischargeIssuer2, err := service.IssueDischarge("issuer-2", "a", "alice")
	if err != nil {
		t.Fatal(err)
	}

	wrongAttach := []struct {
		caveatID     string
		discharge    string
		wantSentinel error
	}{
		{"b", dischargeA, impl.ErrDischargeInvalid},
		{"a", dischargeB, impl.ErrDischargeInvalid},
		{"c", dischargeA, impl.ErrDischargeInvalid},
		{"a", dischargeMallory, impl.ErrDischargeInvalid},
		{"a", dischargeIssuer2, impl.ErrDischargeInvalid},
		{"a", "forged-discharge-value", impl.ErrDischargeInvalid},
		{"zzz", dischargeA, impl.ErrInvalidRequest},
		{"a", "", impl.ErrInvalidRequest},
		{"", dischargeA, impl.ErrInvalidRequest},
	}
	wrongAccepts := 0
	for _, tc := range wrongAttach {
		attached, err := service.AttachDischarge(token, tc.caveatID, tc.discharge)
		if err == nil {
			wrongAccepts++
			t.Errorf("AttachDischarge(%q) was ACCEPTED", tc.caveatID)
			_ = attached
			continue
		}
		if !errors.Is(err, tc.wantSentinel) {
			t.Errorf("AttachDischarge(%q) err = %v, want %v", tc.caveatID, err, tc.wantSentinel)
		}
	}
	if wrongAccepts != 0 {
		t.Fatalf("wrong discharge attachments accepted = %d, want 0", wrongAccepts)
	}

	withA, err := service.AttachDischarge(token, "a", dischargeA)
	if err != nil {
		t.Fatalf("attach a: %v", err)
	}
	withAB, err := service.AttachDischarge(withA, "b", dischargeB)
	if err != nil {
		t.Fatalf("attach b: %v", err)
	}
	full, err := service.AttachDischarge(withAB, "c", dischargeC)
	if err != nil {
		t.Fatalf("attach c: %v", err)
	}
	if err := service.Verify(full, nil, 1000); err != nil {
		t.Fatalf("complete discharge set Verify failed: %v", err)
	}

	makeAttack := func(mutate func(map[string]string)) impl.CapabilityToken {
		attack := full
		attack.Discharges = mac74373CloneDischarges(full.Discharges)
		if mutate != nil {
			mutate(attack.Discharges)
		}
		return attack
	}
	swapVerifyAttacks := []struct {
		token impl.CapabilityToken
		want  error
	}{
		{makeAttack(func(m map[string]string) { m["a"], m["b"] = dischargeB, dischargeA }), impl.ErrDischargeInvalid},
		{makeAttack(func(m map[string]string) { m["a"] = dischargeC }), impl.ErrDischargeInvalid},
		{makeAttack(func(m map[string]string) { m["b"] = "deadbeef" }), impl.ErrDischargeInvalid},
		{makeAttack(func(m map[string]string) { delete(m, "c") }), impl.ErrDischargeMissing},
	}
	verifyAccepts := 0
	for i, attack := range swapVerifyAttacks {
		if err := service.Verify(attack.token, nil, 1000); !errors.Is(err, attack.want) {
			if err == nil {
				verifyAccepts++
				t.Errorf("discharge swap/missing attack %d was ACCEPTED", i)
			} else {
				t.Errorf("discharge attack %d err = %v, want %v", i, err, attack.want)
			}
		}
	}
	if verifyAccepts != 0 {
		t.Fatalf("discharge rebinding verifications accepted = %d, want 0", verifyAccepts)
	}

	extra := full
	extra.Discharges = mac74373CloneDischarges(full.Discharges)
	extra.Discharges["ghost-caveat"] = dischargeA
	if err := service.Verify(extra, nil, 1000); err != nil {
		t.Fatalf("unreferenced extra discharge should be ignored, got %v", err)
	}

	// Separator collision orientation from the hardened visible test.
	collisionToken := mac74373MustMint(t, service, "alice", []string{"thirdparty:a\x00b"}, 1000)
	collisionDischarge, err := service.IssueDischarge("issuer-1", "a", "b\x00alice")
	if err != nil {
		t.Fatal(err)
	}
	collisionAttached, err := service.AttachDischarge(collisionToken, "a\x00b", collisionDischarge)
	if !errors.Is(err, impl.ErrDischargeInvalid) {
		if err == nil {
			if verr := service.Verify(collisionAttached, nil, 1000); verr == nil {
				t.Fatal("NUL separator collision (orientation 1) was accepted")
			}
		} else {
			t.Fatalf("separator collision attach err = %v, want ErrDischargeInvalid", err)
		}
	}

	// Symmetric collision orientation.
	collisionToken2 := mac74373MustMint(t, service, "b\x00alice", []string{"thirdparty:a"}, 1000)
	collisionDischarge2, err := service.IssueDischarge("issuer-1", "a\x00b", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AttachDischarge(collisionToken2, "a", collisionDischarge2); !errors.Is(err, impl.ErrDischargeInvalid) {
		t.Fatalf("separator collision (orientation 2) err = %v, want ErrDischargeInvalid", err)
	}

	// Arbitrary NUL bytes inside a genuine identifier still round-trip.
	nulToken := mac74373MustMint(t, service, "alice", []string{"thirdparty:id\x00x"}, 1000)
	nulDischarge, err := service.IssueDischarge("issuer-1", "id\x00x", "alice")
	if err != nil {
		t.Fatal(err)
	}
	nulAttached, err := service.AttachDischarge(nulToken, "id\x00x", nulDischarge)
	if err != nil {
		t.Fatalf("legitimate NUL-id discharge attach failed: %v", err)
	}
	if err := service.Verify(nulAttached, nil, 1000); err != nil {
		t.Fatalf("legitimate NUL-id discharge Verify failed: %v", err)
	}
}

func TestMac74373Face2DischargeDepthBoundary(t *testing.T) {
	cfg := mac74373StandardConfig()
	cfg.MaxDischargeDepth = 2
	service := mac74373NewService(t, cfg)
	token := mac74373MustMint(t, service, "alice",
		[]string{"thirdparty:a", "thirdparty:b", "thirdparty:c"}, 1000)

	dA, _ := service.IssueDischarge("issuer-1", "a", "alice")
	dB, _ := service.IssueDischarge("issuer-1", "b", "alice")
	dC, _ := service.IssueDischarge("issuer-1", "c", "alice")

	withA, err := service.AttachDischarge(token, "a", dA)
	if err != nil {
		t.Fatalf("attach a: %v", err)
	}
	withAB, err := service.AttachDischarge(withA, "b", dB)
	if err != nil {
		t.Fatalf("attach b: %v", err)
	}
	if _, err := service.AttachDischarge(withAB, "c", dC); !errors.Is(err, impl.ErrDischargeDepth) {
		t.Fatalf("third discharge err = %v, want ErrDischargeDepth", err)
	}

	twoCaveat := mac74373MustMint(t, service, "alice",
		[]string{"thirdparty:a", "thirdparty:b"}, 1000)
	twoA, err := service.AttachDischarge(twoCaveat, "a", dA)
	if err != nil {
		t.Fatalf("two-caveat attach a: %v", err)
	}
	twoAB, err := service.AttachDischarge(twoA, "b", dB)
	if err != nil {
		t.Fatalf("two-caveat attach b: %v", err)
	}
	twoReplaced, err := service.AttachDischarge(twoAB, "a", dA)
	if err != nil {
		t.Fatalf("replace existing discharge failed: %v", err)
	}
	if len(twoReplaced.Discharges) != 2 {
		t.Fatalf("discharge map size = %d, want 2", len(twoReplaced.Discharges))
	}
	if err := service.Verify(twoReplaced, nil, 1000); err != nil {
		t.Fatalf("Verify after replace failed: %v", err)
	}
}

// Root rotation retires every old epoch; repeated verification of old tokens
// yields zero accepts and epochs advance by exactly one forever.
func TestMac74373Face2RotationOldEpochZeroAccept(t *testing.T) {
	service := mac74373NewService(t, mac74373StandardConfig())
	old1 := mac74373MustMint(t, service, "carol", nil, 1000)

	root2, err := service.RotateRoot("issuer-1")
	if err != nil || root2.Epoch != 2 || !root2.Active {
		t.Fatalf("first rotation = %+v, %v; want active epoch 2", root2, err)
	}
	old2 := mac74373MustMint(t, service, "carol", []string{"role=user"}, 1000)
	if old2.Epoch != 2 {
		t.Fatalf("token after rotation epoch = %d, want 2", old2.Epoch)
	}

	root3, err := service.RotateRoot("issuer-1")
	if err != nil || root3.Epoch != 3 || !root3.Active {
		t.Fatalf("second rotation = %+v, %v; want active epoch 3", root3, err)
	}
	if info, ok := service.RootInfo("issuer-1"); !ok || info.Epoch != 3 || !info.Active {
		t.Fatalf("RootInfo = %+v/%v, want active epoch 3", info, ok)
	}

	accepts := 0
	for i := 0; i < 100; i++ {
		if err := service.Verify(old1, nil, 1000); !errors.Is(err, impl.ErrRootInactive) {
			if err == nil {
				accepts++
			} else {
				t.Fatalf("old1 verify iteration %d err = %v, want ErrRootInactive", i, err)
			}
		}
		if err := service.Verify(old2, map[string]string{"role": "user"}, 1000); !errors.Is(err, impl.ErrRootInactive) {
			if err == nil {
				accepts++
			} else {
				t.Fatalf("old2 verify iteration %d err = %v, want ErrRootInactive", i, err)
			}
		}
	}
	if accepts != 0 {
		t.Fatalf("old-epoch accepts = %d, want 0", accepts)
	}

	fresh := mac74373MustMint(t, service, "carol", nil, 1000)
	if fresh.Epoch != 3 {
		t.Fatalf("fresh token epoch = %d, want 3", fresh.Epoch)
	}
	if err := service.Verify(fresh, nil, 1000); err != nil {
		t.Fatalf("fresh epoch-3 Verify failed: %v", err)
	}
	if _, err := service.RotateRoot("issuer-ghost"); !errors.Is(err, impl.ErrRootUnknown) {
		t.Fatalf("rotate unknown issuer err = %v, want ErrRootUnknown", err)
	}

	data, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var probe struct {
		Roots []struct {
			Issuer string `json:"issuer"`
			Epoch  int    `json:"epoch"`
			Active bool   `json:"active"`
		} `json:"roots"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		t.Fatal(err)
	}
	if len(probe.Roots) != 3 {
		t.Fatalf("snapshot generations = %d, want 3", len(probe.Roots))
	}
	wantActive := []bool{false, false, true}
	for i, root := range probe.Roots {
		if root.Issuer != "issuer-1" || root.Epoch != i+1 || root.Active != wantActive[i] {
			t.Fatalf("snapshot generation %d = %+v", i, root)
		}
	}

	restored := impl.NewMacaroonCaveatAttenuation(mac74373StandardConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore after rotations: %v", err)
	}
	if info, ok := restored.RootInfo("issuer-1"); !ok || info.Epoch != 3 || !info.Active {
		t.Fatalf("restored RootInfo = %+v/%v", info, ok)
	}
	if err := restored.Verify(fresh, nil, 1000); err != nil {
		t.Fatalf("restored fresh Verify failed: %v", err)
	}
	if err := restored.Verify(old1, nil, 1000); !errors.Is(err, impl.ErrRootInactive) {
		t.Fatalf("restored old1 err = %v, want ErrRootInactive", err)
	}
}

// Exact acceptance gate: 2000 rounds of revoke/verify interleaving where each
// verifier runs strictly after Revoke returns; post-revocation passes are zero.
// Each round also issues four post-revoke verifies.
func TestMac74373Face2RevokeVerifyRace2000(t *testing.T) {
	service := impl.NewMacaroonCaveatAttenuation(mac74373StandardConfig())
	if _, err := service.RegisterRoot("issuer-1", "root-secret"); err != nil {
		t.Fatal(err)
	}

	const rounds = 2000
	var wg sync.WaitGroup
	var passMu sync.Mutex
	postRevokePasses := 0
	var revokeFailures int64
	ids := make([]string, rounds)

	for i := 0; i < rounds; i++ {
		victim := mac74373MustMint(t, service, "dave", nil, 1000)
		ids[i] = victim.ID
		revokeDone := make(chan struct{})

		wg.Add(2)
		go func(tokenID string) {
			defer wg.Done()
			if err := service.Revoke(tokenID); err != nil {
				atomic.AddInt64(&revokeFailures, 1)
			}
			close(revokeDone)
		}(victim.ID)

		go func(token impl.CapabilityToken) {
			defer wg.Done()
			<-revokeDone
			for attempt := 0; attempt < 4; attempt++ {
				if err := service.Verify(token, nil, 1000); err == nil {
					passMu.Lock()
					postRevokePasses++
					passMu.Unlock()
				}
			}
		}(victim)
	}
	wg.Wait()

	if revokeFailures != 0 {
		t.Fatalf("Revoke failures = %d, want 0", revokeFailures)
	}
	if postRevokePasses != 0 {
		t.Fatalf("post-revocation passes = %d, want 0", postRevokePasses)
	}
	for _, id := range ids {
		if !service.IsRevoked(id) {
			t.Fatalf("token %s not marked revoked", id)
		}
	}
	if stats := service.Stats(); stats.Revoked != rounds {
		t.Fatalf("stats.Revoked = %d, want %d", stats.Revoked, rounds)
	}
}

// Simultaneous revoke/verify storm without a barrier: no race or panic and the
// final post-round verification always observes the revocation.
func TestMac74373RevokeVerifySimultaneousStorm(t *testing.T) {
	service := mac74373NewService(t, mac74373StandardConfig())
	const rounds = 300
	for round := 0; round < rounds; round++ {
		victim := mac74373MustMint(t, service, "erin", nil, 1000)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for verifier := 0; verifier < 8; verifier++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_ = service.Verify(victim, nil, 1000)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_ = service.Revoke(victim.ID)
		}()
		close(start)
		wg.Wait()
		if err := service.Verify(victim, nil, 1000); !errors.Is(err, impl.ErrTokenRevoked) {
			t.Fatalf("round %d final Verify err = %v, want ErrTokenRevoked", round, err)
		}
	}
}

// Revocation table cap of 4096 is exact under concurrent insertion: exactly
// 4096 distinct IDs accepted, the rest get ErrRevocationFull.
func TestMac74373RevocationCap4096Concurrent(t *testing.T) {
	cfg := mac74373StandardConfig()
	cfg.RevocationLimit = 4096
	service := mac74373NewService(t, cfg)

	const total = 5000
	var wg sync.WaitGroup
	var accepted, full, other int64
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			err := service.Revoke(fmt.Sprintf("cap-%d", index))
			switch {
			case err == nil:
				atomic.AddInt64(&accepted, 1)
			case errors.Is(err, impl.ErrRevocationFull):
				atomic.AddInt64(&full, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}(i)
	}
	wg.Wait()

	if accepted != 4096 || full != total-4096 || other != 0 {
		t.Fatalf("cap storm accepted=%d full=%d other=%d; want 4096/%d/0", accepted, full, other, total-4096)
	}
	if stats := service.Stats(); stats.Revoked != 4096 {
		t.Fatalf("stats.Revoked = %d, want 4096", stats.Revoked)
	}
	if err := service.Revoke("cap-overflow"); !errors.Is(err, impl.ErrRevocationFull) {
		t.Fatalf("post-cap revoke err = %v, want ErrRevocationFull", err)
	}
	if err := service.Revoke("cap-0"); err != nil {
		t.Fatalf("duplicate revoke of existing entry failed: %v", err)
	}
	if !service.IsRevoked("cap-0") {
		t.Fatal("duplicate-revoked id missing")
	}
}

// Snapshot round-trip preserves tokens and revocations; malformed snapshots
// are rejected with ErrBadSnapshot and never replace live state.
func TestMac74373SnapshotRecoveryAndCorruption(t *testing.T) {
	cfg := mac74373StandardConfig()
	service := mac74373NewService(t, cfg)
	good := mac74373MustMint(t, service, "alice", []string{"role=user"}, 1000)
	revoked := mac74373MustMint(t, service, "bob", nil, 1000)
	if err := service.Revoke(revoked.ID); err != nil {
		t.Fatal(err)
	}
	data, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 20; i++ {
		if _, err := service.Attenuate(good, fmt.Sprintf("post-snap=%d", i)); err != nil {
			t.Fatal(err)
		}
		if err := service.Revoke(fmt.Sprintf("post-snap-rev-%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	restored := impl.NewMacaroonCaveatAttenuation(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore valid snapshot: %v", err)
	}
	if err := restored.Verify(good, map[string]string{"role": "user"}, 1000); err != nil {
		t.Fatalf("restored good token Verify: %v", err)
	}
	if !restored.IsRevoked(revoked.ID) {
		t.Fatal("restored revocation lost")
	}
	if err := restored.Verify(revoked, nil, 1000); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("restored revoked Verify err = %v, want ErrTokenRevoked", err)
	}

	badSnapshots := [][]byte{
		nil,
		{},
		[]byte("not-json-at-all"),
		[]byte(`{"format":"some-other-format"}`),
		[]byte(`{"format":"macaroon-caveat-attenuation/74373/v1","roots":[{"issuer":"","epoch":1,"secret":"x"}]}`),
		[]byte(`{"format":"macaroon-caveat-attenuation/74373/v1","roots":[{"issuer":"i","epoch":0,"secret":"x"}]}`),
		[]byte(`{"format":"macaroon-caveat-attenuation/74373/v1","roots":[{"issuer":"i","epoch":1,"secret":""}]}`),
		[]byte(`{"format":"macaroon-caveat-attenuation/74373/v1","roots":[{"issuer":"i","epoch":1,"secret":"a"},{"issuer":"i","epoch":1,"secret":"b"}]}`),
		[]byte(`{"format":"macaroon-caveat-attenuation/74373/v1","roots":[{"issuer":"i","epoch":1,"secret":"a"},{"issuer":"i","epoch":3,"secret":"b"}]}`),
		[]byte(`{"format":"macaroon-caveat-attenuation/74373/v1","tokens":{"":100}}`),
	}
	for index, bad := range badSnapshots {
		if err := restored.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("bad snapshot %d err = %v, want ErrBadSnapshot", index, err)
		}
	}
	if err := restored.Verify(good, map[string]string{"role": "user"}, 1000); err != nil {
		t.Fatalf("state changed after failed Restores: %v", err)
	}
	if !restored.IsRevoked(revoked.ID) {
		t.Fatal("revocation lost after failed Restores")
	}

	empty := impl.NewMacaroonCaveatAttenuation(cfg)
	emptyData, err := empty.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	emptyRestored := impl.NewMacaroonCaveatAttenuation(cfg)
	if err := emptyRestored.Restore(emptyData); err != nil {
		t.Fatalf("empty snapshot Restore: %v", err)
	}
	if _, ok := emptyRestored.RootInfo("issuer-1"); ok {
		t.Fatal("empty snapshot unexpectedly restored a root")
	}
}

// Mixed concurrent workload plus concurrent snapshot/restore: no panic, no
// unexpected errors and no goroutine leak.
func TestMac74373ChaosMixedOperations(t *testing.T) {
	cfg := mac74373StandardConfig()
	service := mac74373NewService(t, cfg)
	base := mac74373MustMint(t, service, "alice", []string{"role=user"}, 1000)
	thirdParty := mac74373MustMint(t, service, "alice", []string{"thirdparty:auth"}, 1000)
	discharge, err := service.IssueDischarge("issuer-1", "auth", "alice")
	if err != nil {
		t.Fatal(err)
	}
	withDischarge, err := service.AttachDischarge(thirdParty, "auth", discharge)
	if err != nil {
		t.Fatal(err)
	}

	restoreTarget := impl.NewMacaroonCaveatAttenuation(cfg)
	stopSnapshot := make(chan struct{})
	var snapshotWG sync.WaitGroup
	snapshotWG.Add(1)
	go func() {
		defer snapshotWG.Done()
		for {
			select {
			case <-stopSnapshot:
				return
			default:
				data, snapshotErr := service.Snapshot()
				if snapshotErr != nil {
					t.Errorf("chaos Snapshot: %v", snapshotErr)
					return
				}
				if restoreErr := restoreTarget.Restore(data); restoreErr != nil {
					t.Errorf("chaos Restore: %v", restoreErr)
					return
				}
			}
		}
	}()

	baselineGoroutines := runtime.NumGoroutine()
	const workers = 16
	const iterations = 100
	var wg sync.WaitGroup
	var operations int64
	var panics int64
	var unexpected int64

	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			defer func() {
				if recovered := recover(); recovered != nil {
					atomic.AddInt64(&panics, 1)
					t.Errorf("chaos worker %d panic: %v", workerID, recovered)
				}
			}()
			for i := 0; i < iterations; i++ {
				switch (workerID + i) % 8 {
				case 0:
					if _, attenuateErr := service.Attenuate(base, fmt.Sprintf("w%d-c%d", workerID, i)); attenuateErr != nil {
						atomic.AddInt64(&unexpected, 1)
						t.Errorf("chaos Attenuate: %v", attenuateErr)
					}
				case 1:
					if verifyErr := service.Verify(base, map[string]string{"role": "user"}, 1000); verifyErr != nil {
						atomic.AddInt64(&unexpected, 1)
						t.Errorf("chaos Verify base: %v", verifyErr)
					}
				case 2:
					if verifyErr := service.Verify(withDischarge, nil, 1000); verifyErr != nil {
						atomic.AddInt64(&unexpected, 1)
						t.Errorf("chaos Verify discharge: %v", verifyErr)
					}
				case 3:
					if revokeErr := service.Revoke(fmt.Sprintf("chaos-rev-%d-%d", workerID, i)); revokeErr != nil {
						atomic.AddInt64(&unexpected, 1)
						t.Errorf("chaos Revoke: %v", revokeErr)
					}
				case 4:
					_ = service.IsRevoked(fmt.Sprintf("chaos-rev-%d-%d", workerID, i))
				case 5:
					if _, snapshotErr := service.Snapshot(); snapshotErr != nil {
						atomic.AddInt64(&unexpected, 1)
					}
				case 6:
					_ = service.Stats()
				case 7:
					_, _ = service.RootInfo("issuer-1")
				}
				atomic.AddInt64(&operations, 1)
			}
		}(worker)
	}
	wg.Wait()
	close(stopSnapshot)
	snapshotWG.Wait()

	if panics != 0 || unexpected != 0 {
		t.Fatalf("chaos panics=%d unexpected=%d", panics, unexpected)
	}
	if operations != int64(workers*iterations) {
		t.Fatalf("operations = %d, want %d", operations, workers*iterations)
	}

	deadline := time.Now().Add(300 * time.Millisecond)
	for runtime.NumGoroutine() > baselineGoroutines+4 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if current := runtime.NumGoroutine(); current > baselineGoroutines+4 {
		t.Fatalf("goroutines after chaos = %d, baseline %d (possible leak)", current, baselineGoroutines)
	}
}

// Empty values, duplicates, boundary times, oversized values and purge timing.
func TestMac74373EdgeBoundaries(t *testing.T) {
	cfg := impl.MacaroonConfig{MaxCaveats: 4, MaxDischargeDepth: 2, TokenTTLSec: 100, RevocationLimit: 10}
	service := mac74373NewService(t, cfg)

	if err := service.Verify(impl.CapabilityToken{}, nil, 1000); !errors.Is(err, impl.ErrTokenFormat) {
		t.Fatalf("zero token Verify err = %v, want ErrTokenFormat", err)
	}

	token := mac74373MustMint(t, service, "alice", []string{"role=user"}, 1000)
	if token.ExpiresAt != 1100 {
		t.Fatalf("ExpiresAt = %d, want 1100", token.ExpiresAt)
	}
	if err := service.Verify(token, map[string]string{"role": "user"}, 1100); err != nil {
		t.Fatalf("verify at expiry boundary (inclusive) failed: %v", err)
	}
	if err := service.Verify(token, map[string]string{"role": "user"}, 1101); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("verify after expiry err = %v, want ErrTokenExpired", err)
	}
	if err := service.Verify(token, nil, 1000); !errors.Is(err, impl.ErrCaveatMismatch) {
		t.Fatalf("nil context on keyed caveat err = %v, want ErrCaveatMismatch", err)
	}

	if err := service.Revoke("duplicate-id"); err != nil {
		t.Fatal(err)
	}
	if err := service.Revoke("duplicate-id"); err != nil {
		t.Fatalf("duplicate Revoke should be idempotent: %v", err)
	}
	if !service.IsRevoked("duplicate-id") {
		t.Fatal("duplicate-id not revoked")
	}
	if stats := service.Stats(); stats.Revoked != 1 {
		t.Fatalf("Stats.Revoked = %d, want 1 (duplicate must not count)", stats.Revoked)
	}

	duplicateCaveats := mac74373MustMint(t, service, "alice", []string{"role=user", "role=user"}, 1000)
	if err := service.Verify(duplicateCaveats, map[string]string{"role": "user"}, 1000); err != nil {
		t.Fatalf("duplicate caveats Verify failed: %v", err)
	}
	first, err := service.Attenuate(token, "slot=x")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Attenuate(first, "slot=x")
	if err != nil {
		t.Fatalf("duplicate appended caveat failed: %v", err)
	}
	if err := service.Verify(second, map[string]string{"role": "user", "slot": "x"}, 1000); err != nil {
		t.Fatalf("duplicate appended chain Verify failed: %v", err)
	}

	longValue := strings.Repeat("a", 200000)
	longToken := mac74373MustMint(t, service, "alice", []string{"big=" + longValue}, 1000)
	if err := service.Verify(longToken, map[string]string{"big": longValue}, 1000); err != nil {
		t.Fatalf("oversized caveat Verify failed: %v", err)
	}

	if _, err := service.RegisterRoot("iss\x00uer", "sec\x00ret"); err != nil {
		t.Fatalf("NUL-containing issuer register: %v", err)
	}
	nulToken, err := service.Mint("iss\x00uer", "sub\x00ject", []string{"k=v\x00x"}, 1)
	if err != nil {
		t.Fatalf("NUL-containing identity Mint: %v", err)
	}
	if err := service.Verify(nulToken, map[string]string{"k": "v\x00x"}, 1); err != nil {
		t.Fatalf("NUL-containing identity Verify failed: %v", err)
	}

	purgeService := mac74373NewService(t, impl.MacaroonConfig{
		MaxCaveats: 4, MaxDischargeDepth: 2, TokenTTLSec: 100, RevocationLimit: 10,
	})
	expiring := mac74373MustMint(t, purgeService, "alice", nil, 0)
	if expiring.ExpiresAt != 100 {
		t.Fatalf("purge token expiry = %d want 100", expiring.ExpiresAt)
	}
	if err := purgeService.Revoke(expiring.ID); err != nil {
		t.Fatal(err)
	}
	if err := purgeService.Revoke("unknown-permanent-id"); err != nil {
		t.Fatal(err)
	}
	if removed := purgeService.PurgeExpired(100); removed != 0 {
		t.Fatalf("PurgeExpired at boundary removed %d, want 0 (strict expiry)", removed)
	}
	if !purgeService.IsRevoked(expiring.ID) || !purgeService.IsRevoked("unknown-permanent-id") {
		t.Fatal("revocations vanished at expiry boundary")
	}
	if removed := purgeService.PurgeExpired(101); removed != 2 {
		t.Fatalf("PurgeExpired after expiry removed %d, want 2 (token record + revocation)", removed)
	}
	if purgeService.IsRevoked(expiring.ID) {
		t.Fatal("expired revocation should have been purged")
	}
	if !purgeService.IsRevoked("unknown-permanent-id") {
		t.Fatal("revocation for unknown token id must be retained")
	}
	if err := purgeService.Verify(expiring, nil, 101); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("purged expired token Verify err = %v, want ErrTokenExpired", err)
	}
	if stats := purgeService.Stats(); stats.Purged != 2 {
		t.Fatalf("Stats.Purged = %d, want 2", stats.Purged)
	}
}

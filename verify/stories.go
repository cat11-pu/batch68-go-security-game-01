package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	impl "gsb/batch68-go-safety-auth-06"
)

// StoryCheck is one reported defect symptom reproduced against the real
// ledger and checked against the fixed, unified judgment.
type StoryCheck struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	ReportedBug  string   `json:"reported_bug"`
	Observations []string `json:"observations"`
	Fixed        bool     `json:"fixed"`
}

type StoriesReport struct {
	GeneratedAt string       `json:"generated_at"`
	Pass        bool         `json:"pass"`
	Checks      []StoryCheck `json:"checks"`
	Table       string       `json:"table"`
}

func storyCheck(id, title, bug string, observations []string, fixed bool) StoryCheck {
	return StoryCheck{ID: id, Title: title, ReportedBug: bug, Observations: observations, Fixed: fixed}
}

// RunStories reproduces the four symptoms from the task brief through the
// exported API and records the exact observed verdicts.
func RunStories() (*StoriesReport, error) {
	checks := []StoryCheck{}

	// S1: identical successful authorization header replayed.
	{
		ledger := impl.NewHttpDigestNonceLedger(standardConfig())
		if err := ledger.SetTick(1); err != nil {
			return nil, err
		}
		mustRegister(nil, ledger, "alice", "secret")
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		header := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 7, "story-s1")
		first, err := ledger.Authorize(header)
		obs := []string{}
		if err != nil || !first.Authorized {
			return nil, fmt.Errorf("S1 setup success failed: %v", err)
		}
		state, _ := ledger.CounterState("alice", challenge.Nonce)
		obs = append(obs, fmt.Sprintf("first send: authorized=true, high-water=%d, last-cnonce=%q", state.HighWater, state.LastCNonce))
		replay, replayErr := ledger.Authorize(header)
		stateAfter, _ := ledger.CounterState("alice", challenge.Nonce)
		obs = append(obs, fmt.Sprintf("identical resend: error=%s, authorized=%v, high-water still=%d",
			sentinelName(replayErr), replay.Authorized, stateAfter.HighWater))
		fixed := errors.Is(replayErr, impl.ErrCounterReplay) && !replay.Authorized && stateAfter.HighWater == 7
		checks = append(checks, storyCheck("S1-replay", "原样重放成功应答被拒绝",
			"同一份成功应答的授权头原样再送一次仍然通过，计数高水位没有参与判定", obs, fixed))
	}

	// S2: algorithm downgrade under strong-only policy.
	{
		strong := standardConfig()
		strong.Algorithms = []string{"SHA-256"}
		ledger := impl.NewHttpDigestNonceLedger(strong)
		mustRegister(nil, ledger, "alice", "secret")
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		obs := []string{fmt.Sprintf("policy algorithms=%v; challenge algorithms=%v", strong.Algorithms, challenge.Algorithms)}
		fixed := true
		for _, weak := range []string{"MD5", "SHA-512-256"} {
			weakHeader := answerHeader(challenge, "alice", "secret", "GET", "/api", weak, 1, "story-downgrade-"+weak)
			result, err := ledger.Authorize(weakHeader)
			obs = append(obs, fmt.Sprintf("client algorithm=%s with a valid %s digest: error=%s, authorized=%v",
				weak, weak, sentinelName(err), result.Authorized))
			if !errors.Is(err, impl.ErrAlgorithmNotAllowed) || result.Authorized {
				fixed = false
			}
		}
		legit := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "story-strong-ok")
		result, err := ledger.Authorize(legit)
		obs = append(obs, fmt.Sprintf("policy-compliant SHA-256 answer: error=%s, authorized=%v", sentinelName(err), result.Authorized))
		if err != nil || !result.Authorized {
			fixed = false
		}
		checks = append(checks, storyCheck("S2-algorithm-downgrade", "弱算法降级被策略白名单拒绝",
			"策略只允许强算法时，客户端把算法字段改成弱算法，服务器照着重算也通过", obs, fixed))
	}

	// S3: expiry classification plus a fresh marked-by-error challenge.
	{
		cfg := standardConfig()
		cfg.NonceTTL = 100
		ledger := impl.NewHttpDigestNonceLedger(cfg)
		if err := ledger.SetTick(0); err != nil {
			return nil, err
		}
		mustRegister(nil, ledger, "alice", "secret")
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		obs := []string{fmt.Sprintf("challenge issuedAt=%d expiresAt=%d; advancing clock to %d", challenge.IssuedAt, challenge.ExpiresAt, challenge.ExpiresAt)}
		if err := ledger.SetTick(challenge.ExpiresAt); err != nil {
			return nil, err
		}
		expiredHeader := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "story-expired")
		result, err := ledger.Authorize(expiredHeader)
		obs = append(obs, fmt.Sprintf("expired answer: error=%s, remaining=%d, authorized=%v", sentinelName(err), result.Remaining, result.Authorized))
		obs = append(obs, fmt.Sprintf("returned replacement challenge: nonce=%q (fresh=%v), expiresAt=%d, expiredFlag=%v",
			result.Challenge.Nonce, result.Challenge.Nonce != "" && result.Challenge.Nonce != challenge.Nonce,
			result.Challenge.ExpiresAt, result.Challenge.Expired))
		fixed := errors.Is(err, impl.ErrNonceExpired) && !result.Authorized &&
			result.Challenge.Nonce != "" && result.Challenge.Nonce != challenge.Nonce && !result.Challenge.Expired
		recovery := answerHeader(result.Challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "story-recovery")
		recoveryResult, recoveryErr := ledger.Authorize(recovery)
		obs = append(obs, fmt.Sprintf("retry with replacement challenge: error=%s, authorized=%v", sentinelName(recoveryErr), recoveryResult.Authorized))
		if recoveryErr != nil || !recoveryResult.Authorized {
			fixed = false
		}
		stats := ledger.Stats()
		obs = append(obs, fmt.Sprintf("stats.Expired=%d (expiry counted separately from Failed=%d)", stats.Expired, stats.Failed))
		if stats.Expired == 0 {
			fixed = false
		}
		checks = append(checks, storyCheck("S3-expiry-rechallenge", "过期返回明确标记与新挑战",
			"挑战过了有效时段后整次认证被记成失败，客户端拿不到带过期标记的新挑战", obs, fixed))
	}

	// S4: precise reason taxonomy across failures, budget, binding, expiry, replay.
	{
		cfg := standardConfig()
		cfg.MaxFailures = 3
		ledger := impl.NewHttpDigestNonceLedger(cfg)
		mustRegister(nil, ledger, "alice", "secret")
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		obs := []string{}
		for attempt := 0; attempt < 2; attempt++ {
			bad := answerHeader(challenge, "alice", "wrong-secret", "GET", "/api", "SHA-256",
				uint64(attempt+1), fmt.Sprintf("story-bad-%d", attempt))
			result, authErr := ledger.Authorize(bad)
			obs = append(obs, fmt.Sprintf("bad digest #%d -> %s (failures=%d, replacement nonce issued=%v)",
				attempt+1, sentinelName(authErr), ledger.FailureCount("alice"), result.Challenge.Nonce != ""))
			if !errors.Is(authErr, impl.ErrDigestMismatch) {
				return nil, fmt.Errorf("S4 bad attempt %d: %v", attempt, authErr)
			}
			challenge = result.Challenge
		}

		budgetHeader := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 51, "story-oob")
		budgetResult, budgetErr := ledger.Authorize(budgetHeader)
		obs = append(obs, fmt.Sprintf("after 2 failures, count=51 -> %s (authorized=%v, failures still=%d)",
			sentinelName(budgetErr), budgetResult.Authorized, ledger.FailureCount("alice")))

		realmHeader := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "story-realm")
		realmHeader.Realm = "other-realm"
		realmResult, realmErr := ledger.Authorize(realmHeader)
		obs = append(obs, fmt.Sprintf("realm mutation -> %s (authorized=%v)", sentinelName(realmErr), realmResult.Authorized))

		if err := ledger.SetTick(challenge.ExpiresAt); err != nil {
			return nil, err
		}
		expiredHeader := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "story-s4-exp")
		expiredResult, expiredErr := ledger.Authorize(expiredHeader)
		obs = append(obs, fmt.Sprintf("clock past TTL -> %s with fresh challenge=%v",
			sentinelName(expiredErr), expiredResult.Challenge.Nonce != ""))

		good := answerHeader(expiredResult.Challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "story-s4-good")
		goodResult, goodErr := ledger.Authorize(good)
		obs = append(obs, fmt.Sprintf("valid answer on new challenge -> %s (authorized=%v, failures reset=%d)",
			sentinelName(goodErr), goodResult.Authorized, ledger.FailureCount("alice")))

		replayResult, replayErr := ledger.Authorize(good)
		obs = append(obs, fmt.Sprintf("resend that success -> %s (authorized=%v)", sentinelName(replayErr), replayResult.Authorized))

		fixed := errors.Is(budgetErr, impl.ErrCounterBudget) &&
			errors.Is(realmErr, impl.ErrRealmMismatch) &&
			errors.Is(expiredErr, impl.ErrNonceExpired) &&
			goodErr == nil && goodResult.Authorized && ledger.FailureCount("alice") == 0 &&
			errors.Is(replayErr, impl.ErrCounterReplay) && !replayResult.Authorized
		checks = append(checks, storyCheck("S4-reason-taxonomy", "失败后拒绝原因仍可精确区分",
			"连续多次失败之后，拒绝原因还与计数错误混在一起，分不清是重放、越界还是过期", obs, fixed))
	}

	pass := true
	var table strings.Builder
	table.WriteString("reported-symptom reproduction (real Authorize runs)\n")
	for _, check := range checks {
		verdict := "FIXED"
		if !check.Fixed {
			verdict = "STILL-BROKEN"
			pass = false
		}
		fmt.Fprintf(&table, "[%s] %s -> %s\n", check.ID, check.Title, verdict)
		for _, observation := range check.Observations {
			fmt.Fprintf(&table, "    - %s\n", observation)
		}
	}
	return &StoriesReport{
		GeneratedAt: time.Now().Format(time.RFC3339),
		Pass:        pass,
		Checks:      checks,
		Table:       table.String(),
	}, nil
}

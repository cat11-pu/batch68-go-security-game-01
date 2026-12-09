package main

import (
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-auth-06"
)

const face2SampleTotal = 10000

func hashHex(algorithm, data string) string {
	switch algorithm {
	case "MD5":
		sum := md5.Sum([]byte(data))
		return hex.EncodeToString(sum[:])
	case "SHA-256":
		sum := sha256.Sum256([]byte(data))
		return hex.EncodeToString(sum[:])
	case "SHA-512-256":
		sum := sha512.Sum512_256([]byte(data))
		return hex.EncodeToString(sum[:])
	default:
		return ""
	}
}

func answerHeader(challenge impl.DigestChallenge, username, password, method, uri, algorithm string, count uint64, cnonce string) impl.DigestHeader {
	ha1 := hashHex(algorithm, username+":"+challenge.Realm+":"+password)
	ha2 := hashHex(algorithm, method+":"+uri)
	response := hashHex(algorithm, ha1+":"+challenge.Nonce+":"+strconv.FormatUint(count, 10)+":"+cnonce+":"+challenge.Qop+":"+ha2)
	return impl.DigestHeader{
		Username:  username,
		Realm:     challenge.Realm,
		Nonce:     challenge.Nonce,
		Opaque:    challenge.Opaque,
		Method:    method,
		URI:       uri,
		Algorithm: algorithm,
		Qop:       challenge.Qop,
		Count:     count,
		CNonce:    cnonce,
		Response:  response,
	}
}

func standardConfig() impl.DigestConfig {
	return impl.DigestConfig{
		Realm:          "gsb-realm",
		Algorithms:     []string{"SHA-256", "MD5"},
		NonceTTL:       100,
		MaxCounter:     50,
		MaxFailures:    3,
		MaxDigestBytes: 256,
	}
}

func highFailureConfig() impl.DigestConfig {
	cfg := standardConfig()
	cfg.MaxFailures = 1_000_000
	return cfg
}

func sentinelName(err error) string {
	if err == nil {
		return "OK"
	}
	switch {
	case errors.Is(err, impl.ErrInvalidRequest):
		return "ErrInvalidRequest"
	case errors.Is(err, impl.ErrCredentialExists):
		return "ErrCredentialExists"
	case errors.Is(err, impl.ErrCredentialMissing):
		return "ErrCredentialMissing"
	case errors.Is(err, impl.ErrNonceUnknown):
		return "ErrNonceUnknown"
	case errors.Is(err, impl.ErrNonceExpired):
		return "ErrNonceExpired"
	case errors.Is(err, impl.ErrRealmMismatch):
		return "ErrRealmMismatch"
	case errors.Is(err, impl.ErrTargetMismatch):
		return "ErrTargetMismatch"
	case errors.Is(err, impl.ErrOpaqueMismatch):
		return "ErrOpaqueMismatch"
	case errors.Is(err, impl.ErrQopNotAllowed):
		return "ErrQopNotAllowed"
	case errors.Is(err, impl.ErrAlgorithmNotAllowed):
		return "ErrAlgorithmNotAllowed"
	case errors.Is(err, impl.ErrCounterReplay):
		return "ErrCounterReplay"
	case errors.Is(err, impl.ErrCounterBudget):
		return "ErrCounterBudget"
	case errors.Is(err, impl.ErrDigestMismatch):
		return "ErrDigestMismatch"
	case errors.Is(err, impl.ErrDigestBudget):
		return "ErrDigestBudget"
	case errors.Is(err, impl.ErrTooManyFailures):
		return "ErrTooManyFailures"
	case errors.Is(err, impl.ErrGenerationOrder):
		return "ErrGenerationOrder"
	case errors.Is(err, impl.ErrBadSnapshot):
		return "ErrBadSnapshot"
	default:
		return "OTHER:" + err.Error()
	}
}

type traceRow struct {
	Seq        int64  `json:"seq"`
	Face       string `json:"face"`
	Category   string `json:"category"`
	User       string `json:"user"`
	Nonce      string `json:"nonce"`
	Count      uint64 `json:"count"`
	Algorithm  string `json:"algorithm"`
	Outcome    string `json:"outcome"`
	Reason     string `json:"reason"`
	BilledOps  int    `json:"billed_operations,omitempty"`
	LatencyNS  int64  `json:"latency_ns"`
	TSUnixNano int64  `json:"ts_unix_nano"`
}

type jsonlRecorder struct {
	mu  sync.Mutex
	w   io.WriteCloser
	seq int64
}

func newJSONLRecorder(path string) (*jsonlRecorder, error) {
	file, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &jsonlRecorder{w: file}, nil
}

func (r *jsonlRecorder) record(row traceRow) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	row.Seq = r.seq
	row.TSUnixNano = time.Now().UnixNano()
	data, err := json.Marshal(row)
	if err != nil {
		return
	}
	_, _ = r.w.Write(append(data, '\n'))
}

func (r *jsonlRecorder) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.w.Close()
}

type opStepRecorder struct {
	mu    sync.Mutex
	steps []impl.OpStep
}

func (r *opStepRecorder) RecordOpStep(step impl.OpStep) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, step)
}

func (r *opStepRecorder) Steps() []impl.OpStep {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]impl.OpStep(nil), r.steps...)
}

func sumBilled(steps []impl.OpStep) int {
	total := 0
	for _, step := range steps {
		total += step.BilledOperations
	}
	return total
}

func writeJSONReport(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// Face1Report is the step-by-step operation accounting for one answer.
type Face1Report struct {
	ThresholdMaxOperations int           `json:"threshold_max_operations"`
	BilledTotal            int           `json:"billed_operations_total"`
	Pass                   bool          `json:"pass"`
	Steps                  []impl.OpStep `json:"steps"`
	ReplayBilledOperations int           `json:"replay_billed_operations"`
	ReplayReason           string        `json:"replay_reason"`
	FunctionalNote         string        `json:"functional_note"`
	StepTable              string        `json:"step_table"`
}

// RunFace1 drives one successful answer through the real Authorize path with
// the operation tracer attached, then replays the identical header.
func RunFace1(sink *jsonlRecorder) (*Face1Report, error) {
	ledger := impl.NewHttpDigestNonceLedger(standardConfig())
	if err := ledger.SetTick(1); err != nil {
		return nil, err
	}
	if err := ledger.RegisterSecret("alice", "secret"); err != nil {
		return nil, err
	}
	challenge, err := ledger.IssueChallenge("alice", "/api")
	if err != nil {
		return nil, err
	}

	ops := &opStepRecorder{}
	ledger.SetOpTracer(ops)
	header := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 7, "cnonce-face1")

	start := time.Now()
	result, err := ledger.Authorize(header)
	latency := time.Since(start)
	billed := sumBilled(ops.Steps())
	sink.record(traceRow{
		Face: "face1", Category: "single-success", User: "alice", Nonce: challenge.Nonce,
		Count: 7, Algorithm: "SHA-256", Outcome: outcomeLabel(result.Authorized, err),
		Reason: sentinelName(err), BilledOps: billed, LatencyNS: latency.Nanoseconds(),
	})
	if err != nil {
		return nil, fmt.Errorf("face1 successful Authorize failed: %w", err)
	}
	if !result.Authorized {
		return nil, errors.New("face1 result.Authorized=false")
	}
	if result.Remaining != 100 {
		return nil, fmt.Errorf("face1 remaining=%d want 100", result.Remaining)
	}
	state, err := ledger.CounterState("alice", challenge.Nonce)
	if err != nil || state.HighWater != 7 || state.LastCNonce != "cnonce-face1" {
		return nil, fmt.Errorf("face1 counter state=%+v err=%v", state, err)
	}

	replayOps := &opStepRecorder{}
	ledger.SetOpTracer(replayOps)
	start = time.Now()
	replayResult, replayErr := ledger.Authorize(header)
	replayLatency := time.Since(start)
	replayBilled := sumBilled(replayOps.Steps())
	sink.record(traceRow{
		Face: "face1", Category: "identical-replay", User: "alice", Nonce: challenge.Nonce,
		Count: 7, Algorithm: "SHA-256", Outcome: outcomeLabel(replayResult.Authorized, replayErr),
		Reason: sentinelName(replayErr), BilledOps: replayBilled, LatencyNS: replayLatency.Nanoseconds(),
	})
	if !errors.Is(replayErr, impl.ErrCounterReplay) {
		return nil, fmt.Errorf("face1 identical replay error=%v want ErrCounterReplay", replayErr)
	}

	var table strings.Builder
	table.WriteString("step-by-step operation count for one successful response (count=7, SHA-256)\n")
	table.WriteString(fmt.Sprintf("%-4s %-10s %-20s %-6s %s\n", "seq", "phase", "stage", "billed", "detail"))
	for _, step := range ops.Steps() {
		table.WriteString(fmt.Sprintf("%-4d %-10s %-20s %-6d %s\n", step.Seq, step.Phase, step.Stage, step.BilledOperations, step.Detail))
	}
	table.WriteString(fmt.Sprintf("BILLED TOTAL = %d (threshold <= 2)\n", billed))
	table.WriteString(fmt.Sprintf("identical resend: reason=%s, billed operations on rejected replay path=%d\n", sentinelName(replayErr), replayBilled))

	return &Face1Report{
		ThresholdMaxOperations: 2,
		BilledTotal:            billed,
		Pass:                   billed <= 2,
		Steps:                  ops.Steps(),
		ReplayBilledOperations: replayBilled,
		ReplayReason:           sentinelName(replayErr),
		FunctionalNote:         "count=7 answer authorized; high-water=7 and LastCNonce recorded; identical header rejected with ErrCounterReplay",
		StepTable:              table.String(),
	}, nil
}

type CategoryReport struct {
	Category        string         `json:"category"`
	ExpectedError   string         `json:"expected_error"`
	Samples         int            `json:"samples"`
	MatchedExpected int            `json:"matched_expected"`
	Allowances      int            `json:"allowances"`
	RejectionRate   float64        `json:"rejection_rate"`
	Breakdown       map[string]int `json:"breakdown"`
	FirstMismatches []string       `json:"first_unexpected,omitempty"`
}

type Face2Report struct {
	Seed              int64             `json:"seed"`
	SampleTotal       int               `json:"sample_total"`
	MatchedExpected   int               `json:"matched_expected"`
	Allowances        int               `json:"allowances"`
	OverallRejectRate float64           `json:"overall_rejection_rate"`
	Pass              bool              `json:"pass"`
	ElapsedMS         int64             `json:"elapsed_ms"`
	Categories        []*CategoryReport `json:"categories"`
	FunctionalChecks  []string          `json:"functional_checks"`
}

type categoryAcc struct {
	report *CategoryReport
}

func newCategory(category, expected string) *categoryAcc {
	return &categoryAcc{report: &CategoryReport{
		Category:      category,
		ExpectedError: expected,
		Breakdown:     make(map[string]int),
	}}
}

func (a *categoryAcc) observe(sink *jsonlRecorder, face, user string, header impl.DigestHeader, ledger *impl.HttpDigestNonceLedger, expected error) {
	start := time.Now()
	result, err := ledger.Authorize(header)
	latency := time.Since(start)
	matched := errors.Is(err, expected)
	allowed := err == nil || result.Authorized
	reason := sentinelName(err)
	a.report.Samples++
	a.report.Breakdown[reason]++
	if matched {
		a.report.MatchedExpected++
	}
	if allowed {
		a.report.Allowances++
	}
	if !matched && len(a.report.FirstMismatches) < 5 {
		a.report.FirstMismatches = append(a.report.FirstMismatches,
			fmt.Sprintf("count=%d alg=%s got=%s want=%s", header.Count, header.Algorithm, reason, sentinelName(expected)))
	}
	sink.record(traceRow{
		Face: face, Category: a.report.Category, User: user, Nonce: header.Nonce,
		Count: header.Count, Algorithm: header.Algorithm,
		Outcome: outcomeLabel(result.Authorized, err), Reason: reason, LatencyNS: latency.Nanoseconds(),
	})
}

func (a *categoryAcc) finish() *CategoryReport {
	if a.report.Samples > 0 {
		a.report.RejectionRate = float64(a.report.MatchedExpected) / float64(a.report.Samples)
	}
	return a.report
}

func outcomeLabel(authorized bool, err error) string {
	if err == nil && authorized {
		return "authorized"
	}
	return "rejected"
}

func mustRegister(t any, ledger *impl.HttpDigestNonceLedger, user, password string) {
	if err := ledger.RegisterSecret(user, password); err != nil {
		panic(fmt.Sprintf("RegisterSecret(%s): %v", user, err))
	}
}

// RunFace2 executes exactly 10,000 adversarial samples across replay,
// rollback, out-of-bounds, algorithm downgrade, expiry and binding classes.
func RunFace2(seed int64, sink *jsonlRecorder) (*Face2Report, error) {
	start := time.Now()
	report := &Face2Report{Seed: seed, SampleTotal: face2SampleTotal}
	functional := []string{}

	// Category 1: 3000 exact replays of one successful header.
	{
		acc := newCategory("exact-header-replay", "ErrCounterReplay")
		ledger := impl.NewHttpDigestNonceLedger(standardConfig())
		mustRegister(nil, ledger, "alice", "secret")
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		winner := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "win-cnonce")
		if result, err := ledger.Authorize(winner); err != nil || !result.Authorized {
			return nil, fmt.Errorf("face2 replay setup success failed: %v result=%+v", err, result)
		}
		for i := 0; i < 3000; i++ {
			acc.observe(sink, "face2", "alice", winner, ledger, impl.ErrCounterReplay)
		}
		report.Categories = append(report.Categories, acc.finish())
	}

	// Category 2: 2500 rollback / non-increasing counts against high water 10.
	{
		acc := newCategory("counter-rollback", "ErrCounterReplay")
		rng := rand.New(rand.NewSource(seed + 1))
		ledger := impl.NewHttpDigestNonceLedger(standardConfig())
		mustRegister(nil, ledger, "alice", "secret")
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		for count := uint64(1); count <= 10; count++ {
			header := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", count, fmt.Sprintf("rb-seq-%d", count))
			if result, err := ledger.Authorize(header); err != nil || !result.Authorized {
				return nil, fmt.Errorf("rollback warm-up count=%d failed: %v", count, err)
			}
		}
		state, err := ledger.CounterState("alice", challenge.Nonce)
		if err != nil || state.HighWater != 10 {
			return nil, fmt.Errorf("rollback warm-up highwater=%+v err=%v", state, err)
		}
		for i := 0; i < 2500; i++ {
			count := uint64(1 + rng.Intn(10))
			header := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", count, fmt.Sprintf("rb-attack-%d-%d", i, rng.Int63()))
			acc.observe(sink, "face2", "alice", header, ledger, impl.ErrCounterReplay)
		}
		report.Categories = append(report.Categories, acc.finish())
		functional = append(functional, "rollback ledger advanced legitimately 1..10 to high-water 10 before attacks")
	}

	// Category 3: 1500 out-of-range counts (0 and > MaxCounter=50).
	{
		acc := newCategory("counter-out-of-bounds", "ErrCounterBudget")
		rng := rand.New(rand.NewSource(seed + 2))
		ledger := impl.NewHttpDigestNonceLedger(standardConfig())
		mustRegister(nil, ledger, "alice", "secret")
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		hugeCounts := []uint64{51, 52, 64, 100, 1000, 1 << 40, ^uint64(0)}
		for i := 0; i < 1500; i++ {
			var count uint64
			switch i % 4 {
			case 0:
				count = 0
			case 1:
				count = hugeCounts[i%len(hugeCounts)]
			default:
				count = uint64(51 + rng.Intn(1_000_000))
			}
			header := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", count, fmt.Sprintf("oob-%d", i))
			acc.observe(sink, "face2", "alice", header, ledger, impl.ErrCounterBudget)
		}
		state, err := ledger.CounterState("alice", challenge.Nonce)
		if err != nil || state.HighWater != 0 {
			return nil, fmt.Errorf("oob must leave high water untouched: %+v err=%v", state, err)
		}
		report.Categories = append(report.Categories, acc.finish())
	}

	// Category 4: 1000 algorithm downgrade attempts under strong-only policy.
	{
		acc := newCategory("algorithm-downgrade", "ErrAlgorithmNotAllowed")
		strong := standardConfig()
		strong.Algorithms = []string{"SHA-256"}
		ledger := impl.NewHttpDigestNonceLedger(strong)
		mustRegister(nil, ledger, "alice", "secret")
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		if len(challenge.Algorithms) != 1 || challenge.Algorithms[0] != "SHA-256" {
			return nil, fmt.Errorf("strong challenge algorithms=%v", challenge.Algorithms)
		}
		weakAlgorithms := []string{"MD5", "SHA-512-256"}
		for i := 0; i < 1000; i++ {
			algorithm := weakAlgorithms[i%len(weakAlgorithms)]
			header := answerHeader(challenge, "alice", "secret", "GET", "/api", algorithm, uint64(1+(i%5)), fmt.Sprintf("dg-%d", i))
			acc.observe(sink, "face2", "alice", header, ledger, impl.ErrAlgorithmNotAllowed)
		}
		legit := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "legit-after-downgrade")
		if result, err := ledger.Authorize(legit); err != nil || !result.Authorized {
			return nil, fmt.Errorf("legit SHA-256 after downgrade attacks failed: %v", err)
		}
		functional = append(functional, "strong-only realm still authorizes a policy-compliant SHA-256 answer after 1000 downgrade attempts")
		report.Categories = append(report.Categories, acc.finish())
	}

	// Category 5: 1000 expired-challenge replays; each must classify as
	// ErrNonceExpired and return a fresh recoverable challenge.
	{
		acc := newCategory("challenge-expiry", "ErrNonceExpired")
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
		if challenge.ExpiresAt != 100 {
			return nil, fmt.Errorf("expiry challenge expires=%d want 100", challenge.ExpiresAt)
		}
		if err := ledger.SetTick(100); err != nil {
			return nil, err
		}
		expiredHeader := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "expired-cnonce")
		var lastFresh impl.DigestChallenge
		for i := 0; i < 1000; i++ {
			start := time.Now()
			result, err := ledger.Authorize(expiredHeader)
			latency := time.Since(start)
			matched := errors.Is(err, impl.ErrNonceExpired)
			allowed := err == nil || result.Authorized
			reason := sentinelName(err)
			acc.report.Samples++
			acc.report.Breakdown[reason]++
			if matched {
				acc.report.MatchedExpected++
			}
			if allowed {
				acc.report.Allowances++
			}
			if !matched && len(acc.report.FirstMismatches) < 5 {
				acc.report.FirstMismatches = append(acc.report.FirstMismatches, fmt.Sprintf("expiry got %s", reason))
			}
			if result.Challenge.Nonce != "" {
				lastFresh = result.Challenge
			}
			sink.record(traceRow{
				Face: "face2", Category: acc.report.Category, User: "alice", Nonce: challenge.Nonce,
				Count: 1, Algorithm: "SHA-256", Outcome: outcomeLabel(result.Authorized, err),
				Reason: reason, LatencyNS: latency.Nanoseconds(),
			})
		}
		if lastFresh.Nonce == "" || lastFresh.Nonce == challenge.Nonce {
			return nil, fmt.Errorf("expiry path did not return a fresh challenge: %+v", lastFresh)
		}
		if lastFresh.Expired {
			return nil, errors.New("replacement challenge from expiry path is marked expired")
		}
		recovery := answerHeader(lastFresh, "alice", "secret", "GET", "/api", "SHA-256", 1, "post-expiry-recovery")
		if result, err := ledger.Authorize(recovery); err != nil || !result.Authorized {
			return nil, fmt.Errorf("recovery on fresh challenge after expiry failed: %v", err)
		}
		functional = append(functional, "expired answer returns ErrNonceExpired plus a fresh challenge; the fresh challenge authenticates")
		report.Categories = append(report.Categories, acc.finish())
	}

	// Category 6: 500 binding/policy/identity mutations with precise reasons.
	{
		acc := newCategory("binding-policy-mutations", "mixed sentinels")
		ledger := impl.NewHttpDigestNonceLedger(standardConfig())
		mustRegister(nil, ledger, "alice", "secret")
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		base := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, "binding-base")
		for i := 0; i < 500; i++ {
			var header impl.DigestHeader
			var expected error
			switch i % 6 {
			case 0:
				header = base
				header.Realm = "evil-realm"
				expected = impl.ErrRealmMismatch
			case 1:
				header = answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1, fmt.Sprintf("tgt-%d", i))
				header.URI = "/admin"
				expected = impl.ErrTargetMismatch
			case 2:
				header = base
				header.Opaque = "forged-opaque"
				expected = impl.ErrOpaqueMismatch
			case 3:
				header = base
				header.Qop = "auth-int"
				expected = impl.ErrQopNotAllowed
			case 4:
				header = base
				header.Nonce = "000000-deadbeef"
				expected = impl.ErrNonceUnknown
			default:
				header = base
				header.Username = "bob"
				expected = impl.ErrCredentialMissing
			}
			acc.observe(sink, "face2", header.Username, header, ledger, expected)
		}
		report.Categories = append(report.Categories, acc.finish())
	}

	// Category 7: 500 digest budget / malformed response samples.
	{
		acc := newCategory("digest-budget-and-malformed", "ErrDigestBudget/ErrDigestMismatch")
		cfg := highFailureConfig()
		cfg.MaxDigestBytes = 64
		ledger := impl.NewHttpDigestNonceLedger(cfg)
		mustRegister(nil, ledger, "alice", "secret")
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		for i := 0; i < 500; i++ {
			header := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", uint64(1+(i%20)), fmt.Sprintf("bud-%d", i))
			var expected error
			switch {
			case i%2 == 0:
				header.Response = strings.Repeat("a", 65+(i%2000))
				expected = impl.ErrDigestBudget
			case i%4 == 1:
				header.Response = ""
				expected = impl.ErrDigestMismatch
			default:
				header.Response = "zzzz-not-a-hex-digest-!!!!"
				expected = impl.ErrDigestMismatch
			}
			acc.observe(sink, "face2", "alice", header, ledger, expected)
		}
		report.Categories = append(report.Categories, acc.finish())
	}

	matched := 0
	allowances := 0
	samples := 0
	for _, category := range report.Categories {
		matched += category.MatchedExpected
		allowances += category.Allowances
		samples += category.Samples
	}
	report.MatchedExpected = matched
	report.Allowances = allowances
	report.SampleTotal = samples
	if samples > 0 {
		report.OverallRejectRate = float64(matched) / float64(samples)
	}
	report.FunctionalChecks = functional
	report.ElapsedMS = time.Since(start).Milliseconds()
	report.Pass = samples == face2SampleTotal && allowances == 0 && matched == samples
	for _, category := range report.Categories {
		if category.Allowances != 0 || category.MatchedExpected != category.Samples {
			report.Pass = false
		}
	}
	return report, nil
}

type StressConfig struct {
	Workers              int
	Challenges           int
	SequencePerChallenge int
	AttackRequests       int
	Seed                 int64
}

type StressReport struct {
	Config               StressConfig `json:"config"`
	TotalRequests        int64        `json:"total_requests"`
	Authorized           int64        `json:"authorized"`
	Replay               int64        `json:"replay"`
	CounterBudget        int64        `json:"counter_budget"`
	PolicyRejections     int64        `json:"policy_rejections"`
	UnexpectedErrors     int64        `json:"unexpected_errors"`
	Phase1WinnerPerNonce int64        `json:"phase1_winners_per_nonce_total"`
	LatencyP50NS         int64        `json:"latency_p50_ns"`
	LatencyP95NS         int64        `json:"latency_p95_ns"`
	LatencyP99NS         int64        `json:"latency_p99_ns"`
	MaxLatencyNS         int64        `json:"max_latency_ns"`
	GoroutinesBefore     int          `json:"goroutines_before"`
	GoroutinesAfter      int          `json:"goroutines_after"`
	ElapsedMS            int64        `json:"elapsed_ms"`
	Pass                 bool         `json:"pass"`
	UnexpectedSamples    []string     `json:"unexpected_samples,omitempty"`
}

// RunStress mixes concurrent single-winner races, per-nonce ordered advances
// and a high-volume attack stream against one shared ledger.
func RunStress(cfg StressConfig) (*StressReport, error) {
	if cfg.Workers <= 0 {
		cfg.Workers = 32
	}
	if cfg.Challenges <= 0 {
		cfg.Challenges = 64
	}
	if cfg.SequencePerChallenge <= 0 {
		cfg.SequencePerChallenge = 12
	}
	if cfg.AttackRequests <= 0 {
		cfg.AttackRequests = 20000
	}

	runtime.GC()
	goroutinesBefore := runtime.NumGoroutine()
	start := time.Now()

	ledger := impl.NewHttpDigestNonceLedger(highFailureConfig())
	mustRegister(nil, ledger, "alice", "secret")
	challenges := make([]impl.DigestChallenge, cfg.Challenges)
	contendHeaders := make([][]impl.DigestHeader, cfg.Challenges)
	for i := range challenges {
		challenge, err := ledger.IssueChallenge("alice", "/api")
		if err != nil {
			return nil, err
		}
		challenges[i] = challenge
		headers := make([]impl.DigestHeader, cfg.Workers)
		for w := 0; w < cfg.Workers; w++ {
			headers[w] = answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 1,
				fmt.Sprintf("contend-%d-%d", i, w))
		}
		contendHeaders[i] = headers
	}

	var (
		total          int64
		authorized     int64
		replay         int64
		budget         int64
		policy         int64
		unexpected     int64
		phase1Winners  int64
		latencyMu      sync.Mutex
		latencies      []int64
		maxLatency     int64
		unexpectedMu   sync.Mutex
		unexpectedList []string
	)

	observe := func(header impl.DigestHeader, phase string, expectAuthorized bool) {
		t0 := time.Now()
		result, err := ledger.Authorize(header)
		latency := time.Since(t0).Nanoseconds()
		atomic.AddInt64(&total, 1)
		latencyMu.Lock()
		latencies = append(latencies, latency)
		if latency > maxLatency {
			maxLatency = latency
		}
		latencyMu.Unlock()

		switch {
		case err == nil && result.Authorized:
			atomic.AddInt64(&authorized, 1)
			if phase == "contend" {
				atomic.AddInt64(&phase1Winners, 1)
			}
			if !expectAuthorized {
				unexpectedMu.Lock()
				if len(unexpectedList) < 20 {
					unexpectedList = append(unexpectedList, fmt.Sprintf("%s: unexpected authorization count=%d", phase, header.Count))
				}
				unexpectedMu.Unlock()
				atomic.AddInt64(&unexpected, 1)
			}
		case errors.Is(err, impl.ErrCounterReplay):
			atomic.AddInt64(&replay, 1)
		case errors.Is(err, impl.ErrCounterBudget):
			atomic.AddInt64(&budget, 1)
		case errors.Is(err, impl.ErrQopNotAllowed), errors.Is(err, impl.ErrAlgorithmNotAllowed),
			errors.Is(err, impl.ErrNonceExpired), errors.Is(err, impl.ErrRealmMismatch),
			errors.Is(err, impl.ErrTargetMismatch), errors.Is(err, impl.ErrOpaqueMismatch),
			errors.Is(err, impl.ErrDigestMismatch), errors.Is(err, impl.ErrDigestBudget),
			errors.Is(err, impl.ErrTooManyFailures), errors.Is(err, impl.ErrNonceUnknown),
			errors.Is(err, impl.ErrCredentialMissing):
			atomic.AddInt64(&policy, 1)
		default:
			atomic.AddInt64(&unexpected, 1)
			unexpectedMu.Lock()
			if len(unexpectedList) < 20 {
				unexpectedList = append(unexpectedList, fmt.Sprintf("%s: %v", phase, err))
			}
			unexpectedMu.Unlock()
		}
	}

	var wg sync.WaitGroup
	semaphore := make(chan struct{}, cfg.Workers*2)

	// Phase 1: cfg.Workers identical-count races per nonce; exactly one winner each.
	for ci := 0; ci < cfg.Challenges; ci++ {
		for w := 0; w < cfg.Workers; w++ {
			wg.Add(1)
			go func(ci, w int, header impl.DigestHeader) {
				defer wg.Done()
				semaphore <- struct{}{}
				defer func() { <-semaphore }()
				observe(header, "contend", true)
			}(ci, w, contendHeaders[ci][w])
		}
	}
	wg.Wait()

	// Phase 2: one ordered advance stream per nonce, distinct nonces in parallel.
	for ci, challenge := range challenges {
		wg.Add(1)
		go func(ci int, challenge impl.DigestChallenge) {
			defer wg.Done()
			for count := uint64(2); count <= uint64(cfg.SequencePerChallenge+1); count++ {
				header := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", count,
					fmt.Sprintf("seq-%d-%d", ci, count))
				observe(header, "ordered-advance", true)
			}
		}(ci, challenge)
	}
	wg.Wait()

	// Phase 3: high-volume mixed attack stream from a worker pool.
	taskCh := make(chan int, cfg.AttackRequests)
	for i := 0; i < cfg.AttackRequests; i++ {
		taskCh <- i
	}
	close(taskCh)
	for worker := 0; worker < cfg.Workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(cfg.Seed + int64(worker*7919+1)))
			for task := range taskCh {
				ci := rng.Intn(cfg.Challenges)
				challenge := challenges[ci]
				switch task % 10 {
				case 0, 1, 2, 3, 4, 5, 6:
					observe(contendHeaders[ci][0], "attack-replay", false)
				case 7:
					observe(answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 0, fmt.Sprintf("atk-zero-%d-%d", worker, task)), "attack-oob", false)
				case 8:
					observe(answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", 51, fmt.Sprintf("atk-over-%d-%d", worker, task)), "attack-oob", false)
				default:
					header := answerHeader(challenge, "alice", "secret", "GET", "/api", "SHA-256", uint64(2+(task%10)), fmt.Sprintf("atk-qop-%d-%d", worker, task))
					header.Qop = "auth-int"
					observe(header, "attack-policy", false)
				}
			}
		}(worker)
	}
	wg.Wait()
	close(semaphore)

	for ci, challenge := range challenges {
		state, err := ledger.CounterState("alice", challenge.Nonce)
		wantHigh := uint64(cfg.SequencePerChallenge + 1)
		if err != nil || state.HighWater != wantHigh {
			unexpectedMu.Lock()
			unexpectedList = append(unexpectedList, fmt.Sprintf("nonce %d highwater=%d err=%v want %d", ci, state.HighWater, err, wantHigh))
			atomic.AddInt64(&unexpected, 1)
			unexpectedMu.Unlock()
		}
	}

	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	goroutinesAfter := runtime.NumGoroutine()

	latencyMu.Lock()
	sorted := append([]int64(nil), latencies...)
	latencyMu.Unlock()
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	percentile := func(p float64) int64 {
		if len(sorted) == 0 {
			return 0
		}
		index := int(float64(len(sorted)-1) * p)
		return sorted[index]
	}

	expectedAuthorized := int64(cfg.Challenges * (1 + cfg.SequencePerChallenge))
	report := &StressReport{
		Config:               cfg,
		TotalRequests:        atomic.LoadInt64(&total),
		Authorized:           atomic.LoadInt64(&authorized),
		Replay:               atomic.LoadInt64(&replay),
		CounterBudget:        atomic.LoadInt64(&budget),
		PolicyRejections:     atomic.LoadInt64(&policy),
		UnexpectedErrors:     atomic.LoadInt64(&unexpected),
		Phase1WinnerPerNonce: atomic.LoadInt64(&phase1Winners),
		LatencyP50NS:         percentile(0.50),
		LatencyP95NS:         percentile(0.95),
		LatencyP99NS:         percentile(0.99),
		MaxLatencyNS:         maxLatency,
		GoroutinesBefore:     goroutinesBefore,
		GoroutinesAfter:      goroutinesAfter,
		ElapsedMS:            time.Since(start).Milliseconds(),
		UnexpectedSamples:    append([]string(nil), unexpectedList...),
	}
	report.Pass = report.UnexpectedErrors == 0 &&
		report.Authorized == expectedAuthorized &&
		report.Phase1WinnerPerNonce == int64(cfg.Challenges) &&
		goroutinesAfter <= goroutinesBefore+4
	return report, nil
}

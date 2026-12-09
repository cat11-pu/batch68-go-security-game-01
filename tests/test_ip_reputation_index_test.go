package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-ip-reputation-wide"
)

func reputationTestConfig() impl.Config {
	return impl.Config{
		WindowSlots:      4,
		SlotSpan:         10,
		MaxAddresses:     64,
		SampleBudget:     64,
		BlockScore:       10,
		PrefixBlockScore: 20,
		PrefixBits:       24,
		CompactBatch:     8,
	}
}

func mustReputationObserve(t *testing.T, idx *impl.IpReputationIndex, obs impl.Observation) impl.Decision {
	t.Helper()
	decision, err := idx.Observe(obs)
	if err != nil {
		t.Fatalf("Observe(%+v) failed: %v", obs, err)
	}
	return decision
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	idx := impl.NewIpReputationIndex(impl.Config{})
	want := impl.Config{
		WindowSlots:      8,
		SlotSpan:         10,
		MaxAddresses:     100000,
		SampleBudget:     1000000,
		BlockScore:       12,
		PrefixBlockScore: 24,
		PrefixBits:       24,
		CompactBatch:     4096,
	}
	if got := idx.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if err := idx.Configure(reputationTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestConfigureRejectsOutOfRangeBounds(t *testing.T) {
	idx := impl.NewIpReputationIndex(reputationTestConfig())
	bad := reputationTestConfig()
	bad.WindowSlots = impl.MaxWindowSlots + 1
	if err := idx.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(out of range) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsPrefixBitsChangeWithLiveAddresses(t *testing.T) {
	idx := impl.NewIpReputationIndex(reputationTestConfig())
	mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.1", Weight: 1, Tick: 0})

	cfg := reputationTestConfig()
	cfg.PrefixBits = 16
	if err := idx.Configure(cfg); !errors.Is(err, impl.ErrConfigBusy) {
		t.Fatalf("Configure(prefix change) = %v, want %v", err, impl.ErrConfigBusy)
	}
}

func TestObserveFirstSampleScoresAndAllows(t *testing.T) {
	idx := impl.NewIpReputationIndex(reputationTestConfig())
	decision := mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.5", Weight: 3, Tick: 5})

	if decision.Address != "10.0.0.5" || decision.Prefix != "10.0.0.0/24" {
		t.Fatalf("decision identity = %q/%q, want 10.0.0.5 and 10.0.0.0/24", decision.Address, decision.Prefix)
	}
	if decision.Score != 3 || decision.PrefixScore != 3 || decision.Blocked || !decision.Allowed || decision.Evicted != 0 || decision.Generation != 0 {
		t.Fatalf("decision = %+v, want score 3, prefix 3, allowed, generation 0", decision)
	}

	view, ok := idx.Window("10.0.0.5")
	if !ok || view.Samples != 1 || view.Score != 3 || view.LastTick != 5 || view.Prefix != "10.0.0.0/24" || view.Generation != 0 {
		t.Fatalf("window = %+v/%v, want one sample of score 3 at tick 5", view, ok)
	}

	stats := idx.Stats()
	if stats.Observations != 1 || stats.Rejected != 0 || stats.Evictions != 0 || stats.Addresses != 1 || stats.Samples != 1 || stats.Prefixes != 1 || stats.Generation != 0 {
		t.Fatalf("stats = %+v, want one observation on one address", stats)
	}
}

func TestObserveReachesBlockThreshold(t *testing.T) {
	cfg := reputationTestConfig()
	cfg.BlockScore = 10
	cfg.PrefixBlockScore = 100
	idx := impl.NewIpReputationIndex(cfg)

	first := mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.7", Weight: 4, Tick: 0})
	if first.Score != 4 || first.Blocked || !first.Allowed {
		t.Fatalf("first decision = %+v, want score 4 and allowed", first)
	}
	second := mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.7", Weight: 4, Tick: 10})
	if second.Score != 8 || second.Blocked || !second.Allowed {
		t.Fatalf("second decision = %+v, want score 8 and allowed", second)
	}
	third := mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.7", Weight: 4, Tick: 20})
	if third.Score != 12 || third.PrefixScore != 12 || !third.Blocked || third.Allowed {
		t.Fatalf("third decision = %+v, want score 12 and blocked", third)
	}

	score, err := idx.Score("10.0.0.7")
	if err != nil || score != 12 {
		t.Fatalf("Score() = %d/%v, want 12/nil", score, err)
	}
	verdict, err := idx.Verdict("10.0.0.7")
	if err != nil || !verdict.Blocked || verdict.Allowed {
		t.Fatalf("Verdict() = %+v/%v, want blocked", verdict, err)
	}
	stats := idx.Stats()
	if stats.Observations != 3 || stats.Samples != 3 || stats.Evictions != 0 {
		t.Fatalf("stats = %+v, want three live samples without evictions", stats)
	}
}

func TestObserveWindowSlideLiftsBlock(t *testing.T) {
	cfg := reputationTestConfig()
	cfg.WindowSlots = 3
	cfg.BlockScore = 8
	cfg.PrefixBlockScore = 100
	idx := impl.NewIpReputationIndex(cfg)

	first := mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.8", Weight: 8, Tick: 0})
	if first.Score != 8 || !first.Blocked {
		t.Fatalf("first decision = %+v, want score 8 and blocked", first)
	}
	second := mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.8", Weight: 1, Tick: 31})
	if second.Score != 1 || second.PrefixScore != 1 || second.Blocked || !second.Allowed {
		t.Fatalf("second decision = %+v, want the expired slot to drop out and score 1", second)
	}

	view, ok := idx.Window("10.0.0.8")
	if !ok || view.Samples != 1 || view.Score != 1 || view.LastTick != 31 {
		t.Fatalf("window = %+v/%v, want one live sample at tick 31", view, ok)
	}
	stats := idx.Stats()
	if stats.Observations != 2 || stats.Samples != 1 {
		t.Fatalf("stats = %+v, want two observations but one live sample", stats)
	}
}

func TestObservePrefixRollupBlocksNeighbour(t *testing.T) {
	cfg := reputationTestConfig()
	cfg.BlockScore = 100
	cfg.PrefixBlockScore = 10
	idx := impl.NewIpReputationIndex(cfg)

	mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.1", Weight: 3, Tick: 0})
	mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.2", Weight: 3, Tick: 0})
	mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.1", Weight: 3, Tick: 10})
	decision := mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.2", Weight: 3, Tick: 10})

	if decision.Score != 6 || decision.PrefixScore != 12 || !decision.Blocked || decision.Allowed {
		t.Fatalf("decision = %+v, want own score 6, prefix 12 and blocked", decision)
	}
	score, err := idx.PrefixScore("10.0.0.0/24")
	if err != nil || score != 12 {
		t.Fatalf("PrefixScore() = %d/%v, want 12/nil", score, err)
	}
	prefixDecision, err := idx.PrefixVerdict("10.0.0.0/24")
	if err != nil {
		t.Fatalf("PrefixVerdict() failed: %v", err)
	}
	if prefixDecision.Members != 2 || prefixDecision.Score != 12 || !prefixDecision.Blocked || prefixDecision.Generation != 0 {
		t.Fatalf("prefix decision = %+v, want two members, score 12 and blocked", prefixDecision)
	}
	verdict, err := idx.Verdict("10.0.0.1")
	if err != nil || !verdict.Blocked {
		t.Fatalf("Verdict(10.0.0.1) = %+v/%v, want blocked by the prefix rollup", verdict, err)
	}
}

func TestObserveRejectsMalformedAddressAndWeight(t *testing.T) {
	idx := impl.NewIpReputationIndex(reputationTestConfig())

	if _, err := idx.Observe(impl.Observation{Address: "not-an-address", Weight: 1, Tick: 0}); !errors.Is(err, impl.ErrInvalidAddress) {
		t.Fatalf("Observe(non-address) = %v, want %v", err, impl.ErrInvalidAddress)
	}
	if _, err := idx.Observe(impl.Observation{Address: "10.0.0.1", Weight: 0, Tick: 0}); !errors.Is(err, impl.ErrInvalidWeight) {
		t.Fatalf("Observe(weight 0) = %v, want %v", err, impl.ErrInvalidWeight)
	}
	if _, err := idx.Observe(impl.Observation{Address: "10.0.0.1", Weight: impl.MaxWeight + 1, Tick: 0}); !errors.Is(err, impl.ErrInvalidWeight) {
		t.Fatalf("Observe(weight above max) = %v, want %v", err, impl.ErrInvalidWeight)
	}
	if _, err := idx.Observe(impl.Observation{Address: "10.0.0.1", Weight: 1, Tick: -1}); !errors.Is(err, impl.ErrInvalidTick) {
		t.Fatalf("Observe(negative tick) = %v, want %v", err, impl.ErrInvalidTick)
	}

	stats := idx.Stats()
	if stats.Rejected != 4 || stats.Observations != 0 || stats.Addresses != 0 || stats.Samples != 0 {
		t.Fatalf("stats = %+v, want four rejections and no tracked state", stats)
	}
}

func TestScoreAndVerdictRejectUnknownAddress(t *testing.T) {
	idx := impl.NewIpReputationIndex(reputationTestConfig())

	if _, err := idx.Score("10.0.0.9"); !errors.Is(err, impl.ErrAddressUnknown) {
		t.Fatalf("Score(unknown) = %v, want %v", err, impl.ErrAddressUnknown)
	}
	if _, err := idx.Verdict("10.0.0.9"); !errors.Is(err, impl.ErrAddressUnknown) {
		t.Fatalf("Verdict(unknown) = %v, want %v", err, impl.ErrAddressUnknown)
	}
	if view, ok := idx.Window("10.0.0.9"); ok {
		t.Fatalf("Window(unknown) = %+v/true, want not found", view)
	}
	if err := idx.Forget("10.0.0.9"); !errors.Is(err, impl.ErrAddressUnknown) {
		t.Fatalf("Forget(unknown) = %v, want %v", err, impl.ErrAddressUnknown)
	}
}

func TestPrefixQueriesRejectUnknownPrefix(t *testing.T) {
	idx := impl.NewIpReputationIndex(reputationTestConfig())

	if _, err := idx.PrefixVerdict("10.9.0.0/24"); !errors.Is(err, impl.ErrUnknownPrefix) {
		t.Fatalf("PrefixVerdict(unknown) = %v, want %v", err, impl.ErrUnknownPrefix)
	}
	if _, err := idx.PrefixScore("10.9.0.0/24"); !errors.Is(err, impl.ErrUnknownPrefix) {
		t.Fatalf("PrefixScore(unknown) = %v, want %v", err, impl.ErrUnknownPrefix)
	}
	if _, err := idx.PrefixMembers("10.9.0.0/24"); !errors.Is(err, impl.ErrUnknownPrefix) {
		t.Fatalf("PrefixMembers(unknown) = %v, want %v", err, impl.ErrUnknownPrefix)
	}
	if _, err := idx.BlockPrefix("10.9.0.0/24"); !errors.Is(err, impl.ErrUnknownPrefix) {
		t.Fatalf("BlockPrefix(unknown) = %v, want %v", err, impl.ErrUnknownPrefix)
	}
	if err := idx.UnblockPrefix("10.9.0.0/24"); !errors.Is(err, impl.ErrUnknownPrefix) {
		t.Fatalf("UnblockPrefix(unknown) = %v, want %v", err, impl.ErrUnknownPrefix)
	}
}

func TestSampleBudgetEvictsOldestAddress(t *testing.T) {
	cfg := reputationTestConfig()
	cfg.WindowSlots = 4
	cfg.SampleBudget = 12
	cfg.MaxAddresses = 100
	cfg.BlockScore = 100
	cfg.PrefixBlockScore = 200
	idx := impl.NewIpReputationIndex(cfg)

	for i := 1; i <= 3; i++ {
		address := fmt.Sprintf("10.0.0.%d", i)
		for j := 0; j < 4; j++ {
			mustReputationObserve(t, idx, impl.Observation{Address: address, Weight: 1, Tick: int64(i + j*10)})
		}
	}
	before := idx.Stats()
	if before.Addresses != 3 || before.Samples != 12 || before.Evictions != 0 {
		t.Fatalf("stats before eviction = %+v, want three addresses and twelve live samples", before)
	}

	decision := mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.4", Weight: 1, Tick: 34})
	if decision.Evicted != 1 || decision.Score != 1 || decision.Blocked {
		t.Fatalf("decision = %+v, want one eviction and a fresh allowed window", decision)
	}
	if _, ok := idx.Window("10.0.0.1"); ok {
		t.Fatalf("Window(10.0.0.1) is still tracked, want the oldest window evicted")
	}
	for i := 2; i <= 4; i++ {
		if view, ok := idx.Window(fmt.Sprintf("10.0.0.%d", i)); !ok || view.Samples != 4 || view.Score != 4 {
			t.Fatalf("Window(10.0.0.%d) = %+v/%v, want four live samples", i, view, ok)
		}
	}
	after := idx.Stats()
	if after.Addresses != 3 || after.Samples != 9 || after.Evictions != 1 || after.Observations != 13 {
		t.Fatalf("stats after eviction = %+v, want three addresses, nine samples and one eviction", after)
	}
}

func TestBatchObservationAppliesSampleBudget(t *testing.T) {
	cfg := reputationTestConfig()
	cfg.WindowSlots = 4
	cfg.SampleBudget = 8
	cfg.MaxAddresses = 100
	cfg.BlockScore = 100
	cfg.PrefixBlockScore = 200
	idx := impl.NewIpReputationIndex(cfg)

	firstBatch := []impl.Observation{
		{Address: "10.0.0.1", Weight: 1, Tick: 0},
		{Address: "10.0.0.1", Weight: 1, Tick: 10},
		{Address: "10.0.0.1", Weight: 1, Tick: 20},
		{Address: "10.0.0.1", Weight: 1, Tick: 30},
		{Address: "10.0.0.2", Weight: 1, Tick: 1},
		{Address: "10.0.0.2", Weight: 1, Tick: 11},
		{Address: "10.0.0.2", Weight: 1, Tick: 21},
		{Address: "10.0.0.2", Weight: 1, Tick: 31},
	}
	first, err := idx.ObserveBatch(firstBatch)
	if err != nil {
		t.Fatalf("ObserveBatch(first) failed: %v", err)
	}
	if first.Applied != 8 || first.Evicted != 0 || first.Blocked != 0 || first.Generation != 0 {
		t.Fatalf("first batch = %+v, want eight applied and nothing evicted", first)
	}

	secondBatch := []impl.Observation{
		{Address: "10.0.0.3", Weight: 1, Tick: 2},
		{Address: "10.0.0.3", Weight: 1, Tick: 12},
		{Address: "10.0.0.3", Weight: 1, Tick: 22},
		{Address: "10.0.0.3", Weight: 1, Tick: 32},
	}
	second, err := idx.ObserveBatch(secondBatch)
	if err != nil {
		t.Fatalf("ObserveBatch(second) failed: %v", err)
	}
	if second.Applied != 4 || second.Evicted != 1 || second.Blocked != 0 {
		t.Fatalf("second batch = %+v, want four applied and one window evicted", second)
	}
	if _, ok := idx.Window("10.0.0.1"); ok {
		t.Fatalf("Window(10.0.0.1) is still tracked, want the oldest window evicted")
	}
	for i := 2; i <= 3; i++ {
		if view, ok := idx.Window(fmt.Sprintf("10.0.0.%d", i)); !ok || view.Samples != 4 || view.Score != 4 {
			t.Fatalf("Window(10.0.0.%d) = %+v/%v, want four live samples", i, view, ok)
		}
	}
	stats := idx.Stats()
	if stats.Observations != 12 || stats.Evictions != 1 || stats.Addresses != 2 || stats.Samples != 8 {
		t.Fatalf("stats = %+v, want twelve observations, one eviction and eight live samples", stats)
	}
}

func TestSnapshotRestorePreservesWindowsAndGeneration(t *testing.T) {
	idx := impl.NewIpReputationIndex(reputationTestConfig())
	mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.1", Weight: 3, Tick: 5})
	mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.2", Weight: 4, Tick: 6})

	snapshot, err := idx.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	rotated, err := idx.Rotate()
	if err != nil {
		t.Fatalf("Rotate() failed: %v", err)
	}
	if rotated.Generation != 1 || rotated.Cleared != 0 {
		t.Fatalf("rotation = %+v, want generation 1 and no cleared block", rotated)
	}
	mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.1", Weight: 1, Tick: 15})

	if err := idx.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := idx.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want the snapshot generation 0", got)
	}
	for address, want := range map[string]int{"10.0.0.2": 4, "10.0.0.1": 3} {
		score, err := idx.Score(address)
		if err != nil || score != want {
			t.Fatalf("Score(%s) = %d/%v, want %d/nil", address, score, err, want)
		}
	}
	view, ok := idx.Window("10.0.0.1")
	if !ok || view.Samples != 1 || view.LastTick != 5 || view.Generation != 0 {
		t.Fatalf("restored window = %+v/%v, want one sample at tick 5 in generation 0", view, ok)
	}
	prefixDecision, err := idx.PrefixVerdictAt("10.0.0.0/24", 0)
	if err != nil || prefixDecision.Members != 2 || prefixDecision.Score != 7 || prefixDecision.Generation != 0 {
		t.Fatalf("PrefixVerdictAt(generation 0) = %+v/%v, want two members and score 7", prefixDecision, err)
	}
	if _, err := idx.PrefixVerdictAt("10.0.0.0/24", 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("PrefixVerdictAt(stale generation) = %v, want %v", err, impl.ErrStaleGeneration)
	}

	decision := mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.3", Weight: 2, Tick: 7})
	if decision.Score != 2 || decision.Generation != 0 {
		t.Fatalf("post-restore observation = %+v, want score 2 in generation 0", decision)
	}
	stats := idx.Stats()
	if stats.Observations != 3 || stats.Restores != 1 || stats.Addresses != 3 || stats.Samples != 3 {
		t.Fatalf("stats = %+v, want the restored count continued by one observation", stats)
	}

	if err := idx.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if score, err := idx.Score("10.0.0.1"); err != nil || score != 3 {
		t.Fatalf("Score(after broken restore) = %d/%v, want the previous state kept", score, err)
	}
}

func TestConcurrentDistinctAddressesCountOnce(t *testing.T) {
	cfg := reputationTestConfig()
	cfg.MaxAddresses = 100
	cfg.SampleBudget = 100
	cfg.BlockScore = 100
	cfg.PrefixBlockScore = 200
	idx := impl.NewIpReputationIndex(cfg)

	const workers = 32
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			address := fmt.Sprintf("10.2.0.%d", i+1)
			if _, err := idx.Observe(impl.Observation{Address: address, Weight: 1, Tick: 7}); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent observations failed: %v", failed, <-errs)
	}

	for i := 0; i < workers; i++ {
		view, ok := idx.Window(fmt.Sprintf("10.2.0.%d", i+1))
		if !ok || view.Samples != 1 || view.Score != 1 {
			t.Fatalf("Window(10.2.0.%d) = %+v/%v, want exactly one live sample", i+1, view, ok)
		}
	}
	stats := idx.Stats()
	if stats.Observations != workers || stats.Addresses != workers || stats.Samples != workers || stats.Evictions != 0 {
		t.Fatalf("stats = %+v, want one observation and one live sample per address", stats)
	}
}

func TestManualPrefixBlockClearedByRotation(t *testing.T) {
	cfg := reputationTestConfig()
	cfg.BlockScore = 100
	cfg.PrefixBlockScore = 100
	idx := impl.NewIpReputationIndex(cfg)

	mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.1", Weight: 1, Tick: 0})
	mustReputationObserve(t, idx, impl.Observation{Address: "10.0.0.2", Weight: 1, Tick: 0})

	blocked, err := idx.BlockPrefix("10.0.0.0/24")
	if err != nil {
		t.Fatalf("BlockPrefix() failed: %v", err)
	}
	if !blocked.Blocked || blocked.Members != 2 || blocked.Generation != 0 {
		t.Fatalf("BlockPrefix() = %+v, want a blocked prefix with two members", blocked)
	}
	verdict, err := idx.Verdict("10.0.0.1")
	if err != nil || !verdict.Blocked || verdict.Allowed {
		t.Fatalf("Verdict(blocked prefix) = %+v/%v, want blocked", verdict, err)
	}

	if err := idx.UnblockPrefix("10.0.0.0/24"); err != nil {
		t.Fatalf("UnblockPrefix() failed: %v", err)
	}
	verdict, err = idx.Verdict("10.0.0.1")
	if err != nil || verdict.Blocked || !verdict.Allowed {
		t.Fatalf("Verdict(unblocked prefix) = %+v/%v, want allowed", verdict, err)
	}

	if _, err := idx.BlockPrefix("10.0.0.0/24"); err != nil {
		t.Fatalf("BlockPrefix(second) failed: %v", err)
	}
	rotation, err := idx.Rotate()
	if err != nil {
		t.Fatalf("Rotate() failed: %v", err)
	}
	if rotation.Generation != 1 || rotation.Cleared != 1 {
		t.Fatalf("rotation = %+v, want generation 1 and one cleared block", rotation)
	}
	after, err := idx.PrefixVerdict("10.0.0.0/24")
	if err != nil || after.Blocked || after.Generation != 1 || after.Score != 2 {
		t.Fatalf("PrefixVerdict(after rotation) = %+v/%v, want allowed generation 1", after, err)
	}
	if _, err := idx.PrefixVerdictAt("10.0.0.0/24", 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("PrefixVerdictAt(old generation) = %v, want %v", err, impl.ErrStaleGeneration)
	}
	stats := idx.Stats()
	if stats.Rotations != 1 || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want one rotation in generation 1", stats)
	}
}

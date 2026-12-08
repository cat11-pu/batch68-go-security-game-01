package task

import (
	"bytes"
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-other-02"
)

func leaseConfig() impl.LeaseConfig {
	return impl.LeaseConfig{
		SlotsPerNode:  1,
		LeaseFrames:   10,
		GraceFrames:   5,
		MaxMigrations: 2,
		MaxNodes:      4,
		MaxSessions:   8,
		MaxPayload:    8,
	}
}

func newNode(id, region, gpu string, bitrates []int) impl.NodeSpec {
	return impl.NodeSpec{NodeID: id, Region: region, GPU: gpu, Bitrates: bitrates}
}

func newCluster() *impl.CloudSessionLease {
	return impl.NewCloudSessionLease(leaseConfig())
}

func mustNode(t *testing.T, l *impl.CloudSessionLease, spec impl.NodeSpec) {
	t.Helper()
	if err := l.RegisterNode(spec); err != nil {
		t.Fatalf("RegisterNode(%s) failed: %v", spec.NodeID, err)
	}
}

func setupTwoNodes(t *testing.T) *impl.CloudSessionLease {
	t.Helper()
	l := newCluster()
	mustNode(t, l, newNode("n1", "eu", "gpuA", []int{1000, 500}))
	mustNode(t, l, newNode("n2", "eu", "gpuA", []int{1000, 500}))
	return l
}

func sessionRequest(account string, priority int) impl.SessionRequest {
	return impl.SessionRequest{
		AccountID:  account,
		Region:     "eu",
		GPU:        "gpuA",
		Bitrate:    1000,
		Priority:   priority,
		SaveDigest: "save-" + account,
	}
}

func mustStart(t *testing.T, l *impl.CloudSessionLease, req impl.SessionRequest) impl.SessionInfo {
	t.Helper()
	info, err := l.StartSession(req)
	if err != nil {
		t.Fatalf("StartSession(%s) failed: %v", req.AccountID, err)
	}
	return info
}

func mustAdvance(t *testing.T, l *impl.CloudSessionLease, frame int64) {
	t.Helper()
	if err := l.AdvanceFrame(frame); err != nil {
		t.Fatalf("AdvanceFrame(%d) failed: %v", frame, err)
	}
}

func TestLeaseConfigValidation(t *testing.T) {
	base := leaseConfig()
	bad := []impl.LeaseConfig{base, base, base, base, base}
	bad[0].SlotsPerNode = 0
	bad[1].LeaseFrames = 0
	bad[2].GraceFrames = -1
	bad[3].MaxMigrations = 0
	bad[4].MaxPayload = 0
	for i, cfg := range bad {
		l := impl.NewCloudSessionLease(cfg)
		err := l.RegisterNode(newNode("n1", "eu", "gpuA", []int{1000}))
		if err == nil {
			_, err = l.StartSession(sessionRequest("a", 1))
		}
		if !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d config %+v error = %v, want ErrInvalidConfig", i, cfg, err)
		}
	}
}

func TestNodeRegistrationValidation(t *testing.T) {
	l := newCluster()
	bad := []impl.NodeSpec{
		newNode("", "eu", "gpuA", []int{1000}),
		newNode("n1", "", "gpuA", []int{1000}),
		newNode("n1", "eu", "", []int{1000}),
		newNode("n1", "eu", "gpuA", nil),
		newNode("n1", "eu", "gpuA", []int{500, 1000}),
	}
	for i, spec := range bad {
		if err := l.RegisterNode(spec); !errors.Is(err, impl.ErrBadNode) {
			t.Fatalf("case %d error = %v, want ErrBadNode", i, err)
		}
	}
	mustNode(t, l, newNode("n1", "eu", "gpuA", []int{1000}))
	if err := l.RegisterNode(newNode("n1", "eu", "gpuA", []int{1000})); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("duplicate error = %v, want ErrDuplicateNode", err)
	}
}

func TestStartPicksLowestLoadNode(t *testing.T) {
	l := setupTwoNodes(t)
	first := mustStart(t, l, sessionRequest("a", 1))
	if first.NodeID != "n1" {
		t.Fatalf("first node = %q, want n1", first.NodeID)
	}
	if first.State != impl.SessionRunning && first.State != impl.SessionAssigned {
		t.Fatalf("state = %q, want a live session", first.State)
	}
	second := mustStart(t, l, sessionRequest("b", 1))
	if second.NodeID != "n2" {
		t.Fatalf("second node = %q, want n2 after n1 filled", second.NodeID)
	}
	node, err := l.NodeState("n1")
	if err != nil {
		t.Fatalf("NodeState failed: %v", err)
	}
	if node.Used != 1 || node.Slots != 1 {
		t.Fatalf("node state = %+v, want one used slot of one", node)
	}
}

func TestSlotLeaseIsAtomic(t *testing.T) {
	l := newCluster()
	mustNode(t, l, newNode("n1", "eu", "gpuA", []int{1000}))
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := l.StartSession(sessionRequest([]string{"a", "b"}[index], 1))
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, impl.ErrNoCapacity) {
			t.Fatalf("concurrent error = %v, want ErrNoCapacity", err)
		}
	}
	if success != 1 {
		t.Fatalf("successes = %d, want exactly 1", success)
	}
}

func TestRenewExtendsLease(t *testing.T) {
	l := setupTwoNodes(t)
	info := mustStart(t, l, sessionRequest("a", 1))
	if info.ExpiryFrame != 10 {
		t.Fatalf("expiry = %d, want 10", info.ExpiryFrame)
	}
	mustAdvance(t, l, 5)
	if err := l.Renew(info.SessionID); err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	got, err := l.Session(info.SessionID)
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if got.ExpiryFrame != 15 {
		t.Fatalf("renewed expiry = %d, want 15", got.ExpiryFrame)
	}
	if got := l.Stats().Renewed; got != 1 {
		t.Fatalf("renewed = %d, want 1", got)
	}
}

func TestGraceThenReclaim(t *testing.T) {
	l := setupTwoNodes(t)
	info := mustStart(t, l, sessionRequest("a", 1))
	mustAdvance(t, l, 12)
	got, err := l.Session(info.SessionID)
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if got.State != impl.SessionGrace {
		t.Fatalf("state = %q, want %q", got.State, impl.SessionGrace)
	}
	if err := l.Renew(info.SessionID); err != nil {
		t.Fatalf("Renew inside grace failed: %v", err)
	}
	mustAdvance(t, l, 30)
	if err := l.Renew(info.SessionID); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("Renew after grace error = %v, want ErrLeaseExpired", err)
	}
	got, err = l.Session(info.SessionID)
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if got.State != impl.SessionTerminated {
		t.Fatalf("state = %q, want terminated", got.State)
	}
}

func TestStaleGenerationInputDiscarded(t *testing.T) {
	l := setupTwoNodes(t)
	info := mustStart(t, l, sessionRequest("a", 1))
	if err := l.Input(info.SessionID, 1, []byte{1, 2, 3}); err != nil {
		t.Fatalf("Input generation 1 failed: %v", err)
	}
	moved, err := l.Migrate(info.SessionID, "n2")
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if moved.Generation != 2 {
		t.Fatalf("generation = %d, want 2", moved.Generation)
	}
	if err := l.Input(info.SessionID, 1, []byte{4, 5, 6}); !errors.Is(err, impl.ErrStaleInput) {
		t.Fatalf("old generation error = %v, want ErrStaleInput", err)
	}
	got, err := l.Session(info.SessionID)
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if got.Generation != 2 {
		t.Fatalf("session = %+v, want generation 2", got)
	}
	if got := l.Stats().StaleInput; got != 1 {
		t.Fatalf("stale input count = %d, want 1", got)
	}
}

func TestPreemptMigratesVictimWithDigest(t *testing.T) {
	l := setupTwoNodes(t)
	victim := mustStart(t, l, sessionRequest("low", 1))
	if err := l.Input(victim.SessionID, 1, []byte{9}); err != nil {
		t.Fatalf("Input failed: %v", err)
	}
	high, err := l.Preempt(victim.SessionID, sessionRequest("high", 2))
	if err != nil {
		t.Fatalf("Preempt failed: %v", err)
	}
	if high.NodeID != "n1" || high.Priority != 2 {
		t.Fatalf("high session = %+v, want priority 2 on n1", high)
	}
	moved, err := l.Session(victim.SessionID)
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if moved.NodeID != "n2" || moved.Generation != 2 {
		t.Fatalf("victim = %+v, want migrated to n2 at generation 2", moved)
	}
	if moved.SaveDigest != victim.SaveDigest {
		t.Fatalf("digest = %q, want %q", moved.SaveDigest, victim.SaveDigest)
	}
	if got := l.Stats().Preempted; got != 1 {
		t.Fatalf("preempted = %d, want 1", got)
	}
}

func TestReserveFailureDoesNotFreeze(t *testing.T) {
	l := newCluster()
	mustNode(t, l, newNode("n1", "eu", "gpuA", []int{1000}))
	victim := mustStart(t, l, sessionRequest("low", 1))
	if err := l.Input(victim.SessionID, 1, []byte{7}); err != nil {
		t.Fatalf("Input failed: %v", err)
	}
	if _, err := l.Preempt(victim.SessionID, sessionRequest("high", 2)); !errors.Is(err, impl.ErrNoCapacity) {
		t.Fatalf("Preempt error = %v, want ErrNoCapacity", err)
	}
	got, err := l.Session(victim.SessionID)
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if got.State != impl.SessionRunning || got.Generation != 1 {
		t.Fatalf("victim = %+v, want running at generation 1", got)
	}
	if got.SaveDigest != victim.SaveDigest {
		t.Fatalf("victim digest = %q, want the untouched %q", got.SaveDigest, victim.SaveDigest)
	}
}

func TestMigrationBitrateFallbackAndLimit(t *testing.T) {
	l := newCluster()
	mustNode(t, l, newNode("n1", "eu", "gpuA", []int{1000, 500}))
	mustNode(t, l, newNode("n2", "eu", "gpuA", []int{500, 250}))
	info := mustStart(t, l, sessionRequest("a", 1))
	moved, err := l.Migrate(info.SessionID, "n2")
	if err != nil {
		t.Fatalf("Migrate to n2 failed: %v", err)
	}
	if moved.Bitrate != 500 {
		t.Fatalf("bitrate = %d, want the lower 500 fallback", moved.Bitrate)
	}
	if _, err := l.Migrate(info.SessionID, "n1"); err != nil {
		t.Fatalf("Migrate back to n1 failed: %v", err)
	}
	if _, err := l.Migrate(info.SessionID, "n2"); !errors.Is(err, impl.ErrMigrationLimit) {
		t.Fatalf("third Migrate error = %v, want ErrMigrationLimit", err)
	}
	got, err := l.Session(info.SessionID)
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if got.State != impl.SessionTerminated {
		t.Fatalf("state = %q, want terminated after the migration cap", got.State)
	}
}

func TestInputPayloadLimit(t *testing.T) {
	l := setupTwoNodes(t)
	info := mustStart(t, l, sessionRequest("a", 1))
	if err := l.Input(info.SessionID, 1, []byte{1, 2, 3}); err != nil {
		t.Fatalf("Input failed: %v", err)
	}
	if err := l.Input(info.SessionID, 1, bytes.Repeat([]byte{1}, 9)); !errors.Is(err, impl.ErrInputTooLarge) {
		t.Fatalf("oversized input error = %v, want ErrInputTooLarge", err)
	}
	got, err := l.Session(info.SessionID)
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if got.SaveDigest != info.SaveDigest {
		t.Fatalf("digest = %q, want the untouched %q", got.SaveDigest, info.SaveDigest)
	}
}

func TestSessionCapacity(t *testing.T) {
	cfg := leaseConfig()
	cfg.MaxSessions = 2
	l := impl.NewCloudSessionLease(cfg)
	mustNode(t, l, newNode("n1", "eu", "gpuA", []int{1000}))
	mustNode(t, l, newNode("n2", "eu", "gpuA", []int{1000}))
	mustStart(t, l, sessionRequest("a", 1))
	mustStart(t, l, sessionRequest("b", 1))
	if _, err := l.StartSession(sessionRequest("c", 1)); !errors.Is(err, impl.ErrNoCapacity) {
		t.Fatalf("third StartSession error = %v, want ErrNoCapacity", err)
	}
}

func TestFrameOrder(t *testing.T) {
	l := setupTwoNodes(t)
	mustAdvance(t, l, 5)
	if err := l.AdvanceFrame(5); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if err := l.AdvanceFrame(4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame error = %v, want ErrFrameOrder", err)
	}
	if err := l.AdvanceFrame(6); err != nil {
		t.Fatalf("AdvanceFrame(6) failed: %v", err)
	}
}

func TestLeaseSnapshotRestore(t *testing.T) {
	cfg := leaseConfig()
	first := impl.NewCloudSessionLease(cfg)
	if err := first.RegisterNode(newNode("n1", "eu", "gpuA", []int{1000})); err != nil {
		t.Fatalf("RegisterNode failed: %v", err)
	}
	if err := first.AdvanceFrame(4); err != nil {
		t.Fatalf("AdvanceFrame failed: %v", err)
	}
	info := mustStart(t, first, sessionRequest("a", 1))
	if err := first.Input(info.SessionID, 1, []byte{1, 2}); err != nil {
		t.Fatalf("Input failed: %v", err)
	}
	data, err := first.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewCloudSessionLease(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	want, err := first.Session(info.SessionID)
	if err != nil {
		t.Fatalf("first Session failed: %v", err)
	}
	got, err := restored.Session(info.SessionID)
	if err != nil {
		t.Fatalf("restored Session failed: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored session differs:\n%+v\n%+v", got, want)
	}
	if err := restored.Input(info.SessionID, 1, []byte{3}); err != nil {
		t.Fatalf("restored current generation input failed: %v", err)
	}
}

func TestLeaseRestoreRejectsMalformed(t *testing.T) {
	l := setupTwoNodes(t)
	info := mustStart(t, l, sessionRequest("a", 1))
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), bytes.Repeat([]byte{0xff}, 8)} {
		if err := l.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%d bytes) error = %v, want ErrBadSnapshot", len(payload), err)
		}
	}
	got, err := l.Session(info.SessionID)
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if got.SessionID != info.SessionID || got.Generation != 1 {
		t.Fatalf("session after bad restore = %+v, want the original", got)
	}
}

package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-fd-ready-dispatch"
)

func testDispatchConfig() impl.DispatchConfig {
	return impl.DispatchConfig{
		MaxSockets:       32,
		MaxShards:        4,
		MaxBallots:       8,
		MaxWordsPerRound: 8,
	}
}

func mustAttach(t *testing.T, p *impl.ReadyDispatchPlane, socketID string, shardID int) impl.Socket {
	t.Helper()
	socket, err := p.Attach(socketID, shardID)
	if err != nil {
		t.Fatalf("Attach(%q, %d) failed: %v", socketID, shardID, err)
	}
	return socket
}

func mustArm(t *testing.T, p *impl.ReadyDispatchPlane, socketID string, mask uint32) impl.Socket {
	t.Helper()
	socket, err := p.ArmInterest(socketID, mask)
	if err != nil {
		t.Fatalf("ArmInterest(%q, %d) failed: %v", socketID, mask, err)
	}
	return socket
}

func mustSignal(t *testing.T, p *impl.ReadyDispatchPlane, socketID string, mask uint32) impl.ReadyBit {
	t.Helper()
	bit, err := p.Signal(socketID, mask)
	if err != nil {
		t.Fatalf("Signal(%q, %d) failed: %v", socketID, mask, err)
	}
	return bit
}

func mustDisarm(t *testing.T, p *impl.ReadyDispatchPlane, socketID string) impl.Socket {
	t.Helper()
	socket, err := p.Disarm(socketID)
	if err != nil {
		t.Fatalf("Disarm(%q) failed: %v", socketID, err)
	}
	return socket
}

func mustDetach(t *testing.T, p *impl.ReadyDispatchPlane, socketID string) impl.Socket {
	t.Helper()
	socket, err := p.Detach(socketID)
	if err != nil {
		t.Fatalf("Detach(%q) failed: %v", socketID, err)
	}
	return socket
}

func mustHarvest(t *testing.T, p *impl.ReadyDispatchPlane, shardID int) impl.Ballot {
	t.Helper()
	ballot, err := p.Harvest(shardID)
	if err != nil {
		t.Fatalf("Harvest(%d) failed: %v", shardID, err)
	}
	return ballot
}

func TestNewPlaneStartsAtFirstEpoch(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	if got := p.Epoch(); got != 1 {
		t.Fatalf("Epoch() = %d, want 1 for a fresh plane", got)
	}
	if got := p.Limits(); got != testDispatchConfig() {
		t.Fatalf("Limits() = %+v, want %+v", got, testDispatchConfig())
	}
	if got := p.ShardCount(); got != 0 {
		t.Fatalf("ShardCount() = %d, want 0", got)
	}
	if socket, ok := p.SocketState("sock-1"); ok {
		t.Fatalf("SocketState(sock-1) = %+v/%v, want no socket", socket, ok)
	}
	if stats := p.Stats(); stats.Sockets != 0 || stats.Pending != 0 || stats.Ballots != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
}

func TestApplyLimitsReplacesBounds(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	next := impl.DispatchConfig{MaxSockets: 64, MaxShards: 8, MaxBallots: 16, MaxWordsPerRound: 16}
	if err := p.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := p.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	cases := []impl.DispatchConfig{
		{MaxSockets: 0, MaxShards: 4, MaxBallots: 8, MaxWordsPerRound: 8},
		{MaxSockets: 8, MaxShards: 0, MaxBallots: 8, MaxWordsPerRound: 8},
		{MaxSockets: 8, MaxShards: 4, MaxBallots: 0, MaxWordsPerRound: 8},
		{MaxSockets: 8, MaxShards: 4, MaxBallots: 8, MaxWordsPerRound: 0},
	}
	for i, cfg := range cases {
		if err := p.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := p.Limits(); got != testDispatchConfig() {
		t.Fatalf("Limits() = %+v, want the original bounds after rejected changes", got)
	}
}

func TestAttachRegistersSocket(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	socket := mustAttach(t, p, "sock-1", 1)
	if socket.SocketID != "sock-1" || socket.ShardID != 1 || socket.State != impl.SocketAttached {
		t.Fatalf("socket = %+v, want an attached socket on shard 1", socket)
	}
	if socket.Interest != 0 || socket.Epoch != 1 || socket.Generation != 1 {
		t.Fatalf("socket = %+v, want zero interest at the first epoch", socket)
	}
	got, ok := p.SocketState("sock-1")
	if !ok || got != socket {
		t.Fatalf("SocketState = %+v/%v, want %+v", got, ok, socket)
	}
	if interest := p.InterestOf("sock-1"); interest != 0 {
		t.Fatalf("InterestOf = %d, want 0", interest)
	}
	if got := p.ShardCount(); got != 1 {
		t.Fatalf("ShardCount = %d, want 1", got)
	}
	if stats := p.Stats(); stats.Sockets != 1 || stats.Shards != 1 {
		t.Fatalf("Stats() = %+v, want one socket on one shard", stats)
	}
}

func TestAttachRejectsDuplicateAndCapacity(t *testing.T) {
	cfg := testDispatchConfig()
	cfg.MaxSockets = 2
	cfg.MaxShards = 2
	p := impl.NewReadyDispatchPlane(cfg)
	mustAttach(t, p, "sock-1", 0)
	if _, err := p.Attach("sock-1", 0); !errors.Is(err, impl.ErrSocketExists) {
		t.Fatalf("duplicate socket error = %v, want ErrSocketExists", err)
	}
	mustAttach(t, p, "sock-2", 0)
	if _, err := p.Attach("sock-3", 0); !errors.Is(err, impl.ErrSocketCap) {
		t.Fatalf("over socket cap error = %v, want ErrSocketCap", err)
	}
	fresh := impl.NewReadyDispatchPlane(cfg)
	mustAttach(t, fresh, "sock-1", 0)
	if _, err := fresh.Attach("sock-2", 2); !errors.Is(err, impl.ErrShardCap) {
		t.Fatalf("shard out of range error = %v, want ErrShardCap", err)
	}
}

func TestArmInterestSetsMask(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 1)
	armed := mustArm(t, p, "sock-1", impl.InterestRead|impl.InterestWrite)
	if armed.State != impl.SocketArmed || armed.Interest != impl.InterestRead|impl.InterestWrite {
		t.Fatalf("armed socket = %+v, want read/write interest", armed)
	}
	if armed.Epoch != 2 {
		t.Fatalf("armed socket epoch = %d, want 2", armed.Epoch)
	}
	if got := p.InterestOf("sock-1"); got != impl.InterestRead|impl.InterestWrite {
		t.Fatalf("InterestOf = %d, want read/write", got)
	}
	if stats := p.Stats(); stats.Armed != 1 {
		t.Fatalf("Stats() = %+v, want one armed socket", stats)
	}
}

func TestArmInterestRejectsEmptyAndDuplicate(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 0)
	if _, err := p.ArmInterest("sock-1", 0); !errors.Is(err, impl.ErrEmptyInterest) {
		t.Fatalf("empty interest error = %v, want ErrEmptyInterest", err)
	}
	if _, err := p.ArmInterest("sock-1", impl.InterestRead|8); !errors.Is(err, impl.ErrInvalidInterest) {
		t.Fatalf("unknown interest error = %v, want ErrInvalidInterest", err)
	}
	mustArm(t, p, "sock-1", impl.InterestRead)
	if _, err := p.ArmInterest("sock-1", impl.InterestWrite); !errors.Is(err, impl.ErrAlreadyArmed) {
		t.Fatalf("duplicate arm error = %v, want ErrAlreadyArmed", err)
	}
	if got := p.InterestOf("sock-1"); got != impl.InterestRead {
		t.Fatalf("InterestOf = %d, want the original read mask", got)
	}
}

func TestSignalMergesReadiness(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 1)
	mustArm(t, p, "sock-1", impl.InterestRead|impl.InterestWrite)
	first := mustSignal(t, p, "sock-1", impl.InterestRead)
	second := mustSignal(t, p, "sock-1", impl.InterestWrite)
	if first.SocketID != "sock-1" || first.ShardID != 1 || first.Epoch != 2 {
		t.Fatalf("first bit = %+v, want the first-epoch readiness of sock-1", first)
	}
	if second.Mask != impl.InterestRead|impl.InterestWrite {
		t.Fatalf("second bit = %+v, want the merged read/write mask", second)
	}
	if got := p.PendingCount(1); got != 1 {
		t.Fatalf("PendingCount = %d, want one merged pending item", got)
	}
	if got := p.MergeCount(); got != 1 {
		t.Fatalf("MergeCount = %d, want 1", got)
	}
	socket, ok := p.SocketState("sock-1")
	if !ok || socket.State != impl.SocketSignaled {
		t.Fatalf("socket = %+v/%v, want the signaled state", socket, ok)
	}
}

func TestDisarmClearsInterestAndPending(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 1)
	mustArm(t, p, "sock-1", impl.InterestRead)
	mustSignal(t, p, "sock-1", impl.InterestRead)
	disarmed := mustDisarm(t, p, "sock-1")
	if disarmed.State != impl.SocketAttached || disarmed.Interest != 0 {
		t.Fatalf("disarmed socket = %+v, want an attached socket with no interest", disarmed)
	}
	if disarmed.Epoch != 3 {
		t.Fatalf("disarmed socket epoch = %d, want 3", disarmed.Epoch)
	}
	if got := p.PendingCount(1); got != 0 {
		t.Fatalf("PendingCount = %d, want the pending bit dropped", got)
	}
	if _, err := p.Signal("sock-1", impl.InterestRead); !errors.Is(err, impl.ErrNotArmed) {
		t.Fatalf("signal after disarm error = %v, want ErrNotArmed", err)
	}
}

func TestConcurrentDifferentSocketsSignal(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	const sockets = 6
	for i := 0; i < sockets; i++ {
		socketID := fmt.Sprintf("sock-%02d", i)
		mustAttach(t, p, socketID, i%2)
		mustArm(t, p, socketID, impl.InterestRead)
	}
	var wg sync.WaitGroup
	errs := make([]error, sockets)
	wg.Add(sockets)
	for i := 0; i < sockets; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = p.Signal(fmt.Sprintf("sock-%02d", i), impl.InterestRead)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("signal %d failed: %v", i, err)
		}
	}
	if got := p.PendingCount(0) + p.PendingCount(1); got != sockets {
		t.Fatalf("PendingCount total = %d, want %d", got, sockets)
	}
	if got := p.MergeCount(); got != 0 {
		t.Fatalf("MergeCount = %d, want no merges for distinct sockets", got)
	}
	for i := 0; i < sockets; i++ {
		socket, ok := p.SocketState(fmt.Sprintf("sock-%02d", i))
		if !ok || socket.State != impl.SocketSignaled {
			t.Fatalf("socket %d = %+v/%v, want it signaled", i, socket, ok)
		}
	}
}

func TestHarvestIssuesBallot(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 1)
	mustArm(t, p, "sock-1", impl.InterestRead)
	mustSignal(t, p, "sock-1", impl.InterestRead)
	mustAttach(t, p, "sock-2", 1)
	mustArm(t, p, "sock-2", impl.InterestWrite)
	mustSignal(t, p, "sock-2", impl.InterestWrite)
	ballot := mustHarvest(t, p, 1)
	if ballot.BallotID == "" || ballot.ShardID != 1 || ballot.State != impl.BallotIssued {
		t.Fatalf("ballot = %+v, want an issued ballot for shard 1", ballot)
	}
	if len(ballot.Items) != 2 || ballot.Scanned != 2 || ballot.Budget != 8 {
		t.Fatalf("ballot = %+v, want two scanned items within budget 8", ballot)
	}
	if got := p.PendingCount(1); got != 0 {
		t.Fatalf("PendingCount = %d, want pending bits moved into the ballot", got)
	}
	got, ok := p.BallotState(ballot.BallotID)
	if !ok || got.BallotID != ballot.BallotID || got.State != ballot.State || len(got.Items) != len(ballot.Items) {
		t.Fatalf("BallotState = %+v/%v, want ballot %+v", got, ok, ballot)
	}
	if stats := p.Stats(); stats.Ballots != 1 || stats.Rounds != 1 {
		t.Fatalf("Stats() = %+v, want one issued ballot", stats)
	}
}

func TestClaimDispatchesBallotOnce(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 1)
	mustArm(t, p, "sock-1", impl.InterestRead)
	mustSignal(t, p, "sock-1", impl.InterestRead)
	mustAttach(t, p, "sock-2", 1)
	mustArm(t, p, "sock-2", impl.InterestWrite)
	mustSignal(t, p, "sock-2", impl.InterestWrite)
	ballot := mustHarvest(t, p, 1)
	dispatches, err := p.Claim(ballot.BallotID)
	if err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	if len(dispatches) != 2 {
		t.Fatalf("dispatches = %v, want two entries", dispatches)
	}
	for _, dispatch := range dispatches {
		if dispatch.BallotID != ballot.BallotID || dispatch.Mask == 0 || dispatch.Epoch != 2 {
			t.Fatalf("dispatch = %+v, want a first-epoch result of the ballot", dispatch)
		}
	}
	if got := p.DispatchCount(); got != 2 {
		t.Fatalf("DispatchCount = %d, want 2", got)
	}
	claimed, ok := p.BallotState(ballot.BallotID)
	if !ok || claimed.State != impl.BallotClaimed {
		t.Fatalf("ballot = %+v/%v, want the claimed state", claimed, ok)
	}
	if _, err := p.Claim(ballot.BallotID); !errors.Is(err, impl.ErrBallotClaimed) {
		t.Fatalf("second claim error = %v, want ErrBallotClaimed", err)
	}
}

func TestHarvestEmptyAndBallotCap(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	if _, err := p.Harvest(0); !errors.Is(err, impl.ErrNoReady) {
		t.Fatalf("empty harvest error = %v, want ErrNoReady", err)
	}
	cfg := testDispatchConfig()
	cfg.MaxBallots = 1
	capped := impl.NewReadyDispatchPlane(cfg)
	mustAttach(t, capped, "sock-1", 0)
	mustArm(t, capped, "sock-1", impl.InterestRead)
	mustSignal(t, capped, "sock-1", impl.InterestRead)
	mustAttach(t, capped, "sock-2", 1)
	mustArm(t, capped, "sock-2", impl.InterestRead)
	mustSignal(t, capped, "sock-2", impl.InterestRead)
	mustHarvest(t, capped, 0)
	if _, err := capped.Harvest(1); !errors.Is(err, impl.ErrBallotCap) {
		t.Fatalf("over ballot cap error = %v, want ErrBallotCap", err)
	}
	if got := capped.PendingCount(1); got != 1 {
		t.Fatalf("PendingCount(1) = %d, want the ready bit to remain pending", got)
	}
}

func TestClaimRejectsStaleEpochAfterDisarm(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 1)
	mustArm(t, p, "sock-1", impl.InterestRead)
	mustSignal(t, p, "sock-1", impl.InterestRead)
	ballot := mustHarvest(t, p, 1)
	mustDisarm(t, p, "sock-1")
	if _, err := p.Claim(ballot.BallotID); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("claim after disarm error = %v, want ErrStaleEpoch", err)
	}
	if got, ok := p.BallotState(ballot.BallotID); !ok || got.State != impl.BallotIssued {
		t.Fatalf("ballot = %+v/%v, want it still issued after the stale claim", got, ok)
	}
	discarded, err := p.Discard(ballot.BallotID)
	if err != nil {
		t.Fatalf("Discard failed: %v", err)
	}
	if discarded.State != impl.BallotDiscarded {
		t.Fatalf("discarded ballot = %+v, want the discarded state", discarded)
	}
}

func TestDetachDiscardsPending(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 1)
	mustArm(t, p, "sock-1", impl.InterestRead)
	mustSignal(t, p, "sock-1", impl.InterestRead)
	detached := mustDetach(t, p, "sock-1")
	if detached.State != impl.SocketDetached {
		t.Fatalf("detached socket = %+v, want the detached state", detached)
	}
	if got := p.PendingCount(1); got != 0 {
		t.Fatalf("PendingCount = %d, want the pending bit dropped", got)
	}
	if _, err := p.Signal("sock-1", impl.InterestRead); !errors.Is(err, impl.ErrSocketDetached) {
		t.Fatalf("signal after detach error = %v, want ErrSocketDetached", err)
	}
	if stats := p.Stats(); stats.Detached != 1 {
		t.Fatalf("Stats() = %+v, want one detached socket", stats)
	}
}

func TestWordBudgetLimitsHarvest(t *testing.T) {
	cfg := testDispatchConfig()
	cfg.MaxWordsPerRound = 2
	p := impl.NewReadyDispatchPlane(cfg)
	for i := 0; i < 5; i++ {
		socketID := fmt.Sprintf("sock-%d", i)
		mustAttach(t, p, socketID, 0)
		mustArm(t, p, socketID, impl.InterestRead)
		mustSignal(t, p, socketID, impl.InterestRead)
	}
	first := mustHarvest(t, p, 0)
	if len(first.Items) != 2 || first.Scanned != 2 || first.Budget != 2 {
		t.Fatalf("first ballot = %+v, want two scanned items in budget 2", first)
	}
	if got := p.PendingCount(0); got != 3 {
		t.Fatalf("PendingCount = %d, want 3 remaining sockets", got)
	}
	second := mustHarvest(t, p, 0)
	if len(second.Items) != 2 {
		t.Fatalf("second ballot = %+v, want two more items", second)
	}
	third := mustHarvest(t, p, 0)
	if len(third.Items) != 1 {
		t.Fatalf("third ballot = %+v, want the last item", third)
	}
	if got := p.PendingCount(0); got != 0 {
		t.Fatalf("PendingCount = %d, want the shard drained", got)
	}
}

func TestFreezeAndLoadDispatchRoundTrip(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 1)
	mustArm(t, p, "sock-1", impl.InterestRead)
	mustAttach(t, p, "sock-2", 1)
	mustArm(t, p, "sock-2", impl.InterestWrite)
	mustSignal(t, p, "sock-2", impl.InterestWrite)
	mustAttach(t, p, "sock-3", 1)
	mustArm(t, p, "sock-3", impl.InterestRead)
	mustSignal(t, p, "sock-3", impl.InterestRead)
	ballot := mustHarvest(t, p, 1)
	data, err := p.FreezeDispatch()
	if err != nil {
		t.Fatalf("FreezeDispatch failed: %v", err)
	}
	restored := impl.NewReadyDispatchPlane(testDispatchConfig())
	if err := restored.LoadDispatch(data); err != nil {
		t.Fatalf("LoadDispatch failed: %v", err)
	}
	if got, want := restored.Epoch(), p.Epoch(); got != want {
		t.Fatalf("restored Epoch = %d, want %d", got, want)
	}
	if got, want := restored.Stats(), p.Stats(); got != want {
		t.Fatalf("restored Stats = %+v, want %+v", got, want)
	}
	armed, ok := restored.SocketState("sock-1")
	if !ok || armed.State != impl.SocketArmed || armed.Interest != impl.InterestRead {
		t.Fatalf("restored sock-1 = %+v/%v, want the armed read interest", armed, ok)
	}
	if got := restored.InterestOf("sock-2"); got != impl.InterestWrite {
		t.Fatalf("restored InterestOf(sock-2) = %d, want write", got)
	}
	restoredBallot, ok := restored.BallotState(ballot.BallotID)
	if !ok || restoredBallot.State != impl.BallotIssued || len(restoredBallot.Items) != 2 {
		t.Fatalf("restored ballot = %+v/%v, want the issued two-item ballot", restoredBallot, ok)
	}
	dispatches, err := restored.Claim(ballot.BallotID)
	if err != nil {
		t.Fatalf("Claim after load failed: %v", err)
	}
	if len(dispatches) != 2 {
		t.Fatalf("dispatches after load = %v, want two", dispatches)
	}
}

func TestLoadDispatchRejectsMalformed(t *testing.T) {
	p := impl.NewReadyDispatchPlane(testDispatchConfig())
	mustAttach(t, p, "sock-1", 1)
	mustArm(t, p, "sock-1", impl.InterestRead)
	mustSignal(t, p, "sock-1", impl.InterestRead)
	data, err := p.FreezeDispatch()
	if err != nil {
		t.Fatalf("FreezeDispatch failed: %v", err)
	}
	if err := p.LoadDispatch(nil); !errors.Is(err, impl.ErrBadDispatchState) {
		t.Fatalf("nil state error = %v, want ErrBadDispatchState", err)
	}
	if err := p.LoadDispatch(data[:len(data)/2]); !errors.Is(err, impl.ErrBadDispatchState) {
		t.Fatalf("truncated state error = %v, want ErrBadDispatchState", err)
	}
	if err := p.LoadDispatch([]byte("{not-a-dispatch-state")); !errors.Is(err, impl.ErrBadDispatchState) {
		t.Fatalf("garbage state error = %v, want ErrBadDispatchState", err)
	}
	socket, ok := p.SocketState("sock-1")
	if !ok || socket.State != impl.SocketSignaled {
		t.Fatalf("socket after rejected loads = %+v/%v, want the untouched signaled socket", socket, ok)
	}
	if got := p.PendingCount(1); got != 1 {
		t.Fatalf("PendingCount = %d, want the original pending bit", got)
	}
}

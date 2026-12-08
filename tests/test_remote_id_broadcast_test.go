package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-other-03"
)

func baseBroadcastConfig() impl.BroadcastConfig {
	return impl.BroadcastConfig{
		MaxDrones:        8,
		WindowSpan:       10,
		MaxMessages:      5,
		VerifyBudget:     100,
		FreshnessSeconds: 5,
		JumpLimit:        3,
		IsolationSeconds: 100,
	}
}

func newReceiver(cfg impl.BroadcastConfig) *impl.RemoteIdBroadcast {
	return impl.NewRemoteIdBroadcast(cfg)
}

func mustRegisterDrone(t *testing.T, g *impl.RemoteIdBroadcast, droneID, operatorID string, maxSpeed float64) {
	t.Helper()
	if err := g.RegisterDrone(droneID, operatorID, impl.DroneSpec{Model: "quad-x", MaxSpeedMPS: maxSpeed}); err != nil {
		t.Fatalf("RegisterDrone(%q) failed: %v", droneID, err)
	}
}

func broadcast(droneID, operatorID string, seq uint64, sentAt int64, lat, lon float64) impl.BroadcastMessage {
	return impl.BroadcastMessage{
		DroneID:        droneID,
		OperatorID:     operatorID,
		Seq:            seq,
		SentAt:         sentAt,
		Lat:            lat,
		Lon:            lon,
		SignatureValid: true,
		AnchorGen:      "anchor-1",
	}
}

func TestRegisterDroneValidation(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	if err := g.RegisterDrone("", "op-a", impl.DroneSpec{Model: "quad-x", MaxSpeedMPS: 20}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank drone error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterDrone("drone-1", "", impl.DroneSpec{Model: "quad-x", MaxSpeedMPS: 20}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank operator error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterDrone("drone-1", "op-a", impl.DroneSpec{Model: "", MaxSpeedMPS: 20}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank model error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterDrone("drone-1", "op-a", impl.DroneSpec{Model: "quad-x", MaxSpeedMPS: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero speed error = %v, want ErrInvalidRequest", err)
	}
}

func TestRegisterDroneDuplicateAndBudget(t *testing.T) {
	cfg := baseBroadcastConfig()
	cfg.MaxDrones = 1
	g := newReceiver(cfg)
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	if err := g.RegisterDrone("drone-1", "op-a", impl.DroneSpec{Model: "quad-x", MaxSpeedMPS: 20}); !errors.Is(err, impl.ErrDroneExists) {
		t.Fatalf("duplicate drone error = %v, want ErrDroneExists", err)
	}
	if err := g.RegisterDrone("drone-2", "op-a", impl.DroneSpec{Model: "quad-x", MaxSpeedMPS: 20}); !errors.Is(err, impl.ErrDroneBudget) {
		t.Fatalf("second drone error = %v, want ErrDroneBudget", err)
	}
}

func TestReceiveUnknownDrone(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	msg := broadcast("ghost", "op-a", 1, 1000, 0, 0)
	if _, err := g.Receive(msg, 1000); !errors.Is(err, impl.ErrDroneUnknown) {
		t.Fatalf("unknown drone error = %v, want ErrDroneUnknown", err)
	}
}

func TestReceiveOperatorMismatch(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	msg := broadcast("drone-1", "op-b", 1, 1000, 0, 0)
	if _, err := g.Receive(msg, 1000); !errors.Is(err, impl.ErrOperator) {
		t.Fatalf("operator mismatch error = %v, want ErrOperator", err)
	}
	if stats := g.Stats(); stats.OperatorDenied != 1 {
		t.Fatalf("operator denials = %d, want 1", stats.OperatorDenied)
	}
}

func TestReceiveSignatureInvalid(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	msg := broadcast("drone-1", "op-a", 1, 1000, 0, 0)
	msg.SignatureValid = false
	if _, err := g.Receive(msg, 1000); !errors.Is(err, impl.ErrSignature) {
		t.Fatalf("bad signature error = %v, want ErrSignature", err)
	}
	if stats := g.Stats(); stats.SignatureDenied != 1 {
		t.Fatalf("signature denials = %d, want 1", stats.SignatureDenied)
	}
}

func TestReceiveValidUpdatesState(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	verdict, err := g.Receive(broadcast("drone-1", "op-a", 1, 1000, 0, 0), 1000)
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if !verdict.Accepted || verdict.Jump || verdict.Isolated {
		t.Fatalf("verdict = %+v, want the first broadcast accepted", verdict)
	}
	state, ok := g.DroneState("drone-1")
	if !ok || state.LastSeq != 1 || state.LastAt != 1000 || state.Model != "quad-x" {
		t.Fatalf("drone state = %+v, %v, want a tracked first broadcast", state, ok)
	}
	if stats := g.Stats(); stats.Accepted != 1 || stats.Received != 1 {
		t.Fatalf("stats = %+v, want one received and one accepted message", stats)
	}
}

func TestReceiveAnchorGenerationMismatch(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	if err := g.SetTrustAnchor("anchor-2"); err != nil {
		t.Fatalf("SetTrustAnchor failed: %v", err)
	}
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	msg := broadcast("drone-1", "op-a", 1, 1000, 0, 0)
	msg.AnchorGen = "anchor-1"
	if _, err := g.Receive(msg, 1000); !errors.Is(err, impl.ErrSignature) {
		t.Fatalf("anchor generation mismatch error = %v, want ErrSignature", err)
	}
}

func TestReceiveSpeedJumpFlagged(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	if _, err := g.Receive(broadcast("drone-1", "op-a", 1, 1000, 0, 0), 1000); err != nil {
		t.Fatalf("base broadcast failed: %v", err)
	}
	verdict, err := g.Receive(broadcast("drone-1", "op-a", 2, 1001, 0.001, 0), 1001)
	if err != nil {
		t.Fatalf("jump broadcast failed: %v", err)
	}
	if verdict.Accepted || !verdict.Jump || verdict.Reason != "speed-jump" {
		t.Fatalf("jump verdict = %+v, want a speed jump rejection", verdict)
	}
	state, ok := g.DroneState("drone-1")
	if !ok || state.Jumps != 1 || state.LastSeq != 1 {
		t.Fatalf("drone state after jump = %+v, want one jump and the old position kept", state)
	}
	if stats := g.Stats(); stats.Jumps != 1 {
		t.Fatalf("jumps = %d, want 1", stats.Jumps)
	}
}

func TestRepeatedJumpsIsolateAndNotify(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	if _, err := g.Receive(broadcast("drone-1", "op-a", 1, 1000, 0, 0), 1000); err != nil {
		t.Fatalf("base broadcast failed: %v", err)
	}
	positions := []float64{0.01, 0.02, 0.03}
	var last impl.BroadcastVerdict
	for i, lat := range positions {
		verdict, err := g.Receive(broadcast("drone-1", "op-a", uint64(i+2), int64(1001+i), lat, 0), int64(1001+i))
		if err != nil {
			t.Fatalf("jump %d failed: %v", i+1, err)
		}
		last = verdict
	}
	if !last.Isolated || !last.Notified {
		t.Fatalf("last jump verdict = %+v, want the identity isolated and the registrar notified", last)
	}
	if notices := g.Notifications(); len(notices) != 1 || notices[0].Reason != "speed-jump" {
		t.Fatalf("notifications = %+v, want one speed jump notice", notices)
	}
	if _, err := g.Receive(broadcast("drone-1", "op-a", 9, 1010, 0, 0), 1010); !errors.Is(err, impl.ErrIsolated) {
		t.Fatalf("broadcast from isolated drone error = %v, want ErrIsolated", err)
	}
}

func TestReceiveIsolatedRejected(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	if err := g.IsolateDrone("drone-1", 1000); err != nil {
		t.Fatalf("IsolateDrone failed: %v", err)
	}
	if _, err := g.Receive(broadcast("drone-1", "op-a", 1, 1000, 0, 0), 1000); !errors.Is(err, impl.ErrIsolated) {
		t.Fatalf("broadcast after isolation error = %v, want ErrIsolated", err)
	}
	if notices := g.Notifications(); len(notices) != 1 {
		t.Fatalf("notifications = %d, want 1", len(notices))
	}
}

func TestReceiveRateLimited(t *testing.T) {
	cfg := baseBroadcastConfig()
	cfg.MaxMessages = 2
	g := newReceiver(cfg)
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	for i := 0; i < 2; i++ {
		msg := broadcast("drone-1", "op-a", uint64(i+1), int64(1000+i), float64(i)*0.0001, 0)
		if _, err := g.Receive(msg, 1000); err != nil {
			t.Fatalf("message %d failed: %v", i+1, err)
		}
	}
	msg := broadcast("drone-1", "op-a", 3, 1002, 0.0002, 0)
	if _, err := g.Receive(msg, 1002); !errors.Is(err, impl.ErrRateLimited) {
		t.Fatalf("rate limited error = %v, want ErrRateLimited", err)
	}
	if stats := g.Stats(); stats.RateLimited != 1 {
		t.Fatalf("rate limited count = %d, want 1", stats.RateLimited)
	}
}

func TestReceiveVerifyBudget(t *testing.T) {
	cfg := baseBroadcastConfig()
	cfg.VerifyBudget = 1
	g := newReceiver(cfg)
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	mustRegisterDrone(t, g, "drone-2", "op-b", 20)
	if _, err := g.Receive(broadcast("drone-1", "op-a", 1, 1000, 0, 0), 1000); err != nil {
		t.Fatalf("first broadcast failed: %v", err)
	}
	msg := broadcast("drone-2", "op-b", 1, 1000, 0, 0)
	msg.AnchorGen = "anchor-1"
	if _, err := g.Receive(msg, 1000); !errors.Is(err, impl.ErrVerifyBudget) {
		t.Fatalf("verify budget error = %v, want ErrVerifyBudget", err)
	}
	if stats := g.Stats(); stats.VerifyDenied != 1 {
		t.Fatalf("verify denials = %d, want 1", stats.VerifyDenied)
	}
}

func TestConcurrentDistinctDrones(t *testing.T) {
	cfg := baseBroadcastConfig()
	cfg.MaxDrones = 8
	g := newReceiver(cfg)
	for i := 0; i < 8; i++ {
		mustRegisterDrone(t, g, "drone-"+string(rune('a'+i)), "op-a", 20)
	}
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			id := "drone-" + string(rune('a'+slot))
			_, errs[slot] = g.Receive(broadcast(id, "op-a", 1, 1000, 0, 0), 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d error: %v", i, err)
		}
	}
	if stats := g.Stats(); stats.Accepted != 8 {
		t.Fatalf("accepted = %d, want 8", stats.Accepted)
	}
}

func TestSnapshotRestoreKeepsTracking(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	if err := g.SetTrustAnchor("anchor-2"); err != nil {
		t.Fatalf("SetTrustAnchor failed: %v", err)
	}
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	msg := broadcast("drone-1", "op-a", 1, 1000, 0, 0)
	msg.AnchorGen = "anchor-2"
	if _, err := g.Receive(msg, 1000); err != nil {
		t.Fatalf("broadcast failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newReceiver(baseBroadcastConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.TrustAnchor(); got != "anchor-2" {
		t.Fatalf("restored anchor = %q, want anchor-2", got)
	}
	state, ok := restored.DroneState("drone-1")
	if !ok || state.LastSeq != 1 || state.LastAt != 1000 {
		t.Fatalf("restored state = %+v, %v, want the tracked position", state, ok)
	}
	next := broadcast("drone-1", "op-a", 2, 1001, 0.0001, 0)
	next.AnchorGen = "anchor-2"
	verdict, err := restored.Receive(next, 1001)
	if err != nil {
		t.Fatalf("broadcast after restore failed: %v", err)
	}
	if !verdict.Accepted {
		t.Fatalf("verdict after restore = %+v, want it accepted", verdict)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newReceiver(baseBroadcastConfig())
	mustRegisterDrone(t, g, "drone-1", "op-a", 20)
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("broken-remote-id")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.DroneState("drone-1"); !ok {
		t.Fatal("drone lost after a rejected restore")
	}
}

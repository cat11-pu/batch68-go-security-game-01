package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-net-01"
)

func TestAcceptanceWrongfulAcceptsAreZero(t *testing.T) {
	t.Run("source drift", func(t *testing.T) {
		h := newHandshake(t, baseConfig())
		installKey(t, h, 1, 0, 1000)
		sourceA := src("192.0.2.10", 40000)
		sourceB := src("192.0.2.11", 40000)
		cookieA := mustCookie(t, h, sourceA, 100)
		h.SetUnderLoad(true)
		init := mustInit(t, h, 1, 1, sourceA, 100, &cookieA)

		if _, err := h.HandleInitiation(init, sourceB, 100); err == nil {
			t.Fatal("drifted source was accepted")
		}
		if h.SessionCount() != 0 {
			t.Fatalf("drifted source created sessions: %d", h.SessionCount())
		}
		if _, err := h.HandleInitiation(init, sourceA, 100); err != nil {
			t.Fatalf("same-source handshake rejected: %v", err)
		}
		if h.SessionCount() != 1 {
			t.Fatalf("session count = %d, want 1", h.SessionCount())
		}
	})

	t.Run("replay", func(t *testing.T) {
		h := newHandshake(t, baseConfig())
		installKey(t, h, 1, 0, 1000)
		source := src("192.0.2.10", 40000)
		first := mustInit(t, h, 1, 1, source, 100, nil)
		if _, err := h.HandleInitiation(first, source, 100); err != nil {
			t.Fatalf("first handshake: %v", err)
		}

		accepted := 1
		if _, err := h.HandleInitiation(first, source, 105); !errors.Is(err, impl.ErrReplay) {
			t.Fatalf("same sample replay err = %v, want ErrReplay", err)
		}
		equalTime := mustInit(t, h, 1, 2, source, 100, nil)
		if _, err := h.HandleInitiation(equalTime, source, 106); !errors.Is(err, impl.ErrReplay) {
			t.Fatalf("equal-timestamp replay err = %v, want ErrReplay", err)
		}
		if accepted != 1 || h.SessionCount() != 1 {
			t.Fatalf("replay produced accepts=%d sessions=%d", accepted, h.SessionCount())
		}
	})

	t.Run("retired previous key", func(t *testing.T) {
		cfg := baseConfig()
		cfg.ReplayWindow = 100
		cfg.PreviousKeyGrace = 20
		h := newHandshake(t, cfg)
		installKey(t, h, 1, 0, 1000)
		source := src("192.0.2.10", 40000)
		inGrace := mustInit(t, h, 1, 1, source, 100, nil)
		afterGrace := mustInit(t, h, 2, 2, source, 101, nil)

		installKey(t, h, 2, 0, 1000)
		if err := h.RotateKey(110); err != nil {
			t.Fatalf("rotate: %v", err)
		}
		if _, err := h.HandleInitiation(inGrace, source, 129); err != nil {
			t.Fatalf("previous key rejected inside grace: %v", err)
		}
		if _, err := h.HandleInitiation(afterGrace, source, 130); err == nil {
			t.Fatal("previous key accepted at grace boundary")
		}
		if h.SessionCount() != 1 {
			t.Fatalf("session count = %d, want 1", h.SessionCount())
		}
		if _, ok := h.KeyState(1); ok {
			t.Fatal("grace-expired key still present after boundary handling")
		}
		if ids := h.RetireKeys(130); len(ids) != 0 {
			t.Fatalf("already auto-retired ids = %v, want none", ids)
		}
	})
}

func TestAcceptanceConcurrentFingerprintBuildsOneSession(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxSessions = 16
	cfg.ResponseByteBudget = int64(impl.HandshakeResponseSize)
	cfg.BudgetWindow = 1
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)

	source := src("192.0.2.10", 40000)
	init := mustInit(t, h, 7, 77, source, 100, nil)
	const workers = 256
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			<-start
			_, errs[slot] = h.HandleInitiation(init, source, 100)
		}(i)
	}
	close(start)
	wg.Wait()

	successes, replays := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrReplay):
			replays++
		default:
			t.Fatalf("unexpected concurrent result: %v", err)
		}
	}
	if successes != 1 || replays != workers-1 {
		t.Fatalf("successes=%d replays=%d, want 1/%d", successes, replays, workers-1)
	}
	if h.SessionCount() != 1 {
		t.Fatalf("sessions = %d, want 1", h.SessionCount())
	}
	stats := h.Stats()
	if stats.BytesSent != int64(impl.HandshakeResponseSize) || stats.BytesSent > cfg.ResponseByteBudget {
		t.Fatalf("bytes sent = %d, budget = %d", stats.BytesSent, cfg.ResponseByteBudget)
	}
	if int64(impl.HandshakeResponseSize) > int64(cfg.AmplificationFactor)*int64(impl.HandshakeInitSize) {
		t.Fatal("response exceeds per-request amplification cap")
	}
}

func TestAcceptanceUnderLoadChallengesWithinBudget(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxSessions = 4
	cfg.ResponseByteBudget = 100
	cfg.BudgetWindow = 1
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)
	h.SetUnderLoad(true)

	source := src("192.0.2.10", 40000)
	init := mustInit(t, h, 1, 10, source, 100, nil)
	if _, err := h.HandleInitiation(init, source, 100); !errors.Is(err, impl.ErrCookieRequired) {
		t.Fatalf("missing cookie err = %v, want ErrCookieRequired", err)
	}
	if h.SessionCount() != 0 || h.Stats().BytesSent != 0 {
		t.Fatalf("challenge path built a session or sent bytes: sessions=%d bytes=%d", h.SessionCount(), h.Stats().BytesSent)
	}

	reply, err := h.CookieReplyFor(init, source, 100)
	if err != nil {
		t.Fatalf("first cookie reply: %v", err)
	}
	replies, rejected := 1, 0
	for i := 0; i < 8; i++ {
		if _, err := h.CookieReplyFor(init, source, 100); err == nil {
			replies++
		} else if errors.Is(err, impl.ErrAmplification) {
			rejected++
		} else {
			t.Fatalf("unexpected cookie reply err: %v", err)
		}
	}
	stats := h.Stats()
	if rejected == 0 || stats.BytesSent > cfg.ResponseByteBudget {
		t.Fatalf("replies=%d rejected=%d bytes=%d budget=%d", replies, rejected, stats.BytesSent, cfg.ResponseByteBudget)
	}
	if int64(stats.BytesSent) != int64(replies)*int64(impl.CookieReplySize) {
		t.Fatalf("cookie reply bytes = %d, want %d", stats.BytesSent, replies*impl.CookieReplySize)
	}

	cookie, err := h.AcceptCookieReply(reply, source, 100)
	if err != nil {
		t.Fatalf("accept cookie reply: %v", err)
	}
	init2 := mustInit(t, h, 1, 11, source, 101, &cookie)
	if _, err := h.HandleInitiation(init2, source, 101); err != nil {
		t.Fatalf("next-window handshake rejected: %v", err)
	}
	if h.SessionCount() != 1 {
		t.Fatalf("sessions = %d, want 1", h.SessionCount())
	}
}

func TestAcceptanceRestoreAllocatorSkipsOccupiedIndex(t *testing.T) {
	cfg := baseConfig()
	cfg.SessionTTL = 1000
	h1 := newHandshake(t, cfg)
	installKey(t, h1, 1, 0, 1000)
	source := src("192.0.2.10", 40000)
	init1 := mustInit(t, h1, 1, 1, source, 100, nil)
	first, err := h1.HandleInitiation(init1, source, 100)
	if err != nil {
		t.Fatalf("first session: %v", err)
	}
	mustCookie(t, h1, source, 100)
	snap := h1.Snapshot()

	h2 := newHandshake(t, cfg)
	installKey(t, h2, 1, 0, 1000)
	if err := h2.Restore(snap, 100); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if h2.SessionCount() != 1 {
		t.Fatalf("restored sessions = %d, want 1", h2.SessionCount())
	}
	if _, ok := h2.Session(first.LocalIndex); !ok {
		t.Fatalf("restored session %d missing", first.LocalIndex)
	}
	init2 := mustInit(t, h2, 2, 2, source, 100, nil)
	second, err := h2.HandleInitiation(init2, source, 100)
	if err != nil {
		t.Fatalf("second session: %v", err)
	}
	if second.LocalIndex == first.LocalIndex {
		t.Fatalf("allocator reused occupied index %d", first.LocalIndex)
	}
	if _, ok := h2.Session(second.LocalIndex); !ok {
		t.Fatalf("new session %d missing", second.LocalIndex)
	}

	snap.Keys[0].Material[0] ^= 0xff
	snap.Sessions[0].PeerID = 99
	live, ok := h2.KeyState(1)
	if !ok || live.Material == snap.Keys[0].Material {
		t.Fatal("restored state aliases caller snapshot")
	}
	if restored, _ := h2.Session(first.LocalIndex); restored.PeerID != 1 {
		t.Fatalf("restored session mutated through snapshot: %+v", restored)
	}
}

func TestAcceptanceSnapshotBoundaryRejections(t *testing.T) {
	cfg := baseConfig()
	cfg.SessionTTL = 100
	cfg.CookieTTL = 50
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)
	source := src("192.0.2.10", 40000)
	init := mustInit(t, h, 1, 1, source, 100, nil)
	if _, err := h.HandleInitiation(init, source, 100); err != nil {
		t.Fatalf("establish session: %v", err)
	}
	mustCookie(t, h, source, 100)
	before := h.Stats()
	snap := h.Snapshot()
	now := int64(120)

	futureSession := h.Snapshot()
	futureSession.Sessions[0].CreatedAt = now + 1
	if err := h.Restore(futureSession, now); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("future session restore err = %v, want ErrBadSnapshot", err)
	}
	if h.SessionCount() != 1 || h.Stats().HandshakesAccepted != before.HandshakesAccepted {
		t.Fatal("failed restore changed live state")
	}

	noKeysWithSession := h.Snapshot()
	noKeysWithSession.Keys = nil
	noKeysWithSession.CurrentKeyID = 0
	noKeysWithSession.PreviousKeyID = 0
	if err := h.Restore(noKeysWithSession, now); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("keyless session restore err = %v, want ErrBadSnapshot", err)
	}

	configChanged := h.Snapshot()
	configChanged.Config.MaxSessions++
	if err := h.Restore(configChanged, now); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("config change restore err = %v, want ErrBadSnapshot", err)
	}

	if err := h.Restore(snap, now); err != nil {
		t.Fatalf("valid restore: %v", err)
	}
	if h.SessionCount() != 1 || h.Stats().HandshakesAccepted != before.HandshakesAccepted {
		t.Fatal("valid restore did not preserve state")
	}
}

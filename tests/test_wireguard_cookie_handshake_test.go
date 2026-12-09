package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-net-01"
)

func baseConfig() impl.Config {
	return impl.Config{
		MaxCookies:          8,
		MaxSessions:         8,
		CookieTTL:           50,
		ReplayWindow:        100,
		PreviousKeyGrace:    20,
		SessionTTL:          100,
		AmplificationFactor: 3,
		ResponseByteBudget:  1 << 20,
		BudgetWindow:        1,
	}
}

func newHandshake(t *testing.T, cfg impl.Config) *impl.WireGuardCookieHandshake {
	t.Helper()
	h, err := impl.NewWireGuardCookieHandshake(cfg)
	if err != nil {
		t.Fatalf("new handshake: %v", err)
	}
	return h
}

func keyMaterial(id uint32) []byte {
	return bytes.Repeat([]byte{byte(id)}, impl.KeyMaterialSize)
}

func installKey(t *testing.T, h *impl.WireGuardCookieHandshake, id uint32, from, until int64) {
	t.Helper()
	if err := h.InstallKey(id, keyMaterial(id), from, until); err != nil {
		t.Fatalf("install key %d: %v", id, err)
	}
}

func src(ip string, port uint16) impl.SourceAddr {
	return impl.SourceAddr{IP: ip, Port: port}
}

func mustCookie(t *testing.T, h *impl.WireGuardCookieHandshake, source impl.SourceAddr, now int64) impl.Cookie {
	t.Helper()
	c, err := h.IssueCookie(source, now)
	if err != nil {
		t.Fatalf("issue cookie for %v: %v", source, err)
	}
	return c
}

func mustInit(t *testing.T, h *impl.WireGuardCookieHandshake, peerID, senderIndex uint32, source impl.SourceAddr, timestamp int64, cookie *impl.Cookie) impl.HandshakeInit {
	t.Helper()
	init, err := h.BuildInitiation(peerID, senderIndex, source, timestamp, cookie)
	if err != nil {
		t.Fatalf("build initiation peer=%d index=%d: %v", peerID, senderIndex, err)
	}
	return init
}

func TestConfigAndInputValidation(t *testing.T) {
	if _, err := impl.NewWireGuardCookieHandshake(impl.Config{}); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("zero config err = %v, want ErrBadConfig", err)
	}
	if _, err := impl.NewWireGuardCookieHandshake(impl.DefaultConfig()); err != nil {
		t.Fatalf("default config rejected: %v", err)
	}

	h := newHandshake(t, baseConfig())
	if err := h.InstallKey(0, keyMaterial(1), 0, 100); !errors.Is(err, impl.ErrBadKey) {
		t.Fatalf("zero key id err = %v, want ErrBadKey", err)
	}
	if err := h.InstallKey(1, make([]byte, impl.KeyMaterialSize-1), 0, 100); !errors.Is(err, impl.ErrBadKeyMaterial) {
		t.Fatalf("short material err = %v, want ErrBadKeyMaterial", err)
	}
	if err := h.InstallKey(2, keyMaterial(2), 50, 50); !errors.Is(err, impl.ErrBadValidity) {
		t.Fatalf("empty validity err = %v, want ErrBadValidity", err)
	}
	if _, err := h.IssueCookie(impl.SourceAddr{}, 10); !errors.Is(err, impl.ErrBadSource) {
		t.Fatalf("empty source err = %v, want ErrBadSource", err)
	}
	if _, err := h.IssueCookie(src("10.0.0.1", 1), 0); !errors.Is(err, impl.ErrBadTimestamp) {
		t.Fatalf("zero cookie time err = %v, want ErrBadTimestamp", err)
	}
	if _, err := h.BuildInitiation(0, 1, src("10.0.0.1", 1), 10, nil); !errors.Is(err, impl.ErrBadPeer) {
		t.Fatalf("zero peer err = %v, want ErrBadPeer", err)
	}
	if _, err := h.BuildInitiation(1, 0, src("10.0.0.1", 1), 10, nil); !errors.Is(err, impl.ErrBadIndex) {
		t.Fatalf("zero index err = %v, want ErrBadIndex", err)
	}
}

func TestInstallKeyPhasesAndLimits(t *testing.T) {
	h := newHandshake(t, baseConfig())
	installKey(t, h, 1, 0, 1000)

	st, ok := h.KeyState(1)
	if !ok {
		t.Fatal("key 1 not recorded")
	}
	if st.Phase != impl.KeyPhaseCurrent {
		t.Fatalf("key 1 phase = %d, want current", st.Phase)
	}
	if st.Material != [impl.KeyMaterialSize]byte(keyMaterial(1)) {
		t.Fatal("key material was not recorded")
	}
	if h.CurrentKeyID() != 1 {
		t.Fatalf("current key = %d, want 1", h.CurrentKeyID())
	}

	installKey(t, h, 2, 0, 1000)
	st, ok = h.KeyState(2)
	if !ok || st.Phase != impl.KeyPhasePending {
		t.Fatalf("key 2 state = %+v, ok=%v", st, ok)
	}
	if h.CurrentKeyID() != 1 {
		t.Fatal("pending key must not become current before rotation")
	}
	if err := h.InstallKey(1, keyMaterial(9), 0, 1000); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("duplicate key err = %v, want ErrDuplicateKey", err)
	}
	if err := h.InstallKey(3, keyMaterial(3), 0, 1000); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("third key err = %v, want ErrKeyLimit", err)
	}

	if err := h.RotateKey(10); err != nil {
		t.Fatalf("rotate key: %v", err)
	}
	if h.CurrentKeyID() != 2 || h.PreviousKeyID() != 1 {
		t.Fatalf("after rotation current=%d previous=%d", h.CurrentKeyID(), h.PreviousKeyID())
	}
	installKey(t, h, 3, 0, 1000)
	st, ok = h.KeyState(3)
	if !ok || st.Phase != impl.KeyPhasePending {
		t.Fatalf("key 3 state = %+v, ok=%v", st, ok)
	}
	if err := h.InstallKey(4, keyMaterial(4), 0, 1000); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("fourth key err = %v, want ErrKeyLimit", err)
	}
}

func TestRotateKeyGraceAndOldKeyRetirement(t *testing.T) {
	cfg := baseConfig()
	cfg.PreviousKeyGrace = 20
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)

	oldInit := mustInit(t, h, 1, 11, src("10.0.0.1", 4000), 100, nil)
	oldOtherPeer := mustInit(t, h, 2, 12, src("10.0.0.1", 4000), 101, nil)
	installKey(t, h, 2, 0, 1000)
	if err := h.RotateKey(110); err != nil {
		t.Fatalf("rotate to key 2: %v", err)
	}
	if h.CurrentKeyID() != 2 || h.PreviousKeyID() != 1 {
		t.Fatalf("rotation left current=%d previous=%d", h.CurrentKeyID(), h.PreviousKeyID())
	}

	resp, err := h.HandleInitiation(oldInit, src("10.0.0.1", 4000), 120)
	if err != nil {
		t.Fatalf("previous key must verify during grace: %v", err)
	}
	if _, ok := h.Session(resp.LocalIndex); !ok {
		t.Fatal("accepted initiation did not create a session")
	}

	installKey(t, h, 3, 0, 1000)
	if err := h.RotateKey(125); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("early rotation err = %v, want ErrKeyLimit", err)
	}

	ids := h.RetireKeys(131)
	if len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("retired ids = %v, want [1]", ids)
	}
	if _, ok := h.KeyState(1); ok {
		t.Fatal("retired key still recorded")
	}
	if h.PreviousKeyID() != 0 {
		t.Fatalf("previous key after retirement = %d, want 0", h.PreviousKeyID())
	}
	if err := h.RotateKey(131); err != nil {
		t.Fatalf("rotate to key 3 after retirement: %v", err)
	}
	if h.CurrentKeyID() != 3 || h.PreviousKeyID() != 2 {
		t.Fatalf("second rotation current=%d previous=%d", h.CurrentKeyID(), h.PreviousKeyID())
	}
	if _, err := h.HandleInitiation(oldOtherPeer, src("10.0.0.1", 4000), 132); !errors.Is(err, impl.ErrMACMismatch) {
		t.Fatalf("retired key accepted initiation: %v", err)
	}
}

func TestBuildInitiationMACCoverageAndDuplicateIndex(t *testing.T) {
	h := newHandshake(t, baseConfig())
	installKey(t, h, 1, 0, 1000)

	init1 := mustInit(t, h, 7, 42, src("10.0.0.1", 4000), 100, nil)
	if init1.MAC1 == ([16]byte{}) {
		t.Fatal("MAC1 must be populated")
	}
	if init1.Size() != impl.HandshakeInitSize {
		t.Fatalf("init size = %d, want %d", init1.Size(), impl.HandshakeInitSize)
	}
	if _, err := h.BuildInitiation(7, 42, src("10.0.0.1", 4000), 100, nil); !errors.Is(err, impl.ErrDuplicateIndex) {
		t.Fatalf("duplicate sender index err = %v, want ErrDuplicateIndex", err)
	}

	init2 := mustInit(t, h, 7, 43, src("10.0.0.1", 4000), 101, nil)
	if init1.MAC1 == init2.MAC1 {
		t.Fatal("MAC1 must cover the sender index and timestamp")
	}

	tampered := init2
	tampered.Ephemeral[0] ^= 0xff
	if _, err := h.HandleInitiation(tampered, src("10.0.0.1", 4000), 101); !errors.Is(err, impl.ErrMACMismatch) {
		t.Fatalf("tampered ephemeral err = %v, want ErrMACMismatch", err)
	}

	badMAC := init2
	badMAC.MAC1[0] ^= 0xff
	if _, err := h.HandleInitiation(badMAC, src("10.0.0.1", 4000), 101); !errors.Is(err, impl.ErrMACMismatch) {
		t.Fatalf("tampered MAC1 err = %v, want ErrMACMismatch", err)
	}

	if _, err := h.HandleInitiation(init2, src("10.0.0.1", 4000), 101); err != nil {
		t.Fatalf("valid initiation rejected: %v", err)
	}
}

func TestKeyValidityAndUnknownKey(t *testing.T) {
	h := newHandshake(t, baseConfig())
	installKey(t, h, 1, 100, 200)

	if _, err := h.BuildInitiation(1, 1, src("10.0.0.1", 4000), 50, nil); !errors.Is(err, impl.ErrKeyExpired) {
		t.Fatalf("not-yet-valid key err = %v, want ErrKeyExpired", err)
	}
	init := mustInit(t, h, 1, 2, src("10.0.0.1", 4000), 150, nil)
	if _, err := h.BuildInitiation(1, 3, src("10.0.0.1", 4000), 250, nil); !errors.Is(err, impl.ErrKeyExpired) {
		t.Fatalf("expired key build err = %v, want ErrKeyExpired", err)
	}
	if _, err := h.HandleInitiation(init, src("10.0.0.1", 4000), 250); !errors.Is(err, impl.ErrKeyExpired) {
		t.Fatalf("expired key handle err = %v, want ErrKeyExpired", err)
	}
	if _, err := h.HandleInitiation(init, src("10.0.0.1", 4000), 200); !errors.Is(err, impl.ErrKeyExpired) {
		t.Fatalf("exclusive validity end err = %v, want ErrKeyExpired", err)
	}

	empty := newHandshake(t, baseConfig())
	manual := impl.HandshakeInit{PeerID: 1, SenderIndex: 1, Timestamp: 150}
	if _, err := empty.HandleInitiation(manual, src("10.0.0.1", 4000), 150); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown key err = %v, want ErrKeyNotFound", err)
	}

	if _, err := h.HandleInitiation(init, src("10.0.0.1", 4000), 150); err != nil {
		t.Fatalf("valid window initiation rejected: %v", err)
	}
}

func TestReplayWindowRejectsDuplicatesAndStale(t *testing.T) {
	cfg := baseConfig()
	cfg.ReplayWindow = 50
	cfg.SessionTTL = 1000
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)

	source := src("10.0.0.1", 4000)
	first := mustInit(t, h, 1, 1, source, 100, nil)
	if _, err := h.HandleInitiation(first, source, 100); err != nil {
		t.Fatalf("first handshake: %v", err)
	}
	if _, err := h.HandleInitiation(first, source, 100); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("exact replay err = %v, want ErrReplay", err)
	}
	equalTime := mustInit(t, h, 1, 2, source, 100, nil)
	if _, err := h.HandleInitiation(equalTime, source, 100); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("equal timestamp err = %v, want ErrReplay", err)
	}
	older := mustInit(t, h, 1, 3, source, 99, nil)
	if _, err := h.HandleInitiation(older, source, 100); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("older timestamp err = %v, want ErrReplay", err)
	}

	newer := mustInit(t, h, 1, 4, source, 151, nil)
	if _, err := h.HandleInitiation(newer, source, 200); err != nil {
		t.Fatalf("newer timestamp inside window: %v", err)
	}
	stale := mustInit(t, h, 2, 5, source, 120, nil)
	if _, err := h.HandleInitiation(stale, source, 200); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("stale timestamp err = %v, want ErrReplay", err)
	}
	future := mustInit(t, h, 3, 6, source, 300, nil)
	if _, err := h.HandleInitiation(future, source, 200); !errors.Is(err, impl.ErrBadTimestamp) {
		t.Fatalf("future timestamp err = %v, want ErrBadTimestamp", err)
	}

	stats := h.Stats()
	if stats.HandshakesAccepted != 2 {
		t.Fatalf("accepted handshakes = %d, want 2", stats.HandshakesAccepted)
	}
	if stats.ReplaysRejected != 4 {
		t.Fatalf("rejected replays = %d, want 4", stats.ReplaysRejected)
	}
	if h.SessionCount() != 2 {
		t.Fatalf("session count = %d, want 2", h.SessionCount())
	}
}

func TestCookieBoundToSourceRejectsAddressDrift(t *testing.T) {
	h := newHandshake(t, baseConfig())
	installKey(t, h, 1, 0, 1000)

	sourceA := src("192.0.2.10", 40000)
	sourceB := src("192.0.2.11", 40000)
	cookieA := mustCookie(t, h, sourceA, 100)
	cookieB := mustCookie(t, h, sourceB, 100)
	if cookieA.Value == cookieB.Value {
		t.Fatal("cookies for different sources must differ")
	}

	h.SetUnderLoad(true)
	if !h.UnderLoad() {
		t.Fatal("under-load switch did not stick")
	}
	init := mustInit(t, h, 1, 1, sourceA, 110, &cookieA)
	if _, err := h.HandleInitiation(init, sourceB, 110); !errors.Is(err, impl.ErrCookieMismatch) {
		t.Fatalf("cookie used from another source err = %v, want ErrCookieMismatch", err)
	}
	if _, err := h.HandleInitiation(init, sourceA, 110); err != nil {
		t.Fatalf("cookie used from its own source: %v", err)
	}
	if _, err := h.BuildInitiation(1, 2, sourceA, 111, &cookieB); !errors.Is(err, impl.ErrCookieMismatch) {
		t.Fatalf("build with foreign-source cookie err = %v, want ErrCookieMismatch", err)
	}
	if h.SessionCount() != 1 {
		t.Fatalf("session count = %d, want 1", h.SessionCount())
	}
}

func TestCookieExpiryAndStrictLimit(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxCookies = 2
	cfg.CookieTTL = 10
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)

	sourceA := src("192.0.2.10", 40000)
	sourceB := src("192.0.2.11", 40000)
	sourceC := src("192.0.2.12", 40000)
	sourceD := src("192.0.2.13", 40000)
	cookieA := mustCookie(t, h, sourceA, 100)
	mustCookie(t, h, sourceB, 100)
	if got := h.Stats().CookiesActive; got != 2 {
		t.Fatalf("active cookies = %d, want 2", got)
	}
	again := mustCookie(t, h, sourceA, 101)
	if again.Value != cookieA.Value {
		t.Fatal("reissuing for the same source must not rotate the cookie")
	}
	if got := h.Stats().CookiesActive; got != 2 {
		t.Fatalf("active cookies after reuse = %d, want 2", got)
	}
	if _, err := h.IssueCookie(sourceC, 101); !errors.Is(err, impl.ErrCookieLimit) {
		t.Fatalf("cookie cap err = %v, want ErrCookieLimit", err)
	}

	if _, err := h.BuildInitiation(1, 1, sourceA, 109, &cookieA); err != nil {
		t.Fatalf("cookie before expiry rejected: %v", err)
	}
	if _, err := h.BuildInitiation(1, 2, sourceA, 110, &cookieA); !errors.Is(err, impl.ErrCookieExpired) {
		t.Fatalf("expired cookie err = %v, want ErrCookieExpired", err)
	}

	fresh := mustCookie(t, h, sourceA, 110)
	if fresh.Value == cookieA.Value {
		t.Fatal("expired cookie must be replaced with a new value")
	}
	if got := h.Stats().CookiesActive; got != 1 {
		t.Fatalf("active cookies after expiry cleanup = %d, want 1", got)
	}
	mustCookie(t, h, sourceC, 110)
	if _, err := h.IssueCookie(sourceD, 110); !errors.Is(err, impl.ErrCookieLimit) {
		t.Fatalf("cookie cap after refill err = %v, want ErrCookieLimit", err)
	}
}

func TestUnderLoadRequiresMAC2Cookie(t *testing.T) {
	h := newHandshake(t, baseConfig())
	installKey(t, h, 1, 0, 1000)
	h.SetUnderLoad(true)

	source := src("192.0.2.10", 40000)
	withoutCookie := mustInit(t, h, 1, 1, source, 100, nil)
	if _, err := h.HandleInitiation(withoutCookie, source, 100); !errors.Is(err, impl.ErrCookieRequired) {
		t.Fatalf("missing MAC2 err = %v, want ErrCookieRequired", err)
	}

	cookie := mustCookie(t, h, source, 100)
	withCookie := mustInit(t, h, 1, 2, source, 101, &cookie)
	if _, err := h.HandleInitiation(withCookie, source, 101); err != nil {
		t.Fatalf("valid MAC2 rejected: %v", err)
	}

	tampered := withCookie
	tampered.MAC2[0] ^= 0xff
	if _, err := h.HandleInitiation(tampered, source, 102); !errors.Is(err, impl.ErrCookieMismatch) {
		t.Fatalf("tampered MAC2 err = %v, want ErrCookieMismatch", err)
	}

	h.SetUnderLoad(false)
	withoutCookie2 := mustInit(t, h, 1, 3, source, 102, nil)
	if _, err := h.HandleInitiation(withoutCookie2, source, 102); err != nil {
		t.Fatalf("idle-state handshake without MAC2 rejected: %v", err)
	}
	if h.SessionCount() != 2 {
		t.Fatalf("session count = %d, want 2", h.SessionCount())
	}
	if got := h.Stats().CookieRejections; got < 2 {
		t.Fatalf("cookie rejections = %d, want at least 2", got)
	}
}

func TestCookieReplyRoundTripAndSingleUse(t *testing.T) {
	cfg := baseConfig()
	cfg.CookieTTL = 50
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)
	h.SetUnderLoad(true)

	sourceA := src("192.0.2.10", 40000)
	sourceB := src("192.0.2.11", 40000)
	init := mustInit(t, h, 1, 10, sourceA, 100, nil)
	if _, err := h.HandleInitiation(init, sourceA, 100); !errors.Is(err, impl.ErrCookieRequired) {
		t.Fatalf("cookie challenge err = %v, want ErrCookieRequired", err)
	}

	reply, err := h.CookieReplyFor(init, sourceA, 100)
	if err != nil {
		t.Fatalf("cookie reply: %v", err)
	}
	if reply.ReceiverIndex != init.SenderIndex {
		t.Fatalf("cookie reply receiver = %d, want %d", reply.ReceiverIndex, init.SenderIndex)
	}
	if reply.Size() != impl.CookieReplySize {
		t.Fatalf("cookie reply size = %d, want %d", reply.Size(), impl.CookieReplySize)
	}
	if reply.Ciphertext == ([impl.CookieValueSize + 16]byte{}) {
		t.Fatal("cookie reply ciphertext must be populated")
	}

	cookie, err := h.AcceptCookieReply(reply, sourceA, 100)
	if err != nil {
		t.Fatalf("accept cookie reply: %v", err)
	}
	if cookie.Source != sourceA || cookie.Value == ([impl.CookieValueSize]byte{}) {
		t.Fatalf("accepted cookie = %+v", cookie)
	}
	if _, err := h.AcceptCookieReply(reply, sourceA, 100); !errors.Is(err, impl.ErrUnknownInitiation) {
		t.Fatalf("second accept err = %v, want ErrUnknownInitiation", err)
	}

	init2 := mustInit(t, h, 1, 11, sourceA, 101, nil)
	reply2, err := h.CookieReplyFor(init2, sourceA, 101)
	if err != nil {
		t.Fatalf("second cookie reply: %v", err)
	}
	if _, err := h.AcceptCookieReply(reply2, sourceB, 101); !errors.Is(err, impl.ErrCookieMismatch) {
		t.Fatalf("foreign-source reply err = %v, want ErrCookieMismatch", err)
	}

	init3 := mustInit(t, h, 1, 12, sourceA, 102, &cookie)
	if _, err := h.HandleInitiation(init3, sourceA, 102); err != nil {
		t.Fatalf("challenged handshake rejected: %v", err)
	}
	if got := h.Stats().CookieReplies; got != 2 {
		t.Fatalf("cookie replies = %d, want 2", got)
	}
}

func TestConcurrentHandshakesLinearize(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxSessions = 4
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)

	source := src("192.0.2.10", 40000)
	init := mustInit(t, h, 1, 1, source, 100, nil)

	const workers = 32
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
	if successes != 1 {
		t.Fatalf("concurrent successes = %d, want 1", successes)
	}
	if replays != workers-1 {
		t.Fatalf("concurrent replays = %d, want %d", replays, workers-1)
	}
	if h.SessionCount() != 1 {
		t.Fatalf("session count = %d, want 1", h.SessionCount())
	}
	stats := h.Stats()
	if stats.HandshakesAccepted != 1 || stats.ReplaysRejected != workers-1 {
		t.Fatalf("concurrent stats = %+v", stats)
	}
}

func TestSessionCapAndRetirement(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxSessions = 1
	cfg.SessionTTL = 20
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)

	source := src("192.0.2.10", 40000)
	first := mustInit(t, h, 1, 1, source, 100, nil)
	resp, err := h.HandleInitiation(first, source, 100)
	if err != nil {
		t.Fatalf("first session: %v", err)
	}
	session, ok := h.Session(resp.LocalIndex)
	if !ok {
		t.Fatal("first session not recorded")
	}
	if session.PeerID != 1 || session.ExpiresAt != 120 {
		t.Fatalf("session = %+v", session)
	}

	second := mustInit(t, h, 2, 2, source, 101, nil)
	if _, err := h.HandleInitiation(second, source, 101); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("session cap err = %v, want ErrSessionLimit", err)
	}
	if h.SessionCount() != 1 {
		t.Fatalf("session count = %d, want 1", h.SessionCount())
	}

	ids := h.RetireSessions(120)
	if len(ids) != 1 || ids[0] != resp.LocalIndex {
		t.Fatalf("retired session ids = %v, want [%d]", ids, resp.LocalIndex)
	}
	if h.SessionCount() != 0 {
		t.Fatalf("session count after retirement = %d, want 0", h.SessionCount())
	}
	if _, ok := h.Session(resp.LocalIndex); ok {
		t.Fatal("retired session still readable")
	}

	if _, err := h.HandleInitiation(second, source, 120); err != nil {
		t.Fatalf("second session after retirement: %v", err)
	}
	if h.SessionCount() != 1 {
		t.Fatalf("session count after reuse = %d, want 1", h.SessionCount())
	}
}

func TestAmplificationBudgetExhaustion(t *testing.T) {
	cfg := baseConfig()
	cfg.ResponseByteBudget = int64(impl.HandshakeResponseSize) + 8
	cfg.BudgetWindow = 10
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)

	source := src("192.0.2.10", 40000)
	first := mustInit(t, h, 1, 1, source, 100, nil)
	resp, err := h.HandleInitiation(first, source, 100)
	if err != nil {
		t.Fatalf("first response: %v", err)
	}
	if resp.Size() != impl.HandshakeResponseSize {
		t.Fatalf("response size = %d, want %d", resp.Size(), impl.HandshakeResponseSize)
	}

	second := mustInit(t, h, 2, 2, source, 101, nil)
	if _, err := h.HandleInitiation(second, source, 101); !errors.Is(err, impl.ErrAmplification) {
		t.Fatalf("budget exhaustion err = %v, want ErrAmplification", err)
	}
	if h.SessionCount() != 1 {
		t.Fatalf("session count after budget rejection = %d, want 1", h.SessionCount())
	}
	if got := h.Stats().BudgetExhausted; got != 1 {
		t.Fatalf("budget exhaustion count = %d, want 1", got)
	}

	if _, err := h.HandleInitiation(second, source, 110); err != nil {
		t.Fatalf("response after budget refill: %v", err)
	}
	if h.SessionCount() != 2 {
		t.Fatalf("session count after refill = %d, want 2", h.SessionCount())
	}
	if got := h.Stats().BytesSent; got != 2*int64(impl.HandshakeResponseSize) {
		t.Fatalf("sent bytes = %d, want %d", got, 2*int64(impl.HandshakeResponseSize))
	}
}

func TestSnapshotIsDeepCopy(t *testing.T) {
	cfg := baseConfig()
	cfg.SessionTTL = 100
	cfg.CookieTTL = 50
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)

	source := src("192.0.2.10", 40000)
	init := mustInit(t, h, 1, 1, source, 100, nil)
	resp, err := h.HandleInitiation(init, source, 100)
	if err != nil {
		t.Fatalf("establish session: %v", err)
	}
	original, ok := h.Session(resp.LocalIndex)
	if !ok {
		t.Fatal("session not recorded")
	}
	mustCookie(t, h, source, 100)

	snap := h.Snapshot()
	if snap.Version != impl.SnapshotVersion {
		t.Fatalf("snapshot version = %d, want %d", snap.Version, impl.SnapshotVersion)
	}
	if snap.CurrentKeyID != 1 || len(snap.Keys) != 1 || len(snap.Sessions) != 1 || len(snap.Cookies) != 1 {
		t.Fatalf("snapshot shape = %+v", snap)
	}

	installKey(t, h, 2, 0, 1000)
	if err := h.RotateKey(110); err != nil {
		t.Fatalf("live rotation: %v", err)
	}
	if ids := h.RetireSessions(210); len(ids) != 1 {
		t.Fatalf("live retirement ids = %v, want one", ids)
	}
	mustCookie(t, h, src("192.0.2.11", 40000), 110)
	if h.SessionCount() != 0 {
		t.Fatalf("live session count = %d, want 0", h.SessionCount())
	}
	if snap.CurrentKeyID != 1 || len(snap.Keys) != 1 || len(snap.Sessions) != 1 || len(snap.Cookies) != 1 {
		t.Fatalf("snapshot mutated with live state: %+v", snap)
	}

	liveSnap := h.Snapshot()
	keyID := liveSnap.Keys[0].ID
	before, ok := h.KeyState(keyID)
	if !ok {
		t.Fatalf("live key %d missing", keyID)
	}
	liveSnap.Keys[0].Material[0] ^= 0xff
	after, ok := h.KeyState(keyID)
	if !ok {
		t.Fatalf("live key %d missing after snapshot edit", keyID)
	}
	if before.Material != after.Material {
		t.Fatal("editing a snapshot mutated live key material")
	}

	if err := h.Restore(snap, 100); err != nil {
		t.Fatalf("restore snapshot: %v", err)
	}
	if h.CurrentKeyID() != 1 || h.PreviousKeyID() != 0 {
		t.Fatalf("restored current=%d previous=%d", h.CurrentKeyID(), h.PreviousKeyID())
	}
	if h.SessionCount() != 1 {
		t.Fatalf("restored session count = %d, want 1", h.SessionCount())
	}
	restored, ok := h.Session(resp.LocalIndex)
	if !ok {
		t.Fatal("restored session missing")
	}
	if restored.SendKey != original.SendKey || restored.PeerID != original.PeerID {
		t.Fatalf("restored session = %+v, want %+v", restored, original)
	}
	if got := h.Stats().CookiesActive; got != 1 {
		t.Fatalf("restored active cookies = %d, want 1", got)
	}
}

func TestRestoreRejectsInvalidSnapshotWithoutStateChange(t *testing.T) {
	cfg := baseConfig()
	cfg.SessionTTL = 100
	cfg.CookieTTL = 50
	cfg.PreviousKeyGrace = 20
	h := newHandshake(t, cfg)
	installKey(t, h, 1, 0, 1000)

	source := src("192.0.2.10", 40000)
	init := mustInit(t, h, 1, 1, source, 100, nil)
	if _, err := h.HandleInitiation(init, source, 100); err != nil {
		t.Fatalf("establish session: %v", err)
	}
	installKey(t, h, 2, 0, 1000)
	if err := h.RotateKey(110); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	mustCookie(t, h, source, 110)

	now := int64(120)
	before := h.Stats()
	checkUnchanged := func(label string) {
		t.Helper()
		if h.CurrentKeyID() != 2 || h.PreviousKeyID() != 1 {
			t.Fatalf("%s: keys changed to current=%d previous=%d", label, h.CurrentKeyID(), h.PreviousKeyID())
		}
		if h.SessionCount() != 1 {
			t.Fatalf("%s: session count = %d, want 1", label, h.SessionCount())
		}
		if got := h.Stats().CookiesActive; got != 1 {
			t.Fatalf("%s: active cookies = %d, want 1", label, got)
		}
		if st, ok := h.KeyState(1); !ok || st.Phase != impl.KeyPhasePrevious {
			t.Fatalf("%s: key 1 state = %+v, ok=%v", label, st, ok)
		}
		if got := h.Stats().HandshakesAccepted; got != before.HandshakesAccepted {
			t.Fatalf("%s: accepted counter = %d, want %d", label, got, before.HandshakesAccepted)
		}
	}

	badVersion := h.Snapshot()
	badVersion.Version++
	if err := h.Restore(badVersion, now); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad version err = %v, want ErrBadSnapshot", err)
	}
	checkUnchanged("bad version")

	badDuplicate := h.Snapshot()
	badDuplicate.Sessions = append(badDuplicate.Sessions, badDuplicate.Sessions[0])
	if err := h.Restore(badDuplicate, now); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("duplicate session err = %v, want ErrBadSnapshot", err)
	}
	checkUnchanged("duplicate session")

	badCurrent := h.Snapshot()
	badCurrent.CurrentKeyID = 999
	if err := h.Restore(badCurrent, now); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("missing current key err = %v, want ErrBadSnapshot", err)
	}
	checkUnchanged("missing current key")

	badCookie := h.Snapshot()
	badCookie.Cookies = append(badCookie.Cookies, impl.Cookie{
		Source:    src("192.0.2.12", 40000),
		IssuedAt:  now - 10,
		ExpiresAt: now - 1,
	})
	if err := h.Restore(badCookie, now); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("expired cookie err = %v, want ErrBadSnapshot", err)
	}
	checkUnchanged("expired cookie")

	badSession := h.Snapshot()
	badSession.Sessions[0].ExpiresAt = now - 1
	if err := h.Restore(badSession, now); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("expired session err = %v, want ErrBadSnapshot", err)
	}
	checkUnchanged("expired session")

	valid := h.Snapshot()
	if err := h.Restore(valid, now); err != nil {
		t.Fatalf("valid snapshot rejected: %v", err)
	}
	checkUnchanged("valid restore")
}

package task

import (
	"bytes"
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-net-14"
)

func testMacConfig() impl.MacConfig {
	return impl.MacConfig{
		FudgeSeconds:    30,
		MaxFudgeSeconds: 60,
		MinMacLength:    8,
		MaxMacLength:    16,
		ReplayCacheSize: 16,
		MaxChainLength:  8,
	}
}

func registerTestKey(t *testing.T, m *impl.TsigMacWindow, name, algorithm string) {
	t.Helper()
	rec := impl.KeyRecord{
		Name:         name,
		Algorithm:    algorithm,
		Secret:       []byte("shared-secret-material"),
		MinMacLength: 10,
		MaxMacLength: 16,
	}
	if err := m.RegisterKey(rec); err != nil {
		t.Fatalf("RegisterKey(%s/%s) failed: %v", name, algorithm, err)
	}
}

func signTestMessage(t *testing.T, m *impl.TsigMacWindow, tick int64, id uint16) impl.SignedMessage {
	t.Helper()
	msg := impl.SignedMessage{Raw: []byte("update record alpha"), KeyName: "primary", OriginalID: id}
	signed, err := m.Sign(msg, tick)
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	return signed
}

func TestRegisterKeyRecordsPolicy(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	if _, ok := m.KeyInfo("primary"); ok {
		t.Fatal("fresh verifier reports a registered key")
	}
	registerTestKey(t, m, "primary", "hmac-sha256")
	rec, ok := m.KeyInfo("primary")
	if !ok || rec.Algorithm != "hmac-sha256" || rec.MinMacLength != 10 {
		t.Fatalf("key record = %+v/%v, want the registered policy", rec, ok)
	}
	duplicate := impl.KeyRecord{Name: "primary", Algorithm: "hmac-sha256", Secret: []byte("other"), MinMacLength: 10, MaxMacLength: 16}
	if err := m.RegisterKey(duplicate); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("duplicate key error = %v, want ErrDuplicateKey", err)
	}
}

func TestRegisterKeyValidatesPolicy(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	empty := impl.KeyRecord{Name: "primary", Algorithm: "hmac-sha256", MinMacLength: 10, MaxMacLength: 16}
	if err := m.RegisterKey(empty); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("empty secret error = %v, want ErrInvalidKey", err)
	}
	low := impl.KeyRecord{Name: "primary", Algorithm: "hmac-sha256", Secret: []byte("secret"), MinMacLength: 4, MaxMacLength: 16}
	if err := m.RegisterKey(low); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("low truncation error = %v, want ErrInvalidKey", err)
	}
	high := impl.KeyRecord{Name: "primary", Algorithm: "hmac-sha256", Secret: []byte("secret"), MinMacLength: 10, MaxMacLength: 64}
	if err := m.RegisterKey(high); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("high truncation error = %v, want ErrInvalidKey", err)
	}
}

func TestSignAndVerifyAcceptsRequest(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	signed := signTestMessage(t, m, 100, 1)
	if signed.Algorithm != "hmac-sha256" || signed.SignTime != 100 || signed.KeyName != "primary" {
		t.Fatalf("signed message = %+v, want algorithm and signing time filled", signed)
	}
	if len(signed.Mac) != 10 {
		t.Fatalf("mac length = %d, want the key minimum 10", len(signed.Mac))
	}
	outcome, err := m.Verify(signed, 105)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !outcome.OK || outcome.Code != impl.CodeNoError || outcome.ServerTime != 105 {
		t.Fatalf("outcome = %+v, want a successful verdict at server time 105", outcome)
	}
	if stats := m.Stats(); stats.Verified != 1 || stats.Requests != 1 {
		t.Fatalf("stats = %+v, want one verified request", stats)
	}
}

func TestVerifyUnknownKey(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	signed := signTestMessage(t, m, 100, 1)
	signed.KeyName = "missing"
	outcome, err := m.Verify(signed, 105)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if outcome.OK || outcome.Code != impl.CodeKeyError {
		t.Fatalf("outcome = %+v, want a key error", outcome)
	}
	if stats := m.Stats(); stats.UnknownKeys != 1 {
		t.Fatalf("unknown key counter = %d, want 1", stats.UnknownKeys)
	}
}

func TestVerifyTamperedMessage(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	signed := signTestMessage(t, m, 100, 1)
	signed.Raw = append([]byte(nil), signed.Raw...)
	signed.Raw[0] ^= 0x20
	outcome, err := m.Verify(signed, 105)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if outcome.OK || outcome.Code != impl.CodeMacError {
		t.Fatalf("outcome = %+v, want a digest error", outcome)
	}
	if stats := m.Stats(); stats.MacErrors != 1 {
		t.Fatalf("digest error counter = %d, want 1", stats.MacErrors)
	}
}

func TestExecuteAppliesSignedRequest(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	signed := signTestMessage(t, m, 100, 1)
	outcome, err := m.Execute(signed, 105)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !outcome.OK || outcome.Code != impl.CodeNoError {
		t.Fatalf("outcome = %+v, want an applied request", outcome)
	}
	if m.Applied() != 1 {
		t.Fatalf("applied = %d, want 1", m.Applied())
	}
	if len(outcome.Reply.Mac) == 0 || outcome.Reply.Code != impl.CodeNoError {
		t.Fatalf("reply = %+v, want a signed success reply", outcome.Reply)
	}
	if stats := m.Stats(); stats.Executed != 1 {
		t.Fatalf("executed counter = %d, want 1", stats.Executed)
	}
}

func TestExecuteRejectsBadMac(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	signed := signTestMessage(t, m, 100, 1)
	signed.Mac = append([]byte(nil), signed.Mac...)
	signed.Mac[0] ^= 0xff
	outcome, err := m.Execute(signed, 105)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if outcome.OK || outcome.Code != impl.CodeMacError {
		t.Fatalf("outcome = %+v, want a digest error", outcome)
	}
	if m.Applied() != 0 {
		t.Fatalf("applied = %d, want 0 after a rejected message", m.Applied())
	}
}

func TestReplayRejected(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	signed := signTestMessage(t, m, 100, 1)
	if outcome, err := m.Execute(signed, 105); err != nil || !outcome.OK {
		t.Fatalf("first execute = %+v/%v, want applied", outcome, err)
	}
	replay, err := m.Execute(signed, 106)
	if err != nil {
		t.Fatalf("replay execute failed: %v", err)
	}
	if replay.OK || replay.Code != impl.CodeReplay {
		t.Fatalf("replay outcome = %+v, want replay rejection", replay)
	}
	if m.Applied() != 1 {
		t.Fatalf("applied = %d, want 1 after a replay", m.Applied())
	}
	if stats := m.Stats(); stats.Replays != 1 {
		t.Fatalf("replay counter = %d, want 1", stats.Replays)
	}
}

func TestInWindowBoundaryAccepted(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	signed := signTestMessage(t, m, 100, 1)
	if signed.Fudge != 30 {
		t.Fatalf("fudge = %d, want the configured 30", signed.Fudge)
	}
	outcome, err := m.Verify(signed, 130)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !outcome.OK {
		t.Fatalf("outcome = %+v, want acceptance at the window boundary", outcome)
	}
}

func TestSignatureCoversOriginalIdentity(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	signed := signTestMessage(t, m, 100, 1)
	signed.OriginalID = 2
	outcome, err := m.Verify(signed, 105)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if outcome.OK || outcome.Code != impl.CodeMacError {
		t.Fatalf("outcome = %+v, want a digest error after changing the original identity", outcome)
	}
}

func TestStreamAdvancesChain(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	if err := m.StartStream("dns-1"); err != nil {
		t.Fatalf("StartStream failed: %v", err)
	}
	first := signTestMessage(t, m, 100, 1)
	outcome, err := m.AdvanceStream("dns-1", first, 105)
	if err != nil {
		t.Fatalf("AdvanceStream failed: %v", err)
	}
	if !outcome.OK {
		t.Fatalf("first stream message outcome = %+v, want accepted", outcome)
	}
	firstDigest := m.StreamDigest("dns-1")
	if len(firstDigest) == 0 {
		t.Fatal("stream digest empty after the first message")
	}
	second := signTestMessage(t, m, 101, 2)
	if outcome, err := m.AdvanceStream("dns-1", second, 106); err != nil || !outcome.OK {
		t.Fatalf("second stream message = %+v/%v, want accepted", outcome, err)
	}
	secondDigest := m.StreamDigest("dns-1")
	if len(secondDigest) == 0 || bytes.Equal(firstDigest, secondDigest) {
		t.Fatal("stream digest did not advance across messages")
	}
	if stats := m.Stats(); stats.Chained != 2 {
		t.Fatalf("chained counter = %d, want 2", stats.Chained)
	}
}

func TestStreamRejectsOutOfOrder(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	if err := m.StartStream("dns-1"); err != nil {
		t.Fatalf("StartStream failed: %v", err)
	}
	second := signTestMessage(t, m, 100, 2)
	outcome, err := m.AdvanceStream("dns-1", second, 105)
	if err != nil {
		t.Fatalf("AdvanceStream failed: %v", err)
	}
	if outcome.OK || outcome.Code != impl.CodeChainErr {
		t.Fatalf("out-of-order outcome = %+v, want a chain error", outcome)
	}
	if _, err := m.AdvanceStream("dns-1", second, 106); !errors.Is(err, impl.ErrNoStream) {
		t.Fatalf("advance after broken chain error = %v, want ErrNoStream", err)
	}
}

func TestCloseStreamStopsChain(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	if err := m.StartStream("dns-1"); err != nil {
		t.Fatalf("StartStream failed: %v", err)
	}
	if err := m.CloseStream("dns-1"); err != nil {
		t.Fatalf("CloseStream failed: %v", err)
	}
	msg := signTestMessage(t, m, 100, 1)
	if _, err := m.AdvanceStream("dns-1", msg, 105); !errors.Is(err, impl.ErrNoStream) {
		t.Fatalf("advance after close error = %v, want ErrNoStream", err)
	}
	if err := m.StartStream("dns-1"); err != nil {
		t.Fatalf("restarting the stream failed: %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	m := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, m, "primary", "hmac-sha256")
	signed := signTestMessage(t, m, 100, 1)
	if outcome, err := m.Execute(signed, 105); err != nil || !outcome.OK {
		t.Fatalf("execute = %+v/%v, want applied", outcome, err)
	}
	if err := m.StartStream("dns-1"); err != nil {
		t.Fatalf("StartStream failed: %v", err)
	}
	streamMessage := signTestMessage(t, m, 101, 1)
	if outcome, err := m.AdvanceStream("dns-1", streamMessage, 106); err != nil || !outcome.OK {
		t.Fatalf("advance = %+v/%v, want accepted", outcome, err)
	}
	digest := m.StreamDigest("dns-1")
	snap, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewTsigMacWindow(testMacConfig())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if rec, ok := restored.KeyInfo("primary"); !ok || rec.Algorithm != "hmac-sha256" {
		t.Fatalf("restored key = %+v/%v, want the registered key", rec, ok)
	}
	if restored.Applied() != m.Applied() {
		t.Fatalf("restored applied = %d, want %d", restored.Applied(), m.Applied())
	}
	if got := restored.Stats(); got != m.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", got, m.Stats())
	}
	if got := restored.StreamDigest("dns-1"); !bytes.Equal(got, digest) {
		t.Fatalf("restored digest = %x, want %x", got, digest)
	}
}

func TestRestoreRejectsMalformedAndForeignConfig(t *testing.T) {
	source := impl.NewTsigMacWindow(testMacConfig())
	registerTestKey(t, source, "primary", "hmac-sha256")
	snap, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := source.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	wider := testMacConfig()
	wider.FudgeSeconds = 60
	target := impl.NewTsigMacWindow(wider)
	if err := target.Restore(snap); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("foreign config restore error = %v, want ErrBadSnapshot", err)
	}
}

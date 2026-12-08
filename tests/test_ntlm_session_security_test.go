package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-19"
)

var ntlmNow = time.Date(2026, 12, 4, 11, 0, 0, 0, time.UTC)

var ntlmPassword = []byte("password-hash")

var ntlmFlags = impl.FlagIntegrity | impl.FlagSign | impl.FlagSeal | impl.FlagKeyExch | impl.FlagSessionKey

func defaultNtlmConfig() impl.NtlmConfig {
	return impl.NtlmConfig{
		MinVersion:      1,
		MaxMessageBytes: 64,
		MaxSequence:     1000,
		KeyLifetime:     10 * time.Minute,
		MaxClockSkew:    30 * time.Second,
		MaxSessions:     8,
	}
}

func newNtlmService(t *testing.T, cfg impl.NtlmConfig) *impl.NtlmSessionSecurity {
	t.Helper()
	svc := impl.NewNtlmSessionSecurity(cfg)
	svc.SetNow(ntlmNow)
	return svc
}

func ntlmExchange(t *testing.T, svc *impl.NtlmSessionSecurity) impl.AuthExchange {
	t.Helper()
	ex := impl.AuthExchange{
		Negotiate:    []byte("negotiate-blob"),
		Challenge:    []byte("challenge-blob"),
		Authenticate: []byte("authenticate-blob"),
	}
	ex.Checksums[0] = svc.ComputeAuthChecksum(ntlmPassword, ex.Negotiate)
	ex.Checksums[1] = svc.ComputeAuthChecksum(ntlmPassword, ex.Challenge)
	ex.Checksums[2] = svc.ComputeAuthChecksum(ntlmPassword, ex.Authenticate)
	return ex
}

func authenticatedNtlmSession(t *testing.T, svc *impl.NtlmSessionSecurity) string {
	t.Helper()
	ctx, err := svc.Negotiate("conn-1", ntlmFlags)
	if err != nil {
		t.Fatalf("Negotiate failed: %v", err)
	}
	if ctx.State != impl.SessionNegotiated {
		t.Fatalf("state after negotiation = %v, want negotiated", ctx.State)
	}
	authenticated, err := svc.Authenticate(ctx.ConnID, ntlmExchange(t, svc), ntlmPassword)
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if authenticated.State != impl.SessionAuthenticated {
		t.Fatalf("state after authentication = %v, want authenticated", authenticated.State)
	}
	return ctx.ConnID
}

func sealNtlmMessage(t *testing.T, svc *impl.NtlmSessionSecurity, connID string, direction string, payload string) impl.ProtectedMessage {
	t.Helper()
	msg, err := svc.Protect(connID, direction, []byte(payload))
	if err != nil {
		t.Fatalf("Protect failed: %v", err)
	}
	return msg
}

func TestNegotiateRejectsUnsupportedFlags(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	if _, err := svc.Negotiate("conn-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty flag error = %v, want ErrInvalidRequest", err)
	}
	unknown := impl.FlagIntegrity | impl.FlagSign | 0x8000
	if _, err := svc.Negotiate("conn-1", unknown); !errors.Is(err, impl.ErrFlagUnsupported) {
		t.Fatalf("unknown flag error = %v, want ErrFlagUnsupported", err)
	}
	if stats := svc.Stats(); stats.Sessions != 0 {
		t.Fatalf("sessions after rejected negotiation = %d, want 0", stats.Sessions)
	}
}

func TestNegotiateCreatesSession(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	ctx, err := svc.Negotiate("conn-1", ntlmFlags)
	if err != nil {
		t.Fatalf("Negotiate failed: %v", err)
	}
	if ctx.ConnID != "conn-1" || ctx.Flags != ntlmFlags || ctx.Generation != 1 {
		t.Fatalf("context = %+v, want conn-1 with the negotiated flags at generation 1", ctx)
	}
	if ctx.ClientSequence != 0 || ctx.ServerSequence != 0 {
		t.Fatalf("sequences = %d/%d, want 0/0", ctx.ClientSequence, ctx.ServerSequence)
	}
	stored, ok := svc.Session("conn-1")
	if !ok || stored.State != impl.SessionNegotiated {
		t.Fatalf("stored session = %+v/%v, want negotiated state", stored, ok)
	}
	if _, err := svc.Negotiate("conn-1", ntlmFlags); !errors.Is(err, impl.ErrStateViolation) {
		t.Fatalf("repeated negotiation error = %v, want ErrStateViolation", err)
	}
	if stats := svc.Stats(); stats.Sessions != 1 {
		t.Fatalf("session counter = %d, want 1", stats.Sessions)
	}
}

func TestDeriveSessionBaseKeyRejectsBadVersion(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	if _, err := svc.DeriveSessionBaseKey(nil, []byte("proof"), 2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank password hash error = %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.DeriveSessionBaseKey(ntlmPassword, nil, 2); !errors.Is(err, impl.ErrProofMissing) {
		t.Fatalf("missing proof string error = %v, want ErrProofMissing", err)
	}
	if _, err := svc.DeriveSessionBaseKey(ntlmPassword, []byte("proof"), 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("version below the floor error = %v, want ErrInvalidRequest", err)
	}
	key, err := svc.DeriveSessionBaseKey(ntlmPassword, []byte("proof"), 2)
	if err != nil {
		t.Fatalf("DeriveSessionBaseKey failed: %v", err)
	}
	if len(key) < 16 {
		t.Fatalf("session base key length = %d, want at least 16 bytes", len(key))
	}
}

func TestAuthenticateCompletesHandshake(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	ctx, ok := svc.Session(connID)
	if !ok {
		t.Fatal("Session lost the authenticated session")
	}
	if ctx.Version != 2 || ctx.Generation != 1 {
		t.Fatalf("session = %+v, want version 2 at generation 1", ctx)
	}
	if !ctx.ExpiresAt.Equal(ntlmNow.Add(10 * time.Minute)) {
		t.Fatalf("expires at = %v, want %v", ctx.ExpiresAt, ntlmNow.Add(10*time.Minute))
	}
	if ctx.ClientKeyID == "" || ctx.ServerKeyID == "" || ctx.ClientKeyID == ctx.ServerKeyID {
		t.Fatalf("directional key identifiers = %q/%q, want two distinct keys", ctx.ClientKeyID, ctx.ServerKeyID)
	}
	if stats := svc.Stats(); stats.Sessions != 1 || stats.Authenticated != 1 {
		t.Fatalf("stats = %+v, want one authenticated session", stats)
	}
}

func TestAuthenticateRejectsWrongChecksum(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	ctx, err := svc.Negotiate("conn-1", ntlmFlags)
	if err != nil {
		t.Fatalf("Negotiate failed: %v", err)
	}
	ex := ntlmExchange(t, svc)
	ex.Checksums[1][0] ^= 0xff
	if _, err := svc.Authenticate(ctx.ConnID, ex, ntlmPassword); !errors.Is(err, impl.ErrIntegrity) {
		t.Fatalf("wrong checksum error = %v, want ErrIntegrity", err)
	}
	stored, ok := svc.Session("conn-1")
	if !ok || stored.State != impl.SessionClosed {
		t.Fatalf("state after failed authentication = %+v/%v, want closed", stored, ok)
	}
	if _, err := svc.Protect("conn-1", impl.DirClient, []byte("payload")); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("protect after failed authentication error = %v, want ErrSessionClosed", err)
	}
}

func TestProtectUnprotectRoundTrip(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	payload := []byte("session payload")
	msg := sealNtlmMessage(t, svc, connID, impl.DirClient, string(payload))
	if msg.Sequence != 1 || msg.Generation != 1 || msg.Direction != impl.DirClient {
		t.Fatalf("message = %+v, want sequence 1 generation 1 in the client direction", msg)
	}
	if len(msg.Signature) == 0 || bytes.Equal(msg.Ciphertext, payload) {
		t.Fatalf("message was not signed and sealed: %+v", msg)
	}
	opened, err := svc.Unprotect(connID, msg)
	if err != nil {
		t.Fatalf("Unprotect failed: %v", err)
	}
	if !bytes.Equal(opened, payload) {
		t.Fatalf("opened payload = %q, want %q", opened, payload)
	}
	if stats := svc.Stats(); stats.Protected != 1 || stats.Unprotected != 1 {
		t.Fatalf("stats = %+v, want one protected and one unprotected message", stats)
	}
}

func TestProtectRejectsOversizedMessage(t *testing.T) {
	cfg := defaultNtlmConfig()
	cfg.MaxMessageBytes = 8
	svc := newNtlmService(t, cfg)
	connID := authenticatedNtlmSession(t, svc)
	if _, err := svc.Protect(connID, impl.DirClient, []byte("far too many bytes for this session")); !errors.Is(err, impl.ErrMessageTooLarge) {
		t.Fatalf("oversized message error = %v, want ErrMessageTooLarge", err)
	}
	msg := sealNtlmMessage(t, svc, connID, impl.DirClient, "fits")
	if msg.Sequence != 1 {
		t.Fatalf("sequence after rejected oversize = %d, want 1", msg.Sequence)
	}
}

func TestUnprotectRejectsTamperedMessage(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	msg := sealNtlmMessage(t, svc, connID, impl.DirClient, "payload")
	tamperedCiphertext := msg
	tamperedCiphertext.Ciphertext = append([]byte(nil), msg.Ciphertext...)
	tamperedCiphertext.Ciphertext[len(tamperedCiphertext.Ciphertext)-1] ^= 0xff
	if _, err := svc.Unprotect(connID, tamperedCiphertext); !errors.Is(err, impl.ErrIntegrity) {
		t.Fatalf("tampered ciphertext error = %v, want ErrIntegrity", err)
	}
	tamperedSignature := msg
	tamperedSignature.Signature = append([]byte(nil), msg.Signature...)
	tamperedSignature.Signature[0] ^= 0xff
	if _, err := svc.Unprotect(connID, tamperedSignature); !errors.Is(err, impl.ErrIntegrity) {
		t.Fatalf("tampered signature error = %v, want ErrIntegrity", err)
	}
	if _, err := svc.Unprotect(connID, msg); err != nil {
		t.Fatalf("original message failed after tamper attempts: %v", err)
	}
}

func TestUnprotectRejectsDirectionMismatch(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	if _, err := svc.Protect(connID, "relay", []byte("payload")); !errors.Is(err, impl.ErrDirectionMismatch) {
		t.Fatalf("unknown protect direction error = %v, want ErrDirectionMismatch", err)
	}
	msg := sealNtlmMessage(t, svc, connID, impl.DirClient, "payload")
	msg.Direction = "relay"
	if _, err := svc.Unprotect(connID, msg); !errors.Is(err, impl.ErrDirectionMismatch) {
		t.Fatalf("unknown unprotect direction error = %v, want ErrDirectionMismatch", err)
	}
}

func TestSequenceAdvancesIndependentlyPerDirection(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	clientFirst := sealNtlmMessage(t, svc, connID, impl.DirClient, "client-one")
	clientSecond := sealNtlmMessage(t, svc, connID, impl.DirClient, "client-two")
	serverFirst := sealNtlmMessage(t, svc, connID, impl.DirServer, "server-one")
	if clientFirst.Sequence != 1 || clientSecond.Sequence != 2 {
		t.Fatalf("client sequences = %d/%d, want 1/2", clientFirst.Sequence, clientSecond.Sequence)
	}
	if serverFirst.Sequence != 1 {
		t.Fatalf("server sequence = %d, want 1", serverFirst.Sequence)
	}
	for _, msg := range []impl.ProtectedMessage{clientSecond, serverFirst, clientFirst} {
		if _, err := svc.Unprotect(connID, msg); err != nil {
			t.Fatalf("Unprotect of %s/%d failed: %v", msg.Direction, msg.Sequence, err)
		}
	}
	ctx, _ := svc.Session(connID)
	if ctx.ClientSequence != 2 || ctx.ServerSequence != 1 {
		t.Fatalf("session sequences = %d/%d, want 2/1", ctx.ClientSequence, ctx.ServerSequence)
	}
}

func TestConcurrentProtectProducesUniqueSequences(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	const workers = 16
	var wg sync.WaitGroup
	messages := make(chan impl.ProtectedMessage, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			msg, err := svc.Protect(connID, impl.DirClient, []byte("payload"))
			if err != nil {
				errs <- err
				return
			}
			messages <- msg
		}()
	}
	wg.Wait()
	close(messages)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Protect failed: %v", err)
	}
	seen := map[uint64]bool{}
	for msg := range messages {
		if seen[msg.Sequence] {
			t.Fatalf("sequence %d was issued twice", msg.Sequence)
		}
		seen[msg.Sequence] = true
	}
	if len(seen) != workers {
		t.Fatalf("unique sequences = %d, want %d", len(seen), workers)
	}
	for sequence := uint64(1); sequence <= workers; sequence++ {
		if !seen[sequence] {
			t.Fatalf("sequence %d missing from the issued set", sequence)
		}
	}
	ctx, _ := svc.Session(connID)
	if ctx.ClientSequence != workers {
		t.Fatalf("client sequence = %d, want %d", ctx.ClientSequence, workers)
	}
}

func TestRotateKeysResetsGeneration(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	oldMsg := sealNtlmMessage(t, svc, connID, impl.DirClient, "old generation")
	generation, err := svc.RotateKeys(connID)
	if err != nil {
		t.Fatalf("RotateKeys failed: %v", err)
	}
	if generation != 2 {
		t.Fatalf("generation after rotation = %d, want 2", generation)
	}
	ctx, _ := svc.Session(connID)
	if ctx.Generation != 2 || ctx.ClientSequence != 0 || ctx.ServerSequence != 0 {
		t.Fatalf("session after rotation = %+v, want generation 2 with reset sequences", ctx)
	}
	if _, err := svc.Unprotect(connID, oldMsg); !errors.Is(err, impl.ErrGenerationRetired) {
		t.Fatalf("old generation message error = %v, want ErrGenerationRetired", err)
	}
	fresh := sealNtlmMessage(t, svc, connID, impl.DirClient, "new generation")
	if fresh.Generation != 2 || fresh.Sequence != 1 {
		t.Fatalf("fresh message = %+v, want generation 2 sequence 1", fresh)
	}
	if _, err := svc.Unprotect(connID, fresh); err != nil {
		t.Fatalf("fresh message failed to open: %v", err)
	}
	if stats := svc.Stats(); stats.Rotated != 1 {
		t.Fatalf("rotation counter = %d, want 1", stats.Rotated)
	}
}

func TestSequenceExhaustionStopsSending(t *testing.T) {
	cfg := defaultNtlmConfig()
	cfg.MaxSequence = 3
	svc := newNtlmService(t, cfg)
	connID := authenticatedNtlmSession(t, svc)
	for i := 0; i < 3; i++ {
		sealNtlmMessage(t, svc, connID, impl.DirClient, "payload")
	}
	if _, err := svc.Protect(connID, impl.DirClient, []byte("payload")); !errors.Is(err, impl.ErrSequenceExhausted) {
		t.Fatalf("exhausted sequence error = %v, want ErrSequenceExhausted", err)
	}
	ctx, _ := svc.Session(connID)
	if ctx.ClientSequence != 3 {
		t.Fatalf("client sequence = %d, want 3", ctx.ClientSequence)
	}
}

func TestSessionExpiryAndCloseFailClosed(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	pending := sealNtlmMessage(t, svc, connID, impl.DirClient, "pending")
	svc.SetNow(ntlmNow.Add(11 * time.Minute))
	if _, err := svc.Protect(connID, impl.DirClient, []byte("late")); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("protect after expiry error = %v, want ErrSessionExpired", err)
	}
	if _, err := svc.Unprotect(connID, pending); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("unprotect after expiry error = %v, want ErrSessionExpired", err)
	}
	expired, _ := svc.Session(connID)
	if expired.State != impl.SessionClosed {
		t.Fatalf("state after expiry = %v, want closed", expired.State)
	}
	second, err := svc.Negotiate("conn-2", ntlmFlags)
	if err != nil {
		t.Fatalf("Negotiate failed: %v", err)
	}
	if _, err := svc.Authenticate(second.ConnID, ntlmExchange(t, svc), ntlmPassword); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if err := svc.CloseConn(second.ConnID); err != nil {
		t.Fatalf("CloseConn failed: %v", err)
	}
	if err := svc.CloseConn(second.ConnID); err != nil {
		t.Fatalf("repeated CloseConn failed: %v", err)
	}
	if _, err := svc.Protect(second.ConnID, impl.DirClient, []byte("payload")); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("protect after close error = %v, want ErrSessionClosed", err)
	}
}

func TestSnapshotDoesNotReviveSessionKeys(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	data, err := svc.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewNtlmSessionSecurity(impl.NtlmConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, ok := restored.Session(connID); ok {
		t.Fatal("Restore revived a session from the snapshot")
	}
	if _, err := restored.Protect(connID, impl.DirClient, []byte("payload")); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("protect after restore error = %v, want ErrSessionUnknown", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
}

package task

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-auth-19"
)

func TestSecurityMissingAuthenticationChecksumsFailClosed(t *testing.T) {
	for missing := 0; missing < 3; missing++ {
		svc := newNtlmService(t, defaultNtlmConfig())
		ctx, err := svc.Negotiate("conn-1", ntlmFlags)
		if err != nil {
			t.Fatalf("Negotiate failed: %v", err)
		}
		ex := ntlmExchange(t, svc)
		ex.Checksums[missing] = nil
		if _, err := svc.Authenticate(ctx.ConnID, ex, ntlmPassword); !errors.Is(err, impl.ErrChecksumMissing) {
			t.Fatalf("missing checksum %d error = %v, want ErrChecksumMissing", missing, err)
		}
		state, ok := svc.Session(ctx.ConnID)
		if !ok || state.State != impl.SessionClosed {
			t.Fatalf("state after missing checksum = %+v/%v, want closed", state, ok)
		}
		if state.ClientKeyID != "" || state.ServerKeyID != "" {
			t.Fatalf("session keys survived missing checksum: %+v", state)
		}
		if stats := svc.Stats(); stats.Authenticated != 0 || stats.Sessions != 0 {
			t.Fatalf("stats after missing checksum = %+v, want no authenticated session", stats)
		}
	}
}

func TestSecurityReplayedMessageIsNeverDeliveredTwice(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	first := sealNtlmMessage(t, svc, connID, impl.DirClient, "first")
	second := sealNtlmMessage(t, svc, connID, impl.DirClient, "second")

	// The bounded replay window accepts the adjacent, not-yet-consumed
	// sequence, but must not permit either message to be delivered twice.
	if payload, err := svc.Unprotect(connID, second); err != nil || string(payload) != "second" {
		t.Fatalf("first delivery of second = %q/%v", payload, err)
	}
	if payload, err := svc.Unprotect(connID, first); err != nil || string(payload) != "first" {
		t.Fatalf("first delivery of first = %q/%v", payload, err)
	}
	for _, msg := range []impl.ProtectedMessage{first, second} {
		if payload, err := svc.Unprotect(connID, msg); !errors.Is(err, impl.ErrSequenceReplay) || len(payload) != 0 {
			t.Fatalf("replay of %s/%d = %q/%v, want replay rejection", msg.Direction, msg.Sequence, payload, err)
		}
	}
	if stats := svc.Stats(); stats.Unprotected != 2 || stats.Replayed != 2 {
		t.Fatalf("stats after replays = %+v, want 2 unprotected and 2 replayed", stats)
	}
}

func TestSecurityConcurrentReplayDeliversExactlyOnce(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	msg := sealNtlmMessage(t, svc, connID, impl.DirClient, "once")
	const workers = 64
	var wg sync.WaitGroup
	delivered := make(chan []byte, workers)
	rejected := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			payload, err := svc.Unprotect(connID, msg)
			if err != nil {
				rejected <- err
				return
			}
			delivered <- payload
		}()
	}
	wg.Wait()
	close(delivered)
	close(rejected)
	if len(delivered) != 1 {
		t.Fatalf("concurrent deliveries = %d, want exactly 1", len(delivered))
	}
	for payload := range delivered {
		if !bytes.Equal(payload, []byte("once")) {
			t.Fatalf("delivered payload = %q, want once", payload)
		}
	}
	for err := range rejected {
		if !errors.Is(err, impl.ErrSequenceReplay) {
			t.Fatalf("concurrent replay error = %v, want ErrSequenceReplay", err)
		}
	}
	if stats := svc.Stats(); stats.Unprotected != 1 || stats.Replayed != workers-1 {
		t.Fatalf("stats = %+v, want one delivery and %d replays", stats, workers-1)
	}
}

func TestSecurityRollbackOutsideReplayWindowIsRejected(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	var first impl.ProtectedMessage
	for i := 1; i <= 100; i++ {
		msg := sealNtlmMessage(t, svc, connID, impl.DirClient, fmt.Sprintf("payload-%d", i))
		if i == 1 {
			first = msg
		}
		if i == 100 {
			if payload, err := svc.Unprotect(connID, msg); err != nil || string(payload) != "payload-100" {
				t.Fatalf("delivery of sequence 100 = %q/%v", payload, err)
			}
		}
	}
	if payload, err := svc.Unprotect(connID, first); !errors.Is(err, impl.ErrSequenceReplay) || len(payload) != 0 {
		t.Fatalf("rollback delivery = %q/%v, want replay rejection", payload, err)
	}
}

func TestSecurityTamperedMessageDoesNotConsumeSequence(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	msg := sealNtlmMessage(t, svc, connID, impl.DirClient, "authentic")

	tampered := msg
	tampered.Signature = append([]byte(nil), msg.Signature...)
	tampered.Signature[len(tampered.Signature)-1] ^= 0x80
	if payload, err := svc.Unprotect(connID, tampered); !errors.Is(err, impl.ErrIntegrity) || len(payload) != 0 {
		t.Fatalf("tampered delivery = %q/%v, want integrity rejection", payload, err)
	}
	missing := msg
	missing.Signature = nil
	if payload, err := svc.Unprotect(connID, missing); !errors.Is(err, impl.ErrChecksumMissing) || len(payload) != 0 {
		t.Fatalf("missing-signature delivery = %q/%v, want checksum rejection", payload, err)
	}
	if payload, err := svc.Unprotect(connID, msg); err != nil || !bytes.Equal(payload, []byte("authentic")) {
		t.Fatalf("authentic message after rejected attempts = %q/%v", payload, err)
	}
}

func TestSecurityReconnectRequiresFreshAuthentication(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	oldMessage := sealNtlmMessage(t, svc, connID, impl.DirClient, "old session")

	if err := svc.CloseConn(connID); err != nil {
		t.Fatalf("CloseConn failed: %v", err)
	}
	if _, err := svc.Protect(connID, impl.DirClient, []byte("without reauth")); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("protect after close error = %v, want ErrSessionClosed", err)
	}
	if _, err := svc.Unprotect(connID, oldMessage); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("old-key unprotect after close error = %v, want ErrSessionClosed", err)
	}

	reconnected, err := svc.Negotiate(connID, ntlmFlags)
	if err != nil {
		t.Fatalf("reconnect negotiation failed: %v", err)
	}
	if reconnected.State != impl.SessionNegotiated {
		t.Fatalf("reconnected state = %v, want negotiated", reconnected.State)
	}
	if _, err := svc.Protect(connID, impl.DirClient, []byte("without authenticate")); !errors.Is(err, impl.ErrStateViolation) {
		t.Fatalf("protect before reauthentication error = %v, want ErrStateViolation", err)
	}
	if _, err := svc.Authenticate(connID, ntlmExchange(t, svc), ntlmPassword); err != nil {
		t.Fatalf("reauthentication failed: %v", err)
	}
	if payload, err := svc.Unprotect(connID, oldMessage); err == nil || len(payload) != 0 {
		t.Fatalf("old-session message survived reauthentication: %q/%v", payload, err)
	}
}

func TestSecurityDirectionsReplayIndependently(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	client := sealNtlmMessage(t, svc, connID, impl.DirClient, "client")
	server := sealNtlmMessage(t, svc, connID, impl.DirServer, "server")
	for _, msg := range []impl.ProtectedMessage{client, server} {
		if _, err := svc.Unprotect(connID, msg); err != nil {
			t.Fatalf("first delivery of %s failed: %v", msg.Direction, err)
		}
	}
	for _, msg := range []impl.ProtectedMessage{client, server} {
		if _, err := svc.Unprotect(connID, msg); !errors.Is(err, impl.ErrSequenceReplay) {
			t.Fatalf("replay of %s error = %v, want replay", msg.Direction, err)
		}
	}
}

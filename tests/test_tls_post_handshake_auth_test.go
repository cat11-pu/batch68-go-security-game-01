package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-auth-01"
)

func newAuth(maxRequests, maxDepth, maxBytes int) *impl.TlsPostHandshakeAuth {
	return impl.NewTlsPostHandshakeAuth(impl.AuthConfig{
		MaxRequestsPerConn: maxRequests,
		MaxChainDepth:      maxDepth,
		MaxCertBytes:       maxBytes,
	})
}

func openConn(t *testing.T, a *impl.TlsPostHandshakeAuth, connID string, resumed bool) impl.ConnState {
	t.Helper()
	state, err := a.OpenConnection(connID, resumed)
	if err != nil {
		t.Fatalf("OpenConnection(%q) failed: %v", connID, err)
	}
	return state
}

func requestCert(t *testing.T, a *impl.TlsPostHandshakeAuth, connID, contextID string, at, deadline int64) impl.RequestView {
	t.Helper()
	view, err := a.RequestCertificate(connID, contextID, []string{"ca-root"}, at, deadline)
	if err != nil {
		t.Fatalf("RequestCertificate(%q, %q) failed: %v", connID, contextID, err)
	}
	return view
}

func completeAuth(t *testing.T, a *impl.TlsPostHandshakeAuth, connID, contextID string) impl.ConnState {
	t.Helper()
	view := requestCert(t, a, connID, contextID, 10, 100)
	sig := impl.SignTranscript(view.Transcript, view.ContextID)
	result, err := a.DeliverCertificate(connID, contextID, []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 256}}, sig, true, 20)
	if err != nil {
		t.Fatalf("DeliverCertificate(%q) failed: %v", connID, err)
	}
	if !result.Verified {
		t.Fatalf("DeliverCertificate(%q) verified = false, want true", connID)
	}
	state, err := a.CommitAuthentication(connID)
	if err != nil {
		t.Fatalf("CommitAuthentication(%q) failed: %v", connID, err)
	}
	return state
}

func TestOpenConnectionStartsUnauthenticated(t *testing.T) {
	a := newAuth(2, 4, 4096)
	state := openConn(t, a, "conn-1", false)
	if state.ConnectionID != "conn-1" || state.Status != impl.AuthNone || state.Resumed {
		t.Fatalf("state = %+v, want an unauthenticated fresh connection", state)
	}
	if state.Requests != 0 || state.Failures != 0 || state.CloseReason != "" {
		t.Fatalf("state counters = %+v, want zeroed counters", state)
	}
	if _, err := a.OpenConnection("conn-1", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate OpenConnection error = %v, want ErrInvalidRequest", err)
	}
	if stats := a.Stats(); stats.Connections != 1 {
		t.Fatalf("connections = %d, want 1", stats.Connections)
	}
}

func TestRequestCertificateCapturesTranscript(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	view := requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	if !view.Pending || view.ConnectionID != "conn-1" || view.ContextID != "ctx-a" {
		t.Fatalf("view = %+v, want a pending request for ctx-a", view)
	}
	if view.RequestedAt != 10 || view.Deadline != 100 || view.Transcript == "" {
		t.Fatalf("view = %+v, want request time, deadline and transcript", view)
	}
	if len(view.Issuers) != 1 || view.Issuers[0] != "ca-root" {
		t.Fatalf("issuers = %v, want the acceptable issuer list", view.Issuers)
	}
	pending, ok, err := a.PendingRequest("conn-1")
	if err != nil || !ok || pending.ContextID != "ctx-a" {
		t.Fatalf("PendingRequest = %+v/%v/%v, want the pending ctx-a request", pending, ok, err)
	}
	snapshot, err := a.Transcript("conn-1")
	if err != nil {
		t.Fatalf("Transcript failed: %v", err)
	}
	if snapshot.Digest != view.Transcript || snapshot.ContextID != "ctx-a" || snapshot.CapturedAt != 10 {
		t.Fatalf("snapshot = %+v, want the transcript captured at request time", snapshot)
	}
	if stats := a.Stats(); stats.Requests != 1 || stats.Authenticated != 0 {
		t.Fatalf("stats = %+v, want one request and no authenticated connection", stats)
	}
}

func TestRepeatedRequestWithSameContextIsIdempotent(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	first := requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	second, err := a.RequestCertificate("conn-1", "ctx-a", []string{"ca-root"}, 12, 120)
	if err != nil {
		t.Fatalf("repeated request with the same context failed: %v", err)
	}
	if second.ContextID != first.ContextID || second.Transcript != first.Transcript || second.Deadline != first.Deadline {
		t.Fatalf("second request = %+v, want the outstanding request unchanged", second)
	}
	state, err := a.ConnectionState("conn-1")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.Requests != 1 {
		t.Fatalf("requests = %d, want 1 after an idempotent repeat", state.Requests)
	}
	if stats := a.Stats(); stats.Requests != 1 {
		t.Fatalf("stats.Requests = %d, want 1", stats.Requests)
	}
}

func TestRequestWithDifferentContextClosesConnection(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	if _, err := a.RequestCertificate("conn-1", "ctx-b", []string{"ca-root"}, 11, 100); !errors.Is(err, impl.ErrRequestPending) {
		t.Fatalf("second context error = %v, want ErrRequestPending", err)
	}
	state, err := a.ConnectionState("conn-1")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.Status != impl.AuthClosed || state.CloseReason == "" {
		t.Fatalf("state = %+v, want a closed connection with a reason", state)
	}
	pending, ok, err := a.PendingRequest("conn-1")
	if err != nil {
		t.Fatalf("PendingRequest failed: %v", err)
	}
	if ok || pending.Pending {
		t.Fatalf("pending = %+v/%v, want no outstanding request after close", pending, ok)
	}
}

func TestRequestAfterCommitIsRejected(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	completeAuth(t, a, "conn-1", "ctx-a")
	if _, err := a.RequestCertificate("conn-1", "ctx-b", []string{"ca-root"}, 30, 90); !errors.Is(err, impl.ErrAuthCommitted) {
		t.Fatalf("request after commit error = %v, want ErrAuthCommitted", err)
	}
}

func TestDeliverWithoutRequestFails(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	_, err := a.DeliverCertificate("conn-1", "ctx-a", []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 128}}, impl.SignTranscript("digest", "ctx-a"), true, 10)
	if !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("delivery without request error = %v, want ErrInvalidRequest", err)
	}
}

func TestDeliverWithMismatchedContextFails(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	view := requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	_, err := a.DeliverCertificate("conn-1", "ctx-b", []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 128}}, impl.SignTranscript(view.Transcript, "ctx-b"), true, 20)
	if !errors.Is(err, impl.ErrContextMismatch) {
		t.Fatalf("mismatched context error = %v, want ErrContextMismatch", err)
	}
	state, err := a.ConnectionState("conn-1")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.Status != impl.AuthClosed || state.Status == impl.AuthAuthenticated {
		t.Fatalf("state = %+v, want a closed unauthenticated connection", state)
	}
}

func TestDeliverWithBadSignatureFails(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	_, err := a.DeliverCertificate("conn-1", "ctx-a", []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 128}}, []byte("forged"), true, 20)
	if !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("forged signature error = %v, want ErrSignatureInvalid", err)
	}
	state, err := a.ConnectionState("conn-1")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.Status != impl.AuthClosed || state.Failures != 1 {
		t.Fatalf("state = %+v, want a closed connection with one failure", state)
	}
	if stats := a.Stats(); stats.Authenticated != 0 || stats.Failures != 1 {
		t.Fatalf("stats = %+v, want no authenticated connection and one failure", stats)
	}
}

func TestDeliverRejectsOversizedChain(t *testing.T) {
	a := newAuth(2, 3, 4096)
	openConn(t, a, "deep", false)
	view := requestCert(t, a, "deep", "ctx-deep", 10, 100)
	chain := []impl.Certificate{
		{Subject: "leaf", Issuer: "ca-root", Bytes: 128},
		{Subject: "intermediate-1", Issuer: "ca-root", Bytes: 128},
		{Subject: "intermediate-2", Issuer: "ca-root", Bytes: 128},
		{Subject: "intermediate-3", Issuer: "ca-root", Bytes: 128},
	}
	if _, err := a.DeliverCertificate("deep", "ctx-deep", chain, impl.SignTranscript(view.Transcript, "ctx-deep"), true, 20); !errors.Is(err, impl.ErrChainTooDeep) {
		t.Fatalf("deep chain error = %v, want ErrChainTooDeep", err)
	}
	openConn(t, a, "large", false)
	large := requestCert(t, a, "large", "ctx-large", 10, 100)
	if _, err := a.DeliverCertificate("large", "ctx-large", []impl.Certificate{{Subject: "leaf", Issuer: "ca-root", Bytes: 99999}}, impl.SignTranscript(large.Transcript, "ctx-large"), true, 20); !errors.Is(err, impl.ErrCertTooLarge) {
		t.Fatalf("oversized chain error = %v, want ErrCertTooLarge", err)
	}
	state, err := a.ConnectionState("large")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.Status != impl.AuthClosed {
		t.Fatalf("state = %+v, want the oversized connection closed", state)
	}
}

func TestCommitAuthenticationHappensOnce(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	view := requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	sig := impl.SignTranscript(view.Transcript, "ctx-a")
	result, err := a.DeliverCertificate("conn-1", "ctx-a", []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 256}}, sig, true, 20)
	if err != nil || !result.Verified || result.Subject != "client" {
		t.Fatalf("delivery = %+v/%v, want a verified client certificate", result, err)
	}
	state, err := a.ConnectionState("conn-1")
	if err != nil || state.Status != impl.AuthVerified {
		t.Fatalf("state = %+v/%v, want verified before commit", state, err)
	}
	committed, err := a.CommitAuthentication("conn-1")
	if err != nil {
		t.Fatalf("CommitAuthentication failed: %v", err)
	}
	if committed.Status != impl.AuthAuthenticated {
		t.Fatalf("status = %q, want authenticated", committed.Status)
	}
	if _, err := a.CommitAuthentication("conn-1"); !errors.Is(err, impl.ErrAuthCommitted) {
		t.Fatalf("second commit error = %v, want ErrAuthCommitted", err)
	}
	state, err = a.ConnectionState("conn-1")
	if err != nil || state.Status != impl.AuthAuthenticated {
		t.Fatalf("state after second commit = %+v/%v, want still authenticated", state, err)
	}
	if pending, ok, err := a.PendingRequest("conn-1"); err != nil || ok || pending.Pending {
		t.Fatalf("pending = %+v/%v/%v, want none after commit", pending, ok, err)
	}
	if stats := a.Stats(); stats.Authenticated != 1 || stats.Requests != 1 {
		t.Fatalf("stats = %+v, want one authenticated connection and one request", stats)
	}
}

func TestRoutePolicyForUnauthenticatedConnection(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	allowed, err := a.RouteAllowed("conn-1", "public:health")
	if err != nil || !allowed {
		t.Fatalf("public route = %v/%v, want allowed", allowed, err)
	}
	allowed, err = a.RouteAllowed("conn-1", "protected:keys")
	if allowed {
		t.Fatalf("protected route = %v, want denied before authentication", allowed)
	}
	if !errors.Is(err, impl.ErrAuthRequired) {
		t.Fatalf("protected route error = %v, want ErrAuthRequired", err)
	}
	state, err := a.ConnectionState("conn-1")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.Status != impl.AuthClosed {
		t.Fatalf("state = %+v, want the connection closed after the denied route", state)
	}
}

func TestProtectedRouteAllowedAfterAuthentication(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	completeAuth(t, a, "conn-1", "ctx-a")
	allowed, err := a.RouteAllowed("conn-1", "protected:keys")
	if err != nil || !allowed {
		t.Fatalf("protected route after authentication = %v/%v, want allowed", allowed, err)
	}
	allowed, err = a.RouteAllowed("conn-1", "public:health")
	if err != nil || !allowed {
		t.Fatalf("public route after authentication = %v/%v, want allowed", allowed, err)
	}
}

func TestExpireRequestsClosesPendingConnections(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-b", false)
	openConn(t, a, "conn-a", false)
	openConn(t, a, "conn-c", false)
	requestCert(t, a, "conn-b", "ctx-b", 10, 50)
	requestCert(t, a, "conn-a", "ctx-a", 10, 50)
	requestCert(t, a, "conn-c", "ctx-c", 10, 500)
	expired := a.ExpireRequests(60)
	if len(expired) != 2 || expired[0] != "conn-a" || expired[1] != "conn-b" {
		t.Fatalf("expired = %v, want [conn-a conn-b] in ascending order", expired)
	}
	if again := a.ExpireRequests(60); len(again) != 0 {
		t.Fatalf("second expiration = %v, want no further connections", again)
	}
	state, err := a.ConnectionState("conn-a")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.Status != impl.AuthClosed || state.CloseReason == "" {
		t.Fatalf("state = %+v, want closed and reasoned", state)
	}
	alive, err := a.ConnectionState("conn-c")
	if err != nil || alive.Status == impl.AuthClosed {
		t.Fatalf("conn-c state = %+v/%v, want still open", alive, err)
	}
	if stats := a.Stats(); stats.Expired != 2 || stats.Closed != 2 {
		t.Fatalf("stats = %+v, want two expired and two closed", stats)
	}
}

func TestCloseConnectionIsIdempotent(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	first, err := a.CloseConnection("conn-1", "peer closed")
	if err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	second, err := a.CloseConnection("conn-1", "another reason")
	if err != nil {
		t.Fatalf("repeated CloseConnection failed: %v", err)
	}
	if first.CloseReason != "peer closed" || second.CloseReason != "peer closed" {
		t.Fatalf("reasons = %q/%q, want the first reason kept", first.CloseReason, second.CloseReason)
	}
	if first.Status != impl.AuthClosed || second.Status != impl.AuthClosed {
		t.Fatalf("status = %q/%q, want closed", first.Status, second.Status)
	}
	if _, err := a.RequestCertificate("conn-1", "ctx-a", []string{"ca-root"}, 10, 100); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("request on closed connection error = %v, want ErrConnectionClosed", err)
	}
	if stats := a.Stats(); stats.Closed != 1 {
		t.Fatalf("closed = %d, want 1", stats.Closed)
	}
}

func TestConcurrentCommitHasSingleWinner(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	view := requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	sig := impl.SignTranscript(view.Transcript, "ctx-a")
	if _, err := a.DeliverCertificate("conn-1", "ctx-a", []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 256}}, sig, true, 20); err != nil {
		t.Fatalf("DeliverCertificate failed: %v", err)
	}
	const workers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	commits := 0
	conflicts := 0
	unexpected := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.CommitAuthentication("conn-1")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				commits++
			case errors.Is(err, impl.ErrAuthCommitted):
				conflicts++
			default:
				unexpected++
			}
		}()
	}
	wg.Wait()
	if unexpected != 0 || commits != 1 || conflicts != workers-1 {
		t.Fatalf("commits/conflicts/unexpected = %d/%d/%d, want 1/%d/0", commits, conflicts, unexpected, workers-1)
	}
	state, err := a.ConnectionState("conn-1")
	if err != nil || state.Status != impl.AuthAuthenticated {
		t.Fatalf("state = %+v/%v, want authenticated", state, err)
	}
	if stats := a.Stats(); stats.Authenticated != 1 {
		t.Fatalf("authenticated = %d, want 1", stats.Authenticated)
	}
}

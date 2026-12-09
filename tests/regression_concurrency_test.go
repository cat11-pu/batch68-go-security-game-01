package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-01"
)

func TestCommitAcrossConnectionsCompletesConcurrently(t *testing.T) {
	const connectionCount = 8

	a := newAuth(2, 4, 4096)
	for i := 0; i < connectionCount; i++ {
		connID := fmt.Sprintf("conn-%02d", i)
		openConn(t, a, connID, false)
		view := requestCert(t, a, connID, "ctx", 10, 100)
		sig := impl.SignTranscript(view.Transcript, view.ContextID)
		if _, err := a.DeliverCertificate(connID, view.ContextID, []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 256}}, sig, true, 20); err != nil {
			t.Fatalf("DeliverCertificate(%q) failed: %v", connID, err)
		}
	}

	start := make(chan struct{})
	results := make(chan error, connectionCount)
	var wg sync.WaitGroup
	for i := 0; i < connectionCount; i++ {
		connID := fmt.Sprintf("conn-%02d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := a.CommitAuthentication(connID)
			results <- err
		}()
	}
	close(start)

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("concurrent commits across connections did not complete")
	}
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("CommitAuthentication failed: %v", err)
		}
	}

	for i := 0; i < connectionCount; i++ {
		connID := fmt.Sprintf("conn-%02d", i)
		state, err := a.ConnectionState(connID)
		if err != nil || state.Status != impl.AuthAuthenticated {
			t.Fatalf("state for %s = %+v/%v, want authenticated", connID, state, err)
		}
	}
	if stats := a.Stats(); stats.Authenticated != connectionCount {
		t.Fatalf("authenticated = %d, want %d", stats.Authenticated, connectionCount)
	}
}

func TestConcurrentDeliveryHasSingleWinner(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	view := requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	sig := impl.SignTranscript(view.Transcript, "ctx-a")

	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	verified := 0
	rejected := make(map[error]int)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := a.DeliverCertificate("conn-1", "ctx-a", []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 256}}, sig, true, 20)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				verified++
			} else {
				rejected[err]++
			}
		}()
	}
	close(start)
	wg.Wait()

	if verified != 1 {
		t.Fatalf("verified = %d, want exactly one successful delivery", verified)
	}
	if rejected[impl.ErrInvalidRequest] != workers-1 {
		t.Fatalf("rejections = %v, want %d ErrInvalidRequest", rejected, workers-1)
	}
	state, err := a.ConnectionState("conn-1")
	if err != nil || state.Status != impl.AuthVerified {
		t.Fatalf("state = %+v/%v, want verified", state, err)
	}
}

func TestClosedConnectionCannotBeCommitted(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	view := requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	sig := impl.SignTranscript(view.Transcript, "ctx-a")
	if _, err := a.DeliverCertificate("conn-1", "ctx-a", []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 256}}, sig, true, 20); err != nil {
		t.Fatalf("DeliverCertificate failed: %v", err)
	}
	if _, err := a.CloseConnection("conn-1", "peer closed"); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}

	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := a.CommitAuthentication("conn-1")
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, impl.ErrConnectionClosed) {
			t.Fatalf("commit after close error = %v, want ErrConnectionClosed", err)
		}
	}
	state, err := a.ConnectionState("conn-1")
	if err != nil || state.Status != impl.AuthClosed {
		t.Fatalf("state = %+v/%v, want still closed", state, err)
	}
	if stats := a.Stats(); stats.Authenticated != 0 || stats.Closed != 1 {
		t.Fatalf("stats = %+v, want no authenticated connection and one close", stats)
	}
}

func TestResumedConnectionDoesNotReuseAuthentication(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-old", false)
	completeAuth(t, a, "conn-old", "ctx-old")

	state := openConn(t, a, "conn-resumed", true)
	if state.Status != impl.AuthNone || !state.Resumed {
		t.Fatalf("state = %+v, want a resumed but unauthenticated connection", state)
	}
	allowed, err := a.RouteAllowed("conn-resumed", "protected:keys")
	if allowed || !errors.Is(err, impl.ErrAuthRequired) {
		t.Fatalf("protected route = %v/%v, want denied with ErrAuthRequired", allowed, err)
	}
	state, err = a.ConnectionState("conn-resumed")
	if err != nil || state.Status != impl.AuthClosed {
		t.Fatalf("state = %+v/%v, want closed after denied protected route", state, err)
	}
}

func TestStatsRemainStableAfterLaterCalls(t *testing.T) {
	a := newAuth(4, 4, 4096)
	openConn(t, a, "conn-1", false)
	completeAuth(t, a, "conn-1", "ctx-a")

	if _, err := a.CommitAuthentication("conn-1"); !errors.Is(err, impl.ErrAuthCommitted) {
		t.Fatalf("repeated commit error = %v, want ErrAuthCommitted", err)
	}
	if allowed, err := a.RouteAllowed("conn-1", "protected:keys"); err != nil || !allowed {
		t.Fatalf("protected route = %v/%v, want allowed", allowed, err)
	}
	if _, ok, err := a.PendingRequest("conn-1"); err != nil || ok {
		t.Fatalf("pending request = %v/%v, want none", ok, err)
	}
	if _, err := a.CloseConnection("conn-1", "done"); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if stats := a.Stats(); stats.Authenticated != 1 || stats.Requests != 1 || stats.Failures != 0 || stats.Closed != 1 {
		t.Fatalf("stats = %+v, want stable counters", stats)
	}
}

func TestExpireRequestsReturnsSortedIdentifiers(t *testing.T) {
	a := newAuth(2, 4, 4096)
	ids := []string{"conn-z", "conn-10", "conn-2", "conn-a"}
	for _, connID := range ids {
		openConn(t, a, connID, false)
		requestCert(t, a, connID, "ctx-"+connID, 10, 50)
	}
	expired := a.ExpireRequests(50)
	want := []string{"conn-10", "conn-2", "conn-a", "conn-z"}
	if len(expired) != len(want) {
		t.Fatalf("expired = %v, want %v", expired, want)
	}
	for i := range want {
		if expired[i] != want[i] {
			t.Fatalf("expired = %v, want %v", expired, want)
		}
	}
}

func TestCertificateLimitsAcceptExactBoundary(t *testing.T) {
	a := newAuth(1, 2, 300)
	openConn(t, a, "conn-1", false)
	view := requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	chain := []impl.Certificate{
		{Subject: "leaf", Issuer: "ca-root", Bytes: 150},
		{Subject: "intermediate", Issuer: "ca-root", Bytes: 150},
	}
	if _, err := a.DeliverCertificate("conn-1", "ctx-a", chain, impl.SignTranscript(view.Transcript, "ctx-a"), true, 20); err != nil {
		t.Fatalf("exact-limit delivery failed: %v", err)
	}
	if state, err := a.ConnectionState("conn-1"); err != nil || state.Status != impl.AuthVerified {
		t.Fatalf("state = %+v/%v, want verified", state, err)
	}
}

func TestRequestLimitAppliesBeforeCommit(t *testing.T) {
	a := newAuth(1, 4, 4096)
	openConn(t, a, "conn-1", false)
	view := requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	if _, err := a.DeliverCertificate("conn-1", "ctx-a", []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 128}}, impl.SignTranscript(view.Transcript, "ctx-a"), true, 20); err != nil {
		t.Fatalf("DeliverCertificate failed: %v", err)
	}
	if _, err := a.RequestCertificate("conn-1", "ctx-b", []string{"ca-root"}, 30, 90); !errors.Is(err, impl.ErrRequestLimit) {
		t.Fatalf("second request error = %v, want ErrRequestLimit", err)
	}
	if state, err := a.ConnectionState("conn-1"); err != nil || state.Status != impl.AuthClosed {
		t.Fatalf("state = %+v/%v, want closed after request limit", state, err)
	}
}

func TestDeliveryWithoutRequestClosesConnection(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	_, err := a.DeliverCertificate("conn-1", "ctx-a", []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 128}}, impl.SignTranscript("digest", "ctx-a"), true, 10)
	if !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("delivery without request error = %v, want ErrInvalidRequest", err)
	}
	if state, err := a.ConnectionState("conn-1"); err != nil || state.Status != impl.AuthClosed {
		t.Fatalf("state = %+v/%v, want closed", state, err)
	}
}

func TestDeliveryAtDeadlineIsExpired(t *testing.T) {
	a := newAuth(2, 4, 4096)
	openConn(t, a, "conn-1", false)
	view := requestCert(t, a, "conn-1", "ctx-a", 10, 100)
	_, err := a.DeliverCertificate("conn-1", "ctx-a", []impl.Certificate{{Subject: "client", Issuer: "ca-root", Bytes: 128}}, impl.SignTranscript(view.Transcript, "ctx-a"), true, 100)
	if !errors.Is(err, impl.ErrRequestExpired) {
		t.Fatalf("deadline delivery error = %v, want ErrRequestExpired", err)
	}
	if state, err := a.ConnectionState("conn-1"); err != nil || state.Status != impl.AuthClosed {
		t.Fatalf("state = %+v/%v, want closed", state, err)
	}
}

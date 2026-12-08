package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-auth-04"
)

const clientSecret = "shared-secret"

func newCoa() *impl.RadiusCoaSession {
	return impl.NewRadiusCoaSession(impl.CoaConfig{
		MaxPendingPerClient: 10,
		MaxAttributesBytes:  256,
		MaxCandidates:       8,
		ReplayWindow:        30,
	})
}

func setupCoa(t *testing.T) *impl.RadiusCoaSession {
	t.Helper()
	s := newCoa()
	if err := s.RegisterClient(impl.ClientConfig{Address: "10.0.0.1", Secret: clientSecret}); err != nil {
		t.Fatalf("RegisterClient failed: %v", err)
	}
	if _, err := s.RegisterSession(impl.SessionBinding{
		SessionID:  "sess-1",
		User:       "alice",
		NasAddress: "10.0.0.1",
		NasPort:    1812,
		Attributes: []impl.Attribute{{Name: "filter", Value: "basic"}},
	}); err != nil {
		t.Fatalf("RegisterSession failed: %v", err)
	}
	return s
}

func signed(req impl.CoaRequest) impl.CoaRequest {
	req.Authenticator = impl.RequestAuthenticator(clientSecret, req)
	return req
}

func changeRequest(identifier string, generation uint64, attrs []impl.Attribute) impl.CoaRequest {
	return signed(impl.CoaRequest{
		Code:          "change-authorization",
		Identifier:    identifier,
		ClientAddress: "10.0.0.1",
		UserName:      "alice",
		SessionID:     "sess-1",
		NasAddress:    "10.0.0.1",
		NasPort:       1812,
		Attributes:    attrs,
		Generation:    generation,
		ReceivedAt:    10,
	})
}

func disconnectRequest(identifier string, generation uint64, at int64) impl.CoaRequest {
	return signed(impl.CoaRequest{
		Code:          "disconnect",
		Identifier:    identifier,
		ClientAddress: "10.0.0.1",
		UserName:      "alice",
		SessionID:     "sess-1",
		NasAddress:    "10.0.0.1",
		NasPort:       1812,
		Generation:    generation,
		ReceivedAt:    at,
	})
}

func TestRegisterClientValidates(t *testing.T) {
	s := newCoa()
	if err := s.RegisterClient(impl.ClientConfig{Address: "", Secret: clientSecret}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank address error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterClient(impl.ClientConfig{Address: "10.0.0.1", Secret: ""}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank secret error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterClient(impl.ClientConfig{Address: "10.0.0.1", Secret: clientSecret}); err != nil {
		t.Fatalf("RegisterClient failed: %v", err)
	}
	if err := s.RegisterClient(impl.ClientConfig{Address: "10.0.0.1", Secret: "other"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate client error = %v, want ErrInvalidRequest", err)
	}
	if stats := s.Stats(); stats.Clients != 1 {
		t.Fatalf("clients = %d, want 1", stats.Clients)
	}
}

func TestRegisterSessionValidates(t *testing.T) {
	s := newCoa()
	if _, err := s.RegisterSession(impl.SessionBinding{SessionID: "", User: "alice", NasAddress: "10.0.0.1", NasPort: 1812}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.RegisterSession(impl.SessionBinding{SessionID: "sess-1", User: "", NasAddress: "10.0.0.1", NasPort: 1812}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank user error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.RegisterSession(impl.SessionBinding{SessionID: "sess-1", User: "alice", NasAddress: "", NasPort: 1812}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank nas error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.RegisterSession(impl.SessionBinding{SessionID: "sess-1", User: "alice", NasAddress: "10.0.0.1", NasPort: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank port error = %v, want ErrInvalidRequest", err)
	}
	view, err := s.RegisterSession(impl.SessionBinding{
		SessionID:  "sess-1",
		User:       "alice",
		NasAddress: "10.0.0.1",
		NasPort:    1812,
		Attributes: []impl.Attribute{{Name: "filter", Value: "basic"}},
	})
	if err != nil {
		t.Fatalf("RegisterSession failed: %v", err)
	}
	if view.Generation != 1 || view.State != "active" || view.User != "alice" {
		t.Fatalf("view = %+v, want an active generation 1 session", view)
	}
	if _, err := s.RegisterSession(impl.SessionBinding{SessionID: "sess-1", User: "alice", NasAddress: "10.0.0.1", NasPort: 1812}); !errors.Is(err, impl.ErrSessionConflict) {
		t.Fatalf("duplicate session error = %v, want ErrSessionConflict", err)
	}
	if stats := s.Stats(); stats.Sessions != 1 {
		t.Fatalf("sessions = %d, want 1", stats.Sessions)
	}
}

func TestVerifyAuthenticatorChecksSignature(t *testing.T) {
	s := setupCoa(t)
	req := changeRequest("req-1", 1, []impl.Attribute{{Name: "filter", Value: "premium"}})
	ok, err := s.VerifyAuthenticator(req)
	if err != nil || !ok {
		t.Fatalf("VerifyAuthenticator = %v/%v, want true", ok, err)
	}
	req.Identifier = "req-2"
	ok, err = s.VerifyAuthenticator(req)
	if err != nil {
		t.Fatalf("VerifyAuthenticator failed: %v", err)
	}
	if ok {
		t.Fatalf("tampered authenticator verified, want false")
	}
	unknown := changeRequest("req-3", 1, nil)
	unknown.ClientAddress = "10.9.9.9"
	if _, err := s.VerifyAuthenticator(unknown); !errors.Is(err, impl.ErrClientUnknown) {
		t.Fatalf("unknown client verify error = %v, want ErrClientUnknown", err)
	}
}

func TestReceiveUnknownClientIsRejected(t *testing.T) {
	s := setupCoa(t)
	req := changeRequest("req-1", 1, []impl.Attribute{{Name: "filter", Value: "premium"}})
	req.ClientAddress = "10.9.9.9"
	req.Authenticator = impl.RequestAuthenticator(clientSecret, req)
	response, err := s.Receive(req)
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if response.Code != "nack" || response.Reason != "client-unknown" {
		t.Fatalf("response = %+v, want a client-unknown nack", response)
	}
}

func TestReceiveBadAuthenticatorIsRejected(t *testing.T) {
	s := setupCoa(t)
	req := changeRequest("req-1", 1, []impl.Attribute{{Name: "filter", Value: "premium"}})
	req.Authenticator = []byte("forged")
	response, err := s.Receive(req)
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if response.Code != "nack" || response.Reason != "authenticator" {
		t.Fatalf("response = %+v, want an authenticator nack", response)
	}
	view, err := s.Session("sess-1")
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if view.Generation != 1 || len(view.Attributes) != 1 || view.Attributes[0].Value != "basic" {
		t.Fatalf("session = %+v, want the original attributes untouched", view)
	}
}

func TestReceiveNoMatchingSessionIsRejected(t *testing.T) {
	s := setupCoa(t)
	req := changeRequest("req-1", 1, []impl.Attribute{{Name: "filter", Value: "premium"}})
	req.SessionID = "sess-2"
	req.Authenticator = impl.RequestAuthenticator(clientSecret, req)
	response, err := s.Receive(req)
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if response.Code != "nack" || response.Reason != "no-match" {
		t.Fatalf("response = %+v, want a no-match nack", response)
	}
}

func TestReceiveBindsBySessionIdentifier(t *testing.T) {
	s := setupCoa(t)
	if _, err := s.RegisterSession(impl.SessionBinding{
		SessionID:  "sess-2",
		User:       "alice",
		NasAddress: "10.0.0.2",
		NasPort:    1812,
		Attributes: []impl.Attribute{{Name: "filter", Value: "basic"}},
	}); err != nil {
		t.Fatalf("RegisterSession(sess-2) failed: %v", err)
	}
	response, err := s.Receive(changeRequest("req-1", 1, []impl.Attribute{{Name: "filter", Value: "premium"}}))
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if response.Code != "ack" {
		t.Fatalf("response = %+v, want an ack", response)
	}
	first, err := s.Session("sess-1")
	if err != nil {
		t.Fatalf("Session(sess-1) failed: %v", err)
	}
	if first.Generation != 2 || first.Attributes[0].Value != "premium" {
		t.Fatalf("sess-1 = %+v, want the changed session", first)
	}
	second, err := s.Session("sess-2")
	if err != nil {
		t.Fatalf("Session(sess-2) failed: %v", err)
	}
	if second.Generation != 1 || second.Attributes[0].Value != "basic" {
		t.Fatalf("sess-2 = %+v, want the untouched session", second)
	}
}

func TestChangeAuthorizationReplacesAttributes(t *testing.T) {
	s := setupCoa(t)
	attrs := []impl.Attribute{
		{Name: "filter", Value: "premium"},
		{Name: "rate", Value: "100m"},
	}
	response, err := s.Receive(changeRequest("req-1", 1, attrs))
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if response.Code != "ack" || response.Reason != "applied" || response.Generation != 2 {
		t.Fatalf("response = %+v, want an applied ack at generation 2", response)
	}
	view, err := s.Session("sess-1")
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if len(view.Attributes) != 2 || view.Attributes[0].Name != "filter" || view.Attributes[1].Name != "rate" {
		t.Fatalf("attributes = %+v, want exactly the replacement set", view.Attributes)
	}
	if stats := s.Stats(); stats.Acked != 1 || stats.Nacked != 0 {
		t.Fatalf("stats = %+v, want one ack", stats)
	}
}

func TestChangeRejectsStaleGeneration(t *testing.T) {
	s := setupCoa(t)
	response, err := s.Receive(changeRequest("req-1", 0, []impl.Attribute{{Name: "filter", Value: "premium"}}))
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if response.Code != "nack" || response.Reason != "generation" {
		t.Fatalf("response = %+v, want a generation nack", response)
	}
	view, err := s.Session("sess-1")
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if view.Generation != 1 || view.Attributes[0].Value != "basic" {
		t.Fatalf("session = %+v, want the stale request to leave it unchanged", view)
	}
}

func TestDisconnectTerminatesSession(t *testing.T) {
	s := setupCoa(t)
	response, err := s.Receive(disconnectRequest("req-1", 1, 10))
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if response.Code != "ack" || response.Reason != "terminated" {
		t.Fatalf("response = %+v, want a terminated ack", response)
	}
	view, err := s.Session("sess-1")
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if view.State != "terminated" || view.Generation != 2 {
		t.Fatalf("session = %+v, want a terminated generation 2 session", view)
	}
	if stats := s.Stats(); stats.Terminated != 1 {
		t.Fatalf("terminated = %d, want 1", stats.Terminated)
	}
}

func TestDisconnectOnTerminatedSessionRejected(t *testing.T) {
	s := setupCoa(t)
	if _, err := s.Receive(disconnectRequest("req-1", 1, 10)); err != nil {
		t.Fatalf("first disconnect failed: %v", err)
	}
	response, err := s.Receive(disconnectRequest("req-2", 2, 11))
	if err != nil {
		t.Fatalf("second disconnect failed: %v", err)
	}
	if response.Code != "nack" || response.Reason != "terminated" {
		t.Fatalf("response = %+v, want a terminated nack", response)
	}
}

func TestApplyAttributesDirectPath(t *testing.T) {
	s := setupCoa(t)
	view, err := s.ApplyAttributes("sess-1", 1, []impl.Attribute{{Name: "filter", Value: "premium"}})
	if err != nil {
		t.Fatalf("ApplyAttributes failed: %v", err)
	}
	if view.Generation != 2 || view.Attributes[0].Value != "premium" {
		t.Fatalf("view = %+v, want a generation 2 session with the new attribute", view)
	}
	if _, err := s.ApplyAttributes("sess-1", 1, []impl.Attribute{{Name: "filter", Value: "other"}}); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale generation error = %v, want ErrGenerationStale", err)
	}
}

func TestApplyAttributesUnknownOrTerminated(t *testing.T) {
	s := setupCoa(t)
	if _, err := s.ApplyAttributes("ghost", 1, nil); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown session error = %v, want ErrSessionUnknown", err)
	}
	if _, err := s.Terminate("sess-1", 1); err != nil {
		t.Fatalf("Terminate failed: %v", err)
	}
	if _, err := s.ApplyAttributes("sess-1", 2, []impl.Attribute{{Name: "filter", Value: "premium"}}); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("terminated session error = %v, want ErrSessionTerminated", err)
	}
}

func TestReceiveRejectsOversizedAttributes(t *testing.T) {
	s := setupCoa(t)
	big := impl.Attribute{Name: "filter", Value: string(make([]byte, 300))}
	response, err := s.Receive(changeRequest("req-1", 1, []impl.Attribute{big}))
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if response.Code != "nack" || response.Reason != "attributes" {
		t.Fatalf("response = %+v, want an attribute nack", response)
	}
	view, err := s.Session("sess-1")
	if err != nil || view.Generation != 1 {
		t.Fatalf("session = %+v/%v, want the original generation", view, err)
	}
}

func TestStatsAndReplayCache(t *testing.T) {
	s := setupCoa(t)
	if _, err := s.Receive(changeRequest("req-ok", 1, []impl.Attribute{{Name: "filter", Value: "premium"}})); err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if _, err := s.Receive(changeRequest("req-stale", 1, []impl.Attribute{{Name: "filter", Value: "basic"}})); err != nil {
		t.Fatalf("stale Receive failed: %v", err)
	}
	stats := s.Stats()
	if stats.Clients != 1 || stats.Sessions != 1 || stats.Acked != 1 || stats.Nacked != 1 {
		t.Fatalf("stats = %+v, want one client, one session, one ack and one nack", stats)
	}
	cached, ok, err := s.Replay("req-ok")
	if err != nil || !ok {
		t.Fatalf("Replay(req-ok) = %+v/%v/%v, want the cached answer", cached, ok, err)
	}
	if cached.Code != "ack" || cached.Identifier != "req-ok" {
		t.Fatalf("cached = %+v, want the original ack", cached)
	}
	if _, ok, err := s.Replay("req-unknown"); err != nil || ok {
		t.Fatalf("Replay(req-unknown) ok = %v/%v, want false", ok, err)
	}
}

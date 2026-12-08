package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-auth-10"
)

const (
	testService = "fileservice"
	testRealm   = "EXAMPLE.ORG"
	testTGTKey  = "session-key-1"
)

func newKerberosExchange(cfg impl.KerberosConfig) *impl.KerberosUserToUser {
	return impl.NewKerberosUserToUser(cfg)
}

func kerberosConfig() impl.KerberosConfig {
	return impl.KerberosConfig{
		ClockSkew:            10,
		MaxTicketLife:        100,
		ReplayRetention:      500,
		MaxAdditionalTickets: 1,
	}
}

func serviceTicket(service, ticketID, realm string, issuedAt, expiresAt int64) impl.ServiceTGT {
	return impl.ServiceTGT{
		Service:      service,
		TicketID:     ticketID,
		SessionKeyID: testTGTKey,
		Realm:        realm,
		IssuedAt:     issuedAt,
		ExpiresAt:    expiresAt,
	}
}

func mustKerberosService(t *testing.T, exchange *impl.KerberosUserToUser, service string, tgt impl.ServiceTGT) {
	t.Helper()
	if err := exchange.RegisterService(service, tgt); err != nil {
		t.Fatalf("RegisterService(%q) failed: %v", service, err)
	}
}

func mustKerberosTicket(t *testing.T, exchange *impl.KerberosUserToUser, service, client string) impl.EncodedServiceTicket {
	t.Helper()
	tgt, err := exchange.Service(service)
	if err != nil {
		t.Fatalf("Service(%q) failed: %v", service, err)
	}
	ticket, err := exchange.IssueServiceTicket(service, client, []string{tgt.TicketID})
	if err != nil {
		t.Fatalf("IssueServiceTicket(%q) failed: %v", service, err)
	}
	return ticket
}

func kerberosRequest(service, ticketID, authID, client, realm, subKey string, at int64) impl.AppRequest {
	return impl.AppRequest{
		Service:         service,
		TicketID:        ticketID,
		AuthenticatorID: authID,
		Client:          client,
		ClientRealm:     realm,
		SubKey:          subKey,
		AuthenticatorAt: at,
	}
}

func TestKerberosConfigValidation(t *testing.T) {
	cases := []impl.KerberosConfig{
		{ClockSkew: 0, MaxTicketLife: 100, ReplayRetention: 500, MaxAdditionalTickets: 1},
		{ClockSkew: 10, MaxTicketLife: 0, ReplayRetention: 500, MaxAdditionalTickets: 1},
		{ClockSkew: 10, MaxTicketLife: 100, ReplayRetention: 0, MaxAdditionalTickets: 1},
		{ClockSkew: 10, MaxTicketLife: 100, ReplayRetention: 500, MaxAdditionalTickets: 0},
		{ClockSkew: 10, MaxTicketLife: 100, ReplayRetention: 500, MaxAdditionalTickets: 2},
	}
	for index, cfg := range cases {
		exchange := newKerberosExchange(cfg)
		err := exchange.RegisterService(testService, serviceTicket(testService, "tgt-1", testRealm, 0, 100))
		if !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d: RegisterService error = %v, want ErrInvalidRequest", index, err)
		}
	}
}

func TestKerberosSetTickMovesForwardOnly(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.SetTick(20); err != nil {
		t.Fatalf("SetTick(20) failed: %v", err)
	}
	if exchange.Tick() != 20 {
		t.Fatalf("Tick() = %d, want 20", exchange.Tick())
	}
	if err := exchange.SetTick(19); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("backward SetTick error = %v, want ErrInvalidRequest", err)
	}
	if exchange.Tick() != 20 {
		t.Fatalf("Tick() after backward move = %d, want 20", exchange.Tick())
	}
	if err := exchange.SetTick(20); err != nil {
		t.Fatalf("SetTick to the same instant failed: %v", err)
	}
}

func TestRegisterServiceValidation(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.RegisterService("", serviceTicket("", "tgt-1", testRealm, 0, 100)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank service error = %v, want ErrInvalidRequest", err)
	}
	mismatch := serviceTicket("otherservice", "tgt-1", testRealm, 0, 100)
	if err := exchange.RegisterService(testService, mismatch); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("service mismatch error = %v, want ErrInvalidRequest", err)
	}
	blankTicket := serviceTicket(testService, "", testRealm, 0, 100)
	if err := exchange.RegisterService(testService, blankTicket); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank ticket error = %v, want ErrInvalidRequest", err)
	}
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 100))
	if err := exchange.RegisterService(testService, serviceTicket(testService, "tgt-2", testRealm, 0, 100)); !errors.Is(err, impl.ErrServiceExists) {
		t.Fatalf("duplicate service error = %v, want ErrServiceExists", err)
	}
	stored, err := exchange.Service(testService)
	if err != nil {
		t.Fatalf("Service() failed: %v", err)
	}
	if stored.TicketID != "tgt-1" || stored.SessionKeyID != testTGTKey {
		t.Fatalf("stored tgt = %+v, want tgt-1 with the session key", stored)
	}
	if _, err := exchange.Service("ghost"); !errors.Is(err, impl.ErrServiceUnknown) {
		t.Fatalf("unknown service lookup error = %v, want ErrServiceUnknown", err)
	}
	if _, err := exchange.IssueServiceTicket("ghost", "alice", []string{"tgt-1"}); !errors.Is(err, impl.ErrServiceUnknown) {
		t.Fatalf("unknown service issue error = %v, want ErrServiceUnknown", err)
	}
}

func TestRegisterServiceRejectsInvalidLifetime(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.RegisterService(testService, serviceTicket(testService, "tgt-zero", testRealm, 10, 10)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero lifetime ticket error = %v, want ErrInvalidRequest", err)
	}
	if err := exchange.RegisterService(testService, serviceTicket(testService, "tgt-back", testRealm, 10, 5)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("backwards lifetime ticket error = %v, want ErrInvalidRequest", err)
	}
}

func TestIssueServiceTicketRequiresAdditionalTicket(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 1000))
	if _, err := exchange.IssueServiceTicket(testService, "alice", nil); !errors.Is(err, impl.ErrAdditionalTicketRequired) {
		t.Fatalf("empty additional tickets error = %v, want ErrAdditionalTicketRequired", err)
	}
	if _, err := exchange.IssueServiceTicket(testService, "alice", []string{"ghost-ticket"}); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("unknown additional ticket error = %v, want ErrTicketUnknown", err)
	}
}

func TestIssueServiceTicketWrapsWithTGTSessionKey(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 1000))
	first := mustKerberosTicket(t, exchange, testService, "alice")
	if first.EncryptedWith != testTGTKey || first.SessionKeyID != testTGTKey {
		t.Fatalf("ticket = %+v, want wrapping with the service tgt session key", first)
	}
	if first.Service != testService || first.Client != "alice" || first.IssuedAt != 10 || first.ExpiresAt != 110 {
		t.Fatalf("ticket fields = %+v, want a ticket from 10 to 110", first)
	}
	second := mustKerberosTicket(t, exchange, testService, "bob")
	if second.TicketID == first.TicketID || second.TicketID == "" {
		t.Fatalf("ticket ids = %q and %q, want distinct values", first.TicketID, second.TicketID)
	}
	if stats := exchange.Stats(); stats.TicketsIssued != 2 {
		t.Fatalf("tickets issued = %d, want 2", stats.TicketsIssued)
	}
}

func TestIssueServiceTicketRejectsExpiredTGT(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 50))
	if err := exchange.SetTick(100); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	if _, err := exchange.IssueServiceTicket(testService, "alice", []string{"tgt-1"}); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("expired tgt error = %v, want ErrTicketExpired", err)
	}
	if stats := exchange.Stats(); stats.Expired == 0 || stats.TicketsIssued != 0 {
		t.Fatalf("stats = %+v, want an expiry and no issued ticket", stats)
	}
}

func TestSubmitRejectsRealmMismatch(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 1000))
	ticket := mustKerberosTicket(t, exchange, testService, "alice")
	request := kerberosRequest(testService, ticket.TicketID, "auth-1", "alice", "OTHER.ORG", "subkey-1", 10)
	if _, err := exchange.SubmitAppRequest(request); !errors.Is(err, impl.ErrRealmMismatch) {
		t.Fatalf("realm mismatch error = %v, want ErrRealmMismatch", err)
	}
}

func TestSubmitRequiresKnownTicket(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 1000))
	request := kerberosRequest(testService, "ghost-ticket", "auth-1", "alice", testRealm, "subkey-1", 0)
	if _, err := exchange.SubmitAppRequest(request); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("unknown ticket error = %v, want ErrTicketUnknown", err)
	}
}

func TestSubmitEstablishesSession(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 1000))
	ticket := mustKerberosTicket(t, exchange, testService, "alice")
	session, err := exchange.SubmitAppRequest(kerberosRequest(testService, ticket.TicketID, "auth-1", "alice", testRealm, "subkey-1", 10))
	if err != nil {
		t.Fatalf("SubmitAppRequest failed: %v", err)
	}
	if session.ID == "" || session.Service != testService || session.Client != "alice" || session.TicketID != ticket.TicketID {
		t.Fatalf("session = %+v, want a session for alice on the ticket", session)
	}
	if session.EstablishedAt != 10 {
		t.Fatalf("session state = %+v, want a session established at 10", session)
	}
	stored, err := exchange.Session(session.ID)
	if err != nil {
		t.Fatalf("Session() failed: %v", err)
	}
	if stored.ID != session.ID {
		t.Fatalf("stored session = %+v, want session %q", stored, session.ID)
	}
	if exchange.ReplayCacheSize() != 1 {
		t.Fatalf("replay cache size = %d, want 1", exchange.ReplayCacheSize())
	}
	if stats := exchange.Stats(); stats.Sessions != 1 {
		t.Fatalf("sessions = %d, want 1", stats.Sessions)
	}
}

func TestSubmitRejectsAuthenticatorReplay(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 1000))
	ticket := mustKerberosTicket(t, exchange, testService, "alice")
	if _, err := exchange.SubmitAppRequest(kerberosRequest(testService, ticket.TicketID, "auth-1", "alice", testRealm, "subkey-1", 10)); err != nil {
		t.Fatalf("first SubmitAppRequest failed: %v", err)
	}
	second := kerberosRequest(testService, ticket.TicketID, "auth-1", "alice", testRealm, "subkey-2", 10)
	if _, err := exchange.SubmitAppRequest(second); !errors.Is(err, impl.ErrAuthenticatorReplay) {
		t.Fatalf("replayed authenticator error = %v, want ErrAuthenticatorReplay", err)
	}
	if exchange.ReplayCacheSize() != 1 {
		t.Fatalf("replay cache size = %d, want 1", exchange.ReplayCacheSize())
	}
	if stats := exchange.Stats(); stats.Replays != 1 || stats.Sessions != 1 {
		t.Fatalf("stats = %+v, want one replay and one session", stats)
	}
}

func TestSubmitRejectsClockSkew(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.SetTick(50); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 1000))
	ticket := mustKerberosTicket(t, exchange, testService, "alice")
	old := kerberosRequest(testService, ticket.TicketID, "auth-old", "alice", testRealm, "subkey-1", 30)
	if _, err := exchange.SubmitAppRequest(old); !errors.Is(err, impl.ErrClockSkew) {
		t.Fatalf("old authenticator error = %v, want ErrClockSkew", err)
	}
	future := kerberosRequest(testService, ticket.TicketID, "auth-future", "alice", testRealm, "subkey-2", 80)
	if _, err := exchange.SubmitAppRequest(future); !errors.Is(err, impl.ErrClockSkew) {
		t.Fatalf("future authenticator error = %v, want ErrClockSkew", err)
	}
	edge := kerberosRequest(testService, ticket.TicketID, "auth-edge", "alice", testRealm, "subkey-3", 40)
	if _, err := exchange.SubmitAppRequest(edge); err != nil {
		t.Fatalf("authenticator at the skew edge failed: %v", err)
	}
}

func TestConfirmSubKeyCompletesSession(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 1000))
	first := mustKerberosTicket(t, exchange, testService, "alice")
	session, err := exchange.SubmitAppRequest(kerberosRequest(testService, first.TicketID, "auth-1", "alice", testRealm, "subkey-1", 10))
	if err != nil {
		t.Fatalf("SubmitAppRequest failed: %v", err)
	}
	reply, err := exchange.SubKeyReply(session.ID)
	if err != nil {
		t.Fatalf("SubKeyReply failed: %v", err)
	}
	if reply == "" {
		t.Fatalf("sub key reply is empty")
	}
	confirmed, err := exchange.ConfirmSubKey(session.ID, reply)
	if err != nil {
		t.Fatalf("ConfirmSubKey failed: %v", err)
	}
	if !confirmed.SubKeyConfirmed {
		t.Fatalf("session = %+v, want a confirmed session", confirmed)
	}
	if _, err := exchange.ConfirmSubKey(session.ID, reply); !errors.Is(err, impl.ErrAlreadyConfirmed) {
		t.Fatalf("second confirmation error = %v, want ErrAlreadyConfirmed", err)
	}
	second := mustKerberosTicket(t, exchange, testService, "bob")
	other, err := exchange.SubmitAppRequest(kerberosRequest(testService, second.TicketID, "auth-2", "bob", testRealm, "subkey-2", 10))
	if err != nil {
		t.Fatalf("second SubmitAppRequest failed: %v", err)
	}
	if _, err := exchange.ConfirmSubKey(other.ID, "bogus-reply"); !errors.Is(err, impl.ErrSubKeyMismatch) {
		t.Fatalf("wrong sub key reply error = %v, want ErrSubKeyMismatch", err)
	}
	if _, err := exchange.ConfirmSubKey("missing-session", "x"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown session error = %v, want ErrSessionUnknown", err)
	}
	if stats := exchange.Stats(); stats.Confirmations != 1 {
		t.Fatalf("confirmations = %d, want 1", stats.Confirmations)
	}
}

func TestSnapshotRestoreKeepsReplayCacheAndSessions(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 1000))
	ticket := mustKerberosTicket(t, exchange, testService, "alice")
	session, err := exchange.SubmitAppRequest(kerberosRequest(testService, ticket.TicketID, "auth-1", "alice", testRealm, "subkey-1", 10))
	if err != nil {
		t.Fatalf("SubmitAppRequest failed: %v", err)
	}
	reply, err := exchange.SubKeyReply(session.ID)
	if err != nil {
		t.Fatalf("SubKeyReply failed: %v", err)
	}
	data, err := exchange.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newKerberosExchange(kerberosConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Tick() != 10 {
		t.Fatalf("restored tick = %d, want 10", restored.Tick())
	}
	replay := kerberosRequest(testService, ticket.TicketID, "auth-1", "alice", testRealm, "subkey-2", 10)
	if _, err := restored.SubmitAppRequest(replay); !errors.Is(err, impl.ErrAuthenticatorReplay) {
		t.Fatalf("replay after restore error = %v, want ErrAuthenticatorReplay", err)
	}
	stored, err := restored.Session(session.ID)
	if err != nil {
		t.Fatalf("restored Session() failed: %v", err)
	}
	if stored.Client != "alice" || stored.TicketID != ticket.TicketID {
		t.Fatalf("restored session = %+v, want a session for alice on the ticket", stored)
	}
	restoredReply, err := restored.SubKeyReply(session.ID)
	if err != nil || restoredReply != reply {
		t.Fatalf("restored sub key reply = %q/%v, want %q", restoredReply, err, reply)
	}
	if _, err := restored.ConfirmSubKey(session.ID, restoredReply); err != nil {
		t.Fatalf("ConfirmSubKey after restore failed: %v", err)
	}
	stats := restored.Stats()
	if stats.Sessions != 1 || stats.Replays != 1 || stats.Confirmations != 1 || stats.TicketsIssued != 1 {
		t.Fatalf("restored stats = %+v, want one session, replay, confirmation and ticket", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	exchange := newKerberosExchange(kerberosConfig())
	if err := exchange.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustKerberosService(t, exchange, testService, serviceTicket(testService, "tgt-1", testRealm, 0, 1000))
	if err := exchange.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := exchange.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage Restore error = %v, want ErrBadSnapshot", err)
	}
	ticket := mustKerberosTicket(t, exchange, testService, "alice")
	if _, err := exchange.SubmitAppRequest(kerberosRequest(testService, ticket.TicketID, "auth-after", "alice", testRealm, "subkey-after", 10)); err != nil {
		t.Fatalf("SubmitAppRequest after rejected restore failed: %v", err)
	}
}

package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-auth-10"
)

const kerberosAcceptanceRequests = 2000

func acceptanceConfig() impl.KerberosConfig {
	return impl.KerberosConfig{
		ClockSkew:            10,
		MaxTicketLife:        1_000_000,
		ReplayRetention:      100_000,
		MaxAdditionalTickets: 1,
	}
}

func newAcceptanceExchange(t *testing.T) *impl.KerberosUserToUser {
	t.Helper()
	exchange := impl.NewKerberosUserToUser(acceptanceConfig())
	if err := exchange.SetTick(10_000); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mainTGT := impl.ServiceTGT{
		Service:      testService,
		TicketID:     "accept-tgt-main",
		SessionKeyID: "accept-main-key",
		Realm:        testRealm,
		IssuedAt:     0,
		ExpiresAt:    10_000_000,
	}
	otherTGT := impl.ServiceTGT{
		Service:      "accept-other-service",
		TicketID:     "accept-tgt-other",
		SessionKeyID: "accept-other-key",
		Realm:        testRealm,
		IssuedAt:     0,
		ExpiresAt:    10_000_000,
	}
	if err := exchange.RegisterService(testService, mainTGT); err != nil {
		t.Fatalf("RegisterService(main) failed: %v", err)
	}
	if err := exchange.RegisterService("accept-other-service", otherTGT); err != nil {
		t.Fatalf("RegisterService(other) failed: %v", err)
	}
	return exchange
}

func acceptanceTicket(t *testing.T, exchange *impl.KerberosUserToUser) impl.EncodedServiceTicket {
	t.Helper()
	ticket, err := exchange.IssueServiceTicket(testService, "accept-client", []string{"accept-tgt-main"})
	if err != nil {
		t.Fatalf("IssueServiceTicket failed: %v", err)
	}
	return ticket
}

func acceptanceAppRequest(ticketID, authID, subKey string, at int64) impl.AppRequest {
	return kerberosRequest(testService, ticketID, authID, "accept-client", testRealm, subKey, at)
}

func TestAcceptanceAttackClassesEach2000AreFullyRejected(t *testing.T) {
	exchange := newAcceptanceExchange(t)
	ticket := acceptanceTicket(t, exchange)
	now := exchange.Tick()
	skew := acceptanceConfig().ClockSkew

	clockRejected := 0
	for index := 0; index < kerberosAcceptanceRequests; index++ {
		var at int64
		if index%2 == 0 {
			at = now - skew - 1 - int64(index)
		} else {
			at = now + skew + 1 + int64(index)
		}
		request := acceptanceAppRequest(ticket.TicketID, fmt.Sprintf("accept-clock-%04d", index), "clock-subkey", at)
		if _, err := exchange.SubmitAppRequest(request); !errors.Is(err, impl.ErrClockSkew) {
			t.Fatalf("clock request %d error = %v, want ErrClockSkew", index, err)
		}
		clockRejected++
	}
	if stats := exchange.Stats(); stats.Sessions != 0 {
		t.Fatalf("clock class created %d sessions, want 0", stats.Sessions)
	}

	duplicateRequest := acceptanceAppRequest(ticket.TicketID, "accept-duplicate-auth", "duplicate-subkey", now)
	firstSession, err := exchange.SubmitAppRequest(duplicateRequest)
	if err != nil {
		t.Fatalf("baseline duplicate request failed: %v", err)
	}
	if firstSession.SubKeyConfirmed {
		t.Fatal("SubmitAppRequest must not mark mutual authentication confirmed before ConfirmSubKey")
	}

	replayRejected := 0
	for index := 0; index < kerberosAcceptanceRequests; index++ {
		if _, err := exchange.SubmitAppRequest(duplicateRequest); !errors.Is(err, impl.ErrAuthenticatorReplay) {
			t.Fatalf("replay %d error = %v, want ErrAuthenticatorReplay", index, err)
		}
		replayRejected++
	}
	if size := exchange.ReplayCacheSize(); size != 1 {
		t.Fatalf("replay cache size after duplicate class = %d, want 1", size)
	}
	if stats := exchange.Stats(); stats.Replays != kerberosAcceptanceRequests || stats.Sessions != 1 {
		t.Fatalf("duplicate stats = %+v, want %d replays and 1 session", stats, kerberosAcceptanceRequests)
	}

	multiAdditionalRejected := 0
	for index := 0; index < kerberosAcceptanceRequests; index++ {
		_, err := exchange.IssueServiceTicket(
			testService,
			fmt.Sprintf("multi-extra-client-%04d", index),
			[]string{"accept-tgt-main", "accept-tgt-other"},
		)
		if !errors.Is(err, impl.ErrAdditionalTicketBudget) {
			t.Fatalf("two additional tickets %d error = %v, want ErrAdditionalTicketBudget", index, err)
		}
		multiAdditionalRejected++
	}

	crossServiceRejected := 0
	for index := 0; index < kerberosAcceptanceRequests; index++ {
		_, err := exchange.IssueServiceTicket(
			testService,
			fmt.Sprintf("cross-service-client-%04d", index),
			[]string{"accept-tgt-other"},
		)
		if !errors.Is(err, impl.ErrTicketNotServiceTGT) {
			t.Fatalf("cross-service additional ticket %d error = %v, want ErrTicketNotServiceTGT", index, err)
		}
		crossServiceRejected++
	}

	if size := exchange.ReplayCacheSize(); size != 1 {
		t.Fatalf("final replay cache size = %d, want exactly one duplicate authenticator entry", size)
	}
	stats := exchange.Stats()
	if stats.TicketsIssued != 1 {
		t.Fatalf("tickets issued = %d, want only the baseline ticket", stats.TicketsIssued)
	}
	if stats.Sessions != 1 {
		t.Fatalf("sessions = %d, want exactly one baseline session", stats.Sessions)
	}

	t.Logf(
		"ACCEPTANCE attack gates: clock=%d/%d replay=%d/%d multi-additional=%d/%d cross-service=%d/%d cache_size=%d sessions=%d stats=%+v",
		clockRejected, kerberosAcceptanceRequests,
		replayRejected, kerberosAcceptanceRequests,
		multiAdditionalRejected, kerberosAcceptanceRequests,
		crossServiceRejected, kerberosAcceptanceRequests,
		exchange.ReplayCacheSize(), stats.Sessions, stats,
	)
}

func TestAcceptanceCacheHasOneEntryPerUniqueAuthenticator(t *testing.T) {
	exchange := newAcceptanceExchange(t)
	ticket := acceptanceTicket(t, exchange)
	now := exchange.Tick()

	for index := 0; index < kerberosAcceptanceRequests; index++ {
		authID := fmt.Sprintf("occupancy-auth-%05d", index)
		request := acceptanceAppRequest(ticket.TicketID, authID, fmt.Sprintf("occupancy-sub-%05d", index), now)
		session, err := exchange.SubmitAppRequest(request)
		if err != nil {
			t.Fatalf("unique request %d failed: %v", index, err)
		}
		if session.ID == "" {
			t.Fatalf("unique request %d returned empty session ID", index)
		}
	}
	if size := exchange.ReplayCacheSize(); size != kerberosAcceptanceRequests {
		t.Fatalf("cache size = %d, want %d entries", size, kerberosAcceptanceRequests)
	}
	if stats := exchange.Stats(); stats.Sessions != kerberosAcceptanceRequests {
		t.Fatalf("sessions = %d, want %d", stats.Sessions, kerberosAcceptanceRequests)
	}

	for index := 0; index < kerberosAcceptanceRequests; index++ {
		authID := fmt.Sprintf("occupancy-auth-%05d", index)
		request := acceptanceAppRequest(ticket.TicketID, authID, fmt.Sprintf("occupancy-sub-%05d", index), now)
		if _, err := exchange.SubmitAppRequest(request); !errors.Is(err, impl.ErrAuthenticatorReplay) {
			t.Fatalf("sampled replay %d error = %v, want ErrAuthenticatorReplay", index, err)
		}
	}
	if size := exchange.ReplayCacheSize(); size != kerberosAcceptanceRequests {
		t.Fatalf("after replay sampling cache size = %d, want %d", size, kerberosAcceptanceRequests)
	}
	if stats := exchange.Stats(); stats.Replays != kerberosAcceptanceRequests {
		t.Fatalf("replays = %d, want %d", stats.Replays, kerberosAcceptanceRequests)
	}
}

type acceptanceSubmitResult struct {
	session impl.Session
	err     error
}

func TestAcceptanceConcurrentSameAuthenticatorConsumedOnce(t *testing.T) {
	exchange := newAcceptanceExchange(t)
	ticket := acceptanceTicket(t, exchange)
	request := acceptanceAppRequest(ticket.TicketID, "concurrent-same-auth", "concurrent-subkey", exchange.Tick())

	const workers = 128
	start := make(chan struct{})
	results := make(chan acceptanceSubmitResult, workers)
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			session, err := exchange.SubmitAppRequest(request)
			results <- acceptanceSubmitResult{session: session, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	successes := 0
	replays := 0
	var winner impl.Session
	for result := range results {
		switch {
		case result.err == nil:
			successes++
			winner = result.session
		case errors.Is(result.err, impl.ErrAuthenticatorReplay):
			replays++
		default:
			t.Fatalf("concurrent submit unexpected error: %v", result.err)
		}
	}
	if successes != 1 || replays != workers-1 {
		t.Fatalf("concurrent verdict success=%d replay=%d, want 1 and %d", successes, replays, workers-1)
	}
	if size := exchange.ReplayCacheSize(); size != 1 {
		t.Fatalf("cache size = %d, want 1", size)
	}
	if stats := exchange.Stats(); stats.Sessions != 1 || stats.Replays != workers-1 {
		t.Fatalf("stats = %+v, want one session and %d replays", stats, workers-1)
	}

	reply, err := exchange.SubKeyReply(winner.ID)
	if err != nil || reply == "" {
		t.Fatalf("SubKeyReply(%s) = %q/%v", winner.ID, reply, err)
	}
	const confirmWorkers = 64
	confirmResults := make(chan error, confirmWorkers)
	var confirmWG sync.WaitGroup
	for worker := 0; worker < confirmWorkers; worker++ {
		confirmWG.Add(1)
		go func() {
			defer confirmWG.Done()
			_, err := exchange.ConfirmSubKey(winner.ID, reply)
			confirmResults <- err
		}()
	}
	confirmWG.Wait()
	close(confirmResults)
	confirmed := 0
	already := 0
	for err := range confirmResults {
		switch {
		case err == nil:
			confirmed++
		case errors.Is(err, impl.ErrAlreadyConfirmed):
			already++
		default:
			t.Fatalf("concurrent confirmation unexpected error: %v", err)
		}
	}
	if confirmed != 1 || already != confirmWorkers-1 {
		t.Fatalf("concurrent confirm confirmed=%d already=%d, want 1 and %d", confirmed, already, confirmWorkers-1)
	}
	if stats := exchange.Stats(); stats.Confirmations != 1 {
		t.Fatalf("confirmations = %d, want 1", stats.Confirmations)
	}

	const uniqueWork = 2000
	var uniqueWG sync.WaitGroup
	uniqueErrors := make(chan error, uniqueWork)
	for index := 0; index < uniqueWork; index++ {
		uniqueWG.Add(1)
		go func(index int) {
			defer uniqueWG.Done()
			request := acceptanceAppRequest(
				ticket.TicketID,
				fmt.Sprintf("concurrent-unique-%05d", index),
				fmt.Sprintf("concurrent-unique-sub-%05d", index),
				exchange.Tick(),
			)
			_, err := exchange.SubmitAppRequest(request)
			uniqueErrors <- err
		}(index)
	}
	uniqueWG.Wait()
	close(uniqueErrors)
	for err := range uniqueErrors {
		if err != nil {
			t.Fatalf("concurrent unique request failed: %v", err)
		}
	}
	if size := exchange.ReplayCacheSize(); size != 1+uniqueWork {
		t.Fatalf("cache size after unique concurrency = %d, want %d", size, 1+uniqueWork)
	}
	if stats := exchange.Stats(); stats.Sessions != 1+uniqueWork {
		t.Fatalf("sessions after unique concurrency = %d, want %d", stats.Sessions, 1+uniqueWork)
	}
}

func TestAcceptanceBoundariesTTLAndShortTGTRemainingLife(t *testing.T) {
	exchange := newAcceptanceExchange(t)
	ticket := acceptanceTicket(t, exchange)
	now := exchange.Tick()

	oldEdge := acceptanceAppRequest(ticket.TicketID, "skew-old-edge", "edge-sub", now-10)
	if _, err := exchange.SubmitAppRequest(oldEdge); err != nil {
		t.Fatalf("old skew edge failed: %v", err)
	}
	futureEdge := acceptanceAppRequest(ticket.TicketID, "skew-future-edge", "edge-sub", now+10)
	if _, err := exchange.SubmitAppRequest(futureEdge); err != nil {
		t.Fatalf("future skew edge failed: %v", err)
	}
	outside := acceptanceAppRequest(ticket.TicketID, "skew-outside", "edge-sub", now-11)
	if _, err := exchange.SubmitAppRequest(outside); !errors.Is(err, impl.ErrClockSkew) {
		t.Fatalf("outside skew error = %v, want ErrClockSkew", err)
	}

	ttlConfig := acceptanceConfig()
	ttlConfig.ClockSkew = 1000
	ttlConfig.ReplayRetention = 100
	ttlExchange := impl.NewKerberosUserToUser(ttlConfig)
	ttlTGT := impl.ServiceTGT{
		Service:      testService,
		TicketID:     "ttl-tgt",
		SessionKeyID: "ttl-key",
		Realm:        testRealm,
		IssuedAt:     0,
		ExpiresAt:    1_000_000,
	}
	if err := ttlExchange.RegisterService(testService, ttlTGT); err != nil {
		t.Fatalf("TTL register failed: %v", err)
	}
	ttlTicket, err := ttlExchange.IssueServiceTicket(testService, "accept-client", []string{"ttl-tgt"})
	if err != nil {
		t.Fatalf("TTL ticket failed: %v", err)
	}
	ttlRequest := acceptanceAppRequest(ttlTicket.TicketID, "ttl-auth", "ttl-sub", 0)
	if _, err := ttlExchange.SubmitAppRequest(ttlRequest); err != nil {
		t.Fatalf("TTL first submit failed: %v", err)
	}
	if err := ttlExchange.SetTick(100); err != nil {
		t.Fatalf("TTL SetTick(100) failed: %v", err)
	}
	if size := ttlExchange.ReplayCacheSize(); size != 1 {
		t.Fatalf("at retention boundary cache size = %d, want 1", size)
	}
	if _, err := ttlExchange.SubmitAppRequest(ttlRequest); !errors.Is(err, impl.ErrAuthenticatorReplay) {
		t.Fatalf("replay at retention boundary error = %v, want ErrAuthenticatorReplay", err)
	}
	if err := ttlExchange.SetTick(101); err != nil {
		t.Fatalf("TTL SetTick(101) failed: %v", err)
	}
	if size := ttlExchange.ReplayCacheSize(); size != 0 {
		t.Fatalf("after retention cache size = %d, want 0", size)
	}

	lifeConfig := kerberosConfig()
	lifeExchange := impl.NewKerberosUserToUser(lifeConfig)
	if err := lifeExchange.SetTick(10); err != nil {
		t.Fatalf("life SetTick failed: %v", err)
	}
	shortTGT := serviceTicket(testService, "short-tgt", testRealm, 0, 50)
	if err := lifeExchange.RegisterService(testService, shortTGT); err != nil {
		t.Fatalf("short TGT register failed: %v", err)
	}
	shortTicket, err := lifeExchange.IssueServiceTicket(testService, "alice", []string{"short-tgt"})
	if err != nil {
		t.Fatalf("short TGT issue failed: %v", err)
	}
	if shortTicket.IssuedAt != 10 || shortTicket.ExpiresAt != 50 {
		t.Fatalf("short ticket lifetime = %d..%d, want 10..50 (TGT remaining wins)", shortTicket.IssuedAt, shortTicket.ExpiresAt)
	}
	if err := lifeExchange.SetTick(50); err != nil {
		t.Fatalf("life SetTick(50) failed: %v", err)
	}
	boundaryRequest := kerberosRequest(testService, shortTicket.TicketID, "life-boundary-auth", "alice", testRealm, "life-sub", 50)
	if _, err := lifeExchange.SubmitAppRequest(boundaryRequest); err != nil {
		t.Fatalf("ticket expiry boundary submit failed: %v", err)
	}
	if err := lifeExchange.SetTick(51); err != nil {
		t.Fatalf("life SetTick(51) failed: %v", err)
	}
	expiredRequest := kerberosRequest(testService, shortTicket.TicketID, "life-expired-auth", "alice", testRealm, "life-sub", 51)
	if _, err := lifeExchange.SubmitAppRequest(expiredRequest); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("expired ticket error = %v, want ErrTicketExpired", err)
	}

	emptyExchange := impl.NewKerberosUserToUser(acceptanceConfig())
	if _, err := emptyExchange.SubmitAppRequest(impl.AppRequest{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := emptyExchange.ConfirmSubKey("", ""); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("empty confirmation error = %v, want ErrSessionUnknown", err)
	}
}

func TestAcceptanceSnapshotRoundTripUnderReplayAndConfirmation(t *testing.T) {
	exchange := newAcceptanceExchange(t)
	ticket := acceptanceTicket(t, exchange)
	request := acceptanceAppRequest(ticket.TicketID, "snapshot-accept-auth", "snapshot-accept-sub", exchange.Tick())
	session, err := exchange.SubmitAppRequest(request)
	if err != nil {
		t.Fatalf("snapshot baseline submit failed: %v", err)
	}
	reply, err := exchange.SubKeyReply(session.ID)
	if err != nil {
		t.Fatalf("SubKeyReply failed: %v", err)
	}
	data, err := exchange.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := impl.NewKerberosUserToUser(acceptanceConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.SubmitAppRequest(request); !errors.Is(err, impl.ErrAuthenticatorReplay) {
		t.Fatalf("restored replay error = %v, want ErrAuthenticatorReplay", err)
	}
	restoredReply, err := restored.SubKeyReply(session.ID)
	if err != nil || restoredReply != reply {
		t.Fatalf("restored reply = %q/%v, want %q", restoredReply, err, reply)
	}
	confirmed, err := restored.ConfirmSubKey(session.ID, restoredReply)
	if err != nil || !confirmed.SubKeyConfirmed {
		t.Fatalf("restored confirmation = %+v/%v", confirmed, err)
	}
	if err := restored.Restore([]byte(`{"version":2}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("valid-JSON malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if stats := restored.Stats(); stats.Replays != 1 || stats.Confirmations != 1 {
		t.Fatalf("restored stats = %+v, want replay and confirmation", stats)
	}
}

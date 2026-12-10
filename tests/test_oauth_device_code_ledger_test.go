package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-oauth-device-code-ledger"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxCodes:     40,
		MaxClients:   8,
		MaxScan:      64,
		CodeTTL:      300,
		PollInterval: 5,
		MaxPending:   6,
	}
}

func newLedger(t *testing.T) *impl.Ledger {
	t.Helper()
	return impl.NewLedger(testConfig())
}

func registerClient(t *testing.T, ledger *impl.Ledger, clientID string) {
	t.Helper()
	if err := ledger.RegisterClient(clientID); err != nil {
		t.Fatalf("RegisterClient(%s): %v", clientID, err)
	}
}

func issueCode(t *testing.T, ledger *impl.Ledger, clientID, scope string, now int64) impl.DeviceCodeView {
	t.Helper()
	view, err := ledger.Issue(clientID, scope, now)
	if err != nil {
		t.Fatalf("Issue(%s, %s, %d): %v", clientID, scope, now, err)
	}
	return view
}

func approveCode(t *testing.T, ledger *impl.Ledger, userCode, subject string, now int64) impl.DeviceCodeView {
	t.Helper()
	view, err := ledger.Approve(userCode, subject, now)
	if err != nil {
		t.Fatalf("Approve(%s, %s, %d): %v", userCode, subject, now, err)
	}
	return view
}

func exchangeCode(t *testing.T, ledger *impl.Ledger, deviceCode, clientID string, now int64) impl.ExchangeResult {
	t.Helper()
	result, err := ledger.Exchange(deviceCode, clientID, now)
	if err != nil {
		t.Fatalf("Exchange(%s, %s, %d): %v", deviceCode, clientID, now, err)
	}
	return result
}

func TestNewLedgerAdvertisesEmptyState(t *testing.T) {
	ledger := newLedger(t)
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Clients(); len(got) != 0 {
		t.Fatalf("Clients() = %v, want no client", got)
	}
	if view, ok := ledger.Lookup("uc-1"); ok || view.UserCode != "" {
		t.Fatalf("Lookup(uc-1) = %+v/%v, want an unknown code", view, ok)
	}
	if view, ok := ledger.CodeOf("dc-1"); ok || view.DeviceCode != "" {
		t.Fatalf("CodeOf(dc-1) = %+v/%v, want an unknown code", view, ok)
	}
	if got := ledger.PendingOf("c1"); got != 0 {
		t.Fatalf("PendingOf(c1) = %d, want 0", got)
	}
	if view, ok := ledger.OldestPending("c1"); ok || view.DeviceCode != "" {
		t.Fatalf("OldestPending(c1) = %+v/%v, want no pending code", view, ok)
	}
	if got := ledger.LastExpiry(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpiry() = %+v, want zero", got)
	}
	if got := ledger.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	registerClient(t, ledger, "c1")
	if clients := ledger.Clients(); len(clients) != 1 || clients[0] != "c1" {
		t.Fatalf("Clients() = %v, want exactly c1", clients)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 1, Revision: 0}) {
		t.Fatalf("Summary() = %+v, want one client at revision 0", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want registering a client to leave the counters untouched", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want registering a client to leave the revision untouched", got)
	}
}

func TestReconfigureTightensCodeBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCodes = 2
	ledger := impl.NewLedger(cfg)
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "c1", "read", 1000)
	issueCode(t, ledger, "c1", "write", 1000)
	if _, err := ledger.Issue("c1", "read", 1000); !errors.Is(err, impl.ErrCodeLimit) {
		t.Fatalf("Issue past the code budget = %v, want ErrCodeLimit", err)
	}
	if got := ledger.Summary().Codes; got != 2 {
		t.Fatalf("Summary().Codes = %d, want the rejected code to leave no row", got)
	}
	if err := ledger.Reconfigure(testConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	issueCode(t, ledger, "c1", "read", 1000)
	if got := ledger.PendingOf("c1"); got != 3 {
		t.Fatalf("PendingOf(c1) = %d, want three pending codes after widening", got)
	}
	stats := ledger.Stats()
	if stats.Issued != 3 || stats.Codes != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three issued codes and one rejection", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestReconfigureTightensClientCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxClients = 1
	ledger := impl.NewLedger(cfg)
	registerClient(t, ledger, "c1")
	if err := ledger.RegisterClient("c2"); !errors.Is(err, impl.ErrClientLimit) {
		t.Fatalf("RegisterClient past the client capacity = %v, want ErrClientLimit", err)
	}
	if err := ledger.Reconfigure(testConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	registerClient(t, ledger, "c2")
	clients := ledger.Clients()
	if len(clients) != 2 || clients[0] != "c1" || clients[1] != "c2" {
		t.Fatalf("Clients() = %v, want c1 and c2", clients)
	}
	stats := ledger.Stats()
	if stats.Rejected != 1 || stats.Issued != 0 || stats.Codes != 0 {
		t.Fatalf("Stats() = %+v, want one rejection and no code", stats)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaring clients to leave the revision untouched", got)
	}
}

func TestIssueAllocatesDeviceAndUserCode(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	first := issueCode(t, ledger, "c1", "read", 1000)
	if first != (impl.DeviceCodeView{DeviceCode: "dc-1", UserCode: "uc-1", ClientID: "c1", Scope: "read", Status: impl.StatusPending, IssuedAt: 1000, ExpiresAt: 1300, Interval: 5, Revision: 1}) {
		t.Fatalf("Issue(c1, read, 1000) = %+v, want the first pending code", first)
	}
	second := issueCode(t, ledger, "c1", "write", 1000)
	if second.DeviceCode != "dc-2" || second.UserCode != "uc-2" || second.Scope != "write" || second.Revision != 2 {
		t.Fatalf("Issue(c1, write, 1000) = %+v, want the second code at revision 2", second)
	}
	if view, ok := ledger.CodeOf("dc-1"); !ok || view != first {
		t.Fatalf("CodeOf(dc-1) = %+v/%v, want the first code", view, ok)
	}
	if view, ok := ledger.Lookup("uc-2"); !ok || view != second {
		t.Fatalf("Lookup(uc-2) = %+v/%v, want the second code", view, ok)
	}
	if got := ledger.PendingOf("c1"); got != 2 {
		t.Fatalf("PendingOf(c1) = %d, want 2", got)
	}
	if view, ok := ledger.OldestPending("c1"); !ok || view != first {
		t.Fatalf("OldestPending(c1) = %+v/%v, want the first code", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Codes: 2, Pending: 2, Approved: 0, Exchanged: 0, Clients: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two pending codes", got)
	}
	stats := ledger.Stats()
	if stats.Issued != 2 || stats.Codes != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two issued codes", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestPollReportsPendingAndSlowDown(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "c1", "read", 1000)
	polled, err := ledger.Poll("uc-1", 1010)
	if err != nil {
		t.Fatalf("Poll(uc-1, 1010): %v", err)
	}
	if polled.DeviceCode != "dc-1" || polled.Status != impl.StatusPending || polled.Interval != 5 || polled.Attempts != 1 {
		t.Fatalf("Poll(uc-1, 1010) = %+v, want the first pending poll", polled)
	}
	if polled.Scanned <= 0 || polled.Scanned > testConfig().MaxScan {
		t.Fatalf("Poll scanned %d entries, want between 1 and %d", polled.Scanned, testConfig().MaxScan)
	}
	if _, err := ledger.Poll("uc-1", 1012); !errors.Is(err, impl.ErrSlowDown) {
		t.Fatalf("Poll inside the interval = %v, want ErrSlowDown", err)
	}
	polled, err = ledger.Poll("uc-1", 1016)
	if err != nil {
		t.Fatalf("Poll(uc-1, 1016): %v", err)
	}
	if polled.Attempts != 2 || polled.Status != impl.StatusPending {
		t.Fatalf("Poll(uc-1, 1016) = %+v, want the second pending poll", polled)
	}
	stats := ledger.Stats()
	if stats.Polled != 2 || stats.SlowDowns != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two polls, one slow down and one rejection", stats)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want polls to leave the revision at 1", got)
	}
}

func TestApproveThenExchangeIssuesToken(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "c1", "read", 1000)
	approved := approveCode(t, ledger, "uc-1", "alice", 1020)
	if approved.Status != impl.StatusApproved || approved.Revision != 2 {
		t.Fatalf("Approve(uc-1, alice, 1020) = %+v, want the code approved at revision 2", approved)
	}
	polled, err := ledger.Poll("uc-1", 1025)
	if err != nil {
		t.Fatalf("Poll(uc-1, 1025): %v", err)
	}
	if polled.Status != impl.StatusApproved || polled.Attempts != 1 {
		t.Fatalf("Poll(uc-1, 1025) = %+v, want the approved status", polled)
	}
	result := exchangeCode(t, ledger, "dc-1", "c1", 1030)
	if result != (impl.ExchangeResult{Token: "tok-1", ClientID: "c1", Subject: "alice", IssuedAt: 1030, Revision: 3}) {
		t.Fatalf("Exchange(dc-1, c1, 1030) = %+v, want the first token at revision 3", result)
	}
	if _, err := ledger.Exchange("dc-1", "c1", 1031); !errors.Is(err, impl.ErrCodeConsumed) {
		t.Fatalf("repeated Exchange = %v, want ErrCodeConsumed", err)
	}
	if _, err := ledger.Poll("uc-1", 1036); !errors.Is(err, impl.ErrCodeConsumed) {
		t.Fatalf("Poll after the exchange = %v, want ErrCodeConsumed", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Codes: 1, Pending: 0, Approved: 0, Exchanged: 1, Clients: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one exchanged code", got)
	}
	stats := ledger.Stats()
	if stats.Approved != 1 || stats.Exchanged != 1 || stats.Polled != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one approval, one exchange and two rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestDenyBlocksExchange(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "c1", "read", 1000)
	denied, err := ledger.Deny("uc-1", 1020)
	if err != nil {
		t.Fatalf("Deny(uc-1, 1020): %v", err)
	}
	if denied.Status != impl.StatusDenied || denied.Revision != 2 {
		t.Fatalf("Deny(uc-1, 1020) = %+v, want the code denied at revision 2", denied)
	}
	if _, err := ledger.Approve("uc-1", "alice", 1021); !errors.Is(err, impl.ErrAlreadyDecided) {
		t.Fatalf("Approve after Deny = %v, want ErrAlreadyDecided", err)
	}
	if _, err := ledger.Exchange("dc-1", "c1", 1030); !errors.Is(err, impl.ErrNotApproved) {
		t.Fatalf("Exchange after Deny = %v, want ErrNotApproved", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Codes: 1, Pending: 0, Approved: 0, Exchanged: 0, Clients: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the denied code out of the pending index", got)
	}
	stats := ledger.Stats()
	if stats.Denied != 1 || stats.Exchanged != 0 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one denial and two rejections", stats)
	}
}

func TestIssueRejectsUnknownClient(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	cases := []struct {
		clientID string
		scope    string
		want     error
	}{
		{"ghost", "read", impl.ErrUnknownClient},
		{"", "read", impl.ErrInvalidArgument},
		{"c1", "", impl.ErrInvalidArgument},
	}
	for _, c := range cases {
		if _, err := ledger.Issue(c.clientID, c.scope, 1000); !errors.Is(err, c.want) {
			t.Fatalf("Issue(%q, %q) = %v, want %v", c.clientID, c.scope, err, c.want)
		}
	}
	stats := ledger.Stats()
	if stats.Rejected != 3 || stats.Issued != 0 || stats.Codes != 0 {
		t.Fatalf("Stats() = %+v, want three rejections and no code", stats)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected issues to leave the revision untouched", got)
	}
}

func TestRegisterClientRejectsDuplicateAndEmpty(t *testing.T) {
	ledger := newLedger(t)
	if err := ledger.RegisterClient(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterClient(\"\") = %v, want ErrInvalidArgument", err)
	}
	registerClient(t, ledger, "c1")
	if err := ledger.RegisterClient("c1"); !errors.Is(err, impl.ErrClientExists) {
		t.Fatalf("repeated RegisterClient = %v, want ErrClientExists", err)
	}
	if clients := ledger.Clients(); len(clients) != 1 || clients[0] != "c1" {
		t.Fatalf("Clients() = %v, want exactly c1", clients)
	}
	stats := ledger.Stats()
	if stats.Rejected != 2 || stats.Issued != 0 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestExchangeRejectsMismatchedClient(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	registerClient(t, ledger, "c2")
	issueCode(t, ledger, "c1", "read", 1000)
	approveCode(t, ledger, "uc-1", "alice", 1020)
	if _, err := ledger.Exchange("dc-1", "c2", 1030); !errors.Is(err, impl.ErrClientMismatch) {
		t.Fatalf("Exchange from another client = %v, want ErrClientMismatch", err)
	}
	if view, ok := ledger.CodeOf("dc-1"); !ok || view.Status != impl.StatusApproved {
		t.Fatalf("CodeOf(dc-1) = %+v/%v, want the code still approved", view, ok)
	}
	result := exchangeCode(t, ledger, "dc-1", "c1", 1030)
	if result.Token != "tok-1" || result.Subject != "alice" || result.Revision != 3 {
		t.Fatalf("Exchange(dc-1, c1, 1030) = %+v, want the first token at revision 3", result)
	}
	stats := ledger.Stats()
	if stats.Exchanged != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one exchange and one rejection", stats)
	}
}

func TestPollRejectsUnknownAndExpired(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	if _, err := ledger.Poll("uc-9", 1000); !errors.Is(err, impl.ErrUnknownCode) {
		t.Fatalf("Poll on an unknown user code = %v, want ErrUnknownCode", err)
	}
	issueCode(t, ledger, "c1", "read", 1000)
	if _, err := ledger.Poll("uc-1", 1300); !errors.Is(err, impl.ErrCodeExpired) {
		t.Fatalf("Poll at the deadline = %v, want ErrCodeExpired", err)
	}
	if _, err := ledger.Approve("uc-1", "alice", 1301); !errors.Is(err, impl.ErrCodeExpired) {
		t.Fatalf("Approve after the deadline = %v, want ErrCodeExpired", err)
	}
	report, err := ledger.Expire(1300)
	if err != nil {
		t.Fatalf("Expire(1300): %v", err)
	}
	if report != (impl.ExpireReport{Now: 1300, Expired: 1, Removed: 1, Remaining: 0, Revision: 2}) {
		t.Fatalf("Expire(1300) = %+v, want the expired code removed at revision 2", report)
	}
	if got := ledger.LastExpiry(); got != report {
		t.Fatalf("LastExpiry() = %+v, want the reported pass", got)
	}
	report, err = ledger.Expire(1300)
	if err != nil {
		t.Fatalf("Expire(1300) again: %v", err)
	}
	if report != (impl.ExpireReport{Now: 1300, Remaining: 0, Revision: 2}) {
		t.Fatalf("Expire(1300) again = %+v, want a repeated timestamp to change nothing", report)
	}
	if _, err := ledger.Expire(1200); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("Expire before the current clock = %v, want ErrClockBackwards", err)
	}
	stats := ledger.Stats()
	if stats.Issued != 1 || stats.Expired != 1 || stats.Rejected != 4 || stats.Codes != 0 {
		t.Fatalf("Stats() = %+v, want one issued and one expired code", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestPendingIndexStaysWithinScanBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCodes = 64
	cfg.MaxPending = 8
	ledger := impl.NewLedger(cfg)
	clients := []string{"c0", "c1", "c2", "c3", "c4", "c5"}
	for _, client := range clients {
		registerClient(t, ledger, client)
		for i := 0; i < 8; i++ {
			issueCode(t, ledger, client, "read", 1000)
		}
	}
	if got := ledger.Summary(); got != (impl.Summary{Codes: 48, Pending: 48, Approved: 0, Exchanged: 0, Clients: 6, Revision: 48}) {
		t.Fatalf("Summary() = %+v, want 48 pending codes", got)
	}
	for _, client := range clients {
		if got := ledger.PendingOf(client); got != 8 {
			t.Fatalf("PendingOf(%s) = %d, want 8", client, got)
		}
		oldest, ok := ledger.OldestPending(client)
		if !ok || oldest.ClientID != client || oldest.Status != impl.StatusPending {
			t.Fatalf("OldestPending(%s) = %+v/%v, want the earliest pending code", client, oldest, ok)
		}
	}
	if oldest, ok := ledger.OldestPending("c0"); !ok || oldest.DeviceCode != "dc-1" {
		t.Fatalf("OldestPending(c0) = %+v/%v, want the first code", oldest, ok)
	}
	stats := ledger.Stats()
	if stats.Issued != 48 || stats.Codes != 48 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want 48 issued codes", stats)
	}
	if stats.Scanned <= 0 || stats.Scanned > cfg.MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, cfg.MaxScan)
	}
	if got := ledger.Generation(); got != 48 {
		t.Fatalf("Generation() = %d, want 48", got)
	}
}

func TestIssueHonoursPerClientPendingLimit(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPending = 2
	ledger := impl.NewLedger(cfg)
	registerClient(t, ledger, "c1")
	registerClient(t, ledger, "c2")
	issueCode(t, ledger, "c1", "read", 1000)
	issueCode(t, ledger, "c1", "read", 1000)
	if _, err := ledger.Issue("c1", "read", 1000); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("Issue past the pending budget = %v, want ErrPendingLimit", err)
	}
	issueCode(t, ledger, "c2", "read", 1000)
	approveCode(t, ledger, "uc-1", "alice", 1020)
	issueCode(t, ledger, "c1", "read", 1030)
	if got := ledger.PendingOf("c1"); got != 2 {
		t.Fatalf("PendingOf(c1) = %d, want the approval to free one pending slot", got)
	}
	stats := ledger.Stats()
	if stats.Issued != 4 || stats.Approved != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want four issued codes and one rejection", stats)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestCheckpointRoundTripKeepsCodes(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "c1", "read", 1000)
	issueCode(t, ledger, "c1", "write", 1000)
	approveCode(t, ledger, "uc-1", "alice", 1020)
	first := exchangeCode(t, ledger, "dc-1", "c1", 1030)
	if first.Token != "tok-1" || first.Revision != 4 {
		t.Fatalf("Exchange(dc-1, c1, 1030) = %+v, want the first token at revision 4", first)
	}
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewLedger(impl.Config{MaxCodes: 4, MaxClients: 2, MaxScan: 16, CodeTTL: 100, PollInterval: 3, MaxPending: 4})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxCodes != 4 || got.MaxScan != 16 || got.CodeTTL != 100 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	if view, ok := fresh.CodeOf("dc-1"); !ok || view.Status != impl.StatusExchanged || view.Revision != 4 {
		t.Fatalf("CodeOf(dc-1) after restore = %+v/%v, want the exchanged code", view, ok)
	}
	if view, ok := fresh.Lookup("uc-2"); !ok || view.Status != impl.StatusPending || view.Revision != 2 {
		t.Fatalf("Lookup(uc-2) after restore = %+v/%v, want the pending code", view, ok)
	}
	if _, err := fresh.Exchange("dc-2", "c1", 1040); !errors.Is(err, impl.ErrNotApproved) {
		t.Fatalf("Exchange of the restored pending code = %v, want ErrNotApproved", err)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	approveCode(t, fresh, "uc-2", "bob", 1040)
	second := exchangeCode(t, fresh, "dc-2", "c1", 1050)
	if second.Token != "tok-2" || second.Subject != "bob" || second.Revision != 6 {
		t.Fatalf("Exchange(dc-2, c1, 1050) after restore = %+v, want the second token at revision 6", second)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-ledger-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrLedgerSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrLedgerSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.CodeOf("dc-2"); !ok || view.Status != impl.StatusExchanged || view.Revision != 6 {
			t.Fatalf("CodeOf(dc-2) after rejected payload %d = %+v/%v, want the code unchanged", i, view, ok)
		}
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Exchanged != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() after restore = %+v, want the source counters continued", stats)
	}
}

func TestParallelExchangesOnDistinctCodes(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	for i := 0; i < 6; i++ {
		issueCode(t, ledger, "c1", "read", 1000)
	}
	for i := 0; i < 6; i++ {
		approveCode(t, ledger, "uc-"+strconv.Itoa(i+1), "alice", 1020)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	results := make([]impl.ExchangeResult, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			result, err := ledger.Exchange("dc-"+strconv.Itoa(index+1), "c1", 1030)
			if err != nil {
				failures <- err
				return
			}
			results[index] = result
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel exchange: %v", err)
	}
	tokens := make(map[string]bool, len(results))
	for i, result := range results {
		if result.Token == "" || result.Subject != "alice" || result.ClientID != "c1" {
			t.Fatalf("result %d = %+v, want a complete token", i, result)
		}
		if tokens[result.Token] {
			t.Fatalf("token %q was issued twice", result.Token)
		}
		tokens[result.Token] = true
	}
	if got := ledger.Summary(); got != (impl.Summary{Codes: 6, Pending: 0, Approved: 0, Exchanged: 6, Clients: 1, Revision: 18}) {
		t.Fatalf("Summary() = %+v, want six exchanged codes", got)
	}
	stats := ledger.Stats()
	if stats.Issued != 6 || stats.Approved != 6 || stats.Exchanged != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six issued, six approved and six exchanged", stats)
	}
	if got := ledger.Generation(); got != 18 {
		t.Fatalf("Generation() = %d, want 18", got)
	}
}

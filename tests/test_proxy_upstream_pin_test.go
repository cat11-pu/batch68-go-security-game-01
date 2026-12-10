package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-proxy-upstream-pin"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxUpstreams: 6,
		MaxSessions:  8,
		MaxPins:      8,
		EvictBatch:   2,
		MaxScan:      16,
	}
}

func newLedger(t *testing.T) *impl.ProxyUpstreamPin {
	t.Helper()
	return impl.NewProxyUpstreamPin(testConfig())
}

func mustAddUpstream(t *testing.T, ledger *impl.ProxyUpstreamPin, id, address string) impl.UpstreamView {
	t.Helper()
	view, err := ledger.AddUpstream(id, address)
	if err != nil {
		t.Fatalf("AddUpstream(%s): %v", id, err)
	}
	return view
}

func mustOpenSession(t *testing.T, ledger *impl.ProxyUpstreamPin, id string) impl.SessionView {
	t.Helper()
	view, err := ledger.OpenSession(id)
	if err != nil {
		t.Fatalf("OpenSession(%s): %v", id, err)
	}
	return view
}

func mustBegin(t *testing.T, ledger *impl.ProxyUpstreamPin, session, upstream string, generation uint64) impl.BindTicket {
	t.Helper()
	ticket, err := ledger.BeginBind(session, upstream, generation)
	if err != nil {
		t.Fatalf("BeginBind(%s, %s, %d): %v", session, upstream, generation, err)
	}
	return ticket
}

func mustCommit(t *testing.T, ledger *impl.ProxyUpstreamPin, ticket string) impl.PinReceipt {
	t.Helper()
	receipt, err := ledger.CommitBind(ticket)
	if err != nil {
		t.Fatalf("CommitBind(%s): %v", ticket, err)
	}
	return receipt
}

func mustResolve(t *testing.T, ledger *impl.ProxyUpstreamPin, session string, generation uint64) impl.ResolveReceipt {
	t.Helper()
	receipt, err := ledger.Resolve(session, generation)
	if err != nil {
		t.Fatalf("Resolve(%s, %d): %v", session, generation, err)
	}
	return receipt
}

func mustBind(t *testing.T, ledger *impl.ProxyUpstreamPin, session, upstream string, generation uint64) impl.PinReceipt {
	t.Helper()
	ticket := mustBegin(t, ledger, session, upstream, generation)
	return mustCommit(t, ledger, ticket.ID)
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewProxyUpstreamPin(testConfig())
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Revision(); got != 0 {
		t.Fatalf("Revision() = %d, want 0", got)
	}
	if got := ledger.UpstreamCount(); got != 0 {
		t.Fatalf("UpstreamCount() = %d, want 0", got)
	}
	if got := ledger.Upstreams(); len(got) != 0 {
		t.Fatalf("Upstreams() = %+v, want none", got)
	}
	if got := ledger.SessionCount(); got != 0 {
		t.Fatalf("SessionCount() = %d, want 0", got)
	}
	if got := ledger.Sessions(); len(got) != 0 {
		t.Fatalf("Sessions() = %v, want none", got)
	}
	if got := ledger.BindCount(); got != 0 {
		t.Fatalf("BindCount() = %d, want 0", got)
	}
	if got := ledger.Bindings(); len(got) != 0 {
		t.Fatalf("Bindings() = %+v, want none", got)
	}
	if view, ok := ledger.Upstream("up-1"); ok || view.ID != "" {
		t.Fatalf("Upstream(up-1) = %+v/%v, want an unknown upstream", view, ok)
	}
	if view, ok := ledger.Session("s-1"); ok || view.ID != "" {
		t.Fatalf("Session(s-1) = %+v/%v, want an unknown session", view, ok)
	}
	if view, ok := ledger.Bind("s-1"); ok || view.Session != "" {
		t.Fatalf("Bind(s-1) = %+v/%v, want no binding", view, ok)
	}
	if view, ok := ledger.Ticket("b-001"); ok || view.ID != "" {
		t.Fatalf("Ticket(b-001) = %+v/%v, want an unknown reservation", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastOffline(); got != (impl.OfflineReport{}) {
		t.Fatalf("LastOffline() = %+v, want zero", got)
	}
	if got := ledger.LastTicket(); got != (impl.BindTicket{}) {
		t.Fatalf("LastTicket() = %+v, want zero", got)
	}
	if got := ledger.LastPin(); got != (impl.PinReceipt{}) {
		t.Fatalf("LastPin() = %+v, want zero", got)
	}
	if got := ledger.LastUnbind(); got != (impl.UnbindReport{}) {
		t.Fatalf("LastUnbind() = %+v, want zero", got)
	}
	if got := ledger.LastResolve(); got != (impl.ResolveReceipt{}) {
		t.Fatalf("LastResolve() = %+v, want zero", got)
	}
	if got := ledger.LastEvict(); got.Upstream != "" || got.Revision != 0 || len(got.Evicted) != 0 {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLedger(t)
	mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	mustOpenSession(t, ledger, "s-1")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxUpstreams = 0 },
		func(c *impl.Config) { c.MaxSessions = 0 },
		func(c *impl.Config) { c.MaxPins = 0 },
		func(c *impl.Config) { c.EvictBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := ledger.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := ledger.Revision(); got != 2 {
		t.Fatalf("Revision() = %d, want rejected bounds to leave it at 2", got)
	}
	if got := ledger.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	ledger := newLedger(t)
	wide := impl.Config{
		MaxUpstreams: 12,
		MaxSessions:  16,
		MaxPins:      16,
		EvictBatch:   4,
		MaxScan:      32,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	for i := 1; i <= 8; i++ {
		mustAddUpstream(t, ledger, fmt.Sprintf("up-%d", i), fmt.Sprintf("10.0.1.%d", i))
		mustOpenSession(t, ledger, fmt.Sprintf("s-%d", i))
		mustBind(t, ledger, fmt.Sprintf("s-%d", i), fmt.Sprintf("up-%d", i), 1)
	}
	if got := ledger.UpstreamCount(); got != 8 {
		t.Fatalf("UpstreamCount() = %d, want 8", got)
	}
	if got := ledger.BindCount(); got != 8 {
		t.Fatalf("BindCount() = %d, want 8", got)
	}
	if got := ledger.Revision(); got != 24 {
		t.Fatalf("Revision() = %d, want 24", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginCommitBindsSession(t *testing.T) {
	ledger := newLedger(t)
	added := mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	if added != (impl.UpstreamView{ID: "up-1", Address: "10.0.0.1", Generation: 1, Online: true, Pins: 0, Revision: 1}) {
		t.Fatalf("AddUpstream(up-1) = %+v, want the first upstream", added)
	}
	mustAddUpstream(t, ledger, "up-2", "10.0.0.2")
	opened := mustOpenSession(t, ledger, "s-1")
	if opened != (impl.SessionView{ID: "s-1", Upstream: "", Generation: 0, Revision: 3}) {
		t.Fatalf("OpenSession(s-1) = %+v, want an unbound session", opened)
	}
	ticket := mustBegin(t, ledger, "s-1", "up-1", 1)
	if ticket != (impl.BindTicket{ID: "b-001", Session: "s-1", Upstream: "up-1", Generation: 1, Pending: true, Revision: 4}) {
		t.Fatalf("BeginBind(s-1, up-1) = %+v, want a pending reservation", ticket)
	}
	if view, ok := ledger.Session("s-1"); !ok || view.Upstream != "" {
		t.Fatalf("Session(s-1) after the reservation = %+v/%v, want it still unbound", view, ok)
	}
	pinned := mustCommit(t, ledger, "b-001")
	if pinned != (impl.PinReceipt{ID: "b-001", Session: "s-1", Upstream: "up-1", Generation: 1, Pins: 1, Revision: 5}) {
		t.Fatalf("CommitBind(b-001) = %+v, want the session bound", pinned)
	}
	if view, ok := ledger.Session("s-1"); !ok || view != (impl.SessionView{ID: "s-1", Upstream: "up-1", Generation: 1, Revision: 5}) {
		t.Fatalf("Session(s-1) after the commit = %+v/%v, want the binding", view, ok)
	}
	if view, ok := ledger.Bind("s-1"); !ok || view != (impl.PinView{Session: "s-1", Upstream: "up-1", Generation: 1, Revision: 5}) {
		t.Fatalf("Bind(s-1) = %+v/%v, want the sticky binding", view, ok)
	}
	if view, ok := ledger.Upstream("up-1"); !ok || view.Pins != 1 || view.Revision != 5 {
		t.Fatalf("Upstream(up-1) = %+v/%v, want one pin", view, ok)
	}
	resolved := mustResolve(t, ledger, "s-1", 1)
	if resolved != (impl.ResolveReceipt{Session: "s-1", Upstream: "up-1", Address: "10.0.0.1", Generation: 1, Revision: 5}) {
		t.Fatalf("Resolve(s-1) = %+v, want the pinned upstream", resolved)
	}
	if got := ledger.Bindings(); len(got) != 1 || got[0].Session != "s-1" {
		t.Fatalf("Bindings() = %+v, want one binding", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Upstreams: 2, Online: 2, Sessions: 1, Bound: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one bound session", got)
	}
	stats := ledger.Stats()
	if stats.Adds != 2 || stats.Opens != 1 || stats.Begins != 1 || stats.Commits != 1 || stats.Resolves != 1 || stats.Bound != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one bind through both stages", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOfflineUpstreamStopsResolution(t *testing.T) {
	ledger := newLedger(t)
	mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	mustOpenSession(t, ledger, "s-1")
	mustBind(t, ledger, "s-1", "up-1", 1)
	report, err := ledger.TakeOffline("up-1", 1)
	if err != nil {
		t.Fatalf("TakeOffline(up-1): %v", err)
	}
	if report != (impl.OfflineReport{ID: "up-1", Generation: 1, Online: false, Pins: 1, Revision: 5}) {
		t.Fatalf("TakeOffline(up-1) = %+v, want the upstream offline with one pin", report)
	}
	if _, err := ledger.Resolve("s-1", 1); !errors.Is(err, impl.ErrUpstreamOffline) {
		t.Fatalf("Resolve on an offline upstream = %v, want ErrUpstreamOffline", err)
	}
	if got := ledger.Bindings(); len(got) != 1 {
		t.Fatalf("Bindings() = %+v, want the binding retained for audit", got)
	}
	if view, ok := ledger.Upstream("up-1"); !ok || view.Online || view.Pins != 1 {
		t.Fatalf("Upstream(up-1) = %+v/%v, want an offline upstream with its pin", view, ok)
	}
	stats := ledger.Stats()
	if stats.Offlines != 1 || stats.Rejected != 1 || stats.Bound != 1 {
		t.Fatalf("Stats() = %+v, want one offline transition and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBringOnlineAdvancesGeneration(t *testing.T) {
	ledger := newLedger(t)
	mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	mustOpenSession(t, ledger, "s-1")
	if _, err := ledger.TakeOffline("up-1", 1); err != nil {
		t.Fatalf("TakeOffline(up-1): %v", err)
	}
	online, err := ledger.BringOnline("up-1")
	if err != nil {
		t.Fatalf("BringOnline(up-1): %v", err)
	}
	if online != (impl.UpstreamView{ID: "up-1", Address: "10.0.0.1", Generation: 2, Online: true, Pins: 0, Revision: 4}) {
		t.Fatalf("BringOnline(up-1) = %+v, want generation 2", online)
	}
	pinned := mustBind(t, ledger, "s-1", "up-1", 2)
	if pinned.Generation != 2 || pinned.Revision != 6 {
		t.Fatalf("Bind after re-online = %+v, want generation 2 at revision 6", pinned)
	}
	if got := mustResolve(t, ledger, "s-1", 2); got.Generation != 2 || got.Address != "10.0.0.1" {
		t.Fatalf("Resolve(s-1, 2) = %+v, want the new generation", got)
	}
	if got := ledger.Stats().Onlines; got != 1 {
		t.Fatalf("Stats().Onlines = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUnbindAndRebind(t *testing.T) {
	ledger := newLedger(t)
	mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	mustOpenSession(t, ledger, "s-1")
	mustBind(t, ledger, "s-1", "up-1", 1)
	report, err := ledger.Unbind("s-1", 1)
	if err != nil {
		t.Fatalf("Unbind(s-1): %v", err)
	}
	if report != (impl.UnbindReport{Session: "s-1", Upstream: "up-1", Generation: 1, Pins: 0, Revision: 5}) {
		t.Fatalf("Unbind(s-1) = %+v, want the binding dropped", report)
	}
	if _, err := ledger.Resolve("s-1", 1); !errors.Is(err, impl.ErrSessionUnbound) {
		t.Fatalf("Resolve after the unbind = %v, want ErrSessionUnbound", err)
	}
	if view, ok := ledger.Bind("s-1"); ok || view.Session != "" {
		t.Fatalf("Bind(s-1) = %+v/%v, want no binding", view, ok)
	}
	if view, ok := ledger.Upstream("up-1"); !ok || view.Pins != 0 {
		t.Fatalf("Upstream(up-1) = %+v/%v, want no pin", view, ok)
	}
	mustBind(t, ledger, "s-1", "up-1", 1)
	if got := mustResolve(t, ledger, "s-1", 1); got.Upstream != "up-1" {
		t.Fatalf("Resolve(s-1) after the rebind = %+v, want the upstream", got)
	}
	stats := ledger.Stats()
	if stats.Unbinds != 1 || stats.Commits != 2 || stats.Begins != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one unbind and two commits", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedUpstreamsAndSessions(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.AddUpstream("", "10.0.0.1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddUpstream with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.AddUpstream("up-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddUpstream with an empty address = %v, want ErrArgument", err)
	}
	mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	if _, err := ledger.AddUpstream("up-1", "10.0.0.9"); !errors.Is(err, impl.ErrDuplicateUpstream) {
		t.Fatalf("repeated AddUpstream = %v, want ErrDuplicateUpstream", err)
	}
	if _, err := ledger.OpenSession(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenSession with an empty identifier = %v, want ErrArgument", err)
	}
	mustOpenSession(t, ledger, "s-1")
	if _, err := ledger.OpenSession("s-1"); !errors.Is(err, impl.ErrDuplicateSession) {
		t.Fatalf("repeated OpenSession = %v, want ErrDuplicateSession", err)
	}
	if err := ledger.CloseSession("ghost"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("CloseSession for an unknown session = %v, want ErrUnknownSession", err)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := ledger.Revision(); got != 2 {
		t.Fatalf("Revision() = %d, want rejected writes to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedReservations(t *testing.T) {
	ledger := newLedger(t)
	mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	mustOpenSession(t, ledger, "s-1")
	if _, err := ledger.BeginBind("", "up-1", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginBind with an empty session = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginBind("ghost", "up-1", 1); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("BeginBind for an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := ledger.BeginBind("s-1", "ghost", 1); !errors.Is(err, impl.ErrUnknownUpstream) {
		t.Fatalf("BeginBind for an unknown upstream = %v, want ErrUnknownUpstream", err)
	}
	if _, err := ledger.BeginBind("s-1", "up-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginBind at generation zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginBind("s-1", "up-1", 2); !errors.Is(err, impl.ErrStaleUpstream) {
		t.Fatalf("BeginBind at a stale generation = %v, want ErrStaleUpstream", err)
	}
	if _, err := ledger.TakeOffline("up-1", 1); err != nil {
		t.Fatalf("TakeOffline(up-1): %v", err)
	}
	if _, err := ledger.BeginBind("s-1", "up-1", 1); !errors.Is(err, impl.ErrUpstreamOffline) {
		t.Fatalf("BeginBind against an offline upstream = %v, want ErrUpstreamOffline", err)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := ledger.Revision(); got != 3 {
		t.Fatalf("Revision() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedCommitAndUnbind(t *testing.T) {
	ledger := newLedger(t)
	mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	mustOpenSession(t, ledger, "s-1")
	mustOpenSession(t, ledger, "s-2")
	mustBind(t, ledger, "s-1", "up-1", 1)
	if _, err := ledger.CommitBind("b-001"); !errors.Is(err, impl.ErrTicketCommitted) {
		t.Fatalf("repeated CommitBind = %v, want ErrTicketCommitted", err)
	}
	if _, err := ledger.CommitBind("b-999"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitBind for an unknown reservation = %v, want ErrUnknownTicket", err)
	}
	if _, err := ledger.Unbind("s-1", 2); !errors.Is(err, impl.ErrPinStale) {
		t.Fatalf("Unbind at a stale generation = %v, want ErrPinStale", err)
	}
	if _, err := ledger.Unbind("ghost", 1); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Unbind for an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := ledger.Resolve("s-2", 1); !errors.Is(err, impl.ErrSessionUnbound) {
		t.Fatalf("Resolve for an unbound session = %v, want ErrSessionUnbound", err)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := ledger.Revision(); got != 5 {
		t.Fatalf("Revision() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpstreamQuota(t *testing.T) {
	cfg := impl.Config{
		MaxUpstreams: 2,
		MaxSessions:  4,
		MaxPins:      4,
		EvictBatch:   2,
		MaxScan:      16,
	}
	ledger := impl.NewProxyUpstreamPin(cfg)
	mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	mustAddUpstream(t, ledger, "up-2", "10.0.0.2")
	if _, err := ledger.AddUpstream("up-3", "10.0.0.3"); !errors.Is(err, impl.ErrUpstreamLimit) {
		t.Fatalf("AddUpstream past the cap = %v, want ErrUpstreamLimit", err)
	}
	if got := ledger.UpstreamCount(); got != 2 {
		t.Fatalf("UpstreamCount() = %d, want 2", got)
	}
	if got := ledger.Revision(); got != 2 {
		t.Fatalf("Revision() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSessionAndPinQuota(t *testing.T) {
	cfg := impl.Config{
		MaxUpstreams: 4,
		MaxSessions:  2,
		MaxPins:      1,
		EvictBatch:   2,
		MaxScan:      16,
	}
	ledger := impl.NewProxyUpstreamPin(cfg)
	mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	mustAddUpstream(t, ledger, "up-2", "10.0.0.2")
	mustOpenSession(t, ledger, "s-1")
	mustOpenSession(t, ledger, "s-2")
	if _, err := ledger.OpenSession("s-3"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("OpenSession past the cap = %v, want ErrSessionLimit", err)
	}
	mustBind(t, ledger, "s-1", "up-1", 1)
	if _, err := ledger.BeginBind("s-2", "up-2", 1); !errors.Is(err, impl.ErrPinLimit) {
		t.Fatalf("BeginBind past the pin cap = %v, want ErrPinLimit", err)
	}
	if got := ledger.BindCount(); got != 1 {
		t.Fatalf("BindCount() = %d, want 1", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictPinsRespectsBatch(t *testing.T) {
	cfg := impl.Config{
		MaxUpstreams: 4,
		MaxSessions:  8,
		MaxPins:      8,
		EvictBatch:   1,
		MaxScan:      16,
	}
	ledger := impl.NewProxyUpstreamPin(cfg)
	mustAddUpstream(t, ledger, "up-1", "10.0.0.1")
	mustOpenSession(t, ledger, "s-1")
	mustOpenSession(t, ledger, "s-2")
	mustOpenSession(t, ledger, "s-3")
	mustBind(t, ledger, "s-1", "up-1", 1)
	mustBind(t, ledger, "s-2", "up-1", 1)
	mustBind(t, ledger, "s-3", "up-1", 1)
	for i, want := range [][]string{{"s-1"}, {"s-2"}, {"s-3"}} {
		report, err := ledger.EvictBindings("up-1", 1)
		if err != nil {
			t.Fatalf("EvictBindings: %v", err)
		}
		checkScanned(t, report.Scanned, cfg.MaxScan)
		if !slices.Equal(report.Evicted, want) || report.Pins != 2-i {
			t.Fatalf("EvictBindings pass %d = %+v, want %v with %d pins left", i, report, want, 2-i)
		}
	}
	last, err := ledger.EvictBindings("up-1", 1)
	if err != nil {
		t.Fatalf("EvictBindings: %v", err)
	}
	if len(last.Evicted) != 0 || last.Revision != 13 {
		t.Fatalf("EvictBindings without work = %+v, want the revision untouched", last)
	}
	if got := ledger.BindCount(); got != 0 {
		t.Fatalf("BindCount() = %d, want 0", got)
	}
	if got := ledger.Revision(); got != 13 {
		t.Fatalf("Revision() = %d, want 13", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newLedger(t)
	mustAddUpstream(t, source, "up-1", "10.0.0.1")
	mustAddUpstream(t, source, "up-2", "10.0.0.2")
	mustOpenSession(t, source, "s-1")
	mustOpenSession(t, source, "s-2")
	mustBind(t, source, "s-1", "up-1", 1)
	mustBind(t, source, "s-2", "up-2", 1)
	mustResolve(t, source, "s-1", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewProxyUpstreamPin(impl.Config{
		MaxUpstreams: 10,
		MaxSessions:  12,
		MaxPins:      12,
		EvictBatch:   4,
		MaxScan:      32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Revision(); got != 8 {
		t.Fatalf("Revision() after restore = %d, want 8", got)
	}
	if view, ok := fresh.Session("s-1"); !ok || view != (impl.SessionView{ID: "s-1", Upstream: "up-1", Generation: 1, Revision: 6}) {
		t.Fatalf("Session(s-1) after restore = %+v/%v, want the binding", view, ok)
	}
	if view, ok := fresh.Upstream("up-1"); !ok || view != (impl.UpstreamView{ID: "up-1", Address: "10.0.0.1", Generation: 1, Online: true, Pins: 1, Revision: 6}) {
		t.Fatalf("Upstream(up-1) after restore = %+v/%v, want one pin", view, ok)
	}
	if got := fresh.Bindings(); len(got) != 2 || got[0].Session != "s-1" || got[1].Session != "s-2" {
		t.Fatalf("Bindings() after restore = %+v, want both bindings in order", got)
	}
	if got := mustResolve(t, fresh, "s-2", 1); got.Upstream != "up-2" || got.Address != "10.0.0.2" {
		t.Fatalf("Resolve(s-2) after restore = %+v, want the restored pin", got)
	}
	stats := fresh.Stats()
	if stats.Adds != 2 || stats.Opens != 2 || stats.Begins != 2 || stats.Commits != 2 ||
		stats.Resolves != 1 || stats.Restores != 1 || stats.Bound != 2 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := fresh.Summary(); got != (impl.Summary{Upstreams: 2, Online: 2, Sessions: 2, Bound: 2, Revision: 8}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	mustOpenSession(t, fresh, "s-3")
	mustBind(t, fresh, "s-3", "up-1", 1)
	if got := fresh.Revision(); got != 11 {
		t.Fatalf("Revision() after one more bind = %d, want 11", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-proxy-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Session("s-3"); !ok || view.Upstream != "up-1" {
			t.Fatalf("Session(s-3) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelBindsOnDistinctSessions(t *testing.T) {
	ledger := newLedger(t)
	for i := 1; i <= 4; i++ {
		mustAddUpstream(t, ledger, fmt.Sprintf("up-%d", i), fmt.Sprintf("10.0.5.%d", i))
		mustOpenSession(t, ledger, fmt.Sprintf("s-%d", i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for i := 1; i <= 4; i++ {
		wg.Add(1)
		go func(session, upstream string) {
			defer wg.Done()
			ticket, err := ledger.BeginBind(session, upstream, 1)
			if err != nil {
				failures <- err
				return
			}
			if _, err := ledger.CommitBind(ticket.ID); err != nil {
				failures <- err
			}
		}(fmt.Sprintf("s-%d", i), fmt.Sprintf("up-%d", i))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel bind: %v", err)
	}
	for i := 1; i <= 4; i++ {
		session := fmt.Sprintf("s-%d", i)
		if got := mustResolve(t, ledger, session, 1); got.Upstream != fmt.Sprintf("up-%d", i) {
			t.Fatalf("Resolve(%s) = %+v, want its own upstream", session, got)
		}
	}
	stats := ledger.Stats()
	if stats.Adds != 4 || stats.Opens != 4 || stats.Begins != 4 || stats.Commits != 4 ||
		stats.Bound != 4 || stats.Rejected != 0 || stats.Revision != 16 {
		t.Fatalf("Stats() = %+v, want four parallel binds", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

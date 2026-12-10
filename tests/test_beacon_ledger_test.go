package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-verifiable-random-beacon"
)

func testBeaconConfig() impl.Config {
	return impl.Config{
		MaxRounds:     6,
		MaxClients:    6,
		MaxWatches:    4,
		MaxKeyHistory: 4,
		MaxScan:       32,
	}
}

func newBeacon(t *testing.T) *impl.BeaconLedger {
	t.Helper()
	return impl.NewBeaconLedger(testBeaconConfig())
}

func mustRotateBeacon(t *testing.T, ledger *impl.BeaconLedger, next uint64) impl.KeyView {
	t.Helper()
	view, err := ledger.RotateBeaconKey(next)
	if err != nil {
		t.Fatalf("RotateBeaconKey(%d): %v", next, err)
	}
	return view
}

func mustRegisterClient(t *testing.T, ledger *impl.BeaconLedger, client string) impl.ClientView {
	t.Helper()
	view, err := ledger.RegisterClient(client)
	if err != nil {
		t.Fatalf("RegisterClient(%s): %v", client, err)
	}
	return view
}

func mustWatchRound(t *testing.T, ledger *impl.BeaconLedger, client string, round uint64) impl.WatchView {
	t.Helper()
	view, err := ledger.WatchRound(client, round)
	if err != nil {
		t.Fatalf("WatchRound(%s, %d): %v", client, round, err)
	}
	return view
}

func mustBeginAppend(t *testing.T, ledger *impl.BeaconLedger, round uint64, signature string) impl.AppendTicket {
	t.Helper()
	ticket, err := ledger.BeginAppend(round, []byte(signature))
	if err != nil {
		t.Fatalf("BeginAppend(%d, %q): %v", round, signature, err)
	}
	return ticket
}

func mustCommitAppend(t *testing.T, ledger *impl.BeaconLedger, ticket string) impl.AppendReceipt {
	t.Helper()
	receipt, err := ledger.CommitAppend(ticket)
	if err != nil {
		t.Fatalf("CommitAppend(%s): %v", ticket, err)
	}
	checkBeaconScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustAppendRound(t *testing.T, ledger *impl.BeaconLedger, round uint64, signature string) impl.AppendReceipt {
	t.Helper()
	receipt, err := ledger.AppendRound(round, []byte(signature))
	if err != nil {
		t.Fatalf("AppendRound(%d, %q): %v", round, signature, err)
	}
	checkBeaconScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustDeliverRound(t *testing.T, ledger *impl.BeaconLedger, round uint64) impl.DeliveryReport {
	t.Helper()
	report, err := ledger.DeliverRound(round)
	if err != nil {
		t.Fatalf("DeliverRound(%d): %v", round, err)
	}
	checkBeaconScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkBeaconScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 0 and %d", scanned, max)
	}
}

func wantBeaconStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewBeaconLedger(testBeaconConfig())
	if got := ledger.Config(); got != testBeaconConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBeaconConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.SigningGeneration(); got != 0 {
		t.Fatalf("SigningGeneration() = %d, want 0", got)
	}
	if got := ledger.KeyCount(); got != 0 {
		t.Fatalf("KeyCount() = %d, want 0", got)
	}
	if got := ledger.Keys(); len(got) != 0 {
		t.Fatalf("Keys() = %v, want none", got)
	}
	if view, ok := ledger.Key(1); ok || view.KeyGen != 0 {
		t.Fatalf("Key(1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.CurrentRound(); got != 0 {
		t.Fatalf("CurrentRound() = %d, want 0", got)
	}
	if got := ledger.RoundCount(); got != 0 {
		t.Fatalf("RoundCount() = %d, want 0", got)
	}
	if got := ledger.Rounds(); len(got) != 0 {
		t.Fatalf("Rounds() = %v, want none", got)
	}
	if view, ok := ledger.Round(1); ok || view.Round != 0 {
		t.Fatalf("Round(1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Clients(); len(got) != 0 {
		t.Fatalf("Clients() = %v, want none", got)
	}
	if view, ok := ledger.Client("c1"); ok || view.Client != "" {
		t.Fatalf("Client(c1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Watches("c1"); len(got) != 0 {
		t.Fatalf("Watches(c1) = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastAppend(); got != (impl.AppendReceipt{}) {
		t.Fatalf("LastAppend() = %+v, want zero", got)
	}
	if got := ledger.LastRotate(); got != (impl.KeyView{}) {
		t.Fatalf("LastRotate() = %+v, want zero", got)
	}
	if got := ledger.LastVerify(); got != (impl.VerifyReport{}) {
		t.Fatalf("LastVerify() = %+v, want zero", got)
	}
	if got := ledger.LastDelivery(); got != (impl.DeliveryReport{}) {
		t.Fatalf("LastDelivery() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newBeacon(t)
	mustRegisterClient(t, ledger, "c1")
	mustRegisterClient(t, ledger, "c2")
	tight := testBeaconConfig()
	tight.MaxClients = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the client count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testBeaconConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testBeaconConfig()
	negative.MaxWatches = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative watch bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxRounds:     8,
		MaxClients:    8,
		MaxWatches:    6,
		MaxKeyHistory: 6,
		MaxScan:       40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustRegisterClient(t, ledger, "c3")
	if view != (impl.ClientView{Client: "c3"}) {
		t.Fatalf("RegisterClient(c3) = %+v, want a fresh client", view)
	}
	stats := ledger.Stats()
	if stats.Clients != 3 || stats.Rejected != 3 || stats.ClientsHeld != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three clients and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateKeyIndexesGenerations(t *testing.T) {
	ledger := newBeacon(t)
	if _, err := ledger.RotateBeaconKey(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("first RotateBeaconKey with zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.RotateBeaconKey(2); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("first RotateBeaconKey with generation two = %v, want ErrKeyOrder", err)
	}
	first := mustRotateBeacon(t, ledger, 1)
	if first != (impl.KeyView{KeyGen: 1, Active: true}) {
		t.Fatalf("RotateBeaconKey(1) = %+v, want the first signing generation", first)
	}
	if got := ledger.SigningGeneration(); got != 1 {
		t.Fatalf("SigningGeneration() = %d, want 1", got)
	}
	if view, ok := ledger.Key(1); !ok || view != first {
		t.Fatalf("Key(1) = %+v/%v, want the installed generation", view, ok)
	}
	if _, err := ledger.RotateBeaconKey(1); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("repeated RotateBeaconKey(1) = %v, want ErrKeyOrder", err)
	}
	if _, err := ledger.RotateBeaconKey(3); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("RotateBeaconKey(3) from generation one = %v, want ErrKeyOrder", err)
	}
	second := mustRotateBeacon(t, ledger, 2)
	if second != (impl.KeyView{KeyGen: 2, Active: true}) {
		t.Fatalf("RotateBeaconKey(2) = %+v, want the second signing generation", second)
	}
	want := []impl.KeyView{
		{KeyGen: 1},
		{KeyGen: 2, Active: true},
	}
	if got := ledger.Keys(); !slices.Equal(got, want) {
		t.Fatalf("Keys() = %+v, want %+v", got, want)
	}
	if got := ledger.LastRotate(); got != second {
		t.Fatalf("LastRotate() = %+v, want %+v", got, second)
	}
	stats := ledger.Stats()
	if stats.Rotations != 2 || stats.Rejected != 4 || stats.KeysHeld != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two rotations and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAppendRoundAdvancesChain(t *testing.T) {
	ledger := newBeacon(t)
	mustRotateBeacon(t, ledger, 1)
	ticket := mustBeginAppend(t, ledger, 1, "sig-1")
	if ticket != (impl.AppendTicket{Ticket: "append-1", Round: 1, KeyGen: 1}) {
		t.Fatalf("BeginAppend(1) = %+v, want the first append ticket", ticket)
	}
	receipt := mustCommitAppend(t, ledger, ticket.Ticket)
	receipt.Scanned = 0
	if receipt != (impl.AppendReceipt{Round: 1, KeyGen: 1, Head: 1, Revision: 2}) {
		t.Fatalf("CommitAppend = %+v, want round one at revision 2", receipt)
	}
	if view, ok := ledger.Round(1); !ok || view != (impl.RoundView{
		Round: 1, KeyGen: 1, Signature: 5, Verified: true,
	}) {
		t.Fatalf("Round(1) = %+v/%v, want the committed round", view, ok)
	}
	if got := ledger.CurrentRound(); got != 1 {
		t.Fatalf("CurrentRound() = %d, want 1", got)
	}
	if got := ledger.RoundCount(); got != 1 {
		t.Fatalf("RoundCount() = %d, want 1", got)
	}
	if view, ok := ledger.Key(1); !ok || view.Rounds != 1 {
		t.Fatalf("Key(1) = %+v/%v, want one signed round", view, ok)
	}
	if got := ledger.LastAppend(); got != receipt {
		t.Fatalf("LastAppend() = %+v, want %+v", got, receipt)
	}
	if _, err := ledger.BeginAppend(3, []byte("sig-3")); !errors.Is(err, impl.ErrRoundOrder) {
		t.Fatalf("BeginAppend past the next round = %v, want ErrRoundOrder", err)
	}
	second := mustAppendRound(t, ledger, 2, "sig-22")
	second.Scanned = 0
	if second != (impl.AppendReceipt{Round: 2, Prev: 1, KeyGen: 1, Head: 2, Revision: 3}) {
		t.Fatalf("AppendRound(2) = %+v, want round two at revision 3", second)
	}
	if view, ok := ledger.Round(2); !ok || view.Prev != 1 || view.Signature != 6 {
		t.Fatalf("Round(2) = %+v/%v, want the linked second round", view, ok)
	}
	if got := ledger.Rounds(); len(got) != 2 || got[0].Round != 1 || got[1].Round != 2 {
		t.Fatalf("Rounds() = %+v, want round one then two", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Rounds: 2, Keys: 1, Head: 2, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two rounds over one key", got)
	}
	stats := ledger.Stats()
	if stats.Appends != 2 || stats.Rejected != 1 || stats.RoundsHeld != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two appends and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestClientWatchesAndRoundDelivery(t *testing.T) {
	ledger := newBeacon(t)
	mustRotateBeacon(t, ledger, 1)
	mustRegisterClient(t, ledger, "c1")
	mustRegisterClient(t, ledger, "c2")
	watch := mustWatchRound(t, ledger, "c1", 2)
	if watch != (impl.WatchView{Client: "c1", Round: 2, KeyGen: 1}) {
		t.Fatalf("WatchRound(c1, 2) = %+v, want a generation-one watch", watch)
	}
	mustWatchRound(t, ledger, "c2", 2)
	if _, err := ledger.WatchRound("c1", 2); !errors.Is(err, impl.ErrDuplicateWatch) {
		t.Fatalf("repeated WatchRound = %v, want ErrDuplicateWatch", err)
	}
	mustWatchRound(t, ledger, "c1", 9)
	mustAppendRound(t, ledger, 1, "s1")
	if _, err := ledger.WatchRound("c1", 1); !errors.Is(err, impl.ErrWatchPast) {
		t.Fatalf("WatchRound on the chain head = %v, want ErrWatchPast", err)
	}
	empty := mustDeliverRound(t, ledger, 1)
	empty.Scanned = 0
	if empty != (impl.DeliveryReport{Round: 1, Revision: 5}) {
		t.Fatalf("DeliverRound(1) = %+v, want no matching watches at revision 5", empty)
	}
	if _, err := ledger.DeliverRound(2); !errors.Is(err, impl.ErrUnknownRound) {
		t.Fatalf("DeliverRound before the round exists = %v, want ErrUnknownRound", err)
	}
	mustAppendRound(t, ledger, 2, "s2")
	report := mustDeliverRound(t, ledger, 2)
	report.Scanned = 0
	if report != (impl.DeliveryReport{Round: 2, Delivered: 2, Revision: 7}) {
		t.Fatalf("DeliverRound(2) = %+v, want two deliveries at revision 7", report)
	}
	if view, ok := ledger.Client("c1"); !ok || view != (impl.ClientView{
		Client: "c1", Watches: 2, Delivered: 1,
	}) {
		t.Fatalf("Client(c1) = %+v/%v, want one delivered and one open watch", view, ok)
	}
	if view, ok := ledger.Client("c2"); !ok || view.Watches != 1 || view.Delivered != 1 {
		t.Fatalf("Client(c2) = %+v/%v, want its watch delivered", view, ok)
	}
	if got := ledger.Watches("c1"); !slices.Equal(got, []uint64{2, 9}) {
		t.Fatalf("Watches(c1) = %v, want [2 9]", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Rounds: 2, Clients: 2, Watches: 3, Keys: 1, Head: 2, Revision: 7,
	}) {
		t.Fatalf("Summary() = %+v, want two rounds and three watches", got)
	}
	stats := ledger.Stats()
	if stats.Delivered != 2 || stats.Clients != 2 || stats.Rejected != 3 || stats.WatchesHeld != 3 {
		t.Fatalf("Stats() = %+v, want two deliveries and three rejections", stats)
	}
	if got := ledger.LastDelivery(); got != report {
		t.Fatalf("LastDelivery() = %+v, want %+v", got, report)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateKeyAndAppendOnNewGeneration(t *testing.T) {
	ledger := newBeacon(t)
	mustRotateBeacon(t, ledger, 1)
	mustAppendRound(t, ledger, 1, "s1")
	mustRotateBeacon(t, ledger, 2)
	receipt := mustAppendRound(t, ledger, 2, "s2")
	receipt.Scanned = 0
	if receipt != (impl.AppendReceipt{Round: 2, Prev: 1, KeyGen: 2, Head: 2, Revision: 4}) {
		t.Fatalf("AppendRound(2) after rotation = %+v, want generation two at revision 4", receipt)
	}
	if view, ok := ledger.Round(2); !ok || view.KeyGen != 2 || view.Prev != 1 {
		t.Fatalf("Round(2) = %+v/%v, want the second generation", view, ok)
	}
	if view, ok := ledger.Round(1); !ok || view.KeyGen != 1 {
		t.Fatalf("Round(1) = %+v/%v, want the first generation kept", view, ok)
	}
	keys := ledger.Keys()
	if len(keys) != 2 || keys[0].Rounds != 1 || keys[1].Rounds != 1 {
		t.Fatalf("Keys() = %+v, want one round signed by each generation", keys)
	}
	verify, err := ledger.VerifyRound(1)
	if err != nil {
		t.Fatalf("VerifyRound(1): %v", err)
	}
	if !verify.Valid || verify.KeyGen != 1 {
		t.Fatalf("VerifyRound(1) = %+v, want the first generation still valid", verify)
	}
	stats := ledger.Stats()
	if stats.Rotations != 2 || stats.Appends != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two rotations and two appends", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVerifyRoundAndChain(t *testing.T) {
	ledger := newBeacon(t)
	mustRotateBeacon(t, ledger, 1)
	mustAppendRound(t, ledger, 1, "s1")
	mustAppendRound(t, ledger, 2, "s2")
	mustAppendRound(t, ledger, 3, "s3")
	single, err := ledger.VerifyRound(1)
	if err != nil {
		t.Fatalf("VerifyRound(1): %v", err)
	}
	if single != (impl.VerifyReport{Round: 1, KeyGen: 1, Rounds: 1, Valid: true, Scanned: 1}) {
		t.Fatalf("VerifyRound(1) = %+v, want the linked first round", single)
	}
	third, err := ledger.VerifyRound(3)
	if err != nil {
		t.Fatalf("VerifyRound(3): %v", err)
	}
	if !third.Valid || third.Round != 3 {
		t.Fatalf("VerifyRound(3) = %+v, want the third round", third)
	}
	chain, err := ledger.VerifyChain()
	if err != nil {
		t.Fatalf("VerifyChain(): %v", err)
	}
	checkBeaconScan(t, chain.Scanned, ledger.Config().MaxScan)
	if chain.Round != 3 || chain.KeyGen != 1 || chain.Rounds != 3 || !chain.Valid {
		t.Fatalf("VerifyChain() = %+v, want three linked rounds", chain)
	}
	if got := ledger.LastVerify(); got != chain {
		t.Fatalf("LastVerify() = %+v, want %+v", got, chain)
	}
	if got := ledger.Stats().Verifies; got != 3 {
		t.Fatalf("Stats().Verifies = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedArguments(t *testing.T) {
	ledger := newBeacon(t)
	if _, err := ledger.BeginAppend(1, []byte("s1")); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("BeginAppend without a signing key = %v, want ErrUnknownKey", err)
	}
	mustRotateBeacon(t, ledger, 1)
	if _, err := ledger.RegisterClient(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClient with an empty identifier = %v, want ErrArgument", err)
	}
	mustRegisterClient(t, ledger, "c1")
	if _, err := ledger.RegisterClient("c1"); !errors.Is(err, impl.ErrDuplicateClient) {
		t.Fatalf("repeated RegisterClient = %v, want ErrDuplicateClient", err)
	}
	if _, err := ledger.WatchRound("ghost", 1); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("WatchRound for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := ledger.WatchRound("c1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("WatchRound on round zero = %v, want ErrArgument", err)
	}
	mustWatchRound(t, ledger, "c1", 1)
	if _, err := ledger.WatchRound("c1", 1); !errors.Is(err, impl.ErrDuplicateWatch) {
		t.Fatalf("repeated WatchRound = %v, want ErrDuplicateWatch", err)
	}
	if _, err := ledger.AppendRound(0, []byte("s1")); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AppendRound on round zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.AppendRound(1, nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AppendRound without a signature = %v, want ErrArgument", err)
	}
	if _, err := ledger.AppendRound(2, []byte("s2")); !errors.Is(err, impl.ErrRoundOrder) {
		t.Fatalf("AppendRound beyond the next round = %v, want ErrRoundOrder", err)
	}
	stats := ledger.Stats()
	if stats.Clients != 1 || stats.Rejected != 9 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one client and nine rejections", stats)
	}
	if got := ledger.Watches("c1"); !slices.Equal(got, []uint64{1}) {
		t.Fatalf("Watches(c1) = %v, want [1]", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAppendTicketLifecycle(t *testing.T) {
	ledger := newBeacon(t)
	mustRotateBeacon(t, ledger, 1)
	ticket := mustBeginAppend(t, ledger, 1, "s1")
	if err := ledger.AbortAppend(ticket.Ticket); err != nil {
		t.Fatalf("AbortAppend(%s): %v", ticket.Ticket, err)
	}
	if err := ledger.AbortAppend(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbortAppend = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.CommitAppend(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("CommitAppend after the abort = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.CommitAppend("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitAppend for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	second := mustBeginAppend(t, ledger, 1, "s2")
	if second.Ticket != "append-2" {
		t.Fatalf("second BeginAppend ticket = %q, want append-2", second.Ticket)
	}
	receipt := mustCommitAppend(t, ledger, second.Ticket)
	if receipt.Round != 1 || receipt.Head != 1 || receipt.Revision != 2 {
		t.Fatalf("CommitAppend = %+v, want the first round at revision 2", receipt)
	}
	stats := ledger.Stats()
	if stats.Appends != 1 || stats.Rejected != 3 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one append and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectWatchPastAndKeyOrder(t *testing.T) {
	ledger := newBeacon(t)
	mustRotateBeacon(t, ledger, 1)
	mustRegisterClient(t, ledger, "c1")
	mustAppendRound(t, ledger, 1, "s1")
	if _, err := ledger.WatchRound("c1", 1); !errors.Is(err, impl.ErrWatchPast) {
		t.Fatalf("WatchRound on the chain head = %v, want ErrWatchPast", err)
	}
	if _, err := ledger.WatchRound("c1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("WatchRound on round zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.RotateBeaconKey(1); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("RotateBeaconKey to the current generation = %v, want ErrKeyOrder", err)
	}
	if _, err := ledger.RotateBeaconKey(3); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("RotateBeaconKey skipping a generation = %v, want ErrKeyOrder", err)
	}
	if _, err := ledger.RotateBeaconKey(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RotateBeaconKey to generation zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.CommitAppend("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitAppend for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 6 || stats.Revision != 3 || stats.RoundsHeld != 1 {
		t.Fatalf("Stats() = %+v, want six rejections over one round", stats)
	}
	if got := ledger.SigningGeneration(); got != 1 {
		t.Fatalf("SigningGeneration() = %d, want rejected rotations to leave it at 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRoundClientAndKeyQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxRounds:     2,
		MaxClients:    2,
		MaxWatches:    1,
		MaxKeyHistory: 2,
		MaxScan:       16,
	}
	ledger := impl.NewBeaconLedger(cfg)
	mustRotateBeacon(t, ledger, 1)
	mustRotateBeacon(t, ledger, 2)
	if _, err := ledger.RotateBeaconKey(3); !errors.Is(err, impl.ErrKeyHistory) {
		t.Fatalf("RotateBeaconKey past the key history = %v, want ErrKeyHistory", err)
	}
	mustRegisterClient(t, ledger, "c1")
	mustRegisterClient(t, ledger, "c2")
	if _, err := ledger.RegisterClient("c3"); !errors.Is(err, impl.ErrClientLimit) {
		t.Fatalf("RegisterClient past the client capacity = %v, want ErrClientLimit", err)
	}
	mustAppendRound(t, ledger, 1, "s1")
	mustAppendRound(t, ledger, 2, "s2")
	if _, err := ledger.AppendRound(3, []byte("s3")); !errors.Is(err, impl.ErrRoundLimit) {
		t.Fatalf("AppendRound past the round capacity = %v, want ErrRoundLimit", err)
	}
	mustWatchRound(t, ledger, "c1", 3)
	if _, err := ledger.WatchRound("c1", 4); !errors.Is(err, impl.ErrWatchLimit) {
		t.Fatalf("WatchRound past the per-client budget = %v, want ErrWatchLimit", err)
	}
	tightClients := cfg
	tightClients.MaxClients = 1
	if err := ledger.Configure(tightClients); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the client count = %v, want ErrConfig", err)
	}
	tightWatches := cfg
	tightWatches.MaxWatches = 0
	if err := ledger.Configure(tightWatches); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the watch count = %v, want ErrConfig", err)
	}
	tightRounds := cfg
	tightRounds.MaxRounds = 1
	if err := ledger.Configure(tightRounds); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the round count = %v, want ErrConfig", err)
	}
	tightKeys := cfg
	tightKeys.MaxKeyHistory = 1
	if err := ledger.Configure(tightKeys); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the key count = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxRounds:     4,
		MaxClients:    4,
		MaxWatches:    3,
		MaxKeyHistory: 4,
		MaxScan:       24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustRegisterClient(t, ledger, "c3")
	mustAppendRound(t, ledger, 3, "s3")
	mustWatchRound(t, ledger, "c2", 4)
	if view, ok := ledger.Key(1); !ok || view.Rounds != 0 {
		t.Fatalf("Key(1) = %+v/%v, want no rounds on the retired generation", view, ok)
	}
	if view, ok := ledger.Key(2); !ok || view.Rounds != 3 {
		t.Fatalf("Key(2) = %+v/%v, want three signed rounds", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Rounds: 3, Clients: 3, Watches: 2, Keys: 2, Head: 3, Revision: 8,
	}) {
		t.Fatalf("Summary() = %+v, want three rounds over two keys", got)
	}
	stats := ledger.Stats()
	if stats.Rotations != 2 || stats.Appends != 3 || stats.Clients != 3 || stats.Rejected != 8 {
		t.Fatalf("Stats() = %+v, want two rotations, three appends and eight rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAppendDeliveryAndVerifyScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxRounds:     6,
		MaxClients:    6,
		MaxWatches:    4,
		MaxKeyHistory: 4,
		MaxScan:       8,
	}
	ledger := impl.NewBeaconLedger(cfg)
	mustRotateBeacon(t, ledger, 1)
	for _, client := range []string{"c0", "c1", "c2", "c3"} {
		mustRegisterClient(t, ledger, client)
	}
	for _, client := range []string{"c0", "c1", "c2", "c3"} {
		mustWatchRound(t, ledger, client, 1)
	}
	appendReceipt := mustAppendRound(t, ledger, 1, "s1")
	checkBeaconScan(t, appendReceipt.Scanned, ledger.Config().MaxScan)
	delivery := mustDeliverRound(t, ledger, 1)
	checkBeaconScan(t, delivery.Scanned, ledger.Config().MaxScan)
	if delivery.Delivered != 4 || delivery.Dropped != 0 {
		t.Fatalf("DeliverRound(1) = %+v, want four deliveries", delivery)
	}
	chain, err := ledger.VerifyChain()
	if err != nil {
		t.Fatalf("VerifyChain(): %v", err)
	}
	checkBeaconScan(t, chain.Scanned, ledger.Config().MaxScan)
	if got := ledger.Stats().Scanned; got < 1 || got > ledger.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, ledger.Config().MaxScan)
	}
	if got := ledger.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newBeacon(t)
	mustRotateBeacon(t, source, 1)
	mustRegisterClient(t, source, "c1")
	mustRegisterClient(t, source, "c2")
	mustWatchRound(t, source, "c1", 2)
	mustAppendRound(t, source, 1, "s1")
	mustAppendRound(t, source, 2, "s2")
	mustDeliverRound(t, source, 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBeaconLedger(impl.Config{
		MaxRounds:     10,
		MaxClients:    10,
		MaxWatches:    8,
		MaxKeyHistory: 8,
		MaxScan:       48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testBeaconConfig() {
		t.Fatalf("Config() after restore = %+v, want %+v", got, testBeaconConfig())
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.SigningGeneration(); got != 1 {
		t.Fatalf("SigningGeneration() after restore = %d, want 1", got)
	}
	if got := fresh.CurrentRound(); got != 2 {
		t.Fatalf("CurrentRound() after restore = %d, want 2", got)
	}
	if got := fresh.KeyCount(); got != 1 {
		t.Fatalf("KeyCount() after restore = %d, want 1", got)
	}
	if got := fresh.RoundCount(); got != 2 {
		t.Fatalf("RoundCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Round(2); !ok || view.Prev != 1 || view.KeyGen != 1 {
		t.Fatalf("Round(2) after restore = %+v/%v, want the linked second round", view, ok)
	}
	if view, ok := fresh.Client("c1"); !ok || view.Watches != 1 || view.Delivered != 1 {
		t.Fatalf("Client(c1) after restore = %+v/%v, want the delivered watch", view, ok)
	}
	if view, ok := fresh.Client("c2"); !ok || view.Watches != 0 {
		t.Fatalf("Client(c2) after restore = %+v/%v, want no watch", view, ok)
	}
	if got := fresh.Watches("c1"); !slices.Equal(got, []uint64{2}) {
		t.Fatalf("Watches(c1) after restore = %v, want [2]", got)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		Rounds: 2, Clients: 2, Watches: 1, Keys: 1, Head: 2, Revision: 6,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	mustRotateBeacon(t, fresh, 2)
	third := mustAppendRound(t, fresh, 3, "s3")
	if third.KeyGen != 2 || third.Head != 3 {
		t.Fatalf("AppendRound(3) after restore = %+v, want generation two", third)
	}
	if view, ok := fresh.Round(3); !ok || view.KeyGen != 2 || view.Prev != 2 {
		t.Fatalf("Round(3) after restore = %+v/%v, want the continued chain", view, ok)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	ledger := newBeacon(t)
	mustRotateBeacon(t, ledger, 1)
	mustRegisterClient(t, ledger, "c1")
	mustWatchRound(t, ledger, "c1", 2)
	mustAppendRound(t, ledger, 1, "s1")
	mustAppendRound(t, ledger, 2, "s2")
	mustDeliverRound(t, ledger, 2)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-beacon-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != 5 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 5", i, got)
		}
		if got := ledger.CurrentRound(); got != 2 {
			t.Fatalf("CurrentRound() after rejected payload %d = %d, want 2", i, got)
		}
		if got := ledger.RoundCount(); got != 2 {
			t.Fatalf("RoundCount() after rejected payload %d = %d, want 2", i, got)
		}
		if view, ok := ledger.Client("c1"); !ok || view.Watches != 1 || view.Delivered != 1 {
			t.Fatalf("Client(c1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelClientRegistrationAndWatches(t *testing.T) {
	ledger := newBeacon(t)
	mustRotateBeacon(t, ledger, 1)
	clients := []string{"c0", "c1", "c2", "c3", "c4", "c5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(clients))
	for _, client := range clients {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := ledger.RegisterClient(id); err != nil {
				failures <- err
			}
		}(client)
	}
	wg.Wait()
	for _, client := range clients {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := ledger.WatchRound(id, 1); err != nil {
				failures <- err
			}
		}(client)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel client operation: %v", err)
	}
	mustAppendRound(t, ledger, 1, "s1")
	report := mustDeliverRound(t, ledger, 1)
	if report.Delivered != 6 {
		t.Fatalf("DeliverRound(1) = %+v, want six deliveries", report)
	}
	stats := ledger.Stats()
	if stats.Clients != 6 || stats.Delivered != 6 || stats.Rejected != 0 || stats.WatchesHeld != 6 {
		t.Fatalf("Stats() = %+v, want six clients and six watches", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Rounds: 1, Clients: 6, Watches: 6, Keys: 1, Head: 1, Revision: 9,
	}) {
		t.Fatalf("Summary() = %+v, want six clients on one round", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

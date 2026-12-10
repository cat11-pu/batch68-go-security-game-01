package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-pkinit-preauthentication"
)

func testPreauthConfig() impl.Config {
	return impl.Config{
		MaxTrustAnchors: 4,
		MaxClients:      4,
		MaxCertChain:    3,
		MaxDHGroups:     3,
		MaxTickets:      4,
		MaxScan:         8,
	}
}

func newPreauthBroker(t *testing.T) *impl.PKINITPreauthBroker {
	t.Helper()
	return impl.NewPKINITPreauthBroker(testPreauthConfig())
}

func importAnchor(t *testing.T, broker *impl.PKINITPreauthBroker, anchor, issuer, subject string) impl.AnchorReceipt {
	t.Helper()
	receipt, err := broker.ImportTrustAnchor(anchor, issuer, subject)
	if err != nil {
		t.Fatalf("ImportTrustAnchor(%s): %v", anchor, err)
	}
	return receipt
}

func importDHGroup(t *testing.T, broker *impl.PKINITPreauthBroker, name string, bits int) {
	t.Helper()
	if err := broker.ImportDHGroup(name, bits); err != nil {
		t.Fatalf("ImportDHGroup(%s): %v", name, err)
	}
}

func registerClient(t *testing.T, broker *impl.PKINITPreauthBroker, client, certificate, anchor string, chain int) impl.ClientView {
	t.Helper()
	view, err := broker.RegisterClient(client, certificate, anchor, chain)
	if err != nil {
		t.Fatalf("RegisterClient(%s): %v", client, err)
	}
	return view
}

func beginPreauth(t *testing.T, broker *impl.PKINITPreauthBroker, client, dhGroup string) impl.TicketView {
	t.Helper()
	view, err := broker.BeginPreauth(client, dhGroup)
	if err != nil {
		t.Fatalf("BeginPreauth(%s, %s): %v", client, dhGroup, err)
	}
	return view
}

func completePreauth(t *testing.T, broker *impl.PKINITPreauthBroker, ticket, keyMaterial string) impl.PreauthReceipt {
	t.Helper()
	receipt, err := broker.CompletePreauth(ticket, keyMaterial)
	if err != nil {
		t.Fatalf("CompletePreauth(%s): %v", ticket, err)
	}
	return receipt
}

func authenticate(t *testing.T, broker *impl.PKINITPreauthBroker, client, keyMaterial string, generation uint64) impl.AuthView {
	t.Helper()
	view, err := broker.Authenticate(client, keyMaterial, generation)
	if err != nil {
		t.Fatalf("Authenticate(%s, %d): %v", client, generation, err)
	}
	return view
}

func wantPreauthNames(t *testing.T, what string, got, want []string) {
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

func seedPreauthBroker(t *testing.T, broker *impl.PKINITPreauthBroker) {
	t.Helper()
	importAnchor(t, broker, "anchor1", "corp-issuer", "corp-subject")
	importDHGroup(t, broker, "dh1", 2048)
	registerClient(t, broker, "client1", "cert1", "anchor1", 2)
}

func TestNewBrokerReportsEmptyState(t *testing.T) {
	broker := impl.NewPKINITPreauthBroker(testPreauthConfig())
	if got := broker.Config(); got != testPreauthConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testPreauthConfig())
	}
	if got := broker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := broker.TrustAnchors(); len(got) != 0 {
		t.Fatalf("TrustAnchors() = %v, want none", got)
	}
	if got := broker.TrustAnchorCount(); got != 0 {
		t.Fatalf("TrustAnchorCount() = %d, want 0", got)
	}
	if view, ok := broker.TrustAnchor("anchor1"); ok || view.Anchor != "" {
		t.Fatalf("TrustAnchor(anchor1) = %+v/%v, want an unknown anchor", view, ok)
	}
	if got := broker.DHGroups(); len(got) != 0 {
		t.Fatalf("DHGroups() = %v, want none", got)
	}
	if got := broker.DHGroupCount(); got != 0 {
		t.Fatalf("DHGroupCount() = %d, want 0", got)
	}
	if view, ok := broker.DHGroup("dh1"); ok || view.Name != "" {
		t.Fatalf("DHGroup(dh1) = %+v/%v, want an unknown group", view, ok)
	}
	if got := broker.Clients(); len(got) != 0 {
		t.Fatalf("Clients() = %v, want none", got)
	}
	if got := broker.ClientCount(); got != 0 {
		t.Fatalf("ClientCount() = %d, want 0", got)
	}
	if view, ok := broker.Client("client1"); ok || view.Client != "" {
		t.Fatalf("Client(client1) = %+v/%v, want an unknown client", view, ok)
	}
	if view, ok := broker.Certificate("client1"); ok || view.Certificate != "" {
		t.Fatalf("Certificate(client1) = %+v/%v, want no certificate", view, ok)
	}
	if view, ok := broker.Preauth("client1"); ok || view.Client != "" {
		t.Fatalf("Preauth(client1) = %+v/%v, want no preauth", view, ok)
	}
	if got := broker.Tickets("client1"); len(got) != 0 {
		t.Fatalf("Tickets(client1) = %v, want none", got)
	}
	if got := broker.TicketCount(); got != 0 {
		t.Fatalf("TicketCount() = %d, want 0", got)
	}
	if got := broker.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := broker.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := broker.LastPreauth(); got != (impl.PreauthReceipt{}) {
		t.Fatalf("LastPreauth() = %+v, want zero", got)
	}
	if got := broker.LastAuth(); got != (impl.AuthView{}) {
		t.Fatalf("LastAuth() = %+v, want zero", got)
	}
	if got := broker.LastEvict(); got != (impl.EvictReceipt{}) {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate() on an empty broker: %v", err)
	}
}

func TestImportAnchorsAndDHGroups(t *testing.T) {
	broker := newPreauthBroker(t)
	if got := importAnchor(t, broker, "anchor1", "corp-issuer", "corp-subject"); got != (impl.AnchorReceipt{Anchor: "anchor1", Issuer: "corp-issuer", Subject: "corp-subject", Revision: 1}) {
		t.Fatalf("ImportTrustAnchor(anchor1) = %+v, want the first anchor at revision 1", got)
	}
	importAnchor(t, broker, "anchor2", "other-issuer", "other-subject")
	wantPreauthNames(t, "TrustAnchors()", broker.TrustAnchors(), []string{"anchor1", "anchor2"})
	if got := broker.TrustAnchorCount(); got != 2 {
		t.Fatalf("TrustAnchorCount() = %d, want 2", got)
	}
	if view, ok := broker.TrustAnchor("anchor1"); !ok || view != (impl.AnchorView{Anchor: "anchor1", Issuer: "corp-issuer", Subject: "corp-subject", Clients: 0, Revision: 1}) {
		t.Fatalf("TrustAnchor(anchor1) = %+v/%v, want the imported anchor", view, ok)
	}
	if _, err := broker.ImportTrustAnchor("anchor1", "x", "y"); !errors.Is(err, impl.ErrDuplicateAnchor) {
		t.Fatalf("repeated ImportTrustAnchor = %v, want ErrDuplicateAnchor", err)
	}
	if _, err := broker.ImportTrustAnchor("", "x", "y"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportTrustAnchor with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := broker.ImportTrustAnchor("anchor3", "", "y"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportTrustAnchor with an empty issuer = %v, want ErrArgument", err)
	}
	if _, err := broker.ImportTrustAnchor("anchor3", "x", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportTrustAnchor with an empty subject = %v, want ErrArgument", err)
	}
	importDHGroup(t, broker, "dh1", 2048)
	importDHGroup(t, broker, "dh2", 3072)
	wantPreauthNames(t, "DHGroups()", broker.DHGroups(), []string{"dh1", "dh2"})
	if got := broker.DHGroupCount(); got != 2 {
		t.Fatalf("DHGroupCount() = %d, want 2", got)
	}
	if view, ok := broker.DHGroup("dh1"); !ok || view != (impl.DHGroupView{Name: "dh1", Bits: 2048, Revision: 3}) {
		t.Fatalf("DHGroup(dh1) = %+v/%v, want the imported group at revision 3", view, ok)
	}
	if err := broker.ImportDHGroup("dh1", 4096); !errors.Is(err, impl.ErrDuplicateDHGroup) {
		t.Fatalf("repeated ImportDHGroup = %v, want ErrDuplicateDHGroup", err)
	}
	if err := broker.ImportDHGroup("", 2048); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportDHGroup with an empty name = %v, want ErrArgument", err)
	}
	if err := broker.ImportDHGroup("dh3", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportDHGroup with zero bits = %v, want ErrArgument", err)
	}
	removed, err := broker.RemoveTrustAnchor("anchor2")
	if err != nil {
		t.Fatalf("RemoveTrustAnchor(anchor2): %v", err)
	}
	if removed != (impl.RemoveAnchorReceipt{Anchor: "anchor2", Clients: 0, Revision: 5}) {
		t.Fatalf("RemoveTrustAnchor(anchor2) = %+v, want the unused anchor removed at revision 5", removed)
	}
	if _, err := broker.RemoveTrustAnchor("anchor2"); !errors.Is(err, impl.ErrUnknownAnchor) {
		t.Fatalf("repeated RemoveTrustAnchor = %v, want ErrUnknownAnchor", err)
	}
	wantPreauthNames(t, "TrustAnchors()", broker.TrustAnchors(), []string{"anchor1"})
	if got := broker.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsShrink(t *testing.T) {
	broker := newPreauthBroker(t)
	importAnchor(t, broker, "anchor1", "issuer", "subject")
	importAnchor(t, broker, "anchor2", "issuer", "subject")
	importAnchor(t, broker, "anchor3", "issuer", "subject")
	shrink := impl.Config{
		MaxTrustAnchors: 2,
		MaxClients:      2,
		MaxCertChain:    2,
		MaxDHGroups:     2,
		MaxTickets:      2,
		MaxScan:         4,
	}
	if err := broker.Configure(shrink); err != nil {
		t.Fatalf("Configure(%+v) with three anchors held: %v", shrink, err)
	}
	if got := broker.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := broker.TrustAnchorCount(); got != 3 {
		t.Fatalf("TrustAnchorCount() after the shrink = %d, want the existing anchors kept", got)
	}
	if view, ok := broker.TrustAnchor("anchor3"); !ok || view.Issuer != "issuer" {
		t.Fatalf("TrustAnchor(anchor3) after the shrink = %+v/%v, want it kept", view, ok)
	}
	if _, err := broker.ImportTrustAnchor("anchor4", "issuer", "subject"); !errors.Is(err, impl.ErrAnchorLimit) {
		t.Fatalf("ImportTrustAnchor above the shrunk bound = %v, want ErrAnchorLimit", err)
	}
	if err := broker.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := shrink
	negative.MaxTickets = -1
	if err := broker.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative ticket bound = %v, want ErrConfig", err)
	}
	if got := broker.Config(); got != shrink {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, shrink)
	}
	if got := broker.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4 after three imports and one configure", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterClientAndCertificate(t *testing.T) {
	broker := newPreauthBroker(t)
	importAnchor(t, broker, "anchor1", "issuer", "subject")
	importDHGroup(t, broker, "dh1", 2048)
	view := registerClient(t, broker, "client1", "cert1", "anchor1", 2)
	if view != (impl.ClientView{
		Client: "client1", Certificate: "cert1", Chain: 2, CertificateGeneration: 1,
		Anchor: "anchor1", Preauths: 0, Retired: 0, Tickets: 0, Revision: 3,
	}) {
		t.Fatalf("RegisterClient = %+v, want the first certificate generation at revision 3", view)
	}
	if got, ok := broker.Client("client1"); !ok || got != view {
		t.Fatalf("Client(client1) = %+v/%v, want the registered client", got, ok)
	}
	wantPreauthNames(t, "Clients()", broker.Clients(), []string{"client1"})
	if got := broker.ClientCount(); got != 1 {
		t.Fatalf("ClientCount() = %d, want 1", got)
	}
	if got, ok := broker.Certificate("client1"); !ok || got != (impl.CertView{Client: "client1", Certificate: "cert1", Chain: 2, Generation: 1, Revision: 3}) {
		t.Fatalf("Certificate(client1) = %+v/%v, want the first certificate generation", got, ok)
	}
	rotated, err := broker.RotateCertificate("client1", "cert2", 3)
	if err != nil {
		t.Fatalf("RotateCertificate: %v", err)
	}
	if rotated != (impl.CertView{Client: "client1", Certificate: "cert2", Chain: 3, Generation: 2, Revision: 4}) {
		t.Fatalf("RotateCertificate = %+v, want certificate generation 2 at revision 4", rotated)
	}
	if got, ok := broker.Client("client1"); !ok || got.CertificateGeneration != 2 || got.Certificate != "cert2" || got.Chain != 3 {
		t.Fatalf("Client(client1) after the rotation = %+v/%v, want the new certificate", got, ok)
	}
	if _, err := broker.RotateCertificate("ghost", "cert3", 2); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("RotateCertificate for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := broker.RotateCertificate("client1", "", 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RotateCertificate with an empty certificate = %v, want ErrArgument", err)
	}
	if _, err := broker.RotateCertificate("client1", "cert3", 4); !errors.Is(err, impl.ErrChainLimit) {
		t.Fatalf("RotateCertificate above the chain bound = %v, want ErrChainLimit", err)
	}
	if got := broker.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPreauthRoundTrip(t *testing.T) {
	broker := newPreauthBroker(t)
	seedPreauthBroker(t, broker)
	ticket := beginPreauth(t, broker, "client1", "dh1")
	if ticket != (impl.TicketView{Ticket: ticket.Ticket, Client: "client1", Anchor: "anchor1", DHGroup: "dh1", CertificateGeneration: 1, Revision: 4}) {
		t.Fatalf("BeginPreauth = %+v, want a ticket at certificate generation 1", ticket)
	}
	wantPreauthNames(t, "Tickets(client1)", broker.Tickets("client1"), []string{ticket.Ticket})
	if got := broker.TicketCount(); got != 1 {
		t.Fatalf("TicketCount() = %d, want 1", got)
	}
	receipt := completePreauth(t, broker, ticket.Ticket, "key-1")
	if receipt != (impl.PreauthReceipt{Client: "client1", Generation: 1, Anchor: "anchor1", DHGroup: "dh1", CertificateGeneration: 1, Revision: 5}) {
		t.Fatalf("CompletePreauth = %+v, want the first preauth generation at revision 5", receipt)
	}
	if got := broker.LastPreauth(); got != receipt {
		t.Fatalf("LastPreauth() = %+v, want %+v", got, receipt)
	}
	if view, ok := broker.Preauth("client1"); !ok || view != (impl.PreauthView{Client: "client1", Generation: 1, Anchor: "anchor1", DHGroup: "dh1", CertificateGeneration: 1}) {
		t.Fatalf("Preauth(client1) = %+v/%v, want the active key", view, ok)
	}
	wantPreauthNames(t, "Tickets(client1)", broker.Tickets("client1"), nil)
	if got := broker.TicketCount(); got != 0 {
		t.Fatalf("TicketCount() = %d, want the ticket consumed", got)
	}
	auth := authenticate(t, broker, "client1", "key-1", 1)
	if auth != (impl.AuthView{Client: "client1", Generation: 1, Anchor: "anchor1", DHGroup: "dh1", CertificateGeneration: 1, Revision: 6}) {
		t.Fatalf("Authenticate = %+v, want the first generation accepted at revision 6", auth)
	}
	if got := broker.LastAuth(); got != auth {
		t.Fatalf("LastAuth() = %+v, want %+v", got, auth)
	}
	if _, ok := broker.Preauth("client1"); ok {
		t.Fatalf("Preauth(client1) is still active after the authentication")
	}
	if _, err := broker.Authenticate("client1", "key-1", 1); !errors.Is(err, impl.ErrUnknownPreauth) {
		t.Fatalf("repeated Authenticate = %v, want ErrUnknownPreauth", err)
	}
	if got, ok := broker.Client("client1"); !ok || got.Retired != 1 || got.Preauths != 0 || got.Tickets != 0 {
		t.Fatalf("Client(client1) = %+v/%v, want the generation retired", got, ok)
	}
	if got := broker.Summary(); got != (impl.Summary{Anchors: 1, DHGroups: 1, Clients: 1, Preauths: 0, Tickets: 0, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one idle client", got)
	}
	stats := broker.Stats()
	if stats.AnchorsImported != 1 || stats.DHGroupsImported != 1 || stats.ClientsRegistered != 1 ||
		stats.PreauthsStarted != 1 || stats.PreauthsCompleted != 1 || stats.Authenticated != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one completed preauth and one rejection", stats)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictPreauthRetiresGeneration(t *testing.T) {
	broker := newPreauthBroker(t)
	seedPreauthBroker(t, broker)
	ticket := beginPreauth(t, broker, "client1", "dh1")
	completePreauth(t, broker, ticket.Ticket, "key-1")
	evicted, err := broker.EvictPreauth("client1", 1)
	if err != nil {
		t.Fatalf("EvictPreauth: %v", err)
	}
	if evicted != (impl.EvictReceipt{Client: "client1", Generation: 1, Retired: 1, Revision: 6}) {
		t.Fatalf("EvictPreauth = %+v, want generation 1 retired at revision 6", evicted)
	}
	if _, ok := broker.Preauth("client1"); ok {
		t.Fatalf("Preauth(client1) is still active after the eviction")
	}
	if _, err := broker.Authenticate("client1", "key-1", 1); !errors.Is(err, impl.ErrUnknownPreauth) {
		t.Fatalf("Authenticate after the eviction = %v, want ErrUnknownPreauth", err)
	}
	next := beginPreauth(t, broker, "client1", "dh1")
	receipt := completePreauth(t, broker, next.Ticket, "key-2")
	if receipt.Generation != 2 {
		t.Fatalf("CompletePreauth after the eviction = %+v, want the next generation", receipt)
	}
	if _, err := broker.Authenticate("client1", "key-1", 1); !errors.Is(err, impl.ErrUnknownPreauth) {
		t.Fatalf("Authenticate with the retired key material = %v, want ErrUnknownPreauth", err)
	}
	if got := authenticate(t, broker, "client1", "key-2", 2); got.Generation != 2 {
		t.Fatalf("Authenticate = %+v, want generation 2 accepted", got)
	}
	if got, ok := broker.Client("client1"); !ok || got.Retired != 2 {
		t.Fatalf("Client(client1) = %+v/%v, want generation 2 retired", got, ok)
	}
	if got := broker.Stats().Evictions; got != 1 {
		t.Fatalf("Stats().Evictions = %d, want 1", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateCertificateInvalidatesPreauth(t *testing.T) {
	broker := newPreauthBroker(t)
	seedPreauthBroker(t, broker)
	stale := beginPreauth(t, broker, "client1", "dh1")
	if _, err := broker.RotateCertificate("client1", "cert2", 2); err != nil {
		t.Fatalf("RotateCertificate: %v", err)
	}
	if _, err := broker.CompletePreauth(stale.Ticket, "key-1"); !errors.Is(err, impl.ErrStaleCertificate) {
		t.Fatalf("CompletePreauth after a certificate rotation = %v, want ErrStaleCertificate", err)
	}
	if err := broker.AbortPreauth(stale.Ticket); err != nil {
		t.Fatalf("AbortPreauth: %v", err)
	}
	ticket := beginPreauth(t, broker, "client1", "dh1")
	completePreauth(t, broker, ticket.Ticket, "key-1")
	if _, ok := broker.Preauth("client1"); !ok {
		t.Fatalf("Preauth(client1) is missing after the completion")
	}
	if _, err := broker.RotateCertificate("client1", "cert3", 2); err != nil {
		t.Fatalf("RotateCertificate: %v", err)
	}
	if _, ok := broker.Preauth("client1"); ok {
		t.Fatalf("Preauth(client1) survived the certificate rotation")
	}
	if _, err := broker.Authenticate("client1", "key-1", 1); !errors.Is(err, impl.ErrUnknownPreauth) {
		t.Fatalf("Authenticate after the rotation = %v, want ErrUnknownPreauth", err)
	}
	next := beginPreauth(t, broker, "client1", "dh1")
	receipt := completePreauth(t, broker, next.Ticket, "key-2")
	if receipt.Generation != 2 || receipt.CertificateGeneration != 3 {
		t.Fatalf("CompletePreauth after the rotation = %+v, want generation 2 over certificate generation 3", receipt)
	}
	authenticate(t, broker, "client1", "key-2", 2)
	if got, ok := broker.Client("client1"); !ok || got.Retired != 2 || got.CertificateGeneration != 3 {
		t.Fatalf("Client(client1) = %+v/%v, want both generations advanced", got, ok)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedAnchorsAndGroups(t *testing.T) {
	cfg := impl.Config{
		MaxTrustAnchors: 2,
		MaxClients:      2,
		MaxCertChain:    2,
		MaxDHGroups:     2,
		MaxTickets:      2,
		MaxScan:         4,
	}
	broker := impl.NewPKINITPreauthBroker(cfg)
	importAnchor(t, broker, "anchor1", "issuer", "subject")
	importAnchor(t, broker, "anchor2", "issuer", "subject")
	if _, err := broker.ImportTrustAnchor("anchor3", "issuer", "subject"); !errors.Is(err, impl.ErrAnchorLimit) {
		t.Fatalf("ImportTrustAnchor past the anchor cap = %v, want ErrAnchorLimit", err)
	}
	importDHGroup(t, broker, "dh1", 2048)
	importDHGroup(t, broker, "dh2", 3072)
	if err := broker.ImportDHGroup("dh3", 4096); !errors.Is(err, impl.ErrDHGroupLimit) {
		t.Fatalf("ImportDHGroup past the group cap = %v, want ErrDHGroupLimit", err)
	}
	if err := broker.ImportDHGroup("", 2048); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportDHGroup with an empty name = %v, want ErrArgument", err)
	}
	if err := broker.ImportDHGroup("dh4", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportDHGroup with zero bits = %v, want ErrArgument", err)
	}
	if _, err := broker.ImportTrustAnchor("", "issuer", "subject"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportTrustAnchor with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := broker.ImportTrustAnchor("anchor3", "", "subject"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportTrustAnchor with an empty issuer = %v, want ErrArgument", err)
	}
	if _, err := broker.ImportTrustAnchor("anchor3", "issuer", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ImportTrustAnchor with an empty subject = %v, want ErrArgument", err)
	}
	if _, err := broker.RemoveTrustAnchor("ghost"); !errors.Is(err, impl.ErrUnknownAnchor) {
		t.Fatalf("RemoveTrustAnchor for an unknown anchor = %v, want ErrUnknownAnchor", err)
	}
	if got := broker.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if got := broker.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedClients(t *testing.T) {
	cfg := impl.Config{
		MaxTrustAnchors: 2,
		MaxClients:      2,
		MaxCertChain:    2,
		MaxDHGroups:     2,
		MaxTickets:      2,
		MaxScan:         4,
	}
	broker := impl.NewPKINITPreauthBroker(cfg)
	importAnchor(t, broker, "anchor1", "issuer", "subject")
	if _, err := broker.RegisterClient("", "cert1", "anchor1", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClient with an empty client = %v, want ErrArgument", err)
	}
	if _, err := broker.RegisterClient("client1", "", "anchor1", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClient with an empty certificate = %v, want ErrArgument", err)
	}
	if _, err := broker.RegisterClient("client1", "cert1", "ghost", 1); !errors.Is(err, impl.ErrUnknownAnchor) {
		t.Fatalf("RegisterClient against an unknown anchor = %v, want ErrUnknownAnchor", err)
	}
	if _, err := broker.RegisterClient("client1", "cert1", "anchor1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClient with a zero chain = %v, want ErrArgument", err)
	}
	if _, err := broker.RegisterClient("client1", "cert1", "anchor1", 3); !errors.Is(err, impl.ErrChainLimit) {
		t.Fatalf("RegisterClient above the chain bound = %v, want ErrChainLimit", err)
	}
	registerClient(t, broker, "client1", "cert1", "anchor1", 1)
	registerClient(t, broker, "client2", "cert2", "anchor1", 1)
	if _, err := broker.RegisterClient("client1", "cert3", "anchor1", 1); !errors.Is(err, impl.ErrDuplicateClient) {
		t.Fatalf("repeated RegisterClient = %v, want ErrDuplicateClient", err)
	}
	if _, err := broker.RegisterClient("client3", "cert3", "anchor1", 1); !errors.Is(err, impl.ErrClientLimit) {
		t.Fatalf("RegisterClient past the client cap = %v, want ErrClientLimit", err)
	}
	if view, ok := broker.Client("ghost"); ok || view.Client != "" {
		t.Fatalf("Client(ghost) = %+v/%v, want an unknown client", view, ok)
	}
	if got := broker.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := broker.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPreauthExchanges(t *testing.T) {
	broker := newPreauthBroker(t)
	importAnchor(t, broker, "anchor1", "issuer", "subject")
	importAnchor(t, broker, "anchor2", "issuer", "subject")
	importDHGroup(t, broker, "dh1", 2048)
	registerClient(t, broker, "client1", "cert1", "anchor1", 2)
	registerClient(t, broker, "client2", "cert2", "anchor2", 2)
	if _, err := broker.BeginPreauth("", "dh1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginPreauth with an empty client = %v, want ErrArgument", err)
	}
	if _, err := broker.BeginPreauth("ghost", "dh1"); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("BeginPreauth for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := broker.BeginPreauth("client1", "ghost"); !errors.Is(err, impl.ErrUnknownDHGroup) {
		t.Fatalf("BeginPreauth with an unknown DH group = %v, want ErrUnknownDHGroup", err)
	}
	if _, err := broker.CompletePreauth("ghost", "key-1"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CompletePreauth with an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := broker.CompletePreauth("", "key-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CompletePreauth with an empty ticket = %v, want ErrArgument", err)
	}
	ticket := beginPreauth(t, broker, "client1", "dh1")
	if _, err := broker.CompletePreauth(ticket.Ticket, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CompletePreauth with empty key material = %v, want ErrArgument", err)
	}
	completePreauth(t, broker, ticket.Ticket, "key-1")
	if _, err := broker.Authenticate("", "key-1", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Authenticate with an empty client = %v, want ErrArgument", err)
	}
	if _, err := broker.Authenticate("ghost", "key-1", 1); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("Authenticate for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := broker.Authenticate("client2", "key-1", 1); !errors.Is(err, impl.ErrUnknownPreauth) {
		t.Fatalf("Authenticate without a preauth = %v, want ErrUnknownPreauth", err)
	}
	if _, err := broker.Authenticate("client1", "key-9", 1); !errors.Is(err, impl.ErrStalePreauth) {
		t.Fatalf("Authenticate with the wrong key material = %v, want ErrStalePreauth", err)
	}
	if _, err := broker.Authenticate("client1", "key-1", 2); !errors.Is(err, impl.ErrStalePreauth) {
		t.Fatalf("Authenticate with the wrong generation = %v, want ErrStalePreauth", err)
	}
	if err := broker.AbortPreauth("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("AbortPreauth with an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := broker.RemoveTrustAnchor("anchor2"); err != nil {
		t.Fatalf("RemoveTrustAnchor(anchor2): %v", err)
	}
	if _, err := broker.BeginPreauth("client2", "dh1"); !errors.Is(err, impl.ErrUnknownAnchor) {
		t.Fatalf("BeginPreauth against a removed anchor = %v, want ErrUnknownAnchor", err)
	}
	if got := authenticate(t, broker, "client1", "key-1", 1); got.Generation != 1 {
		t.Fatalf("Authenticate = %+v, want the untouched preauth still usable", got)
	}
	if got := broker.Stats().Rejected; got != 13 {
		t.Fatalf("Stats().Rejected = %d, want 13", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAnchorAndClientQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxTrustAnchors: 2,
		MaxClients:      2,
		MaxCertChain:    2,
		MaxDHGroups:     2,
		MaxTickets:      2,
		MaxScan:         4,
	}
	broker := impl.NewPKINITPreauthBroker(cfg)
	importAnchor(t, broker, "anchor1", "issuer", "subject")
	importAnchor(t, broker, "anchor2", "issuer", "subject")
	if _, err := broker.ImportTrustAnchor("anchor3", "issuer", "subject"); !errors.Is(err, impl.ErrAnchorLimit) {
		t.Fatalf("ImportTrustAnchor past the anchor cap = %v, want ErrAnchorLimit", err)
	}
	registerClient(t, broker, "client1", "cert1", "anchor1", 1)
	registerClient(t, broker, "client2", "cert2", "anchor2", 1)
	if _, err := broker.RegisterClient("client3", "cert3", "anchor1", 1); !errors.Is(err, impl.ErrClientLimit) {
		t.Fatalf("RegisterClient past the client cap = %v, want ErrClientLimit", err)
	}
	wide := cfg
	wide.MaxTrustAnchors = 3
	wide.MaxClients = 3
	if err := broker.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	importAnchor(t, broker, "anchor3", "issuer", "subject")
	registerClient(t, broker, "client3", "cert3", "anchor1", 1)
	if got := broker.TrustAnchorCount(); got != 3 {
		t.Fatalf("TrustAnchorCount() = %d, want 3", got)
	}
	if got := broker.ClientCount(); got != 3 {
		t.Fatalf("ClientCount() = %d, want 3", got)
	}
	if got := broker.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTicketBudgetAndGenerationSequence(t *testing.T) {
	broker := newPreauthBroker(t)
	seedPreauthBroker(t, broker)
	first := beginPreauth(t, broker, "client1", "dh1")
	second := beginPreauth(t, broker, "client1", "dh1")
	if _, err := broker.BeginPreauth("client1", "dh1"); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("BeginPreauth past the ticket budget = %v, want ErrTicketLimit", err)
	}
	if err := broker.AbortPreauth(first.Ticket); err != nil {
		t.Fatalf("AbortPreauth: %v", err)
	}
	if got := broker.TicketCount(); got != 1 {
		t.Fatalf("TicketCount() = %d after the abort, want 1", got)
	}
	third := beginPreauth(t, broker, "client1", "dh1")
	wantPreauthNames(t, "Tickets(client1)", broker.Tickets("client1"), []string{second.Ticket, third.Ticket})
	completePreauth(t, broker, second.Ticket, "key-1")
	if err := broker.AbortPreauth(third.Ticket); err != nil {
		t.Fatalf("AbortPreauth: %v", err)
	}
	if got := broker.TicketCount(); got != 0 {
		t.Fatalf("TicketCount() = %d, want 0", got)
	}
	if _, err := broker.EvictPreauth("client1", 1); err != nil {
		t.Fatalf("EvictPreauth: %v", err)
	}
	next := beginPreauth(t, broker, "client1", "dh1")
	receipt := completePreauth(t, broker, next.Ticket, "key-2")
	if receipt.Generation != 2 {
		t.Fatalf("CompletePreauth after the eviction = %+v, want generation 2", receipt)
	}
	if got := broker.Tickets("client1"); len(got) != 0 {
		t.Fatalf("Tickets(client1) = %v, want the completion to consume the ticket", got)
	}
	stats := broker.Stats()
	if stats.PreauthsStarted != 4 || stats.PreauthsAborted != 2 || stats.PreauthsCompleted != 2 || stats.Evictions != 1 {
		t.Fatalf("Stats() = %+v, want four starts, two aborts and two completions", stats)
	}
	stale := beginPreauth(t, broker, "client1", "dh1")
	if _, err := broker.RotateCertificate("client1", "cert2", 2); err != nil {
		t.Fatalf("RotateCertificate: %v", err)
	}
	swept, err := broker.SweepTickets()
	if err != nil {
		t.Fatalf("SweepTickets: %v", err)
	}
	if swept.Swept != 1 || swept.Remaining != 0 {
		t.Fatalf("SweepTickets = %+v, want the stale ticket closed", swept)
	}
	if swept.Scanned < 1 || swept.Scanned > testPreauthConfig().MaxScan {
		t.Fatalf("SweepTickets scanned %d entries, want between 1 and %d", swept.Scanned, testPreauthConfig().MaxScan)
	}
	if got := broker.TicketCount(); got != 0 {
		t.Fatalf("TicketCount() after the sweep = %d, want 0", got)
	}
	wantPreauthNames(t, "Tickets(client1)", broker.Tickets("client1"), nil)
	if _, err := broker.CompletePreauth(stale.Ticket, "key-3"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CompletePreauth on the swept ticket = %v, want ErrUnknownTicket", err)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsPreauth(t *testing.T) {
	source := newPreauthBroker(t)
	seedPreauthBroker(t, source)
	ticket := beginPreauth(t, source, "client1", "dh1")
	completePreauth(t, source, ticket.Ticket, "key-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPKINITPreauthBroker(impl.Config{
		MaxTrustAnchors: 1,
		MaxClients:      1,
		MaxCertChain:    1,
		MaxDHGroups:     1,
		MaxTickets:      1,
		MaxScan:         2,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testPreauthConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != source.Generation()+1 {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation()+1)
	}
	wantPreauthNames(t, "TrustAnchors()", fresh.TrustAnchors(), []string{"anchor1"})
	wantPreauthNames(t, "Clients()", fresh.Clients(), []string{"client1"})
	view, ok := fresh.Client("client1")
	if !ok || view.CertificateGeneration != 1 || view.Anchor != "anchor1" || view.Retired != 0 || view.Tickets != 0 {
		t.Fatalf("Client(client1) after restore = %+v/%v, want the snapshot binding", view, ok)
	}
	if preauth, ok := fresh.Preauth("client1"); !ok || preauth.Generation != 1 || preauth.DHGroup != "dh1" {
		t.Fatalf("Preauth(client1) after restore = %+v/%v, want the active key", preauth, ok)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-preauth-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Client("client1"); !ok || view.CertificateGeneration != 1 {
			t.Fatalf("Client(client1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if preauth, ok := fresh.Preauth("client1"); !ok || preauth.Generation != 1 {
			t.Fatalf("Preauth(client1) after rejected payload %d = %+v/%v, want it unchanged", i, preauth, ok)
		}
	}
	if got := authenticate(t, fresh, "client1", "key-1", 1); got.Generation != 1 {
		t.Fatalf("Authenticate after restore = %+v, want the restored key accepted", got)
	}
	next := beginPreauth(t, fresh, "client1", "dh1")
	receipt := completePreauth(t, fresh, next.Ticket, "key-2")
	if receipt.Generation != 2 {
		t.Fatalf("CompletePreauth after restore = %+v, want generation 2", receipt)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoredBrokerContinuesLifecycle(t *testing.T) {
	source := newPreauthBroker(t)
	seedPreauthBroker(t, source)
	ticket := beginPreauth(t, source, "client1", "dh1")
	completePreauth(t, source, ticket.Ticket, "key-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newPreauthBroker(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	evicted, err := fresh.EvictPreauth("client1", 1)
	if err != nil {
		t.Fatalf("EvictPreauth: %v", err)
	}
	if evicted.Retired != 1 {
		t.Fatalf("EvictPreauth = %+v, want generation 1 retired", evicted)
	}
	rotated, err := fresh.RotateCertificate("client1", "cert2", 2)
	if err != nil {
		t.Fatalf("RotateCertificate: %v", err)
	}
	if rotated.Generation != 2 {
		t.Fatalf("RotateCertificate = %+v, want certificate generation 2", rotated)
	}
	next := beginPreauth(t, fresh, "client1", "dh1")
	receipt := completePreauth(t, fresh, next.Ticket, "key-2")
	if receipt.Generation != 2 || receipt.CertificateGeneration != 2 {
		t.Fatalf("CompletePreauth = %+v, want preauth generation 2 over certificate generation 2", receipt)
	}
	if got := authenticate(t, fresh, "client1", "key-2", 2); got.Generation != 2 {
		t.Fatalf("Authenticate = %+v, want generation 2 accepted", got)
	}
	if _, err := fresh.Authenticate("client1", "key-1", 1); !errors.Is(err, impl.ErrUnknownPreauth) {
		t.Fatalf("Authenticate with the retired material = %v, want ErrUnknownPreauth", err)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelPreauthOnDistinctClients(t *testing.T) {
	broker := newPreauthBroker(t)
	importAnchor(t, broker, "anchor1", "issuer", "subject")
	importDHGroup(t, broker, "dh1", 2048)
	clients := []string{"client1", "client2", "client3", "client4"}
	for _, client := range clients {
		registerClient(t, broker, client, "cert-"+client, "anchor1", 2)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(clients))
	for _, client := range clients {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			ticket, err := broker.BeginPreauth(name, "dh1")
			if err != nil {
				failures <- err
				return
			}
			receipt, err := broker.CompletePreauth(ticket.Ticket, "key-"+name)
			if err != nil {
				failures <- err
				return
			}
			if _, err := broker.Authenticate(name, "key-"+name, receipt.Generation); err != nil {
				failures <- err
			}
		}(client)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("preauth exchange: %v", err)
	}
	for _, client := range clients {
		if view, ok := broker.Client(client); !ok || view.Retired != 1 || view.Preauths != 0 || view.Tickets != 0 {
			t.Fatalf("Client(%s) = %+v/%v, want one retired generation", client, view, ok)
		}
	}
	stats := broker.Stats()
	if stats.PreauthsCompleted != 4 || stats.Authenticated != 4 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want four parallel preauth exchanges", stats)
	}
	if got := broker.Summary(); got != (impl.Summary{Anchors: 1, DHGroups: 1, Clients: 4, Preauths: 0, Tickets: 0, Revision: 18}) {
		t.Fatalf("Summary() = %+v, want four idle clients", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

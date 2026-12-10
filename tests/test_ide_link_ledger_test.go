package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-spdm-ide-link-encryption"
)

func testIDELinkConfig() impl.Config {
	return impl.Config{
		MaxLinks:           4,
		MaxSessionsPerLink: 4,
		MaxKeyHistory:      4,
		ReplayWindow:       4,
		MaxScan:            32,
	}
}

func newIDELedger(t *testing.T) *impl.IDELinkLedger {
	t.Helper()
	return impl.NewIDELinkLedger(testIDELinkConfig())
}

func mustLink(t *testing.T, ledger *impl.IDELinkLedger, link string) impl.LinkView {
	t.Helper()
	view, err := ledger.AddLink(link)
	if err != nil {
		t.Fatalf("AddLink(%s): %v", link, err)
	}
	return view
}

func mustInstall(t *testing.T, ledger *impl.IDELinkLedger, link string, keyBytes int32) impl.KeyView {
	t.Helper()
	view, err := ledger.InstallKey(link, keyBytes)
	if err != nil {
		t.Fatalf("InstallKey(%s, %d): %v", link, keyBytes, err)
	}
	return view
}

func mustUpdate(t *testing.T, ledger *impl.IDELinkLedger, link string, keyBytes int32) impl.KeyView {
	t.Helper()
	view, err := ledger.UpdateIDEKey(link, keyBytes)
	if err != nil {
		t.Fatalf("UpdateIDEKey(%s, %d): %v", link, keyBytes, err)
	}
	return view
}

func mustSession(t *testing.T, ledger *impl.IDELinkLedger, link, session string, keyGen uint64) impl.SessionView {
	t.Helper()
	view, err := ledger.EstablishIDESession(link, session, keyGen)
	if err != nil {
		t.Fatalf("EstablishIDESession(%s, %s, %d): %v", link, session, keyGen, err)
	}
	return view
}

func mustFrame(t *testing.T, ledger *impl.IDELinkLedger, session string, seq uint64) impl.DecryptReceipt {
	t.Helper()
	receipt, err := ledger.DecryptFrame(session, seq)
	if err != nil {
		t.Fatalf("DecryptFrame(%s, %d): %v", session, seq, err)
	}
	checkIDEScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkIDEScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantIDEStrings(t *testing.T, what string, got, want []string) {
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

func TestNewLedgerReportsEmptyShape(t *testing.T) {
	ledger := impl.NewIDELinkLedger(testIDELinkConfig())
	if got := ledger.Config(); got != testIDELinkConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testIDELinkConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.LinkCount(); got != 0 {
		t.Fatalf("LinkCount() = %d, want 0", got)
	}
	if got := ledger.Links(); len(got) != 0 {
		t.Fatalf("Links() = %v, want none", got)
	}
	if view, ok := ledger.Link("l1"); ok || view.Link != "" {
		t.Fatalf("Link(l1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.KeyCount("l1"); got != 0 {
		t.Fatalf("KeyCount(l1) = %d, want 0", got)
	}
	if got := ledger.Keys("l1"); len(got) != 0 {
		t.Fatalf("Keys(l1) = %v, want none", got)
	}
	if view, ok := ledger.Key("l1", 1); ok || view.Link != "" {
		t.Fatalf("Key(l1, 1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.KeySessions("l1", 1); len(got) != 0 {
		t.Fatalf("KeySessions(l1, 1) = %v, want none", got)
	}
	if got := ledger.SessionCount("l1"); got != 0 {
		t.Fatalf("SessionCount(l1) = %d, want 0", got)
	}
	if got := ledger.Sessions("l1"); len(got) != 0 {
		t.Fatalf("Sessions(l1) = %v, want none", got)
	}
	if view, ok := ledger.Session("s1"); ok || view.Session != "" {
		t.Fatalf("Session(s1) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.Window("s1"); ok || view.Session != "" {
		t.Fatalf("Window(s1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastDecrypt(); got != (impl.DecryptReceipt{}) {
		t.Fatalf("LastDecrypt() = %+v, want zero", got)
	}
	if got := ledger.LastSeal(); got != (impl.SealReport{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if got := ledger.LastRetire(); got != (impl.RetireReport{}) {
		t.Fatalf("LastRetire() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newIDELedger(t)
	mustLink(t, ledger, "l1")
	mustLink(t, ledger, "l2")
	tight := testIDELinkConfig()
	tight.MaxLinks = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the link count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testIDELinkConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testIDELinkConfig()
	negative.ReplayWindow = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative replay width = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxLinks:           6,
		MaxSessionsPerLink: 6,
		MaxKeyHistory:      6,
		ReplayWindow:       8,
		MaxScan:            40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustLink(t, ledger, "l3")
	if view != (impl.LinkView{Link: "l3"}) {
		t.Fatalf("AddLink(l3) = %+v, want a fresh link", view)
	}
	stats := ledger.Stats()
	if stats.Links != 3 || stats.Rejected != 3 || stats.LinksHeld != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three links and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInstallKeysIndexGenerations(t *testing.T) {
	ledger := newIDELedger(t)
	link := mustLink(t, ledger, "l1")
	if link != (impl.LinkView{Link: "l1", KeyGen: 0}) {
		t.Fatalf("AddLink(l1) = %+v, want a link without keys", link)
	}
	first := mustInstall(t, ledger, "l1", 32)
	if first != (impl.KeyView{Link: "l1", KeyGen: 1, Bytes: 32}) {
		t.Fatalf("InstallKey(l1, 32) = %+v, want generation one", first)
	}
	view, ok := ledger.Link("l1")
	if !ok || view != (impl.LinkView{Link: "l1", KeyGen: 1, Keys: 1}) {
		t.Fatalf("Link(l1) = %+v/%v, want generation one", view, ok)
	}
	if got := ledger.KeyCount("l1"); got != 1 {
		t.Fatalf("KeyCount(l1) = %d, want 1", got)
	}
	if got, ok := ledger.Key("l1", 1); !ok || got != first {
		t.Fatalf("Key(l1, 1) = %+v/%v, want the installed key", got, ok)
	}
	second := mustUpdate(t, ledger, "l1", 64)
	if second != (impl.KeyView{Link: "l1", KeyGen: 2, Bytes: 64}) {
		t.Fatalf("UpdateIDEKey(l1, 64) = %+v, want generation two", second)
	}
	if got := ledger.Keys("l1"); !slices.Equal(got, []impl.KeyView{first, second}) {
		t.Fatalf("Keys(l1) = %+v, want generation one then two", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Links: 1, Keys: 2, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one link over two generations", got)
	}
	stats := ledger.Stats()
	if stats.Links != 1 || stats.Keys != 2 || stats.KeysHeld != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one link and two keys", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEstablishSessionAndDecryptFrames(t *testing.T) {
	ledger := newIDELedger(t)
	mustLink(t, ledger, "l1")
	mustInstall(t, ledger, "l1", 32)
	session := mustSession(t, ledger, "l1", "s1", 1)
	if session != (impl.SessionView{Session: "s1", Link: "l1", KeyGen: 1, Active: true}) {
		t.Fatalf("EstablishIDESession(l1, s1, 1) = %+v, want a fresh session", session)
	}
	first := mustFrame(t, ledger, "s1", 1)
	first.Scanned = 0
	if first != (impl.DecryptReceipt{
		Link: "l1", Session: "s1", Seq: 1, KeyGen: 1, Highest: 1, Received: 1, Revision: 4,
	}) {
		t.Fatalf("DecryptFrame(s1, 1) = %+v, want the first frame at revision 4", first)
	}
	second := mustFrame(t, ledger, "s1", 2)
	if second.Highest != 2 || second.Received != 2 || second.Revision != 5 || second.Scanned != 1 {
		t.Fatalf("DecryptFrame(s1, 2) = %+v, want two received frames at revision 5", second)
	}
	gap := mustFrame(t, ledger, "s1", 4)
	if gap.Highest != 4 || gap.Received != 3 || gap.Revision != 6 {
		t.Fatalf("DecryptFrame(s1, 4) = %+v, want three received frames at revision 6", gap)
	}
	if got, ok := ledger.Window("s1"); !ok || got != (impl.WindowView{
		Session: "s1", Highest: 4, Floor: 1, Received: 3,
	}) {
		t.Fatalf("Window(s1) = %+v/%v, want sequences one, two and four", got, ok)
	}
	if got, ok := ledger.Session("s1"); !ok || got != (impl.SessionView{
		Session: "s1", Link: "l1", KeyGen: 1, Highest: 4, Received: 3, Active: true,
	}) {
		t.Fatalf("Session(s1) = %+v/%v, want the accepted frames", got, ok)
	}
	if got := ledger.LastDecrypt(); got != gap {
		t.Fatalf("LastDecrypt() = %+v, want %+v", got, gap)
	}
	wantIDEStrings(t, "KeySessions(l1, 1)", ledger.KeySessions("l1", 1), []string{"s1"})
	if got := ledger.Summary(); got != (impl.Summary{Links: 1, Keys: 1, Sessions: 1, Windows: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want one live session and window", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpdateKeyMakesOldGenerationStale(t *testing.T) {
	ledger := newIDELedger(t)
	mustLink(t, ledger, "l1")
	mustInstall(t, ledger, "l1", 32)
	mustSession(t, ledger, "l1", "s1", 1)
	mustFrame(t, ledger, "s1", 1)
	key := mustUpdate(t, ledger, "l1", 64)
	if key != (impl.KeyView{Link: "l1", KeyGen: 2, Bytes: 64}) {
		t.Fatalf("UpdateIDEKey(l1, 64) = %+v, want generation two", key)
	}
	if view, ok := ledger.Link("l1"); !ok || view.KeyGen != 2 || view.Keys != 2 {
		t.Fatalf("Link(l1) = %+v/%v, want generation two over two keys", view, ok)
	}
	if _, err := ledger.DecryptFrame("s1", 2); !errors.Is(err, impl.ErrKeyStale) {
		t.Fatalf("DecryptFrame on the previous generation = %v, want ErrKeyStale", err)
	}
	if _, err := ledger.EstablishIDESession("l1", "s1", 2); !errors.Is(err, impl.ErrDuplicateSession) {
		t.Fatalf("EstablishIDESession over an active identifier = %v, want ErrDuplicateSession", err)
	}
	fresh := mustSession(t, ledger, "l1", "s2", 2)
	if fresh.KeyGen != 2 {
		t.Fatalf("EstablishIDESession(l1, s2, 2) = %+v, want generation two", fresh)
	}
	receipt := mustFrame(t, ledger, "s2", 1)
	if receipt.KeyGen != 2 || receipt.Revision != 7 {
		t.Fatalf("DecryptFrame(s2, 1) = %+v, want the new generation at revision 7", receipt)
	}
	report, err := ledger.CloseSession("s1", 1)
	if err != nil {
		t.Fatalf("CloseSession(s1, 1): %v", err)
	}
	if report != (impl.CloseReport{Session: "s1", Link: "l1", KeyGen: 1, Sessions: 1, Revision: 8}) {
		t.Fatalf("CloseSession(s1, 1) = %+v, want one session left at revision 8", report)
	}
	if got := ledger.SessionCount("l1"); got != 1 {
		t.Fatalf("SessionCount(l1) = %d, want the closed session released", got)
	}
	if view, ok := ledger.Session("s1"); ok || view.Session != "" {
		t.Fatalf("Session(s1) = %+v/%v, want the closed session gone", view, ok)
	}
	stats := ledger.Stats()
	if stats.Keys != 2 || stats.Frames != 2 || stats.Closed != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two keys, two frames and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRetireKeyDropsOldGeneration(t *testing.T) {
	ledger := newIDELedger(t)
	mustLink(t, ledger, "l1")
	mustInstall(t, ledger, "l1", 32)
	mustUpdate(t, ledger, "l1", 64)
	report, err := ledger.RetireKey("l1", 1, 2)
	if err != nil {
		t.Fatalf("RetireKey(l1, 1, 2): %v", err)
	}
	checkIDEScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.RetireReport{Link: "l1", KeyGen: 1, Sessions: 0, Closed: 0, Revision: 4}) {
		t.Fatalf("RetireKey(l1, 1, 2) = %+v, want the first generation gone at revision 4", report)
	}
	if _, ok := ledger.Key("l1", 1); ok {
		t.Fatalf("Key(l1, 1) = true, want the retired generation gone")
	}
	if got := ledger.Keys("l1"); len(got) != 1 || got[0].KeyGen != 2 {
		t.Fatalf("Keys(l1) = %+v, want only generation two", got)
	}
	if view, ok := ledger.Link("l1"); !ok || view.Keys != 1 || view.KeyGen != 2 {
		t.Fatalf("Link(l1) = %+v/%v, want one key generation left", view, ok)
	}
	if _, err := ledger.RetireKey("l1", 2, 2); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("RetireKey of the current generation = %v, want ErrKeyOrder", err)
	}
	if got := ledger.LastRetire(); got != report {
		t.Fatalf("LastRetire() = %+v, want %+v", got, report)
	}
	stats := ledger.Stats()
	if stats.Retires != 1 || stats.Rejected != 1 || stats.KeysHeld != 1 {
		t.Fatalf("Stats() = %+v, want one retire and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealGenerationTwoStage(t *testing.T) {
	ledger := newIDELedger(t)
	mustLink(t, ledger, "l1")
	mustInstall(t, ledger, "l1", 32)
	ticket, err := ledger.BeginSeal("l1", 1)
	if err != nil {
		t.Fatalf("BeginSeal(l1, 1): %v", err)
	}
	if ticket != (impl.SealTicket{Ticket: "seal-1", Link: "l1", KeyGen: 1, Sessions: 0}) {
		t.Fatalf("BeginSeal(l1, 1) = %+v, want the first ticket", ticket)
	}
	report, err := ledger.CommitSeal(ticket.Ticket)
	if err != nil {
		t.Fatalf("CommitSeal(%s): %v", ticket.Ticket, err)
	}
	checkIDEScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.SealReport{
		Link: "l1", Ticket: "seal-1", KeyGen: 1, Sessions: 0, Sealed: 1, Revision: 4,
	}) {
		t.Fatalf("CommitSeal = %+v, want generation one sealed at revision 4", report)
	}
	if view, ok := ledger.Key("l1", 1); !ok || !view.Sealed {
		t.Fatalf("Key(l1, 1) = %+v/%v, want it sealed", view, ok)
	}
	if _, err := ledger.EstablishIDESession("l1", "s1", 1); !errors.Is(err, impl.ErrKeySealed) {
		t.Fatalf("EstablishIDESession on a sealed generation = %v, want ErrKeySealed", err)
	}
	mustUpdate(t, ledger, "l1", 64)
	session := mustSession(t, ledger, "l1", "s1", 2)
	if session.KeyGen != 2 {
		t.Fatalf("EstablishIDESession(l1, s1, 2) = %+v, want generation two", session)
	}
	if got := ledger.LastSeal(); got != report {
		t.Fatalf("LastSeal() = %+v, want %+v", got, report)
	}
	stats := ledger.Stats()
	if stats.Seals != 1 || stats.Rejected != 1 || stats.Sessions != 1 {
		t.Fatalf("Stats() = %+v, want one seal and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedLinkAndKeyArguments(t *testing.T) {
	ledger := newIDELedger(t)
	if _, err := ledger.AddLink(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddLink with an empty identifier = %v, want ErrArgument", err)
	}
	mustLink(t, ledger, "l1")
	if _, err := ledger.AddLink("l1"); !errors.Is(err, impl.ErrDuplicateLink) {
		t.Fatalf("repeated AddLink = %v, want ErrDuplicateLink", err)
	}
	if _, err := ledger.InstallKey("ghost", 32); !errors.Is(err, impl.ErrUnknownLink) {
		t.Fatalf("InstallKey for an unknown link = %v, want ErrUnknownLink", err)
	}
	if _, err := ledger.InstallKey("l1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("InstallKey with zero bytes = %v, want ErrArgument", err)
	}
	if _, err := ledger.InstallKey("l1", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("InstallKey with a negative size = %v, want ErrArgument", err)
	}
	mustInstall(t, ledger, "l1", 32)
	if _, err := ledger.InstallKey("l1", 32); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("InstallKey over an installed generation = %v, want ErrDuplicateKey", err)
	}
	if _, err := ledger.UpdateIDEKey("l1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdateIDEKey with zero bytes = %v, want ErrArgument", err)
	}
	if _, err := ledger.UpdateIDEKey("ghost", 32); !errors.Is(err, impl.ErrUnknownLink) {
		t.Fatalf("UpdateIDEKey for an unknown link = %v, want ErrUnknownLink", err)
	}
	if _, err := ledger.RetireKey("l1", 9, 1); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("RetireKey for an unknown generation = %v, want ErrUnknownKey", err)
	}
	if _, err := ledger.RetireKey("l1", 1, 0); !errors.Is(err, impl.ErrKeyStale) {
		t.Fatalf("RetireKey with a stale expectation = %v, want ErrKeyStale", err)
	}
	if got := ledger.KeyCount("l1"); got != 1 {
		t.Fatalf("KeyCount(l1) = %d, want the rejected writes to leave one key", got)
	}
	stats := ledger.Stats()
	if stats.Links != 1 || stats.Keys != 1 || stats.Rejected != 10 {
		t.Fatalf("Stats() = %+v, want one link, one key and ten rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectReplayedFrames(t *testing.T) {
	ledger := newIDELedger(t)
	mustLink(t, ledger, "l1")
	mustInstall(t, ledger, "l1", 32)
	mustSession(t, ledger, "l1", "s1", 1)
	mustFrame(t, ledger, "s1", 1)
	if _, err := ledger.DecryptFrame("s1", 1); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("repeated frame = %v, want ErrReplay", err)
	}
	if _, err := ledger.DecryptFrame("s1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("frame sequence zero = %v, want ErrArgument", err)
	}
	latest := mustFrame(t, ledger, "s1", 100)
	if latest.Highest != 100 || latest.Received != 2 || latest.Revision != 5 {
		t.Fatalf("DecryptFrame(s1, 100) = %+v, want the window advanced to one hundred", latest)
	}
	inside := mustFrame(t, ledger, "s1", 97)
	if inside.Highest != 100 || inside.Received != 3 || inside.Revision != 6 {
		t.Fatalf("DecryptFrame(s1, 97) = %+v, want the window to keep four sequences", inside)
	}
	if _, err := ledger.DecryptFrame("s1", 96); !errors.Is(err, impl.ErrReplayWindow) {
		t.Fatalf("frame below the window = %v, want ErrReplayWindow", err)
	}
	if _, err := ledger.DecryptFrame("ghost", 1); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("frame on an unknown session = %v, want ErrUnknownSession", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectClosedSessionsAndTickets(t *testing.T) {
	ledger := newIDELedger(t)
	mustLink(t, ledger, "l1")
	mustInstall(t, ledger, "l1", 32)
	mustSession(t, ledger, "l1", "s1", 1)
	mustFrame(t, ledger, "s1", 1)
	if _, err := ledger.CloseSession("s1", 2); !errors.Is(err, impl.ErrKeyStale) {
		t.Fatalf("CloseSession with a stale generation = %v, want ErrKeyStale", err)
	}
	report, err := ledger.CloseSession("s1", 1)
	if err != nil {
		t.Fatalf("CloseSession(s1, 1): %v", err)
	}
	if report.Sessions != 0 || report.Revision != 5 {
		t.Fatalf("CloseSession(s1, 1) = %+v, want the session released at revision 5", report)
	}
	if _, err := ledger.CloseSession("s1", 1); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("repeated CloseSession = %v, want ErrUnknownSession", err)
	}
	if _, err := ledger.DecryptFrame("s1", 2); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("frame on a closed session = %v, want ErrUnknownSession", err)
	}
	if got := ledger.SessionCount("l1"); got != 0 {
		t.Fatalf("SessionCount(l1) = %d, want 0", got)
	}
	ticket, err := ledger.BeginSeal("l1", 1)
	if err != nil {
		t.Fatalf("BeginSeal(l1, 1): %v", err)
	}
	if _, err := ledger.BeginSeal("l1", 1); !errors.Is(err, impl.ErrDuplicateTicket) {
		t.Fatalf("second BeginSeal = %v, want ErrDuplicateTicket", err)
	}
	if err := ledger.AbortSeal(ticket.Ticket); err != nil {
		t.Fatalf("AbortSeal(%s): %v", ticket.Ticket, err)
	}
	if _, err := ledger.CommitSeal(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("CommitSeal after the abort = %v, want ErrTicketClosed", err)
	}
	if err := ledger.AbortSeal(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbortSeal = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.CommitSeal("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitSeal for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if got := ledger.KeyCount("l1"); got != 1 {
		t.Fatalf("KeyCount(l1) = %d, want the aborted seal to leave the key", got)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLinkSessionAndKeyQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxLinks:           2,
		MaxSessionsPerLink: 2,
		MaxKeyHistory:      2,
		ReplayWindow:       4,
		MaxScan:            32,
	}
	ledger := impl.NewIDELinkLedger(cfg)
	mustLink(t, ledger, "l1")
	mustLink(t, ledger, "l2")
	if _, err := ledger.AddLink("l3"); !errors.Is(err, impl.ErrLinkLimit) {
		t.Fatalf("AddLink past the link capacity = %v, want ErrLinkLimit", err)
	}
	mustInstall(t, ledger, "l1", 32)
	mustUpdate(t, ledger, "l1", 64)
	if _, err := ledger.UpdateIDEKey("l1", 32); !errors.Is(err, impl.ErrKeyHistory) {
		t.Fatalf("UpdateIDEKey past the key history = %v, want ErrKeyHistory", err)
	}
	mustSession(t, ledger, "l1", "s1", 2)
	mustSession(t, ledger, "l1", "s2", 2)
	if _, err := ledger.EstablishIDESession("l1", "s3", 2); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("EstablishIDESession past the session capacity = %v, want ErrSessionLimit", err)
	}
	tightLinks := cfg
	tightLinks.MaxLinks = 1
	if err := ledger.Configure(tightLinks); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the link count = %v, want ErrConfig", err)
	}
	tightSessions := cfg
	tightSessions.MaxSessionsPerLink = 1
	if err := ledger.Configure(tightSessions); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the session count = %v, want ErrConfig", err)
	}
	zeroWindow := cfg
	zeroWindow.ReplayWindow = 0
	if err := ledger.Configure(zeroWindow); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero replay width = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxLinks:           4,
		MaxSessionsPerLink: 4,
		MaxKeyHistory:      4,
		ReplayWindow:       8,
		MaxScan:            40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustLink(t, ledger, "l3")
	mustSession(t, ledger, "l1", "s3", 2)
	stats := ledger.Stats()
	if stats.Links != 3 || stats.Rejected != 6 || stats.SessionsHeld != 3 || stats.LinksHeld != 3 {
		t.Fatalf("Stats() = %+v, want three links, three sessions and six rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Links: 3, Keys: 2, Sessions: 3, Windows: 3, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want three sessions over two keys", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnDecryptSealAndRetire(t *testing.T) {
	ledger := newIDELedger(t)
	max := ledger.Config().MaxScan
	mustLink(t, ledger, "l1")
	mustInstall(t, ledger, "l1", 32)
	mustUpdate(t, ledger, "l1", 64)
	mustSession(t, ledger, "l1", "s1", 2)
	mustSession(t, ledger, "l1", "s2", 2)
	first := mustFrame(t, ledger, "s1", 1)
	checkIDEScan(t, first.Scanned, max)
	second := mustFrame(t, ledger, "s2", 1)
	checkIDEScan(t, second.Scanned, max)
	ticket, err := ledger.BeginSeal("l1", 2)
	if err != nil {
		t.Fatalf("BeginSeal(l1, 2): %v", err)
	}
	seal, err := ledger.CommitSeal(ticket.Ticket)
	if err != nil {
		t.Fatalf("CommitSeal(%s): %v", ticket.Ticket, err)
	}
	checkIDEScan(t, seal.Scanned, max)
	retire, err := ledger.RetireKey("l1", 1, 2)
	if err != nil {
		t.Fatalf("RetireKey(l1, 1, 2): %v", err)
	}
	checkIDEScan(t, retire.Scanned, max)
	if got := ledger.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := ledger.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want 10", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newIDELedger(t)
	mustLink(t, source, "l1")
	mustInstall(t, source, "l1", 32)
	mustUpdate(t, source, "l1", 64)
	mustSession(t, source, "l1", "s1", 2)
	mustFrame(t, source, "s1", 1)
	mustFrame(t, source, "s1", 2)
	mustLink(t, source, "l2")
	mustInstall(t, source, "l2", 16)
	mustSession(t, source, "l2", "s2", 1)
	mustFrame(t, source, "s2", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewIDELinkLedger(impl.Config{
		MaxLinks:           8,
		MaxSessionsPerLink: 8,
		MaxKeyHistory:      8,
		ReplayWindow:       8,
		MaxScan:            48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testIDELinkConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 10 {
		t.Fatalf("Generation() after restore = %d, want 10", got)
	}
	if got := fresh.LinkCount(); got != 2 {
		t.Fatalf("LinkCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Link("l1"); !ok || view != (impl.LinkView{Link: "l1", KeyGen: 2, Keys: 2, Sessions: 1}) {
		t.Fatalf("Link(l1) after restore = %+v/%v, want two keys and one session", view, ok)
	}
	if view, ok := fresh.Link("l2"); !ok || view.KeyGen != 1 || view.Keys != 1 {
		t.Fatalf("Link(l2) after restore = %+v/%v, want generation one", view, ok)
	}
	if view, ok := fresh.Session("s1"); !ok || view.Highest != 2 || view.Received != 2 || view.KeyGen != 2 {
		t.Fatalf("Session(s1) after restore = %+v/%v, want the two accepted frames", view, ok)
	}
	if view, ok := fresh.Window("s2"); !ok || view.Highest != 1 || view.Received != 1 {
		t.Fatalf("Window(s2) after restore = %+v/%v, want the snapshot window", view, ok)
	}
	wantIDEStrings(t, "KeySessions(l1, 2)", fresh.KeySessions("l1", 2), []string{"s1"})
	mustSession(t, fresh, "l1", "s3", 2)
	if got := fresh.SessionCount("l1"); got != 2 {
		t.Fatalf("SessionCount(l1) after restore = %d, want 2", got)
	}
	third := mustFrame(t, fresh, "s1", 3)
	if third.Highest != 3 || third.Received != 3 {
		t.Fatalf("DecryptFrame(s1, 3) after restore = %+v, want the window continued", third)
	}
	second := mustFrame(t, fresh, "s2", 2)
	if second.Highest != 2 || second.KeyGen != 1 {
		t.Fatalf("DecryptFrame(s2, 2) after restore = %+v, want the second link continued", second)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	ledger := newIDELedger(t)
	mustLink(t, ledger, "l1")
	mustInstall(t, ledger, "l1", 32)
	mustSession(t, ledger, "l1", "s1", 1)
	mustFrame(t, ledger, "s1", 1)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-ide-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := ledger.Link("l1"); !ok || view.KeyGen != 1 || view.Keys != 1 {
			t.Fatalf("Link(l1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if view, ok := ledger.Session("s1"); !ok || view.Highest != 1 {
			t.Fatalf("Session(s1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelFramesOnDistinctSessions(t *testing.T) {
	cfg := testIDELinkConfig()
	cfg.MaxSessionsPerLink = 8
	ledger := impl.NewIDELinkLedger(cfg)
	mustLink(t, ledger, "l1")
	mustInstall(t, ledger, "l1", 32)
	sessions := []string{"s0", "s1", "s2", "s3", "s4", "s5"}
	for _, session := range sessions {
		mustSession(t, ledger, "l1", session, 1)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(sessions))
	for _, session := range sessions {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := ledger.DecryptFrame(id, 1); err != nil {
				failures <- err
			}
		}(session)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("DecryptFrame: %v", err)
	}
	for _, session := range sessions {
		if view, ok := ledger.Session(session); !ok || view.Highest != 1 || view.Received != 1 {
			t.Fatalf("Session(%s) = %+v/%v, want one accepted frame", session, view, ok)
		}
	}
	if got := ledger.Stats().Frames; got != 6 {
		t.Fatalf("Stats().Frames = %d, want 6", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Links: 1, Keys: 1, Sessions: 6, Windows: 6, Revision: 14}) {
		t.Fatalf("Summary() = %+v, want six sessions over distinct windows", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

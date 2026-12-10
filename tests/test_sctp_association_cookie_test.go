package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-sctp-association-cookie"
)

const (
	sctpAddrOne   = "10.0.0.1"
	sctpAddrTwo   = "10.0.0.2"
	sctpAddrThree = "10.0.0.3"
	sctpAddrFour  = "10.0.0.4"

	sctpClientTag  = uint32(101)
	sctpClientTag2 = uint32(102)
	sctpServerTag  = uint32(202)
	sctpServerTag2 = uint32(303)
)

func testSCTPConfig() impl.Config {
	return impl.Config{
		MaxAssociations: 4,
		MaxCookies:      8,
		MaxAddresses:    3,
		MaxTTL:          10,
		MaxScan:         16,
	}
}

func newSCTPGuard(t *testing.T) *impl.SCTPAssociations {
	t.Helper()
	return impl.NewSCTPAssociations(testSCTPConfig())
}

func mustSendInit(t *testing.T, guard *impl.SCTPAssociations, assocID string, clientTag uint32, addrs ...string) impl.InitView {
	t.Helper()
	view, err := guard.SendInit(assocID, clientTag, addrs...)
	if err != nil {
		t.Fatalf("SendInit(%s): %v", assocID, err)
	}
	return view
}

func mustInitAck(t *testing.T, guard *impl.SCTPAssociations, assocID string, serverTag uint32) impl.CookieView {
	t.Helper()
	view, err := guard.ReceiveInitAck(assocID, serverTag)
	if err != nil {
		t.Fatalf("ReceiveInitAck(%s): %v", assocID, err)
	}
	return view
}

func mustInstall(t *testing.T, guard *impl.SCTPAssociations, cookieID string, serverTag uint32) impl.AssocView {
	t.Helper()
	view, err := guard.InstallAssociation(cookieID, serverTag)
	if err != nil {
		t.Fatalf("InstallAssociation(%s): %v", cookieID, err)
	}
	return view
}

func mustEstablish(t *testing.T, guard *impl.SCTPAssociations, assocID string, clientTag, serverTag uint32, addrs ...string) impl.AssocView {
	t.Helper()
	mustSendInit(t, guard, assocID, clientTag, addrs...)
	cookie := mustInitAck(t, guard, assocID, serverTag)
	return mustInstall(t, guard, cookie.CookieID, serverTag)
}

func mustSendChunk(t *testing.T, guard *impl.SCTPAssociations, assocID string, tag uint32, payload string) impl.ChunkReceipt {
	t.Helper()
	receipt, err := guard.SendChunk(assocID, tag, payload)
	if err != nil {
		t.Fatalf("SendChunk(%s): %v", assocID, err)
	}
	return receipt
}

func mustReceiveChunk(t *testing.T, guard *impl.SCTPAssociations, assocID string, tag uint32, payload string) impl.ChunkReceipt {
	t.Helper()
	receipt, err := guard.ReceiveChunk(assocID, tag, payload)
	if err != nil {
		t.Fatalf("ReceiveChunk(%s): %v", assocID, err)
	}
	return receipt
}

func wantSCTPStrings(t *testing.T, what string, got, want []string) {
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

func TestNewSCTPGuardReportsEmptyState(t *testing.T) {
	guard := impl.NewSCTPAssociations(testSCTPConfig())
	if got := guard.Config(); got != testSCTPConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testSCTPConfig())
	}
	if got := guard.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := guard.Clock(); got != 1 {
		t.Fatalf("Clock() = %d, want 1", got)
	}
	if got := guard.InitCount(); got != 0 {
		t.Fatalf("InitCount() = %d, want 0", got)
	}
	if got := guard.Inits(); len(got) != 0 {
		t.Fatalf("Inits() = %v, want none", got)
	}
	if view, ok := guard.Init("a1"); ok || view.AssocID != "" {
		t.Fatalf("Init(a1) = %+v/%v, want no exchange", view, ok)
	}
	if got := guard.CookieCount(); got != 0 {
		t.Fatalf("CookieCount() = %d, want 0", got)
	}
	if got := guard.Cookies(); len(got) != 0 {
		t.Fatalf("Cookies() = %v, want none", got)
	}
	if view, ok := guard.Cookie("c1"); ok || view.CookieID != "" {
		t.Fatalf("Cookie(c1) = %+v/%v, want no cookie", view, ok)
	}
	if got := guard.AssociationCount(); got != 0 {
		t.Fatalf("AssociationCount() = %d, want 0", got)
	}
	if got := guard.Associations(); len(got) != 0 {
		t.Fatalf("Associations() = %v, want none", got)
	}
	if view, ok := guard.Association("a1"); ok || view.AssocID != "" {
		t.Fatalf("Association(a1) = %+v/%v, want no association", view, ok)
	}
	if got := guard.AddressCount(); got != 0 {
		t.Fatalf("AddressCount() = %d, want 0", got)
	}
	if got := guard.Addresses(); len(got) != 0 {
		t.Fatalf("Addresses() = %v, want none", got)
	}
	if view, ok := guard.Address(sctpAddrOne); ok || view.Address != "" {
		t.Fatalf("Address(%s) = %+v/%v, want no address", sctpAddrOne, view, ok)
	}
	if got := guard.Quota(); got != (impl.QuotaView{Associations: 0, Limit: 4, Cookies: 0, CookieLimit: 8, Clock: 1}) {
		t.Fatalf("Quota() = %+v, want an empty quota at clock 1", got)
	}
	if got := guard.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := guard.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := guard.LastInit(); got != (impl.InitView{}) {
		t.Fatalf("LastInit() = %+v, want zero", got)
	}
	if got := guard.LastInstall(); got.AssocID != "" || got.ServerTag != 0 {
		t.Fatalf("LastInstall() = %+v, want zero", got)
	}
	if got := guard.LastChunk(); got != (impl.ChunkReceipt{}) {
		t.Fatalf("LastChunk() = %+v, want zero", got)
	}
	if got := guard.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate() on an empty guard: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	guard := newSCTPGuard(t)
	mustSendInit(t, guard, "a1", sctpClientTag, sctpAddrOne)
	mustInitAck(t, guard, "a1", sctpServerTag)
	noAssocs := testSCTPConfig()
	noAssocs.MaxAssociations = 0
	if err := guard.Configure(noAssocs); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero association budget = %v, want ErrConfig", err)
	}
	noCookies := testSCTPConfig()
	noCookies.MaxCookies = 0
	if err := guard.Configure(noCookies); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero cookie budget = %v, want ErrConfig", err)
	}
	noAddrs := testSCTPConfig()
	noAddrs.MaxAddresses = 0
	if err := guard.Configure(noAddrs); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero address budget = %v, want ErrConfig", err)
	}
	noTTL := testSCTPConfig()
	noTTL.MaxTTL = 0
	if err := guard.Configure(noTTL); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero lifetime = %v, want ErrConfig", err)
	}
	noScan := testSCTPConfig()
	noScan.MaxScan = 0
	if err := guard.Configure(noScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero scan budget = %v, want ErrConfig", err)
	}
	if got := guard.Config(); got != testSCTPConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxAssociations: 8,
		MaxCookies:      10,
		MaxAddresses:    4,
		MaxTTL:          16,
		MaxScan:         32,
	}
	if err := guard.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := guard.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if view := mustSendInit(t, guard, "a2", sctpClientTag2, sctpAddrTwo); view.Revision != 3 {
		t.Fatalf("SendInit(a2) = %+v, want revision 3", view)
	}
	stats := guard.Stats()
	if stats.Rejected != 5 || stats.Inits != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want five rejections at revision 3", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSendInitAndReceiveInitAck(t *testing.T) {
	guard := newSCTPGuard(t)
	init := mustSendInit(t, guard, "a1", sctpClientTag, sctpAddrOne, sctpAddrTwo)
	if init != (impl.InitView{AssocID: "a1", ClientTag: sctpClientTag, CookieID: "", Installed: false, Revision: 1}) {
		t.Fatalf("SendInit(a1) = %+v, want the first exchange at revision 1", init)
	}
	if view, ok := guard.Init("a1"); !ok || view != init {
		t.Fatalf("Init(a1) = %+v/%v, want the open exchange", view, ok)
	}
	if _, err := guard.SendInit("a1", sctpClientTag2, sctpAddrOne); !errors.Is(err, impl.ErrDuplicateInit) {
		t.Fatalf("repeated SendInit = %v, want ErrDuplicateInit", err)
	}
	if _, err := guard.SendInit("", sctpClientTag2, sctpAddrOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.SendInit("a2", 0, sctpAddrOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit with a zero client tag = %v, want ErrArgument", err)
	}
	if _, err := guard.SendInit("a2", sctpClientTag2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit without addresses = %v, want ErrArgument", err)
	}
	if _, err := guard.SendInit("a2", sctpClientTag2, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit with an empty address = %v, want ErrArgument", err)
	}
	if _, err := guard.SendInit("a2", sctpClientTag2, sctpAddrOne, sctpAddrOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit with a repeated address = %v, want ErrArgument", err)
	}
	if _, err := guard.SendInit("a2", sctpClientTag2, sctpAddrOne, sctpAddrTwo, sctpAddrThree, sctpAddrFour); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit beyond the address budget = %v, want ErrArgument", err)
	}
	if _, err := guard.ReceiveInitAck("a1", 0); !errors.Is(err, impl.ErrVerificationTag) {
		t.Fatalf("ReceiveInitAck with a zero server tag = %v, want ErrVerificationTag", err)
	}
	cookie := mustInitAck(t, guard, "a1", sctpServerTag)
	if cookie.AssocID != "a1" || cookie.ClientTag != sctpClientTag || cookie.ServerTag != sctpServerTag ||
		cookie.IssuedAt != 1 || cookie.ExpiresAt != 11 || cookie.Installed || cookie.Expired || cookie.Revision != 2 {
		t.Fatalf("ReceiveInitAck(a1) = %+v, want the first cookie at revision 2", cookie)
	}
	if got := guard.CookieCount(); got != 1 {
		t.Fatalf("CookieCount() = %d, want 1", got)
	}
	wantSCTPStrings(t, "Cookies()", guard.Cookies(), []string{cookie.CookieID})
	if _, err := guard.ReceiveInitAck("a1", sctpServerTag); !errors.Is(err, impl.ErrDuplicateCookie) {
		t.Fatalf("repeated ReceiveInitAck = %v, want ErrDuplicateCookie", err)
	}
	if _, err := guard.ReceiveInitAck("ghost", sctpServerTag); !errors.Is(err, impl.ErrUnknownInit) {
		t.Fatalf("ReceiveInitAck for an unknown exchange = %v, want ErrUnknownInit", err)
	}
	stats := guard.Stats()
	if stats.Rejected != 10 || stats.Inits != 1 || stats.Cookies != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want ten rejections at revision 2", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInstallAssociationLinksAddresses(t *testing.T) {
	guard := newSCTPGuard(t)
	mustSendInit(t, guard, "a1", sctpClientTag, sctpAddrOne, sctpAddrTwo)
	cookie := mustInitAck(t, guard, "a1", sctpServerTag)
	assoc := mustInstall(t, guard, cookie.CookieID, sctpServerTag)
	if assoc.AssocID != "a1" || assoc.ClientTag != sctpClientTag || assoc.ServerTag != sctpServerTag ||
		assoc.Primary != sctpAddrOne || assoc.CreatedAt != 1 || assoc.Revision != 3 {
		t.Fatalf("InstallAssociation(a1) = %+v, want the first association at revision 3", assoc)
	}
	wantSCTPStrings(t, "InstallAssociation(a1).Addresses", assoc.Addresses, []string{sctpAddrOne, sctpAddrTwo})
	if view, ok := guard.Association("a1"); !ok || view.AssocID != assoc.AssocID || !slices.Equal(view.Addresses, assoc.Addresses) {
		t.Fatalf("Association(a1) = %+v/%v, want the installed association", view, ok)
	}
	if view, ok := guard.Cookie(cookie.CookieID); !ok || !view.Installed {
		t.Fatalf("Cookie(%s) = %+v/%v, want it installed", cookie.CookieID, view, ok)
	}
	if view, ok := guard.Init("a1"); !ok || !view.Installed {
		t.Fatalf("Init(a1) = %+v/%v, want the exchange installed", view, ok)
	}
	if got := guard.CookieCount(); got != 0 {
		t.Fatalf("CookieCount() = %d, want 0 after the install", got)
	}
	for _, address := range []string{sctpAddrOne, sctpAddrTwo} {
		view, ok := guard.Address(address)
		if !ok || view.Associations != 1 {
			t.Fatalf("Address(%s) = %+v/%v, want one association", address, view, ok)
		}
	}
	if got := guard.Quota(); got != (impl.QuotaView{Associations: 1, Limit: 4, Cookies: 0, CookieLimit: 8, Clock: 1}) {
		t.Fatalf("Quota() = %+v, want one association at clock 1", got)
	}
	stats := guard.Stats()
	if stats.Installs != 1 || stats.Associations != 1 || stats.Addresses != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one install at revision 3", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestChunksAndVerificationTagRestart(t *testing.T) {
	guard := newSCTPGuard(t)
	mustEstablish(t, guard, "a1", sctpClientTag, sctpServerTag, sctpAddrOne)
	sent := mustSendChunk(t, guard, "a1", sctpServerTag, "hello")
	if sent != (impl.ChunkReceipt{AssocID: "a1", Tag: sctpServerTag, Payload: "hello", Sent: true, Received: false, Revision: 4}) {
		t.Fatalf("SendChunk(a1) = %+v, want the first chunk at revision 4", sent)
	}
	received := mustReceiveChunk(t, guard, "a1", sctpServerTag, "world")
	if received != (impl.ChunkReceipt{AssocID: "a1", Tag: sctpServerTag, Payload: "world", Sent: false, Received: true, Revision: 5}) {
		t.Fatalf("ReceiveChunk(a1) = %+v, want the inbound chunk at revision 5", received)
	}
	restarted, err := guard.RestartAssociation("a1", sctpServerTag, sctpServerTag2)
	if err != nil {
		t.Fatalf("RestartAssociation(a1): %v", err)
	}
	if restarted.ServerTag != sctpServerTag2 || restarted.Revision != 6 {
		t.Fatalf("RestartAssociation(a1) = %+v, want the second tag at revision 6", restarted)
	}
	next := mustSendChunk(t, guard, "a1", sctpServerTag2, "again")
	if next.Tag != sctpServerTag2 || next.Revision != 7 {
		t.Fatalf("SendChunk after the restart = %+v, want the second tag at revision 7", next)
	}
	stats := guard.Stats()
	if stats.Restarts != 1 || stats.Sends != 2 || stats.Receives != 1 || stats.Rejected != 0 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one restart at revision 7", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddressManagementKeepsPrimary(t *testing.T) {
	guard := newSCTPGuard(t)
	mustEstablish(t, guard, "a1", sctpClientTag, sctpServerTag, sctpAddrOne)
	if view, err := guard.AddAddress("a1", sctpAddrTwo); err != nil || view.Revision != 4 {
		t.Fatalf("AddAddress(a1, 10.0.0.2) = %+v/%v, want revision 4", view, err)
	}
	if view, err := guard.AddAddress("a1", sctpAddrThree); err != nil || view.Revision != 5 {
		t.Fatalf("AddAddress(a1, 10.0.0.3) = %+v/%v, want revision 5", view, err)
	}
	if _, err := guard.AddAddress("a1", sctpAddrFour); !errors.Is(err, impl.ErrAddressLimit) {
		t.Fatalf("AddAddress past the address budget = %v, want ErrAddressLimit", err)
	}
	if _, err := guard.AddAddress("a1", sctpAddrOne); !errors.Is(err, impl.ErrDuplicateAddress) {
		t.Fatalf("AddAddress with an existing address = %v, want ErrDuplicateAddress", err)
	}
	primary, err := guard.SetPrimaryAddress("a1", sctpAddrTwo)
	if err != nil {
		t.Fatalf("SetPrimaryAddress(a1): %v", err)
	}
	if primary.Primary != sctpAddrTwo || primary.Revision != 6 {
		t.Fatalf("SetPrimaryAddress(a1) = %+v, want the second address primary at revision 6", primary)
	}
	if view, ok := guard.Address(sctpAddrOne); !ok || view.Primaries != 0 {
		t.Fatalf("Address(%s) = %+v/%v, want it no longer primary", sctpAddrOne, view, ok)
	}
	if view, ok := guard.Address(sctpAddrTwo); !ok || view.Primaries != 1 {
		t.Fatalf("Address(%s) = %+v/%v, want it primary", sctpAddrTwo, view, ok)
	}
	removed, err := guard.RemoveAddress("a1", sctpAddrOne)
	if err != nil {
		t.Fatalf("RemoveAddress(a1, 10.0.0.1): %v", err)
	}
	if removed.Revision != 7 {
		t.Fatalf("RemoveAddress(a1, 10.0.0.1) = %+v, want revision 7", removed)
	}
	wantSCTPStrings(t, "association addresses after the removal", removed.Addresses, []string{sctpAddrTwo, sctpAddrThree})
	if _, err := guard.RemoveAddress("a1", sctpAddrTwo); !errors.Is(err, impl.ErrPrimaryAddress) {
		t.Fatalf("RemoveAddress of the primary address = %v, want ErrPrimaryAddress", err)
	}
	if _, err := guard.RemoveAddress("a1", sctpAddrFour); !errors.Is(err, impl.ErrUnknownAddress) {
		t.Fatalf("RemoveAddress of a foreign address = %v, want ErrUnknownAddress", err)
	}
	if view, err := guard.AddAddress("a1", sctpAddrOne); err != nil || view.Revision != 8 {
		t.Fatalf("AddAddress(a1, 10.0.0.1) = %+v/%v, want revision 8", view, err)
	}
	if got := guard.AddressCount(); got != 3 {
		t.Fatalf("AddressCount() = %d, want 3", got)
	}
	stats := guard.Stats()
	if stats.Rejected != 4 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four rejections at revision 8", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCloseAssociationFreesEverything(t *testing.T) {
	guard := newSCTPGuard(t)
	mustEstablish(t, guard, "a1", sctpClientTag, sctpServerTag, sctpAddrOne, sctpAddrTwo)
	report, err := guard.CloseAssociation("a1")
	if err != nil {
		t.Fatalf("CloseAssociation(a1): %v", err)
	}
	if report != (impl.CloseReport{AssocID: "a1", Addresses: 2, Cookies: 0, Revision: 4}) {
		t.Fatalf("CloseAssociation(a1) = %+v, want two addresses released at revision 4", report)
	}
	if view, ok := guard.Association("a1"); ok || view.AssocID != "" {
		t.Fatalf("Association(a1) after the close = %+v/%v, want it removed", view, ok)
	}
	if got := guard.AddressCount(); got != 0 {
		t.Fatalf("AddressCount() after the close = %d, want 0", got)
	}
	if got := guard.Quota(); got != (impl.QuotaView{Associations: 0, Limit: 4, Cookies: 0, CookieLimit: 8, Clock: 1}) {
		t.Fatalf("Quota() after the close = %+v, want the slot freed", got)
	}
	if _, err := guard.CloseAssociation("a1"); !errors.Is(err, impl.ErrUnknownAssociation) {
		t.Fatalf("repeated CloseAssociation = %v, want ErrUnknownAssociation", err)
	}
	if view := mustSendInit(t, guard, "a1", sctpClientTag, sctpAddrOne); view.Revision != 5 {
		t.Fatalf("SendInit(a1) after the close = %+v, want revision 5", view)
	}
	stats := guard.Stats()
	if stats.Closes != 1 || stats.Rejected != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one close at revision 5", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadInitAndCookieArguments(t *testing.T) {
	guard := newSCTPGuard(t)
	if _, err := guard.SendInit("", sctpClientTag, sctpAddrOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.SendInit("a1", 0, sctpAddrOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit with a zero client tag = %v, want ErrArgument", err)
	}
	if _, err := guard.SendInit("a1", sctpClientTag); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit without addresses = %v, want ErrArgument", err)
	}
	if _, err := guard.SendInit("a1", sctpClientTag, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit with an empty address = %v, want ErrArgument", err)
	}
	if _, err := guard.SendInit("a1", sctpClientTag, sctpAddrOne, sctpAddrOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit with a repeated address = %v, want ErrArgument", err)
	}
	if _, err := guard.SendInit("a1", sctpClientTag, sctpAddrOne, sctpAddrTwo, sctpAddrThree, sctpAddrFour); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendInit beyond the address budget = %v, want ErrArgument", err)
	}
	mustSendInit(t, guard, "a1", sctpClientTag, sctpAddrOne)
	if _, err := guard.SendInit("a1", sctpClientTag2, sctpAddrOne); !errors.Is(err, impl.ErrDuplicateInit) {
		t.Fatalf("repeated SendInit = %v, want ErrDuplicateInit", err)
	}
	if _, err := guard.ReceiveInitAck("ghost", sctpServerTag); !errors.Is(err, impl.ErrUnknownInit) {
		t.Fatalf("ReceiveInitAck for an unknown exchange = %v, want ErrUnknownInit", err)
	}
	if _, err := guard.ReceiveInitAck("a1", 0); !errors.Is(err, impl.ErrVerificationTag) {
		t.Fatalf("ReceiveInitAck with a zero server tag = %v, want ErrVerificationTag", err)
	}
	cookie := mustInitAck(t, guard, "a1", sctpServerTag)
	if _, err := guard.ReceiveInitAck("a1", sctpServerTag); !errors.Is(err, impl.ErrDuplicateCookie) {
		t.Fatalf("repeated ReceiveInitAck = %v, want ErrDuplicateCookie", err)
	}
	mustSendInit(t, guard, "a2", sctpClientTag2, sctpAddrTwo)
	other := mustInitAck(t, guard, "a2", sctpServerTag2)
	if _, err := guard.InstallAssociation(other.CookieID, sctpServerTag); !errors.Is(err, impl.ErrVerificationTag) {
		t.Fatalf("InstallAssociation with a mismatched tag = %v, want ErrVerificationTag", err)
	}
	if _, err := guard.InstallAssociation("bogus", sctpServerTag); !errors.Is(err, impl.ErrUnknownCookie) {
		t.Fatalf("InstallAssociation with a malformed cookie = %v, want ErrUnknownCookie", err)
	}
	if _, err := guard.InstallAssociation(cookie.CookieID, sctpServerTag); err != nil {
		t.Fatalf("InstallAssociation with the first cookie: %v", err)
	}
	stats := guard.Stats()
	if stats.Rejected != 12 || stats.Inits != 2 || stats.Installs != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want twelve rejections at revision 5", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadChunksAndTags(t *testing.T) {
	guard := newSCTPGuard(t)
	mustEstablish(t, guard, "a1", sctpClientTag, sctpServerTag, sctpAddrOne)
	if _, err := guard.SendChunk("ghost", sctpServerTag, "x"); !errors.Is(err, impl.ErrUnknownAssociation) {
		t.Fatalf("SendChunk on an unknown association = %v, want ErrUnknownAssociation", err)
	}
	if _, err := guard.SendChunk("a1", 0, "x"); !errors.Is(err, impl.ErrVerificationTag) {
		t.Fatalf("SendChunk with a zero tag = %v, want ErrVerificationTag", err)
	}
	if _, err := guard.SendChunk("a1", 999, "x"); !errors.Is(err, impl.ErrVerificationTag) {
		t.Fatalf("SendChunk with a foreign tag = %v, want ErrVerificationTag", err)
	}
	if _, err := guard.SendChunk("a1", sctpServerTag, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendChunk with an empty payload = %v, want ErrArgument", err)
	}
	mustSendChunk(t, guard, "a1", sctpServerTag, "outbound")
	mustReceiveChunk(t, guard, "a1", sctpServerTag, "inbound")
	if _, err := guard.RestartAssociation("a1", 999, sctpServerTag2); !errors.Is(err, impl.ErrVerificationTag) {
		t.Fatalf("RestartAssociation from a foreign tag = %v, want ErrVerificationTag", err)
	}
	if _, err := guard.RestartAssociation("a1", sctpServerTag, sctpServerTag); !errors.Is(err, impl.ErrVerificationTag) {
		t.Fatalf("RestartAssociation to the same tag = %v, want ErrVerificationTag", err)
	}
	if _, err := guard.RestartAssociation("a1", sctpServerTag, 0); !errors.Is(err, impl.ErrVerificationTag) {
		t.Fatalf("RestartAssociation to a zero tag = %v, want ErrVerificationTag", err)
	}
	if _, err := guard.RestartAssociation("a1", sctpServerTag, sctpServerTag2); err != nil {
		t.Fatalf("RestartAssociation(a1): %v", err)
	}
	received := mustReceiveChunk(t, guard, "a1", sctpServerTag2, "after-restart")
	if received.Tag != sctpServerTag2 || received.Revision != 7 {
		t.Fatalf("ReceiveChunk after the restart = %+v, want the second tag at revision 7", received)
	}
	stats := guard.Stats()
	if stats.Rejected != 7 || stats.Restarts != 1 || stats.Sends != 1 || stats.Receives != 2 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want seven rejections at revision 7", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAssociationAndCookieQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxAssociations: 2,
		MaxCookies:      2,
		MaxAddresses:    2,
		MaxTTL:          10,
		MaxScan:         8,
	}
	guard := impl.NewSCTPAssociations(cfg)
	mustSendInit(t, guard, "a1", sctpClientTag, sctpAddrOne)
	first := mustInitAck(t, guard, "a1", sctpServerTag)
	mustSendInit(t, guard, "a2", sctpClientTag2, sctpAddrTwo)
	second := mustInitAck(t, guard, "a2", sctpServerTag2)
	mustSendInit(t, guard, "a3", sctpClientTag, sctpAddrThree)
	if _, err := guard.ReceiveInitAck("a3", sctpServerTag); !errors.Is(err, impl.ErrCookieLimit) {
		t.Fatalf("ReceiveInitAck past the cookie budget = %v, want ErrCookieLimit", err)
	}
	mustInstall(t, guard, first.CookieID, sctpServerTag)
	mustInstall(t, guard, second.CookieID, sctpServerTag2)
	third := mustInitAck(t, guard, "a3", sctpServerTag)
	if _, err := guard.InstallAssociation(third.CookieID, sctpServerTag); !errors.Is(err, impl.ErrAssociationLimit) {
		t.Fatalf("InstallAssociation past the association budget = %v, want ErrAssociationLimit", err)
	}
	if _, err := guard.CloseAssociation("a1"); err != nil {
		t.Fatalf("CloseAssociation(a1): %v", err)
	}
	mustInstall(t, guard, third.CookieID, sctpServerTag)
	stats := guard.Stats()
	if stats.Rejected != 2 || stats.Installs != 3 || stats.Closes != 1 || stats.Revision != 10 {
		t.Fatalf("Stats() = %+v, want two rejections and three installs at revision 10", stats)
	}
	if got := guard.AssociationCount(); got != 2 {
		t.Fatalf("AssociationCount() = %d, want 2", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireAssociationsSweepsTable(t *testing.T) {
	guard := newSCTPGuard(t)
	mustEstablish(t, guard, "a1", sctpClientTag, sctpServerTag, sctpAddrOne)
	clock, err := guard.AdvanceClock(10)
	if err != nil {
		t.Fatalf("AdvanceClock(10): %v", err)
	}
	if clock != (impl.ClockReport{Clock: 11, Expired: 1, Revision: 4}) {
		t.Fatalf("AdvanceClock(10) = %+v, want one lifetime elapsed at revision 4", clock)
	}
	report, err := guard.ExpireAssociations()
	if err != nil {
		t.Fatalf("ExpireAssociations(): %v", err)
	}
	if report != (impl.ExpireReport{Expired: 1, Cookies: 0, Remaining: 0, Scanned: 1, Clock: 11, Revision: 5}) {
		t.Fatalf("ExpireAssociations() = %+v, want one association expired at revision 5", report)
	}
	if got := guard.LastExpire(); got != report {
		t.Fatalf("LastExpire() = %+v, want %+v", got, report)
	}
	if got := guard.AssociationCount(); got != 0 {
		t.Fatalf("AssociationCount() = %d, want 0", got)
	}
	again, err := guard.ExpireAssociations()
	if err != nil {
		t.Fatalf("repeated ExpireAssociations(): %v", err)
	}
	if again != (impl.ExpireReport{Expired: 0, Cookies: 0, Remaining: 0, Scanned: 0, Clock: 11, Revision: 5}) {
		t.Fatalf("repeated ExpireAssociations() = %+v, want no change at revision 5", again)
	}
	stats := guard.Stats()
	if stats.Expires != 1 || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one expiry pass at revision 5", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCookieLifetimeBoundary(t *testing.T) {
	guard := newSCTPGuard(t)
	mustSendInit(t, guard, "a1", sctpClientTag, sctpAddrOne)
	cookie := mustInitAck(t, guard, "a1", sctpServerTag)
	if cookie.ExpiresAt != 11 {
		t.Fatalf("Cookie expires at %d, want 11", cookie.ExpiresAt)
	}
	clock, err := guard.AdvanceClock(10)
	if err != nil {
		t.Fatalf("AdvanceClock(10): %v", err)
	}
	if clock != (impl.ClockReport{Clock: 11, Expired: 1, Revision: 3}) {
		t.Fatalf("AdvanceClock(10) = %+v, want one cookie past its lifetime at revision 3", clock)
	}
	view, ok := guard.Cookie(cookie.CookieID)
	if !ok || !view.Expired || view.Installed {
		t.Fatalf("Cookie(%s) = %+v/%v, want the expired cookie retained", cookie.CookieID, view, ok)
	}
	if got := guard.CookieCount(); got != 0 {
		t.Fatalf("CookieCount() = %d, want 0 after the lifetime", got)
	}
	if _, err := guard.AdvanceClock(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AdvanceClock with a zero step = %v, want ErrArgument", err)
	}
	stats := guard.Stats()
	if stats.Rejected != 1 || stats.Inits != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one rejection at revision 3", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsAssociations(t *testing.T) {
	source := newSCTPGuard(t)
	mustEstablish(t, source, "a1", sctpClientTag, sctpServerTag, sctpAddrOne, sctpAddrTwo)
	mustSendInit(t, source, "a2", sctpClientTag2, sctpAddrThree)
	cookie := mustInitAck(t, source, "a2", sctpServerTag2)
	if _, err := source.AdvanceClock(3); err != nil {
		t.Fatalf("AdvanceClock(3): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewSCTPAssociations(impl.Config{
		MaxAssociations: 8,
		MaxCookies:      10,
		MaxAddresses:    4,
		MaxTTL:          16,
		MaxScan:         32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testSCTPConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Clock(); got != 4 {
		t.Fatalf("Clock() after restore = %d, want 4", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.AssociationCount(); got != 1 {
		t.Fatalf("AssociationCount() after restore = %d, want 1", got)
	}
	if got := fresh.CookieCount(); got != 1 {
		t.Fatalf("CookieCount() after restore = %d, want 1", got)
	}
	if got := fresh.InitCount(); got != 1 {
		t.Fatalf("InitCount() after restore = %d, want 1", got)
	}
	if got := fresh.AddressCount(); got != 3 {
		t.Fatalf("AddressCount() after restore = %d, want 3", got)
	}
	if got := fresh.Quota(); got != (impl.QuotaView{Associations: 1, Limit: 4, Cookies: 1, CookieLimit: 8, Clock: 4}) {
		t.Fatalf("Quota() after restore = %+v, want one association and one cookie at clock 4", got)
	}
	installed := mustInstall(t, fresh, cookie.CookieID, sctpServerTag2)
	if installed.AssocID != "a2" || installed.Revision != 7 {
		t.Fatalf("InstallAssociation(a2) after restore = %+v, want revision 7", installed)
	}
	chunk := mustSendChunk(t, fresh, "a1", sctpServerTag, "restored")
	if chunk.Revision != 8 {
		t.Fatalf("SendChunk(a1) after restore = %+v, want revision 8", chunk)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Installs != 2 || stats.Sends != 1 || stats.Revision != 8 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus the continued work", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	guard := newSCTPGuard(t)
	mustEstablish(t, guard, "a1", sctpClientTag, sctpServerTag, sctpAddrOne)
	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-association-snapshot"), data[:len(data)/2]} {
		if err := guard.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := guard.Generation(); got != 3 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 3", i, got)
		}
		if got := guard.AssociationCount(); got != 1 {
			t.Fatalf("AssociationCount() after rejected payload %d = %d, want 1", i, got)
		}
		if got := guard.Clock(); got != 1 {
			t.Fatalf("Clock() after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := guard.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want 0", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentChunksOnDistinctAssociations(t *testing.T) {
	guard := newSCTPGuard(t)
	assocs := []string{"a1", "a2", "a3", "a4"}
	addrs := []string{sctpAddrOne, sctpAddrTwo, sctpAddrThree, sctpAddrFour}
	for i, assocID := range assocs {
		mustEstablish(t, guard, assocID, sctpClientTag+uint32(i), sctpServerTag, addrs[i])
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(assocs))
	for _, assocID := range assocs {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := guard.SendChunk(id, sctpServerTag, "concurrent"); err != nil {
				failures <- err
			}
		}(assocID)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("SendChunk: %v", err)
	}
	for _, assocID := range assocs {
		if view, ok := guard.Association(assocID); !ok || view.ServerTag != sctpServerTag {
			t.Fatalf("Association(%s) = %+v/%v, want the installed association", assocID, view, ok)
		}
	}
	stats := guard.Stats()
	if stats.Sends != 4 || stats.Installs != 4 || stats.Rejected != 0 || stats.Revision != 16 {
		t.Fatalf("Stats() = %+v, want four concurrent sends at revision 16", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

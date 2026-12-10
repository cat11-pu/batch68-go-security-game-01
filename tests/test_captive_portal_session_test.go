package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-captive-portal-session"
)

const (
	portalACLGuest = "guest-basic"
	portalACLAlt   = "portal-only"
)

func testPortalConfig() impl.Config {
	return impl.Config{
		MaxSessions: 4,
		MaxACLs:     4,
		MaxTTL:      10,
		MaxScan:     16,
	}
}

func newPortal(t *testing.T) *impl.CaptivePortalSessions {
	t.Helper()
	return impl.NewCaptivePortalSessions(testPortalConfig())
}

func mustDefineACL(t *testing.T, portal *impl.CaptivePortalSessions, aclID string, networks ...string) impl.ACLView {
	t.Helper()
	view, err := portal.DefineACL(aclID, networks...)
	if err != nil {
		t.Fatalf("DefineACL(%s): %v", aclID, err)
	}
	return view
}

func mustAuthorize(t *testing.T, portal *impl.CaptivePortalSessions, mac, aclID string, ttl uint64) impl.AuthorizeReceipt {
	t.Helper()
	receipt, err := portal.AuthorizeGuest(mac, aclID, ttl)
	if err != nil {
		t.Fatalf("AuthorizeGuest(%s): %v", mac, err)
	}
	return receipt
}

func mustCheckAccess(t *testing.T, portal *impl.CaptivePortalSessions, mac string) impl.AccessView {
	t.Helper()
	view, err := portal.CheckAccess(mac)
	if err != nil {
		t.Fatalf("CheckAccess(%s): %v", mac, err)
	}
	return view
}

func wantPortalStrings(t *testing.T, what string, got, want []string) {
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

func TestNewPortalReportsEmptyState(t *testing.T) {
	portal := impl.NewCaptivePortalSessions(testPortalConfig())
	if got := portal.Config(); got != testPortalConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testPortalConfig())
	}
	if got := portal.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := portal.Clock(); got != 1 {
		t.Fatalf("Clock() = %d, want 1", got)
	}
	if got := portal.ACLCount(); got != 0 {
		t.Fatalf("ACLCount() = %d, want 0", got)
	}
	if got := portal.ACLs(); len(got) != 0 {
		t.Fatalf("ACLs() = %v, want none", got)
	}
	if view, ok := portal.ACL(portalACLGuest); ok || view.ACLID != "" {
		t.Fatalf("ACL(%s) = %+v/%v, want no list", portalACLGuest, view, ok)
	}
	if got := portal.PreAuth(); len(got) != 0 {
		t.Fatalf("PreAuth() = %v, want none", got)
	}
	if got := portal.SessionCount(); got != 0 {
		t.Fatalf("SessionCount() = %d, want 0", got)
	}
	if got := portal.Sessions(); len(got) != 0 {
		t.Fatalf("Sessions() = %v, want none", got)
	}
	if view, ok := portal.Session("macA"); ok || view.MAC != "" {
		t.Fatalf("Session(macA) = %+v/%v, want no session", view, ok)
	}
	if view, ok := portal.Authorization("macA"); ok || view.MAC != "" {
		t.Fatalf("Authorization(macA) = %+v/%v, want no record", view, ok)
	}
	if got := portal.Authorizations(); len(got) != 0 {
		t.Fatalf("Authorizations() = %v, want none", got)
	}
	if view, ok := portal.AccessDecision("macA"); ok || view.MAC != "" {
		t.Fatalf("AccessDecision(macA) = %+v/%v, want no decision", view, ok)
	}
	if got := portal.ExpiredSessions(); len(got) != 0 {
		t.Fatalf("ExpiredSessions() = %v, want none", got)
	}
	if got := portal.ActiveSessions(); len(got) != 0 {
		t.Fatalf("ActiveSessions() = %v, want none", got)
	}
	if got := portal.Quota(); got != (impl.QuotaView{Active: 0, Limit: 4, Clock: 1}) {
		t.Fatalf("Quota() = %+v, want an empty quota at clock 1", got)
	}
	if got := portal.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := portal.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := portal.LastACL(); got.ACLID != "" || got.Version != 0 {
		t.Fatalf("LastACL() = %+v, want zero", got)
	}
	if got := portal.LastAuthorize(); got != (impl.AuthorizeReceipt{}) {
		t.Fatalf("LastAuthorize() = %+v, want zero", got)
	}
	if got := portal.LastAccess(); got.MAC != "" || got.Allowed {
		t.Fatalf("LastAccess() = %+v, want zero", got)
	}
	if got := portal.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if got := portal.LastRevoke(); got != (impl.RevokeReport{}) {
		t.Fatalf("LastRevoke() = %+v, want zero", got)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate() on an empty portal: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	portal := newPortal(t)
	mustDefineACL(t, portal, portalACLGuest, "internet")
	mustAuthorize(t, portal, "macA", portalACLGuest, 5)
	mustAuthorize(t, portal, "macB", portalACLGuest, 8)
	tightSessions := testPortalConfig()
	tightSessions.MaxSessions = 1
	if err := portal.Configure(tightSessions); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the session count = %v, want ErrConfig", err)
	}
	noACLs := testPortalConfig()
	noACLs.MaxACLs = 0
	if err := portal.Configure(noACLs); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero list budget = %v, want ErrConfig", err)
	}
	noTTL := testPortalConfig()
	noTTL.MaxTTL = 0
	if err := portal.Configure(noTTL); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero lifetime bound = %v, want ErrConfig", err)
	}
	noScan := testPortalConfig()
	noScan.MaxScan = 0
	if err := portal.Configure(noScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero scan budget = %v, want ErrConfig", err)
	}
	if got := portal.Config(); got != testPortalConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxSessions: 6,
		MaxACLs:     6,
		MaxTTL:      12,
		MaxScan:     24,
	}
	if err := portal.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := portal.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if view := mustDefineACL(t, portal, portalACLAlt, "portal"); view.Revision != 4 {
		t.Fatalf("DefineACL(%s) = %+v, want revision 4", portalACLAlt, view)
	}
	stats := portal.Stats()
	if stats.ACLs != 2 || stats.Sessions != 2 || stats.Active != 2 || stats.Rejected != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two lists and two sessions at revision 4", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDefineACLAndAuthorizeGuest(t *testing.T) {
	portal := newPortal(t)
	acl := mustDefineACL(t, portal, portalACLGuest, "internet", "intranet")
	if acl.ACLID != portalACLGuest || acl.Version != 1 || acl.Sessions != 0 || acl.Revision != 1 || !slices.Equal(acl.Networks, []string{"internet", "intranet"}) {
		t.Fatalf("DefineACL(%s) = %+v, want the first version at revision 1", portalACLGuest, acl)
	}
	if view, ok := portal.ACL(portalACLGuest); !ok || view.Version != 1 || !slices.Equal(view.Networks, acl.Networks) {
		t.Fatalf("ACL(%s) = %+v/%v, want the defined list", portalACLGuest, view, ok)
	}
	if _, err := portal.DefineACL(portalACLGuest, "internet"); !errors.Is(err, impl.ErrDuplicateACL) {
		t.Fatalf("repeated DefineACL = %v, want ErrDuplicateACL", err)
	}
	if _, err := portal.DefineACL("", "internet"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineACL with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := portal.DefineACL(portalACLAlt); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineACL without networks = %v, want ErrArgument", err)
	}
	if _, err := portal.DefineACL(portalACLAlt, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineACL with an empty network = %v, want ErrArgument", err)
	}
	if _, err := portal.DefineACL(portalACLAlt, "portal", "portal"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineACL with a repeated network = %v, want ErrArgument", err)
	}
	receipt := mustAuthorize(t, portal, "macA", portalACLGuest, 5)
	if receipt != (impl.AuthorizeReceipt{MAC: "macA", SessionID: "sess-1", ACLID: portalACLGuest, ACLVersion: 1, ExpiresAt: 6, Active: 1, Revision: 2}) {
		t.Fatalf("AuthorizeGuest(macA) = %+v, want the first session at revision 2", receipt)
	}
	if view, ok := portal.Session("macA"); !ok || view != (impl.SessionView{
		MAC: "macA", SessionID: "sess-1", ACLID: portalACLGuest, ACLVersion: 1, ExpiresAt: 6, Revoked: false, Revision: 2,
	}) {
		t.Fatalf("Session(macA) = %+v/%v, want the authorized session", view, ok)
	}
	if view, ok := portal.Authorization("macA"); !ok || view.ACLVersion != 1 || !view.Granted {
		t.Fatalf("Authorization(macA) = %+v/%v, want the first version granted", view, ok)
	}
	if _, err := portal.AuthorizeGuest("macA", portalACLGuest, 5); !errors.Is(err, impl.ErrDuplicateSession) {
		t.Fatalf("repeated AuthorizeGuest = %v, want ErrDuplicateSession", err)
	}
	if _, err := portal.AuthorizeGuest("", portalACLGuest, 5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AuthorizeGuest with an empty address = %v, want ErrArgument", err)
	}
	if _, err := portal.AuthorizeGuest("macB", "unknown", 5); !errors.Is(err, impl.ErrUnknownACL) {
		t.Fatalf("AuthorizeGuest on an unknown list = %v, want ErrUnknownACL", err)
	}
	if _, err := portal.AuthorizeGuest("macB", portalACLGuest, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AuthorizeGuest with a zero lifetime = %v, want ErrArgument", err)
	}
	if _, err := portal.AuthorizeGuest("macB", portalACLGuest, 11); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AuthorizeGuest beyond the lifetime bound = %v, want ErrArgument", err)
	}
	stats := portal.Stats()
	if stats.Sessions != 1 || stats.ACLs != 1 || stats.Active != 1 || stats.Rejected != 10 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want ten rejections at revision 2", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckAccessReusesAndRefreshesDecision(t *testing.T) {
	portal := newPortal(t)
	mustDefineACL(t, portal, portalACLGuest, "internet", "intranet")
	mustAuthorize(t, portal, "macA", portalACLGuest, 5)
	first := mustCheckAccess(t, portal, "macA")
	if first.MAC != "macA" || first.ACLID != portalACLGuest || first.ACLVersion != 1 || !first.Allowed || first.Cached || first.Revision != 2 {
		t.Fatalf("CheckAccess(macA) = %+v, want a fresh decision at revision 2", first)
	}
	wantPortalStrings(t, "CheckAccess(macA).Networks", first.Networks, []string{"internet", "intranet"})
	second := mustCheckAccess(t, portal, "macA")
	if !second.Cached || second.ACLVersion != 1 || second.Revision != 2 {
		t.Fatalf("second CheckAccess(macA) = %+v, want the cached decision", second)
	}
	wantPortalStrings(t, "second CheckAccess(macA).Networks", second.Networks, []string{"internet", "intranet"})
	if view, ok := portal.AccessDecision("macA"); !ok || !view.Cached || !view.Allowed {
		t.Fatalf("AccessDecision(macA) = %+v/%v, want the cached decision", view, ok)
	}
	if got := portal.LastAccess(); got.MAC != second.MAC || got.ACLVersion != second.ACLVersion || !got.Cached || !got.Allowed {
		t.Fatalf("LastAccess() = %+v, want %+v", got, second)
	}
	stats := portal.Stats()
	if stats.Checks != 2 || stats.Allowed != 2 || stats.Rejected != 0 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two decisions at revision 2", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpdateACLAndReauthenticate(t *testing.T) {
	portal := newPortal(t)
	mustDefineACL(t, portal, portalACLGuest, "internet", "intranet")
	mustDefineACL(t, portal, portalACLAlt, "portal")
	mustAuthorize(t, portal, "macA", portalACLGuest, 8)
	report, err := portal.AdvanceClock(5)
	if err != nil {
		t.Fatalf("AdvanceClock(5): %v", err)
	}
	if report != (impl.ClockReport{Clock: 6, Expired: 0, Revision: 4}) {
		t.Fatalf("AdvanceClock(5) = %+v, want clock six at revision 4", report)
	}
	updated, err := portal.UpdateACL(portalACLGuest, "internet")
	if err != nil {
		t.Fatalf("UpdateACL(%s): %v", portalACLGuest, err)
	}
	if updated.ACLID != portalACLGuest || updated.Version != 2 || updated.Sessions != 1 || updated.Revision != 5 || !slices.Equal(updated.Networks, []string{"internet"}) {
		t.Fatalf("UpdateACL(%s) = %+v, want the second version at revision 5", portalACLGuest, updated)
	}
	if view, ok := portal.Session("macA"); !ok || view.ACLVersion != 2 || view.ExpiresAt != 9 {
		t.Fatalf("Session(macA) after the list update = %+v/%v, want the session following the new version", view, ok)
	}
	reauth, err := portal.Reauthenticate("macA", portalACLAlt, 5)
	if err != nil {
		t.Fatalf("Reauthenticate(macA): %v", err)
	}
	if reauth != (impl.AuthorizeReceipt{MAC: "macA", SessionID: "sess-1", ACLID: portalACLAlt, ACLVersion: 1, ExpiresAt: 11, Active: 1, Revision: 6}) {
		t.Fatalf("Reauthenticate(macA) = %+v, want the new list at revision 6", reauth)
	}
	rebind, err := portal.UpdateGuestACL("macA", portalACLGuest)
	if err != nil {
		t.Fatalf("UpdateGuestACL(macA): %v", err)
	}
	if rebind != (impl.AuthorizeReceipt{MAC: "macA", SessionID: "sess-1", ACLID: portalACLGuest, ACLVersion: 2, ExpiresAt: 11, Active: 1, Revision: 7}) {
		t.Fatalf("UpdateGuestACL(macA) = %+v, want the updated list version at revision 7", rebind)
	}
	if view, ok := portal.Session("macA"); !ok || view.ACLID != portalACLGuest || view.ACLVersion != 2 || view.ExpiresAt != 11 {
		t.Fatalf("Session(macA) after the rebind = %+v/%v, want the updated list version", view, ok)
	}
	if view, ok := portal.ACL(portalACLGuest); !ok || view.Sessions != 1 || view.Version != 2 {
		t.Fatalf("ACL(%s) = %+v/%v, want one session on the second version", portalACLGuest, view, ok)
	}
	if view, ok := portal.ACL(portalACLAlt); !ok || view.Sessions != 0 {
		t.Fatalf("ACL(%s) = %+v/%v, want no sessions", portalACLAlt, view, ok)
	}
	stats := portal.Stats()
	if stats.ACLUpdates != 1 || stats.Reauthentications != 1 || stats.Rebinds != 1 || stats.Rejected != 0 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one update, one reauthorization and one rebind at revision 7", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepExpiredDropsSessions(t *testing.T) {
	portal := newPortal(t)
	mustDefineACL(t, portal, portalACLGuest, "internet")
	mustAuthorize(t, portal, "macA", portalACLGuest, 5)
	mustAuthorize(t, portal, "macB", portalACLGuest, 10)
	clock, err := portal.AdvanceClock(5)
	if err != nil {
		t.Fatalf("AdvanceClock(5): %v", err)
	}
	if clock != (impl.ClockReport{Clock: 6, Expired: 1, Revision: 4}) {
		t.Fatalf("AdvanceClock(5) = %+v, want one expired session at revision 4", clock)
	}
	wantPortalStrings(t, "ActiveSessions()", portal.ActiveSessions(), []string{"macB"})
	wantPortalStrings(t, "ExpiredSessions()", portal.ExpiredSessions(), []string{"macA"})
	report, err := portal.SweepExpired()
	if err != nil {
		t.Fatalf("SweepExpired(): %v", err)
	}
	if report != (impl.SweepReport{Swept: 1, Remaining: 1, Scanned: 2, Clock: 6, Revision: 5}) {
		t.Fatalf("SweepExpired() = %+v, want one session swept at revision 5", report)
	}
	if got := portal.LastSweep(); got != report {
		t.Fatalf("LastSweep() = %+v, want %+v", got, report)
	}
	if view, ok := portal.Session("macA"); ok || view.MAC != "" {
		t.Fatalf("Session(macA) after the sweep = %+v/%v, want it removed", view, ok)
	}
	if got := portal.SessionCount(); got != 1 {
		t.Fatalf("SessionCount() = %d, want 1", got)
	}
	again, err := portal.SweepExpired()
	if err != nil {
		t.Fatalf("repeated SweepExpired(): %v", err)
	}
	if again != (impl.SweepReport{Swept: 0, Remaining: 1, Scanned: 1, Clock: 6, Revision: 5}) {
		t.Fatalf("repeated SweepExpired() = %+v, want no change at revision 5", again)
	}
	stats := portal.Stats()
	if stats.Sweeps != 2 || stats.Swept != 1 || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one swept session at revision 5", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPreAuthAndTTLExpiry(t *testing.T) {
	portal := newPortal(t)
	mustDefineACL(t, portal, portalACLGuest, "internet")
	preAuth, err := portal.SetPreAuth("portal", "dns")
	if err != nil {
		t.Fatalf("SetPreAuth: %v", err)
	}
	if preAuth.Revision != 2 || !slices.Equal(preAuth.Networks, []string{"portal", "dns"}) {
		t.Fatalf("SetPreAuth = %+v, want two networks at revision 2", preAuth)
	}
	wantPortalStrings(t, "PreAuth()", portal.PreAuth(), []string{"portal", "dns"})
	mustAuthorize(t, portal, "macA", portalACLGuest, 3)
	clock, err := portal.AdvanceClock(3)
	if err != nil {
		t.Fatalf("AdvanceClock(3): %v", err)
	}
	if clock != (impl.ClockReport{Clock: 4, Expired: 1, Revision: 4}) {
		t.Fatalf("AdvanceClock(3) = %+v, want one expired session at revision 4", clock)
	}
	wantPortalStrings(t, "ExpiredSessions()", portal.ExpiredSessions(), []string{"macA"})
	if _, err := portal.CheckAccess("macA"); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("CheckAccess on an expired session = %v, want ErrExpired", err)
	}
	stats := portal.Stats()
	if stats.Rejected != 1 || stats.Authorized != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one rejection at revision 4", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadACLAndSessionArguments(t *testing.T) {
	portal := newPortal(t)
	if _, err := portal.DefineACL("", "internet"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineACL with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := portal.DefineACL(portalACLGuest); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineACL without networks = %v, want ErrArgument", err)
	}
	if _, err := portal.DefineACL(portalACLGuest, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineACL with an empty network = %v, want ErrArgument", err)
	}
	if _, err := portal.DefineACL(portalACLGuest, "internet", "internet"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineACL with a repeated network = %v, want ErrArgument", err)
	}
	mustDefineACL(t, portal, portalACLGuest, "internet")
	if _, err := portal.DefineACL(portalACLGuest, "intranet"); !errors.Is(err, impl.ErrDuplicateACL) {
		t.Fatalf("repeated DefineACL = %v, want ErrDuplicateACL", err)
	}
	if _, err := portal.AuthorizeGuest("", portalACLGuest, 5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AuthorizeGuest with an empty address = %v, want ErrArgument", err)
	}
	if _, err := portal.AuthorizeGuest("macA", "unknown", 5); !errors.Is(err, impl.ErrUnknownACL) {
		t.Fatalf("AuthorizeGuest on an unknown list = %v, want ErrUnknownACL", err)
	}
	if _, err := portal.AuthorizeGuest("macA", portalACLGuest, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AuthorizeGuest with a zero lifetime = %v, want ErrArgument", err)
	}
	if _, err := portal.AuthorizeGuest("macA", portalACLGuest, 11); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AuthorizeGuest beyond the lifetime bound = %v, want ErrArgument", err)
	}
	mustAuthorize(t, portal, "macA", portalACLGuest, 5)
	if _, err := portal.AuthorizeGuest("macA", portalACLGuest, 5); !errors.Is(err, impl.ErrDuplicateSession) {
		t.Fatalf("repeated AuthorizeGuest = %v, want ErrDuplicateSession", err)
	}
	if _, err := portal.Reauthenticate("ghost", portalACLGuest, 5); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Reauthenticate for an unknown guest = %v, want ErrUnknownSession", err)
	}
	if _, err := portal.Reauthenticate("macA", "unknown", 5); !errors.Is(err, impl.ErrUnknownACL) {
		t.Fatalf("Reauthenticate on an unknown list = %v, want ErrUnknownACL", err)
	}
	if _, err := portal.UpdateGuestACL("ghost", portalACLGuest); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("UpdateGuestACL for an unknown guest = %v, want ErrUnknownSession", err)
	}
	if _, err := portal.UpdateGuestACL("macA", "unknown"); !errors.Is(err, impl.ErrUnknownACL) {
		t.Fatalf("UpdateGuestACL on an unknown list = %v, want ErrUnknownACL", err)
	}
	stats := portal.Stats()
	if stats.Rejected != 14 || stats.Sessions != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want fourteen rejections at revision 2", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadAccessAndRevoke(t *testing.T) {
	portal := newPortal(t)
	mustDefineACL(t, portal, portalACLGuest, "internet")
	mustAuthorize(t, portal, "macA", portalACLGuest, 5)
	mustAuthorize(t, portal, "macB", portalACLGuest, 10)
	if _, err := portal.CheckAccess("ghost"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("CheckAccess for an unknown guest = %v, want ErrUnknownSession", err)
	}
	if view := mustCheckAccess(t, portal, "macA"); !view.Allowed {
		t.Fatalf("CheckAccess(macA) = %+v, want the decision", view)
	}
	revoked, err := portal.RevokeSession("macB")
	if err != nil {
		t.Fatalf("RevokeSession(macB): %v", err)
	}
	if revoked != (impl.RevokeReport{MAC: "macB", SessionID: "sess-2", Active: 1, Revision: 4}) {
		t.Fatalf("RevokeSession(macB) = %+v, want one active session at revision 4", revoked)
	}
	if _, err := portal.CheckAccess("macB"); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("CheckAccess on a revoked session = %v, want ErrRevoked", err)
	}
	if view, ok := portal.AccessDecision("macB"); ok || view.MAC != "" {
		t.Fatalf("AccessDecision(macB) = %+v/%v, want the cached decision discarded", view, ok)
	}
	if _, err := portal.RevokeSession("macB"); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("repeated RevokeSession = %v, want ErrRevoked", err)
	}
	clock, err := portal.AdvanceClock(10)
	if err != nil {
		t.Fatalf("AdvanceClock(10): %v", err)
	}
	if clock != (impl.ClockReport{Clock: 11, Expired: 2, Revision: 5}) {
		t.Fatalf("AdvanceClock(10) = %+v, want two expired sessions at revision 5", clock)
	}
	if _, err := portal.CheckAccess("macA"); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("CheckAccess on an expired session = %v, want ErrExpired", err)
	}
	stats := portal.Stats()
	if stats.Rejected != 4 || stats.Revokes != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four rejections and one revocation at revision 5", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadClockACLAndSweep(t *testing.T) {
	portal := newPortal(t)
	if _, err := portal.AdvanceClock(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AdvanceClock with a zero step = %v, want ErrArgument", err)
	}
	clock, err := portal.AdvanceClock(1)
	if err != nil {
		t.Fatalf("AdvanceClock(1): %v", err)
	}
	if clock != (impl.ClockReport{Clock: 2, Expired: 0, Revision: 1}) {
		t.Fatalf("AdvanceClock(1) = %+v, want clock two at revision 1", clock)
	}
	empty, err := portal.SweepExpired()
	if err != nil {
		t.Fatalf("SweepExpired on an empty portal: %v", err)
	}
	if empty != (impl.SweepReport{Swept: 0, Remaining: 0, Scanned: 0, Clock: 2, Revision: 1}) {
		t.Fatalf("SweepExpired on an empty portal = %+v, want an empty report at revision 1", empty)
	}
	mustDefineACL(t, portal, portalACLGuest, "internet")
	if _, err := portal.UpdateACL("unknown", "internet"); !errors.Is(err, impl.ErrUnknownACL) {
		t.Fatalf("UpdateACL on an unknown list = %v, want ErrUnknownACL", err)
	}
	if _, err := portal.UpdateACL(portalACLGuest); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdateACL without networks = %v, want ErrArgument", err)
	}
	if _, err := portal.SetPreAuth(); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetPreAuth without networks = %v, want ErrArgument", err)
	}
	if _, err := portal.AuthorizeGuest("macA", portalACLGuest, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AuthorizeGuest with a zero lifetime = %v, want ErrArgument", err)
	}
	if _, err := portal.Reauthenticate("ghost", portalACLGuest, 1); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Reauthenticate for an unknown guest = %v, want ErrUnknownSession", err)
	}
	if _, err := portal.UpdateGuestACL("ghost", portalACLGuest); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("UpdateGuestACL for an unknown guest = %v, want ErrUnknownSession", err)
	}
	if _, err := portal.RevokeSession("ghost"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("RevokeSession for an unknown guest = %v, want ErrUnknownSession", err)
	}
	if view, ok := portal.AccessDecision("ghost"); ok || view.MAC != "" {
		t.Fatalf("AccessDecision(ghost) = %+v/%v, want no decision", view, ok)
	}
	stats := portal.Stats()
	if stats.Rejected != 8 || stats.Sweeps != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want eight rejections at revision 2", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSessionAndACLQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxSessions: 2,
		MaxACLs:     2,
		MaxTTL:      10,
		MaxScan:     8,
	}
	portal := impl.NewCaptivePortalSessions(cfg)
	mustDefineACL(t, portal, portalACLGuest, "internet")
	mustDefineACL(t, portal, portalACLAlt, "portal")
	if _, err := portal.DefineACL("third-list", "dns"); !errors.Is(err, impl.ErrACLLimit) {
		t.Fatalf("DefineACL past the list budget = %v, want ErrACLLimit", err)
	}
	mustAuthorize(t, portal, "macA", portalACLGuest, 5)
	mustAuthorize(t, portal, "macB", portalACLAlt, 10)
	if _, err := portal.AuthorizeGuest("macC", portalACLGuest, 5); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("AuthorizeGuest past the session budget = %v, want ErrSessionLimit", err)
	}
	reauth, err := portal.Reauthenticate("macA", portalACLAlt, 10)
	if err != nil {
		t.Fatalf("Reauthenticate(macA): %v", err)
	}
	if reauth.ExpiresAt != 11 || reauth.Active != 2 || reauth.Revision != 5 {
		t.Fatalf("Reauthenticate(macA) = %+v, want two active sessions at revision 5", reauth)
	}
	clock, err := portal.AdvanceClock(4)
	if err != nil {
		t.Fatalf("AdvanceClock(4): %v", err)
	}
	if clock != (impl.ClockReport{Clock: 5, Expired: 0, Revision: 6}) {
		t.Fatalf("AdvanceClock(4) = %+v, want clock five at revision 6", clock)
	}
	stats := portal.Stats()
	if stats.Rejected != 2 || stats.Sessions != 2 || stats.ACLs != 2 || stats.Active != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two rejections at revision 6", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTTLAndScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxSessions: 3,
		MaxACLs:     3,
		MaxTTL:      6,
		MaxScan:     8,
	}
	portal := impl.NewCaptivePortalSessions(cfg)
	mustDefineACL(t, portal, portalACLGuest, "internet")
	mustAuthorize(t, portal, "macA", portalACLGuest, 6)
	tightTTL := cfg
	tightTTL.MaxTTL = 5
	if err := portal.Configure(tightTTL); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the remaining guest lifetime = %v, want ErrConfig", err)
	}
	if err := portal.Configure(cfg); err != nil {
		t.Fatalf("Configure at the remaining guest lifetime: %v", err)
	}
	if _, err := portal.AuthorizeGuest("macB", portalACLGuest, 7); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AuthorizeGuest beyond the lifetime bound = %v, want ErrArgument", err)
	}
	clock, err := portal.AdvanceClock(6)
	if err != nil {
		t.Fatalf("AdvanceClock(6): %v", err)
	}
	if clock != (impl.ClockReport{Clock: 7, Expired: 1, Revision: 3}) {
		t.Fatalf("AdvanceClock(6) = %+v, want one expired session at revision 3", clock)
	}
	report, err := portal.SweepExpired()
	if err != nil {
		t.Fatalf("SweepExpired(): %v", err)
	}
	if report.Swept != 1 || report.Remaining != 0 || report.Clock != 7 || report.Revision != 4 {
		t.Fatalf("SweepExpired() = %+v, want one session swept at revision 4", report)
	}
	if report.Scanned < 1 || report.Scanned > cfg.MaxScan {
		t.Fatalf("SweepExpired scanned %d sessions, want between 1 and %d", report.Scanned, cfg.MaxScan)
	}
	stats := portal.Stats()
	if stats.Rejected != 2 || stats.Sweeps != 1 || stats.Swept != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two rejections and one sweep at revision 4", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsSessions(t *testing.T) {
	source := newPortal(t)
	mustDefineACL(t, source, portalACLGuest, "internet", "intranet")
	if _, err := source.SetPreAuth("portal"); err != nil {
		t.Fatalf("SetPreAuth: %v", err)
	}
	mustAuthorize(t, source, "macA", portalACLGuest, 5)
	mustAuthorize(t, source, "macB", portalACLGuest, 8)
	mustCheckAccess(t, source, "macA")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewCaptivePortalSessions(impl.Config{
		MaxSessions: 8,
		MaxACLs:     8,
		MaxTTL:      16,
		MaxScan:     32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testPortalConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Clock(); got != 1 {
		t.Fatalf("Clock() after restore = %d, want 1", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.ACLCount(); got != 1 {
		t.Fatalf("ACLCount() after restore = %d, want 1", got)
	}
	if got := fresh.SessionCount(); got != 2 {
		t.Fatalf("SessionCount() after restore = %d, want 2", got)
	}
	wantPortalStrings(t, "ActiveSessions() after restore", fresh.ActiveSessions(), []string{"macA", "macB"})
	wantPortalStrings(t, "PreAuth() after restore", fresh.PreAuth(), []string{"portal"})
	if view, ok := fresh.Session("macA"); !ok || view.ACLVersion != 1 || view.ExpiresAt != 6 {
		t.Fatalf("Session(macA) after restore = %+v/%v, want the first version and expiry six", view, ok)
	}
	access := mustCheckAccess(t, fresh, "macA")
	wantPortalStrings(t, "CheckAccess(macA) after restore", access.Networks, []string{"internet", "intranet"})
	clock, err := fresh.AdvanceClock(5)
	if err != nil {
		t.Fatalf("AdvanceClock(5) after restore: %v", err)
	}
	if clock != (impl.ClockReport{Clock: 6, Expired: 1, Revision: 5}) {
		t.Fatalf("AdvanceClock(5) after restore = %+v, want one expired session at revision 5", clock)
	}
	report, err := fresh.SweepExpired()
	if err != nil {
		t.Fatalf("SweepExpired() after restore: %v", err)
	}
	if report.Swept != 1 || report.Remaining != 1 || report.Revision != 6 {
		t.Fatalf("SweepExpired() after restore = %+v, want one session swept at revision 6", report)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Checks != 2 || stats.Sweeps != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus the continued work", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	portal := newPortal(t)
	mustDefineACL(t, portal, portalACLGuest, "internet")
	mustAuthorize(t, portal, "macA", portalACLGuest, 5)
	mustCheckAccess(t, portal, "macA")
	data, err := portal.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-portal-snapshot"), data[:len(data)/2]} {
		if err := portal.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := portal.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if got := portal.SessionCount(); got != 1 {
			t.Fatalf("SessionCount() after rejected payload %d = %d, want 1", i, got)
		}
		if got := portal.Clock(); got != 1 {
			t.Fatalf("Clock() after rejected payload %d = %d, want 1", i, got)
		}
		if view, ok := portal.Session("macA"); !ok || view.ACLVersion != 1 {
			t.Fatalf("Session(macA) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := portal.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want 0", got)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentAccessOnDistinctGuests(t *testing.T) {
	portal := newPortal(t)
	mustDefineACL(t, portal, portalACLGuest, "internet")
	guests := []string{"p0", "p1", "p2", "p3"}
	for _, mac := range guests {
		mustAuthorize(t, portal, mac, portalACLGuest, 5)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(guests))
	for _, mac := range guests {
		wg.Add(1)
		go func(guest string) {
			defer wg.Done()
			view, err := portal.CheckAccess(guest)
			if err != nil {
				failures <- err
				return
			}
			if !view.Allowed || len(view.Networks) != 1 || view.Networks[0] != "internet" {
				failures <- errors.New("unexpected decision networks")
			}
		}(mac)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("CheckAccess: %v", err)
	}
	for _, mac := range guests {
		if view, ok := portal.Session(mac); !ok || view.ACLVersion != 1 {
			t.Fatalf("Session(%s) = %+v/%v, want the first list version", mac, view, ok)
		}
	}
	stats := portal.Stats()
	if stats.Checks != 4 || stats.Allowed != 4 || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four concurrent decisions at revision 5", stats)
	}
	if err := portal.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

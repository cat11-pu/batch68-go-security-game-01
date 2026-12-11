package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-ssrf-egress-guard"
)

func testResolverBounds() impl.ResolverBounds {
	return impl.ResolverBounds{
		MaxTenants:          8,
		MaxHosts:            8,
		MaxAddressesPerHost: 4,
		MaxPins:             8,
		MaxWindow:           1,
	}
}

func v4(ip string) impl.ResolvedAddress {
	return impl.ResolvedAddress{IP: ip, Family: impl.FamilyV4}
}

func v6(ip string) impl.ResolvedAddress {
	return impl.ResolvedAddress{IP: ip, Family: impl.FamilyV6}
}

func registerTestTenant(t *testing.T, p *impl.ResolutionPinner, tenant string, allowed ...string) impl.TenantView {
	t.Helper()
	view, err := p.RegisterTenant(tenant, allowed)
	if err != nil {
		t.Fatalf("RegisterTenant(%q) failed: %v", tenant, err)
	}
	return view
}

func resolveTestHost(t *testing.T, p *impl.ResolutionPinner, host string, addrs ...impl.ResolvedAddress) impl.ResolutionView {
	t.Helper()
	view, err := p.ResolveHost(host, addrs)
	if err != nil {
		t.Fatalf("ResolveHost(%q) failed: %v", host, err)
	}
	return view
}

func issueTestPin(t *testing.T, p *impl.ResolutionPinner, requestID, tenant, host string) impl.PinTicket {
	t.Helper()
	ticket, err := p.IssuePin(requestID, tenant, host)
	if err != nil {
		t.Fatalf("IssuePin(%q, %q, %q) failed: %v", requestID, tenant, host, err)
	}
	return ticket
}

func TestSetResolverBoundsAdoptsBounds(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	next := impl.ResolverBounds{MaxTenants: 12, MaxHosts: 16, MaxAddressesPerHost: 6, MaxPins: 20, MaxWindow: 3}
	if err := p.SetResolverBounds(next); err != nil {
		t.Fatalf("SetResolverBounds failed: %v", err)
	}
	if got := p.ResolverBounds(); got != next {
		t.Fatalf("ResolverBounds() = %+v, want %+v", got, next)
	}
	if seq := p.Sequence(); seq != 0 {
		t.Fatalf("Sequence() = %d, want the initial sequence 0", seq)
	}
}

func TestSetResolverBoundsRejectsInvalidBounds(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	cases := []impl.ResolverBounds{
		{MaxTenants: 0, MaxHosts: 4, MaxAddressesPerHost: 4, MaxPins: 4, MaxWindow: 1},
		{MaxTenants: 4, MaxHosts: 0, MaxAddressesPerHost: 4, MaxPins: 4, MaxWindow: 1},
		{MaxTenants: 4, MaxHosts: 4, MaxAddressesPerHost: 0, MaxPins: 4, MaxWindow: 1},
		{MaxTenants: 4, MaxHosts: 4, MaxAddressesPerHost: 4, MaxPins: 0, MaxWindow: 1},
		{MaxTenants: 4, MaxHosts: 4, MaxAddressesPerHost: 4, MaxPins: 4, MaxWindow: 0},
	}
	for i, bounds := range cases {
		if err := p.SetResolverBounds(bounds); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: SetResolverBounds(%+v) error = %v, want ErrInvalidArgument", i, bounds, err)
		}
	}
	if got := p.ResolverBounds(); got != testResolverBounds() {
		t.Fatalf("ResolverBounds() = %+v, want the original bounds", got)
	}
}

func TestRegisterTenantRecordsFamilyPolicy(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	view := registerTestTenant(t, p, "acme", impl.FamilyV4, impl.FamilyV6)
	if view.Tenant != "acme" || view.Pins != 0 || len(view.Allowed) != 2 ||
		view.Allowed[0] != impl.FamilyV4 || view.Allowed[1] != impl.FamilyV6 {
		t.Fatalf("tenant view = %+v, want acme allowing v4 then v6", view)
	}
	stored, ok := p.TenantAt("acme")
	if !ok || stored.Tenant != "acme" || len(stored.Allowed) != 2 {
		t.Fatalf("TenantAt = %+v/%v, want the registered tenant", stored, ok)
	}
	if _, err := p.RegisterTenant("", []string{impl.FamilyV4}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty tenant error = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.RegisterTenant("empty", nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty family policy error = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.RegisterTenant("odd", []string{"v5"}); !errors.Is(err, impl.ErrFamilyUnknown) {
		t.Fatalf("unknown family error = %v, want ErrFamilyUnknown", err)
	}
	if _, err := p.RegisterTenant("acme", []string{impl.FamilyV4}); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("duplicate tenant error = %v, want ErrTenantExists", err)
	}
	if count := p.TenantCount(); count != 1 {
		t.Fatalf("TenantCount = %d, want 1", count)
	}
	if _, err := p.UpdateFamilyPolicy("missing", []string{impl.FamilyV4}); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("unknown tenant policy error = %v, want ErrTenantUnknown", err)
	}
	updated, err := p.UpdateFamilyPolicy("acme", []string{impl.FamilyV6})
	if err != nil {
		t.Fatalf("UpdateFamilyPolicy failed: %v", err)
	}
	if len(updated.Allowed) != 1 || updated.Allowed[0] != impl.FamilyV6 {
		t.Fatalf("updated tenant = %+v, want v6 only", updated)
	}
}

func TestResolveHostRecordsGenerationAndFamilies(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	view := resolveTestHost(t, p, "api.example", v4("203.0.113.10"), v6("2001:db8::1"))
	if view.Host != "api.example" || view.Generation != 1 || view.Addresses != 2 || view.Families != 2 {
		t.Fatalf("resolution = %+v, want generation one with two families", view)
	}
	stored, ok := p.HostAt("api.example")
	if !ok || stored != view {
		t.Fatalf("HostAt = %+v/%v, want the resolved host", stored, ok)
	}
	addrs, err := p.AddressesOf("api.example")
	if err != nil || len(addrs) != 2 {
		t.Fatalf("AddressesOf = %+v/%v, want two addresses", addrs, err)
	}
	if generation, err := p.CurrentGeneration("api.example"); err != nil || generation != 1 {
		t.Fatalf("CurrentGeneration = %d/%v, want 1", generation, err)
	}
	if count := p.HostCount(); count != 1 {
		t.Fatalf("HostCount = %d, want 1", count)
	}
	if _, err := p.ResolveHost("api.example", []impl.ResolvedAddress{v4("203.0.113.11")}); !errors.Is(err, impl.ErrHostExists) {
		t.Fatalf("duplicate host error = %v, want ErrHostExists", err)
	}
	refreshed, err := p.RefreshHost("api.example", []impl.ResolvedAddress{v4("198.51.100.9")})
	if err != nil {
		t.Fatalf("RefreshHost failed: %v", err)
	}
	if refreshed.Generation != 2 || refreshed.Addresses != 1 || refreshed.Families != 1 {
		t.Fatalf("refreshed resolution = %+v, want generation two with one address", refreshed)
	}
	if generation, err := p.CurrentGeneration("api.example"); err != nil || generation != 2 {
		t.Fatalf("CurrentGeneration after refresh = %d/%v, want 2", generation, err)
	}
}

func TestIssuePinSelectsFirstAllowedFamily(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	registerTestTenant(t, p, "acme", impl.FamilyV6, impl.FamilyV4)
	resolveTestHost(t, p, "api.example", v4("203.0.113.10"), v6("2001:db8::1"))
	ticket := issueTestPin(t, p, "req-1", "acme", "api.example")
	if ticket.RequestID != "req-1" || ticket.Tenant != "acme" || ticket.Host != "api.example" ||
		ticket.Generation != 1 || ticket.Family != impl.FamilyV6 || ticket.Address != "2001:db8::1" || ticket.State != impl.PinActive {
		t.Fatalf("ticket = %+v, want an active v6 pin at generation one", ticket)
	}
	stored, ok := p.PinAt("req-1")
	if !ok || stored != ticket {
		t.Fatalf("PinAt = %+v/%v, want the issued ticket", stored, ok)
	}
	if tenant, ok := p.TenantAt("acme"); !ok || tenant.Pins != 1 {
		t.Fatalf("TenantAt = %+v/%v, want one pin", tenant, ok)
	}
	if pins := p.PinsOf("acme"); len(pins) != 1 || pins[0].RequestID != "req-1" {
		t.Fatalf("PinsOf = %+v, want the issued ticket", pins)
	}
	registerTestTenant(t, p, "v4-only", impl.FamilyV4)
	resolveTestHost(t, p, "v6.example", v6("2001:db8::2"))
	if _, err := p.IssuePin("req-2", "v4-only", "v6.example"); !errors.Is(err, impl.ErrFamilyDenied) {
		t.Fatalf("family denied pin error = %v, want ErrFamilyDenied", err)
	}
}

func TestRedeemPinReturnsPinnedAddress(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	registerTestTenant(t, p, "acme", impl.FamilyV4)
	resolveTestHost(t, p, "api.example", v4("203.0.113.10"))
	issueTestPin(t, p, "req-1", "acme", "api.example")
	if _, err := p.RefreshHost("api.example", []impl.ResolvedAddress{v4("198.51.100.9")}); err != nil {
		t.Fatalf("RefreshHost failed: %v", err)
	}
	if ticket, err := p.VerifyPin("req-1"); err != nil || ticket.State != impl.PinActive || ticket.Address != "203.0.113.10" {
		t.Fatalf("VerifyPin = %+v/%v, want the active original ticket", ticket, err)
	}
	permit, err := p.RedeemPin("req-1")
	if err != nil {
		t.Fatalf("RedeemPin failed: %v", err)
	}
	if !permit.Pinned || permit.Address != "203.0.113.10" || permit.Generation != 1 || permit.Family != impl.FamilyV4 {
		t.Fatalf("permit = %+v, want the address pinned at generation one", permit)
	}
	if stored, ok := p.PermitAt("req-1"); !ok || stored != permit {
		t.Fatalf("PermitAt = %+v/%v, want the issued permit", stored, ok)
	}
	if _, err := p.RedeemPin("req-1"); !errors.Is(err, impl.ErrPinConsumed) {
		t.Fatalf("second redemption error = %v, want ErrPinConsumed", err)
	}
	if ticket, ok := p.PinAt("req-1"); !ok || ticket.State != impl.PinConsumed {
		t.Fatalf("PinAt after redemption = %+v/%v, want a consumed ticket", ticket, ok)
	}
	if stats := p.Stats(); stats.Redeemed != 1 {
		t.Fatalf("stats = %+v, want one redemption", stats)
	}
}

func TestRefreshBeyondWindowExpiresPin(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	registerTestTenant(t, p, "acme", impl.FamilyV4)
	resolveTestHost(t, p, "api.example", v4("203.0.113.10"))
	issueTestPin(t, p, "req-1", "acme", "api.example")
	if _, err := p.RefreshHost("api.example", []impl.ResolvedAddress{v4("203.0.113.20")}); err != nil {
		t.Fatalf("first RefreshHost failed: %v", err)
	}
	if _, err := p.VerifyPin("req-1"); err != nil {
		t.Fatalf("pin at the window boundary failed: %v", err)
	}
	if _, err := p.RefreshHost("api.example", []impl.ResolvedAddress{v4("203.0.113.30")}); err != nil {
		t.Fatalf("second RefreshHost failed: %v", err)
	}
	if _, err := p.VerifyPin("req-1"); !errors.Is(err, impl.ErrPinExpired) {
		t.Fatalf("pin beyond the window error = %v, want ErrPinExpired", err)
	}
	if ticket, ok := p.PinAt("req-1"); !ok || ticket.State != impl.PinExpired {
		t.Fatalf("PinAt = %+v/%v, want an expired ticket", ticket, ok)
	}
	if _, err := p.RedeemPin("req-1"); !errors.Is(err, impl.ErrPinExpired) {
		t.Fatalf("expired redemption error = %v, want ErrPinExpired", err)
	}
}

func TestRedeemRejectsFamilyDenied(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	registerTestTenant(t, p, "acme", impl.FamilyV4, impl.FamilyV6)
	resolveTestHost(t, p, "api.example", v4("203.0.113.10"))
	issueTestPin(t, p, "req-1", "acme", "api.example")
	if _, err := p.UpdateFamilyPolicy("acme", []string{impl.FamilyV6}); err != nil {
		t.Fatalf("UpdateFamilyPolicy failed: %v", err)
	}
	if _, err := p.VerifyPin("req-1"); !errors.Is(err, impl.ErrFamilyDenied) {
		t.Fatalf("pin after policy change error = %v, want ErrFamilyDenied", err)
	}
	if _, err := p.RedeemPin("req-1"); !errors.Is(err, impl.ErrFamilyDenied) {
		t.Fatalf("redemption after policy change error = %v, want ErrFamilyDenied", err)
	}
	if _, err := p.UpdateFamilyPolicy("acme", []string{"v9"}); !errors.Is(err, impl.ErrFamilyUnknown) {
		t.Fatalf("unknown policy family error = %v, want ErrFamilyUnknown", err)
	}
	tenant, ok := p.TenantAt("acme")
	if !ok || len(tenant.Allowed) != 1 || tenant.Allowed[0] != impl.FamilyV6 {
		t.Fatalf("tenant after rejected policy = %+v/%v, want v6 only", tenant, ok)
	}
}

func TestRedeemRejectsUnknownRevokedAndConsumed(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	registerTestTenant(t, p, "acme", impl.FamilyV4)
	resolveTestHost(t, p, "api.example", v4("203.0.113.10"))
	if _, err := p.RedeemPin("ghost"); !errors.Is(err, impl.ErrPinUnknown) {
		t.Fatalf("unknown redemption error = %v, want ErrPinUnknown", err)
	}
	if _, err := p.RevokePin("ghost"); !errors.Is(err, impl.ErrPinUnknown) {
		t.Fatalf("unknown revocation error = %v, want ErrPinUnknown", err)
	}
	issueTestPin(t, p, "req-1", "acme", "api.example")
	revoked, err := p.RevokePin("req-1")
	if err != nil {
		t.Fatalf("RevokePin failed: %v", err)
	}
	if revoked.State != impl.PinRevoked {
		t.Fatalf("revoked ticket = %+v, want the revoked state", revoked)
	}
	if _, err := p.VerifyPin("req-1"); !errors.Is(err, impl.ErrPinRevoked) {
		t.Fatalf("verify revoked error = %v, want ErrPinRevoked", err)
	}
	if _, err := p.RedeemPin("req-1"); !errors.Is(err, impl.ErrPinRevoked) {
		t.Fatalf("redeem revoked error = %v, want ErrPinRevoked", err)
	}
	issueTestPin(t, p, "req-2", "acme", "api.example")
	if _, err := p.RedeemPin("req-2"); err != nil {
		t.Fatalf("RedeemPin(req-2) failed: %v", err)
	}
	if _, err := p.RevokePin("req-2"); !errors.Is(err, impl.ErrPinConsumed) {
		t.Fatalf("revoke consumed error = %v, want ErrPinConsumed", err)
	}
}

func TestPinStaleAfterHostDrop(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	registerTestTenant(t, p, "acme", impl.FamilyV4)
	resolveTestHost(t, p, "api.example", v4("203.0.113.10"))
	issueTestPin(t, p, "req-1", "acme", "api.example")
	if err := p.DropHost("api.example"); err != nil {
		t.Fatalf("DropHost failed: %v", err)
	}
	if _, err := p.VerifyPin("req-1"); !errors.Is(err, impl.ErrPinStale) {
		t.Fatalf("pin after drop error = %v, want ErrPinStale", err)
	}
	if _, err := p.RedeemPin("req-1"); !errors.Is(err, impl.ErrPinStale) {
		t.Fatalf("redemption after drop error = %v, want ErrPinStale", err)
	}
	renewed := resolveTestHost(t, p, "api.example", v4("198.51.100.7"))
	if renewed.Generation != 2 {
		t.Fatalf("re-resolved host = %+v, want generation two", renewed)
	}
	if _, err := p.RedeemPin("req-1"); !errors.Is(err, impl.ErrPinStale) {
		t.Fatalf("old pin after re-resolve error = %v, want ErrPinStale", err)
	}
	issueTestPin(t, p, "req-2", "acme", "api.example")
	permit, err := p.RedeemPin("req-2")
	if err != nil || permit.Address != "198.51.100.7" {
		t.Fatalf("fresh redemption = %+v/%v, want the new address", permit, err)
	}
}

func TestResolveRejectsInvalidAddresses(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	if _, err := p.ResolveHost("api.example", []impl.ResolvedAddress{{IP: "not-an-ip", Family: impl.FamilyV4}}); !errors.Is(err, impl.ErrAddressInvalid) {
		t.Fatalf("malformed address error = %v, want ErrAddressInvalid", err)
	}
	if _, err := p.ResolveHost("api.example", []impl.ResolvedAddress{{IP: "203.0.113.5", Family: impl.FamilyV6}}); !errors.Is(err, impl.ErrAddressInvalid) {
		t.Fatalf("family mismatch error = %v, want ErrAddressInvalid", err)
	}
	if _, err := p.ResolveHost("api.example", []impl.ResolvedAddress{{IP: "203.0.113.5", Family: "v5"}}); !errors.Is(err, impl.ErrFamilyUnknown) {
		t.Fatalf("unknown address family error = %v, want ErrFamilyUnknown", err)
	}
	if _, err := p.ResolveHost("api.example", []impl.ResolvedAddress{v4("203.0.113.5"), v4("203.0.113.5")}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("duplicate address error = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.ResolveHost("api.example", nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty address list error = %v, want ErrInvalidArgument", err)
	}
	small := testResolverBounds()
	small.MaxAddressesPerHost = 2
	q := impl.NewResolutionPinner(small)
	if _, err := q.ResolveHost("bulk.example", []impl.ResolvedAddress{v4("203.0.113.1"), v4("203.0.113.2"), v4("203.0.113.3")}); !errors.Is(err, impl.ErrAddressCap) {
		t.Fatalf("over address cap error = %v, want ErrAddressCap", err)
	}
	if count := q.HostCount(); count != 0 {
		t.Fatalf("HostCount = %d, want 0 after rejected resolutions", count)
	}
	if _, ok := p.HostAt("api.example"); ok {
		t.Fatal("HostAt reports a host that was never resolved")
	}
}

func TestRefreshAndDropRejectUnknownHost(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	if _, err := p.RefreshHost("ghost", []impl.ResolvedAddress{v4("203.0.113.10")}); !errors.Is(err, impl.ErrHostUnknown) {
		t.Fatalf("refresh unknown host error = %v, want ErrHostUnknown", err)
	}
	if err := p.DropHost("ghost"); !errors.Is(err, impl.ErrHostUnknown) {
		t.Fatalf("drop unknown host error = %v, want ErrHostUnknown", err)
	}
	if _, err := p.AddressesOf("ghost"); !errors.Is(err, impl.ErrHostUnknown) {
		t.Fatalf("addresses of unknown host error = %v, want ErrHostUnknown", err)
	}
	if _, err := p.CurrentGeneration("ghost"); !errors.Is(err, impl.ErrHostUnknown) {
		t.Fatalf("generation of unknown host error = %v, want ErrHostUnknown", err)
	}
	if _, ok := p.HostAt("ghost"); ok {
		t.Fatal("HostAt reports an unknown host")
	}
}

func TestTenantAndHostCapsEnforced(t *testing.T) {
	tenantBounds := testResolverBounds()
	tenantBounds.MaxTenants = 2
	p := impl.NewResolutionPinner(tenantBounds)
	registerTestTenant(t, p, "one", impl.FamilyV4)
	registerTestTenant(t, p, "two", impl.FamilyV4)
	if _, err := p.RegisterTenant("three", []string{impl.FamilyV4}); !errors.Is(err, impl.ErrTenantCap) {
		t.Fatalf("over tenant cap error = %v, want ErrTenantCap", err)
	}

	hostBounds := testResolverBounds()
	hostBounds.MaxHosts = 2
	q := impl.NewResolutionPinner(hostBounds)
	resolveTestHost(t, q, "one.example", v4("203.0.113.1"))
	resolveTestHost(t, q, "two.example", v4("203.0.113.2"))
	if _, err := q.ResolveHost("three.example", []impl.ResolvedAddress{v4("203.0.113.3")}); !errors.Is(err, impl.ErrHostCap) {
		t.Fatalf("over host cap error = %v, want ErrHostCap", err)
	}
	if err := q.DropHost("one.example"); err != nil {
		t.Fatalf("DropHost failed: %v", err)
	}
	resolveTestHost(t, q, "three.example", v4("203.0.113.3"))
	if count := q.HostCount(); count != 2 {
		t.Fatalf("HostCount = %d, want 2", count)
	}
}

func TestPinCapReleasedByRevoke(t *testing.T) {
	bounds := testResolverBounds()
	bounds.MaxPins = 2
	p := impl.NewResolutionPinner(bounds)
	registerTestTenant(t, p, "acme", impl.FamilyV4)
	resolveTestHost(t, p, "api.example", v4("203.0.113.10"))
	issueTestPin(t, p, "req-1", "acme", "api.example")
	issueTestPin(t, p, "req-2", "acme", "api.example")
	if _, err := p.IssuePin("req-3", "acme", "api.example"); !errors.Is(err, impl.ErrPinCap) {
		t.Fatalf("over pin cap error = %v, want ErrPinCap", err)
	}
	if _, err := p.RevokePin("req-1"); err != nil {
		t.Fatalf("RevokePin failed: %v", err)
	}
	issueTestPin(t, p, "req-3", "acme", "api.example")
	if count := p.PinCount(); count != 2 {
		t.Fatalf("PinCount = %d, want 2 active tickets", count)
	}
	if _, err := p.RedeemPin("req-2"); err != nil {
		t.Fatalf("RedeemPin(req-2) failed: %v", err)
	}
	issueTestPin(t, p, "req-4", "acme", "api.example")
	if count := p.PinCount(); count != 2 {
		t.Fatalf("PinCount = %d, want 2 after consuming and reissuing", count)
	}
}

func TestUpdateFamilyPolicyAffectsPins(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	registerTestTenant(t, p, "acme", impl.FamilyV4, impl.FamilyV6)
	resolveTestHost(t, p, "api.example", v4("203.0.113.10"), v6("2001:db8::1"))
	first := issueTestPin(t, p, "req-1", "acme", "api.example")
	if first.Family != impl.FamilyV4 || first.Address != "203.0.113.10" {
		t.Fatalf("first ticket = %+v, want the v4 address", first)
	}
	if _, err := p.UpdateFamilyPolicy("acme", []string{impl.FamilyV6}); err != nil {
		t.Fatalf("UpdateFamilyPolicy failed: %v", err)
	}
	if _, err := p.VerifyPin("req-1"); !errors.Is(err, impl.ErrFamilyDenied) {
		t.Fatalf("old pin after policy update error = %v, want ErrFamilyDenied", err)
	}
	second := issueTestPin(t, p, "req-2", "acme", "api.example")
	if second.Family != impl.FamilyV6 || second.Address != "2001:db8::1" {
		t.Fatalf("second ticket = %+v, want the v6 address", second)
	}
	permit, err := p.RedeemPin("req-2")
	if err != nil || permit.Family != impl.FamilyV6 {
		t.Fatalf("v6 redemption = %+v/%v, want a v6 permit", permit, err)
	}
	if _, err := p.UpdateFamilyPolicy("acme", nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty policy update error = %v, want ErrInvalidArgument", err)
	}
	tenant, ok := p.TenantAt("acme")
	if !ok || len(tenant.Allowed) != 1 || tenant.Allowed[0] != impl.FamilyV6 {
		t.Fatalf("tenant after rejected update = %+v/%v, want v6 only", tenant, ok)
	}
}

func TestExportPinsRestoresGenerationsAndTickets(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	registerTestTenant(t, p, "acme", impl.FamilyV4)
	resolveTestHost(t, p, "api.example", v4("203.0.113.10"))
	issueTestPin(t, p, "req-1", "acme", "api.example")
	if _, err := p.RefreshHost("api.example", []impl.ResolvedAddress{v4("198.51.100.9")}); err != nil {
		t.Fatalf("RefreshHost failed: %v", err)
	}
	issueTestPin(t, p, "req-2", "acme", "api.example")
	data, err := p.ExportPins()
	if err != nil {
		t.Fatalf("ExportPins failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportPins returned an empty journal")
	}
	restored := impl.NewResolutionPinner(testResolverBounds())
	if err := restored.LoadPins(data); err != nil {
		t.Fatalf("LoadPins failed: %v", err)
	}
	if generation, err := restored.CurrentGeneration("api.example"); err != nil || generation != 2 {
		t.Fatalf("restored generation = %d/%v, want 2", generation, err)
	}
	if ticket, ok := restored.PinAt("req-1"); !ok || ticket.Generation != 1 || ticket.State != impl.PinActive || ticket.Address != "203.0.113.10" {
		t.Fatalf("restored first ticket = %+v/%v, want the generation one pin", ticket, ok)
	}
	if ticket, ok := restored.PinAt("req-2"); !ok || ticket.Generation != 2 || ticket.Address != "198.51.100.9" {
		t.Fatalf("restored second ticket = %+v/%v, want the generation two pin", ticket, ok)
	}
	if tenant, ok := restored.TenantAt("acme"); !ok || len(tenant.Allowed) != 1 || tenant.Allowed[0] != impl.FamilyV4 {
		t.Fatalf("restored tenant = %+v/%v, want the v4 policy", tenant, ok)
	}
	permit, err := restored.RedeemPin("req-1")
	if err != nil || permit.Address != "203.0.113.10" || permit.Generation != 1 {
		t.Fatalf("restored redemption = %+v/%v, want the pinned generation one address", permit, err)
	}
	if count := restored.HostCount(); count != 1 {
		t.Fatalf("restored HostCount = %d, want 1", count)
	}
	if count := restored.TenantCount(); count != 1 {
		t.Fatalf("restored TenantCount = %d, want 1", count)
	}
}

func TestLoadPinsRejectsMalformed(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	registerTestTenant(t, p, "acme", impl.FamilyV4)
	resolveTestHost(t, p, "api.example", v4("203.0.113.10"))
	issueTestPin(t, p, "req-1", "acme", "api.example")
	data, err := p.ExportPins()
	if err != nil {
		t.Fatalf("ExportPins failed: %v", err)
	}
	if err := p.LoadPins(nil); !errors.Is(err, impl.ErrBadPins) {
		t.Fatalf("nil pins error = %v, want ErrBadPins", err)
	}
	if err := p.LoadPins(data[:len(data)/2]); !errors.Is(err, impl.ErrBadPins) {
		t.Fatalf("truncated pins error = %v, want ErrBadPins", err)
	}
	if err := p.LoadPins([]byte("{not-pins")); !errors.Is(err, impl.ErrBadPins) {
		t.Fatalf("garbage pins error = %v, want ErrBadPins", err)
	}
	if err := p.LoadPins([]byte("{}")); !errors.Is(err, impl.ErrBadPins) {
		t.Fatalf("empty object pins error = %v, want ErrBadPins", err)
	}
	if generation, err := p.CurrentGeneration("api.example"); err != nil || generation != 1 {
		t.Fatalf("generation after rejected loads = %d/%v, want 1", generation, err)
	}
	if ticket, ok := p.PinAt("req-1"); !ok || ticket.State != impl.PinActive {
		t.Fatalf("ticket after rejected loads = %+v/%v, want the active ticket", ticket, ok)
	}
	if _, ok := p.HostAt("api.example"); !ok {
		t.Fatal("host disappeared after rejected loads")
	}
}

func TestConcurrentDistinctPinsRedeemed(t *testing.T) {
	p := impl.NewResolutionPinner(testResolverBounds())
	registerTestTenant(t, p, "acme", impl.FamilyV4)
	const workers = 8
	addrs := make([]string, workers)
	for i := 0; i < workers; i++ {
		host := fmt.Sprintf("host-%02d.example", i)
		addrs[i] = fmt.Sprintf("203.0.113.%d", 10+i)
		resolveTestHost(t, p, host, v4(addrs[i]))
		issueTestPin(t, p, fmt.Sprintf("req-%02d", i), "acme", host)
	}
	var wg sync.WaitGroup
	permits := make([]impl.FetchPermit, workers)
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			permits[i], errs[i] = p.RedeemPin(fmt.Sprintf("req-%02d", i))
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("redemption %d failed: %v", i, errs[i])
		}
		if permits[i].Address != addrs[i] || !permits[i].Pinned {
			t.Fatalf("permit %d = %+v, want the pinned address %q", i, permits[i], addrs[i])
		}
		if ticket, ok := p.PinAt(fmt.Sprintf("req-%02d", i)); !ok || ticket.State != impl.PinConsumed {
			t.Fatalf("ticket %d = %+v/%v, want consumed", i, ticket, ok)
		}
	}
	if stats := p.Stats(); stats.Redeemed != workers {
		t.Fatalf("stats = %+v, want %d redemptions", stats, workers)
	}
}

package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-webauthn-enterprise-attestation"
)

func testAttestationConfig() impl.Config {
	return impl.Config{
		MaxRPs:         4,
		MaxVendors:     4,
		MaxCredentials: 8,
		MaxSessions:    4,
		MaxScan:        32,
	}
}

func newAttestation(t *testing.T) *impl.WebAuthnAttestation {
	t.Helper()
	return impl.NewWebAuthnAttestation(testAttestationConfig())
}

func mustRegisterRP(t *testing.T, registry *impl.WebAuthnAttestation, rpid, origin string, enterprise bool) impl.RPView {
	t.Helper()
	view, err := registry.RegisterRP(impl.RPSpec{RPID: rpid, Origin: origin, EnterprisePolicy: enterprise})
	if err != nil {
		t.Fatalf("RegisterRP(%s): %v", rpid, err)
	}
	return view
}

func mustTrustVendor(t *testing.T, registry *impl.WebAuthnAttestation, vendorID, certID string) impl.VendorView {
	t.Helper()
	view, err := registry.TrustVendor(vendorID, certID)
	if err != nil {
		t.Fatalf("TrustVendor(%s): %v", vendorID, err)
	}
	return view
}

func mustBegin(t *testing.T, registry *impl.WebAuthnAttestation, user, rpid string) impl.BeginReceipt {
	t.Helper()
	receipt, err := registry.BeginRegistration(user, rpid)
	if err != nil {
		t.Fatalf("BeginRegistration(%s, %s): %v", user, rpid, err)
	}
	return receipt
}

func mustComplete(t *testing.T, registry *impl.WebAuthnAttestation, sessionID, vendorID string) impl.CompleteReceipt {
	t.Helper()
	receipt, err := registry.CompleteRegistration(sessionID, vendorID)
	if err != nil {
		t.Fatalf("CompleteRegistration(%s, %s): %v", sessionID, vendorID, err)
	}
	return receipt
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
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

func TestNewRegistryReportsEmptyState(t *testing.T) {
	registry := impl.NewWebAuthnAttestation(testAttestationConfig())
	if got := registry.Config(); got != testAttestationConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testAttestationConfig())
	}
	if got := registry.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := registry.RPCount(); got != 0 {
		t.Fatalf("RPCount() = %d, want 0", got)
	}
	if got := registry.RPs(); len(got) != 0 {
		t.Fatalf("RPs() = %v, want none", got)
	}
	if view, ok := registry.RP("rp1"); ok || view.RPID != "" {
		t.Fatalf("RP(rp1) = %+v/%v, want no relying party", view, ok)
	}
	if got := registry.VendorCount(); got != 0 {
		t.Fatalf("VendorCount() = %d, want 0", got)
	}
	if got := registry.Vendors(); len(got) != 0 {
		t.Fatalf("Vendors() = %v, want none", got)
	}
	if view, ok := registry.Vendor("v1"); ok || view.VendorID != "" {
		t.Fatalf("Vendor(v1) = %+v/%v, want no vendor", view, ok)
	}
	if view, ok := registry.Policy("rp1"); ok || view.RPID != "" {
		t.Fatalf("Policy(rp1) = %+v/%v, want no policy", view, ok)
	}
	if got := registry.SessionCount(); got != 0 {
		t.Fatalf("SessionCount() = %d, want 0", got)
	}
	if got := registry.Sessions(); len(got) != 0 {
		t.Fatalf("Sessions() = %v, want none", got)
	}
	if view, ok := registry.Session("s1"); ok || view.SessionID != "" {
		t.Fatalf("Session(s1) = %+v/%v, want no session", view, ok)
	}
	if got := registry.CredentialCount(); got != 0 {
		t.Fatalf("CredentialCount() = %d, want 0", got)
	}
	if got := registry.Credentials("alice"); len(got) != 0 {
		t.Fatalf("Credentials(alice) = %v, want none", got)
	}
	if view, ok := registry.Credential("c1"); ok || view.CredentialID != "" {
		t.Fatalf("Credential(c1) = %+v/%v, want no credential", view, ok)
	}
	if got := registry.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := registry.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := registry.LastBegin(); got != (impl.BeginReceipt{}) {
		t.Fatalf("LastBegin() = %+v, want zero", got)
	}
	if got := registry.LastComplete(); got != (impl.CompleteReceipt{}) {
		t.Fatalf("LastComplete() = %+v, want zero", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate() on an empty registry: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	registry := newAttestation(t)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	mustTrustVendor(t, registry, "v1", "cert-v1")
	original := registry.Config()
	for _, cfg := range []impl.Config{
		{},
		{MaxRPs: 0, MaxVendors: 1, MaxCredentials: 1, MaxSessions: 1, MaxScan: 1},
		{MaxRPs: 1, MaxVendors: 0, MaxCredentials: 1, MaxSessions: 1, MaxScan: 1},
		{MaxRPs: 1, MaxVendors: 1, MaxCredentials: 0, MaxSessions: 1, MaxScan: 1},
		{MaxRPs: 1, MaxVendors: 1, MaxCredentials: 1, MaxSessions: 0, MaxScan: 1},
		{MaxRPs: 1, MaxVendors: 1, MaxCredentials: 1, MaxSessions: 1, MaxScan: 0},
	} {
		if err := registry.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	if got := registry.Config(); got != original {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, original)
	}
	belowRP := original
	belowRP.MaxRPs = 0
	if err := registry.Configure(belowRP); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no relying parties left = %v, want ErrConfig", err)
	}
	wider := impl.Config{
		MaxRPs:         6,
		MaxVendors:     6,
		MaxCredentials: 16,
		MaxSessions:    8,
		MaxScan:        48,
	}
	if err := registry.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if got := registry.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	mustRegisterRP(t, registry, "rp2", "https://portal.example.com", false)
	mustTrustVendor(t, registry, "v2", "cert-v2")
	if got := registry.RPCount(); got != 2 {
		t.Fatalf("RPCount() = %d, want 2", got)
	}
	if got := registry.VendorCount(); got != 2 {
		t.Fatalf("VendorCount() = %d, want 2", got)
	}
	stats := registry.Stats()
	if stats.RPsRegistered != 2 || stats.VendorsTrusted != 2 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want two relying parties, two vendors and seven rejections", stats)
	}
	if got := registry.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterRPVendorsAndPolicyViews(t *testing.T) {
	registry := newAttestation(t)
	first := mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	if first != (impl.RPView{
		RPID: "rp1", Origin: "https://login.example.com", Enterprise: true, Credentials: 0, Revision: 1,
	}) {
		t.Fatalf("RegisterRP(rp1) = %+v, want an enterprise relying party at revision 1", first)
	}
	mustRegisterRP(t, registry, "rp2", "https://portal.example.com", false)
	wantStrings(t, "RPs()", registry.RPs(), []string{"rp1", "rp2"})
	if got := registry.RPCount(); got != 2 {
		t.Fatalf("RPCount() = %d, want 2", got)
	}
	if view, ok := registry.RP("rp1"); !ok || !view.Enterprise || view.Origin != "https://login.example.com" {
		t.Fatalf("RP(rp1) = %+v/%v, want the enterprise relying party", view, ok)
	}
	vendor := mustTrustVendor(t, registry, "v1", "cert-v1")
	if vendor != (impl.VendorView{VendorID: "v1", CertID: "cert-v1", Trusted: true, Credentials: 0, Revision: 3}) {
		t.Fatalf("TrustVendor(v1) = %+v, want the first vendor at revision 3", vendor)
	}
	mustTrustVendor(t, registry, "v2", "cert-v2")
	wantStrings(t, "Vendors()", registry.Vendors(), []string{"v1", "v2"})
	if view, ok := registry.Vendor("v1"); !ok || view.CertID != "cert-v1" || !view.Trusted {
		t.Fatalf("Vendor(v1) = %+v/%v, want the trusted vendor", view, ok)
	}
	if view, ok := registry.Policy("rp1"); !ok || view != (impl.PolicyView{
		RPID: "rp1", AllowEnterprise: true, Vendors: 2, Revision: 1,
	}) {
		t.Fatalf("Policy(rp1) = %+v/%v, want the seeded enterprise policy", view, ok)
	}
	updated, err := registry.SetEnterprisePolicy("rp1", false)
	if err != nil {
		t.Fatalf("SetEnterprisePolicy(rp1, false): %v", err)
	}
	if updated != (impl.PolicyView{RPID: "rp1", AllowEnterprise: false, Vendors: 2, Revision: 5}) {
		t.Fatalf("SetEnterprisePolicy(rp1, false) = %+v, want the policy withdrawn at revision 5", updated)
	}
	restored, err := registry.SetEnterprisePolicy("rp1", true)
	if err != nil {
		t.Fatalf("SetEnterprisePolicy(rp1, true): %v", err)
	}
	if !restored.AllowEnterprise || restored.Revision != 6 {
		t.Fatalf("SetEnterprisePolicy(rp1, true) = %+v, want the policy restored at revision 6", restored)
	}
	if err := registry.UntrustVendor("v2"); err != nil {
		t.Fatalf("UntrustVendor(v2): %v", err)
	}
	wantStrings(t, "Vendors() after the untrust", registry.Vendors(), []string{"v1"})
	if view, ok := registry.Vendor("v2"); ok || view.VendorID != "" {
		t.Fatalf("Vendor(v2) = %+v/%v, want it gone", view, ok)
	}
	if view, ok := registry.Policy("rp1"); !ok || view.Vendors != 1 {
		t.Fatalf("Policy(rp1) = %+v/%v, want one trusted vendor", view, ok)
	}
	stats := registry.Stats()
	if stats.RPsRegistered != 2 || stats.VendorsTrusted != 2 || stats.VendorsUntrusted != 1 || stats.PoliciesUpdated != 2 {
		t.Fatalf("Stats() = %+v, want two relying parties, two vendors and two policy updates", stats)
	}
	if got := registry.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginRegistrationCreatesSession(t *testing.T) {
	registry := newAttestation(t)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	first := mustBegin(t, registry, "alice", "rp1")
	if first.SessionID == "" || first.User != "alice" || first.RPID != "rp1" {
		t.Fatalf("BeginRegistration(alice) = %+v, want a session for alice", first)
	}
	if first.Generation != 2 || first.Revision != 2 {
		t.Fatalf("BeginRegistration(alice) = %+v, want generation 2", first)
	}
	second := mustBegin(t, registry, "bob", "rp1")
	if second.SessionID == first.SessionID {
		t.Fatalf("BeginRegistration(bob) reused session %q", second.SessionID)
	}
	if view, ok := registry.Session(first.SessionID); !ok || view != (impl.SessionView{
		SessionID: first.SessionID, User: "alice", RPID: "rp1", State: "pending", Revision: 2,
	}) {
		t.Fatalf("Session(alice) = %+v/%v, want a pending session at revision 2", view, ok)
	}
	sessions := registry.Sessions()
	if len(sessions) != 2 || !slices.Contains(sessions, first.SessionID) || !slices.Contains(sessions, second.SessionID) {
		t.Fatalf("Sessions() = %v, want both sessions", sessions)
	}
	if got := registry.SessionCount(); got != 2 {
		t.Fatalf("SessionCount() = %d, want 2", got)
	}
	if got := registry.LastBegin(); got.User != "bob" || got.SessionID != second.SessionID {
		t.Fatalf("LastBegin() = %+v, want the bob session", got)
	}
	stats := registry.Stats()
	if stats.Begins != 2 || stats.Rejected != 0 || stats.Sessions != 2 {
		t.Fatalf("Stats() = %+v, want two pending sessions", stats)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompleteEnterpriseRegistration(t *testing.T) {
	registry := newAttestation(t)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	mustTrustVendor(t, registry, "v1", "cert-v1")
	session := mustBegin(t, registry, "alice", "rp1")
	receipt := mustComplete(t, registry, session.SessionID, "v1")
	if receipt.CredentialID == "" || receipt.User != "alice" || receipt.RPID != "rp1" {
		t.Fatalf("CompleteRegistration(alice) = %+v, want a credential for alice", receipt)
	}
	if receipt.AttestationType != "enterprise" || receipt.Vendor != "v1" {
		t.Fatalf("CompleteRegistration(alice) = %+v, want enterprise attestation from v1", receipt)
	}
	if receipt.Generation != 4 || receipt.Revision != 4 {
		t.Fatalf("CompleteRegistration(alice) = %+v, want generation 4", receipt)
	}
	if view, ok := registry.Credential(receipt.CredentialID); !ok || view != (impl.CredentialView{
		CredentialID: receipt.CredentialID, User: "alice", RPID: "rp1", AttestationType: "enterprise", Vendor: "v1", Revision: 4,
	}) {
		t.Fatalf("Credential(%s) = %+v/%v, want the enterprise credential", receipt.CredentialID, view, ok)
	}
	if view, ok := registry.Session(session.SessionID); !ok || view.State != "completed" {
		t.Fatalf("Session(alice) = %+v/%v, want the session completed", view, ok)
	}
	wantStrings(t, "Credentials(alice)", registry.Credentials("alice"), []string{receipt.CredentialID})
	if got := registry.CredentialCount(); got != 1 {
		t.Fatalf("CredentialCount() = %d, want 1", got)
	}
	if got := registry.Summary(); got != (impl.Summary{
		RPs: 1, Vendors: 1, Credentials: 1, Sessions: 1, EnterpriseCredentials: 1, Policies: 1, Revision: 4,
	}) {
		t.Fatalf("Summary() = %+v, want one enterprise credential", got)
	}
	if got := registry.LastComplete(); got.CredentialID != receipt.CredentialID {
		t.Fatalf("LastComplete() = %+v, want the accepted completion", got)
	}
	stats := registry.Stats()
	if stats.RPsRegistered != 1 || stats.VendorsTrusted != 1 || stats.Begins != 1 || stats.Completes != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one completed registration", stats)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompleteFallsBackWithoutVendor(t *testing.T) {
	registry := newAttestation(t)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	mustTrustVendor(t, registry, "v1", "cert-v1")
	session := mustBegin(t, registry, "bob", "rp1")
	receipt, err := registry.CompleteRegistration(session.SessionID, "")
	if err != nil {
		t.Fatalf("CompleteRegistration(bob, no vendor): %v", err)
	}
	if receipt.AttestationType != "none" || receipt.Vendor != "" {
		t.Fatalf("CompleteRegistration(bob, no vendor) = %+v, want an anonymous fallback", receipt)
	}
	if view, ok := registry.Credential(receipt.CredentialID); !ok || view.AttestationType != "none" || view.Vendor != "" {
		t.Fatalf("Credential(bob) = %+v/%v, want no attestation", view, ok)
	}
	if got := registry.Summary(); got.EnterpriseCredentials != 0 || got.Credentials != 1 {
		t.Fatalf("Summary() = %+v, want one non-enterprise credential", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecheckAfterVendorUntrusted(t *testing.T) {
	registry := newAttestation(t)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	mustTrustVendor(t, registry, "v1", "cert-v1")
	session := mustBegin(t, registry, "alice", "rp1")
	receipt := mustComplete(t, registry, session.SessionID, "v1")
	if err := registry.UntrustVendor("v1"); err != nil {
		t.Fatalf("UntrustVendor(v1): %v", err)
	}
	report, err := registry.RecheckAttestation(receipt.CredentialID)
	if err != nil {
		t.Fatalf("RecheckAttestation: %v", err)
	}
	checkScan(t, report.Checked, registry.Config().MaxScan)
	report.Checked = 0
	if report != (impl.AttestationReport{
		CredentialID: receipt.CredentialID, RPID: "rp1", AttestationType: "none", Enterprise: false, Vendors: 0, Revision: 6,
	}) {
		t.Fatalf("RecheckAttestation = %+v, want the credential downgraded at revision 6", report)
	}
	if view, ok := registry.Credential(receipt.CredentialID); !ok || view.AttestationType != "none" || view.Vendor != "" {
		t.Fatalf("Credential after the recheck = %+v/%v, want it downgraded", view, ok)
	}
	if got := registry.Stats().Rechecks; got != 1 {
		t.Fatalf("Stats().Rechecks = %d, want 1", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortRegistrationFreesSession(t *testing.T) {
	registry := newAttestation(t)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	session := mustBegin(t, registry, "alice", "rp1")
	if err := registry.AbortRegistration(session.SessionID); err != nil {
		t.Fatalf("AbortRegistration(alice): %v", err)
	}
	if view, ok := registry.Session(session.SessionID); !ok || view.State != "aborted" {
		t.Fatalf("Session(alice) = %+v/%v, want the session aborted", view, ok)
	}
	next := mustBegin(t, registry, "bob", "rp1")
	if next.SessionID == "" || next.SessionID == session.SessionID {
		t.Fatalf("BeginRegistration(bob) = %+v, want a fresh session", next)
	}
	if got := registry.SessionCount(); got != 2 {
		t.Fatalf("SessionCount() = %d, want 2 retained sessions", got)
	}
	stats := registry.Stats()
	if stats.Aborts != 1 || stats.Begins != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one abort over two starts", stats)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownRPAndVendor(t *testing.T) {
	registry := newAttestation(t)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	session := mustBegin(t, registry, "alice", "rp1")
	if _, err := registry.BeginRegistration("bob", "ghost"); !errors.Is(err, impl.ErrUnknownRP) {
		t.Fatalf("BeginRegistration for an unknown relying party = %v, want ErrUnknownRP", err)
	}
	if _, err := registry.CompleteRegistration(session.SessionID, "v1"); !errors.Is(err, impl.ErrVendorUntrusted) {
		t.Fatalf("CompleteRegistration with an untrusted vendor = %v, want ErrVendorUntrusted", err)
	}
	if _, err := registry.CompleteRegistration("ghost-session", ""); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("CompleteRegistration of an unknown session = %v, want ErrUnknownSession", err)
	}
	if err := registry.AbortRegistration("ghost-session"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("AbortRegistration of an unknown session = %v, want ErrUnknownSession", err)
	}
	mustTrustVendor(t, registry, "v1", "cert-v1")
	second := mustBegin(t, registry, "bob", "rp1")
	if _, err := registry.CompleteRegistration(second.SessionID, "v9"); !errors.Is(err, impl.ErrVendorUntrusted) {
		t.Fatalf("CompleteRegistration with an unknown vendor = %v, want ErrVendorUntrusted", err)
	}
	if _, err := registry.RecheckAttestation("ghost-credential"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("RecheckAttestation of an unknown credential = %v, want ErrUnknownCredential", err)
	}
	if got := registry.CredentialCount(); got != 0 {
		t.Fatalf("CredentialCount() = %d, want no credential from rejected completions", got)
	}
	if got := registry.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateRPAndVendor(t *testing.T) {
	registry := newAttestation(t)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	if _, err := registry.RegisterRP(impl.RPSpec{RPID: "rp1", Origin: "https://other.example.com"}); !errors.Is(err, impl.ErrDuplicateRP) {
		t.Fatalf("repeated RegisterRP = %v, want ErrDuplicateRP", err)
	}
	if _, err := registry.RegisterRP(impl.RPSpec{RPID: "", Origin: "https://login.example.com"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterRP with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := registry.RegisterRP(impl.RPSpec{RPID: "rp2", Origin: ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterRP with an empty origin = %v, want ErrArgument", err)
	}
	mustTrustVendor(t, registry, "v1", "cert-v1")
	if _, err := registry.TrustVendor("v1", "cert-other"); !errors.Is(err, impl.ErrDuplicateVendor) {
		t.Fatalf("repeated TrustVendor = %v, want ErrDuplicateVendor", err)
	}
	if _, err := registry.TrustVendor("", "cert-v2"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("TrustVendor with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := registry.TrustVendor("v2", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("TrustVendor with an empty certificate = %v, want ErrArgument", err)
	}
	if err := registry.RemoveRP("ghost"); !errors.Is(err, impl.ErrUnknownRP) {
		t.Fatalf("RemoveRP of an unknown relying party = %v, want ErrUnknownRP", err)
	}
	if err := registry.UntrustVendor("ghost"); !errors.Is(err, impl.ErrUnknownVendor) {
		t.Fatalf("UntrustVendor of an unknown vendor = %v, want ErrUnknownVendor", err)
	}
	if got := registry.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := registry.RPCount(); got != 1 {
		t.Fatalf("RPCount() = %d, want the accepted relying party unchanged", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectReusedSessionAndBadArguments(t *testing.T) {
	registry := newAttestation(t)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	session := mustBegin(t, registry, "alice", "rp1")
	mustComplete(t, registry, session.SessionID, "")
	if _, err := registry.CompleteRegistration(session.SessionID, ""); !errors.Is(err, impl.ErrSessionUsed) {
		t.Fatalf("repeated CompleteRegistration = %v, want ErrSessionUsed", err)
	}
	if err := registry.AbortRegistration(session.SessionID); !errors.Is(err, impl.ErrSessionUsed) {
		t.Fatalf("AbortRegistration after completion = %v, want ErrSessionUsed", err)
	}
	if _, err := registry.BeginRegistration("", "rp1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginRegistration with an empty user = %v, want ErrArgument", err)
	}
	if _, err := registry.BeginRegistration("bob", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginRegistration with an empty relying party = %v, want ErrArgument", err)
	}
	if _, err := registry.SetEnterprisePolicy("ghost", true); !errors.Is(err, impl.ErrUnknownRP) {
		t.Fatalf("SetEnterprisePolicy for an unknown relying party = %v, want ErrUnknownRP", err)
	}
	if got := registry.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := registry.CredentialCount(); got != 1 {
		t.Fatalf("CredentialCount() = %d, want the accepted credential unchanged", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRPVendorAndCredentialQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxRPs:         2,
		MaxVendors:     2,
		MaxCredentials: 2,
		MaxSessions:    3,
		MaxScan:        32,
	}
	registry := impl.NewWebAuthnAttestation(cfg)
	mustRegisterRP(t, registry, "rp1", "https://one.example.com", true)
	mustRegisterRP(t, registry, "rp2", "https://two.example.com", false)
	if _, err := registry.RegisterRP(impl.RPSpec{RPID: "rp3", Origin: "https://three.example.com"}); !errors.Is(err, impl.ErrRPLimit) {
		t.Fatalf("RegisterRP past the capacity = %v, want ErrRPLimit", err)
	}
	mustTrustVendor(t, registry, "v1", "cert-v1")
	mustTrustVendor(t, registry, "v2", "cert-v2")
	if _, err := registry.TrustVendor("v3", "cert-v3"); !errors.Is(err, impl.ErrVendorLimit) {
		t.Fatalf("TrustVendor past the capacity = %v, want ErrVendorLimit", err)
	}
	first := mustBegin(t, registry, "alice", "rp1")
	mustComplete(t, registry, first.SessionID, "v1")
	second := mustBegin(t, registry, "bob", "rp1")
	mustComplete(t, registry, second.SessionID, "v1")
	third := mustBegin(t, registry, "carol", "rp1")
	if _, err := registry.CompleteRegistration(third.SessionID, "v1"); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("CompleteRegistration past the credential budget = %v, want ErrCredentialLimit", err)
	}
	tightCredentials := cfg
	tightCredentials.MaxCredentials = 1
	if err := registry.Configure(tightCredentials); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the credential count = %v, want ErrConfig", err)
	}
	tightRPs := cfg
	tightRPs.MaxRPs = 1
	if err := registry.Configure(tightRPs); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the relying party count = %v, want ErrConfig", err)
	}
	tightVendors := cfg
	tightVendors.MaxVendors = 1
	if err := registry.Configure(tightVendors); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the vendor count = %v, want ErrConfig", err)
	}
	wider := cfg
	wider.MaxCredentials = 4
	if err := registry.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	mustComplete(t, registry, third.SessionID, "v1")
	if got := registry.CredentialCount(); got != 3 {
		t.Fatalf("CredentialCount() = %d, want 3", got)
	}
	stats := registry.Stats()
	if stats.Rejected != 6 || stats.Completes != 3 || stats.Credentials != 3 {
		t.Fatalf("Stats() = %+v, want three credentials and six rejections", stats)
	}
	if got := registry.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want 10", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSessionBudgetAndEvictionReport(t *testing.T) {
	cfg := testAttestationConfig()
	cfg.MaxSessions = 2
	registry := impl.NewWebAuthnAttestation(cfg)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	first := mustBegin(t, registry, "alice", "rp1")
	mustBegin(t, registry, "bob", "rp1")
	if _, err := registry.BeginRegistration("carol", "rp1"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("BeginRegistration past the session budget = %v, want ErrSessionLimit", err)
	}
	report, err := registry.EvictSessions(1)
	if err != nil {
		t.Fatalf("EvictSessions(1): %v", err)
	}
	checkScan(t, report.Scanned, cfg.MaxScan)
	report.Scanned = 0
	if report != (impl.EvictReport{Evicted: 1, Remaining: 1, Revision: 4}) {
		t.Fatalf("EvictSessions(1) = %+v, want one eviction at revision 4", report)
	}
	if view, ok := registry.Session(first.SessionID); ok || view.SessionID != "" {
		t.Fatalf("Session(evicted) = %+v/%v, want it gone from the index", view, ok)
	}
	if got := registry.SessionCount(); got != 1 {
		t.Fatalf("SessionCount() = %d, want 1", got)
	}
	replacement := mustBegin(t, registry, "carol", "rp1")
	if replacement.SessionID == "" {
		t.Fatalf("BeginRegistration(carol) returned no session")
	}
	if _, err := registry.BeginRegistration("dave", "rp1"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("BeginRegistration past the refilled budget = %v, want ErrSessionLimit", err)
	}
	stats := registry.Stats()
	if stats.Evictions != 1 || stats.Rejected != 2 || stats.Begins != 3 || stats.Sessions != 2 {
		t.Fatalf("Stats() = %+v, want one eviction and two rejections", stats)
	}
	if got := registry.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsRegistry(t *testing.T) {
	source := newAttestation(t)
	mustRegisterRP(t, source, "rp1", "https://login.example.com", true)
	mustRegisterRP(t, source, "rp2", "https://portal.example.com", false)
	mustTrustVendor(t, source, "v1", "cert-v1")
	alice := mustBegin(t, source, "alice", "rp1")
	aliceReceipt := mustComplete(t, source, alice.SessionID, "v1")
	bob := mustBegin(t, source, "bob", "rp2")
	bobReceipt, err := source.CompleteRegistration(bob.SessionID, "")
	if err != nil {
		t.Fatalf("CompleteRegistration(bob, no vendor): %v", err)
	}
	carol := mustBegin(t, source, "carol", "rp2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewWebAuthnAttestation(impl.Config{
		MaxRPs:         8,
		MaxVendors:     8,
		MaxCredentials: 20,
		MaxSessions:    10,
		MaxScan:        48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testAttestationConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testAttestationConfig())
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after restore = %d, want 8", got)
	}
	wantStrings(t, "RPs() after restore", fresh.RPs(), []string{"rp1", "rp2"})
	wantStrings(t, "Vendors() after restore", fresh.Vendors(), []string{"v1"})
	if view, ok := fresh.Policy("rp1"); !ok || !view.AllowEnterprise {
		t.Fatalf("Policy(rp1) after restore = %+v/%v, want the enterprise policy", view, ok)
	}
	if view, ok := fresh.Credential(aliceReceipt.CredentialID); !ok || view.AttestationType != "enterprise" || view.Vendor != "v1" {
		t.Fatalf("Credential(alice) after restore = %+v/%v, want enterprise attestation", view, ok)
	}
	if view, ok := fresh.Credential(bobReceipt.CredentialID); !ok || view.AttestationType != "none" {
		t.Fatalf("Credential(bob) after restore = %+v/%v, want the anonymous fallback", view, ok)
	}
	if view, ok := fresh.Session(carol.SessionID); !ok || view.State != "pending" || view.User != "carol" {
		t.Fatalf("Session(carol) after restore = %+v/%v, want the pending session", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		RPs: 2, Vendors: 1, Credentials: 2, Sessions: 3, EnterpriseCredentials: 1, Policies: 2, Revision: 8,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	carolReceipt := mustComplete(t, fresh, carol.SessionID, "")
	if carolReceipt.AttestationType != "none" || carolReceipt.User != "carol" {
		t.Fatalf("CompleteRegistration(carol) after restore = %+v, want the anonymous fallback", carolReceipt)
	}
	dave := mustBegin(t, fresh, "dave", "rp1")
	daveReceipt := mustComplete(t, fresh, dave.SessionID, "v1")
	if daveReceipt.AttestationType != "enterprise" || daveReceipt.Vendor != "v1" {
		t.Fatalf("CompleteRegistration(dave) after restore = %+v, want enterprise attestation", daveReceipt)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-attestation-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.CredentialCount(); got != 4 {
			t.Fatalf("CredentialCount() after rejected payload %d = %d, want 4", i, got)
		}
		if view, ok := fresh.Session(dave.SessionID); !ok || view.State != "completed" {
			t.Fatalf("Session(dave) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentRegistrationsOnDistinctUsers(t *testing.T) {
	cfg := testAttestationConfig()
	cfg.MaxSessions = 6
	cfg.MaxCredentials = 6
	registry := impl.NewWebAuthnAttestation(cfg)
	mustRegisterRP(t, registry, "rp1", "https://login.example.com", true)
	mustTrustVendor(t, registry, "v1", "cert-v1")
	users := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(users))
	for _, user := range users {
		wg.Add(1)
		go func(user string) {
			defer wg.Done()
			session, err := registry.BeginRegistration(user, "rp1")
			if err != nil {
				failures <- err
				return
			}
			if _, err := registry.CompleteRegistration(session.SessionID, "v1"); err != nil {
				failures <- err
			}
		}(user)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("registration: %v", err)
	}
	if got := registry.CredentialCount(); got != len(users) {
		t.Fatalf("CredentialCount() = %d, want %d", got, len(users))
	}
	for _, user := range users {
		ids := registry.Credentials(user)
		if len(ids) != 1 {
			t.Fatalf("Credentials(%s) = %v, want exactly one", user, ids)
		}
		view, ok := registry.Credential(ids[0])
		if !ok || view.AttestationType != "enterprise" || view.Vendor != "v1" {
			t.Fatalf("Credential(%s) = %+v/%v, want enterprise attestation", user, view, ok)
		}
	}
	if got := registry.Summary(); got.EnterpriseCredentials != len(users) || got.Credentials != len(users) {
		t.Fatalf("Summary() = %+v, want one enterprise credential per user", got)
	}
	stats := registry.Stats()
	if stats.Begins != 6 || stats.Completes != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six completed registrations", stats)
	}
	if got := registry.Generation(); got != 14 {
		t.Fatalf("Generation() = %d, want 14", got)
	}
	if err := registry.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

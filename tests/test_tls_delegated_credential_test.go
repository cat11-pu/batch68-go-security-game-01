package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-auth-02"
)

func newDelegation() *impl.TlsDelegatedCredential {
	return impl.NewTlsDelegatedCredential(impl.DelegationPolicy{
		MaxValiditySeconds: 7 * 24 * 3600,
		MaxChainDepth:      3,
		MaxCredentialBytes: 1024,
	})
}

func testParent() impl.ParentCertificate {
	return impl.ParentCertificate{
		Fingerprint:        "fp-parent",
		PublicKeyAlgorithm: "rsa-pss-sha256",
		SigningAlgorithms:  []string{"rsa-pss-sha256", "ecdsa-p256-sha256"},
		KeyAlgorithms:      []string{"rsa-2048", "ecdsa-p256"},
	}
}

func validIssueRequest() impl.IssueRequest {
	return impl.IssueRequest{
		IssuerIdentity:             "cn=parent",
		DelegatedPublicKey:         "delegated-key-1",
		PublicKeyAlgorithm:         "ecdsa-p256",
		CertificateVerifyAlgorithm: "ecdsa-p256-sha256",
		Purpose:                    "tls-client",
		NotBefore:                  100,
		NotAfter:                   200,
		ParentFingerprint:          "fp-parent",
	}
}

func mustRegisterParent(t *testing.T, d *impl.TlsDelegatedCredential, parent impl.ParentCertificate) {
	t.Helper()
	if err := d.RegisterParent(parent); err != nil {
		t.Fatalf("RegisterParent(%q) failed: %v", parent.Fingerprint, err)
	}
}

func mustIssue(t *testing.T, d *impl.TlsDelegatedCredential, req impl.IssueRequest) impl.DelegatedCredential {
	t.Helper()
	cred, err := d.Issue(req)
	if err != nil {
		t.Fatalf("Issue for %q failed: %v", req.IssuerIdentity, err)
	}
	return cred
}

func mustPresent(t *testing.T, d *impl.TlsDelegatedCredential, connID string, cred impl.DelegatedCredential) impl.DelegationVerify {
	t.Helper()
	verify, err := d.Present(connID, cred)
	if err != nil {
		t.Fatalf("Present on %q failed: %v", connID, err)
	}
	return verify
}

func TestRegisterParentStoresAlgorithms(t *testing.T) {
	d := newDelegation()
	if err := d.RegisterParent(impl.ParentCertificate{Fingerprint: "", SigningAlgorithms: []string{"rsa"}, KeyAlgorithms: []string{"rsa-2048"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank fingerprint error = %v, want ErrInvalidRequest", err)
	}
	if err := d.RegisterParent(impl.ParentCertificate{Fingerprint: "fp-parent", SigningAlgorithms: nil, KeyAlgorithms: []string{"rsa-2048"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank signing algorithms error = %v, want ErrInvalidRequest", err)
	}
	parent := testParent()
	mustRegisterParent(t, d, parent)
	stored, err := d.Parent("fp-parent")
	if err != nil {
		t.Fatalf("Parent failed: %v", err)
	}
	if stored.Fingerprint != parent.Fingerprint || stored.PublicKeyAlgorithm != parent.PublicKeyAlgorithm {
		t.Fatalf("stored parent = %+v, want the registered parent", stored)
	}
	if len(stored.SigningAlgorithms) != 2 || len(stored.KeyAlgorithms) != 2 {
		t.Fatalf("stored algorithms = %v/%v, want both lists preserved", stored.SigningAlgorithms, stored.KeyAlgorithms)
	}
	if stats := d.Stats(); stats.Parents != 1 {
		t.Fatalf("parents = %d, want 1", stats.Parents)
	}
}

func TestDuplicateParentRejected(t *testing.T) {
	d := newDelegation()
	parent := testParent()
	mustRegisterParent(t, d, parent)
	if err := d.RegisterParent(parent); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate parent error = %v, want ErrInvalidRequest", err)
	}
	if stats := d.Stats(); stats.Parents != 1 {
		t.Fatalf("parents = %d, want 1", stats.Parents)
	}
}

func TestIssueUnknownParentRejected(t *testing.T) {
	d := newDelegation()
	req := validIssueRequest()
	req.ParentFingerprint = "fp-ghost"
	if _, err := d.Issue(req); !errors.Is(err, impl.ErrParentUnknown) {
		t.Fatalf("unknown parent error = %v, want ErrParentUnknown", err)
	}
}

func TestIssueRequiresAlgorithmSubset(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	req := validIssueRequest()
	req.CertificateVerifyAlgorithm = "ed25519"
	if _, err := d.Issue(req); !errors.Is(err, impl.ErrAlgorithmMismatch) {
		t.Fatalf("undeclared signing algorithm error = %v, want ErrAlgorithmMismatch", err)
	}
	req = validIssueRequest()
	req.PublicKeyAlgorithm = "rsa-1024"
	if _, err := d.Issue(req); !errors.Is(err, impl.ErrAlgorithmMismatch) {
		t.Fatalf("incompatible public key algorithm error = %v, want ErrAlgorithmMismatch", err)
	}
}

func TestIssueEnforcesValidityWindow(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	req := validIssueRequest()
	req.NotAfter = req.NotBefore
	if _, err := d.Issue(req); !errors.Is(err, impl.ErrValidityWindow) {
		t.Fatalf("empty validity window error = %v, want ErrValidityWindow", err)
	}
	req = validIssueRequest()
	req.NotAfter = req.NotBefore + 8*24*3600
	if _, err := d.Issue(req); !errors.Is(err, impl.ErrValidityWindow) {
		t.Fatalf("eight day validity window error = %v, want ErrValidityWindow", err)
	}
	req = validIssueRequest()
	req.NotAfter = req.NotBefore + 7*24*3600
	if _, err := d.Issue(req); err != nil {
		t.Fatalf("seven day validity window rejected: %v", err)
	}
}

func TestIssueRequiresPurpose(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	req := validIssueRequest()
	req.Purpose = "tls-server"
	if _, err := d.Issue(req); !errors.Is(err, impl.ErrPurposeMismatch) {
		t.Fatalf("server purpose error = %v, want ErrPurposeMismatch", err)
	}
	if stats := d.Stats(); stats.Issued != 0 {
		t.Fatalf("issued = %d, want 0 after a rejected purpose", stats.Issued)
	}
}

func TestIssueProducesSignedCredential(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	cred := mustIssue(t, d, validIssueRequest())
	if cred.CredentialID == "" || len(cred.Signature) == 0 {
		t.Fatalf("credential = %+v, want an identifier and a parent signature", cred)
	}
	if want := impl.SignCredential("fp-parent", cred); string(cred.Signature) != string(want) {
		t.Fatalf("signature = %q, want the parent signature over the credential", cred.Signature)
	}
	if stats := d.Stats(); stats.Issued != 1 {
		t.Fatalf("issued = %d, want 1", stats.Issued)
	}
	oversized := validIssueRequest()
	oversized.DelegatedPublicKey = string(make([]byte, 2048))
	if _, err := d.Issue(oversized); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("oversized credential error = %v, want ErrBudgetExceeded", err)
	}
}

func TestPresentUnknownParentRejected(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	cred := mustIssue(t, d, validIssueRequest())
	cred.ParentFingerprint = "fp-ghost"
	if _, err := d.Present("conn-1", cred); !errors.Is(err, impl.ErrParentUnknown) {
		t.Fatalf("present with unknown parent error = %v, want ErrParentUnknown", err)
	}
}

func TestPresentRejectsTamperedCredential(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	cred := mustIssue(t, d, validIssueRequest())
	cred.Purpose = "tls-server"
	if _, err := d.Present("conn-1", cred); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("tampered credential error = %v, want ErrSignatureInvalid", err)
	}
	if stats := d.Stats(); stats.Failed != 1 || stats.Presented != 0 {
		t.Fatalf("stats = %+v, want one failure and no accepted presentation", stats)
	}
}

func TestPresentTwiceRejected(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	cred := mustIssue(t, d, validIssueRequest())
	mustPresent(t, d, "conn-1", cred)
	if _, err := d.Present("conn-1", cred); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("second presentation error = %v, want ErrInvalidRequest", err)
	}
}

func TestVerifyRequiresPresentedCredential(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	if _, err := d.Verify("conn-1", "ecdsa-p256-sha256", 150); !errors.Is(err, impl.ErrCredentialMissing) {
		t.Fatalf("verify without presentation error = %v, want ErrCredentialMissing", err)
	}
}

func TestVerifyAcceptsMatchingCredential(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	cred := mustIssue(t, d, validIssueRequest())
	presented := mustPresent(t, d, "conn-1", cred)
	if presented.Stage != "presented" {
		t.Fatalf("present stage = %q, want presented", presented.Stage)
	}
	verified, err := d.Verify("conn-1", "ecdsa-p256-sha256", 150)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !verified.Verified || verified.Stage != "verified" || verified.Algorithm != "ecdsa-p256-sha256" {
		t.Fatalf("verify = %+v, want a verified credential bound to the declared algorithm", verified)
	}
	if stats := d.Stats(); stats.Presented != 1 || stats.Verified != 1 {
		t.Fatalf("stats = %+v, want one presentation and one verification", stats)
	}
}

func TestBindIdentityOnce(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	cred := mustIssue(t, d, validIssueRequest())
	mustPresent(t, d, "conn-1", cred)
	if _, err := d.Verify("conn-1", "ecdsa-p256-sha256", 150); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	identity, err := d.BindIdentity("conn-1", 150)
	if err != nil {
		t.Fatalf("BindIdentity failed: %v", err)
	}
	if identity.Subject != "delegated:"+cred.CredentialID || !identity.Delegated || identity.BoundAt != 150 {
		t.Fatalf("identity = %+v, want the delegated identity bound at 150", identity)
	}
	if _, err := d.BindIdentity("conn-1", 160); !errors.Is(err, impl.ErrIdentityBound) {
		t.Fatalf("second bind error = %v, want ErrIdentityBound", err)
	}
	again, err := d.Identity("conn-1")
	if err != nil || again.Subject != identity.Subject {
		t.Fatalf("Identity = %+v/%v, want the bound delegated identity", again, err)
	}
}

func TestResumeSessionRequiresFreshPresentation(t *testing.T) {
	d := newDelegation()
	mustRegisterParent(t, d, testParent())
	cred := mustIssue(t, d, validIssueRequest())
	resumed, err := d.ResumeSession("conn-resume", cred, "ecdsa-p256-sha256", 150)
	if err != nil {
		t.Fatalf("ResumeSession failed: %v", err)
	}
	if !resumed.Verified || resumed.ConnectionID != "conn-resume" {
		t.Fatalf("resume = %+v, want a freshly verified resumed session", resumed)
	}
	if _, err := d.Identity("conn-resume"); !errors.Is(err, impl.ErrCredentialMissing) {
		t.Fatalf("identity before bind error = %v, want ErrCredentialMissing", err)
	}
	if _, err := d.BindIdentity("conn-resume", 150); err != nil {
		t.Fatalf("BindIdentity after resume failed: %v", err)
	}
	if stats := d.Stats(); stats.Resumed != 1 || stats.Verified != 1 {
		t.Fatalf("stats = %+v, want one resumed and one verified session", stats)
	}
}

func TestStatsCounts(t *testing.T) {
	d := newDelegation()
	if stats := d.Stats(); stats.Parents != 0 || stats.Issued != 0 || stats.Failed != 0 {
		t.Fatalf("initial stats = %+v, want all zero", stats)
	}
	mustRegisterParent(t, d, testParent())
	first := validIssueRequest()
	mustIssue(t, d, first)
	second := validIssueRequest()
	second.IssuerIdentity = "cn=parent-second"
	second.DelegatedPublicKey = "delegated-key-2"
	mustIssue(t, d, second)
	third := validIssueRequest()
	third.DelegatedPublicKey = "delegated-key-3"
	mustPresent(t, d, "conn-1", mustIssue(t, d, third))
	if _, err := d.Verify("conn-1", "ecdsa-p256-sha256", 150); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if err := d.FailHandshake("conn-2", "algorithm mismatch"); err != nil {
		t.Fatalf("FailHandshake failed: %v", err)
	}
	if _, err := d.Identity("conn-2"); !errors.Is(err, impl.ErrCredentialMissing) {
		t.Fatalf("identity on failed handshake error = %v, want ErrCredentialMissing", err)
	}
	stats := d.Stats()
	if stats.Parents != 1 || stats.Issued != 3 || stats.Presented != 1 || stats.Verified != 1 || stats.Failed != 1 {
		t.Fatalf("stats = %+v, want one parent, three issued, one presented, one verified and one failed", stats)
	}
}

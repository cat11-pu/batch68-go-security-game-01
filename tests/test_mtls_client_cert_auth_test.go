package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-mtls-client-cert-auth"
)

func testCertConfig() impl.CertConfig {
	return impl.CertConfig{
		MaxCAs:          4,
		MaxCerts:        8,
		MaxCachedChains: 4,
		MaxChainDepth:   3,
		MaxComparisons:  3,
		CertTTL:         20,
	}
}

func registerTestCA(t *testing.T, a *impl.ClientCertAuthenticator, id string) impl.CAView {
	t.Helper()
	view, err := a.RegisterCA(id)
	if err != nil {
		t.Fatalf("RegisterCA(%q) failed: %v", id, err)
	}
	return view
}

func issueTestCert(t *testing.T, a *impl.ClientCertAuthenticator, cert impl.ClientCert) impl.CertView {
	t.Helper()
	view, err := a.IssueCert(cert)
	if err != nil {
		t.Fatalf("IssueCert(%q) failed: %v", cert.Serial, err)
	}
	return view
}

func TestConfigureAppliesCertBounds(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	next := impl.CertConfig{
		MaxCAs:          8,
		MaxCerts:        16,
		MaxCachedChains: 8,
		MaxChainDepth:   4,
		MaxComparisons:  5,
		CertTTL:         40,
	}
	if err := a.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := a.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
	for i := 0; i < 8; i++ {
		ca := fmt.Sprintf("ca-%02d", i)
		registerTestCA(t, a, ca)
		issueTestCert(t, a, impl.ClientCert{
			Serial:    fmt.Sprintf("cert-%02d", i),
			CA:        ca,
			SAN:       fmt.Sprintf("workload-%02d", i),
			IssuedAt:  0,
			ExpiresAt: 10,
			Chain:     []string{ca, "root"},
		})
		if _, err := a.Authenticate(fmt.Sprintf("cert-%02d", i), ca, fmt.Sprintf("workload-%02d", i), []string{ca, "root"}); err != nil {
			t.Fatalf("Authenticate(%d) failed: %v", i, err)
		}
	}
	if stats := a.Stats(); stats.CAs != 8 || stats.Succeeded != 8 {
		t.Fatalf("stats = %+v, want eight successful authentications", stats)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	cases := []impl.CertConfig{
		{MaxCAs: 0, MaxCerts: 4, MaxCachedChains: 4, MaxChainDepth: 3, MaxComparisons: 3, CertTTL: 20},
		{MaxCAs: 4, MaxCerts: 0, MaxCachedChains: 4, MaxChainDepth: 3, MaxComparisons: 3, CertTTL: 20},
		{MaxCAs: 4, MaxCerts: 4, MaxCachedChains: 0, MaxChainDepth: 3, MaxComparisons: 3, CertTTL: 20},
		{MaxCAs: 4, MaxCerts: 4, MaxCachedChains: 4, MaxChainDepth: 0, MaxComparisons: 3, CertTTL: 20},
		{MaxCAs: 4, MaxCerts: 4, MaxCachedChains: 4, MaxChainDepth: 3, MaxComparisons: 0, CertTTL: 20},
		{MaxCAs: 4, MaxCerts: 4, MaxCachedChains: 4, MaxChainDepth: 3, MaxComparisons: 3, CertTTL: 0},
	}
	for i, cfg := range cases {
		if err := a.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := a.Config(); got != testCertConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestRegisterCARejectsEmptyIdentifier(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	if _, err := a.RegisterCA(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty authority error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.IssueCert(impl.ClientCert{Serial: "cert-1", CA: "missing", SAN: "workload", ExpiresAt: 10, Chain: []string{"missing"}}); !errors.Is(err, impl.ErrCAUnknown) {
		t.Fatalf("unknown authority error = %v, want ErrCAUnknown", err)
	}
	if stats := a.Stats(); stats.CAs != 0 || stats.Certs != 0 {
		t.Fatalf("stats = %+v, want nothing registered", stats)
	}
}

func TestIssueCertBindsCAAndSAN(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	registerTestCA(t, a, "ca1")
	view := issueTestCert(t, a, impl.ClientCert{Serial: "cert-1", CA: "ca1", SAN: "workload-a", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	if view.Serial != "cert-1" || view.CA != "ca1" || view.SAN != "workload-a" || view.State != impl.CertActive {
		t.Fatalf("cert = %+v, want an active certificate for workload-a", view)
	}
	if stored, ok := a.CertView("cert-1"); !ok || stored.SAN != "workload-a" {
		t.Fatalf("CertView = %+v/%v, want the issued certificate", stored, ok)
	}
	if san, ok := a.SANOf("cert-1"); !ok || san != "workload-a" {
		t.Fatalf("SANOf = %q/%v, want workload-a", san, ok)
	}
	if count, err := a.CertCount("ca1"); err != nil || count != 1 {
		t.Fatalf("CertCount = %d/%v, want 1", count, err)
	}
}

func TestAuthenticateReturnsIdentity(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	registerTestCA(t, a, "ca1")
	issueTestCert(t, a, impl.ClientCert{Serial: "cert-1", CA: "ca1", SAN: "workload-a", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	identity, err := a.Authenticate("cert-1", "ca1", "workload-a", []string{"ca1", "root"})
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if identity.ID != "cert-1" || identity.Subject != "workload-a" || identity.SAN != "workload-a" || identity.CA != "ca1" || identity.Generation != 1 {
		t.Fatalf("identity = %+v, want workload-a at ca1 generation 1", identity)
	}
	if stats := a.Stats(); stats.Auths != 1 || stats.Succeeded != 1 || stats.ChainBuilds == 0 {
		t.Fatalf("stats = %+v, want one successful authentication with a chain build", stats)
	}
}

func TestRotateCAAdvancesGeneration(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	registerTestCA(t, a, "ca1")
	old := issueTestCert(t, a, impl.ClientCert{Serial: "cert-1", CA: "ca1", SAN: "workload-a", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	rotated, err := a.RotateCA("ca1")
	if err != nil {
		t.Fatalf("RotateCA failed: %v", err)
	}
	if rotated.Generation != 2 || rotated.State != impl.CAActive {
		t.Fatalf("authority = %+v, want active generation 2", rotated)
	}
	if _, err := a.Authenticate(old.Serial, "ca1", "workload-a", []string{"ca1", "root"}); !errors.Is(err, impl.ErrCAStale) {
		t.Fatalf("old generation certificate error = %v, want ErrCAStale", err)
	}
	fresh := issueTestCert(t, a, impl.ClientCert{Serial: "cert-2", CA: "ca1", SAN: "workload-b", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	if _, err := a.Authenticate(fresh.Serial, "ca1", "workload-b", []string{"ca1", "root"}); err != nil {
		t.Fatalf("authentication of fresh certificate failed: %v", err)
	}
}

func TestRevokeCertStopsAuthentication(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	registerTestCA(t, a, "ca1")
	cert := issueTestCert(t, a, impl.ClientCert{Serial: "cert-1", CA: "ca1", SAN: "workload-a", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	if err := a.RevokeCert(cert.Serial); err != nil {
		t.Fatalf("RevokeCert failed: %v", err)
	}
	if _, err := a.Authenticate(cert.Serial, "ca1", "workload-a", []string{"ca1", "root"}); !errors.Is(err, impl.ErrCertRevoked) {
		t.Fatalf("revoked certificate error = %v, want ErrCertRevoked", err)
	}
	if stored, ok := a.CertView(cert.Serial); !ok || stored.State != impl.CertRevoked {
		t.Fatalf("cert = %+v/%v, want the revoked state", stored, ok)
	}
	if active, err := a.ActiveCertCount("ca1"); err != nil || active != 0 {
		t.Fatalf("ActiveCertCount = %d/%v, want 0", active, err)
	}
}

func TestAuthenticateRejectsIncompleteChain(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	registerTestCA(t, a, "ca1")
	issueTestCert(t, a, impl.ClientCert{Serial: "cert-1", CA: "ca1", SAN: "workload-a", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	if _, err := a.Authenticate("cert-1", "ca1", "workload-a", nil); !errors.Is(err, impl.ErrChainIncomplete) {
		t.Fatalf("empty chain error = %v, want ErrChainIncomplete", err)
	}
	if _, err := a.Authenticate("cert-1", "ca1", "workload-a", []string{"root"}); !errors.Is(err, impl.ErrChainIncomplete) {
		t.Fatalf("chain without issuer error = %v, want ErrChainIncomplete", err)
	}
	if err := a.VerifyChain([]string{"ca1", "root"}); err != nil {
		t.Fatalf("VerifyChain failed: %v", err)
	}
}

func TestAuthenticateRejectsSANMismatch(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	registerTestCA(t, a, "ca1")
	issueTestCert(t, a, impl.ClientCert{Serial: "cert-1", CA: "ca1", SAN: "workload-a", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	if _, err := a.Authenticate("cert-1", "ca1", "workload-b", []string{"ca1", "root"}); !errors.Is(err, impl.ErrSANMismatch) {
		t.Fatalf("SAN mismatch error = %v, want ErrSANMismatch", err)
	}
	if stats := a.Stats(); stats.Succeeded != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejection and no success", stats)
	}
}

func TestVerifyChainRejectsExcessDepth(t *testing.T) {
	cfg := testCertConfig()
	cfg.MaxChainDepth = 2
	a := impl.NewClientCertAuthenticator(cfg)
	registerTestCA(t, a, "ca1")
	issueTestCert(t, a, impl.ClientCert{Serial: "cert-1", CA: "ca1", SAN: "workload-a", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "intermediate", "root"}})
	if _, err := a.Authenticate("cert-1", "ca1", "workload-a", []string{"ca1", "intermediate", "root"}); !errors.Is(err, impl.ErrChainDepth) {
		t.Fatalf("excess chain depth error = %v, want ErrChainDepth", err)
	}
}

func TestCACapEnforced(t *testing.T) {
	cfg := testCertConfig()
	cfg.MaxCAs = 2
	a := impl.NewClientCertAuthenticator(cfg)
	registerTestCA(t, a, "ca1")
	registerTestCA(t, a, "ca2")
	if _, err := a.RegisterCA("ca3"); !errors.Is(err, impl.ErrCACap) {
		t.Fatalf("over authority cap error = %v, want ErrCACap", err)
	}
	if len(a.CAs()) != 2 {
		t.Fatalf("CAs = %d, want 2", len(a.CAs()))
	}
}

func TestCertCapEnforcedAndReleased(t *testing.T) {
	cfg := testCertConfig()
	cfg.MaxCerts = 2
	a := impl.NewClientCertAuthenticator(cfg)
	registerTestCA(t, a, "ca1")
	first := issueTestCert(t, a, impl.ClientCert{Serial: "cert-1", CA: "ca1", SAN: "workload-a", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	issueTestCert(t, a, impl.ClientCert{Serial: "cert-2", CA: "ca1", SAN: "workload-b", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	if _, err := a.IssueCert(impl.ClientCert{Serial: "cert-3", CA: "ca1", SAN: "workload-c", ExpiresAt: 10, Chain: []string{"ca1", "root"}}); !errors.Is(err, impl.ErrCertCap) {
		t.Fatalf("over certificate cap error = %v, want ErrCertCap", err)
	}
	if err := a.RevokeCert(first.Serial); err != nil {
		t.Fatalf("RevokeCert failed: %v", err)
	}
	if _, err := a.IssueCert(impl.ClientCert{Serial: "cert-3", CA: "ca1", SAN: "workload-c", ExpiresAt: 10, Chain: []string{"ca1", "root"}}); err != nil {
		t.Fatalf("IssueCert after release failed: %v", err)
	}
}

func TestSnapshotRestoresCAGeneration(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	registerTestCA(t, a, "ca1")
	cert := issueTestCert(t, a, impl.ClientCert{Serial: "cert-1", CA: "ca1", SAN: "workload-a", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	if _, err := a.RotateCA("ca1"); err != nil {
		t.Fatalf("RotateCA failed: %v", err)
	}
	fresh := issueTestCert(t, a, impl.ClientCert{Serial: "cert-2", CA: "ca1", SAN: "workload-b", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewClientCertAuthenticator(testCertConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if view, ok := restored.CA("ca1"); !ok || view.Generation != 2 {
		t.Fatalf("restored authority = %+v/%v, want generation 2", view, ok)
	}
	if _, err := restored.Authenticate(cert.Serial, "ca1", "workload-a", []string{"ca1", "root"}); !errors.Is(err, impl.ErrCAStale) {
		t.Fatalf("old certificate after restore error = %v, want ErrCAStale", err)
	}
	if _, err := restored.Authenticate(fresh.Serial, "ca1", "workload-b", []string{"ca1", "root"}); err != nil {
		t.Fatalf("fresh certificate after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := impl.NewClientCertAuthenticator(testCertConfig())
	registerTestCA(t, a, "ca1")
	cert := issueTestCert(t, a, impl.ClientCert{Serial: "cert-1", CA: "ca1", SAN: "workload-a", IssuedAt: 0, ExpiresAt: 10, Chain: []string{"ca1", "root"}})
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, err := a.Authenticate(cert.Serial, "ca1", "workload-a", []string{"ca1", "root"}); err != nil {
		t.Fatalf("authentication after rejected restores failed: %v", err)
	}
}

func TestConcurrentAuthenticationOnDistinctSerials(t *testing.T) {
	cfg := testCertConfig()
	cfg.MaxCAs = 1
	cfg.MaxCerts = 16
	a := impl.NewClientCertAuthenticator(cfg)
	registerTestCA(t, a, "ca1")
	const workers = 8
	for i := 0; i < workers; i++ {
		issueTestCert(t, a, impl.ClientCert{
			Serial:    fmt.Sprintf("cert-%02d", i),
			CA:        "ca1",
			SAN:       fmt.Sprintf("workload-%02d", i),
			IssuedAt:  0,
			ExpiresAt: 10,
			Chain:     []string{"ca1", "root"},
		})
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = a.Authenticate(fmt.Sprintf("cert-%02d", i), "ca1", fmt.Sprintf("workload-%02d", i), []string{"ca1", "root"})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("authentication %d failed: %v", i, err)
		}
	}
	if stats := a.Stats(); stats.Succeeded != workers {
		t.Fatalf("stats = %+v, want %d successful authentications", stats, workers)
	}
}

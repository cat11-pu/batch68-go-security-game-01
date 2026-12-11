package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-webauthn-attestation-trust"
)

func testTrustConfig() impl.TrustConfig {
	return impl.TrustConfig{
		MaxRoots:          8,
		MaxRootsPerTenant: 8,
		MaxChainDepth:     3,
		MaxAAGUIDs:        8,
		MaxAttestations:   8,
		MaxComparisons:    6,
	}
}

func registerTestRoot(t *testing.T, s *impl.AttestationTrust, id, tenant string) impl.RootView {
	t.Helper()
	view, err := s.RegisterRoot(id, tenant)
	if err != nil {
		t.Fatalf("RegisterRoot(%q, %q) failed: %v", id, tenant, err)
	}
	return view
}

func registerTestPolicy(t *testing.T, s *impl.AttestationTrust, aaguid, tenant string) impl.PolicyView {
	t.Helper()
	view, err := s.RegisterPolicy(aaguid, tenant)
	if err != nil {
		t.Fatalf("RegisterPolicy(%q, %q) failed: %v", aaguid, tenant, err)
	}
	return view
}

func submitTestAttestation(t *testing.T, s *impl.AttestationTrust, req impl.AttestationRequest) impl.AttestationView {
	t.Helper()
	view, err := s.SubmitAttestation(req)
	if err != nil {
		t.Fatalf("SubmitAttestation(%+v) failed: %v", req, err)
	}
	return view
}

func TestConfigureAppliesTrustBounds(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	next := impl.TrustConfig{
		MaxRoots:          16,
		MaxRootsPerTenant: 16,
		MaxChainDepth:     4,
		MaxAAGUIDs:        16,
		MaxAttestations:   16,
		MaxComparisons:    10,
	}
	if err := s.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := s.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
	for i := 0; i < 16; i++ {
		root := fmt.Sprintf("root-%02d", i)
		aaguid := fmt.Sprintf("aaguid-%02d", i)
		registerTestRoot(t, s, root, "tenant-a")
		registerTestPolicy(t, s, aaguid, "tenant-a")
		submitTestAttestation(t, s, impl.AttestationRequest{
			ID:     fmt.Sprintf("att-%02d", i),
			Tenant: "tenant-a",
			AAGUID: aaguid,
			Root:   root,
			Chain:  []string{fmt.Sprintf("leaf-%02d", i), root},
		})
	}
	stats := s.Stats()
	if stats.Roots != 16 || stats.Policies != 16 || stats.Attestations != 16 || stats.Verifications != 16 {
		t.Fatalf("stats = %+v, want sixteen roots, policies, attestations and verifications", stats)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	cases := []impl.TrustConfig{
		{MaxRoots: 0, MaxRootsPerTenant: 4, MaxChainDepth: 3, MaxAAGUIDs: 4, MaxAttestations: 4, MaxComparisons: 4},
		{MaxRoots: 4, MaxRootsPerTenant: 0, MaxChainDepth: 3, MaxAAGUIDs: 4, MaxAttestations: 4, MaxComparisons: 4},
		{MaxRoots: 4, MaxRootsPerTenant: 4, MaxChainDepth: 0, MaxAAGUIDs: 4, MaxAttestations: 4, MaxComparisons: 4},
		{MaxRoots: 4, MaxRootsPerTenant: 4, MaxChainDepth: 3, MaxAAGUIDs: 0, MaxAttestations: 4, MaxComparisons: 4},
		{MaxRoots: 4, MaxRootsPerTenant: 4, MaxChainDepth: 3, MaxAAGUIDs: 4, MaxAttestations: 0, MaxComparisons: 4},
		{MaxRoots: 4, MaxRootsPerTenant: 4, MaxChainDepth: 3, MaxAAGUIDs: 4, MaxAttestations: 4, MaxComparisons: 0},
	}
	for i, cfg := range cases {
		if err := s.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := s.Config(); got != testTrustConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestRegisterRootRejectsEmptyOrDuplicate(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	if _, err := s.RegisterRoot("", "tenant-a"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty root error = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.RegisterRoot("root-a", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty tenant error = %v, want ErrInvalidArgument", err)
	}
	registerTestRoot(t, s, "root-a", "tenant-a")
	if _, err := s.RegisterRoot("root-a", "tenant-a"); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("duplicate root error = %v, want ErrRootExists", err)
	}
	if _, ok := s.Root("missing"); ok {
		t.Fatalf("Root(missing) = true, want false")
	}
	if count := s.RootCount(); count != 1 {
		t.Fatalf("RootCount = %d, want 1", count)
	}
}

func TestRegisterRootAndPolicy(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	root := registerTestRoot(t, s, "root-a", "tenant-a")
	if root.State != impl.RootActive || root.Tenant != "tenant-a" {
		t.Fatalf("root = %+v, want an active tenant root", root)
	}
	policy := registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	if policy.State != impl.PolicyActive || policy.Generation != 0 {
		t.Fatalf("policy = %+v, want an active generation-zero policy", policy)
	}
	if count := s.TenantRootCount("tenant-a"); count != 1 {
		t.Fatalf("TenantRootCount = %d, want 1", count)
	}
	if count := s.AAGUIDCount("tenant-a"); count != 1 {
		t.Fatalf("AAGUIDCount = %d, want 1", count)
	}
	if stats := s.Stats(); stats.Roots != 1 || stats.Policies != 1 {
		t.Fatalf("stats = %+v, want one root and one policy", stats)
	}
}

func TestSubmitAttestationVerifiesChain(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	registerTestRoot(t, s, "root-a", "tenant-a")
	registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	view := submitTestAttestation(t, s, impl.AttestationRequest{
		ID:     "att-1",
		Tenant: "tenant-a",
		AAGUID: "aaguid-a",
		Root:   "root-a",
		Chain:  []string{"leaf-1", "intermediate-1", "root-a"},
	})
	if view.State != impl.AttestationActive || view.ChainDepth != 3 || view.Root != "root-a" {
		t.Fatalf("attestation = %+v, want an active three-node chain", view)
	}
	if view.Comparisons <= 0 || view.Comparisons > testTrustConfig().MaxComparisons {
		t.Fatalf("comparisons = %d, want within 1..%d", view.Comparisons, testTrustConfig().MaxComparisons)
	}
	if count := s.AttestationCount(); count != 1 {
		t.Fatalf("AttestationCount = %d, want 1", count)
	}
	if stats := s.Stats(); stats.Attestations != 1 || stats.Verifications != 1 {
		t.Fatalf("stats = %+v, want one attestation and one verification", stats)
	}
}

func TestRotatePolicyGenerationRejectsOldPolicies(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	registerTestRoot(t, s, "root-a", "tenant-a")
	registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	generation, err := s.RotatePolicyGeneration("tenant-a")
	if err != nil || generation != 1 {
		t.Fatalf("RotatePolicyGeneration = %d/%v, want 1", generation, err)
	}
	request := impl.AttestationRequest{
		ID:     "att-1",
		Tenant: "tenant-a",
		AAGUID: "aaguid-a",
		Root:   "root-a",
		Chain:  []string{"leaf-1", "root-a"},
	}
	if _, err := s.SubmitAttestation(request); !errors.Is(err, impl.ErrPolicyGenerationStale) {
		t.Fatalf("stale policy error = %v, want ErrPolicyGenerationStale", err)
	}
	policy := registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	if policy.Generation != 1 || policy.State != impl.PolicyActive {
		t.Fatalf("policy = %+v, want the re-registered generation-one policy", policy)
	}
	submitTestAttestation(t, s, request)
	if count := s.AttestationCount(); count != 1 {
		t.Fatalf("AttestationCount = %d, want 1", count)
	}
}

func TestVerifyChainAcceptsRegisteredRoot(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	registerTestRoot(t, s, "root-a", "tenant-a")
	depth, err := s.VerifyChain("root-a", []string{"leaf-1", "root-a"})
	if err != nil {
		t.Fatalf("VerifyChain failed: %v", err)
	}
	if depth != 2 {
		t.Fatalf("depth = %d, want 2", depth)
	}
	if stats := s.Stats(); stats.Verifications != 1 {
		t.Fatalf("stats = %+v, want one verification", stats)
	}
}

func TestSubmitRejectsUnknownOrRevokedRoot(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	request := impl.AttestationRequest{ID: "att-1", Tenant: "tenant-a", AAGUID: "aaguid-a", Root: "root-missing", Chain: []string{"leaf-1", "root-missing"}}
	if _, err := s.SubmitAttestation(request); !errors.Is(err, impl.ErrRootUnknown) {
		t.Fatalf("unknown root error = %v, want ErrRootUnknown", err)
	}
	registerTestRoot(t, s, "root-a", "tenant-a")
	if err := s.RevokeRoot("root-a"); err != nil {
		t.Fatalf("RevokeRoot failed: %v", err)
	}
	request.Root = "root-a"
	request.Chain = []string{"leaf-1", "root-a"}
	if _, err := s.SubmitAttestation(request); !errors.Is(err, impl.ErrRootRevoked) {
		t.Fatalf("revoked root error = %v, want ErrRootRevoked", err)
	}
	if _, err := s.VerifyChain("root-a", request.Chain); !errors.Is(err, impl.ErrRootRevoked) {
		t.Fatalf("revoked root chain error = %v, want ErrRootRevoked", err)
	}
}

func TestSubmitRejectsUnlistedAAGUIDAndTenantMismatch(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	registerTestRoot(t, s, "root-a", "tenant-a")
	request := impl.AttestationRequest{ID: "att-1", Tenant: "tenant-a", AAGUID: "aaguid-missing", Root: "root-a", Chain: []string{"leaf-1", "root-a"}}
	if _, err := s.SubmitAttestation(request); !errors.Is(err, impl.ErrAAGUIDDenied) {
		t.Fatalf("unlisted model error = %v, want ErrAAGUIDDenied", err)
	}
	request.Tenant = "tenant-b"
	request.AAGUID = "aaguid-a"
	if _, err := s.SubmitAttestation(request); !errors.Is(err, impl.ErrTenantMismatch) {
		t.Fatalf("tenant mismatch error = %v, want ErrTenantMismatch", err)
	}
	if count := s.AttestationCount(); count != 0 {
		t.Fatalf("AttestationCount = %d, want 0 after rejected submissions", count)
	}
}

func TestSubmitRejectsBrokenOrDeepChain(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	registerTestRoot(t, s, "root-a", "tenant-a")
	registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	request := impl.AttestationRequest{ID: "att-1", Tenant: "tenant-a", AAGUID: "aaguid-a", Root: "root-a"}
	if _, err := s.SubmitAttestation(request); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("empty chain error = %v, want ErrChainBroken", err)
	}
	request.Chain = []string{"leaf-1", "other-root"}
	if _, err := s.SubmitAttestation(request); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("broken chain error = %v, want ErrChainBroken", err)
	}
	request.Chain = []string{"leaf-1", "node-2", "node-3", "root-a"}
	if _, err := s.SubmitAttestation(request); !errors.Is(err, impl.ErrChainTooDeep) {
		t.Fatalf("deep chain error = %v, want ErrChainTooDeep", err)
	}
}

func TestRootCapPerTenantEnforced(t *testing.T) {
	cfg := testTrustConfig()
	cfg.MaxRootsPerTenant = 2
	s := impl.NewAttestationTrust(cfg)
	registerTestRoot(t, s, "root-a", "tenant-a")
	registerTestRoot(t, s, "root-b", "tenant-a")
	if _, err := s.RegisterRoot("root-c", "tenant-a"); !errors.Is(err, impl.ErrRootCap) {
		t.Fatalf("over tenant root cap error = %v, want ErrRootCap", err)
	}
	if count := s.RootCount(); count != 2 {
		t.Fatalf("RootCount = %d, want 2", count)
	}
	if count := s.TenantRootCount("tenant-a"); count != 2 {
		t.Fatalf("TenantRootCount = %d, want 2", count)
	}
}

func TestAttestationCapAndComparisonBudget(t *testing.T) {
	cfg := testTrustConfig()
	cfg.MaxAttestations = 2
	s := impl.NewAttestationTrust(cfg)
	registerTestRoot(t, s, "root-a", "tenant-a")
	registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	for i := 0; i < 2; i++ {
		view := submitTestAttestation(t, s, impl.AttestationRequest{
			ID:     fmt.Sprintf("att-%d", i),
			Tenant: "tenant-a",
			AAGUID: "aaguid-a",
			Root:   "root-a",
			Chain:  []string{fmt.Sprintf("leaf-%d", i), "root-a"},
		})
		if view.Comparisons > cfg.MaxComparisons {
			t.Fatalf("comparisons = %d, want at most %d", view.Comparisons, cfg.MaxComparisons)
		}
	}
	if _, err := s.SubmitAttestation(impl.AttestationRequest{ID: "att-2", Tenant: "tenant-a", AAGUID: "aaguid-a", Root: "root-a", Chain: []string{"leaf-2", "root-a"}}); !errors.Is(err, impl.ErrAttestationCap) {
		t.Fatalf("over attestation cap error = %v, want ErrAttestationCap", err)
	}
	if count := s.AttestationCount(); count != 2 {
		t.Fatalf("AttestationCount = %d, want 2", count)
	}
}

func TestSnapshotRestoresTrustState(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	registerTestRoot(t, s, "root-a", "tenant-a")
	registerTestRoot(t, s, "root-b", "tenant-a")
	registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	if _, err := s.RotatePolicyGeneration("tenant-a"); err != nil {
		t.Fatalf("RotatePolicyGeneration failed: %v", err)
	}
	registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	submitTestAttestation(t, s, impl.AttestationRequest{ID: "att-1", Tenant: "tenant-a", AAGUID: "aaguid-a", Root: "root-a", Chain: []string{"leaf-1", "root-a"}})
	if err := s.RevokeRoot("root-b"); err != nil {
		t.Fatalf("RevokeRoot failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewAttestationTrust(testTrustConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if generation, err := restored.PolicyGeneration("tenant-a"); err != nil || generation != 1 {
		t.Fatalf("restored policy generation = %d/%v, want 1", generation, err)
	}
	if root, ok := restored.Root("root-b"); !ok || root.State != impl.RootRevoked {
		t.Fatalf("restored root-b = %+v/%v, want revoked", root, ok)
	}
	if _, ok := restored.Attestation("att-1"); !ok {
		t.Fatalf("restored attestation missing")
	}
	if _, err := restored.SubmitAttestation(impl.AttestationRequest{ID: "att-1", Tenant: "tenant-a", AAGUID: "aaguid-a", Root: "root-a", Chain: []string{"leaf-1", "root-a"}}); !errors.Is(err, impl.ErrAttestationDuplicate) {
		t.Fatalf("duplicate after restore error = %v, want ErrAttestationDuplicate", err)
	}
	submitTestAttestation(t, restored, impl.AttestationRequest{ID: "att-2", Tenant: "tenant-a", AAGUID: "aaguid-a", Root: "root-a", Chain: []string{"leaf-2", "root-a"}})
	if _, err := restored.SubmitAttestation(impl.AttestationRequest{ID: "att-3", Tenant: "tenant-a", AAGUID: "aaguid-a", Root: "root-b", Chain: []string{"leaf-3", "root-b"}}); !errors.Is(err, impl.ErrRootRevoked) {
		t.Fatalf("revoked root after restore error = %v, want ErrRootRevoked", err)
	}
	if count := restored.AttestationCount(); count != 2 {
		t.Fatalf("AttestationCount after restore = %d, want 2", count)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := impl.NewAttestationTrust(testTrustConfig())
	registerTestRoot(t, s, "root-a", "tenant-a")
	registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	submitTestAttestation(t, s, impl.AttestationRequest{ID: "att-1", Tenant: "tenant-a", AAGUID: "aaguid-a", Root: "root-a", Chain: []string{"leaf-1", "root-a"}})
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object snapshot error = %v, want ErrBadSnapshot", err)
	}
	if count := s.RootCount(); count != 1 {
		t.Fatalf("RootCount after rejected restores = %d, want 1", count)
	}
	if count := s.AttestationCount(); count != 1 {
		t.Fatalf("AttestationCount after rejected restores = %d, want 1", count)
	}
}

func TestConcurrentSubmissionsOnDistinctIDs(t *testing.T) {
	cfg := testTrustConfig()
	cfg.MaxAttestations = 16
	s := impl.NewAttestationTrust(cfg)
	registerTestRoot(t, s, "root-a", "tenant-a")
	registerTestPolicy(t, s, "aaguid-a", "tenant-a")
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.SubmitAttestation(impl.AttestationRequest{
				ID:     fmt.Sprintf("att-%02d", i),
				Tenant: "tenant-a",
				AAGUID: "aaguid-a",
				Root:   "root-a",
				Chain:  []string{fmt.Sprintf("leaf-%02d", i), "root-a"},
			})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("submission %d failed: %v", i, err)
		}
	}
	if stats := s.Stats(); stats.Attestations != workers {
		t.Fatalf("stats = %+v, want %d attestations", stats, workers)
	}
	for i := 0; i < workers; i++ {
		if _, ok := s.Attestation(fmt.Sprintf("att-%02d", i)); !ok {
			t.Fatalf("attestation %d missing", i)
		}
	}
}

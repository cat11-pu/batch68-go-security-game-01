package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-image-attestation-ledger"
)

func attestationConfig(maxPolicies, maxAttestations, maxImages, maxPerImage, maxPerPolicy int) impl.Config {
	return impl.Config{
		MaxPolicies:          maxPolicies,
		MaxAttestations:      maxAttestations,
		MaxImages:            maxImages,
		MaxPerImage:          maxPerImage,
		MaxPerPolicy:         maxPerPolicy,
		ValidityGenerations:  2,
		RetentionGenerations: 1,
		SweepBudget:          16,
	}
}

func attestationID(i int) string {
	return fmt.Sprintf("attestation-%02d", i)
}

func attestationImage(i int) string {
	return fmt.Sprintf("image-%02d", i)
}

func mustRegisterPolicy(t *testing.T, ledger *impl.AttestationLedger, policyID, predicate string, at int64) impl.PolicyRecord {
	t.Helper()
	record, err := ledger.RegisterPolicy(policyID, predicate, at)
	if err != nil {
		t.Fatalf("RegisterPolicy(%q, %q, %d) failed: %v", policyID, predicate, at, err)
	}
	return record
}

func mustAttestImage(t *testing.T, ledger *impl.AttestationLedger, spec impl.AttestationSpec, at int64) impl.AttestationRecord {
	t.Helper()
	record, err := ledger.Attest(spec, at)
	if err != nil {
		t.Fatalf("Attest(%+v, %d) failed: %v", spec, at, err)
	}
	return record
}

func mustVerifyAttestation(t *testing.T, ledger *impl.AttestationLedger, imageDigest, attestationID, policyID string, version uint32, at int64) impl.VerifyResult {
	t.Helper()
	result, err := ledger.Verify(imageDigest, attestationID, policyID, version, at)
	if err != nil {
		t.Fatalf("Verify(%q, %q, %q, %d, %d) failed: %v", imageDigest, attestationID, policyID, version, at, err)
	}
	return result
}

func mustPolicySummary(t *testing.T, ledger *impl.AttestationLedger, policyID string) impl.PolicySummary {
	t.Helper()
	summary, err := ledger.PolicySummary(policyID)
	if err != nil {
		t.Fatalf("PolicySummary(%q): %v", policyID, err)
	}
	return summary
}

func mustImageSummary(t *testing.T, ledger *impl.AttestationLedger, imageDigest string) impl.ImageSummary {
	t.Helper()
	summary, err := ledger.ImageSummary(imageDigest)
	if err != nil {
		t.Fatalf("ImageSummary(%q): %v", imageDigest, err)
	}
	return summary
}

func TestNewAttestationLedgerNormalizesConfig(t *testing.T) {
	ledger := impl.NewAttestationLedger(impl.Config{})
	want := impl.Config{
		MaxPolicies:          4096,
		MaxAttestations:      50000,
		MaxImages:            10000,
		MaxPerImage:          8,
		MaxPerPolicy:         50000,
		ValidityGenerations:  4,
		RetentionGenerations: 2,
		SweepBudget:          256,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh ledger", got)
	}
	if got := ledger.PolicyCount(); got != 0 {
		t.Fatalf("PolicyCount() = %d, want 0", got)
	}
	if got := ledger.AttestationCount(); got != 0 {
		t.Fatalf("AttestationCount() = %d, want 0", got)
	}
	if got := ledger.ImageCount(); got != 0 {
		t.Fatalf("ImageCount() = %d, want 0", got)
	}
	if got := ledger.Sequence(); got != 0 {
		t.Fatalf("Sequence() = %d, want 0", got)
	}
	if err := ledger.Configure(impl.Config{
		MaxPolicies:          8,
		MaxAttestations:      16,
		MaxImages:            8,
		MaxPerImage:          4,
		MaxPerPolicy:         8,
		ValidityGenerations:  2,
		RetentionGenerations: 1,
		SweepBudget:          4,
	}); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewAttestationLedger(attestationConfig(8, 16, 8, 4, 8))
	base := ledger.Config()
	invalid := []impl.Config{
		{MaxPolicies: 0, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 65537, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 0, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 500001, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 0, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 100001, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 0, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 257, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 17, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 0, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 17, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 0, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 257, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 0, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 65, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 0},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4097},
	}
	for i, cfg := range invalid {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(invalid %d) = %v, want ErrBadConfig", i, err)
		}
		if got := ledger.Config(); got != base {
			t.Fatalf("Config() after invalid %d = %+v, want %+v", i, got, base)
		}
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() after rejected bounds = %d, want 1", got)
	}
	if got := ledger.RotateGeneration(); got != 2 {
		t.Fatalf("RotateGeneration() = %d, want 2", got)
	}
}

func TestConfigureRejectsLimitsBelowUsage(t *testing.T) {
	ledger := impl.NewAttestationLedger(attestationConfig(8, 16, 8, 4, 8))
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	for i := 1; i <= 3; i++ {
		mustAttestImage(t, ledger, impl.AttestationSpec{
			AttestationID: fmt.Sprintf("attestation-%d", i),
			ImageDigest:   "image-1",
			PolicyID:      "policy-1",
			PredicateType: "https://slsa.dev/provenance/v1",
		}, int64(i+1))
	}
	below := []impl.Config{
		{MaxPolicies: 8, MaxAttestations: 2, MaxImages: 8, MaxPerImage: 2, MaxPerPolicy: 2, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 2, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
		{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 2, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 4},
	}
	for i, cfg := range below {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrBudgetBelowUsage) {
			t.Fatalf("Configure(below usage %d) = %v, want ErrBudgetBelowUsage", i, err)
		}
	}
	if got := ledger.AttestationCount(); got != 3 {
		t.Fatalf("AttestationCount() after rejected bounds = %d, want 3", got)
	}
	if got := ledger.Config(); got != (impl.Config{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 2, RetentionGenerations: 1, SweepBudget: 16}) {
		t.Fatalf("Config() after rejected bounds = %+v, want the original bounds", got)
	}
}

func TestRegisterPolicyAssignsSequence(t *testing.T) {
	ledger := impl.NewAttestationLedger(attestationConfig(8, 16, 8, 4, 8))
	first := mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 10)
	wantFirst := impl.PolicyRecord{
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
		State:         impl.PolicyActive,
		Sequence:      1,
		CreatedAt:     10,
		Attestations:  0,
		Admitted:      0,
	}
	if first != wantFirst {
		t.Fatalf("first registration = %+v, want %+v", first, wantFirst)
	}
	second := mustRegisterPolicy(t, ledger, "policy-2", "https://slsa.dev/sbom/v1", 11)
	if second.Sequence != 2 || second.CreatedAt != 11 || second.State != impl.PolicyActive {
		t.Fatalf("second registration = %+v, want sequence 2 at 11", second)
	}
	if got := ledger.PolicyCount(); got != 2 {
		t.Fatalf("PolicyCount() = %d, want 2", got)
	}
	if got := ledger.Sequence(); got != 2 {
		t.Fatalf("Sequence() = %d, want 2", got)
	}
	if got := mustPolicySummary(t, ledger, "policy-1"); got != (impl.PolicySummary{PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1", State: impl.PolicyActive}) {
		t.Fatalf("PolicySummary(policy-1) = %+v, want an empty active policy", got)
	}
	if got := ledger.RecentImages(1); len(got) != 0 {
		t.Fatalf("RecentImages(1) = %+v, want an empty list", got)
	}
	if err := ledger.DropPolicy("policy-1"); err != nil {
		t.Fatalf("DropPolicy(policy-1): %v", err)
	}
	if got := ledger.PolicyCount(); got != 1 {
		t.Fatalf("PolicyCount() after drop = %d, want 1", got)
	}
	if err := ledger.DropPolicy("policy-1"); !errors.Is(err, impl.ErrPolicyUnknown) {
		t.Fatalf("repeated DropPolicy() = %v, want ErrPolicyUnknown", err)
	}
	stats := ledger.Stats()
	if stats.Registered != 2 || stats.Dropped != 1 || stats.Policies != 1 {
		t.Fatalf("Stats() = %+v, want two registrations and one drop", stats)
	}
}

func TestAttestAssignsIdentityAndExpiry(t *testing.T) {
	ledger := impl.NewAttestationLedger(attestationConfig(8, 16, 8, 4, 8))
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	mustRegisterPolicy(t, ledger, "policy-2", "https://slsa.dev/sbom/v1", 2)
	first := mustAttestImage(t, ledger, impl.AttestationSpec{
		AttestationID: "attestation-1",
		ImageDigest:   "image-1",
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
	}, 10)
	wantFirst := impl.AttestationRecord{
		AttestationID: "attestation-1",
		ImageDigest:   "image-1",
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
		State:         impl.AttestationValid,
		Version:       1,
		Sequence:      3,
		IssuedAt:      10,
		ExpiresAt:     3,
		AdmittedAt:    0,
		RevokedAt:     0,
		ExpiredAt:     0,
	}
	if first != wantFirst {
		t.Fatalf("first attestation = %+v, want %+v", first, wantFirst)
	}
	second := mustAttestImage(t, ledger, impl.AttestationSpec{
		AttestationID: "attestation-2",
		ImageDigest:   "image-1",
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
	}, 11)
	if second.Sequence != 4 || second.ExpiresAt != 3 || second.Version != 1 {
		t.Fatalf("second attestation = %+v, want sequence 4 expiring at generation 3", second)
	}
	if got := ledger.AttestationCount(); got != 2 {
		t.Fatalf("AttestationCount() = %d, want 2", got)
	}
	if got := ledger.ImageCount(); got != 1 {
		t.Fatalf("ImageCount() = %d, want 1", got)
	}
	stored, err := ledger.PeekAttestation("attestation-1")
	if err != nil || stored != wantFirst {
		t.Fatalf("PeekAttestation(attestation-1) = %+v/%v, want %+v", stored, err, wantFirst)
	}
	if got := mustImageSummary(t, ledger, "image-1"); got != (impl.ImageSummary{ImageDigest: "image-1", Attestations: 2, Valid: 2, Sequence: 3}) {
		t.Fatalf("ImageSummary(image-1) = %+v, want two valid attestations", got)
	}
	if got := mustPolicySummary(t, ledger, "policy-1"); got != (impl.PolicySummary{PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1", State: impl.PolicyActive, Attestations: 2, Valid: 2, Total: 2}) {
		t.Fatalf("PolicySummary(policy-1) = %+v, want two valid attestations", got)
	}
	if stats := ledger.Stats(); stats.Issued != 2 || stats.Attestations != 2 || stats.Images != 1 {
		t.Fatalf("Stats() = %+v, want two issued attestations", stats)
	}
}

func TestVerifyAdmitsExactlyOnce(t *testing.T) {
	ledger := impl.NewAttestationLedger(attestationConfig(8, 16, 8, 4, 8))
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	mustAttestImage(t, ledger, impl.AttestationSpec{
		AttestationID: "attestation-1",
		ImageDigest:   "image-1",
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
	}, 2)
	result := mustVerifyAttestation(t, ledger, "image-1", "attestation-1", "policy-1", 1, 20)
	want := impl.VerifyResult{
		AttestationID: "attestation-1",
		ImageDigest:   "image-1",
		PolicyID:      "policy-1",
		Admitted:      true,
		Reason:        impl.ReasonAdmitted,
		Version:       2,
		Generation:    1,
	}
	if result != want {
		t.Fatalf("Verify() = %+v, want %+v", result, want)
	}
	stored, err := ledger.PeekAttestation("attestation-1")
	if err != nil || stored.State != impl.AttestationAdmitted || stored.Version != 2 || stored.AdmittedAt != 20 {
		t.Fatalf("PeekAttestation(attestation-1) = %+v/%v, want the admitted record", stored, err)
	}
	if got := mustPolicySummary(t, ledger, "policy-1"); got != (impl.PolicySummary{PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1", State: impl.PolicyActive, Attestations: 1, Admitted: 1, Total: 1}) {
		t.Fatalf("PolicySummary(policy-1) = %+v, want one admitted attestation", got)
	}
	if got := mustImageSummary(t, ledger, "image-1"); got != (impl.ImageSummary{ImageDigest: "image-1", Attestations: 1, Admitted: 1, Sequence: 2}) {
		t.Fatalf("ImageSummary(image-1) = %+v, want one admitted attestation", got)
	}
	if _, err := ledger.Verify("image-1", "attestation-1", "policy-1", 2, 21); !errors.Is(err, impl.ErrAttestationAdmitted) {
		t.Fatalf("second Verify() = %v, want ErrAttestationAdmitted", err)
	}
	if got := mustPolicySummary(t, ledger, "policy-1"); got.Admitted != 1 || got.Valid != 0 {
		t.Fatalf("PolicySummary(policy-1) after rejected verify = %+v, want one admission", got)
	}
	stats := ledger.Stats()
	if stats.Verified != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one verification and one rejection", stats)
	}
}

func TestRevokeAndExpireReleasePolicyCounts(t *testing.T) {
	ledger := impl.NewAttestationLedger(attestationConfig(8, 16, 8, 4, 8))
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	for i := 1; i <= 3; i++ {
		mustAttestImage(t, ledger, impl.AttestationSpec{
			AttestationID: fmt.Sprintf("attestation-%d", i),
			ImageDigest:   "image-1",
			PolicyID:      "policy-1",
			PredicateType: "https://slsa.dev/provenance/v1",
		}, int64(i))
	}
	revoked, err := ledger.RevokeAttestation("attestation-1", 1, 10)
	if err != nil {
		t.Fatalf("RevokeAttestation(): %v", err)
	}
	if revoked.State != impl.AttestationRevoked || revoked.Version != 2 || revoked.RevokedAt != 10 {
		t.Fatalf("RevokeAttestation() = %+v, want a revoked version 2 record", revoked)
	}
	expired, err := ledger.ExpireAttestation("attestation-2", 1, 11)
	if err != nil {
		t.Fatalf("ExpireAttestation(): %v", err)
	}
	if expired.State != impl.AttestationExpired || expired.Version != 2 || expired.ExpiredAt != 11 {
		t.Fatalf("ExpireAttestation() = %+v, want an expired version 2 record", expired)
	}
	if got := mustPolicySummary(t, ledger, "policy-1"); got != (impl.PolicySummary{PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1", State: impl.PolicyActive, Attestations: 3, Valid: 1, Revoked: 1, Expired: 1, Total: 3}) {
		t.Fatalf("PolicySummary(policy-1) = %+v, want one valid, one revoked and one expired", got)
	}
	if _, err := ledger.RevokeAttestation("attestation-1", 2, 12); !errors.Is(err, impl.ErrAttestationRevoked) {
		t.Fatalf("repeated RevokeAttestation() = %v, want ErrAttestationRevoked", err)
	}
	if _, err := ledger.ExpireAttestation("attestation-2", 2, 13); !errors.Is(err, impl.ErrAttestationExpired) {
		t.Fatalf("repeated ExpireAttestation() = %v, want ErrAttestationExpired", err)
	}
	if _, err := ledger.RevokeAttestation("attestation-2", 2, 14); !errors.Is(err, impl.ErrAttestationExpired) {
		t.Fatalf("RevokeAttestation(expired) = %v, want ErrAttestationExpired", err)
	}
	if got := ledger.AttestationCount(); got != 3 {
		t.Fatalf("AttestationCount() = %d, want the terminal shells retained", got)
	}
	stats := ledger.Stats()
	if stats.Revoked != 1 || stats.Expirations != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one revocation, one expiry and three rejections", stats)
	}
}

func TestImageAndPolicySummaries(t *testing.T) {
	ledger := impl.NewAttestationLedger(attestationConfig(8, 16, 8, 4, 8))
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	mustRegisterPolicy(t, ledger, "policy-2", "https://slsa.dev/sbom/v1", 2)
	specs := []impl.AttestationSpec{
		{AttestationID: "attestation-1", ImageDigest: "image-1", PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1"},
		{AttestationID: "attestation-2", ImageDigest: "image-1", PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1"},
		{AttestationID: "attestation-3", ImageDigest: "image-1", PolicyID: "policy-2", PredicateType: "https://slsa.dev/sbom/v1"},
		{AttestationID: "attestation-4", ImageDigest: "image-2", PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1"},
	}
	for i, spec := range specs {
		mustAttestImage(t, ledger, spec, int64(i+1))
	}
	if got := mustImageSummary(t, ledger, "image-1"); got != (impl.ImageSummary{ImageDigest: "image-1", Attestations: 3, Valid: 3, Sequence: 3}) {
		t.Fatalf("ImageSummary(image-1) = %+v, want three valid attestations", got)
	}
	if got := mustImageSummary(t, ledger, "image-2"); got != (impl.ImageSummary{ImageDigest: "image-2", Attestations: 1, Valid: 1, Sequence: 6}) {
		t.Fatalf("ImageSummary(image-2) = %+v, want one valid attestation", got)
	}
	recent := ledger.RecentImages(1)
	if len(recent) != 1 || recent[0].ImageDigest != "image-2" {
		t.Fatalf("RecentImages(1) = %+v, want image-2", recent)
	}
	if got := mustPolicySummary(t, ledger, "policy-1"); got != (impl.PolicySummary{PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1", State: impl.PolicyActive, Attestations: 3, Valid: 3, Total: 3}) {
		t.Fatalf("PolicySummary(policy-1) = %+v, want three valid attestations", got)
	}
	if got := mustPolicySummary(t, ledger, "policy-2"); got != (impl.PolicySummary{PolicyID: "policy-2", PredicateType: "https://slsa.dev/sbom/v1", State: impl.PolicyActive, Attestations: 1, Valid: 1, Total: 1}) {
		t.Fatalf("PolicySummary(policy-2) = %+v, want one valid attestation", got)
	}
	if got := ledger.ImageCount(); got != 2 {
		t.Fatalf("ImageCount() = %d, want 2", got)
	}
	if got := ledger.PolicyCount(); got != 2 {
		t.Fatalf("PolicyCount() = %d, want 2", got)
	}
	if got := ledger.AttestationCount(); got != 4 {
		t.Fatalf("AttestationCount() = %d, want 4", got)
	}
	if stats := ledger.Stats(); stats.Issued != 4 || stats.Attestations != 4 {
		t.Fatalf("Stats() = %+v, want four issues", stats)
	}
}

func TestVerifyRejectsMismatchedBindings(t *testing.T) {
	ledger := impl.NewAttestationLedger(attestationConfig(8, 16, 8, 4, 8))
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	mustRegisterPolicy(t, ledger, "policy-2", "https://slsa.dev/sbom/v1", 2)
	mustAttestImage(t, ledger, impl.AttestationSpec{
		AttestationID: "attestation-1",
		ImageDigest:   "image-1",
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
	}, 3)
	if _, err := ledger.Verify("image-2", "attestation-1", "policy-1", 1, 10); !errors.Is(err, impl.ErrImageMismatch) {
		t.Fatalf("Verify(other image) = %v, want ErrImageMismatch", err)
	}
	if _, err := ledger.Verify("image-1", "attestation-1", "policy-2", 1, 11); !errors.Is(err, impl.ErrPolicyMismatch) {
		t.Fatalf("Verify(other policy) = %v, want ErrPolicyMismatch", err)
	}
	if _, err := ledger.Verify("image-1", "attestation-1", "policy-9", 1, 12); !errors.Is(err, impl.ErrPolicyUnknown) {
		t.Fatalf("Verify(unknown policy) = %v, want ErrPolicyUnknown", err)
	}
	if _, err := ledger.Verify("", "attestation-1", "policy-1", 1, 13); !errors.Is(err, impl.ErrInvalidImageDigest) {
		t.Fatalf("Verify(empty image) = %v, want ErrInvalidImageDigest", err)
	}
	if _, err := ledger.Verify("image-1", "", "policy-1", 1, 14); !errors.Is(err, impl.ErrInvalidAttestationID) {
		t.Fatalf("Verify(empty attestation) = %v, want ErrInvalidAttestationID", err)
	}
	if _, err := ledger.Verify("image-1", "attestation-1", "", 1, 15); !errors.Is(err, impl.ErrInvalidPolicyID) {
		t.Fatalf("Verify(empty policy) = %v, want ErrInvalidPolicyID", err)
	}
	mustVerifyAttestation(t, ledger, "image-1", "attestation-1", "policy-1", 1, 16)
	stats := ledger.Stats()
	if stats.Verified != 1 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want one verification and six rejections", stats)
	}
}

func TestAttestRejectsInvalidInput(t *testing.T) {
	ledger := impl.NewAttestationLedger(attestationConfig(8, 16, 8, 4, 8))
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	mustRegisterPolicy(t, ledger, "policy-2", "https://slsa.dev/sbom/v1", 2)
	invalid := []impl.AttestationSpec{
		{AttestationID: "", ImageDigest: "image-1", PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1"},
		{AttestationID: "attestation-1", ImageDigest: "", PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1"},
		{AttestationID: "attestation-1", ImageDigest: "image-1", PolicyID: "policy-9", PredicateType: "https://slsa.dev/provenance/v1"},
		{AttestationID: "attestation-1", ImageDigest: "image-1", PolicyID: "policy-1", PredicateType: "https://slsa.dev/sbom/v1"},
		{AttestationID: "attestation-1", ImageDigest: "image-1", PolicyID: "policy-1", PredicateType: ""},
	}
	wantErrors := []error{
		impl.ErrInvalidAttestationID,
		impl.ErrInvalidImageDigest,
		impl.ErrPolicyUnknown,
		impl.ErrPredicateMismatch,
		impl.ErrInvalidPredicate,
	}
	for i, spec := range invalid {
		if _, err := ledger.Attest(spec, int64(10+i)); !errors.Is(err, wantErrors[i]) {
			t.Fatalf("Attest(invalid %d) = %v, want %v", i, err, wantErrors[i])
		}
	}
	mustAttestImage(t, ledger, impl.AttestationSpec{
		AttestationID: "attestation-1",
		ImageDigest:   "image-1",
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
	}, 20)
	if _, err := ledger.Attest(impl.AttestationSpec{
		AttestationID: "attestation-1",
		ImageDigest:   "image-2",
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
	}, 21); !errors.Is(err, impl.ErrAttestationExists) {
		t.Fatalf("Attest(duplicate) = %v, want ErrAttestationExists", err)
	}
	mustAttestImage(t, ledger, impl.AttestationSpec{
		AttestationID: "attestation-2",
		ImageDigest:   "image-1",
		PolicyID:      "policy-2",
		PredicateType: "https://slsa.dev/sbom/v1",
	}, 22)
	stats := ledger.Stats()
	if stats.Issued != 2 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want two issues and six rejections", stats)
	}
}

func TestVerifyRejectsStaleAndWrongState(t *testing.T) {
	ledger := impl.NewAttestationLedger(attestationConfig(8, 16, 8, 4, 8))
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	mustAttestImage(t, ledger, impl.AttestationSpec{
		AttestationID: "attestation-1",
		ImageDigest:   "image-1",
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
	}, 2)
	if _, err := ledger.Verify("image-1", "attestation-1", "policy-1", 2, 3); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("Verify(stale) = %v, want ErrStaleVersion", err)
	}
	mustVerifyAttestation(t, ledger, "image-1", "attestation-1", "policy-1", 1, 4)
	if _, err := ledger.Verify("image-1", "attestation-1", "policy-1", 1, 5); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("Verify(old version after admission) = %v, want ErrStaleVersion", err)
	}
	if _, err := ledger.Verify("image-1", "attestation-1", "policy-1", 2, 6); !errors.Is(err, impl.ErrAttestationAdmitted) {
		t.Fatalf("Verify(admitted) = %v, want ErrAttestationAdmitted", err)
	}
	if _, err := ledger.RevokeAttestation("attestation-1", 1, 7); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("RevokeAttestation(stale) = %v, want ErrStaleVersion", err)
	}
	if _, err := ledger.RevokeAttestation("attestation-1", 2, 8); !errors.Is(err, impl.ErrAttestationAdmitted) {
		t.Fatalf("RevokeAttestation(admitted) = %v, want ErrAttestationAdmitted", err)
	}
	if _, err := ledger.ExpireAttestation("attestation-1", 2, 9); !errors.Is(err, impl.ErrAttestationAdmitted) {
		t.Fatalf("ExpireAttestation(admitted) = %v, want ErrAttestationAdmitted", err)
	}
	stats := ledger.Stats()
	if stats.Verified != 1 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want one verification and six rejections", stats)
	}
}

func TestAttestationBudgetsRejectExtraIssues(t *testing.T) {
	ledger := impl.NewAttestationLedger(impl.Config{
		MaxPolicies:          4,
		MaxAttestations:      5,
		MaxImages:            2,
		MaxPerImage:          2,
		MaxPerPolicy:         3,
		ValidityGenerations:  2,
		RetentionGenerations: 1,
		SweepBudget:          4,
	})
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	mustRegisterPolicy(t, ledger, "policy-2", "https://slsa.dev/sbom/v1", 2)
	mustRegisterPolicy(t, ledger, "policy-3", "https://slsa.dev/vuln/v1", 3)
	mustRegisterPolicy(t, ledger, "policy-4", "https://slsa.dev/test/v1", 4)
	if _, err := ledger.RegisterPolicy("policy-5", "https://slsa.dev/other/v1", 5); !errors.Is(err, impl.ErrPolicyLimit) {
		t.Fatalf("RegisterPolicy(over policy cap) = %v, want ErrPolicyLimit", err)
	}
	provenance := impl.AttestationSpec{ImageDigest: "image-1", PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1"}
	provenance.AttestationID = "attestation-1"
	mustAttestImage(t, ledger, provenance, 10)
	provenance.AttestationID = "attestation-2"
	mustAttestImage(t, ledger, provenance, 11)
	sbom := impl.AttestationSpec{AttestationID: "attestation-3", ImageDigest: "image-2", PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1"}
	mustAttestImage(t, ledger, sbom, 12)
	overPolicy := impl.AttestationSpec{AttestationID: "attestation-4", ImageDigest: "image-2", PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1"}
	if _, err := ledger.Attest(overPolicy, 13); !errors.Is(err, impl.ErrBudget) {
		t.Fatalf("Attest(over policy cap) = %v, want ErrBudget", err)
	}
	overPolicy.PolicyID = "policy-2"
	overPolicy.PredicateType = "https://slsa.dev/sbom/v1"
	mustAttestImage(t, ledger, overPolicy, 14)
	overImage := impl.AttestationSpec{AttestationID: "attestation-5", ImageDigest: "image-2", PolicyID: "policy-2", PredicateType: "https://slsa.dev/sbom/v1"}
	if _, err := ledger.Attest(overImage, 15); !errors.Is(err, impl.ErrBudget) {
		t.Fatalf("Attest(over image cap) = %v, want ErrBudget", err)
	}
	overImage.ImageDigest = "image-3"
	if _, err := ledger.Attest(overImage, 16); !errors.Is(err, impl.ErrImageLimit) {
		t.Fatalf("Attest(over image count) = %v, want ErrImageLimit", err)
	}
	if _, err := ledger.ExpireAttestation("attestation-1", 1, 17); err != nil {
		t.Fatalf("ExpireAttestation(attestation-1): %v", err)
	}
	reused := impl.AttestationSpec{AttestationID: "attestation-5", ImageDigest: "image-1", PolicyID: "policy-2", PredicateType: "https://slsa.dev/sbom/v1"}
	mustAttestImage(t, ledger, reused, 18)
	last := impl.AttestationSpec{AttestationID: "attestation-6", ImageDigest: "image-1", PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1"}
	if _, err := ledger.Attest(last, 19); !errors.Is(err, impl.ErrBudget) {
		t.Fatalf("Attest(after release, over live cap) = %v, want ErrBudget", err)
	}
	if got := ledger.AttestationCount(); got != 5 {
		t.Fatalf("AttestationCount() = %d, want 5 retained records", got)
	}
	if got := mustPolicySummary(t, ledger, "policy-1"); got.Attestations != 3 || got.Valid != 2 || got.Expired != 1 {
		t.Fatalf("PolicySummary(policy-1) = %+v, want two valid and one expired", got)
	}
	stats := ledger.Stats()
	if stats.Issued != 5 || stats.Expirations != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want five issues, one expiry and five rejections", stats)
	}
}

func TestSweepReclaimsTerminalAttestationsWithinBudget(t *testing.T) {
	ledger := impl.NewAttestationLedger(impl.Config{
		MaxPolicies:          8,
		MaxAttestations:      100,
		MaxImages:            100,
		MaxPerImage:          4,
		MaxPerPolicy:         100,
		ValidityGenerations:  2,
		RetentionGenerations: 2,
		SweepBudget:          16,
	})
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	const attestations = 40
	for i := 1; i <= attestations; i++ {
		mustAttestImage(t, ledger, impl.AttestationSpec{
			AttestationID: attestationID(i),
			ImageDigest:   attestationImage(i),
			PolicyID:      "policy-1",
			PredicateType: "https://slsa.dev/provenance/v1",
		}, int64(i))
	}
	for i := 1; i <= 20; i++ {
		if _, err := ledger.RevokeAttestation(attestationID(i), 1, int64(100+i)); err != nil {
			t.Fatalf("RevokeAttestation(%s): %v", attestationID(i), err)
		}
	}
	for i := 21; i <= 40; i++ {
		if _, err := ledger.ExpireAttestation(attestationID(i), 1, int64(200+i)); err != nil {
			t.Fatalf("ExpireAttestation(%s): %v", attestationID(i), err)
		}
	}
	if got := ledger.RotateGeneration(); got != 2 {
		t.Fatalf("RotateGeneration() = %d, want 2", got)
	}
	if got := ledger.RotateGeneration(); got != 3 {
		t.Fatalf("RotateGeneration() = %d, want 3", got)
	}
	reclaimed := 0
	rounds := 0
	var last impl.SweepReport
	for reclaimed < attestations && rounds < 10 {
		report, err := ledger.Sweep()
		if err != nil {
			t.Fatalf("Sweep round %d: %v", rounds, err)
		}
		if report.Examined < 0 || report.Examined > 16 {
			t.Fatalf("Sweep round %d examined %d records, want at most 16", rounds, report.Examined)
		}
		if report.BudgetLeft != 16-report.Examined {
			t.Fatalf("Sweep round %d left %d of the budget, want %d", rounds, report.BudgetLeft, 16-report.Examined)
		}
		if report.Retained != ledger.AttestationCount() {
			t.Fatalf("Sweep round %d retained %d records, want %d", rounds, report.Retained, ledger.AttestationCount())
		}
		if report.Generation != 3 {
			t.Fatalf("Sweep round %d generation = %d, want 3", rounds, report.Generation)
		}
		reclaimed += report.Reclaimed
		last = report
		rounds++
	}
	if reclaimed != attestations {
		t.Fatalf("sweep reclaimed %d attestations, want %d", reclaimed, attestations)
	}
	if rounds < 3 {
		t.Fatalf("%d attestations were reclaimed in %d passes, want at least 3 bounded passes", attestations, rounds)
	}
	if got := ledger.AttestationCount(); got != 0 {
		t.Fatalf("AttestationCount() = %d, want every terminal shell reclaimed", got)
	}
	if got := ledger.ImageCount(); got != 0 {
		t.Fatalf("ImageCount() = %d, want empty images dropped", got)
	}
	if got := ledger.LastSweep(); got != last {
		t.Fatalf("LastSweep() = %+v, want %+v", got, last)
	}
	if got := mustPolicySummary(t, ledger, "policy-1"); got.Attestations != 0 || got.Total != 0 {
		t.Fatalf("PolicySummary(policy-1) = %+v, want an empty policy", got)
	}
	stats := ledger.Stats()
	if stats.Reclaimed != attestations || stats.Swept != uint64(rounds) {
		t.Fatalf("Stats() = %+v, want %d reclaimed attestations over %d sweeps", stats, attestations, rounds)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	ledger := impl.NewAttestationLedger(impl.Config{
		MaxPolicies:          8,
		MaxAttestations:      16,
		MaxImages:            8,
		MaxPerImage:          4,
		MaxPerPolicy:         8,
		ValidityGenerations:  4,
		RetentionGenerations: 1,
		SweepBudget:          4,
	})
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	mustRegisterPolicy(t, ledger, "policy-2", "https://slsa.dev/sbom/v1", 2)
	mustAttestImage(t, ledger, impl.AttestationSpec{
		AttestationID: "attestation-1",
		ImageDigest:   "image-1",
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
	}, 1)
	mustAttestImage(t, ledger, impl.AttestationSpec{
		AttestationID: "attestation-2",
		ImageDigest:   "image-1",
		PolicyID:      "policy-1",
		PredicateType: "https://slsa.dev/provenance/v1",
	}, 2)
	mustAttestImage(t, ledger, impl.AttestationSpec{
		AttestationID: "attestation-3",
		ImageDigest:   "image-2",
		PolicyID:      "policy-2",
		PredicateType: "https://slsa.dev/sbom/v1",
	}, 3)
	mustVerifyAttestation(t, ledger, "image-1", "attestation-1", "policy-1", 1, 4)
	if _, err := ledger.RevokeAttestation("attestation-2", 1, 5); err != nil {
		t.Fatalf("RevokeAttestation(attestation-2): %v", err)
	}
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot(): %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	fresh := impl.NewAttestationLedger(impl.Config{
		MaxPolicies:          1,
		MaxAttestations:      1,
		MaxImages:            1,
		MaxPerImage:          1,
		MaxPerPolicy:         1,
		ValidityGenerations:  1,
		RetentionGenerations: 1,
		SweepBudget:          1,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(): %v", err)
	}
	if got := fresh.Config(); got != (impl.Config{MaxPolicies: 8, MaxAttestations: 16, MaxImages: 8, MaxPerImage: 4, MaxPerPolicy: 8, ValidityGenerations: 4, RetentionGenerations: 1, SweepBudget: 4}) {
		t.Fatalf("Config() after restore = %+v, want the checkpointed bounds", got)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := fresh.Sequence(); got != 5 {
		t.Fatalf("Sequence() after restore = %d, want 5", got)
	}
	if got := fresh.PolicyCount(); got != 2 {
		t.Fatalf("PolicyCount() after restore = %d, want 2", got)
	}
	if got := fresh.AttestationCount(); got != 3 {
		t.Fatalf("AttestationCount() after restore = %d, want 3", got)
	}
	if got := fresh.ImageCount(); got != 2 {
		t.Fatalf("ImageCount() after restore = %d, want 2", got)
	}
	admitted, err := fresh.PeekAttestation("attestation-1")
	if err != nil || admitted.State != impl.AttestationAdmitted || admitted.Version != 2 {
		t.Fatalf("PeekAttestation(attestation-1) = %+v/%v, want the admitted record", admitted, err)
	}
	revoked, err := fresh.PeekAttestation("attestation-2")
	if err != nil || revoked.State != impl.AttestationRevoked || revoked.Version != 2 {
		t.Fatalf("PeekAttestation(attestation-2) = %+v/%v, want the revoked record", revoked, err)
	}
	if got := mustPolicySummary(t, fresh, "policy-1"); got != (impl.PolicySummary{PolicyID: "policy-1", PredicateType: "https://slsa.dev/provenance/v1", State: impl.PolicyActive, Attestations: 2, Admitted: 1, Revoked: 1, Total: 2}) {
		t.Fatalf("PolicySummary(policy-1) after restore = %+v, want one admitted and one revoked", got)
	}
	mustVerifyAttestation(t, fresh, "image-2", "attestation-3", "policy-2", 1, 10)
	if got := mustPolicySummary(t, fresh, "policy-2"); got.Admitted != 1 || got.Valid != 0 {
		t.Fatalf("PolicySummary(policy-2) after restore = %+v, want the admission to continue", got)
	}
	appended := mustAttestImage(t, fresh, impl.AttestationSpec{
		AttestationID: "attestation-4",
		ImageDigest:   "image-2",
		PolicyID:      "policy-2",
		PredicateType: "https://slsa.dev/sbom/v1",
	}, 11)
	if appended.Sequence != 6 {
		t.Fatalf("Attest(after restore) = %+v, want sequence 6", appended)
	}
	if _, err := fresh.ExpireAttestation("attestation-4", 1, 12); err != nil {
		t.Fatalf("ExpireAttestation(attestation-4): %v", err)
	}
	stats := fresh.Stats()
	if stats.Issued != 4 || stats.Verified != 2 || stats.Revoked != 1 || stats.Expirations != 1 {
		t.Fatalf("Stats() after restore = %+v, want the counters to continue", stats)
	}
	if err := fresh.Restore([]byte("broken payload")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want ErrBadSnapshot", err)
	}
	if err := fresh.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(truncated) = %v, want ErrBadSnapshot", err)
	}
	if got := fresh.AttestationCount(); got != 4 {
		t.Fatalf("AttestationCount() after rejected restores = %d, want 4", got)
	}
	if got := fresh.Sequence(); got != 6 {
		t.Fatalf("Sequence() after rejected restores = %d, want 6", got)
	}
}

func TestConcurrentVerifyForDistinctAttestations(t *testing.T) {
	ledger := impl.NewAttestationLedger(impl.Config{
		MaxPolicies:          8,
		MaxAttestations:      64,
		MaxImages:            64,
		MaxPerImage:          4,
		MaxPerPolicy:         64,
		ValidityGenerations:  4,
		RetentionGenerations: 1,
		SweepBudget:          4,
	})
	mustRegisterPolicy(t, ledger, "policy-1", "https://slsa.dev/provenance/v1", 1)
	const attestations = 24
	for i := 0; i < attestations; i++ {
		mustAttestImage(t, ledger, impl.AttestationSpec{
			AttestationID: attestationID(i),
			ImageDigest:   attestationImage(i),
			PolicyID:      "policy-1",
			PredicateType: "https://slsa.dev/provenance/v1",
		}, int64(i+1))
	}
	var wg sync.WaitGroup
	failures := make(chan error, attestations)
	for i := 0; i < attestations; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			image := attestationImage(worker)
			if _, err := ledger.Verify(image, attestationID(worker), "policy-1", 1, int64(100+worker)); err != nil {
				failures <- fmt.Errorf("Verify(%s): %w", image, err)
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent verification failed: %v", err)
	}
	if got := ledger.AttestationCount(); got != attestations {
		t.Fatalf("AttestationCount() = %d, want %d", got, attestations)
	}
	if got := ledger.ImageCount(); got != attestations {
		t.Fatalf("ImageCount() = %d, want %d", got, attestations)
	}
	for i := 0; i < attestations; i++ {
		record, err := ledger.PeekAttestation(attestationID(i))
		if err != nil || record.State != impl.AttestationAdmitted || record.AdmittedAt != int64(100+i) {
			t.Fatalf("PeekAttestation(%s) = %+v/%v, want the admitted record", attestationID(i), record, err)
		}
	}
	if got := mustPolicySummary(t, ledger, "policy-1"); got.Admitted != attestations || got.Valid != 0 || got.Total != attestations {
		t.Fatalf("PolicySummary(policy-1) = %+v, want every record admitted", got)
	}
	stats := ledger.Stats()
	if stats.Verified != attestations || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want %d verifications", stats, attestations)
	}
}

package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-confidential-vm-attestation"
)

const (
	measurementOne   = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	measurementTwo   = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	measurementThree = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
)

func testAttestationConfig() impl.Config {
	return impl.Config{
		MaxVMs:          6,
		MaxEvidence:     6,
		MaxMeasurements: 4,
		MaxScan:         32,
	}
}

func newAttestor(t *testing.T) *impl.ConfidentialVMAttestor {
	t.Helper()
	return impl.NewConfidentialVMAttestor(testAttestationConfig())
}

func mustUpdatePolicy(t *testing.T, attestor *impl.ConfidentialVMAttestor, measurements []string, generation uint64) impl.PolicyView {
	t.Helper()
	view, err := attestor.UpdatePolicy(measurements, generation)
	if err != nil {
		t.Fatalf("UpdatePolicy(%v, %d): %v", measurements, generation, err)
	}
	return view
}

func mustLaunch(t *testing.T, attestor *impl.ConfidentialVMAttestor, vmID, measurement string) impl.VMView {
	t.Helper()
	view, err := attestor.LaunchVM(vmID, measurement)
	if err != nil {
		t.Fatalf("LaunchVM(%s): %v", vmID, err)
	}
	return view
}

func mustAttest(t *testing.T, attestor *impl.ConfidentialVMAttestor, vmID, nonce string, generation uint64) impl.AttestReceipt {
	t.Helper()
	receipt, err := attestor.Attest(vmID, nonce, generation)
	if err != nil {
		t.Fatalf("Attest(%s, %s): %v", vmID, nonce, err)
	}
	return receipt
}

func mustVerify(t *testing.T, attestor *impl.ConfidentialVMAttestor, vmID, nonce string, generation uint64) impl.VerdictView {
	t.Helper()
	view, err := attestor.VerifyAttestation(vmID, nonce, generation)
	if err != nil {
		t.Fatalf("VerifyAttestation(%s, %s): %v", vmID, nonce, err)
	}
	return view
}

func checkAttestationScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantAttestationStrings(t *testing.T, what string, got, want []string) {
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

func TestNewAttestorReportsEmptyState(t *testing.T) {
	attestor := impl.NewConfidentialVMAttestor(testAttestationConfig())
	if got := attestor.Config(); got != testAttestationConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testAttestationConfig())
	}
	if got := attestor.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := attestor.Policy(); got != (impl.PolicyView{PolicyGeneration: 1}) {
		t.Fatalf("Policy() = %+v, want an empty policy at generation 1", got)
	}
	if got := attestor.PolicyGeneration(); got != 1 {
		t.Fatalf("PolicyGeneration() = %d, want 1", got)
	}
	if got := attestor.MeasurementCount(); got != 0 {
		t.Fatalf("MeasurementCount() = %d, want 0", got)
	}
	if got := attestor.Measurements(); len(got) != 0 {
		t.Fatalf("Measurements() = %v, want none", got)
	}
	if attestor.MeasurementAllowed(measurementOne) {
		t.Fatalf("MeasurementAllowed(m1) = true, want false")
	}
	if got := attestor.VMCount(); got != 0 {
		t.Fatalf("VMCount() = %d, want 0", got)
	}
	if got := attestor.VMs(); len(got) != 0 {
		t.Fatalf("VMs() = %v, want none", got)
	}
	if view, ok := attestor.VM("vm1"); ok || view.VMID != "" {
		t.Fatalf("VM(vm1) = %+v/%v, want no VM", view, ok)
	}
	if got := attestor.EvidenceCount(); got != 0 {
		t.Fatalf("EvidenceCount() = %d, want 0", got)
	}
	if view, ok := attestor.Evidence("vm1", "n1"); ok || view.VMID != "" {
		t.Fatalf("Evidence(vm1, n1) = %+v/%v, want none", view, ok)
	}
	if got := attestor.CachedCount(); got != 0 {
		t.Fatalf("CachedCount() = %d, want 0", got)
	}
	if got := attestor.Cache(); got != (impl.CacheView{PolicyGeneration: 1}) {
		t.Fatalf("Cache() = %+v, want an empty cache at policy generation 1", got)
	}
	if view, ok := attestor.Verdict("vm1", "n1"); ok || view.VMID != "" {
		t.Fatalf("Verdict(vm1, n1) = %+v/%v, want none", view, ok)
	}
	if got := attestor.Summary(); got != (impl.Summary{PolicyGeneration: 1}) {
		t.Fatalf("Summary() = %+v, want an empty shape at policy generation 1", got)
	}
	if got := attestor.Stats(); got != (impl.Stats{PolicyGeneration: 1}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := attestor.LastAttest(); got != (impl.AttestReceipt{}) {
		t.Fatalf("LastAttest() = %+v, want zero", got)
	}
	if got := attestor.LastVerify(); got != (impl.VerdictView{}) {
		t.Fatalf("LastVerify() = %+v, want zero", got)
	}
	if got := attestor.LastRefresh(); got != (impl.CacheView{}) {
		t.Fatalf("LastRefresh() = %+v, want zero", got)
	}
	if got := attestor.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate() on an empty attestor: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	attestor := newAttestor(t)
	mustLaunch(t, attestor, "vm1", measurementOne)
	mustLaunch(t, attestor, "vm2", measurementTwo)
	original := attestor.Config()
	for _, cfg := range []impl.Config{
		{},
		{MaxVMs: -1, MaxEvidence: 6, MaxMeasurements: 4, MaxScan: 32},
		{MaxVMs: 6, MaxEvidence: 0, MaxMeasurements: 4, MaxScan: 32},
		{MaxVMs: 6, MaxEvidence: 6, MaxMeasurements: 0, MaxScan: 32},
		{MaxVMs: 6, MaxEvidence: 6, MaxMeasurements: 4, MaxScan: 0},
		{MaxVMs: 1, MaxEvidence: 6, MaxMeasurements: 4, MaxScan: 32},
	} {
		if err := attestor.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	if got := attestor.Config(); got != original {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, original)
	}
	wider := impl.Config{
		MaxVMs:          8,
		MaxEvidence:     10,
		MaxMeasurements: 6,
		MaxScan:         48,
	}
	if err := attestor.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if got := attestor.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	mustLaunch(t, attestor, "vm3", measurementThree)
	stats := attestor.Stats()
	if stats.Launched != 3 || stats.Rejected != 6 || stats.VMs != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three launches and six rejections", stats)
	}
	if got := attestor.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpdatePolicyIndexesMeasurements(t *testing.T) {
	attestor := newAttestor(t)
	first := mustUpdatePolicy(t, attestor, []string{measurementOne, measurementTwo}, 1)
	if first != (impl.PolicyView{PolicyGeneration: 2, Measurements: 2, Revision: 1}) {
		t.Fatalf("UpdatePolicy = %+v, want the second policy generation at revision 1", first)
	}
	wantAttestationStrings(t, "Measurements()", attestor.Measurements(), []string{measurementOne, measurementTwo})
	if got := attestor.MeasurementCount(); got != 2 {
		t.Fatalf("MeasurementCount() = %d, want 2", got)
	}
	if !attestor.MeasurementAllowed(measurementOne) || attestor.MeasurementAllowed(measurementThree) {
		t.Fatalf("MeasurementAllowed did not follow the policy")
	}
	if _, err := attestor.UpdatePolicy(nil, 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdatePolicy with no measurements = %v, want ErrArgument", err)
	}
	if _, err := attestor.UpdatePolicy([]string{measurementOne, measurementOne}, 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdatePolicy with a repeated measurement = %v, want ErrArgument", err)
	}
	if _, err := attestor.UpdatePolicy([]string{measurementOne}, 1); !errors.Is(err, impl.ErrPolicyGeneration) {
		t.Fatalf("UpdatePolicy with a stale policy generation = %v, want ErrPolicyGeneration", err)
	}
	second := mustUpdatePolicy(t, attestor, []string{measurementOne, measurementTwo, measurementThree}, 2)
	if second != (impl.PolicyView{PolicyGeneration: 3, Measurements: 3, Revision: 2}) {
		t.Fatalf("UpdatePolicy = %+v, want the third policy generation at revision 2", second)
	}
	stats := attestor.Stats()
	if stats.PolicyUpdates != 2 || stats.Rejected != 3 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two policy updates and three rejections", stats)
	}
	if got := attestor.PolicyGeneration(); got != 3 {
		t.Fatalf("PolicyGeneration() = %d, want 3", got)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAttestAndVerifyMeasureAttestation(t *testing.T) {
	attestor := newAttestor(t)
	mustUpdatePolicy(t, attestor, []string{measurementOne}, 1)
	launched := mustLaunch(t, attestor, "vm1", measurementOne)
	if launched != (impl.VMView{
		VMID: "vm1", Measurement: measurementOne, PolicyGeneration: 2, Attestations: 0, Verified: false, Revision: 2,
	}) {
		t.Fatalf("LaunchVM(vm1) = %+v, want the second policy generation at revision 2", launched)
	}
	receipt := mustAttest(t, attestor, "vm1", "n1", 2)
	if receipt != (impl.AttestReceipt{
		VMID: "vm1", Nonce: "n1", Measurement: measurementOne, PolicyGeneration: 2, Verified: true, Revision: 3,
	}) {
		t.Fatalf("Attest(vm1, n1) = %+v, want a positive verdict at revision 3", receipt)
	}
	if got := attestor.LastAttest(); got != receipt {
		t.Fatalf("LastAttest() = %+v, want %+v", got, receipt)
	}
	if view, ok := attestor.Evidence("vm1", "n1"); !ok || view != (impl.EvidenceView{
		VMID: "vm1", Nonce: "n1", Measurement: measurementOne, PolicyGeneration: 2, Verified: true, Revision: 3,
	}) {
		t.Fatalf("Evidence(vm1, n1) = %+v/%v, want the recorded evidence", view, ok)
	}
	verdict := mustVerify(t, attestor, "vm1", "n1", 2)
	if verdict != (impl.VerdictView{
		VMID: "vm1", Nonce: "n1", Measurement: measurementOne, PolicyGeneration: 2, Verified: true, CacheHit: true, Revision: 3,
	}) {
		t.Fatalf("VerifyAttestation(vm1, n1) = %+v, want the cached verdict", verdict)
	}
	if got := attestor.LastVerify(); got != verdict {
		t.Fatalf("LastVerify() = %+v, want %+v", got, verdict)
	}
	if got := attestor.Cache(); got != (impl.CacheView{Entries: 1, Verified: 1, PolicyGeneration: 2, Revision: 3}) {
		t.Fatalf("Cache() = %+v, want one positive verdict", got)
	}
	if view, ok := attestor.VM("vm1"); !ok || view.Attestations != 1 || !view.Verified || view.Revision != 3 {
		t.Fatalf("VM(vm1) = %+v/%v, want one verified attestation", view, ok)
	}
	if got := attestor.Summary(); got != (impl.Summary{
		VMs: 1, Evidence: 1, Verified: 1, Rejected: 0, PolicyGeneration: 2, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want one verified attestation", got)
	}
	stats := attestor.Stats()
	if stats.PolicyUpdates != 1 || stats.Launched != 1 || stats.Attests != 1 || stats.Verifies != 1 ||
		stats.CacheHits != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one attestation and one cache hit", stats)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAttestRejectsUnlistedMeasurement(t *testing.T) {
	attestor := newAttestor(t)
	mustUpdatePolicy(t, attestor, []string{measurementOne}, 1)
	mustLaunch(t, attestor, "vm1", measurementTwo)
	receipt := mustAttest(t, attestor, "vm1", "n1", 2)
	if receipt.Verified || receipt.Measurement != measurementTwo || receipt.Revision != 3 {
		t.Fatalf("Attest(vm1, n1) = %+v, want a negative verdict for the unlisted measurement", receipt)
	}
	verdict := mustVerify(t, attestor, "vm1", "n1", 2)
	if verdict.Verified || !verdict.CacheHit || verdict.Revision != 3 {
		t.Fatalf("VerifyAttestation(vm1, n1) = %+v, want the cached negative verdict", verdict)
	}
	if got := attestor.Cache(); got != (impl.CacheView{Entries: 1, Rejected: 1, PolicyGeneration: 2, Revision: 3}) {
		t.Fatalf("Cache() = %+v, want one rejected verdict", got)
	}
	if got := attestor.Summary(); got != (impl.Summary{
		VMs: 1, Evidence: 1, Verified: 0, Rejected: 1, PolicyGeneration: 2, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want one rejected verdict", got)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRefreshVerdictsRebuildsCache(t *testing.T) {
	attestor := newAttestor(t)
	mustUpdatePolicy(t, attestor, []string{measurementOne}, 1)
	mustLaunch(t, attestor, "vm1", measurementOne)
	mustAttest(t, attestor, "vm1", "n1", 2)
	mustAttest(t, attestor, "vm1", "n2", 2)
	if got := attestor.Cache(); got != (impl.CacheView{Entries: 2, Verified: 2, PolicyGeneration: 2, Revision: 4}) {
		t.Fatalf("Cache() = %+v, want two positive verdicts", got)
	}
	refreshed, err := attestor.RefreshVerdicts(2)
	if err != nil {
		t.Fatalf("RefreshVerdicts(2): %v", err)
	}
	if refreshed != (impl.CacheView{Entries: 2, Verified: 2, PolicyGeneration: 2, Revision: 5}) {
		t.Fatalf("RefreshVerdicts(2) = %+v, want the same positive verdicts at revision 5", refreshed)
	}
	if got := attestor.LastRefresh(); got != refreshed {
		t.Fatalf("LastRefresh() = %+v, want %+v", got, refreshed)
	}
	verdict := mustVerify(t, attestor, "vm1", "n1", 2)
	if !verdict.CacheHit || !verdict.Verified || verdict.Revision != 3 {
		t.Fatalf("VerifyAttestation(vm1, n1) = %+v, want the refreshed cache hit", verdict)
	}
	stats := attestor.Stats()
	if stats.Refreshes != 1 || stats.CacheHits != 1 || stats.Verifies != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one refresh", stats)
	}
	if got := attestor.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireEvidenceDropsOldest(t *testing.T) {
	attestor := newAttestor(t)
	mustUpdatePolicy(t, attestor, []string{measurementOne}, 1)
	mustLaunch(t, attestor, "vm1", measurementOne)
	for _, nonce := range []string{"n1", "n2", "n3"} {
		mustAttest(t, attestor, "vm1", nonce, 2)
	}
	report, err := attestor.ExpireEvidence(1)
	if err != nil {
		t.Fatalf("ExpireEvidence(1): %v", err)
	}
	checkAttestationScan(t, report.Scanned, testAttestationConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.ExpireReport{Expired: 2, Remaining: 1, Revision: 6}) {
		t.Fatalf("ExpireEvidence(1) = %+v, want two records expired at revision 6", report)
	}
	if got := attestor.LastExpire(); got != report {
		t.Fatalf("LastExpire() = %+v, want %+v", got, report)
	}
	if _, ok := attestor.Evidence("vm1", "n1"); ok {
		t.Fatalf("Evidence(vm1, n1) still reported after the expiry")
	}
	if view, ok := attestor.Evidence("vm1", "n3"); !ok || !view.Verified || view.Revision != 5 {
		t.Fatalf("Evidence(vm1, n3) = %+v/%v, want the newest record kept", view, ok)
	}
	if _, err := attestor.VerifyAttestation("vm1", "n1", 2); !errors.Is(err, impl.ErrUnknownEvidence) {
		t.Fatalf("VerifyAttestation on expired evidence = %v, want ErrUnknownEvidence", err)
	}
	kept := mustVerify(t, attestor, "vm1", "n3", 2)
	if !kept.CacheHit || kept.Revision != 5 {
		t.Fatalf("VerifyAttestation(vm1, n3) = %+v, want the cached verdict", kept)
	}
	if got := attestor.CachedCount(); got != 1 {
		t.Fatalf("CachedCount() = %d, want 1", got)
	}
	stats := attestor.Stats()
	if stats.Expiries != 1 || stats.Attests != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one expiry and one rejection", stats)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadPolicyAndLaunchArguments(t *testing.T) {
	attestor := newAttestor(t)
	if _, err := attestor.UpdatePolicy(nil, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdatePolicy with no measurements = %v, want ErrArgument", err)
	}
	if _, err := attestor.UpdatePolicy([]string{measurementOne, measurementOne}, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdatePolicy with a repeated measurement = %v, want ErrArgument", err)
	}
	if _, err := attestor.UpdatePolicy([]string{"a", "b", "c", "d", "e"}, 1); !errors.Is(err, impl.ErrPolicyLimit) {
		t.Fatalf("UpdatePolicy past the policy capacity = %v, want ErrPolicyLimit", err)
	}
	if _, err := attestor.LaunchVM("", measurementOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("LaunchVM with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := attestor.LaunchVM("vm1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("LaunchVM with an empty measurement = %v, want ErrArgument", err)
	}
	mustLaunch(t, attestor, "vm1", measurementOne)
	if _, err := attestor.LaunchVM("vm1", measurementOne); !errors.Is(err, impl.ErrDuplicateVM) {
		t.Fatalf("repeated LaunchVM = %v, want ErrDuplicateVM", err)
	}
	if _, err := attestor.Attest("ghost", "n1", 1); !errors.Is(err, impl.ErrUnknownVM) {
		t.Fatalf("Attest for an unknown VM = %v, want ErrUnknownVM", err)
	}
	if _, err := attestor.Attest("vm1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Attest with an empty nonce = %v, want ErrArgument", err)
	}
	if _, err := attestor.Attest("vm1", "n1", 2); !errors.Is(err, impl.ErrPolicyGeneration) {
		t.Fatalf("Attest with a future policy generation = %v, want ErrPolicyGeneration", err)
	}
	if got := attestor.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if got := attestor.EvidenceCount(); got != 0 {
		t.Fatalf("EvidenceCount() = %d, want rejected attestations to leave it empty", got)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateAndUnknownEvidence(t *testing.T) {
	attestor := newAttestor(t)
	mustUpdatePolicy(t, attestor, []string{measurementOne}, 1)
	mustLaunch(t, attestor, "vm1", measurementOne)
	mustAttest(t, attestor, "vm1", "n1", 2)
	if _, err := attestor.Attest("vm1", "n1", 2); !errors.Is(err, impl.ErrDuplicateEvidence) {
		t.Fatalf("repeated Attest = %v, want ErrDuplicateEvidence", err)
	}
	if _, err := attestor.VerifyAttestation("ghost", "n1", 2); !errors.Is(err, impl.ErrUnknownEvidence) {
		t.Fatalf("VerifyAttestation for an unknown VM = %v, want ErrUnknownEvidence", err)
	}
	if _, err := attestor.VerifyAttestation("vm1", "ghost", 2); !errors.Is(err, impl.ErrUnknownEvidence) {
		t.Fatalf("VerifyAttestation for an unknown nonce = %v, want ErrUnknownEvidence", err)
	}
	if _, err := attestor.VerifyAttestation("vm1", "n1", 3); !errors.Is(err, impl.ErrPolicyGeneration) {
		t.Fatalf("VerifyAttestation with a future policy generation = %v, want ErrPolicyGeneration", err)
	}
	if got := attestor.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := attestor.EvidenceCount(); got != 1 {
		t.Fatalf("EvidenceCount() = %d, want the accepted evidence unchanged", got)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvidenceLimitAndTermination(t *testing.T) {
	cfg := impl.Config{
		MaxVMs:          4,
		MaxEvidence:     2,
		MaxMeasurements: 4,
		MaxScan:         32,
	}
	attestor := impl.NewConfidentialVMAttestor(cfg)
	mustUpdatePolicy(t, attestor, []string{measurementOne}, 1)
	mustLaunch(t, attestor, "vm1", measurementOne)
	mustLaunch(t, attestor, "vm2", measurementOne)
	mustAttest(t, attestor, "vm1", "n1", 2)
	mustAttest(t, attestor, "vm1", "n2", 2)
	if _, err := attestor.Attest("vm1", "n3", 2); !errors.Is(err, impl.ErrEvidenceLimit) {
		t.Fatalf("Attest past the evidence capacity = %v, want ErrEvidenceLimit", err)
	}
	if err := attestor.TerminateVM("ghost"); !errors.Is(err, impl.ErrUnknownVM) {
		t.Fatalf("TerminateVM for an unknown VM = %v, want ErrUnknownVM", err)
	}
	if err := attestor.TerminateVM("vm2"); err != nil {
		t.Fatalf("TerminateVM(vm2): %v", err)
	}
	if _, err := attestor.Attest("vm2", "n1", 2); !errors.Is(err, impl.ErrUnknownVM) {
		t.Fatalf("Attest after termination = %v, want ErrUnknownVM", err)
	}
	stats := attestor.Stats()
	if stats.Rejected != 3 || stats.Terminated != 1 || stats.VMs != 1 {
		t.Fatalf("Stats() = %+v, want one termination and three rejections", stats)
	}
	if got := attestor.VMCount(); got != 1 {
		t.Fatalf("VMCount() = %d, want 1", got)
	}
	if got := attestor.EvidenceCount(); got != 2 {
		t.Fatalf("EvidenceCount() = %d, want 2", got)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVMAndPolicyQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxVMs:          2,
		MaxEvidence:     4,
		MaxMeasurements: 2,
		MaxScan:         32,
	}
	attestor := impl.NewConfidentialVMAttestor(cfg)
	mustUpdatePolicy(t, attestor, []string{measurementOne, measurementTwo}, 1)
	if _, err := attestor.UpdatePolicy([]string{measurementOne, measurementTwo, measurementThree}, 2); !errors.Is(err, impl.ErrPolicyLimit) {
		t.Fatalf("UpdatePolicy past the policy capacity = %v, want ErrPolicyLimit", err)
	}
	mustLaunch(t, attestor, "vm1", measurementOne)
	mustLaunch(t, attestor, "vm2", measurementTwo)
	if _, err := attestor.LaunchVM("vm3", measurementOne); !errors.Is(err, impl.ErrVMLimit) {
		t.Fatalf("LaunchVM past the VM capacity = %v, want ErrVMLimit", err)
	}
	tightVMs := cfg
	tightVMs.MaxVMs = 1
	if err := attestor.Configure(tightVMs); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the VM count = %v, want ErrConfig", err)
	}
	tightMeasurements := cfg
	tightMeasurements.MaxMeasurements = 1
	if err := attestor.Configure(tightMeasurements); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the measurement count = %v, want ErrConfig", err)
	}
	zeroEvidence := cfg
	zeroEvidence.MaxEvidence = 0
	if err := attestor.Configure(zeroEvidence); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero evidence budget = %v, want ErrConfig", err)
	}
	wider := cfg
	wider.MaxVMs = 3
	if err := attestor.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	mustLaunch(t, attestor, "vm3", measurementOne)
	stats := attestor.Stats()
	if stats.Launched != 3 || stats.Rejected != 5 || stats.VMs != 3 || stats.PolicyGeneration != 2 {
		t.Fatalf("Stats() = %+v, want three launches and five rejections", stats)
	}
	if got := attestor.Summary(); got != (impl.Summary{
		VMs: 3, Evidence: 0, Verified: 0, Rejected: 0, PolicyGeneration: 2, Revision: 4,
	}) {
		t.Fatalf("Summary() = %+v, want three launched VMs", got)
	}
	if got := attestor.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvidenceBudgetAndExpiry(t *testing.T) {
	cfg := impl.Config{
		MaxVMs:          4,
		MaxEvidence:     2,
		MaxMeasurements: 4,
		MaxScan:         32,
	}
	attestor := impl.NewConfidentialVMAttestor(cfg)
	mustUpdatePolicy(t, attestor, []string{measurementOne}, 1)
	mustLaunch(t, attestor, "vm1", measurementOne)
	mustAttest(t, attestor, "vm1", "n1", 2)
	mustAttest(t, attestor, "vm1", "n2", 2)
	if _, err := attestor.Attest("vm1", "n3", 2); !errors.Is(err, impl.ErrEvidenceLimit) {
		t.Fatalf("Attest past the evidence budget = %v, want ErrEvidenceLimit", err)
	}
	report, err := attestor.ExpireEvidence(1)
	if err != nil {
		t.Fatalf("ExpireEvidence(1): %v", err)
	}
	checkAttestationScan(t, report.Scanned, cfg.MaxScan)
	report.Scanned = 0
	if report != (impl.ExpireReport{Expired: 1, Remaining: 1, Revision: 5}) {
		t.Fatalf("ExpireEvidence(1) = %+v, want one record expired at revision 5", report)
	}
	mustAttest(t, attestor, "vm1", "n3", 2)
	if got := attestor.EvidenceCount(); got != 2 {
		t.Fatalf("EvidenceCount() = %d, want 2 after the expiry and one attestation", got)
	}
	if got := attestor.CachedCount(); got != 2 {
		t.Fatalf("CachedCount() = %d, want 2", got)
	}
	stats := attestor.Stats()
	if stats.Attests != 3 || stats.Expiries != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three attestations and one expiry", stats)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsVerdicts(t *testing.T) {
	source := newAttestor(t)
	mustUpdatePolicy(t, source, []string{measurementOne, measurementTwo}, 1)
	mustLaunch(t, source, "vm1", measurementOne)
	mustAttest(t, source, "vm1", "n1", 2)
	mustLaunch(t, source, "vm2", measurementTwo)
	mustAttest(t, source, "vm2", "n2", 2)
	if got := source.Generation(); got != 5 {
		t.Fatalf("Generation() before the snapshot = %d, want 5", got)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewConfidentialVMAttestor(impl.Config{
		MaxVMs:          10,
		MaxEvidence:     12,
		MaxMeasurements: 8,
		MaxScan:         48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testAttestationConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testAttestationConfig())
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.Policy(); got != (impl.PolicyView{PolicyGeneration: 2, Measurements: 2, Revision: 1}) {
		t.Fatalf("Policy() after restore = %+v, want the snapshot policy", got)
	}
	wantAttestationStrings(t, "VMs() after restore", fresh.VMs(), []string{"vm1", "vm2"})
	if got := fresh.EvidenceCount(); got != 2 {
		t.Fatalf("EvidenceCount() after restore = %d, want 2", got)
	}
	if got := fresh.Cache(); got != (impl.CacheView{Entries: 2, Verified: 2, PolicyGeneration: 2, Revision: 5}) {
		t.Fatalf("Cache() after restore = %+v, want the snapshot verdicts", got)
	}
	verdict := mustVerify(t, fresh, "vm1", "n1", 2)
	if !verdict.CacheHit || !verdict.Verified || verdict.Revision != 3 {
		t.Fatalf("VerifyAttestation(vm1, n1) after restore = %+v, want the restored cache hit", verdict)
	}
	if err := fresh.TerminateVM("vm2"); err != nil {
		t.Fatalf("TerminateVM(vm2): %v", err)
	}
	if got := fresh.EvidenceCount(); got != 1 {
		t.Fatalf("EvidenceCount() after termination = %d, want 1", got)
	}
	for i, malformed := range [][]byte{nil, []byte("not-an-attestation-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(malformed); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(malformed), err)
		}
		if got := fresh.Generation(); got != 6 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 6", i, got)
		}
		if got := fresh.EvidenceCount(); got != 1 {
			t.Fatalf("EvidenceCount() after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentAttestationsOnDistinctVMs(t *testing.T) {
	cfg := impl.Config{
		MaxVMs:          6,
		MaxEvidence:     6,
		MaxMeasurements: 4,
		MaxScan:         32,
	}
	attestor := impl.NewConfidentialVMAttestor(cfg)
	mustUpdatePolicy(t, attestor, []string{measurementOne}, 1)
	vms := []string{"vm0", "vm1", "vm2", "vm3", "vm4", "vm5"}
	for _, vmID := range vms {
		mustLaunch(t, attestor, vmID, measurementOne)
	}
	attestFailures := make(chan error, len(vms))
	var attestWG sync.WaitGroup
	for _, vmID := range vms {
		attestWG.Add(1)
		go func(vmID string) {
			defer attestWG.Done()
			if _, err := attestor.Attest(vmID, "nonce-"+vmID, 2); err != nil {
				attestFailures <- err
			}
		}(vmID)
	}
	attestWG.Wait()
	close(attestFailures)
	for err := range attestFailures {
		t.Fatalf("Attest: %v", err)
	}
	verifyFailures := make(chan error, len(vms))
	var verifyWG sync.WaitGroup
	for _, vmID := range vms {
		verifyWG.Add(1)
		go func(vmID string) {
			defer verifyWG.Done()
			view, err := attestor.VerifyAttestation(vmID, "nonce-"+vmID, 2)
			if err != nil {
				verifyFailures <- err
				return
			}
			if !view.CacheHit || !view.Verified {
				verifyFailures <- errors.New("verdict mismatch")
			}
		}(vmID)
	}
	verifyWG.Wait()
	close(verifyFailures)
	for err := range verifyFailures {
		t.Fatalf("VerifyAttestation: %v", err)
	}
	if got := attestor.Summary(); got != (impl.Summary{
		VMs: 6, Evidence: 6, Verified: 6, Rejected: 0, PolicyGeneration: 2, Revision: 13,
	}) {
		t.Fatalf("Summary() = %+v, want six verified attestations", got)
	}
	if got := attestor.Cache(); got != (impl.CacheView{Entries: 6, Verified: 6, PolicyGeneration: 2, Revision: 13}) {
		t.Fatalf("Cache() = %+v, want six cached verdicts", got)
	}
	stats := attestor.Stats()
	if stats.Attests != 6 || stats.Verifies != 6 || stats.CacheHits != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six attestations and six cache hits", stats)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPolicyUpdateAndEvidenceLifecycle(t *testing.T) {
	attestor := newAttestor(t)
	mustUpdatePolicy(t, attestor, []string{measurementOne}, 1)
	mustLaunch(t, attestor, "vm1", measurementOne)
	mustLaunch(t, attestor, "vm2", measurementOne)
	mustAttest(t, attestor, "vm1", "n1", 2)
	mustAttest(t, attestor, "vm2", "n2", 2)
	mustVerify(t, attestor, "vm1", "n1", 2)
	mustVerify(t, attestor, "vm2", "n2", 2)
	second := mustUpdatePolicy(t, attestor, []string{measurementTwo}, 2)
	if second.PolicyGeneration != 3 || second.Revision != 6 {
		t.Fatalf("UpdatePolicy = %+v, want the third policy generation at revision 6", second)
	}
	mustLaunch(t, attestor, "vm3", measurementTwo)
	mustAttest(t, attestor, "vm3", "n3", 3)
	mustVerify(t, attestor, "vm3", "n3", 3)
	if err := attestor.TerminateVM("vm1"); err != nil {
		t.Fatalf("TerminateVM(vm1): %v", err)
	}
	report, err := attestor.ExpireEvidence(1)
	if err != nil {
		t.Fatalf("ExpireEvidence(1): %v", err)
	}
	checkAttestationScan(t, report.Scanned, testAttestationConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.ExpireReport{Expired: 1, Remaining: 1, Revision: 10}) {
		t.Fatalf("ExpireEvidence(1) = %+v, want the older remaining record expired", report)
	}
	if view, ok := attestor.Evidence("vm2", "n2"); ok {
		t.Fatalf("Evidence(vm2, n2) = %+v, want it expired", view)
	}
	if view, ok := attestor.Evidence("vm3", "n3"); !ok || !view.Verified || view.Revision != 8 {
		t.Fatalf("Evidence(vm3, n3) = %+v/%v, want the newest record kept", view, ok)
	}
	if got := attestor.Summary(); got != (impl.Summary{
		VMs: 2, Evidence: 1, Verified: 1, Rejected: 0, PolicyGeneration: 3, Revision: 10,
	}) {
		t.Fatalf("Summary() = %+v, want two VMs over one retained record", got)
	}
	stats := attestor.Stats()
	if stats.PolicyUpdates != 2 || stats.Launched != 3 || stats.Terminated != 1 ||
		stats.Attests != 3 || stats.Verifies != 3 || stats.Expiries != 1 {
		t.Fatalf("Stats() = %+v, want two policy updates and three attestations", stats)
	}
	if err := attestor.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

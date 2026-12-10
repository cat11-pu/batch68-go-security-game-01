package task

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-sriov-vf-guard"
)

func testSRIOVConfig() impl.Config {
	return impl.Config{
		MaxPFs:          4,
		MaxVFsPerPF:     4,
		MaxVLANsPerVF:   4,
		MaxTrustedPerPF: 2,
		MaxScan:         32,
	}
}

func newSRIOVGuard(t *testing.T) *impl.SRIOVVFGuard {
	t.Helper()
	return impl.NewSRIOVVFGuard(testSRIOVConfig())
}

func mustPF(t *testing.T, guard *impl.SRIOVVFGuard, pf string) impl.PFView {
	t.Helper()
	view, err := guard.AddPF(pf)
	if err != nil {
		t.Fatalf("AddPF(%s): %v", pf, err)
	}
	return view
}

func mustVF(t *testing.T, guard *impl.SRIOVVFGuard, pf string, index int) impl.VFView {
	t.Helper()
	view, err := guard.AddVF(pf, index)
	if err != nil {
		t.Fatalf("AddVF(%s, %d): %v", pf, index, err)
	}
	return view
}

func mustConfigureVF(t *testing.T, guard *impl.SRIOVVFGuard, pf string, index int, mac string, vlans []uint16, spoofCheck, trusted bool, expectedGen uint64) impl.VFView {
	t.Helper()
	view, err := guard.ConfigureVF(pf, index, mac, vlans, spoofCheck, trusted, expectedGen)
	if err != nil {
		t.Fatalf("ConfigureVF(%s, %d, %s, %v, %t, %t, %d): %v", pf, index, mac, vlans, spoofCheck, trusted, expectedGen, err)
	}
	return view
}

func mustFrame(t *testing.T, guard *impl.SRIOVVFGuard, pf string, index int, mac string, vlan uint16, generation uint64) impl.FrameReceipt {
	t.Helper()
	receipt, err := guard.CheckFrame(pf, index, mac, vlan, generation)
	if err != nil {
		t.Fatalf("CheckFrame(%s, %d, %s, %d, %d): %v", pf, index, mac, vlan, generation, err)
	}
	checkSRIOVScan(t, receipt.Scanned, guard.Config().MaxScan)
	return receipt
}

func checkSRIOVScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func sameVF(a, b impl.VFView) bool {
	return a.PF == b.PF &&
		a.Index == b.Index &&
		a.MAC == b.MAC &&
		a.Enabled == b.Enabled &&
		a.Trusted == b.Trusted &&
		a.SpoofCheck == b.SpoofCheck &&
		a.Generation == b.Generation &&
		slices.Equal(a.VLANs, b.VLANs)
}

func TestNewGuardReportsEmptyShape(t *testing.T) {
	guard := impl.NewSRIOVVFGuard(testSRIOVConfig())
	if got := guard.Config(); got != testSRIOVConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testSRIOVConfig())
	}
	if got := guard.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := guard.PFCount(); got != 0 {
		t.Fatalf("PFCount() = %d, want 0", got)
	}
	if got := guard.PFs(); len(got) != 0 {
		t.Fatalf("PFs() = %v, want none", got)
	}
	if view, ok := guard.PF("pf1"); ok || view.PF != "" {
		t.Fatalf("PF(pf1) = %+v/%v, want none", view, ok)
	}
	if got := guard.VFCount("pf1"); got != 0 {
		t.Fatalf("VFCount(pf1) = %d, want 0", got)
	}
	if got := guard.VFs("pf1"); len(got) != 0 {
		t.Fatalf("VFs(pf1) = %v, want none", got)
	}
	if view, ok := guard.VF("pf1", 1); ok || view.Index != 0 {
		t.Fatalf("VF(pf1, 1) = %+v/%v, want none", view, ok)
	}
	if view, ok := guard.MACOwner("pf1", "02:00:00:00:00:01"); ok || view.MAC != "" {
		t.Fatalf("MACOwner = %+v/%v, want none", view, ok)
	}
	if got := guard.VLANMembers("pf1", 100); len(got) != 0 {
		t.Fatalf("VLANMembers(pf1, 100) = %v, want none", got)
	}
	if got := guard.TrustedCount("pf1"); got != 0 {
		t.Fatalf("TrustedCount(pf1) = %d, want 0", got)
	}
	if got := guard.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := guard.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := guard.LastFrame(); got != (impl.FrameReceipt{}) {
		t.Fatalf("LastFrame() = %+v, want zero", got)
	}
	if got := guard.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate() on an empty guard: %v", err)
	}
}

func TestConfigureAcceptsShrink(t *testing.T) {
	guard := newSRIOVGuard(t)
	mustPF(t, guard, "pf1")
	for index := 1; index <= 4; index++ {
		mustVF(t, guard, "pf1", index)
	}
	shrink := testSRIOVConfig()
	shrink.MaxVFsPerPF = 3
	if err := guard.Configure(shrink); err != nil {
		t.Fatalf("Configure with a smaller virtual-function cap: %v", err)
	}
	if got := guard.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := guard.VFCount("pf1"); got != 4 {
		t.Fatalf("VFCount(pf1) = %d, want the existing virtual functions kept", got)
	}
	if _, err := guard.AddVF("pf1", 5); !errors.Is(err, impl.ErrVFLimit) {
		t.Fatalf("AddVF past the shrunken cap = %v, want ErrVFLimit", err)
	}
	if err := guard.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testSRIOVConfig()
	negative.MaxTrustedPerPF = -1
	if err := guard.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative trust cap = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxPFs:          6,
		MaxVFsPerPF:     6,
		MaxVLANsPerVF:   6,
		MaxTrustedPerPF: 4,
		MaxScan:         40,
	}
	if err := guard.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustVF(t, guard, "pf1", 5)
	stats := guard.Stats()
	if stats.PFs != 1 || stats.VFs != 5 || stats.Rejected != 3 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one pf over five virtual functions", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddPFAndVF(t *testing.T) {
	guard := newSRIOVGuard(t)
	pf := mustPF(t, guard, "pf1")
	if pf != (impl.PFView{PF: "pf1", AllowTrust: true}) {
		t.Fatalf("AddPF(pf1) = %+v, want a fresh physical function", pf)
	}
	vf := mustVF(t, guard, "pf1", 1)
	if !sameVF(vf, impl.VFView{PF: "pf1", Index: 1, Enabled: true, SpoofCheck: true, Generation: 1}) {
		t.Fatalf("AddVF(pf1, 1) = %+v, want an enabled generation-one function", vf)
	}
	if got, ok := guard.VF("pf1", 1); !ok || !sameVF(got, vf) {
		t.Fatalf("VF(pf1, 1) = %+v/%v, want the registered function", got, ok)
	}
	if got := guard.VFs("pf1"); len(got) != 1 || !sameVF(got[0], vf) {
		t.Fatalf("VFs(pf1) = %+v, want one function", got)
	}
	if got := guard.TrustedCount("pf1"); got != 0 {
		t.Fatalf("TrustedCount(pf1) = %d, want 0", got)
	}
	if view, ok := guard.MACOwner("pf1", "02:00:00:00:00:01"); ok || view.MAC != "" {
		t.Fatalf("MACOwner = %+v/%v, want no assigned mac", view, ok)
	}
	if got := guard.VLANMembers("pf1", 100); len(got) != 0 {
		t.Fatalf("VLANMembers(pf1, 100) = %v, want none", got)
	}
	if got := guard.Summary(); got != (impl.Summary{PFs: 1, VFs: 1, Enabled: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one enabled function", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureVFUpdatesFilters(t *testing.T) {
	guard := newSRIOVGuard(t)
	mustPF(t, guard, "pf1")
	mustVF(t, guard, "pf1", 1)
	mustVF(t, guard, "pf1", 2)
	first := mustConfigureVF(t, guard, "pf1", 1, "02:00:00:00:00:01", []uint16{100, 200}, true, false, 1)
	if !sameVF(first, impl.VFView{
		PF: "pf1", Index: 1, MAC: "02:00:00:00:00:01", VLANs: []uint16{100, 200},
		Enabled: true, SpoofCheck: true, Generation: 1,
	}) {
		t.Fatalf("ConfigureVF(pf1, 1) = %+v, want the assigned filters", first)
	}
	if view, ok := guard.MACOwner("pf1", "02:00:00:00:00:01"); !ok || view != (impl.MACOwnerView{
		PF: "pf1", MAC: "02:00:00:00:00:01", Index: 1,
	}) {
		t.Fatalf("MACOwner = %+v/%v, want the first function", view, ok)
	}
	if got := guard.VLANMembers("pf1", 100); !slices.Equal(got, []int{1}) {
		t.Fatalf("VLANMembers(pf1, 100) = %v, want the first function", got)
	}
	second := mustConfigureVF(t, guard, "pf1", 2, "02:00:00:00:00:02", []uint16{100}, true, false, 1)
	if second.Index != 2 || len(second.VLANs) != 1 {
		t.Fatalf("ConfigureVF(pf1, 2) = %+v, want the second function", second)
	}
	if got := guard.VLANMembers("pf1", 100); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("VLANMembers(pf1, 100) = %v, want both functions", got)
	}
	if view, ok := guard.PF("pf1"); !ok || view.MACs != 2 || view.VLANs != 2 || view.VFs != 2 {
		t.Fatalf("PF(pf1) = %+v/%v, want two macs over two vlans", view, ok)
	}
	if got := guard.Summary(); got != (impl.Summary{
		PFs: 1, VFs: 2, Enabled: 2, Trusted: 0, MACs: 2, VLANs: 2, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want two configured functions", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckFrameEnforcesSpoofAndVLAN(t *testing.T) {
	guard := newSRIOVGuard(t)
	mustPF(t, guard, "pf1")
	mustVF(t, guard, "pf1", 1)
	mustConfigureVF(t, guard, "pf1", 1, "02:00:00:00:00:01", []uint16{100}, true, false, 1)
	receipt := mustFrame(t, guard, "pf1", 1, "02:00:00:00:00:01", 100, 1)
	receipt.Scanned = 0
	if receipt != (impl.FrameReceipt{
		PF: "pf1", Index: 1, MAC: "02:00:00:00:00:01", VLAN: 100, Generation: 1, Revision: 4,
	}) {
		t.Fatalf("CheckFrame = %+v, want the assigned source accepted", receipt)
	}
	if _, err := guard.CheckFrame("pf1", 1, "02:00:00:00:00:09", 100, 1); !errors.Is(err, impl.ErrSpoof) {
		t.Fatalf("frame from a foreign mac = %v, want ErrSpoof", err)
	}
	if _, err := guard.CheckFrame("pf1", 1, "02:00:00:00:00:01", 200, 1); !errors.Is(err, impl.ErrSpoof) {
		t.Fatalf("frame on a foreign vlan = %v, want ErrSpoof", err)
	}
	if _, err := guard.CheckFrame("pf1", 1, "02:00:00:00:00:01", 100, 2); !errors.Is(err, impl.ErrVFGeneration) {
		t.Fatalf("frame under another generation = %v, want ErrVFGeneration", err)
	}
	mustConfigureVF(t, guard, "pf1", 1, "02:00:00:00:00:01", []uint16{100}, true, true, 1)
	trusted := mustFrame(t, guard, "pf1", 1, "02:00:00:00:00:07", 200, 1)
	if trusted.Index != 1 || !trusted.Trusted || trusted.Revision != 6 {
		t.Fatalf("trusted frame = %+v, want the trust bit to skip the source checks", trusted)
	}
	if _, err := guard.DisableVF("pf1", 1, 1); err != nil {
		t.Fatalf("DisableVF(pf1, 1, 1): %v", err)
	}
	if _, err := guard.CheckFrame("pf1", 1, "02:00:00:00:00:01", 100, 1); !errors.Is(err, impl.ErrVFDisabled) {
		t.Fatalf("frame on a disabled function = %v, want ErrVFDisabled", err)
	}
	stats := guard.Stats()
	if stats.Frames != 2 || stats.Spoofs != 2 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want two frames, two spoofs and four rejections", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResetVFClearsFiltersAndGeneration(t *testing.T) {
	guard := newSRIOVGuard(t)
	mustPF(t, guard, "pf1")
	mustVF(t, guard, "pf1", 1)
	mustConfigureVF(t, guard, "pf1", 1, "02:00:00:00:00:01", []uint16{100, 200}, true, false, 1)
	report, err := guard.ResetVF("pf1", 1, 1)
	if err != nil {
		t.Fatalf("ResetVF(pf1, 1, 1): %v", err)
	}
	if report != (impl.ResetReport{PF: "pf1", Index: 1, Generation: 2, MACs: 1, VLANs: 2, Revision: 4}) {
		t.Fatalf("ResetVF = %+v, want the filters released at generation two", report)
	}
	if view, ok := guard.VF("pf1", 1); !ok || !sameVF(view, impl.VFView{
		PF: "pf1", Index: 1, Enabled: false, SpoofCheck: true, Generation: 2,
	}) {
		t.Fatalf("VF(pf1, 1) = %+v/%v, want a disabled generation-two function", view, ok)
	}
	if _, err := guard.CheckFrame("pf1", 1, "02:00:00:00:00:01", 100, 1); !errors.Is(err, impl.ErrVFDisabled) {
		t.Fatalf("frame after the reset = %v, want ErrVFDisabled", err)
	}
	enabled, err := guard.EnableVF("pf1", 1, 2)
	if err != nil {
		t.Fatalf("EnableVF(pf1, 1, 2): %v", err)
	}
	if !enabled.Enabled || enabled.Generation != 2 {
		t.Fatalf("EnableVF = %+v, want the generation-two function enabled", enabled)
	}
	if _, err := guard.CheckFrame("pf1", 1, "02:00:00:00:00:01", 100, 1); !errors.Is(err, impl.ErrVFGeneration) {
		t.Fatalf("frame under the previous generation = %v, want ErrVFGeneration", err)
	}
	if got := guard.Stats().Resets; got != 1 {
		t.Fatalf("Stats().Resets = %d, want 1", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTrustPolicyReconcilesWithTable(t *testing.T) {
	guard := newSRIOVGuard(t)
	mustPF(t, guard, "pf1")
	mustVF(t, guard, "pf1", 1)
	report, err := guard.SetTrustPolicy("pf1", false)
	if err != nil {
		t.Fatalf("SetTrustPolicy(pf1, false): %v", err)
	}
	if report != (impl.TrustReport{PF: "pf1", AllowTrust: false, Trusted: 0, Revision: 3}) {
		t.Fatalf("SetTrustPolicy = %+v, want the trust bit disabled", report)
	}
	if _, err := guard.ConfigureVF("pf1", 1, "02:00:00:00:00:01", []uint16{100}, true, true, 1); !errors.Is(err, impl.ErrTrustDisabled) {
		t.Fatalf("ConfigureVF with trust while the policy forbids it = %v, want ErrTrustDisabled", err)
	}
	if _, err := guard.SetTrustPolicy("pf1", true); err != nil {
		t.Fatalf("SetTrustPolicy(pf1, true): %v", err)
	}
	trusted := mustConfigureVF(t, guard, "pf1", 1, "02:00:00:00:00:01", []uint16{100}, true, true, 1)
	if !trusted.Trusted {
		t.Fatalf("ConfigureVF with trust = %+v, want the trust bit set", trusted)
	}
	if _, err := guard.SetTrustPolicy("pf1", false); !errors.Is(err, impl.ErrTrustInUse) {
		t.Fatalf("SetTrustPolicy while a trusted function exists = %v, want ErrTrustInUse", err)
	}
	if view, ok := guard.PF("pf1"); !ok || !view.AllowTrust || view.Trusted != 1 {
		t.Fatalf("PF(pf1) = %+v/%v, want the policy and the table in step", view, ok)
	}
	stats := guard.Stats()
	if stats.Configured != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one configuration and two rejections", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedArguments(t *testing.T) {
	guard := newSRIOVGuard(t)
	if _, err := guard.AddPF(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddPF with an empty identifier = %v, want ErrArgument", err)
	}
	mustPF(t, guard, "pf1")
	if _, err := guard.AddPF("pf1"); !errors.Is(err, impl.ErrDuplicatePF) {
		t.Fatalf("repeated AddPF = %v, want ErrDuplicatePF", err)
	}
	if _, err := guard.AddVF("ghost", 1); !errors.Is(err, impl.ErrUnknownPF) {
		t.Fatalf("AddVF on an unknown physical function = %v, want ErrUnknownPF", err)
	}
	if _, err := guard.AddVF("pf1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddVF with index zero = %v, want ErrArgument", err)
	}
	if _, err := guard.AddVF("pf1", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddVF with a negative index = %v, want ErrArgument", err)
	}
	mustVF(t, guard, "pf1", 1)
	if _, err := guard.AddVF("pf1", 1); !errors.Is(err, impl.ErrDuplicateVF) {
		t.Fatalf("repeated AddVF = %v, want ErrDuplicateVF", err)
	}
	if _, err := guard.ConfigureVF("ghost", 1, "02:00:00:00:00:01", nil, true, false, 1); !errors.Is(err, impl.ErrUnknownPF) {
		t.Fatalf("ConfigureVF on an unknown physical function = %v, want ErrUnknownPF", err)
	}
	if _, err := guard.ConfigureVF("pf1", 9, "02:00:00:00:00:01", nil, true, false, 1); !errors.Is(err, impl.ErrUnknownVF) {
		t.Fatalf("ConfigureVF on an unknown function = %v, want ErrUnknownVF", err)
	}
	if _, err := guard.ConfigureVF("pf1", 1, "", nil, true, false, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ConfigureVF with an empty mac = %v, want ErrArgument", err)
	}
	if _, err := guard.ConfigureVF("pf1", 1, "02:00:00:00:00:01", nil, true, false, 2); !errors.Is(err, impl.ErrVFGeneration) {
		t.Fatalf("ConfigureVF under a future generation = %v, want ErrVFGeneration", err)
	}
	if _, err := guard.ConfigureVF("pf1", 1, "02:00:00:00:00:01", []uint16{0}, true, false, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ConfigureVF with vlan zero = %v, want ErrArgument", err)
	}
	if _, err := guard.ConfigureVF("pf1", 1, "02:00:00:00:00:01", []uint16{100, 100}, true, false, 1); !errors.Is(err, impl.ErrDuplicateVLAN) {
		t.Fatalf("ConfigureVF with a repeated vlan = %v, want ErrDuplicateVLAN", err)
	}
	if _, err := guard.EnableVF("pf1", 9, 1); !errors.Is(err, impl.ErrUnknownVF) {
		t.Fatalf("EnableVF on an unknown function = %v, want ErrUnknownVF", err)
	}
	if _, err := guard.DisableVF("pf1", 1, 2); !errors.Is(err, impl.ErrVFGeneration) {
		t.Fatalf("DisableVF under a future generation = %v, want ErrVFGeneration", err)
	}
	if _, err := guard.ResetVF("pf1", 1, 2); !errors.Is(err, impl.ErrVFGeneration) {
		t.Fatalf("ResetVF under a future generation = %v, want ErrVFGeneration", err)
	}
	if _, err := guard.SetTrustPolicy("ghost", true); !errors.Is(err, impl.ErrUnknownPF) {
		t.Fatalf("SetTrustPolicy on an unknown physical function = %v, want ErrUnknownPF", err)
	}
	if _, err := guard.CheckFrame("ghost", 1, "02:00:00:00:00:01", 100, 1); !errors.Is(err, impl.ErrUnknownPF) {
		t.Fatalf("CheckFrame on an unknown physical function = %v, want ErrUnknownPF", err)
	}
	if _, err := guard.ExpireDisabled("ghost"); !errors.Is(err, impl.ErrUnknownPF) {
		t.Fatalf("ExpireDisabled on an unknown physical function = %v, want ErrUnknownPF", err)
	}
	stats := guard.Stats()
	if stats.PFs != 1 || stats.VFs != 1 || stats.Rejected != 18 {
		t.Fatalf("Stats() = %+v, want one pf, one function and eighteen rejections", stats)
	}
	if got := guard.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDuplicateMACAndVLANLimits(t *testing.T) {
	guard := newSRIOVGuard(t)
	mustPF(t, guard, "pf1")
	mustVF(t, guard, "pf1", 1)
	mustVF(t, guard, "pf1", 2)
	mustConfigureVF(t, guard, "pf1", 1, "02:00:00:00:00:01", []uint16{100, 200}, true, false, 1)
	if _, err := guard.ConfigureVF("pf1", 2, "02:00:00:00:00:01", []uint16{100}, true, false, 1); !errors.Is(err, impl.ErrDuplicateMAC) {
		t.Fatalf("ConfigureVF with a taken mac = %v, want ErrDuplicateMAC", err)
	}
	if _, err := guard.ConfigureVF("pf1", 2, "02:00:00:00:00:02", []uint16{100, 200, 300, 400, 500}, true, false, 1); !errors.Is(err, impl.ErrVLANLimit) {
		t.Fatalf("ConfigureVF past the vlan capacity = %v, want ErrVLANLimit", err)
	}
	if _, err := guard.ConfigureVF("pf1", 2, "02:00:00:00:00:02", []uint16{300, 300}, true, false, 1); !errors.Is(err, impl.ErrDuplicateVLAN) {
		t.Fatalf("ConfigureVF with a repeated vlan = %v, want ErrDuplicateVLAN", err)
	}
	second := mustConfigureVF(t, guard, "pf1", 2, "02:00:00:00:00:02", []uint16{100}, true, false, 1)
	if second.MAC != "02:00:00:00:00:02" {
		t.Fatalf("ConfigureVF(pf1, 2) = %+v, want the second mac", second)
	}
	if got := guard.VLANMembers("pf1", 100); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("VLANMembers(pf1, 100) = %v, want both functions", got)
	}
	if got := guard.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireDisabledReclaimsSlots(t *testing.T) {
	guard := newSRIOVGuard(t)
	mustPF(t, guard, "pf1")
	mustVF(t, guard, "pf1", 1)
	mustVF(t, guard, "pf1", 2)
	mustConfigureVF(t, guard, "pf1", 1, "02:00:00:00:00:01", []uint16{100}, true, false, 1)
	if _, err := guard.DisableVF("pf1", 1, 1); err != nil {
		t.Fatalf("DisableVF(pf1, 1, 1): %v", err)
	}
	report, err := guard.ExpireDisabled("pf1")
	if err != nil {
		t.Fatalf("ExpireDisabled(pf1): %v", err)
	}
	checkSRIOVScan(t, report.Scanned, guard.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.ExpireReport{PF: "pf1", Dropped: 1, VFs: 1, Revision: 6}) {
		t.Fatalf("ExpireDisabled = %+v, want the disabled function removed", report)
	}
	if got := guard.VFCount("pf1"); got != 1 {
		t.Fatalf("VFCount(pf1) = %d, want 1", got)
	}
	if view, ok := guard.VF("pf1", 1); ok || view.Index != 0 {
		t.Fatalf("VF(pf1, 1) = %+v/%v, want it removed", view, ok)
	}
	again, err := guard.ExpireDisabled("pf1")
	if err != nil {
		t.Fatalf("repeated ExpireDisabled(pf1): %v", err)
	}
	again.Scanned = 0
	if again != (impl.ExpireReport{PF: "pf1", Dropped: 0, VFs: 1, Revision: 6}) {
		t.Fatalf("repeated ExpireDisabled = %+v, want no change at revision 6", again)
	}
	if got := guard.LastExpire(); got != again {
		t.Fatalf("LastExpire() = %+v, want %+v", got, again)
	}
	if got := guard.Stats().Expired; got != 1 {
		t.Fatalf("Stats().Expired = %d, want 1", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPFVLANAndTrustQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxPFs:          2,
		MaxVFsPerPF:     2,
		MaxVLANsPerVF:   2,
		MaxTrustedPerPF: 1,
		MaxScan:         32,
	}
	guard := impl.NewSRIOVVFGuard(cfg)
	mustPF(t, guard, "pf1")
	mustPF(t, guard, "pf2")
	if _, err := guard.AddPF("pf3"); !errors.Is(err, impl.ErrPFLimit) {
		t.Fatalf("AddPF past the physical-function capacity = %v, want ErrPFLimit", err)
	}
	mustVF(t, guard, "pf1", 1)
	mustVF(t, guard, "pf1", 2)
	if _, err := guard.AddVF("pf1", 3); !errors.Is(err, impl.ErrVFLimit) {
		t.Fatalf("AddVF past the virtual-function capacity = %v, want ErrVFLimit", err)
	}
	mustConfigureVF(t, guard, "pf1", 1, "02:00:00:00:00:01", []uint16{100, 200}, true, false, 1)
	if _, err := guard.ConfigureVF("pf1", 1, "02:00:00:00:00:01", []uint16{100, 200, 300}, true, false, 1); !errors.Is(err, impl.ErrVLANLimit) {
		t.Fatalf("ConfigureVF past the vlan capacity = %v, want ErrVLANLimit", err)
	}
	if _, err := guard.ConfigureVF("pf1", 1, "02:00:00:00:00:01", []uint16{100, 200}, true, true, 1); err != nil {
		t.Fatalf("ConfigureVF with the trust bit: %v", err)
	}
	if _, err := guard.ConfigureVF("pf1", 2, "02:00:00:00:00:02", []uint16{100}, true, true, 1); !errors.Is(err, impl.ErrTrustLimit) {
		t.Fatalf("ConfigureVF past the trusted capacity = %v, want ErrTrustLimit", err)
	}
	if err := guard.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := cfg
	negative.MaxTrustedPerPF = -1
	if err := guard.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative trust cap = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxPFs:          4,
		MaxVFsPerPF:     4,
		MaxVLANsPerVF:   4,
		MaxTrustedPerPF: 4,
		MaxScan:         40,
	}
	if err := guard.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustPF(t, guard, "pf3")
	mustVF(t, guard, "pf1", 3)
	stats := guard.Stats()
	if stats.PFs != 3 || stats.VFs != 3 || stats.Rejected != 6 || stats.TrustedHeld != 1 {
		t.Fatalf("Stats() = %+v, want three functions and six rejections", stats)
	}
	if got := guard.Summary(); got != (impl.Summary{
		PFs: 3, VFs: 3, Enabled: 3, Trusted: 1, MACs: 1, VLANs: 2, Revision: 8,
	}) {
		t.Fatalf("Summary() = %+v, want one trusted function over two vlans", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnFrameAndExpire(t *testing.T) {
	guard := newSRIOVGuard(t)
	max := guard.Config().MaxScan
	mustPF(t, guard, "pf1")
	mustVF(t, guard, "pf1", 1)
	mustConfigureVF(t, guard, "pf1", 1, "02:00:00:00:00:01", []uint16{100}, true, false, 1)
	frame := mustFrame(t, guard, "pf1", 1, "02:00:00:00:00:01", 100, 1)
	checkSRIOVScan(t, frame.Scanned, max)
	if _, err := guard.DisableVF("pf1", 1, 1); err != nil {
		t.Fatalf("DisableVF(pf1, 1, 1): %v", err)
	}
	report, err := guard.ExpireDisabled("pf1")
	if err != nil {
		t.Fatalf("ExpireDisabled(pf1): %v", err)
	}
	checkSRIOVScan(t, report.Scanned, max)
	if got := guard.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := guard.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsGuard(t *testing.T) {
	source := newSRIOVGuard(t)
	mustPF(t, source, "pf1")
	mustPF(t, source, "pf2")
	mustVF(t, source, "pf1", 1)
	mustVF(t, source, "pf1", 2)
	mustVF(t, source, "pf2", 1)
	mustConfigureVF(t, source, "pf1", 1, "02:00:00:00:00:01", []uint16{100, 200}, true, false, 1)
	mustConfigureVF(t, source, "pf1", 2, "02:00:00:00:00:02", []uint16{100}, true, true, 1)
	mustConfigureVF(t, source, "pf2", 1, "02:00:00:00:00:03", []uint16{300}, true, false, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSRIOVVFGuard(impl.Config{
		MaxPFs:          8,
		MaxVFsPerPF:     8,
		MaxVLANsPerVF:   8,
		MaxTrustedPerPF: 8,
		MaxScan:         48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testSRIOVConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after restore = %d, want 8", got)
	}
	if got := fresh.PFCount(); got != 2 {
		t.Fatalf("PFCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.VF("pf1", 1); !ok || !sameVF(view, impl.VFView{
		PF: "pf1", Index: 1, MAC: "02:00:00:00:00:01", VLANs: []uint16{100, 200},
		Enabled: true, SpoofCheck: true, Generation: 1,
	}) {
		t.Fatalf("VF(pf1, 1) after restore = %+v/%v, want the assigned filters", view, ok)
	}
	if view, ok := fresh.VF("pf1", 2); !ok || !view.Trusted {
		t.Fatalf("VF(pf1, 2) after restore = %+v/%v, want the trust bit", view, ok)
	}
	if view, ok := fresh.MACOwner("pf1", "02:00:00:00:00:02"); !ok || view.Index != 2 {
		t.Fatalf("MACOwner after restore = %+v/%v, want the second function", view, ok)
	}
	if got := fresh.VLANMembers("pf1", 100); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("VLANMembers(pf1, 100) after restore = %v, want both functions", got)
	}
	receipt := mustFrame(t, fresh, "pf1", 1, "02:00:00:00:00:01", 100, 1)
	if receipt.Revision != 9 {
		t.Fatalf("CheckFrame after restore = %+v, want revision 9", receipt)
	}
	mustConfigureVF(t, fresh, "pf2", 1, "02:00:00:00:00:04", []uint16{400}, true, false, 1)
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesGuardIntact(t *testing.T) {
	guard := newSRIOVGuard(t)
	mustPF(t, guard, "pf1")
	mustVF(t, guard, "pf1", 1)
	mustConfigureVF(t, guard, "pf1", 1, "02:00:00:00:00:01", []uint16{100}, true, false, 1)
	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-sriov-snapshot"), data[:len(data)/2]} {
		if err := guard.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := guard.VF("pf1", 1); !ok || view.MAC != "02:00:00:00:00:01" || !slices.Equal(view.VLANs, []uint16{100}) {
			t.Fatalf("VF(pf1, 1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if view, ok := guard.MACOwner("pf1", "02:00:00:00:00:01"); !ok || view.Index != 1 {
			t.Fatalf("MACOwner after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := guard.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := guard.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 3", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelFramesOnDistinctPFs(t *testing.T) {
	cfg := testSRIOVConfig()
	cfg.MaxPFs = 8
	guard := impl.NewSRIOVVFGuard(cfg)
	pfs := []string{"pf0", "pf1", "pf2", "pf3", "pf4", "pf5"}
	for i, pf := range pfs {
		mustPF(t, guard, pf)
		mustVF(t, guard, pf, 1)
		mustConfigureVF(t, guard, pf, 1, vfMAC(i), []uint16{uint16(100 + i)}, true, false, 1)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(pfs))
	for i, pf := range pfs {
		wg.Add(1)
		go func(index int, id string) {
			defer wg.Done()
			if _, err := guard.CheckFrame(id, 1, vfMAC(index), uint16(100+index), 1); err != nil {
				failures <- err
			}
		}(i, pf)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("CheckFrame: %v", err)
	}
	if got := guard.Stats().Frames; got != 6 {
		t.Fatalf("Stats().Frames = %d, want 6", got)
	}
	if got := guard.Summary(); got != (impl.Summary{
		PFs: 6, VFs: 6, Enabled: 6, Trusted: 0, MACs: 6, VLANs: 6, Revision: 24,
	}) {
		t.Fatalf("Summary() = %+v, want six functions over six filters", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func vfMAC(index int) string {
	return "02:00:00:00:00:0" + strconv.Itoa(index+1)
}

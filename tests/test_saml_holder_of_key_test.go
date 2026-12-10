package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-saml-holder-of-key"
)

const (
	hokAudienceOne = "https://sp1.example.com/acs"
	hokAudienceTwo = "https://sp2.example.com/acs"
)

func testHOKConfig() impl.Config {
	return impl.Config{
		MaxIDPs:       4,
		MaxDevices:    6,
		MaxAssertions: 8,
		MaxUsed:       4,
		MaxKeyHistory: 3,
		MaxScan:       32,
	}
}

func newHOKGuard(t *testing.T) *impl.HolderOfKeyAssertionGuard {
	t.Helper()
	return impl.NewHolderOfKeyAssertionGuard(testHOKConfig())
}

func mustRegisterIDP(t *testing.T, guard *impl.HolderOfKeyAssertionGuard, idpid, keyID string) impl.IDPView {
	t.Helper()
	view, err := guard.RegisterIDP(idpid, keyID)
	if err != nil {
		t.Fatalf("RegisterIDP(%s): %v", idpid, err)
	}
	return view
}

func mustRotateIDPKey(t *testing.T, guard *impl.HolderOfKeyAssertionGuard, idpid, keyID string, generation uint64) impl.KeyRotation {
	t.Helper()
	rotation, err := guard.RotateIDPKey(idpid, keyID, generation)
	if err != nil {
		t.Fatalf("RotateIDPKey(%s, %d): %v", idpid, generation, err)
	}
	return rotation
}

func mustRegisterDevice(t *testing.T, guard *impl.HolderOfKeyAssertionGuard, deviceID, subject, audience, keyID string) impl.DeviceView {
	t.Helper()
	view, err := guard.RegisterDevice(deviceID, subject, audience, keyID)
	if err != nil {
		t.Fatalf("RegisterDevice(%s): %v", deviceID, err)
	}
	return view
}

func mustReceive(t *testing.T, guard *impl.HolderOfKeyAssertionGuard, assertionID, idpid, deviceID, audience string, generation uint64) impl.AssertionView {
	t.Helper()
	view, err := guard.ReceiveAssertion(assertionID, idpid, deviceID, audience, generation)
	if err != nil {
		t.Fatalf("ReceiveAssertion(%s): %v", assertionID, err)
	}
	return view
}

func mustBegin(t *testing.T, guard *impl.HolderOfKeyAssertionGuard, assertionID, deviceID string, generation uint64) impl.BeginView {
	t.Helper()
	view, err := guard.BeginConsume(assertionID, deviceID, generation)
	if err != nil {
		t.Fatalf("BeginConsume(%s): %v", assertionID, err)
	}
	if view.BeginID == "" {
		t.Fatalf("BeginConsume(%s) returned an empty handle", assertionID)
	}
	return view
}

func mustCommit(t *testing.T, guard *impl.HolderOfKeyAssertionGuard, begin impl.BeginView, generation uint64) impl.ConsumeReceipt {
	t.Helper()
	receipt, err := guard.CommitConsume(begin.BeginID, generation)
	if err != nil {
		t.Fatalf("CommitConsume(%s): %v", begin.BeginID, err)
	}
	return receipt
}

func checkHOKScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantHOKStrings(t *testing.T, what string, got, want []string) {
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

func TestNewHOKGuardReportsEmptyState(t *testing.T) {
	guard := impl.NewHolderOfKeyAssertionGuard(testHOKConfig())
	if got := guard.Config(); got != testHOKConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testHOKConfig())
	}
	if got := guard.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := guard.IDPCount(); got != 0 {
		t.Fatalf("IDPCount() = %d, want 0", got)
	}
	if got := guard.IDPs(); len(got) != 0 {
		t.Fatalf("IDPs() = %v, want none", got)
	}
	if view, ok := guard.IDP("idp1"); ok || view.IDPID != "" {
		t.Fatalf("IDP(idp1) = %+v/%v, want no provider", view, ok)
	}
	if got := guard.KeyHistory("idp1"); len(got) != 0 {
		t.Fatalf("KeyHistory(idp1) = %v, want none", got)
	}
	if got := guard.DeviceCount(); got != 0 {
		t.Fatalf("DeviceCount() = %d, want 0", got)
	}
	if got := guard.Devices(); len(got) != 0 {
		t.Fatalf("Devices() = %v, want none", got)
	}
	if view, ok := guard.Device("d1"); ok || view.DeviceID != "" {
		t.Fatalf("Device(d1) = %+v/%v, want no device", view, ok)
	}
	if got := guard.AssertionCount(); got != 0 {
		t.Fatalf("AssertionCount() = %d, want 0", got)
	}
	if got := guard.Assertions(); len(got) != 0 {
		t.Fatalf("Assertions() = %v, want none", got)
	}
	if view, ok := guard.Assertion("a1"); ok || view.AssertionID != "" {
		t.Fatalf("Assertion(a1) = %+v/%v, want no assertion", view, ok)
	}
	if got := guard.PendingBegins(); got != 0 {
		t.Fatalf("PendingBegins() = %d, want 0", got)
	}
	if view, ok := guard.Begin("b1"); ok || view.BeginID != "" {
		t.Fatalf("Begin(b1) = %+v/%v, want no begin", view, ok)
	}
	if got := guard.ConsumedCount(); got != 0 {
		t.Fatalf("ConsumedCount() = %d, want 0", got)
	}
	if view, ok := guard.Used("a1"); ok || view.AssertionID != "" {
		t.Fatalf("Used(a1) = %+v/%v, want no marker", view, ok)
	}
	if got := guard.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := guard.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := guard.LastConsume(); got != (impl.ConsumeReceipt{}) {
		t.Fatalf("LastConsume() = %+v, want zero", got)
	}
	if got := guard.LastRotation(); got != (impl.KeyRotation{}) {
		t.Fatalf("LastRotation() = %+v, want zero", got)
	}
	if got := guard.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate() on an empty guard: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	guard := newHOKGuard(t)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	mustRegisterIDP(t, guard, "idp2", "key-g2")
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	original := guard.Config()
	for _, cfg := range []impl.Config{
		{},
		{MaxIDPs: -1, MaxDevices: 6, MaxAssertions: 8, MaxUsed: 4, MaxKeyHistory: 3, MaxScan: 32},
		{MaxIDPs: 4, MaxDevices: 0, MaxAssertions: 8, MaxUsed: 4, MaxKeyHistory: 3, MaxScan: 32},
		{MaxIDPs: 4, MaxDevices: 6, MaxAssertions: 0, MaxUsed: 4, MaxKeyHistory: 3, MaxScan: 32},
		{MaxIDPs: 4, MaxDevices: 6, MaxAssertions: 8, MaxUsed: 0, MaxKeyHistory: 3, MaxScan: 32},
		{MaxIDPs: 4, MaxDevices: 6, MaxAssertions: 8, MaxUsed: 4, MaxKeyHistory: 0, MaxScan: 32},
		{MaxIDPs: 4, MaxDevices: 6, MaxAssertions: 8, MaxUsed: 4, MaxKeyHistory: 3, MaxScan: 0},
		{MaxIDPs: 1, MaxDevices: 6, MaxAssertions: 8, MaxUsed: 4, MaxKeyHistory: 3, MaxScan: 32},
	} {
		if err := guard.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	if got := guard.Config(); got != original {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, original)
	}
	wider := impl.Config{
		MaxIDPs:       5,
		MaxDevices:    8,
		MaxAssertions: 10,
		MaxUsed:       6,
		MaxKeyHistory: 4,
		MaxScan:       48,
	}
	if err := guard.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if got := guard.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	mustRegisterIDP(t, guard, "idp3", "key-g3")
	stats := guard.Stats()
	if stats.IDPsRegistered != 3 || stats.DevicesRegistered != 1 || stats.Rejected != 8 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three providers and eight rejections", stats)
	}
	if got := guard.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterIDPsAndDevices(t *testing.T) {
	guard := newHOKGuard(t)
	idp := mustRegisterIDP(t, guard, "idp1", "key-g1")
	if idp != (impl.IDPView{IDPID: "idp1", KeyID: "key-g1", KeyGeneration: 1, Retired: 0, Revision: 1}) {
		t.Fatalf("RegisterIDP(idp1) = %+v, want the first key generation at revision 1", idp)
	}
	mustRegisterIDP(t, guard, "idp2", "key-g2")
	wantHOKStrings(t, "IDPs()", guard.IDPs(), []string{"idp1", "idp2"})
	if got := guard.IDPCount(); got != 2 {
		t.Fatalf("IDPCount() = %d, want 2", got)
	}
	if got := guard.KeyHistory("idp1"); len(got) != 0 {
		t.Fatalf("KeyHistory(idp1) = %v, want none", got)
	}
	device := mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	if device != (impl.DeviceView{
		DeviceID: "d1", Subject: "alice", Audience: hokAudienceOne, KeyID: "key-d1", KeyGeneration: 1, Revision: 3,
	}) {
		t.Fatalf("RegisterDevice(d1) = %+v, want the first holder key at revision 3", device)
	}
	mustRegisterDevice(t, guard, "d2", "bob", hokAudienceTwo, "key-d2")
	wantHOKStrings(t, "Devices()", guard.Devices(), []string{"d1", "d2"})
	if got := guard.DeviceCount(); got != 2 {
		t.Fatalf("DeviceCount() = %d, want 2", got)
	}
	if got := guard.Summary(); got != (impl.Summary{IDPs: 2, Devices: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two providers and two devices", got)
	}
	stats := guard.Stats()
	if stats.IDPsRegistered != 2 || stats.DevicesRegistered != 2 || stats.Rejected != 0 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two providers and two devices", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReceiveBeginAndCommitAssertion(t *testing.T) {
	guard := newHOKGuard(t)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	assertion := mustReceive(t, guard, "a1", "idp1", "d1", hokAudienceOne, 1)
	if assertion != (impl.AssertionView{
		AssertionID: "a1", IDPID: "idp1", DeviceID: "d1", Subject: "alice",
		Audience: hokAudienceOne, KeyGeneration: 1, Consumed: false, Revision: 3,
	}) {
		t.Fatalf("ReceiveAssertion(a1) = %+v, want an open assertion at revision 3", assertion)
	}
	begin := mustBegin(t, guard, "a1", "d1", 1)
	if begin != (impl.BeginView{
		BeginID: begin.BeginID, AssertionID: "a1", DeviceID: "d1", KeyGeneration: 1, Revision: 4,
	}) {
		t.Fatalf("BeginConsume(a1) = %+v, want an open phase at revision 4", begin)
	}
	if view, ok := guard.Begin(begin.BeginID); !ok || view != begin {
		t.Fatalf("Begin() = %+v/%v, want %+v", view, ok, begin)
	}
	if got := guard.PendingBegins(); got != 1 {
		t.Fatalf("PendingBegins() = %d, want 1", got)
	}
	receipt := mustCommit(t, guard, begin, 1)
	if receipt != (impl.ConsumeReceipt{
		AssertionID: "a1", BeginID: begin.BeginID, IDPID: "idp1", DeviceID: "d1",
		Subject: "alice", Audience: hokAudienceOne, KeyGeneration: 1, Revision: 5,
	}) {
		t.Fatalf("CommitConsume(a1) = %+v, want the assertion consumed at revision 5", receipt)
	}
	if got := guard.LastConsume(); got != receipt {
		t.Fatalf("LastConsume() = %+v, want %+v", got, receipt)
	}
	if view, ok := guard.Assertion("a1"); !ok || !view.Consumed || view.Revision != 5 {
		t.Fatalf("Assertion(a1) = %+v/%v, want it consumed at revision 5", view, ok)
	}
	if view, ok := guard.Used("a1"); !ok || view != (impl.UsedView{
		AssertionID: "a1", DeviceID: "d1", KeyGeneration: 1, Revision: 5,
	}) {
		t.Fatalf("Used(a1) = %+v/%v, want the consumed marker", view, ok)
	}
	if got := guard.ConsumedCount(); got != 1 {
		t.Fatalf("ConsumedCount() = %d, want 1", got)
	}
	if got := guard.PendingBegins(); got != 0 {
		t.Fatalf("PendingBegins() = %d, want 0", got)
	}
	if got := guard.Summary(); got != (impl.Summary{
		IDPs: 1, Devices: 1, Assertions: 1, Begins: 0, Used: 1, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want one consumed assertion", got)
	}
	stats := guard.Stats()
	if stats.IDPsRegistered != 1 || stats.DevicesRegistered != 1 || stats.AssertionsReceived != 1 ||
		stats.Begins != 1 || stats.Commits != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one received assertion and one consumption", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateIDPKeyAdvancesGeneration(t *testing.T) {
	guard := newHOKGuard(t)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	mustReceive(t, guard, "a1", "idp1", "d1", hokAudienceOne, 1)
	rotation := mustRotateIDPKey(t, guard, "idp1", "key-g2", 1)
	if rotation != (impl.KeyRotation{
		IDPID: "idp1", KeyID: "key-g2", KeyGeneration: 2, Retired: "key-g1", Revision: 4,
	}) {
		t.Fatalf("RotateIDPKey = %+v, want the second generation at revision 4", rotation)
	}
	if got := guard.LastRotation(); got != rotation {
		t.Fatalf("LastRotation() = %+v, want %+v", got, rotation)
	}
	wantHOKStrings(t, "KeyHistory(idp1)", guard.KeyHistory("idp1"), []string{"key-g1"})
	if view, ok := guard.IDP("idp1"); !ok || view.KeyGeneration != 2 || view.KeyID != "key-g2" || view.Retired != 1 {
		t.Fatalf("IDP(idp1) = %+v/%v, want the second key generation", view, ok)
	}
	second := mustReceive(t, guard, "a2", "idp1", "d1", hokAudienceOne, 2)
	if second.KeyGeneration != 2 || second.Revision != 5 {
		t.Fatalf("ReceiveAssertion(a2) = %+v, want generation 2 at revision 5", second)
	}
	begin := mustBegin(t, guard, "a2", "d1", 2)
	receipt := mustCommit(t, guard, begin, 2)
	if receipt.KeyGeneration != 2 || receipt.Revision != 7 {
		t.Fatalf("CommitConsume(a2) = %+v, want generation 2 at revision 7", receipt)
	}
	stats := guard.Stats()
	if stats.KeyRotations != 1 || stats.AssertionsReceived != 2 || stats.Begins != 1 || stats.Commits != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one rotation and one new consumption", stats)
	}
	if got := guard.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRebindDeviceKeyAdvancesGeneration(t *testing.T) {
	guard := newHOKGuard(t)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	rebound, err := guard.RebindDeviceKey("d1", "key-d2", 1)
	if err != nil {
		t.Fatalf("RebindDeviceKey: %v", err)
	}
	if rebound != (impl.DeviceView{
		DeviceID: "d1", Subject: "alice", Audience: hokAudienceOne, KeyID: "key-d2", KeyGeneration: 2, Revision: 3,
	}) {
		t.Fatalf("RebindDeviceKey = %+v, want the second holder key at revision 3", rebound)
	}
	mustReceive(t, guard, "a1", "idp1", "d1", hokAudienceOne, 1)
	begin := mustBegin(t, guard, "a1", "d1", 1)
	receipt := mustCommit(t, guard, begin, 1)
	if receipt.Revision != 6 {
		t.Fatalf("CommitConsume(a1) = %+v, want revision 6", receipt)
	}
	if view, ok := guard.Device("d1"); !ok || view.KeyGeneration != 2 || view.Assertions != 1 || view.Revision != 4 {
		t.Fatalf("Device(d1) = %+v/%v, want one assertion under the second holder key", view, ok)
	}
	stats := guard.Stats()
	if stats.KeyRebinds != 1 || stats.AssertionsReceived != 1 || stats.Commits != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one rebind and one consumption", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepConsumedKeepsFreshMarkers(t *testing.T) {
	guard := newHOKGuard(t)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	mustRegisterDevice(t, guard, "d2", "bob", hokAudienceTwo, "key-d2")
	mustReceive(t, guard, "a1", "idp1", "d1", hokAudienceOne, 1)
	mustReceive(t, guard, "a2", "idp1", "d1", hokAudienceOne, 1)
	mustReceive(t, guard, "a3", "idp1", "d2", hokAudienceTwo, 1)
	for _, assertionID := range []string{"a1", "a2"} {
		begin := mustBegin(t, guard, assertionID, "d1", 1)
		mustCommit(t, guard, begin, 1)
	}
	if got := guard.ConsumedCount(); got != 2 {
		t.Fatalf("ConsumedCount() = %d, want 2", got)
	}
	report, err := guard.SweepConsumed(1)
	if err != nil {
		t.Fatalf("SweepConsumed(1): %v", err)
	}
	checkHOKScan(t, report.Scanned, testHOKConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Swept: 1, Remaining: 1, Revision: 11}) {
		t.Fatalf("SweepConsumed(1) = %+v, want one marker dropped at revision 11", report)
	}
	if got := guard.LastSweep(); got != report {
		t.Fatalf("LastSweep() = %+v, want %+v", got, report)
	}
	if _, ok := guard.Used("a1"); ok {
		t.Fatalf("Used(a1) still reported after the sweep")
	}
	if view, ok := guard.Used("a2"); !ok || view.Revision != 10 {
		t.Fatalf("Used(a2) = %+v/%v, want the newest marker kept", view, ok)
	}
	mustReceive(t, guard, "a4", "idp1", "d1", hokAudienceOne, 1)
	begin := mustBegin(t, guard, "a4", "d1", 1)
	mustCommit(t, guard, begin, 1)
	if got := guard.ConsumedCount(); got != 2 {
		t.Fatalf("ConsumedCount() = %d, want 2 after the new consumption", got)
	}
	stats := guard.Stats()
	if stats.Sweeps != 1 || stats.Begins != 3 || stats.Commits != 3 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one sweep and three consumptions", stats)
	}
	if got := guard.Generation(); got != 14 {
		t.Fatalf("Generation() = %d, want 14", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadRegistration(t *testing.T) {
	guard := newHOKGuard(t)
	if _, err := guard.RegisterIDP("", "key-g1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterIDP with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterIDP("idp1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterIDP with an empty key = %v, want ErrArgument", err)
	}
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	if _, err := guard.RegisterIDP("idp1", "key-g2"); !errors.Is(err, impl.ErrDuplicateIDP) {
		t.Fatalf("repeated RegisterIDP = %v, want ErrDuplicateIDP", err)
	}
	if _, err := guard.RegisterDevice("", "alice", hokAudienceOne, "key-d1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterDevice with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterDevice("d1", "", hokAudienceOne, "key-d1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterDevice with an empty subject = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterDevice("d1", "alice", "", "key-d1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterDevice with an empty audience = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterDevice("d1", "alice", hokAudienceOne, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterDevice with an empty key = %v, want ErrArgument", err)
	}
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	if _, err := guard.RegisterDevice("d1", "alice", hokAudienceOne, "key-d2"); !errors.Is(err, impl.ErrDuplicateDevice) {
		t.Fatalf("repeated RegisterDevice = %v, want ErrDuplicateDevice", err)
	}
	if _, err := guard.ReceiveAssertion("a1", "ghost", "d1", hokAudienceOne, 1); !errors.Is(err, impl.ErrUnknownIDP) {
		t.Fatalf("ReceiveAssertion for an unknown provider = %v, want ErrUnknownIDP", err)
	}
	if _, err := guard.ReceiveAssertion("a1", "idp1", "ghost", hokAudienceOne, 1); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("ReceiveAssertion for an unknown device = %v, want ErrUnknownDevice", err)
	}
	if got := guard.Stats().Rejected; got != 10 {
		t.Fatalf("Stats().Rejected = %d, want 10", got)
	}
	if got := guard.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want the accepted registrations only", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectAssertionBinding(t *testing.T) {
	guard := newHOKGuard(t)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	if _, err := guard.ReceiveAssertion("a1", "idp1", "d1", hokAudienceTwo, 1); !errors.Is(err, impl.ErrAudienceMismatch) {
		t.Fatalf("ReceiveAssertion with another audience = %v, want ErrAudienceMismatch", err)
	}
	if _, err := guard.ReceiveAssertion("a2", "idp1", "d1", hokAudienceOne, 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("ReceiveAssertion with a future key generation = %v, want ErrKeyGeneration", err)
	}
	mustReceive(t, guard, "a1", "idp1", "d1", hokAudienceOne, 1)
	if _, err := guard.ReceiveAssertion("a1", "idp1", "d1", hokAudienceOne, 1); !errors.Is(err, impl.ErrDuplicateAssertion) {
		t.Fatalf("repeated ReceiveAssertion = %v, want ErrDuplicateAssertion", err)
	}
	mustRegisterDevice(t, guard, "d2", "bob", hokAudienceTwo, "key-d2")
	if _, err := guard.BeginConsume("a1", "d2", 1); !errors.Is(err, impl.ErrDeviceKeyMismatch) {
		t.Fatalf("BeginConsume for another device = %v, want ErrDeviceKeyMismatch", err)
	}
	if _, err := guard.BeginConsume("a1", "d1", 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("BeginConsume with a future generation = %v, want ErrKeyGeneration", err)
	}
	if _, err := guard.BeginConsume("ghost", "d1", 1); !errors.Is(err, impl.ErrUnknownAssertion) {
		t.Fatalf("BeginConsume for an unknown assertion = %v, want ErrUnknownAssertion", err)
	}
	if got := guard.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := guard.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBeginAndCommitState(t *testing.T) {
	guard := newHOKGuard(t)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	mustReceive(t, guard, "a1", "idp1", "d1", hokAudienceOne, 1)
	mustReceive(t, guard, "a2", "idp1", "d1", hokAudienceOne, 1)
	first := mustBegin(t, guard, "a1", "d1", 1)
	if _, err := guard.BeginConsume("a1", "d1", 1); !errors.Is(err, impl.ErrDuplicateBegin) {
		t.Fatalf("repeated BeginConsume = %v, want ErrDuplicateBegin", err)
	}
	mustCommit(t, guard, first, 1)
	if _, err := guard.CommitConsume(first.BeginID, 1); !errors.Is(err, impl.ErrUnknownBegin) {
		t.Fatalf("repeated CommitConsume = %v, want ErrUnknownBegin", err)
	}
	if _, err := guard.BeginConsume("a1", "d1", 1); !errors.Is(err, impl.ErrAssertionUsed) {
		t.Fatalf("BeginConsume of a consumed assertion = %v, want ErrAssertionUsed", err)
	}
	second := mustBegin(t, guard, "a2", "d1", 1)
	if err := guard.AbortConsume(second.BeginID); err != nil {
		t.Fatalf("AbortConsume: %v", err)
	}
	if _, err := guard.CommitConsume(second.BeginID, 1); !errors.Is(err, impl.ErrUnknownBegin) {
		t.Fatalf("CommitConsume after an abort = %v, want ErrUnknownBegin", err)
	}
	third := mustBegin(t, guard, "a2", "d1", 1)
	if _, err := guard.CommitConsume(third.BeginID, 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("CommitConsume with a future generation = %v, want ErrKeyGeneration", err)
	}
	if got := guard.PendingBegins(); got != 1 {
		t.Fatalf("PendingBegins() = %d, want the rejected commit to leave one open phase", got)
	}
	if got := guard.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := guard.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIDPDeviceAndAssertionQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxIDPs:       2,
		MaxDevices:    2,
		MaxAssertions: 2,
		MaxUsed:       3,
		MaxKeyHistory: 2,
		MaxScan:       32,
	}
	guard := impl.NewHolderOfKeyAssertionGuard(cfg)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	mustRegisterIDP(t, guard, "idp2", "key-g2")
	if _, err := guard.RegisterIDP("idp3", "key-g3"); !errors.Is(err, impl.ErrIDPLimit) {
		t.Fatalf("RegisterIDP past the capacity = %v, want ErrIDPLimit", err)
	}
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	mustRegisterDevice(t, guard, "d2", "bob", hokAudienceTwo, "key-d2")
	if _, err := guard.RegisterDevice("d3", "carol", hokAudienceOne, "key-d3"); !errors.Is(err, impl.ErrDeviceLimit) {
		t.Fatalf("RegisterDevice past the capacity = %v, want ErrDeviceLimit", err)
	}
	mustReceive(t, guard, "a1", "idp1", "d1", hokAudienceOne, 1)
	mustReceive(t, guard, "a2", "idp1", "d1", hokAudienceOne, 1)
	if _, err := guard.ReceiveAssertion("a3", "idp1", "d1", hokAudienceOne, 1); !errors.Is(err, impl.ErrAssertionLimit) {
		t.Fatalf("ReceiveAssertion past the capacity = %v, want ErrAssertionLimit", err)
	}
	for _, bad := range []impl.Config{
		{MaxIDPs: 1, MaxDevices: 2, MaxAssertions: 2, MaxUsed: 3, MaxKeyHistory: 2, MaxScan: 32},
		{MaxIDPs: 2, MaxDevices: 1, MaxAssertions: 2, MaxUsed: 3, MaxKeyHistory: 2, MaxScan: 32},
		{MaxIDPs: 2, MaxDevices: 2, MaxAssertions: 1, MaxUsed: 3, MaxKeyHistory: 2, MaxScan: 32},
		{MaxIDPs: 2, MaxDevices: 2, MaxAssertions: 2, MaxUsed: 0, MaxKeyHistory: 2, MaxScan: 32},
		{MaxIDPs: 2, MaxDevices: 2, MaxAssertions: 2, MaxUsed: 3, MaxKeyHistory: 0, MaxScan: 32},
		{MaxIDPs: 2, MaxDevices: 2, MaxAssertions: 2, MaxUsed: 3, MaxKeyHistory: 2, MaxScan: 0},
	} {
		if err := guard.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
	}
	wider := cfg
	wider.MaxAssertions = 3
	if err := guard.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	mustReceive(t, guard, "a3", "idp1", "d1", hokAudienceOne, 1)
	widerIDPs := wider
	widerIDPs.MaxIDPs = 3
	if err := guard.Configure(widerIDPs); err != nil {
		t.Fatalf("Configure(%+v): %v", widerIDPs, err)
	}
	mustRegisterIDP(t, guard, "idp3", "key-g3")
	stats := guard.Stats()
	if stats.IDPsRegistered != 3 || stats.DevicesRegistered != 2 || stats.AssertionsReceived != 3 || stats.Rejected != 9 {
		t.Fatalf("Stats() = %+v, want three assertions and nine rejections", stats)
	}
	if got := guard.Summary(); got != (impl.Summary{
		IDPs: 3, Devices: 2, Assertions: 3, Begins: 0, Used: 0, Revision: 8,
	}) {
		t.Fatalf("Summary() = %+v, want three providers over three assertions", got)
	}
	if got := guard.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConsumedMarkerBudget(t *testing.T) {
	cfg := impl.Config{
		MaxIDPs:       2,
		MaxDevices:    4,
		MaxAssertions: 4,
		MaxUsed:       2,
		MaxKeyHistory: 2,
		MaxScan:       32,
	}
	guard := impl.NewHolderOfKeyAssertionGuard(cfg)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	for _, assertionID := range []string{"a1", "a2", "a3"} {
		mustReceive(t, guard, assertionID, "idp1", "d1", hokAudienceOne, 1)
	}
	for _, assertionID := range []string{"a1", "a2"} {
		begin := mustBegin(t, guard, assertionID, "d1", 1)
		mustCommit(t, guard, begin, 1)
	}
	third := mustBegin(t, guard, "a3", "d1", 1)
	if _, err := guard.CommitConsume(third.BeginID, 1); !errors.Is(err, impl.ErrConsumedLimit) {
		t.Fatalf("CommitConsume past the marker budget = %v, want ErrConsumedLimit", err)
	}
	if got := guard.ConsumedCount(); got != 2 {
		t.Fatalf("ConsumedCount() = %d, want the rejected commit to leave it at 2", got)
	}
	report, err := guard.SweepConsumed(1)
	if err != nil {
		t.Fatalf("SweepConsumed(1): %v", err)
	}
	checkHOKScan(t, report.Scanned, cfg.MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Swept: 1, Remaining: 1, Revision: 11}) {
		t.Fatalf("SweepConsumed(1) = %+v, want one marker dropped at revision 11", report)
	}
	receipt, err := guard.CommitConsume(third.BeginID, 1)
	if err != nil {
		t.Fatalf("CommitConsume after the sweep: %v", err)
	}
	if receipt.Revision != 12 || receipt.AssertionID != "a3" {
		t.Fatalf("CommitConsume(a3) = %+v, want revision 12", receipt)
	}
	if got := guard.ConsumedCount(); got != 2 {
		t.Fatalf("ConsumedCount() = %d, want 2 after the sweep and one commit", got)
	}
	if _, ok := guard.Used("a1"); ok {
		t.Fatalf("Used(a1) still reported after the sweep")
	}
	stats := guard.Stats()
	if stats.Sweeps != 1 || stats.Commits != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one sweep, three commits and one rejection", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsGuard(t *testing.T) {
	source := newHOKGuard(t)
	mustRegisterIDP(t, source, "idp1", "key-g1")
	mustRegisterDevice(t, source, "d1", "alice", hokAudienceOne, "key-d1")
	mustRegisterDevice(t, source, "d2", "bob", hokAudienceTwo, "key-d2")
	mustReceive(t, source, "a1", "idp1", "d1", hokAudienceOne, 1)
	mustReceive(t, source, "a2", "idp1", "d2", hokAudienceTwo, 1)
	first := mustBegin(t, source, "a1", "d1", 1)
	mustCommit(t, source, first, 1)
	pending := mustBegin(t, source, "a2", "d2", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewHolderOfKeyAssertionGuard(impl.Config{
		MaxIDPs:       8,
		MaxDevices:    10,
		MaxAssertions: 12,
		MaxUsed:       8,
		MaxKeyHistory: 5,
		MaxScan:       48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testHOKConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testHOKConfig())
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after restore = %d, want 8", got)
	}
	wantHOKStrings(t, "IDPs() after restore", fresh.IDPs(), []string{"idp1"})
	wantHOKStrings(t, "Devices() after restore", fresh.Devices(), []string{"d1", "d2"})
	wantHOKStrings(t, "Assertions() after restore", fresh.Assertions(), []string{"a1", "a2"})
	if got := fresh.PendingBegins(); got != 1 {
		t.Fatalf("PendingBegins() after restore = %d, want 1", got)
	}
	if view, ok := fresh.Used("a1"); !ok || view.DeviceID != "d1" || view.KeyGeneration != 1 {
		t.Fatalf("Used(a1) after restore = %+v/%v, want the consumed marker", view, ok)
	}
	if view, ok := fresh.Begin(pending.BeginID); !ok || view != pending {
		t.Fatalf("Begin(pending) after restore = %+v/%v, want the open phase", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		IDPs: 1, Devices: 2, Assertions: 2, Begins: 1, Used: 1, Revision: 8,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	receipt := mustCommit(t, fresh, pending, 1)
	if receipt.Revision != 9 || receipt.AssertionID != "a2" {
		t.Fatalf("CommitConsume(a2) after restore = %+v, want revision 9", receipt)
	}
	for i, malformed := range [][]byte{nil, []byte("not-a-hok-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(malformed); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(malformed), err)
		}
		if got := fresh.Generation(); got != 9 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 9", i, got)
		}
		if view, ok := fresh.Assertion("a2"); !ok || !view.Consumed {
			t.Fatalf("Assertion(a2) after rejected payload %d = %+v/%v, want it consumed", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentConsumptionOnDistinctDevices(t *testing.T) {
	cfg := impl.Config{
		MaxIDPs:       2,
		MaxDevices:    6,
		MaxAssertions: 6,
		MaxUsed:       6,
		MaxKeyHistory: 2,
		MaxScan:       32,
	}
	guard := impl.NewHolderOfKeyAssertionGuard(cfg)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	devices := []string{"d0", "d1", "d2", "d3", "d4", "d5"}
	for _, deviceID := range devices {
		mustRegisterDevice(t, guard, deviceID, "subject-"+deviceID, hokAudienceOne, "key-"+deviceID)
	}
	for _, deviceID := range devices {
		mustReceive(t, guard, "a-"+deviceID, "idp1", deviceID, hokAudienceOne, 1)
	}
	failures := make(chan error, len(devices))
	var wg sync.WaitGroup
	for _, deviceID := range devices {
		wg.Add(1)
		go func(deviceID string) {
			defer wg.Done()
			begin, err := guard.BeginConsume("a-"+deviceID, deviceID, 1)
			if err != nil {
				failures <- err
				return
			}
			if _, err := guard.CommitConsume(begin.BeginID, 1); err != nil {
				failures <- err
			}
		}(deviceID)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("consumption: %v", err)
	}
	if got := guard.ConsumedCount(); got != len(devices) {
		t.Fatalf("ConsumedCount() = %d, want %d", got, len(devices))
	}
	if got := guard.PendingBegins(); got != 0 {
		t.Fatalf("PendingBegins() = %d, want 0", got)
	}
	if got := guard.Summary(); got != (impl.Summary{
		IDPs: 1, Devices: 6, Assertions: 6, Begins: 0, Used: 6, Revision: 25,
	}) {
		t.Fatalf("Summary() = %+v, want six consumed assertions", got)
	}
	stats := guard.Stats()
	if stats.Begins != 6 || stats.Commits != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six two-phase consumptions", stats)
	}
	if got := guard.Generation(); got != 25 {
		t.Fatalf("Generation() = %d, want 25", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotationAndRebindKeepIndexesAligned(t *testing.T) {
	guard := newHOKGuard(t)
	mustRegisterIDP(t, guard, "idp1", "key-g1")
	mustRegisterDevice(t, guard, "d1", "alice", hokAudienceOne, "key-d1")
	mustRegisterDevice(t, guard, "d2", "bob", hokAudienceTwo, "key-d2")
	mustReceive(t, guard, "a1", "idp1", "d1", hokAudienceOne, 1)
	mustReceive(t, guard, "a2", "idp1", "d2", hokAudienceTwo, 1)
	mustRotateIDPKey(t, guard, "idp1", "key-g2", 1)
	mustReceive(t, guard, "a3", "idp1", "d1", hokAudienceOne, 2)
	mustReceive(t, guard, "a4", "idp1", "d2", hokAudienceTwo, 2)
	for _, item := range []struct {
		assertionID string
		deviceID    string
		generation  uint64
	}{{"a3", "d1", 2}, {"a4", "d2", 2}} {
		begin := mustBegin(t, guard, item.assertionID, item.deviceID, item.generation)
		mustCommit(t, guard, begin, item.generation)
	}
	if _, err := guard.RebindDeviceKey("d1", "key-d1b", 1); err != nil {
		t.Fatalf("RebindDeviceKey: %v", err)
	}
	mustReceive(t, guard, "a5", "idp1", "d1", hokAudienceOne, 2)
	begin := mustBegin(t, guard, "a5", "d1", 2)
	mustCommit(t, guard, begin, 2)
	if got := guard.ConsumedCount(); got != 3 {
		t.Fatalf("ConsumedCount() = %d, want 3", got)
	}
	if view, ok := guard.IDP("idp1"); !ok || view.KeyGeneration != 2 || view.Retired != 1 || view.Revision != 6 {
		t.Fatalf("IDP(idp1) = %+v/%v, want the second key generation", view, ok)
	}
	if view, ok := guard.Device("d1"); !ok || view.KeyGeneration != 2 || view.Assertions != 3 || view.Revision != 14 {
		t.Fatalf("Device(d1) = %+v/%v, want three assertions under the second holder key", view, ok)
	}
	wantHOKStrings(t, "KeyHistory(idp1)", guard.KeyHistory("idp1"), []string{"key-g1"})
	if got := guard.Summary(); got != (impl.Summary{
		IDPs: 1, Devices: 2, Assertions: 5, Begins: 0, Used: 3, Revision: 16,
	}) {
		t.Fatalf("Summary() = %+v, want five assertions and three markers", got)
	}
	stats := guard.Stats()
	if stats.KeyRotations != 1 || stats.KeyRebinds != 1 || stats.AssertionsReceived != 5 ||
		stats.Begins != 3 || stats.Commits != 3 {
		t.Fatalf("Stats() = %+v, want one rotation, one rebind and three consumptions", stats)
	}
	if got := guard.Generation(); got != 16 {
		t.Fatalf("Generation() = %d, want 16", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

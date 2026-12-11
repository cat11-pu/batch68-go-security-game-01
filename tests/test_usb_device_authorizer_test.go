package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-usb-device-authorizer"
)

func testAuthorizerConfig() impl.AuthorizerConfig {
	return impl.AuthorizerConfig{
		MaxRules:               8,
		MaxDevices:             8,
		MaxInterfacesPerDevice: 2,
		MaxComparisons:         8,
	}
}

func newTestAuthorizer(t *testing.T) *impl.USBAuthorizer {
	t.Helper()
	return impl.NewUSBAuthorizer(testAuthorizerConfig())
}

func addTestRule(t *testing.T, a *impl.USBAuthorizer, id, vendor, product, serial string, allow bool, interfaces ...string) impl.Rule {
	t.Helper()
	rule, err := a.AddRule(id, vendor, product, serial, allow, interfaces)
	if err != nil {
		t.Fatalf("AddRule(%q) failed: %v", id, err)
	}
	return rule
}

func plugTestDevice(t *testing.T, a *impl.USBAuthorizer, id, vendor, product, serial string, interfaces ...string) impl.Device {
	t.Helper()
	device, err := a.Plug(id, vendor, product, serial, interfaces)
	if err != nil {
		t.Fatalf("Plug(%q) failed: %v", id, err)
	}
	return device
}

func TestConfigureReplacesAuthorizerBounds(t *testing.T) {
	a := newTestAuthorizer(t)
	next := impl.AuthorizerConfig{
		MaxRules:               16,
		MaxDevices:             32,
		MaxInterfacesPerDevice: 4,
		MaxComparisons:         4,
	}
	if err := a.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := a.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	a := newTestAuthorizer(t)
	cases := []impl.AuthorizerConfig{
		{MaxRules: 0, MaxDevices: 4, MaxInterfacesPerDevice: 2, MaxComparisons: 4},
		{MaxRules: 4, MaxDevices: 0, MaxInterfacesPerDevice: 2, MaxComparisons: 4},
		{MaxRules: 4, MaxDevices: 4, MaxInterfacesPerDevice: 0, MaxComparisons: 4},
		{MaxRules: 4, MaxDevices: 4, MaxInterfacesPerDevice: 2, MaxComparisons: 0},
	}
	for i, cfg := range cases {
		if err := a.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := a.Config(); got != testAuthorizerConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestFreshAuthorizerStartsEmpty(t *testing.T) {
	a := newTestAuthorizer(t)
	if seq := a.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1", seq)
	}
	if n := a.Rules(); len(n) != 0 {
		t.Fatalf("Rules() = %v, want none", n)
	}
	if n := a.Devices(); n != 0 {
		t.Fatalf("Devices() = %d, want 0", n)
	}
	if n := a.ConnectedDevices(); n != 0 {
		t.Fatalf("ConnectedDevices() = %d, want 0", n)
	}
	if a.DefaultPolicy() {
		t.Fatalf("DefaultPolicy() = true, want deny by default")
	}
	stats := a.Stats()
	if stats.Rules != 0 || stats.Devices != 0 || stats.Plugged != 0 || stats.Admitted != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := a.Device("dev-missing"); ok {
		t.Fatalf("Device of a missing id reported ok")
	}
	if _, ok := a.Rule("rule-missing"); ok {
		t.Fatalf("Rule of a missing id reported ok")
	}
}

func TestAddRuleRecordsMatch(t *testing.T) {
	a := newTestAuthorizer(t)
	rule := addTestRule(t, a, "hid", "1234", "5678", "", true, "hid")
	if rule.ID != "hid" || rule.Vendor != "1234" || rule.Product != "5678" || rule.Serial != "" || !rule.Allow || len(rule.Interfaces) != 1 || rule.Interfaces[0] != "hid" {
		t.Fatalf("rule = %+v, want an allow rule for 1234:5678 on hid", rule)
	}
	stored, ok := a.Rule("hid")
	if !ok || stored.Allow != true || len(stored.Interfaces) != 1 {
		t.Fatalf("Rule(hid) = %+v/%v, want the registered rule", stored, ok)
	}
	if rules := a.Rules(); len(rules) != 1 || rules[0].ID != "hid" {
		t.Fatalf("Rules() = %+v, want the hid rule", rules)
	}
	if stats := a.Stats(); stats.Rules != 1 {
		t.Fatalf("Stats() = %+v, want one rule", stats)
	}
	if _, err := a.AddRule("hid", "9999", "0000", "", false, nil); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}
	if _, err := a.AddRule("", "1234", "5678", "", true, nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty rule id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AddRule("vendor", "", "5678", "", true, nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty vendor error = %v, want ErrInvalidArgument", err)
	}
	if stats := a.Stats(); stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
}

func TestPlugRecordsDevice(t *testing.T) {
	a := newTestAuthorizer(t)
	device := plugTestDevice(t, a, "dev-1", "1234", "5678", "S1", "hid", "storage")
	if device.ID != "dev-1" || device.State != impl.DeviceConnected || device.Connection != 1 || len(device.Interfaces) != 2 {
		t.Fatalf("device = %+v, want dev-1 connected at generation 1 with two interfaces", device)
	}
	stored, ok := a.Device("dev-1")
	if !ok || stored.Vendor != "1234" || stored.Serial != "S1" || stored.State != impl.DeviceConnected {
		t.Fatalf("Device(dev-1) = %+v/%v, want the plugged device", stored, ok)
	}
	if n := a.Devices(); n != 1 {
		t.Fatalf("Devices() = %d, want 1", n)
	}
	if n := a.ConnectedDevices(); n != 1 {
		t.Fatalf("ConnectedDevices() = %d, want 1", n)
	}
	if interfaces := a.InterfacesOf("dev-1"); len(interfaces) != 2 || interfaces[0] != "hid" || interfaces[1] != "storage" {
		t.Fatalf("InterfacesOf = %v, want [hid storage]", interfaces)
	}
	if stats := a.Stats(); stats.Plugged != 1 || stats.Devices != 1 {
		t.Fatalf("Stats() = %+v, want one plugged device", stats)
	}
	if _, err := a.Plug("dev-1", "1234", "5678", "S1", []string{"hid"}); !errors.Is(err, impl.ErrDeviceConnected) {
		t.Fatalf("duplicate plug error = %v, want ErrDeviceConnected", err)
	}
	unplugged, err := a.Unplug("dev-1")
	if err != nil {
		t.Fatalf("Unplug failed: %v", err)
	}
	if unplugged.State != impl.DeviceDisconnected {
		t.Fatalf("unplugged device = %+v, want disconnected", unplugged)
	}
	if n := a.ConnectedDevices(); n != 0 {
		t.Fatalf("ConnectedDevices() = %d, want 0", n)
	}
	replugged := plugTestDevice(t, a, "dev-1", "1234", "5678", "S1", "hid")
	if replugged.Connection != 2 || replugged.State != impl.DeviceConnected {
		t.Fatalf("replugged device = %+v, want connection 2", replugged)
	}
	if stats := a.Stats(); stats.Plugged != 2 || stats.Unplugged != 1 {
		t.Fatalf("Stats() = %+v, want two plug events and one unplug", stats)
	}
}

func TestAuthorizeMatchingDevice(t *testing.T) {
	a := newTestAuthorizer(t)
	addTestRule(t, a, "allow", "1234", "5678", "", true)
	plugTestDevice(t, a, "dev-1", "1234", "5678", "S1", "hid", "storage")
	device, err := a.Authorize("dev-1")
	if err != nil {
		t.Fatalf("Authorize failed: %v", err)
	}
	if device.State != impl.DeviceAuthorized {
		t.Fatalf("device = %+v, want authorized", device)
	}
	if n := a.ConnectedDevices(); n != 1 {
		t.Fatalf("ConnectedDevices() = %d, want 1", n)
	}
	if _, err := a.Authorize("dev-1"); !errors.Is(err, impl.ErrAlreadyAuthorized) {
		t.Fatalf("second authorize error = %v, want ErrAlreadyAuthorized", err)
	}
	deauthorized, err := a.Deauthorize("dev-1")
	if err != nil {
		t.Fatalf("Deauthorize failed: %v", err)
	}
	if deauthorized.State != impl.DeviceConnected {
		t.Fatalf("deauthorized device = %+v, want connected", deauthorized)
	}
	if _, err := a.Authorize("dev-1"); err != nil {
		t.Fatalf("authorize after deauthorize failed: %v", err)
	}
	if stats := a.Stats(); stats.Admitted != 2 || stats.Authorized != 1 {
		t.Fatalf("Stats() = %+v, want two admissions and one authorized device", stats)
	}
}

func TestDefaultPolicyAppliesWithoutRule(t *testing.T) {
	a := newTestAuthorizer(t)
	addTestRule(t, a, "allow", "1111", "2222", "", true, "hid")
	plugTestDevice(t, a, "dev-a", "1111", "2222", "A", "hid")
	if _, err := a.Authorize("dev-a"); err != nil {
		t.Fatalf("matching interface failed: %v", err)
	}
	plugTestDevice(t, a, "dev-b", "1111", "2222", "B", "storage")
	if _, err := a.Authorize("dev-b"); !errors.Is(err, impl.ErrDeviceDenied) {
		t.Fatalf("unmatched interface error = %v, want ErrDeviceDenied", err)
	}
	decision, err := a.Evaluate("1111", "2222", "B", "storage")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if decision.Allowed || !decision.Default || decision.Rule != "" {
		t.Fatalf("decision = %+v, want a default deny", decision)
	}
	if err := a.SetDefaultPolicy(true); err != nil {
		t.Fatalf("SetDefaultPolicy failed: %v", err)
	}
	if !a.DefaultPolicy() {
		t.Fatalf("DefaultPolicy() = false, want true")
	}
	if _, err := a.Authorize("dev-b"); err != nil {
		t.Fatalf("authorize under default allow failed: %v", err)
	}
	if err := a.SetDefaultPolicy(false); err != nil {
		t.Fatalf("SetDefaultPolicy failed: %v", err)
	}
	plugTestDevice(t, a, "dev-c", "3333", "4444", "C", "hid")
	if _, err := a.Authorize("dev-c"); !errors.Is(err, impl.ErrDeviceDenied) {
		t.Fatalf("default deny after reset error = %v, want ErrDeviceDenied", err)
	}
	if stats := a.Stats(); stats.Admitted != 2 || stats.Denied != 2 {
		t.Fatalf("Stats() = %+v, want two admissions and two denials", stats)
	}
}

func TestPlugRejectsInvalidDevice(t *testing.T) {
	a := newTestAuthorizer(t)
	cases := []struct {
		id, vendor, product string
		interfaces          []string
	}{
		{"", "1234", "5678", nil},
		{"dev", "", "5678", nil},
		{"dev", "1234", "", nil},
		{"dev", "1234", "5678", []string{"a", "b", "c"}},
		{"dev", "1234", "5678", []string{""}},
	}
	for i, tc := range cases {
		if _, err := a.Plug(tc.id, tc.vendor, tc.product, "S", tc.interfaces); !errors.Is(err, impl.ErrInvalidArgument) && !errors.Is(err, impl.ErrInterfaceCap) {
			t.Fatalf("case %d: plug error = %v, want ErrInvalidArgument or ErrInterfaceCap", i, err)
		}
	}
	if n := a.Devices(); n != 0 {
		t.Fatalf("Devices() = %d, want 0 after rejected plugs", n)
	}
	if stats := a.Stats(); stats.Rejected != 5 || stats.Plugged != 0 {
		t.Fatalf("Stats() = %+v, want five rejections", stats)
	}
}

func TestBlockedDeviceRejectsAuthorize(t *testing.T) {
	a := newTestAuthorizer(t)
	addTestRule(t, a, "allow", "1234", "5678", "", true)
	plugTestDevice(t, a, "dev-1", "1234", "5678", "S1", "hid")
	blocked, err := a.Block("dev-1")
	if err != nil {
		t.Fatalf("Block failed: %v", err)
	}
	if blocked.State != impl.DeviceBlocked {
		t.Fatalf("blocked device = %+v, want blocked", blocked)
	}
	if _, err := a.Authorize("dev-1"); !errors.Is(err, impl.ErrDeviceBlocked) {
		t.Fatalf("authorize of blocked device error = %v, want ErrDeviceBlocked", err)
	}
	if _, err := a.Block("dev-1"); !errors.Is(err, impl.ErrDeviceBlocked) {
		t.Fatalf("second block error = %v, want ErrDeviceBlocked", err)
	}
	if _, err := a.Unplug("dev-1"); err != nil {
		t.Fatalf("Unplug failed: %v", err)
	}
	if _, err := a.Authorize("dev-1"); !errors.Is(err, impl.ErrDeviceDisconnected) {
		t.Fatalf("authorize of disconnected device error = %v, want ErrDeviceDisconnected", err)
	}
	if _, err := a.Deauthorize("dev-1"); !errors.Is(err, impl.ErrDeviceDisconnected) {
		t.Fatalf("deauthorize of disconnected device error = %v, want ErrDeviceDisconnected", err)
	}
	if stats := a.Stats(); stats.Blocked != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one blocked device and three rejections", stats)
	}
}

func TestUnknownDeviceOperationsRejected(t *testing.T) {
	a := newTestAuthorizer(t)
	if _, err := a.Unplug("missing"); !errors.Is(err, impl.ErrDeviceNotFound) {
		t.Fatalf("unplug unknown error = %v, want ErrDeviceNotFound", err)
	}
	if err := a.Forget("missing"); !errors.Is(err, impl.ErrDeviceNotFound) {
		t.Fatalf("forget unknown error = %v, want ErrDeviceNotFound", err)
	}
	if _, err := a.Authorize("missing"); !errors.Is(err, impl.ErrDeviceNotFound) {
		t.Fatalf("authorize unknown error = %v, want ErrDeviceNotFound", err)
	}
	if _, err := a.Block("missing"); !errors.Is(err, impl.ErrDeviceNotFound) {
		t.Fatalf("block unknown error = %v, want ErrDeviceNotFound", err)
	}
	addTestRule(t, a, "allow", "1234", "5678", "", true)
	plugTestDevice(t, a, "dev-1", "1234", "5678", "S1")
	if err := a.Forget("dev-1"); !errors.Is(err, impl.ErrDeviceInUse) {
		t.Fatalf("forget of a plugged device error = %v, want ErrDeviceInUse", err)
	}
	if stats := a.Stats(); stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want five rejections", stats)
	}
}

func TestRuleCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testAuthorizerConfig()
	cfg.MaxRules = 2
	a := impl.NewUSBAuthorizer(cfg)
	addTestRule(t, a, "r1", "1234", "5678", "", true)
	addTestRule(t, a, "r2", "1234", "9999", "", false)
	if _, err := a.AddRule("r3", "1234", "1111", "", true, nil); !errors.Is(err, impl.ErrRuleCap) {
		t.Fatalf("over rule capacity error = %v, want ErrRuleCap", err)
	}
	if rules := a.Rules(); len(rules) != 2 {
		t.Fatalf("Rules() = %+v, want two rules", rules)
	}
	if err := a.RemoveRule("r2"); err != nil {
		t.Fatalf("RemoveRule failed: %v", err)
	}
	addTestRule(t, a, "r3", "1234", "1111", "", true)
	if rules := a.Rules(); len(rules) != 2 || rules[0].ID != "r1" || rules[1].ID != "r3" {
		t.Fatalf("Rules() = %+v, want r1 and r3 in order", rules)
	}
	if stats := a.Stats(); stats.Rules != 2 {
		t.Fatalf("Stats() = %+v, want two rules", stats)
	}
}

func TestDeviceCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testAuthorizerConfig()
	cfg.MaxDevices = 2
	a := impl.NewUSBAuthorizer(cfg)
	plugTestDevice(t, a, "dev-1", "1234", "5678", "S1")
	plugTestDevice(t, a, "dev-2", "1234", "5678", "S2")
	if _, err := a.Plug("dev-3", "1234", "5678", "S3", nil); !errors.Is(err, impl.ErrDeviceCap) {
		t.Fatalf("over device capacity error = %v, want ErrDeviceCap", err)
	}
	if n := a.Devices(); n != 2 {
		t.Fatalf("Devices() = %d, want 2", n)
	}
	if _, err := a.Unplug("dev-1"); err != nil {
		t.Fatalf("Unplug failed: %v", err)
	}
	if _, err := a.Plug("dev-3", "1234", "5678", "S3", nil); !errors.Is(err, impl.ErrDeviceCap) {
		t.Fatalf("plug after unplug error = %v, want ErrDeviceCap while the record is retained", err)
	}
	if err := a.Forget("dev-1"); err != nil {
		t.Fatalf("Forget failed: %v", err)
	}
	device := plugTestDevice(t, a, "dev-3", "1234", "5678", "S3")
	if device.Connection != 3 {
		t.Fatalf("device connection = %d, want 3", device.Connection)
	}
	if n := a.Devices(); n != 2 {
		t.Fatalf("Devices() = %d, want 2", n)
	}
	if stats := a.Stats(); stats.Plugged != 3 || stats.Unplugged != 1 {
		t.Fatalf("Stats() = %+v, want three plug events and one unplug", stats)
	}
}

func TestSnapshotCarriesRulesAndDevices(t *testing.T) {
	a := newTestAuthorizer(t)
	addTestRule(t, a, "allow", "1234", "5678", "", true)
	addTestRule(t, a, "block-serial", "1234", "5678", "BAD", false)
	plugTestDevice(t, a, "dev-1", "1234", "5678", "S1", "hid", "storage")
	if _, err := a.Authorize("dev-1"); err != nil {
		t.Fatalf("Authorize failed: %v", err)
	}
	plugTestDevice(t, a, "dev-2", "1234", "5678", "BAD", "hid")
	if _, err := a.Block("dev-2"); err != nil {
		t.Fatalf("Block failed: %v", err)
	}
	if err := a.SetDefaultPolicy(true); err != nil {
		t.Fatalf("SetDefaultPolicy failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewUSBAuthorizer(impl.AuthorizerConfig{
		MaxRules:               16,
		MaxDevices:             32,
		MaxInterfacesPerDevice: 4,
		MaxComparisons:         8,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != testAuthorizerConfig() {
		t.Fatalf("restored config = %+v, want the saved bounds", got)
	}
	if rules := restored.Rules(); len(rules) != 2 || rules[0].ID != "allow" || rules[1].ID != "block-serial" {
		t.Fatalf("restored rules = %+v, want the two rules in order", rules)
	}
	first, ok := restored.Device("dev-1")
	if !ok || first.State != impl.DeviceAuthorized || first.Connection != 1 || len(first.Interfaces) != 2 {
		t.Fatalf("restored dev-1 = %+v/%v, want authorized", first, ok)
	}
	second, ok := restored.Device("dev-2")
	if !ok || second.State != impl.DeviceBlocked {
		t.Fatalf("restored dev-2 = %+v/%v, want blocked", second, ok)
	}
	if !restored.DefaultPolicy() {
		t.Fatalf("restored default policy = deny, want allow")
	}
	decision, err := restored.Evaluate("9999", "0000", "X", "hid")
	if err != nil || !decision.Allowed || !decision.Default {
		t.Fatalf("restored default decision = %+v/%v, want allow by default", decision, err)
	}
	plugTestDevice(t, restored, "dev-3", "9999", "0000", "S3", "hid")
	if _, err := restored.Authorize("dev-3"); err != nil {
		t.Fatalf("authorize under the restored default failed: %v", err)
	}
	if stats := restored.Stats(); stats.Admitted != 2 || stats.Authorized != 2 {
		t.Fatalf("Stats() = %+v, want two admitted devices", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newTestAuthorizer(t)
	addTestRule(t, a, "allow", "1234", "5678", "", true)
	plugTestDevice(t, a, "dev-1", "1234", "5678", "S1", "hid")
	if _, err := a.Authorize("dev-1"); err != nil {
		t.Fatalf("Authorize failed: %v", err)
	}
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
	stored, ok := a.Device("dev-1")
	if !ok || stored.State != impl.DeviceAuthorized || stored.Connection != 1 {
		t.Fatalf("device after rejected restores = %+v/%v, want it untouched", stored, ok)
	}
	if rules := a.Rules(); len(rules) != 1 || rules[0].ID != "allow" {
		t.Fatalf("rules after rejected restores = %+v, want the original rule", rules)
	}
	if stats := a.Stats(); stats.Admitted != 1 {
		t.Fatalf("Stats() = %+v, want the untouched counters", stats)
	}
}

func TestConcurrentAuthorizeForDistinctDevices(t *testing.T) {
	cfg := testAuthorizerConfig()
	cfg.MaxDevices = 16
	a := impl.NewUSBAuthorizer(cfg)
	addTestRule(t, a, "allow", "1234", "5678", "", true)
	const workers = 8
	for i := 0; i < workers; i++ {
		plugTestDevice(t, a, fmt.Sprintf("dev-%02d", i), "1234", "5678", fmt.Sprintf("S%02d", i), "hid")
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = a.Authorize(fmt.Sprintf("dev-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("authorize %d failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		stored, ok := a.Device(fmt.Sprintf("dev-%02d", i))
		if !ok || stored.State != impl.DeviceAuthorized {
			t.Fatalf("device %d = %+v/%v, want authorized", i, stored, ok)
		}
	}
	if n := a.ConnectedDevices(); n != workers {
		t.Fatalf("ConnectedDevices() = %d, want %d", n, workers)
	}
	if stats := a.Stats(); stats.Admitted != workers || stats.Authorized != workers {
		t.Fatalf("Stats() = %+v, want %d admissions", stats, workers)
	}
}

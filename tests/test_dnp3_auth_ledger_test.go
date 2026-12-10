package task

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-dnp3-sav5-authentication"
)

func testDNP3Config() impl.Config {
	return impl.Config{
		MaxDevices:             4,
		MaxChallengesPerDevice: 4,
		MaxReplayWindow:        4,
		MaxKeyHistory:          4,
		MaxScan:                32,
	}
}

func newDNP3Ledger(t *testing.T) *impl.DNP3AuthLedger {
	t.Helper()
	return impl.NewDNP3AuthLedger(testDNP3Config())
}

func mustDevice(t *testing.T, ledger *impl.DNP3AuthLedger, device string) impl.DeviceView {
	t.Helper()
	view, err := ledger.AddDevice(device)
	if err != nil {
		t.Fatalf("AddDevice(%s): %v", device, err)
	}
	return view
}

func mustUpdateKey(t *testing.T, ledger *impl.DNP3AuthLedger, device string, keyGen uint64) impl.KeyView {
	t.Helper()
	view, err := ledger.UpdateKey(device, keyGen)
	if err != nil {
		t.Fatalf("UpdateKey(%s, %d): %v", device, keyGen, err)
	}
	return view
}

func mustChallenge(t *testing.T, ledger *impl.DNP3AuthLedger, device, challenge string, keyGen uint64) impl.ChallengeView {
	t.Helper()
	view, err := ledger.IssueChallenge(device, challenge, keyGen)
	if err != nil {
		t.Fatalf("IssueChallenge(%s, %s, %d): %v", device, challenge, keyGen, err)
	}
	return view
}

func mustAuthenticate(t *testing.T, ledger *impl.DNP3AuthLedger, device, challenge string, counter, keyGen uint64) impl.AuthReceipt {
	t.Helper()
	receipt, err := ledger.Authenticate(device, challenge, counter, keyGen)
	if err != nil {
		t.Fatalf("Authenticate(%s, %s, %d, %d): %v", device, challenge, counter, keyGen, err)
	}
	checkDNP3Scan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkDNP3Scan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantDNP3Strings(t *testing.T, what string, got, want []string) {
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

func TestNewLedgerReportsEmptyShape(t *testing.T) {
	ledger := impl.NewDNP3AuthLedger(testDNP3Config())
	if got := ledger.Config(); got != testDNP3Config() {
		t.Fatalf("Config() = %+v, want %+v", got, testDNP3Config())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.DeviceCount(); got != 0 {
		t.Fatalf("DeviceCount() = %d, want 0", got)
	}
	if got := ledger.Devices(); len(got) != 0 {
		t.Fatalf("Devices() = %v, want none", got)
	}
	if view, ok := ledger.Device("d1"); ok || view.Device != "" {
		t.Fatalf("Device(d1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.KeyCount("d1"); got != 0 {
		t.Fatalf("KeyCount(d1) = %d, want 0", got)
	}
	if got := ledger.Keys("d1"); len(got) != 0 {
		t.Fatalf("Keys(d1) = %v, want none", got)
	}
	if view, ok := ledger.Key("d1", 1); ok || view.Device != "" {
		t.Fatalf("Key(d1, 1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.ChallengeCount("d1"); got != 0 {
		t.Fatalf("ChallengeCount(d1) = %d, want 0", got)
	}
	if got := ledger.Challenges("d1"); len(got) != 0 {
		t.Fatalf("Challenges(d1) = %v, want none", got)
	}
	if view, ok := ledger.Challenge("c1"); ok || view.Challenge != "" {
		t.Fatalf("Challenge(c1) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.Window("d1", 1); ok || view.Device != "" {
		t.Fatalf("Window(d1, 1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastAuth(); got != (impl.AuthReceipt{}) {
		t.Fatalf("LastAuth() = %+v, want zero", got)
	}
	if got := ledger.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newDNP3Ledger(t)
	mustDevice(t, ledger, "d1")
	mustDevice(t, ledger, "d2")
	tight := testDNP3Config()
	tight.MaxDevices = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the device count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testDNP3Config() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testDNP3Config()
	negative.MaxReplayWindow = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative replay width = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxDevices:             6,
		MaxChallengesPerDevice: 6,
		MaxReplayWindow:        8,
		MaxKeyHistory:          6,
		MaxScan:                40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustDevice(t, ledger, "d3")
	if view != (impl.DeviceView{Device: "d3", KeyGen: 1, Keys: 1}) {
		t.Fatalf("AddDevice(d3) = %+v, want a fresh device on generation one", view)
	}
	stats := ledger.Stats()
	if stats.Devices != 3 || stats.Rejected != 3 || stats.DevicesHeld != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three devices and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddDeviceInstallsFirstKey(t *testing.T) {
	ledger := newDNP3Ledger(t)
	device := mustDevice(t, ledger, "d1")
	if device != (impl.DeviceView{Device: "d1", KeyGen: 1, Keys: 1}) {
		t.Fatalf("AddDevice(d1) = %+v, want generation one", device)
	}
	if got, ok := ledger.Key("d1", 1); !ok || got != (impl.KeyView{Device: "d1", KeyGen: 1}) {
		t.Fatalf("Key(d1, 1) = %+v/%v, want the installed generation", got, ok)
	}
	if got := ledger.Keys("d1"); !slices.Equal(got, []impl.KeyView{{Device: "d1", KeyGen: 1}}) {
		t.Fatalf("Keys(d1) = %+v, want generation one", got)
	}
	if got := ledger.KeyCount("d1"); got != 1 {
		t.Fatalf("KeyCount(d1) = %d, want 1", got)
	}
	if got := ledger.ChallengeCount("d1"); got != 0 {
		t.Fatalf("ChallengeCount(d1) = %d, want 0", got)
	}
	if _, ok := ledger.Window("d1", 1); ok {
		t.Fatalf("Window(d1, 1) = true, want no received counters yet")
	}
	if got := ledger.Summary(); got != (impl.Summary{Devices: 1, Keys: 1, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one device with one key", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{Devices: 1, Keys: 1, DevicesHeld: 1, KeysHeld: 1, Revision: 1}) {
		t.Fatalf("Stats() = %+v, want one device and one key", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIssueChallengeAndAuthenticate(t *testing.T) {
	ledger := newDNP3Ledger(t)
	mustDevice(t, ledger, "d1")
	challenge := mustChallenge(t, ledger, "d1", "c1", 1)
	if challenge != (impl.ChallengeView{Challenge: "c1", Device: "d1", KeyGen: 1}) {
		t.Fatalf("IssueChallenge(d1, c1, 1) = %+v, want an open challenge", challenge)
	}
	if view, ok := ledger.Device("d1"); !ok || view.Open != 1 || view.Challenges != 1 {
		t.Fatalf("Device(d1) = %+v/%v, want one open challenge", view, ok)
	}
	receipt := mustAuthenticate(t, ledger, "d1", "c1", 1, 1)
	receipt.Scanned = 0
	if receipt != (impl.AuthReceipt{
		Device: "d1", Challenge: "c1", KeyGen: 1, Counter: 1, Highest: 1, Received: 1, Revision: 3,
	}) {
		t.Fatalf("Authenticate(d1, c1, 1, 1) = %+v, want the first counter at revision 3", receipt)
	}
	if view, ok := ledger.Challenge("c1"); !ok || !view.Used {
		t.Fatalf("Challenge(c1) = %+v/%v, want it answered", view, ok)
	}
	if view, ok := ledger.Window("d1", 1); !ok || view != (impl.WindowView{
		Device: "d1", KeyGen: 1, Highest: 1, Floor: 1, Received: 1,
	}) {
		t.Fatalf("Window(d1, 1) = %+v/%v, want one received counter", view, ok)
	}
	if view, ok := ledger.Device("d1"); !ok || view.Open != 0 || view.Highest != 1 {
		t.Fatalf("Device(d1) = %+v/%v, want the challenge answered", view, ok)
	}
	mustChallenge(t, ledger, "d1", "c2", 1)
	second := mustAuthenticate(t, ledger, "d1", "c2", 5, 1)
	if second.Highest != 5 || second.Received != 2 || second.Revision != 5 {
		t.Fatalf("Authenticate(d1, c2, 5, 1) = %+v, want the window advanced to five", second)
	}
	if got := ledger.LastAuth(); got != second {
		t.Fatalf("LastAuth() = %+v, want %+v", got, second)
	}
	wantDNP3Strings(t, "Challenges(d1)", challengeIDs(ledger.Challenges("d1")), []string{"c1", "c2"})
	if got := ledger.Summary(); got != (impl.Summary{
		Devices: 1, Keys: 1, Challenges: 2, Open: 0, Received: 2, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want two answered challenges", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpdateKeyAdvancesGeneration(t *testing.T) {
	ledger := newDNP3Ledger(t)
	mustDevice(t, ledger, "d1")
	key := mustUpdateKey(t, ledger, "d1", 2)
	if key != (impl.KeyView{Device: "d1", KeyGen: 2}) {
		t.Fatalf("UpdateKey(d1, 2) = %+v, want generation two", key)
	}
	if view, ok := ledger.Device("d1"); !ok || view.KeyGen != 2 || view.Keys != 2 {
		t.Fatalf("Device(d1) = %+v/%v, want generation two over two keys", view, ok)
	}
	if _, err := ledger.UpdateKey("d1", 4); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("UpdateKey skipping a generation = %v, want ErrKeyOrder", err)
	}
	mustChallenge(t, ledger, "d1", "c1", 2)
	receipt := mustAuthenticate(t, ledger, "d1", "c1", 1, 2)
	if receipt.KeyGen != 2 || receipt.Revision != 4 {
		t.Fatalf("Authenticate(d1, c1, 1, 2) = %+v, want generation two at revision 4", receipt)
	}
	if view, ok := ledger.Window("d1", 2); !ok || view.Highest != 1 {
		t.Fatalf("Window(d1, 2) = %+v/%v, want the new generation window", view, ok)
	}
	if _, ok := ledger.Window("d1", 1); ok {
		t.Fatalf("Window(d1, 1) = true, want no counter under the previous generation")
	}
	stats := ledger.Stats()
	if stats.Keys != 2 || stats.KeysHeld != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two keys and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAggregatedModeAllowsSeveralChallenges(t *testing.T) {
	ledger := newDNP3Ledger(t)
	mustDevice(t, ledger, "d1")
	view, err := ledger.SetAggregation("d1", true)
	if err != nil {
		t.Fatalf("SetAggregation(d1, true): %v", err)
	}
	if !view.Aggregated || view.Device != "d1" || view.KeyGen != 1 {
		t.Fatalf("SetAggregation(d1, true) = %+v, want aggregated generation one", view)
	}
	mustChallenge(t, ledger, "d1", "c1", 1)
	mustChallenge(t, ledger, "d1", "c2", 1)
	mustChallenge(t, ledger, "d1", "c3", 1)
	if got, ok := ledger.Device("d1"); !ok || got.Open != 3 || got.Challenges != 3 {
		t.Fatalf("Device(d1) = %+v/%v, want three open challenges", got, ok)
	}
	receipt := mustAuthenticate(t, ledger, "d1", "c2", 2, 1)
	if receipt.Challenge != "c2" || receipt.Revision != 6 {
		t.Fatalf("Authenticate(d1, c2, 2, 1) = %+v, want the middle challenge answered", receipt)
	}
	if got, ok := ledger.Device("d1"); !ok || got.Open != 2 {
		t.Fatalf("Device(d1) = %+v/%v, want two challenges still open", got, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Devices: 1, Keys: 1, Challenges: 3, Open: 2, Received: 1, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want three challenges over one counter", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoStageAuthentication(t *testing.T) {
	ledger := newDNP3Ledger(t)
	mustDevice(t, ledger, "d1")
	mustChallenge(t, ledger, "d1", "c1", 1)
	ticket, err := ledger.BeginAuth("d1", "c1", 1, 1)
	if err != nil {
		t.Fatalf("BeginAuth(d1, c1, 1, 1): %v", err)
	}
	if ticket != (impl.AuthTicket{Ticket: "auth-1", Device: "d1", Challenge: "c1", KeyGen: 1, Counter: 1}) {
		t.Fatalf("BeginAuth = %+v, want the first ticket", ticket)
	}
	if got, ok := ledger.Device("d1"); !ok || got.Open != 1 || got.Highest != 0 {
		t.Fatalf("Device(d1) = %+v/%v, want the begin stage to write nothing", got, ok)
	}
	if _, ok := ledger.Window("d1", 1); ok {
		t.Fatalf("Window(d1, 1) = true, want the begin stage to leave the window empty")
	}
	receipt, err := ledger.CommitAuth(ticket.Ticket)
	if err != nil {
		t.Fatalf("CommitAuth(%s): %v", ticket.Ticket, err)
	}
	checkDNP3Scan(t, receipt.Scanned, ledger.Config().MaxScan)
	receipt.Scanned = 0
	if receipt != (impl.AuthReceipt{
		Device: "d1", Challenge: "c1", KeyGen: 1, Counter: 1, Highest: 1, Received: 1, Revision: 4,
	}) {
		t.Fatalf("CommitAuth = %+v, want the counter recorded at revision 4", receipt)
	}
	if view, ok := ledger.Challenge("c1"); !ok || !view.Used {
		t.Fatalf("Challenge(c1) = %+v/%v, want it answered", view, ok)
	}
	mustChallenge(t, ledger, "d1", "c2", 1)
	aborted, err := ledger.BeginAuth("d1", "c2", 2, 1)
	if err != nil {
		t.Fatalf("BeginAuth(d1, c2, 2, 1): %v", err)
	}
	if err := ledger.AbortAuth(aborted.Ticket); err != nil {
		t.Fatalf("AbortAuth(%s): %v", aborted.Ticket, err)
	}
	if view, ok := ledger.Challenge("c2"); !ok || view.Used {
		t.Fatalf("Challenge(c2) = %+v/%v, want the aborted challenge still open", view, ok)
	}
	last := mustAuthenticate(t, ledger, "d1", "c2", 2, 1)
	if last.Revision != 8 {
		t.Fatalf("Authenticate(d1, c2, 2, 1) = %+v, want revision 8", last)
	}
	stats := ledger.Stats()
	if stats.Auths != 2 || stats.Aborts != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two authentications and one abort", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedDeviceAndKeyArguments(t *testing.T) {
	ledger := newDNP3Ledger(t)
	if _, err := ledger.AddDevice(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddDevice with an empty identifier = %v, want ErrArgument", err)
	}
	mustDevice(t, ledger, "d1")
	if _, err := ledger.AddDevice("d1"); !errors.Is(err, impl.ErrDuplicateDevice) {
		t.Fatalf("repeated AddDevice = %v, want ErrDuplicateDevice", err)
	}
	if _, err := ledger.UpdateKey("ghost", 2); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("UpdateKey for an unknown device = %v, want ErrUnknownDevice", err)
	}
	if _, err := ledger.UpdateKey("d1", 1); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("UpdateKey to the current generation = %v, want ErrKeyOrder", err)
	}
	if _, err := ledger.UpdateKey("d1", 3); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("UpdateKey skipping a generation = %v, want ErrKeyOrder", err)
	}
	mustUpdateKey(t, ledger, "d1", 2)
	if _, err := ledger.SetAggregation("ghost", true); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("SetAggregation for an unknown device = %v, want ErrUnknownDevice", err)
	}
	if _, err := ledger.IssueChallenge("", "c1", 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueChallenge with an empty device = %v, want ErrArgument", err)
	}
	if _, err := ledger.IssueChallenge("ghost", "c1", 2); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("IssueChallenge for an unknown device = %v, want ErrUnknownDevice", err)
	}
	if _, err := ledger.IssueChallenge("d1", "", 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueChallenge with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.IssueChallenge("d1", "c1", 3); !errors.Is(err, impl.ErrKeyStale) {
		t.Fatalf("IssueChallenge under a future generation = %v, want ErrKeyStale", err)
	}
	mustChallenge(t, ledger, "d1", "c1", 2)
	if _, err := ledger.Authenticate("d1", "ghost", 1, 2); !errors.Is(err, impl.ErrUnknownChallenge) {
		t.Fatalf("Authenticate for an unknown challenge = %v, want ErrUnknownChallenge", err)
	}
	if _, err := ledger.BeginAuth("d1", "c1", 0, 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginAuth with counter zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginAuth("d1", "c1", 1, 3); !errors.Is(err, impl.ErrKeyStale) {
		t.Fatalf("BeginAuth under a future generation = %v, want ErrKeyStale", err)
	}
	if _, err := ledger.CommitAuth("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitAuth for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if got := ledger.ChallengeCount("d1"); got != 1 {
		t.Fatalf("ChallengeCount(d1) = %d, want one live challenge", got)
	}
	stats := ledger.Stats()
	if stats.Devices != 1 || stats.Keys != 2 || stats.Rejected != 14 {
		t.Fatalf("Stats() = %+v, want one device, two keys and fourteen rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectReplayedCounters(t *testing.T) {
	cfg := testDNP3Config()
	cfg.MaxChallengesPerDevice = 8
	ledger := impl.NewDNP3AuthLedger(cfg)
	mustDevice(t, ledger, "d1")
	mustChallenge(t, ledger, "d1", "c1", 1)
	mustAuthenticate(t, ledger, "d1", "c1", 1, 1)
	if _, err := ledger.Authenticate("d1", "c1", 2, 1); !errors.Is(err, impl.ErrChallengeUsed) {
		t.Fatalf("repeated authentication = %v, want ErrChallengeUsed", err)
	}
	mustChallenge(t, ledger, "d1", "c2", 1)
	if _, err := ledger.Authenticate("d1", "c2", 1, 1); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("repeated counter = %v, want ErrReplay", err)
	}
	mustChallenge(t, ledger, "d1", "c3", 1)
	latest := mustAuthenticate(t, ledger, "d1", "c3", 100, 1)
	if latest.Highest != 100 || latest.Received != 2 || latest.Revision != 6 {
		t.Fatalf("Authenticate(d1, c3, 100, 1) = %+v, want the window advanced to one hundred", latest)
	}
	mustChallenge(t, ledger, "d1", "c4", 1)
	inside := mustAuthenticate(t, ledger, "d1", "c4", 97, 1)
	if inside.Highest != 100 || inside.Received != 3 || inside.Revision != 8 {
		t.Fatalf("Authenticate(d1, c4, 97, 1) = %+v, want the window to keep four counters", inside)
	}
	mustChallenge(t, ledger, "d1", "c5", 1)
	if _, err := ledger.Authenticate("d1", "c5", 96, 1); !errors.Is(err, impl.ErrReplayWindow) {
		t.Fatalf("counter below the window = %v, want ErrReplayWindow", err)
	}
	mustChallenge(t, ledger, "d1", "c6", 1)
	if _, err := ledger.Authenticate("d1", "c6", 0, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("counter zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.Authenticate("ghost", "c6", 1, 1); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("authentication on an unknown device = %v, want ErrUnknownDevice", err)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectPendingChallengesAndExpire(t *testing.T) {
	ledger := newDNP3Ledger(t)
	mustDevice(t, ledger, "d1")
	mustChallenge(t, ledger, "d1", "c1", 1)
	if _, err := ledger.IssueChallenge("d1", "c2", 1); !errors.Is(err, impl.ErrChallengePending) {
		t.Fatalf("second open challenge in direct mode = %v, want ErrChallengePending", err)
	}
	mustAuthenticate(t, ledger, "d1", "c1", 1, 1)
	if _, err := ledger.Authenticate("d1", "c1", 2, 1); !errors.Is(err, impl.ErrChallengeUsed) {
		t.Fatalf("authentication of an answered challenge = %v, want ErrChallengeUsed", err)
	}
	mustChallenge(t, ledger, "d1", "c2", 1)
	report, err := ledger.Expire("d1")
	if err != nil {
		t.Fatalf("Expire(d1): %v", err)
	}
	checkDNP3Scan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.ExpireReport{Device: "d1", Dropped: 1, Open: 1, Revision: 5}) {
		t.Fatalf("Expire(d1) = %+v, want the answered challenge dropped at revision 5", report)
	}
	if _, ok := ledger.Challenge("c1"); ok {
		t.Fatalf("Challenge(c1) = true, want it dropped")
	}
	if got := ledger.ChallengeCount("d1"); got != 1 {
		t.Fatalf("ChallengeCount(d1) = %d, want 1", got)
	}
	again, err := ledger.Expire("d1")
	if err != nil {
		t.Fatalf("repeated Expire(d1): %v", err)
	}
	again.Scanned = 0
	if again != (impl.ExpireReport{Device: "d1", Dropped: 0, Open: 1, Revision: 5}) {
		t.Fatalf("repeated Expire(d1) = %+v, want no change at revision 5", again)
	}
	if got := ledger.LastExpire(); got != again {
		t.Fatalf("LastExpire() = %+v, want %+v", got, again)
	}
	mustAuthenticate(t, ledger, "d1", "c2", 2, 1)
	if _, err := ledger.Authenticate("d1", "ghost", 3, 1); !errors.Is(err, impl.ErrUnknownChallenge) {
		t.Fatalf("authentication of an unknown challenge = %v, want ErrUnknownChallenge", err)
	}
	stats := ledger.Stats()
	if stats.Expires != 2 || stats.Auths != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two authentications, two passes and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeviceChallengeAndKeyQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxDevices:             2,
		MaxChallengesPerDevice: 2,
		MaxReplayWindow:        4,
		MaxKeyHistory:          2,
		MaxScan:                32,
	}
	ledger := impl.NewDNP3AuthLedger(cfg)
	mustDevice(t, ledger, "d1")
	mustDevice(t, ledger, "d2")
	if _, err := ledger.AddDevice("d3"); !errors.Is(err, impl.ErrDeviceLimit) {
		t.Fatalf("AddDevice past the device capacity = %v, want ErrDeviceLimit", err)
	}
	mustUpdateKey(t, ledger, "d1", 2)
	if _, err := ledger.UpdateKey("d1", 3); !errors.Is(err, impl.ErrKeyHistory) {
		t.Fatalf("UpdateKey past the key history = %v, want ErrKeyHistory", err)
	}
	if _, err := ledger.SetAggregation("d1", true); err != nil {
		t.Fatalf("SetAggregation(d1, true): %v", err)
	}
	mustChallenge(t, ledger, "d1", "c1", 2)
	mustChallenge(t, ledger, "d1", "c2", 2)
	if _, err := ledger.IssueChallenge("d1", "c3", 2); !errors.Is(err, impl.ErrChallengeLimit) {
		t.Fatalf("IssueChallenge past the challenge capacity = %v, want ErrChallengeLimit", err)
	}
	tightDevices := cfg
	tightDevices.MaxDevices = 1
	if err := ledger.Configure(tightDevices); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the device count = %v, want ErrConfig", err)
	}
	tightChallenges := cfg
	tightChallenges.MaxChallengesPerDevice = 1
	if err := ledger.Configure(tightChallenges); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the challenge count = %v, want ErrConfig", err)
	}
	zeroWindow := cfg
	zeroWindow.MaxReplayWindow = 0
	if err := ledger.Configure(zeroWindow); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero replay width = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxDevices:             4,
		MaxChallengesPerDevice: 4,
		MaxReplayWindow:        8,
		MaxKeyHistory:          4,
		MaxScan:                40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustDevice(t, ledger, "d3")
	mustChallenge(t, ledger, "d1", "c3", 2)
	stats := ledger.Stats()
	if stats.Devices != 3 || stats.Keys != 4 || stats.Rejected != 6 || stats.DevicesHeld != 3 {
		t.Fatalf("Stats() = %+v, want three devices, four keys and six rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Devices: 3, Keys: 4, Challenges: 3, Open: 3, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want three devices over four keys", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnAuthenticateAndExpire(t *testing.T) {
	ledger := newDNP3Ledger(t)
	max := ledger.Config().MaxScan
	mustDevice(t, ledger, "d1")
	mustChallenge(t, ledger, "d1", "c1", 1)
	first := mustAuthenticate(t, ledger, "d1", "c1", 1, 1)
	checkDNP3Scan(t, first.Scanned, max)
	mustChallenge(t, ledger, "d1", "c2", 1)
	ticket, err := ledger.BeginAuth("d1", "c2", 2, 1)
	if err != nil {
		t.Fatalf("BeginAuth(d1, c2, 2, 1): %v", err)
	}
	committed, err := ledger.CommitAuth(ticket.Ticket)
	if err != nil {
		t.Fatalf("CommitAuth(%s): %v", ticket.Ticket, err)
	}
	checkDNP3Scan(t, committed.Scanned, max)
	report, err := ledger.Expire("d1")
	if err != nil {
		t.Fatalf("Expire(d1): %v", err)
	}
	checkDNP3Scan(t, report.Scanned, max)
	if got := ledger.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := ledger.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newDNP3Ledger(t)
	mustDevice(t, source, "d1")
	mustDevice(t, source, "d2")
	mustChallenge(t, source, "d1", "c1", 1)
	mustAuthenticate(t, source, "d1", "c1", 1, 1)
	mustUpdateKey(t, source, "d1", 2)
	mustChallenge(t, source, "d1", "c2", 2)
	mustAuthenticate(t, source, "d1", "c2", 2, 2)
	mustChallenge(t, source, "d2", "c3", 1)
	if _, err := source.SetAggregation("d2", true); err != nil {
		t.Fatalf("SetAggregation(d2, true): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewDNP3AuthLedger(impl.Config{
		MaxDevices:             8,
		MaxChallengesPerDevice: 8,
		MaxReplayWindow:        8,
		MaxKeyHistory:          8,
		MaxScan:                48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDNP3Config() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 9 {
		t.Fatalf("Generation() after restore = %d, want 9", got)
	}
	if got := fresh.DeviceCount(); got != 2 {
		t.Fatalf("DeviceCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Device("d1"); !ok || view.KeyGen != 2 || view.Keys != 2 || view.Highest != 2 {
		t.Fatalf("Device(d1) after restore = %+v/%v, want generation two over two counters", view, ok)
	}
	if view, ok := fresh.Device("d2"); !ok || !view.Aggregated || view.Open != 1 {
		t.Fatalf("Device(d2) after restore = %+v/%v, want aggregated mode with one challenge", view, ok)
	}
	if view, ok := fresh.Challenge("c1"); !ok || !view.Used || view.KeyGen != 1 {
		t.Fatalf("Challenge(c1) after restore = %+v/%v, want the answered generation-one challenge", view, ok)
	}
	if view, ok := fresh.Window("d1", 2); !ok || view.Highest != 2 || view.Received != 1 {
		t.Fatalf("Window(d1, 2) after restore = %+v/%v, want the snapshot window", view, ok)
	}
	if _, err := fresh.SetAggregation("d1", true); err != nil {
		t.Fatalf("SetAggregation(d1, true) after restore: %v", err)
	}
	mustChallenge(t, fresh, "d1", "c4", 2)
	if got := fresh.ChallengeCount("d1"); got != 3 {
		t.Fatalf("ChallengeCount(d1) after restore = %d, want 3", got)
	}
	last := mustAuthenticate(t, fresh, "d1", "c4", 3, 2)
	if last.Highest != 3 || last.KeyGen != 2 {
		t.Fatalf("Authenticate(d1, c4, 3, 2) after restore = %+v, want the window continued", last)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	ledger := newDNP3Ledger(t)
	mustDevice(t, ledger, "d1")
	mustChallenge(t, ledger, "d1", "c1", 1)
	mustAuthenticate(t, ledger, "d1", "c1", 1, 1)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-dnp3-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := ledger.Device("d1"); !ok || view.KeyGen != 1 || view.Highest != 1 {
			t.Fatalf("Device(d1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if view, ok := ledger.Challenge("c1"); !ok || !view.Used {
			t.Fatalf("Challenge(c1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAuthsOnDistinctDevices(t *testing.T) {
	cfg := testDNP3Config()
	cfg.MaxDevices = 8
	ledger := impl.NewDNP3AuthLedger(cfg)
	devices := []string{"d0", "d1", "d2", "d3", "d4", "d5"}
	for i, device := range devices {
		mustDevice(t, ledger, device)
		mustChallenge(t, ledger, device, challengeName(i), 1)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(devices))
	for i, device := range devices {
		wg.Add(1)
		go func(index int, id string) {
			defer wg.Done()
			if _, err := ledger.Authenticate(id, challengeName(index), 1, 1); err != nil {
				failures <- err
			}
		}(i, device)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Authenticate: %v", err)
	}
	for _, device := range devices {
		if view, ok := ledger.Device(device); !ok || view.Highest != 1 || view.Open != 0 {
			t.Fatalf("Device(%s) = %+v/%v, want one accepted counter", device, view, ok)
		}
	}
	if got := ledger.Stats().Auths; got != 6 {
		t.Fatalf("Stats().Auths = %d, want 6", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Devices: 6, Keys: 6, Challenges: 6, Open: 0, Received: 6, Revision: 18,
	}) {
		t.Fatalf("Summary() = %+v, want six devices over six counters", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func challengeName(index int) string {
	return "c" + strconv.Itoa(index)
}

func challengeIDs(views []impl.ChallengeView) []string {
	ids := make([]string, 0, len(views))
	for _, view := range views {
		ids = append(ids, view.Challenge)
	}
	return ids
}

package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-freeze-window-handoff"
)

func testFreezeConfig() impl.Config {
	return impl.Config{
		MaxRegions:  6,
		MaxWindows:  8,
		MaxChanges:  12,
		MaxHandoffs: 6,
		MaxScan:     24,
	}
}

func newFreeze(t *testing.T) *impl.FreezeWindowHandoff {
	t.Helper()
	return impl.NewFreezeWindowHandoff(testFreezeConfig())
}

func mustRegisterRegion(t *testing.T, ledger *impl.FreezeWindowHandoff, region string, offset int) impl.RegionView {
	t.Helper()
	view, err := ledger.RegisterRegion(region, offset)
	if err != nil {
		t.Fatalf("RegisterRegion(%s, %d): %v", region, offset, err)
	}
	return view
}

func mustOpenWindow(t *testing.T, ledger *impl.FreezeWindowHandoff, region, window string) impl.OpenReport {
	t.Helper()
	report, err := ledger.OpenWindow(region, window)
	if err != nil {
		t.Fatalf("OpenWindow(%s, %s): %v", region, window, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func mustRelay(t *testing.T, ledger *impl.FreezeWindowHandoff, region, window string) impl.HandoffReport {
	t.Helper()
	report, err := ledger.Relay(region, window)
	if err != nil {
		t.Fatalf("Relay(%s, %s): %v", region, window, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func mustSubmit(t *testing.T, ledger *impl.FreezeWindowHandoff, region, change string) impl.ChangeReceipt {
	t.Helper()
	receipt, err := ledger.SubmitChange(region, change)
	if err != nil {
		t.Fatalf("SubmitChange(%s, %s): %v", region, change, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewHandoffReportsEmptyState(t *testing.T) {
	ledger := impl.NewFreezeWindowHandoff(testFreezeConfig())
	if got := ledger.Config(); got != testFreezeConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testFreezeConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ChainSeq(); got != 0 {
		t.Fatalf("ChainSeq() = %d, want 0", got)
	}
	if got := ledger.Regions(); len(got) != 0 {
		t.Fatalf("Regions() = %v, want none", got)
	}
	if got := ledger.Windows(); len(got) != 0 {
		t.Fatalf("Windows() = %v, want none", got)
	}
	if got := ledger.ActiveWindows(); len(got) != 0 {
		t.Fatalf("ActiveWindows() = %v, want none", got)
	}
	if got := ledger.Changes(); len(got) != 0 {
		t.Fatalf("Changes() = %v, want none", got)
	}
	if got := ledger.BlockedChanges(); len(got) != 0 {
		t.Fatalf("BlockedChanges() = %v, want none", got)
	}
	if got := ledger.Chain(); len(got) != 0 {
		t.Fatalf("Chain() = %+v, want none", got)
	}
	if got, ok := ledger.ChainHead(); ok || got.Window != "" {
		t.Fatalf("ChainHead() = %+v/%v, want no chain", got, ok)
	}
	if view, ok := ledger.Region("r-a"); ok || view.Region != "" {
		t.Fatalf("Region(r-a) = %+v/%v, want an unknown region", view, ok)
	}
	if view, ok := ledger.Window("w-1"); ok || view.Window != "" {
		t.Fatalf("Window(w-1) = %+v/%v, want an unknown window", view, ok)
	}
	if view, ok := ledger.Change("c-1"); ok || view.Change != "" {
		t.Fatalf("Change(c-1) = %+v/%v, want an unknown change", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero", got)
	}
	if got := ledger.LastOpen(); got != (impl.OpenReport{}) {
		t.Fatalf("LastOpen() = %+v, want zero", got)
	}
	if got := ledger.LastHandoff(); got != (impl.HandoffReport{}) {
		t.Fatalf("LastHandoff() = %+v, want zero", got)
	}
	if got := ledger.LastChange(); got != (impl.ChangeReceipt{}) {
		t.Fatalf("LastChange() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newFreeze(t)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxRegions = 0 },
		func(c *impl.Config) { c.MaxWindows = -1 },
		func(c *impl.Config) { c.MaxChanges = 0 },
		func(c *impl.Config) { c.MaxHandoffs = 0 },
		func(c *impl.Config) { c.MaxScan = 0 },
	} {
		bad := testFreezeConfig()
		patch(&bad)
		if err := ledger.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	mustRegisterRegion(t, ledger, "r-a", 0)
	mustRegisterRegion(t, ledger, "r-b", 60)
	tight := testFreezeConfig()
	tight.MaxRegions = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the region count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testFreezeConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
	if got := ledger.Stats().Rejects; got != int64(rejections)+1 {
		t.Fatalf("Stats().Rejects = %d, want %d", got, rejections+1)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	ledger := newFreeze(t)
	wide := impl.Config{
		MaxRegions:  8,
		MaxWindows:  10,
		MaxChanges:  14,
		MaxHandoffs: 8,
		MaxScan:     32,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	region := mustRegisterRegion(t, ledger, "r-a", 0)
	if region != (impl.RegionView{Region: "r-a", Revision: 1}) {
		t.Fatalf("RegisterRegion = %+v, want the region at revision 1", region)
	}
	report := mustOpenWindow(t, ledger, "r-a", "w-1")
	report.Scanned = 0
	if report != (impl.OpenReport{Window: "w-1", Region: "r-a", Seq: 1, Active: 1, Revision: 2}) {
		t.Fatalf("OpenWindow = %+v, want the first chain node at revision 2", report)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestRegisterRegionsAndSchedule(t *testing.T) {
	ledger := newFreeze(t)
	mustRegisterRegion(t, ledger, "r-a", 480)
	mustRegisterRegion(t, ledger, "r-b", -300)
	mustRegisterRegion(t, ledger, "r-c", 0)
	wantNames(t, "Regions()", ledger.Regions(), []string{"r-a", "r-b", "r-c"})
	if got, ok := ledger.Region("r-a"); !ok || got != (impl.RegionView{Region: "r-a", Offset: 480, Revision: 1}) {
		t.Fatalf("Region(r-a) = %+v/%v, want the registered offset", got, ok)
	}
	if got, ok := ledger.Region("r-z"); ok {
		t.Fatalf("Region(r-z) = %+v, want an unknown region", got)
	}
	for i, want := range []impl.ScheduleView{
		{Region: "r-a", LocalHour: 9, Offset: 480, UTCMinute: 60},
		{Region: "r-b", LocalHour: 2, Offset: -300, UTCMinute: 420},
		{Region: "r-c", LocalHour: 23, Offset: 0, UTCMinute: 1380},
	} {
		got, err := ledger.Schedule(want.Region, want.LocalHour)
		if err != nil {
			t.Fatalf("Schedule(%s, %d): %v", want.Region, want.LocalHour, err)
		}
		if got != want {
			t.Fatalf("Schedule(%s, %d) = %+v, want %+v", want.Region, want.LocalHour, got, want)
		}
		_ = i
	}
	if _, err := ledger.Schedule("r-a", 24); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Schedule with an out-of-range hour = %v, want ErrArgument", err)
	}
	if _, err := ledger.Schedule("r-z", 9); !errors.Is(err, impl.ErrUnknownRegion) {
		t.Fatalf("Schedule for an unknown region = %v, want ErrUnknownRegion", err)
	}
	if _, err := ledger.RegisterRegion("r-a", 60); !errors.Is(err, impl.ErrDuplicateRegion) {
		t.Fatalf("repeated RegisterRegion = %v, want ErrDuplicateRegion", err)
	}
	if _, err := ledger.RegisterRegion("r-d", 900); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterRegion with an out-of-range offset = %v, want ErrArgument", err)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want accepted writes only", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenWindowBlocksChanges(t *testing.T) {
	ledger := newFreeze(t)
	mustRegisterRegion(t, ledger, "r-a", 0)
	mustRegisterRegion(t, ledger, "r-b", 60)
	report := mustOpenWindow(t, ledger, "r-a", "w-1")
	report.Scanned = 0
	if report != (impl.OpenReport{Window: "w-1", Region: "r-a", Seq: 1, Active: 1, Revision: 3}) {
		t.Fatalf("OpenWindow = %+v, want the first node at revision 3", report)
	}
	if got, ok := ledger.Region("r-a"); !ok || !got.Frozen || got.Window != "w-1" {
		t.Fatalf("Region(r-a) = %+v/%v, want it frozen on w-1", got, ok)
	}
	if got := ledger.ActiveWindows(); len(got) != 1 || got[0] != "w-1" {
		t.Fatalf("ActiveWindows() = %v, want [w-1]", got)
	}
	blocked := mustSubmit(t, ledger, "r-a", "c-1")
	blocked.Scanned = 0
	if blocked != (impl.ChangeReceipt{Change: "c-1", Region: "r-a", Window: "w-1", Blocked: true, Seq: 1, Revision: 4}) {
		t.Fatalf("SubmitChange(r-a, c-1) = %+v, want it blocked by w-1", blocked)
	}
	allowed := mustSubmit(t, ledger, "r-b", "c-2")
	allowed.Scanned = 0
	if allowed != (impl.ChangeReceipt{Change: "c-2", Region: "r-b", Blocked: false, Seq: 1, Revision: 5}) {
		t.Fatalf("SubmitChange(r-b, c-2) = %+v, want it allowed", allowed)
	}
	wantNames(t, "BlockedChanges()", ledger.BlockedChanges(), []string{"c-1"})
	wantNames(t, "Changes()", ledger.Changes(), []string{"c-1", "c-2"})
	if got, ok := ledger.Change("c-1"); !ok || got != (impl.ChangeView{
		Change: "c-1", Region: "r-a", Window: "w-1", Blocked: true, Revision: 4,
	}) {
		t.Fatalf("Change(c-1) = %+v/%v, want the blocked change", got, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Regions: 2, Windows: 1, Active: 1, Changes: 2, Blocked: 1, Seq: 1, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want one active window and one blocked change", got)
	}
	stats := ledger.Stats()
	if stats.RegionAdds != 2 || stats.Opens != 1 || stats.Changes != 2 || stats.Blocked != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one open and two changes", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRelayMovesFreezeToNextRegion(t *testing.T) {
	ledger := newFreeze(t)
	mustRegisterRegion(t, ledger, "r-a", 0)
	mustRegisterRegion(t, ledger, "r-b", 60)
	mustOpenWindow(t, ledger, "r-a", "w-1")
	mustSubmit(t, ledger, "r-a", "c-1")
	handoff := mustRelay(t, ledger, "r-b", "w-2")
	handoff.Scanned = 0
	if handoff != (impl.HandoffReport{
		From: "r-a", To: "r-b", FromWindow: "w-1", ToWindow: "w-2", Seq: 2, Active: 1, Revision: 5,
	}) {
		t.Fatalf("Relay = %+v, want the chain moved to r-b at revision 5", handoff)
	}
	chain := ledger.Chain()
	if len(chain) != 2 {
		t.Fatalf("Chain() = %+v, want two nodes", chain)
	}
	if chain[0] != (impl.ChainNodeView{Seq: 1, Window: "w-1", Region: "r-a"}) {
		t.Fatalf("chain node 1 = %+v, want the closed r-a window", chain[0])
	}
	if chain[1] != (impl.ChainNodeView{Seq: 2, Window: "w-2", Region: "r-b", Active: true}) {
		t.Fatalf("chain node 2 = %+v, want the active r-b window", chain[1])
	}
	if got, ok := ledger.ChainHead(); !ok || got.Window != "w-2" || !got.Active {
		t.Fatalf("ChainHead() = %+v/%v, want w-2", got, ok)
	}
	if got := ledger.ChainSeq(); got != 2 {
		t.Fatalf("ChainSeq() = %d, want 2", got)
	}
	blocked := mustSubmit(t, ledger, "r-b", "c-2")
	if !blocked.Blocked || blocked.Window != "w-2" || blocked.Revision != 6 {
		t.Fatalf("SubmitChange(r-b, c-2) = %+v, want it blocked by w-2", blocked)
	}
	stats := ledger.Stats()
	if stats.Handoffs != 1 || stats.Opens != 1 || stats.Blocked != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one relay and two blocked changes", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCloseWindowClearsFreeze(t *testing.T) {
	ledger := newFreeze(t)
	mustRegisterRegion(t, ledger, "r-a", 0)
	mustOpenWindow(t, ledger, "r-a", "w-1")
	mustSubmit(t, ledger, "r-a", "c-1")
	view, err := ledger.CloseWindow("w-1")
	if err != nil {
		t.Fatalf("CloseWindow: %v", err)
	}
	if view != (impl.WindowView{Window: "w-1", Region: "r-a", Seq: 1, Open: false, Blocked: 1, Revision: 4}) {
		t.Fatalf("CloseWindow = %+v, want the window closed at revision 4", view)
	}
	if got := ledger.ActiveWindows(); len(got) != 0 {
		t.Fatalf("ActiveWindows() = %v, want none", got)
	}
	if got, ok := ledger.ActiveWindow("r-a"); ok || got.Window != "" {
		t.Fatalf("ActiveWindow(r-a) = %+v/%v, want no active window", got, ok)
	}
	if got, ok := ledger.Region("r-a"); !ok || got.Frozen || got.Window != "" {
		t.Fatalf("Region(r-a) = %+v/%v, want the freeze cleared", got, ok)
	}
	chain := ledger.Chain()
	if len(chain) != 1 || chain[0].Active {
		t.Fatalf("Chain() = %+v, want one inactive node", chain)
	}
	if got, ok := ledger.ChainHead(); ok {
		t.Fatalf("ChainHead() = %+v, want no active node", got)
	}
	if _, err := ledger.CloseWindow("w-1"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("repeated CloseWindow = %v, want ErrWindowClosed", err)
	}
	if got := ledger.Stats().Rejects; got != 1 {
		t.Fatalf("Stats().Rejects = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedChanges(t *testing.T) {
	ledger := newFreeze(t)
	mustRegisterRegion(t, ledger, "r-a", 0)
	if _, err := ledger.SubmitChange("r-z", "c-1"); !errors.Is(err, impl.ErrUnknownRegion) {
		t.Fatalf("SubmitChange for an unknown region = %v, want ErrUnknownRegion", err)
	}
	if _, err := ledger.SubmitChange("", "c-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SubmitChange with an empty region = %v, want ErrArgument", err)
	}
	if _, err := ledger.SubmitChange("r-a", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SubmitChange with an empty change = %v, want ErrArgument", err)
	}
	mustSubmit(t, ledger, "r-a", "c-1")
	if _, err := ledger.SubmitChange("r-a", "c-1"); !errors.Is(err, impl.ErrDuplicateChange) {
		t.Fatalf("repeated SubmitChange = %v, want ErrDuplicateChange", err)
	}
	if _, err := ledger.ReleaseChange("c-9"); !errors.Is(err, impl.ErrUnknownChange) {
		t.Fatalf("ReleaseChange for an unknown change = %v, want ErrUnknownChange", err)
	}
	if _, err := ledger.ReleaseChange("c-1"); !errors.Is(err, impl.ErrChangeNotBlocked) {
		t.Fatalf("ReleaseChange of an unblocked change = %v, want ErrChangeNotBlocked", err)
	}
	if got := ledger.Stats().Rejects; got != 6 {
		t.Fatalf("Stats().Rejects = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want accepted writes only", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedWindows(t *testing.T) {
	ledger := newFreeze(t)
	mustRegisterRegion(t, ledger, "r-a", 0)
	if _, err := ledger.OpenWindow("r-z", "w-1"); !errors.Is(err, impl.ErrUnknownRegion) {
		t.Fatalf("OpenWindow for an unknown region = %v, want ErrUnknownRegion", err)
	}
	if _, err := ledger.OpenWindow("r-a", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenWindow with an empty identifier = %v, want ErrArgument", err)
	}
	mustOpenWindow(t, ledger, "r-a", "w-1")
	if _, err := ledger.OpenWindow("r-a", "w-2"); !errors.Is(err, impl.ErrWindowActive) {
		t.Fatalf("OpenWindow while a window is active = %v, want ErrWindowActive", err)
	}
	if _, err := ledger.CloseWindow("w-9"); !errors.Is(err, impl.ErrUnknownWindow) {
		t.Fatalf("CloseWindow for an unknown window = %v, want ErrUnknownWindow", err)
	}
	if got := ledger.Stats().Rejects; got != 4 {
		t.Fatalf("Stats().Rejects = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegionQuota(t *testing.T) {
	ledger := newFreeze(t)
	for i := 0; i < 6; i++ {
		mustRegisterRegion(t, ledger, "r-"+string(rune('0'+i)), i*30)
	}
	if _, err := ledger.RegisterRegion("r-x", 0); !errors.Is(err, impl.ErrRegionLimit) {
		t.Fatalf("RegisterRegion past the quota = %v, want ErrRegionLimit", err)
	}
	if got := ledger.Stats().Rejects; got != 1 {
		t.Fatalf("Stats().Rejects = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Regions: 6, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want six regions", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestChangeQuota(t *testing.T) {
	ledger := newFreeze(t)
	mustRegisterRegion(t, ledger, "r-a", 0)
	for i := 0; i < 12; i++ {
		mustSubmit(t, ledger, "r-a", "c-"+string(rune('0'+i)))
	}
	if _, err := ledger.SubmitChange("r-a", "c-x"); !errors.Is(err, impl.ErrChangeLimit) {
		t.Fatalf("SubmitChange past the quota = %v, want ErrChangeLimit", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Regions: 1, Windows: 0, Active: 0, Changes: 12, Blocked: 0, Released: 0, Seq: 0, Revision: 13,
	}) {
		t.Fatalf("Summary() = %+v, want twelve allowed changes", got)
	}
	if got := ledger.Stats().Rejects; got != 1 {
		t.Fatalf("Stats().Rejects = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsChain(t *testing.T) {
	source := newFreeze(t)
	mustRegisterRegion(t, source, "r-a", 0)
	mustRegisterRegion(t, source, "r-b", 60)
	mustOpenWindow(t, source, "r-a", "w-1")
	mustSubmit(t, source, "r-a", "c-1")
	mustRelay(t, source, "r-b", "w-2")
	mustSubmit(t, source, "r-b", "c-2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewFreezeWindowHandoff(impl.Config{
		MaxRegions:  10,
		MaxWindows:  10,
		MaxChanges:  16,
		MaxHandoffs: 8,
		MaxScan:     40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testFreezeConfig() {
		t.Fatalf("Config() after restore = %+v, want %+v", got, testFreezeConfig())
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.ChainSeq(); got != 2 {
		t.Fatalf("ChainSeq() after restore = %d, want 2", got)
	}
	wantNames(t, "Regions() after restore", fresh.Regions(), []string{"r-a", "r-b"})
	chain := fresh.Chain()
	if len(chain) != 2 ||
		chain[0] != (impl.ChainNodeView{Seq: 1, Window: "w-1", Region: "r-a"}) ||
		chain[1] != (impl.ChainNodeView{Seq: 2, Window: "w-2", Region: "r-b", Active: true}) {
		t.Fatalf("Chain() after restore = %+v, want the two snapshot nodes", chain)
	}
	if got := fresh.ActiveWindows(); len(got) != 1 || got[0] != "w-2" {
		t.Fatalf("ActiveWindows() after restore = %v, want [w-2]", got)
	}
	if got, ok := fresh.Window("w-1"); !ok || got != (impl.WindowView{
		Window: "w-1", Region: "r-a", Seq: 1, Open: false, Blocked: 1, Revision: 4,
	}) {
		t.Fatalf("Window(w-1) after restore = %+v/%v, want the closed first node", got, ok)
	}
	if got, ok := fresh.Region("r-b"); !ok || !got.Frozen || got.Window != "w-2" {
		t.Fatalf("Region(r-b) after restore = %+v/%v, want it frozen on w-2", got, ok)
	}
	wantNames(t, "BlockedChanges() after restore", fresh.BlockedChanges(), []string{"c-1", "c-2"})
	stats := fresh.Stats()
	if stats.RegionAdds != 2 || stats.Opens != 1 || stats.Handoffs != 1 ||
		stats.Changes != 2 || stats.Blocked != 2 || stats.Restores != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	next := mustSubmit(t, fresh, "r-b", "c-3")
	if !next.Blocked || next.Window != "w-2" || next.Revision != 7 {
		t.Fatalf("SubmitChange(r-b, c-3) after restore = %+v, want it blocked by w-2", next)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newFreeze(t)
	mustRegisterRegion(t, source, "r-a", 0)
	mustOpenWindow(t, source, "r-a", "w-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewFreezeWindowHandoff(testFreezeConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(valid): %v", err)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	payloads := [][]byte{nil, []byte("not-a-freeze-window-snapshot"), data[:len(data)/2]}
	for i, payload := range payloads {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		wantNames(t, "Regions() after rejected payload", fresh.Regions(), []string{"r-a"})
		wantNames(t, "ActiveWindows() after rejected payload", fresh.ActiveWindows(), []string{"w-1"})
		if got := fresh.Stats().Restores; got != 1 {
			t.Fatalf("Stats().Restores after rejected payload %d = %d, want 1", i, got)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelChangesOnDistinctRegions(t *testing.T) {
	ledger := newFreeze(t)
	regions := []string{"r-0", "r-1", "r-2", "r-3", "r-4", "r-5"}
	for i, region := range regions {
		mustRegisterRegion(t, ledger, region, i*30)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(regions))
	for i, region := range regions {
		wg.Add(1)
		go func(index int, name string) {
			defer wg.Done()
			if _, err := ledger.SubmitChange(name, "c-"+string(rune('0'+index))); err != nil {
				failures <- err
			}
		}(i, region)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("SubmitChange: %v", err)
	}
	if got := ledger.Changes(); len(got) != 6 {
		t.Fatalf("Changes() = %v, want six changes", got)
	}
	if got := ledger.BlockedChanges(); len(got) != 0 {
		t.Fatalf("BlockedChanges() = %v, want none", got)
	}
	stats := ledger.Stats()
	if stats.Changes != 6 || stats.Blocked != 0 || stats.Rejects != 0 || stats.RegionAdds != 6 {
		t.Fatalf("Stats() = %+v, want six accepted changes", stats)
	}
	if got := ledger.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRelays(t *testing.T) {
	ledger := newFreeze(t)
	mustRegisterRegion(t, ledger, "r-a", 0)
	if _, err := ledger.Relay("ghost", "w-1"); !errors.Is(err, impl.ErrUnknownRegion) {
		t.Fatalf("Relay for an unknown region = %v, want ErrUnknownRegion", err)
	}
	if _, err := ledger.Relay("r-a", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Relay with an empty window = %v, want ErrArgument", err)
	}
	first := mustRelay(t, ledger, "r-a", "w-1")
	if first.Seq != 1 || first.From != "" || first.FromWindow != "" || first.Active != 1 {
		t.Fatalf("Relay from an idle chain = %+v, want the first node", first)
	}
	if _, err := ledger.CloseWindow("w-1"); err != nil {
		t.Fatalf("CloseWindow: %v", err)
	}
	if _, err := ledger.Relay("r-a", "w-1"); !errors.Is(err, impl.ErrDuplicateWindow) {
		t.Fatalf("Relay with a reused window = %v, want ErrDuplicateWindow", err)
	}
	if got := ledger.Stats().Rejects; got != 3 {
		t.Fatalf("Stats().Rejects = %d, want 3", got)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

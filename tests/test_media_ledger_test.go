package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-removable-media-import"
)

func testMediaConfig() impl.Config {
	return impl.Config{
		MaxDevices:     6,
		MaxQuarantine:  4,
		MaxConclusions: 6,
		MaxScan:        32,
	}
}

func newMedia(t *testing.T) *impl.MediaLedger {
	t.Helper()
	return impl.NewMediaLedger(testMediaConfig())
}

func mustInsert(t *testing.T, ledger *impl.MediaLedger, device string, generation uint64) impl.DeviceView {
	t.Helper()
	view, err := ledger.InsertDevice(device, generation)
	if err != nil {
		t.Fatalf("InsertDevice(%s, %d): %v", device, generation, err)
	}
	return view
}

func mustScan(t *testing.T, ledger *impl.MediaLedger, device string, findings int, expected uint64) impl.ScanReceipt {
	t.Helper()
	receipt, err := ledger.ScanDevice(device, findings, expected)
	if err != nil {
		t.Fatalf("ScanDevice(%s, %d, %d): %v", device, findings, expected, err)
	}
	checkMediaScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustBeginMount(t *testing.T, ledger *impl.MediaLedger, device string, expected uint64) impl.MountTicket {
	t.Helper()
	ticket, err := ledger.BeginMount(device, expected)
	if err != nil {
		t.Fatalf("BeginMount(%s, %d): %v", device, expected, err)
	}
	return ticket
}

func mustCommitMount(t *testing.T, ledger *impl.MediaLedger, ticket string) impl.MountReport {
	t.Helper()
	report, err := ledger.CommitMount(ticket)
	if err != nil {
		t.Fatalf("CommitMount(%s): %v", ticket, err)
	}
	checkMediaScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func mustMountDevice(t *testing.T, ledger *impl.MediaLedger, device string, expected uint64) impl.MountReport {
	t.Helper()
	report, err := ledger.MountDevice(device, expected)
	if err != nil {
		t.Fatalf("MountDevice(%s, %d): %v", device, expected, err)
	}
	checkMediaScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkMediaScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 0 and %d", scanned, max)
	}
}

func wantMediaStrings(t *testing.T, what string, got, want []string) {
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

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewMediaLedger(testMediaConfig())
	if got := ledger.Config(); got != testMediaConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testMediaConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.DeviceCount(); got != 0 {
		t.Fatalf("DeviceCount() = %d, want 0", got)
	}
	if view, ok := ledger.Device("d1"); ok || view.Device != "" {
		t.Fatalf("Device(d1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Devices(); len(got) != 0 {
		t.Fatalf("Devices() = %v, want none", got)
	}
	if view, ok := ledger.Conclusion("d1"); ok || view.Device != "" {
		t.Fatalf("Conclusion(d1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.ConclusionCount(); got != 0 {
		t.Fatalf("ConclusionCount() = %d, want 0", got)
	}
	if view, ok := ledger.QuarantineAt("d1"); ok || view.Device != "" {
		t.Fatalf("QuarantineAt(d1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.QuarantineCount(); got != 0 {
		t.Fatalf("QuarantineCount() = %d, want 0", got)
	}
	if got := ledger.Quarantine(); len(got) != 0 {
		t.Fatalf("Quarantine() = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastInsert(); got != (impl.DeviceView{}) {
		t.Fatalf("LastInsert() = %+v, want zero", got)
	}
	if got := ledger.LastScan(); got != (impl.ScanReceipt{}) {
		t.Fatalf("LastScan() = %+v, want zero", got)
	}
	if got := ledger.LastMount(); got != (impl.MountReport{}) {
		t.Fatalf("LastMount() = %+v, want zero", got)
	}
	if got := ledger.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newMedia(t)
	mustInsert(t, ledger, "d1", 1)
	mustInsert(t, ledger, "d2", 1)
	tight := testMediaConfig()
	tight.MaxDevices = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the device count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testMediaConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testMediaConfig()
	negative.MaxQuarantine = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative quarantine bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxDevices:     8,
		MaxQuarantine:  8,
		MaxConclusions: 8,
		MaxScan:        40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustInsert(t, ledger, "d3", 1)
	if view != (impl.DeviceView{Device: "d3", Generation: 1, Inserted: true}) {
		t.Fatalf("InsertDevice(d3) = %+v, want a fresh device", view)
	}
	stats := ledger.Stats()
	if stats.Inserts != 3 || stats.Rejected != 3 || stats.DevicesHeld != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three inserts and three rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Devices: 3, Inserted: 3, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want three inserted devices", got)
	}
	if got := ledger.LastInsert(); got != view {
		t.Fatalf("LastInsert() = %+v, want %+v", got, view)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInsertRemoveAndReinsertGenerations(t *testing.T) {
	ledger := newMedia(t)
	first := mustInsert(t, ledger, "d1", 1)
	if first != (impl.DeviceView{Device: "d1", Generation: 1, Inserted: true}) {
		t.Fatalf("InsertDevice(d1, 1) = %+v, want the first generation", first)
	}
	if _, err := ledger.InsertDevice("d1", 1); !errors.Is(err, impl.ErrDeviceInserted) {
		t.Fatalf("repeated InsertDevice = %v, want ErrDeviceInserted", err)
	}
	removed, err := ledger.RemoveDevice("d1", 1)
	if err != nil {
		t.Fatalf("RemoveDevice(d1, 1): %v", err)
	}
	if removed != (impl.DeviceView{Device: "d1", Generation: 1}) {
		t.Fatalf("RemoveDevice(d1, 1) = %+v, want the removed first generation", removed)
	}
	if _, err := ledger.RemoveDevice("d1", 1); !errors.Is(err, impl.ErrDeviceMissing) {
		t.Fatalf("repeated RemoveDevice = %v, want ErrDeviceMissing", err)
	}
	if _, err := ledger.InsertDevice("d1", 1); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("InsertDevice at the old generation = %v, want ErrGenerationOrder", err)
	}
	second := mustInsert(t, ledger, "d1", 2)
	if second != (impl.DeviceView{Device: "d1", Generation: 2, Inserted: true}) {
		t.Fatalf("InsertDevice(d1, 2) = %+v, want the second generation", second)
	}
	if got := ledger.DeviceCount(); got != 1 {
		t.Fatalf("DeviceCount() = %d, want 1", got)
	}
	wantMediaStrings(t, "Devices()", ledger.Devices(), []string{"d1"})
	stats := ledger.Stats()
	if stats.Inserts != 2 || stats.Removes != 1 || stats.Rejected != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two inserts and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanAndMountHappyPath(t *testing.T) {
	ledger := newMedia(t)
	mustInsert(t, ledger, "d1", 1)
	scan := mustScan(t, ledger, "d1", 0, 1)
	scan.Scanned = 0
	if scan != (impl.ScanReceipt{Device: "d1", Generation: 1, Clean: true, Revision: 2}) {
		t.Fatalf("ScanDevice(d1, 0) = %+v, want a clean scan at revision 2", scan)
	}
	if view, ok := ledger.Conclusion("d1"); !ok || view != (impl.ScanResult{
		Device: "d1", Generation: 1, Clean: true,
	}) {
		t.Fatalf("Conclusion(d1) = %+v/%v, want the clean conclusion", view, ok)
	}
	if view, ok := ledger.Device("d1"); !ok || view.Quarantined {
		t.Fatalf("Device(d1) = %+v/%v, want it not quarantined", view, ok)
	}
	ticket := mustBeginMount(t, ledger, "d1", 1)
	if ticket != (impl.MountTicket{Ticket: "mount-1", Device: "d1", Generation: 1}) {
		t.Fatalf("BeginMount(d1, 1) = %+v, want the first ticket", ticket)
	}
	mount := mustCommitMount(t, ledger, ticket.Ticket)
	mount.Scanned = 0
	if mount != (impl.MountReport{Device: "d1", Generation: 1, Ticket: "mount-1", Mounts: 1, Revision: 3}) {
		t.Fatalf("CommitMount = %+v, want the first mount at revision 3", mount)
	}
	if view, ok := ledger.Device("d1"); !ok || !view.Mounted || view.Mounts != 1 {
		t.Fatalf("Device(d1) = %+v/%v, want it mounted once", view, ok)
	}
	if view, ok := ledger.Conclusion("d1"); !ok || !view.Consumed {
		t.Fatalf("Conclusion(d1) = %+v/%v, want the conclusion consumed", view, ok)
	}
	if _, err := ledger.BeginMount("d1", 1); !errors.Is(err, impl.ErrDeviceMounted) {
		t.Fatalf("BeginMount while mounted = %v, want ErrDeviceMounted", err)
	}
	unmounted, err := ledger.UnmountDevice("d1", 1)
	if err != nil {
		t.Fatalf("UnmountDevice(d1, 1): %v", err)
	}
	if unmounted != (impl.DeviceView{Device: "d1", Generation: 1, Inserted: true, Mounts: 1}) {
		t.Fatalf("UnmountDevice(d1, 1) = %+v, want it inserted and unmounted", unmounted)
	}
	if _, err := ledger.BeginMount("d1", 1); !errors.Is(err, impl.ErrNotScanned) {
		t.Fatalf("BeginMount with a consumed scan = %v, want ErrNotScanned", err)
	}
	mustScan(t, ledger, "d1", 0, 1)
	second := mustMountDevice(t, ledger, "d1", 1)
	second.Scanned = 0
	if second != (impl.MountReport{Device: "d1", Generation: 1, Ticket: "mount-2", Mounts: 2, Revision: 6}) {
		t.Fatalf("MountDevice(d1, 1) = %+v, want the second mount at revision 6", second)
	}
	stats := ledger.Stats()
	if stats.Inserts != 1 || stats.Scans != 2 || stats.Mounts != 2 || stats.Unmounts != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two scans, two mounts and two rejections", stats)
	}
	if got := ledger.LastMount(); got != second {
		t.Fatalf("LastMount() = %+v, want %+v", got, second)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInfectedScanQuarantinesDevice(t *testing.T) {
	ledger := newMedia(t)
	mustInsert(t, ledger, "d1", 1)
	scan := mustScan(t, ledger, "d1", 3, 1)
	scan.Scanned = 0
	if scan != (impl.ScanReceipt{Device: "d1", Generation: 1, Findings: 3, Revision: 2}) {
		t.Fatalf("ScanDevice(d1, 3) = %+v, want a quarantined scan at revision 2", scan)
	}
	if view, ok := ledger.Conclusion("d1"); !ok || view.Clean || view.Findings != 3 {
		t.Fatalf("Conclusion(d1) = %+v/%v, want the infected conclusion", view, ok)
	}
	if view, ok := ledger.QuarantineAt("d1"); !ok || view != (impl.QuarantineView{
		Device: "d1", Generation: 1, Findings: 3,
	}) {
		t.Fatalf("QuarantineAt(d1) = %+v/%v, want the quarantined scan", view, ok)
	}
	if got := ledger.QuarantineCount(); got != 1 {
		t.Fatalf("QuarantineCount() = %d, want 1", got)
	}
	if view, ok := ledger.Device("d1"); !ok || !view.Quarantined {
		t.Fatalf("Device(d1) = %+v/%v, want it quarantined", view, ok)
	}
	if _, err := ledger.BeginMount("d1", 1); !errors.Is(err, impl.ErrQuarantined) {
		t.Fatalf("BeginMount on a quarantined device = %v, want ErrQuarantined", err)
	}
	if _, err := ledger.MountDevice("d1", 1); !errors.Is(err, impl.ErrQuarantined) {
		t.Fatalf("MountDevice on a quarantined device = %v, want ErrQuarantined", err)
	}
	mustScan(t, ledger, "d1", 0, 1)
	if got := ledger.QuarantineCount(); got != 0 {
		t.Fatalf("QuarantineCount() after the clean scan = %d, want 0", got)
	}
	if view, ok := ledger.Device("d1"); !ok || view.Quarantined {
		t.Fatalf("Device(d1) = %+v/%v, want the quarantine released", view, ok)
	}
	mount := mustMountDevice(t, ledger, "d1", 1)
	if mount.Revision != 4 || mount.Mounts != 1 {
		t.Fatalf("MountDevice(d1) = %+v, want the first mount at revision 4", mount)
	}
	stats := ledger.Stats()
	if stats.Scans != 2 || stats.Quarantines != 1 || stats.Mounts != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one quarantine and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepKeepsCurrentQuarantine(t *testing.T) {
	ledger := newMedia(t)
	mustInsert(t, ledger, "d1", 1)
	mustScan(t, ledger, "d1", 2, 1)
	sweep, err := ledger.SweepQuarantine()
	if err != nil {
		t.Fatalf("SweepQuarantine(): %v", err)
	}
	checkMediaScan(t, sweep.Scanned, ledger.Config().MaxScan)
	sweep.Scanned = 0
	if sweep != (impl.SweepReport{Before: 1, After: 1, Kept: 1, Revision: 3}) {
		t.Fatalf("SweepQuarantine() = %+v, want the current quarantine kept at revision 3", sweep)
	}
	if got := ledger.QuarantineCount(); got != 1 {
		t.Fatalf("QuarantineCount() after the sweep = %d, want 1", got)
	}
	if view, ok := ledger.Device("d1"); !ok || !view.Quarantined {
		t.Fatalf("Device(d1) = %+v/%v, want it still quarantined", view, ok)
	}
	if got := ledger.LastSweep(); got != sweep {
		t.Fatalf("LastSweep() = %+v, want %+v", got, sweep)
	}
	stats := ledger.Stats()
	if stats.Sweeps != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one sweep at revision 3", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeviceConclusionAndQuarantineQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxDevices:     2,
		MaxQuarantine:  1,
		MaxConclusions: 2,
		MaxScan:        16,
	}
	ledger := impl.NewMediaLedger(cfg)
	mustInsert(t, ledger, "d1", 1)
	mustInsert(t, ledger, "d2", 1)
	if _, err := ledger.InsertDevice("d3", 1); !errors.Is(err, impl.ErrDeviceLimit) {
		t.Fatalf("InsertDevice past the device capacity = %v, want ErrDeviceLimit", err)
	}
	mustScan(t, ledger, "d1", 1, 1)
	if _, err := ledger.ScanDevice("d2", 1, 1); !errors.Is(err, impl.ErrQuarantineLimit) {
		t.Fatalf("ScanDevice past the quarantine capacity = %v, want ErrQuarantineLimit", err)
	}
	if got := ledger.ConclusionCount(); got != 1 {
		t.Fatalf("ConclusionCount() after the rejected scan = %d, want 1", got)
	}
	mustScan(t, ledger, "d1", 2, 1)
	if view, ok := ledger.QuarantineAt("d1"); !ok || view.Findings != 2 {
		t.Fatalf("QuarantineAt(d1) = %+v/%v, want the updated findings", view, ok)
	}
	tightDevices := cfg
	tightDevices.MaxDevices = 1
	if err := ledger.Configure(tightDevices); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the device count = %v, want ErrConfig", err)
	}
	tightQuarantine := cfg
	tightQuarantine.MaxQuarantine = 0
	if err := ledger.Configure(tightQuarantine); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the quarantine count = %v, want ErrConfig", err)
	}
	tightConclusions := cfg
	tightConclusions.MaxConclusions = 0
	if err := ledger.Configure(tightConclusions); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the conclusion count = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxDevices:     4,
		MaxQuarantine:  4,
		MaxConclusions: 4,
		MaxScan:        24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustInsert(t, ledger, "d3", 1)
	mustScan(t, ledger, "d3", 0, 1)
	if got := ledger.Summary(); got != (impl.Summary{
		Devices: 3, Inserted: 3, Quarantined: 1, Conclusions: 2, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want three devices over two conclusions", got)
	}
	stats := ledger.Stats()
	if stats.Inserts != 3 || stats.Scans != 3 || stats.Quarantines != 2 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want three scans and five rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanAndSweepBudget(t *testing.T) {
	cfg := impl.Config{
		MaxDevices:     6,
		MaxQuarantine:  4,
		MaxConclusions: 6,
		MaxScan:        8,
	}
	ledger := impl.NewMediaLedger(cfg)
	mustInsert(t, ledger, "d1", 1)
	scan := mustScan(t, ledger, "d1", 0, 1)
	checkMediaScan(t, scan.Scanned, ledger.Config().MaxScan)
	sweep, err := ledger.SweepQuarantine()
	if err != nil {
		t.Fatalf("SweepQuarantine(): %v", err)
	}
	checkMediaScan(t, sweep.Scanned, ledger.Config().MaxScan)
	if got := ledger.Stats().Scanned; got < 0 || got > ledger.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 0 and %d", got, ledger.Config().MaxScan)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newMedia(t)
	mustInsert(t, source, "d1", 1)
	mustScan(t, source, "d1", 0, 1)
	mustMountDevice(t, source, "d1", 1)
	mustInsert(t, source, "d2", 1)
	mustScan(t, source, "d2", 2, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewMediaLedger(impl.Config{
		MaxDevices:     10,
		MaxQuarantine:  10,
		MaxConclusions: 10,
		MaxScan:        48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testMediaConfig() {
		t.Fatalf("Config() after restore = %+v, want %+v", got, testMediaConfig())
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.DeviceCount(); got != 2 {
		t.Fatalf("DeviceCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Device("d1"); !ok || !view.Mounted || view.Mounts != 1 || view.Generation != 1 {
		t.Fatalf("Device(d1) after restore = %+v/%v, want the mounted first generation", view, ok)
	}
	if view, ok := fresh.Conclusion("d1"); !ok || !view.Clean || !view.Consumed {
		t.Fatalf("Conclusion(d1) after restore = %+v/%v, want the consumed clean scan", view, ok)
	}
	if view, ok := fresh.QuarantineAt("d2"); !ok || view != (impl.QuarantineView{
		Device: "d2", Generation: 1, Findings: 2,
	}) {
		t.Fatalf("QuarantineAt(d2) after restore = %+v/%v, want the quarantined scan", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		Devices: 2, Inserted: 2, Mounted: 1, Quarantined: 1, Conclusions: 2, Revision: 5,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if _, err := fresh.UnmountDevice("d1", 1); err != nil {
		t.Fatalf("UnmountDevice(d1, 1) after restore: %v", err)
	}
	mustInsert(t, fresh, "d1", 2)
	mustScan(t, fresh, "d1", 0, 2)
	report := mustMountDevice(t, fresh, "d1", 2)
	if report.Generation != 2 || report.Mounts != 2 || report.Revision != 9 {
		t.Fatalf("MountDevice(d1, 2) after restore = %+v, want the second generation at revision 9", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	ledger := newMedia(t)
	mustInsert(t, ledger, "d1", 1)
	mustScan(t, ledger, "d1", 0, 1)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-media-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if got := ledger.DeviceCount(); got != 1 {
			t.Fatalf("DeviceCount() after rejected payload %d = %d, want 1", i, got)
		}
		if view, ok := ledger.Conclusion("d1"); !ok || !view.Clean || view.Consumed {
			t.Fatalf("Conclusion(d1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelInsertionOnDistinctDevices(t *testing.T) {
	ledger := newMedia(t)
	devices := []string{"d0", "d1", "d2", "d3", "d4", "d5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(devices))
	for _, device := range devices {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := ledger.InsertDevice(id, 1); err != nil {
				failures <- err
			}
		}(device)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel InsertDevice: %v", err)
	}
	if got := ledger.DeviceCount(); got != 6 {
		t.Fatalf("DeviceCount() = %d, want 6", got)
	}
	for _, device := range devices {
		if view, ok := ledger.Device(device); !ok || !view.Inserted || view.Generation != 1 {
			t.Fatalf("Device(%s) = %+v/%v, want an inserted first generation", device, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Inserts != 6 || stats.Rejected != 0 || stats.DevicesHeld != 6 {
		t.Fatalf("Stats() = %+v, want six inserts", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Devices: 6, Inserted: 6, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want six inserted devices", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedArguments(t *testing.T) {
	ledger := newMedia(t)
	if _, err := ledger.InsertDevice("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("InsertDevice with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.InsertDevice("d1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("InsertDevice at generation zero = %v, want ErrArgument", err)
	}
	mustInsert(t, ledger, "d1", 1)
	if _, err := ledger.InsertDevice("d1", 1); !errors.Is(err, impl.ErrDeviceInserted) {
		t.Fatalf("repeated InsertDevice = %v, want ErrDeviceInserted", err)
	}
	if _, err := ledger.RemoveDevice("ghost", 1); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("RemoveDevice for an unknown device = %v, want ErrUnknownDevice", err)
	}
	if _, err := ledger.RemoveDevice("d1", 2); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("RemoveDevice with the wrong generation = %v, want ErrGeneration", err)
	}
	if _, err := ledger.ScanDevice("ghost", 0, 1); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("ScanDevice for an unknown device = %v, want ErrUnknownDevice", err)
	}
	if _, err := ledger.ScanDevice("d1", 0, 2); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("ScanDevice with the wrong generation = %v, want ErrGeneration", err)
	}
	if _, err := ledger.ScanDevice("d1", -1, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ScanDevice with negative findings = %v, want ErrArgument", err)
	}
	mustScan(t, ledger, "d1", 0, 1)
	if _, err := ledger.BeginMount("ghost", 1); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("BeginMount for an unknown device = %v, want ErrUnknownDevice", err)
	}
	if _, err := ledger.BeginMount("d1", 2); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("BeginMount with the wrong generation = %v, want ErrGeneration", err)
	}
	ticket := mustBeginMount(t, ledger, "d1", 1)
	if _, err := ledger.CommitMount("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitMount for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if err := ledger.AbortMount(ticket.Ticket); err != nil {
		t.Fatalf("AbortMount(%s): %v", ticket.Ticket, err)
	}
	if err := ledger.AbortMount(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbortMount = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.CommitMount(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("CommitMount after the abort = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.UnmountDevice("d1", 1); !errors.Is(err, impl.ErrNotMounted) {
		t.Fatalf("UnmountDevice while not mounted = %v, want ErrNotMounted", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 14 || stats.Revision != 2 || stats.Inserts != 1 || stats.Scans != 1 {
		t.Fatalf("Stats() = %+v, want fourteen rejections at revision 2", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMountTicketLifecycle(t *testing.T) {
	ledger := newMedia(t)
	mustInsert(t, ledger, "d1", 1)
	mustScan(t, ledger, "d1", 0, 1)
	ticket := mustBeginMount(t, ledger, "d1", 1)
	if err := ledger.AbortMount(ticket.Ticket); err != nil {
		t.Fatalf("AbortMount(%s): %v", ticket.Ticket, err)
	}
	if err := ledger.AbortMount(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbortMount = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.CommitMount(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("CommitMount after the abort = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.CommitMount("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitMount for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	second := mustBeginMount(t, ledger, "d1", 1)
	if second.Ticket != "mount-2" {
		t.Fatalf("second BeginMount ticket = %q, want mount-2", second.Ticket)
	}
	report := mustCommitMount(t, ledger, second.Ticket)
	if report.Mounts != 1 || report.Revision != 3 {
		t.Fatalf("CommitMount = %+v, want the first mount at revision 3", report)
	}
	if _, err := ledger.CommitMount(second.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated CommitMount = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.UnmountDevice("d1", 1); err != nil {
		t.Fatalf("UnmountDevice(d1, 1): %v", err)
	}
	if _, err := ledger.BeginMount("d1", 1); !errors.Is(err, impl.ErrNotScanned) {
		t.Fatalf("BeginMount with a consumed scan = %v, want ErrNotScanned", err)
	}
	mustScan(t, ledger, "d1", 0, 1)
	mustMountDevice(t, ledger, "d1", 1)
	stats := ledger.Stats()
	if stats.Rejected != 5 || stats.Mounts != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want five rejections and two mounts", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRemoveMountedDeviceAndReinsert(t *testing.T) {
	ledger := newMedia(t)
	mustInsert(t, ledger, "d1", 1)
	mustScan(t, ledger, "d1", 0, 1)
	mustMountDevice(t, ledger, "d1", 1)
	if _, err := ledger.RemoveDevice("d1", 1); !errors.Is(err, impl.ErrDeviceMounted) {
		t.Fatalf("RemoveDevice while mounted = %v, want ErrDeviceMounted", err)
	}
	if _, err := ledger.UnmountDevice("d1", 1); err != nil {
		t.Fatalf("UnmountDevice(d1, 1): %v", err)
	}
	removed, err := ledger.RemoveDevice("d1", 1)
	if err != nil {
		t.Fatalf("RemoveDevice(d1, 1): %v", err)
	}
	if removed.Inserted || removed.Mounted || removed.Generation != 1 {
		t.Fatalf("RemoveDevice(d1, 1) = %+v, want the first generation removed", removed)
	}
	second := mustInsert(t, ledger, "d1", 2)
	if second != (impl.DeviceView{Device: "d1", Generation: 2, Inserted: true, Mounts: 1}) {
		t.Fatalf("InsertDevice(d1, 2) = %+v, want the second generation with the old mount count", second)
	}
	mustScan(t, ledger, "d1", 0, 2)
	mount := mustMountDevice(t, ledger, "d1", 2)
	if mount.Generation != 2 || mount.Mounts != 2 || mount.Revision != 8 {
		t.Fatalf("MountDevice(d1, 2) = %+v, want the second generation at revision 8", mount)
	}
	stats := ledger.Stats()
	if stats.Inserts != 2 || stats.Removes != 1 || stats.Unmounts != 1 || stats.Scans != 2 || stats.Mounts != 2 {
		t.Fatalf("Stats() = %+v, want two inserts, two scans and two mounts", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanReplacementUpdatesQuarantine(t *testing.T) {
	ledger := newMedia(t)
	mustInsert(t, ledger, "d1", 1)
	mustScan(t, ledger, "d1", 2, 1)
	if view, ok := ledger.QuarantineAt("d1"); !ok || view.Findings != 2 {
		t.Fatalf("QuarantineAt(d1) = %+v/%v, want two findings", view, ok)
	}
	mustScan(t, ledger, "d1", 1, 1)
	if view, ok := ledger.QuarantineAt("d1"); !ok || view.Findings != 1 {
		t.Fatalf("QuarantineAt(d1) = %+v/%v, want the replacement findings", view, ok)
	}
	mustScan(t, ledger, "d1", 0, 1)
	if got := ledger.QuarantineCount(); got != 0 {
		t.Fatalf("QuarantineCount() after the clean scan = %d, want 0", got)
	}
	mustMountDevice(t, ledger, "d1", 1)
	if got := ledger.Summary(); got != (impl.Summary{
		Devices: 1, Inserted: 1, Mounted: 1, Conclusions: 1, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want one mounted device", got)
	}
	stats := ledger.Stats()
	if stats.Scans != 3 || stats.Quarantines != 2 || stats.Mounts != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three scans and one mount", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

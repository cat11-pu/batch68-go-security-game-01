package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-object-version-gc"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxObjects:  6,
		MaxVersions: 4,
		MaxMarkers:  4,
		MaxBatch:    2,
		MaxTickets:  2,
		MaxScan:     16,
	}
}

func newLedger(t *testing.T) *impl.ObjectVersionGC {
	t.Helper()
	return impl.NewObjectVersionGC(testConfig())
}

func mustPut(t *testing.T, ledger *impl.ObjectVersionGC, object, data string) impl.PutReceipt {
	t.Helper()
	receipt, err := ledger.PutVersion(object, data)
	if err != nil {
		t.Fatalf("PutVersion(%s): %v", object, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustMark(t *testing.T, ledger *impl.ObjectVersionGC, object string, version uint64, retain int) impl.MarkerReceipt {
	t.Helper()
	receipt, err := ledger.MarkDelete(object, version, retain)
	if err != nil {
		t.Fatalf("MarkDelete(%s, %d, %d): %v", object, version, retain, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustSweep(t *testing.T, ledger *impl.ObjectVersionGC, limit int, reverse bool) impl.SweepReport {
	t.Helper()
	ticket, err := ledger.BeginSweep(limit, reverse)
	if err != nil {
		t.Fatalf("BeginSweep(%d, %v): %v", limit, reverse, err)
	}
	report, err := ledger.CommitSweep(ticket.ID)
	if err != nil {
		t.Fatalf("CommitSweep(%d): %v", ticket.ID, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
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

func wantVersions(t *testing.T, what string, got []impl.VersionView, want []uint64) {
	t.Helper()
	numbers := make([]uint64, 0, len(got))
	for _, view := range got {
		numbers = append(numbers, view.Version)
	}
	if !slices.Equal(numbers, want) {
		t.Fatalf("%s versions = %v, want %v", what, numbers, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewObjectVersionGC(testConfig())
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0", got)
	}
	if got := ledger.SweepGeneration(); got != 0 {
		t.Fatalf("SweepGeneration() = %d, want 0", got)
	}
	if got := ledger.Watermark(); got != 0 {
		t.Fatalf("Watermark() = %d, want 0", got)
	}
	if got := ledger.Objects(); len(got) != 0 {
		t.Fatalf("Objects() = %v, want none", got)
	}
	if view, ok := ledger.Object("obj-5"); ok || view.Name != "" {
		t.Fatalf("Object(obj-5) = %+v/%v, want an unknown object", view, ok)
	}
	if got := ledger.Versions("obj-5"); len(got) != 0 {
		t.Fatalf("Versions(obj-5) = %+v, want none", got)
	}
	if view, ok := ledger.Version("obj-5", 1); ok || view.Version != 0 {
		t.Fatalf("Version(obj-5, 1) = %+v/%v, want an unknown version", view, ok)
	}
	if got := ledger.Markers(); len(got) != 0 {
		t.Fatalf("Markers() = %+v, want none", got)
	}
	if view, ok := ledger.Marker("obj-5", 1); ok || view.Object != "" {
		t.Fatalf("Marker(obj-5, 1) = %+v/%v, want no marker", view, ok)
	}
	if got := ledger.PendingSweeps(); len(got) != 0 {
		t.Fatalf("PendingSweeps() = %+v, want none", got)
	}
	if view, ok := ledger.Ticket(1); ok || view.ID != 0 {
		t.Fatalf("Ticket(1) = %+v/%v, want an unknown ticket", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastPut(); got.Object != "" {
		t.Fatalf("LastPut() = %+v, want zero", got)
	}
	if got := ledger.LastMark(); got.Object != "" {
		t.Fatalf("LastMark() = %+v, want zero", got)
	}
	if got := ledger.LastSweep(); got.Reclaimed != 0 || got.Remaining != 0 {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if got := ledger.LastRead(); got.Object != "" {
		t.Fatalf("LastRead() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureWidensBounds(t *testing.T) {
	ledger := newLedger(t)
	mustPut(t, ledger, "obj-a", "a1")
	mustPut(t, ledger, "obj-a", "a2")
	mustPut(t, ledger, "obj-b", "b1")
	mustPut(t, ledger, "obj-b", "b2")
	mustMark(t, ledger, "obj-a", 1, 5)
	mustMark(t, ledger, "obj-b", 1, 5)

	tightObjects := testConfig()
	tightObjects.MaxObjects = 1
	if err := ledger.Configure(tightObjects); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the object count = %v, want ErrConfig", err)
	}
	tightVersions := testConfig()
	tightVersions.MaxVersions = 1
	if err := ledger.Configure(tightVersions); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the version count = %v, want ErrConfig", err)
	}
	tightMarkers := testConfig()
	tightMarkers.MaxMarkers = 1
	if err := ledger.Configure(tightMarkers); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the marker count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxObjects:  8,
		MaxVersions: 6,
		MaxMarkers:  6,
		MaxBatch:    3,
		MaxTickets:  4,
		MaxScan:     20,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	mustPut(t, ledger, "obj-c", "c1")
	mustPut(t, ledger, "obj-c", "c2")
	mustMark(t, ledger, "obj-c", 1, 5)
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := ledger.Summary(); got.Objects != 3 || got.Versions != 6 || got.Markers != 3 {
		t.Fatalf("Summary() = %+v, want three objects over six versions", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLedger(t)
	bad := []impl.Config{
		{},
		{MaxObjects: -1, MaxVersions: 4, MaxMarkers: 4, MaxBatch: 2, MaxTickets: 2, MaxScan: 8},
		{MaxObjects: 4, MaxVersions: 0, MaxMarkers: 4, MaxBatch: 2, MaxTickets: 2, MaxScan: 8},
		{MaxObjects: 4, MaxVersions: 4, MaxMarkers: -2, MaxBatch: 2, MaxTickets: 2, MaxScan: 8},
		{MaxObjects: 4, MaxVersions: 4, MaxMarkers: 4, MaxBatch: 0, MaxTickets: 2, MaxScan: 8},
		{MaxObjects: 4, MaxVersions: 4, MaxMarkers: 4, MaxBatch: 2, MaxTickets: 0, MaxScan: 8},
		{MaxObjects: 4, MaxVersions: 4, MaxMarkers: 4, MaxBatch: 2, MaxTickets: 2, MaxScan: 0},
	}
	for index, cfg := range bad {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(bad %d, %+v) = %v, want ErrConfig", index, cfg, err)
		}
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after seven rejected bounds = %+v, want the original bounds", got)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPutVersionBuildsVersionList(t *testing.T) {
	ledger := newLedger(t)
	first := mustPut(t, ledger, "obj-5", "alpha")
	if first.Object != "obj-5" || first.Version != 1 || first.Versions != 1 || first.Bytes != 5 {
		t.Fatalf("PutVersion(obj-5) = %+v, want the first version", first)
	}
	second := mustPut(t, ledger, "obj-5", "beta")
	if second.Version != 2 || second.Versions != 2 || second.Bytes != 9 {
		t.Fatalf("PutVersion(obj-5) = %+v, want the second version", second)
	}
	third := mustPut(t, ledger, "obj-5", "gamma")
	if third.Version != 3 || third.Versions != 3 || third.Bytes != 14 {
		t.Fatalf("PutVersion(obj-5) = %+v, want the third version", third)
	}
	wantVersions(t, "Versions(obj-5)", ledger.Versions("obj-5"), []uint64{1, 2, 3})
	view, ok := ledger.Version("obj-5", 2)
	if !ok || view.Version != 2 || view.Size != 4 || view.Digest == "" || view.Marked {
		t.Fatalf("Version(obj-5, 2) = %+v/%v, want the second version", view, ok)
	}
	read, err := ledger.ReadVersion("obj-5", 1)
	if err != nil {
		t.Fatalf("ReadVersion(obj-5, 1): %v", err)
	}
	if read.Data != "alpha" || read.Size != 5 || read.Object != "obj-5" || read.Version != 1 {
		t.Fatalf("ReadVersion(obj-5, 1) = %+v, want the first payload", read)
	}
	wantNames(t, "Objects()", ledger.Objects(), []string{"obj-5"})
	if got, ok := ledger.Object("obj-5"); !ok || got.Versions != 3 || got.Live != 3 || got.Markers != 0 || got.Bytes != 14 {
		t.Fatalf("Object(obj-5) = %+v/%v, want three live versions", got, ok)
	}
	if got := ledger.LastPut(); got.Version != 3 || got.Object != "obj-5" {
		t.Fatalf("LastPut() = %+v, want the most recent upload", got)
	}
	if got := ledger.LastRead(); got.Data != "alpha" {
		t.Fatalf("LastRead() = %+v, want the most recent read", got)
	}
	summary := ledger.Summary()
	if summary.Objects != 1 || summary.Versions != 3 || summary.Live != 3 || summary.Markers != 0 || summary.Expired != 0 {
		t.Fatalf("Summary() = %+v, want three live versions", summary)
	}
	if got := ledger.Stats(); got.Puts != 3 || got.Reads != 1 || got.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three uploads and one read", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeleteMarkerRespectsRetention(t *testing.T) {
	ledger := newLedger(t)
	mustPut(t, ledger, "obj-5", "alpha")
	mustPut(t, ledger, "obj-5", "beta")
	mustPut(t, ledger, "obj-5", "gamma")
	marker := mustMark(t, ledger, "obj-5", 1, 3)
	if marker.Object != "obj-5" || marker.Version != 1 || marker.RetainUntil != 3 || marker.Markers != 1 {
		t.Fatalf("MarkDelete(obj-5, 1, 3) = %+v, want a three tick retention", marker)
	}
	if view, ok := ledger.Marker("obj-5", 1); !ok || view.RetainUntil != 3 || !view.Pending {
		t.Fatalf("Marker(obj-5, 1) = %+v/%v, want the pending marker", view, ok)
	}
	if view, ok := ledger.Version("obj-5", 1); !ok || !view.Marked {
		t.Fatalf("Version(obj-5, 1) = %+v/%v, want the marked version", view, ok)
	}
	if got := ledger.Markers(); len(got) != 1 || got[0].Version != 1 {
		t.Fatalf("Markers() = %+v, want one marker", got)
	}
	if _, err := ledger.MarkDelete("obj-5", 3, 2); !errors.Is(err, impl.ErrVersionCurrent) {
		t.Fatalf("MarkDelete on the current head = %v, want ErrVersionCurrent", err)
	}
	clock, err := ledger.AdvanceClock(2)
	if err != nil {
		t.Fatalf("AdvanceClock(2): %v", err)
	}
	if clock.Clock != 2 || clock.Advanced != 2 || clock.Expired != 0 {
		t.Fatalf("AdvanceClock(2) = %+v, want no expired marker before the retention ends", clock)
	}
	early := mustSweep(t, ledger, 2, false)
	if early.Reclaimed != 0 || early.Remaining != 1 || early.Watermark != 0 {
		t.Fatalf("sweep before the retention ends = %+v, want nothing reclaimed", early)
	}
	if got := ledger.Markers(); len(got) != 1 {
		t.Fatalf("Markers() = %+v, want the marker kept", got)
	}
	clock, err = ledger.AdvanceClock(1)
	if err != nil {
		t.Fatalf("AdvanceClock(1): %v", err)
	}
	if clock.Clock != 3 || clock.Expired != 1 {
		t.Fatalf("AdvanceClock(1) = %+v, want one expired marker at tick three", clock)
	}
	done := mustSweep(t, ledger, 2, false)
	if done.Reclaimed != 1 || done.Remaining != 0 || done.Watermark != 3 || len(done.Objects) != 1 || done.Objects[0] != "obj-5" {
		t.Fatalf("sweep after the retention ends = %+v, want the marker reclaimed", done)
	}
	if got := ledger.Markers(); len(got) != 0 {
		t.Fatalf("Markers() = %+v, want the reclaimed marker dropped", got)
	}
	if got := ledger.Watermark(); got != 3 {
		t.Fatalf("Watermark() = %d, want 3", got)
	}
	if got := ledger.LastSweep(); got.Reclaimed != 1 || got.Watermark != 3 {
		t.Fatalf("LastSweep() = %+v, want the committed pass", got)
	}
	if got := ledger.Stats(); got.Marks != 1 || got.Sweeps != 2 || got.Reclaimed != 1 || got.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one mark, two sweeps and one reclaimed version", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepBatchDrainsExpiredMarkers(t *testing.T) {
	ledger := newLedger(t)
	for index := 0; index < 4; index++ {
		mustPut(t, ledger, "obj-a", "payload")
	}
	mustMark(t, ledger, "obj-a", 1, 1)
	mustMark(t, ledger, "obj-a", 2, 1)
	mustMark(t, ledger, "obj-a", 3, 1)
	if clock, err := ledger.AdvanceClock(1); err != nil || clock.Expired != 3 {
		t.Fatalf("AdvanceClock(1) = %+v/%v, want three expired markers", clock, err)
	}
	first := mustSweep(t, ledger, 2, false)
	if first.Reclaimed != 2 || first.Remaining != 1 {
		t.Fatalf("first sweep = %+v, want two of three markers reclaimed", first)
	}
	second := mustSweep(t, ledger, 2, false)
	if second.Reclaimed != 1 || second.Remaining != 0 {
		t.Fatalf("second sweep = %+v, want the last marker reclaimed", second)
	}
	revision := ledger.Generation()
	empty := mustSweep(t, ledger, 2, false)
	if empty.Reclaimed != 0 || empty.Remaining != 0 {
		t.Fatalf("empty sweep = %+v, want no work", empty)
	}
	if got := ledger.Generation(); got != revision {
		t.Fatalf("Generation() = %d, want an empty pass to leave it at %d", got, revision)
	}
	if got := ledger.Stats(); got.Reclaimed != 3 || got.Sweeps != 3 || got.Tickets != 0 {
		t.Fatalf("Stats() = %+v, want three reclaimed versions over three passes", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInventoryListsAndReceipts(t *testing.T) {
	ledger := newLedger(t)
	mustPut(t, ledger, "obj-a", "a1")
	mustPut(t, ledger, "obj-a", "a2")
	mustPut(t, ledger, "obj-b", "b1")
	mustMark(t, ledger, "obj-a", 1, 5)
	ticket, err := ledger.BeginSweep(2, false)
	if err != nil {
		t.Fatalf("BeginSweep(2, false): %v", err)
	}
	wantNames(t, "Objects()", ledger.Objects(), []string{"obj-a", "obj-b"})
	if got := ledger.PendingSweeps(); len(got) != 1 || got[0].ID != ticket.ID {
		t.Fatalf("PendingSweeps() = %+v, want the open ticket", got)
	}
	if got, ok := ledger.Ticket(ticket.ID); !ok || !got.Pending || got.Limit != 2 || got.Generation != 0 {
		t.Fatalf("Ticket(%d) = %+v/%v, want the pending ticket", ticket.ID, got, ok)
	}
	if got, ok := ledger.Object("obj-a"); !ok || got.Versions != 2 || got.Live != 1 || got.Markers != 1 || got.Bytes != 4 {
		t.Fatalf("Object(obj-a) = %+v/%v, want two versions and one marker", got, ok)
	}
	if got := ledger.LastMark(); got.Version != 1 || got.RetainUntil != 5 {
		t.Fatalf("LastMark() = %+v, want the most recent marker", got)
	}
	if got := ledger.LastSweep(); got.Reclaimed != 0 || got.Remaining != 0 {
		t.Fatalf("LastSweep() = %+v, want zero before any committed pass", got)
	}
	summary := ledger.Summary()
	if summary.Objects != 2 || summary.Versions != 3 || summary.Live != 2 || summary.Markers != 1 || summary.Expired != 0 {
		t.Fatalf("Summary() = %+v, want two objects over three versions", summary)
	}
	stats := ledger.Stats()
	if stats.Puts != 3 || stats.Marks != 1 || stats.Sweeps != 0 || stats.Rejected != 0 || stats.Objects != 2 {
		t.Fatalf("Stats() = %+v, want three uploads and one marker", stats)
	}
	if got := ledger.SweepGeneration(); got != 0 {
		t.Fatalf("SweepGeneration() = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectPutAndMarkBoundaries(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.PutVersion("", "data"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PutVersion with an empty object = %v, want ErrArgument", err)
	}
	if _, err := ledger.PutVersion("obj-5", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PutVersion with an empty payload = %v, want ErrArgument", err)
	}
	mustPut(t, ledger, "obj-5", "alpha")
	mustPut(t, ledger, "obj-5", "beta")
	if _, err := ledger.MarkDelete("ghost", 1, 2); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("MarkDelete for an unknown object = %v, want ErrUnknownObject", err)
	}
	if _, err := ledger.MarkDelete("obj-5", 9, 2); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("MarkDelete for an unknown version = %v, want ErrUnknownVersion", err)
	}
	if _, err := ledger.MarkDelete("obj-5", 2, 2); !errors.Is(err, impl.ErrVersionCurrent) {
		t.Fatalf("MarkDelete on the current head = %v, want ErrVersionCurrent", err)
	}
	if _, err := ledger.MarkDelete("obj-5", 1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("MarkDelete with a zero retention = %v, want ErrArgument", err)
	}
	if _, err := ledger.MarkDelete("obj-5", 1, -2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("MarkDelete with a negative retention = %v, want ErrArgument", err)
	}
	mustMark(t, ledger, "obj-5", 1, 2)
	if _, err := ledger.MarkDelete("obj-5", 1, 2); !errors.Is(err, impl.ErrDuplicateMarker) {
		t.Fatalf("repeated MarkDelete = %v, want ErrDuplicateMarker", err)
	}
	wantVersions(t, "Versions(obj-5)", ledger.Versions("obj-5"), []uint64{1, 2})
	if got := ledger.Markers(); len(got) != 1 {
		t.Fatalf("Markers() = %+v, want the accepted marker", got)
	}
	if got := ledger.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectReadAndSweepArguments(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.ReadVersion("ghost", 1); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("ReadVersion for an unknown object = %v, want ErrUnknownObject", err)
	}
	mustPut(t, ledger, "obj-5", "alpha")
	if _, err := ledger.ReadVersion("obj-5", 9); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("ReadVersion for an unknown version = %v, want ErrUnknownVersion", err)
	}
	if _, err := ledger.BeginSweep(0, false); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("BeginSweep with a zero limit = %v, want ErrBatchLimit", err)
	}
	if _, err := ledger.BeginSweep(3, false); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("BeginSweep past the configured batch = %v, want ErrBatchLimit", err)
	}
	if _, err := ledger.BeginSweep(-1, false); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("BeginSweep with a negative limit = %v, want ErrBatchLimit", err)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want the rejected calls to leave it at 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectSweepTicketSequence(t *testing.T) {
	ledger := newLedger(t)
	mustPut(t, ledger, "obj-5", "alpha")
	first, err := ledger.BeginSweep(2, false)
	if err != nil {
		t.Fatalf("BeginSweep(2, false): %v", err)
	}
	if _, err := ledger.CommitSweep(first.ID); err != nil {
		t.Fatalf("CommitSweep(%d): %v", first.ID, err)
	}
	if _, err := ledger.CommitSweep(first.ID); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated CommitSweep = %v, want ErrTicketClosed", err)
	}
	second, err := ledger.BeginSweep(2, false)
	if err != nil {
		t.Fatalf("BeginSweep(2, false): %v", err)
	}
	report, err := ledger.AbandonSweep(second.ID)
	if err != nil {
		t.Fatalf("AbandonSweep(%d): %v", second.ID, err)
	}
	if report.Ticket != second.ID || report.Pending != 0 {
		t.Fatalf("AbandonSweep(%d) = %+v, want the abandoned ticket", second.ID, report)
	}
	if _, err := ledger.CommitSweep(second.ID); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("CommitSweep after an abandon = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.AbandonSweep(second.ID); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbandonSweep = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.CommitSweep(99); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitSweep for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := ledger.AbandonSweep(99); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("AbandonSweep for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	third, err := ledger.BeginSweep(1, true)
	if err != nil {
		t.Fatalf("BeginSweep(1, true): %v", err)
	}
	if got, ok := ledger.Ticket(third.ID); !ok || !got.Pending || !got.Reverse || got.Limit != 1 {
		t.Fatalf("Ticket(%d) = %+v/%v, want the reversed ticket", third.ID, got, ok)
	}
	if got := ledger.PendingSweeps(); len(got) != 1 || got[0].ID != third.ID {
		t.Fatalf("PendingSweeps() = %+v, want the remaining ticket", got)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestObjectVersionAndMarkerQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxObjects:  2,
		MaxVersions: 2,
		MaxMarkers:  1,
		MaxBatch:    1,
		MaxTickets:  1,
		MaxScan:     10,
	}
	ledger := impl.NewObjectVersionGC(cfg)
	mustPut(t, ledger, "obj-a", "a1")
	mustPut(t, ledger, "obj-a", "a2")
	if _, err := ledger.PutVersion("obj-a", "a3"); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("PutVersion past the version cap = %v, want ErrVersionLimit", err)
	}
	mustPut(t, ledger, "obj-b", "b1")
	mustPut(t, ledger, "obj-b", "b2")
	if _, err := ledger.PutVersion("obj-c", "c1"); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("PutVersion past the object cap = %v, want ErrObjectLimit", err)
	}
	mustMark(t, ledger, "obj-a", 1, 5)
	if _, err := ledger.MarkDelete("obj-b", 1, 5); !errors.Is(err, impl.ErrMarkerLimit) {
		t.Fatalf("MarkDelete past the marker cap = %v, want ErrMarkerLimit", err)
	}
	first, err := ledger.BeginSweep(1, false)
	if err != nil {
		t.Fatalf("BeginSweep(1, false): %v", err)
	}
	if _, err := ledger.BeginSweep(1, false); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("BeginSweep past the ticket budget = %v, want ErrTicketLimit", err)
	}
	if _, err := ledger.CommitSweep(first.ID); err != nil {
		t.Fatalf("CommitSweep(%d): %v", first.ID, err)
	}
	wide := cfg
	wide.MaxObjects = 3
	wide.MaxVersions = 3
	wide.MaxMarkers = 2
	wide.MaxBatch = 2
	wide.MaxTickets = 2
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustPut(t, ledger, "obj-c", "c1")
	mustMark(t, ledger, "obj-b", 1, 5)
	if got := ledger.Summary(); got.Objects != 3 || got.Versions != 5 || got.Markers != 2 {
		t.Fatalf("Summary() = %+v, want three objects and two markers", got)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWatermarkAndSweepGeneration(t *testing.T) {
	ledger := newLedger(t)
	mustPut(t, ledger, "obj-a", "a1")
	mustPut(t, ledger, "obj-a", "a2")
	mustMark(t, ledger, "obj-a", 1, 2)
	if got := ledger.Watermark(); got != 0 {
		t.Fatalf("Watermark() = %d, want 0 before any pass", got)
	}
	if _, err := ledger.AdvanceClock(1); err != nil {
		t.Fatalf("AdvanceClock(1): %v", err)
	}
	idle := mustSweep(t, ledger, 2, false)
	if idle.Reclaimed != 0 || idle.Remaining != 1 || idle.Watermark != 0 {
		t.Fatalf("sweep before the deadline = %+v, want the watermark untouched", idle)
	}
	if got := ledger.Watermark(); got != 0 {
		t.Fatalf("Watermark() = %d, want a pass with no reclaim to leave it at 0", got)
	}
	advance, err := ledger.AdvanceSweepGeneration()
	if err != nil {
		t.Fatalf("AdvanceSweepGeneration(): %v", err)
	}
	if advance.Generation != 1 {
		t.Fatalf("AdvanceSweepGeneration() = %+v, want generation one", advance)
	}
	if got := ledger.SweepGeneration(); got != 1 {
		t.Fatalf("SweepGeneration() = %d, want 1", got)
	}
	ticket, err := ledger.BeginSweep(2, false)
	if err != nil {
		t.Fatalf("BeginSweep(2, false): %v", err)
	}
	if ticket.Generation != 1 {
		t.Fatalf("BeginSweep(2, false) = %+v, want the ticket to capture generation one", ticket)
	}
	if _, err := ledger.AdvanceClock(1); err != nil {
		t.Fatalf("AdvanceClock(1): %v", err)
	}
	report, err := ledger.CommitSweep(ticket.ID)
	if err != nil {
		t.Fatalf("CommitSweep(%d): %v", ticket.ID, err)
	}
	if report.Reclaimed != 1 || report.Watermark != 2 || report.Generation != 1 {
		t.Fatalf("CommitSweep(%d) = %+v, want the marker reclaimed at the new generation", ticket.ID, report)
	}
	if got := ledger.Watermark(); got != 2 {
		t.Fatalf("Watermark() = %d, want 2", got)
	}
	if got := ledger.Stats(); got.Advances != 1 || got.Sweeps != 2 || got.Reclaimed != 1 {
		t.Fatalf("Stats() = %+v, want one generation advance and one reclaim", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsVersions(t *testing.T) {
	source := newLedger(t)
	mustPut(t, source, "obj-5", "alpha")
	mustPut(t, source, "obj-5", "beta")
	mustPut(t, source, "obj-5", "gamma")
	mustPut(t, source, "obj-6", "delta")
	mustMark(t, source, "obj-5", 1, 10)
	pending, err := source.BeginSweep(2, false)
	if err != nil {
		t.Fatalf("BeginSweep(2, false): %v", err)
	}
	if _, err := source.AdvanceClock(1); err != nil {
		t.Fatalf("AdvanceClock(1): %v", err)
	}
	if _, err := source.AdvanceSweepGeneration(); err != nil {
		t.Fatalf("AdvanceSweepGeneration(): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewObjectVersionGC(impl.Config{
		MaxObjects:  9,
		MaxVersions: 7,
		MaxMarkers:  6,
		MaxBatch:    4,
		MaxTickets:  5,
		MaxScan:     24,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got, want := fresh.Generation(), source.Generation(); got != want {
		t.Fatalf("Generation() after restore = %d, want %d", got, want)
	}
	if got, want := fresh.Clock(), source.Clock(); got != want {
		t.Fatalf("Clock() after restore = %d, want %d", got, want)
	}
	if got, want := fresh.SweepGeneration(), source.SweepGeneration(); got != want {
		t.Fatalf("SweepGeneration() after restore = %d, want %d", got, want)
	}
	wantNames(t, "Objects() after restore", fresh.Objects(), []string{"obj-5", "obj-6"})
	wantVersions(t, "Versions(obj-5) after restore", fresh.Versions("obj-5"), []uint64{1, 2, 3})
	if got, ok := fresh.Version("obj-5", 1); !ok || !got.Marked {
		t.Fatalf("Version(obj-5, 1) after restore = %+v/%v, want the marked version", got, ok)
	}
	if got, ok := fresh.Marker("obj-5", 1); !ok || got.RetainUntil != 10 || !got.Pending {
		t.Fatalf("Marker(obj-5, 1) after restore = %+v/%v, want the original marker", got, ok)
	}
	if got := fresh.PendingSweeps(); len(got) != 1 || got[0].ID != pending.ID || got[0].Generation != 0 {
		t.Fatalf("PendingSweeps() after restore = %+v, want the original ticket", got)
	}
	if read, err := fresh.ReadVersion("obj-5", 2); err != nil || read.Data != "beta" {
		t.Fatalf("ReadVersion(obj-5, 2) after restore = %+v/%v, want the original payload", read, err)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if _, err := fresh.AdvanceClock(9); err != nil {
		t.Fatalf("AdvanceClock(9): %v", err)
	}
	report := mustSweep(t, fresh, 2, false)
	if report.Reclaimed != 1 || report.Watermark != 10 {
		t.Fatalf("sweep after restore = %+v, want the marker reclaimed at tick ten", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	ledger := newLedger(t)
	mustPut(t, ledger, "obj-5", "alpha")
	mustPut(t, ledger, "obj-5", "beta")
	mustMark(t, ledger, "obj-5", 1, 4)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before, _ := ledger.Version("obj-5", 1)
	revision := ledger.Generation()
	for index, payload := range [][]byte{nil, []byte("not-a-version-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", index, len(payload), err)
		}
		after, ok := ledger.Version("obj-5", 1)
		if !ok || after != before {
			t.Fatalf("Version(obj-5, 1) after rejected payload %d = %+v/%v, want it unchanged", index, after, ok)
		}
		if got := ledger.Generation(); got != revision {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", index, got, revision)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := ledger.Markers(); len(got) != 1 {
		t.Fatalf("Markers() after rejected payloads = %+v, want the marker kept", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelVersionsOnDistinctObjects(t *testing.T) {
	ledger := impl.NewObjectVersionGC(impl.Config{
		MaxObjects:  6,
		MaxVersions: 4,
		MaxMarkers:  6,
		MaxBatch:    2,
		MaxTickets:  4,
		MaxScan:     16,
	})
	objects := []string{"obj-a", "obj-b", "obj-c", "obj-d"}
	var wg sync.WaitGroup
	failures := make(chan error, len(objects))
	for _, object := range objects {
		wg.Add(1)
		go func(object string) {
			defer wg.Done()
			for _, payload := range []string{"first", "second"} {
				if _, err := ledger.PutVersion(object, payload); err != nil {
					failures <- err
					return
				}
			}
			if _, err := ledger.MarkDelete(object, 1, 5); err != nil {
				failures <- err
				return
			}
			read, err := ledger.ReadVersion(object, 1)
			if err != nil {
				failures <- err
				return
			}
			if read.Data != "first" || read.Object != object {
				failures <- errors.New("version payload mismatch")
			}
		}(object)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel version work: %v", err)
	}
	wantNames(t, "Objects()", ledger.Objects(), objects)
	for _, object := range objects {
		wantVersions(t, "Versions("+object+")", ledger.Versions(object), []uint64{1, 2})
		if view, ok := ledger.Version(object, 1); !ok || !view.Marked {
			t.Fatalf("Version(%s, 1) = %+v/%v, want the marked version", object, view, ok)
		}
	}
	if got := ledger.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12 accepted writes", got)
	}
	summary := ledger.Summary()
	if summary.Objects != 4 || summary.Versions != 8 || summary.Markers != 4 {
		t.Fatalf("Summary() = %+v, want four objects over eight versions", summary)
	}
	if got := ledger.Stats().Rejected; got != 0 {
		t.Fatalf("Stats().Rejected = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

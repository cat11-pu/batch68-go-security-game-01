package task

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-volume-snapshot-chain"
)

const testVolumeSize = int64(131072)

func testConfig() impl.Config {
	return impl.Config{
		MaxVolumes:   4,
		MaxSnapshots: 4,
		MaxTickets:   3,
		ExtentSize:   4096,
		CompactBatch: 2,
		MaxScan:      16,
	}
}

func newLedger(t *testing.T) *impl.VolumeSnapshotChain {
	t.Helper()
	return impl.NewVolumeSnapshotChain(testConfig())
}

func pad(tag string) string {
	if len(tag) >= int(testConfig().ExtentSize) {
		return tag[:testConfig().ExtentSize]
	}
	return tag + strings.Repeat(".", int(testConfig().ExtentSize)-len(tag))
}

func mustCreateVolume(t *testing.T, ledger *impl.VolumeSnapshotChain, name string, size int64) impl.VolumeView {
	t.Helper()
	view, err := ledger.CreateVolume(name, size)
	if err != nil {
		t.Fatalf("CreateVolume(%s, %d): %v", name, size, err)
	}
	return view
}

func mustBeginWrite(t *testing.T, ledger *impl.VolumeSnapshotChain, volume string, offset int64) impl.WriteTicket {
	t.Helper()
	ticket, err := ledger.BeginWrite(volume, offset, ledger.Config().ExtentSize)
	if err != nil {
		t.Fatalf("BeginWrite(%s, %d): %v", volume, offset, err)
	}
	return ticket
}

func mustCommitWrite(t *testing.T, ledger *impl.VolumeSnapshotChain, ticket uint64, data string) impl.WriteReceipt {
	t.Helper()
	receipt, err := ledger.CommitWrite(ticket, data)
	if err != nil {
		t.Fatalf("CommitWrite(%d): %v", ticket, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustWrite(t *testing.T, ledger *impl.VolumeSnapshotChain, volume string, offset int64, data string) impl.WriteReceipt {
	t.Helper()
	ticket := mustBeginWrite(t, ledger, volume, offset)
	return mustCommitWrite(t, ledger, ticket.ID, data)
}

func mustSnapshot(t *testing.T, ledger *impl.VolumeSnapshotChain, volume string) impl.SnapshotView {
	t.Helper()
	view, err := ledger.CreateSnapshot(volume)
	if err != nil {
		t.Fatalf("CreateSnapshot(%s): %v", volume, err)
	}
	return view
}

func mustSnapshotFrom(t *testing.T, ledger *impl.VolumeSnapshotChain, snapshot string) impl.SnapshotView {
	t.Helper()
	view, err := ledger.CreateSnapshotFrom(snapshot)
	if err != nil {
		t.Fatalf("CreateSnapshotFrom(%s): %v", snapshot, err)
	}
	return view
}

func mustRead(t *testing.T, ledger *impl.VolumeSnapshotChain, volume string, offset int64) impl.ReadView {
	t.Helper()
	view, err := ledger.Read(volume, offset)
	if err != nil {
		t.Fatalf("Read(%s, %d): %v", volume, offset, err)
	}
	return view
}

func mustReadSnapshot(t *testing.T, ledger *impl.VolumeSnapshotChain, snapshot string, offset int64) impl.ReadView {
	t.Helper()
	view, err := ledger.ReadSnapshot(snapshot, offset)
	if err != nil {
		t.Fatalf("ReadSnapshot(%s, %d): %v", snapshot, offset, err)
	}
	return view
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

func wantOffsets(t *testing.T, what string, got []impl.ExtentView, want []int64) {
	t.Helper()
	offsets := make([]int64, 0, len(got))
	for _, view := range got {
		offsets = append(offsets, view.Offset)
	}
	if !slices.Equal(offsets, want) {
		t.Fatalf("%s offsets = %v, want %v", what, offsets, want)
	}
}

func TestNewChainReportsEmptyState(t *testing.T) {
	ledger := impl.NewVolumeSnapshotChain(testConfig())
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Volumes(); len(got) != 0 {
		t.Fatalf("Volumes() = %v, want none", got)
	}
	if view, ok := ledger.Volume("vol-1"); ok || view.Name != "" {
		t.Fatalf("Volume(vol-1) = %+v/%v, want an unknown volume", view, ok)
	}
	if got := ledger.Extents("vol-1"); len(got) != 0 {
		t.Fatalf("Extents(vol-1) = %+v, want none", got)
	}
	if got := ledger.PendingWrites(); len(got) != 0 {
		t.Fatalf("PendingWrites() = %+v, want none", got)
	}
	if view, ok := ledger.Ticket(1); ok || view.Volume != "" {
		t.Fatalf("Ticket(1) = %+v/%v, want an unknown ticket", view, ok)
	}
	if view, ok := ledger.SnapshotOf("snap-1"); ok || view.ID != "" {
		t.Fatalf("SnapshotOf(snap-1) = %+v/%v, want no snapshot", view, ok)
	}
	if got := ledger.Snapshots("vol-1"); len(got) != 0 {
		t.Fatalf("Snapshots(vol-1) = %+v, want none", got)
	}
	if got := ledger.SnapshotExtents("snap-1"); len(got) != 0 {
		t.Fatalf("SnapshotExtents(snap-1) = %+v, want none", got)
	}
	if got := ledger.ChainRefs("snap-1"); len(got) != 0 {
		t.Fatalf("ChainRefs(snap-1) = %+v, want none", got)
	}
	if got := ledger.Blocks(); len(got) != 0 {
		t.Fatalf("Blocks() = %+v, want none", got)
	}
	if view, ok := ledger.Block(1); ok || view.ID != 0 {
		t.Fatalf("Block(1) = %+v/%v, want an unknown block", view, ok)
	}
	if got := ledger.WriteAmplification(); got != (impl.AmplificationView{}) {
		t.Fatalf("WriteAmplification() = %+v, want the zero shape", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastWrite(); got.Volume != "" {
		t.Fatalf("LastWrite() = %+v, want zero", got)
	}
	if got := ledger.LastSnapshot(); got.ID != "" {
		t.Fatalf("LastSnapshot() = %+v, want zero", got)
	}
	if got := ledger.LastCompact(); got.Reclaimed != 0 || got.Remaining != 0 {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if got := ledger.LastRead(); got.Owner != "" {
		t.Fatalf("LastRead() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureWidensBounds(t *testing.T) {
	ledger := newLedger(t)
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	mustCreateVolume(t, ledger, "vol-2", testVolumeSize)
	mustSnapshot(t, ledger, "vol-1")
	mustSnapshot(t, ledger, "vol-1")

	tight := testConfig()
	tight.MaxVolumes = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the volume count = %v, want ErrConfig", err)
	}
	tightSnapshots := testConfig()
	tightSnapshots.MaxSnapshots = 1
	if err := ledger.Configure(tightSnapshots); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the snapshot count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original bounds", got)
	}

	wide := impl.Config{
		MaxVolumes:   6,
		MaxSnapshots: 6,
		MaxTickets:   5,
		ExtentSize:   4096,
		CompactBatch: 3,
		MaxScan:      20,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	third := mustCreateVolume(t, ledger, "vol-3", testVolumeSize)
	if third.Generation != 1 || third.Extents != 0 || third.Bytes != 0 {
		t.Fatalf("CreateVolume(vol-3) = %+v, want an empty first generation", third)
	}
	mustWrite(t, ledger, "vol-3", 0, pad("third"))
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLedger(t)
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	mustWrite(t, ledger, "vol-1", 0, pad("one"))
	bad := []impl.Config{
		{},
		{MaxVolumes: 4, MaxSnapshots: 4, MaxTickets: 3, ExtentSize: 0, CompactBatch: 2, MaxScan: 16},
		{MaxVolumes: 4, MaxSnapshots: 4, MaxTickets: 0, ExtentSize: 4096, CompactBatch: 2, MaxScan: 16},
		{MaxVolumes: 4, MaxSnapshots: 4, MaxTickets: 3, ExtentSize: 4096, CompactBatch: 0, MaxScan: 16},
		{MaxVolumes: 4, MaxSnapshots: 4, MaxTickets: 3, ExtentSize: 4096, CompactBatch: 2, MaxScan: -3},
		{MaxVolumes: 4, MaxSnapshots: 4, MaxTickets: 3, ExtentSize: 2048, CompactBatch: 2, MaxScan: 16},
	}
	for index, cfg := range bad {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(bad %d, %+v) = %v, want ErrConfig", index, cfg, err)
		}
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after six rejected bounds = %+v, want the original bounds", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWriteAndReadVolume(t *testing.T) {
	ledger := newLedger(t)
	created := mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	if created.Name != "vol-1" || created.Generation != 1 || created.Size != testVolumeSize || created.Extents != 0 || created.Bytes != 0 {
		t.Fatalf("CreateVolume(vol-1) = %+v, want an empty first generation", created)
	}
	ticket := mustBeginWrite(t, ledger, "vol-1", 0)
	if ticket.Volume != "vol-1" || ticket.Offset != 0 || ticket.Size != 4096 || ticket.Generation != 1 || !ticket.Pending {
		t.Fatalf("BeginWrite(vol-1, 0) = %+v, want a pending ticket", ticket)
	}
	payload := pad("hello")
	receipt := mustCommitWrite(t, ledger, ticket.ID, payload)
	if receipt.Volume != "vol-1" || receipt.Offset != 0 || receipt.Size != 4096 || receipt.Block == 0 || receipt.Generation != 2 {
		t.Fatalf("CommitWrite(%d) = %+v, want the first written extent", ticket.ID, receipt)
	}
	if receipt.Allocated != 1 || receipt.Released != 0 {
		t.Fatalf("CommitWrite(%d) = %+v, want one materialised block and nothing released", ticket.ID, receipt)
	}
	view := mustRead(t, ledger, "vol-1", 0)
	if !view.Found || view.Data != payload || view.Size != 4096 || view.Block != receipt.Block || view.Digest == "" {
		t.Fatalf("Read(vol-1, 0) = %+v, want the written payload", view)
	}
	if empty := mustRead(t, ledger, "vol-1", 4096); empty.Found || empty.Size != 0 {
		t.Fatalf("Read(vol-1, 4096) = %+v, want no extent", empty)
	}
	if got, ok := ledger.Volume("vol-1"); !ok || got.Generation != 2 || got.Extents != 1 || got.Bytes != 4096 {
		t.Fatalf("Volume(vol-1) = %+v/%v, want one extent at generation two", got, ok)
	}
	wantOffsets(t, "Extents(vol-1)", ledger.Extents("vol-1"), []int64{0})
	if got := ledger.LastWrite(); got.Block != receipt.Block || got.Size != 4096 {
		t.Fatalf("LastWrite() = %+v, want the committed write", got)
	}
	if got := ledger.LastRead(); got.Data != payload {
		t.Fatalf("LastRead() = %+v, want the most recent read", got)
	}
	if got := ledger.WriteAmplification(); got.Writes != 1 || got.Allocated != 1 || got.Pending != 0 {
		t.Fatalf("WriteAmplification() = %+v, want one block for one write", got)
	}
	summary := ledger.Summary()
	if summary.Volumes != 1 || summary.Snapshots != 0 || summary.Blocks != 1 || summary.Live != 1 || summary.Extents != 1 || summary.Bytes != 4096 {
		t.Fatalf("Summary() = %+v, want one volume over one block", summary)
	}
	stats := ledger.Stats()
	if stats.Created != 1 || stats.Begins != 1 || stats.Commits != 1 || stats.Reads < 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one write and two reads", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotChainSharesBlocks(t *testing.T) {
	ledger := newLedger(t)
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	mustWrite(t, ledger, "vol-1", 0, pad("head"))
	mustWrite(t, ledger, "vol-1", 65536, pad("tail"))
	first := mustSnapshot(t, ledger, "vol-1")
	if first.ID != "snap-1" || first.Volume != "vol-1" || first.Source != "vol-1" || first.Extents != 2 || first.Bytes != 8192 || first.Generation != 3 {
		t.Fatalf("CreateSnapshot(vol-1) = %+v, want two frozen extents at generation three", first)
	}
	if view, ok := ledger.SnapshotOf("snap-1"); !ok || view != first {
		t.Fatalf("SnapshotOf(snap-1) = %+v/%v, want the created snapshot", view, ok)
	}
	head := mustReadSnapshot(t, ledger, "snap-1", 0)
	if !head.Found || head.Data != pad("head") || head.Block == 0 {
		t.Fatalf("ReadSnapshot(snap-1, 0) = %+v, want the frozen head", head)
	}
	if tail := mustReadSnapshot(t, ledger, "snap-1", 65536); !tail.Found || tail.Data != pad("tail") {
		t.Fatalf("ReadSnapshot(snap-1, 65536) = %+v, want the frozen tail", tail)
	}
	wantOffsets(t, "SnapshotExtents(snap-1)", ledger.SnapshotExtents("snap-1"), []int64{0, 65536})
	volumeExtents := ledger.Extents("vol-1")
	snapshotExtents := ledger.SnapshotExtents("snap-1")
	if volumeExtents[0].Block != snapshotExtents[0].Block || volumeExtents[1].Block != snapshotExtents[1].Block {
		t.Fatalf("extent blocks = %+v vs %+v, want the snapshot to share the volume blocks", volumeExtents, snapshotExtents)
	}
	derived := mustSnapshotFrom(t, ledger, "snap-1")
	if derived.ID != "snap-2" || derived.Source != "snap-1" || derived.Volume != "vol-1" || derived.Extents != 2 || derived.Generation != 4 {
		t.Fatalf("CreateSnapshotFrom(snap-1) = %+v, want a derived layer at generation four", derived)
	}
	if got := mustReadSnapshot(t, ledger, "snap-2", 0); !got.Found || got.Data != pad("head") {
		t.Fatalf("ReadSnapshot(snap-2, 0) = %+v, want the parent content", got)
	}
	report, err := ledger.DeleteSnapshot("snap-2")
	if err != nil {
		t.Fatalf("DeleteSnapshot(snap-2): %v", err)
	}
	if report.Snapshot != "snap-2" || report.Released != 2 || report.Volume != "vol-1" {
		t.Fatalf("DeleteSnapshot(snap-2) = %+v, want two released references", report)
	}
	if got := ledger.Snapshots("vol-1"); len(got) != 1 || got[0].ID != "snap-1" {
		t.Fatalf("Snapshots(vol-1) = %+v, want the surviving layer", got)
	}
	if got := mustReadSnapshot(t, ledger, "snap-1", 65536); !got.Found || got.Data != pad("tail") {
		t.Fatalf("ReadSnapshot(snap-1, 65536) after the delete = %+v, want the frozen tail", got)
	}
	if kept := mustRead(t, ledger, "vol-1", 0); !kept.Found || kept.Data != pad("head") {
		t.Fatalf("Read(vol-1, 0) after the delete = %+v, want the volume content", kept)
	}
	if _, err := ledger.DeleteSnapshot("snap-1"); err != nil {
		t.Fatalf("DeleteSnapshot(snap-1): %v", err)
	}
	total := ledger.Summary()
	if total.Blocks != 2 || total.Live != 2 || total.Snapshots != 0 {
		t.Fatalf("Summary() = %+v, want the two blocks still owned by the volume", total)
	}
	compact, err := ledger.Compact(2)
	if err != nil {
		t.Fatalf("Compact(2): %v", err)
	}
	if compact.Reclaimed != 0 || compact.Remaining != 0 {
		t.Fatalf("Compact(2) = %+v, want no block to be unreferenced", compact)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbandonedTicketsBuildCompactionWork(t *testing.T) {
	ledger := newLedger(t)
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	written := mustWrite(t, ledger, "vol-1", 0, pad("kept"))
	first := mustBeginWrite(t, ledger, "vol-1", 4096)
	second := mustBeginWrite(t, ledger, "vol-1", 8192)
	if got := ledger.PendingWrites(); len(got) != 2 {
		t.Fatalf("PendingWrites() = %+v, want two reservations", got)
	}
	report, err := ledger.AbandonWrite(first.ID)
	if err != nil {
		t.Fatalf("AbandonWrite(%d): %v", first.ID, err)
	}
	if report.Ticket != first.ID || report.Pending != 1 || report.Reused == 0 {
		t.Fatalf("AbandonWrite(%d) = %+v, want one reservation left", first.ID, report)
	}
	if _, err := ledger.AbandonWrite(second.ID); err != nil {
		t.Fatalf("AbandonWrite(%d): %v", second.ID, err)
	}
	if got := ledger.WriteAmplification(); got.Writes != 1 || got.Allocated != 1 || got.Reused != 0 || got.Pending != 0 {
		t.Fatalf("WriteAmplification() = %+v, want one block for one committed write", got)
	}
	before := len(ledger.Blocks())
	once, err := ledger.Compact(1)
	if err != nil {
		t.Fatalf("Compact(1): %v", err)
	}
	if once.Reclaimed != 1 || once.Remaining != 1 || once.BlocksBefore != before || once.BlocksAfter != before-1 {
		t.Fatalf("Compact(1) = %+v, want one of two staging blocks reclaimed", once)
	}
	twice, err := ledger.Compact(1)
	if err != nil {
		t.Fatalf("Compact(1): %v", err)
	}
	if twice.Reclaimed != 1 || twice.Remaining != 0 {
		t.Fatalf("Compact(1) = %+v, want the second staging block reclaimed", twice)
	}
	revision := ledger.Generation()
	empty, err := ledger.Compact(1)
	if err != nil {
		t.Fatalf("Compact(1) with no garbage: %v", err)
	}
	if empty.Reclaimed != 0 || empty.Remaining != 0 {
		t.Fatalf("Compact(1) with no garbage = %+v, want no work", empty)
	}
	if got := ledger.Generation(); got != revision {
		t.Fatalf("Generation() = %d, want an empty pass to leave it at %d", got, revision)
	}
	if got := mustRead(t, ledger, "vol-1", 0); !got.Found || got.Data != pad("kept") || got.Block != written.Block {
		t.Fatalf("Read(vol-1, 0) after compaction = %+v, want the committed extent", got)
	}
	if got := ledger.Stats(); got.Abandons != 2 || got.Reclaimed != 2 || got.Compactions != 3 {
		t.Fatalf("Stats() = %+v, want two abandons and two reclaimed blocks", got)
	}
	if _, ok := ledger.Block(written.Block); !ok {
		t.Fatalf("Block(%d) is gone, want the committed block to survive compaction", written.Block)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInventoryListsAndReceipts(t *testing.T) {
	ledger := newLedger(t)
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	mustCreateVolume(t, ledger, "vol-2", testVolumeSize)
	first := mustWrite(t, ledger, "vol-1", 0, pad("first"))
	second := mustWrite(t, ledger, "vol-2", 0, pad("second"))
	pending := mustBeginWrite(t, ledger, "vol-2", 4096)
	snapshot := mustSnapshot(t, ledger, "vol-1")
	wantNames(t, "Volumes()", ledger.Volumes(), []string{"vol-1", "vol-2"})
	if view, ok := ledger.Ticket(pending.ID); !ok || view.Volume != "vol-2" || view.Offset != 4096 || !view.Pending {
		t.Fatalf("Ticket(%d) = %+v/%v, want the pending reservation", pending.ID, view, ok)
	}
	if got := ledger.PendingWrites(); len(got) != 1 || got[0].ID != pending.ID {
		t.Fatalf("PendingWrites() = %+v, want one reservation", got)
	}
	if got := ledger.LastSnapshot(); got.ID != snapshot.ID || got.Extents != 1 {
		t.Fatalf("LastSnapshot() = %+v, want the most recent layer", got)
	}
	if got := ledger.LastWrite(); got.Block != second.Block {
		t.Fatalf("LastWrite() = %+v, want the most recent write", got)
	}
	summary := ledger.Summary()
	if summary.Volumes != 2 || summary.Snapshots != 1 || summary.Blocks != 2 || summary.Live != 2 || summary.Extents != 3 || summary.Bytes != 8192 {
		t.Fatalf("Summary() = %+v, want two volumes, three extents and two blocks", summary)
	}
	stats := ledger.Stats()
	if stats.Created != 2 || stats.Begins != 3 || stats.Commits != 2 || stats.Snapshots != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two volumes and two committed writes", stats)
	}
	if stats.Allocated != 2 {
		t.Fatalf("Stats().Allocated = %d, want 2", stats.Allocated)
	}
	if got, ok := ledger.Block(first.Block); !ok || got.Size != 4096 || got.Digest == "" {
		t.Fatalf("Block(%d) = %+v/%v, want the shared block", first.Block, got, ok)
	}
	if got := ledger.ChainRefs("snap-1"); len(got) != 1 || got[0].Layer != "snap-1" || got[0].Block != first.Block || got[0].Size != 4096 {
		t.Fatalf("ChainRefs(snap-1) = %+v, want the shared block inside the layer", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectVolumeAndWriteBoundaries(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.CreateVolume("", testVolumeSize); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateVolume with an empty name = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateVolume("vol-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateVolume with a zero size = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateVolume("vol-1", -4096); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateVolume with a negative size = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateVolume("vol-1", 4097); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateVolume with a misaligned size = %v, want ErrArgument", err)
	}
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	if _, err := ledger.CreateVolume("vol-1", testVolumeSize); !errors.Is(err, impl.ErrDuplicateVolume) {
		t.Fatalf("repeated CreateVolume = %v, want ErrDuplicateVolume", err)
	}
	if _, err := ledger.BeginWrite("ghost", 0, 4096); !errors.Is(err, impl.ErrUnknownVolume) {
		t.Fatalf("BeginWrite for an unknown volume = %v, want ErrUnknownVolume", err)
	}
	if _, err := ledger.BeginWrite("vol-1", 4096, 2048); !errors.Is(err, impl.ErrExtentSize) {
		t.Fatalf("BeginWrite with a half extent = %v, want ErrExtentSize", err)
	}
	if _, err := ledger.BeginWrite("vol-1", 4097, 4096); !errors.Is(err, impl.ErrExtentRange) {
		t.Fatalf("BeginWrite at a misaligned offset = %v, want ErrExtentRange", err)
	}
	if _, err := ledger.BeginWrite("vol-1", -4096, 4096); !errors.Is(err, impl.ErrExtentRange) {
		t.Fatalf("BeginWrite at a negative offset = %v, want ErrExtentRange", err)
	}
	if _, err := ledger.BeginWrite("vol-1", testVolumeSize, 4096); !errors.Is(err, impl.ErrExtentRange) {
		t.Fatalf("BeginWrite past the volume = %v, want ErrExtentRange", err)
	}
	if _, err := ledger.Read("vol-1", 4097); !errors.Is(err, impl.ErrExtentRange) {
		t.Fatalf("Read at a misaligned offset = %v, want ErrExtentRange", err)
	}
	if _, err := ledger.Read("ghost", 0); !errors.Is(err, impl.ErrUnknownVolume) {
		t.Fatalf("Read for an unknown volume = %v, want ErrUnknownVolume", err)
	}
	if _, err := ledger.CommitWrite(99, pad("x")); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitWrite for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	ticket := mustBeginWrite(t, ledger, "vol-1", 0)
	if _, err := ledger.CommitWrite(ticket.ID, ""); !errors.Is(err, impl.ErrDataSize) {
		t.Fatalf("CommitWrite with an empty payload = %v, want ErrDataSize", err)
	}
	if _, err := ledger.CommitWrite(ticket.ID, "short"); !errors.Is(err, impl.ErrDataSize) {
		t.Fatalf("CommitWrite with a short payload = %v, want ErrDataSize", err)
	}
	mustCommitWrite(t, ledger, ticket.ID, pad("ok"))
	if _, err := ledger.CommitWrite(ticket.ID, pad("again")); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated CommitWrite = %v, want ErrTicketClosed", err)
	}
	if got, ok := ledger.Volume("vol-1"); !ok || got.Extents != 1 || got.Bytes != 4096 || got.Generation != 2 {
		t.Fatalf("Volume(vol-1) = %+v/%v, want one accepted extent", got, ok)
	}
	if got := ledger.Stats().Rejected; got != 16 {
		t.Fatalf("Stats().Rejected = %d, want 16", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectSnapshotBoundaries(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.CreateSnapshot("ghost"); !errors.Is(err, impl.ErrUnknownVolume) {
		t.Fatalf("CreateSnapshot for an unknown volume = %v, want ErrUnknownVolume", err)
	}
	if _, err := ledger.CreateSnapshotFrom("ghost"); !errors.Is(err, impl.ErrUnknownSnapshot) {
		t.Fatalf("CreateSnapshotFrom an unknown snapshot = %v, want ErrUnknownSnapshot", err)
	}
	if _, err := ledger.DeleteSnapshot("ghost"); !errors.Is(err, impl.ErrUnknownSnapshot) {
		t.Fatalf("DeleteSnapshot for an unknown snapshot = %v, want ErrUnknownSnapshot", err)
	}
	if _, err := ledger.ReadSnapshot("ghost", 0); !errors.Is(err, impl.ErrUnknownSnapshot) {
		t.Fatalf("ReadSnapshot for an unknown snapshot = %v, want ErrUnknownSnapshot", err)
	}
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	mustWrite(t, ledger, "vol-1", 0, pad("one"))
	layer := mustSnapshot(t, ledger, "vol-1")
	if _, err := ledger.CreateSnapshotFrom(layer.ID); err != nil {
		t.Fatalf("CreateSnapshotFrom(%s): %v", layer.ID, err)
	}
	if got := ledger.Snapshots("vol-1"); len(got) != 2 || got[0].ID != "snap-1" || got[1].ID != "snap-2" {
		t.Fatalf("Snapshots(vol-1) = %+v, want both layers in identifier order", got)
	}
	if got := mustReadSnapshot(t, ledger, "snap-2", 4096); got.Found {
		t.Fatalf("ReadSnapshot(snap-2, 4096) = %+v, want no extent", got)
	}
	if _, err := ledger.ReadSnapshot(layer.ID, -4096); !errors.Is(err, impl.ErrExtentRange) {
		t.Fatalf("ReadSnapshot at a negative offset = %v, want ErrExtentRange", err)
	}
	if got := ledger.SnapshotExtents("ghost"); len(got) != 0 {
		t.Fatalf("SnapshotExtents(ghost) = %+v, want none", got)
	}
	if _, err := ledger.DeleteSnapshot(layer.ID); err != nil {
		t.Fatalf("DeleteSnapshot(%s): %v", layer.ID, err)
	}
	if _, err := ledger.DeleteSnapshot(layer.ID); !errors.Is(err, impl.ErrUnknownSnapshot) {
		t.Fatalf("repeated DeleteSnapshot = %v, want ErrUnknownSnapshot", err)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectWriteTicketSequence(t *testing.T) {
	ledger := newLedger(t)
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	first := mustBeginWrite(t, ledger, "vol-1", 0)
	second := mustBeginWrite(t, ledger, "vol-1", 4096)
	mustCommitWrite(t, ledger, second.ID, pad("second"))
	if _, err := ledger.CommitWrite(first.ID, pad("first")); !errors.Is(err, impl.ErrStaleTicket) {
		t.Fatalf("CommitWrite after the volume moved = %v, want ErrStaleTicket", err)
	}
	report, err := ledger.AbandonWrite(first.ID)
	if err != nil {
		t.Fatalf("AbandonWrite(%d) after a stale commit: %v", first.ID, err)
	}
	if report.Ticket != first.ID {
		t.Fatalf("AbandonWrite(%d) = %+v, want the stale reservation", first.ID, report)
	}
	if _, err := ledger.AbandonWrite(first.ID); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbandonWrite = %v, want ErrTicketClosed", err)
	}
	third := mustBeginWrite(t, ledger, "vol-1", 8192)
	if _, err := ledger.AbandonWrite(third.ID); err != nil {
		t.Fatalf("AbandonWrite(%d): %v", third.ID, err)
	}
	if _, err := ledger.CommitWrite(third.ID, pad("late")); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("CommitWrite after an abandon = %v, want ErrTicketClosed", err)
	}
	if got := ledger.PendingWrites(); len(got) != 0 {
		t.Fatalf("PendingWrites() = %+v, want none", got)
	}
	if view := mustRead(t, ledger, "vol-1", 0); view.Found {
		t.Fatalf("Read(vol-1, 0) = %+v, want the stale write to have landed nowhere", view)
	}
	if view := mustRead(t, ledger, "vol-1", 4096); !view.Found || view.Data != pad("second") {
		t.Fatalf("Read(vol-1, 4096) = %+v, want the accepted extent", view)
	}
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVolumeAndSnapshotQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxVolumes:   2,
		MaxSnapshots: 2,
		MaxTickets:   2,
		ExtentSize:   4096,
		CompactBatch: 1,
		MaxScan:      12,
	}
	ledger := impl.NewVolumeSnapshotChain(cfg)
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	mustCreateVolume(t, ledger, "vol-2", testVolumeSize)
	if _, err := ledger.CreateVolume("vol-3", testVolumeSize); !errors.Is(err, impl.ErrVolumeLimit) {
		t.Fatalf("CreateVolume past the volume cap = %v, want ErrVolumeLimit", err)
	}
	mustWrite(t, ledger, "vol-1", 0, pad("one"))
	if _, err := ledger.CreateSnapshot("vol-1"); err != nil {
		t.Fatalf("CreateSnapshot(vol-1): %v", err)
	}
	if _, err := ledger.CreateSnapshot("vol-1"); err != nil {
		t.Fatalf("CreateSnapshot(vol-1) again: %v", err)
	}
	if _, err := ledger.CreateSnapshot("vol-1"); !errors.Is(err, impl.ErrSnapshotLimit) {
		t.Fatalf("CreateSnapshot past the snapshot cap = %v, want ErrSnapshotLimit", err)
	}
	first := mustBeginWrite(t, ledger, "vol-2", 0)
	second := mustBeginWrite(t, ledger, "vol-2", 4096)
	if _, err := ledger.BeginWrite("vol-2", 8192, 4096); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("BeginWrite past the ticket budget = %v, want ErrTicketLimit", err)
	}
	if _, err := ledger.AbandonWrite(first.ID); err != nil {
		t.Fatalf("AbandonWrite(%d): %v", first.ID, err)
	}
	if _, err := ledger.BeginWrite("vol-2", 8192, 4096); err != nil {
		t.Fatalf("BeginWrite after releasing a ticket: %v", err)
	}
	if _, err := ledger.AbandonWrite(second.ID); err != nil {
		t.Fatalf("AbandonWrite(%d): %v", second.ID, err)
	}
	wide := cfg
	wide.MaxVolumes = 3
	wide.MaxSnapshots = 3
	wide.MaxTickets = 3
	wide.CompactBatch = 2
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustCreateVolume(t, ledger, "vol-3", testVolumeSize)
	if got := ledger.Summary().Volumes; got != 3 {
		t.Fatalf("Summary().Volumes = %d, want 3", got)
	}
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactBatchAndAmplification(t *testing.T) {
	cfg := testConfig()
	cfg.CompactBatch = 2
	ledger := impl.NewVolumeSnapshotChain(cfg)
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	committed := mustWrite(t, ledger, "vol-1", 0, pad("committed"))
	tickets := make([]impl.WriteTicket, 0, 3)
	for offset := int64(4096); offset <= 12288; offset += 4096 {
		tickets = append(tickets, mustBeginWrite(t, ledger, "vol-1", offset))
	}
	for _, ticket := range tickets {
		if _, err := ledger.AbandonWrite(ticket.ID); err != nil {
			t.Fatalf("AbandonWrite(%d): %v", ticket.ID, err)
		}
	}
	if _, err := ledger.Compact(3); !errors.Is(err, impl.ErrCompactLimit) {
		t.Fatalf("Compact past the configured batch = %v, want ErrCompactLimit", err)
	}
	if _, err := ledger.Compact(0); !errors.Is(err, impl.ErrCompactLimit) {
		t.Fatalf("Compact with a zero limit = %v, want ErrCompactLimit", err)
	}
	first, err := ledger.Compact(2)
	if err != nil {
		t.Fatalf("Compact(2): %v", err)
	}
	if first.Reclaimed != 2 || first.Remaining != 1 || first.BlocksAfter != first.BlocksBefore-2 {
		t.Fatalf("Compact(2) = %+v, want two of three staging blocks reclaimed", first)
	}
	second, err := ledger.Compact(2)
	if err != nil {
		t.Fatalf("Compact(2): %v", err)
	}
	if second.Reclaimed != 1 || second.Remaining != 0 {
		t.Fatalf("Compact(2) = %+v, want the last staging block reclaimed", second)
	}
	if got := ledger.WriteAmplification(); got.Writes != 1 || got.Allocated != 1 || got.Reused != 0 || got.Pending != 0 {
		t.Fatalf("WriteAmplification() = %+v, want one block for one write", got)
	}
	if got := ledger.Stats(); got.Reclaimed != 3 || got.Compactions != 2 || got.Abandons != 3 {
		t.Fatalf("Stats() = %+v, want three reclaimed blocks over two passes", got)
	}
	if got := ledger.Summary(); got.Blocks != 1 || got.Live != 1 {
		t.Fatalf("Summary() = %+v, want only the committed block to survive", got)
	}
	if _, ok := ledger.Block(committed.Block); !ok {
		t.Fatalf("Block(%d) is gone, want the committed block to survive", committed.Block)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsChain(t *testing.T) {
	source := newLedger(t)
	mustCreateVolume(t, source, "vol-1", testVolumeSize)
	head := mustWrite(t, source, "vol-1", 0, pad("head"))
	tail := mustWrite(t, source, "vol-1", 65536, pad("tail"))
	layer := mustSnapshot(t, source, "vol-1")
	mustSnapshotFrom(t, source, layer.ID)
	pending := mustBeginWrite(t, source, "vol-1", 4096)
	garbage := mustBeginWrite(t, source, "vol-1", 8192)
	if _, err := source.AbandonWrite(garbage.ID); err != nil {
		t.Fatalf("AbandonWrite(%d): %v", garbage.ID, err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewVolumeSnapshotChain(impl.Config{
		MaxVolumes:   8,
		MaxSnapshots: 8,
		MaxTickets:   6,
		ExtentSize:   4096,
		CompactBatch: 4,
		MaxScan:      24,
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
	view, ok := fresh.Volume("vol-1")
	if !ok || view.Extents != 2 || view.Bytes != 8192 || view.Generation != 3 {
		t.Fatalf("Volume(vol-1) after restore = %+v/%v, want two extents at generation three", view, ok)
	}
	extents := fresh.Extents("vol-1")
	if len(extents) != 2 || extents[0].Block != head.Block || extents[1].Block != tail.Block {
		t.Fatalf("Extents(vol-1) after restore = %+v, want the original blocks", extents)
	}
	if got, ok := fresh.SnapshotOf("snap-1"); !ok || got.Extents != 2 || got.Generation != 3 {
		t.Fatalf("SnapshotOf(snap-1) after restore = %+v/%v, want the frozen layer", got, ok)
	}
	wantOffsets(t, "SnapshotExtents(snap-2) after restore", fresh.SnapshotExtents("snap-2"), []int64{0, 65536})
	if got := mustRead(t, fresh, "vol-1", 0); !got.Found || got.Data != pad("head") || got.Digest != mustRead(t, source, "vol-1", 0).Digest {
		t.Fatalf("Read(vol-1, 0) after restore = %+v, want the original content", got)
	}
	if got := mustReadSnapshot(t, fresh, "snap-1", 65536); !got.Found || got.Data != pad("tail") {
		t.Fatalf("ReadSnapshot(snap-1, 65536) after restore = %+v, want the frozen tail", got)
	}
	if got := fresh.SnapshotExtents("snap-1"); len(got) != 2 {
		t.Fatalf("SnapshotExtents(snap-1) after restore = %+v, want two extents", got)
	}
	if got := fresh.PendingWrites(); len(got) != 1 || got[0].ID != pending.ID {
		t.Fatalf("PendingWrites() after restore = %+v, want the open reservation", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if receipt := mustCommitWrite(t, fresh, pending.ID, pad("staged")); receipt.Generation != 4 {
		t.Fatalf("CommitWrite(%d) after restore = %+v, want generation four", pending.ID, receipt)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	ledger := newLedger(t)
	mustCreateVolume(t, ledger, "vol-1", testVolumeSize)
	mustWrite(t, ledger, "vol-1", 0, pad("kept"))
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before, _ := ledger.Volume("vol-1")
	revision := ledger.Generation()
	for index, payload := range [][]byte{nil, []byte("not-a-snapshot-chain"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshotPayload) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshotPayload", index, len(payload), err)
		}
		after, ok := ledger.Volume("vol-1")
		if !ok || after != before {
			t.Fatalf("Volume(vol-1) after rejected payload %d = %+v/%v, want it unchanged", index, after, ok)
		}
		if got := ledger.Generation(); got != revision {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", index, got, revision)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := mustRead(t, ledger, "vol-1", 0); !got.Found || got.Data != pad("kept") {
		t.Fatalf("Read(vol-1, 0) after rejected payloads = %+v, want the accepted extent", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWritesOnDistinctVolumes(t *testing.T) {
	ledger := impl.NewVolumeSnapshotChain(impl.Config{
		MaxVolumes:   6,
		MaxSnapshots: 6,
		MaxTickets:   6,
		ExtentSize:   4096,
		CompactBatch: 2,
		MaxScan:      16,
	})
	volumes := []string{"vol-a", "vol-b", "vol-c", "vol-d"}
	var wg sync.WaitGroup
	failures := make(chan error, len(volumes))
	for _, volume := range volumes {
		wg.Add(1)
		go func(volume string) {
			defer wg.Done()
			if _, err := ledger.CreateVolume(volume, testVolumeSize); err != nil {
				failures <- err
				return
			}
			for _, offset := range []int64{0, 4096} {
				ticket, err := ledger.BeginWrite(volume, offset, 4096)
				if err != nil {
					failures <- err
					return
				}
				if _, err := ledger.CommitWrite(ticket.ID, pad(volume)); err != nil {
					failures <- err
					return
				}
			}
			snapshot, err := ledger.CreateSnapshot(volume)
			if err != nil {
				failures <- err
				return
			}
			view, err := ledger.ReadSnapshot(snapshot.ID, 0)
			if err != nil || !view.Found || view.Data != pad(volume) {
				if err == nil {
					err = errors.New("snapshot content changed")
				}
				failures <- err
			}
		}(volume)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel write: %v", err)
	}
	wantNames(t, "Volumes()", ledger.Volumes(), volumes)
	for _, volume := range volumes {
		view, ok := ledger.Volume(volume)
		if !ok || view.Generation != 3 || view.Extents != 2 || view.Bytes != 8192 {
			t.Fatalf("Volume(%s) = %+v/%v, want two extents at generation three", volume, view, ok)
		}
		if got := ledger.Snapshots(volume); len(got) != 1 || got[0].Extents != 2 {
			t.Fatalf("Snapshots(%s) = %+v, want one frozen layer", volume, got)
		}
	}
	if got := ledger.Generation(); got != 16 {
		t.Fatalf("Generation() = %d, want 16 accepted writes", got)
	}
	summary := ledger.Summary()
	if summary.Volumes != 4 || summary.Snapshots != 4 || summary.Blocks != 8 || summary.Extents != 8 {
		t.Fatalf("Summary() = %+v, want four volumes with two extents each", summary)
	}
	if got := ledger.Stats().Rejected; got != 0 {
		t.Fatalf("Stats().Rejected = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

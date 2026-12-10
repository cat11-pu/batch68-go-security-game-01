package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-multipart-replica-convergence"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxObjects:   6,
		MaxParts:     4,
		MaxTickets:   3,
		ReplicaBatch: 2,
		MaxScan:      16,
	}
}

func newLedger(t *testing.T) *impl.MultipartReplicaConvergence {
	t.Helper()
	return impl.NewMultipartReplicaConvergence(testConfig())
}

func mustBeginUpload(t *testing.T, ledger *impl.MultipartReplicaConvergence, object string) impl.ObjectView {
	t.Helper()
	view, err := ledger.BeginUpload(object)
	if err != nil {
		t.Fatalf("BeginUpload(%s): %v", object, err)
	}
	return view
}

func mustPutPart(t *testing.T, ledger *impl.MultipartReplicaConvergence, object string, generation uint64, part int32, size int32, digest string) impl.PartReceipt {
	t.Helper()
	receipt, err := ledger.UploadPart(object, generation, part, size, digest)
	if err != nil {
		t.Fatalf("UploadPart(%s, %d, %d): %v", object, generation, part, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustComplete(t *testing.T, ledger *impl.MultipartReplicaConvergence, object string, generation uint64) impl.CompletionReceipt {
	t.Helper()
	receipt, err := ledger.CompleteUpload(object, generation)
	if err != nil {
		t.Fatalf("CompleteUpload(%s, %d): %v", object, generation, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustBeginReplica(t *testing.T, ledger *impl.MultipartReplicaConvergence, object string) impl.ReplicaTicket {
	t.Helper()
	ticket, err := ledger.BeginReplica(object)
	if err != nil {
		t.Fatalf("BeginReplica(%s): %v", object, err)
	}
	return ticket
}

func mustMirror(t *testing.T, ledger *impl.MultipartReplicaConvergence, object string, generation uint64, part int32, size int32, digest string) impl.MirrorReceipt {
	t.Helper()
	receipt, err := ledger.MirrorPart(object, generation, part, size, digest)
	if err != nil {
		t.Fatalf("MirrorPart(%s, %d, %d): %v", object, generation, part, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustCommit(t *testing.T, ledger *impl.MultipartReplicaConvergence, ticket uint64) impl.ReplicaReceipt {
	t.Helper()
	receipt, err := ledger.CommitReplica(ticket)
	if err != nil {
		t.Fatalf("CommitReplica(%d): %v", ticket, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustConverge(t *testing.T, ledger *impl.MultipartReplicaConvergence, limit int) impl.ConvergeReport {
	t.Helper()
	report, err := ledger.Converge(limit)
	if err != nil {
		t.Fatalf("Converge(%d): %v", limit, err)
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

func wantPartNumbers(t *testing.T, what string, got []impl.PartView, want []int32) {
	t.Helper()
	numbers := make([]int32, 0, len(got))
	for _, view := range got {
		numbers = append(numbers, view.Part)
	}
	if !slices.Equal(numbers, want) {
		t.Fatalf("%s part numbers = %v, want %v", what, numbers, want)
	}
}

func partDigest(object string, part int) string {
	return fmt.Sprintf("%s-%02d", object, part)
}

// setupObject opens, fills and completes one object and returns its upload
// generation and its digest.
func setupObject(t *testing.T, ledger *impl.MultipartReplicaConvergence, object string, sizes []int32) (uint64, string) {
	t.Helper()
	view := mustBeginUpload(t, ledger, object)
	for index, size := range sizes {
		part := int32(index + 1)
		mustPutPart(t, ledger, object, view.Generation, part, size, partDigest(object, index+1))
	}
	receipt := mustComplete(t, ledger, object, view.Generation)
	return view.Generation, receipt.Digest
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewMultipartReplicaConvergence(testConfig())
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0", got)
	}
	if got := ledger.Objects(); len(got) != 0 {
		t.Fatalf("Objects() = %v, want none", got)
	}
	if view, ok := ledger.Object("obj-a"); ok || view.Name != "" {
		t.Fatalf("Object(obj-a) = %+v/%v, want an unknown object", view, ok)
	}
	if got := ledger.Parts("obj-a"); len(got) != 0 {
		t.Fatalf("Parts(obj-a) = %+v, want none", got)
	}
	if got := ledger.PendingTickets(); len(got) != 0 {
		t.Fatalf("PendingTickets() = %+v, want none", got)
	}
	if view, ok := ledger.Ticket(1); ok || view.Object != "" {
		t.Fatalf("Ticket(1) = %+v/%v, want an unknown ticket", view, ok)
	}
	if view, ok := ledger.Replica("obj-a"); ok || view.Object != "" {
		t.Fatalf("Replica(obj-a) = %+v/%v, want no replica", view, ok)
	}
	if digest, ok := ledger.ReplicaDigest("obj-a"); ok || digest != "" {
		t.Fatalf("ReplicaDigest(obj-a) = %q/%v, want no digest", digest, ok)
	}
	if got := ledger.OrphanParts(); len(got) != 0 {
		t.Fatalf("OrphanParts() = %+v, want none", got)
	}
	if got := ledger.ReplicationLag(); got.Clock != 0 || got.Lag != 0 || got.Pending != 0 || got.Orphans != 0 || got.Replicated != 0 {
		t.Fatalf("ReplicationLag() = %+v, want an idle ledger", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastUpload(); got.Name != "" {
		t.Fatalf("LastUpload() = %+v, want zero", got)
	}
	if got := ledger.LastPart(); got.Object != "" {
		t.Fatalf("LastPart() = %+v, want zero", got)
	}
	if got := ledger.LastCompletion(); got.Object != "" {
		t.Fatalf("LastCompletion() = %+v, want zero", got)
	}
	if got := ledger.LastMirror(); got.Object != "" {
		t.Fatalf("LastMirror() = %+v, want zero", got)
	}
	if got := ledger.LastReplica(); got.Object != "" {
		t.Fatalf("LastReplica() = %+v, want zero", got)
	}
	if got := ledger.LastConverge(); got.Removed != 0 || got.Remaining != 0 {
		t.Fatalf("LastConverge() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureWidensBounds(t *testing.T) {
	ledger := newLedger(t)
	first := mustBeginUpload(t, ledger, "obj-a")
	mustPutPart(t, ledger, "obj-a", first.Generation, 1, 128, "alpha")
	mustPutPart(t, ledger, "obj-a", first.Generation, 2, 256, "beta")
	mustBeginUpload(t, ledger, "obj-b")

	tight := testConfig()
	tight.MaxObjects = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the object count = %v, want ErrConfig", err)
	}
	tightParts := testConfig()
	tightParts.MaxParts = 1
	if err := ledger.Configure(tightParts); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the stored part count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original bounds", got)
	}

	wide := impl.Config{
		MaxObjects:   8,
		MaxParts:     6,
		MaxTickets:   5,
		ReplicaBatch: 3,
		MaxScan:      20,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	third := mustBeginUpload(t, ledger, "obj-c")
	if third.Generation != 1 || third.Parts != 0 || third.Complete {
		t.Fatalf("BeginUpload(obj-c) = %+v, want a fresh upload", third)
	}
	mustPutPart(t, ledger, "obj-c", third.Generation, 1, 512, "gamma")
	if got := ledger.Stats().Objects; got != 3 {
		t.Fatalf("Stats().Objects = %d, want 3", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLedger(t)
	bad := []impl.Config{
		{},
		{MaxObjects: 4, MaxParts: 4, MaxTickets: 2, ReplicaBatch: 1, MaxScan: 0},
		{MaxObjects: 4, MaxParts: 4, MaxTickets: 0, ReplicaBatch: 1, MaxScan: 10},
		{MaxObjects: 4, MaxParts: 4, MaxTickets: 2, ReplicaBatch: 0, MaxScan: 10},
		{MaxObjects: 4, MaxParts: -2, MaxTickets: 2, ReplicaBatch: 1, MaxScan: 10},
	}
	for index, cfg := range bad {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(bad %d, %+v) = %v, want ErrConfig", index, cfg, err)
		}
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after five rejected bounds = %+v, want the original bounds", got)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUploadAndCompleteObject(t *testing.T) {
	ledger := newLedger(t)
	opened := mustBeginUpload(t, ledger, "obj-a")
	if opened.Name != "obj-a" || opened.Generation != 1 || opened.Parts != 0 || opened.Bytes != 0 || opened.Complete || opened.Digest != "" {
		t.Fatalf("BeginUpload(obj-a) = %+v, want a fresh first generation", opened)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	first := mustPutPart(t, ledger, "obj-a", 1, 1, 1024, "part-one")
	if first.Part != 1 || first.Parts != 1 || first.Bytes != 1024 {
		t.Fatalf("UploadPart(obj-a, 1, 1) = %+v, want one part and 1024 bytes", first)
	}
	second := mustPutPart(t, ledger, "obj-a", 1, 2, 2048, "part-two")
	if second.Parts != 2 || second.Bytes != 3072 {
		t.Fatalf("UploadPart(obj-a, 1, 2) = %+v, want two parts and 3072 bytes", second)
	}
	done := mustComplete(t, ledger, "obj-a", 1)
	if done.Parts != 2 || done.Bytes != 3072 || done.Digest == "" {
		t.Fatalf("CompleteUpload(obj-a, 1) = %+v, want a two-part digest", done)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	view, ok := ledger.Object("obj-a")
	if !ok || !view.Complete || view.Parts != 2 || view.Bytes != 3072 || view.Digest != done.Digest || view.Generation != 1 {
		t.Fatalf("Object(obj-a) = %+v/%v, want the completed upload", view, ok)
	}
	wantNames(t, "Objects()", ledger.Objects(), []string{"obj-a"})
	wantPartNumbers(t, "Parts(obj-a)", ledger.Parts("obj-a"), []int32{1, 2})
	if got := ledger.LastUpload(); got.Name != "obj-a" || got.Generation != 1 {
		t.Fatalf("LastUpload() = %+v, want the opened upload", got)
	}
	if got := ledger.LastCompletion(); got.Object != "obj-a" || got.Digest != done.Digest {
		t.Fatalf("LastCompletion() = %+v, want the completed upload", got)
	}
	summary := ledger.Summary()
	if summary.Objects != 1 || summary.Complete != 1 || summary.Parts != 2 || summary.Replicated != 0 {
		t.Fatalf("Summary() = %+v, want one completed object with two parts", summary)
	}
	stats := ledger.Stats()
	if stats.Uploads != 1 || stats.Parts != 2 || stats.Completions != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one upload and two parts", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMirrorPartsThenCommitReplica(t *testing.T) {
	ledger := newLedger(t)
	generation, digest := setupObject(t, ledger, "obj-a", []int32{512, 768})
	ticket := mustBeginReplica(t, ledger, "obj-a")
	if ticket.Object != "obj-a" || ticket.Generation != generation || !ticket.Pending {
		t.Fatalf("BeginReplica(obj-a) = %+v, want a pending ticket", ticket)
	}
	if view, ok := ledger.Replica("obj-a"); ok || view.Ready {
		t.Fatalf("Replica(obj-a) = %+v/%v, want no ready replica", view, ok)
	}
	if lag := ledger.ReplicationLag(); lag.Pending != 1 || lag.Replicated != 0 || lag.Lag != 0 {
		t.Fatalf("ReplicationLag() = %+v, want one pending ticket and no lag", lag)
	}
	mirror := mustMirror(t, ledger, "obj-a", generation, 1, 512, partDigest("obj-a", 1))
	if mirror.Parts != 1 || mirror.Bytes != 512 {
		t.Fatalf("MirrorPart(obj-a, 1) = %+v, want one mirrored part", mirror)
	}
	mustMirror(t, ledger, "obj-a", generation, 2, 768, partDigest("obj-a", 2))
	if got := ledger.LastMirror(); got.Part != 2 || got.Parts != 2 {
		t.Fatalf("LastMirror() = %+v, want the second mirrored part", got)
	}
	if got := ledger.OrphanParts(); len(got) != 0 {
		t.Fatalf("OrphanParts() = %+v, want mirrored parts of a pending ticket to stay owned", got)
	}
	receipt := mustCommit(t, ledger, ticket.ID)
	if receipt.Object != "obj-a" || receipt.Generation != generation || receipt.Parts != 2 || receipt.Digest != digest {
		t.Fatalf("CommitReplica(%d) = %+v, want the primary digest %q", ticket.ID, receipt, digest)
	}
	if got := ledger.LastReplica(); got.Digest != digest || got.Parts != 2 {
		t.Fatalf("LastReplica() = %+v, want the committed replication", got)
	}
	view, ok := ledger.Replica("obj-a")
	if !ok || !view.Ready || view.Parts != 2 || view.Digest != digest || view.Generation != generation {
		t.Fatalf("Replica(obj-a) = %+v/%v, want a ready replica with the primary digest", view, ok)
	}
	if replicaDigest, ok := ledger.ReplicaDigest("obj-a"); !ok || replicaDigest != digest {
		t.Fatalf("ReplicaDigest(obj-a) = %q/%v, want %q", replicaDigest, ok, digest)
	}
	report, err := ledger.AdvanceClock(5)
	if err != nil {
		t.Fatalf("AdvanceClock(5): %v", err)
	}
	if report.Clock != 5 || report.Advanced != 5 || report.Lag != 5 {
		t.Fatalf("AdvanceClock(5) = %+v, want a lag of five ticks", report)
	}
	if lag := ledger.ReplicationLag(); lag.Lag != 5 || lag.Pending != 0 || lag.Replicated != 1 || lag.LastReplica != 0 {
		t.Fatalf("ReplicationLag() = %+v, want a lag of five ticks", lag)
	}
	if got := ledger.Summary(); got.Replicated != 1 || got.Pending != 0 || got.Orphans != 0 {
		t.Fatalf("Summary() = %+v, want one replicated object", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConvergeDropsAbandonedParts(t *testing.T) {
	ledger := newLedger(t)
	generation, _ := setupObject(t, ledger, "obj-a", []int32{256, 256})
	ticket := mustBeginReplica(t, ledger, "obj-a")
	mustMirror(t, ledger, "obj-a", generation, 1, 256, partDigest("obj-a", 1))
	mustMirror(t, ledger, "obj-a", generation, 2, 256, partDigest("obj-a", 2))
	report, err := ledger.AbandonReplica(ticket.ID)
	if err != nil {
		t.Fatalf("AbandonReplica(%d): %v", ticket.ID, err)
	}
	if report.Orphans != 2 || report.Object != "obj-a" {
		t.Fatalf("AbandonReplica(%d) = %+v, want two orphan parts", ticket.ID, report)
	}
	if got := ledger.PendingTickets(); len(got) != 0 {
		t.Fatalf("PendingTickets() = %+v, want the abandoned ticket to be gone", got)
	}
	orphans := ledger.OrphanParts()
	if len(orphans) != 2 || orphans[0].Part != 1 || orphans[1].Part != 2 {
		t.Fatalf("OrphanParts() = %+v, want the two abandoned parts", orphans)
	}
	if orphans[0].Object != "obj-a" || orphans[0].Generation != generation || orphans[0].Size != 256 {
		t.Fatalf("OrphanParts()[0] = %+v, want the abandoned generation", orphans[0])
	}
	first := mustConverge(t, ledger, 1)
	if first.Removed != 1 || first.Remaining != 1 || len(first.Orphans) != 1 {
		t.Fatalf("Converge(1) = %+v, want one of two orphans removed", first)
	}
	second := mustConverge(t, ledger, 1)
	if second.Removed != 1 || second.Remaining != 0 {
		t.Fatalf("Converge(1) = %+v, want the second orphan removed", second)
	}
	if got := ledger.OrphanParts(); len(got) != 0 {
		t.Fatalf("OrphanParts() = %+v, want none", got)
	}
	revision := ledger.Generation()
	empty, err := ledger.Converge(1)
	if err != nil {
		t.Fatalf("Converge(1) with no orphans: %v", err)
	}
	if empty.Removed != 0 || empty.Remaining != 0 {
		t.Fatalf("Converge(1) with no orphans = %+v, want no work", empty)
	}
	if got := ledger.Generation(); got != revision {
		t.Fatalf("Generation() = %d, want an empty pass to leave it at %d", got, revision)
	}
	if _, ok := ledger.Replica("obj-a"); ok {
		t.Fatalf("Replica(obj-a) exists, want the abandoned replication to leave no replica")
	}
	if got := ledger.Stats().Removed; got != 2 {
		t.Fatalf("Stats().Removed = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInventoryListsAndReceipts(t *testing.T) {
	ledger := newLedger(t)
	setupObject(t, ledger, "obj-a", []int32{64, 128})
	second := mustBeginUpload(t, ledger, "obj-b")
	mustPutPart(t, ledger, "obj-b", second.Generation, 1, 32, partDigest("obj-b", 1))
	wantNames(t, "Objects()", ledger.Objects(), []string{"obj-a", "obj-b"})
	if view, ok := ledger.Object("obj-b"); !ok || view.Complete || view.Generation != second.Generation || view.Parts != 1 || view.Bytes != 32 {
		t.Fatalf("Object(obj-b) = %+v/%v, want an open upload", view, ok)
	}
	parts := ledger.Parts("obj-b")
	if len(parts) != 1 || parts[0].Part != 1 || parts[0].Size != 32 || parts[0].Generation != second.Generation {
		t.Fatalf("Parts(obj-b) = %+v, want one part of the open generation", parts)
	}
	ticket := mustBeginReplica(t, ledger, "obj-a")
	pending := ledger.PendingTickets()
	if len(pending) != 1 || pending[0].ID != ticket.ID || !pending[0].Pending {
		t.Fatalf("PendingTickets() = %+v, want one pending ticket", pending)
	}
	if view, ok := ledger.Ticket(ticket.ID); !ok || view.Object != "obj-a" || !view.Pending {
		t.Fatalf("Ticket(%d) = %+v/%v, want the pending ticket", ticket.ID, view, ok)
	}
	if got := ledger.LastUpload(); got.Name != "obj-b" {
		t.Fatalf("LastUpload() = %+v, want the most recent upload", got)
	}
	if got := ledger.LastPart(); got.Object != "obj-b" || got.Part != 1 {
		t.Fatalf("LastPart() = %+v, want the most recent part", got)
	}
	summary := ledger.Summary()
	if summary.Objects != 2 || summary.Complete != 1 || summary.Pending != 1 || summary.Parts != 3 || summary.Orphans != 0 {
		t.Fatalf("Summary() = %+v, want two objects over three parts", summary)
	}
	stats := ledger.Stats()
	if stats.Uploads != 2 || stats.Parts != 3 || stats.Completions != 1 || stats.Begins != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two uploads, three parts and one ticket", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectPartBoundaries(t *testing.T) {
	ledger := newLedger(t)
	opened := mustBeginUpload(t, ledger, "obj-a")
	mustPutPart(t, ledger, "obj-a", opened.Generation, 1, 64, "first")
	if _, err := ledger.UploadPart("obj-a", opened.Generation, 0, 64, "zero"); !errors.Is(err, impl.ErrPartNumber) {
		t.Fatalf("UploadPart with part zero = %v, want ErrPartNumber", err)
	}
	if _, err := ledger.UploadPart("obj-a", opened.Generation, 10001, 64, "huge"); !errors.Is(err, impl.ErrPartNumber) {
		t.Fatalf("UploadPart with an out-of-range part = %v, want ErrPartNumber", err)
	}
	if _, err := ledger.UploadPart("obj-a", opened.Generation, 2, 0, "empty-size"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UploadPart with a zero size = %v, want ErrArgument", err)
	}
	if _, err := ledger.UploadPart("obj-a", opened.Generation, 2, -8, "negative"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UploadPart with a negative size = %v, want ErrArgument", err)
	}
	if _, err := ledger.UploadPart("obj-a", opened.Generation, 2, 64, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UploadPart with an empty digest = %v, want ErrArgument", err)
	}
	if _, err := ledger.UploadPart("obj-a", opened.Generation, 1, 64, "again"); !errors.Is(err, impl.ErrDuplicatePart) {
		t.Fatalf("UploadPart on a stored part = %v, want ErrDuplicatePart", err)
	}
	if view, ok := ledger.Object("obj-a"); !ok || view.Parts != 1 || view.Bytes != 64 || view.Complete {
		t.Fatalf("Object(obj-a) = %+v/%v, want one accepted part", view, ok)
	}
	if got := ledger.OrphanParts(); len(got) != 0 {
		t.Fatalf("OrphanParts() = %+v, want rejected writes to leave the backup region empty", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUploadAndCompletionSequence(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.UploadPart("ghost", 1, 1, 8, "x"); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("UploadPart for an unknown object = %v, want ErrUnknownObject", err)
	}
	if _, err := ledger.CompleteUpload("ghost", 1); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("CompleteUpload for an unknown object = %v, want ErrUnknownObject", err)
	}
	if _, err := ledger.BeginReplica("ghost"); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("BeginReplica for an unknown object = %v, want ErrUnknownObject", err)
	}
	opened := mustBeginUpload(t, ledger, "obj-a")
	if _, err := ledger.BeginUpload("obj-a"); !errors.Is(err, impl.ErrObjectOpen) {
		t.Fatalf("repeated BeginUpload = %v, want ErrObjectOpen", err)
	}
	if _, err := ledger.CompleteUpload("obj-a", opened.Generation); !errors.Is(err, impl.ErrNotComplete) {
		t.Fatalf("CompleteUpload without parts = %v, want ErrNotComplete", err)
	}
	if _, err := ledger.BeginReplica("obj-a"); !errors.Is(err, impl.ErrNotComplete) {
		t.Fatalf("BeginReplica on an open upload = %v, want ErrNotComplete", err)
	}
	mustPutPart(t, ledger, "obj-a", opened.Generation, 1, 128, "only")
	mustComplete(t, ledger, "obj-a", opened.Generation)
	if _, err := ledger.CompleteUpload("obj-a", opened.Generation); !errors.Is(err, impl.ErrNotOpen) {
		t.Fatalf("repeated CompleteUpload = %v, want ErrNotOpen", err)
	}
	if _, err := ledger.UploadPart("obj-a", opened.Generation, 2, 64, "late"); !errors.Is(err, impl.ErrNotOpen) {
		t.Fatalf("UploadPart after completion = %v, want ErrNotOpen", err)
	}
	second := mustBeginUpload(t, ledger, "obj-a")
	if second.Generation != 2 || second.Parts != 0 || second.Complete {
		t.Fatalf("BeginUpload(obj-a) again = %+v, want a fresh second generation", second)
	}
	if view, ok := ledger.Object("obj-a"); !ok || view.Generation != 2 || view.Parts != 0 || view.Complete {
		t.Fatalf("Object(obj-a) = %+v/%v, want the reopened generation", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectReplicaSequence(t *testing.T) {
	ledger := newLedger(t)
	generation, _ := setupObject(t, ledger, "obj-a", []int32{64})
	second := mustBeginUpload(t, ledger, "obj-b")
	mustPutPart(t, ledger, "obj-b", second.Generation, 1, 16, partDigest("obj-b", 1))
	if _, err := ledger.MirrorPart("obj-a", generation, 1, 64, partDigest("obj-a", 1)); !errors.Is(err, impl.ErrNotReplicating) {
		t.Fatalf("MirrorPart without a ticket = %v, want ErrNotReplicating", err)
	}
	if _, err := ledger.CommitReplica(99); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitReplica for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := ledger.AbandonReplica(99); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("AbandonReplica for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	ticket := mustBeginReplica(t, ledger, "obj-a")
	if _, err := ledger.BeginReplica("obj-a"); !errors.Is(err, impl.ErrReplicaBusy) {
		t.Fatalf("second BeginReplica = %v, want ErrReplicaBusy", err)
	}
	if _, err := ledger.MirrorPart("obj-a", generation, 3, 32, partDigest("obj-a", 3)); !errors.Is(err, impl.ErrPartAbsent) {
		t.Fatalf("MirrorPart for a part the primary lacks = %v, want ErrPartAbsent", err)
	}
	mustMirror(t, ledger, "obj-a", generation, 1, 64, partDigest("obj-a", 1))
	mustCommit(t, ledger, ticket.ID)
	if _, err := ledger.CommitReplica(ticket.ID); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated CommitReplica = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.BeginReplica("obj-a"); !errors.Is(err, impl.ErrReplicaReady) {
		t.Fatalf("BeginReplica on a replicated generation = %v, want ErrReplicaReady", err)
	}
	if _, err := ledger.MirrorPart("obj-b", second.Generation, 1, 16, partDigest("obj-b", 1)); !errors.Is(err, impl.ErrNotReplicating) {
		t.Fatalf("MirrorPart for an open upload = %v, want ErrNotReplicating", err)
	}
	if got := ledger.OrphanParts(); len(got) != 0 {
		t.Fatalf("OrphanParts() = %+v, want rejected mirrors to leave the index empty", got)
	}
	if got := ledger.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestObjectAndPartQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxObjects:   2,
		MaxParts:     2,
		MaxTickets:   2,
		ReplicaBatch: 1,
		MaxScan:      12,
	}
	ledger := impl.NewMultipartReplicaConvergence(cfg)
	first := mustBeginUpload(t, ledger, "obj-a")
	mustBeginUpload(t, ledger, "obj-b")
	if _, err := ledger.BeginUpload("obj-c"); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("BeginUpload past the object cap = %v, want ErrObjectLimit", err)
	}
	mustPutPart(t, ledger, "obj-a", first.Generation, 1, 8, "a-one")
	mustPutPart(t, ledger, "obj-a", first.Generation, 2, 16, "a-two")
	if _, err := ledger.UploadPart("obj-a", first.Generation, 3, 24, "a-three"); !errors.Is(err, impl.ErrPartLimit) {
		t.Fatalf("UploadPart past the part cap = %v, want ErrPartLimit", err)
	}
	if got := ledger.Stats().Objects; got != 2 {
		t.Fatalf("Stats().Objects = %d, want 2", got)
	}
	if got := ledger.Summary().Parts; got != 2 {
		t.Fatalf("Summary().Parts = %d, want 2", got)
	}
	wide := cfg
	wide.MaxObjects = 3
	wide.MaxParts = 3
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	third := mustBeginUpload(t, ledger, "obj-c")
	if third.Generation != 1 {
		t.Fatalf("BeginUpload(obj-c) generation = %d, want 1", third.Generation)
	}
	mustPutPart(t, ledger, "obj-a", first.Generation, 3, 24, "a-three")
	if got := ledger.Summary().Parts; got != 3 {
		t.Fatalf("Summary().Parts = %d, want 3", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTicketBudgetAndConvergeBatch(t *testing.T) {
	ledger := newLedger(t)
	genA, _ := setupObject(t, ledger, "obj-a", []int32{32})
	genB, _ := setupObject(t, ledger, "obj-b", []int32{32})
	genC, _ := setupObject(t, ledger, "obj-c", []int32{32})
	ticketA := mustBeginReplica(t, ledger, "obj-a")
	if ticketA.Generation != genA {
		t.Fatalf("BeginReplica(obj-a) = %+v, want generation %d", ticketA, genA)
	}
	ticketB := mustBeginReplica(t, ledger, "obj-b")
	if _, err := ledger.BeginReplica("obj-c"); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("BeginReplica past the ticket budget = %v, want ErrTicketLimit", err)
	}
	mustMirror(t, ledger, "obj-b", genB, 1, 32, partDigest("obj-b", 1))
	if report, err := ledger.AbandonReplica(ticketB.ID); err != nil || report.Orphans != 1 {
		t.Fatalf("AbandonReplica(%d) = %+v/%v, want one orphan part", ticketB.ID, report, err)
	}
	if got := ledger.OrphanParts(); len(got) != 1 {
		t.Fatalf("OrphanParts() = %+v, want the abandoned mirror", got)
	}
	ticketC := mustBeginReplica(t, ledger, "obj-c")
	if _, err := ledger.Converge(3); !errors.Is(err, impl.ErrConvergeLimit) {
		t.Fatalf("Converge past the configured batch = %v, want ErrConvergeLimit", err)
	}
	if _, err := ledger.Converge(0); !errors.Is(err, impl.ErrConvergeLimit) {
		t.Fatalf("Converge with a zero limit = %v, want ErrConvergeLimit", err)
	}
	report := mustConverge(t, ledger, 2)
	if report.Removed != 1 || report.Remaining != 0 {
		t.Fatalf("Converge(2) = %+v, want the single orphan removed", report)
	}
	if got := ledger.Stats().Removed; got != 1 {
		t.Fatalf("Stats().Removed = %d, want 1", got)
	}
	empty, err := ledger.Converge(2)
	if err != nil {
		t.Fatalf("Converge(2) with no orphans: %v", err)
	}
	if empty.Removed != 0 || empty.Remaining != 0 {
		t.Fatalf("Converge(2) with no orphans = %+v, want no work", empty)
	}
	if got := ledger.Stats().Converges; got != 3 {
		t.Fatalf("Stats().Converges = %d, want 3", got)
	}
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	mustMirror(t, ledger, "obj-c", genC, 1, 32, partDigest("obj-c", 1))
	if receipt := mustCommit(t, ledger, ticketC.ID); receipt.Object != "obj-c" {
		t.Fatalf("CommitReplica(%d) = %+v, want the third object", ticketC.ID, receipt)
	}
	if got := ledger.PendingTickets(); len(got) != 1 || got[0].ID != ticketA.ID {
		t.Fatalf("PendingTickets() = %+v, want only the first ticket", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newLedger(t)
	generation, digest := setupObject(t, source, "obj-a", []int32{100, 200})
	ticket := mustBeginReplica(t, source, "obj-a")
	mustMirror(t, source, "obj-a", generation, 1, 100, partDigest("obj-a", 1))
	mustMirror(t, source, "obj-a", generation, 2, 200, partDigest("obj-a", 2))
	mustCommit(t, source, ticket.ID)
	opened := mustBeginUpload(t, source, "obj-b")
	mustPutPart(t, source, "obj-b", opened.Generation, 1, 64, partDigest("obj-b", 1))
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewMultipartReplicaConvergence(impl.Config{
		MaxObjects:   9,
		MaxParts:     7,
		MaxTickets:   6,
		ReplicaBatch: 4,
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
	if got, want := fresh.Clock(), source.Clock(); got != want {
		t.Fatalf("Clock() after restore = %d, want %d", got, want)
	}
	wantNames(t, "Objects() after restore", fresh.Objects(), []string{"obj-a", "obj-b"})
	view, ok := fresh.Object("obj-a")
	if !ok || !view.Complete || view.Parts != 2 || view.Bytes != 300 || view.Digest != digest {
		t.Fatalf("Object(obj-a) after restore = %+v/%v, want the completed upload", view, ok)
	}
	replica, ok := fresh.Replica("obj-a")
	if !ok || !replica.Ready || replica.Digest != digest {
		t.Fatalf("Replica(obj-a) after restore = %+v/%v, want the ready replica", replica, ok)
	}
	if got := fresh.Parts("obj-b"); len(got) != 1 || got[0].Part != 1 {
		t.Fatalf("Parts(obj-b) after restore = %+v, want one part", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if _, err := fresh.AdvanceClock(2); err != nil {
		t.Fatalf("AdvanceClock(2) after restore: %v", err)
	}
	mustPutPart(t, fresh, "obj-b", opened.Generation, 2, 64, partDigest("obj-b", 2))
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	ledger := newLedger(t)
	setupObject(t, ledger, "obj-a", []int32{48})
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before, _ := ledger.Object("obj-a")
	revision := ledger.Generation()
	for index, payload := range [][]byte{nil, []byte("not-a-replication-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", index, len(payload), err)
		}
		after, ok := ledger.Object("obj-a")
		if !ok || after != before {
			t.Fatalf("Object(obj-a) after rejected payload %d = %+v/%v, want it unchanged", index, after, ok)
		}
		if got := ledger.Generation(); got != revision {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", index, got, revision)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelUploadsOnDistinctObjects(t *testing.T) {
	ledger := impl.NewMultipartReplicaConvergence(impl.Config{
		MaxObjects:   6,
		MaxParts:     4,
		MaxTickets:   6,
		ReplicaBatch: 2,
		MaxScan:      16,
	})
	objects := []string{"obj-a", "obj-b", "obj-c", "obj-d"}
	var wg sync.WaitGroup
	failures := make(chan error, len(objects))
	for _, object := range objects {
		wg.Add(1)
		go func(object string) {
			defer wg.Done()
			opened, err := ledger.BeginUpload(object)
			if err != nil {
				failures <- err
				return
			}
			digest := partDigest(object, 1)
			if _, err := ledger.UploadPart(object, opened.Generation, 1, 128, digest); err != nil {
				failures <- err
				return
			}
			if _, err := ledger.CompleteUpload(object, opened.Generation); err != nil {
				failures <- err
				return
			}
			ticket, err := ledger.BeginReplica(object)
			if err != nil {
				failures <- err
				return
			}
			if _, err := ledger.MirrorPart(object, opened.Generation, 1, 128, digest); err != nil {
				failures <- err
				return
			}
			if _, err := ledger.CommitReplica(ticket.ID); err != nil {
				failures <- err
			}
		}(object)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel upload: %v", err)
	}
	wantNames(t, "Objects()", ledger.Objects(), objects)
	for _, object := range objects {
		primary, ok := ledger.Object(object)
		if !ok || !primary.Complete {
			t.Fatalf("Object(%s) = %+v/%v, want a completed upload", object, primary, ok)
		}
		replica, ok := ledger.Replica(object)
		if !ok || !replica.Ready || replica.Digest != primary.Digest {
			t.Fatalf("Replica(%s) = %+v/%v, want the primary digest", object, replica, ok)
		}
	}
	if got := ledger.Generation(); got != 24 {
		t.Fatalf("Generation() = %d, want 24 accepted writes", got)
	}
	if lag := ledger.ReplicationLag(); lag.Pending != 0 || lag.Orphans != 0 || lag.Replicated != 4 {
		t.Fatalf("ReplicationLag() = %+v, want four replicated objects", lag)
	}
	summary := ledger.Summary()
	if summary.Objects != 4 || summary.Complete != 4 || summary.Replicated != 4 || summary.Orphans != 0 {
		t.Fatalf("Summary() = %+v, want four replicated objects", summary)
	}
	if got := ledger.Stats().Rejected; got != 0 {
		t.Fatalf("Stats().Rejected = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

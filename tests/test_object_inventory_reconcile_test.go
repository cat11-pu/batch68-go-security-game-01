package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-object-inventory-reconcile"
)

func testReconcileLimits() impl.ReconcileLimits {
	return impl.ReconcileLimits{
		MaxReplicas: 6,
		MaxEntries:  4,
		MaxTickets:  4,
		MaxCompare:  32,
	}
}

func registerTestReplica(t *testing.T, r *impl.ReplicaManifestReconciler, replicaID string) impl.Replica {
	t.Helper()
	replica, err := r.RegisterReplica(replicaID, "region-"+replicaID)
	if err != nil {
		t.Fatalf("RegisterReplica(%q) failed: %v", replicaID, err)
	}
	return replica
}

func advanceTestReplica(t *testing.T, r *impl.ReplicaManifestReconciler, replicaID string, watermark uint64) impl.Replica {
	t.Helper()
	replica, err := r.AdvanceWatermark(replicaID, watermark)
	if err != nil {
		t.Fatalf("AdvanceWatermark(%q, %d) failed: %v", replicaID, watermark, err)
	}
	return replica
}

func publishTestEntry(t *testing.T, r *impl.ReplicaManifestReconciler, replicaID, objectID, digest string, size int64, vector impl.VersionVector) impl.ManifestEntry {
	t.Helper()
	entry, err := r.PublishEntry(replicaID, objectID, digest, size, vector)
	if err != nil {
		t.Fatalf("PublishEntry(%q, %q) failed: %v", replicaID, objectID, err)
	}
	return entry
}

func TestApplyLimitsReplacesBounds(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	next := impl.ReconcileLimits{
		MaxReplicas: 10,
		MaxEntries:  8,
		MaxTickets:  6,
		MaxCompare:  64,
	}
	if err := r.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := r.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidLimits(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	cases := []impl.ReconcileLimits{
		{MaxReplicas: 0, MaxEntries: 4, MaxTickets: 4, MaxCompare: 32},
		{MaxReplicas: 4, MaxEntries: 0, MaxTickets: 4, MaxCompare: 32},
		{MaxReplicas: 4, MaxEntries: 4, MaxTickets: 0, MaxCompare: 32},
		{MaxReplicas: 4, MaxEntries: 4, MaxTickets: 4, MaxCompare: 0},
	}
	for i, limits := range cases {
		if err := r.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := r.Limits(); got != testReconcileLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds after rejected updates", got)
	}
}

func TestRegisterReplicaStartsAtFirstGeneration(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	replica := registerTestReplica(t, r, "rep-a")
	if replica.ReplicaID != "rep-a" || replica.Region != "region-rep-a" {
		t.Fatalf("replica = %+v, want the registered identity", replica)
	}
	if replica.Watermark != 0 || replica.Generation != 1 || replica.Entries != 0 || replica.Retired {
		t.Fatalf("replica = %+v, want a fresh replica at generation 1", replica)
	}
	stored, ok := r.ReplicaOf("rep-a")
	if !ok || stored != replica {
		t.Fatalf("ReplicaOf = %+v/%v, want the registered replica", stored, ok)
	}
	if stats := r.Stats(); stats.Replicas != 1 || stats.Entries != 0 {
		t.Fatalf("Stats() = %+v, want one replica and no entries", stats)
	}
}

func TestAdvanceWatermarkAdvancesGeneration(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	advanced := advanceTestReplica(t, r, "rep-a", 7)
	if advanced.Watermark != 7 || advanced.Generation != 2 {
		t.Fatalf("replica = %+v, want watermark 7 at generation 2", advanced)
	}
	if _, err := r.AdvanceWatermark("rep-a", 7); !errors.Is(err, impl.ErrWatermarkStale) {
		t.Fatalf("repeated watermark error = %v, want ErrWatermarkStale", err)
	}
	if _, err := r.AdvanceWatermark("rep-a", 3); !errors.Is(err, impl.ErrWatermarkStale) {
		t.Fatalf("smaller watermark error = %v, want ErrWatermarkStale", err)
	}
	stored, ok := r.ReplicaOf("rep-a")
	if !ok || stored.Watermark != 7 {
		t.Fatalf("replica after rejected advances = %+v/%v, want watermark 7", stored, ok)
	}
}

func TestPublishEntryRecordsVector(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	advanceTestReplica(t, r, "rep-a", 9)
	entry := publishTestEntry(t, r, "rep-a", "obj-1", "sha-aaa", 120, impl.VersionVector{Epoch: 9, Revision: 3})
	if entry.ReplicaID != "rep-a" || entry.ObjectID != "obj-1" || entry.Digest != "sha-aaa" || entry.Size != 120 {
		t.Fatalf("entry = %+v, want the published object", entry)
	}
	if entry.Vector != (impl.VersionVector{Epoch: 9, Revision: 3}) || entry.Generation != 2 {
		t.Fatalf("entry = %+v, want vector {9 3} at replica generation 2", entry)
	}
	entries := r.EntriesOf("rep-a")
	if len(entries) != 1 || entries[0].ObjectID != "obj-1" {
		t.Fatalf("EntriesOf = %+v, want the single published entry", entries)
	}
	stored, ok := r.EntryOf("rep-a", "obj-1")
	if !ok || stored.Digest != "sha-aaa" || stored.Vector != entry.Vector {
		t.Fatalf("EntryOf = %+v/%v, want the stored entry", stored, ok)
	}
	if stats := r.Stats(); stats.Replicas != 1 || stats.Entries != 1 {
		t.Fatalf("Stats() = %+v, want one replica and one entry", stats)
	}
}

func TestCollectReplicaFreezesPublishedManifest(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	registerTestReplica(t, r, "rep-b")
	advanceTestReplica(t, r, "rep-a", 5)
	advanceTestReplica(t, r, "rep-b", 5)
	publishTestEntry(t, r, "rep-a", "obj-1", "sha-1", 10, impl.VersionVector{Epoch: 5, Revision: 1})
	publishTestEntry(t, r, "rep-b", "obj-1", "sha-1", 10, impl.VersionVector{Epoch: 5, Revision: 2})
	sweep, err := r.OpenSweep(1)
	if err != nil {
		t.Fatalf("OpenSweep failed: %v", err)
	}
	if sweep.State != impl.SweepCollecting || sweep.Replicas != 2 || sweep.Collected != 0 {
		t.Fatalf("sweep = %+v, want a collecting sweep over two replicas", sweep)
	}
	collected, err := r.CollectReplica(sweep.SweepID, "rep-a")
	if err != nil {
		t.Fatalf("CollectReplica(rep-a) failed: %v", err)
	}
	if collected.State != impl.SweepCollecting || collected.Collected != 1 {
		t.Fatalf("sweep = %+v, want one collected replica", collected)
	}
	publishTestEntry(t, r, "rep-a", "obj-2", "sha-2", 20, impl.VersionVector{Epoch: 5, Revision: 2})
	quorum, err := r.CollectReplica(sweep.SweepID, "rep-b")
	if err != nil {
		t.Fatalf("CollectReplica(rep-b) failed: %v", err)
	}
	if quorum.State != impl.SweepQuorum || quorum.Collected != 2 {
		t.Fatalf("sweep = %+v, want quorum with two collected replicas", quorum)
	}
	sealed, err := r.Adjudicate(sweep.SweepID)
	if err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	if sealed.State != impl.SweepAdjudicated || sealed.Objects != 1 || sealed.Dominant != 1 || sealed.Tickets != 0 {
		t.Fatalf("sweep = %+v, want only the pre-collection object adjudicated", sealed)
	}
}

func TestAdjudicateClassifiesDominantConflictAndMissing(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	registerTestReplica(t, r, "rep-b")
	advanceTestReplica(t, r, "rep-a", 5)
	advanceTestReplica(t, r, "rep-b", 5)
	publishTestEntry(t, r, "rep-a", "obj-dom", "sha-dom-a", 10, impl.VersionVector{Epoch: 5, Revision: 1})
	publishTestEntry(t, r, "rep-b", "obj-dom", "sha-dom-b", 10, impl.VersionVector{Epoch: 5, Revision: 2})
	publishTestEntry(t, r, "rep-a", "obj-conf", "sha-conf-a", 20, impl.VersionVector{Epoch: 5, Revision: 3})
	publishTestEntry(t, r, "rep-b", "obj-conf", "sha-conf-b", 20, impl.VersionVector{Epoch: 4, Revision: 4})
	publishTestEntry(t, r, "rep-a", "obj-miss", "sha-miss-a", 30, impl.VersionVector{Epoch: 5, Revision: 1})
	sweep, err := r.OpenSweep(2)
	if err != nil {
		t.Fatalf("OpenSweep failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-a"); err != nil {
		t.Fatalf("CollectReplica(rep-a) failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-b"); err != nil {
		t.Fatalf("CollectReplica(rep-b) failed: %v", err)
	}
	sealed, err := r.Adjudicate(sweep.SweepID)
	if err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	if sealed.State != impl.SweepAdjudicated || sealed.Objects != 3 {
		t.Fatalf("sweep = %+v, want three adjudicated objects", sealed)
	}
	if sealed.Dominant != 1 || sealed.Conflicts != 1 || sealed.Missing != 1 || sealed.Tickets != 2 {
		t.Fatalf("sweep = %+v, want one dominant, one conflict, one missing and two tickets", sealed)
	}
	tickets := r.TicketsOf(sweep.SweepID)
	if len(tickets) != 2 {
		t.Fatalf("TicketsOf = %+v, want two repair tickets", tickets)
	}
	kinds := make(map[string]impl.RepairTicket, len(tickets))
	for _, ticket := range tickets {
		if ticket.State != impl.TicketDrafted || ticket.SweepID != sweep.SweepID {
			t.Fatalf("ticket = %+v, want a drafted ticket of the sealed sweep", ticket)
		}
		kinds[ticket.ObjectID] = ticket
	}
	if ticket := kinds["obj-conf"]; ticket.Kind != impl.TicketConflict {
		t.Fatalf("conflict ticket = %+v, want kind conflict", ticket)
	}
	if ticket := kinds["obj-miss"]; ticket.Kind != impl.TicketMissing || ticket.ReplicaID != "rep-b" {
		t.Fatalf("missing ticket = %+v, want the missing replica rep-b", ticket)
	}
	stored, ok := r.RepairTicketOf(tickets[0].TicketID)
	if !ok || stored.TicketID != tickets[0].TicketID {
		t.Fatalf("RepairTicketOf = %+v/%v, want the drafted ticket", stored, ok)
	}
}

func TestPublishEntryRejectsEntryAheadOfWatermark(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	advanceTestReplica(t, r, "rep-a", 5)
	if _, err := r.PublishEntry("rep-a", "obj-ahead", "sha-ahead", 10, impl.VersionVector{Epoch: 6, Revision: 0}); !errors.Is(err, impl.ErrEntryAhead) {
		t.Fatalf("entry ahead of watermark error = %v, want ErrEntryAhead", err)
	}
	if entries := r.EntriesOf("rep-a"); len(entries) != 0 {
		t.Fatalf("EntriesOf = %+v, want no entries after the rejected publication", entries)
	}
	if stats := r.Stats(); stats.Entries != 0 {
		t.Fatalf("Stats() = %+v, want no entries counted", stats)
	}
}

func TestPublishEntryRejectsDuplicateAndRegression(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	advanceTestReplica(t, r, "rep-a", 5)
	publishTestEntry(t, r, "rep-a", "obj-1", "sha-1", 10, impl.VersionVector{Epoch: 5, Revision: 3})
	if _, err := r.PublishEntry("rep-a", "obj-1", "sha-other", 99, impl.VersionVector{Epoch: 5, Revision: 3}); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate object error = %v, want ErrEntryExists", err)
	}
	if _, err := r.PublishEntry("rep-a", "obj-1", "sha-1", 10, impl.VersionVector{Epoch: 5, Revision: 2}); !errors.Is(err, impl.ErrEntryRegression) {
		t.Fatalf("regressed entry error = %v, want ErrEntryRegression", err)
	}
	if _, err := r.PublishEntry("rep-a", "obj-new", "sha-new", 10, impl.VersionVector{Epoch: 6, Revision: 9}); !errors.Is(err, impl.ErrEntryAhead) {
		t.Fatalf("entry epoch above watermark error = %v, want ErrEntryAhead", err)
	}
	stored, ok := r.EntryOf("rep-a", "obj-1")
	if !ok || stored.Digest != "sha-1" || stored.Vector != (impl.VersionVector{Epoch: 5, Revision: 3}) {
		t.Fatalf("EntryOf = %+v/%v, want the original entry untouched", stored, ok)
	}
	updated := publishTestEntry(t, r, "rep-a", "obj-1", "sha-2", 11, impl.VersionVector{Epoch: 5, Revision: 4})
	if updated.Digest != "sha-2" || updated.Size != 11 {
		t.Fatalf("updated entry = %+v, want the dominating republication", updated)
	}
	if entries := r.EntriesOf("rep-a"); len(entries) != 1 || entries[0].Digest != "sha-2" {
		t.Fatalf("EntriesOf = %+v, want one updated entry", entries)
	}
}

func TestAdjudicateRequiresCompleteQuorum(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	registerTestReplica(t, r, "rep-b")
	advanceTestReplica(t, r, "rep-a", 5)
	advanceTestReplica(t, r, "rep-b", 5)
	publishTestEntry(t, r, "rep-a", "obj-1", "sha-1", 10, impl.VersionVector{Epoch: 5, Revision: 1})
	sweep, err := r.OpenSweep(1)
	if err != nil {
		t.Fatalf("OpenSweep failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-a"); err != nil {
		t.Fatalf("CollectReplica(rep-a) failed: %v", err)
	}
	if _, err := r.Adjudicate(sweep.SweepID); !errors.Is(err, impl.ErrQuorumIncomplete) {
		t.Fatalf("adjudication with a missing replica error = %v, want ErrQuorumIncomplete", err)
	}
	stored, ok := r.SweepOf(sweep.SweepID)
	if !ok || stored.State != impl.SweepCollecting || stored.Collected != 1 || stored.Tickets != 0 {
		t.Fatalf("sweep = %+v/%v, want the sweep still collecting", stored, ok)
	}
}

func TestSealedSweepRejectsCollectionAndReopens(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	registerTestReplica(t, r, "rep-b")
	advanceTestReplica(t, r, "rep-a", 5)
	advanceTestReplica(t, r, "rep-b", 5)
	publishTestEntry(t, r, "rep-a", "obj-1", "sha-1", 10, impl.VersionVector{Epoch: 5, Revision: 1})
	publishTestEntry(t, r, "rep-b", "obj-1", "sha-1", 10, impl.VersionVector{Epoch: 5, Revision: 1})
	sweep, err := r.OpenSweep(1)
	if err != nil {
		t.Fatalf("OpenSweep failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-a"); err != nil {
		t.Fatalf("CollectReplica(rep-a) failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-b"); err != nil {
		t.Fatalf("CollectReplica(rep-b) failed: %v", err)
	}
	if _, err := r.Adjudicate(sweep.SweepID); err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-a"); !errors.Is(err, impl.ErrSweepSealed) {
		t.Fatalf("collection after adjudication error = %v, want ErrSweepSealed", err)
	}
	if _, err := r.Adjudicate(sweep.SweepID); !errors.Is(err, impl.ErrSweepSealed) {
		t.Fatalf("second adjudication error = %v, want ErrSweepSealed", err)
	}
	archived, err := r.ArchiveSweep(sweep.SweepID)
	if err != nil {
		t.Fatalf("ArchiveSweep failed: %v", err)
	}
	if archived.State != impl.SweepArchived {
		t.Fatalf("sweep = %+v, want an archived sweep", archived)
	}
	next, err := r.OpenSweep(2)
	if err != nil {
		t.Fatalf("OpenSweep after archive failed: %v", err)
	}
	if next.State != impl.SweepCollecting || next.Epoch != 2 {
		t.Fatalf("next sweep = %+v, want a new collecting sweep at epoch 2", next)
	}
}

func TestRetiredReplicaRejectsWatermarkAndPublish(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	retired, err := r.RetireReplica("rep-a")
	if err != nil {
		t.Fatalf("RetireReplica failed: %v", err)
	}
	if !retired.Retired {
		t.Fatalf("replica = %+v, want the retired flag", retired)
	}
	if _, err := r.AdvanceWatermark("rep-a", 3); !errors.Is(err, impl.ErrReplicaRetired) {
		t.Fatalf("watermark advance on a retired replica error = %v, want ErrReplicaRetired", err)
	}
	if _, err := r.PublishEntry("rep-a", "obj-1", "sha-1", 10, impl.VersionVector{Epoch: 9, Revision: 9}); !errors.Is(err, impl.ErrReplicaRetired) {
		t.Fatalf("publish on a retired replica error = %v, want ErrReplicaRetired", err)
	}
}

func TestReplicaCapEnforced(t *testing.T) {
	limits := testReconcileLimits()
	limits.MaxReplicas = 2
	r := impl.NewReplicaManifestReconciler(limits)
	registerTestReplica(t, r, "rep-a")
	registerTestReplica(t, r, "rep-b")
	if _, err := r.RegisterReplica("rep-c", "region-rep-c"); !errors.Is(err, impl.ErrReplicaCap) {
		t.Fatalf("registration over replica capacity error = %v, want ErrReplicaCap", err)
	}
	if stats := r.Stats(); stats.Replicas != 2 {
		t.Fatalf("Stats() = %+v, want two replicas after the rejected registration", stats)
	}
}

func TestTicketCapKeepsAdjudicationAtomic(t *testing.T) {
	limits := testReconcileLimits()
	limits.MaxTickets = 1
	r := impl.NewReplicaManifestReconciler(limits)
	registerTestReplica(t, r, "rep-a")
	registerTestReplica(t, r, "rep-b")
	advanceTestReplica(t, r, "rep-a", 5)
	advanceTestReplica(t, r, "rep-b", 5)
	publishTestEntry(t, r, "rep-a", "obj-conf-1", "sha-1a", 10, impl.VersionVector{Epoch: 5, Revision: 4})
	publishTestEntry(t, r, "rep-b", "obj-conf-1", "sha-1b", 10, impl.VersionVector{Epoch: 4, Revision: 5})
	publishTestEntry(t, r, "rep-a", "obj-conf-2", "sha-2a", 20, impl.VersionVector{Epoch: 5, Revision: 6})
	publishTestEntry(t, r, "rep-b", "obj-conf-2", "sha-2b", 20, impl.VersionVector{Epoch: 4, Revision: 7})
	sweep, err := r.OpenSweep(1)
	if err != nil {
		t.Fatalf("OpenSweep failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-a"); err != nil {
		t.Fatalf("CollectReplica(rep-a) failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-b"); err != nil {
		t.Fatalf("CollectReplica(rep-b) failed: %v", err)
	}
	if _, err := r.Adjudicate(sweep.SweepID); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("adjudication over ticket capacity error = %v, want ErrTicketCap", err)
	}
	stored, ok := r.SweepOf(sweep.SweepID)
	if !ok || stored.State != impl.SweepQuorum || stored.Tickets != 0 || stored.Conflicts != 0 {
		t.Fatalf("sweep = %+v/%v, want the sweep untouched at quorum", stored, ok)
	}
	if tickets := r.TicketsOf(sweep.SweepID); len(tickets) != 0 {
		t.Fatalf("TicketsOf = %+v, want no tickets after the rejected adjudication", tickets)
	}
}

func TestCompareBudgetKeepsAdjudicationAtomic(t *testing.T) {
	limits := testReconcileLimits()
	limits.MaxCompare = 1
	r := impl.NewReplicaManifestReconciler(limits)
	registerTestReplica(t, r, "rep-a")
	registerTestReplica(t, r, "rep-b")
	advanceTestReplica(t, r, "rep-a", 5)
	advanceTestReplica(t, r, "rep-b", 5)
	publishTestEntry(t, r, "rep-a", "obj-conf-1", "sha-1a", 10, impl.VersionVector{Epoch: 5, Revision: 4})
	publishTestEntry(t, r, "rep-b", "obj-conf-1", "sha-1b", 10, impl.VersionVector{Epoch: 4, Revision: 5})
	publishTestEntry(t, r, "rep-a", "obj-conf-2", "sha-2a", 20, impl.VersionVector{Epoch: 5, Revision: 6})
	publishTestEntry(t, r, "rep-b", "obj-conf-2", "sha-2b", 20, impl.VersionVector{Epoch: 4, Revision: 7})
	sweep, err := r.OpenSweep(1)
	if err != nil {
		t.Fatalf("OpenSweep failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-a"); err != nil {
		t.Fatalf("CollectReplica(rep-a) failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-b"); err != nil {
		t.Fatalf("CollectReplica(rep-b) failed: %v", err)
	}
	if _, err := r.Adjudicate(sweep.SweepID); !errors.Is(err, impl.ErrCompareBudget) {
		t.Fatalf("adjudication over comparison budget error = %v, want ErrCompareBudget", err)
	}
	stored, ok := r.SweepOf(sweep.SweepID)
	if !ok || stored.State != impl.SweepQuorum || stored.Tickets != 0 {
		t.Fatalf("sweep = %+v/%v, want the sweep untouched at quorum", stored, ok)
	}
	if stats := r.Stats(); stats.Comparisons != 0 {
		t.Fatalf("Stats() = %+v, want no comparisons kept after the rejected adjudication", stats)
	}
}

func TestExportStateKeepsWatermarksAndTickets(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	registerTestReplica(t, r, "rep-b")
	advanceTestReplica(t, r, "rep-a", 5)
	advanceTestReplica(t, r, "rep-b", 6)
	publishTestEntry(t, r, "rep-a", "obj-conf", "sha-a", 10, impl.VersionVector{Epoch: 5, Revision: 4})
	publishTestEntry(t, r, "rep-b", "obj-conf", "sha-b", 20, impl.VersionVector{Epoch: 6, Revision: 2})
	publishTestEntry(t, r, "rep-b", "obj-sole", "sha-c", 30, impl.VersionVector{Epoch: 6, Revision: 1})
	sweep, err := r.OpenSweep(1)
	if err != nil {
		t.Fatalf("OpenSweep failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-a"); err != nil {
		t.Fatalf("CollectReplica(rep-a) failed: %v", err)
	}
	if _, err := r.CollectReplica(sweep.SweepID, "rep-b"); err != nil {
		t.Fatalf("CollectReplica(rep-b) failed: %v", err)
	}
	if _, err := r.Adjudicate(sweep.SweepID); err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	tickets := r.TicketsOf(sweep.SweepID)
	if len(tickets) == 0 {
		t.Fatal("TicketsOf is empty, want the conflict and missing tickets")
	}
	dispatched, err := r.DispatchTicket(tickets[0].TicketID)
	if err != nil {
		t.Fatalf("DispatchTicket failed: %v", err)
	}
	if dispatched.State != impl.TicketDispatched {
		t.Fatalf("ticket = %+v, want the dispatched state", dispatched)
	}
	data, err := r.ExportState()
	if err != nil {
		t.Fatalf("ExportState failed: %v", err)
	}
	restored := impl.NewReplicaManifestReconciler(testReconcileLimits())
	if err := restored.LoadState(data); err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}
	replica, ok := restored.ReplicaOf("rep-a")
	if !ok || replica.Watermark != 5 || replica.Generation != 2 {
		t.Fatalf("restored replica = %+v/%v, want watermark 5 at generation 2", replica, ok)
	}
	storedSweep, ok := restored.SweepOf(sweep.SweepID)
	if !ok || storedSweep.State != impl.SweepAdjudicated || storedSweep.Objects != 2 || storedSweep.Tickets != len(tickets) {
		t.Fatalf("restored sweep = %+v/%v, want the adjudicated sweep", storedSweep, ok)
	}
	storedTicket, ok := restored.RepairTicketOf(tickets[0].TicketID)
	if !ok || storedTicket.State != impl.TicketDispatched || storedTicket.Sequence != tickets[0].Sequence {
		t.Fatalf("restored ticket = %+v/%v, want the dispatched ticket with its sequence", storedTicket, ok)
	}
	if stats := restored.Stats(); stats.Replicas != 2 || stats.Entries != 3 || stats.Tickets != len(tickets) {
		t.Fatalf("restored Stats() = %+v, want two replicas, three entries and %d tickets", stats, len(tickets))
	}
}

func TestLoadStateRejectsMalformedPayloadAtomically(t *testing.T) {
	r := impl.NewReplicaManifestReconciler(testReconcileLimits())
	registerTestReplica(t, r, "rep-a")
	advanceTestReplica(t, r, "rep-a", 4)
	publishTestEntry(t, r, "rep-a", "obj-1", "sha-1", 10, impl.VersionVector{Epoch: 4, Revision: 1})
	data, err := r.ExportState()
	if err != nil {
		t.Fatalf("ExportState failed: %v", err)
	}
	if err := r.LoadState(nil); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("nil state error = %v, want ErrBadState", err)
	}
	if err := r.LoadState(data[:len(data)/2]); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("truncated state error = %v, want ErrBadState", err)
	}
	if err := r.LoadState([]byte("{not-a-state")); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("bad state error = %v, want ErrBadState", err)
	}
	if stats := r.Stats(); stats.Replicas != 1 || stats.Entries != 1 {
		t.Fatalf("Stats() = %+v, want the state untouched by malformed loads", stats)
	}
}

func TestConcurrentDistinctReplicasPublishAll(t *testing.T) {
	limits := testReconcileLimits()
	limits.MaxReplicas = 8
	limits.MaxEntries = 8
	r := impl.NewReplicaManifestReconciler(limits)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			replicaID := fmt.Sprintf("rep-%02d", i)
			objectID := fmt.Sprintf("obj-%02d", i)
			if _, err := r.RegisterReplica(replicaID, "region-"+replicaID); err != nil {
				errs[i] = err
				return
			}
			if _, err := r.AdvanceWatermark(replicaID, 1); err != nil {
				errs[i] = err
				return
			}
			_, errs[i] = r.PublishEntry(replicaID, objectID, fmt.Sprintf("sha-%02d", i), int64(10+i), impl.VersionVector{Epoch: 1})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}
	if stats := r.Stats(); stats.Replicas != workers || stats.Entries != workers {
		t.Fatalf("Stats() = %+v, want %d replicas and %d entries", stats, workers, workers)
	}
	for i := 0; i < workers; i++ {
		entries := r.EntriesOf(fmt.Sprintf("rep-%02d", i))
		if len(entries) != 1 || entries[0].ObjectID != fmt.Sprintf("obj-%02d", i) {
			t.Fatalf("EntriesOf(rep-%02d) = %+v, want one published entry", i, entries)
		}
	}
}

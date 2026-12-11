package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-constant-buffer-ring"
)

func testArenaLimits() impl.ArenaLimits {
	return impl.ArenaLimits{
		MaxBatchBytes:     2048,
		MaxTickets:        8,
		MaxArenaBytes:     16384,
		MaxScanPerReserve: 16,
	}
}

func mustRotate(t *testing.T, a *impl.UniformArena, batch uint64) int {
	t.Helper()
	reclaimed, err := a.Rotate(batch)
	if err != nil {
		t.Fatalf("Rotate(%d) failed: %v", batch, err)
	}
	return reclaimed
}

func mustReserve(t *testing.T, a *impl.UniformArena, size int) impl.Ticket {
	t.Helper()
	ticket, err := a.Reserve(size)
	if err != nil {
		t.Fatalf("Reserve(%d) failed: %v", size, err)
	}
	return ticket
}

func mustPublish(t *testing.T, a *impl.UniformArena, id uint64, bytes int) impl.Record {
	t.Helper()
	record, err := a.Publish(id, bytes)
	if err != nil {
		t.Fatalf("Publish(%d, %d) failed: %v", id, bytes, err)
	}
	return record
}

func TestRebindAdoptsLimits(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	if got := a.Limits(); got != testArenaLimits() {
		t.Fatalf("Limits() = %+v, want %+v", got, testArenaLimits())
	}
	if headroom := a.Headroom(); headroom != 16384 {
		t.Fatalf("Headroom() = %d, want 16384", headroom)
	}
	want := impl.ArenaLimits{
		MaxBatchBytes:     4096,
		MaxTickets:        16,
		MaxArenaBytes:     32768,
		MaxScanPerReserve: 32,
	}
	if err := a.Rebind(want); err != nil {
		t.Fatalf("Rebind failed: %v", err)
	}
	if got := a.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if headroom := a.Headroom(); headroom != 32768 {
		t.Fatalf("Headroom() = %d, want 32768", headroom)
	}
	if counters := a.Counters(); counters.Tickets != 0 || counters.Opens != 0 {
		t.Fatalf("Counters() = %+v, want a fresh arena", counters)
	}
}

func TestRotateOpensFrontier(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	if reclaimed := mustRotate(t, a, 100); reclaimed != 0 {
		t.Fatalf("Rotate(100) reclaimed %d batches, want 0", reclaimed)
	}
	if got := a.Frontier(); got != 100 {
		t.Fatalf("Frontier() = %d, want 100", got)
	}
	view, ok := a.BatchInfo(100)
	if !ok {
		t.Fatal("BatchInfo(100) reported a missing batch")
	}
	if view.State != impl.BatchOpen || view.Tickets != 0 || view.Bytes != 0 || view.Pins != 0 {
		t.Fatalf("BatchInfo(100) = %+v, want an empty open batch", view)
	}
	batches := a.ListBatches()
	if len(batches) != 1 || batches[0].Batch != 100 {
		t.Fatalf("ListBatches() = %+v, want only batch 100", batches)
	}
	if counters := a.Counters(); counters.Opens != 1 {
		t.Fatalf("Counters() = %+v, want one open", counters)
	}
}

func TestReserveReportsOffsets(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	first := mustReserve(t, a, 256)
	if first.ID == 0 || first.Batch != 1 || first.Offset != 0 || first.Reserved != 256 || first.Bytes != 0 || first.State != impl.TicketReserved {
		t.Fatalf("first Reserve = %+v, want the 256-byte reservation at offset 0", first)
	}
	second := mustReserve(t, a, 128)
	if second.Offset != 256 || second.Reserved != 128 {
		t.Fatalf("second Reserve = %+v, want 128 bytes at offset 256", second)
	}
	tickets, bytes := a.BatchUsage(1)
	if tickets != 2 || bytes != 384 {
		t.Fatalf("BatchUsage(1) = %d/%d, want 2/384", tickets, bytes)
	}
	if held := a.InUseBytes(); held != 384 {
		t.Fatalf("InUseBytes() = %d, want 384", held)
	}
	if headroom := a.Headroom(); headroom != 16000 {
		t.Fatalf("Headroom() = %d, want 16000", headroom)
	}
	counters := a.Counters()
	if counters.Reserves != 2 || counters.Tickets != 2 {
		t.Fatalf("Counters() = %+v, want two reservations", counters)
	}
}

func TestPublishRecordsPayload(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	ticket := mustReserve(t, a, 256)
	record := mustPublish(t, a, ticket.ID, 200)
	if record.TicketID != ticket.ID || record.Batch != 1 || record.Offset != 0 || record.Bytes != 200 {
		t.Fatalf("Publish = %+v, want ticket %d with 200 bytes at offset 0", record, ticket.ID)
	}
	stored, ok := a.TicketInfo(ticket.ID)
	if !ok || stored.State != impl.TicketPublished || stored.Bytes != 200 || stored.Reserved != 256 {
		t.Fatalf("TicketInfo = %+v/%v, want the published ticket", stored, ok)
	}
	records := a.ListRecords(1)
	if len(records) != 1 || records[0] != record {
		t.Fatalf("ListRecords(1) = %+v, want the published record", records)
	}
	if counters := a.Counters(); counters.Publishes != 1 {
		t.Fatalf("Counters() = %+v, want one publish", counters)
	}
}

func TestSealBatchSealsRecords(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	first := mustReserve(t, a, 128)
	mustPublish(t, a, first.ID, 128)
	second := mustReserve(t, a, 64)
	mustPublish(t, a, second.ID, 32)
	sealed, err := a.SealBatch(1)
	if err != nil {
		t.Fatalf("SealBatch failed: %v", err)
	}
	if sealed != 2 {
		t.Fatalf("SealBatch = %d, want 2", sealed)
	}
	view, ok := a.BatchInfo(1)
	if !ok || view.State != impl.BatchSealed || view.Tickets != 2 || view.Bytes != 192 {
		t.Fatalf("BatchInfo(1) = %+v/%v, want the sealed batch", view, ok)
	}
	for _, id := range []uint64{first.ID, second.ID} {
		ticket, ok := a.TicketInfo(id)
		if !ok || ticket.State != impl.TicketSealed {
			t.Fatalf("TicketInfo(%d) = %+v/%v, want sealed", id, ticket, ok)
		}
	}
	records := a.ListRecords(1)
	if len(records) != 2 || records[0].Offset != 0 || records[1].Offset != 128 {
		t.Fatalf("ListRecords(1) = %+v, want two records in offset order", records)
	}
	if counters := a.Counters(); counters.Seals != 1 {
		t.Fatalf("Counters() = %+v, want one seal", counters)
	}
}

func TestRotateReclaimsSealedBatch(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	ticket := mustReserve(t, a, 512)
	mustPublish(t, a, ticket.ID, 512)
	if _, err := a.SealBatch(1); err != nil {
		t.Fatalf("SealBatch(1) failed: %v", err)
	}
	reclaimed := mustRotate(t, a, 2)
	if reclaimed != 1 {
		t.Fatalf("Rotate(2) reclaimed %d batches, want 1", reclaimed)
	}
	if _, ok := a.BatchInfo(1); ok {
		t.Fatal("batch 1 survived the rotation")
	}
	if held := a.InUseBytes(); held != 0 {
		t.Fatalf("InUseBytes() = %d, want 0", held)
	}
	if headroom := a.Headroom(); headroom != 16384 {
		t.Fatalf("Headroom() = %d, want 16384", headroom)
	}
	if view, ok := a.BatchInfo(2); !ok || view.State != impl.BatchOpen {
		t.Fatalf("BatchInfo(2) = %+v/%v, want an open batch", view, ok)
	}
	if counters := a.Counters(); counters.Reclaims != 1 {
		t.Fatalf("Counters() = %+v, want one reclaim", counters)
	}
}

func TestPinRetainsBatchUntilUnpinned(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	ticket := mustReserve(t, a, 128)
	mustPublish(t, a, ticket.ID, 128)
	if _, err := a.SealBatch(1); err != nil {
		t.Fatalf("SealBatch(1) failed: %v", err)
	}
	token, err := a.Pin(1)
	if err != nil {
		t.Fatalf("Pin(1) failed: %v", err)
	}
	if token.Batch != 1 || token.Token == 0 {
		t.Fatalf("Pin(1) = %+v, want a live token for batch 1", token)
	}
	if pins := a.Pins(); pins != 1 {
		t.Fatalf("Pins() = %d, want 1", pins)
	}
	if view, ok := a.BatchInfo(1); !ok || view.Pins != 1 || view.Bytes != 128 {
		t.Fatalf("BatchInfo(1) = %+v/%v, want the pinned batch", view, ok)
	}
	if reclaimed := mustRotate(t, a, 2); reclaimed != 0 {
		t.Fatalf("Rotate(2) reclaimed %d batches, want 0 while pinned", reclaimed)
	}
	if held := a.InUseBytes(); held != 128 {
		t.Fatalf("InUseBytes() = %d, want the pinned 128 bytes", held)
	}
	if err := a.Unpin(token); err != nil {
		t.Fatalf("Unpin failed: %v", err)
	}
	if pins := a.Pins(); pins != 0 {
		t.Fatalf("Pins() = %d, want 0 after unpin", pins)
	}
	if _, err := a.SealBatch(2); err != nil {
		t.Fatalf("SealBatch(2) failed: %v", err)
	}
	reclaimed := mustRotate(t, a, 3)
	if reclaimed != 2 {
		t.Fatalf("Rotate(3) reclaimed %d batches, want 2", reclaimed)
	}
	if _, ok := a.BatchInfo(1); ok {
		t.Fatal("batch 1 survived the second rotation")
	}
	if held := a.InUseBytes(); held != 0 {
		t.Fatalf("InUseBytes() = %d, want 0", held)
	}
	counters := a.Counters()
	if counters.Pins != 1 || counters.Unpins != 1 || counters.Reclaims != 2 {
		t.Fatalf("Counters() = %+v, want one pin, one unpin and two reclaims", counters)
	}
}

func TestUnpinRejectsUnknownToken(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	if err := a.Unpin(impl.PinToken{Batch: 1, Token: 99}); !errors.Is(err, impl.ErrPinMissing) {
		t.Fatalf("Unpin of an unknown token = %v, want ErrPinMissing", err)
	}
	first, err := a.Pin(1)
	if err != nil {
		t.Fatalf("Pin(1) failed: %v", err)
	}
	second, err := a.Pin(1)
	if err != nil {
		t.Fatalf("second Pin(1) failed: %v", err)
	}
	if first.Token == second.Token {
		t.Fatalf("Pin tokens collided: %+v and %+v", first, second)
	}
	if err := a.Unpin(first); err != nil {
		t.Fatalf("Unpin(first) failed: %v", err)
	}
	if err := a.Unpin(first); !errors.Is(err, impl.ErrPinMissing) {
		t.Fatalf("second Unpin of a released token = %v, want ErrPinMissing", err)
	}
	if pins := a.Pins(); pins != 1 {
		t.Fatalf("Pins() = %d, want 1", pins)
	}
}

func TestReserveRejectsBudgetAndSize(t *testing.T) {
	limits := impl.ArenaLimits{
		MaxBatchBytes:     1024,
		MaxTickets:        8,
		MaxArenaBytes:     1024,
		MaxScanPerReserve: 16,
	}
	a := impl.NewUniformArena(limits)
	mustRotate(t, a, 1)
	mustReserve(t, a, 1000)
	if _, err := a.Reserve(100); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Reserve over the arena budget = %v, want ErrBudgetExceeded", err)
	}
	if _, err := a.Reserve(2000); !errors.Is(err, impl.ErrPayloadOverrun) {
		t.Fatalf("Reserve over the batch limit = %v, want ErrPayloadOverrun", err)
	}
	if _, err := a.Reserve(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Reserve(0) = %v, want ErrInvalidArgument", err)
	}
	if held := a.InUseBytes(); held != 1000 {
		t.Fatalf("InUseBytes() = %d, want 1000", held)
	}
	if counters := a.Counters(); counters.Rejected != 3 {
		t.Fatalf("Counters() = %+v, want three rejections", counters)
	}
}

func TestReserveRejectsStaleBatch(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 10)
	if _, err := a.Rotate(20); !errors.Is(err, impl.ErrBatchNotSealed) {
		t.Fatalf("Rotate before sealing = %v, want ErrBatchNotSealed", err)
	}
	if _, err := a.SealBatch(10); err != nil {
		t.Fatalf("SealBatch(10) failed: %v", err)
	}
	mustRotate(t, a, 20)
	if _, err := a.ReserveIn(10, 64); !errors.Is(err, impl.ErrBatchStale) {
		t.Fatalf("ReserveIn on a reclaimed batch = %v, want ErrBatchStale", err)
	}
	if _, err := a.ReserveIn(99, 64); !errors.Is(err, impl.ErrBatchMissing) {
		t.Fatalf("ReserveIn on an unseen batch = %v, want ErrBatchMissing", err)
	}
	if _, err := a.Rotate(5); !errors.Is(err, impl.ErrBatchStale) {
		t.Fatalf("Rotate backwards = %v, want ErrBatchStale", err)
	}
	if got := a.Frontier(); got != 20 {
		t.Fatalf("Frontier() = %d, want 20", got)
	}
	if held := a.InUseBytes(); held != 0 {
		t.Fatalf("InUseBytes() = %d, want 0", held)
	}
	if _, err := a.ReserveIn(20, 64); err != nil {
		t.Fatalf("ReserveIn on the open batch failed: %v", err)
	}
}

func TestReserveRejectsTicketQuota(t *testing.T) {
	limits := testArenaLimits()
	limits.MaxTickets = 2
	a := impl.NewUniformArena(limits)
	mustRotate(t, a, 1)
	mustReserve(t, a, 64)
	mustReserve(t, a, 64)
	if _, err := a.Reserve(64); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("Reserve over the ticket quota = %v, want ErrTicketCap", err)
	}
	tickets, bytes := a.BatchUsage(1)
	if tickets != 2 || bytes != 128 {
		t.Fatalf("BatchUsage(1) = %d/%d, want 2/128", tickets, bytes)
	}
	if counters := a.Counters(); counters.Rejected != 1 || counters.Tickets != 2 {
		t.Fatalf("Counters() = %+v, want one rejection and two tickets", counters)
	}
}

func TestSealRejectsPendingTicket(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	first := mustReserve(t, a, 128)
	second := mustReserve(t, a, 128)
	mustPublish(t, a, first.ID, 128)
	if _, err := a.SealBatch(1); !errors.Is(err, impl.ErrTicketPending) {
		t.Fatalf("SealBatch with a pending ticket = %v, want ErrTicketPending", err)
	}
	if view, ok := a.BatchInfo(1); !ok || view.State != impl.BatchOpen {
		t.Fatalf("BatchInfo(1) = %+v/%v, want the batch to stay open", view, ok)
	}
	if ticket, ok := a.TicketInfo(second.ID); !ok || ticket.State != impl.TicketReserved || ticket.Bytes != 0 {
		t.Fatalf("TicketInfo(second) = %+v/%v, want the untouched reservation", ticket, ok)
	}
	mustPublish(t, a, second.ID, 96)
	sealed, err := a.SealBatch(1)
	if err != nil {
		t.Fatalf("SealBatch after publishing failed: %v", err)
	}
	if sealed != 2 {
		t.Fatalf("SealBatch = %d, want 2", sealed)
	}
	if counters := a.Counters(); counters.Seals != 1 {
		t.Fatalf("Counters() = %+v, want exactly one successful seal", counters)
	}
}

func TestPublishRejectsBadTicket(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	ticket := mustReserve(t, a, 128)
	if _, err := a.Publish(999, 8); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Publish of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := a.Publish(ticket.ID, 129); !errors.Is(err, impl.ErrPayloadOverrun) {
		t.Fatalf("Publish over the reservation = %v, want ErrPayloadOverrun", err)
	}
	if _, err := a.Publish(ticket.ID, -1); !errors.Is(err, impl.ErrPayloadOverrun) {
		t.Fatalf("Publish with a negative size = %v, want ErrPayloadOverrun", err)
	}
	stored, ok := a.TicketInfo(ticket.ID)
	if !ok || stored.State != impl.TicketReserved || stored.Bytes != 0 {
		t.Fatalf("TicketInfo = %+v/%v, want the untouched reservation", stored, ok)
	}
	mustPublish(t, a, ticket.ID, 128)
	if _, err := a.Publish(ticket.ID, 8); !errors.Is(err, impl.ErrTicketPublished) {
		t.Fatalf("second Publish = %v, want ErrTicketPublished", err)
	}
	if err := a.Drop(ticket.ID); !errors.Is(err, impl.ErrTicketPublished) {
		t.Fatalf("Drop after publishing = %v, want ErrTicketPublished", err)
	}
	if records := a.ListRecords(1); len(records) != 1 {
		t.Fatalf("ListRecords(1) = %+v, want one record", records)
	}
	if counters := a.Counters(); counters.Publishes != 1 || counters.Rejected != 5 {
		t.Fatalf("Counters() = %+v, want one publish and five rejections", counters)
	}
}

func TestRebindRejectsShrinkBelowUse(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	mustReserve(t, a, 512)
	small := testArenaLimits()
	small.MaxArenaBytes = 256
	if err := a.Rebind(small); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Rebind below the in-use bytes = %v, want ErrBudgetExceeded", err)
	}
	if got := a.Limits().MaxArenaBytes; got != 16384 {
		t.Fatalf("Limits().MaxArenaBytes = %d, want 16384", got)
	}
	grown := testArenaLimits()
	grown.MaxArenaBytes = 4096
	if err := a.Rebind(grown); err != nil {
		t.Fatalf("Rebind with a larger budget failed: %v", err)
	}
	if headroom := a.Headroom(); headroom != 3584 {
		t.Fatalf("Headroom() = %d, want 3584", headroom)
	}
	broken := testArenaLimits()
	broken.MaxBatchBytes = 0
	if err := a.Rebind(broken); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("Rebind with empty limits = %v, want ErrInvalidLimits", err)
	}
	if got := a.Limits().MaxBatchBytes; got != 2048 {
		t.Fatalf("Limits().MaxBatchBytes = %d, want 2048", got)
	}
}

func TestDropReleasesReservation(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	ticket := mustReserve(t, a, 256)
	mustReserve(t, a, 128)
	if err := a.Drop(ticket.ID); err != nil {
		t.Fatalf("Drop failed: %v", err)
	}
	if _, ok := a.TicketInfo(ticket.ID); ok {
		t.Fatal("dropped ticket is still reported")
	}
	tickets, bytes := a.BatchUsage(1)
	if tickets != 1 || bytes != 128 {
		t.Fatalf("BatchUsage(1) = %d/%d, want 1/128", tickets, bytes)
	}
	if held := a.InUseBytes(); held != 128 {
		t.Fatalf("InUseBytes() = %d, want 128", held)
	}
	if err := a.Drop(ticket.ID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("second Drop = %v, want ErrTicketMissing", err)
	}
	if _, err := a.Publish(ticket.ID, 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Publish after Drop = %v, want ErrTicketMissing", err)
	}
	next := mustReserve(t, a, 128)
	if next.Offset != 384 || next.Reserved != 128 {
		t.Fatalf("Reserve after Drop = %+v, want 128 bytes at offset 384", next)
	}
	if counters := a.Counters(); counters.Drops != 1 {
		t.Fatalf("Counters() = %+v, want one drop", counters)
	}
}

func TestExportAndLoadLedgerRoundTrip(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	first := mustReserve(t, a, 128)
	mustPublish(t, a, first.ID, 128)
	if _, err := a.SealBatch(1); err != nil {
		t.Fatalf("SealBatch(1) failed: %v", err)
	}
	token, err := a.Pin(1)
	if err != nil {
		t.Fatalf("Pin(1) failed: %v", err)
	}
	mustRotate(t, a, 2)
	second := mustReserve(t, a, 64)
	mustPublish(t, a, second.ID, 64)
	data, err := a.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty ledger")
	}
	loaded := impl.NewUniformArena(testArenaLimits())
	if err := loaded.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if got := loaded.Frontier(); got != 2 {
		t.Fatalf("Frontier() after load = %d, want 2", got)
	}
	view, ok := loaded.BatchInfo(1)
	if !ok || view.State != impl.BatchSealed || view.Bytes != 128 || view.Pins != 1 {
		t.Fatalf("BatchInfo(1) after load = %+v/%v, want the pinned sealed batch", view, ok)
	}
	tickets, bytes := loaded.BatchUsage(2)
	if tickets != 1 || bytes != 64 {
		t.Fatalf("BatchUsage(2) after load = %d/%d, want 1/64", tickets, bytes)
	}
	records := loaded.ListRecords(1)
	if len(records) != 1 || records[0].Bytes != 128 {
		t.Fatalf("ListRecords(1) after load = %+v, want the 128-byte record", records)
	}
	if pins := loaded.Pins(); pins != 1 {
		t.Fatalf("Pins() after load = %d, want 1", pins)
	}
	next, err := loaded.Reserve(64)
	if err != nil {
		t.Fatalf("Reserve after load failed: %v", err)
	}
	if next.ID != 3 || next.Batch != 2 || next.Offset != 64 {
		t.Fatalf("Reserve after load = %+v, want ticket 3 at offset 64 of batch 2", next)
	}
	if headroom := loaded.Headroom(); headroom != 16384-256 {
		t.Fatalf("Headroom() after load = %d, want %d", headroom, 16384-256)
	}
	if err := loaded.Unpin(impl.PinToken{Batch: 1, Token: token.Token}); err != nil {
		t.Fatalf("Unpin of the loaded token failed: %v", err)
	}
	if pins := loaded.Pins(); pins != 0 {
		t.Fatalf("Pins() after unpin = %d, want 0", pins)
	}
	if counters := loaded.Counters(); counters.Tickets != 2 {
		t.Fatalf("Counters() after load = %+v, want two live tickets", counters)
	}
}

func TestLoadLedgerRejectsMalformedPayload(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	mustReserve(t, a, 128)
	data, err := a.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	bad := [][]byte{nil, {}, []byte("{"), data[:len(data)/2]}
	for index, payload := range bad {
		if err := a.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(payload %d) = %v, want ErrBadLedger", index, err)
		}
	}
	if got := a.Frontier(); got != 1 {
		t.Fatalf("Frontier() after bad loads = %d, want 1", got)
	}
	tickets, bytes := a.BatchUsage(1)
	if tickets != 1 || bytes != 128 {
		t.Fatalf("BatchUsage(1) after bad loads = %d/%d, want 1/128", tickets, bytes)
	}
	if counters := a.Counters(); counters.Tickets != 1 {
		t.Fatalf("Counters() = %+v, want one live ticket", counters)
	}
}

func TestConcurrentReservesOnOneBatch(t *testing.T) {
	a := impl.NewUniformArena(testArenaLimits())
	mustRotate(t, a, 1)
	const workers = 8
	tickets := make([]impl.Ticket, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			tickets[index], errs[index] = a.Reserve(64)
		}(i)
	}
	wg.Wait()
	offsets := make(map[int64]bool, workers)
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("Reserve %d failed: %v", i, errs[i])
		}
		if tickets[i].Batch != 1 || tickets[i].Reserved != 64 {
			t.Fatalf("ticket %d = %+v, want 64 bytes in batch 1", i, tickets[i])
		}
		if offsets[tickets[i].Offset] {
			t.Fatalf("offset %d was handed out twice", tickets[i].Offset)
		}
		offsets[tickets[i].Offset] = true
	}
	if len(offsets) != workers {
		t.Fatalf("got %d distinct offsets, want %d", len(offsets), workers)
	}
	if held := a.InUseBytes(); held != workers*64 {
		t.Fatalf("InUseBytes() = %d, want %d", held, workers*64)
	}
	count, bytes := a.BatchUsage(1)
	if count != workers || bytes != workers*64 {
		t.Fatalf("BatchUsage(1) = %d/%d, want %d/%d", count, bytes, workers, workers*64)
	}
	if counters := a.Counters(); counters.Reserves != workers {
		t.Fatalf("Counters() = %+v, want %d reservations", counters, workers)
	}
}

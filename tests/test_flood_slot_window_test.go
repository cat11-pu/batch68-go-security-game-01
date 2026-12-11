package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-infra-ospf-lsa-flood-window"
)

func TestDiscoverRejectsDuplicateNeighbor(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	discoverTestNeighbor(t, d, "spf-11", "eth0", 100)
	if _, err := d.Discover("spf-11", "eth1", 200); !errors.Is(err, impl.ErrNeighborExists) {
		t.Fatalf("duplicate discovery error = %v, want ErrNeighborExists", err)
	}
	if _, err := d.Discover("", "eth0", 200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty neighbor identifier error = %v, want ErrInvalidArgument", err)
	}
	if _, err := d.Discover("spf-12", "", 200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty interface identifier error = %v, want ErrInvalidArgument", err)
	}
	if count := d.NeighborCount(); count != 1 {
		t.Fatalf("NeighborCount() = %d, want 1", count)
	}
}

func TestExchangeRejectsStaleSequence(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	discoverTestNeighbor(t, d, "spf-13", "eth0", 100)
	if _, err := d.Exchange("spf-13", 3, []string{"lsa-a"}, 200); err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	if _, err := d.Exchange("spf-13", 3, []string{"lsa-b"}, 250); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("repeated sequence error = %v, want ErrStaleSequence", err)
	}
	if _, err := d.Exchange("spf-13", 2, []string{"lsa-b"}, 250); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("older sequence error = %v, want ErrStaleSequence", err)
	}
	if view, ok := d.NeighborOf("spf-13"); !ok || view.Exchanged != 3 {
		t.Fatalf("NeighborOf = %+v/%v, want the sequence untouched at 3", view, ok)
	}
	if _, err := d.Exchange("spf-ghost", 1, nil, 250); !errors.Is(err, impl.ErrNeighborNotFound) {
		t.Fatalf("exchange with an unknown neighbor error = %v, want ErrNeighborNotFound", err)
	}
}

func TestAcknowledgeRejectsUnknownSlot(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	fullTestNeighbor(t, d, "spf-14", 1)
	queueTestSlot(t, d, "spf-14", "lsa-a", 5, 400)
	if _, err := d.SendWindow(500, 1); err != nil {
		t.Fatalf("SendWindow failed: %v", err)
	}
	if _, err := d.Acknowledge("spf-14", "lsa-b", 5); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("acknowledgement of an unknown slot error = %v, want ErrSlotNotFound", err)
	}
	if _, err := d.Acknowledge("spf-14", "lsa-a", 4); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("acknowledgement with an old sequence error = %v, want ErrStaleSequence", err)
	}
	queueTestSlot(t, d, "spf-14", "lsa-c", 6, 400)
	if _, err := d.Acknowledge("spf-14", "lsa-c", 6); !errors.Is(err, impl.ErrSlotNotInFlight) {
		t.Fatalf("acknowledgement of a queued slot error = %v, want ErrSlotNotInFlight", err)
	}
	if _, err := d.Acknowledge("spf-ghost", "lsa-a", 5); !errors.Is(err, impl.ErrNeighborNotFound) {
		t.Fatalf("acknowledgement from an unknown neighbor error = %v, want ErrNeighborNotFound", err)
	}
	if pending := d.PendingAcks("spf-14"); pending != 1 {
		t.Fatalf("PendingAcks = %d, want the rejected acknowledgements to leave one in flight", pending)
	}
	if stored, ok := d.SlotOf("lsa-a"); !ok || stored.State != impl.SlotInFlight {
		t.Fatalf("SlotOf = %+v/%v, want the slot still in flight", stored, ok)
	}
}

func TestSendWindowRejectsInvalidBudget(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	fullTestNeighbor(t, d, "spf-15", 1)
	queueTestSlot(t, d, "spf-15", "lsa-a", 2, 400)
	for _, budget := range []int{0, -1, 5} {
		if _, err := d.SendWindow(500, budget); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("SendWindow budget %d error = %v, want ErrInvalidArgument", budget, err)
		}
	}
	if stored, ok := d.SlotOf("lsa-a"); !ok || stored.State != impl.SlotQueued {
		t.Fatalf("SlotOf = %+v/%v, want the slot still queued", stored, ok)
	}
	if stats := d.Stats(); stats.Sent != 0 || stats.InFlight != 0 {
		t.Fatalf("Stats() = %+v, want no dispatch after rejected budgets", stats)
	}
}

func TestSlotQuotaEnforced(t *testing.T) {
	cfg := testFloodLimits()
	cfg.MaxSlots = 2
	d := impl.NewFloodWindowTable(cfg)
	fullTestNeighbor(t, d, "spf-16", 1)
	queueTestSlot(t, d, "spf-16", "lsa-a", 2, 400)
	queueTestSlot(t, d, "spf-16", "lsa-b", 3, 400)
	if _, err := d.QueueUpdate("spf-16", "lsa-c", 4, 400); !errors.Is(err, impl.ErrSlotCap) {
		t.Fatalf("slot over capacity error = %v, want ErrSlotCap", err)
	}
	if stats := d.Stats(); stats.Slots != 2 {
		t.Fatalf("Stats() = %+v, want two slots after the rejected update", stats)
	}
	if _, ok := d.SlotOf("lsa-c"); ok {
		t.Fatal("SlotOf reports the rejected update")
	}
}

func TestAckQuotaEnforced(t *testing.T) {
	cfg := testFloodLimits()
	cfg.MaxAcks = 2
	d := impl.NewFloodWindowTable(cfg)
	fullTestNeighbor(t, d, "spf-17", 1)
	queueTestSlot(t, d, "spf-17", "lsa-a", 2, 400)
	queueTestSlot(t, d, "spf-17", "lsa-b", 3, 400)
	if _, err := d.QueueUpdate("spf-17", "lsa-c", 4, 400); !errors.Is(err, impl.ErrAckCap) {
		t.Fatalf("update over the acknowledgement quota error = %v, want ErrAckCap", err)
	}
	if stats := d.Stats(); stats.Slots != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two slots and one rejection", stats)
	}
}

func TestExportLoadKeepsAdjacencyAndSlots(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	fullTestNeighbor(t, d, "spf-18", 1)
	queueTestSlot(t, d, "spf-18", "lsa-a", 7, 400)
	queueTestSlot(t, d, "spf-18", "lsa-b", 8, 400)
	if _, err := d.SendWindow(500, 1); err != nil {
		t.Fatalf("SendWindow failed: %v", err)
	}
	data, err := d.ExportAdjacency()
	if err != nil {
		t.Fatalf("ExportAdjacency failed: %v", err)
	}
	loaded := impl.NewFloodWindowTable(testFloodLimits())
	if err := loaded.LoadAdjacency(data); err != nil {
		t.Fatalf("LoadAdjacency failed: %v", err)
	}
	if epoch := loaded.Epoch(); epoch != 1 {
		t.Fatalf("restored Epoch() = %d, want 1", epoch)
	}
	neighbor, ok := loaded.NeighborOf("spf-18")
	if !ok || neighbor.State != impl.NeighborFull || neighbor.Exchanged != 1 {
		t.Fatalf("restored NeighborOf = %+v/%v, want the full adjacency at sequence 1", neighbor, ok)
	}
	if pending := loaded.PendingAcks("spf-18"); pending != 1 {
		t.Fatalf("restored PendingAcks = %d, want 1", pending)
	}
	if slot, ok := loaded.SlotOf("lsa-a"); !ok || slot.State != impl.SlotInFlight {
		t.Fatalf("restored SlotOf(lsa-a) = %+v/%v, want the in-flight slot", slot, ok)
	}
	if slot, ok := loaded.SlotOf("lsa-b"); !ok || slot.State != impl.SlotQueued {
		t.Fatalf("restored SlotOf(lsa-b) = %+v/%v, want the queued slot", slot, ok)
	}
	next, err := loaded.AdvanceEpoch()
	if err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	if next != 2 {
		t.Fatalf("AdvanceEpoch = %d, want 2", next)
	}
	if slot, ok := loaded.SlotOf("lsa-a"); !ok || slot.State != impl.SlotDropped {
		t.Fatalf("SlotOf after the epoch advance = %+v/%v, want the previous epoch slot dropped", slot, ok)
	}
	if pending := loaded.PendingAcks("spf-18"); pending != 0 {
		t.Fatalf("PendingAcks after the epoch advance = %d, want 0", pending)
	}
	if err := loaded.ValidateAdjacency(); err != nil {
		t.Fatalf("ValidateAdjacency failed: %v", err)
	}
}

func TestLoadRejectsMalformedArchive(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	fullTestNeighbor(t, d, "spf-19", 1)
	data, err := d.ExportAdjacency()
	if err != nil {
		t.Fatalf("ExportAdjacency failed: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("{not-an-archive"), []byte("{}"), data[:len(data)/2]} {
		if err := d.LoadAdjacency(payload); !errors.Is(err, impl.ErrBadArchive) {
			t.Fatalf("case %d: malformed archive error = %v, want ErrBadArchive", i, err)
		}
	}
	if count := d.NeighborCount(); count != 1 {
		t.Fatalf("NeighborCount() after malformed archives = %d, want 1", count)
	}
	if view, ok := d.NeighborOf("spf-19"); !ok || view.State != impl.NeighborFull {
		t.Fatalf("NeighborOf = %+v/%v, want the table untouched", view, ok)
	}
}

package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-ospf-lsa-flood-window"
)

func testFloodLimits() impl.FloodLimits {
	return impl.FloodLimits{
		MaxNeighbors:       8,
		MaxSlots:           32,
		MaxAcks:            8,
		MaxWindow:          4,
		MaxKeysPerPacket:   4,
		DeadInterval:       1000,
		RetransmitInterval: 400,
		MaxComparePerSend:  64,
	}
}

func discoverTestNeighbor(t *testing.T, d *impl.FloodWindowTable, neighborID, interfaceID string, now int64) impl.NeighborView {
	t.Helper()
	view, err := d.Discover(neighborID, interfaceID, now)
	if err != nil {
		t.Fatalf("Discover(%q,%q) failed: %v", neighborID, interfaceID, err)
	}
	return view
}

func fullTestNeighbor(t *testing.T, d *impl.FloodWindowTable, neighborID string, sequence uint32) impl.NeighborView {
	t.Helper()
	discoverTestNeighbor(t, d, neighborID, "eth0", 100)
	if _, err := d.Exchange(neighborID, sequence, []string{"lsa-a", "lsa-b"}, 200); err != nil {
		t.Fatalf("Exchange(%q,%d) failed: %v", neighborID, sequence, err)
	}
	view, err := d.CompleteLoading(neighborID, 300)
	if err != nil {
		t.Fatalf("CompleteLoading(%q) failed: %v", neighborID, err)
	}
	return view
}

func queueTestSlot(t *testing.T, d *impl.FloodWindowTable, neighborID, lsaKey string, seq int64, now int64) impl.FloodSlot {
	t.Helper()
	slot, err := d.QueueUpdate(neighborID, lsaKey, seq, now)
	if err != nil {
		t.Fatalf("QueueUpdate(%q,%q,%d) failed: %v", neighborID, lsaKey, seq, err)
	}
	return slot
}

func TestRebindAdoptsFloodLimits(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	next := impl.FloodLimits{
		MaxNeighbors:       12,
		MaxSlots:           48,
		MaxAcks:            10,
		MaxWindow:          6,
		MaxKeysPerPacket:   8,
		DeadInterval:       1500,
		RetransmitInterval: 500,
		MaxComparePerSend:  128,
	}
	if err := d.Rebind(next); err != nil {
		t.Fatalf("Rebind failed: %v", err)
	}
	if got := d.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	if stats := d.Stats(); stats.Neighbors != 0 || stats.Slots != 0 || stats.Sent != 0 {
		t.Fatalf("Stats() = %+v, want an empty table", stats)
	}
}

func TestRebindRejectsInvalidLimits(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	base := testFloodLimits()
	cases := []impl.FloodLimits{
		{MaxNeighbors: 0, MaxSlots: 8, MaxAcks: 2, MaxWindow: 2, MaxKeysPerPacket: 2, DeadInterval: 100, RetransmitInterval: 50, MaxComparePerSend: 8},
		{MaxNeighbors: 2, MaxSlots: 0, MaxAcks: 2, MaxWindow: 2, MaxKeysPerPacket: 2, DeadInterval: 100, RetransmitInterval: 50, MaxComparePerSend: 8},
		{MaxNeighbors: 2, MaxSlots: 8, MaxAcks: 0, MaxWindow: 2, MaxKeysPerPacket: 2, DeadInterval: 100, RetransmitInterval: 50, MaxComparePerSend: 8},
		{MaxNeighbors: 2, MaxSlots: 8, MaxAcks: 2, MaxWindow: 0, MaxKeysPerPacket: 2, DeadInterval: 100, RetransmitInterval: 50, MaxComparePerSend: 8},
		{MaxNeighbors: 2, MaxSlots: 8, MaxAcks: 2, MaxWindow: 2, MaxKeysPerPacket: 0, DeadInterval: 100, RetransmitInterval: 50, MaxComparePerSend: 8},
		{MaxNeighbors: 2, MaxSlots: 8, MaxAcks: 2, MaxWindow: 2, MaxKeysPerPacket: 2, DeadInterval: 0, RetransmitInterval: 50, MaxComparePerSend: 8},
		{MaxNeighbors: 2, MaxSlots: 8, MaxAcks: 2, MaxWindow: 2, MaxKeysPerPacket: 2, DeadInterval: 100, RetransmitInterval: 0, MaxComparePerSend: 8},
		{MaxNeighbors: 2, MaxSlots: 8, MaxAcks: 2, MaxWindow: 2, MaxKeysPerPacket: 2, DeadInterval: 100, RetransmitInterval: 50, MaxComparePerSend: 0},
	}
	for i, cfg := range cases {
		if err := d.Rebind(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Rebind(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := d.Limits(); got != base {
		t.Fatalf("Limits() after rejected bounds = %+v, want %+v", got, base)
	}
}

func TestFreshWindowStartsAtFirstEpoch(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	if epoch := d.Epoch(); epoch != 1 {
		t.Fatalf("Epoch() = %d, want 1 for a fresh table", epoch)
	}
	if count := d.NeighborCount(); count != 0 {
		t.Fatalf("NeighborCount() = %d, want 0", count)
	}
	if stats := d.Stats(); stats.Neighbors != 0 || stats.Slots != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := d.NeighborOf("spf-ghost"); ok {
		t.Fatal("NeighborOf reports an unknown neighbor")
	}
	if _, ok := d.SlotOf("lsa-ghost"); ok {
		t.Fatal("SlotOf reports an unknown slot")
	}
}

func TestDiscoverRegistersNeighbor(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	view := discoverTestNeighbor(t, d, "spf-01", "eth0", 100)
	if view.NeighborID != "spf-01" || view.InterfaceID != "eth0" || view.State != impl.NeighborInit {
		t.Fatalf("Discover = %+v, want an init adjacency on eth0", view)
	}
	if view.Epoch != 1 || view.LastSeen != 100 || view.Exchanged != 0 {
		t.Fatalf("Discover = %+v, want epoch 1, seen at 100 and no exchange", view)
	}
	stored, ok := d.NeighborOf("spf-01")
	if !ok || stored.State != impl.NeighborInit || stored.InterfaceID != "eth0" {
		t.Fatalf("NeighborOf = %+v/%v, want the discovered adjacency", stored, ok)
	}
	if count := d.NeighborCount(); count != 1 {
		t.Fatalf("NeighborCount() = %d, want 1", count)
	}
	if stats := d.Stats(); stats.Neighbors != 1 {
		t.Fatalf("Stats() = %+v, want one neighbor", stats)
	}
}

func TestExchangeAdvancesAdjacency(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	discoverTestNeighbor(t, d, "spf-02", "eth1", 100)
	view, err := d.Exchange("spf-02", 4, []string{"lsa-a", "lsa-b"}, 200)
	if err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	if view.State != impl.NeighborExchange || view.Exchanged != 4 || view.LastSeen != 200 {
		t.Fatalf("Exchange = %+v, want exchange at sequence 4 seen at 200", view)
	}
	next, err := d.Exchange("spf-02", 5, []string{"lsa-c"}, 250)
	if err != nil {
		t.Fatalf("second Exchange failed: %v", err)
	}
	if next.State != impl.NeighborExchange || next.Exchanged != 5 {
		t.Fatalf("second Exchange = %+v, want exchange at sequence 5", next)
	}
	if stats := d.Stats(); stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want no rejection", stats)
	}
}

func TestCompleteLoadingPromotesFull(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	full := fullTestNeighbor(t, d, "spf-03", 1)
	if full.State != impl.NeighborFull || full.Exchanged != 1 || full.LastSeen != 300 {
		t.Fatalf("CompleteLoading = %+v, want a full adjacency at sequence 1", full)
	}
	stored, ok := d.NeighborOf("spf-03")
	if !ok || stored.State != impl.NeighborFull {
		t.Fatalf("NeighborOf = %+v/%v, want the full adjacency", stored, ok)
	}
	if stats := d.Stats(); stats.Full != 1 {
		t.Fatalf("Stats() = %+v, want one full neighbor", stats)
	}
}

func TestQueueAndSendWindowSetsInFlight(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	fullTestNeighbor(t, d, "spf-04", 2)
	queued := queueTestSlot(t, d, "spf-04", "lsa-a", 7, 400)
	if queued.NeighborID != "spf-04" || queued.InterfaceID != "eth0" || queued.State != impl.SlotQueued {
		t.Fatalf("QueueUpdate = %+v, want a queued slot of spf-04 on eth0", queued)
	}
	if queued.Seq != 7 || queued.Epoch != 1 || queued.Attempts != 0 {
		t.Fatalf("QueueUpdate = %+v, want sequence 7 at epoch 1 with no attempt", queued)
	}
	queueTestSlot(t, d, "spf-04", "lsa-b", 8, 400)
	sent, err := d.SendWindow(500, 2)
	if err != nil {
		t.Fatalf("SendWindow failed: %v", err)
	}
	if len(sent) != 2 {
		t.Fatalf("SendWindow = %+v, want two slots", sent)
	}
	for _, slot := range sent {
		if slot.State != impl.SlotInFlight || slot.SentAt != 500 || slot.Attempts != 1 {
			t.Fatalf("sent slot = %+v, want in-flight at 500 after one attempt", slot)
		}
	}
	if pending := d.PendingAcks("spf-04"); pending != 2 {
		t.Fatalf("PendingAcks = %d, want 2", pending)
	}
	if stats := d.Stats(); stats.InFlight != 2 || stats.Queued != 0 || stats.Sent != 2 {
		t.Fatalf("Stats() = %+v, want two in-flight slots", stats)
	}
	acked, err := d.Acknowledge("spf-04", "lsa-a", 7)
	if err != nil {
		t.Fatalf("Acknowledge failed: %v", err)
	}
	if acked.State != impl.SlotAcked {
		t.Fatalf("Acknowledge = %+v, want the acked state", acked)
	}
	if pending := d.PendingAcks("spf-04"); pending != 1 {
		t.Fatalf("PendingAcks = %d, want 1 after the acknowledgement", pending)
	}
	if stored, ok := d.SlotOf("lsa-a"); !ok || stored.State != impl.SlotAcked {
		t.Fatalf("SlotOf = %+v/%v, want the acknowledged slot", stored, ok)
	}
	if err := d.ValidateAdjacency(); err != nil {
		t.Fatalf("ValidateAdjacency failed: %v", err)
	}
}

func TestExpireDownsIdleNeighbor(t *testing.T) {
	d := impl.NewFloodWindowTable(testFloodLimits())
	fullTestNeighbor(t, d, "spf-05", 3)
	queueTestSlot(t, d, "spf-05", "lsa-a", 9, 400)
	if _, err := d.SendWindow(500, 1); err != nil {
		t.Fatalf("SendWindow failed: %v", err)
	}
	expired, err := d.Expire(2000)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if len(expired) != 1 || expired[0].NeighborID != "spf-05" || expired[0].State != impl.NeighborDown {
		t.Fatalf("Expire = %+v, want spf-05 taken down", expired)
	}
	if stored, ok := d.NeighborOf("spf-05"); !ok || stored.State != impl.NeighborDown {
		t.Fatalf("NeighborOf = %+v/%v, want the down state", stored, ok)
	}
	if slot, ok := d.SlotOf("lsa-a"); !ok || slot.State != impl.SlotDropped {
		t.Fatalf("SlotOf = %+v/%v, want the slot dropped with the adjacency", slot, ok)
	}
	if pending := d.PendingAcks("spf-05"); pending != 0 {
		t.Fatalf("PendingAcks = %d, want 0 after expiry", pending)
	}
	if stats := d.Stats(); stats.Expired != 1 || stats.Down != 1 {
		t.Fatalf("Stats() = %+v, want one expired neighbor", stats)
	}
	again, err := d.Expire(2500)
	if err != nil {
		t.Fatalf("second Expire failed: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second Expire = %+v, want no newly downed neighbor", again)
	}
}

func TestConcurrentDifferentNeighborsExchange(t *testing.T) {
	cfg := testFloodLimits()
	cfg.MaxNeighbors = 16
	d := impl.NewFloodWindowTable(cfg)
	const workers = 8
	for i := 0; i < workers; i++ {
		discoverTestNeighbor(t, d, fmt.Sprintf("spf-%02d", i), fmt.Sprintf("eth%d", i), 100)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = d.Exchange(fmt.Sprintf("spf-%02d", i), uint32(i+1), []string{fmt.Sprintf("lsa-%02d", i)}, 400)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent exchange %d failed: %v", i, err)
		}
	}
	if count := d.NeighborCount(); count != workers {
		t.Fatalf("NeighborCount() = %d, want %d", count, workers)
	}
	for i := 0; i < workers; i++ {
		view, ok := d.NeighborOf(fmt.Sprintf("spf-%02d", i))
		if !ok || view.State != impl.NeighborExchange || view.Exchanged != uint32(i+1) {
			t.Fatalf("neighbor %d = %+v/%v, want exchange at sequence %d", i, view, ok, i+1)
		}
	}
}

package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-sysvipc-namespace-quota"
)

func testIPCConfig() impl.Config {
	return impl.Config{
		MaxObjects:       8,
		MaxSegments:      4,
		MaxQueues:        3,
		MaxSemaphores:    4,
		MaxBytes:         128,
		MaxSegmentBytes:  64,
		MaxQueueMessages: 4,
		MaxTickets:       4,
		MaxScan:          8,
	}
}

func newIPCAuthority(t *testing.T) *impl.SysVIPCAuthority {
	t.Helper()
	return impl.NewSysVIPCAuthority(testIPCConfig())
}

func createSegment(t *testing.T, authority *impl.SysVIPCAuthority, owner, name string, size int) impl.SegmentReceipt {
	t.Helper()
	receipt, err := authority.CreateSegment(owner, name, size)
	if err != nil {
		t.Fatalf("CreateSegment(%s, %d): %v", name, size, err)
	}
	return receipt
}

func createQueue(t *testing.T, authority *impl.SysVIPCAuthority, owner, name string, capacity int) impl.QueueReceipt {
	t.Helper()
	receipt, err := authority.CreateQueue(owner, name, capacity)
	if err != nil {
		t.Fatalf("CreateQueue(%s, %d): %v", name, capacity, err)
	}
	return receipt
}

func createSemaphore(t *testing.T, authority *impl.SysVIPCAuthority, owner, name string, value int) impl.SemaphoreReceipt {
	t.Helper()
	receipt, err := authority.CreateSemaphore(owner, name, value)
	if err != nil {
		t.Fatalf("CreateSemaphore(%s, %d): %v", name, value, err)
	}
	return receipt
}

func prepareCreate(t *testing.T, authority *impl.SysVIPCAuthority, kind, owner, name string, size int) impl.TicketView {
	t.Helper()
	view, err := authority.PrepareCreate(kind, owner, name, size)
	if err != nil {
		t.Fatalf("PrepareCreate(%s, %s): %v", kind, name, err)
	}
	return view
}

func wantIDs(t *testing.T, what string, got, want []uint32) {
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

func wantIPCNames(t *testing.T, what string, got, want []string) {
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

func TestNewAuthorityReportsEmptyState(t *testing.T) {
	authority := impl.NewSysVIPCAuthority(testIPCConfig())
	if got := authority.Config(); got != testIPCConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testIPCConfig())
	}
	if got := authority.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := authority.Objects(); len(got) != 0 {
		t.Fatalf("Objects() = %v, want none", got)
	}
	if got := authority.ObjectCount(); got != 0 {
		t.Fatalf("ObjectCount() = %d, want 0", got)
	}
	if view, ok := authority.Object(1); ok || view.ID != 0 {
		t.Fatalf("Object(1) = %+v/%v, want no object", view, ok)
	}
	wantIDs(t, "ObjectsOfKind(segment)", authority.ObjectsOfKind(impl.KindSegment), nil)
	if view, ok := authority.Segment(1); ok || view.ID != 0 {
		t.Fatalf("Segment(1) = %+v/%v, want no segment", view, ok)
	}
	if view, ok := authority.ReadSegment(1); ok || view.ID != 0 {
		t.Fatalf("ReadSegment(1) = %+v/%v, want no segment", view, ok)
	}
	if got := authority.Messages(1); len(got) != 0 {
		t.Fatalf("Messages(1) = %v, want none", got)
	}
	if view, ok := authority.Semaphore(1); ok || view.ID != 0 {
		t.Fatalf("Semaphore(1) = %+v/%v, want no semaphore", view, ok)
	}
	if view, ok := authority.OwnerUsage("team-a"); ok || view.Owner != "" {
		t.Fatalf("OwnerUsage(team-a) = %+v/%v, want an unknown owner", view, ok)
	}
	if got := authority.Owners(); len(got) != 0 {
		t.Fatalf("Owners() = %v, want none", got)
	}
	if got := authority.Tickets(); len(got) != 0 {
		t.Fatalf("Tickets() = %v, want none", got)
	}
	if got := authority.TicketCount(); got != 0 {
		t.Fatalf("TicketCount() = %d, want 0", got)
	}
	if got := authority.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := authority.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := authority.LastCreate(); got != (impl.ObjectView{}) {
		t.Fatalf("LastCreate() = %+v, want zero", got)
	}
	if got := authority.LastRemove(); got != (impl.RemoveReceipt{}) {
		t.Fatalf("LastRemove() = %+v, want zero", got)
	}
	if got := authority.LastCompact(); got != (impl.CompactReceipt{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate() on an empty authority: %v", err)
	}
}

func TestConfigureAcceptsShrink(t *testing.T) {
	authority := newIPCAuthority(t)
	createSegment(t, authority, "team-a", "seg-a", 16)
	createSegment(t, authority, "team-a", "seg-b", 16)
	createSegment(t, authority, "team-a", "seg-c", 16)
	createQueue(t, authority, "team-a", "queue-a", 2)
	createSemaphore(t, authority, "team-b", "sem-a", 5)
	shrink := impl.Config{
		MaxObjects:       6,
		MaxSegments:      2,
		MaxQueues:        1,
		MaxSemaphores:    1,
		MaxBytes:         48,
		MaxSegmentBytes:  8,
		MaxQueueMessages: 1,
		MaxTickets:       2,
		MaxScan:          4,
	}
	if err := authority.Configure(shrink); err != nil {
		t.Fatalf("Configure(%+v) with live objects beyond the bounds: %v", shrink, err)
	}
	if got := authority.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := authority.ObjectCount(); got != 5 {
		t.Fatalf("ObjectCount() after the shrink = %d, want the existing objects kept", got)
	}
	if view, ok := authority.Segment(1); !ok || view.Bytes != 16 {
		t.Fatalf("Segment(1) after the shrink = %+v/%v, want the 16-byte segment kept", view, ok)
	}
	if _, err := authority.CreateSegment("team-a", "seg-d", 8); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("CreateSegment above the shrunk segment bound = %v, want ErrSegmentLimit", err)
	}
	if _, err := authority.CreateQueue("team-a", "queue-b", 1); !errors.Is(err, impl.ErrQueueLimit) {
		t.Fatalf("CreateQueue above the shrunk queue bound = %v, want ErrQueueLimit", err)
	}
	if _, err := authority.CreateSemaphore("team-a", "sem-b", 1); !errors.Is(err, impl.ErrSemaphoreLimit) {
		t.Fatalf("CreateSemaphore above the shrunk semaphore bound = %v, want ErrSemaphoreLimit", err)
	}
	widerSegments := shrink
	widerSegments.MaxSegments = 4
	if err := authority.Configure(widerSegments); err != nil {
		t.Fatalf("Configure(%+v): %v", widerSegments, err)
	}
	if _, err := authority.CreateSegment("team-a", "seg-d", 16); !errors.Is(err, impl.ErrSegmentBytes) {
		t.Fatalf("CreateSegment above the shrunk per-segment bound = %v, want ErrSegmentBytes", err)
	}
	if _, err := authority.CreateSegment("team-a", "seg-d", 8); !errors.Is(err, impl.ErrTotalBytes) {
		t.Fatalf("CreateSegment above the shrunk total byte budget = %v, want ErrTotalBytes", err)
	}
	if got := authority.Config(); got != widerSegments {
		t.Fatalf("Config() after the rejected creates = %+v, want %+v", got, widerSegments)
	}
	if got := authority.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7 after five creations and two configures", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	authority := newIPCAuthority(t)
	if err := authority.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	names := []string{"objects", "segments", "queues", "semaphores", "bytes", "segment bytes", "queue messages", "tickets", "scan"}
	for index := range names {
		broken := testIPCConfig()
		switch index {
		case 0:
			broken.MaxObjects = -1
		case 1:
			broken.MaxSegments = -1
		case 2:
			broken.MaxQueues = -1
		case 3:
			broken.MaxSemaphores = -1
		case 4:
			broken.MaxBytes = -1
		case 5:
			broken.MaxSegmentBytes = -1
		case 6:
			broken.MaxQueueMessages = -1
		case 7:
			broken.MaxTickets = -1
		case 8:
			broken.MaxScan = -1
		}
		if err := authority.Configure(broken); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure with a negative %s bound = %v, want ErrConfig", names[index], err)
		}
	}
	if got := authority.Config(); got != testIPCConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := authority.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 0", got)
	}
	if got := authority.Stats().Rejected; got != 10 {
		t.Fatalf("Stats().Rejected = %d, want 10", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCreateObjectsAndListing(t *testing.T) {
	authority := newIPCAuthority(t)
	segment := createSegment(t, authority, "team-a", "seg-a", 16)
	if segment != (impl.SegmentReceipt{ID: 1, Owner: "team-a", Name: "seg-a", Bytes: 16, Generation: 1, Revision: 1}) {
		t.Fatalf("CreateSegment = %+v, want the first object at revision 1", segment)
	}
	queue := createQueue(t, authority, "team-a", "queue-a", 3)
	if queue != (impl.QueueReceipt{ID: 2, Owner: "team-a", Name: "queue-a", Capacity: 3, Generation: 1, Revision: 2}) {
		t.Fatalf("CreateQueue = %+v, want the second object at revision 2", queue)
	}
	semaphore := createSemaphore(t, authority, "team-b", "sem-a", 5)
	if semaphore != (impl.SemaphoreReceipt{ID: 3, Owner: "team-b", Name: "sem-a", Value: 5, Generation: 1, Revision: 3}) {
		t.Fatalf("CreateSemaphore = %+v, want the third object at revision 3", semaphore)
	}
	if got := authority.ObjectCount(); got != 3 {
		t.Fatalf("ObjectCount() = %d, want 3", got)
	}
	wantIDs(t, "Objects()", authority.Objects(), []uint32{1, 2, 3})
	wantIDs(t, "ObjectsOfKind(segment)", authority.ObjectsOfKind(impl.KindSegment), []uint32{1})
	wantIDs(t, "ObjectsOfKind(queue)", authority.ObjectsOfKind(impl.KindQueue), []uint32{2})
	wantIDs(t, "ObjectsOfKind(semaphore)", authority.ObjectsOfKind(impl.KindSemaphore), []uint32{3})
	wantIDs(t, "ObjectsOfKind(bogus)", authority.ObjectsOfKind("bogus"), nil)
	if view, ok := authority.Object(1); !ok || view != (impl.ObjectView{
		ID: 1, Kind: impl.KindSegment, Owner: "team-a", Name: "seg-a", Bytes: 16,
		Attached: 0, Messages: 0, Capacity: 0, Value: 0, Generation: 1, Revision: 1,
	}) {
		t.Fatalf("Object(1) = %+v/%v, want the segment", view, ok)
	}
	if view, ok := authority.OwnerUsage("team-a"); !ok || view != (impl.OwnerView{
		Owner: "team-a", Objects: 2, Segments: 1, Queues: 1, Semaphores: 0, Bytes: 16, Revision: 2,
	}) {
		t.Fatalf("OwnerUsage(team-a) = %+v/%v, want one segment and one queue", view, ok)
	}
	wantIPCNames(t, "Owners()", authority.Owners(), []string{"team-a", "team-b"})
	if got := authority.Summary(); got != (impl.Summary{
		Objects: 3, Segments: 1, Queues: 1, Semaphores: 1, Attached: 0, Bytes: 16, Tickets: 0, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want three objects over sixteen bytes", got)
	}
	if got := authority.LastCreate(); got != (impl.ObjectView{
		ID: 3, Kind: impl.KindSemaphore, Owner: "team-b", Name: "sem-a", Value: 5, Generation: 1, Revision: 3,
	}) {
		t.Fatalf("LastCreate() = %+v, want the semaphore", got)
	}
	stats := authority.Stats()
	if stats.Created != 3 || stats.Objects != 3 || stats.Segments != 1 || stats.Queues != 1 || stats.Semaphores != 1 || stats.Bytes != 16 {
		t.Fatalf("Stats() = %+v, want three creations", stats)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSegmentAttachWriteRead(t *testing.T) {
	authority := newIPCAuthority(t)
	segment := createSegment(t, authority, "team-a", "seg-a", 32)
	attached, err := authority.AttachSegment(segment.ID)
	if err != nil {
		t.Fatalf("AttachSegment: %v", err)
	}
	if attached != (impl.AttachReceipt{ID: segment.ID, Attached: 1, Revision: 2}) {
		t.Fatalf("AttachSegment = %+v, want the first attachment at revision 2", attached)
	}
	again, err := authority.AttachSegment(segment.ID)
	if err != nil {
		t.Fatalf("AttachSegment: %v", err)
	}
	if again.Attached != 2 {
		t.Fatalf("AttachSegment = %+v, want the second attachment", again)
	}
	detached, err := authority.DetachSegment(segment.ID)
	if err != nil {
		t.Fatalf("DetachSegment: %v", err)
	}
	if detached != (impl.DetachReceipt{ID: segment.ID, Attached: 1, Revision: 4}) {
		t.Fatalf("DetachSegment = %+v, want one attachment left at revision 4", detached)
	}
	payload := "0123456789abcdef"
	written, err := authority.WriteSegment(segment.ID, payload)
	if err != nil {
		t.Fatalf("WriteSegment: %v", err)
	}
	if written != (impl.WriteReceipt{ID: segment.ID, Bytes: 16, Used: 32, Revision: 5}) {
		t.Fatalf("WriteSegment = %+v, want sixteen bytes written at revision 5", written)
	}
	view, ok := authority.ReadSegment(segment.ID)
	if !ok || view != (impl.SegmentView{
		ID: segment.ID, Owner: "team-a", Name: "seg-a", Payload: payload, Bytes: 32, Attached: 1, Generation: 1, Revision: 5,
	}) {
		t.Fatalf("ReadSegment = %+v/%v, want the stored payload", view, ok)
	}
	if got, ok := authority.Segment(segment.ID); !ok || got.Payload != payload {
		t.Fatalf("Segment = %+v/%v, want the stored payload", got, ok)
	}
	if _, err := authority.WriteSegment(segment.ID, string(make([]byte, 33))); !errors.Is(err, impl.ErrSegmentFull) {
		t.Fatalf("WriteSegment above the segment size = %v, want ErrSegmentFull", err)
	}
	if _, err := authority.DetachSegment(segment.ID); err != nil {
		t.Fatalf("DetachSegment: %v", err)
	}
	if _, err := authority.DetachSegment(segment.ID); !errors.Is(err, impl.ErrNotAttached) {
		t.Fatalf("DetachSegment without attachments = %v, want ErrNotAttached", err)
	}
	if got := authority.Stats().Writes; got != 1 {
		t.Fatalf("Stats().Writes = %d, want 1", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQueueSendReceive(t *testing.T) {
	authority := newIPCAuthority(t)
	queue := createQueue(t, authority, "team-a", "queue-a", 3)
	for index, payload := range []string{"m1", "m2", "m3"} {
		receipt, err := authority.SendMessage(queue.ID, payload)
		if err != nil {
			t.Fatalf("SendMessage(%s): %v", payload, err)
		}
		if receipt.Messages != index+1 || receipt.Capacity != 3 {
			t.Fatalf("SendMessage(%s) = %+v, want message %d of 3", payload, receipt, index+1)
		}
	}
	if _, err := authority.SendMessage(queue.ID, "m4"); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("SendMessage past the queue capacity = %v, want ErrQueueFull", err)
	}
	wantIPCNames(t, "Messages()", authority.Messages(queue.ID), []string{"m1", "m2", "m3"})
	first, err := authority.ReceiveMessage(queue.ID)
	if err != nil {
		t.Fatalf("ReceiveMessage: %v", err)
	}
	if first != (impl.MessageView{ID: queue.ID, Payload: "m1", Messages: 2, Revision: 5}) {
		t.Fatalf("ReceiveMessage = %+v, want the oldest message at revision 5", first)
	}
	second, err := authority.ReceiveMessage(queue.ID)
	if err != nil {
		t.Fatalf("ReceiveMessage: %v", err)
	}
	if second.Payload != "m2" || second.Messages != 1 {
		t.Fatalf("ReceiveMessage = %+v, want the second message", second)
	}
	wantIPCNames(t, "Messages()", authority.Messages(queue.ID), []string{"m3"})
	third, err := authority.ReceiveMessage(queue.ID)
	if err != nil {
		t.Fatalf("ReceiveMessage: %v", err)
	}
	if third.Payload != "m3" || third.Messages != 0 {
		t.Fatalf("ReceiveMessage = %+v, want the queue drained", third)
	}
	if _, err := authority.ReceiveMessage(queue.ID); !errors.Is(err, impl.ErrQueueEmpty) {
		t.Fatalf("ReceiveMessage on an empty queue = %v, want ErrQueueEmpty", err)
	}
	compacted, err := authority.CompactQueue(queue.ID)
	if err != nil {
		t.Fatalf("CompactQueue: %v", err)
	}
	if compacted.Removed != 3 || compacted.Remaining != 0 {
		t.Fatalf("CompactQueue = %+v, want three consumed messages dropped", compacted)
	}
	if got := authority.LastCompact(); got != compacted {
		t.Fatalf("LastCompact() = %+v, want %+v", got, compacted)
	}
	if got := authority.Stats().Receives; got != 3 {
		t.Fatalf("Stats().Receives = %d, want 3", got)
	}
	if got := authority.Stats().Compacts; got != 1 {
		t.Fatalf("Stats().Compacts = %d, want 1", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseCreate(t *testing.T) {
	authority := newIPCAuthority(t)
	ticket := prepareCreate(t, authority, impl.KindSegment, "team-a", "seg-x", 16)
	if ticket != (impl.TicketView{Ticket: ticket.Ticket, Kind: impl.KindSegment, Owner: "team-a", Name: "seg-x", Size: 16, Revision: 1}) {
		t.Fatalf("PrepareCreate = %+v, want a prepared segment at revision 1", ticket)
	}
	wantIPCNames(t, "Tickets()", authority.Tickets(), []string{ticket.Ticket})
	if got := authority.TicketCount(); got != 1 {
		t.Fatalf("TicketCount() = %d, want 1", got)
	}
	if got := authority.ObjectCount(); got != 0 {
		t.Fatalf("ObjectCount() = %d, want a prepared ticket to create nothing", got)
	}
	committed, err := authority.CommitCreate(ticket.Ticket)
	if err != nil {
		t.Fatalf("CommitCreate: %v", err)
	}
	if committed != (impl.CommitReceipt{ID: 1, Ticket: ticket.Ticket, Kind: impl.KindSegment, Owner: "team-a", Name: "seg-x", Size: 16, Generation: 1, Revision: 2}) {
		t.Fatalf("CommitCreate = %+v, want the segment at revision 2", committed)
	}
	if got := authority.ObjectCount(); got != 1 {
		t.Fatalf("ObjectCount() after the commit = %d, want 1", got)
	}
	if got := authority.TicketCount(); got != 0 {
		t.Fatalf("TicketCount() after the commit = %d, want 0", got)
	}
	aborted := prepareCreate(t, authority, impl.KindQueue, "team-a", "queue-x", 2)
	if err := authority.AbortCreate(aborted.Ticket); err != nil {
		t.Fatalf("AbortCreate: %v", err)
	}
	if got := authority.ObjectCount(); got != 1 {
		t.Fatalf("ObjectCount() after the abort = %d, want 1", got)
	}
	if got := authority.TicketCount(); got != 0 {
		t.Fatalf("TicketCount() after the abort = %d, want 0", got)
	}
	third := prepareCreate(t, authority, impl.KindSemaphore, "team-b", "sem-x", 3)
	semaphore, err := authority.CommitCreate(third.Ticket)
	if err != nil {
		t.Fatalf("CommitCreate: %v", err)
	}
	if semaphore.Kind != impl.KindSemaphore || semaphore.Size != 3 {
		t.Fatalf("CommitCreate = %+v, want a semaphore with initial value 3", semaphore)
	}
	if view, ok := authority.Semaphore(semaphore.ID); !ok || view.Value != 3 {
		t.Fatalf("Semaphore(%d) = %+v/%v, want value 3", semaphore.ID, view, ok)
	}
	if got := authority.Stats().Prepared; got != 3 {
		t.Fatalf("Stats().Prepared = %d, want 3", got)
	}
	if got := authority.Stats().Committed; got != 2 {
		t.Fatalf("Stats().Committed = %d, want 2", got)
	}
	if got := authority.Stats().Aborted; got != 1 {
		t.Fatalf("Stats().Aborted = %d, want 1", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedCreates(t *testing.T) {
	authority := newIPCAuthority(t)
	if _, err := authority.PrepareCreate("bogus", "team-a", "x", 8); !errors.Is(err, impl.ErrUnknownKind) {
		t.Fatalf("PrepareCreate with an unknown kind = %v, want ErrUnknownKind", err)
	}
	if _, err := authority.PrepareCreate(impl.KindSegment, "", "x", 8); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PrepareCreate with an empty owner = %v, want ErrArgument", err)
	}
	if _, err := authority.PrepareCreate(impl.KindSegment, "team-a", "", 8); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PrepareCreate with an empty name = %v, want ErrArgument", err)
	}
	if _, err := authority.PrepareCreate(impl.KindSegment, "team-a", "x", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PrepareCreate with a zero size = %v, want ErrArgument", err)
	}
	if _, err := authority.PrepareCreate(impl.KindSegment, "team-a", "x", 65); !errors.Is(err, impl.ErrSegmentBytes) {
		t.Fatalf("PrepareCreate above the per-segment bound = %v, want ErrSegmentBytes", err)
	}
	if _, err := authority.PrepareCreate(impl.KindQueue, "team-a", "x", 5); !errors.Is(err, impl.ErrQueueCapacity) {
		t.Fatalf("PrepareCreate above the queue capacity bound = %v, want ErrQueueCapacity", err)
	}
	if _, err := authority.PrepareCreate(impl.KindSemaphore, "team-a", "x", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PrepareCreate with a negative semaphore value = %v, want ErrArgument", err)
	}
	createSegment(t, authority, "team-a", "seg-a", 8)
	if _, err := authority.PrepareCreate(impl.KindSegment, "team-a", "seg-a", 8); !errors.Is(err, impl.ErrDuplicateName) {
		t.Fatalf("PrepareCreate over an existing name = %v, want ErrDuplicateName", err)
	}
	if _, err := authority.CreateSegment("team-a", "seg-a", 8); !errors.Is(err, impl.ErrDuplicateName) {
		t.Fatalf("CreateSegment over an existing name = %v, want ErrDuplicateName", err)
	}
	createQueue(t, authority, "team-a", "seg-a", 1)
	if _, err := authority.CreateQueue("team-a", "queue-a", 5); !errors.Is(err, impl.ErrQueueCapacity) {
		t.Fatalf("CreateQueue above the capacity bound = %v, want ErrQueueCapacity", err)
	}
	if _, err := authority.CreateSemaphore("team-a", "sem-a", -2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateSemaphore with a negative value = %v, want ErrArgument", err)
	}
	if _, err := authority.CommitCreate("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitCreate with an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if err := authority.AbortCreate("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("AbortCreate with an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if got := authority.ObjectCount(); got != 2 {
		t.Fatalf("ObjectCount() = %d, want the rejected creates to leave two objects", got)
	}
	if got := authority.Stats().Rejected; got != 13 {
		t.Fatalf("Stats().Rejected = %d, want 13", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSegmentOperations(t *testing.T) {
	authority := newIPCAuthority(t)
	segment := createSegment(t, authority, "team-a", "seg-a", 8)
	queue := createQueue(t, authority, "team-a", "queue-a", 2)
	if _, err := authority.AttachSegment(queue.ID); !errors.Is(err, impl.ErrWrongKind) {
		t.Fatalf("AttachSegment on a queue = %v, want ErrWrongKind", err)
	}
	if _, err := authority.AttachSegment(99); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("AttachSegment on an unknown object = %v, want ErrUnknownObject", err)
	}
	if _, err := authority.DetachSegment(segment.ID); !errors.Is(err, impl.ErrNotAttached) {
		t.Fatalf("DetachSegment without attachments = %v, want ErrNotAttached", err)
	}
	if _, err := authority.DetachSegment(queue.ID); !errors.Is(err, impl.ErrWrongKind) {
		t.Fatalf("DetachSegment on a queue = %v, want ErrWrongKind", err)
	}
	if _, err := authority.WriteSegment(queue.ID, "x"); !errors.Is(err, impl.ErrWrongKind) {
		t.Fatalf("WriteSegment on a queue = %v, want ErrWrongKind", err)
	}
	if _, err := authority.WriteSegment(99, "x"); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("WriteSegment on an unknown object = %v, want ErrUnknownObject", err)
	}
	if _, err := authority.WriteSegment(segment.ID, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("WriteSegment with an empty payload = %v, want ErrArgument", err)
	}
	if _, err := authority.WriteSegment(segment.ID, "012345678"); !errors.Is(err, impl.ErrSegmentFull) {
		t.Fatalf("WriteSegment above the segment size = %v, want ErrSegmentFull", err)
	}
	if view, ok := authority.ReadSegment(queue.ID); ok || view.ID != 0 {
		t.Fatalf("ReadSegment on a queue = %+v/%v, want no segment", view, ok)
	}
	if view, ok := authority.Segment(queue.ID); ok || view.ID != 0 {
		t.Fatalf("Segment on a queue = %+v/%v, want no segment", view, ok)
	}
	if _, err := authority.AttachSegment(segment.ID); err != nil {
		t.Fatalf("AttachSegment: %v", err)
	}
	if _, err := authority.RemoveObject(segment.ID); !errors.Is(err, impl.ErrAttached) {
		t.Fatalf("RemoveObject on an attached segment = %v, want ErrAttached", err)
	}
	if _, err := authority.RemoveObject(99); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("RemoveObject on an unknown object = %v, want ErrUnknownObject", err)
	}
	if view, ok := authority.Segment(99); ok || view.ID != 0 {
		t.Fatalf("Segment(99) = %+v/%v, want no segment", view, ok)
	}
	if got := authority.Stats().Rejected; got != 10 {
		t.Fatalf("Stats().Rejected = %d, want 10", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedQueueAndSemaphoreOperations(t *testing.T) {
	authority := newIPCAuthority(t)
	segment := createSegment(t, authority, "team-a", "seg-a", 8)
	queue := createQueue(t, authority, "team-a", "queue-a", 2)
	semaphore := createSemaphore(t, authority, "team-a", "sem-a", 3)
	if _, err := authority.SendMessage(segment.ID, "x"); !errors.Is(err, impl.ErrWrongKind) {
		t.Fatalf("SendMessage on a segment = %v, want ErrWrongKind", err)
	}
	if _, err := authority.SendMessage(99, "x"); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("SendMessage on an unknown object = %v, want ErrUnknownObject", err)
	}
	if _, err := authority.SendMessage(queue.ID, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendMessage with an empty payload = %v, want ErrArgument", err)
	}
	if _, err := authority.ReceiveMessage(queue.ID); !errors.Is(err, impl.ErrQueueEmpty) {
		t.Fatalf("ReceiveMessage on an empty queue = %v, want ErrQueueEmpty", err)
	}
	if _, err := authority.ReceiveMessage(segment.ID); !errors.Is(err, impl.ErrWrongKind) {
		t.Fatalf("ReceiveMessage on a segment = %v, want ErrWrongKind", err)
	}
	if _, err := authority.ReceiveMessage(99); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("ReceiveMessage on an unknown object = %v, want ErrUnknownObject", err)
	}
	if _, err := authority.CompactQueue(segment.ID); !errors.Is(err, impl.ErrWrongKind) {
		t.Fatalf("CompactQueue on a segment = %v, want ErrWrongKind", err)
	}
	if _, err := authority.CompactQueue(99); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("CompactQueue on an unknown object = %v, want ErrUnknownObject", err)
	}
	if _, err := authority.SetSemaphore(segment.ID, 1); !errors.Is(err, impl.ErrWrongKind) {
		t.Fatalf("SetSemaphore on a segment = %v, want ErrWrongKind", err)
	}
	if _, err := authority.SetSemaphore(99, 1); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("SetSemaphore on an unknown object = %v, want ErrUnknownObject", err)
	}
	if _, err := authority.SetSemaphore(semaphore.ID, -4); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetSemaphore below zero = %v, want ErrArgument", err)
	}
	if view, ok := authority.Semaphore(queue.ID); ok || view.ID != 0 {
		t.Fatalf("Semaphore on a queue = %+v/%v, want no semaphore", view, ok)
	}
	if got := authority.Messages(segment.ID); len(got) != 0 {
		t.Fatalf("Messages on a segment = %v, want none", got)
	}
	if got := authority.Stats().Rejected; got != 11 {
		t.Fatalf("Stats().Rejected = %d, want 11", got)
	}
	if got, ok := authority.Semaphore(semaphore.ID); !ok || got.Value != 3 {
		t.Fatalf("Semaphore = %+v/%v, want the value unchanged", got, ok)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestObjectKindAndByteQuota(t *testing.T) {
	cfg := impl.Config{
		MaxObjects:       5,
		MaxSegments:      4,
		MaxQueues:        2,
		MaxSemaphores:    2,
		MaxBytes:         40,
		MaxSegmentBytes:  16,
		MaxQueueMessages: 2,
		MaxTickets:       2,
		MaxScan:          4,
	}
	authority := impl.NewSysVIPCAuthority(cfg)
	createSegment(t, authority, "team-a", "seg-a", 16)
	createSegment(t, authority, "team-a", "seg-b", 16)
	if _, err := authority.CreateSegment("team-a", "seg-c", 16); !errors.Is(err, impl.ErrTotalBytes) {
		t.Fatalf("CreateSegment past the byte budget = %v, want ErrTotalBytes", err)
	}
	createQueue(t, authority, "team-a", "queue-a", 2)
	createQueue(t, authority, "team-a", "queue-b", 2)
	if _, err := authority.CreateQueue("team-a", "queue-c", 2); !errors.Is(err, impl.ErrQueueLimit) {
		t.Fatalf("CreateQueue past the queue cap = %v, want ErrQueueLimit", err)
	}
	createSemaphore(t, authority, "team-b", "sem-a", 1)
	if _, err := authority.CreateSemaphore("team-b", "sem-b", 1); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("CreateSemaphore past the object cap = %v, want ErrObjectLimit", err)
	}
	wide := cfg
	wide.MaxObjects = 6
	wide.MaxBytes = 64
	if err := authority.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	createSemaphore(t, authority, "team-b", "sem-b", 1)
	if got := authority.ObjectCount(); got != 6 {
		t.Fatalf("ObjectCount() = %d, want 6", got)
	}
	if got := authority.Summary(); got != (impl.Summary{
		Objects: 6, Segments: 2, Queues: 2, Semaphores: 2, Attached: 0, Bytes: 32, Tickets: 0, Revision: 7,
	}) {
		t.Fatalf("Summary() = %+v, want six objects over thirty-two bytes", got)
	}
	if got := authority.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQueueCapacityAndTicketBudget(t *testing.T) {
	cfg := testIPCConfig()
	cfg.MaxTickets = 2
	cfg.MaxScan = 4
	authority := impl.NewSysVIPCAuthority(cfg)
	queue := createQueue(t, authority, "team-a", "queue-a", 2)
	if _, err := authority.SendMessage(queue.ID, "m1"); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if _, err := authority.SendMessage(queue.ID, "m2"); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if _, err := authority.SendMessage(queue.ID, "m3"); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("SendMessage past the queue capacity = %v, want ErrQueueFull", err)
	}
	first := prepareCreate(t, authority, impl.KindSegment, "team-a", "seg-a", 16)
	second := prepareCreate(t, authority, impl.KindSegment, "team-a", "seg-b", 16)
	if _, err := authority.PrepareCreate(impl.KindSegment, "team-a", "seg-c", 16); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("PrepareCreate past the ticket budget = %v, want ErrTicketLimit", err)
	}
	if err := authority.AbortCreate(first.Ticket); err != nil {
		t.Fatalf("AbortCreate: %v", err)
	}
	third := prepareCreate(t, authority, impl.KindSegment, "team-a", "seg-c", 16)
	createSegment(t, authority, "team-a", "seg-b", 16)
	swept, err := authority.SweepTickets()
	if err != nil {
		t.Fatalf("SweepTickets: %v", err)
	}
	if swept.Swept != 1 || swept.Remaining != 1 {
		t.Fatalf("SweepTickets = %+v, want the taken name closed and one ticket kept", swept)
	}
	if swept.Scanned < 1 || swept.Scanned > cfg.MaxScan {
		t.Fatalf("SweepTickets scanned %d entries, want between 1 and %d", swept.Scanned, cfg.MaxScan)
	}
	if _, err := authority.CommitCreate(second.Ticket); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitCreate on a swept ticket = %v, want ErrUnknownTicket", err)
	}
	committed, err := authority.CommitCreate(third.Ticket)
	if err != nil {
		t.Fatalf("CommitCreate: %v", err)
	}
	if committed.Name != "seg-c" || committed.Kind != impl.KindSegment {
		t.Fatalf("CommitCreate = %+v, want the remaining ticket committed", committed)
	}
	if got := authority.TicketCount(); got != 0 {
		t.Fatalf("TicketCount() = %d, want 0", got)
	}
	stats := authority.Stats()
	if stats.Prepared != 3 || stats.Aborted != 1 || stats.Committed != 1 || stats.Sweeps != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three prepared jobs and three rejections", stats)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsObjects(t *testing.T) {
	source := newIPCAuthority(t)
	segment := createSegment(t, source, "team-a", "seg-a", 16)
	if _, err := source.AttachSegment(segment.ID); err != nil {
		t.Fatalf("AttachSegment: %v", err)
	}
	if _, err := source.WriteSegment(segment.ID, "payload-8"); err != nil {
		t.Fatalf("WriteSegment: %v", err)
	}
	queue := createQueue(t, source, "team-a", "queue-a", 3)
	for _, payload := range []string{"m1", "m2", "m3"} {
		if _, err := source.SendMessage(queue.ID, payload); err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
	}
	if _, err := source.ReceiveMessage(queue.ID); err != nil {
		t.Fatalf("ReceiveMessage: %v", err)
	}
	semaphore := createSemaphore(t, source, "team-b", "sem-a", 5)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSysVIPCAuthority(impl.Config{
		MaxObjects:       16,
		MaxSegments:      8,
		MaxQueues:        8,
		MaxSemaphores:    8,
		MaxBytes:         512,
		MaxSegmentBytes:  128,
		MaxQueueMessages: 8,
		MaxTickets:       8,
		MaxScan:          16,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testIPCConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != source.Generation()+1 {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation()+1)
	}
	wantIDs(t, "Objects()", fresh.Objects(), []uint32{segment.ID, queue.ID, semaphore.ID})
	if view, ok := fresh.Segment(segment.ID); !ok || view.Payload != "payload-8" || view.Attached != 1 || view.Bytes != 16 {
		t.Fatalf("Segment(%d) after restore = %+v/%v, want the payload and attachment", segment.ID, view, ok)
	}
	wantIPCNames(t, "Messages()", fresh.Messages(queue.ID), []string{"m2", "m3"})
	if view, ok := fresh.Semaphore(semaphore.ID); !ok || view.Value != 5 {
		t.Fatalf("Semaphore(%d) after restore = %+v/%v, want value 5", semaphore.ID, view, ok)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-ipc-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.ObjectCount(); got != 3 {
			t.Fatalf("ObjectCount() after rejected payload %d = %d, want 3", i, got)
		}
		if view, ok := fresh.Segment(segment.ID); !ok || view.Payload != "payload-8" {
			t.Fatalf("Segment(%d) after rejected payload %d = %+v/%v, want it unchanged", segment.ID, i, view, ok)
		}
	}
	next, err := fresh.ReceiveMessage(queue.ID)
	if err != nil {
		t.Fatalf("ReceiveMessage after restore: %v", err)
	}
	if next.Payload != "m2" {
		t.Fatalf("ReceiveMessage after restore = %+v, want the unconsumed message", next)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoredAuthorityContinuesLifecycle(t *testing.T) {
	source := newIPCAuthority(t)
	segment := createSegment(t, source, "team-a", "seg-a", 16)
	queue := createQueue(t, source, "team-a", "queue-a", 3)
	for _, payload := range []string{"m1", "m2"} {
		if _, err := source.SendMessage(queue.ID, payload); err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newIPCAuthority(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	created := createSegment(t, fresh, "team-c", "seg-c", 32)
	if _, err := fresh.SendMessage(queue.ID, "m3"); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := fresh.ReceiveMessage(queue.ID); err != nil {
			t.Fatalf("ReceiveMessage: %v", err)
		}
	}
	compacted, err := fresh.CompactQueue(queue.ID)
	if err != nil {
		t.Fatalf("CompactQueue: %v", err)
	}
	if compacted.Removed != 3 || compacted.Remaining != 0 {
		t.Fatalf("CompactQueue = %+v, want three consumed messages dropped", compacted)
	}
	removed, err := fresh.RemoveObject(segment.ID)
	if err != nil {
		t.Fatalf("RemoveObject: %v", err)
	}
	if removed.Bytes != 16 || removed.Attached != 0 {
		t.Fatalf("RemoveObject = %+v, want the sixteen bytes released", removed)
	}
	if _, err := fresh.RemoveObject(queue.ID); err != nil {
		t.Fatalf("RemoveObject: %v", err)
	}
	if got := fresh.Summary(); got != (impl.Summary{Objects: 1, Segments: 1, Queues: 0, Semaphores: 0, Attached: 0, Bytes: 32, Tickets: 0, Revision: 13}) {
		t.Fatalf("Summary() = %+v, want the restored object removed and the new segment kept", got)
	}
	if got, ok := fresh.Object(created.ID); !ok || got.Kind != impl.KindSegment {
		t.Fatalf("Object(%d) = %+v/%v, want the created segment", created.ID, got, ok)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelCreatesOnDistinctObjects(t *testing.T) {
	cfg := impl.Config{
		MaxObjects:       4,
		MaxSegments:      4,
		MaxQueues:        4,
		MaxSemaphores:    4,
		MaxBytes:         64,
		MaxSegmentBytes:  16,
		MaxQueueMessages: 4,
		MaxTickets:       4,
		MaxScan:          8,
	}
	authority := impl.NewSysVIPCAuthority(cfg)
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for index := 0; index < 4; index++ {
		wg.Add(1)
		go func(offset int) {
			defer wg.Done()
			name := "seg-" + string(rune('a'+offset))
			if _, err := authority.CreateSegment("team-a", name, 16); err != nil {
				failures <- err
			}
		}(index)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("CreateSegment: %v", err)
	}
	wantIDs(t, "Objects()", authority.Objects(), []uint32{1, 2, 3, 4})
	if got := authority.ObjectCount(); got != 4 {
		t.Fatalf("ObjectCount() = %d, want 4", got)
	}
	if got := authority.Summary(); got != (impl.Summary{
		Objects: 4, Segments: 4, Queues: 0, Semaphores: 0, Attached: 0, Bytes: 64, Tickets: 0, Revision: 4,
	}) {
		t.Fatalf("Summary() = %+v, want four parallel segments", got)
	}
	stats := authority.Stats()
	if stats.Created != 4 || stats.Rejected != 0 || stats.Bytes != 64 {
		t.Fatalf("Stats() = %+v, want four parallel creations", stats)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

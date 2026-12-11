package task

import (
	"errors"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-game-clustered-light-assign"
)

func testRingConfig() impl.RingConfig {
	return impl.RingConfig{
		MaxLights:       6,
		ClusterCount:    8,
		RingDepth:       4,
		MaxScanPerDrain: 8,
	}
}

func enrollTestLight(t *testing.T, r *impl.LightCandidateRing, id string, radius, priority int) impl.LightView {
	t.Helper()
	view, err := r.EnrollLight(id, radius, priority)
	if err != nil {
		t.Fatalf("EnrollLight(%q,%d,%d): %v", id, radius, priority, err)
	}
	return view
}

func publishTestCandidate(t *testing.T, r *impl.LightCandidateRing, clusterID int, id string) impl.CandidateView {
	t.Helper()
	candidate, err := r.Publish(clusterID, id)
	if err != nil {
		t.Fatalf("Publish(%d,%q): %v", clusterID, id, err)
	}
	return candidate
}

func openTestCut(t *testing.T, r *impl.LightCandidateRing, want uint64) impl.CutView {
	t.Helper()
	cut, err := r.OpenCut()
	if err != nil {
		t.Fatalf("OpenCut: %v", err)
	}
	if cut.Cut != want {
		t.Fatalf("OpenCut = %+v, want cut %d", cut, want)
	}
	return cut
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	want := impl.RingConfig{
		MaxLights:       10,
		ClusterCount:    16,
		RingDepth:       6,
		MaxScanPerDrain: 12,
	}
	if err := r.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := r.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := r.Stats(); stats.Lights != 0 || stats.Publishes != 0 || stats.Outstanding != 0 {
		t.Fatalf("Stats() = %+v, want an empty ring", stats)
	}
	if cut := r.CurrentCut(); cut != 0 {
		t.Fatalf("CurrentCut() = %d, want 0", cut)
	}
	if _, ok := r.LightInfo("ghost"); ok {
		t.Fatal("LightInfo reports an unenrolled light")
	}
}

func TestApplyLimitsRejectsInvalid(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	bad := []impl.RingConfig{
		{MaxLights: 0, ClusterCount: 8, RingDepth: 4, MaxScanPerDrain: 8},
		{MaxLights: 6, ClusterCount: 0, RingDepth: 4, MaxScanPerDrain: 8},
		{MaxLights: 6, ClusterCount: 8, RingDepth: -1, MaxScanPerDrain: 8},
		{MaxLights: 6, ClusterCount: 8, RingDepth: 4, MaxScanPerDrain: 0},
	}
	for i, cfg := range bad {
		if err := r.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(case %d) = %v, want ErrInvalidArgument", i, err)
		}
		if got := r.Limits(); got != testRingConfig() {
			t.Fatalf("Limits() after rejected case %d = %+v, want the original bounds", i, got)
		}
	}
}

func TestEnrollLightReportsPriority(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	view := enrollTestLight(t, r, "sun", 300, 7)
	want := impl.LightView{LightID: "sun", Radius: 300, Priority: 7}
	if view != want {
		t.Fatalf("EnrollLight = %+v, want %+v", view, want)
	}
	stored, ok := r.LightInfo("sun")
	if !ok || stored != want {
		t.Fatalf("LightInfo = %+v/%v, want the enrolled light", stored, ok)
	}
	list := r.ListLights()
	if len(list) != 1 || list[0] != want {
		t.Fatalf("ListLights() = %+v, want the enrolled light", list)
	}
	if stats := r.Stats(); stats.Lights != 1 || stats.Enrolls != 1 {
		t.Fatalf("Stats() = %+v, want one enrolled light", stats)
	}
}

func TestEnrollRejectsInvalidAndDuplicate(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	if _, err := r.EnrollLight("", 10, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty light id = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.EnrollLight("sun", 0, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero radius = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.EnrollLight("sun", -5, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative radius = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.EnrollLight("sun", 10, -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative priority = %v, want ErrInvalidArgument", err)
	}
	original := enrollTestLight(t, r, "sun", 300, 7)
	if _, err := r.EnrollLight("sun", 10, 1); !errors.Is(err, impl.ErrLightExists) {
		t.Fatalf("duplicate EnrollLight = %v, want ErrLightExists", err)
	}
	stored, ok := r.LightInfo("sun")
	if !ok || stored != original {
		t.Fatalf("LightInfo = %+v/%v, want the original light", stored, ok)
	}
	if stats := r.Stats(); stats.Lights != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one light and five rejections", stats)
	}
}

func TestOpenCutDropsStaleCandidates(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	enrollTestLight(t, r, "sun", 300, 7)
	enrollTestLight(t, r, "lamp", 30, 2)
	first := openTestCut(t, r, 1)
	if first.Dropped != 0 {
		t.Fatalf("first OpenCut = %+v, want no dropped tickets", first)
	}
	publishTestCandidate(t, r, 0, "sun")
	publishTestCandidate(t, r, 1, "lamp")
	second := openTestCut(t, r, 2)
	if second.Dropped != 2 {
		t.Fatalf("second OpenCut = %+v, want two dropped tickets", second)
	}
	if cut := r.CurrentCut(); cut != 2 {
		t.Fatalf("CurrentCut() = %d, want 2", cut)
	}
	if depth, _, ok := r.ClusterDepth(0); !ok || depth != 0 {
		t.Fatalf("ClusterDepth(0) = %d/%v, want an empty ring", depth, ok)
	}
	if outstanding, ok := r.Outstanding("sun"); !ok || outstanding != 0 {
		t.Fatalf("Outstanding(sun) = %d/%v, want 0", outstanding, ok)
	}
	if stats := r.Stats(); stats.Cuts != 2 || stats.Dropped != 2 || stats.Outstanding != 0 {
		t.Fatalf("Stats() = %+v, want two cuts and two dropped tickets", stats)
	}
}

func TestPublishReportsTicket(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	enrollTestLight(t, r, "sun", 300, 7)
	openTestCut(t, r, 1)
	candidate := publishTestCandidate(t, r, 3, "sun")
	want := impl.CandidateView{ClusterID: 3, LightID: "sun", Cut: 1, Ticket: 1, Priority: 7}
	if candidate != want {
		t.Fatalf("Publish = %+v, want %+v", candidate, want)
	}
	if depth, capacity, ok := r.ClusterDepth(3); !ok || depth != 1 || capacity != 4 {
		t.Fatalf("ClusterDepth(3) = %d/%d/%v, want 1/4/true", depth, capacity, ok)
	}
	queue := r.Candidates(3)
	if len(queue) != 1 || queue[0] != want {
		t.Fatalf("Candidates(3) = %+v, want the published ticket", queue)
	}
	if outstanding, ok := r.Outstanding("sun"); !ok || outstanding != 1 {
		t.Fatalf("Outstanding(sun) = %d/%v, want 1", outstanding, ok)
	}
	light, ok := r.LightInfo("sun")
	if !ok || light.Tickets != 1 || light.Publishes != 1 {
		t.Fatalf("LightInfo = %+v/%v, want one published ticket", light, ok)
	}
	if stats := r.Stats(); stats.Publishes != 1 || stats.Issued != 1 || stats.Outstanding != 1 {
		t.Fatalf("Stats() = %+v, want one ticket", stats)
	}
	if total := r.TicketTotal(); total != 1 {
		t.Fatalf("TicketTotal() = %d, want 1", total)
	}
}

func TestDrainConsumesInOrder(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	for _, id := range []string{"a", "b", "c"} {
		enrollTestLight(t, r, id, 10, 1)
	}
	openTestCut(t, r, 1)
	for _, id := range []string{"a", "b", "c"} {
		publishTestCandidate(t, r, 0, id)
	}
	drained, err := r.Drain(0, 1, 2)
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	want := impl.DrainView{ClusterID: 0, Cut: 1, Drained: 2, Remaining: 1, Scanned: 2}
	if drained != want {
		t.Fatalf("Drain = %+v, want %+v", drained, want)
	}
	queue := r.Candidates(0)
	if len(queue) != 1 || queue[0].LightID != "c" || queue[0].Ticket != 3 {
		t.Fatalf("Candidates(0) = %+v, want only the third ticket", queue)
	}
	if outstanding, ok := r.Outstanding("a"); !ok || outstanding != 0 {
		t.Fatalf("Outstanding(a) = %d/%v, want 0", outstanding, ok)
	}
	drained, err = r.Drain(0, 1, 3)
	if err != nil {
		t.Fatalf("second Drain: %v", err)
	}
	if drained.Drained != 1 || drained.Remaining != 0 || drained.Scanned != 1 {
		t.Fatalf("second Drain = %+v, want the last ticket", drained)
	}
	drained, err = r.Drain(0, 1, 1)
	if err != nil {
		t.Fatalf("empty Drain: %v", err)
	}
	if drained.Drained != 0 || drained.Remaining != 0 || drained.Scanned != 0 {
		t.Fatalf("empty Drain = %+v, want an empty result", drained)
	}
	if stats := r.Stats(); stats.Drains != 3 || stats.Outstanding != 0 {
		t.Fatalf("Stats() = %+v, want three drains", stats)
	}
}

func TestPeekAndDropCandidate(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	enrollTestLight(t, r, "sun", 300, 7)
	enrollTestLight(t, r, "lamp", 30, 2)
	openTestCut(t, r, 1)
	first := publishTestCandidate(t, r, 0, "sun")
	second := publishTestCandidate(t, r, 0, "lamp")
	head, ok := r.Peek(0)
	if !ok || head != first {
		t.Fatalf("Peek(0) = %+v/%v, want the first ticket", head, ok)
	}
	dropped, err := r.DropCandidate(0, first.Ticket)
	if err != nil {
		t.Fatalf("DropCandidate: %v", err)
	}
	if dropped != first {
		t.Fatalf("DropCandidate = %+v, want %+v", dropped, first)
	}
	head, ok = r.Peek(0)
	if !ok || head != second {
		t.Fatalf("Peek(0) after drop = %+v/%v, want the second ticket", head, ok)
	}
	if _, err := r.DropCandidate(0, first.Ticket); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("second DropCandidate = %v, want ErrTicketMissing", err)
	}
	if _, err := r.DropCandidate(-1, second.Ticket); !errors.Is(err, impl.ErrClusterMissing) {
		t.Fatalf("DropCandidate on a bad cluster = %v, want ErrClusterMissing", err)
	}
	if outstanding, ok := r.Outstanding("sun"); !ok || outstanding != 0 {
		t.Fatalf("Outstanding(sun) = %d/%v, want 0", outstanding, ok)
	}
}

func TestPurgeStaleAndRetireLight(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	enrollTestLight(t, r, "sun", 300, 7)
	enrollTestLight(t, r, "lamp", 30, 2)
	openTestCut(t, r, 1)
	publishTestCandidate(t, r, 0, "sun")
	publishTestCandidate(t, r, 1, "sun")
	openTestCut(t, r, 2)
	if purged := r.PurgeStale(); purged != 0 {
		t.Fatalf("PurgeStale() = %d, want 0 after a cut switch", purged)
	}
	publishTestCandidate(t, r, 0, "lamp")
	if err := r.RetireLight("lamp"); err != nil {
		t.Fatalf("RetireLight: %v", err)
	}
	if queue := r.Candidates(0); len(queue) != 0 {
		t.Fatalf("Candidates(0) = %+v, want the retired light gone", queue)
	}
	if _, ok := r.LightInfo("lamp"); ok {
		t.Fatal("LightInfo still reports the retired light")
	}
	if list := r.ListLights(); len(list) != 1 || list[0].LightID != "sun" {
		t.Fatalf("ListLights() = %+v, want only sun", list)
	}
	if err := r.RetireLight("lamp"); !errors.Is(err, impl.ErrLightMissing) {
		t.Fatalf("second RetireLight = %v, want ErrLightMissing", err)
	}
	if stats := r.Stats(); stats.Retires != 1 || stats.Outstanding != 0 {
		t.Fatalf("Stats() = %+v, want the retired ticket removed", stats)
	}
}

func TestEnrollRejectsLightCap(t *testing.T) {
	cfg := testRingConfig()
	cfg.MaxLights = 2
	r := impl.NewLightCandidateRing(cfg)
	enrollTestLight(t, r, "a", 10, 1)
	enrollTestLight(t, r, "b", 10, 1)
	if _, err := r.EnrollLight("c", 10, 1); !errors.Is(err, impl.ErrLightCap) {
		t.Fatalf("EnrollLight over the cap = %v, want ErrLightCap", err)
	}
	if list := r.ListLights(); len(list) != 2 {
		t.Fatalf("ListLights() = %+v, want two lights", list)
	}
}

func TestPublishRejectsNoCutBadClusterAndUnknown(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	enrollTestLight(t, r, "sun", 300, 7)
	if _, err := r.Publish(0, "sun"); !errors.Is(err, impl.ErrNoCut) {
		t.Fatalf("Publish before a cut = %v, want ErrNoCut", err)
	}
	openTestCut(t, r, 1)
	if _, err := r.Publish(-1, "sun"); !errors.Is(err, impl.ErrClusterMissing) {
		t.Fatalf("negative cluster = %v, want ErrClusterMissing", err)
	}
	if _, err := r.Publish(8, "sun"); !errors.Is(err, impl.ErrClusterMissing) {
		t.Fatalf("cluster past the ring table = %v, want ErrClusterMissing", err)
	}
	if _, err := r.Publish(0, "ghost"); !errors.Is(err, impl.ErrLightMissing) {
		t.Fatalf("publish for an unknown light = %v, want ErrLightMissing", err)
	}
	if depth, _, ok := r.ClusterDepth(0); !ok || depth != 0 {
		t.Fatalf("ClusterDepth(0) = %d/%v, want an empty ring", depth, ok)
	}
	if stats := r.Stats(); stats.Publishes != 0 || stats.Outstanding != 0 {
		t.Fatalf("Stats() = %+v, want no tickets", stats)
	}
}

func TestPublishRejectsDuplicateTicket(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	enrollTestLight(t, r, "sun", 300, 7)
	enrollTestLight(t, r, "lamp", 30, 2)
	openTestCut(t, r, 1)
	first := publishTestCandidate(t, r, 0, "sun")
	if _, err := r.Publish(0, "sun"); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate ticket = %v, want ErrTicketExists", err)
	}
	second := publishTestCandidate(t, r, 1, "sun")
	if second.Ticket == first.Ticket {
		t.Fatalf("Publish reused ticket %d", first.Ticket)
	}
	publishTestCandidate(t, r, 0, "lamp")
	if depth, _, ok := r.ClusterDepth(0); !ok || depth != 2 {
		t.Fatalf("ClusterDepth(0) = %d/%v, want 2", depth, ok)
	}
	if outstanding, ok := r.Outstanding("sun"); !ok || outstanding != 2 {
		t.Fatalf("Outstanding(sun) = %d/%v, want 2", outstanding, ok)
	}
}

func TestDrainRejectsStaleCutAndBudget(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	enrollTestLight(t, r, "sun", 300, 7)
	openTestCut(t, r, 1)
	publishTestCandidate(t, r, 0, "sun")
	if _, err := r.Drain(0, 0, 1); !errors.Is(err, impl.ErrStaleCut) {
		t.Fatalf("drain with cut zero = %v, want ErrStaleCut", err)
	}
	if _, err := r.Drain(0, 2, 1); !errors.Is(err, impl.ErrStaleCut) {
		t.Fatalf("drain with a future cut = %v, want ErrStaleCut", err)
	}
	if _, err := r.Drain(-1, 1, 1); !errors.Is(err, impl.ErrClusterMissing) {
		t.Fatalf("drain on a bad cluster = %v, want ErrClusterMissing", err)
	}
	if _, err := r.Drain(0, 1, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("drain with a zero limit = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.Drain(0, 1, 9); !errors.Is(err, impl.ErrScanBudget) {
		t.Fatalf("drain over the scan budget = %v, want ErrScanBudget", err)
	}
	if depth, _, ok := r.ClusterDepth(0); !ok || depth != 1 {
		t.Fatalf("ClusterDepth(0) = %d/%v, want the ticket untouched", depth, ok)
	}
	if outstanding, ok := r.Outstanding("sun"); !ok || outstanding != 1 {
		t.Fatalf("Outstanding(sun) = %d/%v, want 1", outstanding, ok)
	}
	if stats := r.Stats(); stats.Stale != 2 || stats.Drains != 0 {
		t.Fatalf("Stats() = %+v, want two stale signals and no drain", stats)
	}
}

func TestRingDepthEnforcesCapacity(t *testing.T) {
	cfg := testRingConfig()
	cfg.RingDepth = 2
	r := impl.NewLightCandidateRing(cfg)
	for _, id := range []string{"a", "b", "c"} {
		enrollTestLight(t, r, id, 10, 1)
	}
	openTestCut(t, r, 1)
	publishTestCandidate(t, r, 0, "a")
	publishTestCandidate(t, r, 0, "b")
	if _, err := r.Publish(0, "c"); !errors.Is(err, impl.ErrRingFull) {
		t.Fatalf("Publish over the ring depth = %v, want ErrRingFull", err)
	}
	if depth, capacity, ok := r.ClusterDepth(0); !ok || depth != 2 || capacity != 2 {
		t.Fatalf("ClusterDepth(0) = %d/%d/%v, want 2/2/true", depth, capacity, ok)
	}
	if _, err := r.Drain(0, 1, 1); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	publishTestCandidate(t, r, 0, "c")
	if depth, _, ok := r.ClusterDepth(0); !ok || depth != 2 {
		t.Fatalf("ClusterDepth(0) = %d/%v, want 2 after refill", depth, ok)
	}
}

func TestSetPriorityReportsAndRejects(t *testing.T) {
	r := impl.NewLightCandidateRing(testRingConfig())
	enrollTestLight(t, r, "sun", 300, 7)
	view, err := r.SetPriority("sun", 9)
	if err != nil {
		t.Fatalf("SetPriority: %v", err)
	}
	if view.Priority != 9 {
		t.Fatalf("SetPriority = %+v, want priority 9", view)
	}
	if _, err := r.SetPriority("sun", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative priority = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.SetPriority("ghost", 1); !errors.Is(err, impl.ErrLightMissing) {
		t.Fatalf("priority for an unknown light = %v, want ErrLightMissing", err)
	}
	openTestCut(t, r, 1)
	candidate := publishTestCandidate(t, r, 0, "sun")
	if candidate.Priority != 9 {
		t.Fatalf("Publish priority = %d, want the updated priority 9", candidate.Priority)
	}
}

func TestExportLoadRestoresRingState(t *testing.T) {
	src := impl.NewLightCandidateRing(testRingConfig())
	enrollTestLight(t, src, "sun", 300, 7)
	enrollTestLight(t, src, "lamp", 30, 2)
	openTestCut(t, src, 1)
	publishTestCandidate(t, src, 0, "sun")
	publishTestCandidate(t, src, 1, "lamp")
	second := openTestCut(t, src, 2)
	if second.Dropped != 2 {
		t.Fatalf("second OpenCut = %+v, want two dropped tickets", second)
	}
	publishTestCandidate(t, src, 0, "sun")
	data, err := src.ExportRing()
	if err != nil {
		t.Fatalf("ExportRing: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportRing returned an empty payload")
	}

	dst := impl.NewLightCandidateRing(impl.RingConfig{MaxLights: 1, ClusterCount: 1, RingDepth: 1, MaxScanPerDrain: 1})
	if err := dst.LoadRing(data); err != nil {
		t.Fatalf("LoadRing: %v", err)
	}
	if got := dst.Limits(); got != testRingConfig() {
		t.Fatalf("Limits() after load = %+v, want %+v", got, testRingConfig())
	}
	if cut := dst.CurrentCut(); cut != 2 {
		t.Fatalf("CurrentCut() after load = %d, want 2", cut)
	}
	queue := dst.Candidates(0)
	if len(queue) != 1 || queue[0].LightID != "sun" || queue[0].Cut != 2 {
		t.Fatalf("Candidates(0) after load = %+v, want the cut two ticket", queue)
	}
	if outstanding, ok := dst.Outstanding("sun"); !ok || outstanding != 1 {
		t.Fatalf("Outstanding(sun) after load = %d/%v, want 1", outstanding, ok)
	}
	publishTestCandidate(t, dst, 0, "lamp")
	drained, err := dst.Drain(0, 2, 2)
	if err != nil {
		t.Fatalf("Drain after load: %v", err)
	}
	if drained.Drained != 2 || drained.Remaining != 0 {
		t.Fatalf("Drain after load = %+v, want two tickets", drained)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{nil, {}, []byte("not-a-ring-ledger"), data[:len(data)/2], corrupt}
	for i, payload := range bad {
		if err := dst.LoadRing(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadRing(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if cut := dst.CurrentCut(); cut != 2 {
			t.Fatalf("CurrentCut() after rejected payload %d = %d, want 2", i, cut)
		}
		if _, ok := dst.LightInfo("lamp"); !ok {
			t.Fatalf("rejected payload %d dropped the enrolled lights", i)
		}
	}
}

func TestConcurrentPublishesOnSeparateClusters(t *testing.T) {
	cfg := testRingConfig()
	cfg.MaxLights = 8
	r := impl.NewLightCandidateRing(cfg)
	ids := []string{"l1", "l2", "l3", "l4"}
	for _, id := range ids {
		enrollTestLight(t, r, id, 10, 1)
	}
	openTestCut(t, r, 1)
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(index int, light string) {
			defer wg.Done()
			_, errs[index] = r.Publish(index, light)
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("Publish(%d,%q) failed: %v", i, id, errs[i])
		}
		if depth, _, ok := r.ClusterDepth(i); !ok || depth != 1 {
			t.Fatalf("ClusterDepth(%d) = %d/%v, want 1", i, depth, ok)
		}
		if outstanding, ok := r.Outstanding(id); !ok || outstanding != 1 {
			t.Fatalf("Outstanding(%q) = %d/%v, want 1", id, outstanding, ok)
		}
	}
	if stats := r.Stats(); stats.Publishes != 4 || stats.Outstanding != 4 {
		t.Fatalf("Stats() = %+v, want four tickets", stats)
	}
}

func TestWideDrainMeetsScanBudget(t *testing.T) {
	const (
		scanBudget = 3072
		memoryCap  = 144 << 20
		p99Cap     = 5 * time.Millisecond
	)
	for _, total := range []int{50000, 100000} {
		cfg := impl.RingConfig{
			MaxLights:       total,
			ClusterCount:    1,
			RingDepth:       total + 4000,
			MaxScanPerDrain: scanBudget,
		}
		r := impl.NewLightCandidateRing(cfg)
		openTestCut(t, r, 1)
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			id := "l" + strconv.Itoa(i)
			if _, err := r.EnrollLight(id, 10, i%8); err != nil {
				t.Fatalf("%d tickets: EnrollLight(%q): %v", total, id, err)
			}
			if _, err := r.Publish(0, id); err != nil {
				t.Fatalf("%d tickets: Publish(%q): %v", total, id, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > memoryCap {
			t.Fatalf("%d tickets use %d bytes, want at most %d", total, used, int64(memoryCap))
		}

		for i := 0; i < 200; i++ {
			if _, err := r.Drain(0, 1, 1); err != nil {
				t.Fatalf("%d tickets: warm-up Drain: %v", total, err)
			}
		}
		const probes = 2000
		latencies := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			drained, err := r.Drain(0, 1, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Drain probe: %v", total, err)
			}
			if drained.Scanned <= 0 || drained.Scanned > scanBudget {
				t.Fatalf("%d tickets: probe drained %d records, want 1..%d", total, drained.Scanned, scanBudget)
			}
			if drained.Remaining != total-201-i {
				t.Fatalf("%d tickets: Remaining = %d, want %d", total, drained.Remaining, total-201-i)
			}
			latencies = append(latencies, elapsed)
		}
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p99 := latencies[len(latencies)*99/100-1]
		if p99 > p99Cap {
			t.Fatalf("%d tickets p99 drain = %v, want at most %v", total, p99, p99Cap)
		}
		if scans := r.Scans(); scans != 1 {
			t.Fatalf("%d tickets: Scans() = %d, want 1", total, scans)
		}
		if stats := r.Stats(); stats.Outstanding != total-2200 {
			t.Fatalf("%d tickets: Stats() = %+v, want %d outstanding", total, stats, total-2200)
		}
	}
}

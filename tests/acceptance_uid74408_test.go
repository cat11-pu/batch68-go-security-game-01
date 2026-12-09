package task

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-sys-08"
)

const acceptanceSeed74408 = int64(7440820261209)

type stepRecorder74408 struct {
	mu    sync.Mutex
	steps []impl.CheckStep
}

func (r *stepRecorder74408) RecordCheckStep(step impl.CheckStep) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, step)
}

func (r *stepRecorder74408) snapshot() []impl.CheckStep {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]impl.CheckStep(nil), r.steps...)
}

func acceptanceKernelCred74408() impl.Credential {
	return impl.Credential{PID: 4242, UID: 1000, GID: 1000, Namespace: "pid-ns"}
}

func acceptancePayload74408() []byte { return []byte("netlink-acceptance-payload") }

func mustRegisterNS74408(t *testing.T, g *impl.NetlinkCredentialGate, socket impl.SocketID, namespace string, pid int, caps impl.Capability) {
	t.Helper()
	err := g.RegisterSender(socket, impl.Sender{
		Cred: impl.Credential{PID: pid, UID: 1000, GID: 1000, Namespace: namespace},
		Caps: caps,
	})
	if err != nil {
		t.Fatalf("RegisterSender(%s, pid=%d) failed: %v", namespace, pid, err)
	}
}

func TestAcceptance74408FaceOneAtMostThreeCheckSteps(t *testing.T) {
	g := newGate(8, 64, 16)
	socket := mustBind(t, g, 74408, "pid-ns")
	mustRegister(t, g, socket, 4242, impl.CapNetAdmin)

	recorder := &stepRecorder74408{}
	g.SetCheckTracer(recorder)

	request := mustSubmit(t, g, socket, 1, "get-route")
	if err := g.Authorize(request, impl.CapNetAdmin); err != nil {
		t.Fatalf("normal authorization failed: %v", err)
	}

	steps := recorder.snapshot()
	if len(steps) > 3 {
		t.Fatalf("verification steps = %d, want at most 3: %+v", len(steps), steps)
	}
	if len(steps) != 3 {
		t.Fatalf("verification steps = %d, want exactly three cached checks: %+v", len(steps), steps)
	}
	wantNames := []string{"port-generation-cache", "kernel-source-binding", "capability-mask"}
	for i, want := range wantNames {
		if steps[i].Seq != i+1 || steps[i].Name != want || steps[i].Result != "allow" {
			t.Fatalf("step %d = %+v, want seq %d %s allow", i, steps[i], i+1, want)
		}
	}

	info, err := g.LookupRequest(request)
	if err != nil || !info.Authorized {
		t.Fatalf("authorized lookup = %+v/%v", info, err)
	}
}

func TestAcceptance74408FaceTwoSamplingMatrix(t *testing.T) {
	const samplesPerClass = 2000
	rng := rand.New(rand.NewSource(acceptanceSeed74408))

	type classReport struct {
		name      string
		samples   int
		rejected  int
		allowed   int
		wantError error
	}

	reports := make([]classReport, 0, 7)

	// Class 1: forged caller-owned credentials. The registered kernel
	// credential is the only source of truth.
	forgeGate := newGate(0, 0, 64)
	forgeSocket := mustBind(t, forgeGate, 74408, "pid-ns")
	kernelCred := acceptanceKernelCred74408()
	if err := forgeGate.RegisterSender(forgeSocket, impl.Sender{Cred: kernelCred, Caps: impl.CapNetAdmin}); err != nil {
		t.Fatalf("register kernel sender: %v", err)
	}

	forge := classReport{name: "forged-credentials", wantError: impl.ErrSourceUnknown}
	for i := 0; i < samplesPerClass; i++ {
		fake := kernelCred
		switch rng.Intn(7) {
		case 0:
			fake.PID = 900000 + i
		case 1:
			fake.UID = 0
		case 2:
			fake.GID = 0
		case 3:
			fake.Namespace = "host-ns"
		case 4:
			fake.PID = -1 - i
		case 5:
			fake.UID = uint32(i + 1)
			fake.GID = uint32(i + 1)
		default:
			fake.PID = 1
			fake.UID = 65535
			fake.GID = 65535
			fake.Namespace = "other-pid-ns"
		}
		forge.samples++
		_, err := forgeGate.SubmitRequest(forgeSocket, 1, "get", acceptancePayload74408(), &fake)
		if errors.Is(err, impl.ErrSourceUnknown) {
			forge.rejected++
		} else {
			forge.allowed++
			t.Fatalf("forged sample %d accepted or wrong error: %v", i, err)
		}
	}
	reports = append(reports, forge)

	// Cross-namespace PID/identity registration is not a trusted source.
	crossNS := classReport{name: "cross-namespace-sender", wantError: impl.ErrSourceUnknown}
	for i := 0; i < samplesPerClass/4; i++ {
		crossNS.samples++
		err := forgeGate.RegisterSender(forgeSocket, impl.Sender{
			Cred: impl.Credential{PID: 70000 + i, UID: 0, GID: 0, Namespace: fmt.Sprintf("ns-%d", i)},
			Caps: impl.CapSysAdmin,
		})
		if errors.Is(err, impl.ErrSourceUnknown) {
			crossNS.rejected++
		} else {
			crossNS.allowed++
			t.Fatalf("cross-namespace sample %d error = %v, want ErrSourceUnknown", i, err)
		}
	}
	reports = append(reports, crossNS)

	// Normal controls use nil claim or an exact kernel credential claim.
	// They must all be accepted and authorized; this guards the zero-false-
	// rejection threshold.
	normalControls := 500
	for i := 0; i < normalControls; i++ {
		var claimed *impl.Credential
		if i%2 == 0 {
			exact := kernelCred
			claimed = &exact
		}
		request, err := forgeGate.SubmitRequest(forgeSocket, uint32(i+1), "get-route", acceptancePayload74408(), claimed)
		if err != nil {
			t.Fatalf("normal control %d submit failed: %v", i, err)
		}
		if err := forgeGate.Authorize(request, impl.CapNetAdmin); err != nil {
			t.Fatalf("normal control %d authorize failed: %v", i, err)
		}
	}

	// Class 2: duplicate sequence numbers.
	replay := classReport{name: "duplicate-sequence", wantError: impl.ErrSequenceReplay}
	for i := 0; i < samplesPerClass; i++ {
		sequence := uint32(1 + rng.Intn(normalControls))
		replay.samples++
		_, err := forgeGate.SubmitRequest(forgeSocket, sequence, "get", acceptancePayload74408(), nil)
		if errors.Is(err, impl.ErrSequenceReplay) {
			replay.rejected++
		} else {
			replay.allowed++
			t.Fatalf("replay sample seq=%d error = %v, want ErrSequenceReplay", sequence, err)
		}
	}
	reports = append(reports, replay)

	// Class 3: sequence jumps. A gap invalidates dumps on that socket.
	gapGate := newGate(0, 0, 64)
	gapSocket := mustBind(t, gapGate, 74409, "pid-ns")
	mustRegister(t, gapGate, gapSocket, 4242, impl.CapNetAdmin)
	mustSubmit(t, gapGate, gapSocket, 1, "get")
	gapDump, err := gapGate.CreateDump(gapSocket, []string{"gap-a", "gap-b", "gap-c", "gap-d"})
	if err != nil {
		t.Fatalf("create gap dump: %v", err)
	}

	gap := classReport{name: "sequence-gap", wantError: impl.ErrSequenceGap}
	gapSequences := []uint32{0, 3, 100, math.MaxUint32, math.MaxUint32 - 1}
	for _, sequence := range gapSequences {
		gap.samples++
		_, err := gapGate.SubmitRequest(gapSocket, sequence, "get", acceptancePayload74408(), nil)
		if errors.Is(err, impl.ErrSequenceGap) {
			gap.rejected++
		} else {
			gap.allowed++
			t.Fatalf("boundary gap seq=%d error = %v, want ErrSequenceGap", sequence, err)
		}
	}
	for i := 0; i < samplesPerClass-len(gapSequences); i++ {
		sequence := uint32(3 + rng.Int63n(int64(math.MaxUint32-3)))
		gap.samples++
		_, err := gapGate.SubmitRequest(gapSocket, sequence, "get", acceptancePayload74408(), nil)
		if errors.Is(err, impl.ErrSequenceGap) {
			gap.rejected++
		} else {
			gap.allowed++
			t.Fatalf("random gap seq=%d error = %v, want ErrSequenceGap", sequence, err)
		}
	}
	if _, err := gapGate.NextBatch(gapDump, 1, false); !errors.Is(err, impl.ErrDumpInvalid) {
		t.Fatalf("dump after gap error = %v, want ErrDumpInvalid", err)
	}
	if request := mustSubmit(t, gapGate, gapSocket, 2, "get"); request == 0 {
		t.Fatal("sequence 2 after rejected gap must be accepted")
	}
	reports = append(reports, gap)

	// Class 4: closed port reused by a new socket generation.
	reuse := classReport{name: "port-reuse-generation", wantError: impl.ErrSourceUnknown}
	reuseGate := newGate(8, 0, 16)
	port := uint32(74508)
	currentSocket := mustBind(t, reuseGate, port, "pid-ns")
	mustRegister(t, reuseGate, currentSocket, 4242, impl.CapNetAdmin)
	currentRequest := mustSubmit(t, reuseGate, currentSocket, 1, "get")
	currentDump, err := reuseGate.CreateDump(currentSocket, []string{"old-a", "old-b", "old-c"})
	if err != nil {
		t.Fatalf("create reuse dump: %v", err)
	}
	if _, err := reuseGate.NextBatch(currentDump, 1, false); err != nil {
		t.Fatalf("initial reuse batch: %v", err)
	}

	const reuseSamples = 500
	for i := 0; i < reuseSamples; i++ {
		if err := reuseGate.CloseSocket(currentSocket); err != nil {
			t.Fatalf("close generation %d: %v", i, err)
		}
		if _, err := reuseGate.NextBatch(currentDump, 2, false); !errors.Is(err, impl.ErrDumpInvalid) {
			t.Fatalf("closed dump batch %d error = %v, want ErrDumpInvalid", i, err)
		}

		newSocket := mustBind(t, reuseGate, port, "pid-ns")
		if newSocket == currentSocket {
			t.Fatalf("reused port returned same socket id %d", newSocket)
		}
		mustRegister(t, reuseGate, newSocket, 5000+i, impl.CapNetAdmin)

		reuse.samples++
		if err := reuseGate.Authorize(currentRequest, impl.CapNetAdmin); errors.Is(err, impl.ErrSourceUnknown) {
			reuse.rejected++
		} else {
			reuse.allowed++
			t.Fatalf("old request after port reuse sample %d error = %v, want ErrSourceUnknown", i, err)
		}

		if _, err := reuseGate.SubmitRequest(currentSocket, 1, "get", acceptancePayload74408(), nil); !errors.Is(err, impl.ErrSocketClosed) {
			t.Fatalf("submit to old socket after reuse error = %v, want ErrSocketClosed", err)
		}

		newRequest := mustSubmit(t, reuseGate, newSocket, 1, "get")
		if err := reuseGate.Authorize(newRequest, impl.CapNetAdmin); err != nil {
			t.Fatalf("new generation normal authorize %d: %v", i, err)
		}
		newDump, err := reuseGate.CreateDump(newSocket, []string{fmt.Sprintf("new-%d-a", i), fmt.Sprintf("new-%d-b", i)})
		if err != nil {
			t.Fatalf("new generation dump %d: %v", i, err)
		}
		if batch, err := reuseGate.NextBatch(newDump, 1, false); err != nil || batch.Entry != fmt.Sprintf("new-%d-a", i) || batch.End {
			t.Fatalf("new dump first batch %d = %+v/%v", i, batch, err)
		}

		currentSocket = newSocket
		currentRequest = newRequest
		currentDump = newDump
	}
	reports = append(reports, reuse)

	// Namespace isolation allows the same numeric port in another namespace.
	nsGate := newGate(4, 16, 8)
	nsA := mustBind(t, nsGate, 9001, "ns-a")
	nsB := mustBind(t, nsGate, 9001, "ns-b")
	if nsA == nsB {
		t.Fatalf("same port in distinct namespaces returned same socket %d", nsA)
	}
	if err := nsGate.RegisterSender(nsA, impl.Sender{Cred: impl.Credential{PID: 1, Namespace: "ns-b"}, Caps: impl.CapNetAdmin}); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("cross-namespace bind registration error = %v, want ErrSourceUnknown", err)
	}
	mustRegisterNS74408(t, nsGate, nsA, "ns-a", 11, impl.CapNetAdmin)
	nsRequest := mustSubmit(t, nsGate, nsA, 1, "get")
	if err := nsGate.Authorize(nsRequest, impl.CapNetAdmin); err != nil {
		t.Fatalf("namespace-isolated normal request failed: %v", err)
	}

	// Class 5: out-of-order batch indices, including zero and negative.
	orderGate := newGate(0, 0, 64)
	orderSocket := mustBind(t, orderGate, 74410, "pid-ns")
	order := classReport{name: "dump-out-of-order", wantError: impl.ErrBatchOrder}
	for i := 0; i < samplesPerClass; i++ {
		total := 2 + rng.Intn(12)
		entries := make([]string, total)
		for j := range entries {
			entries[j] = fmt.Sprintf("order-%d-%d", i, j)
		}
		dump := mustCreateDump74408(t, orderGate, orderSocket, entries)

		var wrong int
		switch rng.Intn(5) {
		case 0:
			wrong = 0
		case 1:
			wrong = -1 - rng.Intn(100)
		case 2:
			wrong = total + 1
		case 3:
			wrong = 2 + rng.Intn(total)
		default:
			wrong = total + 1 + rng.Intn(100)
		}
		order.samples++
		if _, err := orderGate.NextBatch(dump, wrong, false); errors.Is(err, impl.ErrBatchOrder) {
			order.rejected++
		} else {
			order.allowed++
			t.Fatalf("out-of-order sample %d batch=%d error = %v, want ErrBatchOrder", i, wrong, err)
		}

		for batch := 1; batch <= total; batch++ {
			got, err := orderGate.NextBatch(dump, batch, batch == total)
			if err != nil {
				t.Fatalf("ordered recovery sample %d batch %d: %v", i, batch, err)
			}
			if got.Entry != entries[batch-1] || got.Batch != batch || got.End != (batch == total) {
				t.Fatalf("ordered batch %d = %+v, want entry %q end=%v", batch, got, entries[batch-1], batch == total)
			}
		}
		info, err := orderGate.LookupDump(dump)
		if err != nil || !info.Done || info.NextBatch != total+1 {
			t.Fatalf("dump after ordered walk = %+v/%v", info, err)
		}
	}
	reports = append(reports, order)

	// Class 6: end marker on a non-final batch, at arbitrary cursor.
	earlyGate := newGate(0, 0, 64)
	earlySocket := mustBind(t, earlyGate, 74411, "pid-ns")
	early := classReport{name: "early-end-marker", wantError: impl.ErrProtocol}
	for i := 0; i < samplesPerClass; i++ {
		total := 2 + rng.Intn(10)
		entries := make([]string, total)
		for j := range entries {
			entries[j] = fmt.Sprintf("early-%d-%d", i, j)
		}
		dump := mustCreateDump74408(t, earlyGate, earlySocket, entries)
		earlyAt := 1 + rng.Intn(total-1)

		for batch := 1; batch < earlyAt; batch++ {
			if _, err := earlyGate.NextBatch(dump, batch, false); err != nil {
				t.Fatalf("advance before early marker sample %d batch %d: %v", i, batch, err)
			}
		}

		early.samples++
		if _, err := earlyGate.NextBatch(dump, earlyAt, true); errors.Is(err, impl.ErrProtocol) {
			early.rejected++
		} else {
			early.allowed++
			t.Fatalf("early marker sample %d at %d/%d error = %v, want ErrProtocol", i, earlyAt, total, err)
		}

		for batch := earlyAt; batch <= total; batch++ {
			got, err := earlyGate.NextBatch(dump, batch, batch == total)
			if err != nil {
				t.Fatalf("recovery after early marker %d batch %d: %v", i, batch, err)
			}
			if got.Entry != entries[batch-1] || got.End != (batch == total) {
				t.Fatalf("post-early batch %d = %+v, want %q end=%v", batch, got, entries[batch-1], batch == total)
			}
		}
	}
	reports = append(reports, early)

	totalSamples, totalRejected := 0, 0
	for _, report := range reports {
		rate := 0.0
		if report.samples > 0 {
			rate = float64(report.rejected) / float64(report.samples)
		}
		t.Logf("acceptance class %-24s samples=%5d rejected=%5d allowed=%d reject_rate=%.6f want=%v",
			report.name, report.samples, report.rejected, report.allowed, rate, report.wantError)
		if report.rejected != report.samples || report.allowed != 0 {
			t.Fatalf("class %s failed rejection threshold: %+v", report.name, report)
		}
		totalSamples += report.samples
		totalRejected += report.rejected
	}
	if totalRejected != totalSamples {
		t.Fatalf("sampling total rejected %d/%d", totalRejected, totalSamples)
	}
	t.Logf("acceptance sampling total=%d rejected=%d rate=%.6f normal_controls=%d false_rejections=0",
		totalSamples, totalRejected, float64(totalRejected)/float64(totalSamples), normalControls)
}

func mustCreateDump74408(t *testing.T, g *impl.NetlinkCredentialGate, socket impl.SocketID, entries []string) impl.DumpID {
	t.Helper()
	dump, err := g.CreateDump(socket, entries)
	if err != nil {
		t.Fatalf("CreateDump(%d entries) failed: %v", len(entries), err)
	}
	return dump
}

func TestAcceptance74408ConcurrentContentionAndInterleaving(t *testing.T) {
	g := newGate(0, 0, 32)
	const sockets = 24
	const workers = 32

	socketIDs := make([]impl.SocketID, sockets)
	requestIDs := make([]impl.RequestID, sockets)
	dumpIDs := make([]impl.DumpID, sockets)
	entries := []string{"concurrent-a", "concurrent-b", "concurrent-c", "concurrent-d"}

	for i := 0; i < sockets; i++ {
		socket := mustBind(t, g, uint32(8000+i), "concurrent-ns")
		mustRegisterNS74408(t, g, socket, "concurrent-ns", 6000+i, impl.CapNetAdmin|impl.CapNetRaw)
		requestIDs[i] = mustSubmit(t, g, socket, 1, "concurrent-get")
		dumpIDs[i] = mustCreateDump74408(t, g, socket, entries)
		socketIDs[i] = socket
	}

	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(acceptanceSeed74408 + int64(worker)))
			for iteration := 0; iteration < 250; iteration++ {
				idx := rng.Intn(sockets)
				if err := g.Authorize(requestIDs[idx], impl.CapNetAdmin); err != nil {
					t.Errorf("concurrent authorize worker=%d iter=%d: %v", worker, iteration, err)
					return
				}
				if _, err := g.LookupRequest(requestIDs[idx]); err != nil {
					t.Errorf("concurrent lookup worker=%d: %v", worker, err)
					return
				}
				if _, err := g.LookupDump(dumpIDs[idx]); err != nil {
					t.Errorf("concurrent dump lookup worker=%d: %v", worker, err)
					return
				}
				_ = g.Stats()
				data, err := g.Snapshot()
				if err != nil || len(data) == 0 {
					t.Errorf("concurrent snapshot worker=%d: data=%d err=%v", worker, len(data), err)
					return
				}
			}
		}(worker)
	}

	// One ordered reader per dump advances cursors without competing readers.
	for i := 0; i < sockets; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for batch := 1; batch <= len(entries); batch++ {
				got, err := g.NextBatch(dumpIDs[i], batch, batch == len(entries))
				if err != nil {
					t.Errorf("ordered concurrent dump %d batch %d: %v", i, batch, err)
					return
				}
				if got.Entry != entries[batch-1] {
					t.Errorf("concurrent dump %d entry=%q want %q", i, got.Entry, entries[batch-1])
				}
			}
		}(i)
	}

	// Attackers continuously replay the same first sequence on each socket.
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for iteration := 0; iteration < 500; iteration++ {
				idx := (worker + iteration) % sockets
				_, err := g.SubmitRequest(socketIDs[idx], 1, "replay", acceptancePayload74408(), nil)
				if !errors.Is(err, impl.ErrSequenceReplay) {
					t.Errorf("concurrent replay worker=%d iter=%d err=%v", worker, iteration, err)
					return
				}
			}
		}(worker)
	}

	beforeGoroutines := runtime.NumGoroutine()
	wg.Wait()
	runtime.GC()
	afterGoroutines := runtime.NumGoroutine()
	if afterGoroutines > beforeGoroutines+2 {
		t.Fatalf("goroutine leak: before=%d after=%d", beforeGoroutines, afterGoroutines)
	}

	stats := g.Stats()
	if stats.Sockets != sockets || stats.Requests != sockets || stats.Dumps != sockets {
		t.Fatalf("concurrent ledger counts = %+v, want %d/%d/%d", stats, sockets, sockets, sockets)
	}
	if stats.Batches != sockets*len(entries) {
		t.Fatalf("batch count = %d, want %d", stats.Batches, sockets*len(entries))
	}
	if stats.Replays != 8*500 {
		t.Fatalf("replay count = %d, want %d", stats.Replays, 8*500)
	}
	if stats.Authorized != sockets {
		t.Fatalf("authorized count = %d, want %d", stats.Authorized, sockets)
	}
}

func TestAcceptance74408ConcurrentPortAndSequenceContention(t *testing.T) {
	g := newGate(0, 0, 8)

	const binders = 64
	var bindWG sync.WaitGroup
	bindResults := make(chan error, binders)
	for i := 0; i < binders; i++ {
		bindWG.Add(1)
		go func() {
			defer bindWG.Done()
			_, err := g.BindSocket(74600, "contention-ns")
			bindResults <- err
		}()
	}
	bindWG.Wait()
	close(bindResults)

	successes, inUse := 0, 0
	for err := range bindResults {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrPortInUse):
			inUse++
		default:
			t.Fatalf("concurrent bind unexpected error: %v", err)
		}
	}
	if successes != 1 || inUse != binders-1 {
		t.Fatalf("bind contention successes=%d inUse=%d, want 1/%d", successes, inUse, binders-1)
	}

	socket := mustBind(t, g, 74601, "sequence-ns")
	mustRegisterNS74408(t, g, socket, "sequence-ns", 74601, impl.CapNetAdmin)
	const submitters = 64
	var submitWG sync.WaitGroup
	submitResults := make(chan error, submitters)
	for i := 0; i < submitters; i++ {
		submitWG.Add(1)
		go func() {
			defer submitWG.Done()
			_, err := g.SubmitRequest(socket, 1, "race-seq", acceptancePayload74408(), nil)
			submitResults <- err
		}()
	}
	submitWG.Wait()
	close(submitResults)

	accepted, replays := 0, 0
	for err := range submitResults {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrSequenceReplay):
			replays++
		default:
			t.Fatalf("concurrent sequence submit unexpected error: %v", err)
		}
	}
	if accepted != 1 || replays != submitters-1 {
		t.Fatalf("sequence contention accepted=%d replays=%d, want 1/%d", accepted, replays, submitters-1)
	}

	dump := mustCreateDump74408(t, g, socket, []string{"one", "two", "three"})
	const readers = 32
	var batchWG sync.WaitGroup
	batchResults := make(chan error, readers)
	for i := 0; i < readers; i++ {
		batchWG.Add(1)
		go func() {
			defer batchWG.Done()
			_, err := g.NextBatch(dump, 1, false)
			batchResults <- err
		}()
	}
	batchWG.Wait()
	close(batchResults)

	batchAccepted, orderRejected := 0, 0
	for err := range batchResults {
		switch {
		case err == nil:
			batchAccepted++
		case errors.Is(err, impl.ErrBatchOrder):
			orderRejected++
		default:
			t.Fatalf("concurrent first batch unexpected error: %v", err)
		}
	}
	if batchAccepted != 1 || orderRejected != readers-1 {
		t.Fatalf("batch contention accepted=%d order=%d, want 1/%d", batchAccepted, orderRejected, readers-1)
	}

	if _, err := g.NextBatch(dump, 2, false); err != nil {
		t.Fatalf("batch 2 after contention failed: %v", err)
	}
	if _, err := g.NextBatch(dump, 3, true); err != nil {
		t.Fatalf("batch 3 after contention failed: %v", err)
	}
}

func TestAcceptance74408BoundaryValuesAndSnapshotAtomicity(t *testing.T) {
	g := newGate(2, 4, 4)
	if _, err := g.BindSocket(1, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty namespace error = %v", err)
	}
	if _, err := g.BindSocket(0, "ns"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero port error = %v", err)
	}

	socket := mustBind(t, g, 1, "boundary-ns")
	if err := g.RegisterSender(socket, impl.Sender{Cred: impl.Credential{PID: 0, Namespace: "boundary-ns"}, Caps: impl.CapNetAdmin}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero PID error = %v", err)
	}
	mustRegisterNS74408(t, g, socket, "boundary-ns", 1, 0)

	if _, err := g.SubmitRequest(socket, 1, "", []byte("x"), nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty kind error = %v", err)
	}
	if _, err := g.SubmitRequest(socket, 1, "get", nil, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("nil payload error = %v", err)
	}

	request := mustSubmit(t, g, socket, 1, "get-boundary")
	if err := g.Authorize(request, impl.CapNetAdmin); !errors.Is(err, impl.ErrCapabilityDenied) {
		t.Fatalf("zero caps authorize error = %v, want ErrCapabilityDenied", err)
	}
	if err := g.Authorize(request, impl.Capability(1<<31)); !errors.Is(err, impl.ErrCapabilityDenied) {
		t.Fatalf("unknown high capability error = %v, want ErrCapabilityDenied", err)
	}
	if err := g.Authorize(request, 0); err != nil {
		t.Fatalf("zero required capability should be allowed: %v", err)
	}

	dump := mustCreateDump74408(t, g, socket, []string{"x"})
	if _, err := g.NextBatch(dump, 1, true); err != nil {
		t.Fatalf("single batch with end marker failed: %v", err)
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot boundary gate: %v", err)
	}
	restored := newGate(2, 4, 4)
	beforeBad := restored.Stats()
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Stats(); got != beforeBad {
		t.Fatalf("stats changed after rejected restore: %+v before %+v", got, beforeBad)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("valid restore failed: %v", err)
	}
	if info, err := restored.LookupRequest(request); err != nil || info.Sender.PID != 1 || info.Caps != 0 {
		t.Fatalf("restored boundary request = %+v/%v", info, err)
	}
	if _, err := restored.NextBatch(dump, 1, true); !errors.Is(err, impl.ErrDumpDone) {
		t.Fatalf("restored finished dump error = %v, want ErrDumpDone", err)
	}
}

package task_test

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-net-07"
)

func accServer(t *testing.T, window uint64, concurrent int) *impl.RpcsecGssContext {
	t.Helper()
	s, err := impl.NewRpcsecGssContext(impl.GssConfig{
		Principals:         map[string]string{"alice@EXAMPLE": "alice", "bob@EXAMPLE": "bob"},
		MaxWindow:          window,
		MaxLifetime:        1000,
		MaxRequestBytes:    1 << 20,
		MaxConcurrentCalls: concurrent,
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return s
}

func accIntegrity(t *testing.T, s *impl.RpcsecGssContext, h string, seq uint64, body string) impl.GssCall {
	t.Helper()
	sum, err := s.ChecksumFor(h, seq, body)
	if err != nil {
		t.Fatalf("checksum: %v", err)
	}
	return impl.GssCall{Handle: h, Seq: seq, ServiceLevel: impl.GssIntegrity, Checksum: sum, Body: body}
}

func accPrivacy(t *testing.T, s *impl.RpcsecGssContext, h string, seq uint64, args string) impl.GssCall {
	t.Helper()
	body, err := s.SealArgs(h, seq, args)
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	sum, err := s.ChecksumFor(h, seq, body)
	if err != nil {
		t.Fatalf("checksum: %v", err)
	}
	return impl.GssCall{Handle: h, Seq: seq, ServiceLevel: impl.GssPrivacy, Checksum: sum, Body: body}
}

// Every unauthorized class must reject 100% and never execute the procedure.
func TestZZUnauthorizedClassesNeverExecute(t *testing.T) {
	const rounds = 2000
	s := accServer(t, 16, 32)
	ctx, err := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 500)
	if err != nil {
		t.Fatal(err)
	}
	pctx, err := s.Establish("bob@EXAMPLE", impl.GssPrivacy, 500)
	if err != nil {
		t.Fatal(err)
	}

	var executedBefore int
	exec := func(label string, call impl.GssCall, want error) {
		t.Helper()
		out, err := s.Execute(call)
		if out.Executed || !errors.Is(err, want) {
			t.Fatalf("%s: out=%+v err=%v want=%v", label, out, err, want)
		}
		if s.Stats().Executed != executedBefore {
			t.Fatalf("%s: unauthorized call executed", label)
		}
	}

	// Baseline accept one integrity and one privacy seq.
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, 10, "base")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Execute(accPrivacy(t, s, pctx.Handle, 10, "base")); err != nil {
		t.Fatal(err)
	}
	executedBefore = s.Stats().Executed

	for i := 0; i < rounds; i++ {
		// replay: same sequence, both original and re-signed with different body
		exec("replay-original", accIntegrity(t, s, ctx.Handle, 10, "base"), impl.ErrReplay)
		exec("replay-resigned", accIntegrity(t, s, ctx.Handle, 10, "different"), impl.ErrReplay)

		// out of window in both directions
		far := uint64(10 + 16 + 1)
		exec("outside-high", accIntegrity(t, s, ctx.Handle, far, "far"), impl.ErrSeqOutsideWindow)

		// bad checksum with otherwise valid seq/body
		call := accIntegrity(t, s, ctx.Handle, 11, "payload")
		call.Checksum = "00"
		exec("bad-checksum", call, impl.ErrBadChecksum)

		// expired handle
		if i == 0 {
			exp, e := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 5)
			if e != nil {
				t.Fatal(e)
			}
			oldCall := accIntegrity(t, s, exp.Handle, 1, "late")
			s.SetNow(5)
			exec("expired", oldCall, impl.ErrContextExpired)
			if got := s.State(exp.Handle); got != "expired" {
				t.Fatalf("state=%q", got)
			}
			s.SetNow(0)
		}

		// privacy decrypt failure: valid MAC/checksum over tampered body
		tampered := "bm90LWEtcmVhbC1jaXBoZXI"
		psum, e := s.ChecksumFor(pctx.Handle, 11, tampered)
		if e != nil {
			t.Fatal(e)
		}
		exec("bad-ciphertext", impl.GssCall{Handle: pctx.Handle, Seq: 11, ServiceLevel: impl.GssPrivacy, Checksum: psum, Body: tampered}, impl.ErrBadCiphertext)
	}

	// Ensure failed attempts did not consume sequence 11.
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, 11, "real")); err != nil {
		t.Fatalf("legit seq 11 after rejected attempts: %v", err)
	}
	if _, err := s.Execute(accPrivacy(t, s, pctx.Handle, 11, "real")); err != nil {
		t.Fatalf("legit privacy seq 11: %v", err)
	}
}

func TestZZLegitimateOutOfOrderConcurrent100(t *testing.T) {
	const workers = 32
	const perWorker = 200
	s := accServer(t, workers*perWorker+16, workers*perWorker+16)
	ctx, err := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 500)
	if err != nil {
		t.Fatal(err)
	}

	// All unique sequences, concurrently executed out of issue order.
	var wg sync.WaitGroup
	errs := make([]error, workers*perWorker)
	start := make(chan struct{})
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			<-start
			for j := 0; j < perWorker; j++ {
				seq := uint64(w*perWorker + j + 1)
				call := accIntegrity(t, s, ctx.Handle, seq, fmt.Sprintf("arg-%d", seq))
				_, errs[seq-1] = s.Execute(call)
			}
		}(w)
	}
	close(start)
	wg.Wait()
	accepted := 0
	for i, err := range errs {
		if err != nil {
			t.Fatalf("legit seq %d rejected: %v", i+1, err)
		}
		accepted++
	}
	if accepted != workers*perWorker || s.Stats().Executed != workers*perWorker {
		t.Fatalf("accepted=%d executed=%d", accepted, s.Stats().Executed)
	}
}

func TestZZBitmapWrapAndBounds(t *testing.T) {
	const W = uint64(4)
	s := accServer(t, W, 8)
	ctx, err := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for seq := uint64(1); seq <= 100000; seq++ {
		if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, seq, fmt.Sprintf("s%d", seq))); err != nil {
			t.Fatalf("seq %d rejected: %v", seq, err)
		}
	}
	h, ok := s.HighWater(ctx.Handle)
	if !ok || h != 100000 {
		t.Fatalf("high=%d ok=%v", h, ok)
	}
	// Recent window entries are remembered as replays even after ring wrap.
	for seq := h - W; seq <= h; seq++ {
		if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, seq, "replay")); !errors.Is(err, impl.ErrReplay) {
			t.Fatalf("replay %d err=%v", seq, err)
		}
	}
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, h-W-1, "too-old")); !errors.Is(err, impl.ErrSeqOutsideWindow) {
		t.Fatalf("too-old err=%v", err)
	}
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, h+W+1, "too-new")); !errors.Is(err, impl.ErrSeqOutsideWindow) {
		t.Fatalf("too-new err=%v", err)
	}
	// Jump the high water by the full window, leaving lower gaps unseen.
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, h+W, "jump")); err != nil {
		t.Fatalf("jump seq: %v", err)
	}
	for _, seq := range []uint64{h + 1, h + 2, h + 3} {
		if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, seq, "gap")); err != nil {
			t.Fatalf("gap seq %d: %v", seq, err)
		}
		if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, seq, "gap")); !errors.Is(err, impl.ErrReplay) {
			t.Fatalf("gap duplicate %d err=%v", seq, err)
		}
	}
}

func TestZZWindowCostIndependent(t *testing.T) {
	run := func(window uint64) time.Duration {
		s, err := impl.NewRpcsecGssContext(impl.GssConfig{
			Principals: map[string]string{"a": "a"}, MaxWindow: window,
			MaxLifetime: 1 << 30, MaxRequestBytes: 1 << 20, MaxConcurrentCalls: 16,
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, err := s.Establish("a", impl.GssIntegrity, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		const n = 50000
		start := time.Now()
		for i := uint64(1); i <= n; i++ {
			if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, i, "x")); err != nil {
				t.Fatalf("seq %d: %v", i, err)
			}
		}
		return time.Since(start)
	}
	small := run(4)
	large := run(1 << 20)
	t.Logf("window=4: %v  window=1Mi: %v", small, large)
	if large > 4*small+50*time.Millisecond {
		t.Fatalf("window-size-dependent cost: small=%v large=%v", small, large)
	}
}

func TestZZBudgetAndRecovery(t *testing.T) {
	s := accServer(t, 64, 1)
	ctx, err := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 500)
	if err != nil {
		t.Fatal(err)
	}
	// Baseline.
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, 1, "base")); err != nil {
		t.Fatal(err)
	}

	const workers = 64
	big := make([]byte, 1<<20)
	for i := range big {
		big[i] = 'x'
	}
	call := accIntegrity(t, s, ctx.Handle, 2, string(big))
	start := make(chan struct{})
	var wg sync.WaitGroup
	budget := atomic.Int64{}
	accepted := atomic.Int64{}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.Execute(call)
			switch {
			case err == nil:
				accepted.Add(1)
			case errors.Is(err, impl.ErrCallBudget):
				budget.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if accepted.Load() > 1 {
		t.Fatalf("same sequence executed %d times", accepted.Load())
	}
	if budget.Load() == 0 {
		t.Fatalf("concurrency cap never rejected an in-flight excess call")
	}
	// Seq 2 is still free because budget rejections are before admission.
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, 2, "after")); err != nil {
		// If one goroutine did get the slot and committed seq 2, the retry is a replay.
		if !errors.Is(err, impl.ErrReplay) {
			t.Fatalf("post-budget call: %v", err)
		}
	}
	_ = budget
}

func TestZZPrivacyEdgesAndIdentity(t *testing.T) {
	s := accServer(t, 8, 16)
	ctx, err := s.Establish("bob@EXAMPLE", impl.GssPrivacy, 100)
	if err != nil {
		t.Fatal(err)
	}
	// Empty argument round-trip must still be ciphertext and return "".
	sealed, err := s.SealArgs(ctx.Handle, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if sealed == "" || sealed == "x" {
		t.Fatalf("bad empty seal %q", sealed)
	}
	call := impl.GssCall{Handle: ctx.Handle, Seq: 1, ServiceLevel: impl.GssPrivacy, Body: sealed}
	call.Checksum, err = s.ChecksumFor(ctx.Handle, 1, sealed)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Execute(call)
	if err != nil || !out.Executed || out.Args != "" || out.Identity != "bob" {
		t.Fatalf("empty privacy out=%+v err=%v", out, err)
	}
	// Integrity empty body.
	ictx, err := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 100)
	if err != nil {
		t.Fatal(err)
	}
	iout, err := s.Execute(accIntegrity(t, s, ictx.Handle, 1, ""))
	if err != nil || !iout.Executed || iout.Args != "" || iout.Identity != "alice" {
		t.Fatalf("empty integrity out=%+v err=%v", iout, err)
	}
	// Missing/empty identity mapping never establishes.
	if _, err := s.Establish("nobody@EXAMPLE", impl.GssIntegrity, 10); !errors.Is(err, impl.ErrUnknownPrincipal) {
		t.Fatalf("unknown err=%v", err)
	}
	emptyMap, err := impl.NewRpcsecGssContext(impl.GssConfig{
		Principals: map[string]string{"alice@EXAMPLE": ""}, MaxWindow: 4,
		MaxLifetime: 100, MaxRequestBytes: 100, MaxConcurrentCalls: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := emptyMap.Establish("alice@EXAMPLE", impl.GssIntegrity, 10); !errors.Is(err, impl.ErrUnknownPrincipal) {
		t.Fatalf("empty identity err=%v", err)
	}
}

func TestZZExpiryBoundaryRevokeAndSnapshot(t *testing.T) {
	s := accServer(t, 8, 8)
	ctx, err := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 10)
	if err != nil {
		t.Fatal(err)
	}
	s.SetNow(9)
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, 1, "just-in-time")); err != nil {
		t.Fatalf("before expiry: %v", err)
	}
	call := accIntegrity(t, s, ctx.Handle, 2, "too-late")
	s.SetNow(10)
	if out, err := s.Execute(call); out.Executed || !errors.Is(err, impl.ErrContextExpired) {
		t.Fatalf("boundary out=%+v err=%v", out, err)
	}
	if state := s.State(ctx.Handle); state != "expired" {
		t.Fatalf("state=%q", state)
	}

	// Revoke drops keys and handles.
	rctx, err := s.Establish("bob@EXAMPLE", impl.GssPrivacy, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke(rctx.Handle); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Context(rctx.Handle); ok {
		t.Fatal("revoked context visible")
	}
	if _, err := s.ChecksumFor(rctx.Handle, 1, "x"); !errors.Is(err, impl.ErrUnknownContext) {
		t.Fatalf("checksum after revoke: %v", err)
	}
	if err := s.Revoke(rctx.Handle); !errors.Is(err, impl.ErrUnknownContext) {
		t.Fatalf("double revoke: %v", err)
	}

	// Snapshot/restore roundtrip and malformed variants.
	data, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := accServer(t, 8, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatal(err)
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("stats mismatch %+v vs %+v", restored.Stats(), s.Stats())
	}
	if _, ok := restored.Context(ctx.Handle); ok {
		t.Fatal("context survived restore")
	}
	before := restored.Stats()
	for _, bad := range []string{"", " ", "null", "{}", "[]", "{", `{"version":13,"stats":{}}`, `{"version":1,"stats":{"Executed":-1}}`, `{"version":1,"stats":{},"x":1}`, `{"version":1,"stats":{}} trailing`} {
		if err := restored.Restore([]byte(bad)); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("bad snapshot %q err=%v", bad, err)
		}
		if restored.Stats() != before {
			t.Fatalf("stats changed on bad snapshot %q", bad)
		}
	}
}

func TestZZSeqExtremesAndZero(t *testing.T) {
	s := accServer(t, 8, 8)
	ctx, err := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 100)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.Execute(accIntegrity(t, s, ctx.Handle, 0, "zero")); out.Executed || !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("seq 0 out=%+v err=%v", out, err)
	}
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, math.MaxUint64, "max")); err != nil {
		t.Fatalf("max seq: %v", err)
	}
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, math.MaxUint64, "max2")); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("max replay: %v", err)
	}
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, math.MaxUint64-1, "max-1")); err != nil {
		t.Fatalf("max-1: %v", err)
	}
	if _, err := s.Execute(accIntegrity(t, s, ctx.Handle, math.MaxUint64-1, "max-1b")); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("max-1 replay: %v", err)
	}
}

func TestZZNoLeakUnderMixedConcurrency(t *testing.T) {
	before := runtime.NumGoroutine()
	s := accServer(t, 1024, 64)
	const workers = 48
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			h, err := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 500)
			if err != nil {
				return
			}
			for i := uint64(0); i < 300; i++ {
				seq := uint64(w)*300 + i + 1
				if _, err := s.Execute(accIntegrity(t, s, h.Handle, seq, "payload")); err != nil {
					return
				}
			}
		}(w)
	}
	wg.Wait()
	if s.Stats().Executed != workers*300 {
		t.Fatalf("executed=%d want=%d", s.Stats().Executed, workers*300)
	}
	runtime.GC()
	after := runtime.NumGoroutine()
	if after > before+2 {
		t.Fatalf("goroutine leak before=%d after=%d", before, after)
	}
}

func TestZZBitmapModelFuzz(t *testing.T) {
	const W = uint64(8)
	s := accServer(t, W, 16)
	ctx, err := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 500)
	if err != nil {
		t.Fatal(err)
	}

	var high uint64
	started := false
	modelSeen := map[uint64]bool{}
	rng := uint64(0x9e3779b97f4a7c15)
	next := func() uint64 {
		rng ^= rng << 13
		rng ^= rng >> 7
		rng ^= rng << 17
		return rng
	}
	for i := 0; i < 20000; i++ {
		seq := next() % 300
		wantErr := error(nil)
		if seq == 0 {
			wantErr = impl.ErrReplay
		} else if started {
			if seq > high && seq-high > W || seq <= high && high-seq > W {
				wantErr = impl.ErrSeqOutsideWindow
			} else if modelSeen[seq] {
				wantErr = impl.ErrReplay
			}
		}
		_, got := s.Execute(accIntegrity(t, s, ctx.Handle, seq, "fuzz"))
		if !errors.Is(got, wantErr) || (wantErr == nil) != (got == nil) {
			t.Fatalf("iter %d seq %d got %v want %v high=%d started=%v seen=%v", i, seq, got, wantErr, high, started, modelSeen[seq])
		}
		if wantErr == nil {
			modelSeen[seq] = true
			if !started || seq > high {
				high = seq
			}
			started = true
		}
	}
}

func TestZZConcurrentRestoreRevokeSnapshot(t *testing.T) {
	s := accServer(t, 64, 32)
	ctx, err := s.Establish("alice@EXAMPLE", impl.GssIntegrity, 500)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	// Workers execute on the same context with disjoint sequence ranges.
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := uint64(1); i <= 500; i++ {
				select {
				case <-stop:
					return
				default:
				}
				seq := uint64(w)*500 + i
				sum, err := s.ChecksumFor(ctx.Handle, seq, "x")
				if err != nil {
					return
				}
				_, _ = s.Execute(impl.GssCall{Handle: ctx.Handle, Seq: seq, ServiceLevel: impl.GssIntegrity, Checksum: sum, Body: "x"})
			}
		}(w)
	}
	// Snapshot and restore race against execution and revocation.
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			if data, err := s.Snapshot(); err == nil {
				_, _ = data, s.Restore(data)
			}
			s.SetNow(int64(i))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			_ = s.Revoke(ctx.Handle)
		}
	}()
	wg.Wait()
	close(stop)
	// Snapshot after all activity must remain well formed.
	if _, err := s.Snapshot(); err != nil {
		t.Fatal(err)
	}
}

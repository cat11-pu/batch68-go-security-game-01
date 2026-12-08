package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-net-07"
)

func newGssServer(t *testing.T) *impl.RpcsecGssContext {
	t.Helper()
	server, err := impl.NewRpcsecGssContext(impl.GssConfig{
		Principals: map[string]string{
			"alice@EXAMPLE": "alice",
			"bob@EXAMPLE":   "bob",
		},
		MaxWindow:          4,
		MaxLifetime:        100,
		MaxRequestBytes:    256,
		MaxConcurrentCalls: 16,
	})
	if err != nil {
		t.Fatalf("new context table: %v", err)
	}
	return server
}

func integrityCall(t *testing.T, server *impl.RpcsecGssContext, handle string, seq uint64, args string) impl.GssCall {
	t.Helper()
	sum, err := server.ChecksumFor(handle, seq, args)
	if err != nil {
		t.Fatalf("checksum for seq %d: %v", seq, err)
	}
	return impl.GssCall{Handle: handle, Seq: seq, ServiceLevel: impl.GssIntegrity, Checksum: sum, Body: args}
}

func TestEstablishBindsPrincipalAndExpiry(t *testing.T) {
	server := newGssServer(t)
	server.SetNow(5)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 30)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	if ctx.Handle == "" || ctx.State != "active" {
		t.Fatalf("context = %+v, want active with handle", ctx)
	}
	if ctx.LocalIdentity != "alice" {
		t.Fatalf("local identity = %q, want alice", ctx.LocalIdentity)
	}
	if ctx.ExpiresAt != 35 {
		t.Fatalf("expiry = %d, want 35", ctx.ExpiresAt)
	}
	if got := server.State(ctx.Handle); got != "active" {
		t.Fatalf("state = %q, want active", got)
	}
	if server.Stats().Established != 1 {
		t.Fatalf("established counter = %d, want 1", server.Stats().Established)
	}
}

func TestEstablishRejectsUnknownPrincipal(t *testing.T) {
	server := newGssServer(t)
	if _, err := server.Establish("carol@EXAMPLE", impl.GssIntegrity, 10); !errors.Is(err, impl.ErrUnknownPrincipal) {
		t.Fatalf("unknown principal err = %v, want ErrUnknownPrincipal", err)
	}
	if server.Stats().Established != 0 {
		t.Fatalf("established counter = %d, want 0", server.Stats().Established)
	}
}

func TestEstablishRejectsBadServiceLevelAndLifetime(t *testing.T) {
	server := newGssServer(t)
	if _, err := server.Establish("alice@EXAMPLE", "sealed", 10); !errors.Is(err, impl.ErrBadServiceLevel) {
		t.Fatalf("bad level err = %v, want ErrBadServiceLevel", err)
	}
	if _, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 101); !errors.Is(err, impl.ErrBadLifetime) {
		t.Fatalf("long lifetime err = %v, want ErrBadLifetime", err)
	}
	if _, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 0); !errors.Is(err, impl.ErrBadLifetime) {
		t.Fatalf("zero lifetime err = %v, want ErrBadLifetime", err)
	}
}

func TestExecuteIntegrityAdvancesHighWater(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 50)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	out, err := server.Execute(integrityCall(t, server, ctx.Handle, 3, "payload-one"))
	if err != nil {
		t.Fatalf("execute first call: %v", err)
	}
	if !out.Executed || out.Args != "payload-one" || out.Identity != "alice" {
		t.Fatalf("outcome = %+v, want executed as alice", out)
	}
	if high, ok := server.HighWater(ctx.Handle); !ok || high != 3 {
		t.Fatalf("high water = %d/%v, want 3", high, ok)
	}
	out, err = server.Execute(integrityCall(t, server, ctx.Handle, 4, "payload-two"))
	if err != nil || !out.Executed {
		t.Fatalf("execute second call = %+v/%v", out, err)
	}
	if server.Stats().Executed != 2 {
		t.Fatalf("executed counter = %d, want 2", server.Stats().Executed)
	}
}

func TestExecuteRejectsReplay(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 50)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	call := integrityCall(t, server, ctx.Handle, 3, "payload")
	if _, err := server.Execute(call); err != nil {
		t.Fatalf("first execute: %v", err)
	}
	out, err := server.Execute(call)
	if !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("replay err = %v, want ErrReplay", err)
	}
	if out.Executed {
		t.Fatal("replayed call must not execute")
	}
	if high, _ := server.HighWater(ctx.Handle); high != 3 {
		t.Fatalf("high water after replay = %d, want 3", high)
	}
	if server.Stats().Replays != 1 {
		t.Fatalf("replay counter = %d, want 1", server.Stats().Replays)
	}
}

func TestExecuteRejectsSequenceOutsideWindow(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 50)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	if _, err := server.Execute(integrityCall(t, server, ctx.Handle, 3, "payload")); err != nil {
		t.Fatalf("baseline execute: %v", err)
	}
	out, err := server.Execute(integrityCall(t, server, ctx.Handle, 8, "too-far"))
	if !errors.Is(err, impl.ErrSeqOutsideWindow) {
		t.Fatalf("far sequence err = %v, want ErrSeqOutsideWindow", err)
	}
	if out.Executed {
		t.Fatal("call outside window must not execute")
	}
	if _, err := server.Execute(integrityCall(t, server, ctx.Handle, 7, "edge")); err != nil {
		t.Fatalf("sequence at window edge: %v", err)
	}
}

func TestExecuteRejectsBadChecksum(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 50)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	call := impl.GssCall{Handle: ctx.Handle, Seq: 1, ServiceLevel: impl.GssIntegrity, Checksum: "bad-checksum", Body: "payload"}
	out, err := server.Execute(call)
	if !errors.Is(err, impl.ErrBadChecksum) {
		t.Fatalf("bad checksum err = %v, want ErrBadChecksum", err)
	}
	if out.Executed {
		t.Fatal("call with bad checksum must not execute")
	}
	if high, ok := server.HighWater(ctx.Handle); !ok || high != 0 {
		t.Fatalf("high water after bad checksum = %d/%v, want 0", high, ok)
	}
	if server.Stats().BadChecksums != 1 {
		t.Fatalf("bad checksum counter = %d, want 1", server.Stats().BadChecksums)
	}
}

func TestExecuteRejectsServiceLevelMismatch(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 50)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	call := integrityCall(t, server, ctx.Handle, 1, "payload")
	call.ServiceLevel = impl.GssPrivacy
	if _, err := server.Execute(call); !errors.Is(err, impl.ErrServiceLevelMismatch) {
		t.Fatalf("level mismatch err = %v, want ErrServiceLevelMismatch", err)
	}
	if _, ok := server.HighWater(ctx.Handle); ok {
		t.Fatal("rejected call must leave the context without a high water")
	}
}

func TestExecuteRejectsExpiredContext(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 10)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	call := integrityCall(t, server, ctx.Handle, 1, "late")
	server.SetNow(10)
	out, err := server.Execute(call)
	if !errors.Is(err, impl.ErrContextExpired) {
		t.Fatalf("expired context err = %v, want ErrContextExpired", err)
	}
	if out.Executed {
		t.Fatal("expired context must not execute")
	}
	if got := server.State(ctx.Handle); got != "expired" {
		t.Fatalf("state = %q, want expired", got)
	}
	if server.Stats().Expired != 1 {
		t.Fatalf("expired counter = %d, want 1", server.Stats().Expired)
	}
}

func TestPrivacySealedArgsRoundTrip(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("bob@EXAMPLE", impl.GssPrivacy, 50)
	if err != nil {
		t.Fatalf("establish privacy context: %v", err)
	}
	sealed, err := server.SealArgs(ctx.Handle, 2, "classified-arguments")
	if err != nil {
		t.Fatalf("seal arguments: %v", err)
	}
	if sealed == "" || sealed == "classified-arguments" {
		t.Fatalf("sealed body = %q, want ciphertext", sealed)
	}
	sum, err := server.ChecksumFor(ctx.Handle, 2, sealed)
	if err != nil {
		t.Fatalf("checksum: %v", err)
	}
	out, err := server.Execute(impl.GssCall{Handle: ctx.Handle, Seq: 2, ServiceLevel: impl.GssPrivacy, Checksum: sum, Body: sealed})
	if err != nil {
		t.Fatalf("execute privacy call: %v", err)
	}
	if !out.Executed || out.Args != "classified-arguments" || out.Identity != "bob" {
		t.Fatalf("privacy outcome = %+v", out)
	}
}

func TestPrivacyRejectsTamperedCiphertext(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("bob@EXAMPLE", impl.GssPrivacy, 50)
	if err != nil {
		t.Fatalf("establish privacy context: %v", err)
	}
	tampered := "bm90LWEtcmVhbC1jaXBoZXI"
	sum, err := server.ChecksumFor(ctx.Handle, 1, tampered)
	if err != nil {
		t.Fatalf("checksum: %v", err)
	}
	out, err := server.Execute(impl.GssCall{Handle: ctx.Handle, Seq: 1, ServiceLevel: impl.GssPrivacy, Checksum: sum, Body: tampered})
	if !errors.Is(err, impl.ErrBadCiphertext) {
		t.Fatalf("tampered ciphertext err = %v, want ErrBadCiphertext", err)
	}
	if out.Executed {
		t.Fatal("tampered privacy call must not execute")
	}
	if _, ok := server.HighWater(ctx.Handle); ok {
		t.Fatal("failed privacy call must not advance the high water")
	}
}

func TestRevokeDropsContext(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 50)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	if err := server.Revoke(ctx.Handle); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, ok := server.Context(ctx.Handle); ok {
		t.Fatal("revoked context must be gone")
	}
	call := impl.GssCall{Handle: ctx.Handle, Seq: 1, ServiceLevel: impl.GssIntegrity, Checksum: "checksum", Body: "payload"}
	if _, err := server.Execute(call); !errors.Is(err, impl.ErrUnknownContext) {
		t.Fatalf("execute after revoke err = %v, want ErrUnknownContext", err)
	}
	if err := server.Revoke(ctx.Handle); !errors.Is(err, impl.ErrUnknownContext) {
		t.Fatalf("repeated revoke err = %v, want ErrUnknownContext", err)
	}
}

func TestConcurrentExecuteSameSequenceSingleWinner(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 50)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	call := integrityCall(t, server, ctx.Handle, 5, "race-payload")
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			_, errs[slot] = server.Execute(call)
		}(i)
	}
	wg.Wait()
	accepted, replayed := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrReplay):
			replayed++
		}
	}
	if accepted != 1 || replayed != 7 {
		t.Fatalf("accepted=%d replayed=%d, want single winner", accepted, replayed)
	}
	if high, _ := server.HighWater(ctx.Handle); high != 5 {
		t.Fatalf("high water = %d, want 5", high)
	}
}

func TestExecuteRejectsOversizedRequest(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 50)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	big := strings.Repeat("x", 300)
	out, err := server.Execute(integrityCall(t, server, ctx.Handle, 1, big))
	if !errors.Is(err, impl.ErrRequestTooLarge) {
		t.Fatalf("oversized call err = %v, want ErrRequestTooLarge", err)
	}
	if out.Executed {
		t.Fatal("oversized call must not execute")
	}
	if _, ok := server.HighWater(ctx.Handle); ok {
		t.Fatal("oversized call must not advance the high water")
	}
}

func TestSnapshotRestoreClearsContexts(t *testing.T) {
	server := newGssServer(t)
	ctx, err := server.Establish("alice@EXAMPLE", impl.GssIntegrity, 50)
	if err != nil {
		t.Fatalf("establish: %v", err)
	}
	if _, err := server.Execute(integrityCall(t, server, ctx.Handle, 2, "state")); err != nil {
		t.Fatalf("execute: %v", err)
	}
	data, err := server.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newGssServer(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, ok := restored.Context(ctx.Handle); ok {
		t.Fatal("context handles must not survive a process restart")
	}
	if got := restored.State(ctx.Handle); got != "" {
		t.Fatalf("restored handle state = %q, want unknown", got)
	}
	call := impl.GssCall{Handle: ctx.Handle, Seq: 3, ServiceLevel: impl.GssIntegrity, Checksum: "checksum", Body: "state"}
	if _, err := restored.Execute(call); !errors.Is(err, impl.ErrUnknownContext) {
		t.Fatalf("execute with old handle err = %v, want ErrUnknownContext", err)
	}
	if restored.Stats().Executed != 1 {
		t.Fatalf("restored executed counter = %d, want 1", restored.Stats().Executed)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore err = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats().Executed != 1 {
		t.Fatalf("counter changed after rejected restore = %d", restored.Stats().Executed)
	}
}

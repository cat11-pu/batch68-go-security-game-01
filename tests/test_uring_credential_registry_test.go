package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-sys-05"
)

func newSubmitRing() *impl.UringCredentialRegistry {
	return impl.NewUringCredentialRegistry(impl.RingConfig{
		MaxFiles:    8,
		MaxPersonas: 8,
		MaxInflight: 8,
		MaxSeq:      1000,
	})
}

func mustRegisterFile(t *testing.T, r *impl.UringCredentialRegistry, index int, name string) impl.FixedFile {
	t.Helper()
	file, err := r.RegisterFixedFile(index, name)
	if err != nil {
		t.Fatalf("RegisterFixedFile(%d, %q) failed: %v", index, name, err)
	}
	return file
}

func mustRegisterPersona(t *testing.T, r *impl.UringCredentialRegistry, id, credential string) impl.Persona {
	t.Helper()
	persona, err := r.RegisterPersona(id, credential)
	if err != nil {
		t.Fatalf("RegisterPersona(%q) failed: %v", id, err)
	}
	return persona
}

func mustSubmit(t *testing.T, r *impl.UringCredentialRegistry, persona string, file int, op string) impl.SubmitTicket {
	t.Helper()
	ticket, err := r.Submit(impl.RingRequest{
		PersonaID:         persona,
		PersonaGeneration: 1,
		FileIndex:         file,
		FileGeneration:    1,
		Operation:         op,
	})
	if err != nil {
		t.Fatalf("Submit(%q, %d, %q) failed: %v", persona, file, op, err)
	}
	return ticket
}

func TestRegisterFixedFileRules(t *testing.T) {
	r := newSubmitRing()
	if _, err := r.RegisterFixedFile(-1, "x"); !errors.Is(err, impl.ErrInvalidIndex) {
		t.Fatalf("negative index error = %v, want ErrInvalidIndex", err)
	}
	if _, err := r.RegisterFixedFile(8, "x"); !errors.Is(err, impl.ErrInvalidIndex) {
		t.Fatalf("high index error = %v, want ErrInvalidIndex", err)
	}
	if _, err := r.RegisterFixedFile(0, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty name error = %v, want ErrInvalidRequest", err)
	}
	file := mustRegisterFile(t, r, 0, "file-a")
	if file.Index != 0 || file.Name != "file-a" || file.Generation != 1 || !file.Active || file.Pending || file.Inflight != 0 {
		t.Fatalf("file = %+v, want a fresh active slot", file)
	}
	if _, err := r.RegisterFixedFile(0, "file-b"); !errors.Is(err, impl.ErrFileBusy) {
		t.Fatalf("duplicate slot error = %v, want ErrFileBusy", err)
	}
	mustRegisterFile(t, r, 1, "file-b")
	if got, ok := r.FixedFile(0); !ok || got.Name != "file-a" {
		t.Fatalf("FixedFile(0) = %+v/%v, want file-a", got, ok)
	}
	if _, ok := r.FixedFile(3); ok {
		t.Fatal("FixedFile found an unregistered slot")
	}
}

func TestRegisterPersonaRules(t *testing.T) {
	r := newSubmitRing()
	if _, err := r.RegisterPersona("", "cred"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.RegisterPersona("alice", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty credential error = %v, want ErrInvalidRequest", err)
	}
	persona := mustRegisterPersona(t, r, "alice", "cred-1")
	if persona.ID != "alice" || persona.Credential != "cred-1" || persona.Generation != 1 || !persona.Active || persona.Pending {
		t.Fatalf("persona = %+v, want a fresh active persona", persona)
	}
	if _, err := r.RegisterPersona("alice", "cred-2"); !errors.Is(err, impl.ErrPersonaExists) {
		t.Fatalf("duplicate persona error = %v, want ErrPersonaExists", err)
	}
	if _, ok := r.Persona("bob"); ok {
		t.Fatal("Persona found an unregistered identifier")
	}
}

func TestSubmitSnapshotsCredentials(t *testing.T) {
	r := newSubmitRing()
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	ticket := mustSubmit(t, r, "alice", 0, "read")
	if ticket.Seq != 1 || ticket.PersonaID != "alice" || ticket.Credential != "cred-1" {
		t.Fatalf("ticket = %+v, want sequence 1 with the alice credential", ticket)
	}
	if ticket.PersonaGeneration != 1 || ticket.FileIndex != 0 || ticket.FileName != "file-a" || ticket.FileGeneration != 1 || ticket.Operation != "read" {
		t.Fatalf("ticket = %+v, want the registration snapshots", ticket)
	}
	if ticket.Completed || ticket.Aborted {
		t.Fatalf("ticket = %+v, want a fresh in flight ticket", ticket)
	}
	inflight := r.Inflight()
	if len(inflight) != 1 || inflight[0].Seq != 1 {
		t.Fatalf("Inflight = %+v, want one ticket with sequence 1", inflight)
	}
	stats := r.Stats()
	if stats.Submitted != 1 || stats.Inflight != 1 || stats.Personas != 1 || stats.Files != 1 {
		t.Fatalf("stats = %+v, want one submitted and in flight request", stats)
	}
	persona, _ := r.Persona("alice")
	file, _ := r.FixedFile(0)
	if persona.Inflight != 1 || file.Inflight != 1 || persona.Submits != 1 {
		t.Fatalf("references = persona %+v file %+v, want one in flight reference", persona, file)
	}
}

func TestSubmitRejectsUnknownAndStaleReferences(t *testing.T) {
	r := newSubmitRing()
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	base := impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 1, Operation: "read"}
	stalePersona := base
	stalePersona.PersonaGeneration = 2
	if _, err := r.Submit(stalePersona); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale persona error = %v, want ErrStaleGeneration", err)
	}
	staleFile := base
	staleFile.FileGeneration = 2
	if _, err := r.Submit(staleFile); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale file error = %v, want ErrStaleGeneration", err)
	}
	unknownPersona := base
	unknownPersona.PersonaID = "bob"
	if _, err := r.Submit(unknownPersona); !errors.Is(err, impl.ErrPersonaNotFound) {
		t.Fatalf("unknown persona error = %v, want ErrPersonaNotFound", err)
	}
	unknownFile := base
	unknownFile.FileIndex = 2
	if _, err := r.Submit(unknownFile); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("unknown file error = %v, want ErrFileNotFound", err)
	}
	emptyOp := base
	emptyOp.Operation = ""
	if _, err := r.Submit(emptyOp); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty operation error = %v, want ErrInvalidRequest", err)
	}
	if stats := r.Stats(); stats.Inflight != 0 || stats.Submitted != 0 || stats.Rejected != 5 {
		t.Fatalf("stats = %+v, want five rejections and nothing in flight", stats)
	}
}

func TestSubmitRespectsInflightBudget(t *testing.T) {
	r := impl.NewUringCredentialRegistry(impl.RingConfig{MaxFiles: 4, MaxPersonas: 4, MaxInflight: 1, MaxSeq: 100})
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	mustSubmit(t, r, "alice", 0, "read")
	if _, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 1, Operation: "write"}); !errors.Is(err, impl.ErrInflightBudget) {
		t.Fatalf("budget error = %v, want ErrInflightBudget", err)
	}
	if stats := r.Stats(); stats.Inflight != 1 || stats.Submitted != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one in flight and one rejection", stats)
	}
	if _, err := r.Complete(1); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if _, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 1, Operation: "write"}); err != nil {
		t.Fatalf("Submit after the budget was freed failed: %v", err)
	}
}

func TestUnregisterPersonaWithoutInflight(t *testing.T) {
	r := newSubmitRing()
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	persona, err := r.UnregisterPersona("alice")
	if err != nil {
		t.Fatalf("UnregisterPersona failed: %v", err)
	}
	if persona.Active || persona.Pending || persona.Generation != 2 || persona.Inflight != 0 {
		t.Fatalf("persona = %+v, want an idle generation 2 record", persona)
	}
	if _, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 2, FileIndex: 0, FileGeneration: 1, Operation: "read"}); !errors.Is(err, impl.ErrPersonaRevoked) {
		t.Fatalf("revoked submit error = %v, want ErrPersonaRevoked", err)
	}
	reused := mustRegisterPersona(t, r, "alice", "cred-2")
	if reused.Generation != 2 || !reused.Active || reused.Pending {
		t.Fatalf("reused persona = %+v, want an active generation 2 persona", reused)
	}
	if _, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 1, Operation: "read"}); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation submit error = %v, want ErrStaleGeneration", err)
	}
	next, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 2, FileIndex: 0, FileGeneration: 1, Operation: "read"})
	if err != nil {
		t.Fatalf("new generation submit failed: %v", err)
	}
	if next.Seq != 1 || next.Credential != "cred-2" {
		t.Fatalf("next = %+v, want sequence 1 with the new credential", next)
	}
}

func TestReleaseIdleFixedFileReusesGeneration(t *testing.T) {
	r := newSubmitRing()
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	file, err := r.ReleaseFixedFile(0)
	if err != nil {
		t.Fatalf("ReleaseFixedFile failed: %v", err)
	}
	if file.Active || file.Pending || file.Generation != 2 || file.Inflight != 0 {
		t.Fatalf("file = %+v, want an idle generation 2 slot", file)
	}
	if _, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 2, Operation: "read"}); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("submit to released slot error = %v, want ErrFileNotFound", err)
	}
	reused := mustRegisterFile(t, r, 0, "file-b")
	if reused.Generation != 2 || !reused.Active {
		t.Fatalf("reused slot = %+v, want an active generation 2 slot", reused)
	}
	if _, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 1, Operation: "read"}); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation error = %v, want ErrStaleGeneration", err)
	}
	next, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 2, Operation: "read"})
	if err != nil {
		t.Fatalf("submit to reused slot failed: %v", err)
	}
	if next.FileName != "file-b" || next.FileGeneration != 2 || next.Seq != 1 {
		t.Fatalf("next = %+v, want the new slot snapshot", next)
	}
}

func TestCompleteNormalTicket(t *testing.T) {
	r := newSubmitRing()
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	ticket := mustSubmit(t, r, "alice", 0, "read")
	completed, err := r.Complete(ticket.Seq)
	if err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if !completed.Completed || completed.Aborted || completed.Credential != "cred-1" || completed.FileName != "file-a" {
		t.Fatalf("completed = %+v, want a finished ticket snapshot", completed)
	}
	if stats := r.Stats(); stats.Inflight != 0 || stats.Completed != 1 {
		t.Fatalf("stats = %+v, want one completion and an empty ring", stats)
	}
	persona, _ := r.Persona("alice")
	file, _ := r.FixedFile(0)
	if persona.Inflight != 0 || persona.Submits != 1 || file.Inflight != 0 {
		t.Fatalf("references = persona %+v file %+v, want no in flight residue", persona, file)
	}
	if _, ok := r.Ticket(ticket.Seq); !ok {
		t.Fatal("completed ticket disappeared")
	}
}

func TestBeginCloseBlocksNewSubmissions(t *testing.T) {
	r := newSubmitRing()
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	mustSubmit(t, r, "alice", 0, "read")
	stats, err := r.BeginClose()
	if err != nil {
		t.Fatalf("BeginClose failed: %v", err)
	}
	if !stats.Draining || stats.Closed || stats.Inflight != 1 {
		t.Fatalf("stats = %+v, want a draining ring with one in flight request", stats)
	}
	if _, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 1, Operation: "read"}); !errors.Is(err, impl.ErrRingClosed) {
		t.Fatalf("submit while draining error = %v, want ErrRingClosed", err)
	}
	if _, err := r.BeginClose(); err != nil {
		t.Fatalf("repeated BeginClose failed: %v", err)
	}
	if stats := r.Stats(); !stats.Draining || stats.Closed {
		t.Fatalf("stats = %+v, want the ring still draining", stats)
	}
}

func TestDrainCompletesInSequenceOrder(t *testing.T) {
	r := newSubmitRing()
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	for i := 0; i < 3; i++ {
		mustSubmit(t, r, "alice", 0, "read")
	}
	if _, err := r.BeginClose(); err != nil {
		t.Fatalf("BeginClose failed: %v", err)
	}
	report, err := r.Drain(2)
	if err != nil {
		t.Fatalf("Drain(2) failed: %v", err)
	}
	if len(report.Completed) != 2 || report.Completed[0] != 1 || report.Completed[1] != 2 || report.Remaining != 1 {
		t.Fatalf("report = %+v, want sequences 1 and 2 with one remaining", report)
	}
	rest, err := r.Drain(0)
	if err != nil {
		t.Fatalf("Drain(0) failed: %v", err)
	}
	if len(rest.Completed) != 1 || rest.Completed[0] != 3 || rest.Remaining != 0 {
		t.Fatalf("rest = %+v, want sequence 3 and an empty ring", rest)
	}
	stats, err := r.FinishClose()
	if err != nil {
		t.Fatalf("FinishClose failed: %v", err)
	}
	if !stats.Closed || stats.Draining || stats.Completed != 3 {
		t.Fatalf("stats = %+v, want a closed ring with three completions", stats)
	}
}

func TestTicketLifecycleErrors(t *testing.T) {
	r := newSubmitRing()
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	mustSubmit(t, r, "alice", 0, "read")
	ticket, ok := r.Ticket(1)
	if !ok || ticket.Completed || ticket.Aborted || ticket.Operation != "read" {
		t.Fatalf("ticket = %+v/%v, want an open ticket", ticket, ok)
	}
	if _, err := r.Complete(1); err != nil {
		t.Fatalf("first Complete failed: %v", err)
	}
	if _, err := r.Complete(1); !errors.Is(err, impl.ErrTicketDone) {
		t.Fatalf("repeated Complete error = %v, want ErrTicketDone", err)
	}
	if _, err := r.Complete(99); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("missing Complete error = %v, want ErrTicketNotFound", err)
	}
	if _, ok := r.Ticket(99); ok {
		t.Fatal("Ticket found an unknown sequence")
	}
	if stats := r.Stats(); stats.Completed != 1 || stats.Inflight != 0 {
		t.Fatalf("stats = %+v, want a single completion", stats)
	}
	if _, err := r.BeginClose(); err != nil {
		t.Fatalf("BeginClose failed: %v", err)
	}
	report, err := r.AbortAll()
	if err != nil || report.Remaining != 0 || len(report.Completed) != 0 {
		t.Fatalf("AbortAll = %+v/%v, want an empty report", report, err)
	}
	if _, err := r.FinishClose(); err != nil {
		t.Fatalf("FinishClose failed: %v", err)
	}
}

func TestFinishCloseRequiresDrainedRing(t *testing.T) {
	r := newSubmitRing()
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	mustSubmit(t, r, "alice", 0, "read")
	if _, err := r.BeginClose(); err != nil {
		t.Fatalf("BeginClose failed: %v", err)
	}
	if _, err := r.FinishClose(); !errors.Is(err, impl.ErrInflightRemaining) {
		t.Fatalf("early finish error = %v, want ErrInflightRemaining", err)
	}
	if _, err := r.Complete(1); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if _, err := r.FinishClose(); err != nil {
		t.Fatalf("FinishClose failed: %v", err)
	}
	if _, err := r.FinishClose(); !errors.Is(err, impl.ErrRingClosed) {
		t.Fatalf("repeated finish error = %v, want ErrRingClosed", err)
	}
}

func TestSequenceMonotonicAndExhaustion(t *testing.T) {
	r := impl.NewUringCredentialRegistry(impl.RingConfig{MaxFiles: 2, MaxPersonas: 2, MaxInflight: 4, MaxSeq: 2})
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	first := mustSubmit(t, r, "alice", 0, "read")
	second := mustSubmit(t, r, "alice", 0, "read")
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("sequences = %d/%d, want 1/2", first.Seq, second.Seq)
	}
	if _, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 1, Operation: "read"}); !errors.Is(err, impl.ErrSeqExhausted) {
		t.Fatalf("sequence exhaustion error = %v, want ErrSeqExhausted", err)
	}
	if _, err := r.Complete(1); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if _, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 1, Operation: "read"}); !errors.Is(err, impl.ErrSeqExhausted) {
		t.Fatalf("post completion error = %v, want ErrSeqExhausted", err)
	}
}

func TestConcurrentSubmitRespectsBudget(t *testing.T) {
	r := impl.NewUringCredentialRegistry(impl.RingConfig{MaxFiles: 2, MaxPersonas: 2, MaxInflight: 4, MaxSeq: 100})
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	const workers = 20
	var wg sync.WaitGroup
	results := make(chan struct {
		ticket impl.SubmitTicket
		err    error
	}, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticket, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 1, Operation: "read"})
			results <- struct {
				ticket impl.SubmitTicket
				err    error
			}{ticket: ticket, err: err}
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	seqs := map[uint64]bool{}
	for result := range results {
		if result.err == nil {
			success++
			if seqs[result.ticket.Seq] {
				t.Fatalf("duplicate sequence %d", result.ticket.Seq)
			}
			seqs[result.ticket.Seq] = true
		} else if !errors.Is(result.err, impl.ErrInflightBudget) {
			t.Fatalf("submit error = %v, want ErrInflightBudget", result.err)
		}
	}
	if success != 4 || len(seqs) != 4 {
		t.Fatalf("successful submits = %d, want exactly 4", success)
	}
	stats := r.Stats()
	if stats.Submitted != 4 || stats.Inflight != 4 || stats.Rejected != workers-4 {
		t.Fatalf("stats = %+v, want four accepted and sixteen rejected", stats)
	}
	for seq := uint64(1); seq <= 4; seq++ {
		if _, err := r.Complete(seq); err != nil {
			t.Fatalf("Complete(%d) failed: %v", seq, err)
		}
	}
	if _, err := r.Submit(impl.RingRequest{PersonaID: "alice", PersonaGeneration: 1, FileIndex: 0, FileGeneration: 1, Operation: "read"}); err != nil {
		t.Fatalf("Submit after draining failed: %v", err)
	}
}

func TestSnapshotRestorePreservesRing(t *testing.T) {
	r := newSubmitRing()
	mustRegisterFile(t, r, 0, "file-a")
	mustRegisterPersona(t, r, "alice", "cred-1")
	mustSubmit(t, r, "alice", 0, "read")
	if _, err := r.Complete(1); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	mustSubmit(t, r, "alice", 0, "write")
	before := r.Stats()
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSubmitRing()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	inflight := restored.Inflight()
	if len(inflight) != 1 || inflight[0].Seq != 2 || inflight[0].Operation != "write" {
		t.Fatalf("restored inflight = %+v, want sequence 2", inflight)
	}
	if ticket, ok := restored.Ticket(1); !ok || !ticket.Completed || ticket.Credential != "cred-1" {
		t.Fatalf("restored ticket = %+v/%v, want a completed sequence 1", ticket, ok)
	}
	if persona, ok := restored.Persona("alice"); !ok || persona.Inflight != 1 || persona.Submits != 2 {
		t.Fatalf("restored persona = %+v/%v, want one reference and two submissions", persona, ok)
	}
	if file, ok := restored.FixedFile(0); !ok || file.Name != "file-a" || file.Inflight != 1 {
		t.Fatalf("restored file = %+v/%v, want the referenced slot", file, ok)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != before {
		t.Fatalf("stats changed after a rejected restore: %+v", restored.Stats())
	}
}

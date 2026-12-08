package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-other-01"
)

const ledgerDigest = "sha256:file-alpha"

func baseLedgerConfig() impl.LedgerConfig {
	return impl.LedgerConfig{
		MaxSeals:           8,
		MaxTickets:         8,
		MaxUses:            5,
		MaxValiditySeconds: 1000,
		MaxFileBytes:       4096,
		MaxTraces:          32,
	}
}

func newLedger(cfg impl.LedgerConfig) *impl.SealUsageLedger {
	return impl.NewSealUsageLedger(cfg)
}

func mustSeal(t *testing.T, g *impl.SealUsageLedger, sealID, custodian string) {
	t.Helper()
	if err := g.RegisterSeal(sealID, custodian); err != nil {
		t.Fatalf("RegisterSeal(%q) failed: %v", sealID, err)
	}
}

func submitTicket(t *testing.T, g *impl.SealUsageLedger, sealID, digest string) impl.UsageTicket {
	t.Helper()
	ticket, err := g.SubmitUsage(impl.UsageRequest{
		SealID:     sealID,
		FileDigest: digest,
		Reason:     "annual report",
		Applicant:  "clerk-a",
		FileSize:   2048,
	})
	if err != nil {
		t.Fatalf("SubmitUsage failed: %v", err)
	}
	if ticket.ID == "" {
		t.Fatal("SubmitUsage returned an empty ticket id")
	}
	return ticket
}

func approveTicket(t *testing.T, g *impl.SealUsageLedger, ticketID string, maxUses int, now, expiresAt int64) {
	t.Helper()
	if err := g.Approve(ticketID, "approver-a", maxUses, now, expiresAt); err != nil {
		t.Fatalf("Approve(%q) failed: %v", ticketID, err)
	}
}

func TestRegisterSealValidation(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	if err := g.RegisterSeal("", "custodian-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank seal error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterSeal("seal-1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank custodian error = %v, want ErrInvalidRequest", err)
	}
	mustSeal(t, g, "seal-1", "custodian-a")
	if err := g.RegisterSeal("seal-1", "custodian-b"); !errors.Is(err, impl.ErrSealExists) {
		t.Fatalf("duplicate seal error = %v, want ErrSealExists", err)
	}
	record, ok := g.SealOf("seal-1")
	if !ok || !record.Active || record.Generation == "" || record.Custodian != "custodian-a" {
		t.Fatalf("seal record = %+v, %v, want an active generation one seal", record, ok)
	}
}

func TestRegisterSealBudget(t *testing.T) {
	cfg := baseLedgerConfig()
	cfg.MaxSeals = 2
	g := newLedger(cfg)
	mustSeal(t, g, "seal-1", "custodian-a")
	mustSeal(t, g, "seal-2", "custodian-a")
	if err := g.RegisterSeal("seal-3", "custodian-a"); !errors.Is(err, impl.ErrSealBudget) {
		t.Fatalf("seal over budget error = %v, want ErrSealBudget", err)
	}
}

func TestSubmitUsageValidation(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	if _, err := g.SubmitUsage(impl.UsageRequest{SealID: "ghost", FileDigest: ledgerDigest, Reason: "r", Applicant: "a", FileSize: 10}); !errors.Is(err, impl.ErrSealUnknown) {
		t.Fatalf("unknown seal error = %v, want ErrSealUnknown", err)
	}
	mustSeal(t, g, "seal-1", "custodian-a")
	if _, err := g.SubmitUsage(impl.UsageRequest{SealID: "seal-1", FileDigest: "", Reason: "r", Applicant: "a", FileSize: 10}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.SubmitUsage(impl.UsageRequest{SealID: "seal-1", FileDigest: ledgerDigest, Reason: "r", Applicant: "a", FileSize: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero file size error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.SubmitUsage(impl.UsageRequest{SealID: "seal-1", FileDigest: ledgerDigest, Reason: "r", Applicant: "", FileSize: 10}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank applicant error = %v, want ErrInvalidRequest", err)
	}
}

func TestSubmitUsageFileBudget(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	_, err := g.SubmitUsage(impl.UsageRequest{SealID: "seal-1", FileDigest: ledgerDigest, Reason: "r", Applicant: "a", FileSize: 4097})
	if !errors.Is(err, impl.ErrFileBudget) {
		t.Fatalf("oversize file error = %v, want ErrFileBudget", err)
	}
}

func TestApproveValidation(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	if err := g.Approve("ghost", "approver-a", 1, 1000, 1500); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("unknown ticket error = %v, want ErrTicketUnknown", err)
	}
	ticket := submitTicket(t, g, "seal-1", ledgerDigest)
	if err := g.Approve(ticket.ID, "", 1, 1000, 1500); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank approver error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Approve(ticket.ID, "approver-a", 0, 1000, 1500); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero uses error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Approve(ticket.ID, "approver-a", 6, 1000, 1500); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("uses over limit error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Approve(ticket.ID, "approver-a", 1, 1000, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("expiry at now error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Approve(ticket.ID, "approver-a", 1, 1000, 2500); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("validity over limit error = %v, want ErrInvalidRequest", err)
	}
}

func TestApproveSuccessSnapshot(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	ticket := submitTicket(t, g, "seal-1", ledgerDigest)
	approveTicket(t, g, ticket.ID, 2, 1000, 1500)
	stored, ok := g.TicketOf(ticket.ID)
	if !ok {
		t.Fatal("approved ticket not found")
	}
	if stored.State != "active" || stored.MaxUses != 2 || stored.UsedUses != 0 {
		t.Fatalf("approved ticket = %+v, want an unused active ticket with two uses", stored)
	}
	if stored.FileDigest != ledgerDigest || stored.Approver != "approver-a" || stored.ExpiresAt != 1500 {
		t.Fatalf("approved ticket binding = %+v, want the approved digest and expiry", stored)
	}
}

func TestStampDecrementsAcrossOperators(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	ticket := submitTicket(t, g, "seal-1", ledgerDigest)
	approveTicket(t, g, ticket.ID, 2, 1000, 1500)
	first, err := g.Stamp(ticket.ID, ledgerDigest, "operator-a", 1100)
	if err != nil {
		t.Fatalf("first stamp failed: %v", err)
	}
	if !first.Allowed || first.Duplicate || first.Remaining != 1 {
		t.Fatalf("first stamp = %+v, want one remaining use", first)
	}
	second, err := g.Stamp(ticket.ID, ledgerDigest, "operator-b", 1200)
	if err != nil {
		t.Fatalf("second stamp failed: %v", err)
	}
	if !second.Allowed || second.Duplicate || second.Remaining != 0 {
		t.Fatalf("second stamp = %+v, want the last use consumed", second)
	}
	stored, ok := g.TicketOf(ticket.ID)
	if !ok || stored.UsedUses != 2 {
		t.Fatalf("ticket after stamps = %+v, want two uses", stored)
	}
	if traces := g.Traces(ticket.ID); len(traces) != 2 {
		t.Fatalf("traces = %d, want 2", len(traces))
	}
}

func TestSubmitUsageTicketBudget(t *testing.T) {
	cfg := baseLedgerConfig()
	cfg.MaxTickets = 2
	g := newLedger(cfg)
	mustSeal(t, g, "seal-1", "custodian-a")
	submitTicket(t, g, "seal-1", ledgerDigest)
	submitTicket(t, g, "seal-1", ledgerDigest)
	_, err := g.SubmitUsage(impl.UsageRequest{SealID: "seal-1", FileDigest: ledgerDigest, Reason: "r", Applicant: "a", FileSize: 10})
	if !errors.Is(err, impl.ErrTicketBudget) {
		t.Fatalf("ticket over budget error = %v, want ErrTicketBudget", err)
	}
}

func TestStampExhausted(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	ticket := submitTicket(t, g, "seal-1", ledgerDigest)
	approveTicket(t, g, ticket.ID, 1, 1000, 1500)
	if _, err := g.Stamp(ticket.ID, ledgerDigest, "operator-a", 1100); err != nil {
		t.Fatalf("first stamp failed: %v", err)
	}
	if _, err := g.Stamp(ticket.ID, ledgerDigest, "operator-b", 1200); !errors.Is(err, impl.ErrUseBudget) {
		t.Fatalf("over use error = %v, want ErrUseBudget", err)
	}
	if stats := g.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected = %d, want 1", stats.Rejected)
	}
}

func TestStampExpired(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	ticket := submitTicket(t, g, "seal-1", ledgerDigest)
	approveTicket(t, g, ticket.ID, 2, 1000, 1200)
	if _, err := g.Stamp(ticket.ID, ledgerDigest, "operator-a", 1200); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("expired stamp error = %v, want ErrTicketExpired", err)
	}
	stored, ok := g.TicketOf(ticket.ID)
	if !ok || stored.State != "expired" {
		t.Fatalf("ticket after expiry = %+v, want the expired state", stored)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("expired = %d, want 1", stats.Expired)
	}
}

func TestStampUnknownAndPending(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	if _, err := g.Stamp("ghost", ledgerDigest, "operator-a", 1100); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("unknown ticket stamp error = %v, want ErrTicketUnknown", err)
	}
	ticket := submitTicket(t, g, "seal-1", ledgerDigest)
	if _, err := g.Stamp(ticket.ID, ledgerDigest, "operator-a", 1100); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("pending stamp error = %v, want ErrTicketState", err)
	}
}

func TestRevokePendingTicket(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	ticket := submitTicket(t, g, "seal-1", ledgerDigest)
	if err := g.Revoke(ticket.ID, 1100); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	stored, ok := g.TicketOf(ticket.ID)
	if !ok || stored.State != "revoked" {
		t.Fatalf("ticket after revoke = %+v, want the revoked state", stored)
	}
	if _, err := g.Stamp(ticket.ID, ledgerDigest, "operator-a", 1100); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("stamp after revoke error = %v, want ErrTicketState", err)
	}
	if stats := g.Stats(); stats.Revoked != 1 {
		t.Fatalf("revoked = %d, want 1", stats.Revoked)
	}
}

func TestConcurrentStampsSingleDeduction(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	ticket := submitTicket(t, g, "seal-1", ledgerDigest)
	approveTicket(t, g, ticket.ID, 1, 1000, 1500)
	const workers = 8
	results := make([]impl.StampResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			results[slot], errs[slot] = g.Stamp(ticket.ID, ledgerDigest, "operator-a", 1100)
		}(i)
	}
	wg.Wait()
	fresh := 0
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			if !errors.Is(errs[i], impl.ErrUseBudget) {
				t.Fatalf("worker %d unexpected error: %v", i, errs[i])
			}
			continue
		}
		if !results[i].Duplicate {
			fresh++
		}
	}
	if fresh != 1 {
		t.Fatalf("fresh stamps = %d, want exactly one deduction", fresh)
	}
	stored, ok := g.TicketOf(ticket.ID)
	if !ok || stored.UsedUses != 1 {
		t.Fatalf("ticket after concurrent stamps = %+v, want one use", stored)
	}
	if traces := g.Traces(ticket.ID); len(traces) != workers {
		t.Fatalf("traces = %d, want %d", len(traces), workers)
	}
}

func TestSnapshotRestoreKeepsUses(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	ticket := submitTicket(t, g, "seal-1", ledgerDigest)
	approveTicket(t, g, ticket.ID, 3, 1000, 1500)
	if _, err := g.Stamp(ticket.ID, ledgerDigest, "operator-a", 1100); err != nil {
		t.Fatalf("first stamp failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLedger(baseLedgerConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	seal, ok := restored.SealOf("seal-1")
	if !ok || !seal.Active {
		t.Fatalf("restored seal = %+v, %v, want the active seal", seal, ok)
	}
	next, err := restored.Stamp(ticket.ID, ledgerDigest, "operator-b", 1200)
	if err != nil {
		t.Fatalf("stamp after restore failed: %v", err)
	}
	if next.Remaining != 1 {
		t.Fatalf("remaining after restore = %d, want 1", next.Remaining)
	}
	if traces := restored.Traces(ticket.ID); len(traces) != 2 {
		t.Fatalf("restored traces = %d, want 2", len(traces))
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newLedger(baseLedgerConfig())
	mustSeal(t, g, "seal-1", "custodian-a")
	ticket := submitTicket(t, g, "seal-1", ledgerDigest)
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("broken-ledger")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.TicketOf(ticket.ID); !ok {
		t.Fatal("ticket lost after a rejected restore")
	}
	if _, ok := g.SealOf("seal-1"); !ok {
		t.Fatal("seal lost after a rejected restore")
	}
}

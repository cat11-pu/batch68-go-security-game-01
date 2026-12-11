package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-effect-chain-latency"
)

func testPaceLimits() impl.PaceLimits {
	return impl.PaceLimits{
		MaxEffects:         6,
		MaxFrameMicros:     1000,
		MaxAdmitsPerFrame:  4,
		MaxComparePerFrame: 16,
	}
}

func attachTestEffect(t *testing.T, c *impl.ChainPacer, id string, slot, costMicros int) impl.EffectInfo {
	t.Helper()
	info, err := c.AttachEffect(id, slot, costMicros)
	if err != nil {
		t.Fatalf("AttachEffect(%q,%d,%d): %v", id, slot, costMicros, err)
	}
	return info
}

func TestApplyLimitsAdoptsPaceBounds(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	want := impl.PaceLimits{
		MaxEffects:         8,
		MaxFrameMicros:     4000,
		MaxAdmitsPerFrame:  6,
		MaxComparePerFrame: 64,
	}
	if err := c.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := c.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	broken := want
	broken.MaxFrameMicros = 0
	if err := c.ApplyLimits(broken); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits(broken) = %v, want ErrInvalidArgument", err)
	}
	if got := c.Config(); got != want {
		t.Fatalf("Config() after rejection = %+v, want the previous %+v", got, want)
	}
	if stats := c.Stats(); stats.Effects != 0 || stats.Admits != 0 || stats.Frames != 0 || stats.Compares != 0 {
		t.Fatalf("Stats() = %+v, want an empty pacer", stats)
	}
	if _, ok := c.LastFrame(); ok {
		t.Fatal("LastFrame reports a frame on an empty pacer")
	}
	if compares := c.Compares(); compares != 0 {
		t.Fatalf("Compares() = %d, want 0 before any admit", compares)
	}
}

func TestAttachEffectReportsSlot(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	info := attachTestEffect(t, c, "eq", 0, 200)
	want := impl.EffectInfo{
		EffectID:   "eq",
		Slot:       0,
		CostMicros: 200,
		Enabled:    true,
	}
	if info != want {
		t.Fatalf("AttachEffect = %+v, want %+v", info, want)
	}
	stored, ok := c.Effect("eq")
	if !ok || stored != info {
		t.Fatalf("Effect = %+v/%v, want the attached effect", stored, ok)
	}
	if slot, ok := c.SlotOf("eq"); !ok || slot != 0 {
		t.Fatalf("SlotOf = %d/%v, want 0", slot, ok)
	}
	if total := c.TotalCost(); total != 200 {
		t.Fatalf("TotalCost() = %d, want 200", total)
	}
	if count := c.EnabledCount(); count != 1 {
		t.Fatalf("EnabledCount() = %d, want 1", count)
	}
	if stats := c.Stats(); stats.Effects != 1 || stats.Attaches != 1 {
		t.Fatalf("Stats() = %+v, want one attached effect", stats)
	}
}

func TestEffectsListInSlotOrder(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	attachTestEffect(t, c, "reverb", 2, 300)
	attachTestEffect(t, c, "eq", 0, 200)
	attachTestEffect(t, c, "compressor", 1, 100)
	effects := c.Effects()
	want := []string{"eq", "compressor", "reverb"}
	if len(effects) != len(want) {
		t.Fatalf("Effects() = %+v, want %d effects", effects, len(want))
	}
	for i, id := range want {
		if effects[i].EffectID != id || effects[i].Slot != i {
			t.Fatalf("Effects()[%d] = %+v, want %q at slot %d", i, effects[i], id, i)
		}
	}
	if total := c.TotalCost(); total != 600 {
		t.Fatalf("TotalCost() = %d, want 600", total)
	}
}

func TestSetCostUpdatesTotal(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	attachTestEffect(t, c, "eq", 0, 200)
	attachTestEffect(t, c, "compressor", 1, 300)
	changed, err := c.SetCost("eq", 400)
	if err != nil {
		t.Fatalf("SetCost: %v", err)
	}
	if changed.CostMicros != 400 {
		t.Fatalf("SetCost = %+v, want 400 microseconds", changed)
	}
	if total := c.TotalCost(); total != 700 {
		t.Fatalf("TotalCost() = %d, want 700", total)
	}
	if stats := c.Stats(); stats.Sets != 1 {
		t.Fatalf("Stats() = %+v, want one cost change", stats)
	}
}

func TestOpenFrameAdmitsWithinBudget(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	attachTestEffect(t, c, "eq", 0, 200)
	attachTestEffect(t, c, "compressor", 1, 300)
	ticket, err := c.OpenFrame()
	if err != nil {
		t.Fatalf("OpenFrame: %v", err)
	}
	if ticket.Ticket != 1 {
		t.Fatalf("OpenFrame = %+v, want ticket 1", ticket)
	}
	first, err := c.Admit(ticket.Ticket, "eq")
	if err != nil {
		t.Fatalf("Admit(eq): %v", err)
	}
	if !first.Admitted || first.Skipped || first.Slot != 0 || first.CostMicros != 200 || first.UsedMicros != 200 || first.RemainingMicros != 800 {
		t.Fatalf("Admit(eq) = %+v, want 200 microseconds used for slot 0", first)
	}
	second, err := c.Admit(ticket.Ticket, "compressor")
	if err != nil {
		t.Fatalf("Admit(compressor): %v", err)
	}
	if !second.Admitted || second.UsedMicros != 500 || second.RemainingMicros != 500 {
		t.Fatalf("Admit(compressor) = %+v, want 500 microseconds used", second)
	}
	if remaining, ok := c.Remaining(ticket.Ticket); !ok || remaining != 500 {
		t.Fatalf("Remaining = %d/%v, want 500", remaining, ok)
	}
	if stats := c.Stats(); stats.Frames != 1 || stats.Admits != 2 {
		t.Fatalf("Stats() = %+v, want one frame and two admits", stats)
	}
}

func TestOptionalEffectSkippedWhenBudgetShort(t *testing.T) {
	limits := testPaceLimits()
	limits.MaxFrameMicros = 100
	c := impl.NewChainPacer(limits)
	attachTestEffect(t, c, "eq", 0, 60)
	attachTestEffect(t, c, "reverb", 1, 80)
	if _, err := c.SetOptional("reverb", true); err != nil {
		t.Fatalf("SetOptional: %v", err)
	}
	ticket, err := c.OpenFrame()
	if err != nil {
		t.Fatalf("OpenFrame: %v", err)
	}
	if _, err := c.Admit(ticket.Ticket, "eq"); err != nil {
		t.Fatalf("Admit(eq): %v", err)
	}
	skipped, err := c.Admit(ticket.Ticket, "reverb")
	if err != nil {
		t.Fatalf("Admit(reverb): %v", err)
	}
	if skipped.Admitted || !skipped.Skipped || skipped.RemainingMicros != 40 || skipped.UsedMicros != 60 {
		t.Fatalf("Admit(reverb) = %+v, want the optional effect skipped with 40 left", skipped)
	}
	receipt, err := c.CloseFrame(ticket.Ticket)
	if err != nil {
		t.Fatalf("CloseFrame: %v", err)
	}
	if receipt.Admitted != 1 || receipt.Skipped != 1 || receipt.UsedMicros != 60 {
		t.Fatalf("CloseFrame = %+v, want one admit, one skip and 60 microseconds", receipt)
	}
	if stats := c.Stats(); stats.Skips != 1 || stats.Admits != 1 {
		t.Fatalf("Stats() = %+v, want one admit and one skip", stats)
	}
}

func TestCloseFrameReportsReceipt(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	attachTestEffect(t, c, "eq", 0, 200)
	ticket, err := c.OpenFrame()
	if err != nil {
		t.Fatalf("OpenFrame: %v", err)
	}
	if _, err := c.Admit(ticket.Ticket, "eq"); err != nil {
		t.Fatalf("Admit: %v", err)
	}
	receipt, err := c.CloseFrame(ticket.Ticket)
	if err != nil {
		t.Fatalf("CloseFrame: %v", err)
	}
	if !receipt.Closed || receipt.Ticket != ticket.Ticket || receipt.Admitted != 1 || receipt.Skipped != 0 || receipt.UsedMicros != 200 {
		t.Fatalf("CloseFrame = %+v, want a closed receipt with one admit", receipt)
	}
	if count := c.FrameCount(); count != 1 {
		t.Fatalf("FrameCount() = %d, want 1", count)
	}
	last, ok := c.LastFrame()
	if !ok || last != receipt {
		t.Fatalf("LastFrame = %+v/%v, want the closed receipt", last, ok)
	}
	stored, ok := c.FrameInfo(ticket.Ticket)
	if !ok || stored != receipt {
		t.Fatalf("FrameInfo = %+v/%v, want the closed receipt", stored, ok)
	}
	if _, err := c.CloseFrame(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("second CloseFrame = %v, want ErrTicketClosed", err)
	}
	if stats := c.Stats(); stats.Closes != 1 || stats.Frames != 1 {
		t.Fatalf("Stats() = %+v, want one frame and one close", stats)
	}
}

func TestAttachRejectsDuplicateSlot(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	attachTestEffect(t, c, "eq", 0, 200)
	if _, err := c.AttachEffect("compressor", 0, 100); !errors.Is(err, impl.ErrSlotConflict) {
		t.Fatalf("duplicate slot error = %v, want ErrSlotConflict", err)
	}
	if _, err := c.AttachEffect("eq", 1, 100); !errors.Is(err, impl.ErrEffectExists) {
		t.Fatalf("duplicate effect error = %v, want ErrEffectExists", err)
	}
	if effects := c.Effects(); len(effects) != 1 || effects[0].EffectID != "eq" {
		t.Fatalf("Effects() = %+v, want the original effect only", effects)
	}
}

func TestAdmitRejectsDisabledEffect(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	attachTestEffect(t, c, "eq", 0, 200)
	if _, err := c.Disable("eq"); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	ticket, err := c.OpenFrame()
	if err != nil {
		t.Fatalf("OpenFrame: %v", err)
	}
	if _, err := c.Admit(ticket.Ticket, "eq"); !errors.Is(err, impl.ErrEffectDisabled) {
		t.Fatalf("Admit on a disabled effect = %v, want ErrEffectDisabled", err)
	}
	if stats := c.Stats(); stats.Admits != 0 || stats.Disables != 1 {
		t.Fatalf("Stats() = %+v, want a disable without admits", stats)
	}
}

func TestAdmitRejectsStaleTicket(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	attachTestEffect(t, c, "eq", 0, 100)
	attachTestEffect(t, c, "compressor", 1, 100)
	ticket, err := c.OpenFrame()
	if err != nil {
		t.Fatalf("OpenFrame: %v", err)
	}
	if _, err := c.Admit(ticket.Ticket, "eq"); err != nil {
		t.Fatalf("Admit(eq): %v", err)
	}
	if _, err := c.CloseFrame(ticket.Ticket); err != nil {
		t.Fatalf("CloseFrame: %v", err)
	}
	if _, err := c.Admit(ticket.Ticket, "compressor"); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("Admit on a closed ticket = %v, want ErrTicketClosed", err)
	}
	if _, err := c.Admit(99, "compressor"); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("Admit on an unknown ticket = %v, want ErrTicketUnknown", err)
	}
}

func TestAdmitRejectsOutOfOrderSlot(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	attachTestEffect(t, c, "eq", 0, 100)
	attachTestEffect(t, c, "reverb", 2, 100)
	ticket, err := c.OpenFrame()
	if err != nil {
		t.Fatalf("OpenFrame: %v", err)
	}
	if _, err := c.Admit(ticket.Ticket, "reverb"); err != nil {
		t.Fatalf("Admit(reverb): %v", err)
	}
	if _, err := c.Admit(ticket.Ticket, "eq"); !errors.Is(err, impl.ErrAdmitOrder) {
		t.Fatalf("Admit at a lower slot = %v, want ErrAdmitOrder", err)
	}
	if remaining, ok := c.Remaining(ticket.Ticket); !ok || remaining != 900 {
		t.Fatalf("Remaining = %d/%v, want 900 after the rejected admit", remaining, ok)
	}
	if stats := c.Stats(); stats.Admits != 1 {
		t.Fatalf("Stats() = %+v, want one admit", stats)
	}
}

func TestAdmitRejectsOverFrameBudget(t *testing.T) {
	limits := testPaceLimits()
	limits.MaxFrameMicros = 150
	c := impl.NewChainPacer(limits)
	attachTestEffect(t, c, "reverb", 0, 200)
	ticket, err := c.OpenFrame()
	if err != nil {
		t.Fatalf("OpenFrame: %v", err)
	}
	if _, err := c.Admit(ticket.Ticket, "reverb"); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("Admit over the frame budget = %v, want ErrFrameBudget", err)
	}
	if remaining, ok := c.Remaining(ticket.Ticket); !ok || remaining != 150 {
		t.Fatalf("Remaining = %d/%v, want the untouched 150", remaining, ok)
	}
	if stats := c.Stats(); stats.Admits != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want a rejection without admits", stats)
	}
}

func TestAttachEnforcesEffectCap(t *testing.T) {
	limits := testPaceLimits()
	limits.MaxEffects = 2
	c := impl.NewChainPacer(limits)
	attachTestEffect(t, c, "eq", 0, 100)
	attachTestEffect(t, c, "compressor", 1, 100)
	if _, err := c.AttachEffect("reverb", 2, 100); !errors.Is(err, impl.ErrEffectLimit) {
		t.Fatalf("effect over the cap error = %v, want ErrEffectLimit", err)
	}
	if stats := c.Stats(); stats.Effects != 2 {
		t.Fatalf("Stats() = %+v, want two effects", stats)
	}
}

func TestFreezeLedgerRestoresOpenFrame(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	attachTestEffect(t, c, "eq", 0, 200)
	attachTestEffect(t, c, "compressor", 1, 300)
	ticket, err := c.OpenFrame()
	if err != nil {
		t.Fatalf("OpenFrame: %v", err)
	}
	if _, err := c.Admit(ticket.Ticket, "eq"); err != nil {
		t.Fatalf("Admit(eq): %v", err)
	}
	data, err := c.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger: %v", err)
	}
	restored := impl.NewChainPacer(testPaceLimits())
	if err := restored.ThawLedger(data); err != nil {
		t.Fatalf("ThawLedger: %v", err)
	}
	if info, ok := restored.Effect("eq"); !ok || info.CostMicros != 200 {
		t.Fatalf("Effect after thaw = %+v/%v, want eq restored", info, ok)
	}
	if remaining, ok := restored.Remaining(ticket.Ticket); !ok || remaining != 800 {
		t.Fatalf("Remaining after thaw = %d/%v, want the open frame restored", remaining, ok)
	}
	admitted, err := restored.Admit(ticket.Ticket, "compressor")
	if err != nil {
		t.Fatalf("Admit after thaw: %v", err)
	}
	if !admitted.Admitted || admitted.UsedMicros != 500 || admitted.RemainingMicros != 500 {
		t.Fatalf("Admit after thaw = %+v, want the frame to continue", admitted)
	}
	receipt, err := restored.CloseFrame(ticket.Ticket)
	if err != nil {
		t.Fatalf("CloseFrame after thaw: %v", err)
	}
	if receipt.Admitted != 2 || receipt.UsedMicros != 500 {
		t.Fatalf("CloseFrame after thaw = %+v, want two admits", receipt)
	}
	next, err := restored.OpenFrame()
	if err != nil {
		t.Fatalf("OpenFrame after thaw: %v", err)
	}
	if next.Ticket != 2 {
		t.Fatalf("OpenFrame after thaw = %+v, want ticket 2", next)
	}
	if stats := restored.Stats(); stats.Effects != 2 {
		t.Fatalf("Stats() after thaw = %+v, want two effects", stats)
	}
}

func TestThawLedgerRejectsBadPayload(t *testing.T) {
	c := impl.NewChainPacer(testPaceLimits())
	attachTestEffect(t, c, "eq", 0, 200)
	data, err := c.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger: %v", err)
	}
	bad := [][]byte{nil, {}, []byte("{"), data[:len(data)/2]}
	for i, payload := range bad {
		if err := c.ThawLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("ThawLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if info, ok := c.Effect("eq"); !ok || info.CostMicros != 200 {
			t.Fatalf("Effect after rejected payload %d = %+v/%v, want the untouched chain", i, info, ok)
		}
	}
}

func TestConcurrentFramesAdmitSeparately(t *testing.T) {
	limits := testPaceLimits()
	limits.MaxEffects = 8
	c := impl.NewChainPacer(limits)
	ids := []string{"eq", "compressor", "reverb", "exciter"}
	for i, id := range ids {
		attachTestEffect(t, c, id, i, 100)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	receipts := make([]impl.FrameReceipt, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(index int, effect string) {
			defer wg.Done()
			ticket, err := c.OpenFrame()
			if err != nil {
				errs[index] = err
				return
			}
			if _, err := c.Admit(ticket.Ticket, effect); err != nil {
				errs[index] = err
				return
			}
			receipts[index], errs[index] = c.CloseFrame(ticket.Ticket)
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("effect %q failed: %v", id, errs[i])
		}
		if !receipts[i].Closed || receipts[i].Admitted != 1 || receipts[i].UsedMicros != 100 {
			t.Fatalf("receipt for %q = %+v, want one admitted effect", id, receipts[i])
		}
	}
	if count := c.FrameCount(); count != len(ids) {
		t.Fatalf("FrameCount() = %d, want %d", count, len(ids))
	}
	if stats := c.Stats(); stats.Frames != 4 || stats.Admits != 4 || stats.Closes != 4 {
		t.Fatalf("Stats() = %+v, want four frames, admits and closes", stats)
	}
}

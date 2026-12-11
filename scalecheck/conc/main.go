package main

import (
	"fmt"
	"sync"

	impl "gsb/batch69-go-game-effect-chain-latency"
)

func main() {
	c := impl.NewChainPacer(impl.PaceLimits{MaxEffects: 4, MaxFrameMicros: 1000, MaxAdmitsPerFrame: 4, MaxComparePerFrame: 16})
	ids := []string{"eq", "comp", "verb", "exc"}
	for i, id := range ids {
		if _, err := c.AttachEffect(id, i, 100); err != nil {
			panic(err)
		}
	}
	ticket, _ := c.OpenFrame()
	var wg sync.WaitGroup
	ok, dup := 0, 0
	var mu sync.Mutex
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			view, err := c.Admit(ticket.Ticket, "eq")
			mu.Lock()
			defer mu.Unlock()
			if err == nil && view.Admitted {
				ok++
			} else {
				dup++
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		panic(fmt.Sprintf("same-effect concurrent admit: ok=%d dup=%d", ok, dup))
	}
	rem, _ := c.Remaining(ticket.Ticket)
	if rem != 900 {
		panic(fmt.Sprintf("budget charged twice: remaining=%d", rem))
	}
	receipt, err := c.CloseFrame(ticket.Ticket)
	if err != nil || receipt.Admitted != 1 || receipt.UsedMicros != 100 {
		panic(fmt.Sprintf("receipt=%+v err=%v", receipt, err))
	}
	if _, err := c.Admit(ticket.Ticket, "comp"); err != impl.ErrTicketClosed {
		panic("stale ticket still admits")
	}
	if _, err := c.CloseFrame(ticket.Ticket); err != impl.ErrTicketClosed {
		panic("double close allowed")
	}

	t2, _ := c.OpenFrame()
	if _, err := c.Admit(t2.Ticket, "eq"); err != nil {
		panic(err)
	}
	data, err := c.FreezeLedger()
	if err != nil {
		panic(err)
	}
	r2 := impl.NewChainPacer(impl.PaceLimits{MaxEffects: 4, MaxFrameMicros: 1000, MaxAdmitsPerFrame: 4, MaxComparePerFrame: 16})
	if err := r2.ThawLedger(data); err != nil {
		panic(err)
	}
	next, err := r2.OpenFrame()
	if err != nil || next.Ticket != 3 {
		panic(fmt.Sprintf("seq not restored: %+v %v", next, err))
	}
	if rem, ok := r2.Remaining(t2.Ticket); !ok || rem != 900 {
		panic(fmt.Sprintf("open frame not restored rem=%d ok=%v", rem, ok))
	}
	if info, ok := r2.FrameInfo(ticket.Ticket); !ok || !info.Closed || info.Admitted != 1 {
		panic("closed frame receipt lost across freeze")
	}
	if st := r2.Stats(); st.Frames != 3 || st.Admits != 2 || st.Closes != 1 {
		panic(fmt.Sprintf("counters not restored: %+v", st))
	}

	if _, err := c.SetSlot("eq", 1); err != impl.ErrSlotConflict {
		panic(fmt.Sprintf("expected slot conflict, got %v", err))
	}
	if slot, ok := c.SlotOf("eq"); !ok || slot != 0 {
		panic("rejected move changed the slot")
	}
	if effs := c.Effects(); effs[0].EffectID != "eq" {
		panic("rejected move reordered the chain")
	}
	fmt.Println("CONC_OK")
}

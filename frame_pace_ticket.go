package task

import (
	"bytes"
	"encoding/json"
)

// OpenFrame opens one frame window and issues a fresh ticket.
func (c *ChainPacer) OpenFrame() (FrameTicket, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	ticket := c.seq
	c.frames[ticket] = &frameEntry{
		ticket:   ticket,
		lastSlot: -1,
		seen:     make(map[string]bool),
		open:     true,
	}
	c.stats.Frames++
	return FrameTicket{Ticket: ticket}, nil
}

// Admit admits one effect into an open frame window in slot order. Required
// effects that do not fit the remaining budget are rejected; optional ones are
// skipped and reported as such. Every admit inspects exactly one slot record,
// so the per-frame compare budget cannot be consumed by a chain scan.
func (c *ChainPacer) Admit(ticket uint64, effectID string) (AdmitView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	frame, ok := c.frames[ticket]
	if !ok {
		return AdmitView{}, ErrTicketUnknown
	}
	if !frame.open {
		return AdmitView{}, ErrTicketClosed
	}
	row, ok := c.effects[effectID]
	if !ok {
		return AdmitView{}, ErrEffectMissing
	}

	// Looking the effect's slot record up is the only comparison an admit
	// performs; it is charged before any rejection so callers always see the
	// work the frame account paid for.
	frame.compares++
	c.stats.Compares++
	c.lastCmp = frame.compares

	if !row.info.Enabled {
		c.stats.Rejected++
		return AdmitView{}, ErrEffectDisabled
	}
	if frame.seen[effectID] || row.info.Slot <= frame.lastSlot {
		c.stats.Rejected++
		return AdmitView{}, ErrAdmitOrder
	}
	if frame.compares > int64(c.limits.MaxComparePerFrame) ||
		frame.admitted >= c.limits.MaxAdmitsPerFrame {
		c.stats.Rejected++
		return AdmitView{}, ErrAdmitLimit
	}

	remaining := c.limits.MaxFrameMicros - frame.used
	view := AdmitView{
		Ticket:          ticket,
		EffectID:        effectID,
		Slot:            row.info.Slot,
		CostMicros:      row.info.CostMicros,
		UsedMicros:      frame.used,
		RemainingMicros: remaining,
	}

	if row.info.CostMicros > remaining {
		if row.info.Optional {
			// A skip advances the slot order and marks the effect as seen, but
			// never touches the budget or the admitted count.
			frame.skipped++
			frame.lastSlot = row.info.Slot
			frame.seen[effectID] = true
			c.stats.Skips++
			view.Skipped = true
			return view, nil
		}
		c.stats.Rejected++
		return AdmitView{}, ErrFrameBudget
	}

	frame.used += row.info.CostMicros
	frame.admitted++
	frame.lastSlot = row.info.Slot
	frame.seen[effectID] = true
	c.stats.Admits++
	view.Admitted = true
	view.UsedMicros = frame.used
	view.RemainingMicros = c.limits.MaxFrameMicros - frame.used
	return view, nil
}

// CloseFrame settles one open frame window and returns its receipt. A closed
// ticket keeps its receipt but can never admit or close again.
func (c *ChainPacer) CloseFrame(ticket uint64) (FrameReceipt, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	frame, ok := c.frames[ticket]
	if !ok {
		return FrameReceipt{}, ErrTicketUnknown
	}
	if !frame.open {
		return FrameReceipt{}, ErrTicketClosed
	}
	frame.open = false
	receipt := FrameReceipt{
		Ticket:     ticket,
		Admitted:   frame.admitted,
		Skipped:    frame.skipped,
		UsedMicros: frame.used,
		Closed:     true,
	}
	c.last = receipt
	c.closed++
	c.stats.Closes++
	return receipt, nil
}

// FrameInfo returns the receipt or the open account of one frame ticket.
func (c *ChainPacer) FrameInfo(ticket uint64) (FrameReceipt, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	frame, ok := c.frames[ticket]
	if !ok {
		return FrameReceipt{}, false
	}
	return FrameReceipt{
		Ticket:     ticket,
		Admitted:   frame.admitted,
		Skipped:    frame.skipped,
		UsedMicros: frame.used,
		Closed:     !frame.open,
	}, true
}

// LastFrame reports the most recently closed frame receipt.
func (c *ChainPacer) LastFrame() (FrameReceipt, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed == 0 {
		return FrameReceipt{}, false
	}
	return c.last, true
}

// FrameCount reports how many frame windows have been closed.
func (c *ChainPacer) FrameCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// Remaining reports the remaining frame budget of one open ticket.
func (c *ChainPacer) Remaining(ticket uint64) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	frame, ok := c.frames[ticket]
	if !ok || !frame.open {
		return 0, false
	}
	return c.limits.MaxFrameMicros - frame.used, true
}

// Stats reports the counters of the pacer.
func (c *ChainPacer) Stats() PaceStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := c.stats
	stats.Effects = len(c.effects)
	return stats
}

// Compares reports how many slot records the last admit compared.
func (c *ChainPacer) Compares() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastCmp
}

// FreezeLedger exports the effects, open frame accounts, receipts and counters
// as an opaque byte string.
func (c *ChainPacer) FreezeLedger() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ledger := paceLedger{
		Limits:  c.limits,
		Seq:     c.seq,
		Effects: make([]EffectInfo, 0, len(c.effects)),
		Frames:  make([]frameLedger, 0, len(c.frames)),
		Last:    c.last,
		Closed:  c.closed,
		Stats:   c.stats,
	}
	for _, row := range c.slots {
		if row != nil {
			ledger.Effects = append(ledger.Effects, row.info)
		}
	}
	for _, frame := range c.frames {
		entry := frameLedger{
			Ticket:   frame.ticket,
			Used:     frame.used,
			Admitted: frame.admitted,
			Skipped:  frame.skipped,
			LastSlot: frame.lastSlot,
			Seen:     make([]string, 0, len(frame.seen)),
			Open:     frame.open,
		}
		for id := range frame.seen {
			entry.Seen = append(entry.Seen, id)
		}
		ledger.Frames = append(ledger.Frames, entry)
	}
	return marshalPaceLedger(ledger)
}

// ThawLedger replaces the whole pacer state with a frozen payload after
// validating it completely. A malformed payload leaves the pacer untouched.
func (c *ChainPacer) ThawLedger(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedger
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var ledger paceLedger
	if err := decoder.Decode(&ledger); err != nil {
		return ErrBadLedger
	}
	if decoder.More() {
		return ErrBadLedger
	}
	if err := validateLedger(ledger); err != nil {
		return err
	}

	effects := make(map[string]*effectRow, len(ledger.Effects))
	slots := make([]*effectRow, ledger.Limits.MaxEffects)
	enabled, total := 0, 0
	for _, info := range ledger.Effects {
		if _, dup := effects[info.EffectID]; dup {
			return ErrBadLedger
		}
		if info.Slot < 0 || info.Slot >= ledger.Limits.MaxEffects || slots[info.Slot] != nil {
			return ErrBadLedger
		}
		row := &effectRow{info: info}
		effects[info.EffectID] = row
		slots[info.Slot] = row
		if info.Enabled {
			enabled++
			total += info.CostMicros
		}
	}

	frames := make(map[uint64]*frameEntry, len(ledger.Frames))
	closed := 0
	for _, entry := range ledger.Frames {
		if entry.Ticket == 0 || entry.Ticket > ledger.Seq {
			return ErrBadLedger
		}
		if _, dup := frames[entry.Ticket]; dup {
			return ErrBadLedger
		}
		if entry.Used < 0 || entry.Admitted < 0 || entry.Skipped < 0 {
			return ErrBadLedger
		}
		if !entry.Open {
			closed++
		}
		seen := make(map[string]bool, len(entry.Seen))
		for _, id := range entry.Seen {
			row, ok := effects[id]
			if !ok {
				return ErrBadLedger
			}
			if seen[id] {
				return ErrBadLedger
			}
			seen[id] = true
			if row.info.Slot > entry.LastSlot {
				return ErrBadLedger
			}
		}
		frames[entry.Ticket] = &frameEntry{
			ticket:   entry.Ticket,
			used:     entry.Used,
			admitted: entry.Admitted,
			skipped:  entry.Skipped,
			lastSlot: entry.LastSlot,
			seen:     seen,
			open:     entry.Open,
		}
	}
	if closed != ledger.Closed || ledger.Closed < 0 || ledger.Closed > len(ledger.Frames) {
		return ErrBadLedger
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.limits = ledger.Limits
	c.seq = ledger.Seq
	c.effects = effects
	c.slots = slots
	c.frames = frames
	c.last = ledger.Last
	c.closed = ledger.Closed
	c.enabled = enabled
	c.total = total
	c.lastCmp = 0
	c.stats = ledger.Stats
	c.stats.Effects = len(effects)
	return nil
}

// validateLedger checks the serialized ledger before any state is touched.
func validateLedger(ledger paceLedger) error {
	if !validLimits(ledger.Limits) {
		return ErrBadLedger
	}
	if ledger.Seq < uint64(len(ledger.Frames)) {
		return ErrBadLedger
	}
	if len(ledger.Effects) > ledger.Limits.MaxEffects {
		return ErrBadLedger
	}
	if ledger.Last.Closed && ledger.Closed == 0 {
		return ErrBadLedger
	}
	return nil
}

// ResetChain clears every effect and every frame account.
func (c *ChainPacer) ResetChain() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	limits := c.limits
	c.limits = limits
	c.seq = 0
	c.effects = make(map[string]*effectRow)
	c.slots = make([]*effectRow, limits.MaxEffects)
	c.frames = make(map[uint64]*frameEntry)
	c.last = FrameReceipt{}
	c.closed = 0
	c.enabled = 0
	c.total = 0
	c.lastCmp = 0
	c.stats = PaceStats{}
	return nil
}

// paceLedger is the serialized form sealed inside the opaque frozen payload.
type paceLedger struct {
	Limits  PaceLimits
	Seq     uint64
	Effects []EffectInfo
	Frames  []frameLedger
	Last    FrameReceipt
	Closed  int
	Stats   PaceStats
}

// frameLedger is the serialized account of one frame window.
type frameLedger struct {
	Ticket   uint64
	Used     int
	Admitted int
	Skipped  int
	LastSlot int
	Seen     []string
	Open     bool
}

// marshalPaceLedger encodes the payload the frozen envelope carries.
func marshalPaceLedger(ledger paceLedger) ([]byte, error) {
	return json.Marshal(ledger)
}

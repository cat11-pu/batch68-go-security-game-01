package task

import (
	"errors"
	"sync"
)

// Errors reported by the chain pacer.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrEffectExists    = errors.New("effect already attached")
	ErrEffectMissing   = errors.New("effect not attached")
	ErrSlotConflict    = errors.New("slot already occupied")
	ErrSlotRange       = errors.New("slot outside the chain")
	ErrEffectLimit     = errors.New("effect capacity exhausted")
	ErrTicketUnknown   = errors.New("frame ticket unknown")
	ErrTicketClosed    = errors.New("frame ticket already closed")
	ErrEffectDisabled  = errors.New("effect is disabled")
	ErrAdmitOrder      = errors.New("effect slot is not after the last admitted slot")
	ErrFrameBudget     = errors.New("frame latency budget exhausted")
	ErrAdmitLimit      = errors.New("frame admit limit reached")
	ErrBadLedger       = errors.New("malformed ledger")
)

// PaceLimits bounds one chain pacer. MaxFrameMicros is the latency budget of
// one frame, MaxAdmitsPerFrame the number of effects one frame may admit and
// MaxComparePerFrame the number of slot records one admit may inspect.
type PaceLimits struct {
	MaxEffects         int
	MaxFrameMicros     int
	MaxAdmitsPerFrame  int
	MaxComparePerFrame int
}

// EffectInfo is the externally visible state of one audio effect. Optional
// effects are skipped when the frame budget cannot cover them.
type EffectInfo struct {
	EffectID   string
	Slot       int
	CostMicros int
	Optional   bool
	Enabled    bool
}

// FrameTicket is the receipt issued when one frame window opens.
type FrameTicket struct {
	Ticket uint64
}

// AdmitView is the outcome of one admit call.
type AdmitView struct {
	Ticket          uint64
	EffectID        string
	Slot            int
	CostMicros      int
	Admitted        bool
	Skipped         bool
	UsedMicros      int
	RemainingMicros int
}

// FrameReceipt is the settled account of one frame window.
type FrameReceipt struct {
	Ticket     uint64
	Admitted   int
	Skipped    int
	UsedMicros int
	Closed     bool
}

// PaceStats counts the activity of one pacer.
type PaceStats struct {
	Effects  int
	Attaches int64
	Detaches int64
	Sets     int64
	Enables  int64
	Disables int64
	Slots    int64
	Frames   int64
	Admits   int64
	Skips    int64
	Closes   int64
	Rejected int64
	Compares int64
}

// ChainPacer admits audio effects into per-frame latency windows.
//
// The chain keeps two indexes of the same slot ledger: effects keyed by id for
// O(1) lookup and a slot-indexed slice for O(1) order and occupancy checks.
// No admit ever scans or reorders the chain, so a frame touches a constant
// number of slot records regardless of how many effects are attached.
type ChainPacer struct {
	mu      sync.Mutex
	limits  PaceLimits
	seq     uint64
	effects map[string]*effectRow
	slots   []*effectRow
	frames  map[uint64]*frameEntry
	last    FrameReceipt
	closed  int
	enabled int
	total   int
	lastCmp int64
	stats   PaceStats
}

// effectRow keeps the slot state of one effect.
type effectRow struct {
	info EffectInfo
}

// frameEntry keeps the open account of one frame window.
type frameEntry struct {
	ticket   uint64
	used     int
	admitted int
	skipped  int
	lastSlot int
	seen     map[string]bool
	open     bool
	compares int64
}

// NewChainPacer builds an empty pacer with the given limits.
func NewChainPacer(limits PaceLimits) *ChainPacer {
	capacity := 0
	if limits.MaxEffects > 0 {
		capacity = limits.MaxEffects
	}
	return &ChainPacer{
		limits:  limits,
		effects: make(map[string]*effectRow),
		slots:   make([]*effectRow, capacity),
		frames:  make(map[uint64]*frameEntry),
	}
}

// Config returns the limits the pacer was built with.
func (c *ChainPacer) Config() PaceLimits {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.limits
}

// validLimits reports whether every bound is a positive integer.
func validLimits(limits PaceLimits) bool {
	return limits.MaxEffects > 0 &&
		limits.MaxFrameMicros > 0 &&
		limits.MaxAdmitsPerFrame > 0 &&
		limits.MaxComparePerFrame > 0
}

// ApplyLimits replaces the bounds of the pacer.
func (c *ChainPacer) ApplyLimits(limits PaceLimits) error {
	if !validLimits(limits) {
		return ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.effects) > limits.MaxEffects {
		return ErrInvalidArgument
	}
	if len(c.slots) < limits.MaxEffects {
		grown := make([]*effectRow, limits.MaxEffects)
		copy(grown, c.slots)
		c.slots = grown
	}
	c.limits = limits
	return nil
}

// AttachEffect attaches one effect to a slot.
func (c *ChainPacer) AttachEffect(id string, slot, costMicros int) (EffectInfo, error) {
	if id == "" || costMicros < 0 {
		return EffectInfo{}, ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.effects[id]; exists {
		return EffectInfo{}, ErrEffectExists
	}
	if len(c.effects) >= c.limits.MaxEffects {
		return EffectInfo{}, ErrEffectLimit
	}
	if slot < 0 || slot >= c.limits.MaxEffects || slot >= len(c.slots) {
		return EffectInfo{}, ErrSlotRange
	}
	if c.slots[slot] != nil {
		return EffectInfo{}, ErrSlotConflict
	}
	info := EffectInfo{
		EffectID:   id,
		Slot:       slot,
		CostMicros: costMicros,
		Enabled:    true,
	}
	row := &effectRow{info: info}
	c.effects[id] = row
	c.slots[slot] = row
	c.enabled++
	c.total += costMicros
	c.stats.Effects = len(c.effects)
	c.stats.Attaches++
	return info, nil
}

// DetachEffect removes one effect from the chain.
func (c *ChainPacer) DetachEffect(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.effects[id]
	if !ok {
		return ErrEffectMissing
	}
	delete(c.effects, id)
	c.slots[row.info.Slot] = nil
	if row.info.Enabled {
		c.enabled--
		c.total -= row.info.CostMicros
	}
	c.stats.Effects = len(c.effects)
	c.stats.Detaches++
	return nil
}

// Effect returns the public view of one effect.
func (c *ChainPacer) Effect(id string) (EffectInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.effects[id]
	if !ok {
		return EffectInfo{}, false
	}
	return row.info, true
}

// Effects returns every effect in slot order.
func (c *ChainPacer) Effects() []EffectInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.effects) == 0 {
		return nil
	}
	out := make([]EffectInfo, 0, len(c.effects))
	for _, row := range c.slots {
		if row != nil {
			out = append(out, row.info)
		}
	}
	return out
}

// SetCost changes the latency cost of one effect.
func (c *ChainPacer) SetCost(id string, costMicros int) (EffectInfo, error) {
	if costMicros < 0 {
		return EffectInfo{}, ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.effects[id]
	if !ok {
		return EffectInfo{}, ErrEffectMissing
	}
	if row.info.Enabled {
		c.total += costMicros - row.info.CostMicros
	}
	row.info.CostMicros = costMicros
	c.stats.Sets++
	return row.info, nil
}

// SetOptional marks one effect as optional or required.
func (c *ChainPacer) SetOptional(id string, optional bool) (EffectInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.effects[id]
	if !ok {
		return EffectInfo{}, ErrEffectMissing
	}
	row.info.Optional = optional
	c.stats.Sets++
	return row.info, nil
}

// Enable enables one effect.
func (c *ChainPacer) Enable(id string) (EffectInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.effects[id]
	if !ok {
		return EffectInfo{}, ErrEffectMissing
	}
	if !row.info.Enabled {
		row.info.Enabled = true
		c.enabled++
		c.total += row.info.CostMicros
	}
	c.stats.Enables++
	return row.info, nil
}

// Disable disables one effect without detaching it.
func (c *ChainPacer) Disable(id string) (EffectInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.effects[id]
	if !ok {
		return EffectInfo{}, ErrEffectMissing
	}
	if row.info.Enabled {
		row.info.Enabled = false
		c.enabled--
		c.total -= row.info.CostMicros
	}
	c.stats.Disables++
	return row.info, nil
}

// SetSlot moves one effect to another free slot. A rejected move leaves both
// the slot and the admit order untouched.
func (c *ChainPacer) SetSlot(id string, slot int) (EffectInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.effects[id]
	if !ok {
		return EffectInfo{}, ErrEffectMissing
	}
	if slot < 0 || slot >= c.limits.MaxEffects || slot >= len(c.slots) {
		return EffectInfo{}, ErrSlotRange
	}
	if occupant := c.slots[slot]; occupant != nil && occupant != row {
		return EffectInfo{}, ErrSlotConflict
	}
	if row.info.Slot == slot {
		return row.info, nil
	}
	c.slots[row.info.Slot] = nil
	c.slots[slot] = row
	row.info.Slot = slot
	c.stats.Slots++
	return row.info, nil
}

// SlotOf reports the slot of one effect.
func (c *ChainPacer) SlotOf(id string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.effects[id]
	if !ok {
		return 0, false
	}
	return row.info.Slot, true
}

// EnabledCount reports how many effects are enabled.
func (c *ChainPacer) EnabledCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enabled
}

// TotalCost reports the summed cost of every enabled effect.
func (c *ChainPacer) TotalCost() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while maintaining the population account.
var (
	ErrInvalidConfig   = errors.New("invalid supply config")
	ErrInvalidRequest  = errors.New("invalid supply request")
	ErrStaleGeneration = errors.New("stale cap source generation")
	ErrNotFound        = errors.New("cap source or order not found")
	ErrDuplicateOrder  = errors.New("duplicate training order")
	ErrQueueFull       = errors.New("building training queue is full")
	ErrReserveExceeded = errors.New("reserve budget exceeded")
	ErrCapExceeded     = errors.New("population cap exceeded")
	ErrNoResources     = errors.New("insufficient resources")
	ErrOverCap         = errors.New("population above cap")
	ErrBadSnapshot     = errors.New("bad supply snapshot")
)

// CapSource is one building that contributes population headroom.
type CapSource struct {
	ID         string
	Pop        int
	Generation int
}

// TrainingOrder is one reservation in a building training queue.
type TrainingOrder struct {
	OrderID   string
	Building  string
	Total     int
	Remaining int
	Halted    bool
}

// CapState is the observable population account.
type CapState struct {
	Cap       int
	Used      int
	Reserved  int
	Free      int
	Resources int
	OverCap   bool
	Orders    int
	Units     int
}

// OrderResult reports one accepted training order.
type OrderResult struct {
	OrderID   string
	Remaining int
	Reserved  int
	Resources int
}

// OrderView describes one pending training order.
type OrderView struct {
	OrderID   string
	Building  string
	Total     int
	Remaining int
	Halted    bool
}

// Refund reports a cancelled training order.
type Refund struct {
	OrderID string
	Amount  int
	Pop     int
}

// AdvanceReport reports one batch of training frames.
type AdvanceReport struct {
	Frames    int
	Completed []string
	Halted    []string
	OverCap   bool
}

// SupplyStats reports cumulative counters.
type SupplyStats struct {
	Frames    int
	Enqueued  int
	Completed int
	Cancelled int
	Rejected  int
	Released  int
}

// SupplyCapReservation owns cap sources, alive population, reservations,
// resource deduction, over-cap halting and snapshot recovery.
type SupplyCapReservation struct {
	mu sync.Mutex

	cfg SupplyConfig

	sources   map[string]CapSource
	orders    []TrainingOrder
	used      int
	reserved  int
	resources int
	units     int
	frame     int

	stats SupplyStats
}

// SupplyConfig carries the population, resource and queue bounds.
type SupplyConfig struct {
	BaseCap              int
	StartResources       int
	UnitPop              int
	UnitCost             int
	TrainFrames          int
	MaxOrdersPerBuilding int
	MaxReserve           int
}

// NewSupplyCapReservation validates the bounds and builds an empty account.
func NewSupplyCapReservation(cfg SupplyConfig) (*SupplyCapReservation, error) {
	return nil, errNotImplemented
}

// Config returns the bounds the account was built with.
func (a *SupplyCapReservation) Config() SupplyConfig {
	return SupplyConfig{}
}

// AddCapSource registers or replaces one building that provides headroom.
func (a *SupplyCapReservation) AddCapSource(id string, pop, generation int) (CapState, error) {
	return CapState{}, errNotImplemented
}

// RemoveCapSource drops one building after generation validation.
func (a *SupplyCapReservation) RemoveCapSource(id string, generation int) (CapState, error) {
	return CapState{}, errNotImplemented
}

// Enqueue reserves population and resources for one training order.
func (a *SupplyCapReservation) Enqueue(orderID, building string) (OrderResult, error) {
	return OrderResult{}, errNotImplemented
}

// Advance runs the given number of training frames.
func (a *SupplyCapReservation) Advance(ticks int) (AdvanceReport, error) {
	return AdvanceReport{}, errNotImplemented
}

// Cancel removes an order and refunds the unfinished share.
func (a *SupplyCapReservation) Cancel(orderID string) (Refund, error) {
	return Refund{}, errNotImplemented
}

// ReleaseUnits frees the population of dead units.
func (a *SupplyCapReservation) ReleaseUnits(count int) (CapState, error) {
	return CapState{}, errNotImplemented
}

// Orders returns the pending training orders in insertion order.
func (a *SupplyCapReservation) Orders() []OrderView {
	return nil
}

// State reports the current population account.
func (a *SupplyCapReservation) State() CapState {
	return CapState{}
}

// Snapshot exports the full account state.
func (a *SupplyCapReservation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full account state from a snapshot.
func (a *SupplyCapReservation) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative counters.
func (a *SupplyCapReservation) Stats() SupplyStats {
	return SupplyStats{}
}

package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the parameter layer stack.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrVariantExists     = errors.New("variant already open")
	ErrVariantMissing    = errors.New("variant not open")
	ErrVariantCap        = errors.New("variant capacity exhausted")
	ErrLayerMissing      = errors.New("layer not found")
	ErrLayerSealed       = errors.New("layer is sealed")
	ErrLayerCap          = errors.New("layer capacity exhausted")
	ErrParamMissing      = errors.New("parameter not set")
	ErrParamCap          = errors.New("parameter capacity exhausted")
	ErrCheckpointMissing = errors.New("checkpoint not found")
	ErrCheckpointStale   = errors.New("checkpoint points at a discarded layer")
	ErrResolveBudget     = errors.New("resolve budget exhausted")
	ErrBadLedger         = errors.New("malformed stack ledger")
)

// StackLimits bounds one parameter layer stack.
type StackLimits struct {
	MaxVariants       int
	MaxLayersPerStack int
	MaxParamsPerLayer int
	ResolveBudget     int64
	MaxScanPerResolve int
}

// VariantView is the externally visible state of one material variant.
type VariantView struct {
	VariantID   string
	Generation  uint64
	Layers      int
	Sealed      int
	Params      int
	Checkpoints int
	TopLayer    uint64
}

// LayerView is the externally visible state of one parameter layer.
type LayerView struct {
	VariantID string
	Layer     uint64
	Sealed    bool
	Params    int
	Revision  uint64
}

// ParamView is one parameter entry together with the layer that supplies it.
type ParamView struct {
	VariantID string
	Layer     uint64
	Name      string
	Value     float64
	Inherited bool
}

// CheckpointView records the layer position pinned by one checkpoint.
type CheckpointView struct {
	VariantID  string
	Checkpoint uint64
	Layer      uint64
	Layers     int
	Generation uint64
}

// ResolvedParams is the flattened parameter set of one variant.
type ResolvedParams struct {
	VariantID  string
	Generation uint64
	Layers     int
	Params     []ParamView
}

// StackStats counts the activity of one parameter layer stack.
type StackStats struct {
	Variants    int
	Opened      int
	Dropped     int
	Pushes      int64
	Seals       int64
	Sets        int64
	Unsets      int64
	Merges      int64
	Rewinds     int64
	Resolves    int64
	Rejected    int64
	Reads       int64
	BudgetSpent int64
}

// layerEntry keeps one layer and its own parameter entries.
type layerEntry struct {
	view     LayerView
	params   map[string]float64
	revision uint64
}

// stackEntry keeps the layers and checkpoints of one variant.
type stackEntry struct {
	view        VariantView
	layers      []*layerEntry
	checkpoints map[uint64]*CheckpointView
	nextLayer   uint64
	nextCp      uint64
}

// ParamLayerStack keeps an ordered stack of parameter layers per material
// variant.
type ParamLayerStack struct {
	limits StackLimits

	mu       sync.Mutex
	variants map[string]*stackEntry
	spent    int64
	stats    StackStats
}

// NewParamLayerStack builds an empty parameter layer stack with the given
// bounds.
func NewParamLayerStack(cfg StackLimits) *ParamLayerStack {
	return &ParamLayerStack{
		limits:   cfg,
		variants: make(map[string]*stackEntry),
	}
}

// ApplyLimits replaces the bounds and resets the parse budget.
func (s *ParamLayerStack) ApplyLimits(cfg StackLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the stack was built with.
func (s *ParamLayerStack) Limits() StackLimits {
	return StackLimits{}
}

// OpenVariant starts a variant with a single open base layer.
func (s *ParamLayerStack) OpenVariant(id string) (VariantView, error) {
	return VariantView{}, errNotImplemented
}

// CloseVariant removes one variant and its layers and checkpoints.
func (s *ParamLayerStack) CloseVariant(id string) (VariantView, error) {
	return VariantView{}, errNotImplemented
}

// VariantInfo reports the public view of one variant.
func (s *ParamLayerStack) VariantInfo(id string) (VariantView, bool) {
	return VariantView{}, false
}

// ListVariants reports every open variant ordered by identifier.
func (s *ParamLayerStack) ListVariants() []VariantView {
	return nil
}

// PushLayer adds a new open layer on top of the stack.
func (s *ParamLayerStack) PushLayer(id string) (LayerView, error) {
	return LayerView{}, errNotImplemented
}

// SealTop seals the top layer so it no longer accepts parameter writes.
func (s *ParamLayerStack) SealTop(id string) (LayerView, error) {
	return LayerView{}, errNotImplemented
}

// SetParam writes one parameter into the open top layer.
func (s *ParamLayerStack) SetParam(id, name string, value float64) (ParamView, error) {
	return ParamView{}, errNotImplemented
}

// UnsetParam removes one parameter from the open top layer and reports the
// value that becomes effective again.
func (s *ParamLayerStack) UnsetParam(id, name string) (ParamView, error) {
	return ParamView{}, errNotImplemented
}

// ParamAt reports the effective parameter of one variant without charging the
// resolve budget.
func (s *ParamLayerStack) ParamAt(id, name string) (ParamView, bool) {
	return ParamView{}, false
}

// LayerInfo reports one layer of a variant.
func (s *ParamLayerStack) LayerInfo(id string, layer uint64) (LayerView, bool) {
	return LayerView{}, false
}

// ListLayers reports every layer of one variant in stack order.
func (s *ParamLayerStack) ListLayers(id string) []LayerView {
	return nil
}

// TopLayer reports the open top layer of one variant.
func (s *ParamLayerStack) TopLayer(id string) (LayerView, bool) {
	return LayerView{}, false
}

// Stats reports the counters of the stack.
func (s *ParamLayerStack) Stats() StackStats {
	return StackStats{}
}

// ResolveBudgetLeft reports how many parameter reads the stack may still
// spend.
func (s *ParamLayerStack) ResolveBudgetLeft() int64 {
	return 0
}

// ExportStack exports the variants, layers, checkpoints and counters.
func (s *ParamLayerStack) ExportStack() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadStack replaces the whole stack state with a ledger.
func (s *ParamLayerStack) LoadStack(data []byte) error {
	return errNotImplemented
}

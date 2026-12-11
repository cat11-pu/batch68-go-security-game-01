package task

import (
	"errors"
	"sort"
	"sync"
)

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
	view   LayerView
	params map[string]float64
}

// effectiveValue is the current value of one parameter and the layer that
// supplies it.
type effectiveValue struct {
	value float64
	layer uint64
}

// stackEntry keeps the layers and checkpoints of one variant. Effective
// parameters are maintained incrementally so a resolve never has to walk the
// layer stack.
type stackEntry struct {
	view   VariantView
	layers []*layerEntry

	effective   map[string]effectiveValue
	occurrences map[string][]uint64

	checkpoints      map[uint64]CheckpointView
	staleCheckpoints map[uint64]struct{}

	nextLayer uint64
	nextCp    uint64

	paramCount  int
	sealedCount int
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

func validLimits(cfg StackLimits) bool {
	return cfg.MaxVariants > 0 &&
		cfg.MaxLayersPerStack > 0 &&
		cfg.MaxParamsPerLayer > 0 &&
		cfg.ResolveBudget > 0 &&
		cfg.MaxScanPerResolve > 0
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
	if !validLimits(cfg) {
		return ErrInvalidArgument
	}
	s.mu.Lock()
	s.limits = cfg
	s.spent = 0
	s.mu.Unlock()
	return nil
}

// Limits returns the bounds the stack was built with.
func (s *ParamLayerStack) Limits() StackLimits {
	s.mu.Lock()
	cfg := s.limits
	s.mu.Unlock()
	return cfg
}

func newStackEntry(id string) *stackEntry {
	layer := &layerEntry{
		view: LayerView{VariantID: id, Layer: 1},
	}
	return &stackEntry{
		view: VariantView{
			VariantID:  id,
			Generation: 1,
			Layers:     1,
			TopLayer:   1,
		},
		layers:    []*layerEntry{layer},
		nextLayer: 2,
		nextCp:    1,
	}
}

func (st *stackEntry) top() *layerEntry {
	return st.layers[len(st.layers)-1]
}

func (st *stackEntry) publicView() VariantView {
	return VariantView{
		VariantID:   st.view.VariantID,
		Generation:  st.view.Generation,
		Layers:      len(st.layers),
		Sealed:      st.sealedCount,
		Params:      st.paramCount,
		Checkpoints: len(st.checkpoints),
		TopLayer:    st.top().view.Layer,
	}
}

func (st *stackEntry) layerIndex(layer uint64) int {
	idx := sort.Search(len(st.layers), func(i int) bool {
		return st.layers[i].view.Layer >= layer
	})
	if idx < len(st.layers) && st.layers[idx].view.Layer == layer {
		return idx
	}
	return -1
}

func (st *stackEntry) paramView(name string, value effectiveValue) ParamView {
	return ParamView{
		VariantID: st.view.VariantID,
		Layer:     value.layer,
		Name:      name,
		Value:     value.value,
		Inherited: value.layer != st.top().view.Layer,
	}
}

func (st *stackEntry) setEffective(name string, value float64, layer uint64) {
	if st.effective == nil {
		st.effective = make(map[string]effectiveValue)
	}
	st.effective[name] = effectiveValue{value: value, layer: layer}
}

func (st *stackEntry) addOccurrence(name string, layer uint64) {
	if st.occurrences == nil {
		st.occurrences = make(map[string][]uint64)
	}
	st.occurrences[name] = append(st.occurrences[name], layer)
}

// removeOccurrence removes one exact layer occurrence for a parameter. It is
// used when a layer is unset, folded or discarded.
func (st *stackEntry) removeOccurrence(name string, layer uint64) {
	occ := st.occurrences[name]
	for i := len(occ) - 1; i >= 0; i-- {
		if occ[i] == layer {
			occ = append(occ[:i], occ[i+1:]...)
			break
		}
	}
	if len(occ) == 0 {
		delete(st.occurrences, name)
	} else {
		st.occurrences[name] = occ
	}
}

// refreshEffective recomputes the effective value of one parameter from its
// remaining occurrences.
func (st *stackEntry) refreshEffective(name string) bool {
	occ := st.occurrences[name]
	if len(occ) == 0 {
		delete(st.occurrences, name)
		delete(st.effective, name)
		return false
	}
	layer := occ[len(occ)-1]
	idx := st.layerIndex(layer)
	if idx < 0 {
		delete(st.occurrences, name)
		delete(st.effective, name)
		return false
	}
	st.setEffective(name, st.layers[idx].params[name], layer)
	return true
}

// trimOccurrencesAfter rebuilds one parameter after all layers above maxLayer
// have been discarded.
func (st *stackEntry) trimOccurrencesAfter(name string, maxLayer uint64) {
	occ := st.occurrences[name]
	cut := len(occ)
	for cut > 0 && occ[cut-1] > maxLayer {
		cut--
	}
	if cut == 0 {
		delete(st.occurrences, name)
		delete(st.effective, name)
		return
	}
	occ = occ[:cut]
	st.occurrences[name] = occ
	idx := st.layerIndex(occ[len(occ)-1])
	if idx < 0 {
		delete(st.occurrences, name)
		delete(st.effective, name)
		return
	}
	st.setEffective(name, st.layers[idx].params[name], occ[len(occ)-1])
}

func (s *ParamLayerStack) rejectLocked() {
	s.stats.Rejected++
}

// OpenVariant starts a variant with a single open base layer.
func (s *ParamLayerStack) OpenVariant(id string) (VariantView, error) {
	if id == "" {
		s.mu.Lock()
		s.rejectLocked()
		s.mu.Unlock()
		return VariantView{}, ErrInvalidArgument
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.variants[id]; exists {
		s.rejectLocked()
		return VariantView{}, ErrVariantExists
	}
	if len(s.variants) >= s.limits.MaxVariants {
		s.rejectLocked()
		return VariantView{}, ErrVariantCap
	}
	st := newStackEntry(id)
	s.variants[id] = st
	s.stats.Opened++
	s.stats.Variants = len(s.variants)
	return st.publicView(), nil
}

// CloseVariant removes one variant and its layers and checkpoints.
func (s *ParamLayerStack) CloseVariant(id string) (VariantView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		s.rejectLocked()
		return VariantView{}, ErrVariantMissing
	}
	view := st.publicView()
	delete(s.variants, id)
	s.stats.Dropped++
	s.stats.Variants = len(s.variants)
	return view, nil
}

// VariantInfo reports the public view of one variant.
func (s *ParamLayerStack) VariantInfo(id string) (VariantView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		return VariantView{}, false
	}
	return st.publicView(), true
}

// ListVariants reports every open variant ordered by identifier.
func (s *ParamLayerStack) ListVariants() []VariantView {
	s.mu.Lock()
	list := make([]VariantView, 0, len(s.variants))
	for _, st := range s.variants {
		list = append(list, st.publicView())
	}
	s.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].VariantID < list[j].VariantID })
	return list
}

// PushLayer adds a new open layer on top of the stack.
func (s *ParamLayerStack) PushLayer(id string) (LayerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		s.rejectLocked()
		return LayerView{}, ErrVariantMissing
	}
	if len(st.layers) >= s.limits.MaxLayersPerStack {
		s.rejectLocked()
		return LayerView{}, ErrLayerCap
	}
	layer := &layerEntry{
		view: LayerView{VariantID: id, Layer: st.nextLayer},
	}
	st.nextLayer++
	st.layers = append(st.layers, layer)
	st.view.Generation++
	s.stats.Pushes++
	return layer.view, nil
}

// SealTop seals the top layer so it no longer accepts parameter writes.
func (s *ParamLayerStack) SealTop(id string) (LayerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		s.rejectLocked()
		return LayerView{}, ErrVariantMissing
	}
	top := st.top()
	if top.view.Sealed {
		s.rejectLocked()
		return LayerView{}, ErrLayerSealed
	}
	top.view.Sealed = true
	st.sealedCount++
	st.view.Generation++
	s.stats.Seals++
	return top.view, nil
}

// SetParam writes one parameter into the open top layer.
func (s *ParamLayerStack) SetParam(id, name string, value float64) (ParamView, error) {
	if name == "" {
		s.mu.Lock()
		s.rejectLocked()
		s.mu.Unlock()
		return ParamView{}, ErrInvalidArgument
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		s.rejectLocked()
		return ParamView{}, ErrVariantMissing
	}
	top := st.top()
	if top.view.Sealed {
		s.rejectLocked()
		return ParamView{}, ErrLayerSealed
	}

	_, exists := top.params[name]
	if !exists && len(top.params) >= s.limits.MaxParamsPerLayer {
		s.rejectLocked()
		return ParamView{}, ErrParamCap
	}
	if top.params == nil {
		top.params = make(map[string]float64)
	}
	top.params[name] = value
	top.view.Params = len(top.params)
	top.view.Revision++
	if !exists {
		st.paramCount++
		st.addOccurrence(name, top.view.Layer)
	}
	st.setEffective(name, value, top.view.Layer)
	s.stats.Sets++
	return ParamView{
		VariantID: id,
		Layer:     top.view.Layer,
		Name:      name,
		Value:     value,
		Inherited: false,
	}, nil
}

// UnsetParam removes one parameter from the open top layer and reports the
// value that becomes effective again.
func (s *ParamLayerStack) UnsetParam(id, name string) (ParamView, error) {
	if name == "" {
		s.mu.Lock()
		s.rejectLocked()
		s.mu.Unlock()
		return ParamView{}, ErrInvalidArgument
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		s.rejectLocked()
		return ParamView{}, ErrVariantMissing
	}
	top := st.top()
	if top.view.Sealed {
		s.rejectLocked()
		return ParamView{}, ErrLayerSealed
	}
	if _, exists := top.params[name]; !exists {
		s.rejectLocked()
		return ParamView{}, ErrParamMissing
	}

	delete(top.params, name)
	top.view.Params = len(top.params)
	top.view.Revision++
	st.paramCount--
	st.removeOccurrence(name, top.view.Layer)
	s.stats.Unsets++

	if !st.refreshEffective(name) {
		s.rejectLocked()
		return ParamView{}, ErrParamMissing
	}
	return st.paramView(name, st.effective[name]), nil
}

// ParamAt reports the effective parameter of one variant without charging the
// resolve budget.
func (s *ParamLayerStack) ParamAt(id, name string) (ParamView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		return ParamView{}, false
	}
	value, ok := st.effective[name]
	if !ok {
		return ParamView{}, false
	}
	return st.paramView(name, value), true
}

// LayerInfo reports one layer of a variant.
func (s *ParamLayerStack) LayerInfo(id string, layer uint64) (LayerView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		return LayerView{}, false
	}
	idx := st.layerIndex(layer)
	if idx < 0 {
		return LayerView{}, false
	}
	return st.layers[idx].view, true
}

// ListLayers reports every layer of one variant in stack order.
func (s *ParamLayerStack) ListLayers(id string) []LayerView {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		return nil
	}
	list := make([]LayerView, len(st.layers))
	for i, layer := range st.layers {
		list[i] = layer.view
	}
	return list
}

// TopLayer reports the open top layer of one variant.
func (s *ParamLayerStack) TopLayer(id string) (LayerView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		return LayerView{}, false
	}
	return st.top().view, true
}

// Stats reports the counters of the stack.
func (s *ParamLayerStack) Stats() StackStats {
	s.mu.Lock()
	stats := s.stats
	s.mu.Unlock()
	return stats
}

// ResolveBudgetLeft reports how many parameter reads the stack may still
// spend.
func (s *ParamLayerStack) ResolveBudgetLeft() int64 {
	s.mu.Lock()
	left := s.limits.ResolveBudget - s.spent
	s.mu.Unlock()
	return left
}

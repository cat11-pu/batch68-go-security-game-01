package task

import (
	"encoding/json"
	"sort"
)

// CreateCheckpoint pins the current top layer of one variant.
func (s *ParamLayerStack) CreateCheckpoint(id string) (CheckpointView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		s.rejectLocked()
		return CheckpointView{}, ErrVariantMissing
	}
	cp := CheckpointView{
		VariantID:  id,
		Checkpoint: st.nextCp,
		Layer:      st.top().view.Layer,
		Layers:     len(st.layers),
		Generation: st.view.Generation,
	}
	st.nextCp++
	if st.checkpoints == nil {
		st.checkpoints = make(map[uint64]CheckpointView)
	}
	st.checkpoints[cp.Checkpoint] = cp
	return cp, nil
}

// RewindTo discards the layers above one checkpoint and advances the variant
// generation.
func (s *ParamLayerStack) RewindTo(id string, checkpoint uint64) (VariantView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		s.rejectLocked()
		return VariantView{}, ErrVariantMissing
	}
	cp, ok := st.checkpoints[checkpoint]
	if !ok {
		if _, stale := st.staleCheckpoints[checkpoint]; stale {
			s.rejectLocked()
			return VariantView{}, ErrCheckpointStale
		}
		s.rejectLocked()
		return VariantView{}, ErrCheckpointMissing
	}
	idx := st.layerIndex(cp.Layer)
	if idx < 0 {
		delete(st.checkpoints, checkpoint)
		if st.staleCheckpoints == nil {
			st.staleCheckpoints = make(map[uint64]struct{})
		}
		st.staleCheckpoints[checkpoint] = struct{}{}
		s.rejectLocked()
		return VariantView{}, ErrCheckpointStale
	}

	targetLayer := cp.Layer
	if idx < len(st.layers)-1 {
		affected := make(map[string]struct{})
		for i := idx + 1; i < len(st.layers); i++ {
			discarded := st.layers[i]
			st.paramCount -= len(discarded.params)
			if discarded.view.Sealed {
				st.sealedCount--
			}
			for name := range discarded.params {
				affected[name] = struct{}{}
			}
		}
		st.layers = st.layers[:idx+1]
		for name := range affected {
			st.trimOccurrencesAfter(name, targetLayer)
		}
	}

	for cpID, view := range st.checkpoints {
		if view.Layer > targetLayer {
			delete(st.checkpoints, cpID)
			if st.staleCheckpoints == nil {
				st.staleCheckpoints = make(map[uint64]struct{})
			}
			st.staleCheckpoints[cpID] = struct{}{}
		}
	}

	st.view.Generation++
	s.stats.Rewinds++
	return st.publicView(), nil
}

// CheckpointInfo reports one checkpoint of a variant.
func (s *ParamLayerStack) CheckpointInfo(id string, checkpoint uint64) (CheckpointView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		return CheckpointView{}, false
	}
	cp, ok := st.checkpoints[checkpoint]
	return cp, ok
}

// ListCheckpoints reports every live checkpoint of one variant.
func (s *ParamLayerStack) ListCheckpoints(id string) []CheckpointView {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		return nil
	}
	list := make([]CheckpointView, 0, len(st.checkpoints))
	for _, cp := range st.checkpoints {
		list = append(list, cp)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Checkpoint < list[j].Checkpoint })
	return list
}

// MergeTop folds the open top layer into the layer below it.
func (s *ParamLayerStack) MergeTop(id string) (LayerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		s.rejectLocked()
		return LayerView{}, ErrVariantMissing
	}
	if len(st.layers) < 2 {
		s.rejectLocked()
		return LayerView{}, ErrLayerMissing
	}
	top := st.layers[len(st.layers)-1]
	lower := st.layers[len(st.layers)-2]
	if top.view.Sealed {
		s.rejectLocked()
		return LayerView{}, ErrLayerSealed
	}

	topCount := len(top.params)
	common := 0
	for name := range top.params {
		if _, exists := lower.params[name]; exists {
			common++
		}
	}
	if len(lower.params)+topCount >= s.limits.MaxParamsPerLayer {
		s.rejectLocked()
		return LayerView{}, ErrParamCap
	}

	for name, value := range top.params {
		if _, exists := lower.params[name]; !exists {
			if lower.params == nil {
				lower.params = make(map[string]float64)
			}
			lower.params[name] = value
			occ := st.occurrences[name]
			if len(occ) > 0 && occ[len(occ)-1] == top.view.Layer {
				occ[len(occ)-1] = lower.view.Layer
			} else {
				occ = append(occ, lower.view.Layer)
			}
			st.occurrences[name] = occ
		} else {
			lower.params[name] = value
			st.removeOccurrence(name, top.view.Layer)
		}
		st.setEffective(name, value, lower.view.Layer)
	}
	lower.view.Params = len(lower.params)
	lower.view.Revision++
	st.paramCount -= common
	st.layers = st.layers[:len(st.layers)-1]

	for cpID, cp := range st.checkpoints {
		if cp.Layer > lower.view.Layer {
			delete(st.checkpoints, cpID)
			if st.staleCheckpoints == nil {
				st.staleCheckpoints = make(map[uint64]struct{})
			}
			st.staleCheckpoints[cpID] = struct{}{}
		}
	}

	st.view.Generation++
	s.stats.Merges++
	return lower.view, nil
}

// DropTop removes the open top layer together with its parameters.
func (s *ParamLayerStack) DropTop(id string) (LayerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		s.rejectLocked()
		return LayerView{}, ErrVariantMissing
	}
	if len(st.layers) < 2 {
		s.rejectLocked()
		return LayerView{}, ErrLayerMissing
	}
	top := st.layers[len(st.layers)-1]
	if top.view.Sealed {
		s.rejectLocked()
		return LayerView{}, ErrLayerSealed
	}

	dropped := top.view
	st.paramCount -= len(top.params)
	for name := range top.params {
		st.removeOccurrence(name, top.view.Layer)
		st.refreshEffective(name)
	}
	st.layers = st.layers[:len(st.layers)-1]
	newTop := st.top().view.Layer

	for cpID, cp := range st.checkpoints {
		if cp.Layer > newTop {
			delete(st.checkpoints, cpID)
			if st.staleCheckpoints == nil {
				st.staleCheckpoints = make(map[uint64]struct{})
			}
			st.staleCheckpoints[cpID] = struct{}{}
		}
	}

	st.view.Generation++
	return dropped, nil
}

// ResolveParams flattens the whole layer stack and charges the resolve budget.
func (s *ParamLayerStack) ResolveParams(id string) (ResolvedParams, error) {
	s.mu.Lock()
	st, ok := s.variants[id]
	if !ok {
		s.rejectLocked()
		s.mu.Unlock()
		return ResolvedParams{}, ErrVariantMissing
	}

	unique := int64(len(st.effective))
	if unique > s.limits.ResolveBudget-s.spent {
		s.rejectLocked()
		s.mu.Unlock()
		return ResolvedParams{}, ErrResolveBudget
	}

	params := make([]ParamView, 0, len(st.effective))
	for name, value := range st.effective {
		params = append(params, st.paramView(name, value))
	}
	read := int64(st.paramCount)
	s.spent += unique
	s.stats.Resolves++
	s.stats.Reads += read
	s.stats.BudgetSpent += read
	result := ResolvedParams{
		VariantID:  id,
		Generation: st.view.Generation,
		Layers:     len(st.layers),
	}
	s.mu.Unlock()

	sort.Slice(params, func(i, j int) bool { return params[i].Name < params[j].Name })
	result.Params = params
	return result, nil
}

// ResolveParam reports one effective parameter and charges the resolve budget.
func (s *ParamLayerStack) ResolveParam(id, name string) (ParamView, error) {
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
	value, ok := st.effective[name]
	if !ok {
		s.rejectLocked()
		return ParamView{}, ErrParamMissing
	}
	if s.spent+1 > s.limits.ResolveBudget {
		s.rejectLocked()
		return ParamView{}, ErrResolveBudget
	}
	s.spent++
	s.stats.Reads++
	s.stats.BudgetSpent++
	return st.paramView(name, value), nil
}

// ParamSource reports the layer that supplies one effective parameter.
func (s *ParamLayerStack) ParamSource(id, name string) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.variants[id]
	if !ok {
		return 0, false
	}
	value, ok := st.effective[name]
	if !ok {
		return 0, false
	}
	s.stats.Reads++
	s.stats.BudgetSpent++
	return value.layer, true
}

const stackLedgerVersion = 1

type ledgerLayer struct {
	Layer    uint64
	Sealed   bool
	Revision uint64
	Params   map[string]float64
}

type ledgerVariant struct {
	ID               string
	Generation       uint64
	NextLayer        uint64
	NextCheckpoint   uint64
	Layers           []ledgerLayer
	Checkpoints      []CheckpointView
	StaleCheckpoints []uint64
}

// stackLedger is the serialized form written by ExportStack.
type stackLedger struct {
	Version  int
	Limits   StackLimits
	Spent    int64
	Stats    StackStats
	Variants []ledgerVariant
}

// ExportStack exports the variants, layers, checkpoints and counters.
func (s *ParamLayerStack) ExportStack() ([]byte, error) {
	s.mu.Lock()
	ledger := stackLedger{
		Version:  stackLedgerVersion,
		Limits:   s.limits,
		Spent:    s.spent,
		Stats:    s.stats,
		Variants: make([]ledgerVariant, 0, len(s.variants)),
	}
	ids := make([]string, 0, len(s.variants))
	for id := range s.variants {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		st := s.variants[id]
		lv := ledgerVariant{
			ID:             id,
			Generation:     st.view.Generation,
			NextLayer:      st.nextLayer,
			NextCheckpoint: st.nextCp,
			Layers:         make([]ledgerLayer, 0, len(st.layers)),
			Checkpoints:    make([]CheckpointView, 0, len(st.checkpoints)),
		}
		for _, layer := range st.layers {
			var params map[string]float64
			if len(layer.params) > 0 {
				params = make(map[string]float64, len(layer.params))
				for name, value := range layer.params {
					params[name] = value
				}
			}
			lv.Layers = append(lv.Layers, ledgerLayer{
				Layer:    layer.view.Layer,
				Sealed:   layer.view.Sealed,
				Revision: layer.view.Revision,
				Params:   params,
			})
		}
		for _, cp := range st.checkpoints {
			lv.Checkpoints = append(lv.Checkpoints, cp)
		}
		sort.Slice(lv.Checkpoints, func(i, j int) bool {
			return lv.Checkpoints[i].Checkpoint < lv.Checkpoints[j].Checkpoint
		})
		for cpID := range st.staleCheckpoints {
			lv.StaleCheckpoints = append(lv.StaleCheckpoints, cpID)
		}
		sort.Slice(lv.StaleCheckpoints, func(i, j int) bool {
			return lv.StaleCheckpoints[i] < lv.StaleCheckpoints[j]
		})
		ledger.Variants = append(ledger.Variants, lv)
	}
	s.mu.Unlock()

	return json.Marshal(ledger)
}

func nonNegativeStats(stats StackStats) bool {
	return stats.Variants >= 0 && stats.Opened >= 0 && stats.Dropped >= 0 &&
		stats.Pushes >= 0 && stats.Seals >= 0 && stats.Sets >= 0 &&
		stats.Unsets >= 0 && stats.Merges >= 0 && stats.Rewinds >= 0 &&
		stats.Resolves >= 0 && stats.Rejected >= 0 && stats.Reads >= 0 &&
		stats.BudgetSpent >= 0
}

// LoadStack replaces the whole stack state with a ledger.
func (s *ParamLayerStack) LoadStack(data []byte) error {
	var ledger stackLedger
	if err := json.Unmarshal(data, &ledger); err != nil {
		return ErrBadLedger
	}
	if ledger.Version != stackLedgerVersion || !validLimits(ledger.Limits) ||
		ledger.Spent < 0 || ledger.Spent > ledger.Limits.ResolveBudget ||
		!nonNegativeStats(ledger.Stats) ||
		len(ledger.Variants) > ledger.Limits.MaxVariants {
		return ErrBadLedger
	}

	variants := make(map[string]*stackEntry, len(ledger.Variants))
	for _, lv := range ledger.Variants {
		if lv.ID == "" || lv.Generation == 0 || lv.NextLayer == 0 ||
			lv.NextCheckpoint == 0 || len(lv.Layers) == 0 ||
			len(lv.Layers) > ledger.Limits.MaxLayersPerStack {
			return ErrBadLedger
		}
		if _, exists := variants[lv.ID]; exists {
			return ErrBadLedger
		}

		st := &stackEntry{
			view:   VariantView{VariantID: lv.ID, Generation: lv.Generation},
			layers: make([]*layerEntry, 0, len(lv.Layers)),
		}
		var prevLayer uint64
		for _, ll := range lv.Layers {
			if ll.Layer == 0 || ll.Layer <= prevLayer ||
				len(ll.Params) > ledger.Limits.MaxParamsPerLayer {
				return ErrBadLedger
			}
			var params map[string]float64
			if len(ll.Params) > 0 {
				params = make(map[string]float64, len(ll.Params))
				for name, value := range ll.Params {
					if name == "" {
						return ErrBadLedger
					}
					params[name] = value
					st.addOccurrence(name, ll.Layer)
					st.setEffective(name, value, ll.Layer)
				}
			}
			layer := &layerEntry{
				view: LayerView{
					VariantID: lv.ID,
					Layer:     ll.Layer,
					Sealed:    ll.Sealed,
					Params:    len(params),
					Revision:  ll.Revision,
				},
				params: params,
			}
			st.layers = append(st.layers, layer)
			st.paramCount += len(params)
			if ll.Sealed {
				st.sealedCount++
			}
			prevLayer = ll.Layer
		}
		if lv.NextLayer <= prevLayer {
			return ErrBadLedger
		}

		var maxCp uint64
		usedCp := make(map[uint64]struct{}, len(lv.Checkpoints)+len(lv.StaleCheckpoints))
		for _, cp := range lv.Checkpoints {
			if cp.Checkpoint == 0 || cp.Layer == 0 || cp.Generation == 0 ||
				cp.Generation > lv.Generation {
				return ErrBadLedger
			}
			if _, exists := usedCp[cp.Checkpoint]; exists {
				return ErrBadLedger
			}
			if cp.VariantID != "" && cp.VariantID != lv.ID {
				return ErrBadLedger
			}
			idx := st.layerIndex(cp.Layer)
			if idx < 0 || cp.Layers != idx+1 {
				return ErrBadLedger
			}
			cp.VariantID = lv.ID
			if st.checkpoints == nil {
				st.checkpoints = make(map[uint64]CheckpointView)
			}
			st.checkpoints[cp.Checkpoint] = cp
			usedCp[cp.Checkpoint] = struct{}{}
			if cp.Checkpoint > maxCp {
				maxCp = cp.Checkpoint
			}
		}
		for _, cpID := range lv.StaleCheckpoints {
			if cpID == 0 {
				return ErrBadLedger
			}
			if _, exists := usedCp[cpID]; exists {
				return ErrBadLedger
			}
			if st.staleCheckpoints == nil {
				st.staleCheckpoints = make(map[uint64]struct{})
			}
			st.staleCheckpoints[cpID] = struct{}{}
			usedCp[cpID] = struct{}{}
			if cpID > maxCp {
				maxCp = cpID
			}
		}
		if lv.NextCheckpoint <= maxCp {
			return ErrBadLedger
		}
		st.nextLayer = lv.NextLayer
		st.nextCp = lv.NextCheckpoint
		variants[lv.ID] = st
	}

	s.mu.Lock()
	s.limits = ledger.Limits
	s.spent = ledger.Spent
	s.variants = variants
	s.stats = ledger.Stats
	s.stats.Variants = len(variants)
	s.mu.Unlock()
	return nil
}

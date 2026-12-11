package task

// CreateCheckpoint pins the current top layer of one variant.
func (s *ParamLayerStack) CreateCheckpoint(id string) (CheckpointView, error) {
	return CheckpointView{}, errNotImplemented
}

// RewindTo discards the layers above one checkpoint and advances the variant
// generation.
func (s *ParamLayerStack) RewindTo(id string, checkpoint uint64) (VariantView, error) {
	return VariantView{}, errNotImplemented
}

// CheckpointInfo reports one checkpoint of a variant.
func (s *ParamLayerStack) CheckpointInfo(id string, checkpoint uint64) (CheckpointView, bool) {
	return CheckpointView{}, false
}

// ListCheckpoints reports every live checkpoint of one variant.
func (s *ParamLayerStack) ListCheckpoints(id string) []CheckpointView {
	return nil
}

// MergeTop folds the open top layer into the layer below it.
func (s *ParamLayerStack) MergeTop(id string) (LayerView, error) {
	return LayerView{}, errNotImplemented
}

// DropTop removes the open top layer together with its parameters.
func (s *ParamLayerStack) DropTop(id string) (LayerView, error) {
	return LayerView{}, errNotImplemented
}

// ResolveParams flattens the whole layer stack and charges the resolve budget.
func (s *ParamLayerStack) ResolveParams(id string) (ResolvedParams, error) {
	return ResolvedParams{}, errNotImplemented
}

// ResolveParam reports one effective parameter and charges the resolve budget.
func (s *ParamLayerStack) ResolveParam(id, name string) (ParamView, error) {
	return ParamView{}, errNotImplemented
}

// ParamSource reports the layer that supplies one effective parameter.
func (s *ParamLayerStack) ParamSource(id, name string) (uint64, bool) {
	return 0, false
}

// stackLedger is the serialized form written by ExportStack.
type stackLedger struct {
	Limits StackLimits
	Spent  int64
	Stats  StackStats
}

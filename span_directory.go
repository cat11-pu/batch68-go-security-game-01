package task

// AdmitSpan places one mesh index span into the open segment.
func (a *MeshIndexArena) AdmitSpan(meshID string, offset, length int) (SpanView, error) {
	return SpanView{}, errNotImplemented
}

// MoveSpan admits one mesh span into the open segment and retires its previous
// span.
func (a *MeshIndexArena) MoveSpan(meshID string, offset, length int) (SpanView, error) {
	return SpanView{}, errNotImplemented
}

// RetireSpan removes one span from the segment of the given generation.
func (a *MeshIndexArena) RetireSpan(meshID string, generation uint64) (SpanView, error) {
	return SpanView{}, errNotImplemented
}

// SpanOf reports one span of a specific segment generation.
func (a *MeshIndexArena) SpanOf(meshID string, generation uint64) (SpanView, bool) {
	return SpanView{}, false
}

// ListSpans reports the live spans of one segment generation ordered by slot.
func (a *MeshIndexArena) ListSpans(generation uint64) []SpanView {
	return nil
}

// Lookup resolves one mesh through the active segment generation.
func (a *MeshIndexArena) Lookup(meshID string) (SpanView, bool) {
	return SpanView{}, false
}

// OpenGeneration reports the generation of the open segment.
func (a *MeshIndexArena) OpenGeneration() (uint64, bool) {
	return 0, false
}

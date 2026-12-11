package task

// StagePlane appends one plane to the draft layout of a render pass. Plane
// names are unique inside the draft, the bit width must fall inside the
// configured limit and the drafted plane count may not exceed the pass limit.
func (l *LayoutPlaneLedger) StagePlane(id, plane string, bits int) (PlaneView, error) {
	return PlaneView{}, errNotImplemented
}

// DropPlane removes one plane from the draft layout and renumbers the planes
// that follow it.
func (l *LayoutPlaneLedger) DropPlane(id, plane string) (PassView, error) {
	return PassView{}, errNotImplemented
}

// SetPlaneBits changes the bit width of one staged plane and recomputes the
// offsets of the draft layout.
func (l *LayoutPlaneLedger) SetPlaneBits(id, plane string, bits int) (PlaneView, error) {
	return PlaneView{}, errNotImplemented
}

// MovePlane moves one staged plane to another position inside the draft
// layout.
func (l *LayoutPlaneLedger) MovePlane(id, plane string, position int) (PassView, error) {
	return PassView{}, errNotImplemented
}

// CommitLayout publishes the draft layout of one pass as a new active layout
// generation. A pinned pass or an empty draft cannot be committed.
func (l *LayoutPlaneLedger) CommitLayout(id string) (LayoutView, error) {
	return LayoutView{}, errNotImplemented
}

// RollbackDraft replaces the draft layout of one pass with its active layout.
func (l *LayoutPlaneLedger) RollbackDraft(id string) (PassView, error) {
	return PassView{}, errNotImplemented
}

// PinLayout registers one reader on the active layout of a pass.
func (l *LayoutPlaneLedger) PinLayout(id string) (LayoutView, error) {
	return LayoutView{}, errNotImplemented
}

// UnpinLayout releases one reader from the active layout of a pass and reports
// how many readers remain.
func (l *LayoutPlaneLedger) UnpinLayout(id string) (int, error) {
	return 0, errNotImplemented
}

// ReclaimDrafts discards every draft layout that carries no pending edit and
// reports how many drafts were reclaimed.
func (l *LayoutPlaneLedger) ReclaimDrafts() (int, error) {
	return 0, errNotImplemented
}

// SealState exports the passes, draft and active planes, layout generations,
// pin counts and counters as an opaque payload.
func (l *LayoutPlaneLedger) SealState() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadState replaces the whole ledger state with a sealed payload after
// validating it completely. A malformed payload leaves the ledger untouched.
func (l *LayoutPlaneLedger) LoadState(data []byte) error {
	return errNotImplemented
}

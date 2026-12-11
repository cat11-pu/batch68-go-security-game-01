package task

// PromoteFrame hands the lowest sealed frame to the presenter and marks it
// queued. It reports false when no sealed frame waits.
func (a *SliceFrameAssembler) PromoteFrame() (FrameView, bool) {
	return FrameView{}, false
}

// SweepOrphans abandons every collecting frame that fell at or below the
// presentation watermark and reports how many frames were swept.
func (a *SliceFrameAssembler) SweepOrphans() (int, error) {
	return 0, errNotImplemented
}

// FreezeLedger exports the frames, slices, generation, watermark and
// counters as an opaque payload.
func (a *SliceFrameAssembler) FreezeLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawLedger replaces the whole assembler state with a frozen payload after
// validating it completely. A malformed payload leaves the assembler untouched.
func (a *SliceFrameAssembler) ThawLedger(data []byte) error {
	return errNotImplemented
}

package task

// AddBreakpoint indexes one breakpoint candidate of one text run. The offset
// must fall inside the run, the penalty must be non-negative and the candidate
// must fit the per-run capacity.
func (c *BreakCache) AddBreakpoint(id string, offset, penalty int) (BreakView, error) {
	return BreakView{}, errNotImplemented
}

// DropBreakpoint removes one breakpoint candidate of one text run.
func (c *BreakCache) DropBreakpoint(id string, offset int) error {
	return errNotImplemented
}

// Breakpoints reports every breakpoint candidate of one text run in offset
// order.
func (c *BreakCache) Breakpoints(id string) ([]BreakView, error) {
	return nil, errNotImplemented
}

// BreakpointAt reports the breakpoint candidate at one offset.
func (c *BreakCache) BreakpointAt(id string, offset int) (BreakView, bool) {
	return BreakView{}, false
}

// PickBreak chooses the best breakpoint candidate at or before the given
// offset while inspecting at most MaxComparePerLayout candidates.
func (c *BreakCache) PickBreak(id string, from, remaining int) (BreakView, error) {
	return BreakView{}, errNotImplemented
}

// SetWidthBudget adopts a wrap width for one text run and drops line boxes
// cached for the previous width.
func (c *BreakCache) SetWidthBudget(id string, width int) (RunView, error) {
	return RunView{}, errNotImplemented
}

// WidthBudget reports the wrap width adopted by one text run.
func (c *BreakCache) WidthBudget(id string) (int, bool) {
	return 0, false
}

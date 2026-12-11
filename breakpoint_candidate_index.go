package task

import "sort"

func (r *runEntry) invalidateIndexLocked() {
	r.order = nil
	r.segment = nil
	r.segmentSize = 0
	r.indexReady = false
}

// ensureBreakIndexLocked builds the offset order and an iterative range-min
// tree. The tree stores the winning ordered-position for every segment using
// the layout tie-break: lower penalty first, then larger offset.
func (r *runEntry) ensureBreakIndexLocked() {
	if r.indexReady {
		return
	}

	order := make([]int, 0, len(r.breakpoints))
	for offset := range r.breakpoints {
		order = append(order, offset)
	}
	sort.Ints(order)

	size := 1
	for size < len(order) {
		size <<= 1
	}
	segment := make([]int, 2*size)
	for i := range segment {
		segment[i] = -1
	}
	for i := range order {
		segment[size+i] = i
	}
	for node := size - 1; node >= 1; node-- {
		segment[node] = betterBreakPositionLocked(r, order, segment[2*node], segment[2*node+1])
	}

	r.order = order
	r.segment = segment
	r.segmentSize = size
	r.indexReady = true
}

func betterBreakPositionLocked(r *runEntry, order []int, left, right int) int {
	if left < 0 {
		return right
	}
	if right < 0 {
		return left
	}
	leftEntry := r.breakpoints[order[left]]
	rightEntry := r.breakpoints[order[right]]
	if leftEntry.penalty != rightEntry.penalty {
		if leftEntry.penalty < rightEntry.penalty {
			return left
		}
		return right
	}
	if leftEntry.offset > rightEntry.offset {
		return left
	}
	return right
}

// queryBestRangeLocked returns the best live candidate in the half-open offset
// interval (from, from+remaining]. The returned comparison count is the number
// of segment winners combined by the RMQ query; binary-search key comparisons
// are index navigation rather than candidate scans.
func (r *runEntry) queryBestRangeLocked(from, remaining int) (*breakEntry, int) {
	if from < 0 || remaining <= 0 {
		return nil, 0
	}
	r.ensureBreakIndexLocked()

	upper := from + remaining
	left := sort.Search(len(r.order), func(i int) bool {
		return r.order[i] > from
	})
	right := sort.Search(len(r.order), func(i int) bool {
		return r.order[i] > upper
	})
	if left >= right {
		return nil, 0
	}

	best := -1
	compared := 0
	consider := func(position int) {
		if position < 0 {
			return
		}
		compared++
		if best < 0 || betterBreakPositionLocked(r, r.order, best, position) == position {
			best = position
		}
	}

	leftNode := left + r.segmentSize
	rightNode := right + r.segmentSize
	for leftNode < rightNode {
		if leftNode&1 == 1 {
			consider(r.segment[leftNode])
			leftNode++
		}
		if rightNode&1 == 1 {
			rightNode--
			consider(r.segment[rightNode])
		}
		leftNode >>= 1
		rightNode >>= 1
	}

	if best < 0 {
		return nil, compared
	}
	return r.breakpoints[r.order[best]], compared
}

// AddBreakpoint indexes one breakpoint candidate of one text run. The offset
// must fall inside the run, the penalty must be non-negative and the candidate
// must fit the per-run capacity.
func (c *BreakCache) AddBreakpoint(id string, offset, penalty int) (BreakView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	run, ok := c.runs[id]
	if !ok {
		return BreakView{}, c.rejectLocked(ErrRunMissing)
	}
	if offset < 0 || offset >= run.view.Runes {
		return BreakView{}, c.rejectLocked(ErrBreakpointRange)
	}
	if penalty < 0 {
		return BreakView{}, c.rejectLocked(ErrInvalidArgument)
	}
	if _, exists := run.breakpoints[offset]; exists {
		return BreakView{}, c.rejectLocked(ErrBreakpointExists)
	}
	if len(run.breakpoints) >= c.cfg.MaxBreakpoints {
		return BreakView{}, c.rejectLocked(ErrBreakpointCap)
	}

	run.view.Generation++
	entry := &breakEntry{
		offset:     offset,
		penalty:    penalty,
		generation: run.view.Generation,
	}
	run.breakpoints[offset] = entry
	run.invalidateIndexLocked()
	run.clearBoxesLocked()
	run.view.Breakpoints = len(run.breakpoints)
	c.seq++

	return BreakView{
		RunID:      id,
		Offset:     offset,
		Penalty:    penalty,
		Generation: entry.generation,
	}, nil
}

// DropBreakpoint removes one breakpoint candidate of one text run.
func (c *BreakCache) DropBreakpoint(id string, offset int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	run, ok := c.runs[id]
	if !ok {
		return c.rejectLocked(ErrRunMissing)
	}
	if _, exists := run.breakpoints[offset]; !exists {
		return c.rejectLocked(ErrBreakpointMissing)
	}

	delete(run.breakpoints, offset)
	run.invalidateIndexLocked()
	run.clearBoxesLocked()
	run.view.Generation++
	run.view.Breakpoints = len(run.breakpoints)
	c.seq++
	return nil
}

// Breakpoints reports every breakpoint candidate of one text run in offset
// order.
func (c *BreakCache) Breakpoints(id string) ([]BreakView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	run, ok := c.runs[id]
	if !ok {
		return nil, c.rejectLocked(ErrRunMissing)
	}
	run.ensureBreakIndexLocked()

	views := make([]BreakView, 0, len(run.order))
	for _, offset := range run.order {
		entry := run.breakpoints[offset]
		views = append(views, BreakView{
			RunID:      run.view.RunID,
			Offset:     entry.offset,
			Penalty:    entry.penalty,
			Generation: entry.generation,
		})
	}
	return views, nil
}

// BreakpointAt reports the breakpoint candidate at one offset.
func (c *BreakCache) BreakpointAt(id string, offset int) (BreakView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	run, ok := c.runs[id]
	if !ok {
		return BreakView{}, false
	}
	entry, ok := run.breakpoints[offset]
	if !ok {
		return BreakView{}, false
	}
	return BreakView{
		RunID:      id,
		Offset:     entry.offset,
		Penalty:    entry.penalty,
		Generation: entry.generation,
	}, true
}

// PickBreak chooses the best breakpoint in the line interval
// (from, from+remaining]. Lower penalty wins; equal penalties choose the
// largest offset so the line is filled as far as the budget allows.
func (c *BreakCache) PickBreak(id string, from, remaining int) (BreakView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	run, ok := c.runs[id]
	if !ok {
		return BreakView{}, c.rejectLocked(ErrRunMissing)
	}
	if from < 0 || remaining <= 0 {
		return BreakView{}, c.rejectLocked(ErrInvalidArgument)
	}

	entry, compared := run.queryBestRangeLocked(from, remaining)
	c.stats.Compares += int64(compared)
	if entry == nil {
		return BreakView{}, c.rejectLocked(ErrBreakpointMissing)
	}
	return BreakView{
		RunID:      id,
		Offset:     entry.offset,
		Penalty:    entry.penalty,
		Generation: entry.generation,
	}, nil
}

// SetWidthBudget adopts a wrap width for one text run and drops line boxes
// cached for the previous width.
func (c *BreakCache) SetWidthBudget(id string, width int) (RunView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if width <= 0 {
		return RunView{}, c.rejectLocked(ErrInvalidArgument)
	}
	if width > c.cfg.MaxWidth {
		return RunView{}, c.rejectLocked(ErrWidthBudget)
	}
	run, ok := c.runs[id]
	if !ok {
		return RunView{}, c.rejectLocked(ErrRunMissing)
	}

	run.view.WidthBudget = width
	run.view.Generation++
	run.clearBoxesLocked()
	c.seq++
	return run.view, nil
}

// WidthBudget reports the wrap width adopted by one text run.
func (c *BreakCache) WidthBudget(id string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	run, ok := c.runs[id]
	if !ok {
		return 0, false
	}
	return run.view.WidthBudget, true
}

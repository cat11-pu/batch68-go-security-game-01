package task

import (
	"container/heap"
	"math"
)

func isPendingState(state string) bool {
	return state == WindowOpen || state == WindowFilled || state == WindowRepeated
}

func (lane *laneEntry) unbindFrame(node *windowNode) {
	if lane.frames[node.view.Frame] == node {
		delete(lane.frames, node.view.Frame)
	}
}

func (lane *laneEntry) bindFrame(node *windowNode) {
	lane.frames[node.view.Frame] = node
}

// SubmitFrame places one frame at a target vsync on one lane. The submission
// must carry the lane's current display mode and target a vsync ahead of the
// lane's committed position.
func (c *FrameCadence) SubmitFrame(id string, frame uint64, targetVsync int64, nowMicros int64, mode uint64) (WindowView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		c.rejectLocked()
		return WindowView{}, ErrLaneMissing
	}
	if mode != lane.view.Mode {
		c.rejectLocked()
		return WindowView{}, ErrModeStale
	}
	if targetVsync <= lane.view.Vsync {
		c.rejectLocked()
		return WindowView{}, ErrWindowClosed
	}
	if existing, occupied := lane.windows[targetVsync]; occupied {
		c.rejectLocked()
		if isPendingState(existing.view.State) {
			return WindowView{}, ErrSlotOccupied
		}
		return WindowView{}, ErrWindowClosed
	}
	if len(lane.order) >= c.cfg.WindowsPerLane {
		c.rejectLocked()
		return WindowView{}, ErrWindowCap
	}

	node := &windowNode{
		view: WindowView{
			LaneID:      id,
			TargetVsync: targetVsync,
			Frame:       frame,
			State:       WindowFilled,
			Mode:        mode,
			SubmittedAt: nowMicros,
		},
		heapIndex: -1,
	}
	lane.insertOrder(node)
	lane.bindFrame(node)
	heap.Push(&lane.pending, node)
	lane.filled++
	lane.view.Filled = lane.filled
	c.stats.Submits++
	return node.view, nil
}

// AdvanceVsync commits every window up to the given vsync, presenting filled
// windows and repeating the last presented frame for missed ones.
func (c *FrameCadence) AdvanceVsync(id string, vsync int64) ([]WindowView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		c.rejectLocked()
		return nil, ErrLaneMissing
	}
	if vsync <= lane.view.Vsync {
		c.rejectLocked()
		return nil, ErrVsyncBehind
	}
	if c.cfg.MaxComparePerVsync <= 0 {
		c.rejectLocked()
		return nil, ErrInvalidArgument
	}

	budget := c.cfg.MaxComparePerVsync
	if budget > hardMaxComparePerVsync {
		budget = hardMaxComparePerVsync
	}

	capacity := len(lane.pending)
	if capacity > budget {
		capacity = budget
	}
	committed := make([]*windowNode, 0, capacity)
	_, exactAtRequest := lane.windows[vsync]
	rollbackPossible := !exactAtRequest && len(lane.order) >= c.cfg.WindowsPerLane
	var committedBefore []WindowView
	if rollbackPossible {
		committedBefore = make([]WindowView, 0, capacity)
	}
	laneViewBefore := lane.view
	filledBefore := lane.filled
	presentedToBefore := lane.presentedTo
	hasPresentedBefore := lane.hasPresented
	statsBefore := c.stats
	lastCommittedTarget := lane.view.Vsync
	moreDue := false

	for len(lane.pending) > 0 {
		next := lane.pending[0]
		if next.view.TargetVsync > vsync {
			break
		}
		if budget == 0 {
			moreDue = true
			break
		}

		node := heap.Pop(&lane.pending).(*windowNode)
		budget--
		c.stats.Compares++
		lastCommittedTarget = node.view.TargetVsync
		if rollbackPossible {
			committedBefore = append(committedBefore, node.view)
		}

		switch node.view.State {
		case WindowFilled:
			if lane.filled > 0 {
				lane.filled--
			}
			node.view.State = WindowPresented
			lane.presentedTo = node.view.Frame
			lane.hasPresented = true
			lane.view.Presented++
			c.stats.Presents++
		case WindowOpen:
			if lane.hasPresented {
				node.view.Frame = lane.presentedTo
				lane.bindFrame(node)
			}
			if node.view.Holds == 0 {
				node.view.Holds = 1
			}
			node.view.State = WindowRepeated
			lane.hasPresented = true
			lane.view.Repeated++
			c.stats.Repeats++
		case WindowRepeated:
			lane.hasPresented = true
			lane.view.Repeated++
			c.stats.Repeats++
		default:
			// A node in the pending heap is always pending. Reaching this
			// branch means the value was corrupted while being loaded.
			c.rejectLocked()
			return nil, ErrBadLedger
		}
		committed = append(committed, node)
	}

	if len(lane.pending) > 0 && lane.pending[0].view.TargetVsync <= vsync {
		moreDue = true
	}
	lane.view.Filled = lane.filled

	presentedAt := vsync
	if moreDue {
		presentedAt = lastCommittedTarget
	}
	results := make([]WindowView, 0, len(committed)+1)
	for _, node := range committed {
		node.view.PresentedAt = presentedAt
		results = append(results, node.view)
	}

	if moreDue {
		// Keep the watermark on the last fully committed target. A following
		// call can resume with the same requested vsync without reopening a
		// window that has already been committed.
		lane.view.Vsync = presentedAt
		c.stats.Advances++
		return results, nil
	}

	if _, exact := lane.windows[vsync]; !exact {
		if len(lane.order) >= c.cfg.WindowsPerLane {
			for index, node := range committed {
				node.view = committedBefore[index]
				heap.Push(&lane.pending, node)
			}
			lane.view = laneViewBefore
			lane.filled = filledBefore
			lane.presentedTo = presentedToBefore
			lane.hasPresented = hasPresentedBefore
			lane.frames = make(map[uint64]*windowNode, len(lane.order))
			for _, window := range lane.order {
				lane.bindFrame(window)
			}
			c.stats = statsBefore
			c.rejectLocked()
			return nil, ErrWindowCap
		}
		repeat := &windowNode{
			view: WindowView{
				LaneID:      id,
				TargetVsync: vsync,
				Frame:       lane.presentedTo,
				State:       WindowRepeated,
				Holds:       1,
				Mode:        lane.view.Mode,
				PresentedAt: vsync,
			},
			heapIndex: -1,
		}
		lane.insertOrder(repeat)
		lane.bindFrame(repeat)
		lane.hasPresented = true
		lane.view.Repeated++
		c.stats.Repeats++
		results = append(results, repeat.view)
	}

	lane.view.Vsync = vsync
	lane.view.Filled = lane.filled
	c.stats.Advances++
	return results, nil
}

func (c *FrameCadence) nodeAtLocked(lane *laneEntry, index int) (*windowNode, error) {
	if index < 0 || index >= len(lane.order) {
		c.rejectLocked()
		return nil, ErrInvalidArgument
	}
	return lane.order[index], nil
}

// RepeatWindow repeats one pending window without presenting its frame.
func (c *FrameCadence) RepeatWindow(id string, index int) (WindowView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		c.rejectLocked()
		return WindowView{}, ErrLaneMissing
	}
	node, err := c.nodeAtLocked(lane, index)
	if err != nil {
		return WindowView{}, err
	}
	if !isPendingState(node.view.State) {
		c.rejectLocked()
		return WindowView{}, ErrWindowClosed
	}
	if node.view.Holds >= lane.view.HoldBudget {
		c.rejectLocked()
		return WindowView{}, ErrHoldBudget
	}

	lane.unbindFrame(node)
	if node.view.State == WindowFilled {
		if lane.filled > 0 {
			lane.filled--
		}
	}
	node.view.Frame = lane.presentedTo
	node.view.State = WindowRepeated
	node.view.Holds++
	if node.view.Holds == 0 {
		node.view.Holds = 1
	}
	node.view.PresentedAt = 0
	lane.bindFrame(node)
	lane.view.Filled = lane.filled
	return node.view, nil
}

// HoldWindow extends one filled window by extraVsyncs, bounded by the lane's
// hold budget.
func (c *FrameCadence) HoldWindow(id string, index int, extraVsyncs int) (WindowView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		c.rejectLocked()
		return WindowView{}, ErrLaneMissing
	}
	node, err := c.nodeAtLocked(lane, index)
	if err != nil {
		return WindowView{}, err
	}
	if extraVsyncs <= 0 {
		c.rejectLocked()
		return WindowView{}, ErrInvalidArgument
	}
	if !isPendingState(node.view.State) {
		c.rejectLocked()
		return WindowView{}, ErrWindowClosed
	}
	if node.view.State != WindowFilled {
		c.rejectLocked()
		return WindowView{}, ErrInvalidArgument
	}
	if extraVsyncs > lane.view.HoldBudget-node.view.Holds {
		c.rejectLocked()
		return WindowView{}, ErrHoldBudget
	}
	if int64(extraVsyncs) > math.MaxInt64-node.view.TargetVsync {
		c.rejectLocked()
		return WindowView{}, ErrInvalidArgument
	}
	newTarget := node.view.TargetVsync + int64(extraVsyncs)
	if lane.samePendingTarget(newTarget, node) {
		c.rejectLocked()
		return WindowView{}, ErrSlotOccupied
	}

	delete(lane.windows, node.view.TargetVsync)
	lane.removeOrder(node.view.Index)
	node.view.TargetVsync = newTarget
	node.view.Holds += extraVsyncs
	lane.insertOrder(node)
	heap.Fix(&lane.pending, node.heapIndex)
	c.stats.Holds += int64(extraVsyncs)
	return node.view, nil
}

// MoveWindow moves one pending window to another target vsync.
func (c *FrameCadence) MoveWindow(id string, index int, targetVsync int64) (WindowView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		c.rejectLocked()
		return WindowView{}, ErrLaneMissing
	}
	node, err := c.nodeAtLocked(lane, index)
	if err != nil {
		return WindowView{}, err
	}
	if !isPendingState(node.view.State) || targetVsync <= lane.view.Vsync {
		c.rejectLocked()
		return WindowView{}, ErrWindowClosed
	}
	if targetVsync == node.view.TargetVsync {
		return node.view, nil
	}
	if lane.samePendingTarget(targetVsync, node) {
		c.rejectLocked()
		return WindowView{}, ErrSlotOccupied
	}

	delete(lane.windows, node.view.TargetVsync)
	lane.removeOrder(node.view.Index)
	node.view.TargetVsync = targetVsync
	lane.insertOrder(node)
	heap.Fix(&lane.pending, node.heapIndex)
	return node.view, nil
}

// Windows reports every window of one lane ordered by target vsync.
func (c *FrameCadence) Windows(id string) ([]WindowView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		return nil, ErrLaneMissing
	}
	windows := make([]WindowView, len(lane.order))
	for i, node := range lane.order {
		windows[i] = node.view
	}
	return windows, nil
}

// FrameSlot reports the window holding one frame.
func (c *FrameCadence) FrameSlot(id string, frame uint64) (WindowView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		return WindowView{}, false
	}
	node, exists := lane.frames[frame]
	if !exists {
		return WindowView{}, false
	}
	return node.view, true
}

// SetHoldBudget changes the explicit hold allowance of one lane.
func (c *FrameCadence) SetHoldBudget(id string, vsyncs int) (LaneView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		c.rejectLocked()
		return LaneView{}, ErrLaneMissing
	}
	if vsyncs <= 0 || vsyncs > c.cfg.MaxHoldVsyncs {
		c.rejectLocked()
		return LaneView{}, ErrInvalidArgument
	}
	for _, node := range lane.order {
		if isPendingState(node.view.State) && node.view.Holds > vsyncs {
			c.rejectLocked()
			return LaneView{}, ErrHoldBudget
		}
	}
	lane.view.HoldBudget = vsyncs
	return lane.view, nil
}

// DrainLane voids every pending window of one lane and reports how many were
// dropped.
func (c *FrameCadence) DrainLane(id string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lane, exists := c.lanes[id]
	if !exists {
		c.rejectLocked()
		return 0, ErrLaneMissing
	}
	dropped := len(lane.pending)
	for _, node := range lane.pending {
		node.view.State = WindowVoided
		node.heapIndex = -1
	}
	lane.pending = nil
	lane.filled = 0
	lane.view.Filled = 0
	c.stats.Voids += int64(dropped)
	return dropped, nil
}

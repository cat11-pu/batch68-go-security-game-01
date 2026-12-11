package task

import "sort"

// AdjustSpan moves one group to a new depth span at the given frame. The
// frame must still be the current one and must not be frozen.
func (b *BlendGroupBoard) AdjustSpan(id string, near, far float64, frame uint64) (GroupView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frameState == "" {
		b.rejectLocked()
		return GroupView{}, ErrFrameClosed
	}
	if frame != b.frame {
		b.rejectLocked()
		b.staleLocked()
		return GroupView{}, ErrStaleFrame
	}
	if b.frameState == FrameFrozen {
		b.rejectLocked()
		return GroupView{}, ErrFrameFrozen
	}
	g, ok := b.groups[id]
	if !ok {
		b.rejectLocked()
		return GroupView{}, ErrGroupMissing
	}
	if g.state == GroupMerged {
		b.rejectLocked()
		return GroupView{}, ErrAlreadyMerged
	}
	if !validSpan(near, far, b.cfg.MaxDepth) {
		b.rejectLocked()
		return GroupView{}, ErrInvalidArgument
	}
	g.near = near
	g.far = far
	b.invalidateOrderLocked()
	return b.viewLocked(id, g), nil
}

// SetAlpha replaces the opacity of one group at the given frame.
func (b *BlendGroupBoard) SetAlpha(id string, alpha float64, frame uint64) (GroupView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frameState == "" {
		b.rejectLocked()
		return GroupView{}, ErrFrameClosed
	}
	if frame != b.frame {
		b.rejectLocked()
		b.staleLocked()
		return GroupView{}, ErrStaleFrame
	}
	if b.frameState == FrameFrozen {
		b.rejectLocked()
		return GroupView{}, ErrFrameFrozen
	}
	g, ok := b.groups[id]
	if !ok {
		b.rejectLocked()
		return GroupView{}, ErrGroupMissing
	}
	if g.state == GroupMerged {
		b.rejectLocked()
		return GroupView{}, ErrAlreadyMerged
	}
	if !validAlpha(alpha) {
		b.rejectLocked()
		return GroupView{}, ErrInvalidArgument
	}
	b.liveAlpha += alpha - g.alpha
	g.alpha = alpha
	b.invalidateOrderLocked()
	return b.viewLocked(id, g), nil
}

// ListGroups reports every group of the current frame ordered by near depth
// and then by identifier.
func (b *BlendGroupBoard) ListGroups() []GroupView {
	b.mu.Lock()
	defer b.mu.Unlock()

	views := make([]GroupView, 0, len(b.groups))
	for id, g := range b.groups {
		views = append(views, b.viewLocked(id, g))
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Near != views[j].Near {
			return views[i].Near < views[j].Near
		}
		return views[i].GroupID < views[j].GroupID
	})
	return views
}

// GroupCount reports how many groups the current frame holds.
func (b *BlendGroupBoard) GroupCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.groups)
}

// SpanOverlap reports how much depth the spans of two groups share. Disjoint
// spans report zero.
func (b *BlendGroupBoard) SpanOverlap(first, second string) (float64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	a, ok := b.groups[first]
	if !ok {
		return 0, ErrGroupMissing
	}
	c, ok := b.groups[second]
	if !ok {
		return 0, ErrGroupMissing
	}
	lo := a.near
	if c.near > lo {
		lo = c.near
	}
	hi := a.far
	if c.far < hi {
		hi = c.far
	}
	if hi <= lo {
		return 0, nil
	}
	return hi - lo, nil
}

// AlphaSum reports the accumulated opacity of every group in the current
// frame.
func (b *BlendGroupBoard) AlphaSum() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.liveAlpha
}

// FragmentsOf reports the fragment count of one group.
func (b *BlendGroupBoard) FragmentsOf(id string) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	g, ok := b.groups[id]
	if !ok {
		return 0, false
	}
	return g.fragments, true
}

// FrameGroups reports the groups of the current frame in submission order.
func (b *BlendGroupBoard) FrameGroups() []GroupView {
	b.mu.Lock()
	defer b.mu.Unlock()

	views := make([]GroupView, 0, len(b.submission))
	for _, id := range b.submission {
		if g, ok := b.groups[id]; ok {
			views = append(views, b.viewLocked(id, g))
		}
	}
	return views
}

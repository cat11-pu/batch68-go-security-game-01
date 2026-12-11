package task

import "crypto/sha256"

// AppendEntry chains one audit entry under the next sequence. The entry must
// carry a non-empty operator and verb, must fit the segment, entry and payload
// budgets, and must not target an anchored or closed segment.
func (d *AuditAnchorDesk) AppendEntry(operator, verb string, payload []byte) (EntryView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.current == nil {
		d.stats.Rejected++
		return EntryView{}, ErrSegmentMissing
	}
	if d.current.view.State != SegmentOpen {
		d.stats.Rejected++
		d.stats.Drifts++
		evidence := []byte("late-write:" + d.current.view.State)
		_, _ = d.raiseAlertLocked(AlertDrift, d.current.view.SegmentID, evidence)
		return EntryView{}, ErrSegmentSealed
	}
	if operator == "" || verb == "" {
		d.stats.Rejected++
		return EntryView{}, ErrInvalidArgument
	}
	if len(payload) > d.cfg.MaxPayloadBytes {
		d.stats.Rejected++
		return EntryView{}, ErrPayloadCap
	}
	if len(d.entries) >= d.cfg.MaxEntries {
		d.stats.Rejected++
		return EntryView{}, ErrEntryCap
	}
	if d.current.view.Entries >= d.cfg.MaxSegmentEntries {
		d.stats.Rejected++
		return EntryView{}, ErrSegmentFull
	}
	if d.payloadBytes > int64(d.payloadBudget) || int64(len(payload)) > int64(d.payloadBudget)-d.payloadBytes {
		d.stats.Rejected++
		return EntryView{}, ErrPayloadBudget
	}

	view := EntryView{
		Seq:          d.nextSeq,
		Segment:      d.current.view.SegmentID,
		Generation:   d.current.view.Generation,
		Operator:     operator,
		Verb:         verb,
		PayloadBytes: len(payload),
	}
	payloadHash := sha256.Sum256(payload)
	var previous [32]byte
	if len(d.entries) > 0 {
		previous = d.entries[len(d.entries)-1].digest
	}
	digest := entryDigest(view, payloadHash, previous)
	view.Digest = digestHex(digest)

	if d.current.view.Entries == 0 {
		d.current.root = segmentRootSeed(view.Segment, view.Generation)
	}
	d.current.root = segmentRootStep(d.current.root, digest)
	d.current.rootDigest = digestHex(d.current.root)
	d.current.view.Entries++
	if d.current.view.FirstSeq == 0 {
		d.current.view.FirstSeq = view.Seq
	}
	d.current.view.LastSeq = view.Seq

	entry := &entryEntry{view: view, payloadHash: payloadHash, digest: digest}
	d.entries = append(d.entries, entry)
	d.bySeq[view.Seq] = entry
	d.nextSeq++
	d.payloadBytes += int64(len(payload))
	d.stats.Entries = len(d.entries)
	d.stats.Appends++
	d.stats.HeadSeq = view.Seq
	d.stats.PayloadBytes = d.payloadBytes
	return view, nil
}

// CloseSegment seals the open segment at the given anchor generation. Closing
// an empty segment or a segment of another generation is rejected.
func (d *AuditAnchorDesk) CloseSegment(generation uint64) (SegmentView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current == nil {
		d.stats.Rejected++
		return SegmentView{}, ErrSegmentMissing
	}
	if d.current.view.State != SegmentOpen {
		d.stats.Rejected++
		return SegmentView{}, ErrSegmentSealed
	}
	if generation != d.current.view.Generation {
		d.stats.Rejected++
		return SegmentView{}, ErrStaleGeneration
	}
	if d.current.view.Entries == 0 {
		d.stats.Rejected++
		return SegmentView{}, ErrSegmentEmpty
	}
	d.current.view.State = SegmentSealed
	return d.current.view, nil
}

// AnchorSegment produces the anchor checkpoint of the closed segment at the
// given generation. The anchor records the segment root and links the previous
// anchor digest.
func (d *AuditAnchorDesk) AnchorSegment(generation uint64) (AnchorView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if generation != uint64(len(d.anchors)+1) {
		d.stats.Rejected++
		return AnchorView{}, ErrStaleGeneration
	}
	segment, ok := d.bySegment[generation]
	if !ok {
		d.stats.Rejected++
		return AnchorView{}, ErrStaleGeneration
	}
	if segment.view.State == SegmentOpen {
		d.stats.Rejected++
		return AnchorView{}, ErrSegmentNotClosed
	}
	if segment.view.State != SegmentSealed {
		d.stats.Rejected++
		return AnchorView{}, ErrSegmentSealed
	}
	if segment.view.Entries == 0 {
		d.stats.Rejected++
		return AnchorView{}, ErrSegmentEmpty
	}

	previous := ""
	if len(d.anchors) > 0 {
		previous = d.anchors[len(d.anchors)-1].view.RootDigest
	}
	view := AnchorView{
		Generation:     segment.view.Generation,
		SegmentID:      segment.view.SegmentID,
		Entries:        segment.view.Entries,
		RootDigest:     segment.rootDigest,
		PreviousDigest: previous,
		LastSeq:        segment.view.LastSeq,
	}
	anchor := &anchorEntry{view: view}
	d.anchors = append(d.anchors, anchor)
	d.byAnchor[view.Generation] = anchor
	d.anchorGen = view.Generation
	segment.view.State = SegmentAnchored
	d.stats.Anchors = len(d.anchors)
	return view, nil
}

// EntryOf reports the public view of one entry by sequence.
func (d *AuditAnchorDesk) EntryOf(seq uint64) (EntryView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.bySeq[seq]
	if !ok {
		return EntryView{}, false
	}
	return entry.view, true
}

// HeadAnchor reports the most recent anchor checkpoint.
func (d *AuditAnchorDesk) HeadAnchor() (AnchorView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.anchors) == 0 {
		return AnchorView{}, false
	}
	return d.anchors[len(d.anchors)-1].view, true
}

// AnchorOf reports one anchor checkpoint by generation.
func (d *AuditAnchorDesk) AnchorOf(generation uint64) (AnchorView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	anchor, ok := d.byAnchor[generation]
	if !ok {
		return AnchorView{}, false
	}
	return anchor.view, true
}

// AnchorCount reports how many anchor checkpoints the desk holds.
func (d *AuditAnchorDesk) AnchorCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.anchors)
}

// Stats reports the counters of the desk.
func (d *AuditAnchorDesk) Stats() DeskStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stats
}

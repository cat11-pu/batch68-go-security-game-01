package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// ApplyLimits replaces the bounds of the ledger. Invalid bounds are rejected
// and leave the current bounds untouched.
func (l *LayoutPlaneLedger) ApplyLimits(limits LayoutLimits) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validLayoutLimits(limits) {
		l.stats.Rejected++
		return ErrInvalidArgument
	}
	l.limits = limits
	return nil
}

// Limits returns the bounds the ledger was built with.
func (l *LayoutPlaneLedger) Limits() LayoutLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

// OpenPass starts one render pass with the given plane limit.
func (l *LayoutPlaneLedger) OpenPass(id string, planes int) (PassView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if id == "" || planes <= 0 {
		l.stats.Rejected++
		return PassView{}, ErrInvalidArgument
	}
	if _, ok := l.passes[id]; ok {
		l.stats.Rejected++
		return PassView{}, ErrPassExists
	}
	if planes > l.limits.MaxPlanes {
		l.stats.Rejected++
		return PassView{}, ErrPlaneCap
	}
	if len(l.passes) >= l.limits.MaxPasses {
		l.stats.Rejected++
		return PassView{}, ErrPassCap
	}

	p := &passRecord{planeLimit: planes}
	l.passes[id] = p
	l.stats.Opens++
	return p.view(id), nil
}

// ClosePass drops one render pass together with its draft and active layouts.
func (l *LayoutPlaneLedger) ClosePass(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		l.stats.Rejected++
		return ErrPassMissing
	}
	if p.pins > 0 {
		l.stats.Rejected++
		return ErrLayoutPinned
	}

	delete(l.passes, id)
	l.stats.Closes++
	return nil
}

// PassInfo returns the public view of one render pass.
func (l *LayoutPlaneLedger) PassInfo(id string) (PassView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		return PassView{}, false
	}
	return p.view(id), true
}

// ListPasses returns the public view of every render pass in identifier order.
func (l *LayoutPlaneLedger) ListPasses() []PassView {
	l.mu.Lock()
	defer l.mu.Unlock()

	ids := l.sortPassIDs()
	out := make([]PassView, 0, len(ids))
	for _, id := range ids {
		out = append(out, l.passes[id].view(id))
	}
	return out
}

// PlaneInfo returns one staged or active plane. Staged distinguishes a draft
// plane from an active layout plane.
func (l *LayoutPlaneLedger) PlaneInfo(id, plane string) (PlaneView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		return PlaneView{}, false
	}
	// Prefer the committed layout when a plane exists in both slices so the
	// offsets exposed here are the immutable ones readers observe. Draft-only
	// planes are still reachable before their first commit.
	if index, ok := p.activeIndex(plane); ok {
		return p.active[index].view(id, index, false), true
	}
	if index, ok := p.draftIndex(plane); ok {
		return p.draft[index].view(id, index, true), true
	}
	return PlaneView{}, false
}

// DraftPlanes returns the staged planes of one pass in layout order.
func (l *LayoutPlaneLedger) DraftPlanes(id string) ([]PlaneView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		l.stats.Rejected++
		return nil, ErrPassMissing
	}
	return planeViews(id, p.draft, true), nil
}

// ActiveLayout returns the committed layout of one pass.
func (l *LayoutPlaneLedger) ActiveLayout(id string) (LayoutView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok || p.generation == 0 {
		return LayoutView{}, false
	}
	return p.layoutView(id), true
}

// LayoutGeneration reports the committed layout generation of one pass.
func (l *LayoutPlaneLedger) LayoutGeneration(id string) (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok || p.generation == 0 {
		return 0, false
	}
	return p.generation, true
}

// TotalBits reports the summed bit width of the active layout of one pass.
func (l *LayoutPlaneLedger) TotalBits(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok || p.generation == 0 {
		return 0, false
	}
	total := 0
	for i := range p.active {
		total += p.active[i].bits
	}
	return total, true
}

// Stats reports the counters of the ledger.
func (l *LayoutPlaneLedger) Stats() LayoutStats {
	l.mu.Lock()
	defer l.mu.Unlock()

	stats := l.stats
	stats.Passes = len(l.passes)
	return stats
}

// ensureDraftCapacity grows the draft slice without the transient first
// allocation that would otherwise become garbage on every pass.
func ensureDraftCapacity(p *passRecord, need int) {
	if need <= cap(p.draft) {
		return
	}
	newCap := cap(p.draft) * 2
	if newCap < 4 {
		newCap = 4
	}
	if newCap > p.planeLimit {
		newCap = p.planeLimit
	}
	if newCap < need {
		newCap = need
	}
	grown := make([]planeRecord, len(p.draft), newCap)
	copy(grown, p.draft)
	p.draft = grown
}

// StagePlane appends one plane to the draft layout of a render pass. Plane
// names are unique inside the draft, the bit width must fall inside the
// configured limit and the drafted plane count may not exceed the pass limit.
func (l *LayoutPlaneLedger) StagePlane(id, plane string, bits int) (PlaneView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		l.stats.Rejected++
		return PlaneView{}, ErrPassMissing
	}
	if plane == "" {
		l.stats.Rejected++
		return PlaneView{}, ErrInvalidArgument
	}
	if bits <= 0 || bits > l.limits.MaxBitsPerPlane {
		l.stats.Rejected++
		return PlaneView{}, ErrPlaneBits
	}
	if _, ok := p.draftIndex(plane); ok {
		l.stats.Rejected++
		return PlaneView{}, ErrPlaneExists
	}
	if len(p.draft) >= p.planeLimit {
		l.stats.Rejected++
		return PlaneView{}, ErrPlaneCap
	}

	offset := 0
	if n := len(p.draft); n > 0 {
		offset = p.draft[n-1].offset + p.draft[n-1].bits
	}
	record := planeRecord{name: plane, bits: bits, offset: offset}
	position := len(p.draft)
	ensureDraftCapacity(p, len(p.draft)+1)
	p.draft = append(p.draft, record)
	l.stats.Stages++
	return record.view(id, position, true), nil
}

// DropPlane removes one plane from the draft layout and renumbers the planes
// that follow it.
func (l *LayoutPlaneLedger) DropPlane(id, plane string) (PassView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		l.stats.Rejected++
		return PassView{}, ErrPassMissing
	}
	index, ok := p.draftIndex(plane)
	if !ok {
		l.stats.Rejected++
		return PassView{}, ErrPlaneMissing
	}

	p.draft = append(p.draft[:index], p.draft[index+1:]...)
	recomputeOffsets(p.draft)
	l.stats.Drops++
	return p.view(id), nil
}

// SetPlaneBits changes the bit width of one staged plane and recomputes the
// offsets of the draft layout.
func (l *LayoutPlaneLedger) SetPlaneBits(id, plane string, bits int) (PlaneView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		l.stats.Rejected++
		return PlaneView{}, ErrPassMissing
	}
	index, ok := p.draftIndex(plane)
	if !ok {
		l.stats.Rejected++
		return PlaneView{}, ErrPlaneMissing
	}
	if bits <= 0 || bits > l.limits.MaxBitsPerPlane {
		l.stats.Rejected++
		return PlaneView{}, ErrPlaneBits
	}

	p.draft[index].bits = bits
	recomputeOffsets(p.draft)
	return p.draft[index].view(id, index, true), nil
}

// MovePlane moves one staged plane to another position inside the draft
// layout.
func (l *LayoutPlaneLedger) MovePlane(id, plane string, position int) (PassView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		l.stats.Rejected++
		return PassView{}, ErrPassMissing
	}
	index, ok := p.draftIndex(plane)
	if !ok {
		l.stats.Rejected++
		return PassView{}, ErrPlaneMissing
	}
	if position < 0 || position >= len(p.draft) {
		l.stats.Rejected++
		return PassView{}, ErrInvalidArgument
	}

	if index != position {
		moved := p.draft[index]
		if index < position {
			copy(p.draft[index:position], p.draft[index+1:position+1])
		} else {
			copy(p.draft[position+1:index+1], p.draft[position:index])
		}
		p.draft[position] = moved
	}
	recomputeOffsets(p.draft)
	return p.view(id), nil
}

// CommitLayout publishes the draft layout of one pass as a new active layout
// generation. A pinned pass or an empty draft cannot be committed.
func (l *LayoutPlaneLedger) CommitLayout(id string) (LayoutView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		l.stats.Rejected++
		return LayoutView{}, ErrPassMissing
	}
	if p.pins > 0 {
		l.stats.Rejected++
		return LayoutView{}, ErrLayoutPinned
	}
	if len(p.draft) == 0 {
		l.stats.Rejected++
		return LayoutView{}, ErrLayoutEmpty
	}

	// One commit only ever looks at this pass. The comparison count is capped
	// by the configured budget; the published layout is still the full draft.
	compared := len(p.draft)
	if compared > l.limits.MaxComparePerCommit {
		compared = l.limits.MaxComparePerCommit
	}

	recomputeOffsets(p.draft)
	active := make([]planeRecord, len(p.draft))
	copy(active, p.draft)

	// Publish in one step only after the new layout is fully built, so a
	// rejected or interrupted commit cannot leave a partial generation behind.
	p.active = active
	p.generation++
	p.compared = compared
	l.stats.Commits++
	l.stats.Compares += int64(compared)
	return p.layoutView(id), nil
}

// RollbackDraft replaces the draft layout of one pass with its active layout.
func (l *LayoutPlaneLedger) RollbackDraft(id string) (PassView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		l.stats.Rejected++
		return PassView{}, ErrPassMissing
	}
	if p.generation == 0 {
		l.stats.Rejected++
		return PassView{}, ErrPassState
	}

	draft := make([]planeRecord, len(p.active))
	copy(draft, p.active)
	p.draft = draft
	l.stats.Rollbacks++
	return p.view(id), nil
}

// PinLayout registers one reader on the active layout of a pass.
func (l *LayoutPlaneLedger) PinLayout(id string) (LayoutView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		l.stats.Rejected++
		return LayoutView{}, ErrPassMissing
	}
	if p.generation == 0 || len(p.active) == 0 {
		l.stats.Rejected++
		return LayoutView{}, ErrPassState
	}
	if p.pins >= l.limits.MaxPins {
		l.stats.Rejected++
		return LayoutView{}, ErrPinCap
	}

	p.pins++
	l.stats.Pins++
	return p.layoutView(id), nil
}

// UnpinLayout releases one reader from the active layout of a pass and reports
// how many readers remain.
func (l *LayoutPlaneLedger) UnpinLayout(id string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	p, ok := l.passes[id]
	if !ok {
		l.stats.Rejected++
		return 0, ErrPassMissing
	}
	if p.pins <= 0 {
		l.stats.Rejected++
		return 0, ErrPinBalance
	}

	p.pins--
	l.stats.Unpins++
	return p.pins, nil
}

// ReclaimDrafts discards every draft layout that carries no pending edit and
// reports how many drafts were reclaimed.
func (l *LayoutPlaneLedger) ReclaimDrafts() (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	reclaimed := 0
	for _, p := range l.passes {
		if len(p.draft) == 0 || len(p.active) == 0 {
			continue
		}
		if sameLayout(p.draft, p.active) {
			p.draft = nil
			reclaimed++
		}
	}
	l.stats.Reclaims += int64(reclaimed)
	return reclaimed, nil
}

// SealState exports the passes, draft and active planes, layout generations,
// pin counts and counters as an opaque payload.
func (l *LayoutPlaneLedger) SealState() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	ids := l.sortPassIDs()
	snap := layoutSnapshot{
		Limits: l.limits,
		Passes: make([]passSnapshot, 0, len(ids)),
		Stats:  l.stats,
	}
	snap.Stats.Passes = len(l.passes)
	for _, id := range ids {
		p := l.passes[id]
		snap.Passes = append(snap.Passes, passSnapshot{
			View:     p.view(id),
			Draft:    planeViews(id, p.draft, true),
			Active:   planeViews(id, p.active, false),
			Pins:     p.pins,
			Compared: p.compared,
		})
	}

	payload, err := marshalLayoutSnapshot(snap)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	sealed := sealedLayout{
		Version:  1,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  json.RawMessage(payload),
	}
	return json.Marshal(sealed)
}

// LoadState replaces the whole ledger state with a sealed payload after
// validating it completely. A malformed payload leaves the ledger untouched.
func (l *LayoutPlaneLedger) LoadState(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedger
	}

	var sealed sealedLayout
	if err := json.Unmarshal(data, &sealed); err != nil {
		return ErrBadLedger
	}
	if sealed.Version != 1 || sealed.Checksum == "" || len(sealed.Payload) == 0 {
		return ErrBadLedger
	}
	sum := sha256.Sum256(sealed.Payload)
	if sealed.Checksum != hex.EncodeToString(sum[:]) {
		return ErrBadLedger
	}

	var snap layoutSnapshot
	if err := json.Unmarshal(sealed.Payload, &snap); err != nil {
		return ErrBadLedger
	}
	passes, stats, err := buildStateFromSnapshot(snap)
	if err != nil {
		return ErrBadLedger
	}

	// Everything validated. Swap the new state in while holding the lock; a
	// rejected load never reaches this point, so the live ledger is untouched.
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = snap.Limits
	l.passes = passes
	l.stats = stats
	return nil
}

// validatePlaneSlice checks ordering, uniqueness, accounting and bit limits of
// a frozen plane slice.
func validatePlaneSlice(planes []PlaneView, passID string, staged bool, limits LayoutLimits) error {
	seen := make(map[string]struct{}, len(planes))
	offset := 0
	for i := range planes {
		plane := planes[i]
		if plane.PassID != passID || plane.Plane == "" {
			return ErrBadLedger
		}
		if _, ok := seen[plane.Plane]; ok {
			return ErrBadLedger
		}
		seen[plane.Plane] = struct{}{}
		if plane.Position != i || plane.Offset != offset {
			return ErrBadLedger
		}
		if plane.Bits <= 0 || plane.Bits > limits.MaxBitsPerPlane {
			return ErrBadLedger
		}
		if plane.Staged != staged {
			return ErrBadLedger
		}
		offset += plane.Bits
	}
	return nil
}

// buildStateFromSnapshot validates a decoded snapshot and turns it into the
// internal pass records. It never touches a live ledger.
func buildStateFromSnapshot(snap layoutSnapshot) (map[string]*passRecord, LayoutStats, error) {
	if !validLayoutLimits(snap.Limits) {
		return nil, LayoutStats{}, ErrBadLedger
	}
	if len(snap.Passes) > snap.Limits.MaxPasses {
		return nil, LayoutStats{}, ErrBadLedger
	}

	stats := snap.Stats
	if stats.Passes != len(snap.Passes) ||
		stats.Opens < 0 || stats.Closes < 0 ||
		stats.Stages < 0 || stats.Drops < 0 ||
		stats.Commits < 0 || stats.Rollbacks < 0 ||
		stats.Pins < 0 || stats.Unpins < 0 ||
		stats.Reclaims < 0 || stats.Rejected < 0 ||
		stats.Compares < 0 {
		return nil, LayoutStats{}, ErrBadLedger
	}

	passes := make(map[string]*passRecord, len(snap.Passes))
	for _, frozen := range snap.Passes {
		id := frozen.View.PassID
		if id == "" {
			return nil, LayoutStats{}, ErrBadLedger
		}
		if _, exists := passes[id]; exists {
			return nil, LayoutStats{}, ErrBadLedger
		}
		record, err := buildPassFromSnapshot(id, frozen, snap.Limits)
		if err != nil {
			return nil, LayoutStats{}, ErrBadLedger
		}
		passes[id] = record
	}
	return passes, stats, nil
}

// buildPassFromSnapshot validates one frozen pass and reconstructs it.
func buildPassFromSnapshot(id string, frozen passSnapshot, limits LayoutLimits) (*passRecord, error) {
	view := frozen.View
	if view.PassID != id {
		return nil, ErrBadLedger
	}
	if view.PlaneLimit <= 0 || view.PlaneLimit > limits.MaxPlanes {
		return nil, ErrBadLedger
	}
	if frozen.Pins < 0 || frozen.Pins > limits.MaxPins || view.Pins != frozen.Pins {
		return nil, ErrBadLedger
	}
	if frozen.Compared < 0 || frozen.Compared > limits.MaxComparePerCommit {
		return nil, ErrBadLedger
	}
	if len(frozen.Draft) > view.PlaneLimit || len(frozen.Active) > view.PlaneLimit {
		return nil, ErrBadLedger
	}
	if view.DraftPlanes != len(frozen.Draft) || view.ActivePlanes != len(frozen.Active) {
		return nil, ErrBadLedger
	}
	if err := validatePlaneSlice(frozen.Draft, id, true, limits); err != nil {
		return nil, err
	}
	if err := validatePlaneSlice(frozen.Active, id, false, limits); err != nil {
		return nil, err
	}

	if view.LayoutGeneration == 0 {
		if len(frozen.Active) != 0 || frozen.Compared != 0 {
			return nil, ErrBadLedger
		}
	} else if len(frozen.Active) == 0 {
		return nil, ErrBadLedger
	}
	if frozen.Pins > 0 && len(frozen.Active) == 0 {
		return nil, ErrBadLedger
	}

	total := 0
	for i := range frozen.Active {
		total += frozen.Active[i].Bits
	}
	if view.TotalBits != total {
		return nil, ErrBadLedger
	}

	wantStage := PassDrafting
	if frozen.Pins > 0 {
		wantStage = PassPinned
	} else if view.LayoutGeneration > 0 {
		wantStage = PassActive
	}
	if view.Stage != wantStage {
		return nil, ErrBadLedger
	}

	return &passRecord{
		planeLimit: view.PlaneLimit,
		generation: view.LayoutGeneration,
		draft:      planeRecords(frozen.Draft),
		active:     planeRecords(frozen.Active),
		pins:       frozen.Pins,
		compared:   frozen.Compared,
	}, nil
}

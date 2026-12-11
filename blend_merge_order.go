package task

import (
	"encoding/json"
	"math"
	"sort"
)

const boardPayloadVersion = 1

// MergeGroups folds one transparent group into another group of the same
// frame. The spans must overlap and the fold must stay below the merge depth
// ceiling; the combined span is the union and the combined opacity is derived
// from both groups.
func (b *BlendGroupBoard) MergeGroups(from, into string, frame uint64) (MergeView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frameState == "" {
		b.rejectLocked()
		return MergeView{}, ErrFrameClosed
	}
	if frame != b.frame {
		b.rejectLocked()
		b.staleLocked()
		return MergeView{}, ErrStaleFrame
	}
	if b.frameState == FrameFrozen {
		b.rejectLocked()
		return MergeView{}, ErrFrameFrozen
	}
	if from == into || from == "" || into == "" {
		b.rejectLocked()
		return MergeView{}, ErrInvalidArgument
	}

	compared := 1
	fg, ok := b.groups[from]
	if !ok {
		b.stats.Compared += int64(compared)
		b.rejectLocked()
		return MergeView{}, ErrGroupMissing
	}
	compared++
	ig, ok := b.groups[into]
	if !ok {
		b.stats.Compared += int64(compared)
		b.rejectLocked()
		return MergeView{}, ErrGroupMissing
	}
	b.stats.Compared += int64(compared)
	if compared > b.cfg.MaxComparePerMerge {
		b.rejectLocked()
		return MergeView{}, ErrInvalidArgument
	}
	if fg.state == GroupMerged || ig.state == GroupMerged {
		b.rejectLocked()
		return MergeView{}, ErrAlreadyMerged
	}

	lo := fg.near
	if ig.near > lo {
		lo = ig.near
	}
	overlapHi := fg.far
	if ig.far < overlapHi {
		overlapHi = ig.far
	}
	if overlapHi <= lo {
		b.rejectLocked()
		return MergeView{}, ErrSpanDisjoint
	}
	newNear := fg.near
	if ig.near < newNear {
		newNear = ig.near
	}
	hi := fg.far
	if ig.far > hi {
		hi = ig.far
	}

	newChain := fg.chain + ig.chain
	if newChain > b.cfg.MaxMergeDepth {
		b.rejectLocked()
		return MergeView{}, ErrMergeDepth
	}

	rec := mergeRecord{
		from:          from,
		into:          into,
		frame:         b.frame,
		fromNear:      fg.near,
		fromFar:       fg.far,
		fromAlpha:     fg.alpha,
		fromMembers:   fg.members,
		fromChain:     fg.chain,
		intoNear:      ig.near,
		intoFar:       ig.far,
		intoAlpha:     ig.alpha,
		intoFragments: ig.fragments,
		intoMembers:   ig.members,
		intoChain:     ig.chain,
	}

	newAlpha := combineAlpha(fg.alpha, ig.alpha)
	ig.near = newNear
	ig.far = hi
	ig.alpha = newAlpha
	ig.fragments += fg.fragments
	ig.members += fg.members
	ig.chain += fg.chain

	fg.state = GroupMerged
	fg.mergedInto = into

	b.liveAlpha += newAlpha - (fg.alpha + rec.intoAlpha)
	b.merges = append(b.merges, rec)
	b.invalidateOrderLocked()
	b.stats.Merges++
	return MergeView{
		From:    from,
		Into:    into,
		Frame:   b.frame,
		Near:    ig.near,
		Far:     ig.far,
		Alpha:   ig.alpha,
		Members: ig.members,
		Chain:   ig.chain,
	}, nil
}

// UnmergeLast undoes the most recent fold of the current frame and restores
// the folded group to its original span, opacity and member count.
func (b *BlendGroupBoard) UnmergeLast(frame uint64) (MergeView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frameState == "" {
		b.rejectLocked()
		return MergeView{}, ErrFrameClosed
	}
	if frame != b.frame {
		b.rejectLocked()
		b.staleLocked()
		return MergeView{}, ErrStaleFrame
	}
	if b.frameState == FrameFrozen {
		b.rejectLocked()
		return MergeView{}, ErrFrameFrozen
	}
	if len(b.merges) == 0 {
		b.rejectLocked()
		return MergeView{}, ErrNoMerge
	}

	rec := b.merges[len(b.merges)-1]
	fg, ok := b.groups[rec.from]
	ig, ok2 := b.groups[rec.into]
	if !ok || !ok2 {
		b.rejectLocked()
		return MergeView{}, ErrGroupMissing
	}

	oldIntoAlpha := ig.alpha
	fg.near = rec.fromNear
	fg.far = rec.fromFar
	fg.alpha = rec.fromAlpha
	fg.members = rec.fromMembers
	fg.chain = rec.fromChain
	fg.state = GroupOpen
	fg.mergedInto = ""

	ig.near = rec.intoNear
	ig.far = rec.intoFar
	ig.alpha = rec.intoAlpha
	ig.fragments = rec.intoFragments
	ig.members = rec.intoMembers
	ig.chain = rec.intoChain

	b.liveAlpha += rec.fromAlpha + rec.intoAlpha - oldIntoAlpha
	b.merges = b.merges[:len(b.merges)-1]
	b.invalidateOrderLocked()
	b.stats.Unmerges++
	return MergeView{
		From:    rec.from,
		Into:    rec.into,
		Frame:   b.frame,
		Near:    fg.near,
		Far:     fg.far,
		Alpha:   fg.alpha,
		Members: fg.members,
		Chain:   fg.chain,
	}, nil
}

// MergeChain reports the fold ancestry that ends at one group, root first.
// A group that never joined a fold reports only itself.
func (b *BlendGroupBoard) MergeChain(id string) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	g, ok := b.groups[id]
	if !ok {
		return nil, ErrGroupMissing
	}

	root := id
	seen := make(map[string]bool)
	for {
		if seen[root] {
			return nil, ErrBadBoard
		}
		seen[root] = true
		rg, ok := b.groups[root]
		if !ok || rg.mergedInto == "" {
			break
		}
		root = rg.mergedInto
	}

	children := make(map[string][]string)
	for _, rec := range b.merges {
		if _, ok := b.groups[rec.from]; !ok {
			continue
		}
		if _, ok := b.groups[rec.into]; !ok {
			continue
		}
		children[rec.into] = append(children[rec.into], rec.from)
	}
	full := make([]string, 0, g.chain)
	var walk func(string)
	walk = func(cur string) {
		full = append(full, cur)
		for _, child := range children[cur] {
			walk(child)
		}
	}
	walk(root)
	if id == root {
		return full, nil
	}

	for i, entry := range full {
		if entry == id {
			return append([]string(nil), full[:i+1]...), nil
		}
	}
	return []string{id}, nil
}

// MergeCount reports how many folds the current frame recorded.
func (b *BlendGroupBoard) MergeCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.merges)
}

// ResolveOrder sorts the remaining top-level groups far to near and writes
// every drawing position. A frozen frame keeps reporting its sealed order.
func (b *BlendGroupBoard) ResolveOrder() (OrderView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frameState == "" {
		b.rejectLocked()
		return OrderView{}, ErrFrameClosed
	}
	if b.frameState == FrameFrozen {
		return OrderView{
			Frame:  b.frame,
			Order:  append([]string(nil), b.frozenOrder...),
			Count:  len(b.frozenOrder),
			Frozen: true,
		}, nil
	}
	b.buildOrderLocked()
	b.stats.Resolves++
	return OrderView{
		Frame: b.frame,
		Order: append([]string(nil), b.order...),
		Count: len(b.order),
	}, nil
}

func (b *BlendGroupBoard) buildOrderLocked() {
	roots := make([]*blendGroup, 0, len(b.groups))
	ids := make([]string, 0, len(b.groups))
	for id, g := range b.groups {
		if g.state != GroupMerged {
			roots = append(roots, g)
			ids = append(ids, id)
		}
	}
	idx := make([]int, len(ids))
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(a, c int) bool {
		i, j := idx[a], idx[c]
		gi, gj := roots[i], roots[j]
		if gi.far != gj.far {
			return gi.far > gj.far
		}
		if gi.near != gj.near {
			return gi.near > gj.near
		}
		return ids[i] < ids[j]
	})
	order := make([]string, len(idx))
	pos := make(map[string]int, len(idx))
	for out, i := range idx {
		order[out] = ids[i]
		pos[ids[i]] = out
	}
	b.order = order
	b.orderPos = pos
	b.orderValid = true
}

// OrderOf reports the drawing position of one group in the resolved order.
func (b *BlendGroupBoard) OrderOf(id string) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frameState == "" {
		return 0, false
	}
	if b.frameState != FrameFrozen && !b.orderValid {
		return 0, false
	}
	pos, ok := b.orderPos[id]
	return pos, ok
}

// Stats reports the counters of the board.
func (b *BlendGroupBoard) Stats() BoardStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.statsLocked()
}

// ExportBoard serializes the frame, groups, fold records, sealed order and
// counters as one opaque payload.
func (b *BlendGroupBoard) ExportBoard() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state := boardState{
		Version:      boardPayloadVersion,
		Config:       b.cfg,
		Frame:        b.frame,
		FrameState:   b.frameState,
		Budget:       b.budget,
		DepthCeiling: b.depthCeil,
		FrozenOrder:  append([]string(nil), b.frozenOrder...),
		Order:        append([]string(nil), b.order...),
		OrderValid:   b.orderValid,
		Submission:   append([]string(nil), b.submission...),
		Groups:       make([]groupState, 0, len(b.groups)),
		Merges:       make([]mergeState, 0, len(b.merges)),
		Stats:        b.statsLocked(),
	}
	for _, id := range b.submission {
		g, ok := b.groups[id]
		if !ok {
			continue
		}
		state.Groups = append(state.Groups, exportGroup(id, g))
	}
	for id, g := range b.groups {
		if !containsString(b.submission, id) {
			state.Groups = append(state.Groups, exportGroup(id, g))
		}
	}
	for _, rec := range b.merges {
		state.Merges = append(state.Merges, mergeState{
			From:          rec.from,
			Into:          rec.into,
			Frame:         rec.frame,
			FromNear:      rec.fromNear,
			FromFar:       rec.fromFar,
			FromAlpha:     rec.fromAlpha,
			FromMembers:   rec.fromMembers,
			FromChain:     rec.fromChain,
			IntoNear:      rec.intoNear,
			IntoFar:       rec.intoFar,
			IntoAlpha:     rec.intoAlpha,
			IntoFragments: rec.intoFragments,
			IntoMembers:   rec.intoMembers,
			IntoChain:     rec.intoChain,
		})
	}
	return marshalBoardState(state)
}

func containsString(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

func exportGroup(id string, g *blendGroup) groupState {
	return groupState{
		View: GroupView{
			GroupID:   id,
			Near:      g.near,
			Far:       g.far,
			Alpha:     g.alpha,
			Fragments: g.fragments,
			Frame:     g.frame,
			Chain:     g.chain,
			State:     g.state,
		},
		Near:       g.near,
		Far:        g.far,
		Alpha:      g.alpha,
		Fragments:  g.fragments,
		Members:    g.members,
		Chain:      g.chain,
		MergedInto: g.mergedInto,
	}
}

// LoadBoard validates an exported payload as a whole and replaces the board
// state with it. A malformed payload leaves the board untouched.
func (b *BlendGroupBoard) LoadBoard(data []byte) error {
	state, err := decodeBoardState(data)
	if err != nil {
		return ErrBadBoard
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = state.Config
	b.frame = state.Frame
	b.frameState = state.FrameState
	b.budget = state.Budget
	b.depthCeil = state.DepthCeiling
	b.frozenOrder = append([]string(nil), state.FrozenOrder...)
	b.order = append([]string(nil), state.Order...)
	b.orderValid = state.OrderValid
	b.submission = append([]string(nil), state.Submission...)
	b.groups = state.groups
	b.merges = state.merges
	b.liveFrags = state.liveFrags
	b.liveAlpha = state.liveAlpha
	b.stats = state.Stats
	b.stats.Groups = len(b.groups)
	b.stats.Fragments = b.liveFrags
	b.stats.FragmentBudget = b.budget
	b.stats.AlphaSum = b.liveAlpha
	if b.frameState == FrameFrozen {
		b.frozenOrder = append([]string(nil), state.FrozenOrder...)
		b.order = append([]string(nil), state.FrozenOrder...)
		b.orderValid = true
	}
	b.orderPos = make(map[string]int, len(b.order))
	for i, id := range b.order {
		b.orderPos[id] = i
	}
	return nil
}

// boardState is the serialized form sealed inside an export payload.
type boardState struct {
	Version      int
	Config       BlendLimits
	Frame        uint64
	FrameState   string
	Budget       int
	DepthCeiling float64
	FrozenOrder  []string
	Order        []string
	OrderValid   bool
	Submission   []string
	Groups       []groupState
	Merges       []mergeState
	Stats        BoardStats
	groups       map[string]*blendGroup
	merges       []mergeRecord
	liveFrags    int
	liveAlpha    float64
}

// groupState is the serialized state of one transparent group.
type groupState struct {
	View       GroupView
	Near       float64
	Far        float64
	Alpha      float64
	Fragments  int
	Members    int
	Chain      int
	MergedInto string
}

// mergeState is the serialized state of one fold record.
type mergeState struct {
	From          string
	Into          string
	Frame         uint64
	FromNear      float64
	FromFar       float64
	FromAlpha     float64
	FromMembers   int
	FromChain     int
	IntoNear      float64
	IntoFar       float64
	IntoAlpha     float64
	IntoFragments int
	IntoMembers   int
	IntoChain     int
}

// marshalBoardState encodes the payload that ExportBoard seals.
func marshalBoardState(state boardState) ([]byte, error) {
	return json.Marshal(state)
}

func decodeBoardState(data []byte) (*boardState, error) {
	if len(data) == 0 {
		return nil, ErrBadBoard
	}
	var raw boardState
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	if raw.Version != boardPayloadVersion || !validLimits(raw.Config) ||
		raw.Budget <= 0 || raw.Budget > raw.Config.MaxFragmentBudget {
		return nil, ErrBadBoard
	}
	if math.IsNaN(raw.DepthCeiling) || math.IsInf(raw.DepthCeiling, 0) ||
		raw.DepthCeiling < raw.Config.MaxDepth {
		return nil, ErrBadBoard
	}
	if raw.FrameState != "" && raw.FrameState != FrameOpen && raw.FrameState != FrameFrozen {
		return nil, ErrBadBoard
	}
	if raw.FrameState == "" {
		if raw.Frame != 0 || len(raw.Groups) != 0 || len(raw.Merges) != 0 ||
			len(raw.Submission) != 0 || len(raw.FrozenOrder) != 0 || len(raw.Order) != 0 ||
			raw.OrderValid {
			return nil, ErrBadBoard
		}
	} else {
		if raw.Frame == 0 {
			return nil, ErrBadBoard
		}
	}
	if raw.Stats.Submits < 0 || raw.Stats.Merges < 0 || raw.Stats.Unmerges < 0 ||
		raw.Stats.Resolves < 0 || raw.Stats.Freezes < 0 || raw.Stats.Rejected < 0 ||
		raw.Stats.Stale < 0 || raw.Stats.Compared < 0 {
		return nil, ErrBadBoard
	}

	groups := make(map[string]*blendGroup, len(raw.Groups))
	for _, gs := range raw.Groups {
		id := gs.View.GroupID
		if id == "" {
			return nil, ErrBadBoard
		}
		if _, ok := groups[id]; ok {
			return nil, ErrBadBoard
		}
		if gs.View.Frame != raw.Frame {
			return nil, ErrBadBoard
		}
		if gs.Near != gs.View.Near || gs.Far != gs.View.Far || gs.Alpha != gs.View.Alpha ||
			gs.Fragments != gs.View.Fragments || gs.Chain != gs.View.Chain ||
			gs.View.GroupID != id {
			return nil, ErrBadBoard
		}
		if math.IsNaN(gs.Near) || math.IsInf(gs.Near, 0) || math.IsNaN(gs.Far) ||
			math.IsInf(gs.Far, 0) || gs.Near < 0 || gs.Far <= gs.Near ||
			gs.Far > raw.DepthCeiling || !validAlpha(gs.Alpha) || gs.Fragments <= 0 {
			return nil, ErrBadBoard
		}
		if gs.Members < 1 || gs.Chain < 1 || gs.Members != gs.Chain {
			return nil, ErrBadBoard
		}
		if gs.View.State != GroupOpen && gs.View.State != GroupMerged && gs.View.State != GroupFrozen {
			return nil, ErrBadBoard
		}
		if raw.FrameState == FrameOpen && gs.View.State == GroupFrozen {
			return nil, ErrBadBoard
		}
		if raw.FrameState == FrameFrozen && gs.View.State == GroupOpen {
			return nil, ErrBadBoard
		}
		if gs.View.State == GroupMerged {
			if gs.MergedInto == "" || gs.MergedInto == id {
				return nil, ErrBadBoard
			}
		} else if gs.MergedInto != "" {
			return nil, ErrBadBoard
		}
		groups[id] = &blendGroup{
			near:       gs.Near,
			far:        gs.Far,
			alpha:      gs.Alpha,
			fragments:  gs.Fragments,
			members:    gs.Members,
			chain:      gs.Chain,
			frame:      raw.Frame,
			state:      gs.View.State,
			mergedInto: gs.MergedInto,
		}
	}

	for id, g := range groups {
		if g.mergedInto != "" {
			if _, ok := groups[g.mergedInto]; !ok || g.mergedInto == id {
				return nil, ErrBadBoard
			}
		}
	}
	children := make(map[string][]string, len(groups))
	folded := 0
	for id, g := range groups {
		if g.state == GroupMerged {
			folded++
			children[g.mergedInto] = append(children[g.mergedInto], id)
		}
	}
	for id := range groups {
		seen := make(map[string]bool)
		cur := id
		for {
			if seen[cur] {
				return nil, ErrBadBoard
			}
			seen[cur] = true
			nxt := groups[cur].mergedInto
			if nxt == "" {
				break
			}
			cur = nxt
		}
	}
	sizes := make(map[string]int, len(groups))
	var size func(string) int
	size = func(id string) int {
		if n, ok := sizes[id]; ok {
			return n
		}
		n := 1
		for _, child := range children[id] {
			n += size(child)
		}
		sizes[id] = n
		return n
	}
	for id, g := range groups {
		if size(id) != g.chain {
			return nil, ErrBadBoard
		}
	}

	if len(raw.Merges) != folded {
		return nil, ErrBadBoard
	}
	mergeSeen := make(map[string]bool, len(raw.Merges))
	mergeIndex := make(map[string]int, len(raw.Merges))
	records := make([]mergeRecord, 0, len(raw.Merges))
	for i, ms := range raw.Merges {
		fg, ok := groups[ms.From]
		ig, ok2 := groups[ms.Into]
		if !ok || !ok2 || ms.From == ms.Into || mergeSeen[ms.From] {
			return nil, ErrBadBoard
		}
		if ms.Frame != raw.Frame || fg.state != GroupMerged || fg.mergedInto != ms.Into {
			return nil, ErrBadBoard
		}
		if ms.FromNear != fg.near || ms.FromFar != fg.far || ms.FromAlpha != fg.alpha ||
			ms.FromMembers != fg.members || ms.FromChain != fg.chain {
			return nil, ErrBadBoard
		}
		if !finiteSpanPart(ms.IntoNear, ms.IntoFar) || !validAlpha(ms.IntoAlpha) ||
			ms.IntoFragments <= 0 || ms.IntoMembers < 1 || ms.IntoChain < 1 ||
			ms.IntoMembers != ms.IntoChain {
			return nil, ErrBadBoard
		}
		if ms.IntoNear < ig.near || ms.IntoFar > ig.far ||
			ms.IntoNear < 0 || ms.IntoFar <= ms.IntoNear || ms.IntoFar > raw.DepthCeiling {
			return nil, ErrBadBoard
		}
		mergeSeen[ms.From] = true
		mergeIndex[ms.From] = i
		records = append(records, mergeRecord{
			from:          ms.From,
			into:          ms.Into,
			frame:         ms.Frame,
			fromNear:      ms.FromNear,
			fromFar:       ms.FromFar,
			fromAlpha:     ms.FromAlpha,
			fromMembers:   ms.FromMembers,
			fromChain:     ms.FromChain,
			intoNear:      ms.IntoNear,
			intoFar:       ms.IntoFar,
			intoAlpha:     ms.IntoAlpha,
			intoFragments: ms.IntoFragments,
			intoMembers:   ms.IntoMembers,
			intoChain:     ms.IntoChain,
		})
	}
	for id, g := range groups {
		if g.state != GroupMerged {
			continue
		}
		parent := g.mergedInto
		parentRec, ok := mergeIndex[parent]
		if ok {
			if mergeIndex[id] >= parentRec {
				return nil, ErrBadBoard
			}
		}
	}
	incoming := make(map[string][]mergeRecord, len(records))
	for _, rec := range records {
		incoming[rec.into] = append(incoming[rec.into], rec)
	}
	for target, recs := range incoming {
		cur := blendGroup{
			near:      recs[0].intoNear,
			far:       recs[0].intoFar,
			alpha:     recs[0].intoAlpha,
			fragments: recs[0].intoFragments,
			members:   recs[0].intoMembers,
			chain:     recs[0].intoChain,
		}
		for _, rec := range recs {
			if rec.intoNear != cur.near || rec.intoFar != cur.far ||
				rec.intoAlpha != cur.alpha || rec.intoFragments != cur.fragments ||
				rec.intoMembers != cur.members || rec.intoChain != cur.chain {
				return nil, ErrBadBoard
			}
			from := groups[rec.from]
			cur.near = math.Min(cur.near, from.near)
			cur.far = math.Max(cur.far, from.far)
			cur.alpha = combineAlpha(cur.alpha, from.alpha)
			cur.fragments += from.fragments
			cur.members += from.members
			cur.chain += from.chain
		}
		g := groups[target]
		if cur.near != g.near || cur.far != g.far || cur.alpha != g.alpha ||
			cur.fragments != g.fragments || cur.members != g.members || cur.chain != g.chain {
			return nil, ErrBadBoard
		}
	}

	allIDs := make(map[string]bool, len(groups))
	for id := range groups {
		allIDs[id] = true
	}
	if len(raw.Submission) != len(groups) || !permutation(raw.Submission, allIDs) {
		return nil, ErrBadBoard
	}
	roots := make(map[string]bool, len(groups)-folded)
	for id, g := range groups {
		if g.state != GroupMerged {
			roots[id] = true
		}
	}
	if raw.FrameState == FrameFrozen {
		if len(raw.FrozenOrder) != len(roots) || !permutation(raw.FrozenOrder, roots) {
			return nil, ErrBadBoard
		}
	} else if len(raw.FrozenOrder) != 0 {
		return nil, ErrBadBoard
	}
	if raw.OrderValid {
		if len(raw.Order) != len(roots) || !permutation(raw.Order, roots) {
			return nil, ErrBadBoard
		}
		if raw.FrameState == FrameFrozen && !sameStrings(raw.Order, raw.FrozenOrder) {
			return nil, ErrBadBoard
		}
	} else if len(raw.Order) != 0 {
		return nil, ErrBadBoard
	}

	liveFrags := 0
	liveAlpha := 0.0
	for id, g := range groups {
		if g.state == GroupMerged {
			continue
		}
		liveFrags += g.fragments
		liveAlpha += g.alpha
		_ = id
	}
	if raw.Stats.Groups != len(groups) {
		return nil, ErrBadBoard
	}
	if raw.Stats.Fragments != liveFrags {
		return nil, ErrBadBoard
	}
	if raw.Stats.FragmentBudget != raw.Budget {
		return nil, ErrBadBoard
	}
	if math.Abs(raw.Stats.AlphaSum-liveAlpha) > 1e-9 {
		return nil, ErrBadBoard
	}

	raw.groups = groups
	raw.merges = records
	raw.liveFrags = liveFrags
	raw.liveAlpha = raw.Stats.AlphaSum
	return &raw, nil
}

func finiteSpanPart(near, far float64) bool {
	return !math.IsNaN(near) && !math.IsInf(near, 0) && !math.IsNaN(far) && !math.IsInf(far, 0)
}

func permutation(values []string, want map[string]bool) bool {
	if len(values) != len(want) {
		return false
	}
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		if !want[v] || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

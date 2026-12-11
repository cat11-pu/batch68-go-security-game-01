package task

import (
	"errors"
	"math"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the transparent blend group board.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrGroupExists     = errors.New("blend group already submitted")
	ErrGroupMissing    = errors.New("blend group not submitted")
	ErrGroupCap        = errors.New("blend group capacity exhausted")
	ErrFrameClosed     = errors.New("no open frame")
	ErrFrameOrder      = errors.New("frame number is not the next one")
	ErrFrameFrozen     = errors.New("frame order is frozen")
	ErrStaleFrame      = errors.New("stale frame generation")
	ErrSpanDisjoint    = errors.New("depth spans do not overlap")
	ErrMergeDepth      = errors.New("merge chain is at its depth ceiling")
	ErrAlreadyMerged   = errors.New("blend group already merged")
	ErrNoMerge         = errors.New("no merge recorded in this frame")
	ErrFragmentBudget  = errors.New("fragment budget exhausted")
	ErrBadBoard        = errors.New("malformed board payload")
)

// Frame states kept by the board.
const (
	FrameOpen   = "open"
	FrameFrozen = "frozen"
)

// Blend group states kept by the board.
const (
	GroupOpen   = "open"
	GroupMerged = "merged"
	GroupFrozen = "frozen"
)

// BlendLimits bounds one transparent blend group board. MaxDepth is the far
// depth ceiling of one group span, MaxGroupFragments the per-group fragment
// ceiling, MaxFragmentBudget the board-wide live fragment budget and
// MaxMergeDepth the longest merge chain a group may join.
type BlendLimits struct {
	MaxGroups          int
	MaxDepth           float64
	MaxGroupFragments  int
	MaxFragmentBudget  int
	MaxMergeDepth      int
	MaxComparePerMerge int
}

// GroupView is the externally visible state of one transparent blend group.
// Chain is the number of groups folded into this group, including itself.
type GroupView struct {
	GroupID   string
	Near      float64
	Far       float64
	Alpha     float64
	Fragments int
	Frame     uint64
	Chain     int
	State     string
}

// FrameView is the externally visible state of one transparent frame.
type FrameView struct {
	Frame     uint64
	State     string
	Groups    int
	Merged    int
	Fragments int
	Ordered   int
}

// MergeView is the outcome of folding one group into another or of undoing
// the most recent fold.
type MergeView struct {
	From    string
	Into    string
	Frame   uint64
	Near    float64
	Far     float64
	Alpha   float64
	Members int
	Chain   int
}

// OrderView is the resolved far-to-near drawing order of one frame.
type OrderView struct {
	Frame  uint64
	Order  []string
	Count  int
	Frozen bool
}

// BoardStats counts the activity of one blend group board. Fragments and
// FragmentBudget are the live fragment total and the committed budget.
type BoardStats struct {
	Groups         int
	Fragments      int
	FragmentBudget int
	AlphaSum       float64
	Submits        int64
	Merges         int64
	Unmerges       int64
	Resolves       int64
	Freezes        int64
	Rejected       int64
	Stale          int64
	Compared       int64
}

// blendGroup keeps one transparent group and the state that is not public.
type blendGroup struct {
	near       float64
	far        float64
	alpha      float64
	fragments  int
	members    int
	chain      int
	frame      uint64
	state      string
	mergedInto string
}

// mergeRecord remembers one fold so it can be undone or exported.
type mergeRecord struct {
	from        string
	into        string
	frame       uint64
	fromNear    float64
	fromFar     float64
	fromAlpha   float64
	fromMembers int
	fromChain   int

	intoNear      float64
	intoFar       float64
	intoAlpha     float64
	intoFragments int
	intoMembers   int
	intoChain     int
}

// BlendGroupBoard folds transparent groups whose depth spans overlap, resolves
// the far-to-near drawing order of a frame and freezes that order before the
// next frame opens.
type BlendGroupBoard struct {
	cfg BlendLimits

	mu          sync.Mutex
	frame       uint64
	frameState  string
	budget      int
	depthCeil   float64
	frozenOrder []string
	order       []string
	orderValid  bool
	orderPos    map[string]int
	submission  []string
	groups      map[string]*blendGroup
	merges      []mergeRecord
	liveFrags   int
	liveAlpha   float64
	stats       BoardStats
}

// NewBlendGroupBoard builds an empty board with the given bounds.
func NewBlendGroupBoard(cfg BlendLimits) *BlendGroupBoard {
	return &BlendGroupBoard{
		cfg:       cfg,
		budget:    cfg.MaxFragmentBudget,
		depthCeil: cfg.MaxDepth,
		groups:    make(map[string]*blendGroup),
		orderPos:  nil,
	}
}

func validLimits(cfg BlendLimits) bool {
	if cfg.MaxGroups <= 0 || cfg.MaxGroupFragments <= 0 ||
		cfg.MaxFragmentBudget <= 0 || cfg.MaxMergeDepth <= 0 ||
		cfg.MaxComparePerMerge <= 0 {
		return false
	}
	if math.IsNaN(cfg.MaxDepth) || math.IsInf(cfg.MaxDepth, 0) || cfg.MaxDepth <= 0 {
		return false
	}
	return true
}

func validSpan(near, far, maxDepth float64) bool {
	if math.IsNaN(near) || math.IsNaN(far) || math.IsInf(near, 0) || math.IsInf(far, 0) {
		return false
	}
	return near >= 0 && far > near && far <= maxDepth
}

func validAlpha(alpha float64) bool {
	return !math.IsNaN(alpha) && !math.IsInf(alpha, 0) && alpha > 0 && alpha <= 1
}

func combineAlpha(a, b float64) float64 {
	return a + b - a*b
}

func (b *BlendGroupBoard) viewLocked(id string, g *blendGroup) GroupView {
	return GroupView{
		GroupID:   id,
		Near:      g.near,
		Far:       g.far,
		Alpha:     g.alpha,
		Fragments: g.fragments,
		Frame:     g.frame,
		Chain:     g.chain,
		State:     g.state,
	}
}

func (b *BlendGroupBoard) frameViewLocked() FrameView {
	mv := FrameView{Frame: b.frame, State: b.frameState}
	mv.Groups = len(b.groups)
	mv.Merged = len(b.merges)
	mv.Fragments = b.liveFrags
	mv.Ordered = len(b.order)
	if b.frameState == FrameFrozen {
		mv.Ordered = len(b.frozenOrder)
	}
	return mv
}

func (b *BlendGroupBoard) statsLocked() BoardStats {
	s := b.stats
	s.Groups = len(b.groups)
	s.Fragments = b.liveFrags
	s.FragmentBudget = b.budget
	s.AlphaSum = b.liveAlpha
	return s
}

func (b *BlendGroupBoard) rejectLocked() {
	b.stats.Rejected++
}

func (b *BlendGroupBoard) staleLocked() {
	b.stats.Stale++
}

func (b *BlendGroupBoard) invalidateOrderLocked() {
	b.order = nil
	b.orderValid = false
	b.orderPos = nil
}

func (b *BlendGroupBoard) resetFrameLocked() {
	b.frozenOrder = nil
	b.order = nil
	b.orderValid = false
	b.orderPos = nil
	b.submission = nil
	b.groups = make(map[string]*blendGroup)
	b.merges = nil
	b.liveFrags = 0
	b.liveAlpha = 0
	b.depthCeil = b.cfg.MaxDepth
}

// ApplyLimits replaces the bounds without discarding the current frame.
func (b *BlendGroupBoard) ApplyLimits(cfg BlendLimits) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !validLimits(cfg) {
		b.rejectLocked()
		return ErrInvalidArgument
	}
	b.cfg = cfg
	b.budget = cfg.MaxFragmentBudget
	if cfg.MaxDepth > b.depthCeil {
		b.depthCeil = cfg.MaxDepth
	}
	return nil
}

// Limits returns the bounds the board was built with.
func (b *BlendGroupBoard) Limits() BlendLimits {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetFragmentBudget replaces the board-wide fragment budget. Lowering it
// below the live fragment total leaves the board over budget until groups are
// retired or the next frame opens.
func (b *BlendGroupBoard) SetFragmentBudget(budget int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if budget <= 0 {
		b.rejectLocked()
		return ErrInvalidArgument
	}
	if budget > b.cfg.MaxFragmentBudget {
		b.rejectLocked()
		return ErrFragmentBudget
	}
	b.budget = budget
	return nil
}

// FragmentUsage reports the live fragment total and the committed budget.
func (b *BlendGroupBoard) FragmentUsage() (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.liveFrags, b.budget
}

// OpenFrame starts the next transparent frame. Frame numbers must increase by
// one and the previous frame must have been frozen first.
func (b *BlendGroupBoard) OpenFrame(frame uint64) (FrameView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if frame != b.frame+1 {
		b.rejectLocked()
		return b.frameViewLocked(), ErrFrameOrder
	}
	if b.frameState == FrameOpen {
		b.rejectLocked()
		return b.frameViewLocked(), ErrFrameFrozen
	}
	b.resetFrameLocked()
	b.frame = frame
	b.frameState = FrameOpen
	return b.frameViewLocked(), nil
}

// FreezeFrame seals the resolved order of the current frame. No group may be
// submitted or adjusted against a frozen frame.
func (b *BlendGroupBoard) FreezeFrame() (FrameView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frameState == "" {
		b.rejectLocked()
		return b.frameViewLocked(), ErrFrameClosed
	}
	if b.frameState == FrameFrozen {
		b.rejectLocked()
		return b.frameViewLocked(), ErrFrameFrozen
	}
	if !b.orderValid {
		b.buildOrderLocked()
	}
	b.frameState = FrameFrozen
	for _, g := range b.groups {
		if g.state == GroupOpen {
			g.state = GroupFrozen
		}
	}
	b.frozenOrder = append([]string(nil), b.order...)
	b.stats.Freezes++
	return b.frameViewLocked(), nil
}

// FrameInfo reports the state of the current frame.
func (b *BlendGroupBoard) FrameInfo() FrameView {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.frameViewLocked()
}

// SubmitGroup adds one transparent group at the given near and far depth with
// its opacity and fragment count. The group belongs to the current frame.
func (b *BlendGroupBoard) SubmitGroup(id string, near, far, alpha float64, fragments int) (GroupView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frameState == "" {
		b.rejectLocked()
		return GroupView{}, ErrFrameClosed
	}
	if b.frameState == FrameFrozen {
		b.rejectLocked()
		return GroupView{}, ErrFrameFrozen
	}
	if id == "" || !validSpan(near, far, b.cfg.MaxDepth) || !validAlpha(alpha) ||
		fragments <= 0 || fragments > b.cfg.MaxGroupFragments {
		b.rejectLocked()
		return GroupView{}, ErrInvalidArgument
	}
	if _, ok := b.groups[id]; ok {
		b.rejectLocked()
		return GroupView{}, ErrGroupExists
	}
	if len(b.groups) >= b.cfg.MaxGroups {
		b.rejectLocked()
		return GroupView{}, ErrGroupCap
	}
	if b.liveFrags > b.budget || fragments > b.budget-b.liveFrags {
		b.rejectLocked()
		return GroupView{}, ErrFragmentBudget
	}

	g := &blendGroup{
		near:      near,
		far:       far,
		alpha:     alpha,
		fragments: fragments,
		members:   1,
		chain:     1,
		frame:     b.frame,
		state:     GroupOpen,
	}
	b.groups[id] = g
	b.submission = append(b.submission, id)
	b.liveFrags += fragments
	b.liveAlpha += alpha
	b.invalidateOrderLocked()
	b.stats.Submits++
	return b.viewLocked(id, g), nil
}

// RetireGroup removes one group and returns the fragments it released.
func (b *BlendGroupBoard) RetireGroup(id string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frameState == "" {
		b.rejectLocked()
		return 0, ErrFrameClosed
	}
	if b.frameState == FrameFrozen {
		b.rejectLocked()
		return 0, ErrFrameFrozen
	}
	g, ok := b.groups[id]
	if !ok {
		b.rejectLocked()
		return 0, ErrGroupMissing
	}
	if g.state == GroupMerged {
		b.rejectLocked()
		return 0, ErrAlreadyMerged
	}

	released := g.fragments
	b.liveFrags -= g.fragments
	b.liveAlpha -= g.alpha
	if g.chain == 1 {
		delete(b.groups, id)
		for i, sid := range b.submission {
			if sid == id {
				b.submission = append(b.submission[:i], b.submission[i+1:]...)
				break
			}
		}
	} else {
		remove := map[string]bool{id: true}
		for changed := true; changed; {
			changed = false
			for child, cg := range b.groups {
				if !remove[child] && remove[cg.mergedInto] {
					remove[child] = true
					changed = true
				}
			}
		}
		keptMerges := b.merges[:0]
		for _, rec := range b.merges {
			if !remove[rec.from] && !remove[rec.into] {
				keptMerges = append(keptMerges, rec)
			}
		}
		b.merges = keptMerges
		keptSubmission := b.submission[:0]
		for _, sid := range b.submission {
			if !remove[sid] {
				keptSubmission = append(keptSubmission, sid)
			}
		}
		b.submission = keptSubmission
		for sid := range remove {
			delete(b.groups, sid)
		}
	}
	b.invalidateOrderLocked()
	return released, nil
}

// GroupInfo reports the public view of one group.
func (b *BlendGroupBoard) GroupInfo(id string) (GroupView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	g, ok := b.groups[id]
	if !ok {
		return GroupView{}, false
	}
	return b.viewLocked(id, g), true
}

package task

import (
	"errors"
	"sync"
)

var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrTraceExists     = errors.New("trace already registered")
	ErrTraceNotFound   = errors.New("trace not found")
	ErrTraceCap        = errors.New("trace capacity exhausted")
	ErrSpanExists      = errors.New("span already attached")
	ErrSpanNotFound    = errors.New("span not found")
	ErrSpanEvicted     = errors.New("span already evicted")
	ErrSpanCap         = errors.New("span capacity exhausted")
	ErrSpanHasChildren = errors.New("span still has dependants")
	ErrParentMissing   = errors.New("parent span not found")
	ErrParentEvicted   = errors.New("parent span already evicted")
	ErrCrossTraceEdge  = errors.New("dependency edge crosses traces")
	ErrDependencyCycle = errors.New("dependency edge would close a cycle")
	ErrDepthCap        = errors.New("dependency depth exhausted")
	ErrPinBudget       = errors.New("root-cause pin budget exhausted")
	ErrWatermarkRange  = errors.New("trim watermark outside the ring")
	ErrBadGraphExport  = errors.New("malformed graph export")
)

const (
	SpanAttached = "attached"
	SpanPinned   = "pinned"
	SpanEvicted  = "evicted"
)

type GraphLimits struct {
	MaxTraces int
	MaxSpans  int
	MaxDepth  int
	RingSlots int
	PinBudget int
}

type TraceView struct {
	TraceID  string
	Service  string
	Spans    int
	Roots    int
	Pinned   int
	Evicted  int
	Sequence uint64
}

type SpanView struct {
	SpanID         string
	TraceID        string
	ParentID       string
	Operation      string
	DurationMicros int64
	Depth          int
	State          string
	RootCause      string
}

type TrimResult struct {
	Evicted   int
	Live      int
	Pinned    int
	Unpinned  int
	Watermark int
}

type GraphStats struct {
	Traces         int
	Spans          int
	Roots          int
	Pinned         int
	Evicted        int
	Attached       int64
	Rejected       int64
	CyclesRejected int64
	Trims          int64
	Evictions      int64
	PinMarks       int64
	Compares       int64
}

type TraceGraph struct {
	limits GraphLimits
	mu     sync.Mutex
	seq    uint64

	traces     map[string]*traceEntry
	spans      map[string]*spanEntry
	traceOrder []string

	attachHead *spanEntry
	attachTail *spanEntry

	marks map[string]string

	evicted      map[string]SpanView
	evictedOrder []string

	watermark int
	stats     GraphStats
}

type traceEntry struct {
	view       TraceView
	attachHead *spanEntry
	attachTail *spanEntry
}

type spanEntry struct {
	view    SpanView
	pinRefs int
	dead    bool

	attachPrev *spanEntry
	attachNext *spanEntry

	tracePrev *spanEntry
	traceNext *spanEntry

	siblingPrev *spanEntry
	siblingNext *spanEntry
	childHead   *spanEntry
	childTail   *spanEntry
}

func NewTraceGraph(limits GraphLimits) *TraceGraph {
	return &TraceGraph{
		limits:       limits,
		seq:          1,
		traces:       make(map[string]*traceEntry),
		spans:        make(map[string]*spanEntry),
		marks:        make(map[string]string),
		evicted:      make(map[string]SpanView),
		evictedOrder: make([]string, 0),
		watermark:    limits.RingSlots,
	}
}

func (g *TraceGraph) rejectLocked(err error) error {
	g.stats.Rejected++
	return err
}

func (g *TraceGraph) nextSequenceLocked() uint64 {
	sequence := g.seq
	g.seq++
	return sequence
}

func (g *TraceGraph) refreshPinStateLocked() {
	g.stats.Pinned = 0
	for _, trace := range g.traces {
		trace.view.Pinned = 0
	}
	for _, span := range g.spans {
		if span.pinRefs > 0 {
			span.view.State = SpanPinned
			g.stats.Pinned++
			if trace := g.traces[span.view.TraceID]; trace != nil {
				trace.view.Pinned++
			}
		} else {
			span.view.State = SpanAttached
		}
		if reason, marked := g.marks[span.view.SpanID]; marked {
			span.view.RootCause = reason
		} else {
			span.view.RootCause = ""
		}
	}
}

func (g *TraceGraph) appendAttachOrderLocked(span *spanEntry) {
	span.attachPrev = g.attachTail
	if g.attachTail != nil {
		g.attachTail.attachNext = span
	} else {
		g.attachHead = span
	}
	g.attachTail = span

	trace := g.traces[span.view.TraceID]
	span.tracePrev = trace.attachTail
	if trace.attachTail != nil {
		trace.attachTail.traceNext = span
	} else {
		trace.attachHead = span
	}
	trace.attachTail = span
}

func (g *TraceGraph) unlinkAttachOrderLocked(span *spanEntry) {
	if span.attachPrev != nil {
		span.attachPrev.attachNext = span.attachNext
	} else {
		g.attachHead = span.attachNext
	}
	if span.attachNext != nil {
		span.attachNext.attachPrev = span.attachPrev
	} else {
		g.attachTail = span.attachPrev
	}

	trace := g.traces[span.view.TraceID]
	if trace != nil {
		if span.tracePrev != nil {
			span.tracePrev.traceNext = span.traceNext
		} else {
			trace.attachHead = span.traceNext
		}
		if span.traceNext != nil {
			span.traceNext.tracePrev = span.tracePrev
		} else {
			trace.attachTail = span.tracePrev
		}
	}
}

func appendChildLinkLocked(parent, child *spanEntry) {
	child.siblingPrev = parent.childTail
	child.siblingNext = nil
	if parent.childTail != nil {
		parent.childTail.siblingNext = child
	} else {
		parent.childHead = child
	}
	parent.childTail = child
}

func (g *TraceGraph) unlinkChildLinkLocked(span *spanEntry) {
	parentID := span.view.ParentID
	if parentID == "" {
		return
	}
	parent := g.spans[parentID]
	if parent == nil {
		return
	}
	if span.siblingPrev != nil {
		span.siblingPrev.siblingNext = span.siblingNext
	} else {
		parent.childHead = span.siblingNext
	}
	if span.siblingNext != nil {
		span.siblingNext.siblingPrev = span.siblingPrev
	} else {
		parent.childTail = span.siblingPrev
	}
}

func (g *TraceGraph) parentChainIDsLocked(spanID string) []string {
	chain := make([]string, 0, 8)
	for spanID != "" {
		span := g.spans[spanID]
		if span == nil {
			break
		}
		chain = append(chain, spanID)
		spanID = span.view.ParentID
	}
	return chain
}

func (g *TraceGraph) subtreeIDsLocked(rootID string) []string {
	root := g.spans[rootID]
	if root == nil {
		return nil
	}
	ids := make([]string, 0)
	queue := []*spanEntry{root}
	for len(queue) > 0 {
		span := queue[0]
		queue = queue[1:]
		ids = append(ids, span.view.SpanID)
		for child := span.childHead; child != nil; child = child.siblingNext {
			queue = append(queue, child)
		}
	}
	return ids
}

func (g *TraceGraph) ApplyLimits(limits GraphLimits) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validGraphLimits(limits) {
		return g.rejectLocked(ErrInvalidArgument)
	}
	g.limits = limits
	g.watermark = limits.RingSlots
	return nil
}

func (g *TraceGraph) Limits() GraphLimits {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.limits
}

func (g *TraceGraph) RegisterTrace(traceID, service string) (TraceView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if traceID == "" || service == "" {
		return TraceView{}, g.rejectLocked(ErrInvalidArgument)
	}
	if _, exists := g.traces[traceID]; exists {
		return TraceView{}, g.rejectLocked(ErrTraceExists)
	}
	if g.limits.MaxTraces > 0 && len(g.traces) >= g.limits.MaxTraces {
		return TraceView{}, g.rejectLocked(ErrTraceCap)
	}
	view := TraceView{TraceID: traceID, Service: service, Sequence: g.nextSequenceLocked()}
	g.traces[traceID] = &traceEntry{view: view}
	g.traceOrder = append(g.traceOrder, traceID)
	g.stats.Traces++
	return view, nil
}

func (g *TraceGraph) DropTrace(traceID string) (TraceView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	trace, exists := g.traces[traceID]
	if !exists {
		return TraceView{}, g.rejectLocked(ErrTraceNotFound)
	}
	droppedView := trace.view

	spanIDs := make([]string, 0, trace.view.Spans)
	for span := trace.attachHead; span != nil; span = span.traceNext {
		spanIDs = append(spanIDs, span.view.SpanID)
	}
	for _, id := range spanIDs {
		span := g.spans[id]
		if span == nil {
			continue
		}
		delete(g.marks, id)
		g.unlinkAttachOrderLocked(span)
		delete(g.spans, id)
		g.stats.Spans--
		if span.view.ParentID == "" {
			g.stats.Roots--
			trace.view.Roots--
		}
		if span.pinRefs > 0 {
			g.stats.Pinned--
			trace.view.Pinned--
		}
	}

	// The eviction ledger belongs to the same trace account: purge its
	// historical records as well, so an export can never name a vanished
	// trace and a dropped span id can be reused only after re-registration.
	keptEvictedOrder := make([]string, 0, len(g.evictedOrder))
	for _, evictedID := range g.evictedOrder {
		record, ok := g.evicted[evictedID]
		if ok && record.TraceID == traceID {
			delete(g.evicted, evictedID)
			g.stats.Evicted--
			continue
		}
		keptEvictedOrder = append(keptEvictedOrder, evictedID)
	}
	g.evictedOrder = keptEvictedOrder

	delete(g.traces, traceID)
	for index, id := range g.traceOrder {
		if id == traceID {
			g.traceOrder = append(g.traceOrder[:index], g.traceOrder[index+1:]...)
			break
		}
	}
	g.stats.Traces--
	return droppedView, nil
}

func (g *TraceGraph) TraceInfo(traceID string) (TraceView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	trace, ok := g.traces[traceID]
	if !ok {
		return TraceView{}, false
	}
	return trace.view, true
}

func (g *TraceGraph) TraceIDs() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.traceOrder...)
}

func (g *TraceGraph) Attach(spanID, traceID, parentID, operation string, durationMicros int64) (SpanView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if spanID == "" || traceID == "" || operation == "" || durationMicros < 0 {
		return SpanView{}, g.rejectLocked(ErrInvalidArgument)
	}
	if _, exists := g.spans[spanID]; exists {
		return SpanView{}, g.rejectLocked(ErrSpanExists)
	}
	if _, evicted := g.evicted[spanID]; evicted {
		return SpanView{}, g.rejectLocked(ErrSpanEvicted)
	}
	trace, exists := g.traces[traceID]
	if !exists {
		return SpanView{}, g.rejectLocked(ErrTraceNotFound)
	}
	if g.limits.MaxSpans > 0 && len(g.spans) >= g.limits.MaxSpans {
		return SpanView{}, g.rejectLocked(ErrSpanCap)
	}

	var parent *spanEntry
	depth := 0
	if parentID != "" {
		parent, exists = g.spans[parentID]
		if !exists {
			if _, wasEvicted := g.evicted[parentID]; wasEvicted {
				return SpanView{}, g.rejectLocked(ErrParentEvicted)
			}
			return SpanView{}, g.rejectLocked(ErrParentMissing)
		}
		if parent.view.TraceID != traceID {
			return SpanView{}, g.rejectLocked(ErrCrossTraceEdge)
		}
		depth = parent.view.Depth + 1
		if depth > g.limits.MaxDepth {
			return SpanView{}, g.rejectLocked(ErrDepthCap)
		}
		g.stats.Compares++
	}

	span := &spanEntry{view: SpanView{
		SpanID:         spanID,
		TraceID:        trace.view.TraceID,
		ParentID:       "",
		Operation:      operation,
		DurationMicros: durationMicros,
		Depth:          depth,
		State:          SpanAttached,
	}}
	if parent != nil {
		span.view.ParentID = parent.view.SpanID
	}
	g.spans[spanID] = span
	g.appendAttachOrderLocked(span)
	if parent != nil {
		appendChildLinkLocked(parent, span)
	}

	trace.view.Spans++
	g.stats.Spans++
	g.stats.Attached++
	if parent == nil {
		trace.view.Roots++
		g.stats.Roots++
	}
	g.seq++
	return span.view, nil
}

func (g *TraceGraph) Reparent(spanID, newParentID string) (SpanView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	span, exists := g.spans[spanID]
	if !exists {
		if _, evicted := g.evicted[spanID]; evicted {
			return SpanView{}, g.rejectLocked(ErrSpanEvicted)
		}
		return SpanView{}, g.rejectLocked(ErrSpanNotFound)
	}
	if newParentID == spanID {
		g.stats.CyclesRejected++
		return SpanView{}, g.rejectLocked(ErrDependencyCycle)
	}

	var newParent *spanEntry
	if newParentID != "" {
		newParent, exists = g.spans[newParentID]
		if !exists {
			if _, evicted := g.evicted[newParentID]; evicted {
				return SpanView{}, g.rejectLocked(ErrParentEvicted)
			}
			return SpanView{}, g.rejectLocked(ErrParentMissing)
		}
		if newParent.view.TraceID != span.view.TraceID {
			return SpanView{}, g.rejectLocked(ErrCrossTraceEdge)
		}

		cursorID := newParentID
		compared := int64(0)
		for cursorID != "" {
			cursor := g.spans[cursorID]
			if cursor == nil {
				return SpanView{}, g.rejectLocked(ErrParentMissing)
			}
			if cursorID == spanID {
				g.stats.CyclesRejected++
				g.stats.Compares += compared
				return SpanView{}, g.rejectLocked(ErrDependencyCycle)
			}
			cursorID = cursor.view.ParentID
			compared++
		}
		g.stats.Compares += compared
	}

	movedIDs := g.subtreeIDsLocked(spanID)
	oldDepth := span.view.Depth
	newDepth := 0
	if newParent != nil {
		newDepth = newParent.view.Depth + 1
	}
	depthDelta := newDepth - oldDepth
	for _, id := range movedIDs {
		if g.spans[id].view.Depth+depthDelta > g.limits.MaxDepth {
			return SpanView{}, g.rejectLocked(ErrDepthCap)
		}
	}

	movedSet := make(map[string]struct{}, len(movedIDs))
	for _, id := range movedIDs {
		movedSet[id] = struct{}{}
	}

	type pinDelta struct{ oldPrefix, newPrefix []string }
	deltas := make([]pinDelta, 0)
	for markID := range g.marks {
		if _, affected := movedSet[markID]; !affected {
			continue
		}
		oldPrefix := g.parentChainIDsLocked(span.view.ParentID)
		newPrefix := g.parentChainIDsLocked(newParentID)
		for _, id := range oldPrefix {
			g.spans[id].pinRefs--
		}
		for _, id := range newPrefix {
			g.spans[id].pinRefs++
		}
		deltas = append(deltas, pinDelta{oldPrefix: oldPrefix, newPrefix: newPrefix})
	}

	pinnedAfterMove := 0
	for _, candidate := range g.spans {
		if candidate.pinRefs > 0 {
			pinnedAfterMove++
		}
	}
	if pinnedAfterMove > g.limits.PinBudget {
		for _, delta := range deltas {
			for _, id := range delta.newPrefix {
				g.spans[id].pinRefs--
			}
			for _, id := range delta.oldPrefix {
				g.spans[id].pinRefs++
			}
		}
		return SpanView{}, g.rejectLocked(ErrPinBudget)
	}

	oldParentID := span.view.ParentID
	g.unlinkChildLinkLocked(span)
	if newParent != nil {
		span.view.ParentID = newParent.view.SpanID
	} else {
		span.view.ParentID = ""
	}
	if newParent != nil {
		appendChildLinkLocked(newParent, span)
	}
	for _, id := range movedIDs {
		g.spans[id].view.Depth += depthDelta
	}

	trace := g.traces[span.view.TraceID]
	if oldParentID == "" && newParentID != "" {
		g.stats.Roots--
		trace.view.Roots--
	} else if oldParentID != "" && newParentID == "" {
		g.stats.Roots++
		trace.view.Roots++
	}

	g.refreshPinStateLocked()
	return span.view, nil
}

func (g *TraceGraph) RemoveSpan(spanID string) (SpanView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	span, exists := g.spans[spanID]
	if !exists {
		if _, evicted := g.evicted[spanID]; evicted {
			return SpanView{}, g.rejectLocked(ErrSpanEvicted)
		}
		return SpanView{}, g.rejectLocked(ErrSpanNotFound)
	}
	if span.childHead != nil {
		return SpanView{}, g.rejectLocked(ErrSpanHasChildren)
	}

	removed := span.view
	if _, marked := g.marks[spanID]; marked {
		g.clearMarkLocked(spanID)
	}

	g.unlinkChildLinkLocked(span)
	g.unlinkAttachOrderLocked(span)
	trace := g.traces[span.view.TraceID]
	trace.view.Spans--
	g.stats.Spans--
	if span.view.ParentID == "" {
		trace.view.Roots--
		g.stats.Roots--
	}
	delete(g.spans, spanID)
	return removed, nil
}

func (g *TraceGraph) MarkRootCause(spanID, reason string) (SpanView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if reason == "" {
		return SpanView{}, g.rejectLocked(ErrInvalidArgument)
	}
	_, exists := g.spans[spanID]
	if !exists {
		if _, evicted := g.evicted[spanID]; evicted {
			return SpanView{}, g.rejectLocked(ErrSpanEvicted)
		}
		return SpanView{}, g.rejectLocked(ErrSpanNotFound)
	}

	if _, alreadyMarked := g.marks[spanID]; alreadyMarked {
		g.marks[spanID] = reason
		g.stats.PinMarks++
		g.refreshPinStateLocked()
		return g.spans[spanID].view, nil
	}

	chain := g.parentChainIDsLocked(spanID)
	newPinned := 0
	for _, id := range chain {
		if g.spans[id].pinRefs == 0 {
			newPinned++
		}
	}
	if g.stats.Pinned+newPinned > g.limits.PinBudget {
		return SpanView{}, g.rejectLocked(ErrPinBudget)
	}

	for _, id := range chain {
		g.spans[id].pinRefs++
	}
	g.marks[spanID] = reason
	g.stats.PinMarks++
	g.refreshPinStateLocked()
	return g.spans[spanID].view, nil
}

func (g *TraceGraph) ClearRootCause(spanID string) (SpanView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	span, exists := g.spans[spanID]
	if !exists {
		if _, evicted := g.evicted[spanID]; evicted {
			return SpanView{}, g.rejectLocked(ErrSpanEvicted)
		}
		return SpanView{}, g.rejectLocked(ErrSpanNotFound)
	}
	if _, marked := g.marks[spanID]; !marked {
		return SpanView{}, g.rejectLocked(ErrInvalidArgument)
	}
	g.clearMarkLocked(spanID)
	return span.view, nil
}

func (g *TraceGraph) clearMarkLocked(markID string) {
	chain := g.parentChainIDsLocked(markID)
	for _, id := range chain {
		if span := g.spans[id]; span != nil && span.pinRefs > 0 {
			span.pinRefs--
		}
	}
	delete(g.marks, markID)
	g.refreshPinStateLocked()
}

func (g *TraceGraph) Span(spanID string) (SpanView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	span, ok := g.spans[spanID]
	if !ok {
		return SpanView{}, false
	}
	return span.view, true
}

func (g *TraceGraph) ParentOf(spanID string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	span, ok := g.spans[spanID]
	if !ok {
		return ""
	}
	return span.view.ParentID
}

func (g *TraceGraph) ChildrenOf(spanID string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	span, ok := g.spans[spanID]
	if !ok {
		return nil
	}
	children := make([]string, 0)
	for child := span.childHead; child != nil; child = child.siblingNext {
		children = append(children, child.view.SpanID)
	}
	return children
}

func (g *TraceGraph) DepthOf(spanID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	span, ok := g.spans[spanID]
	if !ok {
		return 0
	}
	return span.view.Depth
}

func (g *TraceGraph) CausalChain(spanID string) ([]SpanView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.spans[spanID]; !exists {
		if _, evicted := g.evicted[spanID]; evicted {
			return nil, ErrSpanEvicted
		}
		return nil, ErrSpanNotFound
	}
	up := g.parentChainIDsLocked(spanID)
	chain := make([]SpanView, 0, len(up))
	for index := len(up) - 1; index >= 0; index-- {
		span := g.spans[up[index]]
		if span == nil {
			return nil, ErrSpanEvicted
		}
		chain = append(chain, span.view)
	}
	return chain, nil
}

func (g *TraceGraph) TraceSpans(traceID string) []SpanView {
	g.mu.Lock()
	defer g.mu.Unlock()
	trace, ok := g.traces[traceID]
	if !ok {
		return nil
	}
	spans := make([]SpanView, 0, trace.view.Spans)
	for span := trace.attachHead; span != nil; span = span.traceNext {
		spans = append(spans, span.view)
	}
	return spans
}

func (g *TraceGraph) PinnedSpans() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	pinned := make([]string, 0, g.stats.Pinned)
	for span := g.attachHead; span != nil; span = span.attachNext {
		if span.pinRefs > 0 {
			pinned = append(pinned, span.view.SpanID)
		}
	}
	return pinned
}

func (g *TraceGraph) EvictedSpans() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.evictedOrder...)
}

func (g *TraceGraph) LiveCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.spans)
}

func (g *TraceGraph) EvictedCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.evicted)
}

func (g *TraceGraph) Stats() GraphStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

func validGraphLimits(limits GraphLimits) bool {
	return limits.MaxTraces > 0 &&
		limits.MaxSpans > 0 &&
		limits.MaxDepth > 0 &&
		limits.RingSlots > 0 &&
		limits.PinBudget > 0
}

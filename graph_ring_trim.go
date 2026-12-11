package task

import (
	"bytes"
	"encoding/json"
	"io"
)

// Trim evicts the oldest unpinned spans until the unpinned population fits the
// watermark. Pinned spans and the ancestor chains that root-cause marks depend
// on stay attached.
func (g *TraceGraph) Trim() (TrimResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.stats.Trims++
	result := TrimResult{
		Watermark: g.watermark,
		Live:      g.stats.Spans,
		Pinned:    g.stats.Pinned,
		Unpinned:  g.stats.Spans - g.stats.Pinned,
	}
	if result.Unpinned <= g.watermark {
		return result, nil
	}

	cursor := g.attachHead
	evictedTotal := 0
	for result.Unpinned > g.watermark && cursor != nil {
		if cursor.dead {
			cursor = cursor.attachNext
			continue
		}
		candidate := cursor
		nextAttachment := candidate.attachNext

		if candidate.pinRefs > 0 {
			cursor = nextAttachment
			continue
		}

		victimIDs := g.subtreeIDsLocked(candidate.view.SpanID)
		victims := make([]*spanEntry, 0, len(victimIDs))
		for _, id := range victimIDs {
			victims = append(victims, g.spans[id])
		}
		for _, victim := range victims {
			victim.dead = true
			g.unlinkAttachOrderLocked(victim)
			g.unlinkChildLinkLocked(victim)
		}
		for _, victim := range victims {
			g.finalizeTrimEvictionLocked(victim)
		}

		evictedTotal += len(victims)
		result.Unpinned -= len(victims)
		cursor = nextAttachment
	}

	result.Evicted = evictedTotal
	result.Live = g.stats.Spans
	result.Pinned = g.stats.Pinned
	result.Unpinned = g.stats.Spans - g.stats.Pinned
	result.Watermark = g.watermark
	return result, nil
}

func (g *TraceGraph) finalizeTrimEvictionLocked(span *spanEntry) {
	id := span.view.SpanID
	view := span.view
	view.State = SpanEvicted
	view.RootCause = ""

	g.evicted[id] = view
	g.evictedOrder = append(g.evictedOrder, id)
	delete(g.spans, id)

	g.stats.Spans--
	g.stats.Evicted++
	g.stats.Evictions++
	if view.ParentID == "" {
		g.stats.Roots--
	}
	if trace := g.traces[view.TraceID]; trace != nil {
		trace.view.Spans--
		trace.view.Evicted++
		if view.ParentID == "" {
			trace.view.Roots--
		}
	}
}

// SetWatermark moves the trim watermark to the given number of unpinned spans.
func (g *TraceGraph) SetWatermark(slots int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if slots < 0 || slots > g.limits.RingSlots {
		return g.rejectLocked(ErrWatermarkRange)
	}
	g.watermark = slots
	return nil
}

// Watermark reports the current trim watermark.
func (g *TraceGraph) Watermark() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.watermark
}

// ExportGraph seals spans, dependency edges, root-cause marks, the watermark and
// the counters into an opaque byte string. The encoding is not part of the API
// contract.
func (g *TraceGraph) ExportGraph() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	exp := graphExport{
		Limits:    g.limits,
		Seq:       g.seq,
		Watermark: g.watermark,
		Traces:    make([]TraceView, 0, len(g.traceOrder)),
		Spans:     make([]SpanView, 0, len(g.spans)),
		Pins:      make(map[string]int, len(g.spans)),
		Evicted:   make([]SpanView, 0, len(g.evictedOrder)),
		Stats:     g.stats,
	}
	for _, traceID := range g.traceOrder {
		exp.Traces = append(exp.Traces, g.traces[traceID].view)
	}
	for span := g.attachHead; span != nil; span = span.attachNext {
		exp.Spans = append(exp.Spans, span.view)
		if span.pinRefs > 0 {
			exp.Pins[span.view.SpanID] = span.pinRefs
		}
	}
	for _, evictedID := range g.evictedOrder {
		exp.Evicted = append(exp.Evicted, g.evicted[evictedID])
	}
	return marshalGraphExport(exp)
}

// ImportGraph replaces the whole graph state with an export after validating the
// complete payload. A malformed payload leaves the graph untouched.
func (g *TraceGraph) ImportGraph(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var exp graphExport
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&exp); err != nil {
		return ErrBadGraphExport
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadGraphExport
	}
	if err := validateGraphExport(exp); err != nil {
		return err
	}
	restored := buildGraphFromExport(exp)

	g.limits = restored.limits
	g.seq = restored.seq
	g.watermark = restored.watermark
	g.stats = restored.stats
	g.traces = restored.traces
	g.spans = restored.spans
	g.traceOrder = restored.traceOrder
	g.attachHead = restored.attachHead
	g.attachTail = restored.attachTail
	g.marks = restored.marks
	g.evicted = restored.evicted
	g.evictedOrder = restored.evictedOrder
	return nil
}

// graphExport is the internal form sealed inside the opaque export envelope.
// It carries the watermark, pin references and eviction ledger so a resumed
// graph keeps the same accounting point.
type graphExport struct {
	Limits    GraphLimits
	Seq       uint64
	Watermark int
	Traces    []TraceView
	Spans     []SpanView
	Pins      map[string]int
	Evicted   []SpanView
	Stats     GraphStats
}

// marshalGraphExport encodes the payload that ExportGraph seals into its opaque
// envelope.
func marshalGraphExport(exp graphExport) ([]byte, error) {
	return json.Marshal(exp)
}

func validateGraphExport(exp graphExport) error {
	if !validGraphLimits(exp.Limits) || exp.Seq == 0 {
		return ErrBadGraphExport
	}
	if exp.Watermark < 0 || exp.Watermark > exp.Limits.RingSlots {
		return ErrBadGraphExport
	}
	if exp.Stats.Traces < 0 || exp.Stats.Spans < 0 || exp.Stats.Roots < 0 ||
		exp.Stats.Pinned < 0 || exp.Stats.Evicted < 0 ||
		exp.Stats.Attached < 0 || exp.Stats.Rejected < 0 ||
		exp.Stats.CyclesRejected < 0 || exp.Stats.Trims < 0 ||
		exp.Stats.Evictions < 0 || exp.Stats.PinMarks < 0 || exp.Stats.Compares < 0 {
		return ErrBadGraphExport
	}

	traces := make(map[string]TraceView, len(exp.Traces))
	for _, trace := range exp.Traces {
		if trace.TraceID == "" || trace.Service == "" {
			return ErrBadGraphExport
		}
		if _, duplicate := traces[trace.TraceID]; duplicate {
			return ErrBadGraphExport
		}
		if trace.Spans < 0 || trace.Roots < 0 || trace.Pinned < 0 || trace.Evicted < 0 {
			return ErrBadGraphExport
		}
		traces[trace.TraceID] = trace
	}

	live := make(map[string]SpanView, len(exp.Spans))
	for _, span := range exp.Spans {
		if span.SpanID == "" || span.TraceID == "" || span.Operation == "" {
			return ErrBadGraphExport
		}
		if span.Depth < 0 || span.DurationMicros < 0 {
			return ErrBadGraphExport
		}
		if span.State != SpanAttached && span.State != SpanPinned {
			return ErrBadGraphExport
		}
		if _, ok := traces[span.TraceID]; !ok {
			return ErrBadGraphExport
		}
		if _, duplicate := live[span.SpanID]; duplicate {
			return ErrBadGraphExport
		}
		live[span.SpanID] = span
	}

	evicted := make(map[string]SpanView, len(exp.Evicted))
	for _, span := range exp.Evicted {
		if span.SpanID == "" || span.TraceID == "" || span.Operation == "" {
			return ErrBadGraphExport
		}
		if span.Depth < 0 || span.DurationMicros < 0 || span.State != SpanEvicted {
			return ErrBadGraphExport
		}
		if _, ok := traces[span.TraceID]; !ok {
			return ErrBadGraphExport
		}
		if _, duplicate := evicted[span.SpanID]; duplicate {
			return ErrBadGraphExport
		}
		if _, isLive := live[span.SpanID]; isLive {
			return ErrBadGraphExport
		}
		evicted[span.SpanID] = span
	}

	depthCache := make(map[string]int, len(live))
	var resolveDepth func(string, map[string]bool) (int, bool)
	resolveDepth = func(id string, visiting map[string]bool) (int, bool) {
		if depth, ok := depthCache[id]; ok {
			return depth, true
		}
		if visiting[id] {
			return 0, false
		}
		visiting[id] = true
		span := live[id]
		if span.ParentID == "" {
			depthCache[id] = 0
			return 0, true
		}
		parent, ok := live[span.ParentID]
		if !ok || parent.TraceID != span.TraceID {
			return 0, false
		}
		parentDepth, ok := resolveDepth(span.ParentID, visiting)
		if !ok {
			return 0, false
		}
		depth := parentDepth + 1
		if depth > exp.Limits.MaxDepth {
			return 0, false
		}
		depthCache[id] = depth
		return depth, true
	}
	for id, span := range live {
		depth, ok := resolveDepth(id, make(map[string]bool))
		if !ok || depth != span.Depth {
			return ErrBadGraphExport
		}
	}

	for _, span := range evicted {
		if span.ParentID == "" {
			continue
		}
		if parent, ok := live[span.ParentID]; ok {
			if parent.TraceID != span.TraceID {
				return ErrBadGraphExport
			}
			continue
		}
		parent, ok := evicted[span.ParentID]
		if ok && parent.TraceID != span.TraceID {
			return ErrBadGraphExport
		}
		// A trimmed child retains its historical parent ID. That parent may
		// later have been explicitly removed after all of its children left.
	}

	pinRefs := make(map[string]int, len(exp.Pins))
	for id, refs := range exp.Pins {
		span, ok := live[id]
		if !ok || refs <= 0 || span.State != SpanPinned {
			return ErrBadGraphExport
		}
		pinRefs[id] = refs
	}
	for id, span := range live {
		_, pinned := pinRefs[id]
		if pinned && span.State != SpanPinned || !pinned && span.State != SpanAttached {
			return ErrBadGraphExport
		}
	}
	if len(pinRefs) > exp.Limits.PinBudget {
		return ErrBadGraphExport
	}

	expectedRefs := make(map[string]int)
	for markID, span := range live {
		if span.RootCause == "" {
			continue
		}
		current := markID
		seen := make(map[string]bool)
		for current != "" {
			node, ok := live[current]
			if !ok || seen[current] {
				return ErrBadGraphExport
			}
			seen[current] = true
			expectedRefs[current]++
			current = node.ParentID
		}
	}
	if len(expectedRefs) != len(pinRefs) {
		return ErrBadGraphExport
	}
	for id, refs := range expectedRefs {
		if pinRefs[id] != refs {
			return ErrBadGraphExport
		}
	}
	for id := range pinRefs {
		if _, ok := expectedRefs[id]; !ok {
			return ErrBadGraphExport
		}
	}

	liveByTrace := make(map[string]int)
	rootsByTrace := make(map[string]int)
	pinnedByTrace := make(map[string]int)
	evictedByTrace := make(map[string]int)
	totalRoots := 0
	for id, span := range live {
		liveByTrace[span.TraceID]++
		if span.ParentID == "" {
			rootsByTrace[span.TraceID]++
			totalRoots++
		}
		if pinRefs[id] > 0 {
			pinnedByTrace[span.TraceID]++
		}
	}
	for _, span := range evicted {
		evictedByTrace[span.TraceID]++
	}
	for traceID, trace := range traces {
		if trace.Spans != liveByTrace[traceID] ||
			trace.Roots != rootsByTrace[traceID] ||
			trace.Pinned != pinnedByTrace[traceID] ||
			trace.Evicted != evictedByTrace[traceID] {
			return ErrBadGraphExport
		}
	}

	if exp.Stats.Traces != len(traces) ||
		exp.Stats.Spans != len(live) ||
		exp.Stats.Roots != totalRoots ||
		exp.Stats.Pinned != len(pinRefs) ||
		exp.Stats.Evicted != len(evicted) ||
		exp.Stats.Attached < int64(len(live)) ||
		exp.Stats.Evictions < int64(len(evicted)) {
		return ErrBadGraphExport
	}
	return nil
}

func buildGraphFromExport(exp graphExport) *TraceGraph {
	restored := &TraceGraph{
		limits:       exp.Limits,
		seq:          exp.Seq,
		watermark:    exp.Watermark,
		stats:        exp.Stats,
		traces:       make(map[string]*traceEntry, len(exp.Traces)),
		spans:        make(map[string]*spanEntry, len(exp.Spans)),
		traceOrder:   make([]string, 0, len(exp.Traces)),
		marks:        make(map[string]string),
		evicted:      make(map[string]SpanView, len(exp.Evicted)),
		evictedOrder: make([]string, 0, len(exp.Evicted)),
	}
	for _, trace := range exp.Traces {
		traceView := trace
		restored.traces[trace.TraceID] = &traceEntry{view: traceView}
		restored.traceOrder = append(restored.traceOrder, trace.TraceID)
	}
	for _, span := range exp.Spans {
		restored.spans[span.SpanID] = &spanEntry{
			view:    span,
			pinRefs: exp.Pins[span.SpanID],
		}
	}
	for _, spanView := range exp.Spans {
		span := restored.spans[spanView.SpanID]
		trace := restored.traces[spanView.TraceID]

		span.attachPrev = restored.attachTail
		if restored.attachTail != nil {
			restored.attachTail.attachNext = span
		} else {
			restored.attachHead = span
		}
		restored.attachTail = span

		span.tracePrev = trace.attachTail
		if trace.attachTail != nil {
			trace.attachTail.traceNext = span
		} else {
			trace.attachHead = span
		}
		trace.attachTail = span
	}
	for _, spanView := range exp.Spans {
		if spanView.ParentID == "" {
			continue
		}
		parent := restored.spans[spanView.ParentID]
		span := restored.spans[spanView.SpanID]
		span.siblingPrev = parent.childTail
		if parent.childTail != nil {
			parent.childTail.siblingNext = span
		} else {
			parent.childHead = span
		}
		parent.childTail = span
	}
	for _, spanView := range exp.Spans {
		if spanView.RootCause != "" {
			restored.marks[spanView.SpanID] = spanView.RootCause
		}
	}
	for _, spanView := range exp.Evicted {
		restored.evicted[spanView.SpanID] = spanView
		restored.evictedOrder = append(restored.evictedOrder, spanView.SpanID)
	}
	return restored
}

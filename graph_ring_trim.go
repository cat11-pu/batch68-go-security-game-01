package task

import "encoding/json"

// Trim evicts the oldest unpinned spans until the unpinned population fits the
// watermark. Pinned spans and the ancestor chains that root-cause marks depend
// on stay attached.
func (g *TraceGraph) Trim() (TrimResult, error) {
	return TrimResult{}, errNotImplemented
}

// SetWatermark moves the trim watermark to the given number of unpinned spans.
func (g *TraceGraph) SetWatermark(slots int) error {
	return errNotImplemented
}

// Watermark reports the current trim watermark.
func (g *TraceGraph) Watermark() int {
	return 0
}

// ExportGraph seals spans, dependency edges, root-cause marks, the watermark and
// the counters into an opaque byte string. The encoding is not part of the API
// contract.
func (g *TraceGraph) ExportGraph() ([]byte, error) {
	return nil, errNotImplemented
}

// ImportGraph replaces the whole graph state with an export after validating the
// complete payload. A malformed payload leaves the graph untouched.
func (g *TraceGraph) ImportGraph(data []byte) error {
	return errNotImplemented
}

// graphExport is the internal form sealed inside the opaque export envelope. It
// carries the watermark, pin references and eviction ledger so a resumed graph
// keeps the same accounting point.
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

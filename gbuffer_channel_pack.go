package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported by the layout plane ledger.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrPassExists      = errors.New("render pass already open")
	ErrPassMissing     = errors.New("render pass not open")
	ErrPassState       = errors.New("render pass stage does not allow the action")
	ErrPlaneExists     = errors.New("plane already staged")
	ErrPlaneMissing    = errors.New("plane not staged")
	ErrPlaneBits       = errors.New("plane bit width outside the limit")
	ErrLayoutEmpty     = errors.New("layout has no staged plane")
	ErrLayoutPinned    = errors.New("layout is pinned by a reader")
	ErrPinBalance      = errors.New("layout pin count already zero")
	ErrPassCap         = errors.New("render pass capacity exhausted")
	ErrPlaneCap        = errors.New("plane capacity exhausted")
	ErrPinCap          = errors.New("layout pin capacity exhausted")
	ErrBadLedger       = errors.New("malformed layout ledger")
)

// Stages kept by the layout plane ledger.
const (
	PassDrafting = "drafting"
	PassActive   = "active"
	PassPinned   = "pinned"
)

// LayoutLimits bounds one layout plane ledger. MaxComparePerCommit caps the
// plane records one layout commit may inspect.
type LayoutLimits struct {
	MaxPasses           int
	MaxPlanes           int
	MaxPins             int
	MaxBitsPerPlane     int
	MaxComparePerCommit int
}

// PassView is the externally visible state of one render pass. PlaneLimit is
// the number of planes the pass declared when it was opened.
type PassView struct {
	PassID           string
	Stage            string
	LayoutGeneration uint64
	PlaneLimit       int
	DraftPlanes      int
	ActivePlanes     int
	TotalBits        int
	Pins             int
}

// PlaneView is one staged or active plane. Offset is measured from the first
// byte of the pass layout and OffsetKey is the plane's position.
type PlaneView struct {
	PassID   string
	Plane    string
	Position int
	Bits     int
	Offset   int
	Staged   bool
}

// planeRecord is the compact ledger-side plane. Position is implied by the
// slice index and the pass identifier is implied by the owning pass, keeping
// the resident footprint small when tens of thousands of passes are live.
type planeRecord struct {
	name   string
	bits   int
	offset int
}

// view expands one compact record into the public plane view.
func (p planeRecord) view(passID string, position int, staged bool) PlaneView {
	return PlaneView{
		PassID:   passID,
		Plane:    p.name,
		Position: position,
		Bits:     p.bits,
		Offset:   p.offset,
		Staged:   staged,
	}
}

// planeRecords converts validated public views into compact ledger records.
func planeRecords(views []PlaneView) []planeRecord {
	if len(views) == 0 {
		return nil
	}
	out := make([]planeRecord, len(views))
	for i := range views {
		out[i] = planeRecord{name: views[i].Plane, bits: views[i].Bits, offset: views[i].Offset}
	}
	return out
}

// planeViews expands a compact ledger slice into public views.
func planeViews(passID string, records []planeRecord, staged bool) []PlaneView {
	if len(records) == 0 {
		return nil
	}
	out := make([]PlaneView, len(records))
	for i := range records {
		out[i] = records[i].view(passID, i, staged)
	}
	return out
}

// LayoutView is one committed layout. Compared is the number of plane records
// inspected by the commit and never exceeds MaxComparePerCommit.
type LayoutView struct {
	PassID     string
	Generation uint64
	Planes     int
	TotalBits  int
	Pins       int
	Compared   int
}

// LayoutStats counts the activity of one layout plane ledger.
type LayoutStats struct {
	Passes    int
	Opens     int
	Closes    int
	Stages    int64
	Drops     int64
	Commits   int64
	Rollbacks int64
	Pins      int64
	Unpins    int64
	Reclaims  int64
	Rejected  int64
	Compares  int64
}

// LayoutPlaneLedger owns the draft and active plane layouts of every render
// pass, the layout generations and the pin counts of active layouts.
type LayoutPlaneLedger struct {
	limits LayoutLimits
	mu     sync.Mutex
	passes map[string]*passRecord
	stats  LayoutStats
}

// passRecord keeps the working draft, the active layout and the pins of one
// render pass. A pass view is derived from these fields so it can never drift
// away from the layout it describes.
type passRecord struct {
	planeLimit int
	generation uint64
	draft      []planeRecord
	active     []planeRecord
	pins       int
	compared   int
}

// stage reports the lifecycle stage implied by the active layout and pins.
func (p *passRecord) stage() string {
	if p.pins > 0 {
		return PassPinned
	}
	if p.generation > 0 {
		return PassActive
	}
	return PassDrafting
}

// view builds the current public view of a pass.
func (p *passRecord) view(id string) PassView {
	total := 0
	for i := range p.active {
		total += p.active[i].bits
	}
	return PassView{
		PassID:           id,
		Stage:            p.stage(),
		LayoutGeneration: p.generation,
		PlaneLimit:       p.planeLimit,
		DraftPlanes:      len(p.draft),
		ActivePlanes:     len(p.active),
		TotalBits:        total,
		Pins:             p.pins,
	}
}

// layoutView builds the public view of the active layout.
func (p *passRecord) layoutView(id string) LayoutView {
	total := 0
	for i := range p.active {
		total += p.active[i].bits
	}
	return LayoutView{
		PassID:     id,
		Generation: p.generation,
		Planes:     len(p.active),
		TotalBits:  total,
		Pins:       p.pins,
		Compared:   p.compared,
	}
}

// draftIndex finds one plane in the working draft.
func (p *passRecord) draftIndex(name string) (int, bool) {
	for i := range p.draft {
		if p.draft[i].name == name {
			return i, true
		}
	}
	return 0, false
}

// activeIndex finds one plane in the active layout.
func (p *passRecord) activeIndex(name string) (int, bool) {
	for i := range p.active {
		if p.active[i].name == name {
			return i, true
		}
	}
	return 0, false
}

// NewLayoutPlaneLedger builds an empty ledger with the given bounds.
func NewLayoutPlaneLedger(limits LayoutLimits) *LayoutPlaneLedger {
	return &LayoutPlaneLedger{
		limits: limits,
		passes: make(map[string]*passRecord),
	}
}

// RecomputeOffsets renumbers one plane slice and rewrites every offset from
// the summed bit widths of the preceding planes.
func recomputeOffsets(planes []planeRecord) {
	offset := 0
	for i := range planes {
		planes[i].offset = offset
		offset += planes[i].bits
	}
}

// sameLayout reports whether two plane slices describe the same layout. The
// Staged marker is presentation state and is deliberately ignored.
func sameLayout(a, b []planeRecord) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].name != b[i].name ||
			a[i].bits != b[i].bits ||
			a[i].offset != b[i].offset {
			return false
		}
	}
	return true
}

// layoutSnapshot is the internal form sealed inside the frozen payload.
type layoutSnapshot struct {
	Limits LayoutLimits
	Passes []passSnapshot
	Stats  LayoutStats
}

// passSnapshot is the frozen state of one render pass, including its draft and
// active planes and its pin count.
type passSnapshot struct {
	View     PassView
	Draft    []PlaneView
	Active   []PlaneView
	Pins     int
	Compared int
}

// sealedLayout wraps the snapshot with a digest so any byte-level corruption
// of a sealed payload is rejected before it can reach a live ledger.
type sealedLayout struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

// marshalLayoutSnapshot encodes the payload that SealState seals.
func marshalLayoutSnapshot(snap layoutSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validLayoutLimits reports whether the bounds are usable.
func validLayoutLimits(limits LayoutLimits) bool {
	return limits.MaxPasses > 0 &&
		limits.MaxPlanes > 0 &&
		limits.MaxPins > 0 &&
		limits.MaxBitsPerPlane > 0 &&
		limits.MaxComparePerCommit > 0
}

// sortPassIDs returns the pass identifiers in a stable order for sealing and
// listing.
func (l *LayoutPlaneLedger) sortPassIDs() []string {
	ids := make([]string, 0, len(l.passes))
	for id := range l.passes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

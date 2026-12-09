package task

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while matching permission marks and adjudicating events.
var (
	ErrInvalidRequest  = errors.New("invalid permission request")
	ErrMountExists     = errors.New("mount already registered")
	ErrMountNotFound   = errors.New("mount not found")
	ErrObjectExists    = errors.New("object path already exists")
	ErrObjectNotFound  = errors.New("object not found")
	ErrMarkExists      = errors.New("mark already registered")
	ErrMarkBudget      = errors.New("mark budget exhausted")
	ErrQueueFull       = errors.New("pending event depth exceeded")
	ErrEventNotFound   = errors.New("permission event not found")
	ErrEventResolved   = errors.New("permission event already resolved")
	ErrStillPending    = errors.New("permission event still pending")
	ErrStaleGeneration = errors.New("permission event belongs to an old mark generation")
	ErrListenerClosed  = errors.New("listener already closed")
	ErrBadSnapshot     = errors.New("malformed permission snapshot")
)

// PermissionConfig bounds marks, pending events and the answer deadline. A
// non-positive bound means no limit.
type PermissionConfig struct {
	MaxMarks      int
	MaxQueueDepth int
	MaxWaitTicks  int
}

// OpMask is one bit of the operation mask carried by a mark.
type OpMask uint32

const (
	OpRead OpMask = 1 << iota
	OpWrite
	OpExecute
)

// Verdict is the final answer of one permission event.
type Verdict int

const (
	VerdictPending Verdict = iota
	VerdictAllowed
	VerdictDenied
)

// ProcInfo identifies the process that triggered an open.
type ProcInfo struct {
	PID int
	UID uint32
}

// MarkID identifies one permission mark.
type MarkID uint64

// ObjectID identifies one object handle. The handle survives renames.
type ObjectID uint64

// EventID identifies one permission event.
type EventID uint64

// MarkInfo is one registered permission mark.
type MarkInfo struct {
	ID         MarkID
	Mount      string
	Path       string
	Ops        OpMask
	Generation int
}

// ObjectInfo is one registered object handle.
type ObjectInfo struct {
	ID    ObjectID
	Mount string
	Path  string
}

// EventInfo is one permission event and its final verdict.
type EventInfo struct {
	ID             EventID
	Object         ObjectID
	Mount          string
	Path           string
	Proc           ProcInfo
	Op             OpMask
	MarkGeneration int
	CreatedTick    int
	DeadlineTick   int
	Verdict        Verdict
}

// GateStats reports mark, object and verdict counters.
type GateStats struct {
	Marks       int
	ActiveMarks int
	Objects     int
	Pending     int
	Allowed     int
	Denied      int
	Expired     int
	Overflow    int
	Closed      int
	Clock       int
}

// resolveReason records why a pending event reached its final verdict.
type resolveReason int

const (
	reasonListenerAllow resolveReason = iota
	reasonListenerDeny
	reasonExpired
	reasonStaleGeneration
	reasonListenerClosed
)

// mountState is one registered mount and its current mark-publish generation.
type mountState struct {
	name       string
	generation int
}

// objectState is one stable object handle; Path is mutable through renames.
type objectState struct {
	id    ObjectID
	mount string
	path  string
}

// markState is one registered permission mark. An inactive mark waits for the
// next PublishMarks call; Generation is the publish generation that activated
// it (zero while still pending).
type markState struct {
	id         MarkID
	mount      string
	path       string
	ops        OpMask
	active     bool
	generation int
}

// snapshotFile is the versioned on-disk representation of the whole gate.
type snapshotFile struct {
	Version          int              `json:"version"`
	Config           PermissionConfig `json:"config"`
	Clock            int              `json:"clock"`
	Closed           bool             `json:"closed"`
	NextObject       ObjectID         `json:"next_object"`
	NextMark         MarkID           `json:"next_mark"`
	NextEvent        EventID          `json:"next_event"`
	Counters         snapshotCounters `json:"counters"`
	MountGenerations map[string]int   `json:"mount_generations"`
	Objects          []ObjectInfo     `json:"objects"`
	Marks            []MarkInfo       `json:"marks"`
	Events           []EventInfo      `json:"events"`
	Pending          []EventID        `json:"pending"`
}

type snapshotCounters struct {
	Allowed  int `json:"allowed"`
	Denied   int `json:"denied"`
	Expired  int `json:"expired"`
	Overflow int `json:"overflow"`
	Closed   int `json:"closed"`
}

const snapshotVersion = 1

// FanotifyPermissionGate owns mounts, permission marks, object handles and the
// pending events whose opens block until the listener answers.
//
// All state is guarded by mu. Every adjudication (listener answer, deadline
// batch expiry, generation barrier, listener close) is a single atomic
// transition under the lock, so a verdict can never be rewritten and the
// pending depth invariant holds even under heavy concurrency.
type FanotifyPermissionGate struct {
	cfg PermissionConfig

	mu sync.Mutex

	closed bool
	clock  int

	mounts map[string]*mountState

	objects     map[ObjectID]*objectState
	objectOrder []ObjectID
	objectIndex map[string]ObjectID

	marks     map[MarkID]*markState
	markOrder []MarkID
	markIndex map[string]MarkID

	events     map[EventID]*EventInfo
	eventOrder []EventID
	pending    map[EventID]struct{}

	nextObject ObjectID
	nextMark   MarkID
	nextEvent  EventID

	countAllowed  int
	countDenied   int
	countExpired  int
	countOverflow int
	countClosed   int
}

// NewFanotifyPermissionGate builds an empty gate with the given bounds.
func NewFanotifyPermissionGate(cfg PermissionConfig) *FanotifyPermissionGate {
	return &FanotifyPermissionGate{
		cfg:         cfg,
		mounts:      make(map[string]*mountState),
		objects:     make(map[ObjectID]*objectState),
		objectIndex: make(map[string]ObjectID),
		marks:       make(map[MarkID]*markState),
		markIndex:   make(map[string]MarkID),
		events:      make(map[EventID]*EventInfo),
		pending:     make(map[EventID]struct{}),
	}
}

// Config returns the bounds the gate was built with.
func (g *FanotifyPermissionGate) Config() PermissionConfig {
	return g.cfg
}

func mountPathKey(mount, path string) string {
	return mount + "\x00" + path
}

func markIdentityKey(mount, path string, ops OpMask) string {
	return mount + "\x00" + path + "\x00" + strconv.FormatUint(uint64(ops), 10)
}

// pathMatches reports whether a mark registered at markPath covers openPath.
// Matching is prefix-based with a path-segment boundary so that a mark on
// "/data" covers "/data/x" but not "/database/x". A mark at "/" watches the
// whole mount.
func pathMatches(markPath, openPath string) bool {
	prefix := strings.TrimRight(markPath, "/")
	if prefix == "" {
		return true
	}
	if openPath == prefix {
		return true
	}
	return strings.HasPrefix(openPath, prefix+"/")
}

// deadlineTick returns the absolute logical tick at which an event created at
// createdTick expires. A non-positive MaxWaitTicks means no clock deadline.
func (g *FanotifyPermissionGate) deadlineTick(createdTick int) int {
	if g.cfg.MaxWaitTicks > 0 {
		return createdTick + g.cfg.MaxWaitTicks
	}
	return -1
}

// resolveLocked moves a pending event to its terminal verdict exactly once. It
// returns false when the event was already adjudicated. The caller holds mu.
func (g *FanotifyPermissionGate) resolveLocked(ev *EventInfo, verdict Verdict, reason resolveReason) bool {
	if ev.Verdict != VerdictPending {
		return false
	}
	ev.Verdict = verdict
	delete(g.pending, ev.ID)
	switch reason {
	case reasonListenerAllow:
		g.countAllowed++
	case reasonExpired:
		g.countExpired++
	case reasonListenerDeny, reasonStaleGeneration, reasonListenerClosed:
		g.countDenied++
	}
	return true
}

// CreateMount registers one mount point.
func (g *FanotifyPermissionGate) CreateMount(mount string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if mount == "" {
		return ErrInvalidRequest
	}
	if _, exists := g.mounts[mount]; exists {
		return ErrMountExists
	}
	g.mounts[mount] = &mountState{name: mount}
	return nil
}

// CreateObject registers one object path inside a mount. The returned handle
// stays valid across later renames.
func (g *FanotifyPermissionGate) CreateObject(mount, path string) (ObjectID, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.mounts[mount]; !ok {
		return 0, ErrMountNotFound
	}
	if path == "" {
		return 0, ErrInvalidRequest
	}
	key := mountPathKey(mount, path)
	if _, exists := g.objectIndex[key]; exists {
		return 0, ErrObjectExists
	}
	g.nextObject++
	id := g.nextObject
	g.objects[id] = &objectState{id: id, mount: mount, path: path}
	g.objectOrder = append(g.objectOrder, id)
	g.objectIndex[key] = id
	return id, nil
}

// RenameObject replaces the path of an existing object handle. The event
// ledger never re-matches existing events against the new path.
func (g *FanotifyPermissionGate) RenameObject(object ObjectID, newPath string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	obj, ok := g.objects[object]
	if !ok {
		return ErrObjectNotFound
	}
	if newPath == "" {
		return ErrInvalidRequest
	}
	if newPath == obj.path {
		return nil
	}
	newKey := mountPathKey(obj.mount, newPath)
	if existing, ok := g.objectIndex[newKey]; ok && existing != object {
		return ErrObjectExists
	}
	delete(g.objectIndex, mountPathKey(obj.mount, obj.path))
	obj.path = newPath
	g.objectIndex[newKey] = object
	return nil
}

// LookupObject returns one object handle.
func (g *FanotifyPermissionGate) LookupObject(object ObjectID) (ObjectInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	obj, ok := g.objects[object]
	if !ok {
		return ObjectInfo{}, ErrObjectNotFound
	}
	return ObjectInfo{ID: obj.id, Mount: obj.mount, Path: obj.path}, nil
}

// AddMark registers one permission mark that activates on the next publish.
func (g *FanotifyPermissionGate) AddMark(mount, path string, ops OpMask) (MarkID, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.mounts[mount]; !ok {
		return 0, ErrMountNotFound
	}
	if path == "" {
		return 0, ErrInvalidRequest
	}
	if ops == 0 {
		return 0, ErrInvalidRequest
	}
	key := markIdentityKey(mount, path, ops)
	if _, exists := g.markIndex[key]; exists {
		return 0, ErrMarkExists
	}
	if g.cfg.MaxMarks > 0 && len(g.marks) >= g.cfg.MaxMarks {
		return 0, ErrMarkBudget
	}
	g.nextMark++
	id := g.nextMark
	g.marks[id] = &markState{id: id, mount: mount, path: path, ops: ops}
	g.markOrder = append(g.markOrder, id)
	g.markIndex[key] = id
	return id, nil
}

// PublishMarks activates pending marks and advances the mount generation.
// Pending events bound to an older generation are failed closed as a batch so
// that late answers can never reach the new mark set.
func (g *FanotifyPermissionGate) PublishMarks(mount string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	m, ok := g.mounts[mount]
	if !ok {
		return 0, ErrMountNotFound
	}
	m.generation++
	generation := m.generation
	for _, id := range g.markOrder {
		mk := g.marks[id]
		if mk.mount == mount && !mk.active {
			mk.active = true
			mk.generation = generation
		}
	}
	for _, eventID := range g.eventOrder {
		ev := g.events[eventID]
		if ev.Verdict != VerdictPending || ev.Mount != mount {
			continue
		}
		if ev.MarkGeneration < generation {
			g.resolveLocked(ev, VerdictDenied, reasonStaleGeneration)
		}
	}
	return generation, nil
}

// BeginOpen matches the object against active marks and creates an event when
// a mark matches. Opens that no active mark covers are adjudicated allowed
// immediately and never occupy the pending queue.
func (g *FanotifyPermissionGate) BeginOpen(object ObjectID, proc ProcInfo, op OpMask) (EventID, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return 0, ErrListenerClosed
	}
	obj, ok := g.objects[object]
	if !ok {
		return 0, ErrObjectNotFound
	}
	mount := g.mounts[obj.mount]

	matched := false
	for _, markID := range g.markOrder {
		mk := g.marks[markID]
		if mk.mount != obj.mount || !mk.active {
			continue
		}
		if mk.ops&op == 0 {
			continue
		}
		if pathMatches(mk.path, obj.path) {
			matched = true
			break
		}
	}

	if matched && g.cfg.MaxQueueDepth > 0 && len(g.pending) >= g.cfg.MaxQueueDepth {
		// Queue overflow is a fail-closed admission rejection; no event is
		// recorded because no EventID is handed back to the caller.
		g.countOverflow++
		return 0, ErrQueueFull
	}

	g.nextEvent++
	eventID := g.nextEvent
	ev := &EventInfo{
		ID:             eventID,
		Object:         obj.id,
		Mount:          obj.mount,
		Path:           obj.path,
		Proc:           proc,
		Op:             op,
		MarkGeneration: mount.generation,
		CreatedTick:    g.clock,
	}
	g.eventOrder = append(g.eventOrder, eventID)
	g.events[eventID] = ev

	if !matched {
		ev.Verdict = VerdictAllowed
		ev.DeadlineTick = g.clock
		g.countAllowed++
		return eventID, nil
	}

	ev.Verdict = VerdictPending
	ev.DeadlineTick = g.deadlineTick(g.clock)
	g.pending[eventID] = struct{}{}
	return eventID, nil
}

// Respond records the listener answer for one pending event. The first valid
// answer is the only one that takes effect; later answers are rejected and can
// never rewrite the verdict. Answers for an obsolete mark generation are
// rejected with ErrStaleGeneration and the event is failed closed.
func (g *FanotifyPermissionGate) Respond(event EventID, allow bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	ev, ok := g.events[event]
	if !ok {
		return ErrEventNotFound
	}
	if mount, ok := g.mounts[ev.Mount]; ok && ev.MarkGeneration < mount.generation {
		g.resolveLocked(ev, VerdictDenied, reasonStaleGeneration)
		return ErrStaleGeneration
	}
	if ev.Verdict != VerdictPending {
		return ErrEventResolved
	}
	if allow {
		g.resolveLocked(ev, VerdictAllowed, reasonListenerAllow)
	} else {
		g.resolveLocked(ev, VerdictDenied, reasonListenerDeny)
	}
	return nil
}

// AdvanceClock moves the logical clock forward by ticks and batch-adjudicates
// every pending event whose deadline has been reached as denied. It returns
// the number of events expired in this single advance.
func (g *FanotifyPermissionGate) AdvanceClock(ticks int) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ticks <= 0 {
		return 0, nil
	}
	g.clock += ticks
	expired := 0
	for _, eventID := range g.eventOrder {
		ev := g.events[eventID]
		if ev.Verdict != VerdictPending || ev.DeadlineTick < 0 {
			continue
		}
		if ev.DeadlineTick <= g.clock && g.resolveLocked(ev, VerdictDenied, reasonExpired) {
			expired++
		}
	}
	return expired, nil
}

// Await returns the final verdict of one event, or ErrStillPending while the
// event has not been adjudicated yet.
func (g *FanotifyPermissionGate) Await(event EventID) (Verdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ev, ok := g.events[event]
	if !ok {
		return VerdictPending, ErrEventNotFound
	}
	if ev.Verdict == VerdictPending {
		return VerdictPending, ErrStillPending
	}
	return ev.Verdict, nil
}

// CloseListener fails every pending event and refuses further opens. Calling
// it again on a closed gate returns ErrListenerClosed.
func (g *FanotifyPermissionGate) CloseListener() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return ErrListenerClosed
	}
	g.closed = true
	g.countClosed++
	for _, eventID := range g.eventOrder {
		ev := g.events[eventID]
		if ev.Verdict == VerdictPending {
			g.resolveLocked(ev, VerdictDenied, reasonListenerClosed)
		}
	}
	return nil
}

// LookupEvent returns one recorded event.
func (g *FanotifyPermissionGate) LookupEvent(event EventID) (EventInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ev, ok := g.events[event]
	if !ok {
		return EventInfo{}, ErrEventNotFound
	}
	return *ev, nil
}

// Stats reports mark, object, event and verdict counters.
func (g *FanotifyPermissionGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	activeMarks := 0
	for _, id := range g.markOrder {
		if g.marks[id].active {
			activeMarks++
		}
	}
	return GateStats{
		Marks:       len(g.marks),
		ActiveMarks: activeMarks,
		Objects:     len(g.objects),
		Pending:     len(g.pending),
		Allowed:     g.countAllowed,
		Denied:      g.countDenied,
		Expired:     g.countExpired,
		Overflow:    g.countOverflow,
		Closed:      g.countClosed,
		Clock:       g.clock,
	}
}

// Snapshot exports mounts, marks, objects, events and counters as JSON.
func (g *FanotifyPermissionGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := snapshotFile{
		Version:    snapshotVersion,
		Config:     g.cfg,
		Clock:      g.clock,
		Closed:     g.closed,
		NextObject: g.nextObject,
		NextMark:   g.nextMark,
		NextEvent:  g.nextEvent,
		Counters: snapshotCounters{
			Allowed:  g.countAllowed,
			Denied:   g.countDenied,
			Expired:  g.countExpired,
			Overflow: g.countOverflow,
			Closed:   g.countClosed,
		},
		MountGenerations: make(map[string]int, len(g.mounts)),
		Objects:          make([]ObjectInfo, 0, len(g.objectOrder)),
		Marks:            make([]MarkInfo, 0, len(g.markOrder)),
		Events:           make([]EventInfo, 0, len(g.eventOrder)),
		Pending:          make([]EventID, 0, len(g.pending)),
	}
	for name, m := range g.mounts {
		snap.MountGenerations[name] = m.generation
	}
	for _, id := range g.objectOrder {
		obj := g.objects[id]
		snap.Objects = append(snap.Objects, ObjectInfo{ID: obj.id, Mount: obj.mount, Path: obj.path})
	}
	for _, id := range g.markOrder {
		mk := g.marks[id]
		snap.Marks = append(snap.Marks, MarkInfo{
			ID:         mk.id,
			Mount:      mk.mount,
			Path:       mk.path,
			Ops:        mk.ops,
			Generation: mk.generation,
		})
	}
	for _, id := range g.eventOrder {
		snap.Events = append(snap.Events, *g.events[id])
	}
	for _, id := range g.eventOrder {
		if g.events[id].Verdict == VerdictPending {
			snap.Pending = append(snap.Pending, id)
		}
	}
	return json.Marshal(&snap)
}

// validateSnapshot rejects structurally impossible snapshots before the live
// state is touched, so a failed Restore leaves the gate unchanged.
func validateSnapshot(snap *snapshotFile) error {
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snap.Counters.Allowed < 0 || snap.Counters.Denied < 0 ||
		snap.Counters.Expired < 0 || snap.Counters.Overflow < 0 || snap.Counters.Closed < 0 {
		return ErrBadSnapshot
	}
	objects := make(map[ObjectID]struct{}, len(snap.Objects))
	for _, obj := range snap.Objects {
		if _, ok := snap.MountGenerations[obj.Mount]; !ok {
			return ErrBadSnapshot
		}
		if obj.Path == "" {
			return ErrBadSnapshot
		}
		if _, dup := objects[obj.ID]; dup {
			return ErrBadSnapshot
		}
		objects[obj.ID] = struct{}{}
	}
	for _, mk := range snap.Marks {
		if _, ok := snap.MountGenerations[mk.Mount]; !ok {
			return ErrBadSnapshot
		}
		if mk.Path == "" || mk.Ops == 0 {
			return ErrBadSnapshot
		}
	}
	events := make(map[EventID]EventInfo, len(snap.Events))
	for _, ev := range snap.Events {
		if _, ok := snap.MountGenerations[ev.Mount]; !ok {
			return ErrBadSnapshot
		}
		if ev.Object != 0 {
			if _, ok := objects[ev.Object]; !ok {
				return ErrBadSnapshot
			}
		}
		if _, dup := events[ev.ID]; dup {
			return ErrBadSnapshot
		}
		events[ev.ID] = ev
	}
	pendingSet := make(map[EventID]struct{}, len(snap.Pending))
	for _, id := range snap.Pending {
		ev, ok := events[id]
		if !ok || ev.Verdict != VerdictPending {
			return ErrBadSnapshot
		}
		if _, dup := pendingSet[id]; dup {
			return ErrBadSnapshot
		}
		pendingSet[id] = struct{}{}
	}
	for _, ev := range snap.Events {
		if ev.Verdict == VerdictPending {
			if _, ok := pendingSet[ev.ID]; !ok {
				return ErrBadSnapshot
			}
		}
	}
	return nil
}

// Restore replaces the whole gate state from a snapshot. A malformed snapshot
// returns ErrBadSnapshot and leaves the current state untouched. Pending events
// bound to an obsolete mark generation are failed closed instead of re-queued.
func (g *FanotifyPermissionGate) Restore(data []byte) error {
	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snap); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	mounts := make(map[string]*mountState, len(snap.MountGenerations))
	for name, generation := range snap.MountGenerations {
		mounts[name] = &mountState{name: name, generation: generation}
	}

	objects := make(map[ObjectID]*objectState, len(snap.Objects))
	objectIndex := make(map[string]ObjectID, len(snap.Objects))
	objectOrder := make([]ObjectID, 0, len(snap.Objects))
	for _, info := range snap.Objects {
		objects[info.ID] = &objectState{id: info.ID, mount: info.Mount, path: info.Path}
		objectIndex[mountPathKey(info.Mount, info.Path)] = info.ID
		objectOrder = append(objectOrder, info.ID)
	}

	marks := make(map[MarkID]*markState, len(snap.Marks))
	markIndex := make(map[string]MarkID, len(snap.Marks))
	markOrder := make([]MarkID, 0, len(snap.Marks))
	for _, info := range snap.Marks {
		marks[info.ID] = &markState{
			id:         info.ID,
			mount:      info.Mount,
			path:       info.Path,
			ops:        info.Ops,
			active:     info.Generation > 0,
			generation: info.Generation,
		}
		markIndex[markIdentityKey(info.Mount, info.Path, info.Ops)] = info.ID
		markOrder = append(markOrder, info.ID)
	}

	events := make(map[EventID]*EventInfo, len(snap.Events))
	eventOrder := make([]EventID, 0, len(snap.Events))
	for i := range snap.Events {
		ev := snap.Events[i]
		events[ev.ID] = &ev
		eventOrder = append(eventOrder, ev.ID)
	}

	pending := make(map[EventID]struct{}, len(snap.Pending))
	for _, id := range snap.Pending {
		if ev, ok := events[id]; ok && ev.Verdict == VerdictPending {
			pending[id] = struct{}{}
		}
	}

	// Fail closed any restored pending event whose mark generation is older
	// than the restored mount generation barrier.
	for _, id := range eventOrder {
		ev := events[id]
		if ev.Verdict != VerdictPending {
			continue
		}
		mount, ok := mounts[ev.Mount]
		if ok && ev.MarkGeneration < mount.generation {
			ev.Verdict = VerdictDenied
			delete(pending, ev.ID)
			snap.Counters.Denied++
		}
	}

	g.cfg = snap.Config
	g.closed = snap.Closed
	g.clock = snap.Clock
	g.mounts = mounts
	g.objects = objects
	g.objectOrder = objectOrder
	g.objectIndex = objectIndex
	g.marks = marks
	g.markOrder = markOrder
	g.markIndex = markIndex
	g.events = events
	g.eventOrder = eventOrder
	g.pending = pending
	g.nextObject = snap.NextObject
	g.nextMark = snap.NextMark
	g.nextEvent = snap.NextEvent
	g.countAllowed = snap.Counters.Allowed
	g.countDenied = snap.Counters.Denied
	g.countExpired = snap.Counters.Expired
	g.countOverflow = snap.Counters.Overflow
	g.countClosed = snap.Counters.Closed
	return nil
}

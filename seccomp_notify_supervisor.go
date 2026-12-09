package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while registering notification descriptors, binding target
// processes and threads, and adjudicating queued notifications.
var (
	ErrInvalidDescriptor = errors.New("invalid notification descriptor")
	ErrDuplicateListener = errors.New("notification listener already registered")
	ErrListenerBudget    = errors.New("notification listener budget exceeded")
	ErrListenerNotFound  = errors.New("notification listener not found")
	ErrSupervisorClosed  = errors.New("supervisor already shut down")
	ErrInvalidTarget     = errors.New("invalid target process or thread")
	ErrDuplicateTarget   = errors.New("target already bound to this listener")
	ErrTargetBusy        = errors.New("target already bound to another listener")
	ErrTargetBudget      = errors.New("target binding budget exceeded")
	ErrTargetNotFound    = errors.New("target binding not found")
	ErrInvalidRequest    = errors.New("invalid notification request")
	ErrDuplicateRequest  = errors.New("duplicate notification identifier")
	ErrPendingLimit      = errors.New("pending notification limit reached")
	ErrRequestNotFound   = errors.New("pending notification not found")
	ErrInvalidVerdict    = errors.New("invalid adjudication verdict")
	ErrObservationDrift  = errors.New("observation drift detected")
	ErrBadSnapshot       = errors.New("malformed supervisor snapshot")
)

// Verdict is the supervisor decision for one notification.
type Verdict string

// Verdicts accepted by the adjudication path.
const (
	VerdictAllow    Verdict = "allow"
	VerdictDeny     Verdict = "deny"
	VerdictContinue Verdict = "continue"
)

// RequestState is the lifecycle state of one notification.
type RequestState string

// Terminal and non-terminal notification states.
const (
	StatePending      RequestState = "pending"
	StateAllowed      RequestState = "allowed"
	StateDenied       RequestState = "denied"
	StateTimedOut     RequestState = "timed_out"
	StateFailedClosed RequestState = "failed_closed"
)

// Reasons attached to emitted responses.
const (
	ReasonAllow            = "allow"
	ReasonDeny             = "deny"
	ReasonTimeout          = "timeout"
	ReasonObservationDrift = "observation_drift"
	ReasonTargetExit       = "target_exit"
	ReasonListenerClosed   = "listener_closed"
	ReasonSupervisorExit   = "supervisor_exit"
)

// SeccompConfig bounds listeners, target bindings, pending notifications and
// the default per-notification deadline in supervisor ticks.
type SeccompConfig struct {
	MaxListeners   int
	MaxTargets     int
	MaxPending     int
	DefaultTimeout int64
}

// ListenerSpec is one notification descriptor registered with the supervisor.
// ID is the logical descriptor name and FD is the notification descriptor
// number; both must be unique across the supervisor.
type ListenerSpec struct {
	ID string
	FD int
}

// ListenerState is the observable state of one registered notification
// descriptor. Generation increases in registration order, while Targets,
// Pending, Received and Responses are per listener counters.
type ListenerState struct {
	ID         string
	FD         int
	Generation uint64
	Active     bool
	Targets    int
	Pending    int
	Received   uint64
	Responses  uint64
}

// TargetRef identifies one target process and one target thread.
type TargetRef struct {
	PID int
	TID int
}

// TargetBinding is one target attached to a notification descriptor.
// Generation increases in successful bind order for that listener.
type TargetBinding struct {
	Target     TargetRef
	Generation uint64
}

// Observation is the immutable view of the target's path argument and copied
// memory captured when the notification is received. Comparing it again at
// adjudication time is what detects path and memory rewrites.
type Observation struct {
	Path      string
	MemoryTag string
	Size      int
}

// NotifyRequest is one notification delivered by the kernel to a listener.
// Deadline is an absolute supervisor tick; zero selects the default timeout.
type NotifyRequest struct {
	ID          uint64
	Target      TargetRef
	Syscall     string
	Observation Observation
	Deadline    int64
}

// PendingRequest is the supervisor's view of one notification in receive
// order. Sequence starts at one per listener.
type PendingRequest struct {
	NotificationID uint64
	ListenerID     string
	Target         TargetRef
	Syscall        string
	Observation    Observation
	Sequence       uint64
	ReceivedAt     int64
	Deadline       int64
	State          RequestState
	Verdict        Verdict
	Reason         string
}

// NotifyResponse is one adjudication result handed back to the kernel. Only
// responses from the head of the receive order are ever emitted, so a later
// notification can never overtake an earlier unresolved one.
type NotifyResponse struct {
	NotificationID uint64
	ListenerID     string
	Sequence       uint64
	Verdict        Verdict
	Reason         string
}

// Decision reports how one notification was resolved. A decision does not
// necessarily mean its response has already been emitted; responses are
// released by Flush, Tick, UnbindTarget, UnregisterListener and Shutdown.
type Decision struct {
	NotificationID uint64
	ListenerID     string
	Sequence       uint64
	Verdict        Verdict
	Reason         string
}

// SupervisorStats reports global counters. Pending counts only unresolved
// notifications, while Responses counts responses actually emitted.
type SupervisorStats struct {
	Listeners       int
	ActiveListeners int
	Targets         int
	Pending         int
	Received        uint64
	Allowed         uint64
	Denied          uint64
	TimedOut        uint64
	DriftRejects    uint64
	ClosedPending   uint64
	Responses       uint64
}

// SeccompNotifySupervisor owns notification descriptors, target bindings, the
// pending notification queue and the ordered response queue.
type SeccompNotifySupervisor struct {
	cfg             SeccompConfig
	mu              sync.Mutex
	closed          bool
	listeners       map[string]*listener
	fdToID          map[int]string
	targetOwner     map[TargetRef]string
	seen            map[uint64]struct{}
	nextListenerGen uint64
	pending         int
	received        uint64
	allowed         uint64
	denied          uint64
	timedOut        uint64
	driftRejects    uint64
	closedPending   uint64
	responses       uint64
}

// listener is the internal state of one registered notification descriptor.
type listener struct {
	id             string
	fd             int
	generation     uint64
	active         bool
	bindings       map[TargetRef]uint64
	nextBindingGen uint64
	queue          []*entry
	nextSeq        uint64
	pendingCount   int
	received       uint64
	responses      uint64
}

func (l *listener) state() ListenerState {
	return ListenerState{
		ID:         l.id,
		FD:         l.fd,
		Generation: l.generation,
		Active:     l.active,
		Targets:    len(l.bindings),
		Pending:    l.pendingCount,
		Received:   l.received,
		Responses:  l.responses,
	}
}

// entry is one queued notification: either unresolved, or resolved and still
// waiting behind an earlier unresolved notification in receive order.
type entry struct {
	id         uint64
	target     TargetRef
	syscall    string
	obs        Observation
	seq        uint64
	receivedAt int64
	deadline   int64
	state      RequestState
	verdict    Verdict
	reason     string
}

func (e *entry) pendingRequest(listenerID string) PendingRequest {
	return PendingRequest{
		NotificationID: e.id,
		ListenerID:     listenerID,
		Target:         e.target,
		Syscall:        e.syscall,
		Observation:    e.obs,
		Sequence:       e.seq,
		ReceivedAt:     e.receivedAt,
		Deadline:       e.deadline,
		State:          e.state,
		Verdict:        e.verdict,
		Reason:         e.reason,
	}
}

func normalizeConfig(cfg SeccompConfig) SeccompConfig {
	if cfg.MaxListeners <= 0 {
		cfg.MaxListeners = 16
	}
	if cfg.MaxTargets <= 0 {
		cfg.MaxTargets = 32
	}
	if cfg.MaxPending <= 0 {
		cfg.MaxPending = 64
	}
	if cfg.DefaultTimeout <= 0 {
		cfg.DefaultTimeout = 8
	}
	return cfg
}

func validVerdict(v Verdict) bool {
	return v == VerdictAllow || v == VerdictDeny || v == VerdictContinue
}

// NewSeccompNotifySupervisor builds a supervisor with the supplied bounds.
// Zero or negative bounds are normalised by Config: 16 listeners, 32 targets
// per listener, 64 pending notifications and a default timeout of 8 ticks.
func NewSeccompNotifySupervisor(cfg SeccompConfig) *SeccompNotifySupervisor {
	return &SeccompNotifySupervisor{
		cfg:             normalizeConfig(cfg),
		listeners:       make(map[string]*listener),
		fdToID:          make(map[int]string),
		targetOwner:     make(map[TargetRef]string),
		seen:            make(map[uint64]struct{}),
		nextListenerGen: 1,
	}
}

// Config returns the resolved bounds.
func (s *SeccompNotifySupervisor) Config() (SeccompConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg, nil
}

// emitReady emits resolved notifications from the head of the receive order
// and stops at the first unresolved one. The caller must hold the lock.
func (s *SeccompNotifySupervisor) emitReady(l *listener) []NotifyResponse {
	var out []NotifyResponse
	for len(l.queue) > 0 && l.queue[0].state != StatePending {
		e := l.queue[0]
		l.queue[0] = nil
		l.queue = l.queue[1:]
		out = append(out, NotifyResponse{
			NotificationID: e.id,
			ListenerID:     l.id,
			Sequence:       e.seq,
			Verdict:        e.verdict,
			Reason:         e.reason,
		})
		l.responses++
		s.responses++
	}
	return out
}

// failClosedLocked fails one unresolved notification closed as a deny with
// the supplied reason. The caller must hold the lock.
func (s *SeccompNotifySupervisor) failClosedLocked(l *listener, e *entry, reason string) {
	e.state = StateFailedClosed
	e.verdict = VerdictDeny
	e.reason = reason
	l.pendingCount--
	s.pending--
	s.closedPending++
}

// RegisterListener installs one notification descriptor. The identifier must
// be non-empty and the descriptor number positive; identifiers and descriptor
// numbers must be unique, and uniqueness is checked before the listener budget
// of MaxListeners. The first
// registration has generation 1 and later registrations increase it. A new
// listener is active with no targets and no pending notifications.
func (s *SeccompNotifySupervisor) RegisterListener(spec ListenerSpec) (ListenerState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ListenerState{}, ErrSupervisorClosed
	}
	if spec.ID == "" || spec.FD <= 0 {
		return ListenerState{}, ErrInvalidDescriptor
	}
	if _, ok := s.listeners[spec.ID]; ok {
		return ListenerState{}, ErrDuplicateListener
	}
	if _, ok := s.fdToID[spec.FD]; ok {
		return ListenerState{}, ErrDuplicateListener
	}
	if len(s.listeners) >= s.cfg.MaxListeners {
		return ListenerState{}, ErrListenerBudget
	}
	l := &listener{
		id:             spec.ID,
		fd:             spec.FD,
		generation:     s.nextListenerGen,
		active:         true,
		bindings:       make(map[TargetRef]uint64),
		nextBindingGen: 1,
		nextSeq:        1,
	}
	s.nextListenerGen++
	s.listeners[spec.ID] = l
	s.fdToID[spec.FD] = spec.ID
	return l.state(), nil
}

// UnregisterListener removes a listener and its bindings. Every unresolved
// notification of that listener is failed closed as a deny with
// ReasonListenerClosed; ready responses are emitted in receive order and
// returned. A missing listener reports ErrListenerNotFound and a shut-down
// supervisor reports ErrSupervisorClosed.
func (s *SeccompNotifySupervisor) UnregisterListener(listenerID string) ([]NotifyResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrSupervisorClosed
	}
	l, ok := s.listeners[listenerID]
	if !ok {
		return nil, ErrListenerNotFound
	}
	for _, e := range l.queue {
		if e.state == StatePending {
			s.failClosedLocked(l, e, ReasonListenerClosed)
		}
	}
	responses := s.emitReady(l)
	for target := range l.bindings {
		delete(s.targetOwner, target)
	}
	delete(s.listeners, listenerID)
	delete(s.fdToID, l.fd)
	return responses, nil
}

// Listener reports one listener. Listeners stay visible, but inactive, after
// Shutdown.
func (s *SeccompNotifySupervisor) Listener(listenerID string) (ListenerState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.listeners[listenerID]
	if !ok {
		return ListenerState{}, ErrListenerNotFound
	}
	return l.state(), nil
}

// Listeners reports every registered listener ordered by identifier.
func (s *SeccompNotifySupervisor) Listeners() ([]ListenerState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.listeners))
	for id := range s.listeners {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]ListenerState, 0, len(ids))
	for _, id := range ids {
		out = append(out, s.listeners[id].state())
	}
	return out, nil
}

// BindTarget attaches a target process and thread to a listener. PID and TID
// must both be positive. A pair may belong to at most one listener: repeating
// it on the same listener reports ErrDuplicateTarget and binding it on another
// reports ErrTargetBusy, with ownership checked before the per-listener budget
// of MaxTargets. Binding
// generations start at 1 and increase in successful bind order.
func (s *SeccompNotifySupervisor) BindTarget(listenerID string, target TargetRef) (TargetBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return TargetBinding{}, ErrSupervisorClosed
	}
	if target.PID <= 0 || target.TID <= 0 {
		return TargetBinding{}, ErrInvalidTarget
	}
	l, ok := s.listeners[listenerID]
	if !ok {
		return TargetBinding{}, ErrListenerNotFound
	}
	if _, ok := l.bindings[target]; ok {
		return TargetBinding{}, ErrDuplicateTarget
	}
	if _, ok := s.targetOwner[target]; ok {
		return TargetBinding{}, ErrTargetBusy
	}
	if len(l.bindings) >= s.cfg.MaxTargets {
		return TargetBinding{}, ErrTargetBudget
	}
	generation := l.nextBindingGen
	l.nextBindingGen++
	l.bindings[target] = generation
	s.targetOwner[target] = listenerID
	return TargetBinding{Target: target, Generation: generation}, nil
}

// UnbindTarget removes a binding and fails every pending notification of that
// target closed as a deny with ReasonTargetExit. Ready responses are emitted
// in receive order, so a resolved notification behind an earlier unresolved
// one stays queued until the earlier one is resolved. A missing binding reports
// ErrTargetNotFound.
func (s *SeccompNotifySupervisor) UnbindTarget(listenerID string, target TargetRef) ([]NotifyResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrSupervisorClosed
	}
	l, ok := s.listeners[listenerID]
	if !ok {
		return nil, ErrListenerNotFound
	}
	if _, ok := l.bindings[target]; !ok {
		return nil, ErrTargetNotFound
	}
	delete(l.bindings, target)
	delete(s.targetOwner, target)
	for _, e := range l.queue {
		if e.state == StatePending && e.target == target {
			s.failClosedLocked(l, e, ReasonTargetExit)
		}
	}
	return s.emitReady(l), nil
}

// Binding reports one target binding.
func (s *SeccompNotifySupervisor) Binding(listenerID string, target TargetRef) (TargetBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.listeners[listenerID]
	if !ok {
		return TargetBinding{}, ErrListenerNotFound
	}
	generation, ok := l.bindings[target]
	if !ok {
		return TargetBinding{}, ErrTargetNotFound
	}
	return TargetBinding{Target: target, Generation: generation}, nil
}

// Bindings reports the target bindings of one listener ordered by PID and then
// by TID.
func (s *SeccompNotifySupervisor) Bindings(listenerID string) ([]TargetBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.listeners[listenerID]
	if !ok {
		return nil, ErrListenerNotFound
	}
	out := make([]TargetBinding, 0, len(l.bindings))
	for target, generation := range l.bindings {
		out = append(out, TargetBinding{Target: target, Generation: generation})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Target.PID != out[j].Target.PID {
			return out[i].Target.PID < out[j].Target.PID
		}
		return out[i].Target.TID < out[j].Target.TID
	})
	return out, nil
}

// Receive accepts one kernel notification. The listener must exist, the
// notification identifier must be nonzero and must never have been seen before
// even if already answered, the syscall name must be non-empty, the target must
// already be bound to that listener, the observation size must be non-negative
// and now and the absolute deadline must be non-negative. A zero deadline means
// now plus DefaultTimeout. Sequences start at 1 per listener in receive order.
// The unresolved count must stay below MaxPending: the limit is strict, and one
// more receive is rejected with ErrPendingLimit instead of being dropped
// silently.
func (s *SeccompNotifySupervisor) Receive(listenerID string, request NotifyRequest, now int64) (PendingRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return PendingRequest{}, ErrSupervisorClosed
	}
	l, ok := s.listeners[listenerID]
	if !ok {
		return PendingRequest{}, ErrListenerNotFound
	}
	if request.ID == 0 || request.Syscall == "" || request.Observation.Size < 0 || now < 0 || request.Deadline < 0 {
		return PendingRequest{}, ErrInvalidRequest
	}
	if _, ok := l.bindings[request.Target]; !ok {
		return PendingRequest{}, ErrTargetNotFound
	}
	if _, ok := s.seen[request.ID]; ok {
		return PendingRequest{}, ErrDuplicateRequest
	}
	if s.pending >= s.cfg.MaxPending {
		return PendingRequest{}, ErrPendingLimit
	}
	deadline := request.Deadline
	if deadline == 0 {
		deadline = now + s.cfg.DefaultTimeout
	}
	e := &entry{
		id:         request.ID,
		target:     request.Target,
		syscall:    request.Syscall,
		obs:        request.Observation,
		seq:        l.nextSeq,
		receivedAt: now,
		deadline:   deadline,
		state:      StatePending,
	}
	l.nextSeq++
	l.queue = append(l.queue, e)
	l.pendingCount++
	l.received++
	s.pending++
	s.received++
	s.seen[request.ID] = struct{}{}
	return e.pendingRequest(listenerID), nil
}

// Adjudicate resolves one pending notification. The verdict must be allow,
// deny or continue. The observed path, memory tag and size must exactly match
// the observation frozen at receive time; any difference fails the
// notification closed as a deny with ReasonObservationDrift and reports
// ErrObservationDrift. An unknown verdict leaves the queue untouched and
// reports ErrInvalidVerdict. A notification can be resolved only once; later
// attempts report ErrRequestNotFound. Resolution order need not match receive
// order, but responses are emitted in receive order later.
func (s *SeccompNotifySupervisor) Adjudicate(listenerID string, notificationID uint64, verdict Verdict, observed Observation) (Decision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Decision{}, ErrSupervisorClosed
	}
	l, ok := s.listeners[listenerID]
	if !ok {
		return Decision{}, ErrListenerNotFound
	}
	if !validVerdict(verdict) {
		return Decision{}, ErrInvalidVerdict
	}
	var target *entry
	for _, e := range l.queue {
		if e.id == notificationID {
			target = e
			break
		}
	}
	if target == nil || target.state != StatePending {
		return Decision{}, ErrRequestNotFound
	}
	if target.obs != observed {
		target.state = StateFailedClosed
		target.verdict = VerdictDeny
		target.reason = ReasonObservationDrift
		l.pendingCount--
		s.pending--
		s.driftRejects++
		return Decision{
			NotificationID: target.id,
			ListenerID:     l.id,
			Sequence:       target.seq,
			Verdict:        VerdictDeny,
			Reason:         ReasonObservationDrift,
		}, ErrObservationDrift
	}
	switch verdict {
	case VerdictAllow, VerdictContinue:
		target.state = StateAllowed
		target.reason = ReasonAllow
		s.allowed++
	case VerdictDeny:
		target.state = StateDenied
		target.reason = ReasonDeny
		s.denied++
	}
	target.verdict = verdict
	l.pendingCount--
	s.pending--
	return Decision{
		NotificationID: target.id,
		ListenerID:     l.id,
		Sequence:       target.seq,
		Verdict:        target.verdict,
		Reason:         target.reason,
	}, nil
}

// Tick fails every unresolved notification whose deadline is less than or
// equal to now closed as a timed-out deny, then emits ready responses from the
// head of the receive order. Only responses that became emittable at the head
// are returned.
func (s *SeccompNotifySupervisor) Tick(listenerID string, now int64) ([]NotifyResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrSupervisorClosed
	}
	l, ok := s.listeners[listenerID]
	if !ok {
		return nil, ErrListenerNotFound
	}
	for _, e := range l.queue {
		if e.state == StatePending && e.deadline <= now {
			e.state = StateTimedOut
			e.verdict = VerdictDeny
			e.reason = ReasonTimeout
			l.pendingCount--
			s.pending--
			s.timedOut++
		}
	}
	return s.emitReady(l), nil
}

// Flush emits resolved notifications from the head of the receive order and
// stops at the first unresolved notification. Emitted responses carry the
// per-listener sequence.
func (s *SeccompNotifySupervisor) Flush(listenerID string) ([]NotifyResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrSupervisorClosed
	}
	l, ok := s.listeners[listenerID]
	if !ok {
		return nil, ErrListenerNotFound
	}
	return s.emitReady(l), nil
}

// Pending reports unresolved notifications of one listener in receive order.
// Notifications that are resolved but still waiting behind an earlier
// unresolved entry are not included.
func (s *SeccompNotifySupervisor) Pending(listenerID string) ([]PendingRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.listeners[listenerID]
	if !ok {
		return nil, ErrListenerNotFound
	}
	var out []PendingRequest
	for _, e := range l.queue {
		if e.state == StatePending {
			out = append(out, e.pendingRequest(listenerID))
		}
	}
	return out, nil
}

// PendingCount reports the number of unresolved notifications of one listener.
func (s *SeccompNotifySupervisor) PendingCount(listenerID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.listeners[listenerID]
	if !ok {
		return 0, ErrListenerNotFound
	}
	return l.pendingCount, nil
}

// Stats reports the global supervisor counters.
func (s *SeccompNotifySupervisor) Stats() (SupervisorStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := SupervisorStats{
		Pending:       s.pending,
		Received:      s.received,
		Allowed:       s.allowed,
		Denied:        s.denied,
		TimedOut:      s.timedOut,
		DriftRejects:  s.driftRejects,
		ClosedPending: s.closedPending,
		Responses:     s.responses,
	}
	for _, l := range s.listeners {
		stats.Listeners++
		if l.active {
			stats.ActiveListeners++
		}
		stats.Targets += len(l.bindings)
	}
	return stats, nil
}

// Snapshot encodes the resolved config, listeners, target bindings, unresolved
// notifications, already resolved but un-emitted responses, seen notification
// identifiers, sequence counters, counters and the shut-down flag. The
// encoding is deterministic: listeners by identifier, bindings by PID and TID,
// pending notifications by sequence.
func (s *SeccompNotifySupervisor) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file := snapshotFile{
		Magic:                  snapshotMagic,
		Version:                snapshotVersion,
		Config:                 s.cfg,
		Closed:                 s.closed,
		NextListenerGeneration: s.nextListenerGen,
		Seen:                   make([]uint64, 0, len(s.seen)),
		Received:               s.received,
		Allowed:                s.allowed,
		Denied:                 s.denied,
		TimedOut:               s.timedOut,
		DriftRejects:           s.driftRejects,
		ClosedPending:          s.closedPending,
		Responses:              s.responses,
	}
	ids := make([]string, 0, len(s.listeners))
	for id := range s.listeners {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		l := s.listeners[id]
		sl := snapshotListener{
			ID:                    l.id,
			FD:                    l.fd,
			Generation:            l.generation,
			Active:                l.active,
			Received:              l.received,
			Responses:             l.responses,
			NextSequence:          l.nextSeq,
			NextBindingGeneration: l.nextBindingGen,
			Bindings:              make([]snapshotBinding, 0, len(l.bindings)),
			Queue:                 make([]snapshotEntry, 0, len(l.queue)),
		}
		for target, generation := range l.bindings {
			sl.Bindings = append(sl.Bindings, snapshotBinding{PID: target.PID, TID: target.TID, Generation: generation})
		}
		sort.Slice(sl.Bindings, func(i, j int) bool {
			if sl.Bindings[i].PID != sl.Bindings[j].PID {
				return sl.Bindings[i].PID < sl.Bindings[j].PID
			}
			return sl.Bindings[i].TID < sl.Bindings[j].TID
		})
		for _, e := range l.queue {
			sl.Queue = append(sl.Queue, snapshotEntry{
				NotificationID: e.id,
				Sequence:       e.seq,
				PID:            e.target.PID,
				TID:            e.target.TID,
				Syscall:        e.syscall,
				Path:           e.obs.Path,
				MemoryTag:      e.obs.MemoryTag,
				Size:           e.obs.Size,
				ReceivedAt:     e.receivedAt,
				Deadline:       e.deadline,
				State:          e.state,
				Verdict:        e.verdict,
				Reason:         e.reason,
			})
		}
		file.Listeners = append(file.Listeners, sl)
	}
	if file.Listeners == nil {
		file.Listeners = []snapshotListener{}
	}
	for id := range s.seen {
		file.Seen = append(file.Seen, id)
	}
	sort.Slice(file.Seen, func(i, j int) bool { return file.Seen[i] < file.Seen[j] })
	data, err := json.Marshal(file)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Snapshot wire format constants and types.
const (
	snapshotMagic   = "seccomp-notify-supervisor-snapshot"
	snapshotVersion = 1
)

type snapshotFile struct {
	Magic                  string             `json:"magic"`
	Version                int                `json:"version"`
	Config                 SeccompConfig      `json:"config"`
	Closed                 bool               `json:"closed"`
	NextListenerGeneration uint64             `json:"next_listener_generation"`
	Listeners              []snapshotListener `json:"listeners"`
	Seen                   []uint64           `json:"seen"`
	Received               uint64             `json:"received"`
	Allowed                uint64             `json:"allowed"`
	Denied                 uint64             `json:"denied"`
	TimedOut               uint64             `json:"timed_out"`
	DriftRejects           uint64             `json:"drift_rejects"`
	ClosedPending          uint64             `json:"closed_pending"`
	Responses              uint64             `json:"responses"`
}

type snapshotListener struct {
	ID                    string            `json:"id"`
	FD                    int               `json:"fd"`
	Generation            uint64            `json:"generation"`
	Active                bool              `json:"active"`
	Received              uint64            `json:"received"`
	Responses             uint64            `json:"responses"`
	NextSequence          uint64            `json:"next_sequence"`
	NextBindingGeneration uint64            `json:"next_binding_generation"`
	Bindings              []snapshotBinding `json:"bindings"`
	Queue                 []snapshotEntry   `json:"queue"`
}

type snapshotBinding struct {
	PID        int    `json:"pid"`
	TID        int    `json:"tid"`
	Generation uint64 `json:"generation"`
}

type snapshotEntry struct {
	NotificationID uint64       `json:"notification_id"`
	Sequence       uint64       `json:"sequence"`
	PID            int          `json:"pid"`
	TID            int          `json:"tid"`
	Syscall        string       `json:"syscall"`
	Path           string       `json:"path"`
	MemoryTag      string       `json:"memory_tag"`
	Size           int          `json:"size"`
	ReceivedAt     int64        `json:"received_at"`
	Deadline       int64        `json:"deadline"`
	State          RequestState `json:"state"`
	Verdict        Verdict      `json:"verdict"`
	Reason         string       `json:"reason"`
}

// supervisorState is a fully validated replacement state built from a
// snapshot before it is swapped in atomically.
type supervisorState struct {
	cfg             SeccompConfig
	closed          bool
	listeners       map[string]*listener
	fdToID          map[int]string
	targetOwner     map[TargetRef]string
	seen            map[uint64]struct{}
	nextListenerGen uint64
	pending         int
	received        uint64
	allowed         uint64
	denied          uint64
	timedOut        uint64
	driftRejects    uint64
	closedPending   uint64
	responses       uint64
}

func buildStateFromSnapshot(file *snapshotFile) (*supervisorState, error) {
	if file.Magic != snapshotMagic || file.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	cfg := file.Config
	if cfg.MaxListeners <= 0 || cfg.MaxTargets <= 0 || cfg.MaxPending <= 0 || cfg.DefaultTimeout <= 0 {
		return nil, ErrBadSnapshot
	}
	if file.NextListenerGeneration < 1 {
		return nil, ErrBadSnapshot
	}
	if len(file.Listeners) > cfg.MaxListeners {
		return nil, ErrBadSnapshot
	}
	state := &supervisorState{
		cfg:             cfg,
		closed:          file.Closed,
		listeners:       make(map[string]*listener),
		fdToID:          make(map[int]string),
		targetOwner:     make(map[TargetRef]string),
		seen:            make(map[uint64]struct{}),
		nextListenerGen: file.NextListenerGeneration,
		received:        file.Received,
		allowed:         file.Allowed,
		denied:          file.Denied,
		timedOut:        file.TimedOut,
		driftRejects:    file.DriftRejects,
		closedPending:   file.ClosedPending,
		responses:       file.Responses,
	}
	queuedIDs := make(map[uint64]struct{})
	listenerGenerations := make(map[uint64]struct{})
	for i := range file.Listeners {
		sl := &file.Listeners[i]
		if sl.ID == "" || sl.FD <= 0 || sl.Generation < 1 || sl.Generation >= file.NextListenerGeneration {
			return nil, ErrBadSnapshot
		}
		if _, dup := state.listeners[sl.ID]; dup {
			return nil, ErrBadSnapshot
		}
		if _, dup := state.fdToID[sl.FD]; dup {
			return nil, ErrBadSnapshot
		}
		if _, dup := listenerGenerations[sl.Generation]; dup {
			return nil, ErrBadSnapshot
		}
		listenerGenerations[sl.Generation] = struct{}{}
		if sl.Active == file.Closed {
			return nil, ErrBadSnapshot
		}
		if sl.NextSequence < 1 || sl.NextBindingGeneration < 1 {
			return nil, ErrBadSnapshot
		}
		if len(sl.Bindings) > cfg.MaxTargets {
			return nil, ErrBadSnapshot
		}
		l := &listener{
			id:             sl.ID,
			fd:             sl.FD,
			generation:     sl.Generation,
			active:         sl.Active,
			bindings:       make(map[TargetRef]uint64),
			nextBindingGen: sl.NextBindingGeneration,
			nextSeq:        sl.NextSequence,
			received:       sl.Received,
			responses:      sl.Responses,
		}
		bindingGenerations := make(map[uint64]struct{})
		for _, b := range sl.Bindings {
			if b.PID <= 0 || b.TID <= 0 || b.Generation < 1 || b.Generation >= sl.NextBindingGeneration {
				return nil, ErrBadSnapshot
			}
			target := TargetRef{PID: b.PID, TID: b.TID}
			if _, dup := l.bindings[target]; dup {
				return nil, ErrBadSnapshot
			}
			if _, dup := state.targetOwner[target]; dup {
				return nil, ErrBadSnapshot
			}
			if _, dup := bindingGenerations[b.Generation]; dup {
				return nil, ErrBadSnapshot
			}
			bindingGenerations[b.Generation] = struct{}{}
			l.bindings[target] = b.Generation
			state.targetOwner[target] = sl.ID
		}
		prevSeq := uint64(0)
		for _, se := range sl.Queue {
			if se.NotificationID == 0 || se.Sequence < 1 || se.Sequence <= prevSeq || se.Sequence >= sl.NextSequence {
				return nil, ErrBadSnapshot
			}
			prevSeq = se.Sequence
			if _, dup := queuedIDs[se.NotificationID]; dup {
				return nil, ErrBadSnapshot
			}
			queuedIDs[se.NotificationID] = struct{}{}
			if se.Syscall == "" || se.Size < 0 || se.ReceivedAt < 0 || se.Deadline < 0 {
				return nil, ErrBadSnapshot
			}
			switch se.State {
			case StatePending:
				if se.Verdict != "" || se.Reason != "" {
					return nil, ErrBadSnapshot
				}
				l.pendingCount++
				state.pending++
			case StateAllowed, StateDenied, StateTimedOut, StateFailedClosed:
				if !validVerdict(se.Verdict) || se.Reason == "" {
					return nil, ErrBadSnapshot
				}
			default:
				return nil, ErrBadSnapshot
			}
			l.queue = append(l.queue, &entry{
				id:         se.NotificationID,
				target:     TargetRef{PID: se.PID, TID: se.TID},
				syscall:    se.Syscall,
				obs:        Observation{Path: se.Path, MemoryTag: se.MemoryTag, Size: se.Size},
				seq:        se.Sequence,
				receivedAt: se.ReceivedAt,
				deadline:   se.Deadline,
				state:      se.State,
				verdict:    se.Verdict,
				reason:     se.Reason,
			})
		}
		if state.pending > cfg.MaxPending {
			return nil, ErrBadSnapshot
		}
		state.listeners[sl.ID] = l
		state.fdToID[sl.FD] = sl.ID
	}
	for _, id := range file.Seen {
		if id == 0 {
			return nil, ErrBadSnapshot
		}
		if _, dup := state.seen[id]; dup {
			return nil, ErrBadSnapshot
		}
		state.seen[id] = struct{}{}
	}
	for id := range queuedIDs {
		if _, ok := state.seen[id]; !ok {
			return nil, ErrBadSnapshot
		}
	}
	return state, nil
}

// Restore replaces all supervisor state from a snapshot after validating its
// format. Invalid, truncated or semantically inconsistent data reports
// ErrBadSnapshot and leaves the current state untouched. A shut-down supervisor
// rejects Restore with ErrSupervisorClosed; restoring a snapshot taken after
// shutdown produces a shut-down supervisor.
func (s *SeccompNotifySupervisor) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrSupervisorClosed
	}
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ErrBadSnapshot
	}
	state, err := buildStateFromSnapshot(&file)
	if err != nil {
		return err
	}
	s.cfg = state.cfg
	s.closed = state.closed
	s.listeners = state.listeners
	s.fdToID = state.fdToID
	s.targetOwner = state.targetOwner
	s.seen = state.seen
	s.nextListenerGen = state.nextListenerGen
	s.pending = state.pending
	s.received = state.received
	s.allowed = state.allowed
	s.denied = state.denied
	s.timedOut = state.timedOut
	s.driftRejects = state.driftRejects
	s.closedPending = state.closedPending
	s.responses = state.responses
	return nil
}

// Shutdown fails every unresolved notification closed as a deny with
// ReasonSupervisorExit, emits ready responses, clears target bindings, marks
// listeners inactive and makes the supervisor terminal. Responses are ordered
// by listener registration order and then by sequence. Further mutating calls
// report ErrSupervisorClosed; queries and Snapshot remain available.
func (s *SeccompNotifySupervisor) Shutdown() ([]NotifyResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrSupervisorClosed
	}
	ordered := make([]*listener, 0, len(s.listeners))
	for _, l := range s.listeners {
		ordered = append(ordered, l)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].generation < ordered[j].generation })
	var out []NotifyResponse
	for _, l := range ordered {
		for _, e := range l.queue {
			if e.state == StatePending {
				s.failClosedLocked(l, e, ReasonSupervisorExit)
			}
		}
		out = append(out, s.emitReady(l)...)
		l.active = false
		l.bindings = make(map[TargetRef]uint64)
	}
	s.targetOwner = make(map[TargetRef]string)
	s.closed = true
	return out, nil
}

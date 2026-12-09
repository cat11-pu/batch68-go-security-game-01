package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-sys-02"
)

func newSupervisor(cfg impl.SeccompConfig) *impl.SeccompNotifySupervisor {
	return impl.NewSeccompNotifySupervisor(cfg)
}

func mustRegisterListener(t *testing.T, s *impl.SeccompNotifySupervisor, id string, fd int) impl.ListenerState {
	t.Helper()
	state, err := s.RegisterListener(impl.ListenerSpec{ID: id, FD: fd})
	if err != nil {
		t.Fatalf("RegisterListener(%q, %d) failed: %v", id, fd, err)
	}
	return state
}

func mustBind(t *testing.T, s *impl.SeccompNotifySupervisor, listener string, pid, tid int) impl.TargetBinding {
	t.Helper()
	binding, err := s.BindTarget(listener, impl.TargetRef{PID: pid, TID: tid})
	if err != nil {
		t.Fatalf("BindTarget(%q, %d/%d) failed: %v", listener, pid, tid, err)
	}
	return binding
}

func mustReceive(t *testing.T, s *impl.SeccompNotifySupervisor, listener string, request impl.NotifyRequest, now int64) impl.PendingRequest {
	t.Helper()
	pending, err := s.Receive(listener, request, now)
	if err != nil {
		t.Fatalf("Receive(%q, id=%d, now=%d) failed: %v", listener, request.ID, now, err)
	}
	return pending
}

func testObservation(path, tag string, size int) impl.Observation {
	return impl.Observation{Path: path, MemoryTag: tag, Size: size}
}

func TestConfigDefaultsAndListenerRegistration(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{})
	cfg, err := s.Config()
	if err != nil {
		t.Fatalf("Config() failed: %v", err)
	}
	if cfg.MaxListeners != 16 || cfg.MaxTargets != 32 || cfg.MaxPending != 64 || cfg.DefaultTimeout != 8 {
		t.Fatalf("default config = %+v, want 16/32/64/8", cfg)
	}
	if got, err := s.Listeners(); err != nil || len(got) != 0 {
		t.Fatalf("Listeners() = %+v, %v, want an empty registry", got, err)
	}
	if _, err := s.RegisterListener(impl.ListenerSpec{}); !errors.Is(err, impl.ErrInvalidDescriptor) {
		t.Fatalf("empty listener spec error = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := s.RegisterListener(impl.ListenerSpec{ID: "n1", FD: 0}); !errors.Is(err, impl.ErrInvalidDescriptor) {
		t.Fatalf("zero descriptor error = %v, want ErrInvalidDescriptor", err)
	}
	state, err := s.RegisterListener(impl.ListenerSpec{ID: "n1", FD: 7})
	if err != nil {
		t.Fatalf("RegisterListener failed: %v", err)
	}
	if state.ID != "n1" || state.FD != 7 || !state.Active || state.Generation != 1 || state.Targets != 0 || state.Pending != 0 {
		t.Fatalf("listener = %+v, want an active generation-1 descriptor", state)
	}
	if _, err := s.Listener("missing"); !errors.Is(err, impl.ErrListenerNotFound) {
		t.Fatalf("Listener(missing) error = %v, want ErrListenerNotFound", err)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.Listeners != 1 || stats.ActiveListeners != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one active listener and no pending work", stats)
	}
}

func TestListenerBudgetDuplicateDescriptorsAndOrdering(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 2, MaxTargets: 4, MaxPending: 4, DefaultTimeout: 5})
	if _, err := s.RegisterListener(impl.ListenerSpec{ID: "b", FD: 20}); err != nil {
		t.Fatalf("first RegisterListener failed: %v", err)
	}
	if _, err := s.RegisterListener(impl.ListenerSpec{ID: "a", FD: 10}); err != nil {
		t.Fatalf("second RegisterListener failed: %v", err)
	}
	got, err := s.Listeners()
	if err != nil {
		t.Fatalf("Listeners() failed: %v", err)
	}
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("listener order = %+v, want a before b", got)
	}
	if got[0].Generation != 2 || got[1].Generation != 1 {
		t.Fatalf("generations = %d/%d, want 2/1 in registration order", got[0].Generation, got[1].Generation)
	}
	if _, err := s.RegisterListener(impl.ListenerSpec{ID: "a", FD: 30}); !errors.Is(err, impl.ErrDuplicateListener) {
		t.Fatalf("duplicate identifier error = %v, want ErrDuplicateListener", err)
	}
	if _, err := s.RegisterListener(impl.ListenerSpec{ID: "c", FD: 20}); !errors.Is(err, impl.ErrDuplicateListener) {
		t.Fatalf("duplicate descriptor error = %v, want ErrDuplicateListener", err)
	}
	if _, err := s.RegisterListener(impl.ListenerSpec{ID: "c", FD: 30}); !errors.Is(err, impl.ErrListenerBudget) {
		t.Fatalf("listener budget error = %v, want ErrListenerBudget", err)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.Listeners != 2 || stats.ActiveListeners != 2 {
		t.Fatalf("stats = %+v, want two active listeners", stats)
	}
}

func TestTargetBindingValidationBudgetAndBusy(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 2, MaxPending: 4, DefaultTimeout: 5})
	mustRegisterListener(t, s, "n1", 5)
	mustRegisterListener(t, s, "n2", 6)
	if _, err := s.BindTarget("n1", impl.TargetRef{}); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("zero target error = %v, want ErrInvalidTarget", err)
	}
	if _, err := s.BindTarget("n1", impl.TargetRef{PID: -1, TID: 10}); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("negative pid error = %v, want ErrInvalidTarget", err)
	}
	if _, err := s.BindTarget("n1", impl.TargetRef{PID: 100, TID: 0}); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("zero tid error = %v, want ErrInvalidTarget", err)
	}
	if _, err := s.BindTarget("missing", impl.TargetRef{PID: 100, TID: 101}); !errors.Is(err, impl.ErrListenerNotFound) {
		t.Fatalf("missing listener error = %v, want ErrListenerNotFound", err)
	}
	first, err := s.BindTarget("n1", impl.TargetRef{PID: 100, TID: 101})
	if err != nil {
		t.Fatalf("first BindTarget failed: %v", err)
	}
	if first.Target != (impl.TargetRef{PID: 100, TID: 101}) || first.Generation != 1 {
		t.Fatalf("binding = %+v, want 100/101 at generation 1", first)
	}
	if _, err := s.BindTarget("n1", impl.TargetRef{PID: 100, TID: 101}); !errors.Is(err, impl.ErrDuplicateTarget) {
		t.Fatalf("duplicate binding error = %v, want ErrDuplicateTarget", err)
	}
	if _, err := s.BindTarget("n2", impl.TargetRef{PID: 100, TID: 101}); !errors.Is(err, impl.ErrTargetBusy) {
		t.Fatalf("cross-listener binding error = %v, want ErrTargetBusy", err)
	}
	second, err := s.BindTarget("n1", impl.TargetRef{PID: 100, TID: 102})
	if err != nil {
		t.Fatalf("second BindTarget failed: %v", err)
	}
	if second.Generation != 2 {
		t.Fatalf("second binding generation = %d, want 2", second.Generation)
	}
	if _, err := s.BindTarget("n1", impl.TargetRef{PID: 100, TID: 103}); !errors.Is(err, impl.ErrTargetBudget) {
		t.Fatalf("target budget error = %v, want ErrTargetBudget", err)
	}
	if got, err := s.Binding("n1", impl.TargetRef{PID: 100, TID: 102}); err != nil || got != second {
		t.Fatalf("Binding() = %+v, %v, want %+v", got, err, second)
	}
	if _, err := s.Binding("n1", impl.TargetRef{PID: 100, TID: 999}); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("missing binding error = %v, want ErrTargetNotFound", err)
	}
	bindings, err := s.Bindings("n1")
	if err != nil {
		t.Fatalf("Bindings() failed: %v", err)
	}
	wantBindings := []impl.TargetBinding{first, second}
	if !reflect.DeepEqual(bindings, wantBindings) {
		t.Fatalf("bindings = %+v, want %+v ordered by pid and tid", bindings, wantBindings)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.Targets != 2 {
		t.Fatalf("targets = %d, want 2", stats.Targets)
	}
	if responses, err := s.UnbindTarget("n1", impl.TargetRef{PID: 100, TID: 102}); err != nil || len(responses) != 0 {
		t.Fatalf("UnbindTarget without pending = %+v, %v, want no responses", responses, err)
	}
	if _, err := s.Binding("n1", impl.TargetRef{PID: 100, TID: 102}); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("binding survived unbind: %v", err)
	}
}

func TestReceiveValidatesRequestTargetAndDeadline(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 8, DefaultTimeout: 6})
	mustRegisterListener(t, s, "n1", 9)
	mustBind(t, s, "n1", 100, 101)
	obs := testObservation("/tmp/x", "m1", 32)
	base := impl.NotifyRequest{
		ID:          1,
		Target:      impl.TargetRef{PID: 100, TID: 101},
		Syscall:     "openat",
		Observation: obs,
	}
	if _, err := s.Receive("missing", base, 1); !errors.Is(err, impl.ErrListenerNotFound) {
		t.Fatalf("missing listener error = %v, want ErrListenerNotFound", err)
	}
	zeroID := base
	zeroID.ID = 0
	if _, err := s.Receive("n1", zeroID, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero notification id error = %v, want ErrInvalidRequest", err)
	}
	noSyscall := base
	noSyscall.Syscall = ""
	if _, err := s.Receive("n1", noSyscall, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty syscall error = %v, want ErrInvalidRequest", err)
	}
	badSize := base
	badSize.Observation.Size = -1
	if _, err := s.Receive("n1", badSize, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative observation size error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Receive("n1", base, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative clock error = %v, want ErrInvalidRequest", err)
	}
	badDeadline := base
	badDeadline.Deadline = -5
	if _, err := s.Receive("n1", badDeadline, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative deadline error = %v, want ErrInvalidRequest", err)
	}
	unbound := base
	unbound.Target.TID = 999
	if _, err := s.Receive("n1", unbound, 1); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("unbound target error = %v, want ErrTargetNotFound", err)
	}
	pending, err := s.Receive("n1", base, 10)
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if pending.NotificationID != 1 || pending.ListenerID != "n1" || pending.Sequence != 1 {
		t.Fatalf("pending identity = %+v, want n1/1 at sequence 1", pending)
	}
	if pending.ReceivedAt != 10 || pending.Deadline != 16 {
		t.Fatalf("pending timing = received %d, deadline %d, want 10/16", pending.ReceivedAt, pending.Deadline)
	}
	if pending.State != impl.StatePending || pending.Verdict != "" || pending.Observation != obs || pending.Target != base.Target {
		t.Fatalf("pending state = %+v, want pending with the frozen observation", pending)
	}
	if _, err := s.Receive("n1", base, 11); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate notification error = %v, want ErrDuplicateRequest", err)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.Received != 1 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want one received and one pending", stats)
	}
}

func TestStrictPendingLimitAndRecoveryAfterFlush(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 2, DefaultTimeout: 10})
	mustRegisterListener(t, s, "n1", 3)
	mustBind(t, s, "n1", 200, 201)
	obs := testObservation("/srv/data", "tag", 48)
	request := func(id uint64) impl.NotifyRequest {
		return impl.NotifyRequest{
			ID:          id,
			Target:      impl.TargetRef{PID: 200, TID: 201},
			Syscall:     "openat",
			Observation: obs,
		}
	}
	first := mustReceive(t, s, "n1", request(1), 0)
	second := mustReceive(t, s, "n1", request(2), 0)
	if first.Sequence != 1 || second.Sequence != 2 || first.Deadline != 10 || second.Deadline != 10 {
		t.Fatalf("pending = %+v / %+v, want sequences 1/2 and deadlines 10/10", first, second)
	}
	if _, err := s.Receive("n1", request(3), 1); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("pending limit error = %v, want ErrPendingLimit", err)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.Received != 2 || stats.Pending != 2 {
		t.Fatalf("stats after limit = %+v, want two received and two pending", stats)
	}
	if _, err := s.Adjudicate("n1", 1, impl.VerdictAllow, obs); err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	responses, err := s.Flush("n1")
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(responses) != 1 || responses[0].NotificationID != 1 || responses[0].Verdict != impl.VerdictAllow {
		t.Fatalf("responses = %+v, want one allow for notification 1", responses)
	}
	third := mustReceive(t, s, "n1", request(3), 2)
	if third.Sequence != 3 || third.Deadline != 12 {
		t.Fatalf("third pending = %+v, want sequence 3 and deadline 12", third)
	}
	pending, err := s.Pending("n1")
	if err != nil {
		t.Fatalf("Pending failed: %v", err)
	}
	if len(pending) != 2 || pending[0].NotificationID != 2 || pending[1].NotificationID != 3 {
		t.Fatalf("pending = %+v, want notifications 2 and 3 in receive order", pending)
	}
}

func TestObservationDriftFailsClosedAndNoAllow(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 4, DefaultTimeout: 8})
	mustRegisterListener(t, s, "n1", 11)
	mustBind(t, s, "n1", 300, 301)
	obs := testObservation("/etc/shadow", "tag-a", 64)
	request := impl.NotifyRequest{
		ID:          7,
		Target:      impl.TargetRef{PID: 300, TID: 301},
		Syscall:     "openat",
		Observation: obs,
	}
	mustReceive(t, s, "n1", request, 100)
	changed := obs
	changed.MemoryTag = "tag-b"
	decision, err := s.Adjudicate("n1", 7, impl.VerdictAllow, changed)
	if !errors.Is(err, impl.ErrObservationDrift) {
		t.Fatalf("memory drift error = %v, want ErrObservationDrift", err)
	}
	wantDecision := impl.Decision{
		NotificationID: 7,
		ListenerID:     "n1",
		Sequence:       1,
		Verdict:        impl.VerdictDeny,
		Reason:         impl.ReasonObservationDrift,
	}
	if decision != wantDecision {
		t.Fatalf("decision = %+v, want %+v", decision, wantDecision)
	}
	pending, err := s.Pending("n1")
	if err != nil {
		t.Fatalf("Pending failed: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending after drift = %+v, want the notification failed closed", pending)
	}
	responses, err := s.Flush("n1")
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(responses) != 1 || responses[0].NotificationID != 7 || responses[0].Verdict != impl.VerdictDeny || responses[0].Reason != impl.ReasonObservationDrift || responses[0].Sequence != 1 {
		t.Fatalf("responses = %+v, want one denied drift response", responses)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.DriftRejects != 1 || stats.Allowed != 0 || stats.Denied != 0 || stats.Pending != 0 || stats.Responses != 1 {
		t.Fatalf("stats = %+v, want one drift rejection and no allow", stats)
	}
	if _, err := s.Adjudicate("n1", 7, impl.VerdictAllow, obs); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("retry after drift error = %v, want ErrRequestNotFound", err)
	}
	second := request
	second.ID = 8
	mustReceive(t, s, "n1", second, 101)
	pathChanged := obs
	pathChanged.Path = "/tmp/other"
	if _, err := s.Adjudicate("n1", 8, impl.VerdictDeny, pathChanged); !errors.Is(err, impl.ErrObservationDrift) {
		t.Fatalf("path drift error = %v, want ErrObservationDrift", err)
	}
	stats, err = s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.DriftRejects != 2 {
		t.Fatalf("drift rejects = %d, want 2", stats.DriftRejects)
	}
}

func TestAdjudicateRejectsUnknownVerdictWithoutMutation(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 4, DefaultTimeout: 8})
	mustRegisterListener(t, s, "n1", 12)
	mustBind(t, s, "n1", 310, 311)
	obs := testObservation("/srv/file", "mem-1", 40)
	request := impl.NotifyRequest{
		ID:          1,
		Target:      impl.TargetRef{PID: 310, TID: 311},
		Syscall:     "statx",
		Observation: obs,
	}
	mustReceive(t, s, "n1", request, 0)
	decision, err := s.Adjudicate("n1", 1, impl.Verdict("maybe"), obs)
	if !errors.Is(err, impl.ErrInvalidVerdict) {
		t.Fatalf("unknown verdict error = %v, want ErrInvalidVerdict", err)
	}
	if decision != (impl.Decision{}) {
		t.Fatalf("decision = %+v, want a zero decision", decision)
	}
	pending, err := s.Pending("n1")
	if err != nil {
		t.Fatalf("Pending failed: %v", err)
	}
	if len(pending) != 1 || pending[0].NotificationID != 1 || pending[0].State != impl.StatePending {
		t.Fatalf("pending = %+v, want the notification untouched", pending)
	}
	responses, err := s.Flush("n1")
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(responses) != 0 {
		t.Fatalf("responses after invalid verdict = %+v, want none", responses)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.Allowed != 0 || stats.Denied != 0 || stats.DriftRejects != 0 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want no terminal transition", stats)
	}
	decision, err = s.Adjudicate("n1", 1, impl.VerdictAllow, obs)
	if err != nil {
		t.Fatalf("valid Adjudicate failed: %v", err)
	}
	if decision.NotificationID != 1 || decision.Sequence != 1 || decision.Verdict != impl.VerdictAllow || decision.Reason != impl.ReasonAllow {
		t.Fatalf("decision = %+v, want an allow at sequence 1", decision)
	}
	responses, err = s.Flush("n1")
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(responses) != 1 || responses[0].Verdict != impl.VerdictAllow || responses[0].Reason != impl.ReasonAllow {
		t.Fatalf("responses = %+v, want one allow", responses)
	}
	if _, err := s.Adjudicate("n1", 1, impl.VerdictAllow, obs); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("second resolution error = %v, want ErrRequestNotFound", err)
	}
}

func TestTickTimesOutAndPreservesResponseOrder(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 8, DefaultTimeout: 10})
	mustRegisterListener(t, s, "n1", 4)
	mustBind(t, s, "n1", 400, 401)
	obs := testObservation("/srv/one", "m", 12)
	base := impl.NotifyRequest{
		Target:      impl.TargetRef{PID: 400, TID: 401},
		Syscall:     "openat",
		Observation: obs,
	}
	first := base
	first.ID = 1
	first.Deadline = 20
	second := base
	second.ID = 2
	second.Deadline = 5
	third := base
	third.ID = 3
	third.Deadline = 30
	mustReceive(t, s, "n1", first, 0)
	mustReceive(t, s, "n1", second, 0)
	mustReceive(t, s, "n1", third, 0)
	if responses, err := s.Tick("n1", 4); err != nil || len(responses) != 0 {
		t.Fatalf("Tick before deadline = %+v, %v, want no responses", responses, err)
	}
	if responses, err := s.Tick("n1", 5); err != nil || len(responses) != 0 {
		t.Fatalf("Tick at deadline = %+v, %v, want the head notification to block the timeout response", responses, err)
	}
	pending, err := s.Pending("n1")
	if err != nil {
		t.Fatalf("Pending failed: %v", err)
	}
	if len(pending) != 2 || pending[0].NotificationID != 1 || pending[1].NotificationID != 3 {
		t.Fatalf("pending = %+v, want notifications 1 and 3 unresolved", pending)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.TimedOut != 1 || stats.Pending != 2 || stats.Responses != 0 {
		t.Fatalf("stats after timeout = %+v, want one timeout buffered behind the head", stats)
	}
	if responses, err := s.Tick("n1", 5); err != nil || len(responses) != 0 {
		t.Fatalf("repeated Tick = %+v, %v, want no duplicate timeout", responses, err)
	}
	if _, err := s.Adjudicate("n1", 1, impl.VerdictAllow, obs); err != nil {
		t.Fatalf("Adjudicate head failed: %v", err)
	}
	responses, err := s.Flush("n1")
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(responses) != 2 {
		t.Fatalf("responses = %+v, want the allow and the buffered timeout", responses)
	}
	if responses[0].NotificationID != 1 || responses[0].Sequence != 1 || responses[0].Verdict != impl.VerdictAllow || responses[0].Reason != impl.ReasonAllow {
		t.Fatalf("first response = %+v, want allow at sequence 1", responses[0])
	}
	if responses[1].NotificationID != 2 || responses[1].Sequence != 2 || responses[1].Verdict != impl.VerdictDeny || responses[1].Reason != impl.ReasonTimeout {
		t.Fatalf("second response = %+v, want timeout deny at sequence 2", responses[1])
	}
	if _, err := s.Adjudicate("n1", 3, impl.VerdictDeny, obs); err != nil {
		t.Fatalf("Adjudicate third failed: %v", err)
	}
	responses, err = s.Flush("n1")
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(responses) != 1 || responses[0].NotificationID != 3 || responses[0].Sequence != 3 || responses[0].Reason != impl.ReasonDeny {
		t.Fatalf("responses = %+v, want notification 3 denied at sequence 3", responses)
	}
	stats, err = s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.Allowed != 1 || stats.Denied != 1 || stats.TimedOut != 1 || stats.Responses != 3 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want allow/deny/timeout and three responses", stats)
	}
}

func TestResponsesEmitInReceiveOrderDespiteOutOfOrderVerdicts(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 8, DefaultTimeout: 50})
	mustRegisterListener(t, s, "n1", 14)
	mustBind(t, s, "n1", 410, 411)
	obs := testObservation("/srv/order", "m", 8)
	for i := uint64(1); i <= 3; i++ {
		mustReceive(t, s, "n1", impl.NotifyRequest{
			ID:          i + 10,
			Target:      impl.TargetRef{PID: 410, TID: 411},
			Syscall:     "readlinkat",
			Observation: obs,
			Deadline:    50,
		}, 0)
	}
	if _, err := s.Adjudicate("n1", 13, impl.VerdictAllow, obs); err != nil {
		t.Fatalf("Adjudicate third failed: %v", err)
	}
	if responses, err := s.Flush("n1"); err != nil || len(responses) != 0 {
		t.Fatalf("Flush after third verdict = %+v, %v, want none while sequence 1 is unresolved", responses, err)
	}
	if _, err := s.Adjudicate("n1", 12, impl.VerdictDeny, obs); err != nil {
		t.Fatalf("Adjudicate second failed: %v", err)
	}
	if responses, err := s.Flush("n1"); err != nil || len(responses) != 0 {
		t.Fatalf("Flush after second verdict = %+v, %v, want none while sequence 1 is unresolved", responses, err)
	}
	if _, err := s.Adjudicate("n1", 11, impl.VerdictAllow, obs); err != nil {
		t.Fatalf("Adjudicate first failed: %v", err)
	}
	responses, err := s.Flush("n1")
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(responses) != 3 {
		t.Fatalf("responses = %+v, want all three buffered responses", responses)
	}
	for i, response := range responses {
		if response.Sequence != uint64(i+1) || response.NotificationID != uint64(i+11) {
			t.Fatalf("response %d = %+v, want sequence %d for notification %d", i, response, i+1, i+11)
		}
	}
	if responses[0].Verdict != impl.VerdictAllow || responses[1].Verdict != impl.VerdictDeny || responses[2].Verdict != impl.VerdictAllow {
		t.Fatalf("verdict order = %+v, want allow/deny/allow", responses)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.Allowed != 2 || stats.Denied != 1 || stats.Responses != 3 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want two allows, one deny and three responses", stats)
	}
}

func TestConcurrentAdjudicationLinearizesAndCountsOnce(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 16, DefaultTimeout: 100})
	mustRegisterListener(t, s, "n1", 12)
	mustBind(t, s, "n1", 500, 501)
	obs := testObservation("/srv/conc", "m", 16)
	for i := uint64(1); i <= 8; i++ {
		mustReceive(t, s, "n1", impl.NotifyRequest{
			ID:          i,
			Target:      impl.TargetRef{PID: 500, TID: 501},
			Syscall:     "openat",
			Observation: obs,
			Deadline:    100,
		}, 0)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := uint64(1); i <= 8; i++ {
		wg.Add(1)
		go func(id uint64) {
			defer wg.Done()
			_, err := s.Adjudicate("n1", id, impl.VerdictAllow, obs)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent distinct Adjudicate failed: %v", err)
		}
	}
	responses, err := s.Flush("n1")
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(responses) != 8 {
		t.Fatalf("responses = %+v, want eight in order", responses)
	}
	for i, response := range responses {
		if response.Sequence != uint64(i+1) || response.NotificationID != uint64(i+1) {
			t.Fatalf("response %d = %+v, want notification and sequence %d", i, response, i+1)
		}
	}
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          99,
		Target:      impl.TargetRef{PID: 500, TID: 501},
		Syscall:     "openat",
		Observation: obs,
		Deadline:    100,
	}, 1)
	errs = make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Adjudicate("n1", 99, impl.VerdictAllow, obs)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
			continue
		}
		if !errors.Is(err, impl.ErrRequestNotFound) {
			t.Fatalf("racing Adjudicate error = %v, want nil or ErrRequestNotFound", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful resolutions = %d, want exactly 1", success)
	}
	responses, err = s.Flush("n1")
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(responses) != 1 || responses[0].NotificationID != 99 || responses[0].Sequence != 9 {
		t.Fatalf("responses = %+v, want notification 99 at sequence 9", responses)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.Allowed != 9 || stats.Responses != 9 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want nine allows and no pending work", stats)
	}
}

func TestTargetExitFailsClosedAndKeepsOrder(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 8, DefaultTimeout: 50})
	mustRegisterListener(t, s, "n1", 13)
	mustBind(t, s, "n1", 600, 601)
	mustBind(t, s, "n1", 600, 602)
	obsA := testObservation("/srv/thread-a", "a", 10)
	obsB := testObservation("/srv/thread-b", "b", 20)
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          1,
		Target:      impl.TargetRef{PID: 600, TID: 601},
		Syscall:     "openat",
		Observation: obsA,
		Deadline:    50,
	}, 0)
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          2,
		Target:      impl.TargetRef{PID: 600, TID: 602},
		Syscall:     "openat",
		Observation: obsB,
		Deadline:    50,
	}, 0)
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          3,
		Target:      impl.TargetRef{PID: 600, TID: 601},
		Syscall:     "openat",
		Observation: obsA,
		Deadline:    50,
	}, 0)
	responses, err := s.UnbindTarget("n1", impl.TargetRef{PID: 600, TID: 601})
	if err != nil {
		t.Fatalf("UnbindTarget failed: %v", err)
	}
	if len(responses) != 1 || responses[0].NotificationID != 1 || responses[0].Sequence != 1 || responses[0].Reason != impl.ReasonTargetExit {
		t.Fatalf("responses = %+v, want the head target-exit denial only", responses)
	}
	pending, err := s.Pending("n1")
	if err != nil {
		t.Fatalf("Pending failed: %v", err)
	}
	if len(pending) != 1 || pending[0].NotificationID != 2 {
		t.Fatalf("pending = %+v, want only the surviving thread notification", pending)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	if stats.ClosedPending != 2 || stats.Pending != 1 || stats.Responses != 1 {
		t.Fatalf("stats = %+v, want two closed pending and one emitted response", stats)
	}
	if _, err := s.Binding("n1", impl.TargetRef{PID: 600, TID: 601}); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("binding survived target exit: %v", err)
	}
	if _, err := s.UnbindTarget("n1", impl.TargetRef{PID: 600, TID: 601}); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("repeated UnbindTarget error = %v, want ErrTargetNotFound", err)
	}
	if _, err := s.Adjudicate("n1", 2, impl.VerdictAllow, obsB); err != nil {
		t.Fatalf("Adjudicate survivor failed: %v", err)
	}
	responses, err = s.Flush("n1")
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(responses) != 2 {
		t.Fatalf("responses = %+v, want the survivor and the buffered target exit", responses)
	}
	if responses[0].NotificationID != 2 || responses[0].Sequence != 2 || responses[0].Verdict != impl.VerdictAllow {
		t.Fatalf("first response = %+v, want the survivor allow at sequence 2", responses[0])
	}
	if responses[1].NotificationID != 3 || responses[1].Sequence != 3 || responses[1].Verdict != impl.VerdictDeny || responses[1].Reason != impl.ReasonTargetExit {
		t.Fatalf("second response = %+v, want buffered target exit denial at sequence 3", responses[1])
	}
}

func TestUnregisterListenerFailsClosed(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 8, DefaultTimeout: 40})
	mustRegisterListener(t, s, "n1", 1)
	mustRegisterListener(t, s, "n2", 2)
	mustBind(t, s, "n1", 700, 701)
	mustBind(t, s, "n2", 700, 702)
	obs := testObservation("/srv/close", "m", 10)
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          1,
		Target:      impl.TargetRef{PID: 700, TID: 701},
		Syscall:     "openat",
		Observation: obs,
		Deadline:    40,
	}, 0)
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          2,
		Target:      impl.TargetRef{PID: 700, TID: 701},
		Syscall:     "openat",
		Observation: obs,
		Deadline:    40,
	}, 0)
	mustReceive(t, s, "n2", impl.NotifyRequest{
		ID:          3,
		Target:      impl.TargetRef{PID: 700, TID: 702},
		Syscall:     "openat",
		Observation: obs,
		Deadline:    40,
	}, 0)
	responses, err := s.UnregisterListener("n1")
	if err != nil {
		t.Fatalf("UnregisterListener failed: %v", err)
	}
	if len(responses) != 2 {
		t.Fatalf("responses = %+v, want both n1 notifications failed closed", responses)
	}
	for i, response := range responses {
		if response.NotificationID != uint64(i+1) || response.Sequence != uint64(i+1) || response.Verdict != impl.VerdictDeny || response.Reason != impl.ReasonListenerClosed {
			t.Fatalf("response %d = %+v, want ordered listener-closed denial", i, response)
		}
	}
	if _, err := s.Listener("n1"); !errors.Is(err, impl.ErrListenerNotFound) {
		t.Fatalf("unregistered listener lookup error = %v, want ErrListenerNotFound", err)
	}
	listeners, err := s.Listeners()
	if err != nil {
		t.Fatalf("Listeners failed: %v", err)
	}
	if len(listeners) != 1 || listeners[0].ID != "n2" || !listeners[0].Active {
		t.Fatalf("listeners = %+v, want only the active n2", listeners)
	}
	if _, err := s.PendingCount("n1"); !errors.Is(err, impl.ErrListenerNotFound) {
		t.Fatalf("PendingCount on unregistered listener error = %v, want ErrListenerNotFound", err)
	}
	if _, err := s.Receive("n1", impl.NotifyRequest{ID: 4, Target: impl.TargetRef{PID: 700, TID: 701}, Syscall: "openat", Observation: obs}, 0); !errors.Is(err, impl.ErrListenerNotFound) {
		t.Fatalf("Receive on unregistered listener error = %v, want ErrListenerNotFound", err)
	}
	if _, err := s.UnregisterListener("n1"); !errors.Is(err, impl.ErrListenerNotFound) {
		t.Fatalf("repeated UnregisterListener error = %v, want ErrListenerNotFound", err)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Listeners != 1 || stats.ActiveListeners != 1 || stats.Targets != 1 || stats.Pending != 1 || stats.ClosedPending != 2 || stats.Responses != 2 {
		t.Fatalf("stats = %+v, want only n2 alive with one pending notification", stats)
	}
	responses, err = s.UnregisterListener("n2")
	if err != nil {
		t.Fatalf("UnregisterListener(n2) failed: %v", err)
	}
	if len(responses) != 1 || responses[0].NotificationID != 3 || responses[0].Sequence != 1 || responses[0].Reason != impl.ReasonListenerClosed {
		t.Fatalf("responses = %+v, want n2 notification failed closed at its own sequence 1", responses)
	}
	stats, err = s.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Listeners != 0 || stats.ActiveListeners != 0 || stats.Targets != 0 || stats.Pending != 0 || stats.ClosedPending != 3 || stats.Responses != 3 {
		t.Fatalf("stats = %+v, want an empty but still open supervisor", stats)
	}
	if _, err := s.RegisterListener(impl.ListenerSpec{ID: "n3", FD: 3}); err != nil {
		t.Fatalf("RegisterListener after full unregister failed: %v", err)
	}
}

func TestShutdownFailsClosedAndIsTerminal(t *testing.T) {
	s := newSupervisor(impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 8, DefaultTimeout: 25})
	mustRegisterListener(t, s, "n1", 1)
	mustRegisterListener(t, s, "n2", 2)
	mustBind(t, s, "n1", 800, 801)
	mustBind(t, s, "n2", 800, 802)
	obs := testObservation("/srv/exit", "m", 10)
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          1,
		Target:      impl.TargetRef{PID: 800, TID: 801},
		Syscall:     "openat",
		Observation: obs,
		Deadline:    25,
	}, 0)
	mustReceive(t, s, "n2", impl.NotifyRequest{
		ID:          2,
		Target:      impl.TargetRef{PID: 800, TID: 802},
		Syscall:     "openat",
		Observation: obs,
		Deadline:    25,
	}, 0)
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          3,
		Target:      impl.TargetRef{PID: 800, TID: 801},
		Syscall:     "openat",
		Observation: obs,
		Deadline:    25,
	}, 0)
	responses, err := s.Shutdown()
	if err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	if len(responses) != 3 {
		t.Fatalf("responses = %+v, want all three pending notifications failed closed", responses)
	}
	wantIDs := []uint64{1, 3, 2}
	wantSequences := []uint64{1, 2, 1}
	for i, response := range responses {
		if response.NotificationID != wantIDs[i] || response.Sequence != wantSequences[i] || response.Verdict != impl.VerdictDeny || response.Reason != impl.ReasonSupervisorExit {
			t.Fatalf("response %d = %+v, want shutdown denial ordered by listener registration", i, response)
		}
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Listeners != 2 || stats.ActiveListeners != 0 || stats.Targets != 0 || stats.Pending != 0 || stats.ClosedPending != 3 || stats.Responses != 3 {
		t.Fatalf("stats = %+v, want two inactive listeners and no pending work", stats)
	}
	listeners, err := s.Listeners()
	if err != nil {
		t.Fatalf("Listeners failed: %v", err)
	}
	if len(listeners) != 2 || listeners[0].Active || listeners[1].Active {
		t.Fatalf("listeners = %+v, want two inactive listeners", listeners)
	}
	if pending, err := s.Pending("n1"); err != nil || len(pending) != 0 {
		t.Fatalf("Pending after shutdown = %+v, %v, want empty", pending, err)
	}
	if bindings, err := s.Bindings("n1"); err != nil || len(bindings) != 0 {
		t.Fatalf("Bindings after shutdown = %+v, %v, want empty", bindings, err)
	}
	if _, err := s.RegisterListener(impl.ListenerSpec{ID: "n3", FD: 3}); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("RegisterListener after shutdown error = %v, want ErrSupervisorClosed", err)
	}
	if _, err := s.BindTarget("n1", impl.TargetRef{PID: 800, TID: 803}); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("BindTarget after shutdown error = %v, want ErrSupervisorClosed", err)
	}
	if _, err := s.UnbindTarget("n1", impl.TargetRef{PID: 800, TID: 801}); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("UnbindTarget after shutdown error = %v, want ErrSupervisorClosed", err)
	}
	if _, err := s.Receive("n1", impl.NotifyRequest{ID: 4, Target: impl.TargetRef{PID: 800, TID: 801}, Syscall: "openat", Observation: obs}, 0); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("Receive after shutdown error = %v, want ErrSupervisorClosed", err)
	}
	if _, err := s.Adjudicate("n1", 1, impl.VerdictAllow, obs); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("Adjudicate after shutdown error = %v, want ErrSupervisorClosed", err)
	}
	if _, err := s.Tick("n1", 0); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("Tick after shutdown error = %v, want ErrSupervisorClosed", err)
	}
	if _, err := s.Flush("n1"); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("Flush after shutdown error = %v, want ErrSupervisorClosed", err)
	}
	if _, err := s.UnregisterListener("n1"); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("UnregisterListener after shutdown error = %v, want ErrSupervisorClosed", err)
	}
	if _, err := s.Shutdown(); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("repeated Shutdown error = %v, want ErrSupervisorClosed", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after shutdown failed: %v", err)
	}
	if err := s.Restore(data); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("Restore on shut-down supervisor error = %v, want ErrSupervisorClosed", err)
	}
	restored := newSupervisor(impl.SeccompConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore of shut-down snapshot failed: %v", err)
	}
	if _, err := restored.RegisterListener(impl.ListenerSpec{ID: "n9", FD: 9}); !errors.Is(err, impl.ErrSupervisorClosed) {
		t.Fatalf("restored supervisor accepted registration: %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 4, DefaultTimeout: 10}
	s := newSupervisor(cfg)
	mustRegisterListener(t, s, "n1", 5)
	mustBind(t, s, "n1", 900, 901)
	obsA := testObservation("/srv/snap-a", "a", 16)
	obsB := testObservation("/srv/snap-b", "b", 24)
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          1,
		Target:      impl.TargetRef{PID: 900, TID: 901},
		Syscall:     "openat",
		Observation: obsA,
		Deadline:    20,
	}, 0)
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          2,
		Target:      impl.TargetRef{PID: 900, TID: 901},
		Syscall:     "openat",
		Observation: obsB,
		Deadline:    20,
	}, 0)
	if _, err := s.Adjudicate("n1", 1, impl.VerdictAllow, obsA); err != nil {
		t.Fatalf("Adjudicate ready notification failed: %v", err)
	}
	beforeStats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	beforeListeners, err := s.Listeners()
	if err != nil {
		t.Fatalf("Listeners failed: %v", err)
	}
	beforeBindings, err := s.Bindings("n1")
	if err != nil {
		t.Fatalf("Bindings failed: %v", err)
	}
	beforePending, err := s.Pending("n1")
	if err != nil {
		t.Fatalf("Pending failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if _, err := s.Flush("n1"); err != nil {
		t.Fatalf("Flush after snapshot failed: %v", err)
	}
	if _, err := s.Adjudicate("n1", 2, impl.VerdictDeny, obsB); err != nil {
		t.Fatalf("Adjudicate after snapshot failed: %v", err)
	}
	if _, err := s.Flush("n1"); err != nil {
		t.Fatalf("second Flush failed: %v", err)
	}
	mustRegisterListener(t, s, "n2", 6)
	if _, err := s.UnbindTarget("n1", impl.TargetRef{PID: 900, TID: 901}); err != nil {
		t.Fatalf("UnbindTarget after snapshot failed: %v", err)
	}
	restored := newSupervisor(impl.SeccompConfig{MaxListeners: 1, MaxTargets: 1, MaxPending: 1, DefaultTimeout: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredCfg, err := restored.Config()
	if err != nil {
		t.Fatalf("Config after restore failed: %v", err)
	}
	if restoredCfg != cfg {
		t.Fatalf("restored config = %+v, want %+v", restoredCfg, cfg)
	}
	restoredStats, err := restored.Stats()
	if err != nil {
		t.Fatalf("Stats after restore failed: %v", err)
	}
	if restoredStats != beforeStats {
		t.Fatalf("restored stats = %+v, want %+v", restoredStats, beforeStats)
	}
	restoredListeners, err := restored.Listeners()
	if err != nil {
		t.Fatalf("Listeners after restore failed: %v", err)
	}
	if !reflect.DeepEqual(restoredListeners, beforeListeners) {
		t.Fatalf("restored listeners = %+v, want %+v", restoredListeners, beforeListeners)
	}
	restoredBindings, err := restored.Bindings("n1")
	if err != nil {
		t.Fatalf("Bindings after restore failed: %v", err)
	}
	if !reflect.DeepEqual(restoredBindings, beforeBindings) {
		t.Fatalf("restored bindings = %+v, want %+v", restoredBindings, beforeBindings)
	}
	restoredPending, err := restored.Pending("n1")
	if err != nil {
		t.Fatalf("Pending after restore failed: %v", err)
	}
	if !reflect.DeepEqual(restoredPending, beforePending) {
		t.Fatalf("restored pending = %+v, want %+v", restoredPending, beforePending)
	}
	responses, err := restored.Flush("n1")
	if err != nil {
		t.Fatalf("Flush after restore failed: %v", err)
	}
	if len(responses) != 1 || responses[0].NotificationID != 1 || responses[0].Sequence != 1 || responses[0].Verdict != impl.VerdictAllow {
		t.Fatalf("responses = %+v, want the ready allow preserved across snapshot", responses)
	}
	third := mustReceive(t, restored, "n1", impl.NotifyRequest{
		ID:          3,
		Target:      impl.TargetRef{PID: 900, TID: 901},
		Syscall:     "openat",
		Observation: obsA,
	}, 1)
	if third.Sequence != 3 || third.Deadline != 11 {
		t.Fatalf("third pending = %+v, want sequence 3 and the snapshot default timeout", third)
	}
	if _, err := restored.Receive("n1", impl.NotifyRequest{
		ID:          1,
		Target:      impl.TargetRef{PID: 900, TID: 901},
		Syscall:     "openat",
		Observation: obsA,
	}, 2); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate after restore error = %v, want ErrDuplicateRequest", err)
	}
}

func TestRestoreFailureLeavesStateUntouched(t *testing.T) {
	cfg := impl.SeccompConfig{MaxListeners: 4, MaxTargets: 4, MaxPending: 8, DefaultTimeout: 10}
	s := newSupervisor(cfg)
	mustRegisterListener(t, s, "n1", 5)
	mustBind(t, s, "n1", 950, 951)
	obs := testObservation("/srv/atomic", "m", 20)
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          1,
		Target:      impl.TargetRef{PID: 950, TID: 951},
		Syscall:     "openat",
		Observation: obs,
		Deadline:    20,
	}, 0)
	if _, err := s.Adjudicate("n1", 1, impl.VerdictDeny, obs); err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	if _, err := s.Flush("n1"); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	mustReceive(t, s, "n1", impl.NotifyRequest{
		ID:          2,
		Target:      impl.TargetRef{PID: 950, TID: 951},
		Syscall:     "openat",
		Observation: obs,
	}, 1)
	beforeStats, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	beforeListeners, err := s.Listeners()
	if err != nil {
		t.Fatalf("Listeners failed: %v", err)
	}
	beforePending, err := s.Pending("n1")
	if err != nil {
		t.Fatalf("Pending failed: %v", err)
	}
	beforeBindings, err := s.Bindings("n1")
	if err != nil {
		t.Fatalf("Bindings failed: %v", err)
	}
	beforeConfig, err := s.Config()
	if err != nil {
		t.Fatalf("Config failed: %v", err)
	}
	good, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	truncated := good[:len(good)/2]
	bad := [][]byte{
		nil,
		{},
		[]byte("not-json"),
		[]byte(`{"magic":"wrong","version":1}`),
		truncated,
	}
	for i, data := range bad {
		if err := s.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore case %d error = %v, want ErrBadSnapshot", i, err)
		}
		stats, err := s.Stats()
		if err != nil {
			t.Fatalf("Stats after failed restore failed: %v", err)
		}
		if stats != beforeStats {
			t.Fatalf("case %d stats = %+v, want %+v", i, stats, beforeStats)
		}
		listeners, err := s.Listeners()
		if err != nil {
			t.Fatalf("Listeners after failed restore failed: %v", err)
		}
		if !reflect.DeepEqual(listeners, beforeListeners) {
			t.Fatalf("case %d listeners = %+v, want %+v", i, listeners, beforeListeners)
		}
		pending, err := s.Pending("n1")
		if err != nil {
			t.Fatalf("Pending after failed restore failed: %v", err)
		}
		if !reflect.DeepEqual(pending, beforePending) {
			t.Fatalf("case %d pending = %+v, want %+v", i, pending, beforePending)
		}
		bindings, err := s.Bindings("n1")
		if err != nil {
			t.Fatalf("Bindings after failed restore failed: %v", err)
		}
		if !reflect.DeepEqual(bindings, beforeBindings) {
			t.Fatalf("case %d bindings = %+v, want %+v", i, bindings, beforeBindings)
		}
		currentCfg, err := s.Config()
		if err != nil {
			t.Fatalf("Config after failed restore failed: %v", err)
		}
		if currentCfg != beforeConfig {
			t.Fatalf("case %d config = %+v, want %+v", i, currentCfg, beforeConfig)
		}
	}
	restored := newSupervisor(impl.SeccompConfig{})
	if err := restored.Restore(good); err != nil {
		t.Fatalf("valid Restore after failures failed: %v", err)
	}
	restoredStats, err := restored.Stats()
	if err != nil {
		t.Fatalf("Stats on restored supervisor failed: %v", err)
	}
	if restoredStats != beforeStats {
		t.Fatalf("restored stats = %+v, want %+v", restoredStats, beforeStats)
	}
}

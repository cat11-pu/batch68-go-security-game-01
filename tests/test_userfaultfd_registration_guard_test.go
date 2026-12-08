package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-sys-09"
)

func newRegistry(maxRanges, maxEvents, maxUnresolved int) *impl.UserfaultfdRegistrationGuard {
	return impl.NewUserfaultfdRegistrationGuard(impl.RegisterConfig{
		MaxRanges:     maxRanges,
		MaxEvents:     maxEvents,
		MaxUnresolved: maxUnresolved,
	})
}

func mustCreateDescriptor(t *testing.T, g *impl.UserfaultfdRegistrationGuard, owner string, authorized bool) impl.DescriptorID {
	t.Helper()
	desc, err := g.CreateDescriptor(owner, authorized)
	if err != nil {
		t.Fatalf("CreateDescriptor(%q, %v) failed: %v", owner, authorized, err)
	}
	return desc
}

func mustRegisterRange(t *testing.T, g *impl.UserfaultfdRegistrationGuard, desc impl.DescriptorID, start, end uint64, fault impl.FaultType) impl.RangeID {
	t.Helper()
	id, err := g.RegisterRange(desc, start, end, fault)
	if err != nil {
		t.Fatalf("RegisterRange(%d, %#x, %#x, %v) failed: %v", desc, start, end, fault, err)
	}
	return id
}

func mustTrigger(t *testing.T, g *impl.UserfaultfdRegistrationGuard, desc impl.DescriptorID, addr uint64, fault impl.FaultType) impl.EventID {
	t.Helper()
	event, err := g.TriggerFault(desc, addr, fault)
	if err != nil {
		t.Fatalf("TriggerFault(%d, %#x, %v) failed: %v", desc, addr, fault, err)
	}
	return event
}

func TestCreateDescriptorValidatesOwner(t *testing.T) {
	g := newRegistry(8, 8, 8)
	if _, err := g.CreateDescriptor("", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty owner error = %v, want ErrInvalidRequest", err)
	}
	desc := mustCreateDescriptor(t, g, "proc-a", false)
	info, err := g.Descriptor(desc)
	if err != nil {
		t.Fatalf("Descriptor failed: %v", err)
	}
	if info.Owner != "proc-a" || info.Authorized || info.Generation != 1 || info.Ranges != 0 {
		t.Fatalf("new descriptor = %+v, want unauthorized generation 1 without ranges", info)
	}
	if _, err := g.CreateDescriptor("proc-a", true); !errors.Is(err, impl.ErrDescriptorExists) {
		t.Fatalf("duplicate owner error = %v, want ErrDescriptorExists", err)
	}
	if _, err := g.Descriptor(999); !errors.Is(err, impl.ErrDescriptorNotFound) {
		t.Fatalf("unknown descriptor error = %v, want ErrDescriptorNotFound", err)
	}
}

func TestRegisterRangeValidatesBoundsAndFault(t *testing.T) {
	g := newRegistry(8, 8, 8)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	if _, err := g.RegisterRange(999, 0x1000, 0x2000, impl.FaultUser); !errors.Is(err, impl.ErrDescriptorNotFound) {
		t.Fatalf("register on unknown descriptor error = %v, want ErrDescriptorNotFound", err)
	}
	if _, err := g.RegisterRange(desc, 0x2000, 0x2000, impl.FaultUser); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty range error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.RegisterRange(desc, 0x1001, 0x2000, impl.FaultUser); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unaligned range error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.RegisterRange(desc, 0x1000, 0x2000, impl.FaultType(0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid fault type error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterRange(t, g, desc, 0x1000, 0x2000, impl.FaultUser)
}

func TestRangesReturnsRegisteredIntervals(t *testing.T) {
	g := newRegistry(8, 8, 8)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	first := mustRegisterRange(t, g, desc, 0x1000, 0x2000, impl.FaultUser)
	second := mustRegisterRange(t, g, desc, 0x2000, 0x3000, impl.FaultUser)
	ranges, err := g.Ranges(desc)
	if err != nil {
		t.Fatalf("Ranges failed: %v", err)
	}
	if len(ranges) != 2 {
		t.Fatalf("range count = %d, want 2", len(ranges))
	}
	if ranges[0].ID != first || ranges[1].ID != second {
		t.Fatalf("range identifiers = %d/%d, want %d/%d", ranges[0].ID, ranges[1].ID, first, second)
	}
	if ranges[0].Start != 0x1000 || ranges[0].End != 0x2000 || ranges[0].Fault != impl.FaultUser {
		t.Fatalf("first range = %+v, want user range 0x1000..0x2000", ranges[0])
	}
	if info, err := g.Descriptor(desc); err != nil || info.Ranges != 2 {
		t.Fatalf("descriptor ranges = %+v/%v, want 2", info, err)
	}
}

func TestSeparateDescriptorsOwnSeparateAddressSpaces(t *testing.T) {
	g := newRegistry(8, 8, 8)
	first := mustCreateDescriptor(t, g, "proc-a", true)
	second := mustCreateDescriptor(t, g, "proc-b", true)
	mustRegisterRange(t, g, first, 0x1000, 0x2000, impl.FaultUser)
	mustRegisterRange(t, g, second, 0x1000, 0x2000, impl.FaultUser)
	if stats := g.Stats(); stats.Ranges != 2 {
		t.Fatalf("range count = %d, want 2 independent ranges", stats.Ranges)
	}
}

func TestUnprivilegedDescriptorCanRegisterUserFaults(t *testing.T) {
	g := newRegistry(8, 8, 8)
	plain := mustCreateDescriptor(t, g, "proc-plain", false)
	mustRegisterRange(t, g, plain, 0x1000, 0x2000, impl.FaultUser)
	privileged := mustCreateDescriptor(t, g, "proc-priv", true)
	mustRegisterRange(t, g, privileged, 0x1000, 0x2000, impl.FaultKernel)
	if stats := g.Stats(); stats.Ranges != 2 {
		t.Fatalf("range count = %d, want 2", stats.Ranges)
	}
}

func TestTriggerFaultRequiresMatchingRegistration(t *testing.T) {
	g := newRegistry(8, 8, 8)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	mustRegisterRange(t, g, desc, 0x1000, 0x2000, impl.FaultUser)
	event := mustTrigger(t, g, desc, 0x1800, impl.FaultUser)
	events, err := g.Events(desc)
	if err != nil {
		t.Fatalf("Events failed: %v", err)
	}
	if len(events) != 1 || events[0].ID != event || events[0].Address != 0x1800 {
		t.Fatalf("pending events = %+v, want event %d at 0x1800", events, event)
	}
	if events[0].State != impl.EventPending || events[0].Fault != impl.FaultUser {
		t.Fatalf("event state = %+v, want pending user fault", events[0])
	}
	if _, err := g.TriggerFault(desc, 0x9000, impl.FaultUser); !errors.Is(err, impl.ErrNoRegistration) {
		t.Fatalf("unregistered address error = %v, want ErrNoRegistration", err)
	}
	if _, err := g.TriggerFault(desc, 0x1800, impl.FaultKernel); !errors.Is(err, impl.ErrNoRegistration) {
		t.Fatalf("fault type mismatch error = %v, want ErrNoRegistration", err)
	}
}

func TestRepeatedFaultMergesIntoOneEvent(t *testing.T) {
	g := newRegistry(8, 8, 8)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	mustRegisterRange(t, g, desc, 0x1000, 0x2000, impl.FaultUser)
	first := mustTrigger(t, g, desc, 0x1800, impl.FaultUser)
	second := mustTrigger(t, g, desc, 0x1800, impl.FaultUser)
	if second != first {
		t.Fatalf("merged event = %d, want %d", second, first)
	}
	events, err := g.Events(desc)
	if err != nil {
		t.Fatalf("Events failed: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("pending events = %d, want one merged event", len(events))
	}
	stats := g.Stats()
	if stats.Pending != 1 || stats.Merged != 1 {
		t.Fatalf("merge stats = %+v, want one pending and one merged", stats)
	}
}

func TestTriggerFaultEnforcesEventQueue(t *testing.T) {
	g := newRegistry(8, 2, 8)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	mustRegisterRange(t, g, desc, 0, 0x10000, impl.FaultUser)
	mustTrigger(t, g, desc, 0x100, impl.FaultUser)
	mustTrigger(t, g, desc, 0x200, impl.FaultUser)
	if _, err := g.TriggerFault(desc, 0x300, impl.FaultUser); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("full queue error = %v, want ErrQueueFull", err)
	}
	if stats := g.Stats(); stats.Pending != 2 || stats.Rejected != 1 {
		t.Fatalf("queue stats = %+v, want two pending and one rejection", stats)
	}
}

func TestTriggerFaultEnforcesUnresolvedBudget(t *testing.T) {
	g := newRegistry(8, 8, 1)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	mustRegisterRange(t, g, desc, 0, 0x10000, impl.FaultUser)
	mustTrigger(t, g, desc, 0x100, impl.FaultUser)
	if _, err := g.TriggerFault(desc, 0x200, impl.FaultUser); !errors.Is(err, impl.ErrUnresolvedBudget) {
		t.Fatalf("unresolved over budget error = %v, want ErrUnresolvedBudget", err)
	}
	if stats := g.Stats(); stats.Pending != 1 {
		t.Fatalf("pending after rejection = %d, want 1", stats.Pending)
	}
}

func TestResolveZeroFinishesEventOnce(t *testing.T) {
	g := newRegistry(8, 8, 8)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	mustRegisterRange(t, g, desc, 0x1000, 0x2000, impl.FaultUser)
	event := mustTrigger(t, g, desc, 0x1800, impl.FaultUser)
	if err := g.ResolveZero(event); err != nil {
		t.Fatalf("ResolveZero failed: %v", err)
	}
	events, err := g.Events(desc)
	if err != nil {
		t.Fatalf("Events failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("pending events after resolution = %d, want 0", len(events))
	}
	if err := g.ResolveZero(event); !errors.Is(err, impl.ErrEventResolved) {
		t.Fatalf("second resolution error = %v, want ErrEventResolved", err)
	}
	if err := g.ResolveContinue(999); !errors.Is(err, impl.ErrEventNotFound) {
		t.Fatalf("unknown event error = %v, want ErrEventNotFound", err)
	}
	if stats := g.Stats(); stats.Resolved != 1 || stats.Pending != 0 {
		t.Fatalf("resolution stats = %+v, want one resolved event", stats)
	}
}

func TestResolveCopyRequiresPayloadAndResolves(t *testing.T) {
	g := newRegistry(8, 8, 8)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	mustRegisterRange(t, g, desc, 0x1000, 0x2000, impl.FaultUser)
	event := mustTrigger(t, g, desc, 0x1800, impl.FaultUser)
	if err := g.ResolveCopy(event, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty copy error = %v, want ErrInvalidRequest", err)
	}
	if events, err := g.Events(desc); err != nil || len(events) != 1 {
		t.Fatalf("event state after rejected copy = %v/%v, want one pending", events, err)
	}
	if err := g.ResolveCopy(event, []byte{0x41, 0x42}); err != nil {
		t.Fatalf("ResolveCopy failed: %v", err)
	}
	if err := g.ResolveCopy(event, []byte{0x43}); !errors.Is(err, impl.ErrEventResolved) {
		t.Fatalf("copy after resolution error = %v, want ErrEventResolved", err)
	}
}

func TestUnregisterRangeStopsFurtherTriggers(t *testing.T) {
	g := newRegistry(8, 8, 8)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	first := mustRegisterRange(t, g, desc, 0x1000, 0x2000, impl.FaultUser)
	second := mustRegisterRange(t, g, desc, 0x2000, 0x3000, impl.FaultUser)
	if err := g.UnregisterRange(first); err != nil {
		t.Fatalf("UnregisterRange failed: %v", err)
	}
	if err := g.UnregisterRange(first); !errors.Is(err, impl.ErrRangeNotFound) {
		t.Fatalf("second unregister error = %v, want ErrRangeNotFound", err)
	}
	if err := g.UnregisterRange(999); !errors.Is(err, impl.ErrRangeNotFound) {
		t.Fatalf("unknown range error = %v, want ErrRangeNotFound", err)
	}
	if _, err := g.TriggerFault(desc, 0x1800, impl.FaultUser); !errors.Is(err, impl.ErrNoRegistration) {
		t.Fatalf("trigger on unregistered range error = %v, want ErrNoRegistration", err)
	}
	if _, err := g.TriggerFault(desc, 0x2800, impl.FaultUser); err != nil {
		t.Fatalf("trigger on surviving range failed: %v", err)
	}
	if ranges, err := g.Ranges(desc); err != nil || len(ranges) != 1 || ranges[0].ID != second {
		t.Fatalf("remaining ranges = %+v/%v, want only %d", ranges, err, second)
	}
}

func TestInheritCopiesRangesIndependently(t *testing.T) {
	g := newRegistry(8, 8, 8)
	parent := mustCreateDescriptor(t, g, "parent", true)
	parentRange := mustRegisterRange(t, g, parent, 0x1000, 0x2000, impl.FaultUser)
	child, err := g.Inherit(parent, "child")
	if err != nil {
		t.Fatalf("Inherit failed: %v", err)
	}
	childInfo, err := g.Descriptor(child)
	if err != nil {
		t.Fatalf("Descriptor(child) failed: %v", err)
	}
	if childInfo.Generation != 2 || childInfo.Ranges != 1 {
		t.Fatalf("child descriptor = %+v, want generation 2 with one range", childInfo)
	}
	childRanges, err := g.Ranges(child)
	if err != nil {
		t.Fatalf("Ranges(child) failed: %v", err)
	}
	if len(childRanges) != 1 || childRanges[0].Start != 0x1000 || childRanges[0].End != 0x2000 {
		t.Fatalf("child ranges = %+v, want copied range 0x1000..0x2000", childRanges)
	}
	if childRanges[0].ID == parentRange {
		t.Fatalf("child reused parent range identifier %d", parentRange)
	}
	if err := g.UnregisterRange(parentRange); err != nil {
		t.Fatalf("UnregisterRange(parent) failed: %v", err)
	}
	if _, err := g.TriggerFault(parent, 0x1500, impl.FaultUser); !errors.Is(err, impl.ErrNoRegistration) {
		t.Fatalf("parent trigger after unregister error = %v, want ErrNoRegistration", err)
	}
	if _, err := g.TriggerFault(child, 0x1600, impl.FaultUser); err != nil {
		t.Fatalf("child trigger after parent unregister failed: %v", err)
	}
	if _, err := g.Inherit(parent, "parent"); !errors.Is(err, impl.ErrDescriptorExists) {
		t.Fatalf("inherit with existing owner error = %v, want ErrDescriptorExists", err)
	}
	if _, err := g.Inherit(999, "orphan"); !errors.Is(err, impl.ErrDescriptorNotFound) {
		t.Fatalf("inherit from unknown parent error = %v, want ErrDescriptorNotFound", err)
	}
}

func TestStatsCountsRegistrationsAndEvents(t *testing.T) {
	g := newRegistry(8, 8, 8)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	mustRegisterRange(t, g, desc, 0x1000, 0x2000, impl.FaultUser)
	mustRegisterRange(t, g, desc, 0x2000, 0x3000, impl.FaultUser)
	event := mustTrigger(t, g, desc, 0x1800, impl.FaultUser)
	mustTrigger(t, g, desc, 0x1800, impl.FaultUser)
	if err := g.ResolveZero(event); err != nil {
		t.Fatalf("ResolveZero failed: %v", err)
	}
	mustTrigger(t, g, desc, 0x2800, impl.FaultUser)
	stats := g.Stats()
	if stats.Descriptors != 1 || stats.Ranges != 2 {
		t.Fatalf("registration stats = %+v, want one descriptor and two ranges", stats)
	}
	if stats.Events != 2 || stats.Pending != 1 || stats.Resolved != 1 || stats.Merged != 1 {
		t.Fatalf("event stats = %+v, want two events, one pending, one resolved, one merged", stats)
	}
}

func TestSnapshotRestoreResumesPendingEvent(t *testing.T) {
	g := newRegistry(8, 8, 8)
	desc := mustCreateDescriptor(t, g, "proc-a", true)
	mustRegisterRange(t, g, desc, 0x1000, 0x2000, impl.FaultUser)
	event := mustTrigger(t, g, desc, 0x1800, impl.FaultUser)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRegistry(8, 8, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	events, err := restored.Events(desc)
	if err != nil {
		t.Fatalf("Events after restore failed: %v", err)
	}
	if len(events) != 1 || events[0].ID != event || events[0].Address != 0x1800 {
		t.Fatalf("restored events = %+v, want pending event %d at 0x1800", events, event)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if err := restored.ResolveZero(event); err != nil {
		t.Fatalf("ResolveZero after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if stats := restored.Stats(); stats.Pending != 0 || stats.Resolved != 1 {
		t.Fatalf("stats changed after rejected restore: %+v", stats)
	}
}

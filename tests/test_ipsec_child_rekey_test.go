package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-ipsec-child-rekey"
)

func testRegistryConfig() impl.RegistryConfig {
	return impl.RegistryConfig{
		MaxParents:           8,
		MaxChildrenPerParent: 4,
		MaxSPIs:              16,
		MaxComparisons:       8,
	}
}

func newTestRegistry(t *testing.T) *impl.ChildSARegistry {
	t.Helper()
	return impl.NewChildSARegistry(testRegistryConfig())
}

func tcpSelector(min, max int) impl.Selector {
	return impl.Selector{Proto: "tcp", PortMin: min, PortMax: max}
}

func registerTestParent(t *testing.T, r *impl.ChildSARegistry, id string, selectors ...impl.Selector) impl.ParentSA {
	t.Helper()
	parent, err := r.RegisterParent(id, selectors)
	if err != nil {
		t.Fatalf("RegisterParent(%q) failed: %v", id, err)
	}
	return parent
}

func rekeyTestChild(t *testing.T, r *impl.ChildSARegistry, parent string, selectors ...impl.Selector) impl.ChildSA {
	t.Helper()
	child, err := r.BeginRekey(parent, selectors)
	if err != nil {
		t.Fatalf("BeginRekey(%q) failed: %v", parent, err)
	}
	return child
}

func activeTestChild(t *testing.T, r *impl.ChildSARegistry, parent string, selectors ...impl.Selector) impl.ChildSA {
	t.Helper()
	child := rekeyTestChild(t, r, parent, selectors...)
	activated, err := r.Activate(child.ID)
	if err != nil {
		t.Fatalf("Activate(%q) failed: %v", child.ID, err)
	}
	return activated
}

func TestConfigureReplacesRegistryBounds(t *testing.T) {
	r := newTestRegistry(t)
	next := impl.RegistryConfig{
		MaxParents:           16,
		MaxChildrenPerParent: 6,
		MaxSPIs:              32,
		MaxComparisons:       4,
	}
	if err := r.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := r.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	r := newTestRegistry(t)
	cases := []impl.RegistryConfig{
		{MaxParents: 0, MaxChildrenPerParent: 2, MaxSPIs: 4, MaxComparisons: 4},
		{MaxParents: 4, MaxChildrenPerParent: 0, MaxSPIs: 4, MaxComparisons: 4},
		{MaxParents: 4, MaxChildrenPerParent: 2, MaxSPIs: 0, MaxComparisons: 4},
		{MaxParents: 4, MaxChildrenPerParent: 2, MaxSPIs: 4, MaxComparisons: 0},
	}
	for i, cfg := range cases {
		if err := r.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := r.Config(); got != testRegistryConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestFreshRegistryStartsEmpty(t *testing.T) {
	r := newTestRegistry(t)
	if seq := r.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1", seq)
	}
	if n := r.Parents(); n != 0 {
		t.Fatalf("Parents() = %d, want 0", n)
	}
	if n := r.ActiveChildren(); n != 0 {
		t.Fatalf("ActiveChildren() = %d, want 0", n)
	}
	if n := r.SPIsInUse(); n != 0 {
		t.Fatalf("SPIsInUse() = %d, want 0", n)
	}
	stats := r.Stats()
	if stats.Parents != 0 || stats.Children != 0 || stats.Active != 0 || stats.SPIsInUse != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := r.Parent("parent-missing"); ok {
		t.Fatalf("Parent of a missing id reported ok")
	}
}

func TestRegisterParentRecordsSelectors(t *testing.T) {
	r := newTestRegistry(t)
	parent := registerTestParent(t, r, "parent-1", tcpSelector(400, 500), impl.Selector{Proto: "udp", PortMin: 53, PortMax: 53})
	if parent.ID != "parent-1" || parent.State != impl.ParentActive || parent.Children != 0 || len(parent.Selectors) != 2 {
		t.Fatalf("parent = %+v, want an active parent with two selectors", parent)
	}
	if parent.Selectors[0] != tcpSelector(400, 500) || parent.Selectors[1].Proto != "udp" {
		t.Fatalf("parent selectors = %+v, want the registered selectors", parent.Selectors)
	}
	stored, ok := r.Parent("parent-1")
	if !ok || stored.State != impl.ParentActive || len(stored.Selectors) != 2 {
		t.Fatalf("Parent(parent-1) = %+v/%v, want the registered parent", stored, ok)
	}
	if stats := r.Stats(); stats.Parents != 1 || stats.Children != 0 {
		t.Fatalf("Stats() = %+v, want one parent and no child", stats)
	}
}

func TestBeginRekeyAllocatesChild(t *testing.T) {
	r := newTestRegistry(t)
	registerTestParent(t, r, "parent-1", tcpSelector(400, 500))
	first := rekeyTestChild(t, r, "parent-1", tcpSelector(420, 460))
	if first.ID != "child-1" || first.Parent != "parent-1" || first.Generation != 1 || first.State != impl.ChildRekeying {
		t.Fatalf("first child = %+v, want child-1 in rekeying state", first)
	}
	if first.InboundSPI != 2 || first.OutboundSPI != 3 {
		t.Fatalf("spis = %d/%d, want 2/3", first.InboundSPI, first.OutboundSPI)
	}
	if len(first.Selectors) != 1 || first.Selectors[0] != tcpSelector(420, 460) {
		t.Fatalf("child selectors = %+v, want the narrowed selector", first.Selectors)
	}
	second := rekeyTestChild(t, r, "parent-1", tcpSelector(430, 450))
	if second.ID != "child-2" || second.Generation != 2 || second.InboundSPI != 4 || second.OutboundSPI != 5 {
		t.Fatalf("second child = %+v, want child-2 at generation 2 with spis 4/5", second)
	}
	if seq := r.Sequence(); seq != 3 {
		t.Fatalf("Sequence() = %d, want 3", seq)
	}
	if n := r.SPIsInUse(); n != 4 {
		t.Fatalf("SPIsInUse() = %d, want 4", n)
	}
	if stats := r.Stats(); stats.Children != 2 || stats.Rekeys != 2 {
		t.Fatalf("Stats() = %+v, want two rekeys", stats)
	}
}

func TestActivateRetiresPreviousChild(t *testing.T) {
	r := newTestRegistry(t)
	registerTestParent(t, r, "parent-1", tcpSelector(400, 500))
	first := activeTestChild(t, r, "parent-1", tcpSelector(420, 460))
	if first.State != impl.ChildActive {
		t.Fatalf("activated child = %+v, want active", first)
	}
	second := activeTestChild(t, r, "parent-1", tcpSelector(430, 450))
	retired, ok := r.Child(first.ID)
	if !ok || retired.State != impl.ChildRetired {
		t.Fatalf("previous child = %+v/%v, want retired", retired, ok)
	}
	if _, ok := r.LookupSPI(first.InboundSPI); ok {
		t.Fatalf("LookupSPI of a retired child reported ok")
	}
	if stored, ok := r.LookupSPI(second.InboundSPI); !ok || stored.ID != second.ID {
		t.Fatalf("LookupSPI(new) = %+v/%v, want the new child", stored, ok)
	}
	if n := r.ActiveChildren(); n != 1 {
		t.Fatalf("ActiveChildren() = %d, want 1", n)
	}
	if n := r.SPIsInUse(); n != 2 {
		t.Fatalf("SPIsInUse() = %d, want 2", n)
	}
	if stats := r.Stats(); stats.Activations != 2 || stats.Retired != 1 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want two activations and one retirement", stats)
	}
}

func TestCheckInboundMatchesNarrowedSelector(t *testing.T) {
	r := newTestRegistry(t)
	registerTestParent(t, r, "parent-1", tcpSelector(400, 500))
	child := activeTestChild(t, r, "parent-1", tcpSelector(420, 460))
	match, err := r.CheckInbound(child.InboundSPI, "tcp", 440)
	if err != nil {
		t.Fatalf("CheckInbound failed: %v", err)
	}
	if match.ChildID != child.ID || match.Parent != "parent-1" || match.SPI != child.InboundSPI || match.Proto != "tcp" || match.Port != 440 || match.Generation != 1 {
		t.Fatalf("match = %+v, want the child-1 match at port 440", match)
	}
	if _, err := r.CheckInbound(child.InboundSPI, "tcp", 470); !errors.Is(err, impl.ErrNoSelectorMatch) {
		t.Fatalf("out of range port error = %v, want ErrNoSelectorMatch", err)
	}
	if _, err := r.CheckInbound(child.InboundSPI, "udp", 440); !errors.Is(err, impl.ErrNoSelectorMatch) {
		t.Fatalf("wrong protocol error = %v, want ErrNoSelectorMatch", err)
	}
	if stats := r.Stats(); stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejected packets", stats)
	}
}

func TestBeginRekeyRejectsWidenedSelector(t *testing.T) {
	r := newTestRegistry(t)
	registerTestParent(t, r, "parent-1", tcpSelector(400, 500))
	cases := []impl.Selector{
		tcpSelector(300, 450),
		tcpSelector(450, 600),
		{Proto: "udp", PortMin: 440, PortMax: 450},
	}
	for i, selector := range cases {
		if _, err := r.BeginRekey("parent-1", []impl.Selector{selector}); !errors.Is(err, impl.ErrSelectorWiden) {
			t.Fatalf("case %d: widen error = %v, want ErrSelectorWiden", i, err)
		}
	}
	if stats := r.Stats(); stats.Rejected != 3 || stats.Children != 0 || stats.SPIsInUse != 0 {
		t.Fatalf("Stats() = %+v, want three rejections and no allocation", stats)
	}
	child := rekeyTestChild(t, r, "parent-1", tcpSelector(400, 440), tcpSelector(450, 500))
	if len(child.Selectors) != 2 || child.State != impl.ChildRekeying {
		t.Fatalf("child = %+v, want two narrowed selectors", child)
	}
}

func TestActivateRejectsRetiredChild(t *testing.T) {
	r := newTestRegistry(t)
	registerTestParent(t, r, "parent-1", tcpSelector(400, 500))
	child := activeTestChild(t, r, "parent-1", tcpSelector(420, 460))
	if _, err := r.Retire(child.ID); err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	if _, err := r.Activate(child.ID); !errors.Is(err, impl.ErrChildRetired) {
		t.Fatalf("activate of a retired child error = %v, want ErrChildRetired", err)
	}
	if _, err := r.Retire(child.ID); !errors.Is(err, impl.ErrChildRetired) {
		t.Fatalf("second retirement error = %v, want ErrChildRetired", err)
	}
	if _, err := r.Activate("child-missing"); !errors.Is(err, impl.ErrChildNotFound) {
		t.Fatalf("activate of a missing child error = %v, want ErrChildNotFound", err)
	}
	if n := r.ActiveChildren(); n != 0 {
		t.Fatalf("ActiveChildren() = %d, want 0", n)
	}
	if stats := r.Stats(); stats.Revocations != 1 || stats.Retired != 1 {
		t.Fatalf("Stats() = %+v, want one revocation", stats)
	}
}

func TestCheckInboundRejectsRetiredSPI(t *testing.T) {
	r := newTestRegistry(t)
	registerTestParent(t, r, "parent-1", tcpSelector(400, 500))
	first := activeTestChild(t, r, "parent-1", tcpSelector(420, 460))
	second := activeTestChild(t, r, "parent-1", tcpSelector(430, 450))
	if _, err := r.CheckInbound(first.InboundSPI, "tcp", 440); !errors.Is(err, impl.ErrSPIRetired) {
		t.Fatalf("retired spi error = %v, want ErrSPIRetired", err)
	}
	if _, err := r.CheckInbound(9999, "tcp", 440); !errors.Is(err, impl.ErrSPIUnknown) {
		t.Fatalf("unknown spi error = %v, want ErrSPIUnknown", err)
	}
	match, err := r.CheckInbound(second.InboundSPI, "tcp", 440)
	if err != nil {
		t.Fatalf("CheckInbound on the new child failed: %v", err)
	}
	if match.ChildID != second.ID || match.Generation != 2 {
		t.Fatalf("match = %+v, want the second generation child", match)
	}
	if stats := r.Stats(); stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejected packets", stats)
	}
}

func TestChildCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testRegistryConfig()
	cfg.MaxChildrenPerParent = 2
	r := impl.NewChildSARegistry(cfg)
	registerTestParent(t, r, "parent-1", tcpSelector(400, 500))
	first := rekeyTestChild(t, r, "parent-1", tcpSelector(420, 460))
	rekeyTestChild(t, r, "parent-1", tcpSelector(430, 450))
	if _, err := r.BeginRekey("parent-1", []impl.Selector{tcpSelector(440, 450)}); !errors.Is(err, impl.ErrChildCap) {
		t.Fatalf("over child capacity error = %v, want ErrChildCap", err)
	}
	if n := r.ChildCount("parent-1"); n != 2 {
		t.Fatalf("ChildCount = %d, want 2", n)
	}
	if _, err := r.Activate(first.ID); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	if _, err := r.Retire(first.ID); err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	third := rekeyTestChild(t, r, "parent-1", tcpSelector(440, 450))
	if third.ID != "child-3" {
		t.Fatalf("third child = %+v, want child-3", third)
	}
	if n := r.ChildCount("parent-1"); n != 2 {
		t.Fatalf("ChildCount = %d, want 2 live children", n)
	}
	if stats := r.Stats(); stats.Children != 2 || stats.Retired != 1 {
		t.Fatalf("Stats() = %+v, want two live and one retired child", stats)
	}
}

func TestSPICapacityEnforcedAndReleased(t *testing.T) {
	cfg := testRegistryConfig()
	cfg.MaxSPIs = 2
	r := impl.NewChildSARegistry(cfg)
	registerTestParent(t, r, "parent-1", tcpSelector(400, 500))
	first := rekeyTestChild(t, r, "parent-1", tcpSelector(420, 460))
	if _, err := r.BeginRekey("parent-1", []impl.Selector{tcpSelector(430, 450)}); !errors.Is(err, impl.ErrSPICap) {
		t.Fatalf("over spi capacity error = %v, want ErrSPICap", err)
	}
	if n := r.SPIsInUse(); n != 2 {
		t.Fatalf("SPIsInUse() = %d, want 2", n)
	}
	if _, err := r.Activate(first.ID); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	if _, err := r.Retire(first.ID); err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	second := rekeyTestChild(t, r, "parent-1", tcpSelector(430, 450))
	if second.InboundSPI != 4 || second.OutboundSPI != 5 {
		t.Fatalf("second child spis = %d/%d, want 4/5", second.InboundSPI, second.OutboundSPI)
	}
	if n := r.SPIsInUse(); n != 2 {
		t.Fatalf("SPIsInUse() = %d, want 2 after release", n)
	}
}

func TestSnapshotCarriesSelectorsAndSPIs(t *testing.T) {
	r := newTestRegistry(t)
	registerTestParent(t, r, "parent-1", tcpSelector(400, 500), impl.Selector{Proto: "udp", PortMin: 53, PortMax: 53})
	child := activeTestChild(t, r, "parent-1", tcpSelector(420, 460))
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewChildSARegistry(impl.RegistryConfig{
		MaxParents:           32,
		MaxChildrenPerParent: 8,
		MaxSPIs:              64,
		MaxComparisons:       8,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != testRegistryConfig() {
		t.Fatalf("restored config = %+v, want the saved bounds", got)
	}
	parent, ok := restored.Parent("parent-1")
	if !ok || len(parent.Selectors) != 2 || parent.Children != 1 {
		t.Fatalf("restored parent = %+v/%v, want two selectors and one child", parent, ok)
	}
	stored, ok := restored.Child(child.ID)
	if !ok || stored.State != impl.ChildActive || stored.InboundSPI != child.InboundSPI || len(stored.Selectors) != 1 {
		t.Fatalf("restored child = %+v/%v, want the active child", stored, ok)
	}
	match, err := restored.CheckInbound(child.InboundSPI, "tcp", 440)
	if err != nil {
		t.Fatalf("CheckInbound after restore failed: %v", err)
	}
	if match.ChildID != child.ID || match.Generation != 1 {
		t.Fatalf("match = %+v, want the restored child", match)
	}
	next := activeTestChild(t, restored, "parent-1", tcpSelector(430, 450))
	if next.ID != "child-2" || next.Generation != 2 {
		t.Fatalf("child after restore = %+v, want child-2", next)
	}
	if _, err := restored.CheckInbound(child.InboundSPI, "tcp", 440); !errors.Is(err, impl.ErrSPIRetired) {
		t.Fatalf("old spi after rekey error = %v, want ErrSPIRetired", err)
	}
	if stats := restored.Stats(); stats.Activations != 2 || stats.Retired != 1 {
		t.Fatalf("Stats() = %+v, want two activations and one retirement", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newTestRegistry(t)
	registerTestParent(t, r, "parent-1", tcpSelector(400, 500))
	child := activeTestChild(t, r, "parent-1", tcpSelector(420, 460))
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	stored, ok := r.Child(child.ID)
	if !ok || stored.State != impl.ChildActive || stored.InboundSPI != child.InboundSPI {
		t.Fatalf("child after rejected restores = %+v/%v, want it untouched", stored, ok)
	}
	if _, err := r.CheckInbound(child.InboundSPI, "tcp", 440); err != nil {
		t.Fatalf("CheckInbound after rejected restores failed: %v", err)
	}
	if n := r.ActiveChildren(); n != 1 {
		t.Fatalf("ActiveChildren() = %d, want 1", n)
	}
}

func TestConcurrentRekeysForDistinctParents(t *testing.T) {
	cfg := testRegistryConfig()
	cfg.MaxParents = 16
	r := impl.NewChildSARegistry(cfg)
	const workers = 8
	children := make([]impl.ChildSA, workers)
	for i := 0; i < workers; i++ {
		parent := fmt.Sprintf("parent-%02d", i)
		registerTestParent(t, r, parent, tcpSelector(400, 500))
		children[i] = rekeyTestChild(t, r, parent, tcpSelector(420+i, 460))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = r.Activate(children[i].ID)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("activation %d failed: %v", i, err)
		}
	}
	if n := r.ActiveChildren(); n != workers {
		t.Fatalf("ActiveChildren() = %d, want %d", n, workers)
	}
	for i := 0; i < workers; i++ {
		stored, ok := r.LookupSPI(children[i].InboundSPI)
		if !ok || stored.ID != children[i].ID {
			t.Fatalf("child %d not active after concurrent activations", i)
		}
	}
	if stats := r.Stats(); stats.Activations != workers {
		t.Fatalf("Stats() = %+v, want %d activations", stats, workers)
	}
}

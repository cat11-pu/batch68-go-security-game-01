package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch68-go-safety-sys-12"
)

func chainConfig() impl.ChainConfig {
	return impl.ChainConfig{
		MaxDomains:   8,
		MaxDepth:     4,
		MaxRules:     8,
		MaxPortRules: 8,
		BaselinePaths: []impl.PathRule{
			{Path: "/srv", Access: impl.PathRead | impl.PathWrite | impl.PathExecute},
			{Path: "/var", Access: impl.PathRead},
		},
		BaselinePorts: []impl.PortRule{
			{Start: 8000, End: 9000, Access: impl.PortBind | impl.PortConnect},
		},
	}
}

func newChain(t *testing.T) *impl.LandlockPortDomainChain {
	t.Helper()
	c := impl.NewLandlockPortDomainChain(chainConfig())
	if c == nil {
		t.Fatal("NewLandlockPortDomainChain returned nil")
	}
	return c
}

func mustFork(t *testing.T, c *impl.LandlockPortDomainChain, parent, child string) impl.Domain {
	t.Helper()
	d, err := c.Fork(parent, child)
	if err != nil {
		t.Fatalf("Fork(%q, %q) failed: %v", parent, child, err)
	}
	return d
}

func mustApply(t *testing.T, c *impl.LandlockPortDomainChain, id string) impl.Domain {
	t.Helper()
	d, err := c.Apply(id)
	if err != nil {
		t.Fatalf("Apply(%q) failed: %v", id, err)
	}
	return d
}

func TestConfigDefaultsAndRootBaseline(t *testing.T) {
	c := impl.NewLandlockPortDomainChain(impl.ChainConfig{})
	cfg := c.Config()
	if cfg.MaxDomains != 32 || cfg.MaxDepth != 8 || cfg.MaxRules != 16 || cfg.MaxPortRules != 16 {
		t.Fatalf("default limits = %+v, want 32/8/16/16", cfg)
	}
	root := c.Root()
	if root.ID != impl.RootDomainID || root.Stage != impl.DomainApplied || root.Depth != 0 {
		t.Fatalf("root = %+v, want an applied depth-zero root", root)
	}
	if got, err := c.EffectivePath(impl.RootDomainID, "/etc/hosts"); err != nil || got != impl.PathAccessAll {
		t.Fatalf("root effective path = %#x/%v, want all bits", got, err)
	}
	if got, err := c.EffectivePort(impl.RootDomainID, 443); err != nil || got != impl.PortAccessAll {
		t.Fatalf("root effective port = %#x/%v, want all bits", got, err)
	}
}

func TestForkInheritsParentEffectiveRules(t *testing.T) {
	c := newChain(t)
	if got, err := c.EffectivePath(impl.RootDomainID, "/srv/app"); err != nil || got != impl.PathRead|impl.PathWrite|impl.PathExecute {
		t.Fatalf("root path = %#x/%v, want inherited bits", got, err)
	}
	web := mustFork(t, c, impl.RootDomainID, "web")
	if web.Stage != impl.DomainPending || web.Depth != 1 || !web.Inherited || web.ParentID != impl.RootDomainID {
		t.Fatalf("web = %+v, want a pending inherited depth-one domain", web)
	}
	if _, err := c.EffectivePath("web", "/srv/app"); !errors.Is(err, impl.ErrDomainPending) {
		t.Fatalf("pending effective path error = %v, want ErrDomainPending", err)
	}
	mustApply(t, c, "web")
	if got, err := c.EffectivePath("web", "/srv/app"); err != nil || got != impl.PathRead|impl.PathWrite|impl.PathExecute {
		t.Fatalf("web path = %#x/%v, want inherited bits", got, err)
	}
	if got, err := c.EffectivePort("web", 8080); err != nil || got != impl.PortBind|impl.PortConnect {
		t.Fatalf("web port = %#x/%v, want inherited port bits", got, err)
	}
	if got, err := c.EffectivePath("web", "/etc/passwd"); err != nil || got != 0 {
		t.Fatalf("uncovered path = %#x/%v, want zero access", got, err)
	}
}

func TestAddPathRuleTightensAndMerges(t *testing.T) {
	c := newChain(t)
	mustFork(t, c, impl.RootDomainID, "web")
	if err := c.AddPathRule("web", "/srv/static", impl.PathRead|impl.PathExecute); err != nil {
		t.Fatalf("first narrowing failed: %v", err)
	}
	if err := c.AddPathRule("web", "/srv/static", impl.PathRead); err != nil {
		t.Fatalf("second narrowing failed: %v", err)
	}
	mustApply(t, c, "web")
	if got, err := c.EffectivePath("web", "/srv/static/app.js"); err != nil || got != impl.PathRead {
		t.Fatalf("narrowed path = %#x/%v, want read only", got, err)
	}
	if got, err := c.EffectivePath("web", "/srv/app"); err != nil || got != impl.PathRead|impl.PathWrite|impl.PathExecute {
		t.Fatalf("sibling path = %#x/%v, want inherited bits", got, err)
	}
	merged, err := impl.MergePathRules(
		[]impl.PathRule{{Path: "/srv", Access: impl.PathRead | impl.PathWrite | impl.PathExecute}},
		[]impl.PathRule{{Path: "/srv", Access: impl.PathRead}, {Path: "/srv/static", Access: impl.PathRead}},
	)
	if err != nil {
		t.Fatalf("MergePathRules failed: %v", err)
	}
	if len(merged) != 2 || merged[0].Path != "/srv" || merged[0].Access != impl.PathRead ||
		merged[1].Path != "/srv/static" || merged[1].Access != impl.PathRead {
		t.Fatalf("merged path rules = %+v, want ordered narrowed rules", merged)
	}
}

func TestAddPathRuleValidation(t *testing.T) {
	c := newChain(t)
	mustFork(t, c, impl.RootDomainID, "web")
	cases := []struct {
		path   string
		access impl.PathAccess
		want   error
	}{
		{"srv/data", impl.PathRead, impl.ErrInvalidPath},
		{"", impl.PathRead, impl.ErrInvalidPath},
		{"/srv/../etc", impl.PathRead, impl.ErrInvalidPath},
		{"/srv//data", impl.PathRead, impl.ErrInvalidPath},
		{"/srv/data", 0, impl.ErrInvalidRequest},
	}
	for _, tc := range cases {
		if err := c.AddPathRule("web", tc.path, tc.access); !errors.Is(err, tc.want) {
			t.Fatalf("AddPathRule(%q, %#x) error = %v, want %v", tc.path, tc.access, err, tc.want)
		}
	}
	if stats := c.Stats(); stats.Rejected != len(cases) {
		t.Fatalf("rejected = %d, want %d", stats.Rejected, len(cases))
	}
}

func TestAddPathRuleWideningDenied(t *testing.T) {
	cfg := chainConfig()
	cfg.BaselinePaths = []impl.PathRule{{Path: "/srv", Access: impl.PathRead | impl.PathExecute}}
	c := impl.NewLandlockPortDomainChain(cfg)
	mustFork(t, c, impl.RootDomainID, "web")
	if err := c.AddPathRule("web", "/srv/data", impl.PathWrite); !errors.Is(err, impl.ErrWideningDenied) {
		t.Fatalf("write under read-only parent error = %v, want ErrWideningDenied", err)
	}
	if err := c.AddPathRule("web", "/etc", impl.PathRead); !errors.Is(err, impl.ErrWideningDenied) {
		t.Fatalf("uncovered path error = %v, want ErrWideningDenied", err)
	}
	if err := c.AddPathRule("web", "/srv/data", impl.PathRead); err != nil {
		t.Fatalf("valid narrowing failed: %v", err)
	}
	if err := c.AddPathRule("web", "/srv/data", impl.PathRead|impl.PathExecute); !errors.Is(err, impl.ErrWideningDenied) {
		t.Fatalf("re-expanding narrowed path error = %v, want ErrWideningDenied", err)
	}
	mustApply(t, c, "web")
	if got, err := c.EffectivePath("web", "/srv/data/log"); err != nil || got != impl.PathRead {
		t.Fatalf("effective path = %#x/%v, want read only", got, err)
	}
	if stats := c.Stats(); stats.Rejected != 3 {
		t.Fatalf("rejected = %d, want 3", stats.Rejected)
	}
}

func TestDuplicatePathRuleRejected(t *testing.T) {
	c := newChain(t)
	mustFork(t, c, impl.RootDomainID, "web")
	if err := c.AddPathRule("web", "/srv/static", impl.PathRead); err != nil {
		t.Fatalf("initial rule failed: %v", err)
	}
	if err := c.AddPathRule("web", "/srv/static", impl.PathRead); !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("exact duplicate error = %v, want ErrDuplicateRule", err)
	}
	if err := c.AddPathRule("web", "/srv/static", impl.PathRead|impl.PathWrite); !errors.Is(err, impl.ErrWideningDenied) {
		t.Fatalf("widened duplicate error = %v, want ErrWideningDenied", err)
	}
	if err := c.AddPathRule("web", "/srv/./static", impl.PathRead); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("non-clean duplicate error = %v, want ErrInvalidPath", err)
	}
	mustApply(t, c, "web")
	if got, err := c.EffectivePath("web", "/srv/static/a"); err != nil || got != impl.PathRead {
		t.Fatalf("effective path = %#x/%v, want read", got, err)
	}
	if stats := c.Stats(); stats.Rejected != 3 {
		t.Fatalf("rejected = %d, want 3", stats.Rejected)
	}
}

func TestPortRuleSplitAndMerge(t *testing.T) {
	c := newChain(t)
	mustFork(t, c, impl.RootDomainID, "web")
	if err := c.AddPortRule("web", 8080, 8090, impl.PortBind); err != nil {
		t.Fatalf("first port narrowing failed: %v", err)
	}
	if err := c.AddPortRule("web", 8091, 8095, impl.PortBind); err != nil {
		t.Fatalf("second port narrowing failed: %v", err)
	}
	mustApply(t, c, "web")
	checks := []struct {
		port int
		want impl.PortAccess
	}{
		{8079, impl.PortBind | impl.PortConnect},
		{8080, impl.PortBind},
		{8095, impl.PortBind},
		{8096, impl.PortBind | impl.PortConnect},
		{80, 0},
	}
	for _, tc := range checks {
		got, err := c.EffectivePort("web", tc.port)
		if err != nil || got != tc.want {
			t.Fatalf("EffectivePort(%d) = %#x/%v, want %#x", tc.port, got, err, tc.want)
		}
	}
	if _, err := c.EffectivePort("web", 65536); !errors.Is(err, impl.ErrInvalidPort) {
		t.Fatalf("out-of-range port query error = %v, want ErrInvalidPort", err)
	}
	merged, err := impl.MergePortRules(
		[]impl.PortRule{{Start: 8000, End: 9000, Access: impl.PortBind | impl.PortConnect}},
		[]impl.PortRule{{Start: 8080, End: 8095, Access: impl.PortBind}},
	)
	if err != nil {
		t.Fatalf("MergePortRules failed: %v", err)
	}
	want := []impl.PortRule{
		{Start: 8000, End: 8079, Access: impl.PortBind | impl.PortConnect},
		{Start: 8080, End: 8095, Access: impl.PortBind},
		{Start: 8096, End: 9000, Access: impl.PortBind | impl.PortConnect},
	}
	if !reflect.DeepEqual(merged, want) {
		t.Fatalf("merged port rules = %+v, want %+v", merged, want)
	}
}

func TestPortRuleValidationAndWidening(t *testing.T) {
	c := newChain(t)
	mustFork(t, c, impl.RootDomainID, "web")
	cases := []struct {
		start, end int
		access     impl.PortAccess
		want       error
	}{
		{0, 10, impl.PortBind, impl.ErrInvalidPort},
		{9000, 8999, impl.PortBind, impl.ErrInvalidPort},
		{65535, 65536, impl.PortBind, impl.ErrInvalidPort},
		{7000, 7100, impl.PortBind, impl.ErrWideningDenied},
	}
	for _, tc := range cases {
		if err := c.AddPortRule("web", tc.start, tc.end, tc.access); !errors.Is(err, tc.want) {
			t.Fatalf("AddPortRule(%d, %d) error = %v, want %v", tc.start, tc.end, err, tc.want)
		}
	}
	if err := c.AddPortRule("web", 8000, 9000, impl.PortBind); err != nil {
		t.Fatalf("valid narrowing failed: %v", err)
	}
	if err := c.AddPortRule("web", 8000, 9000, impl.PortBind|impl.PortConnect); !errors.Is(err, impl.ErrWideningDenied) {
		t.Fatalf("re-widening error = %v, want ErrWideningDenied", err)
	}
	mustApply(t, c, "web")
	if got, err := c.EffectivePort("web", 8500); err != nil || got != impl.PortBind {
		t.Fatalf("effective port = %#x/%v, want bind only", got, err)
	}
	if stats := c.Stats(); stats.Rejected != 5 {
		t.Fatalf("rejected = %d, want 5", stats.Rejected)
	}
}

func TestConcurrentApplyLinearizes(t *testing.T) {
	c := newChain(t)
	mustFork(t, c, impl.RootDomainID, "web")
	if err := c.AddPathRule("web", "/srv/static", impl.PathRead); err != nil {
		t.Fatalf("rule failed: %v", err)
	}
	const workers = 32
	var success int32
	var already int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := c.Apply("web")
			switch {
			case err == nil:
				atomic.AddInt32(&success, 1)
			case errors.Is(err, impl.ErrDomainApplied):
				atomic.AddInt32(&already, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if success != 1 || already != workers-1 {
		t.Fatalf("apply results = success %d already %d, want 1/%d", success, already, workers-1)
	}
	if stats := c.Stats(); stats.Applied != 2 {
		t.Fatalf("applied = %d, want root plus web", stats.Applied)
	}
}

func TestExecSealsRulesAndInherits(t *testing.T) {
	c := newChain(t)
	mustFork(t, c, impl.RootDomainID, "web")
	if err := c.AddPathRule("web", "/srv/static", impl.PathRead); err != nil {
		t.Fatalf("rule failed: %v", err)
	}
	mustApply(t, c, "web")
	if _, err := c.Exec("web"); err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if d, ok := c.Domain("web"); !ok || d.Stage != impl.DomainExec {
		t.Fatalf("web = %+v/%v, want exec stage", d, ok)
	}
	if err := c.AddPathRule("web", "/srv/data", impl.PathRead); !errors.Is(err, impl.ErrDomainSealed) {
		t.Fatalf("post-exec rule error = %v, want ErrDomainSealed", err)
	}
	if _, err := c.Exec("web"); !errors.Is(err, impl.ErrDomainApplied) {
		t.Fatalf("second exec error = %v, want ErrDomainApplied", err)
	}
	worker := mustFork(t, c, "web", "worker")
	if worker.Stage != impl.DomainPending || !worker.Inherited {
		t.Fatalf("worker = %+v, want pending inherited child", worker)
	}
	mustApply(t, c, "worker")
	if got, err := c.EffectivePath("worker", "/srv/static/app"); err != nil || got != impl.PathRead {
		t.Fatalf("worker path = %#x/%v, want inherited read", got, err)
	}
	mustFork(t, c, impl.RootDomainID, "late")
	if _, err := c.Exec("late"); !errors.Is(err, impl.ErrDomainPending) {
		t.Fatalf("exec pending error = %v, want ErrDomainPending", err)
	}
}

func TestDepthAndDomainLimits(t *testing.T) {
	cfg := chainConfig()
	cfg.MaxDepth = 2
	cfg.MaxDomains = 4
	c := impl.NewLandlockPortDomainChain(cfg)
	mustFork(t, c, impl.RootDomainID, "a")
	mustFork(t, c, "a", "b")
	if _, err := c.Fork("b", "c"); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("too deep fork error = %v, want ErrDepthLimit", err)
	}
	mustFork(t, c, impl.RootDomainID, "x")
	if _, err := c.Fork("x", "y"); !errors.Is(err, impl.ErrDomainLimit) {
		t.Fatalf("too many domains error = %v, want ErrDomainLimit", err)
	}
	if got := len(c.Domains()); got != 4 {
		t.Fatalf("domains = %d, want 4", got)
	}
	if stats := c.Stats(); stats.Domains != 4 || stats.Forks != 3 {
		t.Fatalf("stats = %+v, want 4 domains and 3 forks", stats)
	}
}

func TestRuleAndPortRuleLimits(t *testing.T) {
	cfg := chainConfig()
	cfg.MaxRules = 3
	cfg.MaxPortRules = 3
	c := impl.NewLandlockPortDomainChain(cfg)
	mustFork(t, c, impl.RootDomainID, "web")
	if err := c.AddPathRule("web", "/srv/a", impl.PathRead); err != nil {
		t.Fatalf("first extra rule failed: %v", err)
	}
	if err := c.AddPathRule("web", "/srv/b", impl.PathRead); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("path rule limit error = %v, want ErrRuleLimit", err)
	}
	if err := c.AddPortRule("web", 8500, 8510, impl.PortBind); err != nil {
		t.Fatalf("port split failed: %v", err)
	}
	if err := c.AddPortRule("web", 8600, 8610, impl.PortBind); !errors.Is(err, impl.ErrPortLimit) {
		t.Fatalf("port rule limit error = %v, want ErrPortLimit", err)
	}
	mustApply(t, c, "web")
	if got, err := c.EffectivePort("web", 8505); err != nil || got != impl.PortBind {
		t.Fatalf("accepted split port = %#x/%v, want bind", got, err)
	}
	if got, err := c.EffectivePort("web", 8605); err != nil || got != impl.PortBind|impl.PortConnect {
		t.Fatalf("rejected split port = %#x/%v, want unchanged access", got, err)
	}
	if stats := c.Stats(); stats.Rejected != 2 {
		t.Fatalf("rejected = %d, want 2", stats.Rejected)
	}
}

func TestDomainLookupAndStateErrors(t *testing.T) {
	c := newChain(t)
	mustFork(t, c, impl.RootDomainID, "web")
	if _, err := c.EffectivePath("web", "/srv"); !errors.Is(err, impl.ErrDomainPending) {
		t.Fatalf("pending query error = %v, want ErrDomainPending", err)
	}
	if _, err := c.Fork("web", "db"); !errors.Is(err, impl.ErrDomainPending) {
		t.Fatalf("fork from pending error = %v, want ErrDomainPending", err)
	}
	if _, err := c.Apply("nope"); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("apply unknown error = %v, want ErrUnknownDomain", err)
	}
	if err := c.AddPathRule("nope", "/srv", impl.PathRead); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("rule on unknown error = %v, want ErrUnknownDomain", err)
	}
	if _, err := c.Fork("nope", "x"); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("fork from unknown error = %v, want ErrUnknownDomain", err)
	}
	if _, err := c.Fork(impl.RootDomainID, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty child id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Fork(impl.RootDomainID, "web"); !errors.Is(err, impl.ErrDuplicateDomain) {
		t.Fatalf("duplicate domain error = %v, want ErrDuplicateDomain", err)
	}
	if err := c.AddPathRule("web", "/srv/data", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero access error = %v, want ErrInvalidRequest", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newChain(t)
	mustFork(t, c, impl.RootDomainID, "web")
	if err := c.AddPathRule("web", "/srv/static", impl.PathRead); err != nil {
		t.Fatalf("web path rule failed: %v", err)
	}
	if err := c.AddPortRule("web", 8080, 8090, impl.PortBind); err != nil {
		t.Fatalf("web port rule failed: %v", err)
	}
	mustApply(t, c, "web")
	mustFork(t, c, "web", "worker")
	if err := c.AddPathRule("worker", "/srv/static/app", impl.PathRead); err != nil {
		t.Fatalf("worker path rule failed: %v", err)
	}
	mustApply(t, c, "worker")
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	target := impl.NewLandlockPortDomainChain(chainConfig())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(target.Domains(), c.Domains()) {
		t.Fatalf("restored domains = %+v, want %+v", target.Domains(), c.Domains())
	}
	if target.Stats() != c.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", target.Stats(), c.Stats())
	}
	if got, err := target.EffectivePath("worker", "/srv/static/app"); err != nil || got != impl.PathRead {
		t.Fatalf("restored worker path = %#x/%v, want read", got, err)
	}
	if got, err := target.EffectivePort("web", 8085); err != nil || got != impl.PortBind {
		t.Fatalf("restored web port = %#x/%v, want bind", got, err)
	}
	before := target.Domains()
	if err := target.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(target.Domains(), before) {
		t.Fatalf("domains changed after failed restore: %+v -> %+v", before, target.Domains())
	}
	if target.Stats() != c.Stats() {
		t.Fatalf("stats changed after failed restore: %+v -> %+v", c.Stats(), target.Stats())
	}
	if err := target.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := target.Snapshot(); err != nil {
		t.Fatalf("snapshot after failed restore failed: %v", err)
	}
	if err := target.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := target.Snapshot(); !errors.Is(err, impl.ErrChainClosed) {
		t.Fatalf("snapshot after close error = %v, want ErrChainClosed", err)
	}
}

func TestConcurrentForkUniqueSequences(t *testing.T) {
	c := newChain(t)
	const workers = 8
	var success int32
	seqs := make([]uint64, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			d, err := c.Fork(impl.RootDomainID, fmt.Sprintf("child-%02d", i))
			if err == nil {
				atomic.AddInt32(&success, 1)
				seqs[i] = d.Sequence
			} else {
				errs[i] = err
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if success != workers {
		t.Fatalf("successful forks = %d, want %d (errors %v)", success, workers, errs)
	}
	seen := make(map[uint64]bool, workers)
	for _, seq := range seqs {
		if seq == 0 {
			t.Fatalf("zero sequence in %v", seqs)
		}
		if seen[seq] {
			t.Fatalf("duplicate sequence %d", seq)
		}
		seen[seq] = true
	}
	if stats := c.Stats(); stats.Forks != workers || stats.Domains != workers+1 {
		t.Fatalf("stats = %+v, want %d forks and %d domains", stats, workers, workers+1)
	}
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("child-%02d", i)
		if d, ok := c.Domain(id); !ok || d.Stage != impl.DomainPending || !d.Inherited {
			t.Fatalf("child %s = %+v/%v, want pending inherited domain", id, d, ok)
		}
	}
}

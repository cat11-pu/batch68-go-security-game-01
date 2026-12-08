package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-vuln-09"
)

func baseMixedConfig() impl.GateConfig {
	return impl.GateConfig{
		MaxDocuments:    4,
		MaxSubresources: 32,
		MaxUpgrades:     4,
		MaxRedirects:    2,
	}
}

func newMixedGate(cfg impl.GateConfig) *impl.MixedContentGate {
	return impl.NewMixedContentGate(cfg)
}

func publishMixedPolicy(t *testing.T, g *impl.MixedContentGate) string {
	t.Helper()
	gen, err := g.ApplyPolicy(impl.PolicyRules{
		Active:     []impl.ResourceKind{impl.KindScript, impl.KindStyle, impl.KindFrame},
		Upgradable: []impl.ResourceKind{impl.KindImage, impl.KindAudio, impl.KindVideo},
	})
	if err != nil {
		t.Fatalf("ApplyPolicy failed: %v", err)
	}
	if gen == "" {
		t.Fatal("ApplyPolicy returned an empty generation")
	}
	return gen
}

func mustBeginDocument(t *testing.T, g *impl.MixedContentGate, docID string) string {
	t.Helper()
	gen, err := g.BeginDocument(docID, "https://app.test/index.html")
	if err != nil {
		t.Fatalf("BeginDocument(%q) failed: %v", docID, err)
	}
	return gen
}

func TestApplyPolicyValidation(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	if _, err := g.ApplyPolicy(impl.PolicyRules{}); !errors.Is(err, impl.ErrPolicyEmpty) {
		t.Fatalf("empty policy error = %v, want ErrPolicyEmpty", err)
	}
	gen := publishMixedPolicy(t, g)
	if got := g.PolicyGeneration(); got != gen {
		t.Fatalf("PolicyGeneration = %q, want %q", got, gen)
	}
}

func TestBeginDocumentValidation(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	gen := publishMixedPolicy(t, g)
	if _, err := g.BeginDocument("", "https://app.test/index.html"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank doc id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.BeginDocument("doc-1", "http://app.test/index.html"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("plaintext origin error = %v, want ErrInvalidRequest", err)
	}
	docGen := mustBeginDocument(t, g, "doc-1")
	if docGen != gen {
		t.Fatalf("document policy generation = %q, want %q", docGen, gen)
	}
	if _, err := g.BeginDocument("doc-1", "https://app.test/other.html"); !errors.Is(err, impl.ErrDocExists) {
		t.Fatalf("duplicate document error = %v, want ErrDocExists", err)
	}
}

func TestBeginDocumentBudget(t *testing.T) {
	cfg := baseMixedConfig()
	cfg.MaxDocuments = 1
	g := newMixedGate(cfg)
	publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	if _, err := g.BeginDocument("doc-2", "https://app.test/two.html"); !errors.Is(err, impl.ErrDocBudget) {
		t.Fatalf("second document error = %v, want ErrDocBudget", err)
	}
}

func TestDocumentLifecycle(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	publishMixedPolicy(t, g)
	if _, err := g.Load(impl.SubresourceRequest{DocID: "ghost", URL: "https://cdn.test/a.png", Kind: impl.KindImage}); !errors.Is(err, impl.ErrDocUnknown) {
		t.Fatalf("unknown document load error = %v, want ErrDocUnknown", err)
	}
	mustBeginDocument(t, g, "doc-1")
	if err := g.CloseDocument("doc-1"); err != nil {
		t.Fatalf("CloseDocument failed: %v", err)
	}
	if err := g.CloseDocument("doc-1"); !errors.Is(err, impl.ErrDocClosed) {
		t.Fatalf("second close error = %v, want ErrDocClosed", err)
	}
	if _, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: "https://cdn.test/a.png", Kind: impl.KindImage}); !errors.Is(err, impl.ErrDocClosed) {
		t.Fatalf("load after close error = %v, want ErrDocClosed", err)
	}
}

func TestActiveStyleBlocked(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	res, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: "http://cdn.test/theme.css", Kind: impl.KindStyle})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if res.Allowed || !res.Blocked || res.Reason != "active-content" {
		t.Fatalf("plaintext style result = %+v, want it blocked as active content", res)
	}
	if res.FinalURL != "http://cdn.test/theme.css" {
		t.Fatalf("blocked style final URL = %q, want the original URL", res.FinalURL)
	}
	if stats := g.Stats(); stats.Blocked != 1 {
		t.Fatalf("blocked = %d, want 1", stats.Blocked)
	}
}

func TestImageUpgraded(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	res, err := g.Load(impl.SubresourceRequest{
		DocID:            "doc-1",
		URL:              "http://cdn.test/pixel.png",
		Kind:             impl.KindImage,
		UpgradeSupported: true,
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !res.Allowed || !res.Upgraded || res.Blocked {
		t.Fatalf("upgradable image result = %+v, want it allowed after the upgrade", res)
	}
	if res.FinalURL != "https://cdn.test/pixel.png" {
		t.Fatalf("upgraded final URL = %q, want the secure form", res.FinalURL)
	}
	if stats := g.Stats(); stats.Upgraded != 1 || stats.Allowed != 1 {
		t.Fatalf("stats = %+v, want one upgrade and one allowed load", stats)
	}
}

func TestRedirectBudget(t *testing.T) {
	cfg := baseMixedConfig()
	cfg.MaxRedirects = 2
	g := newMixedGate(cfg)
	publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	_, err := g.Load(impl.SubresourceRequest{
		DocID:     "doc-1",
		URL:       "https://cdn.test/start.png",
		Kind:      impl.KindImage,
		Redirects: []string{"https://cdn.test/hop-1.png", "https://cdn.test/hop-2.png", "https://cdn.test/hop-3.png"},
	})
	if !errors.Is(err, impl.ErrRedirectBudget) {
		t.Fatalf("redirect over budget error = %v, want ErrRedirectBudget", err)
	}
}

func TestUpgradeBudget(t *testing.T) {
	cfg := baseMixedConfig()
	cfg.MaxUpgrades = 2
	g := newMixedGate(cfg)
	publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	for i := 0; i < 2; i++ {
		url := []string{"http://cdn.test/one.png", "http://cdn.test/two.png"}[i]
		if _, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: url, Kind: impl.KindImage, UpgradeSupported: true}); err != nil {
			t.Fatalf("upgrade %d failed: %v", i+1, err)
		}
	}
	if _, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: "http://cdn.test/three.png", Kind: impl.KindImage, UpgradeSupported: true}); !errors.Is(err, impl.ErrUpgradeBudget) {
		t.Fatalf("third upgrade error = %v, want ErrUpgradeBudget", err)
	}
}

func TestSubresourceBudget(t *testing.T) {
	cfg := baseMixedConfig()
	cfg.MaxSubresources = 3
	g := newMixedGate(cfg)
	publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	for i := 0; i < 3; i++ {
		url := []string{"https://cdn.test/1.png", "https://cdn.test/2.png", "https://cdn.test/3.png"}[i]
		if _, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: url, Kind: impl.KindImage}); err != nil {
			t.Fatalf("load %d failed: %v", i+1, err)
		}
	}
	if _, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: "https://cdn.test/4.png", Kind: impl.KindImage}); !errors.Is(err, impl.ErrSubresourceBudget) {
		t.Fatalf("fourth load error = %v, want ErrSubresourceBudget", err)
	}
}

func TestReportOnlyRecordsViolation(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	if err := g.SetReportOnly(true); err != nil {
		t.Fatalf("SetReportOnly failed: %v", err)
	}
	res, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: "http://cdn.test/theme.css", Kind: impl.KindStyle})
	if err != nil {
		t.Fatalf("report only load failed: %v", err)
	}
	if !res.Allowed || res.Blocked {
		t.Fatalf("report only result = %+v, want the allow verdict unchanged", res)
	}
	if violations := g.Violations(); len(violations) != 1 || violations[0].Kind != impl.KindStyle {
		t.Fatalf("violations = %+v, want one style violation", violations)
	}
	if err := g.SetReportOnly(false); err != nil {
		t.Fatalf("SetReportOnly failed: %v", err)
	}
	blocked, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: "http://cdn.test/frame.html", Kind: impl.KindFrame})
	if err != nil {
		t.Fatalf("enforcing load failed: %v", err)
	}
	if !blocked.Blocked || blocked.Allowed {
		t.Fatalf("enforcing result = %+v, want the frame blocked", blocked)
	}
}

func TestPolicySnapshotBoundToDocument(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	first, err := g.ApplyPolicy(impl.PolicyRules{
		Active:     []impl.ResourceKind{impl.KindScript},
		Upgradable: []impl.ResourceKind{impl.KindImage},
	})
	if err != nil {
		t.Fatalf("first ApplyPolicy failed: %v", err)
	}
	mustBeginDocument(t, g, "doc-1")
	second, err := g.ApplyPolicy(impl.PolicyRules{
		Active:     []impl.ResourceKind{impl.KindImage},
		Upgradable: []impl.ResourceKind{impl.KindScript},
	})
	if err != nil {
		t.Fatalf("second ApplyPolicy failed: %v", err)
	}
	if second == first {
		t.Fatalf("policy generation did not advance: %q", second)
	}
	res, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: "http://cdn.test/a.png", Kind: impl.KindImage, UpgradeSupported: true})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !res.Allowed || !res.Upgraded || res.PolicyGen != first {
		t.Fatalf("document load result = %+v, want the first policy generation to apply", res)
	}
}

func TestDecisionsOrderAndStats(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	urls := []string{"http://cdn.test/theme.css", "https://cdn.test/a.png", "https://app.test/frame.html"}
	kinds := []impl.ResourceKind{impl.KindStyle, impl.KindImage, impl.KindFrame}
	for i, url := range urls {
		if _, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: url, Kind: kinds[i]}); err != nil {
			t.Fatalf("load %d failed: %v", i+1, err)
		}
	}
	decisions := g.Decisions("doc-1")
	if len(decisions) != 3 {
		t.Fatalf("decisions = %d, want 3", len(decisions))
	}
	if decisions[0].URL != urls[0] || !decisions[0].Blocked {
		t.Fatalf("first decision = %+v, want the blocked style first", decisions[0])
	}
	if decisions[1].URL != urls[1] || !decisions[1].Allowed {
		t.Fatalf("second decision = %+v, want the allowed image second", decisions[1])
	}
	if decision, ok := g.DecisionOf("doc-1", urls[2]); !ok || !decision.Allowed {
		t.Fatalf("DecisionOf(frame) = %+v, %v, want an allowed decision", decision, ok)
	}
	stats := g.Stats()
	if stats.Documents != 1 || stats.Subresources != 3 || stats.Blocked != 1 || stats.Allowed != 2 || stats.Upgraded != 0 {
		t.Fatalf("stats = %+v, want one document, three loads, one block and two allows", stats)
	}
}

func TestConcurrentLoadsAtomic(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	const workers = 24
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			url := "https://cdn.test/item-" + string(rune('a'+slot%26)) + ".png"
			_, errs[slot] = g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: url, Kind: impl.KindImage})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d load error: %v", i, err)
		}
	}
	if decisions := g.Decisions("doc-1"); len(decisions) != workers {
		t.Fatalf("decisions = %d, want %d", len(decisions), workers)
	}
	stats := g.Stats()
	if stats.Subresources != workers || stats.Allowed != workers {
		t.Fatalf("stats = %+v, want %d allowed loads", stats, workers)
	}
}

func TestSnapshotRestoreKeepsDecisions(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	gen := publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	if _, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: "http://cdn.test/theme.css", Kind: impl.KindStyle}); err != nil {
		t.Fatalf("blocked load failed: %v", err)
	}
	if _, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: "https://cdn.test/a.png", Kind: impl.KindImage}); err != nil {
		t.Fatalf("allowed load failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMixedGate(baseMixedConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.PolicyGeneration(); got != gen {
		t.Fatalf("restored policy generation = %q, want %q", got, gen)
	}
	if decisions := restored.Decisions("doc-1"); len(decisions) != 2 {
		t.Fatalf("restored decisions = %d, want 2", len(decisions))
	}
	if decision, ok := restored.DecisionOf("doc-1", "https://cdn.test/a.png"); !ok || !decision.Allowed {
		t.Fatalf("restored decision = %+v, %v, want the allowed image", decision, ok)
	}
	if stats := restored.Stats(); stats.Subresources != 2 || stats.Blocked != 1 {
		t.Fatalf("restored stats = %+v, want two loads and one block", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newMixedGate(baseMixedConfig())
	publishMixedPolicy(t, g)
	mustBeginDocument(t, g, "doc-1")
	if _, err := g.Load(impl.SubresourceRequest{DocID: "doc-1", URL: "https://cdn.test/a.png", Kind: impl.KindImage}); err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if decisions := g.Decisions("doc-1"); len(decisions) != 1 {
		t.Fatalf("decisions after rejected restore = %d, want 1", len(decisions))
	}
}

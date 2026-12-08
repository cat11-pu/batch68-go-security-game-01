package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-other-02"
)

func baseChainConfig() impl.ChainConfig {
	return impl.ChainConfig{
		MaxSeals:                  6,
		MaxAssets:                 4,
		MaxRebaselines:            2,
		SealLifetimeSeconds:       1000,
		InspectionIntervalSeconds: 100,
		MaxEvents:                 50,
	}
}

func newChain(cfg impl.ChainConfig) *impl.TamperSealChain {
	return impl.NewTamperSealChain(cfg)
}

func anchorA() impl.AnchorInput {
	return impl.AnchorInput{Appearance: "blue shell", Serial: "SN-1001", AssetPoint: "rack-7"}
}

func anchorB() impl.AnchorInput {
	return impl.AnchorInput{Appearance: "red shell", Serial: "SN-1001", AssetPoint: "rack-7"}
}

func mustInstall(t *testing.T, g *impl.TamperSealChain, sealID, assetID string, in impl.AnchorInput, now int64) {
	t.Helper()
	if err := g.Install(sealID, assetID, in, now); err != nil {
		t.Fatalf("Install(%q, %q) failed: %v", sealID, assetID, err)
	}
}

func TestAnchorDigestDeterministic(t *testing.T) {
	g := newChain(baseChainConfig())
	first, err := g.AnchorDigest(anchorA())
	if err != nil {
		t.Fatalf("AnchorDigest failed: %v", err)
	}
	if first == "" {
		t.Fatal("AnchorDigest returned an empty digest")
	}
	second, err := g.AnchorDigest(anchorA())
	if err != nil {
		t.Fatalf("AnchorDigest failed: %v", err)
	}
	if second != first {
		t.Fatalf("digest = %q then %q, want a stable value", first, second)
	}
	other, err := g.AnchorDigest(anchorB())
	if err != nil {
		t.Fatalf("AnchorDigest failed: %v", err)
	}
	if other == first {
		t.Fatal("anchor changes did not change the digest")
	}
}

func TestAnchorDigestValidation(t *testing.T) {
	g := newChain(baseChainConfig())
	for _, in := range []impl.AnchorInput{
		{Serial: "SN-1", AssetPoint: "rack-1"},
		{Appearance: "blue", AssetPoint: "rack-1"},
		{Appearance: "blue", Serial: "SN-1"},
	} {
		if _, err := g.AnchorDigest(in); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("anchor %+v error = %v, want ErrInvalidRequest", in, err)
		}
	}
}

func TestInstallValidation(t *testing.T) {
	g := newChain(baseChainConfig())
	if err := g.Install("", "asset-1", anchorA(), 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank seal error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Install("seal-1", "", anchorA(), 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank asset error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Install("seal-1", "asset-1", impl.AnchorInput{}, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank anchor error = %v, want ErrInvalidRequest", err)
	}
}

func TestInstallDuplicateAndAssetBound(t *testing.T) {
	g := newChain(baseChainConfig())
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	if err := g.Install("seal-1", "asset-2", anchorA(), 1000); !errors.Is(err, impl.ErrSealExists) {
		t.Fatalf("duplicate seal error = %v, want ErrSealExists", err)
	}
	if err := g.Install("seal-2", "asset-1", anchorA(), 1000); !errors.Is(err, impl.ErrAssetBound) {
		t.Fatalf("second seal on asset error = %v, want ErrAssetBound", err)
	}
	record, ok := g.SealOf("seal-1")
	if !ok || record.AnchorDigest == "" || record.ExpiresAt != 2000 || record.InstalledAt != 1000 {
		t.Fatalf("seal record = %+v, %v, want an installed seal with a lifetime expiry", record, ok)
	}
}

func TestInstallSealBudget(t *testing.T) {
	cfg := baseChainConfig()
	cfg.MaxSeals = 2
	g := newChain(cfg)
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	mustInstall(t, g, "seal-2", "asset-2", anchorA(), 1000)
	if err := g.Install("seal-3", "asset-3", anchorA(), 1000); !errors.Is(err, impl.ErrSealBudget) {
		t.Fatalf("seal over budget error = %v, want ErrSealBudget", err)
	}
}

func TestInspectIntactExtends(t *testing.T) {
	g := newChain(baseChainConfig())
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	result, err := g.Inspect("seal-1", anchorA(), 1050)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if !result.Intact || result.Isolated {
		t.Fatalf("inspection result = %+v, want the seal intact", result)
	}
	if result.NextDue != 1150 {
		t.Fatalf("next due = %d, want 1150", result.NextDue)
	}
	record, ok := g.SealOf("seal-1")
	if !ok || record.LastInspected != 1050 {
		t.Fatalf("seal after inspection = %+v, want the inspection time recorded", record)
	}
	if stats := g.Stats(); stats.Inspections != 1 || stats.Intact != 1 {
		t.Fatalf("stats = %+v, want one intact inspection", stats)
	}
}

func TestInspectMismatchIsolates(t *testing.T) {
	g := newChain(baseChainConfig())
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	result, err := g.Inspect("seal-1", anchorB(), 1010)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if result.Intact || !result.Isolated || result.Reason != "anchor-mismatch" {
		t.Fatalf("mismatch result = %+v, want the asset isolated", result)
	}
	asset, ok := g.AssetOf("asset-1")
	if !ok || asset.SealID != "seal-1" || asset.IsolatedAt != 1010 {
		t.Fatalf("asset state = %+v, %v, want it isolated under seal-1 at 1010", asset, ok)
	}
	record, ok := g.SealOf("seal-1")
	if !ok || record.AnchorDigest == "" {
		t.Fatalf("seal after mismatch = %+v, want the frozen seal kept", record)
	}
}

func TestInspectIsolatedRejected(t *testing.T) {
	g := newChain(baseChainConfig())
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	if _, err := g.Inspect("seal-1", anchorB(), 1010); err != nil {
		t.Fatalf("first mismatch inspection failed: %v", err)
	}
	if _, err := g.Inspect("seal-1", anchorA(), 1020); !errors.Is(err, impl.ErrAssetIsolated) {
		t.Fatalf("inspection of isolated asset error = %v, want ErrAssetIsolated", err)
	}
}

func TestRebaselineUpdatesBaseline(t *testing.T) {
	g := newChain(baseChainConfig())
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	if err := g.Rebaseline("seal-1", anchorB(), 1020); err != nil {
		t.Fatalf("Rebaseline failed: %v", err)
	}
	record, ok := g.SealOf("seal-1")
	if !ok || record.Rebaselines != 1 {
		t.Fatalf("seal after rebaseline = %+v, want one rebaseline", record)
	}
	want, err := g.AnchorDigest(anchorB())
	if err != nil {
		t.Fatalf("AnchorDigest failed: %v", err)
	}
	if record.AnchorDigest != want {
		t.Fatalf("stored anchor = %q, want %q", record.AnchorDigest, want)
	}
	result, err := g.Inspect("seal-1", anchorB(), 1030)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if !result.Intact {
		t.Fatalf("inspection after rebaseline = %+v, want the new baseline intact", result)
	}
}

func TestRebaselineBudget(t *testing.T) {
	cfg := baseChainConfig()
	cfg.MaxRebaselines = 1
	g := newChain(cfg)
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	if err := g.Rebaseline("seal-1", anchorB(), 1010); err != nil {
		t.Fatalf("first Rebaseline failed: %v", err)
	}
	if err := g.Rebaseline("seal-1", anchorA(), 1020); !errors.Is(err, impl.ErrRebaselineBudget) {
		t.Fatalf("second Rebaseline error = %v, want ErrRebaselineBudget", err)
	}
	record, ok := g.SealOf("seal-1")
	if !ok || record.Rebaselines != 1 {
		t.Fatalf("seal after rejected rebaseline = %+v, want the count unchanged", record)
	}
}

func TestAdvanceWithoutOverdueSeals(t *testing.T) {
	g := newChain(baseChainConfig())
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	if degraded := g.Advance(1050); degraded != 0 {
		t.Fatalf("degraded = %d, want 0 before the inspection interval", degraded)
	}
	record, ok := g.SealOf("seal-1")
	if !ok || record.LastInspected != 1000 {
		t.Fatalf("seal after advance = %+v, want the inspection time unchanged", record)
	}
}

func TestStatsAndEvents(t *testing.T) {
	g := newChain(baseChainConfig())
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	if _, err := g.Inspect("seal-1", anchorB(), 1010); err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	stats := g.Stats()
	if stats.Seals != 1 || stats.Assets != 1 || stats.Inspections != 1 || stats.Isolated != 1 || stats.Events != 1 {
		t.Fatalf("stats = %+v, want one seal, one inspection and one isolation event", stats)
	}
	events := g.Events()
	if len(events) != 1 || events[0].Kind != "anchor-mismatch" || events[0].SealID != "seal-1" {
		t.Fatalf("events = %+v, want one anchor mismatch event", events)
	}
}

func TestConcurrentInstallOneWins(t *testing.T) {
	g := newChain(baseChainConfig())
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, sealID := range []string{"seal-1", "seal-2"} {
		wg.Add(1)
		go func(slot int, id string) {
			defer wg.Done()
			errs[slot] = g.Install(id, "asset-1", anchorA(), 1000)
		}(i, sealID)
	}
	wg.Wait()
	success := 0
	for i, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrAssetBound):
		default:
			t.Fatalf("worker %d unexpected error: %v", i, err)
		}
	}
	if success != 1 {
		t.Fatalf("successful installs = %d, want exactly one", success)
	}
	asset, ok := g.AssetOf("asset-1")
	if !ok || asset.SealID == "" || asset.IsolatedAt != 0 {
		t.Fatalf("asset state = %+v, %v, want one installed seal", asset, ok)
	}
}

func TestSnapshotRestoreKeepsBaseline(t *testing.T) {
	g := newChain(baseChainConfig())
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	if err := g.Rebaseline("seal-1", anchorB(), 1020); err != nil {
		t.Fatalf("Rebaseline failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newChain(baseChainConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	record, ok := restored.SealOf("seal-1")
	if !ok || record.Rebaselines != 1 {
		t.Fatalf("restored seal = %+v, %v, want the rebaselined seal", record, ok)
	}
	result, err := restored.Inspect("seal-1", anchorB(), 1030)
	if err != nil {
		t.Fatalf("Inspect after restore failed: %v", err)
	}
	if !result.Intact {
		t.Fatalf("inspection after restore = %+v, want the restored baseline to match", result)
	}
	if stats := restored.Stats(); stats.Seals != 1 || stats.Rebaselines != 1 {
		t.Fatalf("restored stats = %+v, want the rebaseline count preserved", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newChain(baseChainConfig())
	mustInstall(t, g, "seal-1", "asset-1", anchorA(), 1000)
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("broken-chain")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.SealOf("seal-1"); !ok {
		t.Fatal("seal lost after a rejected restore")
	}
}

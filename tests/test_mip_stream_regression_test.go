package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-mip-stream-residency"
)

func TestGenerationRebindRejectsOldLeaseAndReplacesStaleBand(t *testing.T) {
	m := impl.NewMipResidencyLedger(impl.StreamLimits{
		MaxTextures:      4,
		MaxResidentBytes: 1024,
		MaxStageWindow:   8,
		MaxMipLevels:     4,
		MaxScanPerFrame:  16,
	})
	bindStreamTexture(t, m, "rock", 4, 3)
	oldTicket := declareStreamView(t, m, 1, "rock", 1)
	stageStreamBand(t, m, oldTicket, 0)
	promoteStreamBand(t, m, oldTicket, 0, 128)

	view, err := m.RebindGeneration("rock", 2)
	if err != nil {
		t.Fatalf("RebindGeneration: %v", err)
	}
	if view.Generation != 2 {
		t.Fatalf("generation = %d, want 2", view.Generation)
	}
	if _, err := m.PromoteStaged(oldTicket, 0, 128); !errors.Is(err, impl.ErrLeaseStale) {
		t.Fatalf("old-generation promotion = %v, want ErrLeaseStale", err)
	}

	newTicket, err := m.DeclareView(1, "rock", 1)
	if err != nil {
		t.Fatalf("declaring the current generation: %v", err)
	}
	stageStreamBand(t, m, newTicket, 0)
	band := promoteStreamBand(t, m, newTicket, 0, 96)
	if band.Generation != 2 || band.Bytes != 96 {
		t.Fatalf("replacement band = %+v, want generation 2", band)
	}
	resident, ok := m.ResidentBand("rock", 0)
	if !ok || resident.Generation != 2 || m.ResidentBytes() != 96 {
		t.Fatalf("resident after replacement = %+v/%v bytes=%d", resident, ok, m.ResidentBytes())
	}
}

func TestViewSwitchFreesStagingWindowForNewView(t *testing.T) {
	m := impl.NewMipResidencyLedger(impl.StreamLimits{
		MaxTextures:      4,
		MaxResidentBytes: 1024,
		MaxStageWindow:   2,
		MaxMipLevels:     4,
		MaxScanPerFrame:  16,
	})
	bindStreamTexture(t, m, "old", 4, 9)
	bindStreamTexture(t, m, "new", 4, 1)
	oldTicket := declareStreamView(t, m, 1, "old", 1)
	if queued, err := m.StageChain(oldTicket); err != nil || queued != 2 {
		t.Fatalf("old StageChain = %d/%v, want 2", queued, err)
	}

	newTicket := declareStreamView(t, m, 2, "new", 1)
	if queued, err := m.StageChain(newTicket); err != nil || queued != 2 {
		t.Fatalf("new StageChain = %d/%v, want 2", queued, err)
	}
	if m.StagedCount() != 2 {
		t.Fatalf("StagedCount = %d, want the new view's two bands", m.StagedCount())
	}
	if view, _ := m.Texture("old"); view.StagedBands != 0 {
		t.Fatalf("old view reports %d staged bands", view.StagedBands)
	}
	if _, err := m.PromoteStaged(oldTicket, 0, 32); !errors.Is(err, impl.ErrLeaseStale) {
		t.Fatalf("old view promotion = %v, want ErrLeaseStale", err)
	}
}

func TestConcurrentPromotionsChargeEveryBand(t *testing.T) {
	m := impl.NewMipResidencyLedger(impl.StreamLimits{
		MaxTextures:      2,
		MaxResidentBytes: 1024,
		MaxStageWindow:   8,
		MaxMipLevels:     4,
		MaxScanPerFrame:  16,
	})
	bindStreamTexture(t, m, "rock", 4, 3)
	ticket := declareStreamView(t, m, 1, "rock", 1)
	if queued, err := m.StageChain(ticket); err != nil || queued != 2 {
		t.Fatalf("StageChain = %d/%v", queued, err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for level := 0; level < 2; level++ {
		wg.Add(1)
		go func(level int) {
			defer wg.Done()
			_, errs[level] = m.PromoteStaged(ticket, level, 200)
		}(level)
	}
	wg.Wait()
	for level, err := range errs {
		if err != nil {
			t.Fatalf("promotion level %d: %v", level, err)
		}
	}
	if got := m.ResidentBytes(); got != 400 {
		t.Fatalf("ResidentBytes = %d, want 400", got)
	}
}

func TestThawPreservesCurrentEpochForNextView(t *testing.T) {
	m := impl.NewMipResidencyLedger(impl.StreamLimits{
		MaxTextures:      4,
		MaxResidentBytes: 1024,
		MaxStageWindow:   8,
		MaxMipLevels:     4,
		MaxScanPerFrame:  16,
	})
	bindStreamTexture(t, m, "rock", 4, 3)
	ticket := declareStreamView(t, m, 7, "rock", 2)
	stageStreamBand(t, m, ticket, 1)
	data, err := m.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger: %v", err)
	}

	restored := impl.NewMipResidencyLedger(impl.StreamLimits{
		MaxTextures:      1,
		MaxResidentBytes: 1,
		MaxStageWindow:   1,
		MaxMipLevels:     1,
		MaxScanPerFrame:  1,
	})
	if err := restored.ThawLedger(data); err != nil {
		t.Fatalf("ThawLedger: %v", err)
	}
	next, err := restored.DeclareView(8, "rock", 2)
	if err != nil {
		t.Fatalf("DeclareView after thaw: %v", err)
	}
	if next.Epoch != 8 || next.Generation != 1 {
		t.Fatalf("ticket after thaw = %+v", next)
	}
	if _, err := restored.PromoteStaged(next, 1, 64); err != nil {
		t.Fatalf("promotion after thaw: %v", err)
	}
	if _, err := restored.SweepFrame(8); err != nil {
		t.Fatalf("sweep after thaw: %v", err)
	}
	if resident, ok := restored.ResidentBand("rock", 1); !ok || resident.Bytes != 64 {
		t.Fatalf("resident after thaw sweep = %+v/%v", resident, ok)
	}
}

func TestBudgetShrinkEvictsExistingBands(t *testing.T) {
	m := impl.NewMipResidencyLedger(impl.StreamLimits{
		MaxTextures:      4,
		MaxResidentBytes: 1024,
		MaxStageWindow:   8,
		MaxMipLevels:     4,
		MaxScanPerFrame:  16,
	})
	for _, id := range []string{"near", "mid", "far"} {
		bindStreamTexture(t, m, id, 2, 1)
		ticket := declareStreamView(t, m, 1, id, 0)
		stageStreamBand(t, m, ticket, 0)
		promoteStreamBand(t, m, ticket, 0, 200)
	}
	if _, err := m.SetClass("far", 9); err != nil {
		t.Fatalf("SetClass: %v", err)
	}
	if _, err := m.SetClass("mid", 5); err != nil {
		t.Fatalf("SetClass: %v", err)
	}
	if err := m.ApplyLimits(impl.StreamLimits{
		MaxTextures:      4,
		MaxResidentBytes: 500,
		MaxStageWindow:   8,
		MaxMipLevels:     4,
		MaxScanPerFrame:  16,
	}); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if _, err := m.SweepFrame(1); err != nil {
		t.Fatalf("SweepFrame: %v", err)
	}
	if got := m.ResidentBytes(); got > 500 {
		t.Fatalf("ResidentBytes = %d, want <= 500", got)
	}
	if _, ok := m.ResidentBand("far", 0); ok {
		t.Fatal("highest stream class survived the budget sweep")
	}
}

func TestSweepScanIsBoundedAndMakesProgress(t *testing.T) {
	m := impl.NewMipResidencyLedger(impl.StreamLimits{
		MaxTextures:      100,
		MaxResidentBytes: 10000,
		MaxStageWindow:   200,
		MaxMipLevels:     2,
		MaxScanPerFrame:  7,
	})
	for i := 0; i < 100; i++ {
		id := string(rune('A'+i/26)) + string(rune('a'+i%26))
		bindStreamTexture(t, m, id, 2, i)
		ticket := declareStreamView(t, m, 1, id, 0)
		stageStreamBand(t, m, ticket, 0)
		promoteStreamBand(t, m, ticket, 0, 100)
	}
	before := m.LedgerStats().Scanned
	if _, err := m.SweepFrame(1); err != nil {
		t.Fatalf("SweepFrame: %v", err)
	}
	if scanned := m.LedgerStats().Scanned - before; scanned != 7 {
		t.Fatalf("first sweep scanned %d records, want 7", scanned)
	}
	if _, err := m.DeclareView(2, "Aa", 0); err != nil {
		t.Fatalf("declaring next view: %v", err)
	}
	for i := 0; i < 20; i++ {
		if _, err := m.SweepFrame(2); err != nil {
			t.Fatalf("SweepFrame: %v", err)
		}
	}
	if got := m.ResidentBytes(); got != 100 {
		t.Fatalf("ResidentBytes after incremental sweeps = %d, want 100", got)
	}
}

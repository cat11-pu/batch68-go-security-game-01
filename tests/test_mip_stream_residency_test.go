package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-mip-stream-residency"
)

func testStreamLimits() impl.StreamLimits {
	return impl.StreamLimits{
		MaxTextures:      4,
		MaxResidentBytes: 1024,
		MaxStageWindow:   8,
		MaxMipLevels:     4,
		MaxScanPerFrame:  16,
	}
}

func bindStreamTexture(t *testing.T, m *impl.MipResidencyLedger, id string, levels, class int) impl.TextureView {
	t.Helper()
	view, err := m.BindTexture(id, 256, 128, levels, class)
	if err != nil {
		t.Fatalf("BindTexture(%q,%d,%d): %v", id, levels, class, err)
	}
	return view
}

func declareStreamView(t *testing.T, m *impl.MipResidencyLedger, epoch uint64, id string, target int) impl.ViewTicket {
	t.Helper()
	ticket, err := m.DeclareView(epoch, id, target)
	if err != nil {
		t.Fatalf("DeclareView(%d,%q,%d): %v", epoch, id, target, err)
	}
	return ticket
}

func stageStreamBand(t *testing.T, m *impl.MipResidencyLedger, ticket impl.ViewTicket, level int) impl.BandView {
	t.Helper()
	band, err := m.StageBand(ticket, level)
	if err != nil {
		t.Fatalf("StageBand(%q,%d): %v", ticket.TextureID, level, err)
	}
	return band
}

func promoteStreamBand(t *testing.T, m *impl.MipResidencyLedger, ticket impl.ViewTicket, level int, bytes int64) impl.BandView {
	t.Helper()
	band, err := m.PromoteStaged(ticket, level, bytes)
	if err != nil {
		t.Fatalf("PromoteStaged(%q,%d,%d): %v", ticket.TextureID, level, bytes, err)
	}
	return band
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	want := impl.StreamLimits{
		MaxTextures:      6,
		MaxResidentBytes: 2048,
		MaxStageWindow:   12,
		MaxMipLevels:     5,
		MaxScanPerFrame:  24,
	}
	if err := m.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := m.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := m.LedgerStats(); stats.Textures != 0 || stats.Bound != 0 || stats.Sweeps != 0 || stats.ResidentBytes != 0 {
		t.Fatalf("LedgerStats() = %+v, want an empty ledger", stats)
	}
	if _, ok := m.Texture("rock"); ok {
		t.Fatal("Texture reports an unbound texture")
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	base := testStreamLimits()
	m := impl.NewMipResidencyLedger(base)
	bad := []impl.StreamLimits{
		{MaxTextures: 0, MaxResidentBytes: 1024, MaxStageWindow: 8, MaxMipLevels: 4, MaxScanPerFrame: 16},
		{MaxTextures: 4, MaxResidentBytes: 0, MaxStageWindow: 8, MaxMipLevels: 4, MaxScanPerFrame: 16},
		{MaxTextures: 4, MaxResidentBytes: 1024, MaxStageWindow: 0, MaxMipLevels: 4, MaxScanPerFrame: 16},
		{MaxTextures: 4, MaxResidentBytes: 1024, MaxStageWindow: 8, MaxMipLevels: 0, MaxScanPerFrame: 16},
		{MaxTextures: 4, MaxResidentBytes: 1024, MaxStageWindow: 8, MaxMipLevels: 4, MaxScanPerFrame: 0},
	}
	for i, cfg := range bad {
		if err := m.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(case %d) = %v, want ErrInvalidArgument", i, err)
		}
	}
	if got := m.Limits(); got != base {
		t.Fatalf("Limits() after rejected limits = %+v, want %+v", got, base)
	}
	if stats := m.LedgerStats(); stats.Textures != 0 || stats.Rejected != 0 {
		t.Fatalf("LedgerStats() = %+v, want the rejected limits to leave no trace", stats)
	}
}

func TestBindTextureReportsMipPlan(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	view := bindStreamTexture(t, m, "rock", 4, 7)
	if view.TextureID != "rock" || view.Width != 256 || view.Height != 128 {
		t.Fatalf("BindTexture = %+v, want rock at 256x128", view)
	}
	if view.MipLevels != 4 || view.StreamClass != 7 || view.Generation != 1 {
		t.Fatalf("BindTexture = %+v, want four mips, class 7 and generation 1", view)
	}
	if view.TargetLevel != -1 || view.ResidentBands != 0 || view.ResidentBytes != 0 || view.StagedBands != 0 {
		t.Fatalf("BindTexture = %+v, want no view target, no bands and no bytes", view)
	}
	stored, ok := m.Texture("rock")
	if !ok || stored != view {
		t.Fatalf("Texture = %+v/%v, want the bound texture", stored, ok)
	}
	if stats := m.LedgerStats(); stats.Textures != 1 || stats.Bound != 1 {
		t.Fatalf("LedgerStats() = %+v, want one bound texture", stats)
	}
}

func TestBindTextureRejectsInvalidArguments(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	bad := []struct {
		id            string
		width, height int
		levels, class int
	}{
		{"", 64, 64, 1, 1},
		{"tex", 0, 64, 1, 1},
		{"tex", 64, 0, 1, 1},
		{"tex", 64, 64, 0, 1},
		{"tex", 64, 64, 5, 1},
		{"tex", 64, 64, 1, -1},
	}
	for i, tc := range bad {
		if _, err := m.BindTexture(tc.id, tc.width, tc.height, tc.levels, tc.class); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("BindTexture(case %d) = %v, want ErrInvalidArgument", i, err)
		}
	}
	if stats := m.LedgerStats(); stats.Textures != 0 || stats.Bound != 0 || stats.Rejected != int64(len(bad)) {
		t.Fatalf("LedgerStats() = %+v, want no textures and %d rejections", stats, len(bad))
	}
}

func TestDeclareViewIssuesTicket(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	bindStreamTexture(t, m, "rock", 4, 7)
	ticket := declareStreamView(t, m, 3, "rock", 2)
	if ticket.TextureID != "rock" || ticket.Epoch != 3 || ticket.TargetLevel != 2 || ticket.Generation != 1 {
		t.Fatalf("DeclareView = %+v, want an epoch 3 lease for level 2", ticket)
	}
	view, ok := m.Texture("rock")
	if !ok || view.TargetLevel != 2 {
		t.Fatalf("Texture = %+v/%v, want the level 2 target", view, ok)
	}
	if stats := m.LedgerStats(); stats.Declares != 1 || stats.Textures != 1 {
		t.Fatalf("LedgerStats() = %+v, want one view declaration", stats)
	}
}

func TestStageBandQueuesUnderTicket(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	bindStreamTexture(t, m, "rock", 4, 7)
	ticket := declareStreamView(t, m, 3, "rock", 2)
	band := stageStreamBand(t, m, ticket, 1)
	if band.TextureID != "rock" || band.Level != 1 || band.Epoch != 3 || band.Generation != 1 || band.Resident {
		t.Fatalf("StageBand = %+v, want a staged level 1 band of generation 1", band)
	}
	if _, err := m.StageBand(ticket, 1); !errors.Is(err, impl.ErrBandStaged) {
		t.Fatalf("repeated StageBand = %v, want ErrBandStaged", err)
	}
	if staged := m.StagedCount(); staged != 1 {
		t.Fatalf("StagedCount() = %d, want 1", staged)
	}
	if stats := m.LedgerStats(); stats.Staged != 1 || stats.StagedBands != 1 || stats.ResidentBytes != 0 {
		t.Fatalf("LedgerStats() = %+v, want one staged band and no resident bytes", stats)
	}
}

func TestStageChainStagesTargetLevels(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	bindStreamTexture(t, m, "rock", 4, 7)
	ticket := declareStreamView(t, m, 3, "rock", 2)
	queued, err := m.StageChain(ticket)
	if err != nil {
		t.Fatalf("StageChain: %v", err)
	}
	if queued != 3 {
		t.Fatalf("StageChain staged %d bands, want 3", queued)
	}
	if staged := m.StagedCount(); staged != 3 {
		t.Fatalf("StagedCount() = %d, want 3", staged)
	}
	queued, err = m.StageChain(ticket)
	if err != nil {
		t.Fatalf("second StageChain: %v", err)
	}
	if queued != 0 || m.StagedCount() != 3 {
		t.Fatalf("second StageChain staged %d with %d pending, want no new bands", queued, m.StagedCount())
	}
	if _, err := m.DeclareView(3, "rock", 4); !errors.Is(err, impl.ErrBandRange) {
		t.Fatalf("target beyond the mip chain = %v, want ErrBandRange", err)
	}
}

func TestPromoteStagedMakesBandResident(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	bindStreamTexture(t, m, "rock", 4, 7)
	ticket := declareStreamView(t, m, 3, "rock", 2)
	stageStreamBand(t, m, ticket, 0)
	band := promoteStreamBand(t, m, ticket, 0, 256)
	if !band.Resident || band.Bytes != 256 || band.Level != 0 || band.Epoch != 3 || band.Generation != 1 {
		t.Fatalf("PromoteStaged = %+v, want resident level 0 with 256 bytes", band)
	}
	resident, ok := m.ResidentBand("rock", 0)
	if !ok || resident != band {
		t.Fatalf("ResidentBand = %+v/%v, want the promoted band", resident, ok)
	}
	if bytes := m.ResidentBytes(); bytes != 256 {
		t.Fatalf("ResidentBytes() = %d, want 256", bytes)
	}
	view, ok := m.Texture("rock")
	if !ok || view.ResidentBands != 1 || view.ResidentBytes != 256 || view.StagedBands != 0 {
		t.Fatalf("Texture = %+v/%v, want one resident band of 256 bytes", view, ok)
	}
	if stats := m.LedgerStats(); stats.Promoted != 1 || stats.ResidentBytes != 256 || stats.StagedBands != 0 {
		t.Fatalf("LedgerStats() = %+v, want one promotion and 256 resident bytes", stats)
	}
}

func TestPromoteRejectsStaleEpoch(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	bindStreamTexture(t, m, "rock", 4, 7)
	oldTicket := declareStreamView(t, m, 3, "rock", 2)
	stageStreamBand(t, m, oldTicket, 0)
	declareStreamView(t, m, 5, "rock", 1)
	if _, err := m.PromoteStaged(oldTicket, 0, 128); !errors.Is(err, impl.ErrLeaseStale) {
		t.Fatalf("promotion under a stale lease = %v, want ErrLeaseStale", err)
	}
	if bytes := m.ResidentBytes(); bytes != 0 {
		t.Fatalf("ResidentBytes() = %d, want 0", bytes)
	}
	if _, ok := m.ResidentBand("rock", 0); ok {
		t.Fatal("ResidentBand reports the stale promotion")
	}
}

func TestPromoteRejectsUnstagedBand(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	bindStreamTexture(t, m, "rock", 4, 7)
	ticket := declareStreamView(t, m, 3, "rock", 2)
	if _, err := m.PromoteStaged(ticket, 1, 64); !errors.Is(err, impl.ErrBandUnstaged) {
		t.Fatalf("promotion of an unstaged band = %v, want ErrBandUnstaged", err)
	}
	if bytes := m.ResidentBytes(); bytes != 0 {
		t.Fatalf("ResidentBytes() = %d, want 0", bytes)
	}
	if stats := m.LedgerStats(); stats.Promoted != 0 || stats.Rejected == 0 {
		t.Fatalf("LedgerStats() = %+v, want a rejection without a promotion", stats)
	}
}

func TestBindTextureRejectsDuplicate(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	original := bindStreamTexture(t, m, "rock", 4, 3)
	if _, err := m.BindTexture("rock", 64, 64, 1, 9); !errors.Is(err, impl.ErrTextureBound) {
		t.Fatalf("duplicate BindTexture = %v, want ErrTextureBound", err)
	}
	stored, ok := m.Texture("rock")
	if !ok || stored != original {
		t.Fatalf("Texture = %+v/%v, want the original binding", stored, ok)
	}
	if stats := m.LedgerStats(); stats.Textures != 1 || stats.Bound != 1 || stats.Rejected != 1 {
		t.Fatalf("LedgerStats() = %+v, want one binding and one rejection", stats)
	}
}

func TestStageWindowCap(t *testing.T) {
	cfg := testStreamLimits()
	cfg.MaxStageWindow = 2
	m := impl.NewMipResidencyLedger(cfg)
	bindStreamTexture(t, m, "rock", 4, 3)
	ticket := declareStreamView(t, m, 3, "rock", 3)
	stageStreamBand(t, m, ticket, 0)
	stageStreamBand(t, m, ticket, 1)
	if _, err := m.StageBand(ticket, 2); !errors.Is(err, impl.ErrStageWindowFull) {
		t.Fatalf("StageBand over the window = %v, want ErrStageWindowFull", err)
	}
	if staged := m.StagedCount(); staged != 2 {
		t.Fatalf("StagedCount() = %d, want the rejected band to leave two", staged)
	}
	if stats := m.LedgerStats(); stats.StagedBands != 2 {
		t.Fatalf("LedgerStats() = %+v, want two staged bands", stats)
	}
}

func TestPromoteEnforcesResidentBudget(t *testing.T) {
	cfg := testStreamLimits()
	cfg.MaxResidentBytes = 200
	m := impl.NewMipResidencyLedger(cfg)
	bindStreamTexture(t, m, "rock", 2, 5)
	bindStreamTexture(t, m, "grass", 2, 4)
	rockTicket := declareStreamView(t, m, 3, "rock", 0)
	grassTicket := declareStreamView(t, m, 3, "grass", 0)
	stageStreamBand(t, m, rockTicket, 0)
	promoteStreamBand(t, m, rockTicket, 0, 150)
	stageStreamBand(t, m, grassTicket, 0)
	if _, err := m.PromoteStaged(grassTicket, 0, 100); !errors.Is(err, impl.ErrResidencyBudget) {
		t.Fatalf("over-budget promotion = %v, want ErrResidencyBudget", err)
	}
	if bytes := m.ResidentBytes(); bytes != 150 {
		t.Fatalf("ResidentBytes() = %d, want the original 150", bytes)
	}
	if _, ok := m.ResidentBand("grass", 0); ok {
		t.Fatal("ResidentBand reports the over-budget band")
	}
	if staged := m.StagedCount(); staged != 1 {
		t.Fatalf("StagedCount() = %d, want the rejected band to stay staged", staged)
	}
}

func TestSweepFrameEvictsOutOfView(t *testing.T) {
	cfg := testStreamLimits()
	cfg.MaxResidentBytes = 400
	m := impl.NewMipResidencyLedger(cfg)
	bindStreamTexture(t, m, "near", 2, 1)
	bindStreamTexture(t, m, "far", 2, 9)
	nearTicket := declareStreamView(t, m, 1, "near", 0)
	farTicket := declareStreamView(t, m, 1, "far", 0)
	stageStreamBand(t, m, nearTicket, 0)
	promoteStreamBand(t, m, nearTicket, 0, 150)
	stageStreamBand(t, m, farTicket, 0)
	promoteStreamBand(t, m, farTicket, 0, 150)
	declareStreamView(t, m, 2, "near", 0)
	evicted, err := m.SweepFrame(2)
	if err != nil {
		t.Fatalf("SweepFrame: %v", err)
	}
	if evicted != 1 {
		t.Fatalf("SweepFrame evicted %d bands, want 1", evicted)
	}
	if _, ok := m.ResidentBand("far", 0); ok {
		t.Fatal("the out-of-view far band survived the sweep")
	}
	if _, ok := m.ResidentBand("near", 0); !ok {
		t.Fatal("the in-view near band was evicted")
	}
	if bytes := m.ResidentBytes(); bytes != 150 {
		t.Fatalf("ResidentBytes() = %d, want 150", bytes)
	}
	if stats := m.LedgerStats(); stats.Sweeps != 1 || stats.Evicted != 1 {
		t.Fatalf("LedgerStats() = %+v, want one sweep and one eviction", stats)
	}
}

func TestFreezeLedgerRoundTrip(t *testing.T) {
	m := impl.NewMipResidencyLedger(testStreamLimits())
	bindStreamTexture(t, m, "rock", 3, 6)
	bindStreamTexture(t, m, "grass", 3, 2)
	rockTicket := declareStreamView(t, m, 1, "rock", 1)
	stageStreamBand(t, m, rockTicket, 0)
	promoteStreamBand(t, m, rockTicket, 0, 300)
	grassTicket := declareStreamView(t, m, 1, "grass", 2)
	stageStreamBand(t, m, grassTicket, 1)
	data, err := m.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("FreezeLedger returned an empty payload")
	}

	target := impl.NewMipResidencyLedger(impl.StreamLimits{MaxTextures: 1, MaxResidentBytes: 1, MaxStageWindow: 1, MaxMipLevels: 1, MaxScanPerFrame: 1})
	bindStreamTexture(t, target, "ghost", 1, 1)
	if err := target.ThawLedger(data); err != nil {
		t.Fatalf("ThawLedger: %v", err)
	}
	if got := target.Limits(); got != testStreamLimits() {
		t.Fatalf("Limits() after thaw = %+v, want %+v", got, testStreamLimits())
	}
	if _, ok := target.Texture("ghost"); ok {
		t.Fatal("ThawLedger kept a texture that was not in the ledger")
	}
	resident, ok := target.ResidentBand("rock", 0)
	if !ok || resident.Bytes != 300 {
		t.Fatalf("ResidentBand(rock,0) after thaw = %+v/%v, want the 300-byte band", resident, ok)
	}
	staged, ok := target.Texture("grass")
	if !ok || staged.StagedBands != 1 || staged.Generation != 1 || staged.TargetLevel != 2 {
		t.Fatalf("Texture(grass) after thaw = %+v/%v, want one staged band under generation 1", staged, ok)
	}
	if stagedCount := target.StagedCount(); stagedCount != 1 {
		t.Fatalf("StagedCount() after thaw = %d, want 1", stagedCount)
	}
	if bytes := target.ResidentBytes(); bytes != 300 {
		t.Fatalf("ResidentBytes() after thaw = %d, want 300", bytes)
	}
	nextTicket := declareStreamView(t, target, 2, "grass", 2)
	promoteStreamBand(t, target, nextTicket, 1, 80)
	if bytes := target.ResidentBytes(); bytes != 380 {
		t.Fatalf("ResidentBytes() after continued promotion = %d, want 380", bytes)
	}

	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{nil, {}, []byte("{"), data[:len(data)/2], corrupt}
	for i, payload := range bad {
		if err := target.ThawLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("ThawLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if bytes := target.ResidentBytes(); bytes != 380 {
			t.Fatalf("ResidentBytes() after rejected payload %d = %d, want 380", i, bytes)
		}
		if _, ok := target.Texture("rock"); !ok {
			t.Fatalf("rejected payload %d removed the rock texture", i)
		}
	}
}

func TestConcurrentBindingsOnDistinctTextures(t *testing.T) {
	cfg := testStreamLimits()
	cfg.MaxTextures = 8
	cfg.MaxResidentBytes = 4096
	cfg.MaxStageWindow = 32
	m := impl.NewMipResidencyLedger(cfg)
	ids := []string{"rock", "grass", "wall", "water"}
	for _, id := range ids {
		bindStreamTexture(t, m, id, 2, 5)
	}
	for _, id := range ids {
		declareStreamView(t, m, 1, id, 0)
	}
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(index int, texture string) {
			defer wg.Done()
			ticket := impl.ViewTicket{TextureID: texture, Epoch: 1, TargetLevel: 0, Generation: 1}
			if _, err := m.StageBand(ticket, 0); err != nil {
				errs[index] = err
				return
			}
			_, errs[index] = m.PromoteStaged(ticket, 0, 100)
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("texture %q failed: %v", id, errs[i])
		}
		band, ok := m.ResidentBand(id, 0)
		if !ok || band.Bytes != 100 {
			t.Fatalf("ResidentBand(%q,0) = %+v/%v, want 100 resident bytes", id, band, ok)
		}
	}
	if bytes := m.ResidentBytes(); bytes != 400 {
		t.Fatalf("ResidentBytes() = %d, want 400", bytes)
	}
	if stats := m.LedgerStats(); stats.Textures != 4 || stats.Promoted != 4 || stats.StagedBands != 0 {
		t.Fatalf("LedgerStats() = %+v, want four textures and four promotions", stats)
	}
}

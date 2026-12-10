package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-farming-harvest-window"
)

func testFarmConfig() impl.FarmConfig {
	return impl.FarmConfig{
		MaxPlots:   8,
		MaxRegions: 6,
		MaxCrops:   6,
		MaxScan:    64,
		TendStep:   5,
	}
}

func newFarm(t *testing.T) *impl.HarvestBoard {
	t.Helper()
	return impl.NewHarvestBoard(testFarmConfig())
}

func registerRegion(t *testing.T, farm *impl.HarvestBoard, id string, capacity int) {
	t.Helper()
	if err := farm.RegisterRegion(impl.RegionSpec{ID: id, Capacity: capacity}); err != nil {
		t.Fatalf("RegisterRegion(%s): %v", id, err)
	}
}

func registerCrop(t *testing.T, farm *impl.HarvestBoard, id string, grow, window int64, yield int32) {
	t.Helper()
	if err := farm.RegisterCrop(impl.CropSpec{ID: id, GrowTime: grow, Window: window, Yield: yield}); err != nil {
		t.Fatalf("RegisterCrop(%s): %v", id, err)
	}
}

func plantCrop(t *testing.T, farm *impl.HarvestBoard, plot, region, crop string, at int64) impl.PlotView {
	t.Helper()
	view, err := farm.Plant(plot, region, crop, at)
	if err != nil {
		t.Fatalf("Plant(%s, %s, %s, %d): %v", plot, region, crop, at, err)
	}
	return view
}

func TestNewFarmAdvertisesEmptyState(t *testing.T) {
	farm := newFarm(t)
	if got := farm.Config(); got != testFarmConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testFarmConfig())
	}
	if crops := farm.Crops(); len(crops) != 0 {
		t.Fatalf("Crops() = %v, want no crops", crops)
	}
	if regions := farm.Regions(); len(regions) != 0 {
		t.Fatalf("Regions() = %v, want no regions", regions)
	}
	if view, ok := farm.PlotState("p0"); ok || view.Plot != "" {
		t.Fatalf("PlotState(p0) = %+v/%v, want an unknown plot", view, ok)
	}
	if view, ok := farm.HarvestWindow("p0"); ok || view.Plot != "" {
		t.Fatalf("HarvestWindow(p0) = %+v/%v, want an unknown plot", view, ok)
	}
	if view, ok := farm.RegionState("field"); ok || view.Region != "" {
		t.Fatalf("RegionState(field) = %+v/%v, want an unknown region", view, ok)
	}
	if plots, ok := farm.RegionPlots("field"); ok || len(plots) != 0 {
		t.Fatalf("RegionPlots(field) = %v/%v, want an unknown region", plots, ok)
	}
	if got := farm.ReadyCount("field"); got != 0 {
		t.Fatalf("ReadyCount(field) = %d, want 0", got)
	}
	if got := farm.GrowingCount("field"); got != 0 {
		t.Fatalf("GrowingCount(field) = %d, want 0", got)
	}
	if got := farm.WitheredCount("field"); got != 0 {
		t.Fatalf("WitheredCount(field) = %d, want 0", got)
	}
	if view, ok := farm.NextWindow(); ok || view.Plot != "" {
		t.Fatalf("NextWindow() = %+v/%v, want an empty board", view, ok)
	}
	if view, ok := farm.NextExpiry(); ok || view.Plot != "" {
		t.Fatalf("NextExpiry() = %+v/%v, want an empty board", view, ok)
	}
	if got := farm.PlotCount(); got != 0 {
		t.Fatalf("PlotCount() = %d, want 0", got)
	}
	if got := farm.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := farm.FarmSummary(); got != (impl.FarmSummary{}) {
		t.Fatalf("FarmSummary() = %+v, want zero shape", got)
	}
	if got := farm.Stats(); got != (impl.FarmStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := farm.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	registerRegion(t, farm, "field", 8)
	if regions := farm.Regions(); len(regions) != 1 || regions[0] != "field" {
		t.Fatalf("Regions() = %v, want exactly field", regions)
	}
	if got := farm.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaring a region to leave the revision untouched", farm.Generation())
	}
	stats := farm.Stats()
	if stats.Planted != 0 || stats.Growing != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want declaring a region to leave the counters untouched", stats)
	}
}

func TestReconfigureTightensRegionCapacity(t *testing.T) {
	cfg := testFarmConfig()
	cfg.MaxRegions = 1
	farm := impl.NewHarvestBoard(cfg)
	registerRegion(t, farm, "field", 8)
	if err := farm.RegisterRegion(impl.RegionSpec{ID: "lake", Capacity: 8}); !errors.Is(err, impl.ErrRegionLimit) {
		t.Fatalf("RegisterRegion past the region capacity = %v, want ErrRegionLimit", err)
	}
	if err := farm.Reconfigure(testFarmConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := farm.Config(); got != testFarmConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testFarmConfig())
	}
	registerRegion(t, farm, "lake", 8)
	if regions := farm.Regions(); len(regions) != 2 || regions[0] != "field" || regions[1] != "lake" {
		t.Fatalf("Regions() = %v, want field and lake", regions)
	}
	stats := farm.Stats()
	if stats.Rejected != 1 || stats.Planted != 0 {
		t.Fatalf("Stats() = %+v, want one rejection", stats)
	}
}

func TestReconfigureWidensCropCapacity(t *testing.T) {
	cfg := testFarmConfig()
	cfg.MaxCrops = 1
	farm := impl.NewHarvestBoard(cfg)
	registerCrop(t, farm, "wheat", 20, 30, 5)
	if err := farm.RegisterCrop(impl.CropSpec{ID: "corn", GrowTime: 40, Window: 20, Yield: 3}); !errors.Is(err, impl.ErrCropLimit) {
		t.Fatalf("RegisterCrop past the crop capacity = %v, want ErrCropLimit", err)
	}
	if err := farm.Reconfigure(testFarmConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	registerCrop(t, farm, "corn", 40, 20, 3)
	crops := farm.Crops()
	if len(crops) != 2 || crops[0] != "wheat" || crops[1] != "corn" {
		t.Fatalf("Crops() = %v, want wheat and corn", crops)
	}
	stats := farm.Stats()
	if stats.Rejected != 1 || stats.Planted != 0 {
		t.Fatalf("Stats() = %+v, want one rejection", stats)
	}
}

func TestPlantOpensGrowingStage(t *testing.T) {
	farm := newFarm(t)
	registerRegion(t, farm, "field", 8)
	registerCrop(t, farm, "wheat", 20, 30, 5)
	planted := plantCrop(t, farm, "p0", "field", "wheat", 100)
	if planted.Plot != "p0" || planted.Region != "field" || planted.Crop != "wheat" || planted.Stage != impl.StageGrowing || planted.ReadyAt != 120 || planted.ExpiresAt != 150 || planted.Harvested != 0 || planted.Revision != 1 {
		t.Fatalf("Plant(p0, field, wheat, 100) = %+v, want a growing crop at revision 1", planted)
	}
	view, ok := farm.PlotState("p0")
	if !ok || view != planted {
		t.Fatalf("PlotState(p0) = %+v/%v, want the planted row", view, ok)
	}
	window, ok := farm.HarvestWindow("p0")
	if !ok || window.Plot != "p0" || window.Crop != "wheat" || window.Stage != impl.StageGrowing || window.ReadyAt != 120 || window.ExpiresAt != 150 || window.Revision != 1 {
		t.Fatalf("HarvestWindow(p0) = %+v/%v, want the growing window", window, ok)
	}
	region, ok := farm.RegionState("field")
	if !ok || region.Region != "field" || region.Plots != 1 || region.Growing != 1 || region.Ready != 0 || region.Withered != 0 || region.Capacity != 8 || region.Revision != 1 {
		t.Fatalf("RegionState(field) = %+v/%v, want one growing plot", region, ok)
	}
	if got := farm.GrowingCount("field"); got != 1 {
		t.Fatalf("GrowingCount(field) = %d, want 1", got)
	}
	if got := farm.ReadyCount("field"); got != 0 {
		t.Fatalf("ReadyCount(field) = %d, want 0", got)
	}
	next, ok := farm.NextWindow()
	if !ok || next.Plot != "p0" || next.ReadyAt != 120 {
		t.Fatalf("NextWindow() = %+v/%v, want p0 opening at 120", next, ok)
	}
	if view, ok := farm.NextExpiry(); ok || view.Plot != "" {
		t.Fatalf("NextExpiry() = %+v/%v, want no ready plot", view, ok)
	}
	stats := farm.Stats()
	if stats.Planted != 1 || stats.Growing != 1 || stats.Ready != 0 || stats.Scanned > testFarmConfig().MaxScan {
		t.Fatalf("Stats() = %+v, want one planted crop inside the scan budget", stats)
	}
	if got := farm.FarmSummary(); got != (impl.FarmSummary{Plots: 1, Regions: 1, Growing: 1, Ready: 0, Withered: 0, Revision: 1}) {
		t.Fatalf("FarmSummary() = %+v, want one growing plot", got)
	}
}

func TestAdvanceOpensHarvestWindow(t *testing.T) {
	farm := newFarm(t)
	registerRegion(t, farm, "field", 8)
	registerCrop(t, farm, "wheat", 20, 30, 5)
	plantCrop(t, farm, "p0", "field", "wheat", 100)
	plantCrop(t, farm, "p1", "field", "wheat", 110)
	report, err := farm.Advance(119)
	if err != nil {
		t.Fatalf("Advance(119): %v", err)
	}
	if report.Now != 119 || report.Opened != 0 || report.Closed != 0 || report.Revision != 2 {
		t.Fatalf("Advance(119) = %+v, want nothing opened", report)
	}
	report, err = farm.Advance(120)
	if err != nil {
		t.Fatalf("Advance(120): %v", err)
	}
	if report.Opened != 1 || report.Closed != 0 || report.Revision != 3 {
		t.Fatalf("Advance(120) = %+v, want p0 opened at revision 3", report)
	}
	first, ok := farm.PlotState("p0")
	if !ok || first.Stage != impl.StageReady || first.ReadyAt != 120 || first.ExpiresAt != 150 {
		t.Fatalf("PlotState(p0) = %+v/%v, want the harvest window open", first, ok)
	}
	second, ok := farm.PlotState("p1")
	if !ok || second.Stage != impl.StageGrowing || second.ReadyAt != 130 {
		t.Fatalf("PlotState(p1) = %+v/%v, want the crop still growing", second, ok)
	}
	report, err = farm.Advance(150)
	if err != nil {
		t.Fatalf("Advance(150): %v", err)
	}
	if report.Opened != 1 || report.Closed != 0 || report.Revision != 4 {
		t.Fatalf("Advance(150) = %+v, want p1 opened while p0 stays open at its last instant", report)
	}
	report, err = farm.Advance(151)
	if err != nil {
		t.Fatalf("Advance(151): %v", err)
	}
	if report.Opened != 0 || report.Closed != 1 || report.Revision != 5 {
		t.Fatalf("Advance(151) = %+v, want p0 withered at revision 5", report)
	}
	first, ok = farm.PlotState("p0")
	if !ok || first.Stage != impl.StageWithered {
		t.Fatalf("PlotState(p0) = %+v/%v, want the crop withered", first, ok)
	}
	stats := farm.Stats()
	if stats.Opened != 2 || stats.Closed != 1 || stats.Ready != 1 || stats.Growing != 0 {
		t.Fatalf("Stats() = %+v, want two opened and one closed window", stats)
	}
}

func TestHarvestYieldsWithinWindow(t *testing.T) {
	farm := newFarm(t)
	registerRegion(t, farm, "field", 8)
	registerCrop(t, farm, "wheat", 20, 30, 5)
	plantCrop(t, farm, "p0", "field", "wheat", 100)
	if _, err := farm.Harvest("p0", "alice", 119); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("Harvest before the window = %v, want ErrNotReady", err)
	}
	if _, err := farm.Advance(120); err != nil {
		t.Fatalf("Advance(120): %v", err)
	}
	harvested, err := farm.Harvest("p0", "alice", 120)
	if err != nil {
		t.Fatalf("Harvest(p0, alice, 120): %v", err)
	}
	if harvested.Plot != "p0" || harvested.Player != "alice" || harvested.Crop != "wheat" || harvested.Gain != 5 || harvested.Harvested != 1 || harvested.Revision != 3 {
		t.Fatalf("Harvest(p0, alice, 120) = %+v, want five wheat at revision 3", harvested)
	}
	view, ok := farm.PlotState("p0")
	if !ok || view.Stage != impl.StageEmpty || view.Crop != "" || view.ReadyAt != 0 || view.ExpiresAt != 0 || view.Harvested != 1 || view.Revision != 3 {
		t.Fatalf("PlotState(p0) after harvest = %+v/%v, want an empty harvested plot", view, ok)
	}
	if _, err := farm.Harvest("p0", "bob", 121); !errors.Is(err, impl.ErrPlotEmpty) {
		t.Fatalf("Harvest on an empty plot = %v, want ErrPlotEmpty", err)
	}
	stats := farm.Stats()
	if stats.Harvested != 1 || stats.Planted != 1 || stats.Opened != 1 || stats.Rejected != 2 || stats.Ready != 0 {
		t.Fatalf("Stats() = %+v, want one harvest and two rejections", stats)
	}
}

func TestTendShortensGrowTime(t *testing.T) {
	farm := newFarm(t)
	registerRegion(t, farm, "field", 8)
	registerCrop(t, farm, "wheat", 20, 30, 5)
	plantCrop(t, farm, "p0", "field", "wheat", 100)
	tended, err := farm.Tend("p0")
	if err != nil {
		t.Fatalf("Tend(p0): %v", err)
	}
	if tended.Stage != impl.StageGrowing || tended.ReadyAt != 115 || tended.ExpiresAt != 145 || tended.Revision != 2 {
		t.Fatalf("Tend(p0) = %+v, want the window moved five earlier", tended)
	}
	if _, err := farm.Advance(115); err != nil {
		t.Fatalf("Advance(115): %v", err)
	}
	if _, err := farm.Tend("p0"); !errors.Is(err, impl.ErrNotGrowing) {
		t.Fatalf("Tend on a ready plot = %v, want ErrNotGrowing", err)
	}
	harvested, err := farm.Harvest("p0", "alice", 115)
	if err != nil {
		t.Fatalf("Harvest(p0, alice, 115): %v", err)
	}
	if harvested.Gain != 5 || harvested.Revision != 4 {
		t.Fatalf("Harvest after tending = %+v, want five wheat at revision 4", harvested)
	}
	stats := farm.Stats()
	if stats.Tended != 1 || stats.Rejected != 1 || stats.Harvested != 1 || stats.Planted != 1 {
		t.Fatalf("Stats() = %+v, want one tending and one rejection", stats)
	}
}

func TestClearReturnsPlotToEmpty(t *testing.T) {
	farm := newFarm(t)
	registerRegion(t, farm, "field", 8)
	registerCrop(t, farm, "wheat", 20, 30, 5)
	plantCrop(t, farm, "p0", "field", "wheat", 100)
	plantCrop(t, farm, "p1", "field", "wheat", 100)
	cleared, err := farm.Clear("p0")
	if err != nil {
		t.Fatalf("Clear(p0): %v", err)
	}
	if cleared.Stage != impl.StageEmpty || cleared.Crop != "" || cleared.ReadyAt != 0 || cleared.Revision != 3 {
		t.Fatalf("Clear(p0) = %+v, want the plot emptied at revision 3", cleared)
	}
	if _, ok := farm.PlotState("p0"); !ok {
		t.Fatal("a cleared plot disappeared from the board")
	}
	region, ok := farm.RegionState("field")
	if !ok || region.Plots != 2 || region.Growing != 1 || region.Ready != 0 || region.Revision != 3 {
		t.Fatalf("RegionState(field) = %+v/%v, want one plot still growing", region, ok)
	}
	if _, err := farm.Clear("p0"); !errors.Is(err, impl.ErrPlotEmpty) {
		t.Fatalf("repeated Clear = %v, want ErrPlotEmpty", err)
	}
	if plots, ok := farm.RegionPlots("field"); !ok || len(plots) != 2 {
		t.Fatalf("RegionPlots(field) = %v/%v, want both plots", plots, ok)
	}
	stats := farm.Stats()
	if stats.Cleared != 1 || stats.Rejected != 1 || stats.Growing != 1 {
		t.Fatalf("Stats() = %+v, want one clearing and one rejection", stats)
	}
}

func TestPlantRejectsMalformedInput(t *testing.T) {
	farm := newFarm(t)
	registerRegion(t, farm, "field", 8)
	registerCrop(t, farm, "wheat", 20, 30, 5)
	if _, err := farm.Plant("", "field", "wheat", 100); !errors.Is(err, impl.ErrFarmArgument) {
		t.Fatalf("Plant without a plot = %v, want ErrFarmArgument", err)
	}
	if _, err := farm.Plant("p0", "", "wheat", 100); !errors.Is(err, impl.ErrFarmArgument) {
		t.Fatalf("Plant without a region = %v, want ErrFarmArgument", err)
	}
	if _, err := farm.Plant("p0", "ghost", "wheat", 100); !errors.Is(err, impl.ErrUnknownRegion) {
		t.Fatalf("Plant in an unknown region = %v, want ErrUnknownRegion", err)
	}
	if _, err := farm.Plant("p0", "field", "ghost", 100); !errors.Is(err, impl.ErrUnknownCrop) {
		t.Fatalf("Plant an unknown crop = %v, want ErrUnknownCrop", err)
	}
	plantCrop(t, farm, "p0", "field", "wheat", 100)
	if _, err := farm.Plant("p0", "field", "wheat", 110); !errors.Is(err, impl.ErrPlotBusy) {
		t.Fatalf("Plant on an occupied plot = %v, want ErrPlotBusy", err)
	}
	stats := farm.Stats()
	if stats.Rejected != 5 || stats.Planted != 1 || stats.Growing != 1 {
		t.Fatalf("Stats() = %+v, want five rejections and one planted crop", stats)
	}
	if farm.Generation() != 1 {
		t.Fatalf("Generation() = %d, want rejected writes to leave the revision at 1", farm.Generation())
	}
}

func TestRegisterCropRejectsDegenerateSpecs(t *testing.T) {
	farm := newFarm(t)
	specs := []impl.CropSpec{
		{ID: "", GrowTime: 20, Window: 30, Yield: 5},
		{ID: "wheat", GrowTime: 0, Window: 30, Yield: 5},
		{ID: "wheat", GrowTime: 20, Window: 0, Yield: 5},
		{ID: "wheat", GrowTime: 20, Window: 30, Yield: 0},
	}
	for _, spec := range specs {
		if err := farm.RegisterCrop(spec); !errors.Is(err, impl.ErrFarmArgument) {
			t.Fatalf("RegisterCrop(%+v) = %v, want ErrFarmArgument", spec, err)
		}
	}
	registerCrop(t, farm, "wheat", 20, 30, 5)
	if err := farm.RegisterCrop(impl.CropSpec{ID: "wheat", GrowTime: 40, Window: 10, Yield: 3}); !errors.Is(err, impl.ErrDuplicateCrop) {
		t.Fatalf("repeated RegisterCrop = %v, want ErrDuplicateCrop", err)
	}
	if crops := farm.Crops(); len(crops) != 1 || crops[0] != "wheat" {
		t.Fatalf("Crops() = %v, want exactly wheat", crops)
	}
	stats := farm.Stats()
	if stats.Rejected != 5 || stats.Planted != 0 {
		t.Fatalf("Stats() = %+v, want five rejections", stats)
	}
}

func TestHarvestRejectsClosedWindow(t *testing.T) {
	farm := newFarm(t)
	registerRegion(t, farm, "field", 8)
	registerCrop(t, farm, "wheat", 20, 30, 5)
	plantCrop(t, farm, "p0", "field", "wheat", 100)
	report, err := farm.Advance(151)
	if err != nil {
		t.Fatalf("Advance(151): %v", err)
	}
	if report.Closed != 1 || report.Opened != 0 || report.Revision != 2 {
		t.Fatalf("Advance(151) = %+v, want the window closed at revision 2", report)
	}
	if _, err := farm.Harvest("p0", "alice", 151); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("Harvest after the window = %v, want ErrWindowClosed", err)
	}
	view, ok := farm.PlotState("p0")
	if !ok || view.Stage != impl.StageWithered {
		t.Fatalf("PlotState(p0) = %+v/%v, want the crop withered", view, ok)
	}
	if got := farm.WitheredCount("field"); got != 1 {
		t.Fatalf("WitheredCount(field) = %d, want 1", got)
	}
	if _, err := farm.Clear("p0"); err != nil {
		t.Fatalf("Clear(p0): %v", err)
	}
	planted := plantCrop(t, farm, "p0", "field", "wheat", 200)
	if planted.Stage != impl.StageGrowing || planted.Revision != 4 {
		t.Fatalf("Plant after clearing = %+v, want a fresh crop at revision 4", planted)
	}
	stats := farm.Stats()
	if stats.Closed != 1 || stats.Cleared != 1 || stats.Rejected != 1 || stats.Harvested != 0 {
		t.Fatalf("Stats() = %+v, want one closed window and one clearing", stats)
	}
}

func TestPlotCapacityStopsAtConfiguredLimit(t *testing.T) {
	cfg := testFarmConfig()
	cfg.MaxPlots = 3
	farm := impl.NewHarvestBoard(cfg)
	registerRegion(t, farm, "field", 8)
	registerCrop(t, farm, "wheat", 20, 30, 5)
	plantCrop(t, farm, "p0", "field", "wheat", 100)
	plantCrop(t, farm, "p1", "field", "wheat", 100)
	plantCrop(t, farm, "p2", "field", "wheat", 100)
	if _, err := farm.Plant("p3", "field", "wheat", 100); !errors.Is(err, impl.ErrPlotLimit) {
		t.Fatalf("Plant past the plot capacity = %v, want ErrPlotLimit", err)
	}
	if got := farm.PlotCount(); got != 3 {
		t.Fatalf("PlotCount() = %d, want the rejected plot to leave no row", got)
	}
	if _, err := farm.Clear("p1"); err != nil {
		t.Fatalf("Clear(p1): %v", err)
	}
	p3 := plantCrop(t, farm, "p3", "field", "wheat", 100)
	if p3.Revision != 5 {
		t.Fatalf("Plant(p3) = %+v, want revision 5 after the freed slot is reused", p3)
	}
	stats := farm.Stats()
	if stats.Rejected != 1 || stats.Planted != 4 || stats.Cleared != 1 || stats.Growing != 3 {
		t.Fatalf("Stats() = %+v, want four plantings and one freed slot", stats)
	}
}

func TestAdvanceStaysWithinScanBudget(t *testing.T) {
	cfg := testFarmConfig()
	cfg.MaxScan = 64
	farm := impl.NewHarvestBoard(cfg)
	registerRegion(t, farm, "field", 8)
	registerCrop(t, farm, "wheat", 10, 10, 5)
	plots := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, plot := range plots {
		plantCrop(t, farm, plot, "field", "wheat", 100)
	}
	report, err := farm.Advance(110)
	if err != nil {
		t.Fatalf("Advance(110): %v", err)
	}
	if report.Opened != 6 || report.Closed != 0 || report.Revision != 7 {
		t.Fatalf("Advance(110) = %+v, want six windows opened at revision 7", report)
	}
	if got := farm.Stats().Scanned; got > cfg.MaxScan {
		t.Fatalf("Advance examined %d plots, want at most %d", got, cfg.MaxScan)
	}
	if got := farm.ReadyCount("field"); got != 6 {
		t.Fatalf("ReadyCount(field) = %d, want 6", got)
	}
	report, err = farm.Advance(121)
	if err != nil {
		t.Fatalf("Advance(121): %v", err)
	}
	if report.Opened != 0 || report.Closed != 6 || report.Revision != 8 {
		t.Fatalf("Advance(121) = %+v, want six windows closed at revision 8", report)
	}
	if got := farm.WitheredCount("field"); got != 6 {
		t.Fatalf("WitheredCount(field) = %d, want 6", got)
	}
	stats := farm.Stats()
	if stats.Opened != 6 || stats.Closed != 6 || stats.Ready != 0 || stats.Withered != 6 || stats.Scanned > cfg.MaxScan {
		t.Fatalf("Stats() = %+v, want six opened and six closed windows inside the scan budget", stats)
	}
}

func TestCheckpointRoundTripKeepsPlots(t *testing.T) {
	farm := newFarm(t)
	registerRegion(t, farm, "field", 4)
	registerRegion(t, farm, "lake", 4)
	registerCrop(t, farm, "wheat", 20, 30, 5)
	registerCrop(t, farm, "corn", 40, 20, 3)
	plantCrop(t, farm, "p0", "field", "wheat", 100)
	plantCrop(t, farm, "p1", "lake", "corn", 100)
	if _, err := farm.Tend("p0"); err != nil {
		t.Fatalf("Tend(p0): %v", err)
	}
	if _, err := farm.Advance(115); err != nil {
		t.Fatalf("Advance(115): %v", err)
	}
	data, err := farm.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewHarvestBoard(impl.FarmConfig{MaxPlots: 4, MaxRegions: 4, MaxCrops: 4, MaxScan: 16, TendStep: 7})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxPlots != 4 || got.MaxScan != 16 || got.TendStep != 7 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	first, ok := fresh.PlotState("p0")
	if !ok || first.Plot != "p0" || first.Region != "field" || first.Crop != "wheat" || first.Stage != impl.StageReady || first.ReadyAt != 115 || first.ExpiresAt != 145 || first.Revision != 4 {
		t.Fatalf("PlotState(p0) after restore = %+v/%v, want the ready tended plot", first, ok)
	}
	second, ok := fresh.PlotState("p1")
	if !ok || second.Stage != impl.StageGrowing || second.Crop != "corn" || second.Revision != 2 {
		t.Fatalf("PlotState(p1) after restore = %+v/%v, want the untouched corn plot", second, ok)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.ReadyCount("field"); got != 1 {
		t.Fatalf("ReadyCount(field) after restore = %d, want 1", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-farm-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrFarmSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrFarmSnapshot", i, len(payload), err)
		}
		if plot, ok := fresh.PlotState("p0"); !ok || plot.Stage != impl.StageReady || plot.Revision != 4 {
			t.Fatalf("PlotState(p0) after rejected payload %d = %+v/%v, want the plot unchanged", i, plot, ok)
		}
	}
	harvested, err := fresh.Harvest("p0", "carol", 120)
	if err != nil {
		t.Fatalf("Harvest after restore: %v", err)
	}
	if harvested.Gain != 5 || harvested.Harvested != 1 || harvested.Revision != 5 {
		t.Fatalf("Harvest after restore = %+v, want five wheat at revision 5", harvested)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Harvested != 1 || stats.Ready != 0 {
		t.Fatalf("Stats() after restore = %+v, want one restore and one harvest", stats)
	}
}

func TestParallelHarvestsOnDistinctPlots(t *testing.T) {
	farm := newFarm(t)
	registerRegion(t, farm, "field", 8)
	registerCrop(t, farm, "wheat", 10, 20, 5)
	plots := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, plot := range plots {
		plantCrop(t, farm, plot, "field", "wheat", 100)
	}
	if _, err := farm.Advance(110); err != nil {
		t.Fatalf("Advance(110): %v", err)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(plots))
	for i, plot := range plots {
		wg.Add(1)
		go func(id, player string) {
			defer wg.Done()
			if _, err := farm.Harvest(id, player, 110); err != nil {
				failures <- err
			}
		}(plot, "p"+string(rune('0'+i)))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Harvest: %v", err)
	}
	for _, plot := range plots {
		view, ok := farm.PlotState(plot)
		if !ok || view.Stage != impl.StageEmpty || view.Harvested != 1 {
			t.Fatalf("PlotState(%s) = %+v/%v, want an empty harvested plot", plot, view, ok)
		}
	}
	if got := farm.ReadyCount("field"); got != 0 {
		t.Fatalf("ReadyCount(field) = %d, want 0", got)
	}
	stats := farm.Stats()
	if stats.Harvested != 6 || stats.Rejected != 0 || stats.Ready != 0 {
		t.Fatalf("Stats() = %+v, want six harvests and no rejections", stats)
	}
	if farm.Generation() != 13 {
		t.Fatalf("Generation() = %d, want 13 after six plantings, one advance and six harvests", farm.Generation())
	}
}

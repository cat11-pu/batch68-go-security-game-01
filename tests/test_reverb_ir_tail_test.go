package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-reverb-ir-tail"
)

func testReverbConfig() impl.ReverbConfig {
	return impl.ReverbConfig{
		MaxSpaces:          6,
		MaxTailFrames:      8000,
		MaxBands:           8,
		MaxBlockFrames:     256,
		MaxComparePerBlock: 32,
	}
}

func registerTestSpace(t *testing.T, r *impl.ReverbRack, id string, generation uint64) impl.SpaceView {
	t.Helper()
	view, err := r.RegisterSpace(id, generation)
	if err != nil {
		t.Fatalf("RegisterSpace(%q,%d): %v", id, generation, err)
	}
	return view
}

func loadTestIR(t *testing.T, r *impl.ReverbRack, id, irID string, bands, blockFrames int) impl.SpaceView {
	t.Helper()
	view, err := r.LoadIR(id, irID, bands, blockFrames)
	if err != nil {
		t.Fatalf("LoadIR(%q,%q,%d,%d): %v", id, irID, bands, blockFrames, err)
	}
	return view
}

func TestConfigureAdoptsTailBudgetBounds(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	want := impl.ReverbConfig{
		MaxSpaces:          8,
		MaxTailFrames:      16000,
		MaxBands:           12,
		MaxBlockFrames:     512,
		MaxComparePerBlock: 512,
	}
	if err := r.Configure(want); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := r.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	broken := want
	broken.MaxBlockFrames = 0
	if err := r.Configure(broken); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Configure(broken) = %v, want ErrInvalidArgument", err)
	}
	if got := r.Config(); got != want {
		t.Fatalf("Config() after rejection = %+v, want the previous %+v", got, want)
	}
	if stats := r.Stats(); stats.Spaces != 0 || stats.Loads != 0 || stats.Blocks != 0 || stats.Compares != 0 {
		t.Fatalf("Stats() = %+v, want an empty rack", stats)
	}
	if level := r.TailLevel("ghost"); level != 0 {
		t.Fatalf("TailLevel(ghost) = %d, want 0", level)
	}
	if compares := r.Compares(); compares != 0 {
		t.Fatalf("Compares() = %d, want 0 before any block", compares)
	}
}

func TestRegisterSpaceReportsEmptyIRAndBudget(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	want := impl.SpaceView{SpaceID: "room", Generation: 1, MixPPM: 1000000}
	view := registerTestSpace(t, r, "room", 1)
	if view != want {
		t.Fatalf("RegisterSpace = %+v, want %+v", view, want)
	}
	stored, ok := r.SpaceInfo("room")
	if !ok || stored != want {
		t.Fatalf("SpaceInfo = %+v/%v, want the registered space", stored, ok)
	}
	if _, ok := r.SpaceInfo("ghost"); ok {
		t.Fatal("SpaceInfo(ghost) reported a space")
	}
	if spaces := r.ListSpaces(); len(spaces) != 1 || spaces[0] != want {
		t.Fatalf("ListSpaces() = %+v, want one space", spaces)
	}
	if id, ok := r.IRInfo("room"); !ok || id != "" {
		t.Fatalf("IRInfo = %q/%v, want an empty response", id, ok)
	}
	if frames, ok := r.TailFrames("room"); !ok || frames != 0 {
		t.Fatalf("TailFrames = %d/%v, want a zero budget", frames, ok)
	}
	if mix, ok := r.Mix("room"); !ok || mix != 1000000 {
		t.Fatalf("Mix = %d/%v, want the full wet mix", mix, ok)
	}
	if energy, ok := r.BandEnergy("room", 0); ok || energy != 0 {
		t.Fatalf("BandEnergy = %d/%v, want no band ledger", energy, ok)
	}
	if stats := r.Stats(); stats.Spaces != 1 || stats.Registers != 1 {
		t.Fatalf("Stats() = %+v, want one registered space", stats)
	}
}

func TestRegisterRejectsInvalidDuplicateAndCap(t *testing.T) {
	cfg := testReverbConfig()
	cfg.MaxSpaces = 2
	r := impl.NewReverbRack(cfg)
	if _, err := r.RegisterSpace("", 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty space id error = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.RegisterSpace("room", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero generation error = %v, want ErrInvalidArgument", err)
	}
	if stats := r.Stats(); stats.Spaces != 0 || stats.Registers != 0 {
		t.Fatalf("Stats() = %+v, want no spaces after rejected registrations", stats)
	}
	registerTestSpace(t, r, "room", 1)
	if _, err := r.RegisterSpace("room", 2); !errors.Is(err, impl.ErrSpaceExists) {
		t.Fatalf("duplicate registration error = %v, want ErrSpaceExists", err)
	}
	if view, ok := r.SpaceInfo("room"); !ok || view.Generation != 1 {
		t.Fatalf("SpaceInfo = %+v/%v, want the original generation", view, ok)
	}
	registerTestSpace(t, r, "a", 2)
	if _, err := r.RegisterSpace("b", 3); !errors.Is(err, impl.ErrSpaceCap) {
		t.Fatalf("registration over the space cap = %v, want ErrSpaceCap", err)
	}
	if stats := r.Stats(); stats.Spaces != 2 || stats.Registers != 2 {
		t.Fatalf("Stats() = %+v, want two spaces", stats)
	}
}

func TestLoadIRReportsBandsAndBlockFrames(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	registerTestSpace(t, r, "room", 1)
	want := impl.SpaceView{
		SpaceID:      "room",
		Generation:   1,
		IRID:         "hall",
		IRGeneration: 1,
		Bands:        4,
		BlockFrames:  128,
		MixPPM:       1000000,
	}
	view := loadTestIR(t, r, "room", "hall", 4, 128)
	if view != want {
		t.Fatalf("LoadIR = %+v, want %+v", view, want)
	}
	if id, ok := r.IRInfo("room"); !ok || id != "hall" {
		t.Fatalf("IRInfo = %q/%v, want hall", id, ok)
	}
	if frames, ok := r.TailFrames("room"); !ok || frames != 0 {
		t.Fatalf("TailFrames = %d/%v, want a zero budget", frames, ok)
	}
	if stats := r.Stats(); stats.Loads != 1 {
		t.Fatalf("Stats() = %+v, want one load", stats)
	}
}

func TestLoadIRRejectsBadIRAndSecondLoad(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	registerTestSpace(t, r, "room", 1)
	bad := []struct {
		irID        string
		bands       int
		blockFrames int
	}{
		{"", 4, 128},
		{"hall", 0, 128},
		{"hall", 9, 128},
		{"hall", 4, 0},
		{"hall", 4, 257},
	}
	for i, c := range bad {
		if _, err := r.LoadIR("room", c.irID, c.bands, c.blockFrames); !errors.Is(err, impl.ErrIRInvalid) {
			t.Fatalf("LoadIR(bad %d) = %v, want ErrIRInvalid", i, err)
		}
	}
	if view, ok := r.SpaceInfo("room"); !ok || view.IRID != "" || view.IRGeneration != 0 || view.Bands != 0 || view.BlockFrames != 0 {
		t.Fatalf("SpaceInfo = %+v/%v, want no impulse response loaded", view, ok)
	}
	loadTestIR(t, r, "room", "hall", 4, 128)
	if _, err := r.LoadIR("room", "plate", 4, 128); !errors.Is(err, impl.ErrIRInvalid) {
		t.Fatalf("second LoadIR error = %v, want ErrIRInvalid", err)
	}
	if id, ok := r.IRInfo("room"); !ok || id != "hall" {
		t.Fatalf("IRInfo = %q/%v, want the original hall", id, ok)
	}
	if view, ok := r.SpaceInfo("room"); !ok || view.IRGeneration != 1 {
		t.Fatalf("SpaceInfo = %+v/%v, want response generation 1", view, ok)
	}
	if _, err := r.LoadIR("ghost", "hall", 4, 128); !errors.Is(err, impl.ErrSpaceMissing) {
		t.Fatalf("LoadIR(ghost) error = %v, want ErrSpaceMissing", err)
	}
	if stats := r.Stats(); stats.Loads != 1 {
		t.Fatalf("Stats() = %+v, want one successful load", stats)
	}
}

func TestSetTailFramesEnforcesLimit(t *testing.T) {
	cfg := testReverbConfig()
	cfg.MaxTailFrames = 1000
	r := impl.NewReverbRack(cfg)
	registerTestSpace(t, r, "room", 1)
	loadTestIR(t, r, "room", "hall", 4, 128)
	if _, err := r.SetTailFrames("room", 1001); !errors.Is(err, impl.ErrTailLimit) {
		t.Fatalf("tail over the limit error = %v, want ErrTailLimit", err)
	}
	if frames, ok := r.TailFrames("room"); !ok || frames != 0 {
		t.Fatalf("TailFrames = %d/%v, want the original zero", frames, ok)
	}
	if view, ok := r.SpaceInfo("room"); !ok || view.TailFrames != 0 {
		t.Fatalf("SpaceInfo = %+v/%v, want the original budget", view, ok)
	}
	if _, err := r.SetTailFrames("room", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative tail budget error = %v, want ErrInvalidArgument", err)
	}
	if frames, ok := r.TailFrames("room"); !ok || frames != 0 {
		t.Fatalf("TailFrames = %d/%v, want the original zero", frames, ok)
	}
	view, err := r.SetTailFrames("room", 1000)
	if err != nil {
		t.Fatalf("tail at the limit: %v", err)
	}
	if view.TailFrames != 1000 {
		t.Fatalf("SetTailFrames = %+v, want a budget of 1000", view)
	}
	if frames, ok := r.TailFrames("room"); !ok || frames != 1000 {
		t.Fatalf("TailFrames = %d/%v, want 1000", frames, ok)
	}
	if _, err := r.SetTailFrames("ghost", 10); !errors.Is(err, impl.ErrSpaceMissing) {
		t.Fatalf("SetTailFrames(ghost) error = %v, want ErrSpaceMissing", err)
	}
}

func TestSetTailFramesTrimsStoredTail(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	registerTestSpace(t, r, "room", 1)
	loadTestIR(t, r, "room", "hall", 4, 100)
	if _, err := r.SetTailFrames("room", 2000); err != nil {
		t.Fatalf("SetTailFrames: %v", err)
	}
	tail, err := r.ProcessBlock("room", 1, 900)
	if err != nil {
		t.Fatalf("ProcessBlock: %v", err)
	}
	if tail.Frames != 900 || tail.Dropped != 0 || tail.Segments != 9 {
		t.Fatalf("ProcessBlock = %+v, want 900 frames in nine segments", tail)
	}
	if energy, ok := r.BandEnergy("room", 0); !ok || energy != 900 {
		t.Fatalf("BandEnergy(0) = %d/%v, want 900", energy, ok)
	}
	view, err := r.SetTailFrames("room", 400)
	if err != nil {
		t.Fatalf("shrink SetTailFrames: %v", err)
	}
	if view.TailFrames != 400 {
		t.Fatalf("SetTailFrames = %+v, want a budget of 400", view)
	}
	if level := r.TailLevel("room"); level != 400 {
		t.Fatalf("TailLevel = %d, want the trimmed 400", level)
	}
	for band, want := range []int64{400, 800, 1200, 1600} {
		if energy, ok := r.BandEnergy("room", band); !ok || energy != want {
			t.Fatalf("BandEnergy(%d) = %d/%v, want %d", band, energy, ok, want)
		}
	}
	if _, err := r.SetTailFrames("room", 0); err != nil {
		t.Fatalf("zero SetTailFrames: %v", err)
	}
	if level := r.TailLevel("room"); level != 0 {
		t.Fatalf("TailLevel = %d, want 0", level)
	}
	if energy, ok := r.BandEnergy("room", 3); !ok || energy != 0 {
		t.Fatalf("BandEnergy(3) = %d/%v, want 0", energy, ok)
	}
	tail, err = r.ProcessBlock("room", 1, 100)
	if err != nil {
		t.Fatalf("ProcessBlock after zero budget: %v", err)
	}
	if tail.Frames != 0 || tail.Dropped != 100 || tail.Segments != 0 || tail.Energy != 0 {
		t.Fatalf("ProcessBlock = %+v, want every frame dropped", tail)
	}
	if level := r.TailLevel("room"); level != 0 {
		t.Fatalf("TailLevel = %d, want 0", level)
	}
}

func TestProcessBlockSplitsIntoSegments(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	registerTestSpace(t, r, "room", 1)
	loadTestIR(t, r, "room", "hall", 4, 128)
	if _, err := r.SetTailFrames("room", 2000); err != nil {
		t.Fatalf("SetTailFrames: %v", err)
	}
	tail, err := r.ProcessBlock("room", 1, 500)
	if err != nil {
		t.Fatalf("ProcessBlock: %v", err)
	}
	want := impl.TailView{
		SpaceID:  "room",
		IRID:     "hall",
		Frames:   500,
		Dropped:  0,
		Segments: 4,
		Energy:   5000,
	}
	if tail != want {
		t.Fatalf("ProcessBlock = %+v, want %+v", tail, want)
	}
	if level := r.TailLevel("room"); level != 500 {
		t.Fatalf("TailLevel = %d, want 500", level)
	}
	for band, want := range []int64{500, 1000, 1500, 2000} {
		if energy, ok := r.BandEnergy("room", band); !ok || energy != want {
			t.Fatalf("BandEnergy(%d) = %d/%v, want %d", band, energy, ok, want)
		}
	}
	if _, ok := r.BandEnergy("room", 4); ok {
		t.Fatal("BandEnergy(4) reported a band that does not exist")
	}
	if _, ok := r.BandEnergy("room", -1); ok {
		t.Fatal("BandEnergy(-1) reported a band that does not exist")
	}
	if stats := r.Stats(); stats.Blocks != 1 || stats.Segments != 4 || stats.Tails != 500 || stats.Dropped != 0 || stats.Compares != 1 {
		t.Fatalf("Stats() = %+v, want one block with four segments", stats)
	}
	if compares := r.Compares(); compares != 1 {
		t.Fatalf("Compares() = %d, want 1", compares)
	}
}

func TestProcessBlockRespectsTailBudget(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	registerTestSpace(t, r, "room", 1)
	loadTestIR(t, r, "room", "hall", 4, 100)
	if _, err := r.SetTailFrames("room", 300); err != nil {
		t.Fatalf("SetTailFrames: %v", err)
	}
	tail, err := r.ProcessBlock("room", 1, 500)
	if err != nil {
		t.Fatalf("ProcessBlock: %v", err)
	}
	want := impl.TailView{
		SpaceID:  "room",
		IRID:     "hall",
		Frames:   300,
		Dropped:  200,
		Segments: 3,
		Energy:   3000,
	}
	if tail != want {
		t.Fatalf("ProcessBlock = %+v, want %+v", tail, want)
	}
	if level := r.TailLevel("room"); level != 300 {
		t.Fatalf("TailLevel = %d, want the budget 300", level)
	}
	if energy, ok := r.BandEnergy("room", 0); !ok || energy != 300 {
		t.Fatalf("BandEnergy(0) = %d/%v, want 300", energy, ok)
	}
	if energy, ok := r.BandEnergy("room", 3); !ok || energy != 1200 {
		t.Fatalf("BandEnergy(3) = %d/%v, want 1200", energy, ok)
	}
	tail, err = r.ProcessBlock("room", 1, 100)
	if err != nil {
		t.Fatalf("second ProcessBlock: %v", err)
	}
	if tail.Frames != 0 || tail.Dropped != 100 || tail.Segments != 0 || tail.Energy != 0 || tail.IRID != "hall" {
		t.Fatalf("second ProcessBlock = %+v, want a fully dropped block", tail)
	}
	if level := r.TailLevel("room"); level != 300 {
		t.Fatalf("TailLevel = %d, want the budget 300", level)
	}
	if stats := r.Stats(); stats.Blocks != 2 || stats.Tails != 300 || stats.Dropped != 300 || stats.Segments != 3 {
		t.Fatalf("Stats() = %+v, want two blocks with 300 retained and 300 dropped frames", stats)
	}
}

func TestProcessBlockRejectsStaleGeneration(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	registerTestSpace(t, r, "room", 1)
	loadTestIR(t, r, "room", "hall", 2, 64)
	if _, err := r.SetTailFrames("room", 1000); err != nil {
		t.Fatalf("SetTailFrames: %v", err)
	}
	tail, err := r.ProcessBlock("room", 1, 100)
	if err != nil {
		t.Fatalf("ProcessBlock: %v", err)
	}
	if tail.Frames != 100 || tail.Segments != 2 || tail.Energy != 300 {
		t.Fatalf("ProcessBlock = %+v, want 100 frames in two segments", tail)
	}
	if _, err := r.ProcessBlock("room", 2, 100); !errors.Is(err, impl.ErrStaleIR) {
		t.Fatalf("next generation error = %v, want ErrStaleIR", err)
	}
	if _, err := r.ProcessBlock("room", 0, 100); !errors.Is(err, impl.ErrStaleIR) {
		t.Fatalf("zero generation error = %v, want ErrStaleIR", err)
	}
	if _, err := r.ProcessBlock("room", 1, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero frames error = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.ProcessBlock("room", 1, -5); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative frames error = %v, want ErrInvalidArgument", err)
	}
	if level := r.TailLevel("room"); level != 100 {
		t.Fatalf("TailLevel = %d, want the untouched 100", level)
	}
	if energy, ok := r.BandEnergy("room", 0); !ok || energy != 100 {
		t.Fatalf("BandEnergy(0) = %d/%v, want 100", energy, ok)
	}
	if energy, ok := r.BandEnergy("room", 1); !ok || energy != 200 {
		t.Fatalf("BandEnergy(1) = %d/%v, want 200", energy, ok)
	}
	if stats := r.Stats(); stats.Blocks != 1 || stats.Tails != 100 || stats.Segments != 2 || stats.Compares != 1 {
		t.Fatalf("Stats() = %+v, want the rejected writes to leave no trace", stats)
	}
	if _, err := r.ProcessBlock("ghost", 1, 10); !errors.Is(err, impl.ErrSpaceMissing) {
		t.Fatalf("ProcessBlock(ghost) error = %v, want ErrSpaceMissing", err)
	}
	registerTestSpace(t, r, "cave", 2)
	if _, err := r.ProcessBlock("cave", 0, 10); !errors.Is(err, impl.ErrStaleIR) {
		t.Fatalf("ProcessBlock without a response error = %v, want ErrStaleIR", err)
	}
}

func TestBeginCrossfadeKeepsOldTailAndRejectsStale(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	registerTestSpace(t, r, "room", 1)
	loadTestIR(t, r, "room", "hall", 4, 128)
	if _, err := r.SetTailFrames("room", 2000); err != nil {
		t.Fatalf("SetTailFrames: %v", err)
	}
	if _, err := r.ProcessBlock("room", 1, 600); err != nil {
		t.Fatalf("ProcessBlock: %v", err)
	}
	for _, generation := range []uint64{3, 1, 0} {
		if _, err := r.BeginCrossfade("room", "plate", generation); !errors.Is(err, impl.ErrStaleIR) {
			t.Fatalf("BeginCrossfade(generation %d) = %v, want ErrStaleIR", generation, err)
		}
	}
	if _, err := r.BeginCrossfade("room", "", 2); !errors.Is(err, impl.ErrIRInvalid) {
		t.Fatalf("BeginCrossfade with an empty response = %v, want ErrIRInvalid", err)
	}
	if view, ok := r.SpaceInfo("room"); !ok || view.Crossfading || view.PendingIR != "" {
		t.Fatalf("SpaceInfo = %+v/%v, want no pending crossfade", view, ok)
	}
	registerTestSpace(t, r, "cave", 2)
	if _, err := r.BeginCrossfade("cave", "plate", 1); !errors.Is(err, impl.ErrIRInvalid) {
		t.Fatalf("BeginCrossfade without a response = %v, want ErrIRInvalid", err)
	}
	tail, err := r.BeginCrossfade("room", "plate", 2)
	if err != nil {
		t.Fatalf("BeginCrossfade: %v", err)
	}
	want := impl.TailView{
		SpaceID:   "room",
		IRID:      "hall",
		Frames:    600,
		Energy:    6000,
		Crossfade: true,
	}
	if tail != want {
		t.Fatalf("BeginCrossfade = %+v, want %+v", tail, want)
	}
	view, ok := r.SpaceInfo("room")
	if !ok || !view.Crossfading || view.PendingIR != "plate" || view.IRID != "hall" || view.IRGeneration != 1 {
		t.Fatalf("SpaceInfo = %+v/%v, want a pending plate crossfade over hall", view, ok)
	}
	if stats := r.Stats(); stats.Crossfades != 1 {
		t.Fatalf("Stats() = %+v, want one crossfade", stats)
	}
	if _, err := r.BeginCrossfade("room", "plate", 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("second BeginCrossfade = %v, want ErrInvalidArgument", err)
	}
	if view, ok := r.SpaceInfo("room"); !ok || view.PendingIR != "plate" || !view.Crossfading {
		t.Fatalf("SpaceInfo = %+v/%v, want the original pending crossfade", view, ok)
	}
	if stats := r.Stats(); stats.Crossfades != 1 {
		t.Fatalf("Stats() = %+v, want the rejected crossfade not to be counted", stats)
	}
}

func TestCommitIRSwapsAndResetsTail(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	registerTestSpace(t, r, "room", 1)
	loadTestIR(t, r, "room", "hall", 4, 128)
	if _, err := r.SetTailFrames("room", 2000); err != nil {
		t.Fatalf("SetTailFrames: %v", err)
	}
	if _, err := r.ProcessBlock("room", 1, 600); err != nil {
		t.Fatalf("ProcessBlock: %v", err)
	}
	if _, err := r.BeginCrossfade("room", "plate", 2); err != nil {
		t.Fatalf("BeginCrossfade: %v", err)
	}
	view, err := r.CommitIR("room")
	if err != nil {
		t.Fatalf("CommitIR: %v", err)
	}
	want := impl.SpaceView{
		SpaceID:      "room",
		Generation:   2,
		IRID:         "plate",
		IRGeneration: 2,
		Bands:        4,
		BlockFrames:  128,
		TailFrames:   2000,
		MixPPM:       1000000,
	}
	if view != want {
		t.Fatalf("CommitIR = %+v, want %+v", view, want)
	}
	if level := r.TailLevel("room"); level != 0 {
		t.Fatalf("TailLevel = %d, want the old ledger cleared", level)
	}
	if energy, ok := r.BandEnergy("room", 0); !ok || energy != 0 {
		t.Fatalf("BandEnergy(0) = %d/%v, want 0", energy, ok)
	}
	if energy, ok := r.BandEnergy("room", 3); !ok || energy != 0 {
		t.Fatalf("BandEnergy(3) = %d/%v, want 0", energy, ok)
	}
	if _, err := r.ProcessBlock("room", 1, 100); !errors.Is(err, impl.ErrStaleIR) {
		t.Fatalf("old generation write error = %v, want ErrStaleIR", err)
	}
	tail, err := r.ProcessBlock("room", 2, 300)
	if err != nil {
		t.Fatalf("ProcessBlock after commit: %v", err)
	}
	wantTail := impl.TailView{
		SpaceID:  "room",
		IRID:     "plate",
		Frames:   300,
		Segments: 3,
		Energy:   3000,
	}
	if tail != wantTail {
		t.Fatalf("ProcessBlock = %+v, want %+v", tail, wantTail)
	}
	if level := r.TailLevel("room"); level != 300 {
		t.Fatalf("TailLevel = %d, want 300", level)
	}
	if energy, ok := r.BandEnergy("room", 0); !ok || energy != 300 {
		t.Fatalf("BandEnergy(0) = %d/%v, want 300", energy, ok)
	}
	if energy, ok := r.BandEnergy("room", 3); !ok || energy != 1200 {
		t.Fatalf("BandEnergy(3) = %d/%v, want 1200", energy, ok)
	}
	if _, err := r.CommitIR("room"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("CommitIR without a pending response = %v, want ErrInvalidArgument", err)
	}
	if stats := r.Stats(); stats.Commits != 1 || stats.Crossfades != 1 || stats.Blocks != 2 || stats.Tails != 900 {
		t.Fatalf("Stats() = %+v, want one commit and two blocks", stats)
	}
}

func TestCancelFlushMixAndRemove(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	registerTestSpace(t, r, "room", 1)
	loadTestIR(t, r, "room", "hall", 2, 64)
	view, err := r.SetMix("room", 500000)
	if err != nil {
		t.Fatalf("SetMix: %v", err)
	}
	if view.MixPPM != 500000 {
		t.Fatalf("SetMix = %+v, want 500000 ppm", view)
	}
	if mix, ok := r.Mix("room"); !ok || mix != 500000 {
		t.Fatalf("Mix = %d/%v, want 500000", mix, ok)
	}
	if _, err := r.SetMix("room", 1000001); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("mix over one = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.SetMix("room", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative mix = %v, want ErrInvalidArgument", err)
	}
	if mix, ok := r.Mix("room"); !ok || mix != 500000 {
		t.Fatalf("Mix = %d/%v, want the original 500000", mix, ok)
	}
	if _, err := r.SetTailFrames("room", 1000); err != nil {
		t.Fatalf("SetTailFrames: %v", err)
	}
	if _, err := r.ProcessBlock("room", 1, 200); err != nil {
		t.Fatalf("ProcessBlock: %v", err)
	}
	if _, err := r.BeginCrossfade("room", "plate", 2); err != nil {
		t.Fatalf("BeginCrossfade: %v", err)
	}
	view, err = r.CancelCrossfade("room")
	if err != nil {
		t.Fatalf("CancelCrossfade: %v", err)
	}
	if view.Crossfading || view.PendingIR != "" || view.IRID != "hall" || view.IRGeneration != 1 {
		t.Fatalf("CancelCrossfade = %+v, want the old hall alone", view)
	}
	if stats := r.Stats(); stats.Cancels != 1 {
		t.Fatalf("Stats() = %+v, want one cancel", stats)
	}
	if _, err := r.CancelCrossfade("room"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("second CancelCrossfade = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.CommitIR("room"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("CommitIR without a pending response = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.BeginCrossfade("room", "plate", 2); err != nil {
		t.Fatalf("second BeginCrossfade: %v", err)
	}
	tail, err := r.Flush("room")
	if err != nil {
		t.Fatalf("Flush: %v", err)
	}
	want := impl.TailView{SpaceID: "room", IRID: "hall", Crossfade: true}
	if tail != want {
		t.Fatalf("Flush = %+v, want %+v", tail, want)
	}
	if level := r.TailLevel("room"); level != 0 {
		t.Fatalf("TailLevel = %d, want 0", level)
	}
	if energy, ok := r.BandEnergy("room", 0); !ok || energy != 0 {
		t.Fatalf("BandEnergy(0) = %d/%v, want 0", energy, ok)
	}
	if stats := r.Stats(); stats.Flushes != 1 {
		t.Fatalf("Stats() = %+v, want one flush", stats)
	}
	if err := r.RemoveSpace("room"); err != nil {
		t.Fatalf("RemoveSpace: %v", err)
	}
	if _, ok := r.SpaceInfo("room"); ok {
		t.Fatal("room survived RemoveSpace")
	}
	if level := r.TailLevel("room"); level != 0 {
		t.Fatalf("TailLevel after remove = %d, want 0", level)
	}
	if spaces := r.ListSpaces(); len(spaces) != 0 {
		t.Fatalf("ListSpaces() = %+v, want no spaces", spaces)
	}
	if stats := r.Stats(); stats.Spaces != 0 || stats.Removes != 1 {
		t.Fatalf("Stats() = %+v, want no spaces and one removal", stats)
	}
	if err := r.RemoveSpace("room"); !errors.Is(err, impl.ErrSpaceMissing) {
		t.Fatalf("second RemoveSpace = %v, want ErrSpaceMissing", err)
	}
	if _, err := r.SetMix("ghost", 0); !errors.Is(err, impl.ErrSpaceMissing) {
		t.Fatalf("SetMix(ghost) = %v, want ErrSpaceMissing", err)
	}
}

func TestSnapshotRestoresTailBudgetAndCrossfade(t *testing.T) {
	r := impl.NewReverbRack(testReverbConfig())
	registerTestSpace(t, r, "room", 1)
	registerTestSpace(t, r, "cave", 2)
	loadTestIR(t, r, "room", "hall", 4, 128)
	if _, err := r.SetTailFrames("room", 3000); err != nil {
		t.Fatalf("SetTailFrames: %v", err)
	}
	if _, err := r.ProcessBlock("room", 1, 700); err != nil {
		t.Fatalf("ProcessBlock: %v", err)
	}
	if _, err := r.BeginCrossfade("room", "plate", 2); err != nil {
		t.Fatalf("BeginCrossfade: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := impl.NewReverbRack(testReverbConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	want := impl.SpaceView{
		SpaceID:      "room",
		Generation:   1,
		IRID:         "hall",
		IRGeneration: 1,
		Bands:        4,
		BlockFrames:  128,
		TailFrames:   3000,
		MixPPM:       1000000,
		Crossfading:  true,
		PendingIR:    "plate",
	}
	view, ok := restored.SpaceInfo("room")
	if !ok || view != want {
		t.Fatalf("SpaceInfo after restore = %+v/%v, want %+v", view, ok, want)
	}
	if level := restored.TailLevel("room"); level != 700 {
		t.Fatalf("TailLevel after restore = %d, want 700", level)
	}
	if energy, ok := restored.BandEnergy("room", 0); !ok || energy != 700 {
		t.Fatalf("BandEnergy(0) after restore = %d/%v, want 700", energy, ok)
	}
	if energy, ok := restored.BandEnergy("room", 3); !ok || energy != 2800 {
		t.Fatalf("BandEnergy(3) after restore = %d/%v, want 2800", energy, ok)
	}
	if _, ok := restored.SpaceInfo("cave"); !ok {
		t.Fatal("cave missing after restore")
	}
	if stats := restored.Stats(); stats.Spaces != 2 || stats.Registers != 2 || stats.Loads != 1 || stats.Crossfades != 1 || stats.Blocks != 1 || stats.Tails != 700 || stats.Compares != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters", stats)
	}
	committed, err := restored.CommitIR("room")
	if err != nil {
		t.Fatalf("CommitIR after restore: %v", err)
	}
	if committed.IRID != "plate" || committed.IRGeneration != 2 || committed.Generation != 2 {
		t.Fatalf("CommitIR after restore = %+v, want plate at generation 2", committed)
	}
	if level := restored.TailLevel("room"); level != 0 {
		t.Fatalf("TailLevel after commit = %d, want 0", level)
	}
	bad := [][]byte{nil, {}, []byte("{"), data[:len(data)/2]}
	for i, payload := range bad {
		if err := restored.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		view, ok := restored.SpaceInfo("room")
		if !ok || view.IRID != "plate" || view.IRGeneration != 2 || view.Crossfading || view.PendingIR != "" {
			t.Fatalf("SpaceInfo after rejected payload %d = %+v/%v, want the untouched space", i, view, ok)
		}
		if level := restored.TailLevel("room"); level != 0 {
			t.Fatalf("TailLevel after rejected payload %d = %d, want 0", i, level)
		}
		if _, ok := restored.SpaceInfo("cave"); !ok {
			t.Fatalf("cave missing after rejected payload %d", i)
		}
		if stats := restored.Stats(); stats.Blocks != 1 {
			t.Fatalf("Stats() after rejected payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestConcurrentSpacesAndWideRackKeepSeparateLedgers(t *testing.T) {
	cfg := testReverbConfig()
	cfg.MaxSpaces = 8
	r := impl.NewReverbRack(cfg)
	ids := []string{"s1", "s2", "s3", "s4"}
	for i, id := range ids {
		registerTestSpace(t, r, id, uint64(i+1))
		loadTestIR(t, r, id, "hall", 4, 64)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(index int, space string) {
			defer wg.Done()
			if _, err := r.SetTailFrames(space, 1000+index*100); err != nil {
				errs[index] = err
				return
			}
			_, errs[index] = r.ProcessBlock(space, 1, 100+index*10)
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("space %q failed: %v", id, errs[i])
		}
		wantLevel := 100 + i*10
		if level := r.TailLevel(id); level != wantLevel {
			t.Fatalf("TailLevel(%q) = %d, want %d", id, level, wantLevel)
		}
		if frames, ok := r.TailFrames(id); !ok || frames != 1000+i*100 {
			t.Fatalf("TailFrames(%q) = %d/%v, want %d", id, frames, ok, 1000+i*100)
		}
		if energy, ok := r.BandEnergy(id, 0); !ok || energy != int64(wantLevel) {
			t.Fatalf("BandEnergy(%q,0) = %d/%v, want %d", id, energy, ok, wantLevel)
		}
	}
	if stats := r.Stats(); stats.Spaces != 4 || stats.Blocks != 4 || stats.Tails != 460 || stats.Compares != 4 {
		t.Fatalf("Stats() = %+v, want four spaces and four blocks", stats)
	}
	if compares := r.Compares(); compares != 1 {
		t.Fatalf("Compares() = %d, want 1 per block", compares)
	}

	wideCfg := testReverbConfig()
	wideCfg.MaxSpaces = 1200
	wideCfg.MaxTailFrames = 64
	wideCfg.MaxBands = 2
	wideCfg.MaxBlockFrames = 64
	wideCfg.MaxComparePerBlock = 8
	wide := impl.NewReverbRack(wideCfg)
	const spaceCount = 1100
	for i := 0; i < spaceCount; i++ {
		id := fmt.Sprintf("w%04d", i)
		registerTestSpace(t, wide, id, uint64(i+1))
		loadTestIR(t, wide, id, "hall", 1, 64)
		if _, err := wide.SetTailFrames(id, 64); err != nil {
			t.Fatalf("SetTailFrames(%q): %v", id, err)
		}
	}
	tail, err := wide.ProcessBlock("w1099", 1, 32)
	if err != nil {
		t.Fatalf("ProcessBlock on the wide rack: %v", err)
	}
	if tail.Frames != 32 || tail.Segments != 1 || tail.Energy != 32 {
		t.Fatalf("ProcessBlock on the wide rack = %+v, want 32 frames in one segment", tail)
	}
	if level := wide.TailLevel("w1099"); level != 32 {
		t.Fatalf("TailLevel = %d, want 32", level)
	}
	compares := wide.Compares()
	if compares != 1 || compares > int64(wideCfg.MaxComparePerBlock) {
		t.Fatalf("Compares() = %d, want 1 and at most %d", compares, wideCfg.MaxComparePerBlock)
	}
	if stats := wide.Stats(); stats.Spaces != spaceCount || stats.Blocks != 1 {
		t.Fatalf("Stats() = %+v, want %d spaces and one block", stats, spaceCount)
	}
}

package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-color-gamut-convert"
)

func testBandConfig() impl.BandConfig {
	return impl.BandConfig{
		MaxSpaces:       4,
		MaxBands:        8,
		MaxPixelsPerRev: 100000,
		MaxScanPerRemap: 16,
	}
}

func registerTestSpace(t *testing.T, g *impl.GamutBandRemap, id, output string) impl.SpaceView {
	t.Helper()
	view, err := g.RegisterSpace(id, output)
	if err != nil {
		t.Fatalf("RegisterSpace(%q,%q): %v", id, output, err)
	}
	return view
}

func addTestBand(t *testing.T, g *impl.GamutBandRemap, id string, startCode, endCode, gainPPM int) impl.BandView {
	t.Helper()
	band, err := g.AddBand(id, startCode, endCode, gainPPM)
	if err != nil {
		t.Fatalf("AddBand(%q,%d,%d,%d): %v", id, startCode, endCode, gainPPM, err)
	}
	return band
}

func sealTestRevision(t *testing.T, g *impl.GamutBandRemap, id string, want uint64) impl.SpaceView {
	t.Helper()
	view, err := g.SealRevision(id)
	if err != nil {
		t.Fatalf("SealRevision(%q): %v", id, err)
	}
	if view.Revision != want {
		t.Fatalf("SealRevision(%q) = %+v, want revision %d", id, view, want)
	}
	return view
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	want := impl.BandConfig{
		MaxSpaces:       6,
		MaxBands:        12,
		MaxPixelsPerRev: 200000,
		MaxScanPerRemap: 24,
	}
	if err := g.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := g.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := g.Stats(); stats.Spaces != 0 || stats.Bands != 0 || stats.Remaps != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
	if _, ok := g.OutputSpace("ghost"); ok {
		t.Fatal("OutputSpace reports an unknown space")
	}
}

func TestApplyLimitsRejectsInvalid(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	bad := []impl.BandConfig{
		{MaxSpaces: 0, MaxBands: 8, MaxPixelsPerRev: 100000, MaxScanPerRemap: 16},
		{MaxSpaces: 4, MaxBands: 0, MaxPixelsPerRev: 100000, MaxScanPerRemap: 16},
		{MaxSpaces: 4, MaxBands: 8, MaxPixelsPerRev: 0, MaxScanPerRemap: 16},
		{MaxSpaces: 4, MaxBands: 8, MaxPixelsPerRev: 100000, MaxScanPerRemap: 0},
	}
	for i, cfg := range bad {
		if err := g.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(case %d) = %v, want ErrInvalidArgument", i, err)
		}
		if got := g.Limits(); got != testBandConfig() {
			t.Fatalf("Limits() after rejected case %d = %+v, want the original bounds", i, got)
		}
	}
}

func TestRegisterSpaceReportsDraft(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	view := registerTestSpace(t, g, "srgb", "display-p3")
	want := impl.SpaceView{SpaceID: "srgb", Output: "display-p3"}
	if view != want {
		t.Fatalf("RegisterSpace = %+v, want %+v", view, want)
	}
	if output, ok := g.OutputSpace("srgb"); !ok || output != "display-p3" {
		t.Fatalf("OutputSpace = %q/%v, want display-p3", output, ok)
	}
	stored, ok := g.SpaceInfo("srgb")
	if !ok || stored != want {
		t.Fatalf("SpaceInfo = %+v/%v, want the registered space", stored, ok)
	}
	list := g.ListSpaces()
	if len(list) != 1 || list[0] != want {
		t.Fatalf("ListSpaces() = %+v, want the registered space", list)
	}
	if stats := g.Stats(); stats.Spaces != 1 || stats.Registers != 1 || stats.Bands != 0 {
		t.Fatalf("Stats() = %+v, want one registered space", stats)
	}
}

func TestRegisterRejectsInvalidSpace(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	if _, err := g.RegisterSpace("", "display-p3"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty space id = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.RegisterSpace("srgb", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty output space = %v, want ErrInvalidArgument", err)
	}
	if stats := g.Stats(); stats.Spaces != 0 || stats.Registers != 0 {
		t.Fatalf("Stats() = %+v, want no spaces after rejected registrations", stats)
	}
}

func TestAddBandOrdersAndRemoves(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	registerTestSpace(t, g, "srgb", "display-p3")
	first := addTestBand(t, g, "srgb", 0, 99, 1000000)
	if want := (impl.BandView{SpaceID: "srgb", StartCode: 0, EndCode: 99, GainPPM: 1000000}); first != want {
		t.Fatalf("AddBand = %+v, want %+v", first, want)
	}
	addTestBand(t, g, "srgb", 100, 199, 900000)
	addTestBand(t, g, "srgb", 300, 399, 950000)
	band, ok := g.BandAt("srgb", 100)
	if !ok || band.StartCode != 100 || band.EndCode != 199 || band.GainPPM != 900000 {
		t.Fatalf("BandAt(100) = %+v/%v, want the second band", band, ok)
	}
	list := g.Bands("srgb")
	if len(list) != 3 || list[0].StartCode != 0 || list[1].StartCode != 100 || list[2].StartCode != 300 {
		t.Fatalf("Bands() = %+v, want starts 0,100,300", list)
	}
	info, ok := g.SpaceInfo("srgb")
	if !ok || info.Bands != 3 || info.Sealed {
		t.Fatalf("SpaceInfo = %+v/%v, want three bands in a draft", info, ok)
	}
	if stats := g.Stats(); stats.Bands != 3 {
		t.Fatalf("Stats() = %+v, want three bands", stats)
	}
	removed, err := g.RemoveBand("srgb", 100)
	if err != nil {
		t.Fatalf("RemoveBand: %v", err)
	}
	if removed.Bands != 2 || removed.Sealed {
		t.Fatalf("RemoveBand = %+v, want two bands in a draft", removed)
	}
	if _, ok := g.BandAt("srgb", 100); ok {
		t.Fatal("BandAt reports the removed band")
	}
	if _, err := g.RemoveBand("srgb", 100); !errors.Is(err, impl.ErrBandMissing) {
		t.Fatalf("second RemoveBand = %v, want ErrBandMissing", err)
	}
}

func TestSetGainUpdatesBand(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	registerTestSpace(t, g, "srgb", "display-p3")
	addTestBand(t, g, "srgb", 0, 99, 1000000)
	band, err := g.SetGain("srgb", 0, 1050000)
	if err != nil {
		t.Fatalf("SetGain: %v", err)
	}
	if band.GainPPM != 1050000 {
		t.Fatalf("SetGain = %+v, want gain 1050000", band)
	}
	stored, ok := g.BandAt("srgb", 0)
	if !ok || stored.GainPPM != 1050000 {
		t.Fatalf("BandAt = %+v/%v, want the updated gain", stored, ok)
	}
	if _, err := g.SetGain("srgb", 0, -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative gain = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.SetGain("srgb", 50, 1); !errors.Is(err, impl.ErrBandMissing) {
		t.Fatalf("gain for an unknown band = %v, want ErrBandMissing", err)
	}
}

func TestSealRevisionRequiresReseal(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	registerTestSpace(t, g, "srgb", "display-p3")
	addTestBand(t, g, "srgb", 0, 99, 1000000)
	sealed := sealTestRevision(t, g, "srgb", 1)
	if !sealed.Sealed || sealed.Bands != 1 || sealed.Pixels != 0 {
		t.Fatalf("SealRevision = %+v, want one sealed band and no pixels", sealed)
	}
	if _, err := g.SealRevision("srgb"); !errors.Is(err, impl.ErrAlreadySealed) {
		t.Fatalf("second SealRevision = %v, want ErrAlreadySealed", err)
	}
	edited, err := g.SetGain("srgb", 0, 900000)
	if err != nil {
		t.Fatalf("SetGain: %v", err)
	}
	if edited.GainPPM != 900000 || edited.Revision != 1 {
		t.Fatalf("SetGain = %+v, want gain 900000 under revision 1", edited)
	}
	draft, ok := g.SpaceInfo("srgb")
	if !ok || draft.Sealed || draft.Revision != 1 {
		t.Fatalf("SpaceInfo after SetGain = %+v/%v, want a draft under revision 1", draft, ok)
	}
	if _, err := g.RemapFrame("srgb", 1, 100); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("remap of a draft = %v, want ErrNotSealed", err)
	}
	resealed := sealTestRevision(t, g, "srgb", 2)
	if !resealed.Sealed {
		t.Fatalf("reseal = %+v, want a sealed revision", resealed)
	}
	retargeted, err := g.SetOutputSpace("srgb", "rec2020")
	if err != nil {
		t.Fatalf("SetOutputSpace: %v", err)
	}
	if retargeted.Output != "rec2020" || retargeted.Sealed || retargeted.Revision != 2 || retargeted.Pixels != 0 {
		t.Fatalf("SetOutputSpace = %+v, want an unsealed revision 2 targeting rec2020", retargeted)
	}
	final := sealTestRevision(t, g, "srgb", 3)
	if !final.Sealed || final.Revision != 3 {
		t.Fatalf("seal after retarget = %+v, want revision 3", final)
	}
	if stats := g.Stats(); stats.Seals != 3 {
		t.Fatalf("Stats() = %+v, want three seals", stats)
	}
}

func TestRemapFrameReportsBands(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	registerTestSpace(t, g, "srgb", "display-p3")
	addTestBand(t, g, "srgb", 0, 99, 1000000)
	addTestBand(t, g, "srgb", 100, 199, 900000)
	sealTestRevision(t, g, "srgb", 1)
	remap, err := g.RemapFrame("srgb", 1, 1920)
	if err != nil {
		t.Fatalf("RemapFrame: %v", err)
	}
	want := impl.RemapView{SpaceID: "srgb", Output: "display-p3", Revision: 1, Pixels: 1920, Bands: 2, Scanned: 2}
	if remap != want {
		t.Fatalf("RemapFrame = %+v, want %+v", remap, want)
	}
	if used, ok := g.PixelsUsed("srgb"); !ok || used != 1920 {
		t.Fatalf("PixelsUsed = %d/%v, want 1920", used, ok)
	}
	remap, err = g.RemapFrame("srgb", 1, 800)
	if err != nil {
		t.Fatalf("second RemapFrame: %v", err)
	}
	if remap.Pixels != 800 {
		t.Fatalf("second RemapFrame = %+v, want 800 pixels", remap)
	}
	if used, ok := g.PixelsUsed("srgb"); !ok || used != 2720 {
		t.Fatalf("PixelsUsed = %d/%v, want 2720", used, ok)
	}
	if stats := g.Stats(); stats.Remaps != 2 || stats.Pixels != 2720 || stats.Seals != 1 {
		t.Fatalf("Stats() = %+v, want two remaps over 2720 pixels", stats)
	}
	if scans := g.Stats().Scanned; scans != 2 {
		t.Fatalf("Stats().Scanned = %d, want 2", scans)
	}
}

func TestRegisterRejectsDuplicateSpace(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	original := registerTestSpace(t, g, "srgb", "display-p3")
	if _, err := g.RegisterSpace("srgb", "rec2020"); !errors.Is(err, impl.ErrSpaceExists) {
		t.Fatalf("duplicate RegisterSpace = %v, want ErrSpaceExists", err)
	}
	stored, ok := g.SpaceInfo("srgb")
	if !ok || stored != original {
		t.Fatalf("SpaceInfo = %+v/%v, want the original space", stored, ok)
	}
	if stats := g.Stats(); stats.Spaces != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one space and one rejection", stats)
	}
}

func TestAddBandRejectsOutOfRange(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	registerTestSpace(t, g, "srgb", "display-p3")
	cases := []struct {
		start, end, gain int
	}{
		{-1, 10, 1000000},
		{0, 1024, 1000000},
		{10, 5, 1000000},
		{0, 10, -1},
		{0, 10, 2000001},
	}
	for i, tc := range cases {
		if _, err := g.AddBand("srgb", tc.start, tc.end, tc.gain); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("AddBand(case %d) = %v, want ErrInvalidArgument", i, err)
		}
	}
	if bands := g.Bands("srgb"); len(bands) != 0 {
		t.Fatalf("Bands() = %+v, want no bands after rejected inserts", bands)
	}
}

func TestAddBandRejectsOverlap(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	registerTestSpace(t, g, "srgb", "display-p3")
	addTestBand(t, g, "srgb", 10, 20, 1000000)
	if _, err := g.AddBand("srgb", 15, 25, 1000000); !errors.Is(err, impl.ErrBandOverlap) {
		t.Fatalf("right overlap = %v, want ErrBandOverlap", err)
	}
	addTestBand(t, g, "srgb", 0, 9, 1000000)
	if _, err := g.AddBand("srgb", 20, 30, 1000000); !errors.Is(err, impl.ErrBandOverlap) {
		t.Fatalf("edge overlap = %v, want ErrBandOverlap", err)
	}
	addTestBand(t, g, "srgb", 21, 30, 1000000)
	list := g.Bands("srgb")
	if len(list) != 3 || list[0].StartCode != 0 || list[1].StartCode != 10 || list[2].StartCode != 21 {
		t.Fatalf("Bands() = %+v, want starts 0,10,21", list)
	}
	if info, ok := g.SpaceInfo("srgb"); !ok || info.Bands != 3 {
		t.Fatalf("SpaceInfo = %+v/%v, want three bands", info, ok)
	}
}

func TestRemapRejectsUnsealedAndStale(t *testing.T) {
	g := impl.NewGamutBandRemap(testBandConfig())
	registerTestSpace(t, g, "srgb", "display-p3")
	addTestBand(t, g, "srgb", 0, 99, 1000000)
	if _, err := g.RemapFrame("srgb", 0, 100); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("remap before a seal = %v, want ErrNotSealed", err)
	}
	sealTestRevision(t, g, "srgb", 1)
	if _, err := g.RemapFrame("srgb", 2, 100); !errors.Is(err, impl.ErrStaleRevision) {
		t.Fatalf("remap with a future revision = %v, want ErrStaleRevision", err)
	}
	if _, err := g.RemapFrame("srgb", 0, 100); !errors.Is(err, impl.ErrStaleRevision) {
		t.Fatalf("remap with revision zero = %v, want ErrStaleRevision", err)
	}
	if used, ok := g.PixelsUsed("srgb"); !ok || used != 0 {
		t.Fatalf("PixelsUsed = %d/%v, want 0", used, ok)
	}
	if stats := g.Stats(); stats.Stale != 2 || stats.Remaps != 0 {
		t.Fatalf("Stats() = %+v, want two stale signals and no remap", stats)
	}
}

func TestBandAndSpaceCaps(t *testing.T) {
	cfg := testBandConfig()
	cfg.MaxBands = 2
	cfg.MaxSpaces = 2
	g := impl.NewGamutBandRemap(cfg)
	registerTestSpace(t, g, "a", "display-p3")
	addTestBand(t, g, "a", 0, 9, 1000000)
	addTestBand(t, g, "a", 10, 19, 1000000)
	if _, err := g.AddBand("a", 20, 29, 1000000); !errors.Is(err, impl.ErrBandCap) {
		t.Fatalf("band over the cap = %v, want ErrBandCap", err)
	}
	if bands := g.Bands("a"); len(bands) != 2 {
		t.Fatalf("Bands(a) = %+v, want two bands", bands)
	}
	registerTestSpace(t, g, "b", "srgb")
	if _, err := g.RegisterSpace("c", "srgb"); !errors.Is(err, impl.ErrSpaceCap) {
		t.Fatalf("space over the cap = %v, want ErrSpaceCap", err)
	}
	if stats := g.Stats(); stats.Spaces != 2 || stats.Bands != 2 {
		t.Fatalf("Stats() = %+v, want two spaces and two bands", stats)
	}
}

func TestPixelBudgetPerRevision(t *testing.T) {
	cfg := testBandConfig()
	cfg.MaxPixelsPerRev = 1000
	g := impl.NewGamutBandRemap(cfg)
	registerTestSpace(t, g, "srgb", "display-p3")
	addTestBand(t, g, "srgb", 0, 99, 1000000)
	sealTestRevision(t, g, "srgb", 1)
	if _, err := g.RemapFrame("srgb", 1, 600); err != nil {
		t.Fatalf("RemapFrame: %v", err)
	}
	if _, err := g.RemapFrame("srgb", 1, 500); !errors.Is(err, impl.ErrPixelBudget) {
		t.Fatalf("remap over the pixel budget = %v, want ErrPixelBudget", err)
	}
	if used, ok := g.PixelsUsed("srgb"); !ok || used != 600 {
		t.Fatalf("PixelsUsed = %d/%v, want 600", used, ok)
	}
	if _, err := g.RemapFrame("srgb", 1, 400); err != nil {
		t.Fatalf("remap up to the budget: %v", err)
	}
	if _, err := g.RemapFrame("srgb", 1, 1); !errors.Is(err, impl.ErrPixelBudget) {
		t.Fatalf("remap past the budget = %v, want ErrPixelBudget", err)
	}
	if _, err := g.SetGain("srgb", 0, 900000); err != nil {
		t.Fatalf("SetGain: %v", err)
	}
	resealed := sealTestRevision(t, g, "srgb", 2)
	if resealed.Pixels != 0 {
		t.Fatalf("reseal = %+v, want a fresh pixel budget", resealed)
	}
	if _, err := g.RemapFrame("srgb", 2, 1000); err != nil {
		t.Fatalf("remap under the resealed revision: %v", err)
	}
}

func TestExportLoadRestoresLedger(t *testing.T) {
	src := impl.NewGamutBandRemap(testBandConfig())
	registerTestSpace(t, src, "srgb", "display-p3")
	addTestBand(t, src, "srgb", 0, 99, 1000000)
	addTestBand(t, src, "srgb", 100, 199, 900000)
	addTestBand(t, src, "srgb", 300, 399, 950000)
	sealTestRevision(t, src, "srgb", 1)
	if _, err := src.RemapFrame("srgb", 1, 500); err != nil {
		t.Fatalf("RemapFrame: %v", err)
	}
	registerTestSpace(t, src, "p3", "srgb")
	addTestBand(t, src, "p3", 0, 1023, 1000000)
	sealTestRevision(t, src, "p3", 1)
	data, err := src.ExportBandTable()
	if err != nil {
		t.Fatalf("ExportBandTable: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportBandTable returned an empty payload")
	}

	dst := impl.NewGamutBandRemap(impl.BandConfig{MaxSpaces: 1, MaxBands: 1, MaxPixelsPerRev: 1, MaxScanPerRemap: 1})
	if err := dst.LoadBandTable(data); err != nil {
		t.Fatalf("LoadBandTable: %v", err)
	}
	if got := dst.Limits(); got != testBandConfig() {
		t.Fatalf("Limits() after load = %+v, want %+v", got, testBandConfig())
	}
	srgb, ok := dst.SpaceInfo("srgb")
	if !ok || srgb.Revision != 1 || !srgb.Sealed || srgb.Bands != 3 || srgb.Output != "display-p3" || srgb.Pixels != 500 {
		t.Fatalf("SpaceInfo(srgb) = %+v/%v, want the exported revision and budget", srgb, ok)
	}
	if used, ok := dst.PixelsUsed("srgb"); !ok || used != 500 {
		t.Fatalf("PixelsUsed(srgb) = %d/%v, want 500", used, ok)
	}
	band, ok := dst.BandAt("srgb", 300)
	if !ok || band.EndCode != 399 || band.GainPPM != 950000 {
		t.Fatalf("BandAt(300) = %+v/%v, want the exported band", band, ok)
	}
	if _, ok := dst.SpaceInfo("p3"); !ok {
		t.Fatal("p3 missing after load")
	}
	if _, err := dst.RemapFrame("srgb", 1, 100); err != nil {
		t.Fatalf("RemapFrame after load: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{nil, {}, []byte("not-a-gamut-ledger"), data[:len(data)/2], corrupt}
	for i, payload := range bad {
		if err := dst.LoadBandTable(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadBandTable(payload %d) = %v, want ErrBadLedger", i, err)
		}
		srgb, ok := dst.SpaceInfo("srgb")
		if !ok || srgb.Bands != 3 || srgb.Pixels != 600 {
			t.Fatalf("SpaceInfo(srgb) after rejected payload %d = %+v/%v, want the untouched ledger", i, srgb, ok)
		}
	}
}

func TestConcurrentDifferentSpacesKeepBands(t *testing.T) {
	cfg := testBandConfig()
	cfg.MaxSpaces = 8
	g := impl.NewGamutBandRemap(cfg)
	ids := []string{"s1", "s2", "s3", "s4"}
	outputs := []string{"display-p3", "rec2020", "srgb", "pq"}
	for i, id := range ids {
		registerTestSpace(t, g, id, outputs[i])
	}
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(index int, space string) {
			defer wg.Done()
			if _, err := g.AddBand(space, index*100, index*100+99, 1000000); err != nil {
				errs[index] = err
				return
			}
			if _, err := g.SealRevision(space); err != nil {
				errs[index] = err
				return
			}
			_, errs[index] = g.RemapFrame(space, 1, 100)
		}(i, id)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("space %q failed: %v", id, errs[i])
		}
		view, ok := g.SpaceInfo(id)
		if !ok || view.Revision != 1 || !view.Sealed || view.Bands != 1 || view.Pixels != 100 {
			t.Fatalf("SpaceInfo(%q) = %+v/%v, want one sealed band and 100 pixels", id, view, ok)
		}
		if output, ok := g.OutputSpace(id); !ok || output != outputs[i] {
			t.Fatalf("OutputSpace(%q) = %q/%v, want %q", id, output, ok, outputs[i])
		}
	}
	if stats := g.Stats(); stats.Spaces != 4 || stats.Bands != 4 || stats.Remaps != 4 {
		t.Fatalf("Stats() = %+v, want four spaces with four remaps", stats)
	}
}

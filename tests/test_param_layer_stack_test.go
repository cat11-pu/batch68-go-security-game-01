package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-material-param-stack"
)

func testStackLimits() impl.StackLimits {
	return impl.StackLimits{
		MaxVariants:       4,
		MaxLayersPerStack: 5,
		MaxParamsPerLayer: 8,
		ResolveBudget:     400,
		MaxScanPerResolve: 64,
	}
}

func openTestVariant(t *testing.T, s *impl.ParamLayerStack, id string) impl.VariantView {
	t.Helper()
	view, err := s.OpenVariant(id)
	if err != nil {
		t.Fatalf("OpenVariant(%q): %v", id, err)
	}
	return view
}

func pushTestLayer(t *testing.T, s *impl.ParamLayerStack, id string) impl.LayerView {
	t.Helper()
	view, err := s.PushLayer(id)
	if err != nil {
		t.Fatalf("PushLayer(%q): %v", id, err)
	}
	return view
}

func setTestParam(t *testing.T, s *impl.ParamLayerStack, id, name string, value float64) impl.ParamView {
	t.Helper()
	view, err := s.SetParam(id, name, value)
	if err != nil {
		t.Fatalf("SetParam(%q,%q,%v): %v", id, name, value, err)
	}
	return view
}

func TestApplyLimitsAdoptsStackBounds(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	want := impl.StackLimits{
		MaxVariants:       7,
		MaxLayersPerStack: 9,
		MaxParamsPerLayer: 12,
		ResolveBudget:     720,
		MaxScanPerResolve: 96,
	}
	if err := s.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := s.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if left := s.ResolveBudgetLeft(); left != want.ResolveBudget {
		t.Fatalf("ResolveBudgetLeft() = %d, want %d", left, want.ResolveBudget)
	}
	if stats := s.Stats(); stats.Variants != 0 || stats.Resolves != 0 || stats.Pushes != 0 {
		t.Fatalf("Stats() = %+v, want an empty stack", stats)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	cases := []impl.StackLimits{
		{MaxVariants: 0, MaxLayersPerStack: 4, MaxParamsPerLayer: 4, ResolveBudget: 100, MaxScanPerResolve: 8},
		{MaxVariants: 4, MaxLayersPerStack: 0, MaxParamsPerLayer: 4, ResolveBudget: 100, MaxScanPerResolve: 8},
		{MaxVariants: 4, MaxLayersPerStack: 4, MaxParamsPerLayer: 0, ResolveBudget: 100, MaxScanPerResolve: 8},
		{MaxVariants: 4, MaxLayersPerStack: 4, MaxParamsPerLayer: 4, ResolveBudget: 0, MaxScanPerResolve: 8},
		{MaxVariants: 4, MaxLayersPerStack: 4, MaxParamsPerLayer: 4, ResolveBudget: 100, MaxScanPerResolve: 0},
	}
	for i, cfg := range cases {
		if err := s.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := s.Limits(); got != testStackLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestOpenVariantReportsFreshStack(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	view := openTestVariant(t, s, "skin-hero")
	if view.VariantID != "skin-hero" || view.Generation != 1 || view.Layers != 1 || view.TopLayer != 1 {
		t.Fatalf("OpenVariant = %+v, want one layer at generation 1", view)
	}
	if view.Sealed != 0 || view.Params != 0 || view.Checkpoints != 0 {
		t.Fatalf("OpenVariant = %+v, want no seals, parameters or checkpoints", view)
	}
	stored, ok := s.VariantInfo("skin-hero")
	if !ok || stored != view {
		t.Fatalf("VariantInfo = %+v/%v, want the opened variant", stored, ok)
	}
	if list := s.ListVariants(); len(list) != 1 || list[0].VariantID != "skin-hero" {
		t.Fatalf("ListVariants() = %+v, want one variant", list)
	}
	if stats := s.Stats(); stats.Variants != 1 || stats.Opened != 1 {
		t.Fatalf("Stats() = %+v, want one opened variant", stats)
	}
}

func TestPushLayerAdvancesGeneration(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	openTestVariant(t, s, "skin-hero")
	layer := pushTestLayer(t, s, "skin-hero")
	if layer.VariantID != "skin-hero" || layer.Layer != 2 || layer.Sealed || layer.Params != 0 {
		t.Fatalf("PushLayer = %+v, want an open empty layer 2", layer)
	}
	view, ok := s.VariantInfo("skin-hero")
	if !ok || view.Generation != 2 || view.Layers != 2 || view.TopLayer != 2 {
		t.Fatalf("VariantInfo = %+v/%v, want two layers at generation 2", view, ok)
	}
	base, ok := s.LayerInfo("skin-hero", 1)
	if !ok || base.Layer != 1 || base.Sealed {
		t.Fatalf("LayerInfo = %+v/%v, want the open base layer", base, ok)
	}
	if top, ok := s.TopLayer("skin-hero"); !ok || top.Layer != 2 {
		t.Fatalf("TopLayer = %+v/%v, want layer 2", top, ok)
	}
	if layers := s.ListLayers("skin-hero"); len(layers) != 2 || layers[0].Layer != 1 || layers[1].Layer != 2 {
		t.Fatalf("ListLayers() = %+v, want layers 1 and 2", layers)
	}
	if stats := s.Stats(); stats.Pushes != 1 {
		t.Fatalf("Stats() = %+v, want one push", stats)
	}
}

func TestSetParamWritesTopLayer(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	openTestVariant(t, s, "skin-hero")
	view := setTestParam(t, s, "skin-hero", "roughness", 0.35)
	if view.VariantID != "skin-hero" || view.Layer != 1 || view.Name != "roughness" || view.Value != 0.35 || view.Inherited {
		t.Fatalf("SetParam = %+v, want the base layer to own roughness 0.35", view)
	}
	if stored, ok := s.ParamAt("skin-hero", "roughness"); !ok || stored != view {
		t.Fatalf("ParamAt = %+v/%v, want the written parameter", stored, ok)
	}
	info, ok := s.VariantInfo("skin-hero")
	if !ok || info.Params != 1 {
		t.Fatalf("VariantInfo = %+v/%v, want one parameter", info, ok)
	}
	if stats := s.Stats(); stats.Sets != 1 {
		t.Fatalf("Stats() = %+v, want one write", stats)
	}
}

func TestSealTopFreezesWrites(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	openTestVariant(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "roughness", 0.35)
	sealed, err := s.SealTop("skin-hero")
	if err != nil {
		t.Fatalf("SealTop: %v", err)
	}
	if !sealed.Sealed || sealed.Layer != 1 || sealed.Params != 1 {
		t.Fatalf("SealTop = %+v, want the base layer sealed with one parameter", sealed)
	}
	view, ok := s.VariantInfo("skin-hero")
	if !ok || view.Sealed != 1 || view.Generation != 2 || view.TopLayer != 1 {
		t.Fatalf("VariantInfo = %+v/%v, want one sealed layer at generation 2", view, ok)
	}
	if _, err := s.SetParam("skin-hero", "roughness", 0.5); !errors.Is(err, impl.ErrLayerSealed) {
		t.Fatalf("SetParam on a sealed top error = %v, want ErrLayerSealed", err)
	}
	pushTestLayer(t, s, "skin-hero")
	updated := setTestParam(t, s, "skin-hero", "roughness", 0.5)
	if updated.Layer != 2 || updated.Inherited {
		t.Fatalf("SetParam = %+v, want the new top layer to own roughness", updated)
	}
	if stats := s.Stats(); stats.Seals != 1 || stats.Sets != 2 {
		t.Fatalf("Stats() = %+v, want one seal and two writes", stats)
	}
}

func TestUnsetParamFallsBackToLowerLayer(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	openTestVariant(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "tint", 0.4)
	pushTestLayer(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "tint", 0.9)
	view, err := s.UnsetParam("skin-hero", "tint")
	if err != nil {
		t.Fatalf("UnsetParam: %v", err)
	}
	if view.Layer != 1 || view.Value != 0.4 || !view.Inherited {
		t.Fatalf("UnsetParam = %+v, want the base layer value inherited", view)
	}
	if stored, ok := s.ParamAt("skin-hero", "tint"); !ok || stored.Value != 0.4 || stored.Layer != 1 {
		t.Fatalf("ParamAt = %+v/%v, want the base layer value", stored, ok)
	}
	if _, err := s.UnsetParam("skin-hero", "metal"); !errors.Is(err, impl.ErrParamMissing) {
		t.Fatalf("UnsetParam on an absent name error = %v, want ErrParamMissing", err)
	}
	if stats := s.Stats(); stats.Unsets != 1 {
		t.Fatalf("Stats() = %+v, want one accepted unset", stats)
	}
}

func TestResolveParamsUsesTopDownPrecedence(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	openTestVariant(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "roughness", 0.4)
	setTestParam(t, s, "skin-hero", "base", 0.2)
	pushTestLayer(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "roughness", 0.8)
	setTestParam(t, s, "skin-hero", "metal", 1.0)
	resolved, err := s.ResolveParams("skin-hero")
	if err != nil {
		t.Fatalf("ResolveParams: %v", err)
	}
	if resolved.VariantID != "skin-hero" || resolved.Generation != 2 || resolved.Layers != 2 {
		t.Fatalf("ResolveParams = %+v, want two layers at generation 2", resolved)
	}
	if len(resolved.Params) != 3 {
		t.Fatalf("ResolveParams returned %d parameters, want 3", len(resolved.Params))
	}
	byName := map[string]impl.ParamView{}
	for _, param := range resolved.Params {
		byName[param.Name] = param
	}
	if got := byName["roughness"]; got.Layer != 2 || got.Value != 0.8 || got.Inherited {
		t.Fatalf("roughness = %+v, want the top layer value", got)
	}
	if got := byName["base"]; got.Layer != 1 || !got.Inherited {
		t.Fatalf("base = %+v, want the inherited base layer value", got)
	}
	single, err := s.ResolveParam("skin-hero", "roughness")
	if err != nil || single.Layer != 2 || single.Value != 0.8 {
		t.Fatalf("ResolveParam = %+v/%v, want the top layer roughness", single, err)
	}
	if source, ok := s.ParamSource("skin-hero", "base"); !ok || source != 1 {
		t.Fatalf("ParamSource = %d/%v, want layer 1", source, ok)
	}
	if left := s.ResolveBudgetLeft(); left != 396 {
		t.Fatalf("ResolveBudgetLeft() = %d, want 396", left)
	}
	if stats := s.Stats(); stats.Resolves != 1 || stats.Reads != 6 || stats.BudgetSpent != 6 {
		t.Fatalf("Stats() = %+v, want one resolve reading six records", stats)
	}
}

func TestMergeTopFoldsIntoLowerLayer(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	openTestVariant(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "roughness", 0.3)
	pushTestLayer(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "roughness", 0.7)
	setTestParam(t, s, "skin-hero", "metal", 0.5)
	merged, err := s.MergeTop("skin-hero")
	if err != nil {
		t.Fatalf("MergeTop: %v", err)
	}
	if merged.Layer != 1 || merged.Params != 2 || merged.Sealed {
		t.Fatalf("MergeTop = %+v, want the open base layer with two parameters", merged)
	}
	view, ok := s.VariantInfo("skin-hero")
	if !ok || view.Layers != 1 || view.Generation != 3 || view.TopLayer != 1 || view.Params != 2 {
		t.Fatalf("VariantInfo = %+v/%v, want one layer at generation 3", view, ok)
	}
	if got, ok := s.ParamAt("skin-hero", "roughness"); !ok || got.Value != 0.7 || got.Layer != 1 {
		t.Fatalf("ParamAt = %+v/%v, want the folded top value on the base layer", got, ok)
	}
	pushTestLayer(t, s, "skin-hero")
	dropped, err := s.DropTop("skin-hero")
	if err != nil {
		t.Fatalf("DropTop: %v", err)
	}
	if dropped.Layer != 3 {
		t.Fatalf("DropTop = %+v, want layer 3", dropped)
	}
	if view, ok := s.VariantInfo("skin-hero"); !ok || view.Layers != 1 {
		t.Fatalf("VariantInfo = %+v/%v, want one layer after the drop", view, ok)
	}
	if stats := s.Stats(); stats.Merges != 1 {
		t.Fatalf("Stats() = %+v, want one merge", stats)
	}
}

func TestOpenAndSetRejectUnknownDuplicateAndSealed(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	if _, err := s.OpenVariant(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("OpenVariant with an empty id error = %v, want ErrInvalidArgument", err)
	}
	openTestVariant(t, s, "skin-hero")
	if _, err := s.OpenVariant("skin-hero"); !errors.Is(err, impl.ErrVariantExists) {
		t.Fatalf("duplicate OpenVariant error = %v, want ErrVariantExists", err)
	}
	if _, err := s.SetParam("ghost", "roughness", 0.5); !errors.Is(err, impl.ErrVariantMissing) {
		t.Fatalf("SetParam on an unknown variant error = %v, want ErrVariantMissing", err)
	}
	setTestParam(t, s, "skin-hero", "roughness", 0.4)
	if _, err := s.SealTop("skin-hero"); err != nil {
		t.Fatalf("SealTop: %v", err)
	}
	if _, err := s.SetParam("skin-hero", "metal", 1.0); !errors.Is(err, impl.ErrLayerSealed) {
		t.Fatalf("SetParam on the sealed top error = %v, want ErrLayerSealed", err)
	}
	if stats := s.Stats(); stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want four rejections", stats)
	}
}

func TestLayerParamAndMergeCapsKeepState(t *testing.T) {
	cfg := testStackLimits()
	cfg.MaxLayersPerStack = 2
	cfg.MaxParamsPerLayer = 2
	s := impl.NewParamLayerStack(cfg)
	openTestVariant(t, s, "skin-hero")
	pushTestLayer(t, s, "skin-hero")
	if _, err := s.PushLayer("skin-hero"); !errors.Is(err, impl.ErrLayerCap) {
		t.Fatalf("PushLayer at the layer cap error = %v, want ErrLayerCap", err)
	}
	setTestParam(t, s, "skin-hero", "a", 0.1)
	setTestParam(t, s, "skin-hero", "b", 0.2)
	if _, err := s.SetParam("skin-hero", "c", 0.3); !errors.Is(err, impl.ErrParamCap) {
		t.Fatalf("SetParam at the parameter cap error = %v, want ErrParamCap", err)
	}
	if _, err := s.MergeTop("skin-hero"); !errors.Is(err, impl.ErrParamCap) {
		t.Fatalf("MergeTop beyond the parameter cap error = %v, want ErrParamCap", err)
	}
	view, ok := s.VariantInfo("skin-hero")
	if !ok || view.Layers != 2 || view.Params != 2 {
		t.Fatalf("VariantInfo = %+v/%v, want two layers and two parameters", view, ok)
	}
	if _, err := s.CloseVariant("skin-hero"); err != nil {
		t.Fatalf("CloseVariant: %v", err)
	}
	if _, ok := s.VariantInfo("skin-hero"); ok {
		t.Fatal("VariantInfo reports a closed variant")
	}
	if stats := s.Stats(); stats.Rejected != 3 || stats.Dropped != 1 {
		t.Fatalf("Stats() = %+v, want three rejections and one close", stats)
	}
}

func TestRewindDiscardsLayersAndInvalidatesCheckpoints(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	openTestVariant(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "a", 0.1)
	first, err := s.CreateCheckpoint("skin-hero")
	if err != nil {
		t.Fatalf("CreateCheckpoint: %v", err)
	}
	if first.Layer != 1 || first.Layers != 1 || first.Generation != 1 {
		t.Fatalf("CreateCheckpoint = %+v, want layer 1 at generation 1", first)
	}
	pushTestLayer(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "b", 0.2)
	second, err := s.CreateCheckpoint("skin-hero")
	if err != nil {
		t.Fatalf("CreateCheckpoint: %v", err)
	}
	pushTestLayer(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "c", 0.3)
	view, err := s.RewindTo("skin-hero", first.Checkpoint)
	if err != nil {
		t.Fatalf("RewindTo: %v", err)
	}
	if view.Layers != 1 || view.TopLayer != 1 || view.Generation != 4 {
		t.Fatalf("RewindTo = %+v, want one layer at generation 4", view)
	}
	if _, ok := s.CheckpointInfo("skin-hero", second.Checkpoint); ok {
		t.Fatal("CheckpointInfo reports a checkpoint above the rewind point")
	}
	if _, err := s.RewindTo("skin-hero", second.Checkpoint); !errors.Is(err, impl.ErrCheckpointStale) {
		t.Fatalf("RewindTo a discarded layer error = %v, want ErrCheckpointStale", err)
	}
	if _, ok := s.ParamAt("skin-hero", "b"); ok {
		t.Fatal("ParamAt reports a parameter above the rewind point")
	}
	if checkpoints := s.ListCheckpoints("skin-hero"); len(checkpoints) != 1 || checkpoints[0].Checkpoint != first.Checkpoint {
		t.Fatalf("ListCheckpoints() = %+v, want only the first checkpoint", checkpoints)
	}
	if stats := s.Stats(); stats.Rewinds != 1 {
		t.Fatalf("Stats() = %+v, want one rewind", stats)
	}
}

func TestVariantCapRejectsOpen(t *testing.T) {
	cfg := testStackLimits()
	cfg.MaxVariants = 2
	s := impl.NewParamLayerStack(cfg)
	openTestVariant(t, s, "one")
	openTestVariant(t, s, "two")
	if _, err := s.OpenVariant("three"); !errors.Is(err, impl.ErrVariantCap) {
		t.Fatalf("OpenVariant at the cap error = %v, want ErrVariantCap", err)
	}
	if list := s.ListVariants(); len(list) != 2 {
		t.Fatalf("ListVariants() = %+v, want two variants", list)
	}
	if stats := s.Stats(); stats.Rejected != 1 || stats.Opened != 2 {
		t.Fatalf("Stats() = %+v, want one rejection and two opens", stats)
	}
}

func TestResolveBudgetExhaustionRejectsResolve(t *testing.T) {
	cfg := testStackLimits()
	cfg.ResolveBudget = 5
	s := impl.NewParamLayerStack(cfg)
	openTestVariant(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "a", 0.1)
	setTestParam(t, s, "skin-hero", "b", 0.2)
	setTestParam(t, s, "skin-hero", "c", 0.3)
	pushTestLayer(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "d", 0.4)
	setTestParam(t, s, "skin-hero", "e", 0.5)
	if _, err := s.ResolveParams("skin-hero"); err != nil {
		t.Fatalf("ResolveParams within the budget: %v", err)
	}
	if left := s.ResolveBudgetLeft(); left != 0 {
		t.Fatalf("ResolveBudgetLeft() = %d, want 0", left)
	}
	setTestParam(t, s, "skin-hero", "f", 0.6)
	if _, err := s.ResolveParams("skin-hero"); !errors.Is(err, impl.ErrResolveBudget) {
		t.Fatalf("ResolveParams beyond the budget error = %v, want ErrResolveBudget", err)
	}
	if _, err := s.ResolveParam("skin-hero", "a"); !errors.Is(err, impl.ErrResolveBudget) {
		t.Fatalf("ResolveParam beyond the budget error = %v, want ErrResolveBudget", err)
	}
	if left := s.ResolveBudgetLeft(); left != 0 {
		t.Fatalf("ResolveBudgetLeft() = %d, want the untouched 0", left)
	}
	if stats := s.Stats(); stats.Resolves != 1 || stats.Reads != 5 || stats.BudgetSpent != 5 {
		t.Fatalf("Stats() = %+v, want one resolve reading five records", stats)
	}
}

func TestExportStackAndLoadStackResumeLayers(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	openTestVariant(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "a", 0.1)
	setTestParam(t, s, "skin-hero", "b", 0.2)
	pushTestLayer(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "c", 0.3)
	if _, err := s.SealTop("skin-hero"); err != nil {
		t.Fatalf("SealTop: %v", err)
	}
	if _, err := s.CreateCheckpoint("skin-hero"); err != nil {
		t.Fatalf("CreateCheckpoint: %v", err)
	}
	data, err := s.ExportStack()
	if err != nil {
		t.Fatalf("ExportStack: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportStack returned an empty ledger")
	}
	restored := impl.NewParamLayerStack(testStackLimits())
	if err := restored.LoadStack(data); err != nil {
		t.Fatalf("LoadStack: %v", err)
	}
	view, ok := restored.VariantInfo("skin-hero")
	if !ok || view.Layers != 2 || view.Sealed != 1 || view.Params != 3 || view.Checkpoints != 1 || view.Generation != 3 {
		t.Fatalf("VariantInfo after load = %+v/%v, want the sealed two layer stack", view, ok)
	}
	if layers := restored.ListLayers("skin-hero"); len(layers) != 2 || layers[1].Params != 1 {
		t.Fatalf("ListLayers after load = %+v, want two layers", layers)
	}
	if checkpoints := restored.ListCheckpoints("skin-hero"); len(checkpoints) != 1 || checkpoints[0].Layer != 2 {
		t.Fatalf("ListCheckpoints after load = %+v, want the top layer checkpoint", checkpoints)
	}
	if left := restored.ResolveBudgetLeft(); left != testStackLimits().ResolveBudget {
		t.Fatalf("ResolveBudgetLeft after load = %d, want %d", left, testStackLimits().ResolveBudget)
	}
	pushTestLayer(t, restored, "skin-hero")
	if param := setTestParam(t, restored, "skin-hero", "d", 0.4); param.Layer != 3 {
		t.Fatalf("SetParam after load = %+v, want layer 3", param)
	}
}

func TestLoadStackRejectsBadPayloadAtomically(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	openTestVariant(t, s, "skin-hero")
	setTestParam(t, s, "skin-hero", "a", 0.1)
	if err := s.LoadStack([]byte("{")); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("LoadStack on a bad payload error = %v, want ErrBadLedger", err)
	}
	view, ok := s.VariantInfo("skin-hero")
	if !ok || view.Layers != 1 || view.Params != 1 {
		t.Fatalf("VariantInfo after a bad load = %+v/%v, want the original variant", view, ok)
	}
	if got := s.Limits(); got != testStackLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestConcurrentDifferentVariantsKeepIndependentState(t *testing.T) {
	s := impl.NewParamLayerStack(testStackLimits())
	ids := []string{"alpha", "beta", "gamma", "delta"}
	var wg sync.WaitGroup
	errs := make(chan error, len(ids))
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := s.OpenVariant(id); err != nil {
				errs <- err
				return
			}
			if _, err := s.PushLayer(id); err != nil {
				errs <- err
				return
			}
			if _, err := s.SetParam(id, "roughness", 0.5); err != nil {
				errs <- err
				return
			}
			if _, err := s.SealTop(id); err != nil {
				errs <- err
				return
			}
			if _, err := s.ResolveParams(id); err != nil {
				errs <- err
				return
			}
		}(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent layer stack: %v", err)
	}
	list := s.ListVariants()
	if len(list) != len(ids) {
		t.Fatalf("ListVariants() = %+v, want %d variants", list, len(ids))
	}
	for _, view := range list {
		if view.Layers != 2 || view.Sealed != 1 || view.Generation != 3 {
			t.Fatalf("variant %q = %+v, want two layers sealed at generation 3", view.VariantID, view)
		}
	}
	if stats := s.Stats(); stats.Resolves != int64(len(ids)) || stats.BudgetSpent != int64(len(ids)) {
		t.Fatalf("Stats() = %+v, want %d resolves reading one record each", stats, len(ids))
	}
}

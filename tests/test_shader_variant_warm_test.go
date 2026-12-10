package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-shader-variant-warm"
)

func testShaderConfig() impl.Config {
	return impl.Config{
		MaxPrograms: 4,
		MaxVariants: 4,
		MaxKeywords: 4,
		MaxScan:     32,
	}
}

func newShaderCache(t *testing.T) *impl.ShaderVariantWarm {
	t.Helper()
	return impl.NewShaderVariantWarm(testShaderConfig())
}

func registerVariant(t *testing.T, cache *impl.ShaderVariantWarm, program string, keywords ...string) impl.VariantView {
	t.Helper()
	view, err := cache.Register(program, keywords...)
	if err != nil {
		t.Fatalf("Register(%s, %v): %v", program, keywords, err)
	}
	return view
}

func warmProgram(t *testing.T, cache *impl.ShaderVariantWarm, program string) impl.WarmReport {
	t.Helper()
	report, err := cache.Warm(program)
	if err != nil {
		t.Fatalf("Warm(%s): %v", program, err)
	}
	checkScanned(t, report.Scanned, cache.Config().MaxScan)
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d variants, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewCacheReportsEmptyState(t *testing.T) {
	cache := impl.NewShaderVariantWarm(testShaderConfig())
	if got := cache.Config(); got != testShaderConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testShaderConfig())
	}
	if got := cache.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := cache.Programs(); len(got) != 0 {
		t.Fatalf("Programs() = %v, want none", got)
	}
	if got := cache.ProgramCount(); got != 0 {
		t.Fatalf("ProgramCount() = %d, want 0", got)
	}
	if view, ok := cache.Program("std"); ok || view.Program != "" {
		t.Fatalf("Program(std) = %+v/%v, want an unknown program", view, ok)
	}
	if got := cache.Variants("std"); len(got) != 0 {
		t.Fatalf("Variants(std) = %v, want none", got)
	}
	if got := cache.VariantCount("std"); got != 0 {
		t.Fatalf("VariantCount(std) = %d, want 0", got)
	}
	if view, ok := cache.Variant("std", "fog"); ok || view.Key != "" {
		t.Fatalf("Variant(std, fog) = %+v/%v, want no variant", view, ok)
	}
	if got := cache.Cached("std"); len(got) != 0 {
		t.Fatalf("Cached(std) = %v, want none", got)
	}
	if got := cache.CacheCount(); got != 0 {
		t.Fatalf("CacheCount() = %d, want 0", got)
	}
	if got := cache.Hits(); got != 0 {
		t.Fatalf("Hits() = %d, want 0", got)
	}
	if got := cache.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := cache.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := cache.LastWarm(); got != (impl.WarmReport{}) {
		t.Fatalf("LastWarm() = %+v, want zero", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate() on an empty cache: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	cache := newShaderCache(t)
	registerVariant(t, cache, "std", "skinned")
	registerVariant(t, cache, "std", "fog")
	registerVariant(t, cache, "fx", "glow")
	tight := testShaderConfig()
	tight.MaxPrograms = 1
	if err := cache.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered programs = %v, want ErrConfig", err)
	}
	if got := cache.Config(); got != testShaderConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxPrograms: 6, MaxVariants: 8, MaxKeywords: 6, MaxScan: 40}
	if err := cache.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := cache.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := cache.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.MaxKeywords = -1
	if err := cache.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative keyword budget = %v, want ErrConfig", err)
	}
	if err := cache.Configure(testShaderConfig()); err != nil {
		t.Fatalf("Configure back to the test bounds: %v", err)
	}
	if got := cache.Stats(); got.Rejected != 3 || got.Programs != 2 || got.Variants != 3 || got.Revision != 0 {
		t.Fatalf("Stats() = %+v, want two programs, three variants and three rejections", got)
	}
	if got := cache.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declarations and configures to leave it at 0", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterIndexesVariants(t *testing.T) {
	cache := newShaderCache(t)
	first := registerVariant(t, cache, "std", "skinned")
	if first != (impl.VariantView{Program: "std", Key: "skinned", Keywords: 1, Revision: 0}) {
		t.Fatalf("Register(std, skinned) = %+v, want a cold variant", first)
	}
	second := registerVariant(t, cache, "std", "skinned", "fog")
	if second != (impl.VariantView{Program: "std", Key: "fog+skinned", Keywords: 2, Revision: 0}) {
		t.Fatalf("Register(std, skinned, fog) = %+v, want the sorted key", second)
	}
	if got := cache.ProgramCount(); got != 1 {
		t.Fatalf("ProgramCount() = %d, want 1", got)
	}
	wantStrings(t, "Programs()", cache.Programs(), []string{"std"})
	if got := cache.VariantCount("std"); got != 2 {
		t.Fatalf("VariantCount(std) = %d, want 2", got)
	}
	wantStrings(t, "Variants(std)", cache.Variants("std"), []string{"fog+skinned", "skinned"})
	if view, ok := cache.Program("std"); !ok || view != (impl.ProgramView{Program: "std", Variants: 2}) {
		t.Fatalf("Program(std) = %+v/%v, want two cold variants", view, ok)
	}
	if _, err := cache.Register("std", "fog", "skinned"); !errors.Is(err, impl.ErrDuplicateVariant) {
		t.Fatalf("repeated Register in another keyword order = %v, want ErrDuplicateVariant", err)
	}
	if _, err := cache.Register("std", "a", "b", "c", "d", "e"); !errors.Is(err, impl.ErrKeywordLimit) {
		t.Fatalf("Register with too many keywords = %v, want ErrKeywordLimit", err)
	}
	if _, err := cache.Register("", "fog"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with an empty program = %v, want ErrArgument", err)
	}
	if _, err := cache.Register("std", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with an empty keyword = %v, want ErrArgument", err)
	}
	if got := cache.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := cache.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want registrations to leave it untouched", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWarmPublishesPipelines(t *testing.T) {
	cache := newShaderCache(t)
	registerVariant(t, cache, "std", "skinned")
	registerVariant(t, cache, "std", "fog")
	report := warmProgram(t, cache, "std")
	report.Scanned = 0
	if report != (impl.WarmReport{Program: "std", Warmed: 2, Skipped: 0, Cached: 2, Revision: 1}) {
		t.Fatalf("Warm(std) = %+v, want two warmed pipelines", report)
	}
	if got := cache.CacheCount(); got != 2 {
		t.Fatalf("CacheCount() = %d, want 2", got)
	}
	wantStrings(t, "Cached(std)", cache.Cached("std"), []string{"fog", "skinned"})
	view, ok := cache.Variant("std", "skinned")
	if !ok || !view.Warmed || view.Pipeline == 0 || view.Key != "skinned" {
		t.Fatalf("Variant(std, skinned) = %+v/%v, want a warmed pipeline", view, ok)
	}
	second := warmProgram(t, cache, "std")
	second.Scanned = 0
	if second != (impl.WarmReport{Program: "std", Warmed: 0, Skipped: 2, Cached: 2, Revision: 2}) {
		t.Fatalf("second Warm(std) = %+v, want both variants skipped", second)
	}
	stats := cache.Stats()
	if stats.Warms != 2 || stats.Warmed != 2 || stats.Skipped != 2 || stats.Hits != 1 {
		t.Fatalf("Stats() = %+v, want two warm passes, two compiles and one hit", stats)
	}
	if got := cache.Summary(); got != (impl.Summary{
		Programs: 1, Variants: 2, Cached: 2, Keywords: 2, Revision: 2,
	}) {
		t.Fatalf("Summary() = %+v, want two warmed variants", got)
	}
	if got := cache.LastWarm(); got.Warmed != 0 || got.Skipped != 2 {
		t.Fatalf("LastWarm() = %+v, want the second pass", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLookupReportsColdRegisteredVariant(t *testing.T) {
	cache := newShaderCache(t)
	registerVariant(t, cache, "std", "fog")
	view, ok := cache.Variant("std", "fog")
	if !ok || view.Warmed || view.Pipeline != 0 || view.Key != "fog" {
		t.Fatalf("Variant(std, fog) = %+v/%v, want a registered cold variant", view, ok)
	}
	if got := cache.Stats().Misses; got != 1 {
		t.Fatalf("Stats().Misses = %d, want 1", got)
	}
	if got := cache.CacheCount(); got != 0 {
		t.Fatalf("CacheCount() = %d, want 0", got)
	}
	warmProgram(t, cache, "std")
	view, ok = cache.Variant("std", "fog")
	if !ok || !view.Warmed || view.Pipeline == 0 {
		t.Fatalf("Variant(std, fog) after warming = %+v/%v, want a hit", view, ok)
	}
	if _, ok := cache.Variant("std", "skinned"); ok {
		t.Fatalf("Variant(std, skinned) reported an unregistered combination")
	}
	if _, ok := cache.Variant("fx", "fog"); ok {
		t.Fatalf("Variant(fx, fog) reported an unknown program")
	}
	if got := cache.Hits(); got != 1 {
		t.Fatalf("Hits() = %d, want 1", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWarmAcrossPrograms(t *testing.T) {
	cache := newShaderCache(t)
	registerVariant(t, cache, "std", "a")
	registerVariant(t, cache, "std", "b")
	registerVariant(t, cache, "fx", "a")
	first := warmProgram(t, cache, "std")
	if first.Warmed != 2 || first.Revision != 1 {
		t.Fatalf("Warm(std) = %+v, want two warmed pipelines at revision 1", first)
	}
	second := warmProgram(t, cache, "fx")
	if second.Warmed != 1 || second.Revision != 2 {
		t.Fatalf("Warm(fx) = %+v, want one warmed pipeline at revision 2", second)
	}
	if got := cache.CacheCount(); got != 3 {
		t.Fatalf("CacheCount() = %d, want 3", got)
	}
	if view, ok := cache.Program("std"); !ok || view.Variants != 2 || view.Cached != 2 {
		t.Fatalf("Program(std) = %+v/%v, want two warmed variants", view, ok)
	}
	if view, ok := cache.Program("fx"); !ok || view.Variants != 1 || view.Cached != 1 {
		t.Fatalf("Program(fx) = %+v/%v, want one warmed variant", view, ok)
	}
	third := warmProgram(t, cache, "std")
	if third.Warmed != 0 || third.Skipped != 2 || third.Revision != 3 {
		t.Fatalf("second Warm(std) = %+v, want both variants skipped at revision 3", third)
	}
	wantStrings(t, "Cached(fx)", cache.Cached("fx"), []string{"a"})
	if got := cache.Summary(); got != (impl.Summary{
		Programs: 2, Variants: 3, Cached: 3, Keywords: 3, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want three warmed variants", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureWiderThenWarm(t *testing.T) {
	cache := newShaderCache(t)
	registerVariant(t, cache, "std", "a")
	registerVariant(t, cache, "std", "b")
	wide := testShaderConfig()
	wide.MaxVariants = 6
	if err := cache.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	registerVariant(t, cache, "std", "c")
	registerVariant(t, cache, "std", "d")
	registerVariant(t, cache, "std", "e")
	if got := cache.VariantCount("std"); got != 5 {
		t.Fatalf("VariantCount(std) = %d, want 5", got)
	}
	report := warmProgram(t, cache, "std")
	if report.Warmed != 5 || report.Cached != 5 || report.Revision != 1 {
		t.Fatalf("Warm(std) = %+v, want five warmed pipelines at revision 1", report)
	}
	if view, ok := cache.Variant("std", "e"); !ok || !view.Warmed {
		t.Fatalf("Variant(std, e) = %+v/%v, want the fifth variant warmed", view, ok)
	}
	if got := cache.Summary(); got != (impl.Summary{
		Programs: 1, Variants: 5, Cached: 5, Keywords: 5, Revision: 1,
	}) {
		t.Fatalf("Summary() = %+v, want five warmed variants", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVariantKeyIgnoresKeywordOrder(t *testing.T) {
	cache := newShaderCache(t)
	view := registerVariant(t, cache, "std", "skinned", "fog")
	if view.Key != "fog+skinned" || view.Keywords != 2 {
		t.Fatalf("Register(std, skinned, fog) = %+v, want the canonical key", view)
	}
	if _, err := cache.Register("std", "fog", "skinned"); !errors.Is(err, impl.ErrDuplicateVariant) {
		t.Fatalf("repeated Register in sorted order = %v, want ErrDuplicateVariant", err)
	}
	warmProgram(t, cache, "std")
	if hit, ok := cache.Variant("std", "fog", "skinned"); !ok || !hit.Warmed {
		t.Fatalf("Variant(std, fog, skinned) = %+v/%v, want a hit", hit, ok)
	}
	if hit, ok := cache.Variant("std", "skinned", "fog"); !ok || !hit.Warmed {
		t.Fatalf("Variant(std, skinned, fog) = %+v/%v, want a hit", hit, ok)
	}
	if got := cache.Hits(); got != 2 {
		t.Fatalf("Hits() = %d, want 2", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRegistrations(t *testing.T) {
	cache := impl.NewShaderVariantWarm(impl.Config{
		MaxPrograms: 2,
		MaxVariants: 2,
		MaxKeywords: 2,
		MaxScan:     16,
	})
	if _, err := cache.Register("", "a"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with an empty program = %v, want ErrArgument", err)
	}
	if _, err := cache.Register("std"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register without keywords = %v, want ErrArgument", err)
	}
	if _, err := cache.Register("std", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with an empty keyword = %v, want ErrArgument", err)
	}
	if _, err := cache.Register("std", "a", "b", "c"); !errors.Is(err, impl.ErrKeywordLimit) {
		t.Fatalf("Register with three keywords = %v, want ErrKeywordLimit", err)
	}
	if _, err := cache.Register("std", "a", "a"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with a repeated keyword = %v, want ErrArgument", err)
	}
	registerVariant(t, cache, "std", "a")
	if _, err := cache.Register("std", "a"); !errors.Is(err, impl.ErrDuplicateVariant) {
		t.Fatalf("repeated Register = %v, want ErrDuplicateVariant", err)
	}
	registerVariant(t, cache, "std", "b")
	if _, err := cache.Register("std", "c"); !errors.Is(err, impl.ErrVariantLimit) {
		t.Fatalf("Register past the variant cap = %v, want ErrVariantLimit", err)
	}
	registerVariant(t, cache, "fx", "a")
	if _, err := cache.Register("fy", "a"); !errors.Is(err, impl.ErrProgramLimit) {
		t.Fatalf("Register past the program cap = %v, want ErrProgramLimit", err)
	}
	if got := cache.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := cache.ProgramCount(); got != 2 {
		t.Fatalf("ProgramCount() = %d, want 2", got)
	}
	if got := cache.VariantCount("std"); got != 2 {
		t.Fatalf("VariantCount(std) = %d, want 2", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedWarmAndLookup(t *testing.T) {
	cache := newShaderCache(t)
	registerVariant(t, cache, "std", "a")
	if _, err := cache.Warm("ghost"); !errors.Is(err, impl.ErrUnknownProgram) {
		t.Fatalf("Warm for an unknown program = %v, want ErrUnknownProgram", err)
	}
	if _, err := cache.Unregister("ghost", "a"); !errors.Is(err, impl.ErrUnknownProgram) {
		t.Fatalf("Unregister for an unknown program = %v, want ErrUnknownProgram", err)
	}
	if _, err := cache.Unregister("std", "b"); !errors.Is(err, impl.ErrUnknownVariant) {
		t.Fatalf("Unregister for an unknown variant = %v, want ErrUnknownVariant", err)
	}
	small := impl.NewShaderVariantWarm(impl.Config{MaxPrograms: 2, MaxVariants: 4, MaxKeywords: 4, MaxScan: 1})
	registerVariant(t, small, "std", "a")
	registerVariant(t, small, "std", "b")
	if _, err := small.Warm("std"); !errors.Is(err, impl.ErrScanBudget) {
		t.Fatalf("Warm above the scan budget = %v, want ErrScanBudget", err)
	}
	if got := small.CacheCount(); got != 0 {
		t.Fatalf("CacheCount() after the budget rejection = %d, want 0", got)
	}
	if got := cache.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUnregisterColdVariantAndConfigRejections(t *testing.T) {
	cache := newShaderCache(t)
	registerVariant(t, cache, "std", "a")
	warmProgram(t, cache, "std")
	registerVariant(t, cache, "std", "b")
	view, err := cache.Unregister("std", "b")
	if err != nil {
		t.Fatalf("Unregister(std, b): %v", err)
	}
	if view != (impl.VariantView{Program: "std", Key: "b", Keywords: 1}) {
		t.Fatalf("Unregister(std, b) = %+v, want the cold variant removed", view)
	}
	if got := cache.VariantCount("std"); got != 1 {
		t.Fatalf("VariantCount(std) = %d, want 1", got)
	}
	if _, ok := cache.Variant("std", "b"); ok {
		t.Fatalf("Variant(std, b) reported a removed variant")
	}
	registerVariant(t, cache, "fx", "a")
	tight := testShaderConfig()
	tight.MaxPrograms = 1
	if err := cache.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered programs = %v, want ErrConfig", err)
	}
	zeroVariants := testShaderConfig()
	zeroVariants.MaxVariants = 0
	if err := cache.Configure(zeroVariants); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero variant cap = %v, want ErrConfig", err)
	}
	negativeScan := testShaderConfig()
	negativeScan.MaxScan = -1
	if err := cache.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if got := cache.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := cache.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want the warm pass to leave it at 1", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestProgramVariantAndKeywordQuotas(t *testing.T) {
	cache := impl.NewShaderVariantWarm(impl.Config{
		MaxPrograms: 2,
		MaxVariants: 3,
		MaxKeywords: 3,
		MaxScan:     16,
	})
	registerVariant(t, cache, "std", "a")
	registerVariant(t, cache, "std", "b")
	registerVariant(t, cache, "std", "c")
	if _, err := cache.Register("std", "d"); !errors.Is(err, impl.ErrVariantLimit) {
		t.Fatalf("Register past the variant cap = %v, want ErrVariantLimit", err)
	}
	registerVariant(t, cache, "fx", "a")
	if _, err := cache.Register("fy", "a"); !errors.Is(err, impl.ErrProgramLimit) {
		t.Fatalf("Register past the program cap = %v, want ErrProgramLimit", err)
	}
	if _, err := cache.Register("std", "a", "b", "c", "d"); !errors.Is(err, impl.ErrKeywordLimit) {
		t.Fatalf("Register past the keyword cap = %v, want ErrKeywordLimit", err)
	}
	if got := cache.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	report := warmProgram(t, cache, "std")
	if report.Warmed != 3 || report.Cached != 3 {
		t.Fatalf("Warm(std) = %+v, want three warmed pipelines", report)
	}
	if got := cache.CacheCount(); got != 3 {
		t.Fatalf("CacheCount() = %d, want 3", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWarmScanAndCacheBudget(t *testing.T) {
	cache := newShaderCache(t)
	registerVariant(t, cache, "std", "a")
	registerVariant(t, cache, "std", "b")
	registerVariant(t, cache, "std", "c")
	report := warmProgram(t, cache, "std")
	if report.Cached != 3 || report.Warmed != 3 {
		t.Fatalf("Warm(std) = %+v, want three warmed pipelines", report)
	}
	stats := cache.Stats()
	if stats.Scanned < 1 || stats.Scanned > testShaderConfig().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, testShaderConfig().MaxScan)
	}
	if stats.Warmed != 3 || stats.Skipped != 0 {
		t.Fatalf("Stats() = %+v, want three compiles and no skips", stats)
	}
	second := warmProgram(t, cache, "std")
	if second.Warmed != 0 || second.Skipped != 3 {
		t.Fatalf("second Warm(std) = %+v, want three skips", second)
	}
	registerVariant(t, cache, "fx", "a")
	warmProgram(t, cache, "fx")
	if got := cache.CacheCount(); got != 4 {
		t.Fatalf("CacheCount() = %d, want 4", got)
	}
	if got := cache.Summary().Cached; got != 4 {
		t.Fatalf("Summary().Cached = %d, want 4", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newShaderCache(t)
	registerVariant(t, source, "std", "a")
	registerVariant(t, source, "std", "b")
	warmProgram(t, source, "std")
	registerVariant(t, source, "fx", "a")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewShaderVariantWarm(impl.Config{MaxPrograms: 8, MaxVariants: 8, MaxKeywords: 8, MaxScan: 50})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testShaderConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testShaderConfig())
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := fresh.ProgramCount(); got != 2 {
		t.Fatalf("ProgramCount() after restore = %d, want 2", got)
	}
	if got := fresh.VariantCount("std"); got != 2 {
		t.Fatalf("VariantCount(std) after restore = %d, want 2", got)
	}
	wantStrings(t, "Variants(std) after restore", fresh.Variants("std"), []string{"a", "b"})
	if view, ok := fresh.Program("std"); !ok || view.Variants != 2 {
		t.Fatalf("Program(std) after restore = %+v/%v, want two registered variants", view, ok)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	registerVariant(t, fresh, "fx", "b")
	if got := fresh.VariantCount("fx"); got != 2 {
		t.Fatalf("VariantCount(fx) after one more registration = %d, want 2", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-shader-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.VariantCount("std"); got != 2 {
			t.Fatalf("VariantCount(std) after rejected payload %d = %d, want it unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelRegistersOnDistinctPrograms(t *testing.T) {
	cfg := impl.Config{MaxPrograms: 6, MaxVariants: 4, MaxKeywords: 4, MaxScan: 32}
	cache := impl.NewShaderVariantWarm(cfg)
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			program := "p-" + string(rune('0'+index))
			if _, err := cache.Register(program, "a", "b"); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Register: %v", err)
	}
	if got := cache.ProgramCount(); got != 6 {
		t.Fatalf("ProgramCount() = %d, want 6", got)
	}
	var warmWG sync.WaitGroup
	warmFailures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		warmWG.Add(1)
		go func(index int) {
			defer warmWG.Done()
			program := "p-" + string(rune('0'+index))
			if _, err := cache.Warm(program); err != nil {
				warmFailures <- err
			}
		}(i)
	}
	warmWG.Wait()
	close(warmFailures)
	for err := range warmFailures {
		t.Fatalf("Warm: %v", err)
	}
	if got := cache.CacheCount(); got != 6 {
		t.Fatalf("CacheCount() = %d, want 6", got)
	}
	var lookupWG sync.WaitGroup
	lookupFailures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		lookupWG.Add(1)
		go func(index int) {
			defer lookupWG.Done()
			program := "p-" + string(rune('0'+index))
			view, ok := cache.Variant(program, "b", "a")
			if !ok || !view.Warmed {
				lookupFailures <- impl.ErrUnknownVariant
			}
		}(i)
	}
	lookupWG.Wait()
	close(lookupFailures)
	for err := range lookupFailures {
		t.Fatalf("Variant lookup: %v", err)
	}
	if got := cache.Stats().Hits; got != 6 {
		t.Fatalf("Stats().Hits = %d, want 6", got)
	}
	if got := cache.Summary(); got != (impl.Summary{
		Programs: 6, Variants: 6, Cached: 6, Keywords: 12, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want six warmed programs", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-localization-catalog-swap"
)

func testLocaleConfig() impl.Config {
	return impl.Config{
		MaxLocales:  6,
		MaxEntries:  8,
		MaxFallback: 3,
		MaxScan:     32,
	}
}

func newCatalog(t *testing.T) *impl.LocalizationCatalogSwap {
	t.Helper()
	return impl.NewLocalizationCatalogSwap(testLocaleConfig())
}

func loadLocale(t *testing.T, catalog *impl.LocalizationCatalogSwap, locale string, version uint64, entries map[string]string) impl.LoadReceipt {
	t.Helper()
	receipt, err := catalog.Load(locale, version, entries)
	if err != nil {
		t.Fatalf("Load(%s, %d): %v", locale, version, err)
	}
	return receipt
}

func setChain(t *testing.T, catalog *impl.LocalizationCatalogSwap, locale string, chain ...string) impl.ChainReport {
	t.Helper()
	report, err := catalog.SetFallback(locale, chain...)
	if err != nil {
		t.Fatalf("SetFallback(%s, %v): %v", locale, chain, err)
	}
	return report
}

func lookupKey(t *testing.T, catalog *impl.LocalizationCatalogSwap, key, locale string) impl.LookupReceipt {
	t.Helper()
	receipt, err := catalog.Lookup(key, locale)
	if err != nil {
		t.Fatalf("Lookup(%s, %s): %v", key, locale, err)
	}
	checkScan(t, receipt.Scanned, catalog.Config().MaxScan)
	return receipt
}

func resolveKey(t *testing.T, catalog *impl.LocalizationCatalogSwap, key, locale string, args map[string]string) impl.LookupReceipt {
	t.Helper()
	receipt, err := catalog.Resolve(key, locale, args)
	if err != nil {
		t.Fatalf("Resolve(%s, %s): %v", key, locale, err)
	}
	checkScan(t, receipt.Scanned, catalog.Config().MaxScan)
	return receipt
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation visited %d locales, want between 0 and %d", scanned, max)
	}
}

func wantLocaleStrings(t *testing.T, what string, got, want []string) {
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

func TestNewCatalogReportsEmptyState(t *testing.T) {
	catalog := impl.NewLocalizationCatalogSwap(testLocaleConfig())
	if got := catalog.Config(); got != testLocaleConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testLocaleConfig())
	}
	if got := catalog.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := catalog.Locales(); len(got) != 0 {
		t.Fatalf("Locales() = %v, want none", got)
	}
	if got := catalog.LocaleCount(); got != 0 {
		t.Fatalf("LocaleCount() = %d, want 0", got)
	}
	if view, ok := catalog.Locale("zh-CN"); ok || view.Locale != "" {
		t.Fatalf("Locale(zh-CN) = %+v/%v, want an unknown locale", view, ok)
	}
	if got := catalog.Chain("zh-CN"); len(got) != 0 {
		t.Fatalf("Chain(zh-CN) = %v, want none", got)
	}
	if got := catalog.Entries("zh-CN"); len(got) != 0 {
		t.Fatalf("Entries(zh-CN) = %v, want none", got)
	}
	if got := catalog.EntryCount("zh-CN"); got != 0 {
		t.Fatalf("EntryCount(zh-CN) = %d, want 0", got)
	}
	if view, ok := catalog.Entry("zh-CN", "title"); ok || view.Key != "" {
		t.Fatalf("Entry(zh-CN, title) = %+v/%v, want no entry", view, ok)
	}
	if got := catalog.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := catalog.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := catalog.LastLoad(); got != (impl.LoadReceipt{}) {
		t.Fatalf("LastLoad() = %+v, want zero", got)
	}
	if got := catalog.LastLookup(); got != (impl.LookupReceipt{}) {
		t.Fatalf("LastLookup() = %+v, want zero", got)
	}
	if got := catalog.LastResolve(); got != (impl.LookupReceipt{}) {
		t.Fatalf("LastResolve() = %+v, want zero", got)
	}
	if got := catalog.LastUnload(); got != (impl.UnloadReport{}) {
		t.Fatalf("LastUnload() = %+v, want zero", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate() on an empty catalog: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	catalog := newCatalog(t)
	loadLocale(t, catalog, "zh-CN", 1, map[string]string{"a": "A"})
	loadLocale(t, catalog, "ja-JP", 1, map[string]string{"b": "B"})
	loadLocale(t, catalog, "de-DE", 1, map[string]string{"c": "C"})
	setChain(t, catalog, "zh-CN", "ja-JP", "de-DE")
	tight := testLocaleConfig()
	tight.MaxFallback = 1
	if err := catalog.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the longest chain = %v, want ErrConfig", err)
	}
	if got := catalog.Config(); got != testLocaleConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxLocales: 8, MaxEntries: 10, MaxFallback: 4, MaxScan: 40}
	if err := catalog.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := catalog.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := loadLocale(t, catalog, "fr-FR", 1, map[string]string{"d": "D"})
	if view != (impl.LoadReceipt{Locale: "fr-FR", Version: 1, Entries: 1, Added: 1, Revision: 5}) {
		t.Fatalf("Load(fr-FR) = %+v, want the fifth mutation at revision 5", view)
	}
	if err := catalog.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.MaxEntries = -1
	if err := catalog.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative entry budget = %v, want ErrConfig", err)
	}
	stats := catalog.Stats()
	if stats.Locales != 4 || stats.Rejected != 3 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four locales and three rejections", stats)
	}
	if got := catalog.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLoadIndexesEntries(t *testing.T) {
	catalog := newCatalog(t)
	receipt := loadLocale(t, catalog, "zh-CN", 1, map[string]string{"a": "A", "b": "B"})
	if receipt != (impl.LoadReceipt{
		Locale: "zh-CN", Version: 1, Entries: 2, Added: 2, Revision: 1,
	}) {
		t.Fatalf("Load(zh-CN, 1) = %+v, want two entries at revision 1", receipt)
	}
	if got := catalog.LocaleCount(); got != 1 {
		t.Fatalf("LocaleCount() = %d, want 1", got)
	}
	if view, ok := catalog.Locale("zh-CN"); !ok || view != (impl.LocaleView{
		Locale: "zh-CN", Version: 1, Entries: 2, Revision: 1,
	}) {
		t.Fatalf("Locale(zh-CN) = %+v/%v, want the loaded locale", view, ok)
	}
	wantLocaleStrings(t, "Entries(zh-CN)", catalog.Entries("zh-CN"), []string{"a", "b"})
	if view, ok := catalog.Entry("zh-CN", "a"); !ok || view != (impl.EntryView{
		Locale: "zh-CN", Key: "a", Text: "A", Version: 1, Revision: 1,
	}) {
		t.Fatalf("Entry(zh-CN, a) = %+v/%v, want the raw entry", view, ok)
	}
	if view, ok := catalog.Entry("zh-CN", "z"); ok || view.Key != "" {
		t.Fatalf("Entry(zh-CN, z) = %+v/%v, want no entry", view, ok)
	}
	if got := catalog.EntryCount("zh-CN"); got != 2 {
		t.Fatalf("EntryCount(zh-CN) = %d, want 2", got)
	}
	if got := catalog.Summary(); got != (impl.Summary{Locales: 1, Entries: 2, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one locale over two entries", got)
	}
	stats := catalog.Stats()
	if stats.Loads != 1 || stats.Added != 2 || stats.Entries != 2 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one load", stats)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLocalesAndEntriesReport(t *testing.T) {
	catalog := newCatalog(t)
	loadLocale(t, catalog, "zh-CN", 1, map[string]string{"b": "B", "a": "A"})
	loadLocale(t, catalog, "ja-JP", 1, map[string]string{"c": "C"})
	wantLocaleStrings(t, "Locales()", catalog.Locales(), []string{"ja-JP", "zh-CN"})
	if view, ok := catalog.Locale("ja-JP"); !ok || view != (impl.LocaleView{
		Locale: "ja-JP", Version: 1, Entries: 1, Revision: 2,
	}) {
		t.Fatalf("Locale(ja-JP) = %+v/%v, want the second locale", view, ok)
	}
	wantLocaleStrings(t, "Entries(zh-CN)", catalog.Entries("zh-CN"), []string{"a", "b"})
	if got := catalog.EntryCount("ja-JP"); got != 1 {
		t.Fatalf("EntryCount(ja-JP) = %d, want 1", got)
	}
	if got := catalog.Summary(); got != (impl.Summary{Locales: 2, Entries: 3, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two locales over three entries", got)
	}
	stats := catalog.Stats()
	if stats.Loads != 2 || stats.Added != 3 || stats.Locales != 2 || stats.Entries != 3 {
		t.Fatalf("Stats() = %+v, want two loads", stats)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLookupWalksFallbackChain(t *testing.T) {
	catalog := newCatalog(t)
	loadLocale(t, catalog, "zh-CN", 1, map[string]string{"title": "标题", "ok": "好"})
	loadLocale(t, catalog, "ja-JP", 1, map[string]string{"ok": "はい", "cancel": "戻る"})
	setChain(t, catalog, "zh-CN", "ja-JP")
	wantLocaleStrings(t, "Chain(zh-CN)", catalog.Chain("zh-CN"), []string{"ja-JP"})
	direct := lookupKey(t, catalog, "ok", "zh-CN")
	if direct != (impl.LookupReceipt{
		Key: "ok", Locale: "zh-CN", Text: "好", Version: 1, Depth: 1, Scanned: 1, Revision: 3,
	}) {
		t.Fatalf("Lookup(ok, zh-CN) = %+v, want the local entry", direct)
	}
	fallback := lookupKey(t, catalog, "cancel", "zh-CN")
	if fallback != (impl.LookupReceipt{
		Key: "cancel", Locale: "ja-JP", Text: "戻る", Version: 1, Depth: 2, Fallbacks: 1, Scanned: 2, Revision: 3,
	}) {
		t.Fatalf("Lookup(cancel, zh-CN) = %+v, want the fallback entry", fallback)
	}
	if _, err := catalog.Lookup("missing", "zh-CN"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("Lookup for a missing key = %v, want ErrUnknownKey", err)
	}
	japanese := lookupKey(t, catalog, "ok", "ja-JP")
	if japanese.Text != "はい" || japanese.Depth != 1 {
		t.Fatalf("Lookup(ok, ja-JP) = %+v, want the local entry", japanese)
	}
	stats := catalog.Stats()
	if stats.Lookups != 4 || stats.Hits != 3 || stats.Misses != 1 || stats.FallbackHits != 1 {
		t.Fatalf("Stats() = %+v, want three hits and one miss", stats)
	}
	if got := catalog.Summary(); got != (impl.Summary{Locales: 2, Entries: 4, Fallbacks: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one fallback link", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResolveSubstitutesPlaceholders(t *testing.T) {
	catalog := newCatalog(t)
	loadLocale(t, catalog, "zh-CN", 1, map[string]string{"greet": "你好 {name}，你有 {count} 条消息"})
	loadLocale(t, catalog, "ja-JP", 1, map[string]string{"greet": "{name} さん"})
	setChain(t, catalog, "zh-CN", "ja-JP")
	first := resolveKey(t, catalog, "greet", "zh-CN", map[string]string{"name": "阿明"})
	if first != (impl.LookupReceipt{
		Key: "greet", Locale: "zh-CN", Text: "你好 阿明，你有 {count} 条消息", Version: 1,
		Depth: 1, Placeholders: 2, Missing: 1, Scanned: 1, Revision: 3,
	}) {
		t.Fatalf("Resolve(greet, zh-CN) = %+v, want the partial substitution", first)
	}
	second := resolveKey(t, catalog, "greet", "ja-JP", map[string]string{"name": "Yuki"})
	if second != (impl.LookupReceipt{
		Key: "greet", Locale: "ja-JP", Text: "Yuki さん", Version: 1,
		Depth: 1, Placeholders: 1, Scanned: 1, Revision: 3,
	}) {
		t.Fatalf("Resolve(greet, ja-JP) = %+v, want the full substitution", second)
	}
	if _, err := catalog.Resolve("nope", "zh-CN", nil); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("Resolve for a missing key = %v, want ErrUnknownKey", err)
	}
	stats := catalog.Stats()
	if stats.Resolves != 2 || stats.Hits != 2 || stats.Misses != 1 || stats.Lookups != 0 {
		t.Fatalf("Stats() = %+v, want two resolutions and one miss", stats)
	}
	if got := catalog.LastResolve(); got.Text != "Yuki さん" || got.Placeholders != 1 {
		t.Fatalf("LastResolve() = %+v, want the second resolution", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUnloadDropsLocaleAndChainLinks(t *testing.T) {
	catalog := newCatalog(t)
	loadLocale(t, catalog, "zh-CN", 1, map[string]string{"a": "A"})
	loadLocale(t, catalog, "ja-JP", 1, map[string]string{"b": "B"})
	setChain(t, catalog, "zh-CN", "ja-JP")
	report, err := catalog.Unload("ja-JP")
	if err != nil {
		t.Fatalf("Unload(ja-JP): %v", err)
	}
	if report != (impl.UnloadReport{Locale: "ja-JP", Entries: 1, Chain: 1, Removed: 1, Revision: 4}) {
		t.Fatalf("Unload(ja-JP) = %+v, want the locale and one link removed", report)
	}
	if got := catalog.LocaleCount(); got != 1 {
		t.Fatalf("LocaleCount() = %d, want 1", got)
	}
	wantLocaleStrings(t, "Locales()", catalog.Locales(), []string{"zh-CN"})
	wantLocaleStrings(t, "Chain(zh-CN)", catalog.Chain("zh-CN"), nil)
	if _, err := catalog.Lookup("b", "zh-CN"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("Lookup through an unloaded fallback = %v, want ErrUnknownKey", err)
	}
	if _, err := catalog.Unload("ja-JP"); !errors.Is(err, impl.ErrUnknownLocale) {
		t.Fatalf("repeated Unload = %v, want ErrUnknownLocale", err)
	}
	stats := catalog.Stats()
	if stats.Unloads != 1 || stats.Rejected != 1 || stats.FallbackLinks != 0 || stats.Locales != 1 {
		t.Fatalf("Stats() = %+v, want one unload and one rejection", stats)
	}
	if got := catalog.Summary(); got != (impl.Summary{Locales: 1, Entries: 1, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one locale", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSetFallbackReplacesChain(t *testing.T) {
	catalog := newCatalog(t)
	loadLocale(t, catalog, "zh-CN", 1, map[string]string{})
	loadLocale(t, catalog, "ja-JP", 1, map[string]string{"x": "X"})
	loadLocale(t, catalog, "de-DE", 1, map[string]string{"y": "Y"})
	first := setChain(t, catalog, "zh-CN", "ja-JP", "de-DE")
	if first != (impl.ChainReport{Locale: "zh-CN", Chain: 2, Revision: 4}) {
		t.Fatalf("SetFallback(zh-CN, ja, de) = %+v, want two links at revision 4", first)
	}
	wantLocaleStrings(t, "Chain(zh-CN)", catalog.Chain("zh-CN"), []string{"ja-JP", "de-DE"})
	second := setChain(t, catalog, "zh-CN", "de-DE")
	if second != (impl.ChainReport{Locale: "zh-CN", Chain: 1, Revision: 5}) {
		t.Fatalf("SetFallback(zh-CN, de) = %+v, want the chain replaced", second)
	}
	wantLocaleStrings(t, "Chain(zh-CN)", catalog.Chain("zh-CN"), []string{"de-DE"})
	third := setChain(t, catalog, "ja-JP", "zh-CN")
	if third != (impl.ChainReport{Locale: "ja-JP", Chain: 1, Revision: 6}) {
		t.Fatalf("SetFallback(ja-JP, zh-CN) = %+v, want one link", third)
	}
	if got := catalog.Summary(); got != (impl.Summary{Locales: 3, Entries: 2, Fallbacks: 2, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want two fallback links", got)
	}
	if got := catalog.Stats().FallbackLinks; got != 2 {
		t.Fatalf("Stats().FallbackLinks = %d, want 2", got)
	}
	if got := catalog.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedLoads(t *testing.T) {
	catalog := newCatalog(t)
	if _, err := catalog.Load("", 1, map[string]string{"a": "A"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Load with an empty locale = %v, want ErrArgument", err)
	}
	loadLocale(t, catalog, "zh-CN", 1, map[string]string{"a": "A"})
	if _, err := catalog.Load("zh-CN", 1, map[string]string{"a": "B"}); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("Load at the current version = %v, want ErrStaleVersion", err)
	}
	if _, err := catalog.Load("zh-CN", 0, map[string]string{"a": "B"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Load at version zero = %v, want ErrArgument", err)
	}
	if _, err := catalog.Load("zh-CN", 2, map[string]string{"": "B"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Load with an empty key = %v, want ErrArgument", err)
	}
	large := map[string]string{"a": "A", "b": "B", "c": "C", "d": "D", "e": "E", "f": "F", "g": "G", "h": "H", "i": "I"}
	if _, err := catalog.Load("ja-JP", 1, large); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("Load past the entry budget = %v, want ErrEntryLimit", err)
	}
	stats := catalog.Stats()
	if stats.Rejected != 5 || stats.Loads != 1 || stats.Locales != 1 || stats.Entries != 1 {
		t.Fatalf("Stats() = %+v, want one load and five rejections", stats)
	}
	if got := catalog.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want ignored calls to leave it at 1", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedLookups(t *testing.T) {
	catalog := newCatalog(t)
	loadLocale(t, catalog, "zh-CN", 1, map[string]string{"a": "A"})
	loadLocale(t, catalog, "ja-JP", 1, map[string]string{"b": "B"})
	setChain(t, catalog, "zh-CN", "ja-JP")
	if _, err := catalog.Lookup("", "zh-CN"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Lookup with an empty key = %v, want ErrArgument", err)
	}
	if _, err := catalog.Lookup("a", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Lookup with an empty locale = %v, want ErrArgument", err)
	}
	if _, err := catalog.Lookup("a", "de-DE"); !errors.Is(err, impl.ErrUnknownLocale) {
		t.Fatalf("Lookup in an unknown locale = %v, want ErrUnknownLocale", err)
	}
	if _, err := catalog.Lookup("c", "zh-CN"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("Lookup for a key missing everywhere = %v, want ErrUnknownKey", err)
	}
	if got := lookupKey(t, catalog, "b", "ja-JP"); got.Text != "B" {
		t.Fatalf("Lookup(b, ja-JP) = %+v, want the local text", got)
	}
	stats := catalog.Stats()
	if stats.Lookups != 2 || stats.Hits != 1 || stats.Misses != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one hit, one miss and three rejections", stats)
	}
	if got := catalog.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want reads to leave it at 3", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedChains(t *testing.T) {
	cfg := impl.Config{MaxLocales: 4, MaxEntries: 8, MaxFallback: 2, MaxScan: 32}
	catalog := impl.NewLocalizationCatalogSwap(cfg)
	loadLocale(t, catalog, "zh-CN", 1, map[string]string{"a": "A"})
	loadLocale(t, catalog, "ja-JP", 1, map[string]string{"b": "B"})
	loadLocale(t, catalog, "de-DE", 1, map[string]string{"c": "C"})
	if _, err := catalog.SetFallback("", "ja-JP"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetFallback with an empty locale = %v, want ErrArgument", err)
	}
	if _, err := catalog.SetFallback("ghost", "ja-JP"); !errors.Is(err, impl.ErrUnknownLocale) {
		t.Fatalf("SetFallback for an unknown locale = %v, want ErrUnknownLocale", err)
	}
	if _, err := catalog.SetFallback("zh-CN", "ghost"); !errors.Is(err, impl.ErrUnknownLocale) {
		t.Fatalf("SetFallback with an unknown link = %v, want ErrUnknownLocale", err)
	}
	if _, err := catalog.SetFallback("zh-CN", "zh-CN"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetFallback naming its own locale = %v, want ErrArgument", err)
	}
	if _, err := catalog.SetFallback("zh-CN", "ja-JP", "ja-JP"); !errors.Is(err, impl.ErrDuplicateFallback) {
		t.Fatalf("SetFallback with a repeated link = %v, want ErrDuplicateFallback", err)
	}
	if _, err := catalog.SetFallback("zh-CN", "ja-JP", "de-DE", "zh-CN"); !errors.Is(err, impl.ErrFallbackLimit) {
		t.Fatalf("SetFallback past the fallback budget = %v, want ErrFallbackLimit", err)
	}
	report := setChain(t, catalog, "zh-CN")
	if report != (impl.ChainReport{Locale: "zh-CN", Revision: 4}) {
		t.Fatalf("SetFallback(zh-CN) = %+v, want an empty chain at revision 4", report)
	}
	stats := catalog.Stats()
	if stats.Rejected != 6 || stats.Locales != 3 || stats.FallbackLinks != 0 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want six rejections and three locales", stats)
	}
	if got := catalog.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLocaleAndEntryQuotas(t *testing.T) {
	cfg := impl.Config{MaxLocales: 3, MaxEntries: 4, MaxFallback: 2, MaxScan: 16}
	catalog := impl.NewLocalizationCatalogSwap(cfg)
	loadLocale(t, catalog, "l0", 1, map[string]string{"a": "A"})
	loadLocale(t, catalog, "l1", 1, map[string]string{"a": "A"})
	loadLocale(t, catalog, "l2", 1, map[string]string{"a": "A"})
	if _, err := catalog.Load("l3", 1, map[string]string{"a": "A"}); !errors.Is(err, impl.ErrLocaleLimit) {
		t.Fatalf("Load past the locale cap = %v, want ErrLocaleLimit", err)
	}
	five := map[string]string{"a": "A2", "b": "B", "c": "C", "d": "D", "e": "E"}
	if _, err := catalog.Load("l0", 2, five); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("Load past the entry budget = %v, want ErrEntryLimit", err)
	}
	reload := loadLocale(t, catalog, "l0", 2, map[string]string{
		"a": "A2", "b": "B", "c": "C", "d": "D",
	})
	if reload != (impl.LoadReceipt{
		Locale: "l0", Version: 2, Entries: 4, Added: 3, Replaced: 1, Revision: 4,
	}) {
		t.Fatalf("Load(l0, 2) = %+v, want the catalog replaced at revision 4", reload)
	}
	stats := catalog.Stats()
	if stats.Loads != 4 || stats.Added != 6 || stats.Replaced != 1 || stats.Removed != 0 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want four loads over two rejections", stats)
	}
	if got := catalog.Summary(); got != (impl.Summary{Locales: 3, Entries: 6, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want six entries over three locales", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestFallbackAndScanBudgets(t *testing.T) {
	catalog := newCatalog(t)
	loadLocale(t, catalog, "zh-CN", 1, map[string]string{"a": "A"})
	loadLocale(t, catalog, "ja-JP", 1, map[string]string{"b": "B"})
	loadLocale(t, catalog, "de-DE", 1, map[string]string{"c": "C"})
	setChain(t, catalog, "zh-CN", "ja-JP", "de-DE")
	deep := lookupKey(t, catalog, "c", "zh-CN")
	if deep.Depth != 3 || deep.Fallbacks != 2 || deep.Scanned != 3 {
		t.Fatalf("Lookup(c, zh-CN) = %+v, want the third locale in the walk", deep)
	}
	shallow := lookupKey(t, catalog, "a", "zh-CN")
	if shallow.Depth != 1 || shallow.Fallbacks != 0 || shallow.Scanned != 1 {
		t.Fatalf("Lookup(a, zh-CN) = %+v, want the first locale", shallow)
	}
	if deep.Scanned > testLocaleConfig().MaxScan || shallow.Scanned > testLocaleConfig().MaxScan {
		t.Fatalf("lookups visited %d and %d locales, want at most %d", deep.Scanned, shallow.Scanned, testLocaleConfig().MaxScan)
	}
	stats := catalog.Stats()
	if stats.Hits != 2 || stats.FallbackHits != 1 || stats.Scanned != 3 {
		t.Fatalf("Stats() = %+v, want two hits over one fallback link", stats)
	}
	if got := catalog.Summary(); got != (impl.Summary{Locales: 3, Entries: 3, Fallbacks: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two fallback links", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newCatalog(t)
	loadLocale(t, source, "zh-CN", 1, map[string]string{"title": "标题", "ok": "好"})
	loadLocale(t, source, "ja-JP", 1, map[string]string{"ok": "はい", "cancel": "戻る"})
	setChain(t, source, "zh-CN", "ja-JP")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewLocalizationCatalogSwap(impl.Config{MaxLocales: 8, MaxEntries: 8, MaxFallback: 4, MaxScan: 40})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testLocaleConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testLocaleConfig())
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.LocaleCount(); got != 2 {
		t.Fatalf("LocaleCount() after restore = %d, want 2", got)
	}
	if got := fresh.Summary(); got != (impl.Summary{Locales: 2, Entries: 4, Fallbacks: 1, Revision: 3}) {
		t.Fatalf("Summary() after restore = %+v, want two locales over one fallback link", got)
	}
	wantLocaleStrings(t, "Chain(zh-CN) after restore", fresh.Chain("zh-CN"), []string{"ja-JP"})
	if view, ok := fresh.Entry("zh-CN", "title"); !ok || view.Text != "标题" || view.Version != 1 {
		t.Fatalf("Entry(zh-CN, title) after restore = %+v/%v, want the snapshot entry", view, ok)
	}
	fallback := lookupKey(t, fresh, "cancel", "zh-CN")
	if fallback.Text != "戻る" || fallback.Depth != 2 || fallback.Revision != 3 {
		t.Fatalf("Lookup(cancel, zh-CN) after restore = %+v, want the fallback entry", fallback)
	}
	receipt := loadLocale(t, fresh, "de-DE", 1, map[string]string{"x": "X"})
	if receipt.Revision != 4 {
		t.Fatalf("Load(de-DE) after restore = %+v, want revision 4", receipt)
	}
	if got := fresh.LocaleCount(); got != 3 {
		t.Fatalf("LocaleCount() = %d, want 3", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-catalog-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.LocaleCount(); got != 3 {
			t.Fatalf("LocaleCount() after rejected payload %d = %d, want it unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 4", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelLookupsOnDistinctKeys(t *testing.T) {
	cfg := impl.Config{MaxLocales: 4, MaxEntries: 8, MaxFallback: 2, MaxScan: 32}
	catalog := impl.NewLocalizationCatalogSwap(cfg)
	zh := map[string]string{}
	ja := map[string]string{}
	keys := []string{"k0", "k1", "k2", "k3", "k4", "k5"}
	for index, key := range keys {
		zh[key] = "zh-" + key
		ja[key] = "ja-" + key
		_ = index
	}
	loadLocale(t, catalog, "zh-CN", 1, zh)
	loadLocale(t, catalog, "ja-JP", 1, ja)
	setChain(t, catalog, "zh-CN", "ja-JP")
	var wg sync.WaitGroup
	failures := make(chan error, len(keys))
	for _, key := range keys {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			receipt, err := catalog.Lookup(name, "zh-CN")
			if err != nil {
				failures <- err
				return
			}
			if receipt.Text != "zh-"+name || receipt.Depth != 1 {
				failures <- impl.ErrUnknownKey
			}
		}(key)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Lookup: %v", err)
	}
	stats := catalog.Stats()
	if stats.Lookups != 6 || stats.Hits != 6 || stats.Misses != 0 || stats.FallbackHits != 0 {
		t.Fatalf("Stats() = %+v, want six local hits", stats)
	}
	if got := catalog.Summary(); got != (impl.Summary{Locales: 2, Entries: 12, Fallbacks: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two locales over twelve entries", got)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

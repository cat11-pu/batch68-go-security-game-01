package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-atlas-page-packing"
)

func testAtlasConfig() impl.Config {
	return impl.Config{
		MaxPages:   4,
		MaxSprites: 8,
		PageWidth:  256,
		PageHeight: 256,
		MaxScan:    32,
	}
}

func newAtlas(t *testing.T) *impl.AtlasPagePacking {
	t.Helper()
	return impl.NewAtlasPagePacking(testAtlasConfig())
}

func insertSprite(t *testing.T, atlas *impl.AtlasPagePacking, sprite string, w, h int) impl.SpriteView {
	t.Helper()
	view, err := atlas.Insert(sprite, w, h)
	if err != nil {
		t.Fatalf("Insert(%s, %d, %d): %v", sprite, w, h, err)
	}
	return view
}

func removeSprite(t *testing.T, atlas *impl.AtlasPagePacking, sprite string) impl.RemoveReport {
	t.Helper()
	report, err := atlas.Remove(sprite)
	if err != nil {
		t.Fatalf("Remove(%s): %v", sprite, err)
	}
	return report
}

func compactPage(t *testing.T, atlas *impl.AtlasPagePacking, page int) impl.CompactReport {
	t.Helper()
	report, err := atlas.Compact(page)
	if err != nil {
		t.Fatalf("Compact(%d): %v", page, err)
	}
	checkScanned(t, report.Scanned, atlas.Config().MaxScan)
	return report
}

func beginRepack(t *testing.T, atlas *impl.AtlasPagePacking, page int) impl.RepackView {
	t.Helper()
	view, err := atlas.BeginRepack(page)
	if err != nil {
		t.Fatalf("BeginRepack(%d): %v", page, err)
	}
	return view
}

func commitRepack(t *testing.T, atlas *impl.AtlasPagePacking, page int, generation uint64) impl.RepackReport {
	t.Helper()
	report, err := atlas.CommitRepack(page, generation)
	if err != nil {
		t.Fatalf("CommitRepack(%d, %d): %v", page, generation, err)
	}
	checkScanned(t, report.Scanned, atlas.Config().MaxScan)
	return report
}

func abortRepack(t *testing.T, atlas *impl.AtlasPagePacking, page int, generation uint64) impl.RepackReport {
	t.Helper()
	report, err := atlas.AbortRepack(page, generation)
	if err != nil {
		t.Fatalf("AbortRepack(%d, %d): %v", page, generation, err)
	}
	checkScanned(t, report.Scanned, atlas.Config().MaxScan)
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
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

func wantUV(t *testing.T, atlas *impl.AtlasPagePacking, sprite string) impl.UVView {
	t.Helper()
	view, ok := atlas.Sprite(sprite)
	if !ok {
		t.Fatalf("Sprite(%s) is missing", sprite)
	}
	uv, ok := atlas.UV(sprite)
	if !ok {
		t.Fatalf("UV(%s) is missing", sprite)
	}
	width := float64(atlas.Config().PageWidth)
	height := float64(atlas.Config().PageHeight)
	want := impl.UVView{
		Sprite:   sprite,
		Page:     view.Page,
		U0:       float64(view.X) / width,
		V0:       float64(view.Y) / height,
		U1:       float64(view.X+view.W) / width,
		V1:       float64(view.Y+view.H) / height,
		Revision: view.Revision,
	}
	if uv != want {
		t.Fatalf("UV(%s) = %+v, want %+v from the current rectangle", sprite, uv, want)
	}
	return uv
}

func TestNewAtlasReportsEmptyState(t *testing.T) {
	atlas := impl.NewAtlasPagePacking(testAtlasConfig())
	if got := atlas.Config(); got != testAtlasConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testAtlasConfig())
	}
	if got := atlas.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := atlas.Sprites(); len(got) != 0 {
		t.Fatalf("Sprites() = %v, want none", got)
	}
	if got := atlas.SpriteCount(); got != 0 {
		t.Fatalf("SpriteCount() = %d, want 0", got)
	}
	if view, ok := atlas.Sprite("icon-a"); ok || view.Sprite != "" {
		t.Fatalf("Sprite(icon-a) = %+v/%v, want an unknown sprite", view, ok)
	}
	if page, ok := atlas.PageOf("icon-a"); ok || page != 0 {
		t.Fatalf("PageOf(icon-a) = %d/%v, want no page", page, ok)
	}
	if view, ok := atlas.Page(1); ok || view.Page != 0 {
		t.Fatalf("Page(1) = %+v/%v, want no page", view, ok)
	}
	if got := atlas.Pages(); len(got) != 0 {
		t.Fatalf("Pages() = %v, want none", got)
	}
	if got := atlas.PageCount(); got != 0 {
		t.Fatalf("PageCount() = %d, want 0", got)
	}
	if view, ok := atlas.UV("icon-a"); ok || view.Sprite != "" {
		t.Fatalf("UV(icon-a) = %+v/%v, want no sprite", view, ok)
	}
	if _, ok := atlas.Used(1); ok {
		t.Fatalf("Used(1) reported a page")
	}
	if _, ok := atlas.Free(1); ok {
		t.Fatalf("Free(1) reported a page")
	}
	if view, ok := atlas.OpenRepack(1); ok || view.Page != 0 {
		t.Fatalf("OpenRepack(1) = %+v/%v, want none", view, ok)
	}
	if got := atlas.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := atlas.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := atlas.LastInsert(); got != (impl.SpriteView{}) {
		t.Fatalf("LastInsert() = %+v, want zero", got)
	}
	if got := atlas.LastRemove(); got != (impl.RemoveReport{}) {
		t.Fatalf("LastRemove() = %+v, want zero", got)
	}
	if got := atlas.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate() on an empty packer: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	atlas := newAtlas(t)
	insertSprite(t, atlas, "icon-a", 32, 32)
	insertSprite(t, atlas, "icon-b", 64, 64)
	tight := testAtlasConfig()
	tight.MaxSprites = 1
	if err := atlas.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the packed sprites = %v, want ErrConfig", err)
	}
	if got := atlas.Config(); got != testAtlasConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{MaxPages: 6, MaxSprites: 16, PageWidth: 512, PageHeight: 512, MaxScan: 40}
	if err := atlas.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := atlas.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := atlas.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.PageWidth = -1
	if err := atlas.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative page width = %v, want ErrConfig", err)
	}
	narrow := wide
	narrow.PageWidth = 32
	if err := atlas.Configure(narrow); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below a packed rectangle = %v, want ErrConfig", err)
	}
	if err := atlas.Configure(testAtlasConfig()); err != nil {
		t.Fatalf("Configure back to the test bounds: %v", err)
	}
	if got := atlas.Stats(); got.Rejected != 4 || got.Sprites != 2 || got.Pages != 1 || got.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two sprites on one page and four rejections", got)
	}
	if got := atlas.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want accepted configures to leave it at 2", got)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInsertPacksSprite(t *testing.T) {
	atlas := newAtlas(t)
	first := insertSprite(t, atlas, "icon-a", 32, 32)
	if first != (impl.SpriteView{Sprite: "icon-a", Page: 1, X: 0, Y: 0, W: 32, H: 32, Revision: 1}) {
		t.Fatalf("Insert(icon-a, 32, 32) = %+v, want the first rectangle at the origin", first)
	}
	wantStrings(t, "Sprites()", atlas.Sprites(), []string{"icon-a"})
	if got := atlas.SpriteCount(); got != 1 {
		t.Fatalf("SpriteCount() = %d, want 1", got)
	}
	if got := atlas.PageCount(); got != 1 {
		t.Fatalf("PageCount() = %d, want 1", got)
	}
	if view, ok := atlas.Page(1); !ok || view != (impl.PageView{
		Page: 1, Sprites: 1, UsedArea: 1024, FreeArea: 64512, Revision: 1,
	}) {
		t.Fatalf("Page(1) = %+v/%v, want one sprite using 1024 texels", view, ok)
	}
	if page, ok := atlas.PageOf("icon-a"); !ok || page != 1 {
		t.Fatalf("PageOf(icon-a) = %d/%v, want page 1", page, ok)
	}
	wantUV(t, atlas, "icon-a")
	second := insertSprite(t, atlas, "icon-b", 64, 64)
	if second.Page != 1 || second.W != 64 || second.H != 64 {
		t.Fatalf("Insert(icon-b, 64, 64) = %+v, want it on page 1", second)
	}
	if view, ok := atlas.Page(1); !ok || view.Sprites != 2 || view.UsedArea != 5120 || view.FreeArea != 60416 {
		t.Fatalf("Page(1) = %+v/%v, want two sprites using 5120 texels", view, ok)
	}
	if _, err := atlas.Insert("icon-a", 16, 16); !errors.Is(err, impl.ErrDuplicateSprite) {
		t.Fatalf("repeated Insert = %v, want ErrDuplicateSprite", err)
	}
	if _, err := atlas.Insert("", 16, 16); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Insert with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := atlas.Insert("icon-c", 0, 16); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Insert with a zero width = %v, want ErrArgument", err)
	}
	if _, err := atlas.Insert("icon-c", 257, 16); !errors.Is(err, impl.ErrSpriteTooLarge) {
		t.Fatalf("Insert wider than the page = %v, want ErrSpriteTooLarge", err)
	}
	if got := atlas.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRemoveFreesSprite(t *testing.T) {
	atlas := newAtlas(t)
	insertSprite(t, atlas, "icon-a", 32, 32)
	insertSprite(t, atlas, "icon-b", 64, 64)
	report := removeSprite(t, atlas, "icon-a")
	if report != (impl.RemoveReport{Sprite: "icon-a", Page: 1, Sprites: 1, UsedArea: 4096, Revision: 3}) {
		t.Fatalf("Remove(icon-a) = %+v, want the rectangle freed at revision 3", report)
	}
	if got := atlas.SpriteCount(); got != 1 {
		t.Fatalf("SpriteCount() = %d, want 1", got)
	}
	wantStrings(t, "Sprites()", atlas.Sprites(), []string{"icon-b"})
	if _, ok := atlas.UV("icon-a"); ok {
		t.Fatalf("UV(icon-a) reported a removed sprite")
	}
	if _, ok := atlas.Sprite("icon-a"); ok {
		t.Fatalf("Sprite(icon-a) reported a removed sprite")
	}
	if page, ok := atlas.PageOf("icon-a"); ok {
		t.Fatalf("PageOf(icon-a) = %d, want no page", page)
	}
	if view, ok := atlas.Page(1); !ok || view != (impl.PageView{
		Page: 1, Sprites: 1, UsedArea: 4096, FreeArea: 61440, Revision: 3,
	}) {
		t.Fatalf("Page(1) = %+v/%v, want one sprite using 4096 texels", view, ok)
	}
	if got := atlas.Summary(); got != (impl.Summary{
		Sprites: 1, Pages: 1, UsedArea: 4096, FreeArea: 61440, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want one packed sprite", got)
	}
	if got := atlas.Stats().Removes; got != 1 {
		t.Fatalf("Stats().Removes = %d, want 1", got)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactReclaimsHoles(t *testing.T) {
	atlas := newAtlas(t)
	insertSprite(t, atlas, "icon-a", 32, 32)
	insertSprite(t, atlas, "icon-b", 64, 64)
	removeSprite(t, atlas, "icon-a")
	report := compactPage(t, atlas, 1)
	report.Scanned = 0
	if report.Page != 1 || report.Before != 1 || report.After != 1 || report.UsedArea != 4096 || report.Revision != 4 {
		t.Fatalf("Compact(1) = %+v, want the remaining sprite repacked at revision 4", report)
	}
	if got := atlas.SpriteCount(); got != 1 {
		t.Fatalf("SpriteCount() = %d, want 1", got)
	}
	wantStrings(t, "Sprites()", atlas.Sprites(), []string{"icon-b"})
	view, ok := atlas.Sprite("icon-b")
	if !ok || view.Page != 1 || view.W != 64 || view.H != 64 {
		t.Fatalf("Sprite(icon-b) = %+v/%v, want the same rectangle size on page 1", view, ok)
	}
	if view.X < 0 || view.Y < 0 || view.X+view.W > testAtlasConfig().PageWidth || view.Y+view.H > testAtlasConfig().PageHeight {
		t.Fatalf("Sprite(icon-b) = %+v, want it inside the page", view)
	}
	if got := atlas.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if got := atlas.Stats().Compacts; got != 1 {
		t.Fatalf("Stats().Compacts = %d, want 1", got)
	}
}

func TestRepackCommitWithoutChanges(t *testing.T) {
	atlas := newAtlas(t)
	insertSprite(t, atlas, "icon-a", 32, 32)
	insertSprite(t, atlas, "icon-b", 64, 64)
	view := beginRepack(t, atlas, 1)
	if view != (impl.RepackView{
		Page: 1, Generation: 0, Sprites: 2, FreeArea: 60416, Open: true, Revision: 3,
	}) {
		t.Fatalf("BeginRepack(1) = %+v, want an open repack at generation 0", view)
	}
	if open, ok := atlas.OpenRepack(1); !ok || open.Page != 1 || !open.Open {
		t.Fatalf("OpenRepack(1) = %+v/%v, want the open repack", open, ok)
	}
	report := commitRepack(t, atlas, 1, 0)
	if report.Page != 1 || report.Sprites != 2 || report.Voided || report.Aborted || report.Revision != 4 {
		t.Fatalf("CommitRepack(1, 0) = %+v, want the layout applied at revision 4", report)
	}
	if _, ok := atlas.OpenRepack(1); ok {
		t.Fatalf("OpenRepack(1) after the commit still reports a repack")
	}
	second := beginRepack(t, atlas, 1)
	if second.Generation != 1 || second.Revision != 5 {
		t.Fatalf("BeginRepack(1) after the commit = %+v, want generation 1 at revision 5", second)
	}
	aborted := abortRepack(t, atlas, 1, 1)
	if aborted.Page != 1 || aborted.Sprites != 2 || !aborted.Aborted || aborted.Voided || aborted.Revision != 6 {
		t.Fatalf("AbortRepack(1, 1) = %+v, want the repack dropped at revision 6", aborted)
	}
	stats := atlas.Stats()
	if stats.RepackBegins != 2 || stats.RepackDone != 1 || stats.RepackAborts != 1 {
		t.Fatalf("Stats() = %+v, want two begins, one commit and one abort", stats)
	}
}

func TestAbortRepackKeepsRectangles(t *testing.T) {
	atlas := newAtlas(t)
	insertSprite(t, atlas, "icon-a", 32, 32)
	insertSprite(t, atlas, "icon-b", 64, 64)
	before := wantUV(t, atlas, "icon-b")
	beginRepack(t, atlas, 1)
	abortRepack(t, atlas, 1, 0)
	after := wantUV(t, atlas, "icon-b")
	if after != before {
		t.Fatalf("UV(icon-b) after the abort = %+v, want %+v", after, before)
	}
	wantStrings(t, "Sprites()", atlas.Sprites(), []string{"icon-a", "icon-b"})
	if got := atlas.Stats().RepackAborts; got != 1 {
		t.Fatalf("Stats().RepackAborts = %d, want 1", got)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQueriesFollowSpriteRectangles(t *testing.T) {
	atlas := newAtlas(t)
	insertSprite(t, atlas, "icon-a", 32, 32)
	insertSprite(t, atlas, "icon-b", 64, 64)
	insertSprite(t, atlas, "icon-c", 16, 16)
	wantStrings(t, "Sprites()", atlas.Sprites(), []string{"icon-a", "icon-b", "icon-c"})
	for _, sprite := range []string{"icon-a", "icon-b", "icon-c"} {
		wantUV(t, atlas, sprite)
		if page, ok := atlas.PageOf(sprite); !ok || page != 1 {
			t.Fatalf("PageOf(%s) = %d/%v, want page 1", sprite, page, ok)
		}
	}
	if view, ok := atlas.Page(1); !ok || view != (impl.PageView{
		Page: 1, Sprites: 3, UsedArea: 5376, FreeArea: 60160, Revision: 3,
	}) {
		t.Fatalf("Page(1) = %+v/%v, want three sprites using 5376 texels", view, ok)
	}
	if used, ok := atlas.Used(1); !ok || used != 5376 {
		t.Fatalf("Used(1) = %d/%v, want 5376", used, ok)
	}
	if free, ok := atlas.Free(1); !ok || free != 60160 {
		t.Fatalf("Free(1) = %d/%v, want 60160", free, ok)
	}
	if got := atlas.Summary(); got != (impl.Summary{
		Sprites: 3, Pages: 1, UsedArea: 5376, FreeArea: 60160, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want three packed sprites", got)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedInserts(t *testing.T) {
	atlas := impl.NewAtlasPagePacking(impl.Config{
		MaxPages:   2,
		MaxSprites: 4,
		PageWidth:  64,
		PageHeight: 64,
		MaxScan:    16,
	})
	if _, err := atlas.Insert("", 16, 16); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Insert with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := atlas.Insert("icon-a", 0, 16); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Insert with a zero width = %v, want ErrArgument", err)
	}
	if _, err := atlas.Insert("icon-a", 16, -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Insert with a negative height = %v, want ErrArgument", err)
	}
	if _, err := atlas.Insert("icon-a", 65, 16); !errors.Is(err, impl.ErrSpriteTooLarge) {
		t.Fatalf("Insert wider than the page = %v, want ErrSpriteTooLarge", err)
	}
	insertSprite(t, atlas, "icon-a", 48, 48)
	insertSprite(t, atlas, "icon-b", 48, 48)
	if _, err := atlas.Insert("icon-c", 48, 48); !errors.Is(err, impl.ErrPageLimit) {
		t.Fatalf("Insert past the page cap = %v, want ErrPageLimit", err)
	}
	if got := atlas.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := atlas.PageCount(); got != 2 {
		t.Fatalf("PageCount() = %d, want 2", got)
	}
	small := impl.NewAtlasPagePacking(impl.Config{
		MaxPages:   2,
		MaxSprites: 2,
		PageWidth:  64,
		PageHeight: 64,
		MaxScan:    16,
	})
	insertSprite(t, small, "icon-a", 16, 16)
	insertSprite(t, small, "icon-b", 16, 16)
	if _, err := small.Insert("icon-c", 16, 16); !errors.Is(err, impl.ErrSpriteLimit) {
		t.Fatalf("Insert past the sprite cap = %v, want ErrSpriteLimit", err)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRemovesAndCompacts(t *testing.T) {
	atlas := newAtlas(t)
	insertSprite(t, atlas, "icon-a", 32, 32)
	insertSprite(t, atlas, "icon-b", 64, 64)
	if _, err := atlas.Remove(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Remove with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := atlas.Remove("ghost"); !errors.Is(err, impl.ErrUnknownSprite) {
		t.Fatalf("Remove for an unknown sprite = %v, want ErrUnknownSprite", err)
	}
	if _, err := atlas.Compact(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Compact(0) = %v, want ErrArgument", err)
	}
	if _, err := atlas.Compact(9); !errors.Is(err, impl.ErrUnknownPage) {
		t.Fatalf("Compact(9) = %v, want ErrUnknownPage", err)
	}
	if _, ok := atlas.Used(9); ok {
		t.Fatalf("Used(9) reported a page")
	}
	if _, ok := atlas.Free(9); ok {
		t.Fatalf("Free(9) reported a page")
	}
	if got := atlas.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := atlas.SpriteCount(); got != 2 {
		t.Fatalf("SpriteCount() = %d, want the rejected calls to change nothing", got)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRepacks(t *testing.T) {
	atlas := newAtlas(t)
	insertSprite(t, atlas, "icon-a", 32, 32)
	insertSprite(t, atlas, "icon-b", 64, 64)
	if _, err := atlas.BeginRepack(9); !errors.Is(err, impl.ErrUnknownPage) {
		t.Fatalf("BeginRepack(9) = %v, want ErrUnknownPage", err)
	}
	beginRepack(t, atlas, 1)
	if _, err := atlas.BeginRepack(1); !errors.Is(err, impl.ErrRepackOpen) {
		t.Fatalf("BeginRepack while open = %v, want ErrRepackOpen", err)
	}
	if _, err := atlas.CommitRepack(1, 5); !errors.Is(err, impl.ErrStaleToken) {
		t.Fatalf("CommitRepack with a wrong token = %v, want ErrStaleToken", err)
	}
	commitRepack(t, atlas, 1, 0)
	if _, err := atlas.CommitRepack(1, 0); !errors.Is(err, impl.ErrNoRepack) {
		t.Fatalf("CommitRepack after the close = %v, want ErrNoRepack", err)
	}
	if _, err := atlas.AbortRepack(1, 0); !errors.Is(err, impl.ErrNoRepack) {
		t.Fatalf("AbortRepack after the close = %v, want ErrNoRepack", err)
	}
	if _, err := atlas.AbortRepack(9, 0); !errors.Is(err, impl.ErrUnknownPage) {
		t.Fatalf("AbortRepack(9) = %v, want ErrUnknownPage", err)
	}
	if got := atlas.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPageAndSpriteQuotas(t *testing.T) {
	atlas := impl.NewAtlasPagePacking(impl.Config{
		MaxPages:   2,
		MaxSprites: 4,
		PageWidth:  64,
		PageHeight: 64,
		MaxScan:    16,
	})
	insertSprite(t, atlas, "icon-a", 48, 48)
	insertSprite(t, atlas, "icon-b", 48, 48)
	if _, err := atlas.Insert("icon-c", 48, 48); !errors.Is(err, impl.ErrPageLimit) {
		t.Fatalf("Insert past the page cap = %v, want ErrPageLimit", err)
	}
	if got := atlas.PageCount(); got != 2 {
		t.Fatalf("PageCount() = %d, want 2", got)
	}
	if got := atlas.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	small := impl.NewAtlasPagePacking(impl.Config{
		MaxPages:   2,
		MaxSprites: 1,
		PageWidth:  64,
		PageHeight: 64,
		MaxScan:    16,
	})
	insertSprite(t, small, "icon-a", 16, 16)
	if _, err := small.Insert("icon-b", 16, 16); !errors.Is(err, impl.ErrSpriteLimit) {
		t.Fatalf("Insert past the sprite cap = %v, want ErrSpriteLimit", err)
	}
	if got := small.SpriteCount(); got != 1 {
		t.Fatalf("SpriteCount() = %d, want 1", got)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactScanBudget(t *testing.T) {
	atlas := newAtlas(t)
	insertSprite(t, atlas, "icon-a", 32, 32)
	insertSprite(t, atlas, "icon-b", 32, 32)
	insertSprite(t, atlas, "icon-c", 32, 32)
	removeSprite(t, atlas, "icon-b")
	report := compactPage(t, atlas, 1)
	if report.Before != 2 || report.After != 2 {
		t.Fatalf("Compact(1) = %+v, want two sprites repacked", report)
	}
	if report.Scanned > testAtlasConfig().MaxScan {
		t.Fatalf("Compact(1) scanned %d entries, want at most %d", report.Scanned, testAtlasConfig().MaxScan)
	}
	if got := atlas.SpriteCount(); got != 2 {
		t.Fatalf("SpriteCount() = %d, want 2", got)
	}
	wantStrings(t, "Sprites()", atlas.Sprites(), []string{"icon-a", "icon-c"})
	stats := atlas.Stats()
	if stats.Scanned < 1 || stats.Scanned > testAtlasConfig().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, testAtlasConfig().MaxScan)
	}
	if stats.Compacts != 1 {
		t.Fatalf("Stats().Compacts = %d, want 1", stats.Compacts)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newAtlas(t)
	insertSprite(t, source, "icon-a", 32, 32)
	insertSprite(t, source, "icon-b", 64, 64)
	removeSprite(t, source, "icon-a")
	compactPage(t, source, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewAtlasPagePacking(impl.Config{
		MaxPages:   8,
		MaxSprites: 16,
		PageWidth:  512,
		PageHeight: 512,
		MaxScan:    50,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testAtlasConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testAtlasConfig())
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.SpriteCount(); got != 1 {
		t.Fatalf("SpriteCount() after restore = %d, want 1", got)
	}
	wantStrings(t, "Sprites() after restore", fresh.Sprites(), []string{"icon-b"})
	if view, ok := fresh.Sprite("icon-b"); !ok || view.Page != 1 || view.W != 64 || view.H != 64 {
		t.Fatalf("Sprite(icon-b) after restore = %+v/%v, want the packed rectangle", view, ok)
	}
	if got := fresh.PageCount(); got != 1 {
		t.Fatalf("PageCount() after restore = %d, want 1", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	removeSprite(t, fresh, "icon-b")
	if got := fresh.SpriteCount(); got != 0 {
		t.Fatalf("SpriteCount() after one more removal = %d, want 0", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-atlas-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.SpriteCount(); got != 0 {
			t.Fatalf("SpriteCount() after rejected payload %d = %d, want it unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 5", got)
	}
}

func TestParallelInsertsOnDistinctSprites(t *testing.T) {
	atlas := impl.NewAtlasPagePacking(impl.Config{
		MaxPages:   4,
		MaxSprites: 6,
		PageWidth:  256,
		PageHeight: 256,
		MaxScan:    32,
	})
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			sprite := "icon-" + string(rune('0'+index))
			if _, err := atlas.Insert(sprite, 32, 32); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Insert: %v", err)
	}
	if got := atlas.SpriteCount(); got != 6 {
		t.Fatalf("SpriteCount() = %d, want 6", got)
	}
	if got := atlas.PageCount(); got != 1 {
		t.Fatalf("PageCount() = %d, want 1", got)
	}
	var removeWG sync.WaitGroup
	removeFailures := make(chan error, 3)
	for i := 0; i < 3; i++ {
		removeWG.Add(1)
		go func(index int) {
			defer removeWG.Done()
			sprite := "icon-" + string(rune('0'+index))
			if _, err := atlas.Remove(sprite); err != nil {
				removeFailures <- err
			}
		}(i)
	}
	removeWG.Wait()
	close(removeFailures)
	for err := range removeFailures {
		t.Fatalf("Remove: %v", err)
	}
	if got := atlas.SpriteCount(); got != 3 {
		t.Fatalf("SpriteCount() = %d, want 3", got)
	}
	if got := atlas.Stats().Inserts; got != 6 {
		t.Fatalf("Stats().Inserts = %d, want 6", got)
	}
	if err := atlas.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

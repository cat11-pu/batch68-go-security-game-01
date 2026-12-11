package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-game-skin-palette-batch"
)

func skinLimits() impl.SkinLimits {
	return impl.SkinLimits{
		MaxCharacters:        8,
		MaxPages:             4,
		MaxBonesPerCharacter: 64,
		MaxPageSlots:         128,
		MaxComparePerBind:    768,
	}
}

func openTestCharacter(t *testing.T, l *impl.SkinPaletteLedger, id string, bones int) impl.CharacterView {
	t.Helper()
	view, err := l.OpenCharacter(id, bones)
	if err != nil {
		t.Fatalf("OpenCharacter(%q,%d): %v", id, bones, err)
	}
	return view
}

func openTestPage(t *testing.T, l *impl.SkinPaletteLedger, page, capacity int) impl.PageView {
	t.Helper()
	view, err := l.OpenPalettePage(page, capacity, 1)
	if err != nil {
		t.Fatalf("OpenPalettePage(%d,%d): %v", page, capacity, err)
	}
	return view
}

func acquireTestBlock(t *testing.T, l *impl.SkinPaletteLedger, id string, page, offset int, epoch uint64) impl.BoneBlockView {
	t.Helper()
	block, err := l.AcquireBlock(id, page, offset, epoch)
	if err != nil {
		t.Fatalf("AcquireBlock(%q,%d,%d,%d): %v", id, page, offset, epoch, err)
	}
	return block
}

func TestApplyLimitsAdoptsPaletteBounds(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	want := impl.SkinLimits{
		MaxCharacters:        12,
		MaxPages:             6,
		MaxBonesPerCharacter: 128,
		MaxPageSlots:         256,
		MaxComparePerBind:    512,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	bad := want
	bad.MaxPageSlots = 0
	if err := l.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with a zero slot cap = %v, want ErrInvalidArgument", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous bounds %+v", got, want)
	}
	if stats := l.Stats(); stats.Characters != 0 || stats.Pages != 0 || stats.Opened != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	base := skinLimits()
	l := impl.NewSkinPaletteLedger(base)
	cases := []struct {
		name   string
		limits impl.SkinLimits
	}{
		{"zero characters", impl.SkinLimits{MaxCharacters: 0, MaxPages: 4, MaxBonesPerCharacter: 64, MaxPageSlots: 128, MaxComparePerBind: 768}},
		{"negative pages", impl.SkinLimits{MaxCharacters: 8, MaxPages: -1, MaxBonesPerCharacter: 64, MaxPageSlots: 128, MaxComparePerBind: 768}},
		{"zero bones", impl.SkinLimits{MaxCharacters: 8, MaxPages: 4, MaxBonesPerCharacter: 0, MaxPageSlots: 128, MaxComparePerBind: 768}},
		{"zero slots", impl.SkinLimits{MaxCharacters: 8, MaxPages: 4, MaxBonesPerCharacter: 64, MaxPageSlots: 0, MaxComparePerBind: 768}},
		{"zero compare", impl.SkinLimits{MaxCharacters: 8, MaxPages: 4, MaxBonesPerCharacter: 64, MaxPageSlots: 128, MaxComparePerBind: 0}},
	}
	for _, tc := range cases {
		if err := l.ApplyLimits(tc.limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyLimits(%s) = %v, want ErrInvalidArgument", tc.name, err)
		}
	}
	if got := l.Limits(); got != base {
		t.Fatalf("Limits() = %+v, want the original bounds %+v", got, base)
	}
	if stats := l.Stats(); stats.Rejected != int64(len(cases)) {
		t.Fatalf("Stats() = %+v, want %d rejections", stats, len(cases))
	}
}

func TestOpenCharacterReportsSkeleton(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	view := openTestCharacter(t, l, "hero", 48)
	want := impl.CharacterView{
		CharacterID: "hero",
		Bones:       48,
		Page:        -1,
		Offset:      -1,
		Epoch:       1,
		Bound:       false,
	}
	if view != want {
		t.Fatalf("OpenCharacter = %+v, want %+v", view, want)
	}
	stored, ok := l.CharacterInfo("hero")
	if !ok || stored != want {
		t.Fatalf("CharacterInfo = %+v/%v, want the opened character", stored, ok)
	}
	list := l.ListCharacters()
	if len(list) != 1 || list[0] != want {
		t.Fatalf("ListCharacters() = %+v, want the opened character", list)
	}
	bones, ok := l.CharacterBones("hero")
	if !ok || bones != 48 {
		t.Fatalf("CharacterBones = %d/%v, want 48/true", bones, ok)
	}
	if stats := l.Stats(); stats.Characters != 1 || stats.Opened != 1 || stats.Pages != 0 {
		t.Fatalf("Stats() = %+v, want one opened character", stats)
	}
}

func TestOpenCharacterRejectsInvalidSkeleton(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	cases := []struct {
		id    string
		bones int
		want  error
	}{
		{"", 48, impl.ErrInvalidArgument},
		{"hero", 0, impl.ErrInvalidArgument},
		{"hero", -3, impl.ErrInvalidArgument},
		{"hero", 65, impl.ErrBoneLimit},
	}
	for _, tc := range cases {
		if _, err := l.OpenCharacter(tc.id, tc.bones); !errors.Is(err, tc.want) {
			t.Fatalf("OpenCharacter(%q,%d) = %v, want %v", tc.id, tc.bones, err, tc.want)
		}
	}
	if stats := l.Stats(); stats.Characters != 0 || stats.Rejected != int64(len(cases)) {
		t.Fatalf("Stats() = %+v, want no characters and %d rejections", stats, len(cases))
	}
	openTestCharacter(t, l, "hero", 48)
	if _, err := l.OpenCharacter("hero", 32); !errors.Is(err, impl.ErrCharacterExists) {
		t.Fatalf("duplicate OpenCharacter = %v, want ErrCharacterExists", err)
	}
}

func TestAcquireBlockReportsBoneRange(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	page := openTestPage(t, l, 0, 64)
	if page != (impl.PageView{Page: 0, Capacity: 64, Generation: 1}) {
		t.Fatalf("OpenPalettePage = %+v, want an empty 64 slot page at generation one", page)
	}
	openTestCharacter(t, l, "hero", 8)
	block := acquireTestBlock(t, l, "hero", 0, 16, 1)
	if block.CharacterID != "hero" || block.Page != 0 || block.Offset != 16 || block.Length != 8 {
		t.Fatalf("AcquireBlock = %+v, want hero at page 0 offset 16 with 8 bones", block)
	}
	if block.PageGeneration != 1 || block.Epoch != 1 {
		t.Fatalf("AcquireBlock = %+v, want page generation one at epoch one", block)
	}
	if block.Compared <= 0 || block.Compared > 768 {
		t.Fatalf("AcquireBlock compared %d leases, want 1..768", block.Compared)
	}
	view, ok := l.CharacterInfo("hero")
	if !ok || !view.Bound || view.Page != 0 || view.Offset != 16 || view.Bones != 8 {
		t.Fatalf("CharacterInfo = %+v/%v, want the bound hero at page 0 offset 16", view, ok)
	}
	stored, ok := l.PageInfo(0)
	if !ok || stored.Used != 24 || stored.Leases != 1 {
		t.Fatalf("PageInfo = %+v/%v, want 24 used slots and one lease", stored, ok)
	}
	if free, ok := l.PageFree(0); !ok || free != 40 {
		t.Fatalf("PageFree = %d/%v, want 40/true", free, ok)
	}
	if used := l.BonesUsed(); used != 8 {
		t.Fatalf("BonesUsed() = %d, want 8", used)
	}
	if stats := l.Stats(); stats.Acquires != 1 || stats.Compares != int64(block.Compared) {
		t.Fatalf("Stats() = %+v, want one acquire and %d compares", stats, block.Compared)
	}
}

func TestSetBoneCountResizesBeforeBinding(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	openTestPage(t, l, 0, 64)
	openTestCharacter(t, l, "hero", 48)
	view, err := l.SetBoneCount("hero", 64, 1)
	if err != nil {
		t.Fatalf("SetBoneCount: %v", err)
	}
	if view.Bones != 64 || view.Bound || view.Epoch != 1 {
		t.Fatalf("SetBoneCount = %+v, want 64 unbound bones at epoch one", view)
	}
	if bones, ok := l.CharacterBones("hero"); !ok || bones != 64 {
		t.Fatalf("CharacterBones = %d/%v, want 64/true", bones, ok)
	}
	acquireTestBlock(t, l, "hero", 0, 0, 1)
	if _, err := l.SetBoneCount("hero", 32, 1); !errors.Is(err, impl.ErrBlockLeased) {
		t.Fatalf("SetBoneCount on a bound character = %v, want ErrBlockLeased", err)
	}
	if _, err := l.AdvanceEpoch(2); err != nil {
		t.Fatalf("AdvanceEpoch: %v", err)
	}
	if _, err := l.SetBoneCount("hero", 32, 1); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("SetBoneCount under a stale epoch = %v, want ErrStaleEpoch", err)
	}
	if _, err := l.CloseCharacter("hero"); !errors.Is(err, impl.ErrBlockLeased) {
		t.Fatalf("CloseCharacter on a bound character = %v, want ErrBlockLeased", err)
	}
	if _, err := l.SetBoneCount("ghost", 32, 2); !errors.Is(err, impl.ErrCharacterMissing) {
		t.Fatalf("SetBoneCount on an unknown character = %v, want ErrCharacterMissing", err)
	}
}

func TestRebindBlockMovesLease(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	openTestPage(t, l, 0, 64)
	openTestPage(t, l, 1, 64)
	openTestCharacter(t, l, "hero", 8)
	acquireTestBlock(t, l, "hero", 0, 16, 1)

	block, err := l.RebindBlock("hero", 1, 1)
	if err != nil {
		t.Fatalf("RebindBlock: %v", err)
	}
	if block.Page != 1 || block.Offset != 0 || block.Length != 8 || block.PageGeneration != 1 {
		t.Fatalf("RebindBlock = %+v, want page 1 offset 0 with 8 bones", block)
	}
	if block.Compared <= 0 || block.Compared > 768 {
		t.Fatalf("RebindBlock compared %d leases, want 1..768", block.Compared)
	}
	stored, ok := l.BlockOf("hero")
	if !ok || stored.Page != 1 || stored.Offset != 0 {
		t.Fatalf("BlockOf = %+v/%v, want the lease on page 1", stored, ok)
	}
	oldPage, ok := l.PageInfo(0)
	if !ok || oldPage.Used != 0 || oldPage.Leases != 0 {
		t.Fatalf("PageInfo(0) = %+v/%v, want the old page emptied", oldPage, ok)
	}
	newPage, ok := l.PageInfo(1)
	if !ok || newPage.Used != 8 || newPage.Leases != 1 {
		t.Fatalf("PageInfo(1) = %+v/%v, want the lease moved in", newPage, ok)
	}
	if _, err := l.RebindBlock("hero", 1, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RebindBlock onto the same page = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.RebindBlock("hero", 9, 1); !errors.Is(err, impl.ErrPageMissing) {
		t.Fatalf("RebindBlock onto an unknown page = %v, want ErrPageMissing", err)
	}
}

func TestCompactPageRemapsEveryLease(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	openTestPage(t, l, 0, 64)
	openTestCharacter(t, l, "a", 8)
	openTestCharacter(t, l, "b", 4)
	openTestCharacter(t, l, "c", 6)
	acquireTestBlock(t, l, "a", 0, 30, 1)
	acquireTestBlock(t, l, "b", 0, 4, 1)
	acquireTestBlock(t, l, "c", 0, 16, 1)

	view, err := l.CompactPage(0, 1)
	if err != nil {
		t.Fatalf("CompactPage: %v", err)
	}
	if view.Used != 18 || view.Leases != 3 {
		t.Fatalf("CompactPage = %+v, want 18 used slots over three leases", view)
	}
	blocks, err := l.BlocksOnPage(0)
	if err != nil || len(blocks) != 3 {
		t.Fatalf("BlocksOnPage = %+v/%v, want three leases", blocks, err)
	}
	wantOffsets := []int{0, 8, 12}
	wantIDs := []string{"a", "b", "c"}
	for i := range blocks {
		if blocks[i].CharacterID != wantIDs[i] || blocks[i].Offset != wantOffsets[i] {
			t.Fatalf("BlocksOnPage[%d] = %+v, want %s at offset %d", i, blocks[i], wantIDs[i], wantOffsets[i])
		}
	}
	for i, id := range wantIDs {
		block, ok := l.BlockOf(id)
		if !ok || block.Offset != wantOffsets[i] {
			t.Fatalf("BlockOf(%q) = %+v/%v, want offset %d", id, block, ok, wantOffsets[i])
		}
		info, ok := l.CharacterInfo(id)
		if !ok || info.Offset != wantOffsets[i] {
			t.Fatalf("CharacterInfo(%q) = %+v/%v, want offset %d", id, info, ok, wantOffsets[i])
		}
	}
	if _, err := l.CompactPage(9, 1); !errors.Is(err, impl.ErrPageMissing) {
		t.Fatalf("CompactPage on an unknown page = %v, want ErrPageMissing", err)
	}
	if stats := l.Stats(); stats.Compacts != 1 {
		t.Fatalf("Stats() = %+v, want one compaction", stats)
	}
}

func TestAcquireRejectsStaleEpochCapacityAndOverlap(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	openTestPage(t, l, 0, 32)
	openTestCharacter(t, l, "a", 8)
	openTestCharacter(t, l, "b", 8)
	openTestCharacter(t, l, "c", 16)
	openTestCharacter(t, l, "d", 24)
	acquireTestBlock(t, l, "a", 0, 8, 1)

	if _, err := l.AcquireBlock("b", 0, 12, 1); !errors.Is(err, impl.ErrBlockOverlap) {
		t.Fatalf("overlapping acquire = %v, want ErrBlockOverlap", err)
	}
	if _, err := l.AcquireBlock("d", 0, 12, 1); !errors.Is(err, impl.ErrPageCapacity) {
		t.Fatalf("acquire that both overlaps and overflows = %v, want ErrPageCapacity first", err)
	}
	if _, err := l.AcquireBlock("c", 0, 24, 1); !errors.Is(err, impl.ErrPageCapacity) {
		t.Fatalf("acquire past the page end = %v, want ErrPageCapacity", err)
	}
	if _, err := l.AdvanceEpoch(2); err != nil {
		t.Fatalf("AdvanceEpoch: %v", err)
	}
	if _, err := l.AcquireBlock("b", 0, 0, 1); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("acquire under a stale epoch = %v, want ErrStaleEpoch", err)
	}
	if _, err := l.AcquireBlock("ghost", 0, 0, 1); !errors.Is(err, impl.ErrCharacterMissing) {
		t.Fatalf("acquire for an unknown character = %v, want ErrCharacterMissing", err)
	}
	block, err := l.AcquireBlock("b", 0, 0, 2)
	if err != nil {
		t.Fatalf("AcquireBlock at the current epoch: %v", err)
	}
	if block.Epoch != 2 || block.PageGeneration != 1 || block.Offset != 0 {
		t.Fatalf("AcquireBlock = %+v, want epoch two on page generation one at offset zero", block)
	}
	info, ok := l.CharacterInfo("b")
	if !ok || !info.Bound || info.Offset != 0 {
		t.Fatalf("CharacterInfo = %+v/%v, want b bound at offset zero", info, ok)
	}
}

func TestReleaseBlockRejectsUnknownAndUnleased(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	openTestPage(t, l, 0, 32)
	openTestCharacter(t, l, "a", 8)
	if _, err := l.ReleaseBlock("a", 1); !errors.Is(err, impl.ErrBlockMissing) {
		t.Fatalf("release of an unleased character = %v, want ErrBlockMissing", err)
	}
	if _, err := l.ReleaseBlock("ghost", 1); !errors.Is(err, impl.ErrCharacterMissing) {
		t.Fatalf("release for an unknown character = %v, want ErrCharacterMissing", err)
	}
	if _, err := l.ReleaseBlock("a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("release at epoch zero = %v, want ErrInvalidArgument", err)
	}
	acquireTestBlock(t, l, "a", 0, 0, 1)
	if _, err := l.AdvanceEpoch(2); err != nil {
		t.Fatalf("AdvanceEpoch: %v", err)
	}
	if _, err := l.ReleaseBlock("a", 1); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("release under a stale epoch = %v, want ErrStaleEpoch", err)
	}
	view, err := l.ReleaseBlock("a", 2)
	if err != nil {
		t.Fatalf("ReleaseBlock: %v", err)
	}
	if view.Bound || view.Page != -1 || view.Offset != -1 {
		t.Fatalf("ReleaseBlock = %+v, want an unbound character", view)
	}
	if _, ok := l.BlockOf("a"); ok {
		t.Fatal("BlockOf still reports the released lease")
	}
	page, ok := l.PageInfo(0)
	if !ok || page.Used != 0 || page.Leases != 0 {
		t.Fatalf("PageInfo = %+v/%v, want the page emptied", page, ok)
	}
	if stats := l.Stats(); stats.Releases != 1 {
		t.Fatalf("Stats() = %+v, want one release", stats)
	}
}

func TestRetirePageInvalidatesLeases(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	openTestPage(t, l, 0, 64)
	openTestCharacter(t, l, "a", 8)
	openTestCharacter(t, l, "b", 8)
	acquireTestBlock(t, l, "a", 0, 0, 1)
	acquireTestBlock(t, l, "b", 0, 8, 1)

	view, err := l.RetirePage(0, 1)
	if err != nil {
		t.Fatalf("RetirePage: %v", err)
	}
	if !view.Retired || view.Used != 0 || view.Leases != 0 || view.Generation != 2 {
		t.Fatalf("RetirePage = %+v, want a retired page at generation two", view)
	}
	for _, id := range []string{"a", "b"} {
		info, ok := l.CharacterInfo(id)
		if !ok || info.Bound || info.Page != -1 || info.Offset != -1 {
			t.Fatalf("CharacterInfo(%q) = %+v/%v, want the lease dropped", id, info, ok)
		}
		if _, ok := l.BlockOf(id); ok {
			t.Fatalf("BlockOf(%q) reports a lease on a retired page", id)
		}
	}
	if free, ok := l.PageFree(0); !ok || free != 64 {
		t.Fatalf("PageFree = %d/%v, want 64/true", free, ok)
	}
	if generation, ok := l.PageGeneration(0); !ok || generation != 2 {
		t.Fatalf("PageGeneration = %d/%v, want 2/true", generation, ok)
	}
	if used := l.PagesUsed(); used != 0 {
		t.Fatalf("PagesUsed() = %d, want 0", used)
	}
	if _, err := l.AcquireBlock("a", 0, 0, 1); !errors.Is(err, impl.ErrPageRetired) {
		t.Fatalf("acquire on a retired page = %v, want ErrPageRetired", err)
	}
	if _, err := l.OpenPalettePage(0, 64, 1); !errors.Is(err, impl.ErrPageRetired) {
		t.Fatalf("reopening a retired page = %v, want ErrPageRetired", err)
	}
	if _, err := l.RetirePage(0, 1); !errors.Is(err, impl.ErrPageRetired) {
		t.Fatalf("retiring a retired page = %v, want ErrPageRetired", err)
	}
	if stats := l.Stats(); stats.Retires != 1 {
		t.Fatalf("Stats() = %+v, want one retirement", stats)
	}
}

func TestCharacterPageAndBoneCaps(t *testing.T) {
	limits := impl.SkinLimits{
		MaxCharacters:        2,
		MaxPages:             2,
		MaxBonesPerCharacter: 16,
		MaxPageSlots:         32,
		MaxComparePerBind:    64,
	}
	l := impl.NewSkinPaletteLedger(limits)
	openTestPage(t, l, 0, 32)
	if _, err := l.OpenPalettePage(0, 32, 1); !errors.Is(err, impl.ErrPageExists) {
		t.Fatalf("duplicate page = %v, want ErrPageExists", err)
	}
	if _, err := l.OpenPalettePage(1, 33, 1); !errors.Is(err, impl.ErrPageCapacity) {
		t.Fatalf("page capacity over the slot cap = %v, want ErrPageCapacity", err)
	}
	if _, err := l.OpenPalettePage(2, 32, 1); !errors.Is(err, impl.ErrPageCap) {
		t.Fatalf("page id over the page cap = %v, want ErrPageCap", err)
	}
	openTestPage(t, l, 1, 32)

	openTestCharacter(t, l, "a", 16)
	openTestCharacter(t, l, "b", 8)
	if _, err := l.OpenCharacter("c", 8); !errors.Is(err, impl.ErrCharacterCap) {
		t.Fatalf("character over the cap = %v, want ErrCharacterCap", err)
	}
	if _, err := l.SetBoneCount("a", 17, 1); !errors.Is(err, impl.ErrBoneLimit) {
		t.Fatalf("bone count over the limit = %v, want ErrBoneLimit", err)
	}
	if _, err := l.AcquireBlock("a", 0, 20, 1); !errors.Is(err, impl.ErrPageCapacity) {
		t.Fatalf("acquire past the page end = %v, want ErrPageCapacity", err)
	}
	acquireTestBlock(t, l, "a", 0, 0, 1)
	acquireTestBlock(t, l, "b", 0, 16, 1)
	if stats := l.Stats(); stats.Characters != 2 || stats.Acquires != 2 {
		t.Fatalf("Stats() = %+v, want two characters and two acquires", stats)
	}
}

func TestWidePaletteBindMeetsBudget(t *testing.T) {
	const pageCount = 60
	const bonesPerChar = 8
	for _, total := range []int{60000, 120000} {
		perPageChars := total / pageCount
		pageSlots := perPageChars * bonesPerChar
		limits := impl.SkinLimits{
			MaxCharacters:        total,
			MaxPages:             pageCount,
			MaxBonesPerCharacter: bonesPerChar,
			MaxPageSlots:         pageSlots,
			MaxComparePerBind:    768,
		}
		l := impl.NewSkinPaletteLedger(limits)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)

		for page := 0; page < pageCount; page++ {
			openTestPage(t, l, page, pageSlots)
		}
		ids := make([]string, total)
		for i := 0; i < total; i++ {
			ids[i] = fmt.Sprintf("char-%06d", i)
			openTestCharacter(t, l, ids[i], bonesPerChar)
		}

		durations := make([]time.Duration, 0, total)
		for i := 0; i < total; i++ {
			page := i / perPageChars
			offset := (i % perPageChars) * bonesPerChar
			start := time.Now()
			block, err := l.AcquireBlock(ids[i], page, offset, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d characters: AcquireBlock(%q): %v", total, ids[i], err)
			}
			if block.Compared <= 0 || block.Compared > 768 {
				t.Fatalf("%d characters: AcquireBlock compared %d leases, want 1..768", total, block.Compared)
			}
			durations = append(durations, elapsed)
		}

		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d characters use %d bytes, want at most 96 MiB", total, used)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 1500*time.Microsecond {
			t.Fatalf("%d characters p99 bind = %v, want at most 1.5ms", total, p99)
		}
		if stats := l.Stats(); stats.Characters != total || stats.Acquires != int64(total) || stats.Pages != pageCount {
			t.Fatalf("%d characters: Stats() = %+v, want every character and page counted", total, stats)
		}
		if used := l.BonesUsed(); used != total*bonesPerChar {
			t.Fatalf("%d characters: BonesUsed() = %d, want %d", total, used, total*bonesPerChar)
		}
	}
}

func TestExportLedgerRoundTrip(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	openTestPage(t, l, 0, 64)
	openTestPage(t, l, 1, 64)
	openTestCharacter(t, l, "hero", 8)
	openTestCharacter(t, l, "villager", 4)
	acquireTestBlock(t, l, "hero", 0, 0, 1)
	acquireTestBlock(t, l, "villager", 0, 8, 1)
	if _, err := l.AdvanceEpoch(2); err != nil {
		t.Fatalf("AdvanceEpoch: %v", err)
	}
	if _, err := l.RetirePage(1, 2); err != nil {
		t.Fatalf("RetirePage: %v", err)
	}
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty payload")
	}

	target := impl.NewSkinPaletteLedger(impl.SkinLimits{MaxCharacters: 1, MaxPages: 1, MaxBonesPerCharacter: 1, MaxPageSlots: 1, MaxComparePerBind: 1})
	if err := target.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	if got := target.Limits(); got != skinLimits() {
		t.Fatalf("Limits after load = %+v, want %+v", got, skinLimits())
	}
	if epoch := target.CurrentEpoch(); epoch != 2 {
		t.Fatalf("CurrentEpoch() = %d, want 2", epoch)
	}
	hero, ok := target.CharacterInfo("hero")
	if !ok || !hero.Bound || hero.Bones != 8 || hero.Page != 0 || hero.Offset != 0 {
		t.Fatalf("CharacterInfo(hero) = %+v/%v, want the restored lease", hero, ok)
	}
	block, ok := target.BlockOf("hero")
	if !ok || block.Page != 0 || block.Length != 8 || block.Epoch != 1 {
		t.Fatalf("BlockOf(hero) = %+v/%v, want the epoch one lease", block, ok)
	}
	page, ok := target.PageInfo(1)
	if !ok || !page.Retired || page.Generation != 2 {
		t.Fatalf("PageInfo(1) = %+v/%v, want the retired page at generation two", page, ok)
	}
	view, err := target.ReleaseBlock("hero", 2)
	if err != nil {
		t.Fatalf("ReleaseBlock after load: %v", err)
	}
	if view.Bound {
		t.Fatalf("ReleaseBlock after load = %+v, want an unbound character", view)
	}
	if stats := target.Stats(); stats.Characters != 2 || stats.Acquires != 2 || stats.Retires != 1 {
		t.Fatalf("Stats() after load = %+v, want two characters, two acquires and one retirement", stats)
	}
}

func TestLoadLedgerRejectsBadPayloadAtomically(t *testing.T) {
	l := impl.NewSkinPaletteLedger(skinLimits())
	openTestCharacter(t, l, "keep", 32)
	baseline := l.Limits()
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-palette-ledger"),
		[]byte("{"),
		[]byte(`{"characters":[],"pages":[]}`),
	}
	for i, payload := range payloads {
		if err := l.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if got := l.Limits(); got != baseline {
			t.Fatalf("Limits after rejected payload %d = %+v, want the previous bounds", i, got)
		}
		info, ok := l.CharacterInfo("keep")
		if !ok || info.Bones != 32 {
			t.Fatalf("CharacterInfo after rejected payload %d = %+v/%v, want the untouched character", i, info, ok)
		}
	}
}

func TestConcurrentDistinctCharactersKeepDistinctSlots(t *testing.T) {
	limits := impl.SkinLimits{
		MaxCharacters:        16,
		MaxPages:             2,
		MaxBonesPerCharacter: 8,
		MaxPageSlots:         128,
		MaxComparePerBind:    256,
	}
	l := impl.NewSkinPaletteLedger(limits)
	openTestPage(t, l, 0, 128)
	const writers = 8
	ids := make([]string, writers)
	for i := 0; i < writers; i++ {
		ids[i] = fmt.Sprintf("char-%d", i)
		openTestCharacter(t, l, ids[i], 8)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.AcquireBlock(ids[n], 0, n*8, 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: AcquireBlock: %v", i, err)
		}
	}
	blocks, err := l.BlocksOnPage(0)
	if err != nil || len(blocks) != writers {
		t.Fatalf("BlocksOnPage = %+v/%v, want %d leases", blocks, err, writers)
	}
	seen := make(map[int]bool, len(blocks))
	for _, block := range blocks {
		if seen[block.Offset] {
			t.Fatalf("duplicate offset %d in %+v", block.Offset, blocks)
		}
		seen[block.Offset] = true
	}
	page, ok := l.PageInfo(0)
	if !ok || page.Used != writers*8 || page.Leases != writers {
		t.Fatalf("PageInfo = %+v/%v, want %d slots over %d leases", page, ok, writers*8, writers)
	}
	if stats := l.Stats(); stats.Acquires != writers {
		t.Fatalf("Stats() = %+v, want %d acquires", stats, writers)
	}
}

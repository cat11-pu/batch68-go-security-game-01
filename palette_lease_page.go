package task

// AcquireBlock leases a bone block for one character at an explicit offset on a
// palette page. The block length is the character's current bone count.
func (l *SkinPaletteLedger) AcquireBlock(id string, page, offset int, epoch uint64) (BoneBlockView, error) {
	return BoneBlockView{}, errNotImplemented
}

// ReleaseBlock gives the bone block of one character back to its palette page.
func (l *SkinPaletteLedger) ReleaseBlock(id string, epoch uint64) (CharacterView, error) {
	return CharacterView{}, errNotImplemented
}

// RebindBlock moves the bone block of one character to another palette page,
// allocating the first free run that fits.
func (l *SkinPaletteLedger) RebindBlock(id string, page int, epoch uint64) (BoneBlockView, error) {
	return BoneBlockView{}, errNotImplemented
}

// BlockOf returns the bone block held by one character.
func (l *SkinPaletteLedger) BlockOf(id string) (BoneBlockView, bool) {
	return BoneBlockView{}, false
}

// BlocksOnPage returns every lease of one palette page in offset order.
func (l *SkinPaletteLedger) BlocksOnPage(page int) ([]BoneBlockView, error) {
	return nil, errNotImplemented
}

// OpenPalettePage opens one palette page with the given slot capacity at the
// current epoch.
func (l *SkinPaletteLedger) OpenPalettePage(page, capacity int, epoch uint64) (PageView, error) {
	return PageView{}, errNotImplemented
}

// CompactPage repacks the leases of one page into the lowest free offsets and
// rewrites every affected character binding.
func (l *SkinPaletteLedger) CompactPage(page int, epoch uint64) (PageView, error) {
	return PageView{}, errNotImplemented
}

// RetirePage retires one palette page, releases every lease on it and advances
// its page generation.
func (l *SkinPaletteLedger) RetirePage(page int, epoch uint64) (PageView, error) {
	return PageView{}, errNotImplemented
}

// PageInfo returns the public view of one palette page.
func (l *SkinPaletteLedger) PageInfo(page int) (PageView, bool) {
	return PageView{}, false
}

// ListPages returns every palette page in page order.
func (l *SkinPaletteLedger) ListPages() []PageView {
	return nil
}

// PageFree reports how many slots of one palette page are unleased.
func (l *SkinPaletteLedger) PageFree(page int) (int, bool) {
	return 0, false
}

// PageGeneration reports the generation of one palette page.
func (l *SkinPaletteLedger) PageGeneration(page int) (uint64, bool) {
	return 0, false
}

// PagesUsed reports how many palette pages are still active.
func (l *SkinPaletteLedger) PagesUsed() int {
	return 0
}

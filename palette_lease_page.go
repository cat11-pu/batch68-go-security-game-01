package task

import "sort"

// AcquireBlock leases a bone block for one character at an explicit offset on a
// palette page. The block length is the character's current bone count.
func (l *SkinPaletteLedger) AcquireBlock(id string, page, offset int, epoch uint64) (BoneBlockView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateEpochToken(epoch); err != nil {
		return BoneBlockView{}, l.rejectLocked(err)
	}
	character, exists := l.characters[id]
	if !exists {
		return BoneBlockView{}, l.rejectLocked(ErrCharacterMissing)
	}
	if err := l.requireCurrentEpochLocked(epoch); err != nil {
		return BoneBlockView{}, l.rejectLocked(err)
	}
	if character.lease != nil {
		return BoneBlockView{}, l.rejectLocked(ErrBlockLeased)
	}
	palettePage, exists := l.pages[page]
	if !exists {
		return BoneBlockView{}, l.rejectLocked(ErrPageMissing)
	}
	if palettePage.view.Retired {
		return BoneBlockView{}, l.rejectLocked(ErrPageRetired)
	}

	length := character.view.Bones
	if offset < 0 {
		return BoneBlockView{}, l.rejectLocked(ErrInvalidArgument)
	}
	if length <= 0 || offset > palettePage.view.Capacity-length {
		return BoneBlockView{}, l.rejectLocked(ErrPageCapacity)
	}

	overlapping, compared := palettePage.findOverlap(offset, length)
	if overlapping != nil {
		return BoneBlockView{}, l.rejectLocked(ErrBlockOverlap)
	}

	lease := &leaseRecord{
		characterID:    id,
		page:           page,
		offset:         offset,
		length:         length,
		pageGeneration: palettePage.view.Generation,
		epoch:          epoch,
		compared:       boundedComparisonCount(compared),
	}
	palettePage.leases[id] = lease
	palettePage.insertOrdered(lease)
	palettePage.markOccupied(offset, length)
	if usedEnd := offset + length; usedEnd > palettePage.view.Used {
		palettePage.view.Used = usedEnd
	}
	palettePage.view.Leases++

	character.lease = lease
	character.view.Bound = true
	character.view.Page = page
	character.view.Offset = offset
	character.view.Epoch = epoch

	l.stats.Acquires++
	l.stats.Compares += int64(lease.compared)
	return l.leaseViewLocked(lease), nil
}

// ReleaseBlock gives the bone block of one character back to its palette page.
func (l *SkinPaletteLedger) ReleaseBlock(id string, epoch uint64) (CharacterView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateEpochToken(epoch); err != nil {
		return CharacterView{}, l.rejectLocked(err)
	}
	character, exists := l.characters[id]
	if !exists {
		return CharacterView{}, l.rejectLocked(ErrCharacterMissing)
	}
	if err := l.requireCurrentEpochLocked(epoch); err != nil {
		return CharacterView{}, l.rejectLocked(err)
	}
	if character.lease == nil {
		return CharacterView{}, l.rejectLocked(ErrBlockMissing)
	}

	lease := character.lease
	palettePage, exists := l.pages[lease.page]
	if !exists {
		return CharacterView{}, l.rejectLocked(ErrPageMissing)
	}

	palettePage.removeLeaseLocked(lease)
	character.lease = nil
	character.view.Bound = false
	character.view.Page = -1
	character.view.Offset = -1
	character.view.Epoch = epoch

	l.stats.Releases++
	return l.characterViewLocked(character), nil
}

// RebindBlock moves the bone block of one character to another palette page,
// allocating the first free run that fits.
func (l *SkinPaletteLedger) RebindBlock(id string, page int, epoch uint64) (BoneBlockView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateEpochToken(epoch); err != nil {
		return BoneBlockView{}, l.rejectLocked(err)
	}
	character, exists := l.characters[id]
	if !exists {
		return BoneBlockView{}, l.rejectLocked(ErrCharacterMissing)
	}
	if err := l.requireCurrentEpochLocked(epoch); err != nil {
		return BoneBlockView{}, l.rejectLocked(err)
	}
	if character.lease == nil {
		return BoneBlockView{}, l.rejectLocked(ErrBlockMissing)
	}
	targetPage, exists := l.pages[page]
	if !exists {
		return BoneBlockView{}, l.rejectLocked(ErrPageMissing)
	}
	if targetPage.view.Retired {
		return BoneBlockView{}, l.rejectLocked(ErrPageRetired)
	}
	if character.lease.page == page {
		return BoneBlockView{}, l.rejectLocked(ErrInvalidArgument)
	}

	length := character.view.Bones
	offset, found := targetPage.firstFreeRun(length)
	if !found {
		return BoneBlockView{}, l.rejectLocked(ErrPageCapacity)
	}
	overlapping, compared := targetPage.findOverlap(offset, length)
	if overlapping != nil {
		return BoneBlockView{}, l.rejectLocked(ErrBlockOverlap)
	}

	oldLease := character.lease
	oldPage := l.pages[oldLease.page]
	oldPage.removeLeaseLocked(oldLease)

	lease := &leaseRecord{
		characterID:    id,
		page:           page,
		offset:         offset,
		length:         length,
		pageGeneration: targetPage.view.Generation,
		epoch:          epoch,
		compared:       boundedComparisonCount(compared),
	}
	targetPage.leases[id] = lease
	targetPage.insertOrdered(lease)
	targetPage.markOccupied(offset, length)
	if usedEnd := offset + length; usedEnd > targetPage.view.Used {
		targetPage.view.Used = usedEnd
	}
	targetPage.view.Leases++

	character.lease = lease
	character.view.Bound = true
	character.view.Page = page
	character.view.Offset = offset
	character.view.Epoch = epoch

	l.stats.Rebinds++
	l.stats.Compares += int64(lease.compared)
	return l.leaseViewLocked(lease), nil
}

func (p *palettePage) removeLeaseLocked(lease *leaseRecord) {
	delete(p.leases, lease.characterID)
	p.removeOrdered(lease)
	p.clearOccupied(lease.offset, lease.length)
	used := 0
	for _, remaining := range p.ordered {
		if end := remaining.offset + remaining.length; end > used {
			used = end
		}
	}
	p.view.Used = used
	p.view.Leases--
}

// BlockOf returns the bone block held by one character.
func (l *SkinPaletteLedger) BlockOf(id string) (BoneBlockView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	character, exists := l.characters[id]
	if !exists || character.lease == nil {
		return BoneBlockView{}, false
	}
	return l.leaseViewLocked(character.lease), true
}

// BlocksOnPage returns every lease of one palette page in offset order.
func (l *SkinPaletteLedger) BlocksOnPage(page int) ([]BoneBlockView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	palettePage, exists := l.pages[page]
	if !exists {
		return nil, ErrPageMissing
	}

	blocks := make([]BoneBlockView, 0, len(palettePage.ordered))
	for _, lease := range palettePage.ordered {
		blocks = append(blocks, l.leaseViewLocked(lease))
	}
	return blocks, nil
}

// OpenPalettePage opens one palette page with the given slot capacity at the
// current epoch.
func (l *SkinPaletteLedger) OpenPalettePage(page, capacity int, epoch uint64) (PageView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateEpochToken(epoch); err != nil {
		return PageView{}, l.rejectLocked(err)
	}
	if err := l.requireCurrentEpochLocked(epoch); err != nil {
		return PageView{}, l.rejectLocked(err)
	}
	if page < 0 || page >= l.limits.MaxPages {
		return PageView{}, l.rejectLocked(ErrPageCap)
	}
	if capacity <= 0 || capacity > l.limits.MaxPageSlots {
		return PageView{}, l.rejectLocked(ErrPageCapacity)
	}
	if existing, exists := l.pages[page]; exists {
		if existing.view.Retired {
			return PageView{}, l.rejectLocked(ErrPageRetired)
		}
		return PageView{}, l.rejectLocked(ErrPageExists)
	}

	palettePage := newPalettePage(PageView{
		Page:       page,
		Capacity:   capacity,
		Used:       0,
		Leases:     0,
		Generation: 1,
		Retired:    false,
	})
	l.pages[page] = palettePage
	return palettePage.view, nil
}

// CompactPage repacks the leases of one page into the lowest free offsets and
// rewrites every affected character binding.
func (l *SkinPaletteLedger) CompactPage(page int, epoch uint64) (PageView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateEpochToken(epoch); err != nil {
		return PageView{}, l.rejectLocked(err)
	}
	if err := l.requireCurrentEpochLocked(epoch); err != nil {
		return PageView{}, l.rejectLocked(err)
	}
	palettePage, exists := l.pages[page]
	if !exists {
		return PageView{}, l.rejectLocked(ErrPageMissing)
	}
	if palettePage.view.Retired {
		return PageView{}, l.rejectLocked(ErrPageRetired)
	}

	leases := make([]*leaseRecord, 0, len(palettePage.leases))
	for _, lease := range palettePage.leases {
		leases = append(leases, lease)
	}
	sort.Slice(leases, func(i, j int) bool {
		return leases[i].characterID < leases[j].characterID
	})

	totalUsed := 0
	for _, lease := range leases {
		if lease.length <= 0 || totalUsed+lease.length > palettePage.view.Capacity {
			return PageView{}, l.rejectLocked(ErrPageCapacity)
		}
		totalUsed += lease.length
	}

	offset := 0
	for _, lease := range leases {
		lease.offset = offset
		offset += lease.length
		if character, exists := l.characters[lease.characterID]; exists && character.lease == lease {
			character.view.Page = page
			character.view.Offset = lease.offset
		}
	}

	palettePage.ordered = append(palettePage.ordered[:0], leases...)
	palettePage.rebuildOccupied()
	palettePage.view.Used = totalUsed
	palettePage.view.Leases = len(leases)

	l.stats.Compacts++
	return palettePage.view, nil
}

// RetirePage retires one palette page, releases every lease on it and advances
// its page generation.
func (l *SkinPaletteLedger) RetirePage(page int, epoch uint64) (PageView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateEpochToken(epoch); err != nil {
		return PageView{}, l.rejectLocked(err)
	}
	if err := l.requireCurrentEpochLocked(epoch); err != nil {
		return PageView{}, l.rejectLocked(err)
	}
	palettePage, exists := l.pages[page]
	if !exists {
		return PageView{}, l.rejectLocked(ErrPageMissing)
	}
	if palettePage.view.Retired {
		return PageView{}, l.rejectLocked(ErrPageRetired)
	}

	for _, lease := range palettePage.ordered {
		character, exists := l.characters[lease.characterID]
		if !exists || character.lease != lease {
			continue
		}
		character.lease = nil
		character.view.Bound = false
		character.view.Page = -1
		character.view.Offset = -1
		character.view.Epoch = epoch
	}

	palettePage.leases = make(map[string]*leaseRecord)
	palettePage.ordered = make([]*leaseRecord, 0)
	palettePage.occupied = make([]uint64, (palettePage.view.Capacity+63)/64)
	palettePage.view.Used = 0
	palettePage.view.Leases = 0
	palettePage.view.Retired = true
	palettePage.view.Generation++

	l.stats.Retires++
	return palettePage.view, nil
}

// PageInfo returns the public view of one palette page.
func (l *SkinPaletteLedger) PageInfo(page int) (PageView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	palettePage, exists := l.pages[page]
	if !exists {
		return PageView{}, false
	}
	return palettePage.view, true
}

// ListPages returns every palette page in page order.
func (l *SkinPaletteLedger) ListPages() []PageView {
	l.mu.Lock()
	defer l.mu.Unlock()

	ids := sortedPageIDs(l.pages)
	pages := make([]PageView, 0, len(ids))
	for _, id := range ids {
		pages = append(pages, l.pages[id].view)
	}
	return pages
}

// PageFree reports how many slots of one palette page are unleased.
func (l *SkinPaletteLedger) PageFree(page int) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	palettePage, exists := l.pages[page]
	if !exists {
		return 0, false
	}
	return palettePage.view.Capacity - palettePage.view.Used, true
}

// PageGeneration reports the generation of one palette page.
func (l *SkinPaletteLedger) PageGeneration(page int) (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	palettePage, exists := l.pages[page]
	if !exists {
		return 0, false
	}
	return palettePage.view.Generation, true
}

// PagesUsed reports how many palette pages are still active.
func (l *SkinPaletteLedger) PagesUsed() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	used := 0
	for _, palettePage := range l.pages {
		if !palettePage.view.Retired {
			used++
		}
	}
	return used
}

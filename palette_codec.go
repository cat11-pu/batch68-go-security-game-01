package task

import (
	"encoding/json"
	"fmt"
)

const paletteLedgerVersion = 1

type paletteLedgerSnapshot struct {
	Version    int             `json:"version"`
	Limits     SkinLimits      `json:"limits"`
	Epoch      uint64          `json:"epoch"`
	Stats      PaletteStats    `json:"stats"`
	Pages      []PageView      `json:"pages"`
	Characters []CharacterView `json:"characters"`
	Leases     []BoneBlockView `json:"leases"`
}

// ExportLedger exports the pages, character bindings, epoch and counters as an
// opaque byte string. The encoding is not part of the API contract.
func (l *SkinPaletteLedger) ExportLedger() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	snapshot := paletteLedgerSnapshot{
		Version: paletteLedgerVersion,
		Limits:  l.limits,
		Epoch:   l.epoch,
		Stats:   l.stats,
	}
	snapshot.Stats.Characters = len(l.characters)
	snapshot.Stats.Pages = len(l.pages)

	for _, pageID := range sortedPageIDs(l.pages) {
		snapshot.Pages = append(snapshot.Pages, l.pages[pageID].view)
	}

	characterIDs := make([]string, 0, len(l.characters))
	for id := range l.characters {
		characterIDs = append(characterIDs, id)
	}
	sortStrings(characterIDs)

	for _, id := range characterIDs {
		character := l.characters[id]
		snapshot.Characters = append(snapshot.Characters, l.characterViewLocked(character))
		if character.lease != nil {
			lease := l.leaseViewLocked(character.lease)
			lease.Compared = 0
			snapshot.Leases = append(snapshot.Leases, lease)
		}
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadLedger, err)
	}
	return data, nil
}

// LoadLedger replaces the whole ledger with an opaque export after validating
// the complete payload. A malformed payload leaves the ledger untouched.
func (l *SkinPaletteLedger) LoadLedger(data []byte) error {
	candidate, err := decodePaletteLedger(data)
	if err != nil {
		l.mu.Lock()
		l.stats.Rejected++
		l.mu.Unlock()
		return err
	}

	l.mu.Lock()
	l.limits = candidate.limits
	l.epoch = candidate.epoch
	l.characters = candidate.characters
	l.pages = candidate.pages
	l.stats = candidate.stats
	l.mu.Unlock()
	return nil
}

func decodePaletteLedger(data []byte) (*SkinPaletteLedger, error) {
	var snapshot paletteLedgerSnapshot
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty payload", ErrBadLedger)
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadLedger, err)
	}
	if snapshot.Version != paletteLedgerVersion {
		return nil, fmt.Errorf("%w: unsupported version", ErrBadLedger)
	}
	if !validSkinLimits(snapshot.Limits) {
		return nil, fmt.Errorf("%w: invalid limits", ErrBadLedger)
	}
	if snapshot.Epoch == 0 {
		return nil, fmt.Errorf("%w: invalid epoch", ErrBadLedger)
	}
	if !validStats(snapshot.Stats) {
		return nil, fmt.Errorf("%w: invalid counters", ErrBadLedger)
	}
	if len(snapshot.Pages) > snapshot.Limits.MaxPages || len(snapshot.Characters) > snapshot.Limits.MaxCharacters {
		return nil, fmt.Errorf("%w: capacity limit exceeded", ErrBadLedger)
	}

	pages := make(map[int]*palettePage, len(snapshot.Pages))
	retiredPages := 0
	for _, pageView := range snapshot.Pages {
		if pageView.Page < 0 || pageView.Page >= snapshot.Limits.MaxPages {
			return nil, fmt.Errorf("%w: page id outside limits", ErrBadLedger)
		}
		if pageView.Capacity <= 0 || pageView.Capacity > snapshot.Limits.MaxPageSlots {
			return nil, fmt.Errorf("%w: invalid page capacity", ErrBadLedger)
		}
		if pageView.Generation == 0 {
			return nil, fmt.Errorf("%w: invalid page generation", ErrBadLedger)
		}
		if _, exists := pages[pageView.Page]; exists {
			return nil, fmt.Errorf("%w: duplicate page", ErrBadLedger)
		}
		pages[pageView.Page] = newPalettePage(pageView)
		if pageView.Retired {
			retiredPages++
		}
	}

	characters := make(map[string]*characterEntry, len(snapshot.Characters))
	for _, characterView := range snapshot.Characters {
		if characterView.CharacterID == "" {
			return nil, fmt.Errorf("%w: empty character id", ErrBadLedger)
		}
		if characterView.Bones <= 0 || characterView.Bones > snapshot.Limits.MaxBonesPerCharacter {
			return nil, fmt.Errorf("%w: invalid bone count", ErrBadLedger)
		}
		if characterView.Epoch == 0 || characterView.Epoch > snapshot.Epoch {
			return nil, fmt.Errorf("%w: invalid character epoch", ErrBadLedger)
		}
		if _, exists := characters[characterView.CharacterID]; exists {
			return nil, fmt.Errorf("%w: duplicate character", ErrBadLedger)
		}
		characters[characterView.CharacterID] = &characterEntry{view: characterView}
	}

	for _, blockView := range snapshot.Leases {
		character, exists := characters[blockView.CharacterID]
		if !exists {
			return nil, fmt.Errorf("%w: lease references missing character", ErrBadLedger)
		}
		if character.lease != nil {
			return nil, fmt.Errorf("%w: duplicate character lease", ErrBadLedger)
		}
		page, exists := pages[blockView.Page]
		if !exists {
			return nil, fmt.Errorf("%w: lease references missing page", ErrBadLedger)
		}
		if blockView.Length != character.view.Bones {
			return nil, fmt.Errorf("%w: lease length does not match skeleton", ErrBadLedger)
		}
		if blockView.Offset < 0 || blockView.Length <= 0 || blockView.Offset > page.view.Capacity-blockView.Length {
			return nil, fmt.Errorf("%w: lease outside page capacity", ErrBadLedger)
		}
		if blockView.PageGeneration != page.view.Generation {
			return nil, fmt.Errorf("%w: lease page generation mismatch", ErrBadLedger)
		}
		if blockView.Epoch == 0 || blockView.Epoch > snapshot.Epoch {
			return nil, fmt.Errorf("%w: invalid lease epoch", ErrBadLedger)
		}
		if page.view.Retired {
			return nil, fmt.Errorf("%w: lease on retired page", ErrBadLedger)
		}
		if overlapping, _ := page.findOverlap(blockView.Offset, blockView.Length); overlapping != nil {
			return nil, fmt.Errorf("%w: overlapping leases", ErrBadLedger)
		}

		lease := &leaseRecord{
			characterID:    blockView.CharacterID,
			page:           blockView.Page,
			offset:         blockView.Offset,
			length:         blockView.Length,
			pageGeneration: blockView.PageGeneration,
			epoch:          blockView.Epoch,
			compared:       0,
		}
		page.leases[lease.characterID] = lease
		page.insertOrdered(lease)
		character.lease = lease
	}

	for pageID, page := range pages {
		sortLeasesByOffset(page.ordered)
		page.rebuildOccupied()

		used := 0
		for _, lease := range page.ordered {
			if end := lease.offset + lease.length; end > used {
				used = end
			}
		}
		if page.view.Used != used || page.view.Leases != len(page.ordered) {
			return nil, fmt.Errorf("%w: page occupancy mismatch on page %d", ErrBadLedger, pageID)
		}
		if page.view.Retired && len(page.ordered) != 0 {
			return nil, fmt.Errorf("%w: retired page has leases", ErrBadLedger)
		}
	}

	for id, character := range characters {
		view := character.view
		if character.lease == nil {
			if view.Bound || view.Page != -1 || view.Offset != -1 {
				return nil, fmt.Errorf("%w: unbound character has binding coordinates", ErrBadLedger)
			}
			continue
		}
		lease := character.lease
		if !view.Bound || view.Page != lease.page || view.Offset != lease.offset || view.Epoch != lease.epoch {
			return nil, fmt.Errorf("%w: character binding mismatch for %q", ErrBadLedger, id)
		}
	}

	if snapshot.Stats.Retires != int64(retiredPages) {
		return nil, fmt.Errorf("%w: retirement counters do not match retired pages", ErrBadLedger)
	}

	return &SkinPaletteLedger{
		limits:     snapshot.Limits,
		epoch:      snapshot.Epoch,
		characters: characters,
		pages:      pages,
		stats:      snapshot.Stats,
	}, nil
}

func validStats(stats PaletteStats) bool {
	return stats.Opened >= 0 &&
		stats.Closed >= 0 &&
		stats.Acquires >= 0 &&
		stats.Releases >= 0 &&
		stats.Rebinds >= 0 &&
		stats.Compacts >= 0 &&
		stats.Retires >= 0 &&
		stats.Rejected >= 0 &&
		stats.Compares >= 0
}

func sortLeasesByOffset(leases []*leaseRecord) {
	for i := 1; i < len(leases); i++ {
		for j := i; j > 0 && leases[j-1].offset > leases[j].offset; j-- {
			leases[j-1], leases[j] = leases[j], leases[j-1]
		}
	}
}

package task

import (
	"sort"
	"strings"
)

// PublishListing publishes one watchlist version and makes it current for its
// list. Clearing cases decided against older revisions return to pending.
func (l *ScreeningLedger) PublishListing(list string, version int, entries []SanctionEntry) (PublicationView, error) {
	if strings.TrimSpace(list) == "" || version <= 0 {
		return PublicationView{}, ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if len(entries) > l.limits.MaxEntries {
		return PublicationView{}, ErrEntryCap
	}

	copied := make([]SanctionEntry, len(entries))
	byID := make(map[string]struct{}, len(entries))
	byName := make(map[string][]int, len(entries))
	for i, entry := range entries {
		if strings.TrimSpace(entry.EntryID) == "" || strings.TrimSpace(entry.Name) == "" ||
			strings.TrimSpace(entry.Program) == "" || strings.TrimSpace(entry.Country) == "" {
			return PublicationView{}, ErrInvalidArgument
		}
		if _, exists := byID[entry.EntryID]; exists {
			return PublicationView{}, ErrEntryExists
		}
		byID[entry.EntryID] = struct{}{}
		byName[entry.Name] = append(byName[entry.Name], i)
		copied[i] = entry
	}

	if latest, ok := l.latest[list]; ok {
		if latest.view.State == ListingRetired {
			return PublicationView{}, ErrListingRetired
		}
		if version <= latest.view.Version {
			return PublicationView{}, ErrStalePublication
		}
	}
	if len(l.publications) >= l.limits.MaxPublications {
		return PublicationView{}, ErrPublicationCap
	}

	if previous, ok := l.current[list]; ok {
		previous.view.State = ListingSuperseded
		previous.byID = nil
		previous.byName = nil
	}

	view := PublicationView{
		List:    list,
		Version: version,
		State:   ListingCurrent,
		Entries: len(copied),
	}
	pub := &publicationEntry{
		view:    view,
		entries: copied,
		byID:    byID,
		byName:  byName,
	}
	l.publications[publicationKey{list: list, version: version}] = pub
	l.latest[list] = pub
	l.current[list] = pub
	l.revision++

	reopened := l.reopenClearedLocked(l.revision)
	pub.view.Reopened = reopened
	l.stats.Reopened += reopened
	l.stats.Publications = len(l.publications)
	l.refreshEntryStatsLocked()
	return pub.view, nil
}

// Publication returns the current publication of one watchlist.
func (l *ScreeningLedger) Publication(list string) (PublicationView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	pub, ok := l.latest[list]
	if !ok {
		return PublicationView{}, false
	}
	return pub.view, true
}

// Publications lists the current publication of every watchlist in ascending
// order.
func (l *ScreeningLedger) Publications() []PublicationView {
	l.mu.Lock()
	defer l.mu.Unlock()
	lists := make([]string, 0, len(l.current))
	for list := range l.current {
		lists = append(lists, list)
	}
	sort.Strings(lists)
	out := make([]PublicationView, 0, len(lists))
	for _, list := range lists {
		out = append(out, l.current[list].view)
	}
	return out
}

// Version reports the current version of one watchlist.
func (l *ScreeningLedger) Version(list string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	pub, ok := l.latest[list]
	if !ok {
		return 0, ErrListingUnknown
	}
	return pub.view.Version, nil
}

// EntriesOf lists the entries of one current watchlist publication.
func (l *ScreeningLedger) EntriesOf(list string) ([]SanctionEntry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	pub, ok := l.current[list]
	if !ok {
		if _, known := l.latest[list]; known {
			return nil, ErrListingRetired
		}
		return nil, ErrListingUnknown
	}
	return copySanctionEntries(pub.entries), nil
}

// Entry returns one sanctions entry from the current watchlist publications.
func (l *ScreeningLedger) Entry(entryID string) (SanctionEntry, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lists := make([]string, 0, len(l.current))
	for list := range l.current {
		lists = append(lists, list)
	}
	sort.Strings(lists)
	for _, list := range lists {
		pub := l.current[list]
		if _, ok := pub.byID[entryID]; !ok {
			continue
		}
		for _, entry := range pub.entries {
			if entry.EntryID == entryID {
				return entry, true
			}
		}
	}
	return SanctionEntry{}, false
}

// RetireListing retires one watchlist so it no longer participates in
// screenings.
func (l *ScreeningLedger) RetireListing(list string) (PublicationView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	pub, ok := l.latest[list]
	if !ok {
		return PublicationView{}, ErrListingUnknown
	}
	if pub.view.State == ListingRetired {
		return PublicationView{}, ErrListingRetired
	}
	pub.view.State = ListingRetired
	pub.byID = nil
	pub.byName = nil
	delete(l.current, list)
	l.refreshEntryStatsLocked()
	return pub.view, nil
}

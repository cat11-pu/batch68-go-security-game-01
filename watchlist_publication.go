package task

// PublishListing publishes one watchlist version and makes it current for its
// list. Clearing cases decided against older revisions return to pending.
func (l *ScreeningLedger) PublishListing(list string, version int, entries []SanctionEntry) (PublicationView, error) {
	return PublicationView{}, errNotImplemented
}

// Publication returns the current publication of one watchlist.
func (l *ScreeningLedger) Publication(list string) (PublicationView, bool) {
	return PublicationView{}, false
}

// Publications lists the current publication of every watchlist in ascending
// order.
func (l *ScreeningLedger) Publications() []PublicationView {
	return nil
}

// Version reports the current version of one watchlist.
func (l *ScreeningLedger) Version(list string) (int, error) {
	return 0, errNotImplemented
}

// EntriesOf lists the entries of one current watchlist publication.
func (l *ScreeningLedger) EntriesOf(list string) ([]SanctionEntry, error) {
	return nil, errNotImplemented
}

// Entry returns one sanctions entry from the current watchlist publications.
func (l *ScreeningLedger) Entry(entryID string) (SanctionEntry, bool) {
	return SanctionEntry{}, false
}

// RetireListing retires one watchlist so it no longer participates in
// screenings.
func (l *ScreeningLedger) RetireListing(list string) (PublicationView, error) {
	return PublicationView{}, errNotImplemented
}

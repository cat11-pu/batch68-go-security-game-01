package task

import "encoding/json"

// AdmitPage makes one page resident for a reader without a lease. Resident
// pages are charged against the shared page budget.
func (l *WindowResidencyLedger) AdmitPage(readerID string, pageNo int64) (PageView, error) {
	return PageView{}, errNotImplemented
}

// ReleasePage drops one resident page. A pinned page cannot be released.
func (l *WindowResidencyLedger) ReleasePage(readerID string, pageNo int64) (PageView, error) {
	return PageView{}, errNotImplemented
}

// PinPage pins one resident page so that a trim keeps it resident.
func (l *WindowResidencyLedger) PinPage(readerID string, pageNo int64) (PageView, error) {
	return PageView{}, errNotImplemented
}

// UnpinPage removes one pin from a resident page.
func (l *WindowResidencyLedger) UnpinPage(readerID string, pageNo int64) (PageView, error) {
	return PageView{}, errNotImplemented
}

// PageOf returns one tracked page of a reader.
func (l *WindowResidencyLedger) PageOf(readerID string, pageNo int64) (PageView, bool) {
	return PageView{}, false
}

// PagesOf lists the resident pages of one reader in page order.
func (l *WindowResidencyLedger) PagesOf(readerID string) []PageView {
	return nil
}

// ResidentCount reports how many pages are resident across all readers.
func (l *WindowResidencyLedger) ResidentCount() int {
	return 0
}

// ResidentBytes reports the bytes held by resident pages.
func (l *WindowResidencyLedger) ResidentBytes() int64 {
	return 0
}

// Stats reports the counters of the ledger.
func (l *WindowResidencyLedger) Stats() ResidencyStats {
	return ResidencyStats{}
}

// ExportLedger seals readers, leases, pages and counters into an opaque
// payload.
func (l *WindowResidencyLedger) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole ledger with a payload after validating it. A
// malformed payload leaves the ledger untouched.
func (l *WindowResidencyLedger) LoadLedger(data []byte) error {
	return errNotImplemented
}

// ledgerSnapshot is the internal form sealed inside the opaque payload. It
// carries the reader epochs, lease states, pinned pages and counters so a
// restored ledger resumes at the same accounting point.
type ledgerSnapshot struct {
	Limits    ResidencyLimits
	Seq       uint64
	NextLease uint64
	Readers   []ReaderView
	Leases    []LeaseView
	Pages     []PageView
	Stats     ResidencyStats
}

// marshalLedgerSnapshot encodes the payload that ExportLedger seals.
func marshalLedgerSnapshot(snap ledgerSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

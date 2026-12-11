package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the screening ledger.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrAccountUnknown   = errors.New("account not enrolled")
	ErrAccountExists    = errors.New("account already enrolled")
	ErrAccountCap       = errors.New("account capacity exhausted")
	ErrListingUnknown   = errors.New("watchlist not published")
	ErrListingRetired   = errors.New("watchlist retired")
	ErrPublicationCap   = errors.New("publication capacity exhausted")
	ErrStalePublication = errors.New("publication version is stale")
	ErrEntryExists      = errors.New("sanctions entry already listed")
	ErrEntryCap         = errors.New("sanctions entry capacity exhausted")
	ErrNoPublication    = errors.New("no current watchlist publication")
	ErrCandidateCap     = errors.New("candidate budget exhausted")
	ErrOpenCaseCap      = errors.New("open case capacity exhausted")
	ErrCaseUnknown      = errors.New("screening case not found")
	ErrCaseDecided      = errors.New("screening case already decided")
	ErrCaseOpen         = errors.New("screening case is still pending")
	ErrInvalidVerdict   = errors.New("invalid adjudication verdict")
	ErrNoteRequired     = errors.New("adjudication note required")
	ErrBadLedger        = errors.New("malformed screening ledger")
)

// Publication, account, case and verdict states kept by the ledger.
const (
	ListingCurrent    = "current"
	ListingSuperseded = "superseded"
	ListingRetired    = "retired"

	AccountClear   = "clear"
	AccountReview  = "review"
	AccountBlocked = "blocked"

	CasePending = "pending"
	CaseCleared = "cleared"
	CaseBlocked = "blocked"

	VerdictClear = "clear"
	VerdictBlock = "block"
)

// Limits bounds one screening ledger. MaxCandidates is the number of matching
// sanctions entries one screening may consider.
type Limits struct {
	MaxPublications int
	MaxEntries      int
	MaxAccounts     int
	MaxOpenCases    int
	MaxCandidates   int
}

// SanctionEntry is one name on a watchlist publication.
type SanctionEntry struct {
	EntryID string
	Name    string
	Program string
	Country string
}

// PublicationView reports the observable state of one watchlist version.
type PublicationView struct {
	List     string
	Version  int
	State    string
	Entries  int
	Reopened int
}

// AccountView reports the observable state of one enrolled account.
type AccountView struct {
	ID        string
	Name      string
	Country   string
	State     string
	Cases     int
	OpenCases int
}

// Case is one screening case and its adjudication result.
type Case struct {
	ID          string
	Account     string
	List        string
	ListVersion int
	Basis       int
	Matches     int
	Candidates  int
	State       string
	Verdict     string
	Note        string
}

// LedgerStats counts the activity of one screening ledger.
type LedgerStats struct {
	Accounts      int
	Publications  int
	Entries       int
	Cases         int
	OpenCases     int
	Cleared       int
	Blocked       int
	Reopened      int
	Screenings    int
	Rejections    int
	CandidateCaps int
}

// publicationEntry is one retained watchlist version and its entry index.
type publicationEntry struct {
	view    PublicationView
	entries []SanctionEntry
	byID    map[string]struct{}
}

// accountEntry is one enrolled account and its case identifiers.
type accountEntry struct {
	view    AccountView
	caseIDs []string
}

// caseEntry is one screening case.
type caseEntry struct {
	view Case
}

// ScreeningLedger screens enrolled accounts against versioned watchlists and
// tracks adjudication cases.
type ScreeningLedger struct {
	limits       Limits
	mu           sync.Mutex
	seq          uint64
	revision     int
	publications map[string]*publicationEntry
	current      map[string]*publicationEntry
	accounts     map[string]*accountEntry
	cases        map[string]*caseEntry
	stats        LedgerStats
}

// NewScreeningLedger builds an empty ledger with the given limits.
func NewScreeningLedger(limits Limits) *ScreeningLedger {
	return &ScreeningLedger{
		limits:       limits,
		publications: make(map[string]*publicationEntry),
		current:      make(map[string]*publicationEntry),
		accounts:     make(map[string]*accountEntry),
		cases:        make(map[string]*caseEntry),
	}
}

// ApplyLimits replaces the limits of the ledger.
func (l *ScreeningLedger) ApplyLimits(limits Limits) error {
	return errNotImplemented
}

// Limits returns the limits the ledger was built with.
func (l *ScreeningLedger) Limits() Limits {
	return l.limits
}

// EnrollAccount registers one account with its screening identity.
func (l *ScreeningLedger) EnrollAccount(account, name, country string) (AccountView, error) {
	return AccountView{}, errNotImplemented
}

// Account returns the public view of one account.
func (l *ScreeningLedger) Account(account string) (AccountView, bool) {
	return AccountView{}, false
}

// Accounts lists every enrolled account in ascending order.
func (l *ScreeningLedger) Accounts() []AccountView {
	return nil
}

// MatchCount reports how many list matches one account accumulated.
func (l *ScreeningLedger) MatchCount(account string) (int, error) {
	return 0, errNotImplemented
}

// Revision reports the watchlist revision the ledger is working against.
func (l *ScreeningLedger) Revision() int {
	return l.revision
}

// Stats reports the counters of the ledger.
func (l *ScreeningLedger) Stats() LedgerStats {
	return l.stats
}

// ExportLedger exports watchlists, accounts, cases and counters as one opaque
// byte string.
func (l *ScreeningLedger) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger validates an exported ledger as a whole and atomically replaces
// the current state.
func (l *ScreeningLedger) LoadLedger(data []byte) error {
	return errNotImplemented
}

// screeningState is the serialized form written by ExportLedger.
type screeningState struct {
	Limits       Limits
	Seq          uint64
	Revision     int
	Publications []statePublication
	Accounts     []AccountView
	Cases        []Case
	Stats        LedgerStats
}

// statePublication is one retained watchlist version inside an export.
type statePublication struct {
	View    PublicationView
	Entries []SanctionEntry
}

// encodeScreeningState encodes a screening state record.
func encodeScreeningState(state screeningState) ([]byte, error) {
	return json.Marshal(state)
}

// validLimits reports whether the limits are usable.
func validLimits(limits Limits) bool {
	return limits.MaxPublications > 0 && limits.MaxEntries > 0 &&
		limits.MaxAccounts > 0 && limits.MaxOpenCases > 0 &&
		limits.MaxCandidates > 0
}

package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

type publicationKey struct {
	list    string
	version int
}

// publicationEntry is one retained watchlist version and its entry index.
type publicationEntry struct {
	view    PublicationView
	entries []SanctionEntry
	byID    map[string]struct{}
	byName  map[string][]int
}

// accountEntry is one enrolled account and its case identifiers.
type accountEntry struct {
	view    AccountView
	caseIDs []string
	pending int
	blocked int
}

// caseEntry is one screening case.
type caseEntry struct {
	view Case
}

// ScreeningLedger screens enrolled accounts against versioned watchlists and
// tracks adjudication cases.
type ScreeningLedger struct {
	limits Limits

	mu           sync.Mutex
	seq          uint64
	revision     int
	publications map[publicationKey]*publicationEntry
	latest       map[string]*publicationEntry
	current      map[string]*publicationEntry
	accounts     map[string]*accountEntry
	cases        map[string]*caseEntry
	stats        LedgerStats
}

// NewScreeningLedger builds an empty ledger with the given limits.
func NewScreeningLedger(limits Limits) *ScreeningLedger {
	return &ScreeningLedger{
		limits:       limits,
		publications: make(map[publicationKey]*publicationEntry),
		latest:       make(map[string]*publicationEntry),
		current:      make(map[string]*publicationEntry),
		accounts:     make(map[string]*accountEntry),
		cases:        make(map[string]*caseEntry),
	}
}

// ApplyLimits replaces the limits of the ledger.
func (l *ScreeningLedger) ApplyLimits(limits Limits) error {
	if !validLimits(limits) {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = limits
	return nil
}

// Limits returns the limits the ledger was built with.
func (l *ScreeningLedger) Limits() Limits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

// EnrollAccount registers one account with its screening identity.
func (l *ScreeningLedger) EnrollAccount(account, name, country string) (AccountView, error) {
	if strings.TrimSpace(account) == "" || strings.TrimSpace(name) == "" || strings.TrimSpace(country) == "" {
		return AccountView{}, ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if _, ok := l.accounts[account]; ok {
		return AccountView{}, ErrAccountExists
	}
	if len(l.accounts) >= l.limits.MaxAccounts {
		return AccountView{}, ErrAccountCap
	}

	entry := &accountEntry{
		view: AccountView{
			ID:      account,
			Name:    name,
			Country: country,
			State:   AccountClear,
		},
	}
	l.accounts[account] = entry
	l.stats.Accounts = len(l.accounts)
	return entry.view, nil
}

// Account returns the public view of one account.
func (l *ScreeningLedger) Account(account string) (AccountView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.accounts[account]
	if !ok {
		return AccountView{}, false
	}
	return entry.view, true
}

// Accounts lists every enrolled account in ascending order.
func (l *ScreeningLedger) Accounts() []AccountView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.accounts))
	for id := range l.accounts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]AccountView, 0, len(ids))
	for _, id := range ids {
		out = append(out, l.accounts[id].view)
	}
	return out
}

// MatchCount reports how many list matches one account accumulated.
func (l *ScreeningLedger) MatchCount(account string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.accounts[account]
	if !ok {
		return 0, ErrAccountUnknown
	}
	total := 0
	for _, id := range entry.caseIDs {
		if c, ok := l.cases[id]; ok {
			total += c.view.Matches
		}
	}
	return total, nil
}

// Revision reports the watchlist revision the ledger is working against.
func (l *ScreeningLedger) Revision() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// Stats reports the counters of the ledger.
func (l *ScreeningLedger) Stats() LedgerStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

// ExportLedger exports watchlists, accounts, cases and counters as one opaque
// byte string.
func (l *ScreeningLedger) ExportLedger() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	state := screeningState{
		Limits:   l.limits,
		Seq:      l.seq,
		Revision: l.revision,
		Stats:    l.stats,
	}

	pubs := make([]*publicationEntry, 0, len(l.publications))
	for _, pub := range l.publications {
		pubs = append(pubs, pub)
	}
	sort.Slice(pubs, func(i, j int) bool {
		if pubs[i].view.List != pubs[j].view.List {
			return pubs[i].view.List < pubs[j].view.List
		}
		return pubs[i].view.Version < pubs[j].view.Version
	})
	state.Publications = make([]statePublication, 0, len(pubs))
	for _, pub := range pubs {
		state.Publications = append(state.Publications, statePublication{
			View:    pub.view,
			Entries: copySanctionEntries(pub.entries),
		})
	}

	accountIDs := make([]string, 0, len(l.accounts))
	for id := range l.accounts {
		accountIDs = append(accountIDs, id)
	}
	sort.Strings(accountIDs)
	state.Accounts = make([]AccountView, 0, len(accountIDs))
	for _, id := range accountIDs {
		state.Accounts = append(state.Accounts, l.accounts[id].view)
	}

	caseIDs := make([]string, 0, len(l.cases))
	for id := range l.cases {
		caseIDs = append(caseIDs, id)
	}
	sort.Strings(caseIDs)
	state.Cases = make([]Case, 0, len(caseIDs))
	for _, id := range caseIDs {
		state.Cases = append(state.Cases, l.cases[id].view)
	}

	return encodeScreeningState(state)
}

// LoadLedger validates an exported ledger as a whole and atomically replaces
// the current state.
func (l *ScreeningLedger) LoadLedger(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedger
	}

	var state screeningState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadLedger
	}
	loaded, err := ledgerFromState(state)
	if err != nil {
		return ErrBadLedger
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = loaded.limits
	l.seq = loaded.seq
	l.revision = loaded.revision
	l.publications = loaded.publications
	l.latest = loaded.latest
	l.current = loaded.current
	l.accounts = loaded.accounts
	l.cases = loaded.cases
	l.stats = loaded.stats
	return nil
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

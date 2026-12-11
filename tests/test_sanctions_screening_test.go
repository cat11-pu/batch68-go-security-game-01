package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-security-sanctions-screening"
)

func testScreeningLimits() impl.Limits {
	return impl.Limits{
		MaxPublications: 8,
		MaxEntries:      8,
		MaxAccounts:     8,
		MaxOpenCases:    4,
		MaxCandidates:   4,
	}
}

func publishTestListing(t *testing.T, l *impl.ScreeningLedger, list string, version int, entries []impl.SanctionEntry) impl.PublicationView {
	t.Helper()
	view, err := l.PublishListing(list, version, entries)
	if err != nil {
		t.Fatalf("PublishListing(%q, %d) failed: %v", list, version, err)
	}
	return view
}

func enrollTestScreeningAccount(t *testing.T, l *impl.ScreeningLedger, account, name, country string) impl.AccountView {
	t.Helper()
	view, err := l.EnrollAccount(account, name, country)
	if err != nil {
		t.Fatalf("EnrollAccount(%q, %q, %q) failed: %v", account, name, country, err)
	}
	return view
}

func screenTestAccount(t *testing.T, l *impl.ScreeningLedger, account string) impl.Case {
	t.Helper()
	c, err := l.Screen(account)
	if err != nil {
		t.Fatalf("Screen(%q) failed: %v", account, err)
	}
	return c
}

func TestApplyLimitsAdoptsCaseBudget(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	want := impl.Limits{
		MaxPublications: 6,
		MaxEntries:      10,
		MaxAccounts:     5,
		MaxOpenCases:    3,
		MaxCandidates:   2,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	for i := 0; i < 3; i++ {
		enrollTestScreeningAccount(t, l, fmt.Sprintf("account-%02d", i), fmt.Sprintf("Person %02d", i), "US")
	}
	if stats := l.Stats(); stats.Accounts != 3 || stats.Cases != 0 {
		t.Fatalf("Stats() = %+v, want three accounts without cases", stats)
	}
}

func TestApplyLimitsRejectsDegenerateLimits(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	cases := []impl.Limits{
		{MaxPublications: 0, MaxEntries: 4, MaxAccounts: 4, MaxOpenCases: 2, MaxCandidates: 2},
		{MaxPublications: 4, MaxEntries: 0, MaxAccounts: 4, MaxOpenCases: 2, MaxCandidates: 2},
		{MaxPublications: 4, MaxEntries: 4, MaxAccounts: 0, MaxOpenCases: 2, MaxCandidates: 2},
		{MaxPublications: 4, MaxEntries: 4, MaxAccounts: 4, MaxOpenCases: 0, MaxCandidates: 2},
		{MaxPublications: 4, MaxEntries: 4, MaxAccounts: 4, MaxOpenCases: 2, MaxCandidates: 0},
	}
	for i, limits := range cases {
		if err := l.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := l.Limits(); got != testScreeningLimits() {
		t.Fatalf("Limits() = %+v, want the original limits %+v", got, testScreeningLimits())
	}
}

func TestEnrollAccountStartsClear(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	view, err := l.EnrollAccount("account-a", "Ivan Petrov", "RU")
	if err != nil {
		t.Fatalf("EnrollAccount failed: %v", err)
	}
	if view.ID != "account-a" || view.Name != "Ivan Petrov" || view.Country != "RU" {
		t.Fatalf("account view = %+v, want the enrolled identity", view)
	}
	if view.State != impl.AccountClear || view.Cases != 0 || view.OpenCases != 0 {
		t.Fatalf("account view = %+v, want a clear account without cases", view)
	}
	if _, err := l.EnrollAccount("account-a", "Ivan Petrov", "RU"); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate EnrollAccount error = %v, want ErrAccountExists", err)
	}
	if _, err := l.EnrollAccount("", "Ivan Petrov", "RU"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty account error = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.EnrollAccount("account-b", "", "RU"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty name error = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.EnrollAccount("account-b", "Li Wei", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty country error = %v, want ErrInvalidArgument", err)
	}
	accounts := l.Accounts()
	if len(accounts) != 1 || accounts[0].ID != "account-a" {
		t.Fatalf("Accounts() = %+v, want exactly account-a", accounts)
	}
	if _, ok := l.Account("account-b"); ok {
		t.Fatal("Account reports an account that was never enrolled")
	}
	if _, err := l.MatchCount("account-b"); !errors.Is(err, impl.ErrAccountUnknown) {
		t.Fatalf("MatchCount for an unknown account error = %v, want ErrAccountUnknown", err)
	}
}

func TestPublishListingOpensCurrentVersion(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	first := publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
		{EntryID: "E-2", Name: "Li Wei", Program: "OFAC-SDN", Country: "CN"},
	})
	if first.State != impl.ListingCurrent || first.Version != 1 || first.Entries != 2 || first.Reopened != 0 {
		t.Fatalf("publication = %+v, want the current version 1 with two entries", first)
	}
	publication, ok := l.Publication("ofac")
	if !ok || publication.Version != 1 || publication.State != impl.ListingCurrent {
		t.Fatalf("Publication(ofac) = %+v, want current version 1", publication)
	}
	entries, err := l.EntriesOf("ofac")
	if err != nil {
		t.Fatalf("EntriesOf failed: %v", err)
	}
	if len(entries) != 2 || entries[0].EntryID != "E-1" || entries[1].EntryID != "E-2" {
		t.Fatalf("EntriesOf(ofac) = %+v, want E-1 then E-2", entries)
	}
	entry, ok := l.Entry("E-2")
	if !ok || entry.Name != "Li Wei" || entry.Country != "CN" {
		t.Fatalf("Entry(E-2) = %+v, want the Li Wei listing", entry)
	}
	second := publishTestListing(t, l, "ofac", 2, []impl.SanctionEntry{
		{EntryID: "E-3", Name: "Maria Lopez", Program: "OFAC-SDN", Country: "MX"},
	})
	if second.Version != 2 || second.Entries != 1 {
		t.Fatalf("second publication = %+v, want version 2 with one entry", second)
	}
	if _, ok := l.Entry("E-1"); ok {
		t.Fatal("Entry still resolves an entry from the superseded publication")
	}
	if version, err := l.Version("ofac"); err != nil || version != 2 {
		t.Fatalf("Version(ofac) = %d, %v, want 2", version, err)
	}
	if stats := l.Stats(); stats.Publications != 2 || stats.Entries != 1 {
		t.Fatalf("Stats() = %+v, want two retained publications and one live entry", stats)
	}
	if publications := l.Publications(); len(publications) != 1 || publications[0].Version != 2 {
		t.Fatalf("Publications() = %+v, want only the current version", publications)
	}
}

func TestScreenMatchOpensPendingCase(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
	})
	enrollTestScreeningAccount(t, l, "account-a", "Ivan Petrov", "RU")
	c := screenTestAccount(t, l, "account-a")
	if c.ID == "" || c.Account != "account-a" {
		t.Fatalf("case = %+v, want a case bound to account-a", c)
	}
	if c.State != impl.CasePending || c.Matches != 1 || c.Candidates != 1 {
		t.Fatalf("case = %+v, want one pending match from one candidate", c)
	}
	if c.List != "ofac" || c.ListVersion != 1 || c.Basis != 1 {
		t.Fatalf("case = %+v, want the version 1 ofac basis", c)
	}
	account, ok := l.Account("account-a")
	if !ok {
		t.Fatal("Account(account-a) not found")
	}
	if account.State != impl.AccountReview || account.OpenCases != 1 || account.Cases != 1 {
		t.Fatalf("account = %+v, want one open case under review", account)
	}
	if l.OpenCases() != 1 || l.CaseCount() != 1 {
		t.Fatalf("OpenCases() = %d CaseCount() = %d, want 1 and 1", l.OpenCases(), l.CaseCount())
	}
	if matches, err := l.MatchCount("account-a"); err != nil || matches != 1 {
		t.Fatalf("MatchCount() = %d, %v, want 1", matches, err)
	}
	if stats := l.Stats(); stats.Screenings != 1 || stats.Cases != 1 {
		t.Fatalf("Stats() = %+v, want one screening and one case", stats)
	}
}

func TestAdjudicateBlockAndClearTransitions(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
	})
	enrollTestScreeningAccount(t, l, "account-a", "Ivan Petrov", "RU")
	blockedCase := screenTestAccount(t, l, "account-a")
	resolved, err := l.Adjudicate(blockedCase.ID, impl.VerdictBlock, "adverse media match")
	if err != nil {
		t.Fatalf("Adjudicate(block) failed: %v", err)
	}
	if resolved.State != impl.CaseBlocked || resolved.Verdict != impl.VerdictBlock || resolved.Note != "adverse media match" {
		t.Fatalf("blocked case = %+v, want the block verdict and note", resolved)
	}
	account, ok := l.Account("account-a")
	if !ok || account.State != impl.AccountBlocked || account.OpenCases != 0 {
		t.Fatalf("account = %+v, want it blocked without open cases", account)
	}
	if _, err := l.Adjudicate(blockedCase.ID, impl.VerdictClear, "second look"); !errors.Is(err, impl.ErrCaseDecided) {
		t.Fatalf("second Adjudicate error = %v, want ErrCaseDecided", err)
	}
	if _, err := l.ReopenCase(blockedCase.ID, "new evidence"); !errors.Is(err, impl.ErrCaseDecided) {
		t.Fatalf("ReopenCase on a blocked case error = %v, want ErrCaseDecided", err)
	}

	enrollTestScreeningAccount(t, l, "account-b", "Nobody Listed", "US")
	cleared := screenTestAccount(t, l, "account-b")
	if cleared.State != impl.CaseCleared || cleared.Matches != 0 || cleared.Verdict != "" {
		t.Fatalf("clear screening = %+v, want an auto-cleared case without matches", cleared)
	}
	if _, err := l.Adjudicate(cleared.ID, impl.VerdictClear, "no change"); !errors.Is(err, impl.ErrCaseDecided) {
		t.Fatalf("Adjudicate on an auto-cleared case error = %v, want ErrCaseDecided", err)
	}
	clearAccount, ok := l.Account("account-b")
	if !ok || clearAccount.State != impl.AccountClear {
		t.Fatalf("account = %+v, want it clear after an empty screening", clearAccount)
	}

	enrollTestScreeningAccount(t, l, "account-c", "Ivan Petrov", "RU")
	releasedCase := screenTestAccount(t, l, "account-c")
	released, err := l.Adjudicate(releasedCase.ID, impl.VerdictClear, "false positive")
	if err != nil {
		t.Fatalf("Adjudicate(clear) failed: %v", err)
	}
	if released.State != impl.CaseCleared || released.Verdict != impl.VerdictClear {
		t.Fatalf("cleared case = %+v, want the clear verdict", released)
	}
	releasedAccount, ok := l.Account("account-c")
	if !ok || releasedAccount.State != impl.AccountClear || releasedAccount.OpenCases != 0 {
		t.Fatalf("account = %+v, want it clear without open cases", releasedAccount)
	}
	reopened, err := l.ReopenCase(releasedCase.ID, "new document received")
	if err != nil {
		t.Fatalf("ReopenCase failed: %v", err)
	}
	if reopened.State != impl.CasePending || reopened.Verdict != "" {
		t.Fatalf("reopened case = %+v, want it pending without a verdict", reopened)
	}
	if account, ok := l.Account("account-c"); !ok || account.State != impl.AccountReview || account.OpenCases != 1 {
		t.Fatalf("account = %+v, want it back under review", account)
	}
	if _, err := l.ReopenCase(releasedCase.ID, "again"); !errors.Is(err, impl.ErrCaseOpen) {
		t.Fatalf("ReopenCase on a pending case error = %v, want ErrCaseOpen", err)
	}
}

func TestStalePublicationRejected(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
	})
	publishTestListing(t, l, "ofac", 2, []impl.SanctionEntry{
		{EntryID: "E-2", Name: "Li Wei", Program: "OFAC-SDN", Country: "CN"},
	})
	for _, version := range []int{1, 2} {
		if _, err := l.PublishListing("ofac", version, []impl.SanctionEntry{
			{EntryID: "E-9", Name: "Stale Entry", Program: "OFAC-SDN", Country: "IR"},
		}); !errors.Is(err, impl.ErrStalePublication) {
			t.Fatalf("PublishListing version %d error = %v, want ErrStalePublication", version, err)
		}
	}
	if version, err := l.Version("ofac"); err != nil || version != 2 {
		t.Fatalf("Version(ofac) = %d, %v, want 2", version, err)
	}
	entries, err := l.EntriesOf("ofac")
	if err != nil {
		t.Fatalf("EntriesOf failed: %v", err)
	}
	if len(entries) != 1 || entries[0].EntryID != "E-2" {
		t.Fatalf("EntriesOf(ofac) = %+v, want only E-2", entries)
	}
	if stats := l.Stats(); stats.Publications != 2 {
		t.Fatalf("Stats() = %+v, want two retained publications", stats)
	}
}

func TestDuplicateAndEmptyEntriesRejected(t *testing.T) {
	limits := testScreeningLimits()
	limits.MaxEntries = 3
	l := impl.NewScreeningLedger(limits)
	cases := []struct {
		name    string
		entries []impl.SanctionEntry
		want    error
	}{
		{
			name: "duplicate identifiers",
			entries: []impl.SanctionEntry{
				{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
				{EntryID: "E-1", Name: "Li Wei", Program: "OFAC-SDN", Country: "CN"},
			},
			want: impl.ErrEntryExists,
		},
		{
			name: "missing name",
			entries: []impl.SanctionEntry{
				{EntryID: "E-1", Program: "OFAC-SDN", Country: "RU"},
			},
			want: impl.ErrInvalidArgument,
		},
		{
			name: "missing program",
			entries: []impl.SanctionEntry{
				{EntryID: "E-1", Name: "Ivan Petrov", Country: "RU"},
			},
			want: impl.ErrInvalidArgument,
		},
		{
			name: "missing identifier",
			entries: []impl.SanctionEntry{
				{Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
			},
			want: impl.ErrInvalidArgument,
		},
		{
			name: "entry budget",
			entries: []impl.SanctionEntry{
				{EntryID: "E-1", Name: "A", Program: "OFAC-SDN", Country: "RU"},
				{EntryID: "E-2", Name: "B", Program: "OFAC-SDN", Country: "RU"},
				{EntryID: "E-3", Name: "C", Program: "OFAC-SDN", Country: "RU"},
				{EntryID: "E-4", Name: "D", Program: "OFAC-SDN", Country: "RU"},
			},
			want: impl.ErrEntryCap,
		},
	}
	for i, tc := range cases {
		if _, err := l.PublishListing("ofac", 1, tc.entries); !errors.Is(err, tc.want) {
			t.Fatalf("case %d (%s): PublishListing error = %v, want %v", i, tc.name, err, tc.want)
		}
	}
	if _, ok := l.Publication("ofac"); ok {
		t.Fatal("Publication exists after every rejected publication")
	}
	if l.Revision() != 0 {
		t.Fatalf("Revision() = %d, want 0", l.Revision())
	}
}

func TestRetiredListingStopsScreening(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
	})
	retired, err := l.RetireListing("ofac")
	if err != nil {
		t.Fatalf("RetireListing failed: %v", err)
	}
	if retired.State != impl.ListingRetired {
		t.Fatalf("publication state = %q, want %q", retired.State, impl.ListingRetired)
	}
	if _, err := l.RetireListing("ofac"); !errors.Is(err, impl.ErrListingRetired) {
		t.Fatalf("second RetireListing error = %v, want ErrListingRetired", err)
	}
	if _, err := l.PublishListing("ofac", 2, []impl.SanctionEntry{
		{EntryID: "E-2", Name: "Li Wei", Program: "OFAC-SDN", Country: "CN"},
	}); !errors.Is(err, impl.ErrListingRetired) {
		t.Fatalf("PublishListing on a retired watchlist error = %v, want ErrListingRetired", err)
	}
	if _, err := l.RetireListing("ghost"); !errors.Is(err, impl.ErrListingUnknown) {
		t.Fatalf("RetireListing for an unknown watchlist error = %v, want ErrListingUnknown", err)
	}
	if version, err := l.Version("ofac"); err != nil || version != 1 {
		t.Fatalf("Version(ofac) = %d, %v, want the retained version 1", version, err)
	}
	enrollTestScreeningAccount(t, l, "account-a", "Ivan Petrov", "RU")
	if _, err := l.Screen("account-a"); !errors.Is(err, impl.ErrNoPublication) {
		t.Fatalf("Screen with only a retired watchlist error = %v, want ErrNoPublication", err)
	}
}

func TestAdjudicationRejectsInvalidInput(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
	})
	enrollTestScreeningAccount(t, l, "account-a", "Ivan Petrov", "RU")
	c := screenTestAccount(t, l, "account-a")
	if _, err := l.Adjudicate(c.ID, "hold", "pending review"); !errors.Is(err, impl.ErrInvalidVerdict) {
		t.Fatalf("invalid verdict error = %v, want ErrInvalidVerdict", err)
	}
	if _, err := l.Adjudicate(c.ID, impl.VerdictClear, ""); !errors.Is(err, impl.ErrNoteRequired) {
		t.Fatalf("empty note error = %v, want ErrNoteRequired", err)
	}
	if _, err := l.Adjudicate("ghost", impl.VerdictClear, "note"); !errors.Is(err, impl.ErrCaseUnknown) {
		t.Fatalf("unknown case error = %v, want ErrCaseUnknown", err)
	}
	live, ok := l.Case(c.ID)
	if !ok || live.State != impl.CasePending || live.Verdict != "" {
		t.Fatalf("case = %+v, want it still pending after rejected adjudications", live)
	}
	if account, ok := l.Account("account-a"); !ok || account.State != impl.AccountReview || account.OpenCases != 1 {
		t.Fatalf("account = %+v, want it untouched under review", account)
	}
}

func TestCandidateCapRejectsBeforeOpeningCase(t *testing.T) {
	limits := testScreeningLimits()
	limits.MaxCandidates = 1
	l := impl.NewScreeningLedger(limits)
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
		{EntryID: "E-2", Name: "Ivan Petrov", Program: "EU-CONS", Country: "RU"},
	})
	enrollTestScreeningAccount(t, l, "account-a", "Ivan Petrov", "RU")
	if _, err := l.Screen("account-a"); !errors.Is(err, impl.ErrCandidateCap) {
		t.Fatalf("over-budget Screen error = %v, want ErrCandidateCap", err)
	}
	if l.CaseCount() != 0 || l.OpenCases() != 0 {
		t.Fatalf("CaseCount() = %d OpenCases() = %d, want no case after a candidate cap", l.CaseCount(), l.OpenCases())
	}
	if account, ok := l.Account("account-a"); !ok || account.OpenCases != 0 || account.State != impl.AccountClear {
		t.Fatalf("account = %+v, want it clear without cases", account)
	}
	if stats := l.Stats(); stats.CandidateCaps != 1 {
		t.Fatalf("Stats() = %+v, want one candidate cap rejection", stats)
	}
}

func TestOpenCaseCapReleasesOnClear(t *testing.T) {
	limits := testScreeningLimits()
	limits.MaxOpenCases = 1
	l := impl.NewScreeningLedger(limits)
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
	})
	enrollTestScreeningAccount(t, l, "account-a", "Ivan Petrov", "RU")
	first := screenTestAccount(t, l, "account-a")
	if _, err := l.Screen("account-a"); !errors.Is(err, impl.ErrOpenCaseCap) {
		t.Fatalf("second Screen error = %v, want ErrOpenCaseCap", err)
	}
	if _, err := l.Adjudicate(first.ID, impl.VerdictClear, "false positive"); err != nil {
		t.Fatalf("Adjudicate(clear) failed: %v", err)
	}
	if l.OpenCases() != 0 {
		t.Fatalf("OpenCases() = %d, want 0 after clearing", l.OpenCases())
	}
	second := screenTestAccount(t, l, "account-a")
	if second.State != impl.CasePending || l.CaseCount() != 2 {
		t.Fatalf("second case = %+v, want a second pending case", second)
	}
	if stats := l.Stats(); stats.Cases != 2 || stats.OpenCases != 1 {
		t.Fatalf("Stats() = %+v, want two cases with one open", stats)
	}
}

func TestRepublicationReopensClearedCases(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
	})
	enrollTestScreeningAccount(t, l, "account-a", "Ivan Petrov", "RU")
	c := screenTestAccount(t, l, "account-a")
	if _, err := l.Adjudicate(c.ID, impl.VerdictClear, "initial false positive"); err != nil {
		t.Fatalf("Adjudicate(clear) failed: %v", err)
	}
	second := publishTestListing(t, l, "ofac", 2, []impl.SanctionEntry{
		{EntryID: "E-2", Name: "Ivan Petrov", Program: "EU-CONS", Country: "RU"},
	})
	if second.Reopened != 1 {
		t.Fatalf("second publication reopened %d cases, want 1", second.Reopened)
	}
	reopened, ok := l.Case(c.ID)
	if !ok || reopened.State != impl.CasePending || reopened.Verdict != "" || reopened.Note != "" {
		t.Fatalf("reopened case = %+v, want it pending without a verdict", reopened)
	}
	if reopened.Basis != 1 {
		t.Fatalf("reopened case basis = %d, want the original revision 1", reopened.Basis)
	}
	if account, ok := l.Account("account-a"); !ok || account.State != impl.AccountReview || account.OpenCases != 1 {
		t.Fatalf("account = %+v, want it back under review after republication", account)
	}
	if l.OpenCases() != 1 || l.Revision() != 2 {
		t.Fatalf("OpenCases() = %d Revision() = %d, want 1 and 2", l.OpenCases(), l.Revision())
	}
	decided, err := l.Adjudicate(c.ID, impl.VerdictClear, "rechecked against version 2")
	if err != nil {
		t.Fatalf("Adjudicate after republication failed: %v", err)
	}
	if decided.Basis != 2 {
		t.Fatalf("cleared case basis = %d, want the current revision 2", decided.Basis)
	}
	third := publishTestListing(t, l, "ofac", 3, []impl.SanctionEntry{
		{EntryID: "E-3", Name: "Ivan Petrov", Program: "UN-CONS", Country: "RU"},
	})
	if third.Reopened != 1 {
		t.Fatalf("third publication reopened %d cases, want 1", third.Reopened)
	}
	if stats := l.Stats(); stats.Reopened != 2 {
		t.Fatalf("Stats() = %+v, want two reopenings", stats)
	}
}

func TestExportLedgerLoadRestoresRevision(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
	})
	enrollTestScreeningAccount(t, l, "account-a", "Ivan Petrov", "RU")
	c := screenTestAccount(t, l, "account-a")
	if _, err := l.Adjudicate(c.ID, impl.VerdictClear, "false positive"); err != nil {
		t.Fatalf("Adjudicate(clear) failed: %v", err)
	}
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty ledger")
	}

	loaded := impl.NewScreeningLedger(impl.Limits{})
	if err := loaded.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if got := loaded.Limits(); got != testScreeningLimits() {
		t.Fatalf("loaded Limits() = %+v, want %+v", got, testScreeningLimits())
	}
	if loaded.Revision() != 1 {
		t.Fatalf("loaded Revision() = %d, want 1", loaded.Revision())
	}
	account, ok := loaded.Account("account-a")
	if !ok || account.State != impl.AccountClear {
		t.Fatalf("loaded account = %+v, want the clear account", account)
	}
	restored, ok := loaded.Case(c.ID)
	if !ok || restored.State != impl.CaseCleared || restored.Basis != 1 {
		t.Fatalf("loaded case = %+v, want the cleared case at basis 1", restored)
	}
	publication, err := loaded.PublishListing("ofac", 2, []impl.SanctionEntry{
		{EntryID: "E-2", Name: "Ivan Petrov", Program: "EU-CONS", Country: "RU"},
	})
	if err != nil {
		t.Fatalf("PublishListing after LoadLedger failed: %v", err)
	}
	if publication.Reopened != 1 {
		t.Fatalf("publication reopened %d cases, want 1 after loading", publication.Reopened)
	}
	if reopened, ok := loaded.Case(c.ID); !ok || reopened.State != impl.CasePending {
		t.Fatalf("case after loading and republication = %+v, want it pending", reopened)
	}
}

func TestLoadLedgerRejectsMalformed(t *testing.T) {
	l := impl.NewScreeningLedger(testScreeningLimits())
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
	})
	enrollTestScreeningAccount(t, l, "account-a", "Ivan Petrov", "RU")
	c := screenTestAccount(t, l, "account-a")
	if _, err := l.Adjudicate(c.ID, impl.VerdictClear, "false positive"); err != nil {
		t.Fatalf("Adjudicate(clear) failed: %v", err)
	}
	payloads := [][]byte{
		nil,
		[]byte(""),
		[]byte("{"),
		[]byte("null"),
		[]byte(`{"Limits":{}}`),
	}
	for i, payload := range payloads {
		if err := l.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("case %d: LoadLedger error = %v, want ErrBadLedger", i, err)
		}
	}
	if l.Revision() != 1 {
		t.Fatalf("Revision() after rejected loads = %d, want 1", l.Revision())
	}
	publication, err := l.PublishListing("ofac", 2, []impl.SanctionEntry{
		{EntryID: "E-2", Name: "Ivan Petrov", Program: "EU-CONS", Country: "RU"},
	})
	if err != nil {
		t.Fatalf("PublishListing after rejected loads failed: %v", err)
	}
	if publication.Reopened != 1 {
		t.Fatalf("publication reopened %d cases, want 1 with the original ledger intact", publication.Reopened)
	}
}

func TestConcurrentScreenDistinctAccounts(t *testing.T) {
	limits := testScreeningLimits()
	limits.MaxAccounts = 8
	limits.MaxOpenCases = 8
	l := impl.NewScreeningLedger(limits)
	publishTestListing(t, l, "ofac", 1, []impl.SanctionEntry{
		{EntryID: "E-1", Name: "Ivan Petrov", Program: "OFAC-SDN", Country: "RU"},
	})
	accounts := make([]string, 8)
	for i := range accounts {
		accounts[i] = fmt.Sprintf("account-%d", i)
		enrollTestScreeningAccount(t, l, accounts[i], "Ivan Petrov", "RU")
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(accounts))
	for _, account := range accounts {
		account := account
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.Screen(account); err != nil {
				failures <- err
			}
		}()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent screening on a distinct account failed: %v", err)
	}
	if stats := l.Stats(); stats.Screenings != 8 || stats.Cases != 8 {
		t.Fatalf("Stats() = %+v, want eight screenings and eight cases", stats)
	}
	if l.OpenCases() != 8 || l.CaseCount() != 8 {
		t.Fatalf("OpenCases() = %d CaseCount() = %d, want 8 and 8", l.OpenCases(), l.CaseCount())
	}
	for _, account := range accounts {
		view, ok := l.Account(account)
		if !ok || view.OpenCases != 1 || view.State != impl.AccountReview {
			t.Fatalf("account %q = %+v, want one open case", account, view)
		}
	}
}

func TestWideScreeningMeetsCandidateBudget(t *testing.T) {
	const candidateBudget = 24
	for _, total := range []int{50000, 100000} {
		limits := impl.Limits{
			MaxPublications: 2,
			MaxEntries:      total,
			MaxAccounts:     1,
			MaxOpenCases:    1000,
			MaxCandidates:   candidateBudget,
		}
		l := impl.NewScreeningLedger(limits)
		entries := make([]impl.SanctionEntry, 0, total)
		for i := 0; i < total; i++ {
			entries = append(entries, impl.SanctionEntry{
				EntryID: fmt.Sprintf("E-%06d", i),
				Name:    fmt.Sprintf("person-%06d", i),
				Program: "OFAC-SDN",
				Country: "RU",
			})
		}

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		publishTestListing(t, l, "ofac", 1, entries)
		enrollTestScreeningAccount(t, l, "wide-account", "person-000042", "RU")
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 160<<20 {
			t.Fatalf("%d entries use %d bytes, want at most 160 MiB", total, used)
		}

		const screens = 1000
		latencies := make([]time.Duration, 0, screens)
		for i := 0; i < screens; i++ {
			start := time.Now()
			c, err := l.Screen("wide-account")
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("Screen on a %d-entry watchlist failed: %v", total, err)
			}
			if c.State != impl.CasePending || c.Matches != 1 {
				t.Fatalf("case = %+v, want one pending match", c)
			}
			if c.Candidates < 1 || c.Candidates > candidateBudget {
				t.Fatalf("Candidates = %d, want 1..%d", c.Candidates, candidateBudget)
			}
			latencies = append(latencies, elapsed)
		}
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p99 := latencies[len(latencies)*99/100-1]
		if p99 > 6*time.Millisecond {
			t.Fatalf("%d entries p99 screen = %v, want at most 6ms", total, p99)
		}
		if stats := l.Stats(); stats.Screenings != screens || stats.Entries != total {
			t.Fatalf("Stats() = %+v, want %d screenings over %d entries", stats, screens, total)
		}
	}
}

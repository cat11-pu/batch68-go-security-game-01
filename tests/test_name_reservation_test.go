package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-name-reservation"
)

func testReservationConfig() impl.Config {
	return impl.Config{
		MaxAccounts:   6,
		MaxLeases:     8,
		MaxCharacters: 6,
		MaxLeaseDays:  5,
		MaxScan:       16,
	}
}

func newReservation(t *testing.T) *impl.NameReservation {
	t.Helper()
	return impl.NewNameReservation(testReservationConfig())
}

func enrollPlayerAccount(t *testing.T, ledger *impl.NameReservation, account string) impl.AccountView {
	t.Helper()
	view, err := ledger.EnrollAccount(account)
	if err != nil {
		t.Fatalf("EnrollAccount(%s): %v", account, err)
	}
	return view
}

func reserveName(t *testing.T, ledger *impl.NameReservation, name, account string) impl.LeaseView {
	t.Helper()
	view, err := ledger.Reserve(name, account)
	if err != nil {
		t.Fatalf("Reserve(%s, %s): %v", name, account, err)
	}
	checkReservationScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func renewLease(t *testing.T, ledger *impl.NameReservation, name string, lease uint64) impl.LeaseView {
	t.Helper()
	view, err := ledger.Renew(name, lease)
	if err != nil {
		t.Fatalf("Renew(%s, %d): %v", name, lease, err)
	}
	checkReservationScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func releaseLease(t *testing.T, ledger *impl.NameReservation, name string, lease uint64) impl.LeaseView {
	t.Helper()
	view, err := ledger.Release(name, lease)
	if err != nil {
		t.Fatalf("Release(%s, %d): %v", name, lease, err)
	}
	checkReservationScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func commitCharacter(t *testing.T, ledger *impl.NameReservation, name string, lease uint64, character string) impl.CharacterView {
	t.Helper()
	view, err := ledger.Commit(name, lease, character)
	if err != nil {
		t.Fatalf("Commit(%s, %d, %s): %v", name, lease, character, err)
	}
	checkReservationScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func renameCharacter(t *testing.T, ledger *impl.NameReservation, character, name string) impl.CharacterView {
	t.Helper()
	view, err := ledger.Rename(character, name)
	if err != nil {
		t.Fatalf("Rename(%s, %s): %v", character, name, err)
	}
	checkReservationScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func deleteCharacter(t *testing.T, ledger *impl.NameReservation, character string) impl.CharacterView {
	t.Helper()
	view, err := ledger.DeleteCharacter(character)
	if err != nil {
		t.Fatalf("DeleteCharacter(%s): %v", character, err)
	}
	checkReservationScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func advanceReservationDay(t *testing.T, ledger *impl.NameReservation, day uint64) impl.DayReport {
	t.Helper()
	report, err := ledger.AdvanceDay(day)
	if err != nil {
		t.Fatalf("AdvanceDay(%d): %v", day, err)
	}
	checkReservationScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkReservationScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantReservationStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewReservationReportsEmptyState(t *testing.T) {
	ledger := impl.NewNameReservation(testReservationConfig())
	if got := ledger.Config(); got != testReservationConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testReservationConfig())
	}
	if got := ledger.CurrentDay(); got != 1 {
		t.Fatalf("CurrentDay() = %d, want 1", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.AccountCount(); got != 0 {
		t.Fatalf("AccountCount() = %d, want 0", got)
	}
	if got := ledger.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() = %d, want 0", got)
	}
	if got := ledger.CharacterCount(); got != 0 {
		t.Fatalf("CharacterCount() = %d, want 0", got)
	}
	if got := ledger.Accounts(); len(got) != 0 {
		t.Fatalf("Accounts() = %v, want none", got)
	}
	if got := ledger.Names(); len(got) != 0 {
		t.Fatalf("Names() = %v, want none", got)
	}
	if got := ledger.Leases("u-1"); len(got) != 0 {
		t.Fatalf("Leases(u-1) = %v, want none", got)
	}
	if got := ledger.Characters("u-1"); len(got) != 0 {
		t.Fatalf("Characters(u-1) = %v, want none", got)
	}
	if view, ok := ledger.Account("u-1"); ok || view.Account != "" {
		t.Fatalf("Account(u-1) = %+v/%v, want no row", view, ok)
	}
	if view, ok := ledger.Lease("Aria"); ok || view.Name != "" {
		t.Fatalf("Lease(Aria) = %+v/%v, want no lease", view, ok)
	}
	if view, ok := ledger.Character("char-1"); ok || view.Character != "" {
		t.Fatalf("Character(char-1) = %+v/%v, want no character", view, ok)
	}
	if owner, ok := ledger.NameOwner("Aria"); ok || owner != "" {
		t.Fatalf("NameOwner(Aria) = %q/%v, want no owner", owner, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastReserve(); got != (impl.LeaseView{}) {
		t.Fatalf("LastReserve() = %+v, want zero", got)
	}
	if got := ledger.LastCommit(); got != (impl.CharacterView{}) {
		t.Fatalf("LastCommit() = %+v, want zero", got)
	}
	if got := ledger.LastRelease(); got != (impl.LeaseView{}) {
		t.Fatalf("LastRelease() = %+v, want zero", got)
	}
	if got := ledger.LastRename(); got != (impl.CharacterView{}) {
		t.Fatalf("LastRename() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newReservation(t)
	enrollPlayerAccount(t, ledger, "u-1")
	enrollPlayerAccount(t, ledger, "u-2")
	first := reserveName(t, ledger, "Aria", "u-1")
	reserveName(t, ledger, "Brio", "u-2")
	commitCharacter(t, ledger, "Aria", first.Lease, "char-1")
	before := ledger.Generation()
	tight := testReservationConfig()
	tight.MaxAccounts = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the account count = %v, want ErrConfig", err)
	}
	tight = testReservationConfig()
	tight.MaxLeases = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no lease capacity = %v, want ErrConfig", err)
	}
	tight = testReservationConfig()
	tight.MaxCharacters = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no character capacity = %v, want ErrConfig", err)
	}
	tight = testReservationConfig()
	tight.MaxLeaseDays = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no lease length = %v, want ErrConfig", err)
	}
	tight = testReservationConfig()
	tight.MaxScan = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testReservationConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after rejected configures = %d, want %d", got, before)
	}
	wide := impl.Config{
		MaxAccounts:   7,
		MaxLeases:     9,
		MaxCharacters: 7,
		MaxLeaseDays:  6,
		MaxScan:       24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	enrollPlayerAccount(t, ledger, "u-3")
	third := reserveName(t, ledger, "Ciel", "u-3")
	commitCharacter(t, ledger, "Ciel", third.Lease, "char-2")
	if got := ledger.AccountCount(); got != 3 {
		t.Fatalf("AccountCount() = %d, want 3", got)
	}
	if got := ledger.CharacterCount(); got != 2 {
		t.Fatalf("CharacterCount() = %d, want 2", got)
	}
	if got := ledger.LeaseCount(); got != 1 {
		t.Fatalf("LeaseCount() = %d, want the one lease still active", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 5 || stats.Accounts != 3 || stats.Characters != 2 {
		t.Fatalf("Stats() = %+v, want three accounts, two characters and five rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEnrollAccountsAndReserveNames(t *testing.T) {
	ledger := newReservation(t)
	account := enrollPlayerAccount(t, ledger, "u-1")
	if account.Account != "u-1" || account.Leases != 0 || account.Characters != 0 {
		t.Fatalf("EnrollAccount(u-1) = %+v, want an empty account", account)
	}
	enrollPlayerAccount(t, ledger, "u-2")
	before := ledger.Generation()
	lease := reserveName(t, ledger, "Aria", "u-1")
	if lease.Name != "Aria" || lease.Account != "u-1" || lease.Lease != 1 || lease.Day != 1 || lease.Expires != 6 {
		t.Fatalf("Reserve = %+v, want the first token valid through day 6", lease)
	}
	if lease.State != impl.LeaseActive {
		t.Fatalf("Reserve state = %v, want an active lease", lease.State)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	if owner, ok := ledger.NameOwner("Aria"); ok || owner != "" {
		t.Fatalf("NameOwner(Aria) = %q/%v, want no binding", owner, ok)
	}
	wantReservationStrings(t, "Names()", ledger.Names(), []string{"Aria"})
	wantReservationStrings(t, "Leases(u-1)", ledger.Leases("u-1"), []string{"Aria"})
	if got := ledger.LeaseCount(); got != 1 {
		t.Fatalf("LeaseCount() = %d, want 1", got)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Leases != 1 || view.Characters != 0 {
		t.Fatalf("Account(u-1) = %+v/%v, want one active lease", view, ok)
	}
	if view, ok := ledger.Lease("Aria"); !ok || view.Name != lease.Name || view.Account != lease.Account || view.Lease != lease.Lease || view.Expires != lease.Expires || view.State != impl.LeaseActive {
		t.Fatalf("Lease(Aria) = %+v/%v, want the issued lease", view, ok)
	}
	if _, err := ledger.Reserve("Aria", "u-2"); !errors.Is(err, impl.ErrNameTaken) {
		t.Fatalf("Reserve of a leased name = %v, want ErrNameTaken", err)
	}
	if _, err := ledger.Reserve("", "u-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Reserve with an empty name = %v, want ErrArgument", err)
	}
	if _, err := ledger.Reserve("Ciel", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Reserve with an empty account = %v, want ErrArgument", err)
	}
	if _, err := ledger.Reserve("Ciel", "ghost"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Reserve for an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.EnrollAccount("u-1"); !errors.Is(err, impl.ErrDuplicateAccount) {
		t.Fatalf("repeated EnrollAccount = %v, want ErrDuplicateAccount", err)
	}
	if _, err := ledger.EnrollAccount(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("EnrollAccount with an empty identifier = %v, want ErrArgument", err)
	}
	wantReservationStrings(t, "Accounts()", ledger.Accounts(), []string{"u-1", "u-2"})
	stats := ledger.Stats()
	if stats.Reserves != 1 || stats.Rejected != 6 || stats.Leases != 1 {
		t.Fatalf("Stats() = %+v, want one reservation and six rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReserveAndCommitBindsName(t *testing.T) {
	ledger := newReservation(t)
	enrollPlayerAccount(t, ledger, "u-1")
	lease := reserveName(t, ledger, "Aria", "u-1")
	before := ledger.Generation()
	character := commitCharacter(t, ledger, "Aria", lease.Lease, "char-1")
	if character.Character != "char-1" || character.Account != "u-1" || character.Name != "Aria" || character.Day != 1 {
		t.Fatalf("Commit = %+v, want char-1 bound to Aria for u-1", character)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	if view, ok := ledger.Lease("Aria"); !ok || view.State != impl.LeaseCommitted {
		t.Fatalf("Lease(Aria) = %+v/%v, want the committed lease", view, ok)
	}
	if owner, ok := ledger.NameOwner("Aria"); !ok || owner != "char-1" {
		t.Fatalf("NameOwner(Aria) = %q/%v, want char-1", owner, ok)
	}
	wantReservationStrings(t, "Names()", ledger.Names(), []string{"Aria"})
	wantReservationStrings(t, "Characters(u-1)", ledger.Characters("u-1"), []string{"char-1"})
	if view, ok := ledger.Character("char-1"); !ok || view.Name != "Aria" || view.Account != "u-1" {
		t.Fatalf("Character(char-1) = %+v/%v, want the bound character", view, ok)
	}
	if got := ledger.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() = %d, want no active lease after the commit", got)
	}
	if got := ledger.CharacterCount(); got != 1 {
		t.Fatalf("CharacterCount() = %d, want 1", got)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Leases != 0 || view.Characters != 1 {
		t.Fatalf("Account(u-1) = %+v/%v, want one character and no active lease", view, ok)
	}
	if _, err := ledger.Commit("Aria", lease.Lease, "char-2"); !errors.Is(err, impl.ErrStaleLease) {
		t.Fatalf("repeated Commit = %v, want ErrStaleLease", err)
	}
	if _, err := ledger.Reserve("Aria", "u-1"); !errors.Is(err, impl.ErrNameTaken) {
		t.Fatalf("Reserve of a bound name = %v, want ErrNameTaken", err)
	}
	stats := ledger.Stats()
	if stats.Commits != 1 || stats.Rejected != 2 || stats.Characters != 1 {
		t.Fatalf("Stats() = %+v, want one commit and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseFreesNameForOthers(t *testing.T) {
	ledger := newReservation(t)
	enrollPlayerAccount(t, ledger, "u-1")
	enrollPlayerAccount(t, ledger, "u-2")
	first := reserveName(t, ledger, "Aria", "u-1")
	released := releaseLease(t, ledger, "Aria", first.Lease)
	if released.State != impl.LeaseReleased || released.Name != "Aria" || released.Account != "u-1" {
		t.Fatalf("Release = %+v, want the lease returned", released)
	}
	if got := ledger.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() = %d, want no active lease", got)
	}
	wantReservationStrings(t, "Leases(u-1)", ledger.Leases("u-1"), nil)
	wantReservationStrings(t, "Names()", ledger.Names(), nil)
	second := reserveName(t, ledger, "Aria", "u-2")
	if second.Lease != first.Lease+1 {
		t.Fatalf("second reservation token = %d, want %d", second.Lease, first.Lease+1)
	}
	commitCharacter(t, ledger, "Aria", second.Lease, "char-2")
	if owner, ok := ledger.NameOwner("Aria"); !ok || owner != "char-2" {
		t.Fatalf("NameOwner(Aria) = %q/%v, want char-2", owner, ok)
	}
	if view, ok := ledger.Character("char-2"); !ok || view.Account != "u-2" || view.Name != "Aria" {
		t.Fatalf("Character(char-2) = %+v/%v, want the new holder's character", view, ok)
	}
	stats := ledger.Stats()
	if stats.Releases != 1 || stats.Reserves != 2 || stats.Commits != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one release over two reservations", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRenewExtendsExpiry(t *testing.T) {
	ledger := newReservation(t)
	enrollPlayerAccount(t, ledger, "u-1")
	lease := reserveName(t, ledger, "Aria", "u-1")
	if lease.Expires != 6 {
		t.Fatalf("Reserve expires on day %d, want 6", lease.Expires)
	}
	report := advanceReservationDay(t, ledger, 3)
	if report.Day != 3 || report.Previous != 1 || report.Active != 1 || report.Expired != 0 {
		t.Fatalf("AdvanceDay(3) = %+v, want the lease still active", report)
	}
	before := ledger.Generation()
	renewed := renewLease(t, ledger, "Aria", lease.Lease)
	if renewed.Expires != 8 || renewed.Lease != lease.Lease || renewed.Account != "u-1" {
		t.Fatalf("Renew = %+v, want the same token valid through day 8", renewed)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	still := advanceReservationDay(t, ledger, 8)
	if still.Active != 1 || still.Expired != 0 {
		t.Fatalf("AdvanceDay(8) = %+v, want the renewed lease active", still)
	}
	last := advanceReservationDay(t, ledger, 9)
	if last.Active != 0 || last.Expired != 1 {
		t.Fatalf("AdvanceDay(9) = %+v, want the lease expired", last)
	}
	if view, ok := ledger.Lease("Aria"); !ok || view.State != impl.LeaseExpired {
		t.Fatalf("Lease(Aria) = %+v/%v, want an expired lease", view, ok)
	}
	if got := ledger.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() = %d, want no active lease", got)
	}
	stats := ledger.Stats()
	if stats.Renews != 1 || stats.Expiries != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one renewal and one expiry", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRenameBindsNewName(t *testing.T) {
	ledger := newReservation(t)
	enrollPlayerAccount(t, ledger, "u-1")
	enrollPlayerAccount(t, ledger, "u-2")
	lease := reserveName(t, ledger, "Aria", "u-1")
	commitCharacter(t, ledger, "Aria", lease.Lease, "char-1")
	before := ledger.Generation()
	renamed := renameCharacter(t, ledger, "char-1", "Brio")
	if renamed.Character != "char-1" || renamed.Account != "u-1" || renamed.Name != "Brio" {
		t.Fatalf("Rename = %+v, want char-1 under Brio", renamed)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	if owner, ok := ledger.NameOwner("Brio"); !ok || owner != "char-1" {
		t.Fatalf("NameOwner(Brio) = %q/%v, want char-1", owner, ok)
	}
	if view, ok := ledger.Character("char-1"); !ok || view.Name != "Brio" {
		t.Fatalf("Character(char-1) = %+v/%v, want the renamed character", view, ok)
	}
	if !slices.Contains(ledger.Names(), "Brio") {
		t.Fatalf("Names() = %v, want Brio", ledger.Names())
	}
	next := reserveName(t, ledger, "Ciel", "u-2")
	commitCharacter(t, ledger, "Ciel", next.Lease, "char-2")
	if view, ok := ledger.Character("char-2"); !ok || view.Name != "Ciel" {
		t.Fatalf("Character(char-2) = %+v/%v, want Ciel", view, ok)
	}
	stats := ledger.Stats()
	if stats.Renames != 1 || stats.Rejected != 0 || stats.Characters != 2 {
		t.Fatalf("Stats() = %+v, want one rename over two characters", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedReservations(t *testing.T) {
	ledger := newReservation(t)
	enrollPlayerAccount(t, ledger, "u-1")
	enrollPlayerAccount(t, ledger, "u-2")
	if _, err := ledger.Reserve("", "u-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Reserve with an empty name = %v, want ErrArgument", err)
	}
	if _, err := ledger.Reserve("Aria", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Reserve with an empty account = %v, want ErrArgument", err)
	}
	if _, err := ledger.Reserve("Aria", "ghost"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Reserve for an unknown account = %v, want ErrUnknownAccount", err)
	}
	lease := reserveName(t, ledger, "Aria", "u-1")
	if _, err := ledger.Reserve("Aria", "u-2"); !errors.Is(err, impl.ErrNameTaken) {
		t.Fatalf("Reserve of a leased name = %v, want ErrNameTaken", err)
	}
	commitCharacter(t, ledger, "Aria", lease.Lease, "char-1")
	if _, err := ledger.Reserve("Aria", "u-2"); !errors.Is(err, impl.ErrNameTaken) {
		t.Fatalf("Reserve of a bound name = %v, want ErrNameTaken", err)
	}
	leaseCapped := impl.NewNameReservation(impl.Config{
		MaxAccounts:   4,
		MaxLeases:     2,
		MaxCharacters: 4,
		MaxLeaseDays:  5,
		MaxScan:       8,
	})
	enrollPlayerAccount(t, leaseCapped, "a-1")
	reserveName(t, leaseCapped, "n-1", "a-1")
	reserveName(t, leaseCapped, "n-2", "a-1")
	if _, err := leaseCapped.Reserve("n-3", "a-1"); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("Reserve past the lease cap = %v, want ErrLeaseLimit", err)
	}
	accountCapped := impl.NewNameReservation(impl.Config{
		MaxAccounts:   2,
		MaxLeases:     4,
		MaxCharacters: 4,
		MaxLeaseDays:  5,
		MaxScan:       8,
	})
	enrollPlayerAccount(t, accountCapped, "b-1")
	enrollPlayerAccount(t, accountCapped, "b-2")
	if _, err := accountCapped.EnrollAccount("b-3"); !errors.Is(err, impl.ErrAccountLimit) {
		t.Fatalf("EnrollAccount past the cap = %v, want ErrAccountLimit", err)
	}
	if got := ledger.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() = %d, want the committed lease to stop counting", got)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectExpiredAndReleasedLeases(t *testing.T) {
	ledger := newReservation(t)
	enrollPlayerAccount(t, ledger, "u-1")
	lease := reserveName(t, ledger, "Aria", "u-1")
	advanceReservationDay(t, ledger, 7)
	if _, err := ledger.Commit("Aria", lease.Lease, "char-1"); !errors.Is(err, impl.ErrExpiredLease) {
		t.Fatalf("Commit of an expired lease = %v, want ErrExpiredLease", err)
	}
	if _, err := ledger.Renew("Aria", lease.Lease); !errors.Is(err, impl.ErrExpiredLease) {
		t.Fatalf("Renew of an expired lease = %v, want ErrExpiredLease", err)
	}
	if _, err := ledger.Release("Aria", lease.Lease); !errors.Is(err, impl.ErrStaleLease) {
		t.Fatalf("Release of an expired lease = %v, want ErrStaleLease", err)
	}
	if _, err := ledger.Release("Brio", 1); !errors.Is(err, impl.ErrUnknownName) {
		t.Fatalf("Release of an unknown name = %v, want ErrUnknownName", err)
	}
	if _, err := ledger.Commit("Brio", 1, "char-1"); !errors.Is(err, impl.ErrUnknownName) {
		t.Fatalf("Commit of an unknown name = %v, want ErrUnknownName", err)
	}
	if _, err := ledger.Renew("Brio", 1); !errors.Is(err, impl.ErrUnknownName) {
		t.Fatalf("Renew of an unknown name = %v, want ErrUnknownName", err)
	}
	second := reserveName(t, ledger, "Ciel", "u-1")
	commitCharacter(t, ledger, "Ciel", second.Lease, "char-2")
	if _, err := ledger.Release("Ciel", second.Lease); !errors.Is(err, impl.ErrStaleLease) {
		t.Fatalf("Release of a committed lease = %v, want ErrStaleLease", err)
	}
	if owner, ok := ledger.NameOwner("Ciel"); !ok || owner != "char-2" {
		t.Fatalf("NameOwner(Ciel) = %q/%v, want the binding kept", owner, ok)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRenamesAndCharacters(t *testing.T) {
	ledger := newReservation(t)
	enrollPlayerAccount(t, ledger, "u-1")
	enrollPlayerAccount(t, ledger, "u-2")
	first := reserveName(t, ledger, "Aria", "u-1")
	commitCharacter(t, ledger, "Aria", first.Lease, "char-1")
	second := reserveName(t, ledger, "Brio", "u-2")
	commitCharacter(t, ledger, "Brio", second.Lease, "char-2")
	if _, err := ledger.Rename("char-9", "Ciel"); !errors.Is(err, impl.ErrUnknownCharacter) {
		t.Fatalf("Rename of an unknown character = %v, want ErrUnknownCharacter", err)
	}
	if _, err := ledger.Rename("char-1", "Brio"); !errors.Is(err, impl.ErrNameTaken) {
		t.Fatalf("Rename onto a bound name = %v, want ErrNameTaken", err)
	}
	if _, err := ledger.Rename("char-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Rename with an empty name = %v, want ErrArgument", err)
	}
	third := reserveName(t, ledger, "Ciel", "u-2")
	if _, err := ledger.Rename("char-1", "Ciel"); !errors.Is(err, impl.ErrNameTaken) {
		t.Fatalf("Rename onto a leased name = %v, want ErrNameTaken", err)
	}
	if _, err := ledger.Commit("Ciel", third.Lease, "char-3"); err != nil {
		t.Fatalf("Commit(Ciel): %v", err)
	}
	fourth := reserveName(t, ledger, "Dune", "u-1")
	if _, err := ledger.Commit("Dune", fourth.Lease, "char-1"); !errors.Is(err, impl.ErrDuplicateCharacter) {
		t.Fatalf("Commit with an existing character = %v, want ErrDuplicateCharacter", err)
	}
	if _, err := ledger.Commit("Dune", fourth.Lease, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Commit with an empty character = %v, want ErrArgument", err)
	}
	if view, ok := ledger.Character("char-1"); !ok || view.Name != "Aria" {
		t.Fatalf("Character(char-1) = %+v/%v, want the binding kept", view, ok)
	}
	if view, ok := ledger.Lease("Dune"); !ok || view.State != impl.LeaseActive {
		t.Fatalf("Lease(Dune) = %+v/%v, want the lease still active", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestNameAndCharacterCaps(t *testing.T) {
	cfg := impl.Config{
		MaxAccounts:   3,
		MaxLeases:     2,
		MaxCharacters: 2,
		MaxLeaseDays:  5,
		MaxScan:       8,
	}
	ledger := impl.NewNameReservation(cfg)
	enrollPlayerAccount(t, ledger, "a-1")
	first := reserveName(t, ledger, "n-1", "a-1")
	second := reserveName(t, ledger, "n-2", "a-1")
	if _, err := ledger.Reserve("n-3", "a-1"); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("Reserve past the lease cap = %v, want ErrLeaseLimit", err)
	}
	commitCharacter(t, ledger, "n-1", first.Lease, "char-1")
	commitCharacter(t, ledger, "n-2", second.Lease, "char-2")
	third := reserveName(t, ledger, "n-3", "a-1")
	if _, err := ledger.Commit("n-3", third.Lease, "char-3"); !errors.Is(err, impl.ErrCharacterLimit) {
		t.Fatalf("Commit past the character cap = %v, want ErrCharacterLimit", err)
	}
	if view, ok := ledger.Lease("n-3"); !ok || view.State != impl.LeaseActive {
		t.Fatalf("Lease(n-3) = %+v/%v, want the lease still active after the rejected commit", view, ok)
	}
	if got := ledger.CharacterCount(); got != 2 {
		t.Fatalf("CharacterCount() = %d, want 2", got)
	}
	if got := ledger.LeaseCount(); got != 1 {
		t.Fatalf("LeaseCount() = %d, want the one lease still active", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnNameIndex(t *testing.T) {
	ledger := impl.NewNameReservation(impl.Config{
		MaxAccounts:   6,
		MaxLeases:     8,
		MaxCharacters: 6,
		MaxLeaseDays:  5,
		MaxScan:       16,
	})
	accounts := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	names := []string{"Aria", "Brio", "Ciel", "Dune", "Edda", "Faro"}
	for _, account := range accounts {
		enrollPlayerAccount(t, ledger, account)
	}
	for i, account := range accounts {
		lease := reserveName(t, ledger, names[i], account)
		commitCharacter(t, ledger, names[i], lease.Lease, "char-"+account)
	}
	if got := ledger.Stats().Scanned; got < 1 || got > 16 {
		t.Fatalf("Stats().Scanned = %d, want between 1 and 16", got)
	}
	if got := ledger.CharacterCount(); got != 6 {
		t.Fatalf("CharacterCount() = %d, want 6", got)
	}
	if got := ledger.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() = %d, want no active lease", got)
	}
	if got := len(ledger.Names()); got != 6 {
		t.Fatalf("Names() = %d names, want 6", got)
	}
	for i, account := range accounts {
		if owner, ok := ledger.NameOwner(names[i]); !ok || owner != "char-"+account {
			t.Fatalf("NameOwner(%s) = %q/%v, want char-%s", names[i], owner, ok, account)
		}
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsBindings(t *testing.T) {
	source := newReservation(t)
	enrollPlayerAccount(t, source, "u-1")
	enrollPlayerAccount(t, source, "u-2")
	first := reserveName(t, source, "Aria", "u-1")
	commitCharacter(t, source, "Aria", first.Lease, "char-1")
	second := reserveName(t, source, "Brio", "u-2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewNameReservation(impl.Config{
		MaxAccounts:   9,
		MaxLeases:     9,
		MaxCharacters: 9,
		MaxLeaseDays:  8,
		MaxScan:       30,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testReservationConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.CurrentDay(); got != source.CurrentDay() {
		t.Fatalf("CurrentDay() after restore = %d, want %d", got, source.CurrentDay())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view, ok := fresh.Lease("Brio"); !ok || view.State != impl.LeaseActive || view.Account != "u-2" || view.Lease != second.Lease || view.Expires != second.Expires {
		t.Fatalf("Lease(Brio) after restore = %+v/%v, want the active lease", view, ok)
	}
	if owner, ok := fresh.NameOwner("Aria"); !ok || owner != "char-1" {
		t.Fatalf("NameOwner(Aria) after restore = %q/%v, want char-1", owner, ok)
	}
	if view, ok := fresh.Character("char-1"); !ok || view.Name != "Aria" || view.Account != "u-1" {
		t.Fatalf("Character(char-1) after restore = %+v/%v, want the binding", view, ok)
	}
	wantReservationStrings(t, "Characters(u-1) after restore", fresh.Characters("u-1"), []string{"char-1"})
	wantReservationStrings(t, "Leases(u-2) after restore", fresh.Leases("u-2"), []string{"Brio"})
	next := reserveName(t, fresh, "Ciel", "u-2")
	commitCharacter(t, fresh, "Ciel", next.Lease, "char-2")
	if got := fresh.CharacterCount(); got != 2 {
		t.Fatalf("CharacterCount() after restore and commit = %d, want 2", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newReservation(t)
	enrollPlayerAccount(t, ledger, "u-1")
	lease := reserveName(t, ledger, "Aria", "u-1")
	commitCharacter(t, ledger, "Aria", lease.Lease, "char-1")
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := ledger.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-reservation-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if owner, ok := ledger.NameOwner("Aria"); !ok || owner != "char-1" {
			t.Fatalf("NameOwner(Aria) after rejected payload %d = %q/%v, want it unchanged", i, owner, ok)
		}
		if got := ledger.Stats().Restores; got != 0 {
			t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
		}
	}
	if err := ledger.Restore(data); err != nil {
		t.Fatalf("Restore of the self-produced payload: %v", err)
	}
	if got := ledger.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if view, ok := ledger.Character("char-1"); !ok || view.Name != "Aria" {
		t.Fatalf("Character(char-1) after restore = %+v/%v, want the binding", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelReservesOnDistinctNames(t *testing.T) {
	ledger := impl.NewNameReservation(impl.Config{
		MaxAccounts:   6,
		MaxLeases:     8,
		MaxCharacters: 6,
		MaxLeaseDays:  5,
		MaxScan:       16,
	})
	accounts := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	names := []string{"Aria", "Brio", "Ciel", "Dune", "Edda", "Faro"}
	for _, account := range accounts {
		enrollPlayerAccount(t, ledger, account)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(accounts))
	for i, account := range accounts {
		wg.Add(1)
		go func(index int, account string) {
			defer wg.Done()
			lease, err := ledger.Reserve(names[index], account)
			if err != nil {
				failures <- err
				return
			}
			if _, err := ledger.Commit(names[index], lease.Lease, "char-"+account); err != nil {
				failures <- err
			}
		}(i, account)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel reservation: %v", err)
	}
	for i, account := range accounts {
		if owner, ok := ledger.NameOwner(names[i]); !ok || owner != "char-"+account {
			t.Fatalf("NameOwner(%s) = %q/%v, want char-%s", names[i], owner, ok, account)
		}
		wantReservationStrings(t, "Characters("+account+")", ledger.Characters(account), []string{"char-" + account})
	}
	if got := ledger.CharacterCount(); got != 6 {
		t.Fatalf("CharacterCount() = %d, want 6", got)
	}
	if got := ledger.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() = %d, want no active lease", got)
	}
	stats := ledger.Stats()
	if stats.Reserves != 6 || stats.Commits != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six parallel reservations over distinct names", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

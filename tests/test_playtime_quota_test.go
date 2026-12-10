package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-playtime-quota"
)

func testQuotaConfig() impl.Config {
	return impl.Config{
		MaxAccounts:    6,
		DailyMinutes:   120,
		MaxHistoryDays: 4,
		MaxScan:        16,
	}
}

func newQuota(t *testing.T) *impl.PlaytimeQuota {
	t.Helper()
	return impl.NewPlaytimeQuota(testQuotaConfig())
}

func registerAccount(t *testing.T, ledger *impl.PlaytimeQuota, account string) impl.AccountView {
	t.Helper()
	view, err := ledger.RegisterAccount(account)
	if err != nil {
		t.Fatalf("RegisterAccount(%s): %v", account, err)
	}
	return view
}

func accrueMinutes(t *testing.T, ledger *impl.PlaytimeQuota, account string, minutes int64) impl.AccrueReceipt {
	t.Helper()
	receipt, err := ledger.Accrue(account, minutes)
	if err != nil {
		t.Fatalf("Accrue(%s, %d): %v", account, minutes, err)
	}
	return receipt
}

func loginAccount(t *testing.T, ledger *impl.PlaytimeQuota, account string) impl.SessionView {
	t.Helper()
	view, err := ledger.Login(account)
	if err != nil {
		t.Fatalf("Login(%s): %v", account, err)
	}
	return view
}

func logoutAccount(t *testing.T, ledger *impl.PlaytimeQuota, account string) impl.SessionView {
	t.Helper()
	view, err := ledger.Logout(account)
	if err != nil {
		t.Fatalf("Logout(%s): %v", account, err)
	}
	return view
}

func advanceQuotaDay(t *testing.T, ledger *impl.PlaytimeQuota, day uint64) impl.DayReport {
	t.Helper()
	report, err := ledger.AdvanceDay(day)
	if err != nil {
		t.Fatalf("AdvanceDay(%d): %v", day, err)
	}
	return report
}

func checkQuotaScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 0 and %d", scanned, max)
	}
}

func wantQuotaStrings(t *testing.T, what string, got, want []string) {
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

func TestNewQuotaReportsEmptyState(t *testing.T) {
	ledger := impl.NewPlaytimeQuota(testQuotaConfig())
	if got := ledger.Config(); got != testQuotaConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testQuotaConfig())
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
	if got := ledger.Accounts(); len(got) != 0 {
		t.Fatalf("Accounts() = %v, want none", got)
	}
	if view, ok := ledger.Account("u-1"); ok || view.Account != "" {
		t.Fatalf("Account(u-1) = %+v/%v, want an unknown account", view, ok)
	}
	if view, ok := ledger.Today("u-1"); ok || view.Account != "" {
		t.Fatalf("Today(u-1) = %+v/%v, want an unknown account", view, ok)
	}
	if view, ok := ledger.DayTotal("u-1", 1); ok || view.Account != "" {
		t.Fatalf("DayTotal(u-1, 1) = %+v/%v, want an unknown account", view, ok)
	}
	if view, ok := ledger.Session("u-1"); ok || view.Account != "" {
		t.Fatalf("Session(u-1) = %+v/%v, want an unknown account", view, ok)
	}
	if exceeded, ok := ledger.Exceeded("u-1"); ok || exceeded {
		t.Fatalf("Exceeded(u-1) = %v/%v, want an unknown account", exceeded, ok)
	}
	if remaining, ok := ledger.Remaining("u-1"); ok || remaining != 0 {
		t.Fatalf("Remaining(u-1) = %d/%v, want an unknown account", remaining, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastAccrue(); got != (impl.AccrueReceipt{}) {
		t.Fatalf("LastAccrue() = %+v, want zero", got)
	}
	if got := ledger.LastLogin(); got != (impl.SessionView{}) {
		t.Fatalf("LastLogin() = %+v, want zero", got)
	}
	if got := ledger.LastAdvance(); got != (impl.DayReport{}) {
		t.Fatalf("LastAdvance() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newQuota(t)
	registerAccount(t, ledger, "u-1")
	registerAccount(t, ledger, "u-2")
	tight := testQuotaConfig()
	tight.MaxAccounts = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered accounts = %v, want ErrConfig", err)
	}
	noQuota := testQuotaConfig()
	noQuota.DailyMinutes = 0
	if err := ledger.Configure(noQuota); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero quota = %v, want ErrConfig", err)
	}
	noHistory := testQuotaConfig()
	noHistory.MaxHistoryDays = 0
	if err := ledger.Configure(noHistory); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no history window = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxAccounts: 8, DailyMinutes: 240, MaxHistoryDays: 6, MaxScan: 24}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := ledger.Stats()
	if stats.Enrolls != 2 || stats.Rejected != 4 || stats.AccountCount != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two registrations and four rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestRegisterAccounts(t *testing.T) {
	ledger := newQuota(t)
	first := registerAccount(t, ledger, "u-1")
	want := impl.AccountView{Account: "u-1", RegisteredDay: 1, Quota: 120, Remaining: 120, Revision: 1}
	if first != want {
		t.Fatalf("RegisterAccount(u-1) = %+v, want %+v", first, want)
	}
	registerAccount(t, ledger, "u-2")
	if view, ok := ledger.Account("u-1"); !ok || view != want {
		t.Fatalf("Account(u-1) = %+v/%v, want the registered account", view, ok)
	}
	wantQuotaStrings(t, "Accounts()", ledger.Accounts(), []string{"u-1", "u-2"})
	if got := ledger.AccountCount(); got != 2 {
		t.Fatalf("AccountCount() = %d, want 2", got)
	}
	if _, err := ledger.RegisterAccount("u-1"); !errors.Is(err, impl.ErrDuplicateAccount) {
		t.Fatalf("repeated RegisterAccount = %v, want ErrDuplicateAccount", err)
	}
	if _, err := ledger.RegisterAccount(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAccount with an empty identifier = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Enrolls != 2 || stats.Rejected != 2 || stats.AccountCount != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two registrations and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAccrueAndToday(t *testing.T) {
	ledger := newQuota(t)
	registerAccount(t, ledger, "u-1")
	receipt := accrueMinutes(t, ledger, "u-1", 30)
	checkQuotaScan(t, receipt.Scanned, ledger.Config().MaxScan)
	receipt.Scanned = 0
	if receipt != (impl.AccrueReceipt{Account: "u-1", Day: 1, Minutes: 30, Today: 30, Quota: 120, Remaining: 90, Revision: 2}) {
		t.Fatalf("Accrue(u-1, 30) = %+v, want thirty minutes at revision 2", receipt)
	}
	today, ok := ledger.Today("u-1")
	if !ok || today != (impl.DayTotalView{Account: "u-1", Day: 1, Minutes: 30, Quota: 120, Remaining: 90, Revision: 2}) {
		t.Fatalf("Today(u-1) = %+v/%v, want the accrued total", today, ok)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Today != 30 || view.Remaining != 90 || view.Exceeded || view.Revision != 2 {
		t.Fatalf("Account(u-1) = %+v/%v, want thirty minutes played", view, ok)
	}
	if remaining, ok := ledger.Remaining("u-1"); !ok || remaining != 90 {
		t.Fatalf("Remaining(u-1) = %d/%v, want 90", remaining, ok)
	}
	if exceeded, ok := ledger.Exceeded("u-1"); !ok || exceeded {
		t.Fatalf("Exceeded(u-1) = %v/%v, want below the quota", exceeded, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Accounts: 1, Day: 1, TodayMinutes: 30, Quota: 120, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want thirty minutes over one account", got)
	}
	stats := ledger.Stats()
	if stats.Accrues != 1 || stats.Scanned != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one accrual", stats)
	}
	if got := ledger.LastAccrue(); got != receipt {
		t.Fatalf("LastAccrue() = %+v, want %+v", got, receipt)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMultipleAccountsAccrueIndependently(t *testing.T) {
	ledger := newQuota(t)
	registerAccount(t, ledger, "u-1")
	registerAccount(t, ledger, "u-2")
	accrueMinutes(t, ledger, "u-1", 30)
	second := accrueMinutes(t, ledger, "u-2", 90)
	if second.Revision != 4 || second.Today != 90 || second.Remaining != 30 {
		t.Fatalf("Accrue(u-2, 90) = %+v, want ninety minutes at revision 4", second)
	}
	first, ok := ledger.Today("u-1")
	if !ok || first.Minutes != 30 {
		t.Fatalf("Today(u-1) = %+v/%v, want thirty minutes", first, ok)
	}
	other, ok := ledger.Today("u-2")
	if !ok || other.Minutes != 90 || other.Remaining != 30 {
		t.Fatalf("Today(u-2) = %+v/%v, want ninety minutes", other, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Accounts: 2, Day: 1, TodayMinutes: 120, Quota: 120, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two independent totals", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLoginAndLogout(t *testing.T) {
	ledger := newQuota(t)
	registerAccount(t, ledger, "u-1")
	session := loginAccount(t, ledger, "u-1")
	if session != (impl.SessionView{Account: "u-1", Day: 1, Open: true, Remaining: 120, Revision: 2}) {
		t.Fatalf("Login(u-1) = %+v, want an open session at revision 2", session)
	}
	if view, ok := ledger.Session("u-1"); !ok || view != session {
		t.Fatalf("Session(u-1) = %+v/%v, want the open session", view, ok)
	}
	if _, err := ledger.Login("u-1"); !errors.Is(err, impl.ErrSessionOpen) {
		t.Fatalf("second Login = %v, want ErrSessionOpen", err)
	}
	closed := logoutAccount(t, ledger, "u-1")
	if closed != (impl.SessionView{Account: "u-1", Day: 1, Open: false, Remaining: 120, Revision: 3}) {
		t.Fatalf("Logout(u-1) = %+v, want the session closed at revision 3", closed)
	}
	if _, err := ledger.Logout("u-1"); !errors.Is(err, impl.ErrNoSession) {
		t.Fatalf("second Logout = %v, want ErrNoSession", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Accounts: 1, Day: 1, Quota: 120, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want no open session", got)
	}
	stats := ledger.Stats()
	if stats.Logins != 1 || stats.Logouts != 1 || stats.Rejected != 2 || stats.Sessions != 0 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one login, one logout and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLoginRejectedAtQuota(t *testing.T) {
	ledger := newQuota(t)
	registerAccount(t, ledger, "u-1")
	receipt := accrueMinutes(t, ledger, "u-1", 120)
	if receipt.Today != 120 || receipt.Remaining != 0 || !receipt.Exceeded || receipt.Revision != 2 {
		t.Fatalf("Accrue(u-1, 120) = %+v, want the quota reached at revision 2", receipt)
	}
	if _, err := ledger.Login("u-1"); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("Login at the quota = %v, want ErrQuotaExhausted", err)
	}
	if view, ok := ledger.Session("u-1"); ok && view.Open {
		t.Fatalf("Session(u-1) = %+v/%v, want no open session", view, ok)
	}
	if view, ok := ledger.Account("u-1"); !ok || !view.Exceeded || view.Remaining != 0 {
		t.Fatalf("Account(u-1) = %+v/%v, want the quota exhausted", view, ok)
	}
	stats := ledger.Stats()
	if stats.Rejected != 1 || stats.Accrues != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one rejected login over one accrual", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceDayReportsNewDay(t *testing.T) {
	ledger := newQuota(t)
	registerAccount(t, ledger, "u-1")
	accrueMinutes(t, ledger, "u-1", 30)
	report := advanceQuotaDay(t, ledger, 2)
	checkQuotaScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.DayReport{Day: 2, Previous: 1, Accounts: 1, Minutes: 0, Revision: 3}) {
		t.Fatalf("AdvanceDay(2) = %+v, want a fresh day at revision 3", report)
	}
	if got := ledger.CurrentDay(); got != 2 {
		t.Fatalf("CurrentDay() = %d, want 2", got)
	}
	history, ok := ledger.DayTotal("u-1", 1)
	if !ok || history != (impl.DayTotalView{Account: "u-1", Day: 1, Minutes: 30, Quota: 120, Remaining: 90, Revision: 3}) {
		t.Fatalf("DayTotal(u-1, 1) = %+v/%v, want yesterday retained", history, ok)
	}
	stats := ledger.Stats()
	if stats.Advances != 1 || stats.Day != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one day advance", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRegistrationsAndAccruals(t *testing.T) {
	ledger := newQuota(t)
	if _, err := ledger.RegisterAccount(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAccount with an empty identifier = %v, want ErrArgument", err)
	}
	registerAccount(t, ledger, "u-1")
	if _, err := ledger.RegisterAccount("u-1"); !errors.Is(err, impl.ErrDuplicateAccount) {
		t.Fatalf("repeated RegisterAccount = %v, want ErrDuplicateAccount", err)
	}
	if _, err := ledger.Accrue("", 30); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Accrue with an empty account = %v, want ErrArgument", err)
	}
	if _, err := ledger.Accrue("ghost", 30); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Accrue for an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.Accrue("u-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Accrue with zero minutes = %v, want ErrArgument", err)
	}
	if _, err := ledger.Accrue("u-1", -5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Accrue with negative minutes = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Enrolls != 1 || stats.Accrues != 0 || stats.Rejected != 6 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one registration and six rejections", stats)
	}
	if view, ok := ledger.Today("u-1"); !ok || view.Minutes != 0 {
		t.Fatalf("Today(u-1) = %+v/%v, want the rejected accruals to leave it at zero", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSessions(t *testing.T) {
	ledger := newQuota(t)
	registerAccount(t, ledger, "u-1")
	if _, err := ledger.Login("ghost"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Login for an unknown account = %v, want ErrUnknownAccount", err)
	}
	loginAccount(t, ledger, "u-1")
	if _, err := ledger.Login("u-1"); !errors.Is(err, impl.ErrSessionOpen) {
		t.Fatalf("second Login = %v, want ErrSessionOpen", err)
	}
	if _, err := ledger.Logout("ghost"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Logout for an unknown account = %v, want ErrUnknownAccount", err)
	}
	logoutAccount(t, ledger, "u-1")
	if _, err := ledger.Logout("u-1"); !errors.Is(err, impl.ErrNoSession) {
		t.Fatalf("second Logout = %v, want ErrNoSession", err)
	}
	stats := ledger.Stats()
	if stats.Logins != 1 || stats.Logouts != 1 || stats.Rejected != 4 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want four rejections over one session", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedDayAdvances(t *testing.T) {
	ledger := newQuota(t)
	registerAccount(t, ledger, "u-1")
	if _, err := ledger.AdvanceDay(1); !errors.Is(err, impl.ErrDayOrder) {
		t.Fatalf("AdvanceDay to the current day = %v, want ErrDayOrder", err)
	}
	if _, err := ledger.AdvanceDay(0); !errors.Is(err, impl.ErrDayOrder) {
		t.Fatalf("AdvanceDay to day zero = %v, want ErrDayOrder", err)
	}
	advanceQuotaDay(t, ledger, 5)
	if _, err := ledger.AdvanceDay(4); !errors.Is(err, impl.ErrDayOrder) {
		t.Fatalf("AdvanceDay backwards = %v, want ErrDayOrder", err)
	}
	stats := ledger.Stats()
	if stats.Advances != 1 || stats.Rejected != 3 || stats.Revision != 2 || stats.Day != 5 {
		t.Fatalf("Stats() = %+v, want one advance and three rejections", stats)
	}
	if got := ledger.CurrentDay(); got != 5 {
		t.Fatalf("CurrentDay() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAccountAndHistoryQuotas(t *testing.T) {
	cfg := impl.Config{MaxAccounts: 2, DailyMinutes: 120, MaxHistoryDays: 2, MaxScan: 16}
	ledger := impl.NewPlaytimeQuota(cfg)
	registerAccount(t, ledger, "u-1")
	registerAccount(t, ledger, "u-2")
	if _, err := ledger.RegisterAccount("u-3"); !errors.Is(err, impl.ErrAccountLimit) {
		t.Fatalf("RegisterAccount past the account capacity = %v, want ErrAccountLimit", err)
	}
	accrueMinutes(t, ledger, "u-1", 10)
	accrueMinutes(t, ledger, "u-2", 10)
	advanceQuotaDay(t, ledger, 2)
	accrueMinutes(t, ledger, "u-1", 20)
	advanceQuotaDay(t, ledger, 3)
	if view, ok := ledger.DayTotal("u-1", 1); ok {
		t.Fatalf("DayTotal(u-1, 1) = %+v/%v, want the oldest total pruned", view, ok)
	}
	if view, ok := ledger.DayTotal("u-1", 2); !ok || view.Minutes != 20 {
		t.Fatalf("DayTotal(u-1, 2) = %+v/%v, want the retained second day", view, ok)
	}
	advanceQuotaDay(t, ledger, 4)
	if view, ok := ledger.DayTotal("u-1", 2); ok {
		t.Fatalf("DayTotal(u-1, 2) = %+v/%v, want the second day pruned", view, ok)
	}
	stats := ledger.Stats()
	if stats.Enrolls != 2 || stats.Accrues != 3 || stats.Advances != 3 || stats.Rejected != 1 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want two accounts over three accruals", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Accounts: 2, Day: 4, Quota: 120, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want two accounts on the fourth day", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAccrueScanBudget(t *testing.T) {
	ledger := newQuota(t)
	registerAccount(t, ledger, "u-1")
	receipt := accrueMinutes(t, ledger, "u-1", 30)
	checkQuotaScan(t, receipt.Scanned, ledger.Config().MaxScan)
	loginAccount(t, ledger, "u-1")
	report := advanceQuotaDay(t, ledger, 2)
	checkQuotaScan(t, report.Scanned, ledger.Config().MaxScan)
	if got := ledger.Stats().Scanned; got != report.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the last operation's %d", got, report.Scanned)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	ledger := newQuota(t)
	registerAccount(t, ledger, "u-1")
	accrueMinutes(t, ledger, "u-1", 30)
	loginAccount(t, ledger, "u-1")
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPlaytimeQuota(impl.Config{MaxAccounts: 9, DailyMinutes: 240, MaxHistoryDays: 6, MaxScan: 24})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testQuotaConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.CurrentDay(); got != 1 {
		t.Fatalf("CurrentDay() after restore = %d, want 1", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if view, ok := fresh.Account("u-1"); !ok || view.Today != 30 || view.Remaining != 90 || view.Revision != 3 {
		t.Fatalf("Account(u-1) after restore = %+v/%v, want thirty minutes", view, ok)
	}
	if view, ok := fresh.Session("u-1"); !ok || !view.Open || view.Today != 30 {
		t.Fatalf("Session(u-1) after restore = %+v/%v, want the open session", view, ok)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Enrolls != 1 || stats.Accrues != 1 || stats.Logins != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	closed := logoutAccount(t, fresh, "u-1")
	if closed.Open || closed.Revision != 4 {
		t.Fatalf("Logout(u-1) after restore = %+v, want the session closed at revision 4", closed)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-quota-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Account("u-1"); !ok || view.Today != 30 {
			t.Fatalf("Account(u-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAccrualsOnDistinctAccounts(t *testing.T) {
	ledger := newQuota(t)
	for i := 0; i < 4; i++ {
		registerAccount(t, ledger, fmt.Sprintf("u-%d", i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := ledger.Accrue(fmt.Sprintf("u-%d", index), 15); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Accrue: %v", err)
	}
	for i := 0; i < 4; i++ {
		view, ok := ledger.Today(fmt.Sprintf("u-%d", i))
		if !ok || view.Minutes != 15 || view.Remaining != 105 {
			t.Fatalf("Today(u-%d) = %+v/%v, want fifteen minutes", i, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Accrues != 4 || stats.Rejected != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four parallel accruals", stats)
	}
	if got := ledger.Summary().TodayMinutes; got != 60 {
		t.Fatalf("Summary().TodayMinutes = %d, want 60", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

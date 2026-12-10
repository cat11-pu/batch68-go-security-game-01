package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-shop-purchase-quota"
)

func testShopConfig() impl.Config {
	return impl.Config{
		MaxProducts:    4,
		MaxAccounts:    6,
		MaxOrders:      32,
		MaxPendingDays: 2,
		MaxScan:        16,
	}
}

func newShop(t *testing.T) *impl.ShopPurchaseQuota {
	t.Helper()
	return impl.NewShopPurchaseQuota(testShopConfig())
}

func registerProduct(t *testing.T, ledger *impl.ShopPurchaseQuota, product string, stock, perAccount int) {
	t.Helper()
	if err := ledger.Register(impl.ProductSpec{Product: product, Stock: stock, PerAccount: perAccount}); err != nil {
		t.Fatalf("Register(%s): %v", product, err)
	}
}

func enrollShopAccount(t *testing.T, ledger *impl.ShopPurchaseQuota, account string) impl.AccountView {
	t.Helper()
	view, err := ledger.EnrollAccount(account)
	if err != nil {
		t.Fatalf("EnrollAccount(%s): %v", account, err)
	}
	return view
}

func beginBuy(t *testing.T, ledger *impl.ShopPurchaseQuota, account, product string, qty int) impl.OrderView {
	t.Helper()
	view, err := ledger.BeginBuy(account, product, qty)
	if err != nil {
		t.Fatalf("BeginBuy(%s, %s, %d): %v", account, product, qty, err)
	}
	checkShopScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func commitBuy(t *testing.T, ledger *impl.ShopPurchaseQuota, order string) impl.OrderView {
	t.Helper()
	view, err := ledger.CommitBuy(order)
	if err != nil {
		t.Fatalf("CommitBuy(%s): %v", order, err)
	}
	checkShopScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func abortBuy(t *testing.T, ledger *impl.ShopPurchaseQuota, order string) impl.OrderView {
	t.Helper()
	view, err := ledger.AbortBuy(order)
	if err != nil {
		t.Fatalf("AbortBuy(%s): %v", order, err)
	}
	return view
}

func refundOrder(t *testing.T, ledger *impl.ShopPurchaseQuota, order string) impl.RefundView {
	t.Helper()
	view, err := ledger.Refund(order)
	if err != nil {
		t.Fatalf("Refund(%s): %v", order, err)
	}
	return view
}

func restockProduct(t *testing.T, ledger *impl.ShopPurchaseQuota, product string) impl.RestockView {
	t.Helper()
	view, err := ledger.Restock(product)
	if err != nil {
		t.Fatalf("Restock(%s): %v", product, err)
	}
	checkShopScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func advanceShopDay(t *testing.T, ledger *impl.ShopPurchaseQuota, day uint64) impl.DayReport {
	t.Helper()
	report, err := ledger.AdvanceDay(day)
	if err != nil {
		t.Fatalf("AdvanceDay(%d): %v", day, err)
	}
	checkShopScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkShopScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantShopStrings(t *testing.T, what string, got, want []string) {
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

func TestNewShopReportsEmptyState(t *testing.T) {
	ledger := impl.NewShopPurchaseQuota(testShopConfig())
	if got := ledger.Config(); got != testShopConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testShopConfig())
	}
	if got := ledger.CurrentDay(); got != 1 {
		t.Fatalf("CurrentDay() = %d, want 1", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ProductCount(); got != 0 {
		t.Fatalf("ProductCount() = %d, want 0", got)
	}
	if got := ledger.AccountCount(); got != 0 {
		t.Fatalf("AccountCount() = %d, want 0", got)
	}
	if got := ledger.Products(); len(got) != 0 {
		t.Fatalf("Products() = %v, want none", got)
	}
	if got := ledger.Accounts(); len(got) != 0 {
		t.Fatalf("Accounts() = %v, want none", got)
	}
	if view, ok := ledger.Product("potion"); ok || view.Product != "" {
		t.Fatalf("Product(potion) = %+v/%v, want no entry", view, ok)
	}
	if view, ok := ledger.Quota("u-1", "potion"); ok || view.Account != "" {
		t.Fatalf("Quota(u-1, potion) = %+v/%v, want no row", view, ok)
	}
	if view, ok := ledger.Account("u-1"); ok || view.Account != "" {
		t.Fatalf("Account(u-1) = %+v/%v, want no row", view, ok)
	}
	if view, ok := ledger.Pending("order-1"); ok || view.Order != "" {
		t.Fatalf("Pending(order-1) = %+v/%v, want no row", view, ok)
	}
	if got := ledger.PendingOrders("u-1"); len(got) != 0 {
		t.Fatalf("PendingOrders(u-1) = %v, want none", got)
	}
	if view, ok := ledger.Order("order-1"); ok || view.Order != "" {
		t.Fatalf("Order(order-1) = %+v/%v, want no row", view, ok)
	}
	if got := ledger.Orders("u-1"); len(got) != 0 {
		t.Fatalf("Orders(u-1) = %v, want none", got)
	}
	if view, ok := ledger.RefundOf("order-1"); ok || view.Order != "" {
		t.Fatalf("RefundOf(order-1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastBuy(); got != (impl.OrderView{}) {
		t.Fatalf("LastBuy() = %+v, want zero", got)
	}
	if got := ledger.LastCommit(); got != (impl.OrderView{}) {
		t.Fatalf("LastCommit() = %+v, want zero", got)
	}
	if got := ledger.LastRestock(); got != (impl.RestockView{}) {
		t.Fatalf("LastRestock() = %+v, want zero", got)
	}
	if got := ledger.LastRefund(); got != (impl.RefundView{}) {
		t.Fatalf("LastRefund() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newShop(t)
	registerProduct(t, ledger, "potion", 5, 5)
	registerProduct(t, ledger, "ether", 3, 2)
	enrollShopAccount(t, ledger, "u-1")
	enrollShopAccount(t, ledger, "u-2")
	before := ledger.Generation()
	tight := testShopConfig()
	tight.MaxProducts = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the product count = %v, want ErrConfig", err)
	}
	tight = testShopConfig()
	tight.MaxAccounts = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the account count = %v, want ErrConfig", err)
	}
	tight = testShopConfig()
	tight.MaxScan = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	tight = testShopConfig()
	tight.MaxPendingDays = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no pending window = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testShopConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after rejected configures = %d, want %d", got, before)
	}
	wide := impl.Config{
		MaxProducts:    5,
		MaxAccounts:    7,
		MaxOrders:      40,
		MaxPendingDays: 3,
		MaxScan:        24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	registerProduct(t, ledger, "scroll", 2, 2)
	enrollShopAccount(t, ledger, "u-3")
	if got := ledger.ProductCount(); got != 3 {
		t.Fatalf("ProductCount() = %d, want 3", got)
	}
	if got := ledger.AccountCount(); got != 3 {
		t.Fatalf("AccountCount() = %d, want 3", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 4 || stats.Products != 3 || stats.Accounts != 3 {
		t.Fatalf("Stats() = %+v, want three products, three accounts and four rejections", stats)
	}
	if got := ledger.Generation(); got != before+2 {
		t.Fatalf("Generation() = %d, want %d", got, before+2)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterProductsAndEnrollAccounts(t *testing.T) {
	ledger := newShop(t)
	registerProduct(t, ledger, "potion", 5, 5)
	view, ok := ledger.Product("potion")
	if !ok || view != (impl.ProductView{
		Product: "potion", Stock: 5, Reserved: 0, Sold: 0, PerAccount: 5, Generation: 1, Revision: view.Revision,
	}) {
		t.Fatalf("Product(potion) = %+v/%v, want a five-unit lot at generation 1", view, ok)
	}
	if view.Generation != 1 {
		t.Fatalf("Product(potion).Generation = %d, want 1", view.Generation)
	}
	if err := ledger.Register(impl.ProductSpec{Product: "potion", Stock: 5, PerAccount: 5}); !errors.Is(err, impl.ErrDuplicateProduct) {
		t.Fatalf("repeated Register = %v, want ErrDuplicateProduct", err)
	}
	if err := ledger.Register(impl.ProductSpec{Product: "", Stock: 5, PerAccount: 5}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with an empty product = %v, want ErrArgument", err)
	}
	if err := ledger.Register(impl.ProductSpec{Product: "empty", Stock: 0, PerAccount: 5}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with an empty shelf = %v, want ErrArgument", err)
	}
	if err := ledger.Register(impl.ProductSpec{Product: "free", Stock: 5, PerAccount: -1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with a negative limit = %v, want ErrArgument", err)
	}
	registerProduct(t, ledger, "ether", 3, 2)
	registerProduct(t, ledger, "scroll", 2, 2)
	registerProduct(t, ledger, "flask", 2, 2)
	if err := ledger.Register(impl.ProductSpec{Product: "extra", Stock: 1, PerAccount: 1}); !errors.Is(err, impl.ErrProductLimit) {
		t.Fatalf("Register past the product cap = %v, want ErrProductLimit", err)
	}
	account := enrollShopAccount(t, ledger, "u-1")
	if account != (impl.AccountView{Account: "u-1", Pending: 0, Committed: 0, Purchased: 0, Revision: account.Revision}) {
		t.Fatalf("EnrollAccount(u-1) = %+v, want an empty account", account)
	}
	if _, err := ledger.EnrollAccount("u-1"); !errors.Is(err, impl.ErrDuplicateAccount) {
		t.Fatalf("repeated EnrollAccount = %v, want ErrDuplicateAccount", err)
	}
	if _, err := ledger.EnrollAccount(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("EnrollAccount with an empty identifier = %v, want ErrArgument", err)
	}
	if got := ledger.ProductCount(); got != 4 {
		t.Fatalf("ProductCount() = %d, want 4", got)
	}
	if got := ledger.AccountCount(); got != 1 {
		t.Fatalf("AccountCount() = %d, want 1", got)
	}
	wantShopStrings(t, "Products()", ledger.Products(), []string{"ether", "flask", "potion", "scroll"})
	wantShopStrings(t, "Accounts()", ledger.Accounts(), []string{"u-1"})
	stats := ledger.Stats()
	if stats.Rejected != 7 || stats.Products != 4 || stats.Accounts != 1 {
		t.Fatalf("Stats() = %+v, want four products, one account and seven rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginBuyHoldsQuotaAndUnits(t *testing.T) {
	ledger := newShop(t)
	registerProduct(t, ledger, "potion", 5, 5)
	registerProduct(t, ledger, "ether", 3, 2)
	enrollShopAccount(t, ledger, "u-1")
	enrollShopAccount(t, ledger, "u-2")
	before := ledger.Generation()
	buy := beginBuy(t, ledger, "u-1", "potion", 3)
	if buy.Order == "" || buy.Account != "u-1" || buy.Product != "potion" || buy.Qty != 3 {
		t.Fatalf("BeginBuy = %+v, want a three-unit potion order for u-1", buy)
	}
	if buy.State != impl.OrderPending || buy.Day != 1 || buy.Generation != 1 {
		t.Fatalf("BeginBuy state = %+v, want a pending first-day order of lot 1", buy)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d after one accepted purchase start", got, before+1)
	}
	if view, ok := ledger.Product("potion"); !ok || view.Stock != 5 || view.Reserved != 3 || view.Sold != 0 {
		t.Fatalf("Product(potion) = %+v/%v, want three held units over a five-unit shelf", view, ok)
	}
	if view, ok := ledger.Quota("u-1", "potion"); !ok || view != (impl.QuotaView{
		Account: "u-1", Product: "potion", Purchased: 0, Reserved: 3, Limit: 5, Remaining: 2, Revision: view.Revision,
	}) {
		t.Fatalf("Quota(u-1, potion) = %+v/%v, want two units left", view, ok)
	}
	wantShopStrings(t, "PendingOrders(u-1)", ledger.PendingOrders("u-1"), []string{buy.Order})
	if view, ok := ledger.Pending(buy.Order); !ok || view.Order != buy.Order || view.State != impl.OrderPending || view.Qty != 3 || view.Generation != 1 {
		t.Fatalf("Pending(%s) = %+v/%v, want the started order", buy.Order, view, ok)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Pending != 1 || view.Committed != 0 || view.Purchased != 0 {
		t.Fatalf("Account(u-1) = %+v/%v, want one pending order", view, ok)
	}
	beginBuy(t, ledger, "u-1", "ether", 2)
	if _, err := ledger.BeginBuy("u-1", "ether", 1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("BeginBuy past the per-account limit = %v, want ErrQuotaExceeded", err)
	}
	if _, err := ledger.BeginBuy("u-1", "potion", 3); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("BeginBuy past the per-account limit = %v, want ErrQuotaExceeded", err)
	}
	if _, err := ledger.BeginBuy("u-2", "potion", 5); !errors.Is(err, impl.ErrStockShort) {
		t.Fatalf("BeginBuy past the free shelf = %v, want ErrStockShort", err)
	}
	stats := ledger.Stats()
	if stats.Begins != 2 || stats.Rejected != 3 || stats.Pending != 2 {
		t.Fatalf("Stats() = %+v, want two starts, two pending orders and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCommitBuyLandsSaleAndConsumesQuota(t *testing.T) {
	ledger := newShop(t)
	registerProduct(t, ledger, "potion", 5, 5)
	enrollShopAccount(t, ledger, "u-1")
	buy := beginBuy(t, ledger, "u-1", "potion", 3)
	before := ledger.Generation()
	sale := commitBuy(t, ledger, buy.Order)
	if sale.Order != buy.Order || sale.State != impl.OrderCommitted || sale.Qty != 3 {
		t.Fatalf("CommitBuy = %+v, want the confirmed order", sale)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d after one accepted confirmation", got, before+1)
	}
	if view, ok := ledger.Product("potion"); !ok || view.Stock != 2 || view.Reserved != 0 || view.Sold != 3 {
		t.Fatalf("Product(potion) = %+v/%v, want two units left and three sold", view, ok)
	}
	if view, ok := ledger.Quota("u-1", "potion"); !ok || view.Purchased != 3 || view.Reserved != 0 || view.Remaining != 2 {
		t.Fatalf("Quota(u-1, potion) = %+v/%v, want three purchased and two left", view, ok)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Pending != 0 || view.Committed != 1 || view.Purchased != 3 {
		t.Fatalf("Account(u-1) = %+v/%v, want one confirmed order", view, ok)
	}
	if view, ok := ledger.Pending(buy.Order); ok || view.Order != "" {
		t.Fatalf("Pending(%s) = %+v/%v, want a confirmed order to leave the pending index", buy.Order, view, ok)
	}
	if view, ok := ledger.Order(buy.Order); !ok || view.State != impl.OrderCommitted {
		t.Fatalf("Order(%s) = %+v/%v, want the confirmed order", buy.Order, view, ok)
	}
	wantShopStrings(t, "Orders(u-1)", ledger.Orders("u-1"), []string{buy.Order})
	wantShopStrings(t, "PendingOrders(u-1)", ledger.PendingOrders("u-1"), nil)
	if _, err := ledger.CommitBuy(buy.Order); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("repeated CommitBuy = %v, want ErrNotPending", err)
	}
	beginBuy(t, ledger, "u-1", "potion", 2)
	if _, err := ledger.BeginBuy("u-1", "potion", 1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("BeginBuy past the consumed quota = %v, want ErrQuotaExceeded", err)
	}
	stats := ledger.Stats()
	if stats.Commits != 1 || stats.Begins != 2 || stats.Rejected != 2 || stats.UnitsSold != 3 {
		t.Fatalf("Stats() = %+v, want one confirmation, two starts and three units sold", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortBuyReleasesHeldUnits(t *testing.T) {
	ledger := newShop(t)
	registerProduct(t, ledger, "potion", 5, 5)
	enrollShopAccount(t, ledger, "u-1")
	buy := beginBuy(t, ledger, "u-1", "potion", 3)
	report := abortBuy(t, ledger, buy.Order)
	if report.Order != buy.Order || report.State != impl.OrderAborted {
		t.Fatalf("AbortBuy = %+v, want the cancelled order", report)
	}
	if view, ok := ledger.Product("potion"); !ok || view.Stock != 5 || view.Reserved != 0 || view.Sold != 0 {
		t.Fatalf("Product(potion) = %+v/%v, want the shelf untouched", view, ok)
	}
	if view, ok := ledger.Quota("u-1", "potion"); !ok || view.Purchased != 0 || view.Reserved != 0 || view.Remaining != 5 {
		t.Fatalf("Quota(u-1, potion) = %+v/%v, want the full quota back", view, ok)
	}
	wantShopStrings(t, "PendingOrders(u-1)", ledger.PendingOrders("u-1"), nil)
	wantShopStrings(t, "Orders(u-1)", ledger.Orders("u-1"), []string{buy.Order})
	if _, err := ledger.AbortBuy(buy.Order); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("repeated AbortBuy = %v, want ErrNotPending", err)
	}
	if _, err := ledger.CommitBuy(buy.Order); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("CommitBuy of a cancelled order = %v, want ErrNotPending", err)
	}
	again := beginBuy(t, ledger, "u-1", "potion", 3)
	if again.Order == buy.Order {
		t.Fatalf("BeginBuy reused the cancelled order identifier %s", again.Order)
	}
	stats := ledger.Stats()
	if stats.Aborts != 1 || stats.Rejected != 2 || stats.Begins != 2 {
		t.Fatalf("Stats() = %+v, want one abort, two starts and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestockRefreshesShelfAndLot(t *testing.T) {
	ledger := newShop(t)
	registerProduct(t, ledger, "potion", 5, 5)
	enrollShopAccount(t, ledger, "u-1")
	first := beginBuy(t, ledger, "u-1", "potion", 3)
	commitBuy(t, ledger, first.Order)
	report := restockProduct(t, ledger, "potion")
	if report.Product != "potion" || report.Before != 2 || report.After != 5 || report.Cancelled != 0 || report.Generation != 2 {
		t.Fatalf("Restock = %+v, want the shelf refilled to five at lot 2", report)
	}
	if view, ok := ledger.Product("potion"); !ok || view.Stock != 5 || view.Reserved != 0 || view.Sold != 3 || view.Generation != 2 {
		t.Fatalf("Product(potion) = %+v/%v, want a refilled shelf at lot 2", view, ok)
	}
	if view, ok := ledger.Quota("u-1", "potion"); !ok || view.Purchased != 3 || view.Remaining != 2 {
		t.Fatalf("Quota(u-1, potion) = %+v/%v, want the lifetime quota kept across a restock", view, ok)
	}
	second := beginBuy(t, ledger, "u-1", "potion", 2)
	if second.Generation != 2 {
		t.Fatalf("BeginBuy after a restock captured lot %d, want lot 2", second.Generation)
	}
	commitBuy(t, ledger, second.Order)
	if view, ok := ledger.Product("potion"); !ok || view.Stock != 3 || view.Sold != 5 {
		t.Fatalf("Product(potion) = %+v/%v, want three units left and five sold", view, ok)
	}
	third := restockProduct(t, ledger, "potion")
	if third.Before != 3 || third.After != 5 || third.Generation != 3 {
		t.Fatalf("Restock = %+v, want the shelf refilled to five at lot 3", third)
	}
	if _, err := ledger.Restock("ghost"); !errors.Is(err, impl.ErrUnknownProduct) {
		t.Fatalf("Restock of an unknown product = %v, want ErrUnknownProduct", err)
	}
	stats := ledger.Stats()
	if stats.Restocks != 2 || stats.Rejected != 1 || stats.UnitsSold != 5 {
		t.Fatalf("Stats() = %+v, want two restocks and five units sold", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedAndOversizedOrders(t *testing.T) {
	ledger := newShop(t)
	registerProduct(t, ledger, "potion", 5, 5)
	registerProduct(t, ledger, "ether", 3, 2)
	enrollShopAccount(t, ledger, "u-1")
	enrollShopAccount(t, ledger, "u-2")
	if _, err := ledger.BeginBuy("", "potion", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginBuy with an empty account = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginBuy("u-1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginBuy with an empty product = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginBuy("u-1", "potion", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginBuy with a zero quantity = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginBuy("u-1", "potion", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginBuy with a negative quantity = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginBuy("ghost", "potion", 1); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("BeginBuy for an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.BeginBuy("u-1", "ghost", 1); !errors.Is(err, impl.ErrUnknownProduct) {
		t.Fatalf("BeginBuy for an unknown product = %v, want ErrUnknownProduct", err)
	}
	if _, err := ledger.BeginBuy("u-1", "potion", 6); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("BeginBuy above the per-account limit = %v, want ErrQuotaExceeded", err)
	}
	held := beginBuy(t, ledger, "u-2", "potion", 5)
	if _, err := ledger.BeginBuy("u-1", "potion", 1); !errors.Is(err, impl.ErrStockShort) {
		t.Fatalf("BeginBuy with no free shelf = %v, want ErrStockShort", err)
	}
	if view, ok := ledger.Pending(held.Order); !ok || view.Qty != 5 {
		t.Fatalf("Pending(%s) = %+v/%v, want the accepted hold unchanged", held.Order, view, ok)
	}
	if got := ledger.Generation(); got == 0 {
		t.Fatalf("Generation() = 0, want accepted registrations to advance the revision")
	}
	small := impl.NewShopPurchaseQuota(impl.Config{
		MaxProducts:    2,
		MaxAccounts:    2,
		MaxOrders:      2,
		MaxPendingDays: 2,
		MaxScan:        8,
	})
	registerProduct(t, small, "potion", 5, 5)
	enrollShopAccount(t, small, "a-1")
	first := beginBuy(t, small, "a-1", "potion", 1)
	abortBuy(t, small, first.Order)
	second := beginBuy(t, small, "a-1", "potion", 1)
	abortBuy(t, small, second.Order)
	if _, err := small.BeginBuy("a-1", "potion", 1); !errors.Is(err, impl.ErrOrderLimit) {
		t.Fatalf("BeginBuy past the order cap = %v, want ErrOrderLimit", err)
	}
	wantShopStrings(t, "PendingOrders(u-2)", ledger.PendingOrders("u-2"), []string{held.Order})
	stats := ledger.Stats()
	if stats.Rejected != 8 || stats.Begins != 1 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one start, one pending order and eight rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectCommitsAndAbortsInWrongState(t *testing.T) {
	ledger := newShop(t)
	registerProduct(t, ledger, "potion", 5, 5)
	enrollShopAccount(t, ledger, "u-1")
	sale := beginBuy(t, ledger, "u-1", "potion", 2)
	commitBuy(t, ledger, sale.Order)
	if _, err := ledger.CommitBuy("order-999"); !errors.Is(err, impl.ErrUnknownOrder) {
		t.Fatalf("CommitBuy of an unknown order = %v, want ErrUnknownOrder", err)
	}
	if _, err := ledger.CommitBuy(sale.Order); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("CommitBuy of a confirmed order = %v, want ErrNotPending", err)
	}
	if _, err := ledger.AbortBuy(sale.Order); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("AbortBuy of a confirmed order = %v, want ErrNotPending", err)
	}
	cancelled := beginBuy(t, ledger, "u-1", "potion", 1)
	abortBuy(t, ledger, cancelled.Order)
	if _, err := ledger.CommitBuy(cancelled.Order); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("CommitBuy of a cancelled order = %v, want ErrNotPending", err)
	}
	if _, err := ledger.AbortBuy(cancelled.Order); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("AbortBuy of a cancelled order = %v, want ErrNotPending", err)
	}
	if _, err := ledger.Refund(cancelled.Order); !errors.Is(err, impl.ErrNotCommitted) {
		t.Fatalf("Refund of a cancelled order = %v, want ErrNotCommitted", err)
	}
	if _, err := ledger.Refund("order-999"); !errors.Is(err, impl.ErrUnknownOrder) {
		t.Fatalf("Refund of an unknown order = %v, want ErrUnknownOrder", err)
	}
	if view, ok := ledger.Order(sale.Order); !ok || view.State != impl.OrderCommitted {
		t.Fatalf("Order(%s) = %+v/%v, want the confirmed order unchanged", sale.Order, view, ok)
	}
	stats := ledger.Stats()
	if stats.Rejected != 7 || stats.Commits != 1 || stats.Aborts != 1 {
		t.Fatalf("Stats() = %+v, want one confirmation, one abort and seven rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRefundsAndRestocks(t *testing.T) {
	ledger := newShop(t)
	registerProduct(t, ledger, "potion", 5, 5)
	enrollShopAccount(t, ledger, "u-1")
	sale := beginBuy(t, ledger, "u-1", "potion", 3)
	commitBuy(t, ledger, sale.Order)
	refund := refundOrder(t, ledger, sale.Order)
	if refund.Order != sale.Order || refund.Account != "u-1" || refund.Product != "potion" || refund.Qty != 3 {
		t.Fatalf("Refund = %+v, want the full three-unit refund", refund)
	}
	if view, ok := ledger.RefundOf(sale.Order); !ok || view != refund {
		t.Fatalf("RefundOf(%s) = %+v/%v, want the accepted refund", sale.Order, view, ok)
	}
	if view, ok := ledger.Order(sale.Order); !ok || view.State != impl.OrderRefunded {
		t.Fatalf("Order(%s) = %+v/%v, want the refunded order", sale.Order, view, ok)
	}
	if _, err := ledger.Refund(sale.Order); !errors.Is(err, impl.ErrAlreadyRefunded) {
		t.Fatalf("repeated Refund = %v, want ErrAlreadyRefunded", err)
	}
	pending := beginBuy(t, ledger, "u-1", "potion", 1)
	if _, err := ledger.Refund(pending.Order); !errors.Is(err, impl.ErrNotCommitted) {
		t.Fatalf("Refund of a pending order = %v, want ErrNotCommitted", err)
	}
	abortBuy(t, ledger, pending.Order)
	if _, err := ledger.Refund(pending.Order); !errors.Is(err, impl.ErrNotCommitted) {
		t.Fatalf("Refund of a cancelled order = %v, want ErrNotCommitted", err)
	}
	if _, err := ledger.Restock("ghost"); !errors.Is(err, impl.ErrUnknownProduct) {
		t.Fatalf("Restock of an unknown product = %v, want ErrUnknownProduct", err)
	}
	stats := ledger.Stats()
	if stats.Refunds != 1 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want one refund and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQuotaAndOrderCaps(t *testing.T) {
	cfg := impl.Config{
		MaxProducts:    2,
		MaxAccounts:    4,
		MaxOrders:      3,
		MaxPendingDays: 2,
		MaxScan:        8,
	}
	ledger := impl.NewShopPurchaseQuota(cfg)
	registerProduct(t, ledger, "potion", 4, 2)
	enrollShopAccount(t, ledger, "u-1")
	enrollShopAccount(t, ledger, "u-2")
	first := beginBuy(t, ledger, "u-1", "potion", 2)
	if _, err := ledger.BeginBuy("u-1", "potion", 1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("BeginBuy past the per-account limit = %v, want ErrQuotaExceeded", err)
	}
	second := beginBuy(t, ledger, "u-2", "potion", 2)
	if _, err := ledger.BeginBuy("u-2", "potion", 1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("BeginBuy past the per-account limit = %v, want ErrQuotaExceeded", err)
	}
	abortBuy(t, ledger, first.Order)
	third := beginBuy(t, ledger, "u-1", "potion", 2)
	if _, err := ledger.BeginBuy("u-2", "potion", 1); !errors.Is(err, impl.ErrOrderLimit) {
		t.Fatalf("BeginBuy past the order cap = %v, want ErrOrderLimit", err)
	}
	if view, ok := ledger.Pending(third.Order); !ok || view.Qty != 2 {
		t.Fatalf("Pending(%s) = %+v/%v, want the accepted hold", third.Order, view, ok)
	}
	if view, ok := ledger.Pending(second.Order); !ok || view.Qty != 2 {
		t.Fatalf("Pending(%s) = %+v/%v, want the earlier hold unchanged", second.Order, view, ok)
	}
	if got := ledger.ProductCount(); got != 1 {
		t.Fatalf("ProductCount() = %d, want 1", got)
	}
	if err := ledger.Configure(impl.Config{
		MaxProducts:    1,
		MaxAccounts:    2,
		MaxOrders:      2,
		MaxPendingDays: 2,
		MaxScan:        8,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the held orders = %v, want ErrConfig", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 4 || stats.Begins != 3 || stats.Aborts != 1 || stats.Pending != 2 {
		t.Fatalf("Stats() = %+v, want three starts, one abort and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnPendingIndex(t *testing.T) {
	ledger := impl.NewShopPurchaseQuota(impl.Config{
		MaxProducts:    2,
		MaxAccounts:    6,
		MaxOrders:      32,
		MaxPendingDays: 3,
		MaxScan:        16,
	})
	registerProduct(t, ledger, "potion", 6, 1)
	registerProduct(t, ledger, "ether", 6, 1)
	accounts := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, account := range accounts {
		enrollShopAccount(t, ledger, account)
	}
	orders := make([]impl.OrderView, 0, len(accounts)*2)
	for _, account := range accounts {
		orders = append(orders, beginBuy(t, ledger, account, "potion", 1))
		orders = append(orders, beginBuy(t, ledger, account, "ether", 1))
	}
	for _, order := range orders {
		commitBuy(t, ledger, order.Order)
	}
	report := advanceShopDay(t, ledger, 2)
	if report.Day != 2 || report.Previous != 1 || report.Pending != 0 || report.Expired != 0 {
		t.Fatalf("AdvanceDay(2) = %+v, want a clean advance to day 2", report)
	}
	if got := ledger.Stats().Scanned; got < 1 || got > 16 {
		t.Fatalf("Stats().Scanned = %d, want between 1 and 16", got)
	}
	if view, ok := ledger.Product("potion"); !ok || view.Stock != 0 || view.Sold != 6 {
		t.Fatalf("Product(potion) = %+v/%v, want six sold from six", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newShop(t)
	registerProduct(t, source, "potion", 5, 5)
	registerProduct(t, source, "ether", 3, 2)
	enrollShopAccount(t, source, "u-1")
	enrollShopAccount(t, source, "u-2")
	sale := beginBuy(t, source, "u-1", "potion", 3)
	commitBuy(t, source, sale.Order)
	hold := beginBuy(t, source, "u-2", "ether", 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewShopPurchaseQuota(impl.Config{
		MaxProducts:    8,
		MaxAccounts:    9,
		MaxOrders:      50,
		MaxPendingDays: 4,
		MaxScan:        30,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testShopConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.CurrentDay(); got != source.CurrentDay() {
		t.Fatalf("CurrentDay() after restore = %d, want %d", got, source.CurrentDay())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view, ok := fresh.Product("potion"); !ok || view.Stock != 2 || view.Reserved != 0 || view.Sold != 3 || view.Generation != 1 {
		t.Fatalf("Product(potion) after restore = %+v/%v, want the confirmed sale", view, ok)
	}
	if view, ok := fresh.Product("ether"); !ok || view.Stock != 3 || view.Reserved != 2 || view.Sold != 0 {
		t.Fatalf("Product(ether) after restore = %+v/%v, want the held units", view, ok)
	}
	if view, ok := fresh.Quota("u-1", "potion"); !ok || view.Purchased != 3 || view.Remaining != 2 {
		t.Fatalf("Quota(u-1, potion) after restore = %+v/%v, want the consumed quota", view, ok)
	}
	if view, ok := fresh.Quota("u-2", "ether"); !ok || view.Purchased != 0 || view.Reserved != 2 || view.Remaining != 0 {
		t.Fatalf("Quota(u-2, ether) after restore = %+v/%v, want the held quota", view, ok)
	}
	wantShopStrings(t, "PendingOrders(u-2) after restore", fresh.PendingOrders("u-2"), []string{hold.Order})
	if view, ok := fresh.Order(sale.Order); !ok || view.State != impl.OrderCommitted {
		t.Fatalf("Order(%s) after restore = %+v/%v, want the confirmed order", sale.Order, view, ok)
	}
	next := beginBuy(t, fresh, "u-1", "potion", 2)
	if next.Generation != 1 {
		t.Fatalf("BeginBuy after restore captured lot %d, want lot 1", next.Generation)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newShop(t)
	registerProduct(t, ledger, "potion", 5, 5)
	enrollShopAccount(t, ledger, "u-1")
	sale := beginBuy(t, ledger, "u-1", "potion", 3)
	commitBuy(t, ledger, sale.Order)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := ledger.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-shop-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if view, ok := ledger.Product("potion"); !ok || view.Stock != 2 || view.Sold != 3 {
			t.Fatalf("Product(potion) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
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
	if view, ok := ledger.Order(sale.Order); !ok || view.State != impl.OrderCommitted {
		t.Fatalf("Order(%s) after restore = %+v/%v, want the confirmed order", sale.Order, view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelBuysOnDistinctKeys(t *testing.T) {
	ledger := impl.NewShopPurchaseQuota(impl.Config{
		MaxProducts:    2,
		MaxAccounts:    6,
		MaxOrders:      32,
		MaxPendingDays: 2,
		MaxScan:        16,
	})
	registerProduct(t, ledger, "potion", 6, 1)
	accounts := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, account := range accounts {
		enrollShopAccount(t, ledger, account)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(accounts)*2)
	for _, account := range accounts {
		wg.Add(1)
		go func(account string) {
			defer wg.Done()
			buy, err := ledger.BeginBuy(account, "potion", 1)
			if err != nil {
				failures <- err
				return
			}
			if _, err := ledger.CommitBuy(buy.Order); err != nil {
				failures <- err
			}
		}(account)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel purchase: %v", err)
	}
	for _, account := range accounts {
		if view, ok := ledger.Quota(account, "potion"); !ok || view.Purchased != 1 || view.Remaining != 0 {
			t.Fatalf("Quota(%s, potion) = %+v/%v, want one unit purchased", account, view, ok)
		}
	}
	if view, ok := ledger.Product("potion"); !ok || view.Stock != 0 || view.Reserved != 0 || view.Sold != 6 {
		t.Fatalf("Product(potion) = %+v/%v, want six units sold from six", view, ok)
	}
	stats := ledger.Stats()
	if stats.Begins != 6 || stats.Commits != 6 || stats.Rejected != 0 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want six parallel purchases over distinct keys", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-iap-receipt-delivery"
)

func testDeliveryConfig() impl.Config {
	return impl.Config{
		MaxProducts: 4,
		MaxAccounts: 6,
		MaxOrders:   32,
		MaxReceipts: 32,
		MaxScan:     16,
	}
}

func newDelivery(t *testing.T) *impl.IAPDelivery {
	t.Helper()
	return impl.NewIAPDelivery(testDeliveryConfig())
}

func registerDeliverable(t *testing.T, ledger *impl.IAPDelivery, product string, price int64) {
	t.Helper()
	if err := ledger.RegisterProduct(impl.ProductSpec{Product: product, Price: price}); err != nil {
		t.Fatalf("RegisterProduct(%s): %v", product, err)
	}
}

func enrollDeliveryAccount(t *testing.T, ledger *impl.IAPDelivery, account string) impl.AccountView {
	t.Helper()
	view, err := ledger.EnrollAccount(account)
	if err != nil {
		t.Fatalf("EnrollAccount(%s): %v", account, err)
	}
	return view
}

func submitReceipt(t *testing.T, ledger *impl.IAPDelivery, receipt, account, product string, qty int) impl.OrderView {
	t.Helper()
	view, err := ledger.Submit(receipt, account, product, qty)
	if err != nil {
		t.Fatalf("Submit(%s, %s, %s, %d): %v", receipt, account, product, qty, err)
	}
	checkDeliveryScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func startDelivery(t *testing.T, ledger *impl.IAPDelivery, order string) impl.DeliveryView {
	t.Helper()
	view, err := ledger.BeginDeliver(order)
	if err != nil {
		t.Fatalf("BeginDeliver(%s): %v", order, err)
	}
	return view
}

func finishDelivery(t *testing.T, ledger *impl.IAPDelivery, order string, attempt uint64) impl.OrderView {
	t.Helper()
	view, err := ledger.CommitDeliver(order, attempt)
	if err != nil {
		t.Fatalf("CommitDeliver(%s, %d): %v", order, attempt, err)
	}
	checkDeliveryScan(t, view.Scanned, ledger.Config().MaxScan)
	return view
}

func abortDelivery(t *testing.T, ledger *impl.IAPDelivery, order string, attempt uint64) impl.OrderView {
	t.Helper()
	view, err := ledger.AbortDeliver(order, attempt)
	if err != nil {
		t.Fatalf("AbortDeliver(%s, %d): %v", order, attempt, err)
	}
	return view
}

func refundDelivery(t *testing.T, ledger *impl.IAPDelivery, order string) impl.RefundView {
	t.Helper()
	view, err := ledger.Refund(order)
	if err != nil {
		t.Fatalf("Refund(%s): %v", order, err)
	}
	return view
}

func checkDeliveryScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantDeliveryStrings(t *testing.T, what string, got, want []string) {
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

func TestNewDeliveryReportsEmptyState(t *testing.T) {
	ledger := impl.NewIAPDelivery(testDeliveryConfig())
	if got := ledger.Config(); got != testDeliveryConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDeliveryConfig())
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
	if got := ledger.ReceiptCount(); got != 0 {
		t.Fatalf("ReceiptCount() = %d, want 0", got)
	}
	if got := ledger.OrderCount(); got != 0 {
		t.Fatalf("OrderCount() = %d, want 0", got)
	}
	if got := ledger.Products(); len(got) != 0 {
		t.Fatalf("Products() = %v, want none", got)
	}
	if got := ledger.Accounts(); len(got) != 0 {
		t.Fatalf("Accounts() = %v, want none", got)
	}
	if got := ledger.Receipts(); len(got) != 0 {
		t.Fatalf("Receipts() = %v, want none", got)
	}
	if got := ledger.PendingOrders(); len(got) != 0 {
		t.Fatalf("PendingOrders() = %v, want none", got)
	}
	if view, ok := ledger.Product("gems"); ok || view.Product != "" {
		t.Fatalf("Product(gems) = %+v/%v, want no product", view, ok)
	}
	if view, ok := ledger.Account("u-1"); ok || view.Account != "" {
		t.Fatalf("Account(u-1) = %+v/%v, want no row", view, ok)
	}
	if view, ok := ledger.Receipt("rcpt-1"); ok || view.Receipt != "" {
		t.Fatalf("Receipt(rcpt-1) = %+v/%v, want no row", view, ok)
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
	if got := ledger.LastSubmit(); got != (impl.OrderView{}) {
		t.Fatalf("LastSubmit() = %+v, want zero", got)
	}
	if got := ledger.LastDelivery(); got != (impl.DeliveryView{}) {
		t.Fatalf("LastDelivery() = %+v, want zero", got)
	}
	if got := ledger.LastRefund(); got != (impl.RefundView{}) {
		t.Fatalf("LastRefund() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newDelivery(t)
	registerDeliverable(t, ledger, "gems", 100)
	registerDeliverable(t, ledger, "pass", 500)
	enrollDeliveryAccount(t, ledger, "u-1")
	enrollDeliveryAccount(t, ledger, "u-2")
	submitReceipt(t, ledger, "rcpt-1", "u-1", "gems", 1)
	before := ledger.Generation()
	tight := testDeliveryConfig()
	tight.MaxProducts = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the product count = %v, want ErrConfig", err)
	}
	tight = testDeliveryConfig()
	tight.MaxAccounts = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the account count = %v, want ErrConfig", err)
	}
	tight = testDeliveryConfig()
	tight.MaxOrders = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no order capacity = %v, want ErrConfig", err)
	}
	tight = testDeliveryConfig()
	tight.MaxReceipts = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no receipt capacity = %v, want ErrConfig", err)
	}
	tight = testDeliveryConfig()
	tight.MaxScan = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testDeliveryConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after rejected configures = %d, want %d", got, before)
	}
	wide := impl.Config{
		MaxProducts: 5,
		MaxAccounts: 7,
		MaxOrders:   40,
		MaxReceipts: 40,
		MaxScan:     24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	registerDeliverable(t, ledger, "vip", 900)
	enrollDeliveryAccount(t, ledger, "u-3")
	submitReceipt(t, ledger, "rcpt-2", "u-2", "pass", 1)
	if got := ledger.ProductCount(); got != 3 {
		t.Fatalf("ProductCount() = %d, want 3", got)
	}
	if got := ledger.AccountCount(); got != 3 {
		t.Fatalf("AccountCount() = %d, want 3", got)
	}
	if got := ledger.ReceiptCount(); got != 2 {
		t.Fatalf("ReceiptCount() = %d, want 2", got)
	}
	if got := ledger.OrderCount(); got != 2 {
		t.Fatalf("OrderCount() = %d, want 2", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 5 || stats.Products != 3 || stats.Accounts != 3 {
		t.Fatalf("Stats() = %+v, want three products, three accounts and five rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterProductsAndEnrollAccounts(t *testing.T) {
	ledger := newDelivery(t)
	registerDeliverable(t, ledger, "gems", 100)
	view, ok := ledger.Product("gems")
	if !ok || view.Product != "gems" || view.Price != 100 || view.Delivered != 0 || view.Granted != 0 {
		t.Fatalf("Product(gems) = %+v/%v, want a priced product with no movement", view, ok)
	}
	if err := ledger.RegisterProduct(impl.ProductSpec{Product: "gems", Price: 100}); !errors.Is(err, impl.ErrDuplicateProduct) {
		t.Fatalf("repeated RegisterProduct = %v, want ErrDuplicateProduct", err)
	}
	if err := ledger.RegisterProduct(impl.ProductSpec{Product: "", Price: 100}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterProduct with an empty identifier = %v, want ErrArgument", err)
	}
	if err := ledger.RegisterProduct(impl.ProductSpec{Product: "free", Price: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterProduct with no price = %v, want ErrArgument", err)
	}
	if err := ledger.RegisterProduct(impl.ProductSpec{Product: "debt", Price: -1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterProduct with a negative price = %v, want ErrArgument", err)
	}
	registerDeliverable(t, ledger, "pass", 500)
	registerDeliverable(t, ledger, "vip", 900)
	registerDeliverable(t, ledger, "skin", 300)
	if err := ledger.RegisterProduct(impl.ProductSpec{Product: "extra", Price: 1}); !errors.Is(err, impl.ErrProductLimit) {
		t.Fatalf("RegisterProduct past the cap = %v, want ErrProductLimit", err)
	}
	account := enrollDeliveryAccount(t, ledger, "u-1")
	if account.Account != "u-1" || account.Orders != 0 || account.Delivered != 0 || account.Granted != 0 || account.Refunded != 0 {
		t.Fatalf("EnrollAccount(u-1) = %+v, want an empty account", account)
	}
	if _, err := ledger.EnrollAccount("u-1"); !errors.Is(err, impl.ErrDuplicateAccount) {
		t.Fatalf("repeated EnrollAccount = %v, want ErrDuplicateAccount", err)
	}
	if _, err := ledger.EnrollAccount(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("EnrollAccount with an empty identifier = %v, want ErrArgument", err)
	}
	wantDeliveryStrings(t, "Products()", ledger.Products(), []string{"gems", "pass", "skin", "vip"})
	wantDeliveryStrings(t, "Accounts()", ledger.Accounts(), []string{"u-1"})
	stats := ledger.Stats()
	if stats.Rejected != 7 || stats.Products != 4 || stats.Accounts != 1 {
		t.Fatalf("Stats() = %+v, want four products, one account and seven rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSubmitOpensOrderAndBindsReceipt(t *testing.T) {
	ledger := newDelivery(t)
	registerDeliverable(t, ledger, "gems", 100)
	enrollDeliveryAccount(t, ledger, "u-1")
	before := ledger.Generation()
	order := submitReceipt(t, ledger, "rcpt-1", "u-1", "gems", 3)
	if order.Order == "" || order.Receipt != "rcpt-1" || order.Account != "u-1" || order.Product != "gems" || order.Qty != 3 || order.Amount != 300 {
		t.Fatalf("Submit = %+v, want a three-unit gems order for 300", order)
	}
	if order.State != impl.OrderSubmitted || order.Attempt != 0 || order.Day != 1 {
		t.Fatalf("Submit state = %+v, want an order awaiting delivery on day 1", order)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	if view, ok := ledger.Receipt("rcpt-1"); !ok || view.State != impl.ReceiptBound || view.Order != order.Order || view.Account != "u-1" {
		t.Fatalf("Receipt(rcpt-1) = %+v/%v, want the receipt bound to the order", view, ok)
	}
	wantDeliveryStrings(t, "Receipts()", ledger.Receipts(), []string{"rcpt-1"})
	wantDeliveryStrings(t, "Orders(u-1)", ledger.Orders("u-1"), []string{order.Order})
	wantDeliveryStrings(t, "PendingOrders()", ledger.PendingOrders(), []string{order.Order})
	if view, ok := ledger.Order(order.Order); !ok || view.State != impl.OrderSubmitted || view.Amount != 300 {
		t.Fatalf("Order(%s) = %+v/%v, want the submitted order", order.Order, view, ok)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Orders != 1 || view.Delivered != 0 || view.Granted != 0 {
		t.Fatalf("Account(u-1) = %+v/%v, want one open order", view, ok)
	}
	if _, err := ledger.Submit("rcpt-1", "u-1", "gems", 1); !errors.Is(err, impl.ErrDuplicateReceipt) {
		t.Fatalf("repeated Submit with the same receipt = %v, want ErrDuplicateReceipt", err)
	}
	stats := ledger.Stats()
	if stats.Submits != 1 || stats.Rejected != 1 || stats.Submitted != 1 {
		t.Fatalf("Stats() = %+v, want one submission and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginAndCommitDeliverGrants(t *testing.T) {
	ledger := newDelivery(t)
	registerDeliverable(t, ledger, "gems", 100)
	enrollDeliveryAccount(t, ledger, "u-1")
	order := submitReceipt(t, ledger, "rcpt-1", "u-1", "gems", 2)
	start := startDelivery(t, ledger, order.Order)
	if start.Order != order.Order || start.Receipt != "rcpt-1" || start.Qty != 2 || start.Amount != 200 || start.Attempt == 0 {
		t.Fatalf("BeginDeliver = %+v, want a two-unit attempt with a token", start)
	}
	if view, ok := ledger.Order(order.Order); !ok || view.State != impl.OrderDelivering || view.Attempt != start.Attempt {
		t.Fatalf("Order(%s) = %+v/%v, want the attempt in flight", order.Order, view, ok)
	}
	wantDeliveryStrings(t, "PendingOrders()", ledger.PendingOrders(), []string{order.Order})
	before := ledger.Generation()
	done := finishDelivery(t, ledger, order.Order, start.Attempt)
	if done.State != impl.OrderDelivered || done.Attempt != 0 {
		t.Fatalf("CommitDeliver = %+v, want a delivered order with no attempt in flight", done)
	}
	if got := ledger.Generation(); got != before+1 {
		t.Fatalf("Generation() = %d, want %d", got, before+1)
	}
	if view, ok := ledger.Product("gems"); !ok || view.Delivered != 2 || view.Granted != 200 {
		t.Fatalf("Product(gems) = %+v/%v, want two units and 200 granted", view, ok)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Delivered != 1 || view.Granted != 2 || view.Orders != 1 {
		t.Fatalf("Account(u-1) = %+v/%v, want one delivered order", view, ok)
	}
	if view, ok := ledger.Receipt("rcpt-1"); !ok || view.State != impl.ReceiptRedeemed {
		t.Fatalf("Receipt(rcpt-1) = %+v/%v, want a redeemed receipt", view, ok)
	}
	wantDeliveryStrings(t, "PendingOrders() after the delivery", ledger.PendingOrders(), nil)
	if _, err := ledger.CommitDeliver(order.Order, start.Attempt); !errors.Is(err, impl.ErrNotDelivering) {
		t.Fatalf("repeated CommitDeliver = %v, want ErrNotDelivering", err)
	}
	stats := ledger.Stats()
	if stats.Starts != 1 || stats.UnitsGranted != 2 || stats.Delivered != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one delivery of two units", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortDeliverReturnsToSubmitted(t *testing.T) {
	ledger := newDelivery(t)
	registerDeliverable(t, ledger, "gems", 100)
	enrollDeliveryAccount(t, ledger, "u-1")
	order := submitReceipt(t, ledger, "rcpt-1", "u-1", "gems", 1)
	first := startDelivery(t, ledger, order.Order)
	report := abortDelivery(t, ledger, order.Order, first.Attempt)
	if report.State != impl.OrderSubmitted || report.Attempt != 0 {
		t.Fatalf("AbortDeliver = %+v, want the order back to awaiting delivery", report)
	}
	if _, err := ledger.CommitDeliver(order.Order, first.Attempt); !errors.Is(err, impl.ErrNotDelivering) {
		t.Fatalf("CommitDeliver after the abort = %v, want ErrNotDelivering", err)
	}
	second := startDelivery(t, ledger, order.Order)
	if second.Attempt == first.Attempt {
		t.Fatalf("BeginDeliver reused the aborted attempt %d", second.Attempt)
	}
	finishDelivery(t, ledger, order.Order, second.Attempt)
	if view, ok := ledger.Order(order.Order); !ok || view.State != impl.OrderDelivered {
		t.Fatalf("Order(%s) = %+v/%v, want the confirmed order", order.Order, view, ok)
	}
	if view, ok := ledger.Product("gems"); !ok || view.Delivered != 1 || view.Granted != 100 {
		t.Fatalf("Product(gems) = %+v/%v, want one delivered unit", view, ok)
	}
	stats := ledger.Stats()
	if stats.Starts != 2 || stats.Aborts != 1 || stats.UnitsGranted != 1 || stats.Delivered != 1 {
		t.Fatalf("Stats() = %+v, want two starts, one abort and one delivery", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRefundBeforeDeliveryVoidsOrder(t *testing.T) {
	ledger := newDelivery(t)
	registerDeliverable(t, ledger, "gems", 100)
	enrollDeliveryAccount(t, ledger, "u-1")
	order := submitReceipt(t, ledger, "rcpt-1", "u-1", "gems", 3)
	refund := refundDelivery(t, ledger, order.Order)
	if refund.Order != order.Order || refund.Account != "u-1" || refund.Product != "gems" || refund.Qty != 3 {
		t.Fatalf("Refund = %+v, want the full three-unit refund", refund)
	}
	if view, ok := ledger.Order(order.Order); !ok || view.State != impl.OrderRefunded {
		t.Fatalf("Order(%s) = %+v/%v, want the refunded order", order.Order, view, ok)
	}
	if view, ok := ledger.Receipt("rcpt-1"); !ok || view.State != impl.ReceiptVoided {
		t.Fatalf("Receipt(rcpt-1) = %+v/%v, want a voided receipt", view, ok)
	}
	wantDeliveryStrings(t, "PendingOrders()", ledger.PendingOrders(), nil)
	if view, ok := ledger.RefundOf(order.Order); !ok || view != refund {
		t.Fatalf("RefundOf(%s) = %+v/%v, want the accepted refund", order.Order, view, ok)
	}
	if _, err := ledger.Refund(order.Order); !errors.Is(err, impl.ErrAlreadyRefunded) {
		t.Fatalf("repeated Refund = %v, want ErrAlreadyRefunded", err)
	}
	if _, err := ledger.BeginDeliver(order.Order); !errors.Is(err, impl.ErrNotSubmitted) {
		t.Fatalf("BeginDeliver of a refunded order = %v, want ErrNotSubmitted", err)
	}
	if _, err := ledger.Submit("rcpt-1", "u-1", "gems", 1); !errors.Is(err, impl.ErrDuplicateReceipt) {
		t.Fatalf("Submit of a voided receipt = %v, want ErrDuplicateReceipt", err)
	}
	stats := ledger.Stats()
	if stats.Refunds != 1 || stats.Rejected != 3 || stats.UnitsGranted != 0 {
		t.Fatalf("Stats() = %+v, want one refund and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSubmissions(t *testing.T) {
	ledger := newDelivery(t)
	registerDeliverable(t, ledger, "gems", 100)
	registerDeliverable(t, ledger, "pass", 500)
	enrollDeliveryAccount(t, ledger, "u-1")
	enrollDeliveryAccount(t, ledger, "u-2")
	if _, err := ledger.Submit("", "u-1", "gems", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Submit with an empty receipt = %v, want ErrArgument", err)
	}
	if _, err := ledger.Submit("rcpt-1", "", "gems", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Submit with an empty account = %v, want ErrArgument", err)
	}
	if _, err := ledger.Submit("rcpt-1", "u-1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Submit with an empty product = %v, want ErrArgument", err)
	}
	if _, err := ledger.Submit("rcpt-1", "u-1", "gems", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Submit with a zero quantity = %v, want ErrArgument", err)
	}
	if _, err := ledger.Submit("rcpt-1", "u-1", "gems", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Submit with a negative quantity = %v, want ErrArgument", err)
	}
	if _, err := ledger.Submit("rcpt-1", "ghost", "gems", 1); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Submit for an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.Submit("rcpt-1", "u-1", "ghost", 1); !errors.Is(err, impl.ErrUnknownProduct) {
		t.Fatalf("Submit for an unknown product = %v, want ErrUnknownProduct", err)
	}
	first := submitReceipt(t, ledger, "rcpt-1", "u-1", "gems", 1)
	if _, err := ledger.Submit("rcpt-1", "u-2", "pass", 1); !errors.Is(err, impl.ErrDuplicateReceipt) {
		t.Fatalf("Submit of a bound receipt = %v, want ErrDuplicateReceipt", err)
	}
	orderCapped := impl.NewIAPDelivery(impl.Config{
		MaxProducts: 2,
		MaxAccounts: 2,
		MaxOrders:   2,
		MaxReceipts: 8,
		MaxScan:     8,
	})
	registerDeliverable(t, orderCapped, "gems", 100)
	enrollDeliveryAccount(t, orderCapped, "a-1")
	one := submitReceipt(t, orderCapped, "rcpt-a", "a-1", "gems", 1)
	refundDelivery(t, orderCapped, one.Order)
	two := submitReceipt(t, orderCapped, "rcpt-b", "a-1", "gems", 1)
	refundDelivery(t, orderCapped, two.Order)
	if _, err := orderCapped.Submit("rcpt-c", "a-1", "gems", 1); !errors.Is(err, impl.ErrOrderLimit) {
		t.Fatalf("Submit past the order cap = %v, want ErrOrderLimit", err)
	}
	receiptCapped := impl.NewIAPDelivery(impl.Config{
		MaxProducts: 2,
		MaxAccounts: 2,
		MaxOrders:   8,
		MaxReceipts: 2,
		MaxScan:     8,
	})
	registerDeliverable(t, receiptCapped, "gems", 100)
	enrollDeliveryAccount(t, receiptCapped, "b-1")
	submitReceipt(t, receiptCapped, "rcpt-a", "b-1", "gems", 1)
	submitReceipt(t, receiptCapped, "rcpt-b", "b-1", "gems", 1)
	if _, err := receiptCapped.Submit("rcpt-c", "b-1", "gems", 1); !errors.Is(err, impl.ErrReceiptLimit) {
		t.Fatalf("Submit past the receipt cap = %v, want ErrReceiptLimit", err)
	}
	if view, ok := ledger.Order(first.Order); !ok || view.State != impl.OrderSubmitted {
		t.Fatalf("Order(%s) = %+v/%v, want the accepted order unchanged", first.Order, view, ok)
	}
	stats := ledger.Stats()
	if stats.Submits != 1 || stats.Rejected != 8 || stats.Submitted != 1 {
		t.Fatalf("Stats() = %+v, want one submission and eight rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDeliveriesInWrongState(t *testing.T) {
	ledger := newDelivery(t)
	registerDeliverable(t, ledger, "gems", 100)
	enrollDeliveryAccount(t, ledger, "u-1")
	order := submitReceipt(t, ledger, "rcpt-1", "u-1", "gems", 1)
	if _, err := ledger.CommitDeliver(order.Order, 1); !errors.Is(err, impl.ErrNotDelivering) {
		t.Fatalf("CommitDeliver without a start = %v, want ErrNotDelivering", err)
	}
	if _, err := ledger.AbortDeliver(order.Order, 1); !errors.Is(err, impl.ErrNotDelivering) {
		t.Fatalf("AbortDeliver without a start = %v, want ErrNotDelivering", err)
	}
	start := startDelivery(t, ledger, order.Order)
	if _, err := ledger.BeginDeliver(order.Order); !errors.Is(err, impl.ErrNotDelivering) {
		t.Fatalf("repeated BeginDeliver = %v, want ErrNotDelivering", err)
	}
	if _, err := ledger.CommitDeliver(order.Order, start.Attempt+1); !errors.Is(err, impl.ErrStaleAttempt) {
		t.Fatalf("CommitDeliver with a foreign attempt = %v, want ErrStaleAttempt", err)
	}
	if _, err := ledger.AbortDeliver(order.Order, start.Attempt+1); !errors.Is(err, impl.ErrStaleAttempt) {
		t.Fatalf("AbortDeliver with a foreign attempt = %v, want ErrStaleAttempt", err)
	}
	if _, err := ledger.CommitDeliver("order-999", 1); !errors.Is(err, impl.ErrUnknownOrder) {
		t.Fatalf("CommitDeliver of an unknown order = %v, want ErrUnknownOrder", err)
	}
	if _, err := ledger.AbortDeliver("order-999", 1); !errors.Is(err, impl.ErrUnknownOrder) {
		t.Fatalf("AbortDeliver of an unknown order = %v, want ErrUnknownOrder", err)
	}
	if _, err := ledger.BeginDeliver("order-999"); !errors.Is(err, impl.ErrUnknownOrder) {
		t.Fatalf("BeginDeliver of an unknown order = %v, want ErrUnknownOrder", err)
	}
	abortDelivery(t, ledger, order.Order, start.Attempt)
	if view, ok := ledger.Order(order.Order); !ok || view.State != impl.OrderSubmitted || view.Attempt != 0 {
		t.Fatalf("Order(%s) = %+v/%v, want the awaiting order after the abort", order.Order, view, ok)
	}
	stats := ledger.Stats()
	if stats.Rejected != 8 || stats.Starts != 1 || stats.Aborts != 1 {
		t.Fatalf("Stats() = %+v, want one start, one abort and eight rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRefunds(t *testing.T) {
	ledger := newDelivery(t)
	registerDeliverable(t, ledger, "gems", 100)
	enrollDeliveryAccount(t, ledger, "u-1")
	if _, err := ledger.Refund("order-999"); !errors.Is(err, impl.ErrUnknownOrder) {
		t.Fatalf("Refund of an unknown order = %v, want ErrUnknownOrder", err)
	}
	first := submitReceipt(t, ledger, "rcpt-1", "u-1", "gems", 1)
	refundDelivery(t, ledger, first.Order)
	if _, err := ledger.Refund(first.Order); !errors.Is(err, impl.ErrAlreadyRefunded) {
		t.Fatalf("repeated Refund = %v, want ErrAlreadyRefunded", err)
	}
	second := submitReceipt(t, ledger, "rcpt-2", "u-1", "gems", 2)
	start := startDelivery(t, ledger, second.Order)
	finishDelivery(t, ledger, second.Order, start.Attempt)
	refund := refundDelivery(t, ledger, second.Order)
	if refund.Order != second.Order || refund.Qty != 2 {
		t.Fatalf("Refund of a delivered order = %+v, want the two units returned", refund)
	}
	if _, err := ledger.Refund(second.Order); !errors.Is(err, impl.ErrAlreadyRefunded) {
		t.Fatalf("repeated Refund of a delivered order = %v, want ErrAlreadyRefunded", err)
	}
	if view, ok := ledger.Receipt("rcpt-2"); !ok || view.State != impl.ReceiptVoided {
		t.Fatalf("Receipt(rcpt-2) = %+v/%v, want a voided receipt", view, ok)
	}
	if view, ok := ledger.Receipt("rcpt-9"); ok || view.Receipt != "" {
		t.Fatalf("Receipt(rcpt-9) = %+v/%v, want no row", view, ok)
	}
	if got := ledger.Orders("ghost"); len(got) != 0 {
		t.Fatalf("Orders(ghost) = %v, want none", got)
	}
	if view, ok := ledger.Account("u-1"); !ok || view.Refunded != 2 {
		t.Fatalf("Account(u-1) = %+v/%v, want two refunds recorded", view, ok)
	}
	stats := ledger.Stats()
	if stats.Refunds != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two refunds and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOrderAndReceiptCaps(t *testing.T) {
	receiptCapped := impl.NewIAPDelivery(impl.Config{
		MaxProducts: 2,
		MaxAccounts: 2,
		MaxOrders:   4,
		MaxReceipts: 2,
		MaxScan:     8,
	})
	registerDeliverable(t, receiptCapped, "gems", 100)
	enrollDeliveryAccount(t, receiptCapped, "a-1")
	submitReceipt(t, receiptCapped, "rcpt-a", "a-1", "gems", 1)
	submitReceipt(t, receiptCapped, "rcpt-b", "a-1", "gems", 1)
	if _, err := receiptCapped.Submit("rcpt-c", "a-1", "gems", 1); !errors.Is(err, impl.ErrReceiptLimit) {
		t.Fatalf("Submit past the receipt cap = %v, want ErrReceiptLimit", err)
	}
	if got := receiptCapped.ReceiptCount(); got != 2 {
		t.Fatalf("ReceiptCount() = %d, want 2", got)
	}
	orderCapped := impl.NewIAPDelivery(impl.Config{
		MaxProducts: 2,
		MaxAccounts: 2,
		MaxOrders:   2,
		MaxReceipts: 8,
		MaxScan:     8,
	})
	registerDeliverable(t, orderCapped, "gems", 100)
	enrollDeliveryAccount(t, orderCapped, "b-1")
	first := submitReceipt(t, orderCapped, "rcpt-a", "b-1", "gems", 1)
	refundDelivery(t, orderCapped, first.Order)
	second := submitReceipt(t, orderCapped, "rcpt-b", "b-1", "gems", 1)
	refundDelivery(t, orderCapped, second.Order)
	if _, err := orderCapped.Submit("rcpt-c", "b-1", "gems", 1); !errors.Is(err, impl.ErrOrderLimit) {
		t.Fatalf("Submit past the order cap = %v, want ErrOrderLimit", err)
	}
	if got := orderCapped.OrderCount(); got != 2 {
		t.Fatalf("OrderCount() = %d, want 2", got)
	}
	if err := receiptCapped.Configure(impl.Config{
		MaxProducts: 1,
		MaxAccounts: 2,
		MaxOrders:   4,
		MaxReceipts: 1,
		MaxScan:     8,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the receipt count = %v, want ErrConfig", err)
	}
	if got := receiptCapped.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := receiptCapped.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnReceiptIndex(t *testing.T) {
	ledger := impl.NewIAPDelivery(impl.Config{
		MaxProducts: 2,
		MaxAccounts: 6,
		MaxOrders:   32,
		MaxReceipts: 32,
		MaxScan:     16,
	})
	registerDeliverable(t, ledger, "gems", 100)
	accounts := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, account := range accounts {
		enrollDeliveryAccount(t, ledger, account)
	}
	orders := make([]impl.OrderView, 0, len(accounts))
	for i, account := range accounts {
		receipt := "rcpt-" + account
		orders = append(orders, submitReceipt(t, ledger, receipt, account, "gems", i+1))
	}
	for _, order := range orders {
		start := startDelivery(t, ledger, order.Order)
		finishDelivery(t, ledger, order.Order, start.Attempt)
	}
	if got := ledger.Stats().Scanned; got < 1 || got > 16 {
		t.Fatalf("Stats().Scanned = %d, want between 1 and 16", got)
	}
	if view, ok := ledger.Product("gems"); !ok || view.Delivered != 21 || view.Granted != 2100 {
		t.Fatalf("Product(gems) = %+v/%v, want 21 units delivered", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsOrderFlow(t *testing.T) {
	source := newDelivery(t)
	registerDeliverable(t, source, "gems", 100)
	registerDeliverable(t, source, "pass", 500)
	enrollDeliveryAccount(t, source, "u-1")
	enrollDeliveryAccount(t, source, "u-2")
	done := submitReceipt(t, source, "rcpt-1", "u-1", "gems", 2)
	start := startDelivery(t, source, done.Order)
	finishDelivery(t, source, done.Order, start.Attempt)
	held := submitReceipt(t, source, "rcpt-2", "u-2", "pass", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewIAPDelivery(impl.Config{
		MaxProducts: 8,
		MaxAccounts: 9,
		MaxOrders:   50,
		MaxReceipts: 50,
		MaxScan:     30,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDeliveryConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.CurrentDay(); got != source.CurrentDay() {
		t.Fatalf("CurrentDay() after restore = %d, want %d", got, source.CurrentDay())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view, ok := fresh.Product("gems"); !ok || view.Delivered != 2 || view.Granted != 200 {
		t.Fatalf("Product(gems) after restore = %+v/%v, want the delivered units", view, ok)
	}
	if view, ok := fresh.Account("u-1"); !ok || view.Delivered != 1 || view.Granted != 2 {
		t.Fatalf("Account(u-1) after restore = %+v/%v, want the granted units", view, ok)
	}
	if view, ok := fresh.Receipt("rcpt-1"); !ok || view.State != impl.ReceiptRedeemed {
		t.Fatalf("Receipt(rcpt-1) after restore = %+v/%v, want the redeemed receipt", view, ok)
	}
	if view, ok := fresh.Receipt("rcpt-2"); !ok || view.State != impl.ReceiptBound {
		t.Fatalf("Receipt(rcpt-2) after restore = %+v/%v, want the bound receipt", view, ok)
	}
	wantDeliveryStrings(t, "PendingOrders() after restore", fresh.PendingOrders(), []string{held.Order})
	if view, ok := fresh.Order(done.Order); !ok || view.State != impl.OrderDelivered {
		t.Fatalf("Order(%s) after restore = %+v/%v, want the delivered order", done.Order, view, ok)
	}
	next := submitReceipt(t, fresh, "rcpt-3", "u-1", "gems", 1)
	startNext := startDelivery(t, fresh, next.Order)
	finishDelivery(t, fresh, next.Order, startNext.Attempt)
	if view, ok := fresh.Product("gems"); !ok || view.Delivered != 3 || view.Granted != 300 {
		t.Fatalf("Product(gems) after one more delivery = %+v/%v, want three units", view, ok)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newDelivery(t)
	registerDeliverable(t, ledger, "gems", 100)
	enrollDeliveryAccount(t, ledger, "u-1")
	order := submitReceipt(t, ledger, "rcpt-1", "u-1", "gems", 2)
	start := startDelivery(t, ledger, order.Order)
	finishDelivery(t, ledger, order.Order, start.Attempt)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := ledger.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-delivery-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if view, ok := ledger.Product("gems"); !ok || view.Delivered != 2 || view.Granted != 200 {
			t.Fatalf("Product(gems) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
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
	if view, ok := ledger.Receipt("rcpt-1"); !ok || view.State != impl.ReceiptRedeemed {
		t.Fatalf("Receipt(rcpt-1) after restore = %+v/%v, want the redeemed receipt", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelDeliveriesOnDistinctReceipts(t *testing.T) {
	ledger := impl.NewIAPDelivery(impl.Config{
		MaxProducts: 2,
		MaxAccounts: 6,
		MaxOrders:   32,
		MaxReceipts: 32,
		MaxScan:     16,
	})
	registerDeliverable(t, ledger, "gems", 100)
	accounts := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, account := range accounts {
		enrollDeliveryAccount(t, ledger, account)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(accounts))
	for i, account := range accounts {
		wg.Add(1)
		go func(index int, account string) {
			defer wg.Done()
			receipt := "rcpt-" + account
			order, err := ledger.Submit(receipt, account, "gems", index+1)
			if err != nil {
				failures <- err
				return
			}
			start, err := ledger.BeginDeliver(order.Order)
			if err != nil {
				failures <- err
				return
			}
			if _, err := ledger.CommitDeliver(order.Order, start.Attempt); err != nil {
				failures <- err
			}
		}(i, account)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel delivery: %v", err)
	}
	for _, account := range accounts {
		if view, ok := ledger.Account(account); !ok || view.Delivered != 1 || view.Granted < 1 {
			t.Fatalf("Account(%s) = %+v/%v, want one delivered order", account, view, ok)
		}
	}
	if view, ok := ledger.Product("gems"); !ok || view.Delivered != 21 || view.Granted != 2100 {
		t.Fatalf("Product(gems) = %+v/%v, want 21 units delivered", view, ok)
	}
	if got := ledger.ReceiptCount(); got != 6 {
		t.Fatalf("ReceiptCount() = %d, want 6", got)
	}
	stats := ledger.Stats()
	if stats.Submits != 6 || stats.Starts != 6 || stats.Refunds != 0 || stats.Rejected != 0 || stats.Delivered != 6 {
		t.Fatalf("Stats() = %+v, want six parallel deliveries over distinct receipts", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

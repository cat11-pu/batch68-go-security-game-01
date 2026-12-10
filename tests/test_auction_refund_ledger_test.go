package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-auction-refund-ledger"
)

func testRefundConfig() impl.Config {
	return impl.Config{
		MaxOrders:  4,
		MaxRefunds: 8,
		MaxScan:    16,
	}
}

func newRefundLedger(t *testing.T) *impl.RefundLedger {
	t.Helper()
	return impl.NewRefundLedger(testRefundConfig())
}

func registerOrder(t *testing.T, ledger *impl.RefundLedger, orderID, buyerID, sellerID string, amount, deadline int64) impl.OrderView {
	t.Helper()
	view, err := ledger.RegisterOrder(orderID, buyerID, sellerID, amount, deadline)
	if err != nil {
		t.Fatalf("RegisterOrder(%s, %s, %s, %d, %d): %v", orderID, buyerID, sellerID, amount, deadline, err)
	}
	return view
}

func requestRefund(t *testing.T, ledger *impl.RefundLedger, orderID, refundID string, amount, at int64) impl.RefundView {
	t.Helper()
	view, err := ledger.RequestRefund(orderID, refundID, amount, at)
	if err != nil {
		t.Fatalf("RequestRefund(%s, %s, %d, %d): %v", orderID, refundID, amount, at, err)
	}
	return view
}

func approveRefund(t *testing.T, ledger *impl.RefundLedger, refundID string, at int64) impl.RefundView {
	t.Helper()
	view, err := ledger.ApproveRefund(refundID, at)
	if err != nil {
		t.Fatalf("ApproveRefund(%s, %d): %v", refundID, at, err)
	}
	return view
}

func TestNewRefundLedgerReportsEmptyBoard(t *testing.T) {
	ledger := newRefundLedger(t)
	if got := ledger.Config(); got != testRefundConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRefundConfig())
	}
	if view, ok := ledger.OrderInfo("o1"); ok || view.ID != "" {
		t.Fatalf("OrderInfo(o1) = %+v/%v, want an unknown order", view, ok)
	}
	if view, ok := ledger.RefundInfo("r1"); ok || view.ID != "" {
		t.Fatalf("RefundInfo(r1) = %+v/%v, want an unknown refund", view, ok)
	}
	if got := ledger.OrderRefunds("o1"); len(got) != 0 {
		t.Fatalf("OrderRefunds(o1) = %v, want none", got)
	}
	if got := ledger.BuyerOrders("alice"); len(got) != 0 {
		t.Fatalf("BuyerOrders(alice) = %v, want none", got)
	}
	if got := ledger.SellerOrders("seller"); len(got) != 0 {
		t.Fatalf("SellerOrders(seller) = %v, want none", got)
	}
	if got := ledger.Refundable("o1"); got != 0 {
		t.Fatalf("Refundable(o1) = %d, want 0", got)
	}
	if got := ledger.PendingTotal(); got != 0 {
		t.Fatalf("PendingTotal() = %d, want 0", got)
	}
	if got := ledger.RefundedTotal(); got != 0 {
		t.Fatalf("RefundedTotal() = %d, want 0", got)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if got := ledger.RefundCount(); got != 0 {
		t.Fatalf("RefundCount() = %d, want 0", got)
	}
	if got := ledger.OrderCount(); got != 0 {
		t.Fatalf("OrderCount() = %d, want 0", got)
	}
	if got := ledger.LastRefund(); got != (impl.RefundView{}) {
		t.Fatalf("LastRefund() = %+v, want zero", got)
	}
	if got := ledger.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if got := ledger.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	view := registerOrder(t, ledger, "o1", "alice", "seller", 100, 2000)
	if view != (impl.OrderView{ID: "o1", Buyer: "alice", Seller: "seller", Amount: 100, Refunded: 0, Pending: 0, Deadline: 2000, Revision: 0}) {
		t.Fatalf("RegisterOrder(o1, alice, seller, 100, 2000) = %+v, want an untouched order", view)
	}
	if got := ledger.OrderCount(); got != 1 {
		t.Fatalf("OrderCount() = %d, want 1", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want registering an order to leave the revision untouched", got)
	}
}

func TestConfigureAppliesNarrowBounds(t *testing.T) {
	cfg := testRefundConfig()
	cfg.MaxOrders = 1
	cfg.MaxRefunds = 1
	ledger := impl.NewRefundLedger(cfg)
	if err := ledger.Configure(impl.Config{MaxOrders: 0, MaxRefunds: 1, MaxScan: 4}); !errors.Is(err, impl.ErrRefundConfig) {
		t.Fatalf("Configure with a zero order bound = %v, want ErrRefundConfig", err)
	}
	if got := ledger.Config(); got != cfg {
		t.Fatalf("Config() after a rejected Configure = %+v, want %+v", got, cfg)
	}
	registerOrder(t, ledger, "o1", "alice", "seller", 100, 2000)
	requestRefund(t, ledger, "o1", "r1", 10, 1000)
	if _, err := ledger.RegisterOrder("o2", "bob", "seller", 100, 2000); !errors.Is(err, impl.ErrOrderLimit) {
		t.Fatalf("RegisterOrder past the order capacity = %v, want ErrOrderLimit", err)
	}
	if _, err := ledger.RequestRefund("o1", "r2", 10, 1000); !errors.Is(err, impl.ErrRefundLimit) {
		t.Fatalf("RequestRefund past the refund capacity = %v, want ErrRefundLimit", err)
	}
	if err := ledger.Configure(testRefundConfig()); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := ledger.Config(); got != testRefundConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRefundConfig())
	}
	registerOrder(t, ledger, "o2", "bob", "seller", 100, 2000)
	requestRefund(t, ledger, "o2", "r2", 10, 1000)
	if got := ledger.OrderCount(); got != 2 {
		t.Fatalf("OrderCount() = %d, want 2 after widening", got)
	}
	if got := ledger.RefundCount(); got != 2 {
		t.Fatalf("RefundCount() = %d, want 2 after widening", got)
	}
	if got := ledger.Stats().RejectedOps; got != 2 {
		t.Fatalf("Stats().RejectedOps = %d, want 2", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want two accepted requests", got)
	}
}

func TestRegisterOrderValidatesAmounts(t *testing.T) {
	cfg := testRefundConfig()
	cfg.MaxOrders = 2
	ledger := impl.NewRefundLedger(cfg)
	if _, err := ledger.RegisterOrder("", "alice", "seller", 100, 2000); !errors.Is(err, impl.ErrRefundArgument) {
		t.Fatalf("RegisterOrder with an empty id = %v, want ErrRefundArgument", err)
	}
	if _, err := ledger.RegisterOrder("o0", "", "seller", 100, 2000); !errors.Is(err, impl.ErrRefundArgument) {
		t.Fatalf("RegisterOrder with an empty buyer = %v, want ErrRefundArgument", err)
	}
	if _, err := ledger.RegisterOrder("o0", "alice", "", 100, 2000); !errors.Is(err, impl.ErrRefundArgument) {
		t.Fatalf("RegisterOrder with an empty seller = %v, want ErrRefundArgument", err)
	}
	if _, err := ledger.RegisterOrder("o0", "alice", "seller", 0, 2000); !errors.Is(err, impl.ErrRefundArgument) {
		t.Fatalf("RegisterOrder with a zero amount = %v, want ErrRefundArgument", err)
	}
	if _, err := ledger.RegisterOrder("o0", "alice", "seller", -5, 2000); !errors.Is(err, impl.ErrRefundArgument) {
		t.Fatalf("RegisterOrder with a negative amount = %v, want ErrRefundArgument", err)
	}
	if _, err := ledger.RegisterOrder("o0", "alice", "seller", 100, 0); !errors.Is(err, impl.ErrRefundArgument) {
		t.Fatalf("RegisterOrder with a zero deadline = %v, want ErrRefundArgument", err)
	}
	view := registerOrder(t, ledger, "o1", "alice", "seller", 100, 2000)
	if view != (impl.OrderView{ID: "o1", Buyer: "alice", Seller: "seller", Amount: 100, Refunded: 0, Pending: 0, Deadline: 2000, Revision: 0}) {
		t.Fatalf("RegisterOrder(o1, alice, seller, 100, 2000) = %+v, want an untouched order", view)
	}
	if _, err := ledger.RegisterOrder("o1", "bob", "seller", 100, 2000); !errors.Is(err, impl.ErrDuplicateOrder) {
		t.Fatalf("repeated RegisterOrder = %v, want ErrDuplicateOrder", err)
	}
	registerOrder(t, ledger, "o2", "bob", "seller", 100, 2000)
	if _, err := ledger.RegisterOrder("o3", "carol", "seller", 100, 2000); !errors.Is(err, impl.ErrOrderLimit) {
		t.Fatalf("RegisterOrder past the order capacity = %v, want ErrOrderLimit", err)
	}
	if got := ledger.OrderCount(); got != 2 {
		t.Fatalf("OrderCount() = %d, want 2", got)
	}
	if got := ledger.Stats().RejectedOps; got != 8 {
		t.Fatalf("Stats().RejectedOps = %d, want 8", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestRequestRefundReservesAmount(t *testing.T) {
	ledger := newRefundLedger(t)
	registerOrder(t, ledger, "o1", "alice", "seller", 100, 2000)
	view := requestRefund(t, ledger, "o1", "r1", 30, 1000)
	want := impl.RefundView{ID: "r1", Order: "o1", Amount: 30, State: impl.RefundRequested, RequestedAt: 1000, SettledAt: 0, Revision: 1}
	if view != want {
		t.Fatalf("RequestRefund(o1, r1, 30, 1000) = %+v, want %+v", view, want)
	}
	if got, ok := ledger.OrderInfo("o1"); !ok || got != (impl.OrderView{ID: "o1", Buyer: "alice", Seller: "seller", Amount: 100, Refunded: 0, Pending: 30, Deadline: 2000, Revision: 1}) {
		t.Fatalf("OrderInfo(o1) = %+v/%v, want thirty reserved", got, ok)
	}
	if got := ledger.Refundable("o1"); got != 70 {
		t.Fatalf("Refundable(o1) = %d, want 70", got)
	}
	if got := ledger.PendingTotal(); got != 30 {
		t.Fatalf("PendingTotal() = %d, want 30", got)
	}
	if got := ledger.RefundedTotal(); got != 0 {
		t.Fatalf("RefundedTotal() = %d, want 0", got)
	}
	if got := ledger.PendingCount(); got != 1 {
		t.Fatalf("PendingCount() = %d, want 1", got)
	}
	if got := ledger.OrderRefunds("o1"); len(got) != 1 || got[0] != want {
		t.Fatalf("OrderRefunds(o1) = %+v, want the requested refund", got)
	}
	if got := ledger.LastRefund(); got != want {
		t.Fatalf("LastRefund() = %+v, want the requested refund", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestApproveRefundSettlesOrder(t *testing.T) {
	ledger := newRefundLedger(t)
	registerOrder(t, ledger, "o1", "alice", "seller", 100, 2000)
	requestRefund(t, ledger, "o1", "r1", 30, 1000)
	view := approveRefund(t, ledger, "r1", 1010)
	want := impl.RefundView{ID: "r1", Order: "o1", Amount: 30, State: impl.RefundApproved, RequestedAt: 1000, SettledAt: 1010, Revision: 2}
	if view != want {
		t.Fatalf("ApproveRefund(r1, 1010) = %+v, want %+v", view, want)
	}
	if got, ok := ledger.OrderInfo("o1"); !ok || got != (impl.OrderView{ID: "o1", Buyer: "alice", Seller: "seller", Amount: 100, Refunded: 30, Pending: 0, Deadline: 2000, Revision: 2}) {
		t.Fatalf("OrderInfo(o1) = %+v/%v, want thirty refunded", got, ok)
	}
	if got := ledger.Refundable("o1"); got != 70 {
		t.Fatalf("Refundable(o1) = %d, want 70", got)
	}
	if got := ledger.RefundedTotal(); got != 30 {
		t.Fatalf("RefundedTotal() = %d, want 30", got)
	}
	if got := ledger.PendingTotal(); got != 0 {
		t.Fatalf("PendingTotal() = %d, want 0", got)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if _, err := ledger.ApproveRefund("r1", 1020); !errors.Is(err, impl.ErrRefundState) {
		t.Fatalf("repeated ApproveRefund = %v, want ErrRefundState", err)
	}
	if got := ledger.Stats().Approved; got != 1 {
		t.Fatalf("Stats().Approved = %d, want 1", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestRejectRefundReleasesReservation(t *testing.T) {
	ledger := newRefundLedger(t)
	registerOrder(t, ledger, "o1", "alice", "seller", 100, 2000)
	requestRefund(t, ledger, "o1", "r1", 30, 1000)
	view, err := ledger.RejectRefund("r1", 1010)
	if err != nil {
		t.Fatalf("RejectRefund(r1, 1010): %v", err)
	}
	if view != (impl.RefundView{ID: "r1", Order: "o1", Amount: 30, State: impl.RefundRejected, RequestedAt: 1000, SettledAt: 1010, Revision: 2}) {
		t.Fatalf("RejectRefund(r1, 1010) = %+v, want the rejected refund", view)
	}
	if view, ok := ledger.OrderInfo("o1"); !ok || view.Refunded != 0 || view.Pending != 0 || view.Revision != 2 {
		t.Fatalf("OrderInfo(o1) = %+v/%v, want the reservation released", view, ok)
	}
	if got := ledger.Refundable("o1"); got != 100 {
		t.Fatalf("Refundable(o1) = %d, want 100", got)
	}
	if got := ledger.PendingTotal(); got != 0 {
		t.Fatalf("PendingTotal() = %d, want 0", got)
	}
	if _, err := ledger.RejectRefund("r1", 1020); !errors.Is(err, impl.ErrRefundState) {
		t.Fatalf("repeated RejectRefund = %v, want ErrRefundState", err)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestRequestRefundRejectsOverAmount(t *testing.T) {
	ledger := newRefundLedger(t)
	registerOrder(t, ledger, "o1", "alice", "seller", 100, 2000)
	requestRefund(t, ledger, "o1", "r1", 60, 1000)
	if _, err := ledger.RequestRefund("o1", "r2", 50, 1001); !errors.Is(err, impl.ErrRefundAmount) {
		t.Fatalf("RequestRefund past the remaining balance = %v, want ErrRefundAmount", err)
	}
	if _, err := ledger.RequestRefund("o1", "r2", 0, 1001); !errors.Is(err, impl.ErrRefundArgument) {
		t.Fatalf("RequestRefund with a zero amount = %v, want ErrRefundArgument", err)
	}
	if _, err := ledger.RequestRefund("o1", "r2", -5, 1001); !errors.Is(err, impl.ErrRefundArgument) {
		t.Fatalf("RequestRefund with a negative amount = %v, want ErrRefundArgument", err)
	}
	approveRefund(t, ledger, "r1", 1010)
	if _, err := ledger.RequestRefund("o1", "r2", 41, 1020); !errors.Is(err, impl.ErrRefundAmount) {
		t.Fatalf("RequestRefund past the post-approval balance = %v, want ErrRefundAmount", err)
	}
	requestRefund(t, ledger, "o1", "r2", 40, 1030)
	if got := ledger.Refundable("o1"); got != 0 {
		t.Fatalf("Refundable(o1) = %d, want 0", got)
	}
	if got := ledger.PendingTotal(); got != 40 {
		t.Fatalf("PendingTotal() = %d, want 40", got)
	}
	if got := ledger.Stats().RejectedOps; got != 4 {
		t.Fatalf("Stats().RejectedOps = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestRequestRefundRejectsClosedWindow(t *testing.T) {
	ledger := newRefundLedger(t)
	registerOrder(t, ledger, "o1", "alice", "seller", 100, 1500)
	requestRefund(t, ledger, "o1", "r1", 10, 1500)
	if _, err := ledger.RequestRefund("o1", "r1", 10, 1400); !errors.Is(err, impl.ErrDuplicateRefund) {
		t.Fatalf("repeated refund identifier = %v, want ErrDuplicateRefund", err)
	}
	if _, err := ledger.RequestRefund("o1", "r2", 10, 1501); !errors.Is(err, impl.ErrRefundWindowClosed) {
		t.Fatalf("RequestRefund after the deadline = %v, want ErrRefundWindowClosed", err)
	}
	if _, err := ledger.RequestRefund("ghost", "r3", 10, 1400); !errors.Is(err, impl.ErrUnknownOrder) {
		t.Fatalf("RequestRefund on an unknown order = %v, want ErrUnknownOrder", err)
	}
	if _, err := ledger.RequestRefund("o1", "", 10, 1400); !errors.Is(err, impl.ErrRefundArgument) {
		t.Fatalf("RequestRefund with an empty identifier = %v, want ErrRefundArgument", err)
	}
	if got := ledger.RefundCount(); got != 1 {
		t.Fatalf("RefundCount() = %d, want 1", got)
	}
	if got := ledger.PendingTotal(); got != 10 {
		t.Fatalf("PendingTotal() = %d, want 10", got)
	}
	if got := ledger.Stats().RejectedOps; got != 4 {
		t.Fatalf("Stats().RejectedOps = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestApproveAndRejectRejectClockBackwards(t *testing.T) {
	ledger := newRefundLedger(t)
	registerOrder(t, ledger, "o1", "alice", "seller", 100, 2000)
	requestRefund(t, ledger, "o1", "r1", 30, 1000)
	if _, err := ledger.ApproveRefund("r1", 999); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("ApproveRefund before the request = %v, want ErrClockBackwards", err)
	}
	if _, err := ledger.RejectRefund("r1", 999); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("RejectRefund before the request = %v, want ErrClockBackwards", err)
	}
	if _, err := ledger.ApproveRefund("ghost", 1000); !errors.Is(err, impl.ErrUnknownRefund) {
		t.Fatalf("ApproveRefund on an unknown refund = %v, want ErrUnknownRefund", err)
	}
	if _, err := ledger.RejectRefund("ghost", 1000); !errors.Is(err, impl.ErrUnknownRefund) {
		t.Fatalf("RejectRefund on an unknown refund = %v, want ErrUnknownRefund", err)
	}
	approveRefund(t, ledger, "r1", 1000)
	if got := ledger.Stats().RejectedOps; got != 4 {
		t.Fatalf("Stats().RejectedOps = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestExpireRequestsHonoursBudget(t *testing.T) {
	cfg := testRefundConfig()
	cfg.MaxOrders = 8
	cfg.MaxRefunds = 8
	cfg.MaxScan = 2
	ledger := impl.NewRefundLedger(cfg)
	for i := 0; i < 5; i++ {
		orderID := "o" + string(rune('0'+i))
		refundID := "r" + string(rune('0'+i))
		registerOrder(t, ledger, orderID, "buyer", "seller", 100, 2000)
		requestRefund(t, ledger, orderID, refundID, 100, 1000)
	}
	first, err := ledger.ExpireRequests(1001)
	if err != nil {
		t.Fatalf("first ExpireRequests: %v", err)
	}
	if first != (impl.ExpireReport{Scanned: 2, Expired: 2, Released: 200, Revision: 6}) {
		t.Fatalf("first ExpireRequests = %+v, want two expired at revision 6", first)
	}
	second, err := ledger.ExpireRequests(1001)
	if err != nil {
		t.Fatalf("second ExpireRequests: %v", err)
	}
	if second != (impl.ExpireReport{Scanned: 2, Expired: 2, Released: 200, Revision: 7}) {
		t.Fatalf("second ExpireRequests = %+v, want two more expired at revision 7", second)
	}
	third, err := ledger.ExpireRequests(1001)
	if err != nil {
		t.Fatalf("third ExpireRequests: %v", err)
	}
	if third != (impl.ExpireReport{Scanned: 1, Expired: 1, Released: 100, Revision: 8}) {
		t.Fatalf("third ExpireRequests = %+v, want the last request expired at revision 8", third)
	}
	fourth, err := ledger.ExpireRequests(1001)
	if err != nil {
		t.Fatalf("fourth ExpireRequests: %v", err)
	}
	if fourth != (impl.ExpireReport{Scanned: 0, Expired: 0, Released: 0, Revision: 8}) {
		t.Fatalf("fourth ExpireRequests = %+v, want no pending request left", fourth)
	}
	if got := ledger.LastExpire(); got != fourth {
		t.Fatalf("LastExpire() = %+v, want the fourth pass", got)
	}
	if got := ledger.PendingTotal(); got != 0 {
		t.Fatalf("PendingTotal() = %d, want 0", got)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	for i := 0; i < 5; i++ {
		orderID := "o" + string(rune('0'+i))
		refundID := "r" + string(rune('0'+i))
		if got := ledger.Refundable(orderID); got != 100 {
			t.Fatalf("Refundable(%s) = %d, want 100", orderID, got)
		}
		if view, ok := ledger.RefundInfo(refundID); !ok || view.State != impl.RefundExpired {
			t.Fatalf("RefundInfo(%s) = %+v/%v, want an expired refund", refundID, view, ok)
		}
	}
	if got := ledger.Stats().Expired; got != 5 {
		t.Fatalf("Stats().Expired = %d, want 5", got)
	}
	if got := ledger.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
}

func TestCompactDropsSettledOrders(t *testing.T) {
	ledger := newRefundLedger(t)
	registerOrder(t, ledger, "o1", "alice", "seller", 100, 5000)
	registerOrder(t, ledger, "o2", "bob", "seller", 100, 5000)
	registerOrder(t, ledger, "o3", "carol", "seller", 100, 5000)
	requestRefund(t, ledger, "o1", "r1", 30, 1000)
	approveRefund(t, ledger, "r1", 1010)
	requestRefund(t, ledger, "o2", "r2", 20, 1020)
	reject, err := ledger.RejectRefund("r2", 1020)
	if err != nil {
		t.Fatalf("RejectRefund(r2, 1020): %v", err)
	}
	if reject.State != impl.RefundRejected {
		t.Fatalf("RejectRefund(r2, 1020) = %+v, want a rejected refund", reject)
	}
	requestRefund(t, ledger, "o3", "r3", 50, 1030)
	report, err := ledger.Compact(1025)
	if err != nil {
		t.Fatalf("Compact(1025): %v", err)
	}
	if report != (impl.CompactionReport{Revision: 6, Before: 3, After: 1, Dropped: 2, RefundsDropped: 2, Scanned: 3}) {
		t.Fatalf("Compact(1025) = %+v, want the two settled orders dropped", report)
	}
	if _, ok := ledger.OrderInfo("o1"); ok {
		t.Fatal("a dropped settled order is still visible")
	}
	if _, ok := ledger.RefundInfo("r1"); ok {
		t.Fatal("a dropped order's refund is still visible")
	}
	if view, ok := ledger.OrderInfo("o3"); !ok || view.Pending != 50 {
		t.Fatalf("OrderInfo(o3) = %+v/%v, want the pending request preserved", view, ok)
	}
	if view, ok := ledger.RefundInfo("r3"); !ok || view.State != impl.RefundRequested {
		t.Fatalf("RefundInfo(r3) = %+v/%v, want the pending request preserved", view, ok)
	}
	report, err = ledger.Compact(1040)
	if err != nil {
		t.Fatalf("second Compact(1040): %v", err)
	}
	if report != (impl.CompactionReport{Revision: 6, Before: 1, After: 1, Dropped: 0, RefundsDropped: 0, Scanned: 1}) {
		t.Fatalf("second Compact(1040) = %+v, want the pending order kept", report)
	}
	if got := ledger.LastCompaction(); got != report {
		t.Fatalf("LastCompaction() = %+v, want the second pass", got)
	}
	if got := ledger.Stats().Compactions; got != 2 {
		t.Fatalf("Stats().Compactions = %d, want 2", got)
	}
	if got := ledger.OrderCount(); got != 1 {
		t.Fatalf("OrderCount() = %d, want 1", got)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
}

func TestBuyerAndSellerIndexes(t *testing.T) {
	ledger := newRefundLedger(t)
	registerOrder(t, ledger, "o1", "alice", "x", 100, 2000)
	registerOrder(t, ledger, "o2", "bob", "x", 100, 2000)
	registerOrder(t, ledger, "o3", "alice", "y", 100, 2000)
	alice := ledger.BuyerOrders("alice")
	if len(alice) != 2 || alice[0].ID != "o1" || alice[1].ID != "o3" {
		t.Fatalf("BuyerOrders(alice) = %+v, want o1 then o3", alice)
	}
	bob := ledger.BuyerOrders("bob")
	if len(bob) != 1 || bob[0].ID != "o2" {
		t.Fatalf("BuyerOrders(bob) = %+v, want o2", bob)
	}
	sold := ledger.SellerOrders("x")
	if len(sold) != 2 || sold[0].ID != "o1" || sold[1].ID != "o2" {
		t.Fatalf("SellerOrders(x) = %+v, want o1 then o2", sold)
	}
	if got := ledger.SellerOrders("y"); len(got) != 1 || got[0].ID != "o3" {
		t.Fatalf("SellerOrders(y) = %+v, want o3", got)
	}
	if got := ledger.BuyerOrders("ghost"); len(got) != 0 {
		t.Fatalf("BuyerOrders(ghost) = %v, want none", got)
	}
	if got := ledger.SellerOrders("ghost"); len(got) != 0 {
		t.Fatalf("SellerOrders(ghost) = %v, want none", got)
	}
	if got := ledger.OrderCount(); got != 3 {
		t.Fatalf("OrderCount() = %d, want 3", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestSummaryAndStats(t *testing.T) {
	ledger := newRefundLedger(t)
	registerOrder(t, ledger, "o1", "alice", "seller", 100, 2000)
	requestRefund(t, ledger, "o1", "r1", 30, 1000)
	approveRefund(t, ledger, "r1", 1010)
	requestRefund(t, ledger, "o1", "r2", 20, 1020)
	if _, err := ledger.RejectRefund("r2", 1025); err != nil {
		t.Fatalf("RejectRefund(r2, 1025): %v", err)
	}
	requestRefund(t, ledger, "o1", "r3", 10, 1030)
	if got := ledger.Summary(); got != (impl.Summary{Orders: 1, Refunds: 3, Pending: 10, Approved: 1, Rejected: 1, Expired: 0, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three refunds with one pending", got)
	}
	stats := ledger.Stats()
	if stats.Orders != 1 || stats.Requested != 3 || stats.Approved != 1 || stats.Rejected != 1 || stats.Expired != 0 {
		t.Fatalf("Stats() = %+v, want three requests with one approval and one rejection", stats)
	}
	if stats.Pending != 10 || stats.Refunded != 30 {
		t.Fatalf("Stats() = %+v, want ten pending and thirty refunded", stats)
	}
	if got := ledger.Refundable("o1"); got != 60 {
		t.Fatalf("Refundable(o1) = %d, want 60", got)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	ledger := newRefundLedger(t)
	registerOrder(t, ledger, "o1", "alice", "seller", 100, 2000)
	registerOrder(t, ledger, "o2", "bob", "seller", 200, 3000)
	requestRefund(t, ledger, "o1", "r1", 30, 1000)
	approveRefund(t, ledger, "r1", 1010)
	requestRefund(t, ledger, "o2", "r2", 50, 1020)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRefundLedger(impl.Config{
		MaxOrders:  5,
		MaxRefunds: 6,
		MaxScan:    40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxOrders != 5 || got.MaxRefunds != 6 || got.MaxScan != 40 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	if view, ok := fresh.OrderInfo("o1"); !ok || view != (impl.OrderView{ID: "o1", Buyer: "alice", Seller: "seller", Amount: 100, Refunded: 30, Pending: 0, Deadline: 2000, Revision: 2}) {
		t.Fatalf("OrderInfo(o1) after restore = %+v/%v, want thirty refunded", view, ok)
	}
	if view, ok := fresh.OrderInfo("o2"); !ok || view != (impl.OrderView{ID: "o2", Buyer: "bob", Seller: "seller", Amount: 200, Refunded: 0, Pending: 50, Deadline: 3000, Revision: 3}) {
		t.Fatalf("OrderInfo(o2) after restore = %+v/%v, want fifty reserved", view, ok)
	}
	if view, ok := fresh.RefundInfo("r1"); !ok || view.State != impl.RefundApproved || view.SettledAt != 1010 {
		t.Fatalf("RefundInfo(r1) after restore = %+v/%v, want the approved refund", view, ok)
	}
	if view, ok := fresh.RefundInfo("r2"); !ok || view.State != impl.RefundRequested || view.RequestedAt != 1020 {
		t.Fatalf("RefundInfo(r2) after restore = %+v/%v, want the requested refund", view, ok)
	}
	if got := fresh.PendingTotal(); got != 50 {
		t.Fatalf("PendingTotal() after restore = %d, want 50", got)
	}
	if got := fresh.RefundedTotal(); got != 30 {
		t.Fatalf("RefundedTotal() after restore = %d, want 30", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	requestRefund(t, fresh, "o2", "r3", 40, 1100)
	if got := fresh.Refundable("o2"); got != 110 {
		t.Fatalf("Refundable(o2) = %d, want 110 after the new request", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-refund-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrRefundSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrRefundSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.OrderInfo("o2"); !ok || view.Pending != 90 || view.Revision != 4 {
			t.Fatalf("OrderInfo(o2) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
}

func TestParallelRequestsOnDistinctOrders(t *testing.T) {
	cfg := testRefundConfig()
	cfg.MaxOrders = 8
	cfg.MaxRefunds = 8
	ledger := impl.NewRefundLedger(cfg)
	for i := 0; i < 6; i++ {
		orderID := "o" + string(rune('0'+i))
		buyerID := "b" + string(rune('0'+i))
		registerOrder(t, ledger, orderID, buyerID, "seller", 100, 2000)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	for i := 0; i < 6; i++ {
		orderID := "o" + string(rune('0'+i))
		refundID := "r" + string(rune('0'+i))
		wg.Add(1)
		go func(order, refund string) {
			defer wg.Done()
			if _, err := ledger.RequestRefund(order, refund, 10, 1000); err != nil {
				failures <- err
			}
		}(orderID, refundID)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("RequestRefund: %v", err)
	}
	for i := 0; i < 6; i++ {
		orderID := "o" + string(rune('0'+i))
		if view, ok := ledger.OrderInfo(orderID); !ok || view.Pending != 10 {
			t.Fatalf("OrderInfo(%s) = %+v/%v, want ten reserved", orderID, view, ok)
		}
	}
	if got := ledger.PendingTotal(); got != 60 {
		t.Fatalf("PendingTotal() = %d, want 60", got)
	}
	if got := ledger.PendingCount(); got != 6 {
		t.Fatalf("PendingCount() = %d, want 6", got)
	}
	if got := ledger.Stats().Requested; got != 6 {
		t.Fatalf("Stats().Requested = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
}

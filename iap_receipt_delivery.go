package task

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math"
	"sort"
	"strconv"
	"sync"
)

// ErrNotImplemented is retained for source compatibility with the exercise
// scaffold. Implemented operations never return it.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the in-app purchase delivery ledger.
var (
	ErrConfig           = errors.New("invalid delivery config")
	ErrArgument         = errors.New("invalid delivery argument")
	ErrUnknownProduct   = errors.New("unknown product")
	ErrDuplicateProduct = errors.New("product already registered")
	ErrProductLimit     = errors.New("product table full")
	ErrUnknownAccount   = errors.New("unknown account")
	ErrDuplicateAccount = errors.New("account already enrolled")
	ErrAccountLimit     = errors.New("account table full")
	ErrUnknownOrder     = errors.New("unknown order")
	ErrOrderLimit       = errors.New("order ledger full")
	ErrUnknownReceipt   = errors.New("unknown receipt")
	ErrDuplicateReceipt = errors.New("receipt already redeemed or bound")
	ErrReceiptLimit     = errors.New("receipt ledger full")
	ErrNotSubmitted     = errors.New("order is not awaiting delivery")
	ErrNotDelivering    = errors.New("order has no delivery in flight")
	ErrStaleAttempt     = errors.New("delivery attempt does not match the one in flight")
	ErrReceiptVoided    = errors.New("receipt was voided by a refund")
	ErrAlreadyRefunded  = errors.New("order already refunded")
	ErrSnapshot         = errors.New("malformed delivery snapshot")
	ErrInvariant        = errors.New("delivery ledger invariant violated")
)

// Config bounds one in-app purchase delivery ledger.
type Config struct {
	MaxProducts int // products that may be registered
	MaxAccounts int // accounts that may be enrolled
	MaxOrders   int // orders the flow may hold, in any state
	MaxReceipts int // receipts the ledger may hold
	MaxScan     int // index entries one operation may inspect
}

// ProductSpec declares one deliverable product and its unit price.
type ProductSpec struct {
	Product string
	Price   int64
}

// OrderState is the lifecycle position of one purchase order.
type OrderState int

// Order states reported by the ledger.
const (
	OrderSubmitted OrderState = iota
	OrderDelivering
	OrderDelivered
	OrderRefunded
)

// ReceiptState is the redemption position of one receipt.
type ReceiptState int

// Receipt states reported by the ledger.
const (
	ReceiptBound ReceiptState = iota
	ReceiptRedeemed
	ReceiptVoided
)

// ProductView reports one product and its delivery totals.
type ProductView struct {
	Product   string
	Price     int64
	Delivered int   // units delivered net of refund clawbacks
	Granted   int64 // amount delivered net of refund clawbacks
	Revision  uint64
}

// AccountView reports one enrolled account.
type AccountView struct {
	Account   string
	Orders    int
	Delivered int // delivered orders net of refunds
	Granted   int // units granted net of refund clawbacks
	Refunded  int
	Revision  uint64
}

// ReceiptView reports one receipt.
type ReceiptView struct {
	Receipt  string
	Account  string
	Product  string
	Order    string
	State    ReceiptState
	Revision uint64
}

// OrderView reports one purchase order.
type OrderView struct {
	Order    string
	Receipt  string
	Account  string
	Product  string
	Qty      int
	Amount   int64
	State    OrderState
	Attempt  uint64 // delivery attempt in flight, 0 when none
	Day      uint64
	Scanned  int
	Revision uint64
}

// DeliveryView is the outcome of one accepted delivery start.
type DeliveryView struct {
	Order    string
	Receipt  string
	Account  string
	Product  string
	Qty      int
	Amount   int64
	Attempt  uint64
	Revision uint64
}

// RefundView is the outcome of one accepted refund.
type RefundView struct {
	Order    string
	Account  string
	Product  string
	Qty      int
	Granted  int // account units left after the clawback
	Revision uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Products   int
	Accounts   int
	Submitted  int
	Delivering int
	Delivered  int
	Refunded   int
	Granted    int
	Revision   uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Products     int64
	Accounts     int64
	Submits      int64
	Starts       int64
	Aborts       int64
	Refunds      int64
	Rejected     int64
	Restores     int64
	UnitsGranted int64
	UnitsClawed  int64
	Submitted    int
	Delivering   int
	Delivered    int
	Refunded     int
	Scanned      int // entries inspected by the most recent accepted operation
	Revision     uint64
}

// productRow is one product with its delivery totals.
type productRow struct {
	spec      ProductSpec
	delivered int
	granted   int64
	revision  uint64
}

// accountRow keeps aggregate totals and a linked list of its orders. Keeping
// the list in the order rows avoids one map allocation per account.
type accountRow struct {
	account    string
	firstOrder int32
	lastOrder  int32
	orderCount int32
	refunded   int32
	delivered  int
	granted    int
	revision   uint64
}

// receiptRow is one receipt bound to one order.
type receiptRow struct {
	receipt  string
	revision uint64
	account  uint32
	product  uint32
	order    uint32
	state    uint8
}

// orderRow is one purchase order and its delivery attempt. nextOrder links the
// account's orders in submission order.
type orderRow struct {
	order         string
	amount        int64
	qty           int
	attempt       uint64
	day           uint64
	refundGranted int
	revision      uint64
	receipt       uint32
	account       uint32
	product       uint32
	nextOrder     int32
	state         uint8
	refunded      bool
}

const noOrder int32 = -1

// indexSlot packs an 8-bit hash tag and row index+1 into four bytes. A zero
// code marks an empty slot. The compact table is significantly smaller than one
// Go map per indexed entity family at the target scale.
type indexSlot struct {
	code uint32
}

const (
	indexHashBits = 8
	indexHashMask = (1 << indexHashBits) - 1
	indexPosLimit = 1 << (32 - indexHashBits)
)

type stringIndex struct {
	slots []indexSlot
	count int
}

func hashString(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

func packIndexSlot(hash, pos uint32) uint32 {
	return (pos+1)<<indexHashBits | hash&indexHashMask
}

func indexStep(hash uint32) uint32 {
	return hash>>indexHashBits | 1
}

func indexLocation(hash, probe, mask uint32) uint32 {
	return (hash + probe*indexStep(hash)) & mask
}

func (x *stringIndex) find(key string, keyAt func(int) string) (int, bool) {
	if len(x.slots) == 0 {
		return 0, false
	}
	h := hashString(key)
	mask := uint32(len(x.slots) - 1)
	for probe := uint32(0); ; probe++ {
		code := x.slots[indexLocation(h, probe, mask)].code
		if code == 0 {
			return 0, false
		}
		if code&indexHashMask == h&indexHashMask {
			i := int(code>>indexHashBits) - 1
			if keyAt(i) == key {
				return i, true
			}
		}
	}
}

func (x *stringIndex) putRaw(hash, pos uint32) {
	mask := uint32(len(x.slots) - 1)
	for probe := uint32(0); ; probe++ {
		at := indexLocation(hash, probe, mask)
		if x.slots[at].code == 0 {
			x.slots[at] = indexSlot{code: packIndexSlot(hash, pos-1)}
			return
		}
	}
}

func (x *stringIndex) grow(keyAt func(int) string) {
	old := x.slots
	x.slots = make([]indexSlot, len(old)*2)
	for _, slot := range old {
		if slot.code != 0 {
			pos := slot.code >> indexHashBits
			i := int(pos - 1)
			x.putRaw(hashString(keyAt(i)), pos)
		}
	}
}

func (x *stringIndex) insert(key string, row int, keyAt func(int) string) {
	pos := uint32(row + 1)
	if pos >= indexPosLimit {
		panic("delivery index capacity exceeded")
	}
	if len(x.slots) == 0 {
		x.slots = make([]indexSlot, 8)
	}
	if (x.count+1)*5 > len(x.slots)*4 {
		x.grow(keyAt)
	}
	x.putRaw(hashString(key), pos)
	x.count++
}

func (x *stringIndex) rebuild(n int, keyAt func(int) string) {
	if n >= indexPosLimit {
		panic("delivery index capacity exceeded")
	}
	size := 8
	for size*4 < n*5 {
		size <<= 1
	}
	x.slots = make([]indexSlot, size)
	x.count = 0
	for i := 0; i < n; i++ {
		x.putRaw(hashString(keyAt(i)), uint32(i+1))
		x.count++
	}
}

// IAPDelivery arbitrates the receipt ledger and the order flow. All rows are
// kept in compact slices; each family has an open-addressed string index.
type IAPDelivery struct {
	cfg Config

	mu         sync.Mutex
	day        uint64
	revision   uint64
	orderSeq   uint64
	attemptSeq uint64
	products   []productRow
	accounts   []accountRow
	receipts   []receiptRow
	orders     []orderRow
	productIdx stringIndex
	accountIdx stringIndex
	receiptIdx stringIndex
	orderIdx   stringIndex
	lastSubmit OrderView
	lastStart  DeliveryView
	lastPay    RefundView
	stats      Stats
}

// NewIAPDelivery builds a usable, empty ledger with the given bounds. The
// ledger starts on day 1 with revision 0.
func NewIAPDelivery(cfg Config) *IAPDelivery {
	return &IAPDelivery{cfg: cfg, day: 1}
}

func (d *IAPDelivery) productKey(i int) string { return d.products[i].spec.Product }
func (d *IAPDelivery) accountKey(i int) string { return d.accounts[i].account }
func (d *IAPDelivery) receiptKey(i int) string { return d.receipts[i].receipt }
func (d *IAPDelivery) orderKey(i int) string   { return d.orders[i].order }

func (d *IAPDelivery) reject(err error) error {
	d.stats.Rejected++
	return err
}

// Config returns the bounds the ledger was built with.
func (d *IAPDelivery) Config() Config {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive; the product, account, order and receipt caps must not fall below
// the rows already held. Existing orders, receipts and grants keep their
// values.
func (d *IAPDelivery) Configure(cfg Config) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if cfg.MaxProducts <= 0 || cfg.MaxAccounts <= 0 || cfg.MaxOrders <= 0 ||
		cfg.MaxReceipts <= 0 || cfg.MaxScan <= 0 ||
		cfg.MaxProducts < len(d.products) || cfg.MaxAccounts < len(d.accounts) ||
		cfg.MaxOrders < len(d.orders) || cfg.MaxReceipts < len(d.receipts) {
		return d.reject(ErrConfig)
	}
	d.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (d *IAPDelivery) Generation() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.revision
}

// CurrentDay reports the day the ledger is on.
func (d *IAPDelivery) CurrentDay() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.day
}

// RegisterProduct declares one deliverable product. The identifier must be
// non-empty and unique and the price must be positive.
func (d *IAPDelivery) RegisterProduct(spec ProductSpec) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if spec.Product == "" || spec.Price <= 0 {
		return d.reject(ErrArgument)
	}
	if _, ok := d.productIdx.find(spec.Product, d.productKey); ok {
		return d.reject(ErrDuplicateProduct)
	}
	if len(d.products) >= d.cfg.MaxProducts {
		return d.reject(ErrProductLimit)
	}
	d.revision++
	d.products = append(d.products, productRow{spec: spec, revision: d.revision})
	d.productIdx.insert(spec.Product, len(d.products)-1, d.productKey)
	d.stats.Products = int64(len(d.products))
	d.stats.Revision = d.revision
	return nil
}

// Product reports one registered product.
func (d *IAPDelivery) Product(product string) (ProductView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	i, ok := d.productIdx.find(product, d.productKey)
	if !ok {
		return ProductView{}, false
	}
	p := &d.products[i]
	return ProductView{Product: p.spec.Product, Price: p.spec.Price, Delivered: p.delivered, Granted: p.granted, Revision: p.revision}, true
}

// Products lists the products in ascending identifier order.
func (d *IAPDelivery) Products() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, len(d.products))
	for i := range d.products {
		out[i] = d.products[i].spec.Product
	}
	sort.Strings(out)
	return out
}

// ProductCount reports how many products are registered.
func (d *IAPDelivery) ProductCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.products)
}

// EnrollAccount registers one player account.
func (d *IAPDelivery) EnrollAccount(account string) (AccountView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if account == "" {
		return AccountView{}, d.reject(ErrArgument)
	}
	if _, ok := d.accountIdx.find(account, d.accountKey); ok {
		return AccountView{}, d.reject(ErrDuplicateAccount)
	}
	if len(d.accounts) >= d.cfg.MaxAccounts {
		return AccountView{}, d.reject(ErrAccountLimit)
	}
	d.revision++
	d.accounts = append(d.accounts, accountRow{account: account, firstOrder: noOrder, lastOrder: noOrder, revision: d.revision})
	d.accountIdx.insert(account, len(d.accounts)-1, d.accountKey)
	d.stats.Accounts = int64(len(d.accounts))
	d.stats.Revision = d.revision
	return d.accountView(len(d.accounts) - 1), nil
}

func (d *IAPDelivery) accountView(i int) AccountView {
	a := &d.accounts[i]
	return AccountView{Account: a.account, Orders: int(a.orderCount), Delivered: a.delivered, Granted: a.granted, Refunded: int(a.refunded), Revision: a.revision}
}

// Account reports one enrolled account.
func (d *IAPDelivery) Account(account string) (AccountView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	i, ok := d.accountIdx.find(account, d.accountKey)
	if !ok {
		return AccountView{}, false
	}
	return d.accountView(i), true
}

// Accounts lists the enrolled accounts in ascending identifier order.
func (d *IAPDelivery) Accounts() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, len(d.accounts))
	for i := range d.accounts {
		out[i] = d.accounts[i].account
	}
	sort.Strings(out)
	return out
}

// AccountCount reports how many accounts are enrolled.
func (d *IAPDelivery) AccountCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.accounts)
}

// Submit validates one receipt and opens one order for it. The receipt,
// account and product must be non-empty, the quantity must be positive, the
// receipt must not have been presented before, the account and product must
// exist and the order and receipt ledgers must have room. The order captures
// the price and the day.
func (d *IAPDelivery) Submit(receipt, account, product string, qty int) (OrderView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if receipt == "" || account == "" || product == "" || qty <= 0 {
		return OrderView{}, d.reject(ErrArgument)
	}
	if _, ok := d.receiptIdx.find(receipt, d.receiptKey); ok {
		return OrderView{}, d.reject(ErrDuplicateReceipt)
	}
	ai, ok := d.accountIdx.find(account, d.accountKey)
	if !ok {
		return OrderView{}, d.reject(ErrUnknownAccount)
	}
	pi, ok := d.productIdx.find(product, d.productKey)
	if !ok {
		return OrderView{}, d.reject(ErrUnknownProduct)
	}
	if len(d.orders) >= d.cfg.MaxOrders {
		return OrderView{}, d.reject(ErrOrderLimit)
	}
	if len(d.receipts) >= d.cfg.MaxReceipts {
		return OrderView{}, d.reject(ErrReceiptLimit)
	}
	price := d.products[pi].spec.Price
	if int64(qty) > math.MaxInt64/price {
		return OrderView{}, d.reject(ErrArgument)
	}
	amount := price * int64(qty)

	var order string
	for {
		d.orderSeq++
		if d.orderSeq == 0 {
			continue
		}
		order = "order-" + strconv.FormatUint(d.orderSeq, 10)
		if _, exists := d.orderIdx.find(order, d.orderKey); !exists {
			break
		}
	}

	d.revision++
	oi := len(d.orders)
	d.orders = append(d.orders, orderRow{
		order: order, receipt: uint32(len(d.receipts)), account: uint32(ai), product: uint32(pi),
		qty: qty, amount: amount, state: uint8(OrderSubmitted), day: d.day, nextOrder: noOrder, revision: d.revision,
	})
	d.orderIdx.insert(order, oi, d.orderKey)
	ri := len(d.receipts)
	d.receipts = append(d.receipts, receiptRow{
		receipt: receipt, account: uint32(ai), product: uint32(pi), order: uint32(oi), state: uint8(ReceiptBound), revision: d.revision,
	})
	d.receiptIdx.insert(receipt, ri, d.receiptKey)

	a := &d.accounts[ai]
	if a.firstOrder == noOrder {
		a.firstOrder = int32(oi)
	} else {
		d.orders[a.lastOrder].nextOrder = int32(oi)
	}
	a.lastOrder = int32(oi)
	a.orderCount++
	a.revision = d.revision

	d.stats.Submits++
	d.stats.Submitted++
	d.stats.Scanned = 1
	d.stats.Revision = d.revision
	view := d.orderView(oi, 1)
	d.lastSubmit = view
	return view, nil
}

func (d *IAPDelivery) orderView(i, scanned int) OrderView {
	o := &d.orders[i]
	return OrderView{
		Order: o.order, Receipt: d.receipts[o.receipt].receipt,
		Account: d.accounts[o.account].account, Product: d.products[o.product].spec.Product,
		Qty: o.qty, Amount: o.amount, State: OrderState(o.state), Attempt: o.attempt,
		Day: o.day, Scanned: scanned, Revision: o.revision,
	}
}

// Receipt reports one presented receipt.
func (d *IAPDelivery) Receipt(receipt string) (ReceiptView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	i, ok := d.receiptIdx.find(receipt, d.receiptKey)
	if !ok {
		return ReceiptView{}, false
	}
	r := &d.receipts[i]
	return ReceiptView{
		Receipt: r.receipt, Account: d.accounts[r.account].account,
		Product: d.products[r.product].spec.Product, Order: d.orders[r.order].order,
		State: ReceiptState(r.state), Revision: r.revision,
	}, true
}

// Receipts lists the presented receipts in ascending identifier order.
func (d *IAPDelivery) Receipts() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, len(d.receipts))
	for i := range d.receipts {
		out[i] = d.receipts[i].receipt
	}
	sort.Strings(out)
	return out
}

// ReceiptCount reports how many receipts the ledger holds.
func (d *IAPDelivery) ReceiptCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.receipts)
}

// Order reports one order in any state.
func (d *IAPDelivery) Order(order string) (OrderView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	i, ok := d.orderIdx.find(order, d.orderKey)
	if !ok {
		return OrderView{}, false
	}
	return d.orderView(i, 0), true
}

// Orders lists, in creation order, the orders of one account in any state.
func (d *IAPDelivery) Orders(account string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	ai, ok := d.accountIdx.find(account, d.accountKey)
	if !ok {
		return nil
	}
	var out []string
	for oi := d.accounts[ai].firstOrder; oi != noOrder; oi = d.orders[oi].nextOrder {
		out = append(out, d.orders[oi].order)
	}
	return out
}

// PendingOrders lists, in creation order, the orders still awaiting or inside a
// delivery.
func (d *IAPDelivery) PendingOrders() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for i := range d.orders {
		if d.orders[i].state == uint8(OrderSubmitted) || d.orders[i].state == uint8(OrderDelivering) {
			out = append(out, d.orders[i].order)
		}
	}
	return out
}

// OrderCount reports how many orders the flow holds.
func (d *IAPDelivery) OrderCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.orders)
}

// BeginDeliver opens the delivery of one order and returns the attempt token
// that confirms it. The order must be awaiting delivery, its receipt must still
// be bound and no other delivery may be in flight for it.
func (d *IAPDelivery) BeginDeliver(order string) (DeliveryView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	oi, ok := d.orderIdx.find(order, d.orderKey)
	if !ok {
		return DeliveryView{}, d.reject(ErrUnknownOrder)
	}
	o := &d.orders[oi]
	if o.state == uint8(OrderDelivering) {
		return DeliveryView{}, d.reject(ErrNotDelivering)
	}
	if o.state != uint8(OrderSubmitted) {
		return DeliveryView{}, d.reject(ErrNotSubmitted)
	}
	r := &d.receipts[o.receipt]
	if r.state != uint8(ReceiptBound) || r.order != uint32(oi) {
		return DeliveryView{}, d.reject(ErrReceiptVoided)
	}
	d.attemptSeq++
	if d.attemptSeq == 0 {
		d.attemptSeq++
	}
	d.revision++
	o.state = uint8(OrderDelivering)
	o.attempt = d.attemptSeq
	o.revision = d.revision
	d.stats.Starts++
	d.stats.Submitted--
	d.stats.Delivering++
	d.stats.Scanned = 1
	d.stats.Revision = d.revision
	view := DeliveryView{
		Order: o.order, Receipt: r.receipt, Account: d.accounts[o.account].account,
		Product: d.products[o.product].spec.Product, Qty: o.qty, Amount: o.amount,
		Attempt: o.attempt, Revision: d.revision,
	}
	d.lastStart = view
	return view, nil
}

// CommitDeliver confirms one delivery attempt. Confirmation must re-check, in
// the same critical section that grants the units, that the order is still
// delivering, that the attempt is the one in flight and that the receipt is
// still bound; the attempt is then turned into a delivered order and a redeemed
// receipt. A refund accepted between the start and the confirmation voids the
// whole attempt and no units may be granted.
func (d *IAPDelivery) CommitDeliver(order string, attempt uint64) (OrderView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	oi, ok := d.orderIdx.find(order, d.orderKey)
	if !ok {
		return OrderView{}, d.reject(ErrUnknownOrder)
	}
	o := &d.orders[oi]
	if o.state != uint8(OrderDelivering) {
		return OrderView{}, d.reject(ErrNotDelivering)
	}
	if o.attempt != attempt {
		return OrderView{}, d.reject(ErrStaleAttempt)
	}
	r := &d.receipts[o.receipt]
	if r.state != uint8(ReceiptBound) || r.order != uint32(oi) {
		return OrderView{}, d.reject(ErrReceiptVoided)
	}
	ai, pi := int(o.account), int(o.product)
	if ai < 0 || ai >= len(d.accounts) || pi < 0 || pi >= len(d.products) {
		return OrderView{}, d.reject(ErrInvariant)
	}
	a, p := &d.accounts[ai], &d.products[pi]
	if o.qty > 0 && (a.granted > math.MaxInt-o.qty || p.delivered > math.MaxInt-o.qty || a.delivered == math.MaxInt) {
		return OrderView{}, d.reject(ErrInvariant)
	}
	if o.qty > 0 && p.granted > math.MaxInt64-o.amount {
		return OrderView{}, d.reject(ErrInvariant)
	}

	d.revision++
	o.state = uint8(OrderDelivered)
	o.attempt = 0
	o.revision = d.revision
	r.state = uint8(ReceiptRedeemed)
	r.revision = d.revision
	a.delivered++
	a.granted += o.qty
	a.revision = d.revision
	p.delivered += o.qty
	p.granted += o.amount
	p.revision = d.revision
	d.stats.UnitsGranted += int64(o.qty)
	d.stats.Delivering--
	d.stats.Delivered++
	d.stats.Scanned = 2
	d.stats.Revision = d.revision
	return d.orderView(oi, 2), nil
}

// AbortDeliver closes one delivery attempt and puts the order back to awaiting
// delivery. The attempt token must match the one in flight.
func (d *IAPDelivery) AbortDeliver(order string, attempt uint64) (OrderView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	oi, ok := d.orderIdx.find(order, d.orderKey)
	if !ok {
		return OrderView{}, d.reject(ErrUnknownOrder)
	}
	o := &d.orders[oi]
	if o.state != uint8(OrderDelivering) {
		return OrderView{}, d.reject(ErrNotDelivering)
	}
	if o.attempt != attempt {
		return OrderView{}, d.reject(ErrStaleAttempt)
	}
	d.revision++
	o.state = uint8(OrderSubmitted)
	o.attempt = 0
	o.revision = d.revision
	d.stats.Aborts++
	d.stats.Delivering--
	d.stats.Submitted++
	d.stats.Scanned = 1
	d.stats.Revision = d.revision
	return d.orderView(oi, 1), nil
}

// Refund refunds one order. An order awaiting delivery or inside a delivery is
// voided and its receipt is voided; a delivered order is voided and its granted
// units are clawed back from the account and product totals. Each order may be
// refunded at most once.
func (d *IAPDelivery) Refund(order string) (RefundView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	oi, ok := d.orderIdx.find(order, d.orderKey)
	if !ok {
		return RefundView{}, d.reject(ErrUnknownOrder)
	}
	o := &d.orders[oi]
	if o.refunded || o.state == uint8(OrderRefunded) {
		return RefundView{}, d.reject(ErrAlreadyRefunded)
	}
	if o.state != uint8(OrderSubmitted) && o.state != uint8(OrderDelivering) && o.state != uint8(OrderDelivered) {
		return RefundView{}, d.reject(ErrInvariant)
	}
	r := &d.receipts[o.receipt]
	wantReceipt := ReceiptBound
	if o.state == uint8(OrderDelivered) {
		wantReceipt = ReceiptRedeemed
	}
	if r.state != uint8(wantReceipt) || r.order != uint32(oi) {
		return RefundView{}, d.reject(ErrReceiptVoided)
	}
	ai, pi := int(o.account), int(o.product)
	if ai < 0 || ai >= len(d.accounts) || pi < 0 || pi >= len(d.products) {
		return RefundView{}, d.reject(ErrInvariant)
	}
	a, p := &d.accounts[ai], &d.products[pi]
	if o.state == uint8(OrderDelivered) {
		if a.delivered <= 0 || a.granted < o.qty || p.delivered < o.qty || p.granted < o.amount {
			return RefundView{}, d.reject(ErrInvariant)
		}
	}

	oldState := o.state
	d.revision++
	if oldState == uint8(OrderDelivered) {
		a.delivered--
		a.granted -= o.qty
		p.delivered -= o.qty
		p.granted -= o.amount
		p.revision = d.revision
		d.stats.UnitsClawed += int64(o.qty)
	}
	o.state = uint8(OrderRefunded)
	o.attempt = 0
	o.refunded = true
	o.refundGranted = a.granted
	o.revision = d.revision
	r.state = uint8(ReceiptVoided)
	r.revision = d.revision
	a.refunded++
	a.revision = d.revision
	d.stats.Refunds++
	d.stats.Refunded++
	switch oldState {
	case uint8(OrderSubmitted):
		d.stats.Submitted--
	case uint8(OrderDelivering):
		d.stats.Delivering--
	case uint8(OrderDelivered):
		d.stats.Delivered--
	}
	d.stats.Scanned = 2
	d.stats.Revision = d.revision
	view := RefundView{
		Order: o.order, Account: a.account, Product: p.spec.Product, Qty: o.qty,
		Granted: a.granted, Revision: d.revision,
	}
	d.lastPay = view
	return view, nil
}

// RefundOf reports the refund accepted for one order.
func (d *IAPDelivery) RefundOf(order string) (RefundView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	i, ok := d.orderIdx.find(order, d.orderKey)
	if !ok {
		return RefundView{}, false
	}
	o := &d.orders[i]
	if !o.refunded {
		return RefundView{}, false
	}
	return RefundView{
		Order: o.order, Account: d.accounts[o.account].account,
		Product: d.products[o.product].spec.Product, Qty: o.qty,
		Granted: o.refundGranted, Revision: o.revision,
	}, true
}

// Summary reports the shape of the ledger.
func (d *IAPDelivery) Summary() Summary {
	d.mu.Lock()
	defer d.mu.Unlock()
	granted := 0
	for i := range d.accounts {
		granted += d.accounts[i].granted
	}
	return Summary{
		Products: len(d.products), Accounts: len(d.accounts),
		Submitted: d.stats.Submitted, Delivering: d.stats.Delivering,
		Delivered: d.stats.Delivered, Refunded: d.stats.Refunded,
		Granted: granted, Revision: d.revision,
	}
}

// Stats reports the counters of the ledger.
func (d *IAPDelivery) Stats() Stats {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.stats
	s.Products = int64(len(d.products))
	s.Accounts = int64(len(d.accounts))
	s.Revision = d.revision
	return s
}

// LastSubmit reports the most recent accepted receipt submission.
func (d *IAPDelivery) LastSubmit() OrderView {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastSubmit
}

// LastDelivery reports the most recent accepted delivery start.
func (d *IAPDelivery) LastDelivery() DeliveryView {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastStart
}

// LastRefund reports the most recent accepted refund.
func (d *IAPDelivery) LastRefund() RefundView {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastPay
}

const snapshotHeaderSize = 16

var snapshotMagic = [8]byte{'I', 'A', 'P', 'D', 'L', 'G', '0', '1'}

type snapshotEncoder struct{ b []byte }

func (e *snapshotEncoder) uint(v uint64) { e.b = binary.AppendUvarint(e.b, v) }
func (e *snapshotEncoder) integer(v int) { e.uint(uint64(v)) }
func (e *snapshotEncoder) str(s string) {
	e.uint(uint64(len(s)))
	e.b = append(e.b, s...)
}
func (e *snapshotEncoder) boolean(v bool) {
	if v {
		e.uint(1)
	} else {
		e.uint(0)
	}
}

type snapshotDecoder struct {
	b   []byte
	pos int
	err error
}

func (r *snapshotDecoder) fail() {
	if r.err == nil {
		r.err = ErrSnapshot
	}
}

func (r *snapshotDecoder) uint() uint64 {
	if r.err != nil {
		return 0
	}
	v, n := binary.Uvarint(r.b[r.pos:])
	if n <= 0 {
		r.fail()
		return 0
	}
	r.pos += n
	return v
}

func (r *snapshotDecoder) integer() int {
	v := r.uint()
	if v > uint64(math.MaxInt) {
		r.fail()
		return 0
	}
	return int(v)
}

func (r *snapshotDecoder) u32() uint32 {
	v := r.uint()
	if v > math.MaxUint32 {
		r.fail()
		return 0
	}
	return uint32(v)
}

func (r *snapshotDecoder) enum(max uint8) uint8 {
	v := r.uint()
	if v > uint64(max) {
		r.fail()
		return 0
	}
	return uint8(v)
}

func (r *snapshotDecoder) str() string {
	n := r.uint()
	if r.err != nil || n > uint64(len(r.b)-r.pos) {
		r.fail()
		return ""
	}
	s := string(r.b[r.pos : r.pos+int(n)])
	r.pos += int(n)
	return s
}

func (r *snapshotDecoder) boolean() bool {
	v := r.uint()
	if v > 1 {
		r.fail()
		return false
	}
	return v == 1
}

func (d *IAPDelivery) snapshotEstimate() int {
	n := 1024 + 96*(len(d.products)+len(d.accounts)+len(d.receipts)+len(d.orders))
	for i := range d.products {
		n += len(d.products[i].spec.Product)
	}
	for i := range d.accounts {
		n += len(d.accounts[i].account)
	}
	for i := range d.receipts {
		n += len(d.receipts[i].receipt)
	}
	for i := range d.orders {
		n += len(d.orders[i].order)
	}
	return n
}

// Snapshot exports the ledger as opaque bytes. The payload is a versioned
// binary encoding with a length and CRC32 trailer in the fixed header.
func (d *IAPDelivery) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e := snapshotEncoder{b: make([]byte, snapshotHeaderSize, d.snapshotEstimate())}
	e.uint(1)
	e.integer(d.cfg.MaxProducts)
	e.integer(d.cfg.MaxAccounts)
	e.integer(d.cfg.MaxOrders)
	e.integer(d.cfg.MaxReceipts)
	e.integer(d.cfg.MaxScan)
	e.uint(d.day)
	e.uint(d.revision)
	e.uint(d.orderSeq)
	e.uint(d.attemptSeq)

	e.integer(len(d.products))
	for i := range d.products {
		p := &d.products[i]
		e.str(p.spec.Product)
		e.uint(uint64(p.spec.Price))
		e.integer(p.delivered)
		e.uint(uint64(p.granted))
		e.uint(p.revision)
	}
	e.integer(len(d.accounts))
	for i := range d.accounts {
		a := &d.accounts[i]
		e.str(a.account)
		e.integer(int(a.orderCount))
		e.integer(a.delivered)
		e.integer(a.granted)
		e.integer(int(a.refunded))
		e.uint(a.revision)
	}
	e.integer(len(d.receipts))
	for i := range d.receipts {
		r := &d.receipts[i]
		e.str(r.receipt)
		e.integer(int(r.account))
		e.integer(int(r.product))
		e.integer(int(r.order))
		e.integer(int(r.state))
		e.uint(r.revision)
	}
	e.integer(len(d.orders))
	for i := range d.orders {
		o := &d.orders[i]
		e.str(o.order)
		e.integer(int(o.receipt))
		e.integer(int(o.account))
		e.integer(int(o.product))
		e.integer(o.qty)
		e.uint(uint64(o.amount))
		e.integer(int(o.state))
		e.uint(o.attempt)
		e.uint(o.day)
		e.uint(o.revision)
		e.boolean(o.refunded)
		e.integer(o.refundGranted)
	}
	e.integer(int(d.stats.Products))
	e.integer(int(d.stats.Accounts))
	e.integer(int(d.stats.Submits))
	e.integer(int(d.stats.Starts))
	e.integer(int(d.stats.Aborts))
	e.integer(int(d.stats.Refunds))
	e.integer(int(d.stats.Rejected))
	e.integer(int(d.stats.Restores))
	e.integer(int(d.stats.UnitsGranted))
	e.integer(int(d.stats.UnitsClawed))
	e.integer(d.stats.Submitted)
	e.integer(d.stats.Delivering)
	e.integer(d.stats.Delivered)
	e.integer(d.stats.Refunded)
	e.integer(d.stats.Scanned)
	e.uint(d.stats.Revision)
	e.str(d.lastSubmit.Order)
	e.str(d.lastSubmit.Receipt)
	e.str(d.lastSubmit.Account)
	e.str(d.lastSubmit.Product)
	e.integer(d.lastSubmit.Qty)
	e.uint(uint64(d.lastSubmit.Amount))
	e.integer(int(d.lastSubmit.State))
	e.uint(d.lastSubmit.Attempt)
	e.uint(d.lastSubmit.Day)
	e.integer(d.lastSubmit.Scanned)
	e.uint(d.lastSubmit.Revision)
	e.str(d.lastStart.Order)
	e.str(d.lastStart.Receipt)
	e.str(d.lastStart.Account)
	e.str(d.lastStart.Product)
	e.integer(d.lastStart.Qty)
	e.uint(uint64(d.lastStart.Amount))
	e.uint(d.lastStart.Attempt)
	e.uint(d.lastStart.Revision)
	e.str(d.lastPay.Order)
	e.str(d.lastPay.Account)
	e.str(d.lastPay.Product)
	e.integer(d.lastPay.Qty)
	e.integer(d.lastPay.Granted)
	e.uint(d.lastPay.Revision)

	payloadLen := len(e.b) - snapshotHeaderSize
	if uint64(payloadLen) > math.MaxUint32 {
		return nil, ErrSnapshot
	}
	copy(e.b[:8], snapshotMagic[:])
	binary.LittleEndian.PutUint32(e.b[8:12], uint32(payloadLen))
	binary.LittleEndian.PutUint32(e.b[12:16], crc32.ChecksumIEEE(e.b[snapshotHeaderSize:]))
	return e.b, nil
}

func decodeSnapshot(data []byte) (*IAPDelivery, error) {
	if len(data) < snapshotHeaderSize || string(data[:8]) != string(snapshotMagic[:]) {
		return nil, ErrSnapshot
	}
	payloadLen := int(binary.LittleEndian.Uint32(data[8:12]))
	if payloadLen != len(data)-snapshotHeaderSize {
		return nil, ErrSnapshot
	}
	payload := data[snapshotHeaderSize:]
	if crc32.ChecksumIEEE(payload) != binary.LittleEndian.Uint32(data[12:16]) {
		return nil, ErrSnapshot
	}
	r := &snapshotDecoder{b: payload}
	if r.uint() != 1 || r.err != nil {
		return nil, ErrSnapshot
	}
	d := &IAPDelivery{}
	d.cfg = Config{
		MaxProducts: r.integer(), MaxAccounts: r.integer(), MaxOrders: r.integer(),
		MaxReceipts: r.integer(), MaxScan: r.integer(),
	}
	d.day = r.uint()
	d.revision = r.uint()
	d.orderSeq = r.uint()
	d.attemptSeq = r.uint()

	n := r.integer()
	if r.err != nil || n < 0 || n > (len(r.b)-r.pos)/5 {
		return nil, ErrSnapshot
	}
	d.products = make([]productRow, n)
	for i := 0; i < n; i++ {
		p := &d.products[i]
		p.spec.Product = r.str()
		p.spec.Price = int64(r.uint())
		p.delivered = r.integer()
		p.granted = int64(r.uint())
		p.revision = r.uint()
	}
	n = r.integer()
	if r.err != nil || n < 0 || n > (len(r.b)-r.pos)/6 {
		return nil, ErrSnapshot
	}
	d.accounts = make([]accountRow, n)
	for i := 0; i < n; i++ {
		a := &d.accounts[i]
		a.account = r.str()
		a.orderCount = int32(r.integer())
		a.delivered = r.integer()
		a.granted = r.integer()
		a.refunded = int32(r.integer())
		a.revision = r.uint()
		a.firstOrder, a.lastOrder = noOrder, noOrder
	}
	n = r.integer()
	if r.err != nil || n < 0 || n > (len(r.b)-r.pos)/6 {
		return nil, ErrSnapshot
	}
	d.receipts = make([]receiptRow, n)
	for i := 0; i < n; i++ {
		row := &d.receipts[i]
		row.receipt = r.str()
		row.account = r.u32()
		row.product = r.u32()
		row.order = r.u32()
		row.state = r.enum(uint8(ReceiptVoided))
		row.revision = r.uint()
	}
	n = r.integer()
	if r.err != nil || n < 0 || n > (len(r.b)-r.pos)/12 {
		return nil, ErrSnapshot
	}
	d.orders = make([]orderRow, n)
	for i := 0; i < n; i++ {
		o := &d.orders[i]
		o.order = r.str()
		o.receipt = r.u32()
		o.account = r.u32()
		o.product = r.u32()
		o.qty = r.integer()
		o.amount = int64(r.uint())
		o.state = r.enum(uint8(OrderRefunded))
		o.attempt = r.uint()
		o.day = r.uint()
		o.revision = r.uint()
		o.refunded = r.boolean()
		o.refundGranted = r.integer()
		o.nextOrder = noOrder
	}
	if r.err != nil {
		return nil, ErrSnapshot
	}

	for i := range d.orders {
		o := &d.orders[i]
		if int(o.account) >= len(d.accounts) {
			return nil, ErrSnapshot
		}
		a := &d.accounts[o.account]
		oi := int32(i)
		if a.firstOrder == noOrder {
			a.firstOrder = oi
		} else if a.lastOrder >= 0 && int(a.lastOrder) < len(d.orders) {
			d.orders[a.lastOrder].nextOrder = oi
		} else {
			return nil, ErrSnapshot
		}
		a.lastOrder = oi
	}
	d.productIdx.rebuild(len(d.products), d.productKey)
	d.accountIdx.rebuild(len(d.accounts), d.accountKey)
	d.receiptIdx.rebuild(len(d.receipts), d.receiptKey)
	d.orderIdx.rebuild(len(d.orders), d.orderKey)

	d.stats.Products = int64(r.integer())
	d.stats.Accounts = int64(r.integer())
	d.stats.Submits = int64(r.integer())
	d.stats.Starts = int64(r.integer())
	d.stats.Aborts = int64(r.integer())
	d.stats.Refunds = int64(r.integer())
	d.stats.Rejected = int64(r.integer())
	d.stats.Restores = int64(r.integer())
	d.stats.UnitsGranted = int64(r.integer())
	d.stats.UnitsClawed = int64(r.integer())
	d.stats.Submitted = r.integer()
	d.stats.Delivering = r.integer()
	d.stats.Delivered = r.integer()
	d.stats.Refunded = r.integer()
	d.stats.Scanned = r.integer()
	d.stats.Revision = r.uint()
	d.lastSubmit.Order = r.str()
	d.lastSubmit.Receipt = r.str()
	d.lastSubmit.Account = r.str()
	d.lastSubmit.Product = r.str()
	d.lastSubmit.Qty = r.integer()
	d.lastSubmit.Amount = int64(r.uint())
	d.lastSubmit.State = OrderState(r.integer())
	d.lastSubmit.Attempt = r.uint()
	d.lastSubmit.Day = r.uint()
	d.lastSubmit.Scanned = r.integer()
	d.lastSubmit.Revision = r.uint()
	d.lastStart.Order = r.str()
	d.lastStart.Receipt = r.str()
	d.lastStart.Account = r.str()
	d.lastStart.Product = r.str()
	d.lastStart.Qty = r.integer()
	d.lastStart.Amount = int64(r.uint())
	d.lastStart.Attempt = r.uint()
	d.lastStart.Revision = r.uint()
	d.lastPay.Order = r.str()
	d.lastPay.Account = r.str()
	d.lastPay.Product = r.str()
	d.lastPay.Qty = r.integer()
	d.lastPay.Granted = r.integer()
	d.lastPay.Revision = r.uint()
	if r.err != nil || r.pos != len(r.b) {
		return nil, ErrSnapshot
	}
	return d, nil
}

// Restore replaces the whole ledger with one exported earlier. The bounds, the
// day, the revision, the products, the accounts, the receipt index with the
// receipts already presented and the order flow with the attempts in flight are
// restored together; a malformed payload is rejected atomically.
func (d *IAPDelivery) Restore(data []byte) error {
	tmp, err := decodeSnapshot(data)
	if err != nil || tmp.validateLocked() != nil {
		d.mu.Lock()
		d.stats.Rejected++
		d.mu.Unlock()
		return ErrSnapshot
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg = tmp.cfg
	d.day = tmp.day
	d.revision = tmp.revision
	d.orderSeq = tmp.orderSeq
	d.attemptSeq = tmp.attemptSeq
	d.products = tmp.products
	d.accounts = tmp.accounts
	d.receipts = tmp.receipts
	d.orders = tmp.orders
	d.productIdx = tmp.productIdx
	d.accountIdx = tmp.accountIdx
	d.receiptIdx = tmp.receiptIdx
	d.orderIdx = tmp.orderIdx
	d.lastSubmit = tmp.lastSubmit
	d.lastStart = tmp.lastStart
	d.lastPay = tmp.lastPay
	d.stats = tmp.stats
	d.stats.Restores++
	d.stats.Revision = d.revision
	return nil
}

// Validate checks the internal consistency of the ledger.
func (d *IAPDelivery) Validate() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.validateLocked(); err != nil {
		return err
	}
	return nil
}

func (d *IAPDelivery) validateLocked() error {
	if d.day == 0 || d.cfg.MaxProducts <= 0 || d.cfg.MaxAccounts <= 0 ||
		d.cfg.MaxOrders <= 0 || d.cfg.MaxReceipts <= 0 || d.cfg.MaxScan <= 0 {
		return ErrInvariant
	}
	if len(d.products) > d.cfg.MaxProducts || len(d.accounts) > d.cfg.MaxAccounts ||
		len(d.orders) > d.cfg.MaxOrders || len(d.receipts) > d.cfg.MaxReceipts {
		return ErrInvariant
	}
	if d.productIdx.count != len(d.products) || d.accountIdx.count != len(d.accounts) ||
		d.receiptIdx.count != len(d.receipts) || d.orderIdx.count != len(d.orders) {
		return ErrInvariant
	}
	for i := range d.products {
		p := &d.products[i]
		if p.spec.Product == "" || p.spec.Price <= 0 || p.delivered < 0 || p.granted < 0 || p.revision > d.revision {
			return ErrInvariant
		}
		pos, ok := d.productIdx.find(p.spec.Product, d.productKey)
		if !ok || pos != i {
			return ErrInvariant
		}
	}
	for i := range d.accounts {
		a := &d.accounts[i]
		if a.account == "" || a.orderCount < 0 || a.delivered < 0 || a.granted < 0 || a.refunded < 0 || a.revision > d.revision {
			return ErrInvariant
		}
		pos, ok := d.accountIdx.find(a.account, d.accountKey)
		if !ok || pos != i {
			return ErrInvariant
		}
	}
	for i := range d.receipts {
		r := &d.receipts[i]
		if r.receipt == "" || int(r.account) >= len(d.accounts) || int(r.product) >= len(d.products) || int(r.order) >= len(d.orders) || r.revision > d.revision {
			return ErrInvariant
		}
		pos, ok := d.receiptIdx.find(r.receipt, d.receiptKey)
		if !ok || pos != i {
			return ErrInvariant
		}
	}
	for i := range d.orders {
		o := &d.orders[i]
		if o.order == "" || int(o.receipt) >= len(d.receipts) || int(o.account) >= len(d.accounts) || int(o.product) >= len(d.products) || o.revision > d.revision {
			return ErrInvariant
		}
		pos, ok := d.orderIdx.find(o.order, d.orderKey)
		if !ok || pos != i {
			return ErrInvariant
		}
	}
	if len(d.orders) != 0 && len(d.accounts) == 0 || len(d.orders) != 0 && len(d.receipts) == 0 || len(d.orders) != 0 && len(d.products) == 0 {
		return ErrInvariant
	}

	seen := make([]bool, len(d.orders))
	accountDelivered := make([]int, len(d.accounts))
	accountGranted := make([]int, len(d.accounts))
	accountRefunded := make([]int, len(d.accounts))
	for ai := range d.accounts {
		a := &d.accounts[ai]
		count := 0
		last := int32(noOrder)
		for oi := a.firstOrder; oi != noOrder; oi = d.orders[oi].nextOrder {
			if oi < 0 || int(oi) >= len(d.orders) || seen[oi] {
				return ErrInvariant
			}
			o := &d.orders[oi]
			if o.account != uint32(ai) {
				return ErrInvariant
			}
			seen[oi] = true
			last = oi
			count++
			if count > int(a.orderCount) {
				return ErrInvariant
			}
		}
		if count != int(a.orderCount) || (count == 0 && (a.firstOrder != noOrder || a.lastOrder != noOrder)) || (count != 0 && a.lastOrder != last) {
			return ErrInvariant
		}
	}
	for _, ok := range seen {
		if !ok {
			return ErrInvariant
		}
	}

	productDelivered := make([]int, len(d.products))
	productGranted := make([]int64, len(d.products))
	var submitted, delivering, delivered, refunded int
	for i := range d.orders {
		o := &d.orders[i]
		r := &d.receipts[o.receipt]
		p := &d.products[o.product]
		if o.qty <= 0 || o.day == 0 || p.spec.Price > math.MaxInt64/int64(o.qty) || o.amount != p.spec.Price*int64(o.qty) {
			return ErrInvariant
		}
		if r.account != o.account || r.product != o.product || r.order != uint32(i) {
			return ErrInvariant
		}
		if (o.state == uint8(OrderDelivering)) != (o.attempt != 0) || o.state > uint8(OrderRefunded) {
			return ErrInvariant
		}
		if o.attempt > d.attemptSeq {
			return ErrInvariant
		}
		if r.state > uint8(ReceiptVoided) || o.refunded != (o.state == uint8(OrderRefunded)) {
			return ErrInvariant
		}
		if o.refunded && o.refundGranted < 0 {
			return ErrInvariant
		}
		var wantReceipt uint8
		switch o.state {
		case uint8(OrderSubmitted):
			submitted++
			wantReceipt = uint8(ReceiptBound)
		case uint8(OrderDelivering):
			delivering++
			wantReceipt = uint8(ReceiptBound)
		case uint8(OrderDelivered):
			delivered++
			wantReceipt = uint8(ReceiptRedeemed)
			accountDelivered[o.account]++
			accountGranted[o.account] += o.qty
			productDelivered[o.product] += o.qty
			productGranted[o.product] += o.amount
		case uint8(OrderRefunded):
			refunded++
			wantReceipt = uint8(ReceiptVoided)
			accountRefunded[o.account]++
		}
		if r.state != wantReceipt {
			return ErrInvariant
		}
	}
	for i := range d.accounts {
		a := &d.accounts[i]
		if a.delivered != accountDelivered[i] || a.granted != accountGranted[i] || int(a.refunded) != accountRefunded[i] {
			return ErrInvariant
		}
	}
	for i := range d.products {
		if d.products[i].delivered != productDelivered[i] || d.products[i].granted != productGranted[i] {
			return ErrInvariant
		}
	}
	if d.stats.Products != int64(len(d.products)) || d.stats.Accounts != int64(len(d.accounts)) ||
		d.stats.Submitted != submitted || d.stats.Delivering != delivering ||
		d.stats.Delivered != delivered || d.stats.Refunded != refunded ||
		d.stats.Revision != d.revision {
		return ErrInvariant
	}
	return nil
}

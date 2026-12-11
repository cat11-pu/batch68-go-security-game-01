package task

import (
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported by the linking seat desk.
var (
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrLimitsShrink       = errors.New("limits below live usage")
	ErrIssuerExists       = errors.New("identity issuer already trusted")
	ErrIssuerUnknown      = errors.New("identity issuer not trusted")
	ErrIssuerSuspended    = errors.New("identity issuer suspended")
	ErrIssuerRetired      = errors.New("identity issuer retired")
	ErrIssuerCap          = errors.New("identity issuer capacity exhausted")
	ErrIssuerBound        = errors.New("identity issuer still has live seats")
	ErrAssertionUnknown   = errors.New("identity assertion not found")
	ErrAssertionPending   = errors.New("identity assertion already pending")
	ErrAssertionRedeemed  = errors.New("identity assertion already redeemed")
	ErrAssertionWithdrawn = errors.New("identity assertion withdrawn")
	ErrAssertionLapsed    = errors.New("identity assertion lapsed")
	ErrAssertionCap       = errors.New("open assertion capacity exhausted")
	ErrSeatUnknown        = errors.New("binding seat not found")
	ErrSeatRetired        = errors.New("binding seat already released")
	ErrSeatCap            = errors.New("binding seat capacity exhausted")
	ErrSubjectBound       = errors.New("external subject already bound")
	ErrTenantMismatch     = errors.New("identity issuer tenant mismatch")
	ErrBadLedger          = errors.New("malformed linking ledger")
)

// Issuer, assertion and seat states kept by the desk.
const (
	IssuerTrusted      = "trusted"
	IssuerSuspended    = "suspended"
	IssuerRetired      = "retired"
	AssertionPresent   = "presented"
	AssertionRedeemed  = "redeemed"
	AssertionWithdrawn = "withdrawn"
	AssertionLapsed    = "lapsed"
	SeatActive         = "active"
	SeatFrozen         = "frozen"
	SeatRetired        = "retired"
)

// LinkLimits bounds one linking seat desk. AssertionTTL counts logical clock
// ticks, and MaxSubjectProbes caps the subject entries examined per redemption.
type LinkLimits struct {
	MaxIssuers         int
	MaxSeatsPerAccount int
	MaxOpenAssertions  int
	AssertionTTL       int
	MaxSubjectProbes   int
}

// IssuerView is the externally visible state of one trusted identity issuer.
type IssuerView struct {
	ID     string
	Tenant string
	State  string
	Seats  int
}

// AssertionView is one external identity assertion presented for redemption.
// ExpiresAt is the logical clock tick at which the assertion lapses.
type AssertionView struct {
	ID        string
	Account   string
	Issuer    string
	Subject   string
	State     string
	ExpiresAt int
}

// SeatView is one confirmed binding seat between an external subject and a
// local account.
type SeatView struct {
	ID      string
	Account string
	Issuer  string
	Subject string
	State   string
}

// LoginClaim is the local account resolved from one external subject.
type LoginClaim struct {
	Account string
	Issuer  string
	Subject string
	Seat    string
}

// issuerEntry keeps one trusted issuer and its live seat count.
type issuerEntry struct {
	view IssuerView
}

// assertionEntry keeps one presented assertion and its terminal state.
type assertionEntry struct {
	view AssertionView
}

// seatEntry keeps one binding seat.
type seatEntry struct {
	view SeatView
}

// subjectKey identifies an external subject inside one issuer's namespace.
// Keeping the two strings separate avoids allocating a concatenated lookup key
// on every redemption.
type subjectKey struct {
	issuer  string
	subject string
}

// accountUsage keeps the live and currently-active seat counts for one local
// account. Live seats include frozen seats; active seats do not.
type accountUsage struct {
	live   int
	active int
}

// expiryHeap orders presented assertions by their expiry tick so lapsed
// assertions can be retired without scanning the whole assertion table.
type expiryHeap []*assertionEntry

func (h expiryHeap) Len() int { return len(h) }

func (h expiryHeap) Less(i, j int) bool {
	return h[i].view.ExpiresAt < h[j].view.ExpiresAt
}

func (h expiryHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *expiryHeap) Push(value any) {
	*h = append(*h, value.(*assertionEntry))
}

func (h *expiryHeap) Pop() any {
	old := *h
	last := len(old) - 1
	entry := old[last]
	old[last] = nil
	*h = old[:last]
	return entry
}

// LinkingSeatDesk links external identity subjects to local accounts through
// single-use assertions. Every assertion is pinned to the issuer that presented
// it, and every seat can be frozen by suspending its issuer.
type LinkingSeatDesk struct {
	cfg     LinkLimits
	mu      sync.Mutex
	clock   int
	seq     uint64
	issuers map[string]*issuerEntry
	// assertions retains terminal rows for auditability and ledger transfer.
	assertions map[string]*assertionEntry
	seats      map[string]*seatEntry
	// subjectIndex points only at live (active or frozen) seats. Released seats
	// are removed from the index immediately.
	subjectIndex map[subjectKey]*seatEntry
	accountIndex map[string]accountUsage
	openCount    int
	liveSeats    int
	expiries     expiryHeap
}

// NewLinkingSeatDesk builds an empty desk with the given limits.
func NewLinkingSeatDesk(limits LinkLimits) *LinkingSeatDesk {
	d := &LinkingSeatDesk{
		cfg:          limits,
		issuers:      make(map[string]*issuerEntry),
		assertions:   make(map[string]*assertionEntry),
		seats:        make(map[string]*seatEntry),
		subjectIndex: make(map[subjectKey]*seatEntry),
		accountIndex: make(map[string]accountUsage),
	}
	heap.Init(&d.expiries)
	return d
}

// ApplyLimits replaces the limits of the desk.
func (d *LinkingSeatDesk) ApplyLimits(limits LinkLimits) error {
	if !validLinkLimits(limits) {
		return ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	d.expireDueLocked()
	if len(d.issuers) > limits.MaxIssuers || d.openCount > limits.MaxOpenAssertions {
		return ErrLimitsShrink
	}
	for _, usage := range d.accountIndex {
		if usage.live > limits.MaxSeatsPerAccount {
			return ErrLimitsShrink
		}
	}
	d.cfg = limits
	return nil
}

// Limits returns the limits the desk was built with.
func (d *LinkingSeatDesk) Limits() LinkLimits {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// TrustIssuer adds one identity issuer in the trusted state.
func (d *LinkingSeatDesk) TrustIssuer(id, tenant string) (IssuerView, error) {
	if id == "" || tenant == "" {
		return IssuerView{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	if _, ok := d.issuers[id]; ok {
		return IssuerView{}, ErrIssuerExists
	}
	if len(d.issuers) >= d.cfg.MaxIssuers {
		return IssuerView{}, ErrIssuerCap
	}
	entry := &issuerEntry{view: IssuerView{ID: id, Tenant: tenant, State: IssuerTrusted}}
	d.issuers[id] = entry
	return entry.view, nil
}

// SuspendIssuer suspends one issuer, freezes its seats and voids its open
// assertions.
func (d *LinkingSeatDesk) SuspendIssuer(id string) (IssuerView, error) {
	if id == "" {
		return IssuerView{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[id]
	if !ok {
		return IssuerView{}, ErrIssuerUnknown
	}
	if entry.view.State == IssuerRetired {
		return IssuerView{}, ErrIssuerRetired
	}
	d.expireDueLocked()
	if entry.view.State == IssuerSuspended {
		return entry.view, nil
	}

	entry.view.State = IssuerSuspended
	for _, seat := range d.seats {
		if seat.view.Issuer != id || seat.view.State != SeatActive {
			continue
		}
		seat.view.State = SeatFrozen
		d.adjustActiveLocked(seat.view.Account, -1)
	}
	for _, assertion := range d.assertions {
		if assertion.view.Issuer == id && assertion.view.State == AssertionPresent {
			assertion.view.State = AssertionWithdrawn
			d.openCount--
		}
	}
	return entry.view, nil
}

// ResumeIssuer returns one suspended issuer to the trusted state.
func (d *LinkingSeatDesk) ResumeIssuer(id string) (IssuerView, error) {
	if id == "" {
		return IssuerView{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[id]
	if !ok {
		return IssuerView{}, ErrIssuerUnknown
	}
	if entry.view.State == IssuerRetired {
		return IssuerView{}, ErrIssuerRetired
	}
	if entry.view.State == IssuerTrusted {
		return entry.view, nil
	}

	entry.view.State = IssuerTrusted
	for _, seat := range d.seats {
		if seat.view.Issuer != id || seat.view.State != SeatFrozen {
			continue
		}
		seat.view.State = SeatActive
		d.adjustActiveLocked(seat.view.Account, 1)
	}
	return entry.view, nil
}

// RetireIssuer retires one issuer that no longer holds live seats.
func (d *LinkingSeatDesk) RetireIssuer(id string) (IssuerView, error) {
	if id == "" {
		return IssuerView{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[id]
	if !ok {
		return IssuerView{}, ErrIssuerUnknown
	}
	if entry.view.State == IssuerRetired {
		return entry.view, nil
	}
	if entry.view.Seats > 0 {
		return IssuerView{}, ErrIssuerBound
	}
	d.expireDueLocked()
	entry.view.State = IssuerRetired
	for _, assertion := range d.assertions {
		if assertion.view.Issuer == id && assertion.view.State == AssertionPresent {
			assertion.view.State = AssertionWithdrawn
			d.openCount--
		}
	}
	return entry.view, nil
}

// IssuerAt returns the public view of one trusted issuer.
func (d *LinkingSeatDesk) IssuerAt(id string) (IssuerView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.issuers[id]
	if !ok {
		return IssuerView{}, false
	}
	return entry.view, true
}

// IssuerCount reports how many issuers are trusted.
func (d *LinkingSeatDesk) IssuerCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.issuers)
}

// PresentAssertion records one external identity assertion for a local
// account.
func (d *LinkingSeatDesk) PresentAssertion(account, issuer, subject string) (AssertionView, error) {
	if account == "" || issuer == "" || subject == "" {
		return AssertionView{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	issuerEntry, ok := d.issuers[issuer]
	if !ok {
		return AssertionView{}, ErrIssuerUnknown
	}
	switch issuerEntry.view.State {
	case IssuerSuspended:
		return AssertionView{}, ErrIssuerSuspended
	case IssuerRetired:
		return AssertionView{}, ErrIssuerRetired
	case IssuerTrusted:
	default:
		return AssertionView{}, ErrIssuerUnknown
	}

	d.expireDueLocked()
	if d.openCount >= d.cfg.MaxOpenAssertions {
		return AssertionView{}, ErrAssertionCap
	}

	entry := &assertionEntry{view: AssertionView{
		ID:        d.nextIDLocked("assertion"),
		Account:   account,
		Issuer:    issuer,
		Subject:   subject,
		State:     AssertionPresent,
		ExpiresAt: d.clock + d.cfg.AssertionTTL,
	}}
	d.assertions[entry.view.ID] = entry
	d.openCount++
	heap.Push(&d.expiries, entry)
	return entry.view, nil
}

// WithdrawAssertion withdraws one presented assertion.
func (d *LinkingSeatDesk) WithdrawAssertion(id string) (AssertionView, error) {
	if id == "" {
		return AssertionView{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.assertions[id]
	if !ok {
		return AssertionView{}, ErrAssertionUnknown
	}
	if entry.view.State == AssertionPresent && d.clock >= entry.view.ExpiresAt {
		d.lapseLocked(entry)
	}
	switch entry.view.State {
	case AssertionPresent:
		entry.view.State = AssertionWithdrawn
		d.openCount--
		return entry.view, nil
	case AssertionRedeemed:
		return AssertionView{}, ErrAssertionRedeemed
	case AssertionWithdrawn:
		return AssertionView{}, ErrAssertionWithdrawn
	case AssertionLapsed:
		return AssertionView{}, ErrAssertionLapsed
	default:
		return AssertionView{}, ErrAssertionUnknown
	}
}

// AssertionAt returns the public view of one presented assertion.
func (d *LinkingSeatDesk) AssertionAt(id string) (AssertionView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.assertions[id]
	if !ok {
		return AssertionView{}, false
	}
	if entry.view.State == AssertionPresent && d.clock >= entry.view.ExpiresAt {
		d.lapseLocked(entry)
	}
	return entry.view, true
}

// AssertionsOf lists the assertions presented for one local account.
func (d *LinkingSeatDesk) AssertionsOf(account string) ([]AssertionView, error) {
	if account == "" {
		return nil, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.expireDueLocked()

	views := make([]AssertionView, 0)
	for _, entry := range d.assertions {
		if entry.view.Account == account {
			views = append(views, entry.view)
		}
	}
	sort.Slice(views, func(i, j int) bool { return views[i].ID < views[j].ID })
	return views, nil
}

// AdvanceClock moves the logical clock forward by the given ticks.
func (d *LinkingSeatDesk) AdvanceClock(ticks int) error {
	if ticks <= 0 {
		return ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.clock += ticks
	d.expireDueLocked()
	return nil
}

// Clock reports the current logical clock tick.
func (d *LinkingSeatDesk) Clock() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.clock
}

// RedeemAssertion consumes one presented assertion and creates a binding seat.
func (d *LinkingSeatDesk) RedeemAssertion(assertionID string) (SeatView, error) {
	if assertionID == "" {
		return SeatView{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	assertion, ok := d.assertions[assertionID]
	if !ok {
		return SeatView{}, ErrAssertionUnknown
	}
	if assertion.view.State == AssertionPresent && d.clock >= assertion.view.ExpiresAt {
		d.lapseLocked(assertion)
	}
	switch assertion.view.State {
	case AssertionPresent:
	case AssertionRedeemed:
		return SeatView{}, ErrAssertionRedeemed
	case AssertionWithdrawn:
		return SeatView{}, ErrAssertionWithdrawn
	case AssertionLapsed:
		return SeatView{}, ErrAssertionLapsed
	default:
		return SeatView{}, ErrAssertionUnknown
	}

	issuer, ok := d.issuers[assertion.view.Issuer]
	if !ok {
		return SeatView{}, ErrIssuerUnknown
	}
	switch issuer.view.State {
	case IssuerSuspended:
		return SeatView{}, ErrIssuerSuspended
	case IssuerRetired:
		return SeatView{}, ErrIssuerRetired
	case IssuerTrusted:
	default:
		return SeatView{}, ErrIssuerUnknown
	}

	key := subjectKey{issuer: assertion.view.Issuer, subject: assertion.view.Subject}
	if existing, ok := d.subjectIndex[key]; ok {
		if existing.view.State != SeatRetired {
			return SeatView{}, ErrSubjectBound
		}
		delete(d.subjectIndex, key)
	}

	usage := d.accountIndex[assertion.view.Account]
	if usage.live >= d.cfg.MaxSeatsPerAccount {
		return SeatView{}, ErrSeatCap
	}

	seat := &seatEntry{view: SeatView{
		ID:      assertion.view.ID,
		Account: assertion.view.Account,
		Issuer:  assertion.view.Issuer,
		Subject: assertion.view.Subject,
		State:   SeatActive,
	}}
	d.seats[seat.view.ID] = seat
	d.subjectIndex[key] = seat
	usage.live++
	usage.active++
	d.accountIndex[seat.view.Account] = usage
	issuer.view.Seats++
	d.liveSeats++
	assertion.view.State = AssertionRedeemed
	d.openCount--
	return seat.view, nil
}

// ReleaseSeat retires one binding seat and frees its subject.
func (d *LinkingSeatDesk) ReleaseSeat(seatID string) (SeatView, error) {
	if seatID == "" {
		return SeatView{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	seat, ok := d.seats[seatID]
	if !ok {
		return SeatView{}, ErrSeatUnknown
	}
	if seat.view.State == SeatRetired {
		return SeatView{}, ErrSeatRetired
	}

	previousState := seat.view.State
	seat.view.State = SeatRetired
	if previousState == SeatActive {
		d.adjustActiveLocked(seat.view.Account, -1)
	}
	d.liveSeats--
	key := subjectKey{issuer: seat.view.Issuer, subject: seat.view.Subject}
	if indexed, ok := d.subjectIndex[key]; ok && indexed == seat {
		delete(d.subjectIndex, key)
	}
	if issuer, ok := d.issuers[seat.view.Issuer]; ok && issuer.view.Seats > 0 {
		issuer.view.Seats--
	}
	usage := d.accountIndex[seat.view.Account]
	if usage.live > 0 {
		usage.live--
	}
	if usage.live == 0 {
		delete(d.accountIndex, seat.view.Account)
	} else {
		d.accountIndex[seat.view.Account] = usage
	}
	return seat.view, nil
}

// SeatAt returns the public view of one binding seat.
func (d *LinkingSeatDesk) SeatAt(seatID string) (SeatView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	seat, ok := d.seats[seatID]
	if !ok {
		return SeatView{}, false
	}
	return seat.view, true
}

// SeatsOfAccount lists every live seat held by one local account.
func (d *LinkingSeatDesk) SeatsOfAccount(account string) ([]SeatView, error) {
	if account == "" {
		return nil, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	views := make([]SeatView, 0)
	for _, seat := range d.seats {
		if seat.view.Account == account && seat.view.State != SeatRetired {
			views = append(views, seat.view)
		}
	}
	sort.Slice(views, func(i, j int) bool { return views[i].ID < views[j].ID })
	return views, nil
}

// SeatForSubject returns the seat currently bound to one external subject.
func (d *LinkingSeatDesk) SeatForSubject(issuer, subject string) (SeatView, bool) {
	if issuer == "" || subject == "" {
		return SeatView{}, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	key := subjectKey{issuer: issuer, subject: subject}
	seat, ok := d.subjectIndex[key]
	if !ok || seat.view.State == SeatRetired {
		return SeatView{}, false
	}
	return seat.view, true
}

// SeatCount reports how many live binding seats are held.
func (d *LinkingSeatDesk) SeatCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.liveSeats
}

// ActiveSeatCount reports how many active seats one local account holds.
func (d *LinkingSeatDesk) ActiveSeatCount(account string) (int, error) {
	if account == "" {
		return 0, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.accountIndex[account].active, nil
}

// ResolveLogin maps one external subject to its local account.
func (d *LinkingSeatDesk) ResolveLogin(issuer, subject string) (LoginClaim, error) {
	if issuer == "" || subject == "" {
		return LoginClaim{}, ErrInvalidArgument
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[issuer]
	if !ok {
		return LoginClaim{}, ErrIssuerUnknown
	}
	switch entry.view.State {
	case IssuerSuspended:
		return LoginClaim{}, ErrIssuerSuspended
	case IssuerRetired:
		return LoginClaim{}, ErrIssuerRetired
	case IssuerTrusted:
	default:
		return LoginClaim{}, ErrIssuerUnknown
	}

	key := subjectKey{issuer: issuer, subject: subject}
	seat, ok := d.subjectIndex[key]
	if !ok || seat.view.State != SeatActive {
		return LoginClaim{}, ErrSeatUnknown
	}
	return LoginClaim{
		Account: seat.view.Account,
		Issuer:  seat.view.Issuer,
		Subject: seat.view.Subject,
		Seat:    seat.view.ID,
	}, nil
}

// AssertionCount reports how many assertions are recorded.
func (d *LinkingSeatDesk) AssertionCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.assertions)
}

// SubjectCount reports how many external subjects are currently bound.
func (d *LinkingSeatDesk) SubjectCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.subjectIndex)
}

// Sequence reports the next logical sequence number.
func (d *LinkingSeatDesk) Sequence() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.seq
}

// ledgerState is the internal form sealed inside the opaque exported ledger.
// It carries terminal assertion states as well as expiry ticks so an imported
// desk resumes at exactly the same accounting point.
type ledgerState struct {
	Version    int
	Limits     LinkLimits
	Seq        uint64
	Clock      int
	Issuers    []IssuerView
	Assertions []AssertionView
	Seats      []SeatView
}

const ledgerVersion = 1

// ExportLedger exports issuers, assertions, seats and the logical clock.
func (d *LinkingSeatDesk) ExportLedger() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	state := ledgerState{
		Version: ledgerVersion,
		Limits:  d.cfg,
		Seq:     d.seq,
		Clock:   d.clock,
		Issuers: make([]IssuerView, 0, len(d.issuers)),
	}
	state.Assertions = make([]AssertionView, 0, len(d.assertions))
	state.Seats = make([]SeatView, 0, len(d.seats))
	for _, entry := range d.issuers {
		state.Issuers = append(state.Issuers, entry.view)
	}
	for _, entry := range d.assertions {
		state.Assertions = append(state.Assertions, entry.view)
	}
	for _, entry := range d.seats {
		state.Seats = append(state.Seats, entry.view)
	}
	sort.Slice(state.Issuers, func(i, j int) bool { return state.Issuers[i].ID < state.Issuers[j].ID })
	sort.Slice(state.Assertions, func(i, j int) bool { return state.Assertions[i].ID < state.Assertions[j].ID })
	sort.Slice(state.Seats, func(i, j int) bool { return state.Seats[i].ID < state.Seats[j].ID })
	return json.Marshal(state)
}

// LoadLedger replaces the whole desk state with an exported ledger.
func (d *LinkingSeatDesk) LoadLedger(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedger
	}
	var state ledgerState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadLedger
	}
	if state.Version != ledgerVersion || !validLinkLimits(state.Limits) || state.Clock < 0 {
		return ErrBadLedger
	}

	issuers := make(map[string]*issuerEntry, len(state.Issuers))
	declaredSeats := make(map[string]int, len(state.Issuers))
	for _, view := range state.Issuers {
		if view.ID == "" || view.Tenant == "" || view.Seats < 0 || !validIssuerState(view.State) {
			return ErrBadLedger
		}
		if _, exists := issuers[view.ID]; exists {
			return ErrBadLedger
		}
		issuers[view.ID] = &issuerEntry{view: view}
		declaredSeats[view.ID] = view.Seats
	}
	if len(issuers) > state.Limits.MaxIssuers {
		return ErrBadLedger
	}

	assertions := make(map[string]*assertionEntry, len(state.Assertions))
	openCount := 0
	for _, view := range state.Assertions {
		if view.ID == "" || view.Account == "" || view.Issuer == "" || view.Subject == "" ||
			view.ExpiresAt <= 0 || !validAssertionState(view.State) {
			return ErrBadLedger
		}
		if _, exists := assertions[view.ID]; exists {
			return ErrBadLedger
		}
		issuer, ok := issuers[view.Issuer]
		if !ok {
			return ErrBadLedger
		}
		switch view.State {
		case AssertionPresent:
			if state.Clock >= view.ExpiresAt || issuer.view.State != IssuerTrusted {
				return ErrBadLedger
			}
			openCount++
		case AssertionLapsed:
			if state.Clock < view.ExpiresAt {
				return ErrBadLedger
			}
		case AssertionRedeemed, AssertionWithdrawn:
		}
		assertions[view.ID] = &assertionEntry{view: view}
	}
	if openCount > state.Limits.MaxOpenAssertions {
		return ErrBadLedger
	}

	seats := make(map[string]*seatEntry, len(state.Seats))
	subjectIndex := make(map[subjectKey]*seatEntry)
	accountIndex := make(map[string]accountUsage)
	liveSeats := 0
	for _, view := range state.Seats {
		if view.ID == "" || view.Account == "" || view.Issuer == "" || view.Subject == "" ||
			!validSeatState(view.State) {
			return ErrBadLedger
		}
		if _, exists := seats[view.ID]; exists {
			return ErrBadLedger
		}
		if _, ok := issuers[view.Issuer]; !ok {
			return ErrBadLedger
		}
		seat := &seatEntry{view: view}
		seats[view.ID] = seat
		if view.State == SeatRetired {
			continue
		}

		liveSeats++
		key := subjectKey{issuer: view.Issuer, subject: view.Subject}
		if _, exists := subjectIndex[key]; exists {
			return ErrBadLedger
		}
		subjectIndex[key] = seat
		usage := accountIndex[view.Account]
		usage.live++
		if view.State == SeatActive {
			usage.active++
		}
		accountIndex[view.Account] = usage
	}

	for _, usage := range accountIndex {
		if usage.live > state.Limits.MaxSeatsPerAccount {
			return ErrBadLedger
		}
	}

	for _, entry := range issuers {
		entry.view.Seats = 0
	}
	for _, seat := range seats {
		if seat.view.State == SeatRetired {
			continue
		}
		issuers[seat.view.Issuer].view.Seats++
	}
	for id, entry := range issuers {
		if entry.view.Seats != declaredSeats[id] {
			return ErrBadLedger
		}
		if entry.view.State == IssuerRetired && entry.view.Seats != 0 {
			return ErrBadLedger
		}
	}
	for _, seat := range seats {
		if seat.view.State == SeatRetired {
			continue
		}
		issuer := issuers[seat.view.Issuer]
		switch issuer.view.State {
		case IssuerTrusted:
			if seat.view.State != SeatActive {
				return ErrBadLedger
			}
		case IssuerSuspended:
			if seat.view.State != SeatFrozen {
				return ErrBadLedger
			}
		case IssuerRetired:
			return ErrBadLedger
		}
	}

	expiries := make(expiryHeap, 0, openCount)
	for _, entry := range assertions {
		if entry.view.State == AssertionPresent {
			expiries = append(expiries, entry)
		}
	}
	heap.Init(&expiries)

	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg = state.Limits
	d.clock = state.Clock
	d.seq = state.Seq
	d.issuers = issuers
	d.assertions = assertions
	d.seats = seats
	d.subjectIndex = subjectIndex
	d.accountIndex = accountIndex
	d.openCount = openCount
	d.liveSeats = liveSeats
	d.expiries = expiries
	return nil
}

// expireDueLocked moves every presented assertion whose deadline has arrived
// into the lapsed state. The heap makes this proportional to the number of
// assertions that actually expire rather than the size of the table.
func (d *LinkingSeatDesk) expireDueLocked() {
	for len(d.expiries) > 0 {
		next := d.expiries[0]
		if next.view.ExpiresAt > d.clock {
			return
		}
		heap.Pop(&d.expiries)
		if next.view.State == AssertionPresent {
			d.lapseLocked(next)
		}
	}
}

// lapseLocked records the terminal lapsed state once for an assertion.
func (d *LinkingSeatDesk) lapseLocked(assertion *assertionEntry) {
	if assertion.view.State != AssertionPresent {
		return
	}
	assertion.view.State = AssertionLapsed
	if d.openCount > 0 {
		d.openCount--
	}
}

// adjustActiveLocked changes the active-seat count of one account without
// touching its live-seat count.
func (d *LinkingSeatDesk) adjustActiveLocked(account string, delta int) {
	usage, ok := d.accountIndex[account]
	if !ok {
		return
	}
	usage.active += delta
	if usage.active < 0 {
		usage.active = 0
	}
	d.accountIndex[account] = usage
}

// nextIDLocked returns a fresh, lexicographically ordered identifier. The
// collision check also makes a damaged ledger sequence harmless.
func (d *LinkingSeatDesk) nextIDLocked(prefix string) string {
	for {
		number := d.seq
		d.seq++
		id := fmt.Sprintf("%s-%016x", prefix, number)
		if _, exists := d.assertions[id]; exists {
			continue
		}
		if _, exists := d.seats[id]; exists {
			continue
		}
		return id
	}
}

func validIssuerState(state string) bool {
	return state == IssuerTrusted || state == IssuerSuspended || state == IssuerRetired
}

func validAssertionState(state string) bool {
	return state == AssertionPresent || state == AssertionRedeemed ||
		state == AssertionWithdrawn || state == AssertionLapsed
}

func validSeatState(state string) bool {
	return state == SeatActive || state == SeatFrozen || state == SeatRetired
}

// validLinkLimits reports whether the limits are usable.
func validLinkLimits(limits LinkLimits) bool {
	return limits.MaxIssuers > 0 &&
		limits.MaxSeatsPerAccount > 0 &&
		limits.MaxOpenAssertions > 0 &&
		limits.AssertionTTL > 0 &&
		limits.MaxSubjectProbes > 0
}

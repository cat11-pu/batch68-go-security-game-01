package task

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
)

// Errors reported by the retransmit ticket ledger.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrConnectionExists  = errors.New("connection already open")
	ErrConnectionMissing = errors.New("connection not open")
	ErrConnectionState   = errors.New("connection does not accept the operation")
	ErrConnectionCap     = errors.New("connection capacity exhausted")
	ErrGroupExists       = errors.New("flight group already recorded")
	ErrGroupMissing      = errors.New("flight group not recorded")
	ErrGroupSacked       = errors.New("flight group already selectively acknowledged")
	ErrGroupNotLost      = errors.New("flight group is not marked lost")
	ErrGroupCap          = errors.New("flight group capacity exhausted")
	ErrCongestionWindow  = errors.New("congestion window is full")
	ErrTicketExists      = errors.New("flight group already holds a ticket in this congestion epoch")
	ErrTicketMissing     = errors.New("retransmit ticket not found")
	ErrTicketSpent       = errors.New("retransmit ticket already redeemed or revoked")
	ErrTicketStale       = errors.New("retransmit ticket belongs to a retired congestion epoch")
	ErrTicketCap         = errors.New("per-epoch ticket capacity exhausted")
	ErrRetransmitBudget  = errors.New("retransmit byte budget exhausted")
	ErrBadLedgerState    = errors.New("malformed ledger state payload")
)

// Connection states kept by the ledger.
const (
	ConnSynSent     = "syn_sent"
	ConnEstablished = "established"
	ConnRecovery    = "recovery"
	ConnClosed      = "closed"
)

// Congestion states kept by the ledger.
const (
	CongestionSlowStart = "slow_start"
	CongestionAvoidance = "avoidance"
	CongestionRecovery  = "recovery"
)

// Flight group states kept by the ledger.
const (
	GroupSent          = "sent"
	GroupLost          = "lost"
	GroupRetransmitted = "retransmitted"
	GroupSacked        = "sacked"
)

// Retransmit ticket states kept by the ledger.
const (
	TicketIssued   = "issued"
	TicketRedeemed = "redeemed"
	TicketRevoked  = "revoked"
)

// Compact on-disk/in-memory state codes. They keep the per-connection maps
// small at the wide scale while the public views continue to expose the string
// constants above.
const (
	groupCodeSent uint8 = iota + 1
	groupCodeLost
	groupCodeRetransmitted
	groupCodeSacked
)

const (
	ticketCodeIssued uint8 = iota + 1
	ticketCodeRedeemed
	ticketCodeRevoked
)

const (
	connCodeSynSent uint8 = iota + 1
	connCodeEstablished
	connCodeRecovery
	connCodeClosed
)

const (
	congestionCodeSlowStart uint8 = iota + 1
	congestionCodeAvoidance
	congestionCodeRecovery
)

// LedgerLimits bounds one retransmit ticket ledger. MaxTicketsPerEpoch is the
// number of tickets one congestion epoch may issue per connection,
// MaxCompareTickets the number of outstanding tickets one grant may inspect and
// MaxRetransmitBytes the total retransmit budget of one connection.
type LedgerLimits struct {
	MaxConnections     int
	MaxGroupsPerConn   int
	CongestionWindow   int
	MaxTicketsPerEpoch int
	MaxCompareTickets  int
	MaxRetransmitBytes int64
}

// ConnectionView is the externally visible state of one sending connection.
type ConnectionView struct {
	ConnID      string
	State       string
	Congestion  string
	Epoch       uint64
	Cwnd        int
	SndNxt      int64
	Pending     int
	Sacked      int
	Outstanding int
	BudgetLeft  int64
}

// GroupView is the externally visible state of one flight group. Epoch labels
// the congestion epoch in which the group last changed state.
type GroupView struct {
	ConnID   string
	Seq      int64
	Length   int64
	State    string
	Attempts int
	Epoch    uint64
}

// SackView is the disposition of one selective acknowledgement.
type SackView struct {
	ConnID  string
	Seq     int64
	Sacked  int
	Pending int
	Epoch   uint64
}

// TicketView is the externally visible state of one retransmit ticket.
type TicketView struct {
	ConnID   string
	TicketID uint64
	Seq      int64
	State    string
	Epoch    uint64
	Bytes    int64
}

// GrantView is the outcome of one ticket grant. Compared is the number of
// outstanding tickets inspected and never exceeds the configured compare
// budget.
type GrantView struct {
	Ticket     TicketView
	BudgetLeft int64
	Compared   int
}

// LedgerStats counts the activity of one ledger.
type LedgerStats struct {
	Connections int
	Established int
	Recovering  int
	Closed      int
	Groups      int
	Pending     int
	Sacked      int
	Tickets     int
	Outstanding int
	Retransmits int
	Bytes       int64
	Rejected    int
}

// RetransmitLedger tracks flight groups, selective acknowledgements, congestion
// epochs and the retransmit tickets issued inside each epoch.
type RetransmitLedger struct {
	cfg   LedgerLimits
	mu    sync.Mutex
	seq   uint64
	conns map[string]*connEntry
	stats LedgerStats
}

// groupEntry is the compact authoritative record of one flight group.
type groupEntry struct {
	length      int64
	epoch       uint64
	ticketEpoch uint64
	attempts    uint32
	state       uint8
}

// ticketEntry is the compact authoritative record of one retransmit ticket.
type ticketEntry struct {
	seq   int64
	bytes int64
	epoch uint64
	state uint8
}

// connEntry keeps one connection, its flight groups and its tickets.
type connEntry struct {
	state           string
	congestion      string
	epoch           uint64
	cwnd            int
	sndNxt          int64
	pending         int
	sacked          int
	outstanding     int
	budgetLeft      int64
	inFlight        int64
	groupCount      int
	issuedThisEpoch int
	groups          map[int64]groupEntry
	tickets         map[uint64]ticketEntry
	ticketOrder     []uint64
}

// NewRetransmitLedger builds an empty ledger with the given bounds.
func NewRetransmitLedger(cfg LedgerLimits) *RetransmitLedger {
	return &RetransmitLedger{
		cfg:   cfg,
		seq:   1,
		conns: make(map[string]*connEntry),
	}
}

// SetBudget replaces the bounds of the ledger without discarding open
// connections.
func (l *RetransmitLedger) SetBudget(cfg LedgerLimits) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validLedgerLimits(cfg) {
		return l.reject(ErrInvalidArgument)
	}
	l.cfg = cfg
	return nil
}

// Budget returns the bounds the ledger was built with.
func (l *RetransmitLedger) Budget() LedgerLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// OpenConnection records one sending connection in the initial handshake state
// with a fresh congestion epoch and its full retransmit budget.
func (l *RetransmitLedger) OpenConnection(connID string, initialSeq int64) (ConnectionView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if connID == "" || initialSeq < 0 || !validLedgerLimits(l.cfg) {
		return ConnectionView{}, l.reject(ErrInvalidArgument)
	}
	if _, ok := l.conns[connID]; ok {
		return ConnectionView{}, l.reject(ErrConnectionExists)
	}
	if len(l.conns) >= l.cfg.MaxConnections {
		return ConnectionView{}, l.reject(ErrConnectionCap)
	}
	c := &connEntry{
		state:      ConnSynSent,
		congestion: CongestionSlowStart,
		epoch:      1,
		cwnd:       l.cfg.CongestionWindow,
		sndNxt:     initialSeq,
		budgetLeft: l.cfg.MaxRetransmitBytes,
	}
	l.conns[connID] = c
	l.stats.Connections++
	return c.view(connID), nil
}

// EstablishConnection moves one connection from the initial handshake into the
// established state.
func (l *RetransmitLedger) EstablishConnection(connID string) (ConnectionView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, err := l.connectionLocked(connID)
	if err != nil {
		return ConnectionView{}, err
	}
	if c.state != ConnSynSent {
		return ConnectionView{}, l.reject(ErrConnectionState)
	}
	c.state = ConnEstablished
	l.stats.Established++
	return c.view(connID), nil
}

// EnterRecovery moves one established connection into congestion recovery and
// advances its congestion epoch, retiring the tickets of the previous epoch.
func (l *RetransmitLedger) EnterRecovery(connID string) (ConnectionView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, err := l.connectionLocked(connID)
	if err != nil {
		return ConnectionView{}, err
	}
	if c.state != ConnEstablished {
		return ConnectionView{}, l.reject(ErrConnectionState)
	}
	c.state = ConnRecovery
	c.congestion = CongestionRecovery
	c.epoch++
	// Tickets of earlier epochs remain in the historical ticket log, but are
	// stale: only the current epoch has outstanding tickets.
	l.stats.Outstanding -= c.outstanding
	c.outstanding = 0
	c.issuedThisEpoch = 0
	l.stats.Established--
	l.stats.Recovering++
	return c.view(connID), nil
}

// ExitRecovery moves one connection out of congestion recovery into congestion
// avoidance without changing its congestion epoch.
func (l *RetransmitLedger) ExitRecovery(connID string) (ConnectionView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, err := l.connectionLocked(connID)
	if err != nil {
		return ConnectionView{}, err
	}
	if c.state != ConnRecovery {
		return ConnectionView{}, l.reject(ErrConnectionState)
	}
	c.state = ConnEstablished
	c.congestion = CongestionAvoidance
	l.stats.Recovering--
	l.stats.Established++
	return c.view(connID), nil
}

// CloseConnection closes one connection and rejects every later send, ack,
// recovery and ticket operation.
func (l *RetransmitLedger) CloseConnection(connID string) (ConnectionView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, err := l.connectionLocked(connID)
	if err != nil {
		return ConnectionView{}, err
	}
	switch c.state {
	case ConnClosed:
		return ConnectionView{}, l.reject(ErrConnectionState)
	case ConnEstablished:
		l.stats.Established--
	case ConnRecovery:
		l.stats.Recovering--
	}
	c.state = ConnClosed
	l.stats.Closed++
	return c.view(connID), nil
}

// Connection reports the public view of one connection.
func (l *RetransmitLedger) Connection(connID string) (ConnectionView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.conns[connID]
	if !ok {
		return ConnectionView{}, false
	}
	return c.view(connID), true
}

// Connections lists every connection known to the ledger.
func (l *RetransmitLedger) Connections() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.conns))
	for id := range l.conns {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// SendGroup records one flight group at the next unsent sequence. The group
// length must be positive and the congestion window and group capacity must
// still have room.
func (l *RetransmitLedger) SendGroup(connID string, seq, length int64) (GroupView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, err := l.connectionLocked(connID)
	if err != nil {
		return GroupView{}, err
	}
	if !c.acceptsData() {
		return GroupView{}, l.reject(ErrConnectionState)
	}
	if length <= 0 || seq > (1<<63-1)-length {
		return GroupView{}, l.reject(ErrInvalidArgument)
	}
	if _, exists := c.groups[seq]; exists {
		return GroupView{}, l.reject(ErrGroupExists)
	}
	if seq != c.sndNxt {
		return GroupView{}, l.reject(ErrInvalidArgument)
	}
	if c.groupCount >= l.cfg.MaxGroupsPerConn {
		return GroupView{}, l.reject(ErrGroupCap)
	}
	if c.pending >= l.cfg.CongestionWindow {
		return GroupView{}, l.reject(ErrCongestionWindow)
	}
	if c.groups == nil {
		c.groups = make(map[int64]groupEntry)
	}
	g := groupEntry{length: length, epoch: c.epoch, state: groupCodeSent}
	c.groups[seq] = g
	c.groupCount++
	c.pending++
	c.inFlight += length
	c.sndNxt = seq + length
	l.stats.Groups++
	l.stats.Pending++
	return groupView(connID, seq, g), nil
}

// SackGroup applies one selective acknowledgement to a flight group and frees
// its place in the congestion window.
func (l *RetransmitLedger) SackGroup(connID string, seq int64) (SackView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, err := l.connectionLocked(connID)
	if err != nil {
		return SackView{}, err
	}
	if !c.acceptsData() {
		return SackView{}, l.reject(ErrConnectionState)
	}
	g, ok := c.groups[seq]
	if !ok {
		return SackView{}, l.reject(ErrGroupMissing)
	}
	if g.state == groupCodeSacked {
		return SackView{}, l.reject(ErrGroupSacked)
	}
	g.state = groupCodeSacked
	g.epoch = c.epoch
	c.groups[seq] = g
	c.pending--
	c.sacked++
	c.inFlight -= g.length
	l.stats.Pending--
	l.stats.Sacked++
	return SackView{
		ConnID:  connID,
		Seq:     seq,
		Sacked:  c.sacked,
		Pending: c.pending,
		Epoch:   c.epoch,
	}, nil
}

// DropGroup marks one unacknowledged flight group as lost so that it can be
// retransmitted.
func (l *RetransmitLedger) DropGroup(connID string, seq int64) (GroupView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, err := l.connectionLocked(connID)
	if err != nil {
		return GroupView{}, err
	}
	if !c.acceptsData() {
		return GroupView{}, l.reject(ErrConnectionState)
	}
	g, ok := c.groups[seq]
	if !ok {
		return GroupView{}, l.reject(ErrGroupMissing)
	}
	if g.state == groupCodeSacked {
		return GroupView{}, l.reject(ErrGroupSacked)
	}
	if g.state != groupCodeLost {
		g.state = groupCodeLost
		g.epoch = c.epoch
		c.groups[seq] = g
	}
	return groupView(connID, seq, g), nil
}

// GroupAt reports the public view of one flight group.
func (l *RetransmitLedger) GroupAt(connID string, seq int64) (GroupView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.conns[connID]
	if !ok {
		return GroupView{}, false
	}
	g, ok := c.groups[seq]
	if !ok {
		return GroupView{}, false
	}
	return groupView(connID, seq, g), true
}

// PendingGroups reports how many flight groups of one connection are not
// selectively acknowledged.
func (l *RetransmitLedger) PendingGroups(connID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.conns[connID]
	if !ok {
		return 0
	}
	return c.pending
}

// InFlightBytes reports the total length of the unacknowledged flight groups of
// one connection.
func (l *RetransmitLedger) InFlightBytes(connID string) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.conns[connID]
	if !ok {
		return 0
	}
	return c.inFlight
}

// GrantTicket issues one retransmit ticket for a lost flight group inside the
// current congestion epoch, reserving its length from the retransmit budget.
func (l *RetransmitLedger) GrantTicket(connID string, seq int64) (GrantView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, err := l.connectionLocked(connID)
	if err != nil {
		return GrantView{}, err
	}
	if !c.acceptsData() {
		return GrantView{}, l.reject(ErrConnectionState)
	}
	g, ok := c.groups[seq]
	if !ok {
		return GrantView{}, l.reject(ErrGroupMissing)
	}
	if g.state == groupCodeSacked {
		return GrantView{}, l.reject(ErrGroupSacked)
	}
	// A group may issue at most one ticket per congestion epoch. Check this
	// before the group state so a concurrent/repeated grant is reported as a
	// duplicate ticket rather than as a state transition problem.
	if g.ticketEpoch == c.epoch {
		return GrantView{}, l.reject(ErrTicketExists)
	}
	if g.state != groupCodeLost {
		return GrantView{}, l.reject(ErrGroupNotLost)
	}
	if c.issuedThisEpoch >= l.cfg.MaxTicketsPerEpoch {
		return GrantView{}, l.reject(ErrTicketCap)
	}
	if g.length > c.budgetLeft {
		return GrantView{}, l.reject(ErrRetransmitBudget)
	}

	ticketID := l.seq
	l.seq++
	t := ticketEntry{seq: seq, bytes: g.length, epoch: c.epoch, state: ticketCodeIssued}
	if c.tickets == nil {
		c.tickets = make(map[uint64]ticketEntry)
	}
	c.tickets[ticketID] = t
	c.ticketOrder = append(c.ticketOrder, ticketID)
	c.outstanding++
	c.issuedThisEpoch++
	c.budgetLeft -= g.length
	g.state = groupCodeRetransmitted
	g.epoch = c.epoch
	g.ticketEpoch = c.epoch
	g.attempts++
	c.groups[seq] = g

	l.stats.Tickets++
	l.stats.Outstanding++
	l.stats.Retransmits++
	l.stats.Bytes += g.length

	return GrantView{
		Ticket:     ticketView(connID, ticketID, t),
		BudgetLeft: c.budgetLeft,
		Compared:   1,
	}, nil
}

// RedeemTicket consumes one issued ticket exactly once. Tickets from a retired
// congestion epoch are stale and cannot be redeemed.
func (l *RetransmitLedger) RedeemTicket(connID string, ticketID uint64) (TicketView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, err := l.connectionLocked(connID)
	if err != nil {
		return TicketView{}, err
	}
	if c.state == ConnClosed {
		return TicketView{}, l.reject(ErrConnectionState)
	}
	t, ok := c.tickets[ticketID]
	if !ok {
		return TicketView{}, l.reject(ErrTicketMissing)
	}
	if t.epoch != c.epoch {
		return TicketView{}, l.reject(ErrTicketStale)
	}
	if t.state != ticketCodeIssued {
		return TicketView{}, l.reject(ErrTicketSpent)
	}
	t.state = ticketCodeRedeemed
	c.tickets[ticketID] = t
	c.outstanding--
	l.stats.Outstanding--
	return ticketView(connID, ticketID, t), nil
}

// RevokeTicket withdraws one issued ticket, returning its bytes to the
// retransmit budget. A redeemed or revoked ticket cannot be revoked again.
func (l *RetransmitLedger) RevokeTicket(connID string, ticketID uint64) (TicketView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, err := l.connectionLocked(connID)
	if err != nil {
		return TicketView{}, err
	}
	if c.state == ConnClosed {
		return TicketView{}, l.reject(ErrConnectionState)
	}
	t, ok := c.tickets[ticketID]
	if !ok {
		return TicketView{}, l.reject(ErrTicketMissing)
	}
	if t.epoch != c.epoch {
		return TicketView{}, l.reject(ErrTicketStale)
	}
	if t.state != ticketCodeIssued {
		return TicketView{}, l.reject(ErrTicketSpent)
	}
	t.state = ticketCodeRevoked
	c.tickets[ticketID] = t
	c.outstanding--
	c.budgetLeft += t.bytes
	l.stats.Outstanding--
	return ticketView(connID, ticketID, t), nil
}

// TicketsOf lists every ticket of one connection in issue order.
func (l *RetransmitLedger) TicketsOf(connID string) []TicketView {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.conns[connID]
	if !ok {
		return nil
	}
	out := make([]TicketView, 0, len(c.ticketOrder))
	for _, id := range c.ticketOrder {
		t, ok := c.tickets[id]
		if !ok {
			continue
		}
		out = append(out, ticketView(connID, id, t))
	}
	return out
}

// OutstandingTickets reports how many issued tickets of the current congestion
// epoch one connection still holds.
func (l *RetransmitLedger) OutstandingTickets(connID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.conns[connID]
	if !ok {
		return 0
	}
	return c.outstanding
}

// CongestionWindow reports the congestion window adopted by one connection.
func (l *RetransmitLedger) CongestionWindow(connID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.conns[connID]
	if !ok {
		return 0
	}
	return c.cwnd
}

// CongestionEpoch reports the current congestion epoch of one connection.
func (l *RetransmitLedger) CongestionEpoch(connID string) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.conns[connID]
	if !ok {
		return 0
	}
	return c.epoch
}

// SackedCount reports how many flight groups one connection has selectively
// acknowledged.
func (l *RetransmitLedger) SackedCount(connID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.conns[connID]
	if !ok {
		return 0
	}
	return c.sacked
}

// Stats reports the counters of the ledger.
func (l *RetransmitLedger) Stats() LedgerStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

// ExportLedger serializes connections, flight groups, selective acknowledgement
// state, congestion epochs, tickets and counters as an opaque byte string.
func (l *RetransmitLedger) ExportLedger() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	body := make([]byte, 0, 1024)
	body = appendLedgerLimits(body, l.cfg)
	body = appendUint64(body, l.seq)
	body = appendLedgerStats(body, l.stats)

	ids := make([]string, 0, len(l.conns))
	for id := range l.conns {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	body = appendUint32(body, uint32(len(ids)))
	for _, id := range ids {
		c := l.conns[id]
		body = appendString(body, id)
		body = appendUint8(body, connStateCode(c.state))
		body = appendUint8(body, congestionStateCode(c.congestion))
		body = appendUint64(body, c.epoch)
		body = appendUint64(body, uint64(c.cwnd))
		body = appendInt64(body, c.sndNxt)
		body = appendUint64(body, uint64(c.pending))
		body = appendUint64(body, uint64(c.sacked))
		body = appendUint64(body, uint64(c.outstanding))
		body = appendInt64(body, c.budgetLeft)
		body = appendInt64(body, c.inFlight)
		body = appendUint64(body, uint64(c.groupCount))
		body = appendUint64(body, uint64(c.issuedThisEpoch))

		seqs := make([]int64, 0, len(c.groups))
		for seq := range c.groups {
			seqs = append(seqs, seq)
		}
		sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
		body = appendUint32(body, uint32(len(seqs)))
		for _, seq := range seqs {
			g := c.groups[seq]
			body = appendInt64(body, seq)
			body = appendInt64(body, g.length)
			body = appendUint8(body, g.state)
			body = appendUint32(body, g.attempts)
			body = appendUint64(body, g.epoch)
			body = appendUint64(body, g.ticketEpoch)
		}

		body = appendUint32(body, uint32(len(c.ticketOrder)))
		for _, ticketID := range c.ticketOrder {
			t := c.tickets[ticketID]
			body = appendUint64(body, ticketID)
			body = appendInt64(body, t.seq)
			body = appendInt64(body, t.bytes)
			body = appendUint8(body, t.state)
			body = appendUint64(body, t.epoch)
		}
	}

	out := make([]byte, 0, ledgerHeaderSize+len(body))
	out = append(out, ledgerMagic...)
	out = appendUint16(out, ledgerVersion)
	out = appendUint32(out, 0)
	binary.LittleEndian.PutUint32(out[ledgerMagicLen+2:], crc32.ChecksumIEEE(body))
	out = append(out, body...)
	return out, nil
}

// LoadLedger replaces the whole ledger state with an exported payload after
// validating all of it. A malformed payload leaves the ledger untouched.
func (l *RetransmitLedger) LoadLedger(data []byte) error {
	cfg, nextSeq, stats, conns, err := decodeLedger(data)
	if err != nil {
		return ErrBadLedgerState
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = cfg
	l.seq = nextSeq
	l.stats = stats
	l.conns = conns
	return nil
}

// validLedgerLimits reports whether the bounds are usable.
func validLedgerLimits(cfg LedgerLimits) bool {
	return cfg.MaxConnections > 0 &&
		cfg.MaxGroupsPerConn > 0 &&
		cfg.CongestionWindow > 0 &&
		cfg.MaxTicketsPerEpoch > 0 &&
		cfg.MaxCompareTickets > 0 &&
		cfg.MaxRetransmitBytes > 0
}

func (l *RetransmitLedger) reject(err error) error {
	l.stats.Rejected++
	return err
}

func (l *RetransmitLedger) connectionLocked(connID string) (*connEntry, error) {
	c, ok := l.conns[connID]
	if !ok {
		return nil, l.reject(ErrConnectionMissing)
	}
	return c, nil
}

func (c *connEntry) acceptsData() bool {
	return c.state == ConnEstablished || c.state == ConnRecovery
}

func (c *connEntry) view(connID string) ConnectionView {
	return ConnectionView{
		ConnID:      connID,
		State:       c.state,
		Congestion:  c.congestion,
		Epoch:       c.epoch,
		Cwnd:        c.cwnd,
		SndNxt:      c.sndNxt,
		Pending:     c.pending,
		Sacked:      c.sacked,
		Outstanding: c.outstanding,
		BudgetLeft:  c.budgetLeft,
	}
}

func groupView(connID string, seq int64, g groupEntry) GroupView {
	return GroupView{
		ConnID:   connID,
		Seq:      seq,
		Length:   g.length,
		State:    groupStateName(g.state),
		Attempts: int(g.attempts),
		Epoch:    g.epoch,
	}
}

func ticketView(connID string, ticketID uint64, t ticketEntry) TicketView {
	return TicketView{
		ConnID:   connID,
		TicketID: ticketID,
		Seq:      t.seq,
		State:    ticketStateName(t.state),
		Epoch:    t.epoch,
		Bytes:    t.bytes,
	}
}

func groupStateName(state uint8) string {
	switch state {
	case groupCodeSent:
		return GroupSent
	case groupCodeLost:
		return GroupLost
	case groupCodeRetransmitted:
		return GroupRetransmitted
	case groupCodeSacked:
		return GroupSacked
	default:
		return ""
	}
}

func ticketStateName(state uint8) string {
	switch state {
	case ticketCodeIssued:
		return TicketIssued
	case ticketCodeRedeemed:
		return TicketRedeemed
	case ticketCodeRevoked:
		return TicketRevoked
	default:
		return ""
	}
}

func connStateCode(state string) uint8 {
	switch state {
	case ConnSynSent:
		return connCodeSynSent
	case ConnEstablished:
		return connCodeEstablished
	case ConnRecovery:
		return connCodeRecovery
	case ConnClosed:
		return connCodeClosed
	default:
		return 0
	}
}

func connStateName(code uint8) (string, bool) {
	switch code {
	case connCodeSynSent:
		return ConnSynSent, true
	case connCodeEstablished:
		return ConnEstablished, true
	case connCodeRecovery:
		return ConnRecovery, true
	case connCodeClosed:
		return ConnClosed, true
	default:
		return "", false
	}
}

func congestionStateCode(state string) uint8 {
	switch state {
	case CongestionSlowStart:
		return congestionCodeSlowStart
	case CongestionAvoidance:
		return congestionCodeAvoidance
	case CongestionRecovery:
		return congestionCodeRecovery
	default:
		return 0
	}
}

func congestionStateName(code uint8) (string, bool) {
	switch code {
	case congestionCodeSlowStart:
		return CongestionSlowStart, true
	case congestionCodeAvoidance:
		return CongestionAvoidance, true
	case congestionCodeRecovery:
		return CongestionRecovery, true
	default:
		return "", false
	}
}

func validGroupCode(code uint8) bool {
	return code >= groupCodeSent && code <= groupCodeSacked
}

func validTicketCode(code uint8) bool {
	return code >= ticketCodeIssued && code <= ticketCodeRevoked
}

// Ledger wire format. The body is checksummed so any truncation, extension or
// bit flip is rejected before it can alter live state.
const (
	ledgerMagic      = "TCPRLGR1"
	ledgerMagicLen   = 8
	ledgerVersion    = uint16(1)
	ledgerHeaderSize = ledgerMagicLen + 2 + 4
)

func appendUint8(dst []byte, v uint8) []byte { return append(dst, v) }

func appendUint16(dst []byte, v uint16) []byte {
	var buf [2]byte
	binary.LittleEndian.PutUint16(buf[:], v)
	return append(dst, buf[:]...)
}

func appendUint32(dst []byte, v uint32) []byte {
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], v)
	return append(dst, buf[:]...)
}

func appendUint64(dst []byte, v uint64) []byte {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], v)
	return append(dst, buf[:]...)
}

func appendInt64(dst []byte, v int64) []byte { return appendUint64(dst, uint64(v)) }

func appendString(dst []byte, s string) []byte {
	dst = appendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}

func appendLedgerLimits(dst []byte, cfg LedgerLimits) []byte {
	dst = appendUint64(dst, uint64(cfg.MaxConnections))
	dst = appendUint64(dst, uint64(cfg.MaxGroupsPerConn))
	dst = appendUint64(dst, uint64(cfg.CongestionWindow))
	dst = appendUint64(dst, uint64(cfg.MaxTicketsPerEpoch))
	dst = appendUint64(dst, uint64(cfg.MaxCompareTickets))
	dst = appendInt64(dst, cfg.MaxRetransmitBytes)
	return dst
}

func appendLedgerStats(dst []byte, stats LedgerStats) []byte {
	dst = appendUint64(dst, uint64(stats.Connections))
	dst = appendUint64(dst, uint64(stats.Established))
	dst = appendUint64(dst, uint64(stats.Recovering))
	dst = appendUint64(dst, uint64(stats.Closed))
	dst = appendUint64(dst, uint64(stats.Groups))
	dst = appendUint64(dst, uint64(stats.Pending))
	dst = appendUint64(dst, uint64(stats.Sacked))
	dst = appendUint64(dst, uint64(stats.Tickets))
	dst = appendUint64(dst, uint64(stats.Outstanding))
	dst = appendUint64(dst, uint64(stats.Retransmits))
	dst = appendInt64(dst, stats.Bytes)
	dst = appendUint64(dst, uint64(stats.Rejected))
	return dst
}

type ledgerDecoder struct {
	data []byte
	off  int
	bad  bool
}

func (d *ledgerDecoder) remaining() int {
	if d.bad {
		return 0
	}
	return len(d.data) - d.off
}

func (d *ledgerDecoder) need(n int) bool {
	if d.bad || n < 0 || n > len(d.data)-d.off {
		d.bad = true
		return false
	}
	return true
}

func (d *ledgerDecoder) uint8() uint8 {
	if !d.need(1) {
		return 0
	}
	v := d.data[d.off]
	d.off++
	return v
}

func (d *ledgerDecoder) uint16() uint16 {
	if !d.need(2) {
		return 0
	}
	v := binary.LittleEndian.Uint16(d.data[d.off:])
	d.off += 2
	return v
}

func (d *ledgerDecoder) uint32() uint32 {
	if !d.need(4) {
		return 0
	}
	v := binary.LittleEndian.Uint32(d.data[d.off:])
	d.off += 4
	return v
}

func (d *ledgerDecoder) uint64() uint64 {
	if !d.need(8) {
		return 0
	}
	v := binary.LittleEndian.Uint64(d.data[d.off:])
	d.off += 8
	return v
}

func (d *ledgerDecoder) int64() int64 { return int64(d.uint64()) }

func (d *ledgerDecoder) string() string {
	n := d.uint32()
	if d.bad || uint64(n) > uint64(d.remaining()) {
		d.bad = true
		return ""
	}
	s := string(d.data[d.off : d.off+int(n)])
	d.off += int(n)
	return s
}

func decodeLedger(data []byte) (LedgerLimits, uint64, LedgerStats, map[string]*connEntry, error) {
	var (
		cfg     LedgerLimits
		nextSeq uint64
		stats   LedgerStats
		conns   map[string]*connEntry
	)
	if len(data) < ledgerHeaderSize || string(data[:ledgerMagicLen]) != ledgerMagic {
		return cfg, 0, stats, nil, ErrBadLedgerState
	}
	if binary.LittleEndian.Uint16(data[ledgerMagicLen:]) != ledgerVersion {
		return cfg, 0, stats, nil, ErrBadLedgerState
	}
	wantCRC := binary.LittleEndian.Uint32(data[ledgerMagicLen+2:])
	body := data[ledgerHeaderSize:]
	if crc32.ChecksumIEEE(body) != wantCRC {
		return cfg, 0, stats, nil, ErrBadLedgerState
	}

	d := &ledgerDecoder{data: body}
	cfg = LedgerLimits{
		MaxConnections:     int(d.uint64()),
		MaxGroupsPerConn:   int(d.uint64()),
		CongestionWindow:   int(d.uint64()),
		MaxTicketsPerEpoch: int(d.uint64()),
		MaxCompareTickets:  int(d.uint64()),
		MaxRetransmitBytes: d.int64(),
	}
	nextSeq = d.uint64()
	stats = LedgerStats{
		Connections: int(d.uint64()),
		Established: int(d.uint64()),
		Recovering:  int(d.uint64()),
		Closed:      int(d.uint64()),
		Groups:      int(d.uint64()),
		Pending:     int(d.uint64()),
		Sacked:      int(d.uint64()),
		Tickets:     int(d.uint64()),
		Outstanding: int(d.uint64()),
		Retransmits: int(d.uint64()),
		Bytes:       d.int64(),
		Rejected:    int(d.uint64()),
	}
	if d.bad || !validLedgerLimits(cfg) || nextSeq == 0 {
		return cfg, 0, stats, nil, ErrBadLedgerState
	}
	if stats.Connections < 0 || stats.Established < 0 || stats.Recovering < 0 ||
		stats.Closed < 0 || stats.Groups < 0 || stats.Pending < 0 ||
		stats.Sacked < 0 || stats.Tickets < 0 || stats.Outstanding < 0 ||
		stats.Retransmits < 0 || stats.Bytes < 0 || stats.Rejected < 0 {
		return cfg, 0, stats, nil, ErrBadLedgerState
	}

	connCount := d.uint32()
	if d.bad || int64(connCount) > int64(d.remaining())+1 {
		return cfg, 0, stats, nil, ErrBadLedgerState
	}
	conns = make(map[string]*connEntry, minInt(int(connCount), 4096))
	maxTicketID := uint64(0)
	var (
		derivedEstablished int
		derivedRecovering  int
		derivedClosed      int
		derivedGroups      int
		derivedPending     int
		derivedSacked      int
		derivedTickets     int
		derivedOutstanding int
		derivedRetransmits int
		varDerivedBytes    int64
	)

	for i := uint32(0); i < connCount && !d.bad; i++ {
		connID := d.string()
		state, stateOK := connStateName(d.uint8())
		congestion, congestionOK := congestionStateName(d.uint8())
		c := &connEntry{
			state:           state,
			congestion:      congestion,
			epoch:           d.uint64(),
			cwnd:            int(d.uint64()),
			sndNxt:          d.int64(),
			pending:         int(d.uint64()),
			sacked:          int(d.uint64()),
			outstanding:     int(d.uint64()),
			budgetLeft:      d.int64(),
			inFlight:        d.int64(),
			groupCount:      int(d.uint64()),
			issuedThisEpoch: int(d.uint64()),
		}
		if d.bad || connID == "" || !stateOK || !congestionOK || c.epoch == 0 ||
			c.cwnd <= 0 || c.sndNxt < 0 || c.pending < 0 || c.sacked < 0 ||
			c.outstanding < 0 || c.budgetLeft < 0 || c.inFlight < 0 ||
			c.groupCount < 0 || c.issuedThisEpoch < 0 {
			return cfg, 0, stats, nil, ErrBadLedgerState
		}
		if _, exists := conns[connID]; exists {
			return cfg, 0, stats, nil, ErrBadLedgerState
		}
		switch c.state {
		case ConnEstablished:
			derivedEstablished++
		case ConnRecovery:
			derivedRecovering++
		case ConnClosed:
			derivedClosed++
		}

		groupCount := d.uint32()
		if d.bad || uint64(groupCount) > uint64(d.remaining()) {
			return cfg, 0, stats, nil, ErrBadLedgerState
		}
		c.groups = make(map[int64]groupEntry, minInt(int(groupCount), 4096))
		var (
			prevEnd     int64
			havePrev    bool
			pending     int
			sacked      int
			inFlight    int64
			groupEpochs = make(map[int64]uint64, minInt(int(groupCount), 4096))
		)
		for j := uint32(0); j < groupCount; j++ {
			seq := d.int64()
			length := d.int64()
			stateCode := d.uint8()
			attempts := d.uint32()
			epoch := d.uint64()
			ticketEpoch := d.uint64()
			if d.bad || seq < 0 || length <= 0 || seq > (1<<63-1)-length ||
				!validGroupCode(stateCode) || epoch == 0 || epoch > c.epoch ||
				ticketEpoch > c.epoch {
				return cfg, 0, stats, nil, ErrBadLedgerState
			}
			if havePrev && seq != prevEnd {
				return cfg, 0, stats, nil, ErrBadLedgerState
			}
			g := groupEntry{
				length:      length,
				epoch:       epoch,
				ticketEpoch: ticketEpoch,
				attempts:    attempts,
				state:       stateCode,
			}
			c.groups[seq] = g
			groupEpochs[seq] = ticketEpoch
			prevEnd = seq + length
			havePrev = true
			if stateCode == groupCodeSacked {
				sacked++
			} else {
				pending++
				if length > (1<<63-1)-inFlight {
					return cfg, 0, stats, nil, ErrBadLedgerState
				}
				inFlight += length
			}
		}
		if int(groupCount) != c.groupCount || c.pending != pending ||
			c.sacked != sacked || c.inFlight != inFlight {
			return cfg, 0, stats, nil, ErrBadLedgerState
		}
		if havePrev && c.sndNxt != prevEnd {
			return cfg, 0, stats, nil, ErrBadLedgerState
		}

		ticketCount := d.uint32()
		if d.bad || uint64(ticketCount) > uint64(d.remaining()) {
			return cfg, 0, stats, nil, ErrBadLedgerState
		}
		c.tickets = make(map[uint64]ticketEntry, minInt(int(ticketCount), 4096))
		c.ticketOrder = make([]uint64, 0, minInt(int(ticketCount), 4096))
		var currentEpochTickets int
		for j := uint32(0); j < ticketCount; j++ {
			ticketID := d.uint64()
			seq := d.int64()
			bytes := d.int64()
			stateCode := d.uint8()
			epoch := d.uint64()
			if d.bad || ticketID == 0 || bytes <= 0 || !validTicketCode(stateCode) ||
				epoch == 0 || epoch > c.epoch {
				return cfg, 0, stats, nil, ErrBadLedgerState
			}
			if _, exists := c.tickets[ticketID]; exists {
				return cfg, 0, stats, nil, ErrBadLedgerState
			}
			g, ok := c.groups[seq]
			if !ok || g.length != bytes {
				return cfg, 0, stats, nil, ErrBadLedgerState
			}
			c.tickets[ticketID] = ticketEntry{seq: seq, bytes: bytes, epoch: epoch, state: stateCode}
			c.ticketOrder = append(c.ticketOrder, ticketID)
			if ticketID > maxTicketID {
				maxTicketID = ticketID
			}
			if epoch == c.epoch {
				currentEpochTickets++
			}
			if g.ticketEpoch < epoch {
				g.ticketEpoch = epoch
				c.groups[seq] = g
			}
		}
		for seq, g := range c.groups {
			if groupEpochs[seq] != g.ticketEpoch {
				return cfg, 0, stats, nil, ErrBadLedgerState
			}
		}
		if c.issuedThisEpoch != currentEpochTickets ||
			c.outstanding != derivedOutstandingForConn(c) {
			return cfg, 0, stats, nil, ErrBadLedgerState
		}

		derivedGroups += c.groupCount
		derivedPending += c.pending
		derivedSacked += c.sacked
		derivedTickets += len(c.tickets)
		derivedOutstanding += c.outstanding
		for _, g := range c.groups {
			derivedRetransmits += int(g.attempts)
		}
		for _, t := range c.tickets {
			if t.bytes > (1<<63-1)-varDerivedBytes {
				return cfg, 0, stats, nil, ErrBadLedgerState
			}
			varDerivedBytes += t.bytes
		}
		conns[connID] = c
	}

	if d.bad || d.off != len(d.data) {
		return cfg, 0, stats, nil, ErrBadLedgerState
	}
	if maxTicketID >= nextSeq {
		return cfg, 0, stats, nil, ErrBadLedgerState
	}
	if stats.Connections != len(conns) || stats.Established != derivedEstablished ||
		stats.Recovering != derivedRecovering || stats.Closed != derivedClosed ||
		stats.Groups != derivedGroups || stats.Pending != derivedPending ||
		stats.Sacked != derivedSacked || stats.Tickets != derivedTickets ||
		stats.Outstanding != derivedOutstanding ||
		stats.Retransmits != derivedRetransmits || stats.Bytes != varDerivedBytes {
		return cfg, 0, stats, nil, ErrBadLedgerState
	}
	return cfg, nextSeq, stats, conns, nil
}

func derivedOutstandingForConn(c *connEntry) int {
	n := 0
	for _, t := range c.tickets {
		if t.epoch == c.epoch && t.state == ticketCodeIssued {
			n++
		}
	}
	return n
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

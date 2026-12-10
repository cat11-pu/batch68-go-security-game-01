package task

import (
	"bytes"
	"container/heap"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"sort"
	"sync"
)

// errNotImplemented marks behaviour that was supplied by the initial scaffold.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the device code ledger.
var (
	ErrInvalidArgument = errors.New("invalid ledger argument")
	ErrUnknownClient   = errors.New("unknown client")
	ErrClientExists    = errors.New("client already registered")
	ErrClientLimit     = errors.New("client table full")
	ErrUnknownCode     = errors.New("unknown code")
	ErrCodeLimit       = errors.New("device code budget exhausted")
	ErrPendingLimit    = errors.New("client pending budget exhausted")
	ErrSlowDown        = errors.New("polling too fast")
	ErrAlreadyDecided  = errors.New("code already decided")
	ErrNotApproved     = errors.New("code not approved")
	ErrCodeConsumed    = errors.New("code already exchanged")
	ErrCodeExpired     = errors.New("code expired")
	ErrClientMismatch  = errors.New("code belongs to another client")
	ErrClockBackwards  = errors.New("clock moved backwards")
	ErrLedgerSnapshot  = errors.New("malformed ledger snapshot")
)

// Device code states reported by the ledger.
const (
	StatusPending   = "pending"
	StatusApproved  = "approved"
	StatusDenied    = "denied"
	StatusExchanged = "exchanged"
)

const (
	snapshotMagic   = "ODCL-LEDGER-1"
	snapshotVersion = uint64(1)
)

// Config bounds one device code ledger.
type Config struct {
	MaxCodes     int
	MaxClients   int
	MaxScan      int
	CodeTTL      int64
	PollInterval int64
	MaxPending   int
}

// DeviceCodeView reports one device code and its user code.
type DeviceCodeView struct {
	DeviceCode string
	UserCode   string
	ClientID   string
	Scope      string
	Status     string
	IssuedAt   int64
	ExpiresAt  int64
	Interval   int64
	Revision   uint64
}

// PollResult reports one poll of a user code.
type PollResult struct {
	DeviceCode string
	Status     string
	Interval   int64
	Attempts   int
	Scanned    int
}

// ExchangeResult reports one device token issued by an exchange.
type ExchangeResult struct {
	Token    string
	ClientID string
	Subject  string
	IssuedAt int64
	Revision uint64
}

// ExpireReport describes one expiry pass.
type ExpireReport struct {
	Now       int64
	Expired   int
	Removed   int
	Remaining int
	Revision  uint64
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Revision uint64
	Before   int
	After    int
	Dropped  int
}

// Summary reports the shape of the ledger.
type Summary struct {
	Codes     int
	Pending   int
	Approved  int
	Exchanged int
	Clients   int
	Revision  uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Issued      int64
	Polled      int64
	SlowDowns   int64
	Approved    int64
	Denied      int64
	Exchanged   int64
	Expired     int64
	Revoked     int64
	Rejected    int64
	Codes       int
	Scanned     int
	Compactions int64
	Restores    int64
}

// codeRecord is one internal device code row. The device and user maps both
// point at this same row, so every transition updates one fact and both views
// remain aligned.
type codeRecord struct {
	deviceCode string
	userCode   string
	clientID   string
	scope      string
	status     string
	subject    string
	issuedAt   int64
	expiresAt  int64
	interval   int64
	lastPoll   int64
	attempts   int
	seq        int
	revision   uint64

	prev      *codeRecord
	next      *codeRecord
	heapIndex int
}

// clientRecord is one registered client and its insertion-ordered pending
// queue. Nodes are removed in O(1), avoiding stale slice entries or rescans.
type clientRecord struct {
	id      string
	head    *codeRecord
	tail    *codeRecord
	pending int
}

func (c *clientRecord) appendLocked(rec *codeRecord) {
	rec.prev = c.tail
	rec.next = nil
	if c.tail != nil {
		c.tail.next = rec
	} else {
		c.head = rec
	}
	c.tail = rec
	c.pending++
}

func (c *clientRecord) removeLocked(rec *codeRecord) {
	if rec.prev != nil {
		rec.prev.next = rec.next
	} else if c.head == rec {
		c.head = rec.next
	}
	if rec.next != nil {
		rec.next.prev = rec.prev
	} else if c.tail == rec {
		c.tail = rec.prev
	}
	rec.prev = nil
	rec.next = nil
	c.pending--
}

// expiryHeap orders live rows by deadline and then issuance sequence.
type expiryHeap []*codeRecord

func (h expiryHeap) Len() int { return len(h) }

func (h expiryHeap) Less(i, j int) bool {
	left, right := h[i], h[j]
	if left.expiresAt != right.expiresAt {
		return left.expiresAt < right.expiresAt
	}
	return left.seq < right.seq
}

func (h expiryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}

func (h *expiryHeap) Push(value any) {
	rec := value.(*codeRecord)
	rec.heapIndex = len(*h)
	*h = append(*h, rec)
}

func (h *expiryHeap) Pop() any {
	old := *h
	n := len(old)
	rec := old[n-1]
	old[n-1] = nil
	rec.heapIndex = -1
	*h = old[:n-1]
	return rec
}

// Ledger keeps device codes, user codes and the per-client polling index over
// one revision, one pending budget and one scan budget.
type Ledger struct {
	cfg Config

	mu             sync.Mutex
	generation     uint64
	lastExpiry     int64
	sequence       int
	tokens         int
	clients        map[string]*clientRecord
	codes          map[string]*codeRecord
	users          map[string]*codeRecord
	expiry         expiryHeap
	material       []uint64
	pendingTotal   int
	approvedTotal  int
	exchangedTotal int
	lastReport     ExpireReport
	lastFold       CompactionReport
	stats          Stats
}

// NewLedger builds a usable, empty ledger with the given bounds.
func NewLedger(cfg Config) *Ledger {
	return &Ledger{
		cfg:     cfg,
		clients: make(map[string]*clientRecord),
		codes:   make(map[string]*codeRecord),
		users:   make(map[string]*codeRecord),
		expiry:  make(expiryHeap, 0),
	}
}

// Config returns the bounds the ledger was built with.
func (l *Ledger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// Reconfigure replaces the bounds used by later operations. Existing rows are
// retained; new admissions and checks use the tightened or widened bounds.
func (l *Ledger) Reconfigure(cfg Config) error {
	if !validConfig(cfg) {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = cfg
	return nil
}

// RegisterClient declares one client that may request device codes.
func (l *Ledger) RegisterClient(clientID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if clientID == "" {
		l.stats.Rejected++
		return ErrInvalidArgument
	}
	if _, exists := l.clients[clientID]; exists {
		l.stats.Rejected++
		return ErrClientExists
	}
	if len(l.clients) >= l.cfg.MaxClients {
		l.stats.Rejected++
		return ErrClientLimit
	}

	l.clients[clientID] = &clientRecord{id: clientID}
	return nil
}

// Clients lists the registered clients in ascending order.
func (l *Ledger) Clients() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	clients := make([]string, 0, len(l.clients))
	for clientID := range l.clients {
		clients = append(clients, clientID)
	}
	sort.Strings(clients)
	return clients
}

// Issue creates one pending device code and its user code.
func (l *Ledger) Issue(clientID, scope string, now int64) (DeviceCodeView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Scanned = 1
	if clientID == "" || scope == "" {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrInvalidArgument
	}
	if !validConfig(l.cfg) {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrInvalidArgument
	}
	client, exists := l.clients[clientID]
	if !exists {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrUnknownClient
	}
	if len(l.codes) >= l.cfg.MaxCodes {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrCodeLimit
	}
	if client.pending >= l.cfg.MaxPending {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrPendingLimit
	}

	l.sequence++
	sequence := l.sequence
	deviceCode := fmt.Sprintf("dc-%d", sequence)
	userCode := fmt.Sprintf("uc-%d", sequence)
	record := &codeRecord{
		deviceCode: deviceCode,
		userCode:   userCode,
		clientID:   clientID,
		scope:      scope,
		status:     StatusPending,
		issuedAt:   now,
		expiresAt:  now + l.cfg.CodeTTL,
		interval:   l.cfg.PollInterval,
		seq:        sequence,
		heapIndex:  -1,
	}

	l.generation++
	record.revision = l.generation

	l.codes[deviceCode] = record
	l.users[userCode] = record
	client.appendLocked(record)
	heap.Push(&l.expiry, record)

	l.pendingTotal++
	l.stats.Issued++
	l.stats.Codes = len(l.codes)
	return codeView(record), nil
}

// Poll reports the state of one user code from the polling client.
func (l *Ledger) Poll(userCode string, now int64) (PollResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Scanned = 1
	record, exists := l.users[userCode]
	if !exists {
		l.stats.Rejected++
		return PollResult{}, ErrUnknownCode
	}

	switch record.status {
	case StatusExchanged:
		l.stats.Rejected++
		return PollResult{}, ErrCodeConsumed
	case StatusDenied:
		l.stats.Polled++
		return PollResult{
			DeviceCode: record.deviceCode,
			Status:     StatusDenied,
			Interval:   record.interval,
			Attempts:   record.attempts,
			Scanned:    1,
		}, nil
	case StatusPending, StatusApproved:
		if now >= record.expiresAt {
			l.stats.Rejected++
			return PollResult{}, ErrCodeExpired
		}
		if record.lastPoll != 0 && now < record.lastPoll+record.interval {
			l.stats.SlowDowns++
			l.stats.Rejected++
			return PollResult{}, ErrSlowDown
		}

		record.attempts++
		record.lastPoll = now
		l.stats.Polled++
		return PollResult{
			DeviceCode: record.deviceCode,
			Status:     record.status,
			Interval:   record.interval,
			Attempts:   record.attempts,
			Scanned:    1,
		}, nil
	default:
		l.stats.Rejected++
		return PollResult{}, ErrUnknownCode
	}
}

// Approve binds one pending user code to a subject.
func (l *Ledger) Approve(userCode, subject string, now int64) (DeviceCodeView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Scanned = 1
	record, exists := l.users[userCode]
	if !exists {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrUnknownCode
	}
	if record.status != StatusPending {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrAlreadyDecided
	}
	if subject == "" {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrInvalidArgument
	}
	if now >= record.expiresAt {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrCodeExpired
	}

	if client := l.clients[record.clientID]; client != nil {
		client.removeLocked(record)
	}
	l.pendingTotal--
	l.approvedTotal++

	record.status = StatusApproved
	record.subject = subject
	l.generation++
	record.revision = l.generation
	l.stats.Approved++
	return codeView(record), nil
}

// Deny rejects one pending user code.
func (l *Ledger) Deny(userCode string, now int64) (DeviceCodeView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Scanned = 1
	record, exists := l.users[userCode]
	if !exists {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrUnknownCode
	}
	if record.status != StatusPending {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrAlreadyDecided
	}
	if now >= record.expiresAt {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrCodeExpired
	}

	if client := l.clients[record.clientID]; client != nil {
		client.removeLocked(record)
	}
	l.pendingTotal--

	record.status = StatusDenied
	l.generation++
	record.revision = l.generation
	l.stats.Denied++
	return codeView(record), nil
}

// Exchange turns one approved device code into a token. The lookup, status
// check, token allocation and state transition happen in one critical section.
func (l *Ledger) Exchange(deviceCode, clientID string, now int64) (ExchangeResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Scanned = 1
	if deviceCode == "" || clientID == "" {
		l.stats.Rejected++
		return ExchangeResult{}, ErrInvalidArgument
	}

	record, exists := l.codes[deviceCode]
	if !exists {
		l.stats.Rejected++
		return ExchangeResult{}, ErrUnknownCode
	}
	if record.clientID != clientID {
		l.stats.Rejected++
		return ExchangeResult{}, ErrClientMismatch
	}

	switch record.status {
	case StatusExchanged:
		l.stats.Rejected++
		return ExchangeResult{}, ErrCodeConsumed
	case StatusApproved:
		if now >= record.expiresAt {
			l.stats.Rejected++
			return ExchangeResult{}, ErrCodeExpired
		}
	default:
		l.stats.Rejected++
		return ExchangeResult{}, ErrNotApproved
	}

	l.tokens++
	token := fmt.Sprintf("tok-%d", l.tokens)
	record.status = StatusExchanged
	l.approvedTotal--
	l.exchangedTotal++
	l.generation++
	record.revision = l.generation
	l.stats.Exchanged++
	return ExchangeResult{
		Token:    token,
		ClientID: record.clientID,
		Subject:  record.subject,
		IssuedAt: now,
		Revision: record.revision,
	}, nil
}

// Lookup reports one code by its user code.
func (l *Ledger) Lookup(userCode string) (DeviceCodeView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.users[userCode]
	if !ok {
		return DeviceCodeView{}, false
	}
	return codeView(record), true
}

// CodeOf reports one code by its device code.
func (l *Ledger) CodeOf(deviceCode string) (DeviceCodeView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.codes[deviceCode]
	if !ok {
		return DeviceCodeView{}, false
	}
	return codeView(record), true
}

// PendingOf reports how many pending codes one client holds.
func (l *Ledger) PendingOf(clientID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	client, ok := l.clients[clientID]
	if !ok {
		return 0
	}
	return client.pending
}

// OldestPending reports the earliest pending code of one client.
func (l *Ledger) OldestPending(clientID string) (DeviceCodeView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	client, ok := l.clients[clientID]
	if !ok || client.head == nil {
		return DeviceCodeView{}, false
	}
	return codeView(client.head), true
}

// Expire drops every code that reached its deadline.
func (l *Ledger) Expire(now int64) (ExpireReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if now < l.lastExpiry {
		l.stats.Rejected++
		return ExpireReport{}, ErrClockBackwards
	}
	l.lastExpiry = now

	expired := 0
	removed := 0
	for l.expiry.Len() > 0 {
		record := l.expiry[0]
		if record.expiresAt > now {
			break
		}
		popped := heap.Pop(&l.expiry)
		record = popped.(*codeRecord)
		expired++
		l.deleteRecordLocked(record)
		removed++
	}

	report := ExpireReport{
		Now:       now,
		Expired:   expired,
		Removed:   removed,
		Remaining: len(l.codes),
		Revision:  l.generation,
	}
	if removed > 0 {
		l.generation++
		report.Revision = l.generation
	}
	l.lastReport = report
	l.stats.Expired += int64(expired)
	l.stats.Codes = len(l.codes)
	l.stats.Scanned = 1
	return report, nil
}

// Revoke removes one code in any state and all of its indexes.
func (l *Ledger) Revoke(deviceCode string) (DeviceCodeView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Scanned = 1
	record, exists := l.codes[deviceCode]
	if !exists {
		l.stats.Rejected++
		return DeviceCodeView{}, ErrUnknownCode
	}

	l.generation++
	record.revision = l.generation
	view := codeView(record)
	l.deleteRecordLocked(record)
	l.stats.Revoked++
	l.stats.Codes = len(l.codes)
	return view, nil
}

// LastExpiry reports the most recent expiry pass.
func (l *Ledger) LastExpiry() ExpireReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastReport
}

// Summary reports the shape of the ledger.
func (l *Ledger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()

	return Summary{
		Codes:     len(l.codes),
		Pending:   l.pendingTotal,
		Approved:  l.approvedTotal,
		Exchanged: l.exchangedTotal,
		Clients:   len(l.clients),
		Revision:  l.generation,
	}
}

// Stats reports the counters of the ledger.
func (l *Ledger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()

	stats := l.stats
	stats.Codes = len(l.codes)
	return stats
}

// Generation reports the current revision.
func (l *Ledger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.generation
}

// Compact folds removed material into the live baseline.
func (l *Ledger) Compact() (CompactionReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	before := len(l.material)
	l.material = nil
	if before > 0 {
		l.generation++
	}

	report := CompactionReport{
		Revision: l.generation,
		Before:   before,
		After:    0,
		Dropped:  before,
	}
	l.lastFold = report
	l.stats.Compactions++
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (l *Ledger) LastCompaction() CompactionReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastFold
}

// Validate checks the internal consistency of the ledger.
func (l *Ledger) Validate() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.validateLocked()
}

func codeView(record *codeRecord) DeviceCodeView {
	return DeviceCodeView{
		DeviceCode: record.deviceCode,
		UserCode:   record.userCode,
		ClientID:   record.clientID,
		Scope:      record.scope,
		Status:     record.status,
		IssuedAt:   record.issuedAt,
		ExpiresAt:  record.expiresAt,
		Interval:   record.interval,
		Revision:   record.revision,
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxCodes > 0 &&
		cfg.MaxClients > 0 &&
		cfg.MaxScan > 0 &&
		cfg.CodeTTL > 0 &&
		cfg.PollInterval > 0 &&
		cfg.MaxPending > 0
}

func validStatus(status string) bool {
	switch status {
	case StatusPending, StatusApproved, StatusDenied, StatusExchanged:
		return true
	default:
		return false
	}
}

// deleteRecordLocked removes one row from both key indexes, the client queue,
// the deadline heap and the state counts. Callers hold l.mu.
func (l *Ledger) deleteRecordLocked(record *codeRecord) {
	delete(l.codes, record.deviceCode)
	delete(l.users, record.userCode)

	if client := l.clients[record.clientID]; client != nil {
		if record.status == StatusPending {
			client.removeLocked(record)
			l.pendingTotal--
		}
	}
	switch record.status {
	case StatusApproved:
		l.approvedTotal--
	case StatusExchanged:
		l.exchangedTotal--
	}

	if record.heapIndex >= 0 && record.heapIndex < len(l.expiry) && l.expiry[record.heapIndex] == record {
		heap.Remove(&l.expiry, record.heapIndex)
	}
	l.material = append(l.material, record.revision)
}

func (l *Ledger) validateLocked() error {
	if l.stats.Codes != len(l.codes) {
		return fmt.Errorf("%w: code counter mismatch", ErrLedgerSnapshot)
	}
	if len(l.users) != len(l.codes) {
		return fmt.Errorf("%w: dual index size mismatch", ErrLedgerSnapshot)
	}
	if len(l.expiry) != len(l.codes) {
		return fmt.Errorf("%w: expiry index size mismatch", ErrLedgerSnapshot)
	}
	if l.sequence != int(l.stats.Issued) {
		return fmt.Errorf("%w: issue sequence mismatch", ErrLedgerSnapshot)
	}
	if l.tokens != int(l.stats.Exchanged) {
		return fmt.Errorf("%w: token sequence mismatch", ErrLedgerSnapshot)
	}

	pendingSeen := make(map[string]struct{})
	pendingCount := 0
	approvedCount := 0
	exchangedCount := 0

	for deviceCode, record := range l.codes {
		if record == nil || record.deviceCode != deviceCode ||
			record.userCode == "" || record.clientID == "" || record.scope == "" {
			return fmt.Errorf("%w: malformed device row", ErrLedgerSnapshot)
		}
		userRecord := l.users[record.userCode]
		if userRecord != record {
			return fmt.Errorf("%w: user index does not point to the same row", ErrLedgerSnapshot)
		}
		if _, ok := l.clients[record.clientID]; !ok {
			return fmt.Errorf("%w: row references unknown client", ErrLedgerSnapshot)
		}
		if !validStatus(record.status) {
			return fmt.Errorf("%w: unknown status", ErrLedgerSnapshot)
		}
		if record.heapIndex < 0 || record.heapIndex >= len(l.expiry) || l.expiry[record.heapIndex] != record {
			return fmt.Errorf("%w: expiry heap reference mismatch", ErrLedgerSnapshot)
		}
		switch record.status {
		case StatusPending:
			pendingCount++
		case StatusApproved:
			approvedCount++
		case StatusExchanged:
			exchangedCount++
		}
	}

	for userCode, record := range l.users {
		if record == nil || record.userCode != userCode {
			return fmt.Errorf("%w: malformed user index key", ErrLedgerSnapshot)
		}
	}
	for index, record := range l.expiry {
		if record == nil || l.codes[record.deviceCode] != record || record.heapIndex != index {
			return fmt.Errorf("%w: expiry heap is stale", ErrLedgerSnapshot)
		}
	}

	for clientID, client := range l.clients {
		if client == nil || client.id != clientID {
			return fmt.Errorf("%w: malformed client index", ErrLedgerSnapshot)
		}
		walked := 0
		for record := client.head; record != nil; record = record.next {
			walked++
			if record.status != StatusPending || record.clientID != clientID {
				return fmt.Errorf("%w: client queue contains a non-pending row", ErrLedgerSnapshot)
			}
			if record.prev == nil {
				if client.head != record {
					return fmt.Errorf("%w: queue head link mismatch", ErrLedgerSnapshot)
				}
			} else if record.prev.next != record {
				return fmt.Errorf("%w: queue previous link mismatch", ErrLedgerSnapshot)
			}
			if record.next == nil {
				if client.tail != record {
					return fmt.Errorf("%w: queue tail link mismatch", ErrLedgerSnapshot)
				}
			} else if record.next.prev != record {
				return fmt.Errorf("%w: queue next link mismatch", ErrLedgerSnapshot)
			}
			if _, duplicate := pendingSeen[record.deviceCode]; duplicate {
				return fmt.Errorf("%w: pending row appears in multiple queues", ErrLedgerSnapshot)
			}
			pendingSeen[record.deviceCode] = struct{}{}
		}
		if walked != client.pending {
			return fmt.Errorf("%w: client pending count mismatch", ErrLedgerSnapshot)
		}
		if client.pending == 0 && (client.head != nil || client.tail != nil) {
			return fmt.Errorf("%w: empty queue has links", ErrLedgerSnapshot)
		}
	}

	if pendingCount != l.pendingTotal || len(pendingSeen) != l.pendingTotal {
		return fmt.Errorf("%w: global pending index mismatch", ErrLedgerSnapshot)
	}
	if approvedCount != l.approvedTotal {
		return fmt.Errorf("%w: approved count mismatch", ErrLedgerSnapshot)
	}
	if exchangedCount != l.exchangedTotal {
		return fmt.Errorf("%w: exchanged count mismatch", ErrLedgerSnapshot)
	}
	return nil
}

// snapshotWriter is a small bounds-checked binary encoder.
type snapshotWriter struct {
	buffer bytes.Buffer
}

func (w *snapshotWriter) uvarint(value uint64) {
	var encoded [binary.MaxVarintLen64]byte
	size := binary.PutUvarint(encoded[:], value)
	w.buffer.Write(encoded[:size])
}

func (w *snapshotWriter) int64Value(value int64) {
	w.uvarint(uint64(value))
}

func (w *snapshotWriter) intValue(value int) {
	w.uvarint(uint64(value))
}

func (w *snapshotWriter) stringValue(value string) {
	w.uvarint(uint64(len(value)))
	w.buffer.WriteString(value)
}

// snapshotReader is the matching decoder. Malformed input always maps to
// ErrLedgerSnapshot through decodeSnapshot.
type snapshotReader struct {
	data []byte
	pos  int
	err  error
}

func (r *snapshotReader) corrupt(format string, args ...any) {
	if r.err == nil {
		r.err = fmt.Errorf("%w: %s", ErrLedgerSnapshot, fmt.Sprintf(format, args...))
	}
}

func (r *snapshotReader) uvarint() uint64 {
	if r.err != nil {
		return 0
	}
	value, size := binary.Uvarint(r.data[r.pos:])
	if size <= 0 {
		r.corrupt("truncated or invalid varint")
		return 0
	}
	r.pos += size
	return value
}

func (r *snapshotReader) int64Value() int64 {
	return int64(r.uvarint())
}

func (r *snapshotReader) intValue() int {
	value := r.uvarint()
	if uint64(int(value)) != value {
		r.corrupt("integer out of range")
		return 0
	}
	return int(value)
}

func (r *snapshotReader) stringValue() string {
	length := r.uvarint()
	if r.err != nil {
		return ""
	}
	if length > uint64(len(r.data)-r.pos) {
		r.corrupt("string exceeds snapshot")
		return ""
	}
	value := string(r.data[r.pos : r.pos+int(length)])
	r.pos += int(length)
	return value
}

type snapshotClient struct {
	id      string
	pending []string
}

type snapshotData struct {
	cfg        Config
	generation uint64
	lastExpiry int64
	sequence   int
	tokens     int
	material   []uint64
	report     ExpireReport
	fold       CompactionReport
	stats      Stats
	clients    []snapshotClient
	records    []*codeRecord
}

// Snapshot exports the ledger as an opaque, checksummed binary payload.
func (l *Ledger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	var writer snapshotWriter
	writer.stringValue(snapshotMagic)
	writer.uvarint(snapshotVersion)
	writeConfig(&writer, l.cfg)
	writer.uvarint(l.generation)
	writer.int64Value(l.lastExpiry)
	writer.intValue(l.sequence)
	writer.intValue(l.tokens)

	writer.uvarint(uint64(len(l.material)))
	for _, value := range l.material {
		writer.uvarint(value)
	}

	writeExpireReport(&writer, l.lastReport)
	writeCompactionReport(&writer, l.lastFold)
	writeStats(&writer, l.stats)

	clientIDs := make([]string, 0, len(l.clients))
	for clientID := range l.clients {
		clientIDs = append(clientIDs, clientID)
	}
	sort.Strings(clientIDs)
	writer.uvarint(uint64(len(clientIDs)))
	for _, clientID := range clientIDs {
		client := l.clients[clientID]
		writer.stringValue(clientID)
		writer.intValue(client.pending)
		for record := client.head; record != nil; record = record.next {
			writer.stringValue(record.deviceCode)
		}
	}

	deviceCodes := make([]string, 0, len(l.codes))
	for deviceCode := range l.codes {
		deviceCodes = append(deviceCodes, deviceCode)
	}
	sort.Strings(deviceCodes)
	writer.uvarint(uint64(len(deviceCodes)))
	for _, deviceCode := range deviceCodes {
		writeRecord(&writer, l.codes[deviceCode])
	}

	payload := writer.buffer.Bytes()
	snapshot := make([]byte, 0, len(payload)+crc32.Size)
	snapshot = append(snapshot, payload...)
	var checksum [crc32.Size]byte
	binary.BigEndian.PutUint32(checksum[:], crc32.ChecksumIEEE(payload))
	snapshot = append(snapshot, checksum[:]...)
	return snapshot, nil
}

func writeConfig(writer *snapshotWriter, cfg Config) {
	writer.intValue(cfg.MaxCodes)
	writer.intValue(cfg.MaxClients)
	writer.intValue(cfg.MaxScan)
	writer.int64Value(cfg.CodeTTL)
	writer.int64Value(cfg.PollInterval)
	writer.intValue(cfg.MaxPending)
}

func writeExpireReport(writer *snapshotWriter, report ExpireReport) {
	writer.int64Value(report.Now)
	writer.intValue(report.Expired)
	writer.intValue(report.Removed)
	writer.intValue(report.Remaining)
	writer.uvarint(report.Revision)
}

func writeCompactionReport(writer *snapshotWriter, report CompactionReport) {
	writer.uvarint(report.Revision)
	writer.intValue(report.Before)
	writer.intValue(report.After)
	writer.intValue(report.Dropped)
}

func writeStats(writer *snapshotWriter, stats Stats) {
	writer.int64Value(stats.Issued)
	writer.int64Value(stats.Polled)
	writer.int64Value(stats.SlowDowns)
	writer.int64Value(stats.Approved)
	writer.int64Value(stats.Denied)
	writer.int64Value(stats.Exchanged)
	writer.int64Value(stats.Expired)
	writer.int64Value(stats.Revoked)
	writer.int64Value(stats.Rejected)
	writer.intValue(stats.Codes)
	writer.intValue(stats.Scanned)
	writer.int64Value(stats.Compactions)
	writer.int64Value(stats.Restores)
}

func writeRecord(writer *snapshotWriter, record *codeRecord) {
	writer.stringValue(record.deviceCode)
	writer.stringValue(record.userCode)
	writer.stringValue(record.clientID)
	writer.stringValue(record.scope)
	writer.stringValue(record.status)
	writer.stringValue(record.subject)
	writer.int64Value(record.issuedAt)
	writer.int64Value(record.expiresAt)
	writer.int64Value(record.interval)
	writer.int64Value(record.lastPoll)
	writer.intValue(record.attempts)
	writer.intValue(record.seq)
	writer.uvarint(record.revision)
}

func decodeSnapshot(data []byte) (*snapshotData, error) {
	if len(data) < crc32.Size {
		return nil, fmt.Errorf("%w: truncated payload", ErrLedgerSnapshot)
	}
	payload := data[:len(data)-crc32.Size]
	expectedChecksum := binary.BigEndian.Uint32(data[len(data)-crc32.Size:])
	if crc32.ChecksumIEEE(payload) != expectedChecksum {
		return nil, fmt.Errorf("%w: checksum mismatch", ErrLedgerSnapshot)
	}

	reader := &snapshotReader{data: payload}
	magic := reader.stringValue()
	if reader.err != nil {
		return nil, reader.err
	}
	if magic != snapshotMagic {
		return nil, fmt.Errorf("%w: bad magic", ErrLedgerSnapshot)
	}
	version := reader.uvarint()
	if reader.err != nil {
		return nil, reader.err
	}
	if version != snapshotVersion {
		return nil, fmt.Errorf("%w: unsupported version", ErrLedgerSnapshot)
	}

	cfg := Config{
		MaxCodes:     reader.intValue(),
		MaxClients:   reader.intValue(),
		MaxScan:      reader.intValue(),
		CodeTTL:      reader.int64Value(),
		PollInterval: reader.int64Value(),
		MaxPending:   reader.intValue(),
	}
	generation := reader.uvarint()
	lastExpiry := reader.int64Value()
	sequence := reader.intValue()
	tokens := reader.intValue()

	materialCount := reader.uvarint()
	material := make([]uint64, 0, materialCount)
	for index := uint64(0); index < materialCount; index++ {
		material = append(material, reader.uvarint())
	}

	report := ExpireReport{
		Now:       reader.int64Value(),
		Expired:   reader.intValue(),
		Removed:   reader.intValue(),
		Remaining: reader.intValue(),
		Revision:  reader.uvarint(),
	}
	fold := CompactionReport{
		Revision: reader.uvarint(),
		Before:   reader.intValue(),
		After:    reader.intValue(),
		Dropped:  reader.intValue(),
	}
	stats := Stats{
		Issued:      reader.int64Value(),
		Polled:      reader.int64Value(),
		SlowDowns:   reader.int64Value(),
		Approved:    reader.int64Value(),
		Denied:      reader.int64Value(),
		Exchanged:   reader.int64Value(),
		Expired:     reader.int64Value(),
		Revoked:     reader.int64Value(),
		Rejected:    reader.int64Value(),
		Codes:       reader.intValue(),
		Scanned:     reader.intValue(),
		Compactions: reader.int64Value(),
		Restores:    reader.int64Value(),
	}

	clientCount := reader.uvarint()
	clients := make([]snapshotClient, 0, clientCount)
	for index := uint64(0); index < clientCount; index++ {
		clientID := reader.stringValue()
		pendingCount := reader.intValue()
		pending := make([]string, 0, pendingCount)
		for pendingIndex := 0; pendingIndex < pendingCount; pendingIndex++ {
			pending = append(pending, reader.stringValue())
		}
		clients = append(clients, snapshotClient{id: clientID, pending: pending})
	}

	recordCount := reader.uvarint()
	records := make([]*codeRecord, 0, recordCount)
	for index := uint64(0); index < recordCount; index++ {
		record := &codeRecord{heapIndex: -1}
		record.deviceCode = reader.stringValue()
		record.userCode = reader.stringValue()
		record.clientID = reader.stringValue()
		record.scope = reader.stringValue()
		record.status = reader.stringValue()
		record.subject = reader.stringValue()
		record.issuedAt = reader.int64Value()
		record.expiresAt = reader.int64Value()
		record.interval = reader.int64Value()
		record.lastPoll = reader.int64Value()
		record.attempts = reader.intValue()
		record.seq = reader.intValue()
		record.revision = reader.uvarint()
		records = append(records, record)
	}

	if reader.err != nil {
		return nil, reader.err
	}
	if reader.pos != len(reader.data) {
		return nil, fmt.Errorf("%w: trailing snapshot bytes", ErrLedgerSnapshot)
	}
	if sequence < 0 || tokens < 0 || materialCount > uint64(len(payload)) {
		return nil, fmt.Errorf("%w: invalid snapshot bounds", ErrLedgerSnapshot)
	}
	if stats.Issued < 0 || stats.Polled < 0 || stats.SlowDowns < 0 || stats.Approved < 0 ||
		stats.Denied < 0 || stats.Exchanged < 0 || stats.Expired < 0 || stats.Revoked < 0 ||
		stats.Rejected < 0 || stats.Codes < 0 || stats.Scanned < 0 ||
		stats.Compactions < 0 || stats.Restores < 0 {
		return nil, fmt.Errorf("%w: invalid snapshot counters", ErrLedgerSnapshot)
	}
	if int64(sequence) != stats.Issued || int64(tokens) != stats.Exchanged {
		return nil, fmt.Errorf("%w: snapshot sequence counters disagree", ErrLedgerSnapshot)
	}

	return &snapshotData{
		cfg:        cfg,
		generation: generation,
		lastExpiry: lastExpiry,
		sequence:   sequence,
		tokens:     tokens,
		material:   material,
		report:     report,
		fold:       fold,
		stats:      stats,
		clients:    clients,
		records:    records,
	}, nil
}

// Restore replaces the whole ledger with one exported earlier. Decoding and
// index reconstruction complete before the receiver is mutated, so a rejected
// payload leaves the live ledger untouched. The receiver's own Config stays
// authoritative for later admission bounds.
func (l *Ledger) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	codes := make(map[string]*codeRecord, len(snapshot.records))
	users := make(map[string]*codeRecord, len(snapshot.records))
	expiry := make(expiryHeap, 0, len(snapshot.records))
	for _, record := range snapshot.records {
		if record == nil || record.deviceCode == "" || record.userCode == "" ||
			record.clientID == "" || record.scope == "" || !validStatus(record.status) {
			return fmt.Errorf("%w: invalid record", ErrLedgerSnapshot)
		}
		if _, exists := codes[record.deviceCode]; exists {
			return fmt.Errorf("%w: duplicate device code", ErrLedgerSnapshot)
		}
		if _, exists := users[record.userCode]; exists {
			return fmt.Errorf("%w: duplicate user code", ErrLedgerSnapshot)
		}
		record.prev = nil
		record.next = nil
		record.heapIndex = -1
		codes[record.deviceCode] = record
		users[record.userCode] = record
		heap.Push(&expiry, record)
	}

	clients := make(map[string]*clientRecord, len(snapshot.clients))
	for _, clientSnapshot := range snapshot.clients {
		if clientSnapshot.id == "" {
			return fmt.Errorf("%w: empty client id", ErrLedgerSnapshot)
		}
		if _, exists := clients[clientSnapshot.id]; exists {
			return fmt.Errorf("%w: duplicate client", ErrLedgerSnapshot)
		}
		clients[clientSnapshot.id] = &clientRecord{id: clientSnapshot.id}
	}

	pendingSeen := make(map[string]struct{}, len(snapshot.records))
	pendingTotal := 0
	approvedTotal := 0
	exchangedTotal := 0
	for _, clientSnapshot := range snapshot.clients {
		client := clients[clientSnapshot.id]
		for _, deviceCode := range clientSnapshot.pending {
			record := codes[deviceCode]
			if record == nil || record.clientID != clientSnapshot.id || record.status != StatusPending {
				return fmt.Errorf("%w: invalid pending queue entry", ErrLedgerSnapshot)
			}
			if _, duplicate := pendingSeen[deviceCode]; duplicate {
				return fmt.Errorf("%w: duplicate pending queue entry", ErrLedgerSnapshot)
			}
			pendingSeen[deviceCode] = struct{}{}
			client.appendLocked(record)
			pendingTotal++
		}
	}

	for _, record := range codes {
		if _, ok := clients[record.clientID]; !ok {
			return fmt.Errorf("%w: record references missing client", ErrLedgerSnapshot)
		}
		switch record.status {
		case StatusPending:
			if _, ok := pendingSeen[record.deviceCode]; !ok {
				return fmt.Errorf("%w: pending record missing from client queue", ErrLedgerSnapshot)
			}
		case StatusApproved:
			approvedTotal++
		case StatusExchanged:
			exchangedTotal++
		}
	}
	for clientID, client := range clients {
		walked := 0
		for record := client.head; record != nil; record = record.next {
			walked++
			if record.status != StatusPending || record.clientID != clientID {
				return fmt.Errorf("%w: invalid restored queue row", ErrLedgerSnapshot)
			}
		}
		if walked != client.pending {
			return fmt.Errorf("%w: restored queue count mismatch", ErrLedgerSnapshot)
		}
	}
	if snapshot.stats.Codes != len(codes) {
		return fmt.Errorf("%w: snapshot code count mismatch", ErrLedgerSnapshot)
	}

	l.generation = snapshot.generation
	l.lastExpiry = snapshot.lastExpiry
	l.sequence = snapshot.sequence
	l.tokens = snapshot.tokens
	l.clients = clients
	l.codes = codes
	l.users = users
	l.expiry = expiry
	l.material = append([]uint64(nil), snapshot.material...)
	l.pendingTotal = pendingTotal
	l.approvedTotal = approvedTotal
	l.exchangedTotal = exchangedTotal
	l.lastReport = snapshot.report
	l.lastFold = snapshot.fold
	l.stats = snapshot.stats
	l.stats.Codes = len(codes)
	l.stats.Restores++
	return nil
}

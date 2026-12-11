package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors reported by the share refresh ledger.
var (
	ErrConfig          = errors.New("invalid share refresh config")
	ErrArgument        = errors.New("invalid share refresh argument")
	ErrShareSetExists  = errors.New("share set already created")
	ErrNoShareSet      = errors.New("no share set created")
	ErrUnknownHolder   = errors.New("unknown shareholder")
	ErrDuplicateHolder = errors.New("shareholder already enrolled")
	ErrHolderLimit     = errors.New("shareholder table full")
	ErrEpochOrder      = errors.New("share epoch must move forward")
	ErrStaleEpoch      = errors.New("share belongs to another epoch")
	ErrUnknownShare    = errors.New("unknown share")
	ErrDuplicateShare  = errors.New("share already used")
	ErrThreshold       = errors.New("not enough shares for the threshold")
	ErrCommitment      = errors.New("share does not match the commitment")
	ErrShareLimit      = errors.New("share slot table full")
	ErrUnknownTicket   = errors.New("unknown refresh ticket")
	ErrStaleTicket     = errors.New("refresh ticket is stale")
	ErrSealedEpoch     = errors.New("share set is sealed")
	ErrSnapshot        = errors.New("malformed share refresh snapshot")
	ErrInvariant       = errors.New("share refresh invariant violated")
)

// Config bounds one share refresh ledger. Every bound must be positive. The
// holder cap and the share caps gate new registrations only; existing holders,
// share sets and seals are never rejected for exceeding them.
type Config struct {
	MaxHolders      int // shareholders one set may hold
	MaxSharesPerSet int // shares one epoch may hold
	MaxTotalShares  int // share slots the ledger may hold across epochs
	MaxThreshold    int // threshold one set may declare
	MaxScan         int // entries one operation may inspect
}

// ShareView reports one share of one epoch.
type ShareView struct {
	Holder     string
	Index      int
	Epoch      uint64
	Commitment string
}

// ShareRef names one share for combination or verification.
type ShareRef struct {
	Holder string
	Index  int
	Epoch  uint64
}

// ShareSetView reports one epoch's share set and its commitment.
type ShareSetView struct {
	Epoch      uint64
	Threshold  int
	Shares     int
	Commitment string
	Sealed     bool
}

// CombineReport is the outcome of one accepted combination.
type CombineReport struct {
	Secret   string
	Epoch    uint64
	Used     int
	Scanned  int
	Revision uint64
}

// VerifyReport reports whether a share set matches its commitment.
type VerifyReport struct {
	Epoch      uint64
	Valid      bool
	Used       int
	Commitment string
	Scanned    int
}

// RefreshTicket reports one prepared refresh.
type RefreshTicket struct {
	ID       string
	Epoch    uint64
	Previous uint64
	Revision uint64
}

// RefreshReport describes one accepted refresh.
type RefreshReport struct {
	Epoch      uint64
	Previous   uint64
	Shares     int
	Commitment string
	Scanned    int
	Revision   uint64
}

// RevokeReport describes one accepted revocation.
type RevokeReport struct {
	Holder     string
	Epoch      uint64
	Shares     int
	Commitment string
	Revision   uint64
}

// SealReport describes one seal pass over old share sets.
type SealReport struct {
	UpTo     uint64
	Dropped  int
	Sets     int
	Shares   int
	Slots    int
	Scanned  int
	Revision uint64
}

// AuditReport reports the reconciliation between the share table and the
// commitment member index.
type AuditReport struct {
	Epoch      uint64
	Shares     int
	Members    int
	Commitment string
	Mismatched int
	Scanned    int
	Revision   uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Epoch    uint64
	Holders  int
	Shares   int
	Sets     int
	Sealed   uint64
	Revision uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Sets       int64
	Refreshes  int64
	Combines   int64
	Verifies   int64
	Revokes    int64
	Seals      int64
	Rejected   int64
	Restores   int64
	Scanned    int
	SharesHeld int
	Revision   uint64
}

// shareRow keeps one share of one epoch. The holder, the epoch and the
// commitment label live on the containing set, so one row is only the index.
type shareRow struct {
	index int
}

// setRow keeps one epoch's shares, threshold and commitment member index.
type setRow struct {
	epoch      uint64
	threshold  int
	commitment string
	members    []string
	shares     map[string]shareRow
	sealed     bool
}

// hasMember reports whether the holder is on the set's commitment member
// index. The index is sorted, so the lookup is a binary search.
func (r *setRow) hasMember(holder string) bool {
	at := sort.SearchStrings(r.members, holder)
	return at < len(r.members) && r.members[at] == holder
}

// ticketRow keeps one prepared refresh.
type ticketRow struct {
	id       string
	epoch    uint64
	previous uint64
}

// ShareRefreshLedger arbitrates the share sets and the commitment member index.
// The share side keeps the holders, the indexes, the epochs and the commitment
// label of every set; the commitment side keeps the member index of every set and
// the seal watermark. Both sides share one holder cap, one share cap, one slot
// cap, one threshold cap, one epoch, one revision and one set of counters.
type ShareRefreshLedger struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	epoch       uint64
	epochs      []uint64
	secret      string
	threshold   int
	sealed      uint64
	slots       int
	nextTicket  uint64
	sets        map[uint64]*setRow
	tickets     map[string]*ticketRow
	lastCombine CombineReport
	lastRefresh RefreshReport
	stats       Stats
}

// NewShareRefreshLedger builds a usable, empty ledger with the given bounds.
func NewShareRefreshLedger(cfg Config) *ShareRefreshLedger {
	return &ShareRefreshLedger{
		cfg:     cfg,
		sets:    make(map[uint64]*setRow),
		tickets: make(map[string]*ticketRow),
	}
}

// Config returns the bounds the ledger was built with.
func (l *ShareRefreshLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. The holder and share caps gate new registrations only, so a
// configuration may shrink below the holders, shares or slots already held;
// existing sets, commitments and seals are kept. A rejected configuration leaves
// the previous bounds untouched.
func (l *ShareRefreshLedger) Configure(cfg Config) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cfg.MaxHolders < 1 || cfg.MaxSharesPerSet < 1 || cfg.MaxTotalShares < 1 || cfg.MaxThreshold < 1 || cfg.MaxScan < 1 {
		return l.reject(ErrConfig)
	}
	l.cfg = cfg
	return nil
}

// Generation reports the current revision of the ledger.
func (l *ShareRefreshLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// Epoch reports the current share epoch.
func (l *ShareRefreshLedger) Epoch() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.epoch
}

// Threshold reports the threshold of the current share set.
func (l *ShareRefreshLedger) Threshold() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.threshold
}

// ShareSetCount reports how many share sets are retained.
func (l *ShareRefreshLedger) ShareSetCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.sets)
}

// ShareSets lists the retained share sets in ascending epoch order.
func (l *ShareRefreshLedger) ShareSets() []ShareSetView {
	l.mu.Lock()
	defer l.mu.Unlock()
	epochs := make([]uint64, 0, len(l.sets))
	for epoch := range l.sets {
		epochs = append(epochs, epoch)
	}
	sort.Slice(epochs, func(i, j int) bool { return epochs[i] < epochs[j] })
	views := make([]ShareSetView, 0, len(epochs))
	for _, epoch := range epochs {
		views = append(views, l.setView(l.sets[epoch]))
	}
	return views
}

// ShareSet reports one retained share set.
func (l *ShareRefreshLedger) ShareSet(epoch uint64) (ShareSetView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.sets[epoch]
	if !ok {
		return ShareSetView{}, false
	}
	return l.setView(row), true
}

// Share reports the current share of one holder.
func (l *ShareRefreshLedger) Share(holder string) (ShareView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.sets[l.epoch]
	if !ok {
		return ShareView{}, false
	}
	share, ok := row.shares[holder]
	if !ok {
		return ShareView{}, false
	}
	return shareView(row, holder, share), true
}

// ShareAt reports one holder's share in one epoch.
func (l *ShareRefreshLedger) ShareAt(holder string, epoch uint64) (ShareView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.sets[epoch]
	if !ok {
		return ShareView{}, false
	}
	share, ok := row.shares[holder]
	if !ok {
		return ShareView{}, false
	}
	return shareView(row, holder, share), true
}

// Shares lists the current epoch's shares in ascending holder order.
func (l *ShareRefreshLedger) Shares() []ShareView {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.sets[l.epoch]
	if !ok {
		return nil
	}
	holders := make([]string, 0, len(row.shares))
	for holder := range row.shares {
		holders = append(holders, holder)
	}
	sort.Strings(holders)
	views := make([]ShareView, 0, len(holders))
	for _, holder := range holders {
		views = append(views, shareView(row, holder, row.shares[holder]))
	}
	return views
}

// Commitment reports one epoch's published commitment.
func (l *ShareRefreshLedger) Commitment(epoch uint64) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.sets[epoch]
	if !ok {
		return "", false
	}
	return row.commitment, true
}

// CurrentCommitment reports the current epoch's published commitment.
func (l *ShareRefreshLedger) CurrentCommitment() (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.sets[l.epoch]
	if !ok {
		return "", false
	}
	return row.commitment, true
}

// Summary reports the shape of the ledger.
func (l *ShareRefreshLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := Summary{Epoch: l.epoch, Sets: len(l.sets), Sealed: l.sealed, Revision: l.revision}
	if row, ok := l.sets[l.epoch]; ok {
		summary.Holders = len(row.shares)
	}
	for _, row := range l.sets {
		summary.Shares += len(row.shares)
	}
	return summary
}

// Stats reports the counters of the ledger.
func (l *ShareRefreshLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.SharesHeld = 0
	for _, row := range l.sets {
		stats.SharesHeld += len(row.shares)
	}
	stats.Revision = l.revision
	return stats
}

// LastCombine reports the most recent accepted combination.
func (l *ShareRefreshLedger) LastCombine() CombineReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastCombine
}

// LastRefresh reports the most recent accepted refresh.
func (l *ShareRefreshLedger) LastRefresh() RefreshReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastRefresh
}

// CreateShares splits one secret into the first share set. The secret must be
// non-empty, the threshold must be at least two, must not exceed the threshold
// cap and must not exceed the holder count, and the holders must be non-empty,
// free of duplicates and inside the holder and share caps. The set starts at
// epoch one with a published commitment over all holders.
func (l *ShareRefreshLedger) CreateShares(secret string, threshold int, holders []string) (ShareSetView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if secret == "" {
		return ShareSetView{}, l.reject(ErrArgument)
	}
	if threshold < 2 {
		return ShareSetView{}, l.reject(ErrArgument)
	}
	if threshold > l.cfg.MaxThreshold {
		return ShareSetView{}, l.reject(ErrThreshold)
	}
	seen := make(map[string]struct{}, len(holders))
	for _, holder := range holders {
		if holder == "" {
			return ShareSetView{}, l.reject(ErrArgument)
		}
		if _, dup := seen[holder]; dup {
			return ShareSetView{}, l.reject(ErrDuplicateHolder)
		}
		seen[holder] = struct{}{}
	}
	if len(holders) > l.cfg.MaxHolders {
		return ShareSetView{}, l.reject(ErrHolderLimit)
	}
	if len(holders) > l.cfg.MaxSharesPerSet || len(holders) > l.cfg.MaxTotalShares {
		return ShareSetView{}, l.reject(ErrShareLimit)
	}
	if threshold > len(holders) {
		return ShareSetView{}, l.reject(ErrThreshold)
	}
	if l.epoch != 0 {
		return ShareSetView{}, l.reject(ErrShareSetExists)
	}
	sorted := make([]string, len(holders))
	copy(sorted, holders)
	sort.Strings(sorted)
	label := commitmentLabel(1, sorted)
	row := &setRow{
		epoch:      1,
		threshold:  threshold,
		commitment: label,
		members:    sorted,
		shares:     make(map[string]shareRow, len(sorted)),
	}
	for i, holder := range sorted {
		row.shares[holder] = shareRow{index: i + 1}
	}
	l.sets[1] = row
	l.epochs = []uint64{1}
	l.epoch = 1
	l.secret = secret
	l.threshold = threshold
	l.slots = len(sorted)
	l.revision++
	l.stats.Sets++
	l.stats.Scanned = len(sorted)
	return l.setView(row), nil
}

// BeginRefresh prepares one refresh to a later epoch and binds the current epoch
// as the previous epoch.
func (l *ShareRefreshLedger) BeginRefresh(epoch uint64) (RefreshTicket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.epoch == 0 {
		return RefreshTicket{}, l.reject(ErrNoShareSet)
	}
	if epoch == 0 {
		return RefreshTicket{}, l.reject(ErrArgument)
	}
	if epoch <= l.epoch {
		return RefreshTicket{}, l.reject(ErrEpochOrder)
	}
	l.revision++
	l.nextTicket++
	ticket := &ticketRow{
		id:       fmt.Sprintf("ticket-%d", l.nextTicket),
		epoch:    epoch,
		previous: l.epoch,
	}
	l.tickets[ticket.id] = ticket
	return RefreshTicket{ID: ticket.id, Epoch: ticket.epoch, Previous: ticket.previous, Revision: l.revision}, nil
}

// CommitRefresh publishes one prepared refresh. The ticket must still be pending
// and the current epoch must still equal the previous epoch bound at
// preparation; the new set needs one slot per current holder.
func (l *ShareRefreshLedger) CommitRefresh(ticketID string) (RefreshReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ticket, ok := l.tickets[ticketID]
	if !ok {
		return RefreshReport{}, l.reject(ErrUnknownTicket)
	}
	if ticket.previous != l.epoch {
		delete(l.tickets, ticketID)
		return RefreshReport{}, l.reject(ErrStaleTicket)
	}
	current := l.sets[l.epoch]
	if l.slots+len(current.shares) > l.cfg.MaxTotalShares {
		return RefreshReport{}, l.reject(ErrShareLimit)
	}
	delete(l.tickets, ticketID)
	return l.commitRefresh(ticket.epoch), nil
}

// RefreshShares prepares and commits one refresh in a single step.
func (l *ShareRefreshLedger) RefreshShares(epoch uint64) (RefreshReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.epoch == 0 {
		return RefreshReport{}, l.reject(ErrNoShareSet)
	}
	if epoch == 0 {
		return RefreshReport{}, l.reject(ErrArgument)
	}
	if epoch <= l.epoch {
		return RefreshReport{}, l.reject(ErrEpochOrder)
	}
	current := l.sets[l.epoch]
	if l.slots+len(current.shares) > l.cfg.MaxTotalShares {
		return RefreshReport{}, l.reject(ErrShareLimit)
	}
	l.revision++
	return l.commitRefresh(epoch), nil
}

// commitRefresh publishes the next epoch's share set over the current holders.
// The caller holds the lock and has already validated the target epoch and the
// slot capacity.
func (l *ShareRefreshLedger) commitRefresh(epoch uint64) RefreshReport {
	current := l.sets[l.epoch]
	previous := l.epoch
	holders := make([]string, len(current.members))
	copy(holders, current.members)
	label := commitmentLabel(epoch, holders)
	row := &setRow{
		epoch:      epoch,
		threshold:  current.threshold,
		commitment: label,
		members:    holders,
		shares:     make(map[string]shareRow, len(holders)),
	}
	for _, holder := range holders {
		row.shares[holder] = shareRow{index: current.shares[holder].index}
	}
	l.sets[epoch] = row
	l.epochs = append(l.epochs, epoch)
	l.slots += len(holders)
	l.epoch = epoch
	l.revision++
	l.stats.Refreshes++
	l.stats.Scanned = len(holders)
	report := RefreshReport{Epoch: epoch, Previous: previous, Shares: len(holders), Scanned: len(holders), Revision: l.revision}
	l.lastRefresh = report
	l.lastRefresh.Scanned = 0
	return report
}

// Combine reconstructs the secret from a set of shares. The shares must belong to
// the current epoch, must be distinct and must carry the current commitment, and
// the count must reach the current threshold. The revoked holders and the
// commitment member index decide which shares still count.
func (l *ShareRefreshLedger) Combine(shares []ShareRef) (CombineReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.epoch == 0 {
		return CombineReport{}, l.reject(ErrNoShareSet)
	}
	current := l.sets[l.epoch]
	seen := make(map[string]struct{}, len(shares))
	scanned := 0
	for _, ref := range shares {
		if ref.Holder == "" {
			return CombineReport{}, l.reject(ErrArgument)
		}
		if _, dup := seen[ref.Holder]; dup {
			return CombineReport{}, l.reject(ErrDuplicateShare)
		}
		seen[ref.Holder] = struct{}{}
		share, ok := current.shares[ref.Holder]
		if !ok {
			return CombineReport{}, l.reject(ErrUnknownHolder)
		}
		if ref.Epoch != l.epoch {
			return CombineReport{}, l.reject(ErrStaleEpoch)
		}
		scanned++
		if share.index != ref.Index {
			return CombineReport{}, l.reject(ErrCommitment)
		}
		if !current.hasMember(ref.Holder) {
			return CombineReport{}, l.reject(ErrCommitment)
		}
	}
	if len(shares) < current.threshold {
		return CombineReport{}, l.reject(ErrThreshold)
	}
	l.revision++
	l.stats.Combines++
	l.stats.Scanned = scanned
	report := CombineReport{Secret: l.secret, Epoch: l.epoch, Used: len(shares), Scanned: scanned, Revision: l.revision}
	l.lastCombine = report
	l.lastCombine.Scanned = 0
	return report, nil
}

// VerifyCommitment checks that a set of shares still matches the current
// commitment without combining them.
func (l *ShareRefreshLedger) VerifyCommitment(shares []ShareRef) (VerifyReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.epoch == 0 {
		return VerifyReport{}, l.reject(ErrNoShareSet)
	}
	current := l.sets[l.epoch]
	report := VerifyReport{Epoch: l.epoch, Commitment: current.commitment, Valid: true}
	seen := make(map[string]struct{}, len(shares))
	for _, ref := range shares {
		if ref.Holder == "" {
			return VerifyReport{}, l.reject(ErrArgument)
		}
		if _, dup := seen[ref.Holder]; dup {
			return VerifyReport{}, l.reject(ErrDuplicateShare)
		}
		seen[ref.Holder] = struct{}{}
		share, ok := current.shares[ref.Holder]
		if !ok {
			return VerifyReport{}, l.reject(ErrUnknownHolder)
		}
		if ref.Epoch != l.epoch {
			return VerifyReport{}, l.reject(ErrStaleEpoch)
		}
		report.Scanned++
		report.Used++
		if share.index != ref.Index {
			report.Valid = false
		}
		if !current.hasMember(ref.Holder) {
			report.Valid = false
		}
	}
	if report.Used < current.threshold {
		report.Valid = false
	}
	l.stats.Verifies++
	l.stats.Scanned = report.Scanned
	return report, nil
}

// RevokeHolder removes one holder from the current share set and republishes the
// commitment. The holder must be enrolled in the current set.
func (l *ShareRefreshLedger) RevokeHolder(holder string) (RevokeReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.epoch == 0 {
		return RevokeReport{}, l.reject(ErrNoShareSet)
	}
	if holder == "" {
		return RevokeReport{}, l.reject(ErrArgument)
	}
	current := l.sets[l.epoch]
	if _, ok := current.shares[holder]; !ok {
		return RevokeReport{}, l.reject(ErrUnknownHolder)
	}
	delete(current.shares, holder)
	l.slots--
	at := sort.SearchStrings(current.members, holder)
	if at < len(current.members) && current.members[at] == holder {
		current.members = append(current.members[:at], current.members[at+1:]...)
	}
	current.commitment = commitmentLabel(current.epoch, current.members)
	l.revision++
	l.stats.Revokes++
	return RevokeReport{Holder: holder, Epoch: current.epoch, Shares: len(current.shares), Commitment: current.commitment, Revision: l.revision}, nil
}

// SealEpochs drops the share sets up to and including the given epoch and
// releases their share slots. The epoch must be behind the current epoch and the
// watermark must move forward; a pass that seals nothing leaves the revision
// untouched.
func (l *ShareRefreshLedger) SealEpochs(upTo uint64) (SealReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.epoch == 0 {
		return SealReport{}, l.reject(ErrNoShareSet)
	}
	if upTo == 0 {
		return SealReport{}, l.reject(ErrArgument)
	}
	if upTo >= l.epoch {
		return SealReport{}, l.reject(ErrSealedEpoch)
	}
	report := SealReport{UpTo: upTo, Scanned: 1, Revision: l.revision}
	if upTo > l.sealed {
		cut := sort.Search(len(l.epochs), func(i int) bool { return l.epochs[i] > upTo })
		droppedShares := 0
		for _, epoch := range l.epochs[:cut] {
			droppedShares += len(l.sets[epoch].shares)
			delete(l.sets, epoch)
		}
		l.epochs = append([]uint64(nil), l.epochs[cut:]...)
		report.Dropped = cut
		report.Scanned = cut + 1
		if cut > 0 {
			l.sealed = upTo
			l.slots -= droppedShares
			l.revision++
			l.stats.Seals++
			l.stats.Scanned = report.Scanned
			report.Revision = l.revision
		}
	}
	report.Sets = len(l.sets)
	report.Shares = l.slots
	return report, nil
}

// AuditShares reconciles the current share table with the commitment member
// index. The pass is read-only and never changes the revision.
func (l *ShareRefreshLedger) AuditShares() (AuditReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.epoch == 0 {
		return AuditReport{}, l.reject(ErrNoShareSet)
	}
	current := l.sets[l.epoch]
	mismatched := 0
	for holder := range current.shares {
		if !current.hasMember(holder) {
			mismatched++
		}
	}
	for _, holder := range current.members {
		if _, ok := current.shares[holder]; !ok {
			mismatched++
		}
	}
	return AuditReport{
		Epoch:      l.epoch,
		Shares:     len(current.shares),
		Members:    len(current.members),
		Commitment: current.commitment,
		Mismatched: mismatched,
		Scanned:    len(current.shares) + len(current.members),
		Revision:   l.revision,
	}, nil
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *ShareRefreshLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	payload := snapshotPayload{
		Magic:       snapshotMagic,
		Config:      l.cfg,
		Revision:    l.revision,
		Epoch:       l.epoch,
		Secret:      l.secret,
		Threshold:   l.threshold,
		Sealed:      l.sealed,
		NextTicket:  l.nextTicket,
		Stats:       l.stats,
		LastCombine: l.lastCombine,
		LastRefresh: l.lastRefresh,
	}
	for _, epoch := range l.epochs {
		row := l.sets[epoch]
		set := snapshotSet{Epoch: row.epoch, Threshold: row.threshold, Commitment: row.commitment}
		holders := make([]string, 0, len(row.shares))
		for holder := range row.shares {
			holders = append(holders, holder)
		}
		sort.Strings(holders)
		for _, holder := range holders {
			set.Shares = append(set.Shares, snapshotShare{Holder: holder, Index: row.shares[holder].index})
		}
		payload.Sets = append(payload.Sets, set)
	}
	for _, ticket := range l.tickets {
		payload.Tickets = append(payload.Tickets, snapshotTicket{ID: ticket.id, Epoch: ticket.epoch, Previous: ticket.previous})
	}
	sort.Slice(payload.Tickets, func(i, j int) bool { return payload.Tickets[i].ID < payload.Tickets[j].ID })
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole ledger with one exported earlier. Bounds, the
// revision, the epoch and seal watermarks, every retained share set with its
// threshold, shares and commitment member index, and the counters are restored
// together. The holder and share caps gate new registrations only, so a payload
// is never rejected because its sets exceed its own caps. A malformed payload is
// rejected atomically.
func (l *ShareRefreshLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return l.reject(ErrSnapshot)
	}
	if payload.Magic != snapshotMagic || !validConfig(payload.Config) {
		return l.reject(ErrSnapshot)
	}
	sets := make(map[uint64]*setRow, len(payload.Sets))
	epochs := make([]uint64, 0, len(payload.Sets))
	slots := 0
	for _, set := range payload.Sets {
		if set.Epoch == 0 || set.Threshold < 2 || set.Commitment == "" {
			return l.reject(ErrSnapshot)
		}
		if _, dup := sets[set.Epoch]; dup {
			return l.reject(ErrSnapshot)
		}
		row := &setRow{
			epoch:      set.Epoch,
			threshold:  set.Threshold,
			commitment: set.Commitment,
			members:    make([]string, 0, len(set.Shares)),
			shares:     make(map[string]shareRow, len(set.Shares)),
		}
		for _, share := range set.Shares {
			if share.Holder == "" || share.Index < 1 {
				return l.reject(ErrSnapshot)
			}
			if _, dup := row.shares[share.Holder]; dup {
				return l.reject(ErrSnapshot)
			}
			row.shares[share.Holder] = shareRow{index: share.Index}
			row.members = append(row.members, share.Holder)
		}
		sort.Strings(row.members)
		sets[set.Epoch] = row
		epochs = append(epochs, set.Epoch)
		slots += len(row.shares)
	}
	sort.Slice(epochs, func(i, j int) bool { return epochs[i] < epochs[j] })
	if payload.Epoch == 0 {
		if len(sets) != 0 || payload.Secret != "" || payload.Threshold != 0 || payload.Sealed != 0 {
			return l.reject(ErrSnapshot)
		}
	} else {
		current, ok := sets[payload.Epoch]
		if !ok || current.threshold != payload.Threshold || payload.Sealed >= payload.Epoch {
			return l.reject(ErrSnapshot)
		}
		for epoch := range sets {
			if epoch > payload.Epoch || epoch <= payload.Sealed {
				return l.reject(ErrSnapshot)
			}
		}
	}
	tickets := make(map[string]*ticketRow, len(payload.Tickets))
	for _, ticket := range payload.Tickets {
		if ticket.ID == "" || ticket.Epoch <= ticket.Previous {
			return l.reject(ErrSnapshot)
		}
		if _, dup := tickets[ticket.ID]; dup {
			return l.reject(ErrSnapshot)
		}
		tickets[ticket.ID] = &ticketRow{id: ticket.ID, epoch: ticket.Epoch, previous: ticket.Previous}
	}
	l.cfg = payload.Config
	l.revision = payload.Revision
	l.epoch = payload.Epoch
	l.epochs = epochs
	l.secret = payload.Secret
	l.threshold = payload.Threshold
	l.sealed = payload.Sealed
	l.slots = slots
	l.nextTicket = payload.NextTicket
	l.sets = sets
	l.tickets = tickets
	l.lastCombine = payload.LastCombine
	l.lastRefresh = payload.LastRefresh
	l.stats = payload.Stats
	l.stats.Restores++
	return nil
}

// Validate checks the internal consistency of the ledger.
func (l *ShareRefreshLedger) Validate() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.epoch == 0 {
		if len(l.sets) != 0 || len(l.epochs) != 0 || l.secret != "" || l.threshold != 0 || l.slots != 0 || l.sealed != 0 {
			return ErrInvariant
		}
		return nil
	}
	if len(l.epochs) != len(l.sets) {
		return ErrInvariant
	}
	slots := 0
	for i, epoch := range l.epochs {
		row, ok := l.sets[epoch]
		if !ok || row.epoch != epoch {
			return ErrInvariant
		}
		if i > 0 && epoch <= l.epochs[i-1] {
			return ErrInvariant
		}
		if epoch > l.epoch || epoch <= l.sealed {
			return ErrInvariant
		}
		if row.commitment == "" || len(row.shares) != len(row.members) {
			return ErrInvariant
		}
		for j, holder := range row.members {
			if j > 0 && holder <= row.members[j-1] {
				return ErrInvariant
			}
			if _, ok := row.shares[holder]; !ok {
				return ErrInvariant
			}
		}
		for holder, share := range row.shares {
			if share.index < 1 {
				return ErrInvariant
			}
			if !row.hasMember(holder) {
				return ErrInvariant
			}
		}
		slots += len(row.shares)
	}
	if l.epochs[len(l.epochs)-1] != l.epoch {
		return ErrInvariant
	}
	current := l.sets[l.epoch]
	if current.threshold != l.threshold || slots != l.slots {
		return ErrInvariant
	}
	for _, ticket := range l.tickets {
		if ticket.epoch <= ticket.previous {
			return ErrInvariant
		}
	}
	return nil
}

func (l *ShareRefreshLedger) setView(row *setRow) ShareSetView {
	return ShareSetView{
		Epoch:      row.epoch,
		Threshold:  row.threshold,
		Shares:     len(row.shares),
		Commitment: row.commitment,
		Sealed:     row.sealed,
	}
}

func shareView(set *setRow, holder string, share shareRow) ShareView {
	return ShareView{
		Holder:     holder,
		Index:      share.index,
		Epoch:      set.epoch,
		Commitment: set.commitment,
	}
}

func commitmentLabel(epoch uint64, holders []string) string {
	sorted := make([]string, len(holders))
	copy(sorted, holders)
	sort.Strings(sorted)
	return fmt.Sprintf("cm-%d-%s", epoch, strings.Join(sorted, "+"))
}

// reject counts one rejected operation and returns the cause.
func (l *ShareRefreshLedger) reject(err error) error {
	l.stats.Rejected++
	return err
}

// validConfig reports whether every bound is positive.
func validConfig(cfg Config) bool {
	return cfg.MaxHolders > 0 && cfg.MaxSharesPerSet > 0 && cfg.MaxTotalShares > 0 && cfg.MaxThreshold > 0 && cfg.MaxScan > 0
}

// snapshotMagic marks the payload layout exported by Snapshot.
const snapshotMagic = "gsb/share-refresh-ledger@v1"

// snapshotShare keeps one share of one exported set.
type snapshotShare struct {
	Holder string `json:"holder"`
	Index  int    `json:"index"`
}

// snapshotSet keeps one exported share set; the commitment member index is
// rebuilt from the share table on restore.
type snapshotSet struct {
	Epoch      uint64          `json:"epoch"`
	Threshold  int             `json:"threshold"`
	Commitment string          `json:"commitment"`
	Shares     []snapshotShare `json:"shares"`
}

// snapshotTicket keeps one exported refresh ticket.
type snapshotTicket struct {
	ID       string `json:"id"`
	Epoch    uint64 `json:"epoch"`
	Previous uint64 `json:"previous"`
}

// snapshotPayload is the exported shape of the whole ledger.
type snapshotPayload struct {
	Magic       string           `json:"magic"`
	Config      Config           `json:"config"`
	Revision    uint64           `json:"revision"`
	Epoch       uint64           `json:"epoch"`
	Secret      string           `json:"secret"`
	Threshold   int              `json:"threshold"`
	Sealed      uint64           `json:"sealed"`
	NextTicket  uint64           `json:"nextTicket"`
	Sets        []snapshotSet    `json:"sets"`
	Tickets     []snapshotTicket `json:"tickets"`
	Stats       Stats            `json:"stats"`
	LastCombine CombineReport    `json:"lastCombine"`
	LastRefresh RefreshReport    `json:"lastRefresh"`
}

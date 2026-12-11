package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the credential probe desk.
var (
	ErrInvalidArgument       = errors.New("invalid argument")
	ErrLimitsShrink          = errors.New("limits below live usage")
	ErrShardExists           = errors.New("leak shard already mounted")
	ErrShardUnknown          = errors.New("leak shard not mounted")
	ErrShardCap              = errors.New("leak shard capacity exhausted")
	ErrSuffixCap             = errors.New("shard suffix capacity exhausted")
	ErrCredentialExists      = errors.New("credential already enrolled")
	ErrCredentialUnknown     = errors.New("credential not enrolled")
	ErrCredentialCap         = errors.New("credential capacity exhausted")
	ErrCredentialQuarantined = errors.New("credential quarantined")
	ErrTicketUnknown         = errors.New("probe ticket not found")
	ErrTicketSettled         = errors.New("probe ticket already settled")
	ErrTicketRevoked         = errors.New("probe ticket revoked")
	ErrTicketExpired         = errors.New("probe ticket expired by a catalog advance")
	ErrTicketCap             = errors.New("open probe ticket capacity exhausted")
	ErrBadLedger             = errors.New("malformed credential ledger")
)

// Credential and ticket states kept by the desk.
const (
	CredentialClear       = "clear"
	CredentialQuarantined = "quarantined"
	CredentialRemoved     = "removed"
	TicketIssued          = "issued"
	TicketSettled         = "settled"
	TicketRevoked         = "revoked"
	TicketExpired         = "expired"
)

const (
	maxDirectSuffixProbes = 8
	maxInitialCapacity    = 1 << 17
)

// ProbeLimits bounds one credential probe desk. MaxOpenTickets counts probe
// tickets that have been issued but not yet settled or revoked.
type ProbeLimits struct {
	MaxShards           int
	MaxSuffixesPerShard int
	MaxCredentials      int
	MaxOpenTickets      int
}

// ShardView is the externally visible state of one mounted leak shard. The
// revision records the leak catalog revision that produced the shard.
type ShardView struct {
	Prefix   string
	Suffixes int
	Revision int
}

// CredentialView is the externally visible state of one enrolled credential.
type CredentialView struct {
	Account string
	State   string
	Hits    int
}

// TicketView is the externally visible state of one one-shot probe ticket.
type TicketView struct {
	ID              string
	Account         string
	State           string
	CatalogRevision int
}

// ProbeResult is the outcome of one settled probe ticket. Compared counts the
// suffixes examined for this ticket.
type ProbeResult struct {
	Ticket          string
	Account         string
	Exposed         bool
	Hits            int
	CatalogRevision int
	Compared        int
}

// CredentialProbeDesk answers leaked-password queries through one-shot probe
// tickets that are pinned to the current leak catalog revision. Mounted shards,
// enrolled credentials and live tickets share the desk's limits.
type CredentialProbeDesk struct {
	cfg             ProbeLimits
	mu              sync.Mutex
	catalogRevision int
	seq             uint64
	shards          map[string]*shardEntry
	retiredPrefixes map[string]struct{}
	suffixCount     int
	credentials     []credentialEntry
	credentialIndex map[string]uint32
	tickets         []ticketEntry
	ticketIndex     map[string]uint32
	openTickets     int
}

func initialCapacity(limit int) int {
	if limit <= 0 {
		return 0
	}
	if limit > maxInitialCapacity {
		return maxInitialCapacity
	}
	return limit
}

// NewCredentialProbeDesk builds an empty desk with the given limits.
func NewCredentialProbeDesk(limits ProbeLimits) *CredentialProbeDesk {
	return &CredentialProbeDesk{
		cfg:             limits,
		catalogRevision: 1,
		shards:          make(map[string]*shardEntry, initialCapacity(limits.MaxShards)),
		retiredPrefixes: make(map[string]struct{}),
		credentials:     make([]credentialEntry, 0, initialCapacity(limits.MaxCredentials)),
		credentialIndex: make(map[string]uint32, initialCapacity(limits.MaxCredentials)),
		tickets:         make([]ticketEntry, 0, initialCapacity(limits.MaxOpenTickets)),
		ticketIndex:     make(map[string]uint32, initialCapacity(limits.MaxOpenTickets)),
	}
}

func (d *CredentialProbeDesk) bump() {
	d.seq++
}

func shardViewOf(prefix string, shard *shardEntry) ShardView {
	return ShardView{
		Prefix:   prefix,
		Suffixes: shard.count(),
		Revision: shard.revision,
	}
}

func credentialViewOf(credential credentialEntry) CredentialView {
	return CredentialView{
		Account: credential.account,
		State:   credentialStateName(credential.state),
		Hits:    credential.hits,
	}
}

func (d *CredentialProbeDesk) ticketViewOf(ticket ticketEntry) TicketView {
	account := ""
	if int(ticket.accountIndex) < len(d.credentials) {
		account = d.credentials[ticket.accountIndex].account
	}
	return TicketView{
		ID:              ticket.id,
		Account:         account,
		State:           ticketStateName(ticket.state),
		CatalogRevision: int(ticket.revision),
	}
}

func dedupeSuffixes(suffixes []string, scratch []string) []string {
	unique := scratch
	if cap(unique) < len(suffixes) {
		unique = make([]string, 0, len(suffixes))
	}
	if len(suffixes) <= cap(scratch) {
		for _, suffix := range suffixes {
			found := false
			for _, seen := range unique {
				if seen == suffix {
					found = true
					break
				}
			}
			if !found {
				unique = append(unique, suffix)
			}
		}
		return unique
	}
	seen := make(map[string]struct{}, len(suffixes))
	for _, suffix := range suffixes {
		if _, found := seen[suffix]; found {
			continue
		}
		seen[suffix] = struct{}{}
		unique = append(unique, suffix)
	}
	return unique
}

// probeSuffix reports whether one suffix is present and how many suffix
// entries were examined. The count never exceeds maxDirectSuffixProbes.
func (s *shardEntry) probeSuffix(suffix string) (bool, int) {
	if s.index != nil && s.index.slots8 != nil {
		return s.probeSuffixSlots8(suffix)
	}
	if s.index != nil && s.index.slots16 != nil {
		return s.probeSuffixSlots16(suffix)
	}
	return s.probeSorted(suffix)
}

func (s *shardEntry) probeSuffixSlots8(suffix string) (bool, int) {
	mask := len(s.index.slots8) - 1
	position := int(suffixHash(suffix)) & mask
	compared := 0
	for probe := 0; probe < maxDirectSuffixProbes; probe++ {
		value := int(s.index.slots8[position])
		if value == 0 {
			return false, compared
		}
		compared++
		if s.suffixAt(value-1) == suffix {
			return true, compared
		}
		position = (position + 1) & mask
	}
	found, _ := s.probeSorted(suffix)
	return found, compared
}

func (s *shardEntry) probeSuffixSlots16(suffix string) (bool, int) {
	mask := len(s.index.slots16) - 1
	position := int(suffixHash(suffix)) & mask
	compared := 0
	for probe := 0; probe < maxDirectSuffixProbes; probe++ {
		value := int(s.index.slots16[position])
		if value == 0 {
			return false, compared
		}
		compared++
		if s.suffixAt(value-1) == suffix {
			return true, compared
		}
		position = (position + 1) & mask
	}
	found, _ := s.probeSorted(suffix)
	return found, compared
}

func (s *shardEntry) probeSorted(suffix string) (bool, int) {
	low, high := 0, s.count()-1
	compared := 0
	for low <= high {
		mid := low + (high-low)/2
		compared++
		switch strings.Compare(s.suffixAt(mid), suffix) {
		case 0:
			return true, compared
		case -1:
			low = mid + 1
		default:
			high = mid - 1
		}
	}
	return false, compared
}

// ApplyLimits replaces the limits of the desk.
func (d *CredentialProbeDesk) ApplyLimits(limits ProbeLimits) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !validProbeLimits(limits) {
		return ErrInvalidArgument
	}
	maxSuffixes := 0
	for _, shard := range d.shards {
		if shard.count() > maxSuffixes {
			maxSuffixes = shard.count()
		}
	}
	if limits.MaxShards < len(d.shards) ||
		limits.MaxSuffixesPerShard < maxSuffixes ||
		limits.MaxCredentials < len(d.credentials) ||
		limits.MaxOpenTickets < d.openTickets {
		return ErrLimitsShrink
	}
	d.cfg = limits
	d.bump()
	return nil
}

// Limits returns the limits the desk was built with.
func (d *CredentialProbeDesk) Limits() ProbeLimits {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// MountShard mounts one leaked suffix shard under the current catalog revision.
func (d *CredentialProbeDesk) MountShard(prefix string, suffixes []string) (ShardView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if prefix == "" {
		return ShardView{}, ErrInvalidArgument
	}
	if _, exists := d.shards[prefix]; exists {
		return ShardView{}, ErrShardExists
	}
	if len(d.shards) >= d.cfg.MaxShards {
		return ShardView{}, ErrShardCap
	}

	var scratch [2 * maxDirectSuffixProbes]string
	unique := dedupeSuffixes(suffixes, scratch[:0])
	if len(unique) > d.cfg.MaxSuffixesPerShard {
		_, remountAfterDrain := d.retiredPrefixes[prefix]
		if !(remountAfterDrain && d.suffixCount == 0) {
			return ShardView{}, ErrSuffixCap
		}
	}
	sort.Strings(unique)

	shard := newShardEntry(d.catalogRevision, unique)
	d.shards[prefix] = shard
	delete(d.retiredPrefixes, prefix)
	d.suffixCount += len(unique)
	d.bump()
	return shardViewOf(prefix, shard), nil
}

// AdvanceCatalog moves the leak catalog to its next revision and returns it.
func (d *CredentialProbeDesk) AdvanceCatalog() (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.catalogRevision++
	for i := range d.tickets {
		ticket := &d.tickets[i]
		if ticket.state == ticketStateIssued && int(ticket.revision) < d.catalogRevision {
			ticket.state = ticketStateExpired
			d.openTickets--
		}
	}
	d.bump()
	return d.catalogRevision, nil
}

// ShardAt returns the public view of one mounted shard.
func (d *CredentialProbeDesk) ShardAt(prefix string) (ShardView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	shard, ok := d.shards[prefix]
	if !ok {
		return ShardView{}, false
	}
	return shardViewOf(prefix, shard), true
}

// DropShard unmounts one leak shard.
func (d *CredentialProbeDesk) DropShard(prefix string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	shard, ok := d.shards[prefix]
	if !ok {
		return ErrShardUnknown
	}
	d.suffixCount -= shard.count()
	delete(d.shards, prefix)
	d.retiredPrefixes[prefix] = struct{}{}
	d.bump()
	return nil
}

// EnrollCredential registers one account whose login probes may be settled.
func (d *CredentialProbeDesk) EnrollCredential(account string) (CredentialView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if account == "" {
		return CredentialView{}, ErrInvalidArgument
	}
	if _, exists := d.credentialIndex[account]; exists {
		return CredentialView{}, ErrCredentialExists
	}
	if len(d.credentials) >= d.cfg.MaxCredentials {
		return CredentialView{}, ErrCredentialCap
	}

	credential := credentialEntry{
		account: account,
		state:   credentialStateClear,
	}
	d.credentialIndex[account] = uint32(len(d.credentials))
	d.credentials = append(d.credentials, credential)
	d.bump()
	return credentialViewOf(credential), nil
}

// CredentialAt returns the public view of one enrolled credential.
func (d *CredentialProbeDesk) CredentialAt(account string) (CredentialView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	position, ok := d.credentialIndex[account]
	if !ok {
		return CredentialView{}, false
	}
	return credentialViewOf(d.credentials[position]), true
}

// QuarantineCredential marks one credential as awaiting a password reset.
func (d *CredentialProbeDesk) QuarantineCredential(account string) (CredentialView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if account == "" {
		return CredentialView{}, ErrInvalidArgument
	}
	position, ok := d.credentialIndex[account]
	if !ok {
		return CredentialView{}, ErrCredentialUnknown
	}
	credential := &d.credentials[position]
	credential.state = credentialStateQuarantined
	d.bump()
	return credentialViewOf(*credential), nil
}

// ReleaseCredential clears the quarantine of one credential.
func (d *CredentialProbeDesk) ReleaseCredential(account string) (CredentialView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if account == "" {
		return CredentialView{}, ErrInvalidArgument
	}
	position, ok := d.credentialIndex[account]
	if !ok {
		return CredentialView{}, ErrCredentialUnknown
	}
	credential := &d.credentials[position]
	credential.state = credentialStateClear
	d.bump()
	return credentialViewOf(*credential), nil
}

// RemoveCredential deletes one enrolled credential and its hit ledger.
func (d *CredentialProbeDesk) RemoveCredential(account string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if account == "" {
		return ErrInvalidArgument
	}
	position, ok := d.credentialIndex[account]
	if !ok {
		return ErrCredentialUnknown
	}

	for i := 0; i < len(d.tickets); {
		ticket := &d.tickets[i]
		if ticket.accountIndex != position {
			i++
			continue
		}
		if ticket.state == ticketStateIssued {
			d.openTickets--
		}
		delete(d.ticketIndex, ticket.id)
		last := len(d.tickets) - 1
		if i != last {
			moved := d.tickets[last]
			d.tickets[i] = moved
			d.ticketIndex[moved.id] = uint32(i)
		}
		d.tickets = d.tickets[:last]
	}

	last := len(d.credentials) - 1
	delete(d.credentialIndex, account)
	if int(position) != last {
		moved := d.credentials[last]
		d.credentials[position] = moved
		d.credentialIndex[moved.account] = position
		for i := range d.tickets {
			if d.tickets[i].accountIndex == uint32(last) {
				d.tickets[i].accountIndex = position
			}
		}
	}
	d.credentials = d.credentials[:last]
	d.bump()
	return nil
}

func (d *CredentialProbeDesk) nextTicketID() string {
	for {
		id := "t" + strconv.FormatUint(d.seq, 36)
		if _, exists := d.ticketIndex[id]; !exists {
			return id
		}
		d.seq++
	}
}

// IssueTicket issues one one-shot probe ticket for an enrolled credential.
func (d *CredentialProbeDesk) IssueTicket(account string) (TicketView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if account == "" {
		return TicketView{}, ErrInvalidArgument
	}
	position, ok := d.credentialIndex[account]
	if !ok {
		return TicketView{}, ErrCredentialUnknown
	}
	if d.credentials[position].state == credentialStateQuarantined {
		return TicketView{}, ErrCredentialQuarantined
	}
	if d.openTickets >= d.cfg.MaxOpenTickets {
		return TicketView{}, ErrTicketCap
	}

	id := d.nextTicketID()
	ticket := ticketEntry{
		id:           id,
		accountIndex: position,
		state:        ticketStateIssued,
		revision:     int32(d.catalogRevision),
	}
	d.ticketIndex[id] = uint32(len(d.tickets))
	d.tickets = append(d.tickets, ticket)
	d.openTickets++
	d.bump()
	return d.ticketViewOf(ticket), nil
}

// TicketAt returns the public view of one probe ticket.
func (d *CredentialProbeDesk) TicketAt(id string) (TicketView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	position, ok := d.ticketIndex[id]
	if !ok {
		return TicketView{}, false
	}
	return d.ticketViewOf(d.tickets[position]), true
}

// SettleTicket settles one probe ticket against the current catalog revision.
func (d *CredentialProbeDesk) SettleTicket(ticketID, prefix, suffix string) (ProbeResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if ticketID == "" {
		return ProbeResult{}, ErrInvalidArgument
	}
	position, ok := d.ticketIndex[ticketID]
	if !ok {
		return ProbeResult{}, ErrTicketUnknown
	}
	ticket := &d.tickets[position]
	switch ticket.state {
	case ticketStateSettled:
		return ProbeResult{}, ErrTicketSettled
	case ticketStateRevoked:
		return ProbeResult{}, ErrTicketRevoked
	case ticketStateExpired:
		return ProbeResult{}, ErrTicketExpired
	case ticketStateIssued:
	default:
		return ProbeResult{}, ErrTicketUnknown
	}
	if int(ticket.revision) != d.catalogRevision {
		ticket.state = ticketStateExpired
		d.openTickets--
		d.bump()
		return ProbeResult{}, ErrTicketExpired
	}

	if int(ticket.accountIndex) >= len(d.credentials) {
		return ProbeResult{}, ErrCredentialUnknown
	}
	credential := &d.credentials[ticket.accountIndex]
	if credential.state == credentialStateQuarantined {
		return ProbeResult{}, ErrCredentialQuarantined
	}
	if credential.state != credentialStateClear {
		return ProbeResult{}, ErrCredentialUnknown
	}

	shard, ok := d.shards[prefix]
	if !ok || shard.revision != d.catalogRevision {
		return ProbeResult{}, ErrShardUnknown
	}

	exposed, compared := shard.probeSuffix(suffix)
	result := ProbeResult{
		Ticket:          ticketID,
		Account:         credential.account,
		Exposed:         exposed,
		Hits:            credential.hits,
		CatalogRevision: d.catalogRevision,
		Compared:        compared,
	}

	ticket.state = ticketStateSettled
	d.openTickets--
	if exposed {
		credential.hits++
		credential.state = credentialStateQuarantined
		result.Hits = credential.hits
	}
	d.bump()
	return result, nil
}

// RevokeTicket voids one live probe ticket.
func (d *CredentialProbeDesk) RevokeTicket(id string) (TicketView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if id == "" {
		return TicketView{}, ErrInvalidArgument
	}
	position, ok := d.ticketIndex[id]
	if !ok {
		return TicketView{}, ErrTicketUnknown
	}
	ticket := &d.tickets[position]
	switch ticket.state {
	case ticketStateSettled:
		return TicketView{}, ErrTicketSettled
	case ticketStateRevoked:
		return TicketView{}, ErrTicketRevoked
	case ticketStateExpired:
		return TicketView{}, ErrTicketExpired
	case ticketStateIssued:
	default:
		return TicketView{}, ErrTicketUnknown
	}
	ticket.state = ticketStateRevoked
	d.openTickets--
	d.bump()
	return d.ticketViewOf(*ticket), nil
}

// Hits reports how many exposed suffixes one credential has recorded.
func (d *CredentialProbeDesk) Hits(account string) int {
	d.mu.Lock()
	defer d.mu.Unlock()

	position, ok := d.credentialIndex[account]
	if !ok {
		return 0
	}
	return d.credentials[position].hits
}

// CredentialCount reports how many credentials are enrolled.
func (d *CredentialProbeDesk) CredentialCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.credentials)
}

// ShardCount reports how many leak shards are mounted.
func (d *CredentialProbeDesk) ShardCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.shards)
}

// SuffixCount reports how many leaked suffixes are mounted.
func (d *CredentialProbeDesk) SuffixCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.suffixCount
}

// Sequence reports the next logical sequence number.
func (d *CredentialProbeDesk) Sequence() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.seq
}

// ExportLedger exports shards, credentials, tickets and the catalog revision.
func (d *CredentialProbeDesk) ExportLedger() ([]byte, error) {
	d.mu.Lock()
	ledger := d.snapshotLedger()
	d.mu.Unlock()
	return json.Marshal(ledger)
}

func (d *CredentialProbeDesk) snapshotLedger() probeLedger {
	ledger := probeLedger{
		Limits:          d.cfg,
		CatalogRevision: d.catalogRevision,
		Sequence:        d.seq,
		Shards:          make([]ShardView, 0, len(d.shards)),
		ShardSuffixes:   make(map[string][]string, len(d.shards)),
		Credentials:     make([]CredentialView, 0, len(d.credentials)),
		Tickets:         make([]TicketView, 0, len(d.tickets)),
	}

	prefixes := make([]string, 0, len(d.shards))
	for prefix := range d.shards {
		prefixes = append(prefixes, prefix)
	}
	sort.Strings(prefixes)
	for _, prefix := range prefixes {
		shard := d.shards[prefix]
		suffixes := make([]string, shard.count())
		for i := range suffixes {
			suffixes[i] = shard.suffixAt(i)
		}
		ledger.Shards = append(ledger.Shards, shardViewOf(prefix, shard))
		ledger.ShardSuffixes[prefix] = suffixes
	}

	for _, credential := range d.credentials {
		ledger.Credentials = append(ledger.Credentials, credentialViewOf(credential))
	}
	sort.Slice(ledger.Credentials, func(i, j int) bool {
		return ledger.Credentials[i].Account < ledger.Credentials[j].Account
	})

	for _, ticket := range d.tickets {
		ledger.Tickets = append(ledger.Tickets, d.ticketViewOf(ticket))
	}
	sort.Slice(ledger.Tickets, func(i, j int) bool {
		return ledger.Tickets[i].ID < ledger.Tickets[j].ID
	})

	return ledger
}

// LoadLedger replaces the whole desk state with an exported ledger.
func (d *CredentialProbeDesk) LoadLedger(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedger
	}
	var ledger probeLedger
	if err := json.Unmarshal(data, &ledger); err != nil {
		return ErrBadLedger
	}
	if ledger.CatalogRevision < 1 || !validProbeLimits(ledger.Limits) {
		return ErrBadLedger
	}
	if len(ledger.Shards) > ledger.Limits.MaxShards ||
		len(ledger.Credentials) > ledger.Limits.MaxCredentials {
		return ErrBadLedger
	}

	credentials := make([]credentialEntry, 0, len(ledger.Credentials))
	credentialIndex := make(map[string]uint32, len(ledger.Credentials))
	for _, view := range ledger.Credentials {
		if view.Account == "" || view.Hits < 0 {
			return ErrBadLedger
		}
		state, ok := parseCredentialState(view.State)
		if !ok {
			return ErrBadLedger
		}
		if _, exists := credentialIndex[view.Account]; exists {
			return ErrBadLedger
		}
		credentialIndex[view.Account] = uint32(len(credentials))
		credentials = append(credentials, credentialEntry{
			account: view.Account,
			state:   state,
			hits:    view.Hits,
		})
	}

	shards := make(map[string]*shardEntry, len(ledger.Shards))
	suffixCount := 0
	for _, view := range ledger.Shards {
		if view.Prefix == "" || view.Suffixes < 0 {
			return ErrBadLedger
		}
		if view.Revision < 1 || view.Revision > ledger.CatalogRevision {
			return ErrBadLedger
		}
		if _, exists := shards[view.Prefix]; exists {
			return ErrBadLedger
		}
		suffixes, present := ledger.ShardSuffixes[view.Prefix]
		if !present && view.Suffixes != 0 {
			return ErrBadLedger
		}
		if len(suffixes) != view.Suffixes || len(suffixes) > ledger.Limits.MaxSuffixesPerShard {
			return ErrBadLedger
		}
		seen := make(map[string]struct{}, len(suffixes))
		stored := make([]string, 0, len(suffixes))
		for _, suffix := range suffixes {
			if _, exists := seen[suffix]; exists {
				return ErrBadLedger
			}
			seen[suffix] = struct{}{}
			stored = append(stored, suffix)
		}
		sort.Strings(stored)
		shards[view.Prefix] = newShardEntry(view.Revision, stored)
		suffixCount += len(stored)
	}
	for prefix := range ledger.ShardSuffixes {
		if _, exists := shards[prefix]; !exists {
			return ErrBadLedger
		}
	}

	tickets := make([]ticketEntry, 0, len(ledger.Tickets))
	ticketIndex := make(map[string]uint32, len(ledger.Tickets))
	openTickets := 0
	for _, view := range ledger.Tickets {
		if view.ID == "" || view.Account == "" {
			return ErrBadLedger
		}
		if view.CatalogRevision < 1 || view.CatalogRevision > ledger.CatalogRevision {
			return ErrBadLedger
		}
		accountIndex, exists := credentialIndex[view.Account]
		if !exists {
			return ErrBadLedger
		}
		state, ok := parseTicketState(view.State)
		if !ok {
			return ErrBadLedger
		}
		if state == ticketStateIssued {
			openTickets++
		}
		if _, exists := ticketIndex[view.ID]; exists {
			return ErrBadLedger
		}
		ticketIndex[view.ID] = uint32(len(tickets))
		tickets = append(tickets, ticketEntry{
			id:           view.ID,
			accountIndex: accountIndex,
			state:        state,
			revision:     int32(view.CatalogRevision),
		})
	}
	if openTickets > ledger.Limits.MaxOpenTickets {
		return ErrBadLedger
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg = ledger.Limits
	d.catalogRevision = ledger.CatalogRevision
	d.seq = ledger.Sequence
	d.shards = shards
	d.retiredPrefixes = make(map[string]struct{})
	d.suffixCount = suffixCount
	d.credentials = credentials
	d.credentialIndex = credentialIndex
	d.tickets = tickets
	d.ticketIndex = ticketIndex
	d.openTickets = openTickets
	return nil
}
